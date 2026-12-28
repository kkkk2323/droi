package gitprovider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kkkk2323/droi/apps/native/pkg/host"
)

const (
	// CodeupDefaultDomain is the central edition's OpenAPI endpoint.
	CodeupDefaultDomain = "openapi-rdc.aliyuncs.com"
	// CodeupSecretService and CodeupSecretAccountPrefix name the keychain
	// entries: one per configured domain, so changing the domain never
	// sends the old domain's token to the new one.
	CodeupSecretService       = "Droi Git Providers"
	CodeupSecretAccountPrefix = "codeup:"

	codeupRequestTimeout = 8 * time.Second
	codeupCacheTTL       = 45 * time.Second
	codeupMaxConcurrent  = 4
)

// Config is what a Service needs.
type Config struct {
	Settings *host.SettingsStore
	Secrets  host.SecretStore
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// Log receives short messages that never include a token.
	Log func(string)
	// HTTPClient, optional, is used for requests (tests point it at a local
	// HTTPS server); its redirect policy is replaced by the safe one.
	HTTPClient *http.Client
	// RequestTimeout, CacheTTL and MaxConcurrent default to 8s, 45s and 4.
	RequestTimeout time.Duration
	CacheTTL       time.Duration
	MaxConcurrent  int
}

// Service holds Codeup's settings, token and HTTP lookups on the Host. The
// token never leaves the Host: callers receive snapshots, never the token.
type Service struct {
	settings *host.SettingsStore
	secrets  host.SecretStore
	now      func() time.Time
	logf     func(string)
	client   *http.Client
	timeout  time.Duration
	cacheTTL time.Duration
	sem      chan struct{}

	mu           sync.Mutex
	cache        map[string]Snapshot
	inflight     map[string]*inflightCall
	backoff      map[string]backoffState
	hostRateStep int
	hostRateTill time.Time
	lastErr      Reason
	lastHost     string
	lastTest     *TestResult

	memMu     sync.Mutex
	memTokens map[string]string
}

type inflightCall struct {
	done chan struct{}
	snap Snapshot
}

type backoffState struct {
	until  time.Time
	step   int
	reason Reason
}

// NewService builds the Host's Git provider service.
func NewService(cfg Config) *Service {
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	timeout := cfg.RequestTimeout
	if timeout <= 0 {
		timeout = codeupRequestTimeout
	}
	ttl := cfg.CacheTTL
	if ttl <= 0 {
		ttl = codeupCacheTTL
	}
	conc := cfg.MaxConcurrent
	if conc <= 0 {
		conc = codeupMaxConcurrent
	}
	client := &http.Client{}
	if cfg.HTTPClient != nil {
		c := *cfg.HTTPClient
		client = &c
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		// Never send the token along a redirect, even to the same host.
		req.Header.Del("x-yunxiao-token")
		if req.URL.Scheme != "https" {
			return errors.New("redirect to a non-HTTPS URL refused")
		}
		if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
			return errors.New("cross-host redirect refused")
		}
		return nil
	}
	s := &Service{
		settings:  cfg.Settings,
		secrets:   cfg.Secrets,
		now:       now,
		logf:      cfg.Log,
		client:    client,
		timeout:   timeout,
		cacheTTL:  ttl,
		sem:       make(chan struct{}, conc),
		cache:     map[string]Snapshot{},
		inflight:  map[string]*inflightCall{},
		backoff:   map[string]backoffState{},
		memTokens: map[string]string{},
	}
	s.syncHosts()
	return s
}

func (s *Service) log(msg string) {
	if s.logf != nil {
		s.logf(msg)
	}
}

// CodeupSettings returns the effective Codeup settings.
func (s *Service) CodeupSettings() host.CodeupSettings {
	if s.settings == nil {
		return host.CodeupSettings{Edition: "central", Domain: CodeupDefaultDomain}
	}
	return s.settings.Codeup()
}

func normalizeCodeupDomain(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Host == "" || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return "", false
		}
		raw = u.Host
	}
	if strings.ContainsAny(raw, "/?#@ \t\r\n") {
		return "", false
	}
	u, err := url.Parse("https://" + raw)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return "", false
	}
	return strings.ToLower(u.Host), true
}

func (s *Service) syncHosts() {
	c := s.CodeupSettings()
	domain, ok := normalizeCodeupDomain(c.Domain)
	if !ok {
		domain = ""
	}
	s.mu.Lock()
	changed := domain != s.lastHost
	s.lastHost = domain
	s.mu.Unlock()
	if changed {
		SetCodeupHosts(domain)
	}
}

// UpdateCodeupSettings saves Codeup's non-secret settings. An empty domain
// defaults to the central edition's endpoint; an empty domain on a Region
// edition is refused.
func (s *Service) UpdateCodeupSettings(c host.CodeupSettings) error {
	if c.Edition == "" {
		c.Edition = "central"
	}
	if c.Edition != "central" && c.Edition != "region" {
		return errors.New("unknown Codeup edition")
	}
	if strings.TrimSpace(c.Domain) == "" {
		if c.Edition == "region" {
			return errors.New("Region edition needs a domain")
		}
		c.Domain = CodeupDefaultDomain
	}
	domain, ok := normalizeCodeupDomainStrict(c.Domain)
	if !ok {
		return errors.New("Codeup domain must be an HTTPS host name")
	}
	c.Domain = domain
	c.OrganizationID = strings.TrimSpace(c.OrganizationID)
	if s.settings == nil {
		return nil
	}
	if err := s.settings.SaveCodeup(c); err != nil {
		return err
	}
	s.mu.Lock()
	s.cache = map[string]Snapshot{}
	s.backoff = map[string]backoffState{}
	s.mu.Unlock()
	s.syncHosts()
	return nil
}

func normalizeCodeupDomainStrict(raw string) (string, bool) {
	return normalizeCodeupDomain(raw)
}

func (s *Service) secretAccount(domain string) string {
	return CodeupSecretAccountPrefix + domain
}

// CodeupStatus is what Settings and the PR panel show about Codeup.
type CodeupStatus struct {
	Edition           string
	Domain            string
	OrganizationID    string
	HasToken          bool
	MemoryOnly        bool
	KeychainAvailable bool
	LastError         Reason
	LastTest          *TestResult
}

func (s *Service) statusLocked() *TestResult {
	if s.lastTest == nil {
		return nil
	}
	c := *s.lastTest
	return &c
}

// TestResult is the outcome of Test connection.
type TestResult struct {
	OK     bool   `json:"ok"`
	Reason Reason `json:"reason,omitempty"`
	Status int    `json:"status,omitempty"`
	At     string `json:"at,omitempty"`
}

// CodeupStatus reports whether Codeup is connected and where the token is.
func (s *Service) CodeupStatus() CodeupStatus {
	s.syncHosts()
	c := s.CodeupSettings()
	domain, _ := normalizeCodeupDomain(c.Domain)
	_, has := s.lookupToken(domain)
	avail := s.secrets != nil && s.secrets.Available()
	memoryOnly := false
	if has && !avail {
		memoryOnly = true
	} else if has {
		s.memMu.Lock()
		memoryOnly = s.memTokens[domain] != ""
		s.memMu.Unlock()
	}
	s.mu.Lock()
	lastErr := s.lastErr
	lastTest := s.statusLocked()
	s.mu.Unlock()
	return CodeupStatus{
		Edition: c.Edition, Domain: c.Domain, OrganizationID: c.OrganizationID,
		HasToken: has, MemoryOnly: memoryOnly, KeychainAvailable: avail, LastError: lastErr, LastTest: lastTest,
	}
}

func (s *Service) lookupToken(domain string) (string, bool) {
	if domain == "" {
		return "", false
	}
	s.memMu.Lock()
	mem := s.memTokens[domain]
	s.memMu.Unlock()
	if mem != "" {
		return mem, true
	}
	if s.secrets != nil && s.secrets.Available() {
		if tok, err := s.secrets.Get(CodeupSecretService, s.secretAccount(domain)); err == nil && strings.TrimSpace(tok) != "" {
			return tok, true
		}
	}
	return "", false
}

// SetCodeupToken stores token for the configured domain. When the system
// keychain is unavailable it keeps the token in memory only and says so.
func (s *Service) SetCodeupToken(token string) (memoryOnly bool, err error) {
	token = strings.TrimSpace(token)
	c := s.CodeupSettings()
	domain, ok := normalizeCodeupDomain(c.Domain)
	if !ok {
		return false, errors.New("Codeup domain must be an HTTPS host name")
	}
	if token == "" {
		return false, s.DisconnectCodeup()
	}
	if s.secrets != nil && s.secrets.Available() {
		if err := s.secrets.Set(CodeupSecretService, s.secretAccount(domain), token); err == nil {
			s.memMu.Lock()
			delete(s.memTokens, domain)
			s.memMu.Unlock()
			s.mu.Lock()
			s.lastErr = ReasonNone
			s.mu.Unlock()
			return false, nil
		}
	}
	s.memMu.Lock()
	s.memTokens[domain] = token
	s.memMu.Unlock()
	s.mu.Lock()
	s.lastErr = ReasonNone
	s.mu.Unlock()
	return true, nil
}

// DisconnectCodeup forgets the token for the configured domain, from the
// keychain and memory.
func (s *Service) DisconnectCodeup() error {
	c := s.CodeupSettings()
	domain, _ := normalizeCodeupDomain(c.Domain)
	if domain != "" {
		s.memMu.Lock()
		delete(s.memTokens, domain)
		s.memMu.Unlock()
		if s.secrets != nil && s.secrets.Available() {
			_ = s.secrets.Delete(CodeupSecretService, s.secretAccount(domain))
		}
	}
	s.mu.Lock()
	s.cache = map[string]Snapshot{}
	s.backoff = map[string]backoffState{}
	s.lastErr = ReasonNone
	s.mu.Unlock()
	return nil
}

// CodeupProvider implements Provider for Codeup lookups.
func (s *Service) ID() ProviderID       { return Codeup }
func (s *Service) Name() string         { return Info(Codeup).Name }
func (s *Service) NumberPrefix() string { return Info(Codeup).Prefix }
func (s *Service) Icon() string         { return Info(Codeup).Icon }
func (s *Service) ParseURL(raw string) (Ref, bool) {
	ref, ok := ParseURL(raw)
	if !ok || ref.Provider != Codeup {
		return Ref{}, false
	}
	return ref, true
}
func (s *Service) MatchHost(host string) bool { return IsCodeupHost(host) }

func (s *Service) codeupBase(c host.CodeupSettings, org string) (string, bool) {
	domain, ok := normalizeCodeupDomain(c.Domain)
	if !ok {
		return "", false
	}
	if c.Edition == "region" {
		return "https://" + domain + "/oapi/v1/codeup", true
	}
	org = strings.TrimSpace(org)
	if org == "" {
		return "", false
	}
	return "https://" + domain + "/oapi/v1/codeup/organizations/" + url.PathEscape(org), true
}

// codeupFailure makes an unavailable snapshot without a request.
func codeupFailure(ref Ref, reason Reason, now time.Time) Snapshot {
	return Snapshot{Ref: ref, State: StateUnavailable, Reason: reason, FetchedAt: now}
}

// Lookup implements Provider. It never returns an error for a provider
// failure: the Snapshot carries StateUnavailable and Reason.
func (s *Service) Lookup(ctx context.Context, q Query) (Snapshot, error) {
	s.syncHosts()
	ref := Ref{}
	if q.Ref != nil {
		ref = *q.Ref
	} else {
		host := strings.ToLower(strings.TrimSpace(q.Host))
		repo := strings.Trim(strings.TrimSpace(q.Repo), "/")
		ref = Ref{Provider: Codeup, Host: host, Repo: repo}
	}
	now := s.now()
	c := s.CodeupSettings()
	domain, domainOK := normalizeCodeupDomain(c.Domain)
	token, hasToken := s.lookupToken(domain)
	if !hasToken {
		return codeupFailure(ref, ReasonNotConnected, now), nil
	}
	if !domainOK {
		return codeupFailure(ref, ReasonLookupFailed, now), nil
	}
	// The token is only sent to the configured HTTPS API domain. The link's
	// host is only a Codeup web host (codeup.aliyun.com for the central
	// edition, an instance host for a Region edition), never the request
	// target.
	if ref.Host != "" && !IsCodeupHost(ref.Host) {
		return codeupFailure(ref, ReasonUnsupportedRemote, now), nil
	}
	if q.Ref == nil {
		return s.lookupCodeupBranch(ctx, c, token, ref, q.Branch, now), nil
	}
	return s.lookupCodeupURL(ctx, c, token, ref, now), nil
}

func (s *Service) lookupCodeupURL(ctx context.Context, c host.CodeupSettings, token string, ref Ref, now time.Time) Snapshot {
	if c.Edition != "region" && strings.TrimSpace(c.OrganizationID) == "" {
		if org := firstPathSegment(ref.Repo); org != "" && s.settings != nil {
			_ = s.settings.SetCodeupOrganizationID(org)
			c.OrganizationID = org
		}
	}
	org := c.OrganizationID
	base, ok := s.codeupBase(c, org)
	if !ok {
		return codeupFailure(ref, ReasonLookupFailed, now)
	}
	key := ref.Key()
	path := base + "/repositories/" + url.PathEscape(ref.Repo) + "/changeRequests/" + strconv.Itoa(ref.Number)
	return s.cached(ctx, key, ref, func() Snapshot {
		return s.fetchCodeupURL(ctx, path, base, ref, token, now)
	})
}

func firstPathSegment(repo string) string {
	repo = strings.Trim(repo, "/")
	if i := strings.IndexByte(repo, '/'); i > 0 {
		return repo[:i]
	}
	return ""
}

func (s *Service) fetchCodeupURL(ctx context.Context, path, base string, ref Ref, token string, now time.Time) Snapshot {
	body, reason := s.getJSON(ctx, path, token)
	if reason != ReasonNone {
		return codeupFailure(ref, reason, now)
	}
	var cr codeupChangeRequest
	if err := decodeCodeupObject(body, &cr); err != nil {
		return codeupFailure(ref, ReasonLookupFailed, now)
	}
	checks := codeupChecks(cr.CheckList, cr.CommitStatuses, cr.CheckStatInfo, "")
	if cr.StateForChecks() != StateUnknown {
		if psBody, r := s.getJSON(ctx, path+"/diffs/patches", token); r == ReasonNone {
			if biz := selectLatestCodeupPatchSet(psBody); biz != "" {
				if ciBody, r2 := s.getJSON(ctx, path+"/ciCheckList?patchSetBizId="+url.QueryEscape(biz), token); r2 == ReasonNone {
					var ci codeupCICheckList
					if decodeCodeupObject(ciBody, &ci) == nil {
						checks = codeupChecks(ci.CheckList, ci.CommitStatuses, ci.CheckStatInfo, ci.Status)
					}
				}
			}
		}
	}
	return codeupSnapshot(ref, cr, checks, now)
}

func (cr codeupChangeRequest) StateForChecks() State {
	return codeupState(cr.Status, firstBool(cr.WorkInProgress, cr.WorkInProgressSnake))
}

func (s *Service) lookupCodeupBranch(ctx context.Context, c host.CodeupSettings, token string, ref Ref, branch string, now time.Time) Snapshot {
	branch = strings.TrimSpace(branch)
	if branch == "" || ref.Repo == "" {
		return Snapshot{Ref: ref, State: StateNone, Reason: ReasonNotFound, FetchedAt: now}
	}
	if c.Edition != "region" && strings.TrimSpace(c.OrganizationID) == "" {
		if org := firstPathSegment(ref.Repo); org != "" && s.settings != nil {
			_ = s.settings.SetCodeupOrganizationID(org)
			c.OrganizationID = org
		}
	}
	base, ok := s.codeupBase(c, c.OrganizationID)
	if !ok {
		return codeupFailure(ref, ReasonLookupFailed, now)
	}
	key := "branch:" + string(ref.Provider) + ":" + ref.RepoSlug() + "@" + branch
	return s.cached(ctx, key, ref, func() Snapshot {
		q := url.Values{}
		q.Set("page", "1")
		q.Set("perPage", "100")
		q.Set("projectIds", ref.Repo)
		q.Set("state", "opened")
		q.Set("orderBy", "updated_at")
		q.Set("sort", "desc")
		body, reason := s.getJSON(ctx, base+"/changeRequests?"+q.Encode(), token)
		if reason != ReasonNone {
			return codeupFailure(ref, reason, now)
		}
		var items []codeupChangeRequest
		if err := decodeCodeupList(body, &items); err != nil {
			return codeupFailure(ref, ReasonLookupFailed, now)
		}
		var found *codeupChangeRequest
		for i := range items {
			it := &items[i]
			if strings.TrimSpace(it.SourceBranch) != branch {
				continue
			}
			if found == nil || (it.LocalID != nil && found.LocalID != nil && *it.LocalID > *found.LocalID) {
				found = it
			}
		}
		if found == nil {
			return Snapshot{Ref: ref, State: StateNone, Reason: ReasonNotFound, FetchedAt: now}
		}
		number := ref.Number
		if found.LocalID != nil && *found.LocalID > 0 {
			number = *found.LocalID
		}
		foundRef := Ref{Provider: Codeup, Host: ref.Host, Repo: ref.Repo, Number: number}
		foundRef.URL = found.WebURL
		if foundRef.URL == "" {
			foundRef.URL = "https://" + ref.Host + "/" + ref.Repo + "/change/" + strconv.Itoa(number)
		}
		if parsed, ok := ParseURL(foundRef.URL); ok {
			foundRef = parsed
		}
		// Fetch details (review, conflict, comments, checks) for the PR
		// the branch has.
		path := base + "/repositories/" + url.PathEscape(foundRef.Repo) + "/changeRequests/" + strconv.Itoa(foundRef.Number)
		detail := s.fetchCodeupURL(ctx, path, base, foundRef, token, now)
		return detail
	})
}

// cached runs fn once per key at a time, reusing a fresh result, a stale
// result on failure, and honoring backoff.
func (s *Service) cached(ctx context.Context, key string, ref Ref, fn func() Snapshot) Snapshot {
	now := s.now()
	s.mu.Lock()
	if prev, ok := s.cache[key]; ok && now.Sub(prev.FetchedAt) < s.cacheTTL && !prev.Stale {
		s.mu.Unlock()
		return prev
	}
	if b, ok := s.backoff[key]; ok && now.Before(b.until) {
		prev, had := s.cache[key]
		s.mu.Unlock()
		if had {
			prev.Stale = true
			prev.Reason = b.reason
			return prev
		}
		return codeupFailure(ref, b.reason, now)
	}
	if now.Before(s.hostRateTill) {
		prev, had := s.cache[key]
		s.mu.Unlock()
		if had {
			prev.Stale = true
			prev.Reason = ReasonRateLimited
			return prev
		}
		return codeupFailure(ref, ReasonRateLimited, now)
	}
	if c, ok := s.inflight[key]; ok {
		s.mu.Unlock()
		select {
		case <-c.done:
			return c.snap
		case <-ctx.Done():
			return codeupFailure(ref, ReasonTimeout, s.now())
		}
	}
	call := &inflightCall{done: make(chan struct{})}
	s.inflight[key] = call
	s.mu.Unlock()

	snap := fn()
	now = s.now()
	if snap.FetchedAt.IsZero() {
		snap.FetchedAt = now
	}
	s.mu.Lock()
	delete(s.inflight, key)
	failed := snap.State == StateUnavailable
	if failed {
		s.recordFailureLocked(key, snap.Reason, now)
		if prev, ok := s.cache[key]; ok {
			prev.Stale = true
			prev.Reason = snap.Reason
			snap = prev
		} else {
			s.lastErr = snap.Reason
		}
	} else {
		delete(s.backoff, key)
		s.hostRateStep = 0
		s.hostRateTill = time.Time{}
		s.cache[key] = snap
		s.lastErr = ReasonNone
	}
	call.snap = snap
	close(call.done)
	s.mu.Unlock()
	return snap
}

func (s *Service) recordFailureLocked(key string, reason Reason, now time.Time) {
	b := s.backoff[key]
	b.step++
	b.reason = reason
	delay := time.Duration(5<<min(b.step-1, 4)) * time.Second
	if delay > 60*time.Second {
		delay = 60 * time.Second
	}
	if reason == ReasonRateLimited {
		delay = time.Duration(10<<min(b.step-1, 3)) * time.Second
		if delay > 80*time.Second {
			delay = 80 * time.Second
		}
		s.hostRateStep++
		hd := time.Duration(10<<min(s.hostRateStep-1, 3)) * time.Second
		if hd > 80*time.Second {
			hd = 80 * time.Second
		}
		s.hostRateTill = now.Add(hd)
	}
	b.until = now.Add(delay)
	s.backoff[key] = b
}

// getJSON performs one HTTPS GET with the token header, a timeout and the
// concurrency limit. It returns the body or a Reason; it never logs or
// returns the token.
func (s *Service) getJSON(ctx context.Context, rawURL, token string) ([]byte, Reason) {
	if token == "" {
		return nil, ReasonNotConnected
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, ReasonLookupFailed
	}
	select {
	case s.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, reasonForCtx(ctx)
	}
	defer func() { <-s.sem }()
	rctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, ReasonLookupFailed
	}
	req.Header.Set("x-yunxiao-token", token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, reasonForError(rctx, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, reasonForError(rctx, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		s.log("codeup: " + strconv.Itoa(resp.StatusCode) + " for " + u.Path)
		return nil, reasonForStatus(resp.StatusCode)
	}
	return body, ReasonNone
}

func reasonForCtx(ctx context.Context) Reason {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ReasonTimeout
	}
	return ReasonLookupFailed
}

func reasonForError(ctx context.Context, err error) Reason {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ReasonTimeout
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return ReasonTimeout
	}
	return ReasonLookupFailed
}

func reasonForStatus(code int) Reason {
	switch code {
	case http.StatusUnauthorized:
		return ReasonAuthFailed
	case http.StatusForbidden:
		return ReasonForbidden
	case http.StatusNotFound:
		return ReasonNotFound
	case http.StatusTooManyRequests:
		return ReasonRateLimited
	}
	return ReasonLookupFailed
}

func decodeCodeupObject(body []byte, out any) error {
	if err := json.Unmarshal(body, out); err == nil {
		return nil
	}
	var wrapped struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(body, &wrapped); err != nil || len(wrapped.Result) == 0 {
		return errors.New("codeup: unreadable object")
	}
	return json.Unmarshal(wrapped.Result, out)
}

func decodeCodeupList(body []byte, out any) error {
	if err := json.Unmarshal(body, out); err == nil {
		return nil
	}
	var wrapped struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(body, &wrapped); err != nil || len(wrapped.Result) == 0 {
		return errors.New("codeup: unreadable list")
	}
	return json.Unmarshal(wrapped.Result, out)
}

// TestCodeup checks the token and domain with one read-only request
// (ListChangeRequests, page size 1), which needs only the merge request read
// permission.
func (s *Service) TestCodeup(ctx context.Context) TestResult {
	s.syncHosts()
	c := s.CodeupSettings()
	domain, domainOK := normalizeCodeupDomain(c.Domain)
	token, has := s.lookupToken(domain)
	res := TestResult{At: s.now().UTC().Format(time.RFC3339)}
	if !has {
		res.Reason = ReasonNotConnected
		s.storeTest(res)
		return res
	}
	if !domainOK {
		res.Reason = ReasonLookupFailed
		s.storeTest(res)
		return res
	}
	if c.Edition != "region" && strings.TrimSpace(c.OrganizationID) == "" {
		res.Reason = ReasonLookupFailed
		s.storeTest(res)
		return res
	}
	base, ok := s.codeupBase(c, c.OrganizationID)
	if !ok {
		res.Reason = ReasonLookupFailed
		s.storeTest(res)
		return res
	}
	body, reason := s.getJSON(ctx, base+"/changeRequests?page=1&perPage=1", token)
	if reason != ReasonNone {
		res.Reason = reason
		s.storeTest(res)
		return res
	}
	var items []json.RawMessage
	if err := decodeCodeupList(body, &items); err != nil {
		res.Reason = ReasonLookupFailed
		s.storeTest(res)
		return res
	}
	res.OK = true
	res.Status = http.StatusOK
	s.storeTest(res)
	return res
}

func (s *Service) storeTest(res TestResult) {
	s.mu.Lock()
	s.lastTest = &res
	if res.OK {
		s.lastErr = ReasonNone
	} else if res.Reason != ReasonNone && res.Reason != ReasonNotConnected {
		s.lastErr = res.Reason
	}
	s.mu.Unlock()
}

// lastTest is returned by CodeupStatus for Settings.
func (s *Service) LastTest() *TestResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastTest == nil {
		return nil
	}
	c := *s.lastTest
	return &c
}

// LookupMany resolves queries, keeping their order and deduplicating the
// same query. It never returns the token.
func (s *Service) LookupMany(ctx context.Context, queries []Query) []Snapshot {
	out := make([]Snapshot, len(queries))
	index := map[string]int{}
	var unique []Query
	pos := make([]int, len(queries))
	for i, q := range queries {
		key := queryKey(q)
		p, ok := index[key]
		if !ok {
			p = len(unique)
			index[key] = p
			unique = append(unique, q)
		}
		pos[i] = p
	}
	results := make([]Snapshot, len(unique))
	var wg sync.WaitGroup
	for i := range unique {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], _ = s.Lookup(ctx, unique[i])
		}()
	}
	wg.Wait()
	for i := range queries {
		out[i] = results[pos[i]]
	}
	return out
}

func queryKey(q Query) string {
	if q.Ref != nil {
		return "url:" + q.Ref.Key()
	}
	return "branch:" + string(q.Provider) + ":" + strings.ToLower(q.Host+"/"+q.Repo) + "@" + q.Branch
}

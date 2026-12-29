package automations

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/webhook"
)

// ErrWebhookProviderReserved is a registration using a built-in name.
var ErrWebhookProviderReserved = errors.New("webhook provider name is reserved")

// ErrUnknownWebhookProvider is a delivery whose provider is not registered.
var ErrUnknownWebhookProvider = errors.New("unknown webhook provider")

// ErrWebhookProviderFailed is a provider call that panicked; the Host
// records the delivery as failed instead of crashing.
var ErrWebhookProviderFailed = errors.New("webhook provider failed")

var builtinWebhookProviders = []string{
	WebhookProviderGit,
	WebhookProviderGitHub,
	WebhookProviderCodeup,
	WebhookProviderGeneric,
}

type webhookRegistry struct {
	mu        sync.RWMutex
	providers map[string]webhook.Provider
}

var webhookProviders = newWebhookRegistry()

func newWebhookRegistry() *webhookRegistry {
	r := &webhookRegistry{providers: map[string]webhook.Provider{}}
	for _, p := range []webhook.Provider{
		builtinProvider{name: WebhookProviderGit, label: l10n.N("GitHub & Codeup"), verify: verifyGitWebhook, parse: parseGitProvider},
		builtinProvider{name: WebhookProviderGitHub, label: l10n.N("GitHub"), verify: verifyGitHubProvider, parse: parseGitHubProvider},
		builtinProvider{name: WebhookProviderCodeup, label: l10n.N("Codeup"), verify: verifyCodeupProvider, parse: parseCodeupProvider},
		builtinProvider{name: WebhookProviderGeneric, label: l10n.N("Generic"), verify: verifyGenericProvider, parse: parseGenericProvider},
	} {
		r.providers[p.Name()] = p
	}
	return r
}

func (r *webhookRegistry) resetToBuiltins() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.providers = newWebhookRegistry().providers
}

type builtinProvider struct {
	name, label string
	verify      func(secret string, req webhook.Request) (string, bool)
	parse       func(platform string, req webhook.Request) (webhook.Event, bool, string, error)
}

func (p builtinProvider) Name() string  { return p.name }
func (p builtinProvider) Label() string { return p.label }
func (p builtinProvider) Verify(secret string, req webhook.Request) (string, bool) {
	return p.verify(secret, req)
}
func (p builtinProvider) Parse(platform string, req webhook.Request) (webhook.Event, bool, string, error) {
	return p.parse(platform, req)
}

func validWebhookProviderName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

func safeProviderName(p webhook.Provider) (name string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%w: Name panicked", ErrWebhookProviderFailed)
		}
	}()
	return p.Name(), nil
}

func safeProviderLabel(p webhook.Provider) (label string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%w: Label panicked", ErrWebhookProviderFailed)
		}
	}()
	return p.Label(), nil
}

// RegisterWebhookProvider adds a process-wide webhook provider. Built-in
// names (git, github, codeup and generic) are reserved.
func RegisterWebhookProvider(p webhook.Provider) error {
	if p == nil {
		return errors.New("webhook provider is nil")
	}
	name, err := safeProviderName(p)
	if err != nil {
		return err
	}
	if name == "" {
		return errors.New("webhook provider needs a name")
	}
	if !validWebhookProviderName(name) {
		return fmt.Errorf("webhook provider name %q must use lowercase letters, digits and dashes", name)
	}
	if slices.Contains(builtinWebhookProviders, name) {
		return fmt.Errorf("%w: %q", ErrWebhookProviderReserved, name)
	}
	r := webhookProviders
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.providers[name]; ok {
		return fmt.Errorf("webhook provider %q is already registered", name)
	}
	r.providers[name] = p
	return nil
}

// LookupWebhookProvider returns the registered provider named name.
func LookupWebhookProvider(name string) (webhook.Provider, bool) {
	webhookProviders.mu.RLock()
	defer webhookProviders.mu.RUnlock()
	p, ok := webhookProviders.providers[name]
	return p, ok
}

// WebhookProviderNames are the provider choices: the built-in four first,
// then extension providers sorted by name.
func WebhookProviderNames() []string {
	webhookProviders.mu.RLock()
	defer webhookProviders.mu.RUnlock()
	out := slices.Clone(builtinWebhookProviders)
	var extra []string
	for name := range webhookProviders.providers {
		if !slices.Contains(builtinWebhookProviders, name) {
			extra = append(extra, name)
		}
	}
	slices.Sort(extra)
	return append(out, extra...)
}

// WebhookProviderLabel is the editor's label for a provider (an English l10n
// key; call l10n.T on it). Guarded against a provider that panics.
func WebhookProviderLabel(name string) (string, bool) {
	p, ok := LookupWebhookProvider(name)
	if !ok {
		return "", false
	}
	label, err := safeProviderLabel(p)
	if err != nil {
		return "", false
	}
	return label, true
}

// ValidWebhookProvider reports whether name is a registered provider.
func ValidWebhookProvider(name string) bool {
	_, ok := LookupWebhookProvider(name)
	return ok
}

func verifyGitWebhook(secret string, req webhook.Request) (string, bool) {
	h := req.Headers
	if h.Get("X-Hub-Signature-256") != "" || h.Get("X-GitHub-Event") != "" {
		return WebhookProviderGitHub, verifyGitHubHMAC(secret, h.Get("X-Hub-Signature-256"), req.Body)
	}
	if h.Get("Codeup-Event") != "" || h.Get("X-Codeup-Token") != "" {
		return WebhookProviderCodeup, sha256Equal(h.Get("X-Codeup-Token"), secret)
	}
	return "", false
}

func verifyGitHubProvider(secret string, req webhook.Request) (string, bool) {
	return WebhookProviderGitHub, verifyGitHubHMAC(secret, req.Headers.Get("X-Hub-Signature-256"), req.Body)
}

func verifyCodeupProvider(secret string, req webhook.Request) (string, bool) {
	return WebhookProviderCodeup, sha256Equal(req.Headers.Get("X-Codeup-Token"), secret)
}

func verifyGenericProvider(secret string, req webhook.Request) (string, bool) {
	h := req.Headers
	if sig := h.Get("X-Hub-Signature-256"); sig != "" {
		return WebhookProviderGeneric, verifyGitHubHMAC(secret, sig, req.Body)
	}
	if tok := strings.TrimSpace(h.Get("X-Webhook-Secret")); tok != "" {
		return WebhookProviderGeneric, sha256Equal(tok, secret)
	}
	auth := strings.TrimSpace(h.Get("Authorization"))
	if len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
		return WebhookProviderGeneric, sha256Equal(strings.TrimSpace(auth[7:]), secret)
	}
	if tok := strings.TrimSpace(req.Query.Get("secret")); tok != "" {
		return WebhookProviderGeneric, sha256Equal(tok, secret)
	}
	return WebhookProviderGeneric, false
}

func parseGitProvider(platform string, req webhook.Request) (webhook.Event, bool, string, error) {
	switch platform {
	case WebhookProviderGitHub:
		return parseGitHubProvider(platform, req)
	case WebhookProviderCodeup:
		return parseCodeupProvider(platform, req)
	}
	return webhook.Event{}, false, "", fmt.Errorf("unsupported webhook platform %q", platform)
}

func parseGitHubProvider(_ string, req webhook.Request) (webhook.Event, bool, string, error) {
	ev, relevant, reason, err := parseGitHubWebhook(req.Headers, req.Body)
	return toWebhookEvent(ev), relevant, reason, err
}

func parseCodeupProvider(_ string, req webhook.Request) (webhook.Event, bool, string, error) {
	ev, relevant, reason, err := parseCodeupWebhook(req.Headers, req.Body)
	return toWebhookEvent(ev), relevant, reason, err
}

func parseGenericProvider(_ string, req webhook.Request) (webhook.Event, bool, string, error) {
	ev, relevant, reason, err := parseGenericWebhook(req.Headers, req.Body)
	return toWebhookEvent(ev), relevant, reason, err
}

func toWebhookEvent(ev WebhookEvent) webhook.Event {
	return webhook.Event{
		Platform: ev.Platform, EventType: ev.EventType, Action: ev.Action,
		Repo: ev.Repo, RepoName: ev.RepoName, PRNumber: ev.PRNumber,
		Title: ev.Title, Author: ev.Author, SourceBranch: ev.SourceBranch, TargetBranch: ev.TargetBranch,
		HeadSHA: ev.HeadSHA, URL: ev.URL, CommentBody: ev.CommentBody, RawPayload: ev.RawPayload,
		PRKey: ev.PRKey, EventKey: ev.EventKey, Summary: ev.Summary,
		RepoURL: ev.RepoURL, Labels: ev.Labels, ChangedPaths: ev.ChangedPaths,
	}
}

func fromWebhookEvent(ev webhook.Event) WebhookEvent {
	return WebhookEvent{
		Platform: ev.Platform, EventType: ev.EventType, Action: ev.Action,
		Repo: ev.Repo, RepoName: ev.RepoName, PRNumber: ev.PRNumber,
		Title: ev.Title, Author: ev.Author, SourceBranch: ev.SourceBranch, TargetBranch: ev.TargetBranch,
		HeadSHA: ev.HeadSHA, URL: ev.URL, CommentBody: ev.CommentBody, RawPayload: ev.RawPayload,
		PRKey: ev.PRKey, EventKey: ev.EventKey, Summary: ev.Summary,
		RepoURL: ev.RepoURL, Labels: ev.Labels, ChangedPaths: ev.ChangedPaths,
	}
}

func safeProviderVerify(p webhook.Provider, secret string, req webhook.Request) (platform string, ok bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			platform, ok, err = "", false, ErrWebhookProviderFailed
		}
	}()
	platform, ok = p.Verify(secret, req)
	return platform, ok, nil
}

func safeProviderParse(p webhook.Provider, platform string, req webhook.Request) (ev webhook.Event, relevant bool, reason string, err error) {
	defer func() {
		if r := recover(); r != nil {
			ev, relevant, reason, err = webhook.Event{}, false, "", ErrWebhookProviderFailed
		}
	}()
	ev, relevant, reason, err = p.Parse(platform, req)
	return ev, relevant, reason, err
}

// VerifyWebhookChecked checks a request against provider's secret. An
// unknown provider returns ErrUnknownWebhookProvider; a panicking provider
// returns ErrWebhookProviderFailed.
func VerifyWebhookChecked(provider, secret string, headers http.Header, query url.Values, body []byte) (platform string, ok bool, err error) {
	if provider == "" {
		provider = WebhookProviderGit
	}
	p, found := LookupWebhookProvider(provider)
	if !found {
		return "", false, ErrUnknownWebhookProvider
	}
	if secret == "" {
		return "", false, nil
	}
	return safeProviderVerify(p, secret, webhook.Request{Headers: headers, Query: query, Body: body})
}

// VerifyWebhook checks a request's signature or secret token against secret
// for provider and returns the detected concrete platform. Unknown providers
// and panics answer false; use VerifyWebhookChecked to tell why.
func VerifyWebhook(provider, secret string, headers http.Header, query url.Values, body []byte) (string, bool) {
	platform, ok, _ := VerifyWebhookChecked(provider, secret, headers, query, body)
	return platform, ok
}

// ParseWebhookEventFor normalizes a verified request for provider. It
// returns ErrUnknownWebhookProvider when provider is not registered and
// ErrWebhookProviderFailed when the provider panics.
func ParseWebhookEventFor(provider, platform string, headers http.Header, query url.Values, body []byte) (ev WebhookEvent, relevant bool, ignoreReason string, err error) {
	if provider == "" {
		provider = WebhookProviderGit
	}
	p, ok := LookupWebhookProvider(provider)
	if !ok {
		return WebhookEvent{}, false, "", ErrUnknownWebhookProvider
	}
	wev, relevant, ignoreReason, err := safeProviderParse(p, platform, webhook.Request{Headers: headers, Query: query, Body: body})
	if err != nil {
		return WebhookEvent{}, false, "", err
	}
	if !relevant {
		return WebhookEvent{}, false, ignoreReason, nil
	}
	ev = fromWebhookEvent(wev)
	ev.Provider = provider
	return normalizeEvent(ev), true, ignoreReason, nil
}

// BodyHash is the SHA-256 of an inbound body, as the recent-body dedupe
// key. It imports only crypto/sha256 so the Scheduler and tests agree.
func BodyHash(body []byte) string {
	sum := sha256.Sum256(body)
	return fmt.Sprintf("%x", sum[:])
}

package automations

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"
)

// TargetMode values for Automation.TargetMode.
const (
	// TargetModeSession is the default: deliver into TargetSessionID or
	// start a new session per event.
	TargetModeSession = "session"
	// TargetModeRoute marks a repository router: one webhook URL routes
	// events to the owning Workstream or a fallback target.
	TargetModeRoute = "route"
)

// MissingOwnerDrop drops events whose PR owner is missing or archived
// instead of notifying the Workstream orchestrator.
const RouteMissingOwnerDrop = "drop"

// Bounds for repository router configuration.
const (
	MaxRouteTitleRegexRunes   = 512
	MaxRouteBranchPrefixRunes = 255
	MaxRouteRuleIDRunes       = 64
	MaxRouteTargetIDRunes     = 200
	MaxRoutePathPrefixes      = 200
	MaxRouteRuleLabels        = 50
	MaxRouteRepoFieldRunes    = 300
	MaxRoutePathPrefixesBytes = 16 << 10
)

// Machine-readable route reasons recorded on delivery audit records.
const (
	RouteReasonPROwner                       = "pr_owner"
	RouteReasonBranchOwner                   = "branch_owner"
	RouteReasonOwnedBranchShared             = "owned_branch_shared"
	RouteReasonAmbiguousPROwner              = "ambiguous_pr_owner"
	RouteReasonAmbiguousBranchOwner          = "ambiguous_branch_owner"
	RouteReasonAmbiguousBranchSameWorkstream = "ambiguous_branch_same_workstream"
	RouteReasonNotOwned                      = "not_owned"
	RouteReasonWorkstreamArchived            = "workstream_archived"
	RouteReasonOwnershipUnavailable          = "ownership_unavailable"
	RouteReasonNoMatchingWorkstream          = "no_matching_workstream"
	RouteReasonUnhandledEvent                = "unhandled_event"
	RouteReasonRepoUnknown                   = "repo_unknown"
	RouteReasonRepoMismatch                  = "repo_mismatch"
	RouteReasonTargetUnavailable             = "target_unavailable"
	RouteReasonTargetCoolingDown             = "target_cooling_down"
	RouteReasonOwnerMissing                  = "owner_missing"
	RouteReasonOwnerAgentArchived            = "owner_agent_archived"
	RouteReasonLifecycleNotice               = "lifecycle_notice"
	RouteReasonLifecycleWake                 = "lifecycle_wake"
	RouteReasonRouteInvalid                  = "route_invalid"
	RouteReasonPayloadFilter                 = "payload_filter"
	RouteReasonFallbackRulePrefix            = "fallback_rule:"
)

// RepoRef identifies a repository by provider-native key and/or normalized
// host/path URL slug. RepoName alone never identifies a repository.
type RepoRef struct {
	Platform  string `json:"platform,omitempty"`
	NativeKey string `json:"nativeKey,omitempty"`
	URLSlug   string `json:"urlSlug,omitempty"`
	Host      string `json:"host,omitempty"`
}

// RouteConfig is one repository router's configuration, stored in the
// Automation's route.json sidecar.
type RouteConfig struct {
	Repo             RepoRef             `json:"repo"`
	LifecycleMode    string              `json:"lifecycleMode,omitempty"`
	MissingOwnerMode string              `json:"missingOwnerMode,omitempty"`
	Fallback         []RouteFallbackRule `json:"fallback,omitempty"`
}

// RouteFallbackRule routes otherwise unowned events to an active
// Workstream orchestrator or read-only listener. Every field set is a
// condition and all set conditions must hold (AND).
type RouteFallbackRule struct {
	ID             string   `json:"id"`
	BranchPrefix   string   `json:"branchPrefix,omitempty"`
	Labels         []string `json:"labels,omitempty"`
	TitleRegex     string   `json:"titleRegex,omitempty"`
	PathPrefixes   []string `json:"pathPrefixes,omitempty"`
	WorkstreamID   string   `json:"workstreamId"`
	AgentSessionID string   `json:"agentSessionId,omitempty"`
	Mode           string   `json:"mode,omitempty"`
}

// NormalizeRepoRef lowercases and trims a repository identity, and parses a
// repository URL or git remote into its normalized host/path slug.
func NormalizeRepoRef(r RepoRef) RepoRef {
	r.Platform = strings.ToLower(strings.TrimSpace(r.Platform))
	r.Host = strings.ToLower(strings.TrimSpace(r.Host))
	if slug, locHost, ok := repoLocation(r.URLSlug); ok {
		r.URLSlug = slug
		if r.Host == "" {
			r.Host = locHost
		}
	} else {
		r.URLSlug = strings.ToLower(strings.Trim(strings.TrimSpace(r.URLSlug), "/"))
	}
	if raw := strings.TrimSpace(r.NativeKey); raw != "" {
		if slug, locHost, ok := repoLocation(raw); ok {
			if r.URLSlug == "" {
				r.URLSlug = slug
				if r.Host == "" {
					r.Host = locHost
				}
			} else if r.Host == "" {
				r.Host = locHost
			}
			r.NativeKey = ""
		} else {
			r.NativeKey = strings.ToLower(strings.Trim(trimGitSuffix(raw), "/"))
		}
	}
	if r.Host == "" && r.URLSlug != "" {
		if host, _, ok := strings.Cut(r.URLSlug, "/"); ok && host != "" {
			r.Host = host
		}
	}
	return r
}

// repoLocation parses a repository URL or scp-like remote into a normalized
// host/path slug.
func repoLocation(raw string) (slug, host string, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", false
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" {
			return "", "", false
		}
		host = strings.ToLower(strings.TrimSpace(u.Hostname()))
		p := trimGitSuffix(strings.Trim(u.Path, "/"))
		if host == "" || p == "" {
			return "", "", false
		}
		return host + "/" + strings.ToLower(p), host, true
	}
	colon := strings.IndexByte(raw, ':')
	if colon <= 0 {
		return "", "", false
	}
	hostPart := raw[:colon]
	if at := strings.LastIndexByte(hostPart, '@'); at >= 0 {
		hostPart = hostPart[at+1:]
	}
	host = strings.ToLower(strings.TrimSpace(hostPart))
	p := strings.TrimSpace(raw[colon+1:])
	p = trimGitSuffix(strings.Trim(strings.ReplaceAll(p, "\\", "/"), "/"))
	if host == "" || p == "" || strings.ContainsAny(host, "/\\") {
		return "", "", false
	}
	return host + "/" + strings.ToLower(p), host, true
}

func trimGitSuffix(p string) string {
	p = strings.TrimRight(p, "/")
	if len(p) >= 4 && strings.EqualFold(p[len(p)-4:], ".git") {
		p = strings.TrimSuffix(p[:len(p)-4], "/")
	}
	return p
}

// RepoRefsMatch reports whether two RepoRefs identify the same repository
// using strong identities only: same-platform native keys, exact normalized
// URL slugs, or a slash-form native key matching a URL slug's repository
// path with a compatible known host and platform.
func RepoRefsMatch(a, b RepoRef) bool {
	a = NormalizeRepoRef(a)
	b = NormalizeRepoRef(b)
	if a.Platform != "" && b.Platform != "" && a.Platform != b.Platform {
		return false
	}
	if a.Host != "" && b.Host != "" && a.Host != b.Host {
		return false
	}
	if a.NativeKey != "" && b.NativeKey != "" {
		return a.NativeKey == b.NativeKey
	}
	if a.URLSlug != "" && b.URLSlug != "" {
		return a.URLSlug == b.URLSlug
	}
	if a.NativeKey != "" && b.URLSlug != "" && repoNativeKeyMatchesSlug(a, b) {
		return true
	}
	if b.NativeKey != "" && a.URLSlug != "" && repoNativeKeyMatchesSlug(b, a) {
		return true
	}
	return false
}

func repoNativeKeyMatchesSlug(native, slug RepoRef) bool {
	if native.NativeKey == "" || slug.URLSlug == "" || slug.NativeKey != "" {
		return false
	}
	if !strings.Contains(native.NativeKey, "/") || strings.HasPrefix(native.NativeKey, "/") {
		return false
	}
	if native.Platform != "" && slug.Platform != "" && native.Platform != slug.Platform {
		return false
	}
	if native.Host == "" || slug.Host == "" || native.Host != slug.Host {
		return false
	}
	_, repoPath, ok := strings.Cut(slug.URLSlug, "/")
	return ok && repoPath != "" && repoPath == native.NativeKey
}

// IsRoute reports whether a is a repository router.
func (a Automation) IsRoute() bool { return a.TargetMode == TargetModeRoute }

func (r *RouteConfig) clone() *RouteConfig {
	if r == nil {
		return nil
	}
	cp := *r
	if r.Fallback != nil {
		cp.Fallback = make([]RouteFallbackRule, len(r.Fallback))
		for i, rule := range r.Fallback {
			cp.Fallback[i] = rule
			cp.Fallback[i].Labels = append([]string(nil), rule.Labels...)
			cp.Fallback[i].PathPrefixes = append([]string(nil), rule.PathPrefixes...)
		}
	}
	return &cp
}

// CleanRouteConfig normalizes a route configuration without hiding values
// that validation must reject.
func CleanRouteConfig(r *RouteConfig) *RouteConfig {
	if r == nil {
		return nil
	}
	cp := r.clone()
	cp.Repo = NormalizeRepoRef(cp.Repo)
	cp.LifecycleMode = strings.ToLower(strings.TrimSpace(cp.LifecycleMode))
	cp.MissingOwnerMode = strings.ToLower(strings.TrimSpace(cp.MissingOwnerMode))
	if len(cp.Fallback) == 0 {
		cp.Fallback = nil
		return cp
	}
	for i := range cp.Fallback {
		rule := &cp.Fallback[i]
		rule.ID = strings.TrimSpace(rule.ID)
		rule.BranchPrefix = strings.TrimSpace(rule.BranchPrefix)
		rule.TitleRegex = strings.TrimSpace(rule.TitleRegex)
		rule.WorkstreamID = strings.TrimSpace(rule.WorkstreamID)
		rule.AgentSessionID = strings.TrimSpace(rule.AgentSessionID)
		rule.Mode = strings.ToLower(strings.TrimSpace(rule.Mode))
		rule.Labels = cleanRouteLabels(rule.Labels)
		rule.PathPrefixes = cleanRoutePathPrefixes(rule.PathPrefixes)
	}
	// Give unnamed rules stable ids, skipping ids explicit rules already use.
	used := map[string]bool{}
	for _, rule := range cp.Fallback {
		if rule.ID != "" {
			used[rule.ID] = true
		}
	}
	next := 1
	for i := range cp.Fallback {
		if cp.Fallback[i].ID != "" {
			continue
		}
		for {
			cand := fmt.Sprintf("r%d", next)
			next++
			if !used[cand] {
				cp.Fallback[i].ID = cand
				used[cand] = true
				break
			}
		}
	}
	return cp
}

func cleanRouteLabels(labels []string) []string {
	if len(labels) == 0 {
		return nil
	}
	out := make([]string, 0, len(labels))
	seen := map[string]bool{}
	for _, raw := range labels {
		s := strings.ToLower(strings.TrimSpace(raw))
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func cleanRoutePathPrefixes(paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	out := make([]string, 0, len(paths))
	seen := map[string]bool{}
	for _, raw := range paths {
		s := strings.ReplaceAll(raw, "\\", "/")
		s = strings.TrimSpace(s)
		for strings.HasPrefix(s, "./") {
			s = strings.TrimPrefix(s, "./")
		}
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ValidateRouteConfig is why route cannot be saved, an *InvalidError, or nil.
func ValidateRouteConfig(route RouteConfig) error {
	repo := NormalizeRepoRef(route.Repo)
	for _, field := range []string{repo.Platform, repo.NativeKey, repo.URLSlug, repo.Host} {
		if utf8.RuneCountInString(field) > MaxRouteRepoFieldRunes || hasControlRune(field) || strings.ContainsAny(field, " \t") {
			return invalid("route repository is not valid")
		}
	}
	if repo.URLSlug != "" {
		slugHost, ok := validRouteRepoSlug(repo.URLSlug)
		if !ok {
			return invalid("route repository URL must be a valid host/path")
		}
		if repo.Host != "" && !strings.EqualFold(repo.Host, slugHost) {
			return invalid("route repository host does not match its URL")
		}
		if repo.NativeKey != "" && strings.Contains(repo.NativeKey, "/") {
			_, path, _ := strings.Cut(repo.URLSlug, "/")
			if path != repo.NativeKey {
				return invalid("route repository native key does not match its URL")
			}
		}
	} else {
		if repo.NativeKey == "" {
			return invalid("a repository router needs a repository")
		}
		if strings.Contains(repo.NativeKey, "://") || strings.ContainsAny(repo.NativeKey, "@\\") {
			return invalid("route repository native key is not valid")
		}
		if routeNumericNativeKey(repo.NativeKey) {
			return invalid("route repository with a numeric native key needs a URL")
		}
		if repo.Host == "" {
			return invalid("route repository needs a host")
		}
		if !validRouteHost(repo.Host) {
			return invalid("route repository host is not valid")
		}
	}
	switch route.LifecycleMode {
	case "", DeliveryModeNotice, DeliveryModeWake:
	default:
		return invalid("lifecycleMode %q is not notice or wake", route.LifecycleMode)
	}
	switch route.MissingOwnerMode {
	case "", DeliveryModeNotice, DeliveryModeWake, RouteMissingOwnerDrop:
	default:
		return invalid("missingOwnerMode %q is not notice, wake or drop", route.MissingOwnerMode)
	}
	if len(route.Fallback) > MaxFallbackRules {
		return invalid("a repository router allows at most %d fallback rules", MaxFallbackRules)
	}
	ids := map[string]bool{}
	for i, rule := range route.Fallback {
		id := rule.ID
		if id == "" {
			return invalid("fallback rule %d needs an id", i+1)
		}
		if utf8.RuneCountInString(id) > MaxRouteRuleIDRunes || !validRouteRuleID(id) {
			return invalid("fallback rule id %q must use letters, digits, dot, dash or underscore", id)
		}
		if ids[id] {
			return invalid("fallback rule id %q is duplicated", id)
		}
		ids[id] = true
		if rule.WorkstreamID == "" || utf8.RuneCountInString(rule.WorkstreamID) > MaxRouteTargetIDRunes || hasControlRune(rule.WorkstreamID) {
			return invalid("fallback rule %s needs a Workstream", id)
		}
		if utf8.RuneCountInString(rule.AgentSessionID) > MaxRouteTargetIDRunes || hasControlRune(rule.AgentSessionID) {
			return invalid("fallback rule %s has an invalid agent session", id)
		}
		switch rule.Mode {
		case "", DeliveryModeNotice, DeliveryModeWake:
		default:
			return invalid("fallback rule %s mode %q is not notice or wake", id, rule.Mode)
		}
		if !rule.HasCondition() {
			return invalid("fallback rule %s needs at least one condition", id)
		}
		if utf8.RuneCountInString(rule.BranchPrefix) > MaxRouteBranchPrefixRunes || hasControlRune(rule.BranchPrefix) {
			return invalid("fallback rule %s branchPrefix is not valid", id)
		}
		if len(rule.Labels) > MaxRouteRuleLabels {
			return invalid("fallback rule %s allows at most %d labels", id, MaxRouteRuleLabels)
		}
		for _, label := range rule.Labels {
			if label == "" || utf8.RuneCountInString(label) > MaxWebhookLabelRunes || hasControlRune(label) {
				return invalid("fallback rule %s has an invalid label", id)
			}
		}
		if rule.TitleRegex != "" {
			if utf8.RuneCountInString(rule.TitleRegex) > MaxRouteTitleRegexRunes {
				return invalid("fallback rule %s titleRegex is longer than %d characters", id, MaxRouteTitleRegexRunes)
			}
			if _, err := regexp.Compile(rule.TitleRegex); err != nil {
				return invalid("fallback rule %s titleRegex is not a valid regular expression: %v", id, err)
			}
		}
		if len(rule.PathPrefixes) > MaxRoutePathPrefixes {
			return invalid("fallback rule %s allows at most %d path prefixes", id, MaxRoutePathPrefixes)
		}
		total := 0
		for _, prefix := range rule.PathPrefixes {
			if prefix == "" || utf8.RuneCountInString(prefix) > MaxWebhookChangedPathRunes || hasControlRune(prefix) {
				return invalid("fallback rule %s has an invalid path prefix", id)
			}
			total += len(prefix)
		}
		if total > MaxRoutePathPrefixesBytes {
			return invalid("fallback rule %s path prefixes are too long", id)
		}
	}
	return nil
}

func hasControlRune(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

func routeNumericNativeKey(key string) bool {
	if key == "" {
		return false
	}
	for _, r := range key {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// validRouteRepoSlug reports whether slug is a normalized host/path with a
// valid host and at least one non-empty repository path segment.
func validRouteRepoSlug(slug string) (host string, ok bool) {
	if slug == "" || strings.Contains(slug, "://") || strings.ContainsAny(slug, " @\\") {
		return "", false
	}
	parts := strings.Split(slug, "/")
	if len(parts) < 2 {
		return "", false
	}
	host = strings.ToLower(parts[0])
	if !validRouteHost(host) {
		return "", false
	}
	for _, part := range parts[1:] {
		if part == "" || part == "." || part == ".." {
			return "", false
		}
	}
	return host, true
}

// validRouteHost requires a real DNS-style host (or localhost), so a bare
// owner/repo slug is never mistaken for host/path.
func validRouteHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" || len(host) > 253 {
		return false
	}
	if host == "localhost" {
		return true
	}
	if !strings.Contains(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

func validRouteRuleID(id string) bool {
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return id != ""
}

// HasCondition reports whether the rule has at least one matching condition.
func (r RouteFallbackRule) HasCondition() bool {
	return r.BranchPrefix != "" || len(r.Labels) > 0 || r.TitleRegex != "" || len(r.PathPrefixes) > 0
}

// Matches reports whether ev satisfies every condition set on the rule. It
// compiles TitleRegex on each call; callers resolving many events should
// compile once and use MatchesWith.
func (r RouteFallbackRule) Matches(ev WebhookEvent) bool {
	var re *regexp.Regexp
	if r.TitleRegex != "" {
		compiled, err := regexp.Compile(r.TitleRegex)
		if err != nil {
			return false
		}
		re = compiled
	}
	return r.MatchesWith(ev, re)
}

// MatchesWith is Matches with an already compiled TitleRegex.
func (r RouteFallbackRule) MatchesWith(ev WebhookEvent, titleRe *regexp.Regexp) bool {
	if !r.HasCondition() {
		return false
	}
	if r.BranchPrefix != "" && !strings.HasPrefix(ev.SourceBranch, r.BranchPrefix) {
		return false
	}
	if len(r.Labels) > 0 {
		matched := false
		for _, want := range r.Labels {
			want = strings.ToLower(strings.TrimSpace(want))
			if want == "" {
				continue
			}
			for _, got := range ev.Labels {
				if strings.ToLower(strings.TrimSpace(got)) == want {
					matched = true
					break
				}
			}
			if matched {
				break
			}
		}
		if !matched {
			return false
		}
	}
	if r.TitleRegex != "" {
		if titleRe == nil {
			return false
		}
		title := cutRunes(oneLine(ev.Title), 500)
		if !titleRe.MatchString(title) {
			return false
		}
	}
	if len(r.PathPrefixes) > 0 {
		if len(ev.ChangedPaths) == 0 {
			return false
		}
		matched := false
		for _, path := range ev.ChangedPaths {
			path = strings.ReplaceAll(path, "\\", "/")
			for strings.HasPrefix(path, "./") {
				path = strings.TrimPrefix(path, "./")
			}
			for _, prefix := range r.PathPrefixes {
				if prefix != "" && strings.HasPrefix(path, prefix) {
					matched = true
					break
				}
			}
			if matched {
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

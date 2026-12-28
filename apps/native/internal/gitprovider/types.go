// Package gitprovider recognizes Git hosting services and normalizes pull
// request lookups into one model (ADR 0044).
//
// GitHub and GitLab keep using the Daemon's pull request lookups and the
// local gh fallback. Codeup is read directly from Yunxiao's OpenAPI on the
// Host, because the Daemon does not support it. Every provider is read-only.
package gitprovider

import (
	"context"
	"strings"
	"time"
)

// ProviderID names a Git hosting service.
type ProviderID string

const (
	// Unknown is a service Droi cannot look up: its links show as Link only.
	Unknown ProviderID = ""
	GitHub  ProviderID = "github"
	GitLab  ProviderID = "gitlab"
	Codeup  ProviderID = "codeup"
)

// State is a pull request's normalized state. StateUnknown is never shown
// as Open.
type State string

const (
	StateUnknown     State = ""
	StateOpen        State = "open"
	StateDraft       State = "draft"
	StateMerged      State = "merged"
	StateClosed      State = "closed"
	StateUnavailable State = "unavailable"
	// StateNone means the provider found no pull request for the query.
	StateNone State = "none"
)

// Reason says why a lookup has no state. ReasonNone means it succeeded.
type Reason string

const (
	ReasonNone              Reason = ""
	ReasonNotConnected      Reason = "not_connected"
	ReasonUnsupportedRemote Reason = "unsupported_remote"
	ReasonAuthFailed        Reason = "auth_failed"
	ReasonForbidden         Reason = "forbidden"
	ReasonNotFound          Reason = "not_found"
	ReasonRateLimited       Reason = "rate_limited"
	ReasonTimeout           Reason = "timeout"
	ReasonLookupFailed      Reason = "lookup_failed"
)

// Checks is the aggregate state of a pull request's checks.
type Checks string

const (
	ChecksUnknown Checks = ""
	ChecksPass    Checks = "pass"
	ChecksFail    Checks = "fail"
	ChecksPending Checks = "pending"
)

// Review is the aggregate review decision.
type Review string

const (
	ReviewUnknown          Review = ""
	ReviewApproved         Review = "approved"
	ReviewChangesRequested Review = "changes_requested"
	ReviewRequired         Review = "review_required"
)

// Conflict is the merge conflict check.
type Conflict string

const (
	ConflictUnknown     Conflict = ""
	ConflictClean       Conflict = "clean"
	ConflictConflicting Conflict = "conflicting"
)

// Ref identifies one pull request.
type Ref struct {
	Provider ProviderID
	// Host is the web host, lowercased, with its port when one is present.
	Host   string
	Repo   string
	Number int
	URL    string
}

// RepoSlug is host/repo, the form Git remotes normalize to.
func (r Ref) RepoSlug() string {
	if r.Host == "" || r.Repo == "" {
		return ""
	}
	return strings.ToLower(r.Host + "/" + r.Repo)
}

// RepoShort is the repository name without its host or groups.
func (r Ref) RepoShort() string {
	if r.Repo == "" {
		return ""
	}
	if i := strings.LastIndexByte(r.Repo, '/'); i >= 0 && i+1 < len(r.Repo) {
		return r.Repo[i+1:]
	}
	return r.Repo
}

// Key uniquely identifies a pull request across lookups and notifications.
func (r Ref) Key() string {
	p := string(r.Provider)
	if p == "" {
		p = "unknown"
	}
	return p + ":" + r.RepoSlug() + "#" + itoa(r.Number)
}

// Query asks for one pull request, by URL or by branch in a repository.
type Query struct {
	// Ref is set for a URL lookup.
	Ref *Ref
	// Branch, Host and Repo are set for a branch lookup.
	Branch   string
	Host     string
	Repo     string
	Provider ProviderID
	// Dir is the checkout whose branch is looked up, when known.
	Dir string
}

// Snapshot is one provider's answer for a pull request. A field the
// provider did not return stays unknown, never a zero value that looks
// verified.
type Snapshot struct {
	Ref                Ref
	State              State
	Title              string
	Number             int
	URL                string
	Branch             string
	BaseBranch         string
	Checks             Checks
	Review             Review
	Conflict           Conflict
	UnresolvedComments *int
	Reason             Reason
	FetchedAt          time.Time
	Stale              bool
}

// Provider is one built-in Git service.
type Provider interface {
	ID() ProviderID
	// Name is the service's display name, such as "Codeup".
	Name() string
	// NumberPrefix is "#" for GitHub and "!" for GitLab and Codeup.
	NumberPrefix() string
	// Icon is the neutral icon name shown beside Name.
	Icon() string
	// ParseURL recognizes a pull request link on this service.
	ParseURL(raw string) (Ref, bool)
	// MatchHost reports whether host belongs to this service.
	MatchHost(host string) bool
	// Lookup queries the service.
	Lookup(ctx context.Context, q Query) (Snapshot, error)
}

// ProviderInfo is how a provider is shown in the UI.
type ProviderInfo struct {
	ID     ProviderID
	Name   string
	Prefix string
	Icon   string
}

// Info returns the display data for id. Unknown services get a neutral globe
// and no number prefix.
func Info(id ProviderID) ProviderInfo {
	switch id {
	case GitHub:
		return ProviderInfo{ID: GitHub, Name: "GitHub", Prefix: "#", Icon: "git-branch"}
	case GitLab:
		return ProviderInfo{ID: GitLab, Name: "GitLab", Prefix: "!", Icon: "git-fork"}
	case Codeup:
		return ProviderInfo{ID: Codeup, Name: "Codeup", Prefix: "!", Icon: "cloud"}
	}
	return ProviderInfo{ID: Unknown, Name: "Unknown Git service", Prefix: "", Icon: "globe"}
}

// LookupFunc is a provider's lookup as a function, for tests and for the
// wrappers around existing Daemon and gh lookups.
type LookupFunc func(ctx context.Context, q Query) (Snapshot, error)

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

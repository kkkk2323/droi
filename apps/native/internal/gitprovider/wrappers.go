package gitprovider

import (
	"context"
	"strings"
)

// GitHubProvider and GitLabProvider wrap the Daemon's pull request lookup
// (and, for GitHub, the local gh fallback) behind the same Provider
// interface Codeup uses. Their lookups are supplied by the window, which
// keeps the existing batched Daemon call and gh cache.

type daemonProvider struct {
	id       ProviderID
	daemon   LookupFunc
	fallback LookupFunc
}

// NewGitHubProvider wraps a Daemon lookup and, optionally, the local gh
// fallback.
func NewGitHubProvider(daemon, gh LookupFunc) Provider {
	return &daemonProvider{id: GitHub, daemon: daemon, fallback: gh}
}

// NewGitLabProvider wraps a Daemon lookup; GitLab has no local fallback.
func NewGitLabProvider(daemon LookupFunc) Provider {
	return &daemonProvider{id: GitLab, daemon: daemon}
}

func (p *daemonProvider) ID() ProviderID       { return p.id }
func (p *daemonProvider) Name() string         { return Info(p.id).Name }
func (p *daemonProvider) NumberPrefix() string { return Info(p.id).Prefix }
func (p *daemonProvider) Icon() string         { return Info(p.id).Icon }

func (p *daemonProvider) MatchHost(host string) bool {
	if p.id == GitHub {
		return IsGitHubHost(host)
	}
	return IsGitLabHost(host)
}

func (p *daemonProvider) ParseURL(raw string) (Ref, bool) {
	ref, ok := ParseURL(raw)
	if !ok || ref.Provider != p.id {
		return Ref{}, false
	}
	return ref, true
}

func (p *daemonProvider) Lookup(ctx context.Context, q Query) (Snapshot, error) {
	if p.daemon == nil {
		return Snapshot{State: StateUnavailable, Reason: ReasonLookupFailed}, nil
	}
	snap, err := p.daemon(ctx, q)
	if err != nil {
		return snap, err
	}
	if p.fallback != nil && snap.State == StateUnavailable &&
		(snap.Reason == ReasonUnsupportedRemote || snap.Reason == ReasonRateLimited || snap.Reason == ReasonLookupFailed) {
		if fb, ferr := p.fallback(ctx, q); ferr == nil && fb.State != StateUnavailable && fb.State != StateUnknown {
			if fb.Ref.Host == "" {
				fb.Ref = snap.Ref
			}
			return fb, nil
		}
	}
	return snap, nil
}

// MapDaemonState maps the Daemon's pull request state strings into the
// unified model. Unknown values stay unknown.
func MapDaemonState(raw string) State {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "open":
		return StateOpen
	case "draft":
		return StateDraft
	case "merged":
		return StateMerged
	case "closed":
		return StateClosed
	case "none":
		return StateNone
	case "unavailable":
		return StateUnavailable
	}
	return StateUnknown
}

// MapGHMeta maps gh's check, review and mergeable values into the unified
// model. Anything gh did not know stays unknown.
func MapGHMeta(checks, review, mergeable string) (Checks, Review, Conflict) {
	c := ChecksUnknown
	switch strings.ToLower(strings.TrimSpace(checks)) {
	case "pass":
		c = ChecksPass
	case "fail":
		c = ChecksFail
	case "pending":
		c = ChecksPending
	}
	r := ReviewUnknown
	switch strings.ToUpper(strings.TrimSpace(review)) {
	case "APPROVED":
		r = ReviewApproved
	case "CHANGES_REQUESTED":
		r = ReviewChangesRequested
	case "REVIEW_REQUIRED":
		r = ReviewRequired
	}
	cf := ConflictUnknown
	switch strings.ToUpper(strings.TrimSpace(mergeable)) {
	case "CONFLICTING":
		cf = ConflictConflicting
	case "MERGEABLE":
		cf = ConflictClean
	}
	return c, r, cf
}

package app

import (
	"cmp"
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"

	"github.com/kkkk2323/droi/apps/native/internal/gitprovider"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

func prProviderOf(rawURL string) gitprovider.ProviderID {
	if ref, ok := gitprovider.ParseURL(rawURL); ok {
		return ref.Provider
	}
	return gitprovider.Unknown
}

func prNumberText(pr workstreamPR) string {
	if pr.Number <= 0 {
		return ""
	}
	info := gitprovider.Info(pr.Provider)
	if info.Prefix == "" {
		return ""
	}
	return info.Prefix + strconv.Itoa(pr.Number)
}

func prHostOf(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Host)
}

func prIsLinkOnly(pr workstreamPR) bool {
	return pr.Provider == gitprovider.Unknown || pr.Reason == gitprovider.ReasonUnsupportedRemote
}

func prReasonVisual(t *theme.Tokens, reason gitprovider.Reason) (icon string, color s.Color, label string) {
	switch reason {
	case gitprovider.ReasonNotConnected:
		return "cloud", t.MutedForeground, L("Not connected")
	case gitprovider.ReasonUnsupportedRemote:
		return "globe", t.MutedForeground, L("Link only")
	case gitprovider.ReasonAuthFailed:
		return "circle-x", t.DestructiveForeground, L("Sign in needed")
	case gitprovider.ReasonForbidden:
		return "circle-x", t.DestructiveForeground, L("No access")
	case gitprovider.ReasonNotFound:
		return "git-pull-request", t.MutedForeground, L("Not found")
	case gitprovider.ReasonRateLimited:
		return "clock", t.AttentionForeground, L("Rate limited")
	case gitprovider.ReasonTimeout:
		return "clock", t.AttentionForeground, L("Timed out")
	case gitprovider.ReasonLookupFailed:
		return "circle-x", t.DestructiveForeground, L("Lookup failed")
	}
	return "", s.Color{}, ""
}

// prVisualFor is the status icon, color and label of a pull request, using
// the provider's reason when the lookup has no state. Unknown services are
// link-only and never look open.
func prVisualFor(t *theme.Tokens, pr workstreamPR) (icon string, color s.Color, label string) {
	if pr.Provider == gitprovider.Unknown {
		return "globe", t.MutedForeground, L("Link only")
	}
	if pr.Reason != "" {
		if icon, color, label := prReasonVisual(t, pr.Reason); label != "" {
			return icon, color, label
		}
	}
	return prStatusVisual(t, pr.State)
}

func prFromGatewaySnapshot(s gateway.GitPRSnapshot, agents map[string]prAgentMeta) (workstreamPR, bool) {
	u := normalizePRURL(s.URL)
	if u == "" {
		return workstreamPR{}, false
	}
	pr := workstreamPR{
		URL:                u,
		Number:             s.Number,
		Title:              s.Title,
		State:              s.State,
		Branch:             s.Branch,
		Provider:           gitprovider.ProviderID(s.Provider),
		Checks:             gitprovider.Checks(s.Checks),
		Review:             gitprovider.Review(s.Review),
		Conflict:           gitprovider.Conflict(s.Conflict),
		UnresolvedComments: s.UnresolvedComments,
		Reason:             gitprovider.Reason(s.Reason),
		Stale:              s.Stale,
	}
	if pr.Number == 0 {
		pr.Number = prNumberFromURL(u)
	}
	if pr.Provider == "" {
		pr.Provider = prProviderOf(u)
	}
	if pr.State == "" {
		if pr.Reason != "" {
			pr.State = string(gitprovider.StateUnavailable)
		} else {
			pr.State = string(gitprovider.StateUnknown)
		}
	}
	for _, meta := range agents {
		if meta.branch != "" && meta.branch == pr.Branch {
			pr.SessionID = meta.tab
			pr.AgentTitle = meta.title
			break
		}
	}
	return pr, true
}

// loadCodeupPRs asks the Host's Gateway for the plan's Codeup lookups. A
// missing Gateway answers unavailable rather than pretending the PR is open.
func (a *App) loadCodeupPRs(ctx context.Context, plan prQueryPlan) []workstreamPR {
	if len(plan.codeup) == 0 {
		return nil
	}
	if a.cfg.Gateway == nil {
		var out []workstreamPR
		for _, q := range plan.codeup {
			if q.URL == "" {
				continue
			}
			if pr, ok := prFromGatewaySnapshot(gateway.GitPRSnapshot{
				Provider: "codeup", URL: q.URL, State: string(gitprovider.StateUnavailable),
				Reason: string(gitprovider.ReasonLookupFailed),
			}, plan.agents); ok {
				out = append(out, pr)
			}
		}
		return out
	}
	res, err := a.cfg.Gateway.GitPullRequests(ctx, gateway.GitPullRequestsRequest{Queries: plan.codeup})
	if err != nil {
		var out []workstreamPR
		for _, q := range plan.codeup {
			if q.URL == "" {
				continue
			}
			if pr, ok := prFromGatewaySnapshot(gateway.GitPRSnapshot{
				Provider: "codeup", URL: q.URL, State: string(gitprovider.StateUnavailable),
				Reason: string(gitprovider.ReasonLookupFailed),
			}, plan.agents); ok {
				out = append(out, pr)
			}
		}
		return out
	}
	var out []workstreamPR
	for i, snap := range res.Snapshots {
		pr, ok := prFromGatewaySnapshot(snap, plan.agents)
		if !ok {
			if i < len(plan.codeup) && plan.codeup[i].URL != "" {
				snap.URL = plan.codeup[i].URL
				pr, ok = prFromGatewaySnapshot(snap, plan.agents)
			}
		}
		if !ok {
			continue
		}
		// Attach a URL lookup to the agent or task that named it.
		if pr.SessionID == "" {
			for _, fb := range plan.fallback {
				if samePRURL(fb.URL, pr.URL) {
					pr.SessionID = fb.SessionID
					pr.AgentTitle = fb.AgentTitle
					if pr.Branch == "" {
						pr.Branch = fb.Branch
					}
					if pr.Title == "" {
						pr.Title = fb.Title
					}
					break
				}
			}
		}
		if pr.Branch == "" && i < len(plan.codeup) {
			pr.Branch = plan.codeup[i].Branch
		}
		out = append(out, pr)
	}
	return out
}

// prBadgeText combines the unified provider fields with the GitHub gh
// fallback: the provider's own answer wins when it has one.
func prBadgeText(t *theme.Tokens, pr workstreamPR, meta prGHMeta) (string, s.Color) {
	if pr.Conflict == gitprovider.ConflictConflicting {
		return L("Conflict"), t.DestructiveForeground
	}
	if pr.Review == gitprovider.ReviewChangesRequested {
		return L("Changes requested"), t.DestructiveForeground
	}
	switch pr.Checks {
	case gitprovider.ChecksFail:
		return L("Checks failed"), t.DestructiveForeground
	case gitprovider.ChecksPending:
		return L("Checks running"), t.AttentionForeground
	case gitprovider.ChecksPass:
		if pr.Review == gitprovider.ReviewApproved {
			return L("Ready"), t.Success
		}
		return L("Checks passed"), t.Success
	}
	if pr.Review == gitprovider.ReviewApproved {
		return L("Approved"), t.Success
	}
	return prGHBadgeText(t, meta)
}

func (a *App) refreshCodeupStatus() {
	// Settings and the PR panel read the Host's Git provider service directly
	// on this computer; a followed computer's Codeup settings stay there.
}

func prElapsedSince(raw string) time.Duration {
	if raw == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return 0
	}
	return time.Since(t)
}

// prMatchesReviewPR and prMatchesChecksPR use the provider's own answer
// when it has one, falling back to the GitHub gh metadata.
func prMatchesReviewPR(pr workstreamPR, meta prGHMeta, want string) bool {
	if pr.Review != "" {
		switch want {
		case "", prFilterAll:
			return true
		case "approved":
			return pr.Review == gitprovider.ReviewApproved
		case "changes":
			return pr.Review == gitprovider.ReviewChangesRequested
		case "pending":
			return pr.Review == gitprovider.ReviewRequired
		}
		return true
	}
	return prMatchesReview(meta, want)
}

func prMatchesChecksPR(pr workstreamPR, meta prGHMeta, want string) bool {
	if pr.Checks != "" {
		switch want {
		case "", prFilterAll:
			return true
		case "pass":
			return pr.Checks == gitprovider.ChecksPass
		case "pending":
			return pr.Checks == gitprovider.ChecksPending
		case "fail":
			return pr.Checks == gitprovider.ChecksFail
		}
		return true
	}
	return prMatchesChecks(meta, want)
}

func prProviderName(pr workstreamPR) string {
	if pr.Provider == gitprovider.Unknown {
		return L("Link only")
	}
	return gitprovider.Info(pr.Provider).Name
}

func prProviderIcon(pr workstreamPR) string {
	return gitprovider.Info(pr.Provider).Icon
}

func prRepoShortOf(pr workstreamPR) string {
	return prRepoShort(pr.URL)
}

func prNumberLabel(pr workstreamPR) string {
	if n := prNumberText(pr); n != "" {
		return n
	}
	return cmp.Or(L("PR"), prRepoShortOf(pr))
}

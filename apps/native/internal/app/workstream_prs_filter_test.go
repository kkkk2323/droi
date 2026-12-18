package app

import (
	"context"
	"testing"
	"time"

	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

func prFilterWorkstream() gateway.Workstream {
	ago := func(d time.Duration) string { return time.Now().UTC().Add(-d).Format(time.RFC3339) }
	w := paymentWorkstream()
	w.Agents = []gateway.WorkstreamAgent{
		{SessionID: "agent-1", Title: "gRPC endpoints", Branch: "feature/checkout-cache", CreatedAt: ago(3 * time.Hour), LastActivityAt: ago(1 * time.Minute)},
		{SessionID: "agent-2", Title: "Client switch", Branch: "chore/client-switch", CreatedAt: ago(1 * time.Hour), LastActivityAt: ago(2 * time.Hour)},
		{SessionID: "agent-3", Title: "Telemetry pipeline", Branch: "test/contract-suite", CreatedAt: ago(4 * time.Hour), LastActivityAt: ago(30 * time.Minute)},
		{SessionID: "agent-4", Title: "Legacy cleanup", Branch: "chore/legacy-cleanup", CreatedAt: ago(2 * time.Hour), LastActivityAt: ago(4 * time.Hour)},
	}
	return w
}

// prFilterHarness opens the PRs panel of a workstream with four PRs whose
// agents carry different created and last-active times, and whose checks and
// review decisions come from local gh.
func prFilterHarness(t *testing.T) *harness {
	t.Helper()
	fake := &fakeWorkstreams{list: []gateway.Workstream{prFilterWorkstream()}}
	h := workstreamsHarness(t, fake, nil)
	type rec struct {
		sid, branch, state, url, title string
		num                            float64
	}
	recs := []rec{
		{"agent-1", "feature/checkout-cache", "open", "https://github.com/acme/pay/pull/219", "Migrate gRPC endpoints", 219},
		{"agent-2", "chore/client-switch", "merged", "https://github.com/acme/pay/pull/210", "Switch client adapter", 210},
		{"agent-3", "test/contract-suite", "open", "https://github.com/acme/pay/pull/220", "Contract test suite", 220},
		{"agent-4", "chore/legacy-cleanup", "draft", "https://github.com/acme/pay/pull/205", "Clean up legacy adapters", 205},
	}
	h.a.workstreams.resolvePRs = func(_ context.Context, _ protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		var statuses []protocol.DaemonPullRequestStatusResult
		for _, r := range recs {
			sub, _ := protocol.NewDaemonPullRequestSubject(protocol.DaemonPullRequestSubjectBranch{
				Kind: protocol.DaemonPullRequestSubjectKindBranch, SessionID: r.sid,
			})
			state := protocol.DaemonPullRequestStateOpen
			switch r.state {
			case "merged":
				state = protocol.DaemonPullRequestStateMerged
			case "draft":
				state = protocol.DaemonPullRequestStateDraft
			}
			num := r.num
			statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
				Subject: sub,
				Branch:  r.branch,
				Record: &protocol.DaemonPullRequestRecord{
					State: state, URL: r.url, Title: r.title, Number: &num,
				},
			})
		}
		return &protocol.ResolvePullRequestStatusesResult{Statuses: statuses}, nil
	}
	h.a.workstreams.ghView = func(_ context.Context, q prGHQuery) (prGHMeta, error) {
		switch q.URL {
		case "https://github.com/acme/pay/pull/219":
			return prGHMeta{URL: q.URL, Number: 219, Title: "Migrate gRPC endpoints", State: "open", Branch: "feature/checkout-cache", Checks: "pass", Review: "APPROVED", Mergeable: "MERGEABLE"}, nil
		case "https://github.com/acme/pay/pull/220":
			return prGHMeta{URL: q.URL, Number: 220, Title: "Contract test suite", State: "open", Branch: "test/contract-suite", Checks: "pending", Review: "CHANGES_REQUESTED", Mergeable: "MERGEABLE"}, nil
		case "https://github.com/acme/pay/pull/205":
			return prGHMeta{URL: q.URL, Number: 205, Title: "Clean up legacy adapters", State: "draft", Branch: "chore/legacy-cleanup", Checks: "fail", Review: "REVIEW_REQUIRED", Mergeable: "UNKNOWN"}, nil
		default:
			return prGHMeta{}, nil
		}
	}
	h.openOrchestrator()
	h.click("PRs")
	h.until("pr rows", func() bool {
		return h.hasText("#219 Migrate gRPC endpoints") && h.hasText("#210 Switch client adapter") &&
			h.hasText("#220 Contract test suite") && h.hasText("#205 Clean up legacy adapters")
	})
	h.until("gh checks and review", func() bool {
		return h.hasText("Ready") && h.hasText("Changes requested") && h.hasText("Checks failed")
	})
	return h
}

func TestPRsPanelFiltersAndSorts(t *testing.T) {
	h := prFilterHarness(t)
	h.shot("workstream-p1-prs-filters")

	search := func(q string) {
		t.Helper()
		h.replaceText("Search pull requests", q)
		h.frame()
	}
	choose := func(trigger, item string) {
		t.Helper()
		h.click(trigger)
		h.frame()
		h.click(item)
		h.frame()
	}
	shows := func(labels ...string) bool {
		for _, l := range labels {
			if !h.hasText(l) {
				return false
			}
		}
		return true
	}
	only := func(want string) {
		t.Helper()
		all := []string{"#219 Migrate gRPC endpoints", "#210 Switch client adapter", "#220 Contract test suite", "#205 Clean up legacy adapters"}
		for _, l := range all {
			if l == want {
				if !h.hasText(l) {
					t.Fatalf("%q not shown: %q", l, h.tt.Texts())
				}
				continue
			}
			if h.hasText(l) {
				t.Fatalf("%q shown beside %q: %q", l, want, h.tt.Texts())
			}
		}
	}

	// Default order: updated, the agent that worked last first.
	if !h.above("#219 Migrate gRPC endpoints", "#220 Contract test suite") ||
		!h.above("#220 Contract test suite", "#210 Switch client adapter") ||
		!h.above("#210 Switch client adapter", "#205 Clean up legacy adapters") {
		t.Fatalf("updated order wrong: %q", h.tt.Texts())
	}

	// Created order follows when each agent started.
	choose("Sort pull requests", "Sort: Created")
	h.until("created order", func() bool {
		return h.above("#210 Switch client adapter", "#205 Clean up legacy adapters") &&
			h.above("#205 Clean up legacy adapters", "#219 Migrate gRPC endpoints") &&
			h.above("#219 Migrate gRPC endpoints", "#220 Contract test suite")
	})
	choose("Sort pull requests", "Sort: Updated")
	h.until("updated order again", func() bool {
		return h.above("#219 Migrate gRPC endpoints", "#220 Contract test suite")
	})

	// State filter.
	choose("State filter", "State: Merged")
	h.until("only the merged PR", func() bool { only("#210 Switch client adapter"); return true })
	if !h.finds("Clear filters") {
		t.Fatal("no Clear filters with a filter on")
	}
	h.click("Clear filters")
	h.until("all rows again", func() bool { return shows("#219", "#210", "#220", "#205") })

	// Review filter.
	choose("Review filter", "Review: Approved")
	h.until("only the approved PR", func() bool { only("#219 Migrate gRPC endpoints"); return true })
	h.click("Clear filters")
	h.until("all rows again", func() bool { return shows("#219", "#210", "#220", "#205") })
	choose("Review filter", "Review: Changes requested")
	h.until("only the changes-requested PR", func() bool { only("#220 Contract test suite"); return true })
	h.click("Clear filters")
	h.until("all rows again", func() bool { return shows("#219", "#210", "#220", "#205") })
	choose("Review filter", "Review: Pending")
	h.until("only the PR awaiting review", func() bool { only("#205 Clean up legacy adapters"); return true })
	h.click("Clear filters")
	h.until("all rows again", func() bool { return shows("#219", "#210", "#220", "#205") })

	// Checks filter.
	choose("Checks filter", "Checks: Passed")
	h.until("only the passing PR", func() bool { only("#219 Migrate gRPC endpoints"); return true })
	h.click("Clear filters")
	h.until("all rows again", func() bool { return shows("#219", "#210", "#220", "#205") })
	choose("Checks filter", "Checks: Running")
	h.until("only the running PR", func() bool { only("#220 Contract test suite"); return true })
	h.click("Clear filters")
	h.until("all rows again", func() bool { return shows("#219", "#210", "#220", "#205") })
	choose("Checks filter", "Checks: Failed")
	h.until("only the failed PR", func() bool { only("#205 Clean up legacy adapters"); return true })
	h.click("Clear filters")
	h.until("all rows again", func() bool { return shows("#219", "#210", "#220", "#205") })

	// No match differs from no PRs: it says so and resets.
	choose("State filter", "State: Closed")
	h.until("no match state", func() bool {
		return h.hasText("No matching pull requests") && h.hasText("No pull requests match these filters.") && h.finds("Reset filters")
	})
	h.shot("workstream-p1-prs-nomatch")
	h.click("Reset filters")
	h.until("all rows again", func() bool { return shows("#219", "#210", "#220", "#205") })

	// Search by title, branch, number and agent name.
	search("gRPC")
	h.until("title search", func() bool { only("#219 Migrate gRPC endpoints"); return true })
	search("contract-suite")
	h.until("branch search", func() bool { only("#220 Contract test suite"); return true })
	search("#210")
	h.until("number search", func() bool { only("#210 Switch client adapter"); return true })
	search("Telemetry")
	h.until("agent search", func() bool { only("#220 Contract test suite"); return true })
	search("no-such-pr")
	h.until("no search match", func() bool {
		return h.hasText("No matching pull requests") && h.hasText("No pull requests match your search.") && h.finds("Reset filters")
	})
	h.click("Clear filters")
	h.until("all rows after clearing the search", func() bool { return shows("#219", "#210", "#220", "#205") })
}

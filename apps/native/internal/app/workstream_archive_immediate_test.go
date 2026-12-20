package app

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
)

func twoWorkstreamsScenario() fakedaemon.Scenario {
	sc := workstreamsScenario()
	sc.Sessions = append(sc.Sessions, fakedaemon.SessionSpec{
		Title: "Billing migration lead", Cwd: "/Users/dev/billing",
		Messages: []fakedaemon.Message{{Role: "user", Text: "Go on"}},
		Extra: map[string]any{
			"sessionId": "orch-2",
			"tags":      []map[string]any{workstreamTag("ws-2", sessions.WorkstreamOrchestrator, "")},
		},
	})
	return sc
}

func twoWorkstreams() []gateway.Workstream {
	one := paymentWorkstream()
	two := paymentWorkstream()
	two.ID = "ws-2"
	two.Title = "Billing migration"
	two.Workspace = "/Users/dev/billing"
	two.SharedFolder = "/Users/dev/droi-data/workstreams/ws-2/shared"
	two.OrchestratorID = "orch-2"
	two.Agents = nil
	return []gateway.Workstream{one, two}
}

func archivedCalls(fake *fakeWorkstreams) []string {
	_, _, archived := fake.calls()
	return archived
}

func confirmArchive(t *testing.T, h *harness, id string) {
	t.Helper()
	h.a.openArchiveWorkstream(id)
	h.frame()
	h.until("the archive dialog", func() bool { return h.finds("Archive Workstream") })
	h.click("Archive Workstream")
}

// Archiving from the open Workstream hides its sidebar row at once, leaves
// its page, keeps the kept-worktree message on the main screen, and removes
// its Sessions from the local list.
func TestArchivingAWorkstreamHidesItAtOnceAndClearsItsOpenPage(t *testing.T) {
	gate := make(chan struct{})
	released := false
	release := func() {
		if !released {
			released = true
			close(gate)
		}
	}
	defer release()
	fake := &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}, kept: []string{"/Users/dev/pay-worktrees/grpc"}, archiveGate: gate}
	h := workstreamsHarness(t, fake, nil)
	h.openOrchestrator()
	h.click("Workstream menu")
	h.until("the menu", func() bool { return h.finds("Archive Workstream…") })
	h.click("Archive Workstream…")
	h.until("the dialog", func() bool { return h.finds("Archive Workstream") && h.hasText("Its agents stop and are archived") })
	h.click("Archive Workstream")
	h.until("the archive request", func() bool { return len(archivedCalls(fake)) == 1 })

	if h.hasText("Payment migration lead") {
		t.Fatalf("the sidebar row stayed while archiving: %q", h.tt.Texts())
	}
	if r := h.a.Route(); r.Name != "home" {
		t.Fatalf("route %+v, want home while the open Workstream is archiving", r)
	}
	if last := prefs.LastSessionID.Get(h.a.prefs); last != "" {
		t.Fatalf("LastSessionID = %q, want cleared", last)
	}
	release()
	h.until("the kept-worktree toast", func() bool {
		return h.hasText("Archived. Kept 1 worktree with changes: /Users/dev/pay-worktrees/grpc")
	})
	h.settle()
	if h.hasText("Payment migration lead") {
		t.Fatalf("the sidebar row came back after archive: %q", h.tt.Texts())
	}
}

// A failed archive puts the Workstream back and shows the failure on the
// main screen, not only in a dialog that is not open.
func TestArchivingAWorkstreamRollsBackAndShowsTheFailure(t *testing.T) {
	fake := &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}, archiveErr: errors.New("timeout")}
	h := workstreamsHarness(t, fake, nil)
	h.openOrchestrator()
	confirmArchive(t, h, "ws-1")
	h.until("the archive attempt", func() bool { return len(archivedCalls(fake)) == 1 })
	h.until("the failure on the main screen", func() bool {
		return h.hasText("Could not archive the workstream: timeout")
	})
	h.until("the Workstream back in the sidebar", func() bool {
		return h.hasText("Payment migration lead")
	})
	fake.mu.Lock()
	fake.archiveErr = nil
	fake.mu.Unlock()
	confirmArchive(t, h, "ws-1")
	h.until("a second attempt is allowed", func() bool { return len(archivedCalls(fake)) == 2 })
	h.until("the archive succeeds", func() bool { return h.hasText("Archived.") })
}

// Two different Workstreams archive at once: one slow archive does not lock
// or swallow the other.
func TestArchivingTwoWorkstreamsAtOnceHidesBoth(t *testing.T) {
	gate := make(chan struct{})
	released := false
	release := func() {
		if !released {
			released = true
			close(gate)
		}
	}
	defer release()
	fake := &fakeWorkstreams{list: twoWorkstreams(), archiveGate: gate}
	h := workstreamsHarnessOf(t, twoWorkstreamsScenario(), fake, nil)
	h.until("both Workstreams", func() bool {
		return h.hasText("Payment migration lead") && h.hasText("Billing migration lead")
	})
	confirmArchive(t, h, "ws-1")
	h.until("the first archive", func() bool { return len(archivedCalls(fake)) == 1 })
	h.until("the first row hidden", func() bool { return !h.hasText("Payment migration lead") })
	confirmArchive(t, h, "ws-2")
	h.until("the second archive", func() bool {
		return slices.Contains(archivedCalls(fake), "ws-2")
	})
	h.until("the second row hidden", func() bool { return !h.hasText("Billing migration lead") })
	release()
	h.settle()
	if h.hasText("Payment migration lead") || h.hasText("Billing migration lead") {
		t.Fatalf("an archived Workstream returned: %q", h.tt.Texts())
	}
}

// The Host's loaded list decides which Workstreams are active: one it
// archived or no longer lists leaves the sidebar even if its Session is
// still in the Daemon's page.
func TestSidebarHidesWorkstreamsTheHostArchivedOrDropped(t *testing.T) {
	hostRecords := func(h *harness) {
		t.Helper()
		h.until("the Host Workstream records", func() bool {
			h.a.workstreams.listMu.RLock()
			defer h.a.workstreams.listMu.RUnlock()
			return h.a.workstreams.list != nil
		})
	}
	t.Run("archived", func(t *testing.T) {
		fake := &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}
		h := workstreamsHarness(t, fake, nil)
		h.until("the Workstream", func() bool { return h.hasText("Payment migration lead") })
		hostRecords(h)
		if _, err := fake.Archive(context.Background(), "ws-1"); err != nil {
			t.Fatal(err)
		}
		h.a.loadWorkstreams(true)
		h.until("the sidebar hides it", func() bool { return !h.hasText("Payment migration lead") })
		if slices.Contains(h.a.numberedSessions(), "orch-1") {
			t.Fatalf("the archived Workstream is still a shortcut: %v", h.a.numberedSessions())
		}
	})
	t.Run("dropped", func(t *testing.T) {
		fake := &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}
		h := workstreamsHarness(t, fake, nil)
		h.until("the Workstream", func() bool { return h.hasText("Payment migration lead") })
		hostRecords(h)
		fake.mu.Lock()
		fake.list = nil
		fake.mu.Unlock()
		h.a.loadWorkstreams(true)
		h.until("the sidebar hides it", func() bool { return !h.hasText("Payment migration lead") })
	})
}

// The Host's change notice refreshes the active Workstreams enough to hide
// one archived elsewhere.
func TestHostChangeHidesAWorkstreamArchivedElsewhere(t *testing.T) {
	fake := &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}
	var changed func()
	h := startHarnessGateway(t, workstreamsScenario(), "", "", func(o *gateway.Options) { o.Workstreams = fake }, func(cfg *Config) {
		cfg.WorkstreamsChanged = func(fn func()) func() { changed = fn; return func() {} }
	})
	closeTransport(t, h)
	h.until("the Workstream", func() bool { return h.hasText("Payment migration lead") })
	fake.mu.Lock()
	fake.list[0].ArchivedAt = "2026-12-20T00:00:00Z"
	fake.mu.Unlock()
	changed()
	h.until("the sidebar hides the archived Workstream", func() bool { return !h.hasText("Payment migration lead") })
}

// An archived Session at the older page boundary is not kept forever by
// readOlder's >= edge merge.
func TestReloadingDropsASessionAtTheOlderPageBoundary(t *testing.T) {
	h := newHarness(t, fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{
		{Title: "Fix the login race", Cwd: "/Users/dev/acme-web", Messages: []fakedaemon.Message{{Role: "user", Text: "Go"}}},
	}}, "")
	h.until("the Session list", func() bool { return h.hasText("Fix the login race") })
	h.a.mu.Lock()
	h.a.listed = []sessions.Summary{{SessionID: "archived-boundary", Title: "Archived boundary", Cwd: "/Users/dev/acme-web", UpdatedAt: 200}}
	h.a.older = olderUnread
	h.a.mu.Unlock()
	cursor := 200.0
	gen := h.a.startList()
	res := &protocol.ListAvailableSessionsResult{
		Sessions:   []protocol.DaemonAvailableSessionInfo{{SessionID: "page-1", Title: "Page 1", Cwd: "/Users/dev/acme-web", UpdatedAt: 200}},
		HasMore:    true,
		NextCursor: &cursor,
	}
	p := h.a.setList(gen, res, nil)
	if p == nil {
		t.Fatal("no older pages were read")
	}
	h.a.readOlder(*p, false)
	if findSummary(h.a.rawListed(), "archived-boundary") != nil {
		t.Fatalf("the archived boundary Session stayed in the list: %+v", h.a.rawListed())
	}
}

// Pruning a Workstream from the local list removes its orchestrator, agents
// and continuation chain, leaving other Sessions.
func TestPruneWorkstreamSessionsRemovesContinuations(t *testing.T) {
	sc := workstreamsScenario()
	sc.Sessions = append(sc.Sessions,
		fakedaemon.SessionSpec{
			Title: "Orchestrator continuation", Cwd: "/Users/dev/pay",
			Messages: []fakedaemon.Message{{Role: "user", Text: "Go on"}},
			Extra:    map[string]any{"sessionId": "orch-cont", "tags": []map[string]any{{"name": sessions.ContinuesTag, "metadata": map[string]string{"parent": "orch-1"}}}},
		},
		fakedaemon.SessionSpec{
			Title: "Agent continuation", Cwd: "/Users/dev/pay-worktrees/grpc",
			Messages: []fakedaemon.Message{{Role: "user", Text: "Go on"}},
			Extra:    map[string]any{"sessionId": "agent-cont", "tags": []map[string]any{{"name": sessions.ContinuesTag, "metadata": map[string]string{"parent": "agent-1"}}}},
		},
	)
	fake := &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}
	h := workstreamsHarnessOf(t, sc, fake, nil)
	h.until("all Sessions listed", func() bool { return len(h.a.rawListed()) >= 6 })
	h.a.pruneWorkstreamSessions("ws-1")
	for _, s := range h.a.rawListed() {
		switch s.SessionID {
		case "orch-1", "agent-1", "agent-2", "orch-cont", "agent-cont":
			t.Errorf("%s stayed in the list", s.SessionID)
		}
	}
	if len(h.a.rawListed()) == 0 {
		t.Fatal("pruning removed unrelated Sessions")
	}
}

// Archiving while an agent tab is open leaves the Workstream as well.
func TestArchivingAWorkstreamFromAnAgentTabClearsTheRoute(t *testing.T) {
	fake := &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}
	h := workstreamsHarnessOf(t, sidebarOpenScenario(), fake, nil)
	h.openOrchestrator()
	h.until("the agent rows", func() bool { return h.finds("gRPC endpoints, Idle") })
	h.click("gRPC endpoints, Idle")
	h.until("the agent tab", func() bool {
		return h.a.wsState("ws-1").Active == "agent-1" && h.a.loaded("agent-1")
	})
	confirmArchive(t, h, "ws-1")
	h.until("the archive request", func() bool { return len(archivedCalls(fake)) == 1 })
	if r := h.a.Route(); r.Name != "home" {
		t.Fatalf("route %+v, want home", r)
	}
	if last := prefs.LastSessionID.Get(h.a.prefs); last != "" {
		t.Fatalf("LastSessionID = %q, want cleared", last)
	}
}

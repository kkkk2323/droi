package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
)

// sidebarOpenScenario gives the orchestrator and both agents transcripts of
// their own, so a test can tell whose Session is on screen.
func sidebarOpenScenario() fakedaemon.Scenario {
	sc := workstreamsScenario()
	sc.Sessions[1].Messages = []fakedaemon.Message{{Role: "user", Text: "Orchestrator opens ready."}}
	sc.Sessions[2].Messages = []fakedaemon.Message{{Role: "user", Text: "Agent one says hello."}}
	sc.Sessions[3].Messages = []fakedaemon.Message{{Role: "user", Text: "Agent two says hello."}}
	return sc
}

const sidebarPersistedAgent = `{"ws-1":{"tabs":["agent-1"],"active":"agent-1"}}`

func clickSidebarRow(t *testing.T, h *harness, title string) {
	t.Helper()
	for _, a := range h.tt.AccessAll() {
		if a.Name == title && a.Bounds.W > 0 && a.Bounds.H > 20 && a.Bounds.X < 150 {
			h.tt.ClickAt(ui.Point{X: a.Bounds.X + a.Bounds.W/2, Y: a.Bounds.Y + a.Bounds.H/2})
			h.frame()
			return
		}
	}
	t.Fatalf("no sidebar row %q: %+v", title, h.tt.AccessAll())
}

func clickAgentTab(t *testing.T, h *harness, title string) {
	t.Helper()
	tab, ok := h.tt.AccessByRole(ui.RoleTab, title)
	if !ok || tab.Bounds.W <= 0 || tab.Bounds.H <= 0 {
		t.Fatalf("no visible tab %q: %+v ok=%v", title, tab.Bounds, ok)
	}
	h.tt.ClickAt(ui.Point{X: tab.Bounds.X + tab.Bounds.W/2, Y: tab.Bounds.Y + tab.Bounds.H/2})
	h.frame()
}

// A Workstream that opens with a saved agent tab (a route jump or the
// startup restore) loads that agent's Session instead of staying on the
// loading placeholder; each Session loads once.
func TestAPersistedAgentTabLoadsWhenItsWorkstreamOpens(t *testing.T) {
	fake := func() *fakeWorkstreams {
		return &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}
	}

	t.Run("route", func(t *testing.T) {
		h := workstreamsHarnessOf(t, sidebarOpenScenario(), fake(), nil)
		h.until("the Session list", func() bool { return h.hasText("Payment migration lead") })
		prefs.WorkstreamUI.Set(h.a.prefs, sidebarPersistedAgent)
		h.a.syncPrefs()
		loads := h.count("daemon.load_session")
		h.a.Go(Route{Name: "session", SessionID: "orch-1"})
		h.until("the saved agent tab loads", func() bool {
			return h.a.loaded("agent-1") && h.hasText("Agent one says hello.")
		})
		if h.hasText("Loading session…") {
			t.Fatalf("the page stayed on the loading placeholder: %q", h.tt.Texts())
		}
		if r := h.a.Route(); r.Name != "session" || r.SessionID != "orch-1" {
			t.Fatalf("route %+v", r)
		}
		if st := h.a.wsState("ws-1"); st.Active != "agent-1" || !slices.Equal(st.Tabs, []string{"agent-1"}) {
			t.Fatalf("state %+v", st)
		}
		h.settle()
		if got := h.count("daemon.load_session") - loads; got != 2 {
			t.Fatalf("load_session calls %d, want the orchestrator and the agent once each", got)
		}
	})

	t.Run("startup restore", func(t *testing.T) {
		h := workstreamsHarnessOf(t, sidebarOpenScenario(), fake(), func(cfg *Config) {
			prefs.LastSessionID.Set(cfg.Prefs, "orch-1")
			prefs.WorkstreamUI.Set(cfg.Prefs, sidebarPersistedAgent)
		})
		h.until("the restored Workstream loads its agent tab", func() bool {
			return h.a.loaded("agent-1") && h.hasText("Agent one says hello.")
		})
		if h.hasText("Loading session…") {
			t.Fatalf("the restored page stayed on the loading placeholder: %q", h.tt.Texts())
		}
		if r := h.a.Route(); r.SessionID != "orch-1" {
			t.Fatalf("restored route %+v", r)
		}
		h.settle()
		if got := h.count("daemon.load_session"); got != 2 {
			t.Fatalf("load_session calls %d, want the orchestrator and the agent once each", got)
		}
	})
}

// Clicking a Workstream's sidebar row from another page opens its
// orchestrator, keeping both agent tabs and showing neither agent's text
// until its tab is clicked.
func TestSidebarClickOnWorkstreamShowsOrchestratorKeepingTabs(t *testing.T) {
	h := workstreamsHarnessOf(t, sidebarOpenScenario(), &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
	h.openOrchestrator()
	h.until("the agent rows", func() bool { return h.finds("gRPC endpoints, Idle") && h.finds("Client switch, Idle") })
	h.click("gRPC endpoints, Idle")
	h.until("the first agent tab", func() bool {
		return h.a.wsState("ws-1").Active == "agent-1" && h.a.loaded("agent-1") && h.hasText("Agent one says hello.")
	})
	h.click("Client switch, Idle")
	h.until("the second agent tab", func() bool {
		return h.a.wsState("ws-1").Active == "agent-2" && h.a.loaded("agent-2") && h.hasText("Agent two says hello.")
	})
	if st := h.a.wsState("ws-1"); !slices.Equal(st.Tabs, []string{"agent-1", "agent-2"}) {
		t.Fatalf("tabs %+v", st)
	}
	// Give the tab strip the room to show both agent tabs.
	h.click("Hide panel")
	h.until("the panel put away", func() bool { return h.finds("Show panel") })

	h.openSession("Fix the login race")
	h.until("the ordinary Session", func() bool {
		return h.a.Route().Name == "session" && h.a.Route().SessionID != "orch-1" && h.finds("Message composer")
	})

	clickSidebarRow(t, h, "Payment migration lead")
	h.until("the orchestrator shown from the sidebar", func() bool {
		return h.a.Route().SessionID == "orch-1" && h.a.wsState("ws-1").Active == "" &&
			h.a.loaded("orch-1") && h.hasText("Orchestrator opens ready.")
	})
	if st := h.a.wsState("ws-1"); st.Active != "" || !slices.Equal(st.Tabs, []string{"agent-1", "agent-2"}) {
		t.Fatalf("sidebar click lost the tabs or kept an agent active: %+v", st)
	}
	if h.hasText("Agent two says hello.") || h.hasText("Agent one says hello.") {
		t.Fatalf("an agent stayed on screen: %q", h.tt.Texts())
	}

	for _, tc := range []struct{ title, id, text string }{
		{"gRPC endpoints", "agent-1", "Agent one says hello."},
		{"Client switch", "agent-2", "Agent two says hello."},
	} {
		clickAgentTab(t, h, tc.title)
		h.until(tc.title+" shows its transcript", func() bool {
			return h.a.wsState("ws-1").Active == tc.id && h.a.loaded(tc.id) && h.hasText(tc.text)
		})
	}
}

// Clicking the sidebar row of the Workstream already on screen switches an
// open agent tab back to the orchestrator, and so does its ⌘n shortcut.
func TestSidebarClickOnCurrentWorkstreamReturnsToOrchestrator(t *testing.T) {
	h := workstreamsHarnessOf(t, sidebarOpenScenario(), &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
	h.openOrchestrator()
	h.until("the agent rows", func() bool { return h.finds("gRPC endpoints, Idle") && h.finds("Client switch, Idle") })
	h.click("gRPC endpoints, Idle")
	h.until("the first agent tab", func() bool { return h.a.wsState("ws-1").Active == "agent-1" })
	h.click("Client switch, Idle")
	h.until("the second agent tab", func() bool {
		return h.a.wsState("ws-1").Active == "agent-2" && h.a.loaded("agent-2") && h.hasText("Agent two says hello.")
	})

	clickSidebarRow(t, h, "Payment migration lead")
	h.until("the same Workstream back on its orchestrator", func() bool {
		return h.a.Route().SessionID == "orch-1" && h.a.wsState("ws-1").Active == "" &&
			h.hasText("Orchestrator opens ready.") && !h.hasText("Agent two says hello.")
	})
	if st := h.a.wsState("ws-1"); !slices.Equal(st.Tabs, []string{"agent-1", "agent-2"}) {
		t.Fatalf("tabs %+v", st)
	}

	// Give the tab strip the room to show both agent tabs.
	h.click("Hide panel")
	h.until("the panel put away", func() bool { return h.finds("Show panel") })

	// The ⌘n shortcut that numbers the sidebar does the same.
	clickAgentTab(t, h, "Client switch")
	h.until("agent two again", func() bool {
		return h.a.wsState("ws-1").Active == "agent-2" && h.hasText("Agent two says hello.")
	})
	n := slices.Index(h.a.numberedSessions(), "orch-1") + 1
	if n == 0 {
		t.Fatalf("the Workstream is not among the shortcut Sessions: %v", h.a.numberedSessions())
	}
	h.a.Run(sessionCommand(n))
	h.until("the shortcut back on the orchestrator", func() bool {
		return h.a.Route().SessionID == "orch-1" && h.a.wsState("ws-1").Active == "" &&
			h.hasText("Orchestrator opens ready.") && !h.hasText("Agent two says hello.")
	})
	if st := h.a.wsState("ws-1"); !slices.Equal(st.Tabs, []string{"agent-1", "agent-2"}) {
		t.Fatalf("the shortcut lost the tabs: %+v", st)
	}
}

package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

func expandTestFake() *fakeWorkstreams {
	return &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		tasks: []gateway.WorkstreamTask{
			{
				ID: "TASK-1", Title: "Implement gRPC server", Status: "in_progress", Stage: "implement",
				Links: []gateway.WorkstreamTaskLink{
					{Type: "session_id", Value: "agent-1", Label: "gRPC endpoints"},
					{Type: "pr_url", Value: "https://github.com/acme/pay/pull/219", Label: "#219"},
				},
			},
			{ID: "TASK-2", Title: "Verify client switch", Status: "in_review", Stage: "verify"},
			{ID: "TASK-3", Title: "Write migration docs", Status: "todo", Stage: "plan"},
			{ID: "TASK-4", Title: "Switch web client", Status: "done", Stage: "verify"},
		},
	}
}

func panelBounds(t *testing.T, h *harness) ui.Rect {
	t.Helper()
	p, ok := h.tt.AccessByRole(ui.RoleGroup, "Workstream panel")
	if !ok || p.Bounds.W <= 0 || p.Bounds.H <= 0 {
		t.Fatalf("no Workstream panel: %q", h.tt.Texts())
	}
	return p.Bounds
}

// TestWorkstreamPanelExpandsAndRestoresManually checks the panel's expand
// button fills the main area with the Board while the chat column hides, the
// restore button brings the split back, and switching to Board never changes
// the layout by itself.
func TestWorkstreamPanelExpandsAndRestoresManually(t *testing.T) {
	h := workstreamsHarness(t, expandTestFake(), nil)
	h.openOrchestrator()
	h.until("the chat", func() bool { return h.hasText("Go on") && h.finds("Expand panel") })
	h.click("Tasks")
	h.until("the tasks panel", func() bool { return h.finds("Edit task TASK-1") })
	h.click("Board")
	h.until("the Board columns", func() bool {
		return h.hasText("Canceled") && h.hasText("In progress") && h.hasText("Implement gRPC server")
	})
	if h.a.wsState("ws-1").Expanded {
		t.Fatal("opening the Board expanded the panel by itself")
	}
	if !h.hasText("Go on") {
		t.Fatal("the chat column hid without expanding the panel")
	}
	if w := panelBounds(t, h).W; w > 420 {
		t.Fatalf("split panel width %v, want the saved side panel", w)
	}

	h.click("Expand panel")
	h.until("the expanded panel", func() bool {
		return h.finds("Restore panel") && !h.finds("Expand panel") && h.finds("Hide panel")
	})
	if !h.a.wsState("ws-1").Expanded {
		t.Fatal("Expanded not saved")
	}
	if h.hasText("Go on") {
		t.Fatal("the chat column stayed visible when expanded")
	}
	if _, ok := h.tt.AccessByRole(ui.RoleSplitter, "Resize panel"); ok {
		t.Fatal("the resize edge stayed when expanded")
	}
	panel := panelBounds(t, h)
	if panel.W < 700 {
		t.Fatalf("expanded panel width %v, want the whole main area", panel.W)
	}
	if panel.X < 150 || panel.X > 280 || panel.X+panel.W < refW-2 {
		t.Fatalf("expanded panel %+v does not fill the main area", panel)
	}
	for _, tab := range []string{"Agents", "Tasks", "Goal", "Ledger", "PRs", "Files"} {
		if !h.finds(tab) {
			t.Errorf("panel tab %q hidden when expanded", tab)
		}
	}
	// The wider Board shows at least the first two columns in full.
	for _, col := range []string{"In progress", "In review"} {
		r, ok := h.tt.Find(col)
		if !ok || r.W <= 0 || r.X < panel.X || r.X+r.W > panel.X+panel.W {
			t.Errorf("Board column %q not in view: %+v ok=%v panel=%+v", col, r, ok, panel)
		}
	}
	// The wide shot shows the expanded Board with columns at ease.
	h.tt.Resize(1280, 720)
	h.until("wide expanded panel", func() bool {
		p := panelBounds(t, h)
		return p.W >= 980 && p.X+p.W >= 1280-2
	})
	h.shot("task17-board-expanded-light")

	h.click("Restore panel")
	h.until("the split restored", func() bool {
		return h.finds("Expand panel") && !h.finds("Restore panel") && h.hasText("Go on")
	})
	if h.a.wsState("ws-1").Expanded {
		t.Fatal("Expanded stayed after Restore")
	}
	if w := panelBounds(t, h).W; w > 420 {
		t.Fatalf("restored panel width %v, want the side panel", w)
	}
	if _, ok := h.tt.AccessByRole(ui.RoleSplitter, "Resize panel"); !ok {
		t.Fatal("the resize edge did not come back")
	}

	// Hiding an expanded panel reopens it as the split.
	h.click("Expand panel")
	h.until("expanded again", func() bool { return h.finds("Restore panel") })
	h.click("Hide panel")
	h.until("the panel hidden", func() bool { return h.finds("Show panel") && !h.finds("Workstream panel") })
	if h.a.wsState("ws-1").Expanded {
		t.Fatal("Hide panel kept Expanded")
	}
	h.click("Show panel")
	h.until("the split back", func() bool {
		return h.finds("Expand panel") && h.hasText("Go on") && !h.finds("Restore panel")
	})
}

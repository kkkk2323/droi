package app

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
)

// integrationScenario is an orchestrator chat with inline Workstream links, a
// bare TASK-n reference, and a create_task tool call with its result.
func integrationScenario() fakedaemon.Scenario {
	sc := workstreamsScenario()
	sc.Sessions[1].Messages = []fakedaemon.Message{
		{Role: "user", Text: "Status?"},
		{Role: "assistant", Text: "Status: [gRPC endpoints](agent://agent-1) is cutting over, [Client switch](agent://agent-2) needs approval, and [Migration Plan](document://plan.md) covers `TASK-1`."},
		{Role: "assistant", Content: []map[string]any{
			wsUse("t1", "create_task", map[string]any{"title": "Implement gRPC server"}),
		}},
		wsResult("t1", "TASK-1 created.", false),
	}
	return sc
}

func integrationFakeWorkstreams() *fakeWorkstreams {
	return &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		tasks: []gateway.WorkstreamTask{
			{
				ID: "TASK-1", Title: "Implement gRPC server", Status: "in_progress", Stage: "implement",
				Links: []gateway.WorkstreamTaskLink{
					{Type: "session_id", Value: "agent-1", Label: "gRPC endpoints"},
					{Type: "pr_url", Value: "https://github.com/acme/pay/pull/219", Label: "#219"},
					{Type: "document", Value: "plan.md"},
				},
			},
			{
				ID: "TASK-2", Title: "Verify client switch", Status: "in_review",
				Links: []gateway.WorkstreamTaskLink{{Type: "session_id", Value: "agent-2", Label: "Client switch"}},
			},
			{
				ID: "TASK-3", Title: "Write migration docs", Status: "todo",
				Links: []gateway.WorkstreamTaskLink{{Type: "session_id", Value: "agent-2", Label: "Client switch"}},
			},
			{
				ID: "TASK-4", Title: "Switch web client", Status: "done",
				Links: []gateway.WorkstreamTaskLink{{Type: "pr_url", Value: "https://github.com/acme/pay/pull/210", Label: "#210"}},
			},
		},
		sharedData: map[string]gateway.SharedFileContent{
			"plan.md": {Path: "plan.md", Content: "# Migration Plan\nAll endpoints.", Encoding: "utf-8"},
		},
	}
}

func integrationAssertNoRaw(t *testing.T, h *harness, banned ...string) {
	t.Helper()
	texts := strings.Join(h.tt.Texts(), "\n")
	for _, b := range banned {
		if strings.Contains(texts, b) {
			t.Errorf("texts contain raw %q: %q", b, texts)
		}
	}
}

func integrationLinkRect(t *testing.T, h *harness, prefix string) ui.Rect {
	t.Helper()
	for _, a := range h.tt.AccessAll() {
		if a.Role == ui.RoleLink && strings.HasPrefix(a.Name, prefix) {
			return a.Bounds
		}
	}
	t.Fatalf("no link %q in the access tree: %+v", prefix, h.tt.AccessAll())
	return ui.Rect{}
}

// integrationLinkBand is the link's box with its leading status dot, in the
// physical pixels of Tester.Image.
func integrationLinkBand(t *testing.T, h *harness, prefix string) ui.Rect {
	t.Helper()
	r := integrationLinkRect(t, h, prefix)
	k := h.a.kit
	scale := float32(h.tt.Image().Bounds().Dx()) / refW
	box := ui.Rect{
		X: r.X - k.Px(16), Y: r.Y - k.Px(6),
		W: r.W + k.Px(16), H: r.H + k.Px(12),
	}
	return ui.Rect{X: box.X * scale, Y: box.Y * scale, W: box.W * scale, H: box.H * scale}
}

func integrationDotPixels(img *image.RGBA, band ui.Rect, c s.Color, tol int) int {
	n := 0
	for y := max(0, int(band.Y)); y < min(img.Bounds().Dy(), int(band.Y+band.H)); y++ {
		for x := max(0, int(band.X)); x < min(img.Bounds().Dx(), int(band.X+band.W)); x++ {
			p := img.RGBAAt(x, y)
			if integrationAbs(int(p.R)-int(c.R)) <= tol &&
				integrationAbs(int(p.G)-int(c.G)) <= tol &&
				integrationAbs(int(p.B)-int(c.B)) <= tol {
				n++
			}
		}
	}
	return n
}

func integrationAbs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func hoverIntegrationLink(t *testing.T, h *harness, prefix string) {
	t.Helper()
	r := integrationLinkRect(t, h, prefix)
	h.tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	h.tt.Advance(time.Second)
	h.frame()
}

func leaveIntegrationLink(h *harness, gone string) {
	h.tt.MoveTo(ui.Point{X: 0, Y: 0})
	h.tt.Advance(time.Second)
	h.frame()
	h.until("tooltip "+gone+" closed", func() bool { return !h.hasText(gone) })
}

// integrationShot writes the frame as drawn, without settling the pointer
// away, so a tooltip that is open stays in the picture.
func integrationShot(h *harness, name string) {
	dir := os.Getenv("DROI_NATIVE_SHOTS")
	if dir == "" {
		return
	}
	_ = os.MkdirAll(dir, 0o755)
	writePNG(filepath.Join(dir, name+".png"), h.tt.Image())
}

// TestWorkstreamChatIntegrationLinksAndTaskRows drives the Workstream page
// with the integrated TASK-11 link layer: create_task renders as a task row,
// agent:// links paint a dot that follows the Daemon's working state through
// the App's WorkstreamRev, and the link tooltips keep raw URIs out of sight.
func TestWorkstreamChatIntegrationLinksAndTaskRows(t *testing.T) {
	h := workstreamsHarnessOf(t, integrationScenario(), integrationFakeWorkstreams(), nil)
	h.openOrchestrator()
	h.until("chat links and the task summary", func() bool {
		return h.hasText("gRPC endpoints") && h.hasText("Client switch") &&
			h.hasText("Migration Plan") && h.hasText("TASK-1") && h.hasText("Created 1 task")
	})
	integrationAssertNoRaw(t, h, "agent://", "document://", "task://", "droi-workstream___", "agent-1", "agent-2")

	// The create_task step expands its result.
	header, ok := h.findPrefix("Created 1 task")
	if !ok {
		t.Fatalf("no task summary in %q", h.tt.Texts())
	}
	h.click(header)
	h.until("the Created task step", func() bool { return h.finds("Created task") })
	h.click("Created task")
	h.until("create_task result panel", func() bool { return h.hasText("TASK-1 created.") })
	h.click("Created task")
	h.until("create_task result panel closed", func() bool { return !h.hasText("TASK-1 created.") })
	h.click(header)
	h.until("the summary collapsed", func() bool { return !h.hasText("Created task") })

	// Task links read the Workstream's tasks.
	h.until("tasks cached for the task link", func() bool {
		_, ok := h.a.workstreamTaskInfo("orch-1", "TASK-1")
		return ok
	})
	hoverIntegrationLink(t, h, "TASK-1")
	h.until("task tooltip", func() bool {
		return h.hasText("Task · TASK-1") && h.hasText("In progress · Implement gRPC server")
	})
	integrationAssertNoRaw(t, h, "task://")
	leaveIntegrationLink(h, "Task · TASK-1")

	hoverIntegrationLink(t, h, "Migration Plan")
	h.until("document tooltip", func() bool {
		return h.hasText("File · plan.md") && h.hasText("Open document plan.md")
	})
	integrationAssertNoRaw(t, h, "document://")
	leaveIntegrationLink(h, "File · plan.md")

	// An agent's dot follows the Daemon's state: idle to working to waiting.
	h.notifyState("agent-1", "thinking")
	h.until("working dot painted on the gRPC endpoints link", func() bool {
		return integrationDotPixels(h.tt.Image(), integrationLinkBand(t, h, "gRPC endpoints"), h.a.kit.T.Info, 60) > 0
	})
	h.notifyState("agent-2", "waiting_for_tool_confirmation")
	h.until("waiting dot painted on the Client switch link", func() bool {
		return integrationDotPixels(h.tt.Image(), integrationLinkBand(t, h, "Client switch"), h.a.kit.T.AttentionForeground, 40) > 0
	})
	h.click("Tasks")
	h.until("Tasks V2 panel rendered beside the chat", func() bool {
		return h.hasText("Implement gRPC server") && h.hasText("Verify client switch") && h.finds("Edit task TASK-1")
	})
	hoverIntegrationLink(t, h, "gRPC endpoints")
	h.until("working tooltip", func() bool { return h.hasText("Working · gRPC endpoints") })
	integrationAssertNoRaw(t, h, "agent://", "agent-1", "agent-2")
	integrationShot(h, "integrated-chat-links-light")
	leaveIntegrationLink(h, "Working · gRPC endpoints")

	h.notifyState("agent-1", "waiting_for_tool_confirmation")
	h.until("gRPC endpoints dot follows the state to waiting", func() bool {
		img := h.tt.Image()
		band := integrationLinkBand(t, h, "gRPC endpoints")
		return integrationDotPixels(img, band, h.a.kit.T.AttentionForeground, 40) > 0 &&
			integrationDotPixels(img, band, h.a.kit.T.Info, 40) == 0
	})
	hoverIntegrationLink(t, h, "gRPC endpoints")
	h.until("waiting tooltip", func() bool { return h.hasText("Waiting on you · gRPC endpoints") })
	integrationAssertNoRaw(t, h, "agent://", "agent-1")
}

// TestWorkstreamIntegratedDarkTasksAndChat renders Tasks V2 and the chat with
// inline links together in the dark theme, and writes integrated-dark.png when
// DROI_NATIVE_SHOTS names a folder.
func TestWorkstreamIntegratedDarkTasksAndChat(t *testing.T) {
	h := startHarnessGateway(t, integrationScenario(), "dark", "", func(o *gateway.Options) {
		o.Workstreams = integrationFakeWorkstreams()
	}, func(cfg *Config) { prefs.WorkstreamPane.Set(cfg.Prefs, 360) })
	closeTransport(t, h)
	h.openOrchestrator()
	h.until("chat rendered in the dark theme", func() bool {
		return h.hasText("gRPC endpoints") && h.hasText("Migration Plan") && h.hasText("Created 1 task")
	})
	header, ok := h.findPrefix("Created 1 task")
	if !ok {
		t.Fatalf("no task summary in %q", h.tt.Texts())
	}
	h.click(header)
	h.until("the Created task step in the dark theme", func() bool { return h.finds("Created task") })
	h.click("Tasks")
	h.until("Tasks V2 rendered in the dark theme", func() bool {
		return h.hasText("Implement gRPC server") && h.hasText("Verify client switch") &&
			h.hasText("Write migration docs") && h.finds("Edit task TASK-1")
	})
	h.until("Tasks V2 status groups", func() bool {
		return h.hasText("In progress") && h.hasText("In review") && h.hasText("Todo") && h.hasText("Done")
	})
	h.notifyState("agent-1", "thinking")
	h.until("working dot in the dark theme", func() bool {
		return integrationDotPixels(h.tt.Image(), integrationLinkBand(t, h, "gRPC endpoints"), h.a.kit.T.Info, 60) > 0
	})
	h.shot("integrated-dark")
}

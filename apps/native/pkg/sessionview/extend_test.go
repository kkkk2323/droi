package sessionview

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
)

// A registered ToolView shows its tool's calls open, with its own content
// in place of the input and the result.
func TestARegisteredToolViewDrawsItsCalls(t *testing.T) {
	const name = "corp-db___query"
	RegisterToolView(name, ToolView{Icon: "list-filter", Open: true, Detail: func(tc ToolContext) {
		rows := strings.Count(tc.Result.Text, "\n") + 1
		tc.Kit.Text("Rows: "+strings.Repeat("|", rows), 13, 20)
	}})
	t.Cleanup(func() {
		extendMu.Lock()
		delete(toolViews, name)
		extendMu.Unlock()
	})
	h := newHarness(t, fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Orders", Cwd: "/Users/dev/acme-web", Messages: []fakedaemon.Message{
		{Role: "user", Text: "How many orders today?"},
		{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "call_q", "name": name, "input": map[string]any{"sql": "select-everything-from-orders"}},
		}},
		{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "call_q", "content": "a\nb\nc"}}},
		{Role: "assistant", Text: "Three."},
	}}}})
	h.until("the Thinking State", func() bool { return h.hasText("Ran 1 tool") })
	h.clickPrefix("Ran 1 tool")
	// ToolView.Open opens the step without a click.
	h.until("the custom panel", func() bool { return h.hasText("Rows: |||") })
	for _, s := range h.tt.Texts() {
		if s == "a\nb\nc" {
			t.Errorf("the plain result shows too: %q", h.tt.Texts())
		}
	}
	var step *thinkingStep
	for i := range h.v.rowCache.rows {
		r := &h.v.rowCache.rows[i]
		if r.kind == rowActivitySummary && r.activity != nil && len(r.activity.steps) > 0 {
			step = &r.activity.steps[0]
		}
	}
	if step == nil || h.v.stepIcon(step) != "list-filter" || !h.v.stepAutoOpen(step) {
		t.Fatalf("the custom ToolView icon or open state was ignored: %+v", step)
	}
	// The user's close holds across collapsing and reopening the turn.
	h.click("Ran 1 tool")
	h.until("the manual close", func() bool { return !h.hasText("Rows: |||") })
	h.clickPrefix("Ran 1 tool · Took")
	h.until("collapsed", func() bool { return !h.hasText("Steps") })
	h.clickPrefix("Ran 1 tool · Took")
	h.until("reopened", func() bool { return h.hasText("Steps") && h.hasText("Ran 1 tool") })
	if h.hasText("Rows: |||") {
		t.Fatalf("the user's close was overridden: %q", h.tt.Texts())
	}
}

// A registered ToolView with Open false stays closed until the step is
// clicked, and its Icon still names the step.
func TestARegisteredToolViewClosedByDefault(t *testing.T) {
	const name = "corp-db___closed"
	RegisterToolView(name, ToolView{Icon: "list-filter", Detail: func(tc ToolContext) {
		tc.Kit.Text("Closed by default: yes", 13, 20)
	}})
	t.Cleanup(func() {
		extendMu.Lock()
		delete(toolViews, name)
		extendMu.Unlock()
	})
	h := newHarness(t, fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Orders", Cwd: "/Users/dev/acme-web", Messages: []fakedaemon.Message{
		{Role: "user", Text: "How many orders?"},
		{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "call_q", "name": name, "input": map[string]any{"sql": "select 1"}},
		}},
		{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "call_q", "content": "1"}}},
		{Role: "assistant", Text: "One."},
	}}}})
	h.until("the Thinking State", func() bool { return h.hasText("Ran 1 tool") })
	h.clickPrefix("Ran 1 tool")
	h.until("the step", func() bool { return h.hasText("Ran 1 tool") })
	if h.hasText("Closed by default: yes") {
		t.Fatalf("a closed ToolView opened by itself: %q", h.tt.Texts())
	}
	h.click("Ran 1 tool")
	h.until("the panel after the click", func() bool { return h.hasText("Closed by default: yes") })
}

// A json-render element of a registered type draws with its Component, and
// its children inside it.
func TestARegisteredComponentDrawsItsElements(t *testing.T) {
	RegisterComponent("CorpGauge", func(k *kit.Kit, props map[string]any, children func()) {
		label, _ := props["label"].(string)
		ui.Column().Label("Gauge " + label).Children(children)
	})
	t.Cleanup(func() {
		extendMu.Lock()
		delete(components, "CorpGauge")
		extendMu.Unlock()
	})
	spec := `{"root":"g","elements":{"g":{"type":"CorpGauge","props":{"label":"CPU"},"children":["t"]},"t":{"type":"Text","props":{"text":"72 percent"},"children":[]}}}`
	h := newHarness(t, replyScenario("Load:\n\n<json-render>"+spec+"</json-render>\n"))
	h.until("the gauge", func() bool { _, ok := h.tt.Find("Gauge CPU"); return ok })
	if !h.hasText("72 percent") {
		t.Errorf("the child does not show: %q", h.tt.Texts())
	}
}

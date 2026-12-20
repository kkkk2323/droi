package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
)

func planAWorkerTurnScenario() fakedaemon.Scenario {
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "Run the checks and report the result."},
	}
	think := func(sig, text string, ms float64) fakedaemon.Message {
		return fakedaemon.Message{Role: "assistant", Content: []map[string]any{
			{"type": "thinking", "thinking": text, "signature": sig, "durationMs": ms},
		}}
	}
	msgs = append(msgs,
		think("sig1", "Check the running jobs first.", 2000),
		think("sig2", "Wait for both background scripts.", 1500),
	)
	msgs = append(msgs, fakedaemon.Message{Role: "assistant", Content: []map[string]any{
		{"type": "tool_use", "id": "w1", "name": "WaitForScript", "input": map[string]any{"toolCallId": "bg-1", "action": "status"}},
		{"type": "tool_use", "id": "w2", "name": "WaitForScript", "input": map[string]any{"toolCallId": "bg-2", "action": "status"}},
	}})
	msgs = append(msgs,
		fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "w1", "content": []map[string]any{
			{"type": "text", "text": "bg-1 completed"},
			{"type": "text", "text": `{"toolCallId":"bg-1","status":"completed"}`},
		}}}},
		fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "w2", "content": []map[string]any{
			{"type": "text", "text": "bg-2 completed"},
			{"type": "text", "text": `{"toolCallId":"bg-2","status":"completed"}`},
		}}}},
	)
	msgs = append(msgs, think("sig3", "Run the test, vet and build commands.", 300))
	addExecuteScript := func(id, cmd string) {
		script := fmt.Sprintf("// Run check\nawait tools.Execute({ command: %q });", cmd)
		msgs = append(msgs,
			fakedaemon.Message{Role: "assistant", Content: []map[string]any{
				{"type": "tool_use", "id": id, "name": "Script", "input": map[string]any{"script": script}},
				doubleUnderscoreScriptUse("n"+id, id, "Execute", map[string]any{"command": cmd}),
			}},
			fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "n" + id, "content": cmd + " ok"}}},
			doubleUnderscoreScriptResult(id, "completed", 1, cmd+" passed"),
		)
	}
	addExecuteScript("s1", "go test ./apps/native/pkg/theme")
	addExecuteScript("s2", "go vet ./apps/native/pkg/theme")
	msgs = append(msgs, think("sig4", "Update the theme file.", 200))
	addExecuteScript("s3", "go build ./apps/native")
	msgs = append(msgs, think("sig5", "Apply the edit and report.", 100))
	msgs = append(msgs,
		fakedaemon.Message{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "e1", "name": "Edit", "input": map[string]any{
				"file_path": "apps/native/pkg/theme/theme.go", "old_string": "old line", "new_string": "new line",
			}},
		}},
		fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "e1", "content": `{"success":true,"file_path":"apps/native/pkg/theme/theme.go","diffLines":[{"type":"removed","content":"old line","lineNumber":{"old":10}},{"type":"added","content":"new line","lineNumber":{"new":10}}]}`}}},
	)
	reportScript := "// Report result\nawait tools.TodoWrite({ todos: [] });\nawait tools.droi_workstream.report({ kind: 'done', message: 'Checks passed.' });"
	msgs = append(msgs,
		fakedaemon.Message{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "s4", "name": "Script", "input": map[string]any{"script": reportScript}},
			doubleUnderscoreTodoUse("n41", "s4"),
			doubleUnderscoreScriptUse("n42", "s4", "droi-workstream__report", map[string]any{"kind": "done", "message": "Checks passed."}),
		}},
		doubleUnderscoreToolResult("n41", "ok"),
		doubleUnderscoreToolResult("n42", "The orchestrator has your report."),
		doubleUnderscoreScriptResult("s4", "completed", 2),
		fakedaemon.Message{Role: "assistant", Text: "Checks passed and I reported the result."},
	)
	return fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{
		{Title: "Worker turn 10", Cwd: "/Users/dev/droi", Messages: msgs},
	}}
}

func TestPlanAWorkerTurnFoldsExecutionAndKeepsReportRow(t *testing.T) {
	h := newHarness(t, planAWorkerTurnScenario(), "")
	h.until("the list", func() bool { return h.hasText("Worker turn 10") })
	h.a.Go(Route{Name: "session", SessionID: h.d.Sessions[0].SessionID})
	var summaryLabel string
	h.until("the folded summary", func() bool {
		for _, txt := range h.tt.Texts() {
			if strings.HasPrefix(txt, "Edited 1 file · Ran 3 commands") {
				summaryLabel = txt
				return true
			}
		}
		return false
	})
	if summaryLabel == "" {
		t.Fatalf("no Plan A summary in %q", h.tt.Texts())
	}
	if h.hasText("droi-workstream__") {
		t.Fatalf("a raw Workstream name leaked: %q", h.tt.Texts())
	}
	if h.hasText("WaitForScript: action: status · toolCallId: bg-1") || h.hasText("Edit: apps/native/pkg/theme/theme.go") || h.hasText("Script: Execute") {
		t.Fatalf("folded execution rows visible before expanding: %q", h.tt.Texts())
	}
	if h.hasText("Reasoned for") {
		t.Fatalf("thinking stayed an independent Reasoning row: %q", h.tt.Texts())
	}
	for _, want := range []string{"Script: TodoWrite · report", "Sent report back to the orchestrator", "Checks passed and I reported the result."} {
		if !h.hasText(want) {
			t.Errorf("high-signal row %q missing from %q", want, h.tt.Texts())
		}
	}
	h.click(summaryLabel)
	h.until("the expanded execution rows", func() bool {
		return h.hasText("WaitForScript: action: status · toolCallId: bg-1") && h.hasText("WaitForScript: action: status · toolCallId: bg-2") &&
			h.hasText("Edit: apps/native/pkg/theme/theme.go") && h.hasText("Script: Execute")
	})
	if !h.finds("Thoughts · 5 · 4s") {
		t.Fatalf("five thinking blocks did not fold into one section: %q", h.tt.Texts())
	}
	if err := h.tt.Click("Script: Execute"); err != nil {
		t.Fatalf("open a folded Script: %v", err)
	}
	h.frame()
	h.until("the Script detail and output", func() bool {
		return h.hasText("SOURCE") && h.hasText("go test ./apps/native/pkg/theme passed")
	})
	h.click("WaitForScript: action: status · toolCallId: bg-1")
	h.until("the WaitForScript output", func() bool { return h.hasText("bg-1 completed") })
	h.tt.Scroll(ui.Point{X: 450, Y: 320}, 0, 1400)
	h.frame()
	h.click("Edit: apps/native/pkg/theme/theme.go")
	h.until("the Edit diff", func() bool { return h.hasText("old line") && h.hasText("new line") })
}

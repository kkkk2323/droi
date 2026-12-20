package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/fakedaemon"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

func doubleUnderscoreScriptUse(id, runID, name string, input map[string]any) map[string]any {
	use := map[string]any{"type": "tool_use", "id": id, "name": name, "input": input}
	use["scriptExecution"] = map[string]any{"runId": runID, "outerToolUseId": runID}
	return use
}

func doubleUnderscoreTodoUse(id, runID string) map[string]any {
	return doubleUnderscoreScriptUse(id, runID, "TodoWrite", map[string]any{"todos": []any{}})
}

func doubleUnderscoreToolResult(id, text string) fakedaemon.Message {
	return fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": id, "content": text}}}
}

func doubleUnderscoreScriptResult(id, status string, calls int, output ...string) fakedaemon.Message {
	content := make([]map[string]any, 0, len(output)+2)
	for _, text := range output {
		content = append(content, map[string]any{"type": "text", "text": text})
	}
	word := "calls"
	if calls == 1 {
		word = "call"
	}
	content = append(content,
		map[string]any{"type": "text", "text": fmt.Sprintf("[Script completed · %d %s]", calls, word)},
		map[string]any{"type": "text", "text": fmt.Sprintf(`{"toolCallId":%q,"status":%q}`, id, status)},
	)
	return fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": id, "content": content}}}
}

func doubleUnderscoreOrchestratorScenario() fakedaemon.Scenario {
	sc := workstreamsScenario()
	script2 := `// Check available agents
const agents = await tools.droi_workstream.list_agents({});
await text('Available agents: ' + agents.length);`
	script1 := `// Update task and delegate
await tools.droi_workstream.update_task({ task_id: 'TASK-7' });
await tools.droi_workstream.create_task({ title: 'Audit theme' });
await tools.TodoWrite({ todos: [] });
await tools.droi_workstream.send_message({ agent_id: 'agent-1', message: 'Please check the theme.' });`
	script3 := `// Update task and plan
await tools.droi_workstream.update_task({ task_id: 'TASK-8' });
await tools.droi_workstream.write_shared_file({ path: 'plan.md', content: 'Updated plan' });`
	sc.Sessions[1].Messages = []fakedaemon.Message{
		{Role: "user", Text: "Inspect agents, update tasks, and update the plan."},
		{Role: "assistant", Content: []map[string]any{
			{"type": "thinking", "thinking": "Checking available agents before updating tasks.", "signature": "sig", "durationMs": 3000},
		}},
		{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "s2", "name": "Script", "input": map[string]any{"script": script2}},
			doubleUnderscoreScriptUse("n21", "s2", "droi-workstream__list_agents", map[string]any{}),
		}},
		doubleUnderscoreToolResult("n21", `[{"agent_id":"agent-1","title":"gRPC endpoints"}]`),
		doubleUnderscoreScriptResult("s2", "completed", 1, "Available agents: gRPC endpoints, Client switch"),
		{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "s1", "name": "Script", "input": map[string]any{"script": script1}},
			doubleUnderscoreScriptUse("n11", "s1", "droi-workstream__update_task", map[string]any{"task_id": "TASK-7", "status": "in_progress"}),
			doubleUnderscoreScriptUse("n12", "s1", "droi-workstream__create_task", map[string]any{"title": "Audit theme"}),
			doubleUnderscoreTodoUse("n13", "s1"),
			doubleUnderscoreScriptUse("n14", "s1", "droi-workstream__send_message", map[string]any{"agent_id": "agent-1", "message": "Please check the theme."}),
		}},
		doubleUnderscoreToolResult("n11", "Updated task TASK-7"),
		doubleUnderscoreToolResult("n12", "Created task TASK-8"),
		doubleUnderscoreToolResult("n13", "ok"),
		doubleUnderscoreToolResult("n14", `Sent to agent "gRPC endpoints" (agent-1). Its report arrives.`),
		doubleUnderscoreScriptResult("s1", "completed", 4),
		{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "s3", "name": "Script", "input": map[string]any{"script": script3}},
			doubleUnderscoreScriptUse("n31", "s3", "droi-workstream__update_task", map[string]any{"task_id": "TASK-8", "status": "in_progress"}),
			doubleUnderscoreScriptUse("n32", "s3", "droi-workstream__write_shared_file", map[string]any{"path": "plan.md", "content": "Updated plan"}),
		}},
		doubleUnderscoreToolResult("n31", "Updated task TASK-8"),
		doubleUnderscoreToolResult("n32", "Wrote plan.md"),
		doubleUnderscoreScriptResult("s3", "completed", 2),
		{Role: "assistant", Text: "Updated the plan and delegated the theme audit."},
	}
	return sc
}

func TestDoubleUnderscoreWorkstreamScriptsAndReadOnlyFolding(t *testing.T) {
	h := workstreamsHarnessOf(t, doubleUnderscoreOrchestratorScenario(), &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
	h.openOrchestrator()
	h.until("the folded read-only query", func() bool { return h.hasText("Looked up 1 time") })
	if h.hasText("droi-workstream__") {
		t.Fatalf("a raw double-underscore Workstream name leaked: %q", h.tt.Texts())
	}
	if h.hasText("Script: list_agents") {
		t.Fatalf("the read-only Script stayed a standalone row: %q", h.tt.Texts())
	}
	for _, want := range []string{
		"TASK-7: Updated task",
		"Audit theme: Created task",
		"Messaged gRPC endpoints",
		"TodoWrite",
		"TASK-8: Updated task",
		"plan.md: Wrote shared file",
	} {
		if !h.hasText(want) {
			t.Errorf("clean Workstream row %q missing from %q", want, h.tt.Texts())
		}
	}
	if h.hasText("Script: update_task · write_shared_file") {
		t.Fatalf("the write-only Script kept its shell: %q", h.tt.Texts())
	}
	var summaryLabel string
	for _, txt := range h.tt.Texts() {
		if strings.HasPrefix(txt, "Looked up 1 time") {
			summaryLabel = txt
		}
	}
	if summaryLabel == "" {
		t.Fatalf("no Looked up 1 time summary in %q", h.tt.Texts())
	}
	h.click(summaryLabel)
	h.until("the expanded Script header", func() bool {
		return h.hasText("Script: list_agents") && h.finds("// Check available agents Looked up 1 time")
	})
	if h.hasText("droi-workstream__") {
		t.Fatalf("a raw double-underscore Workstream name leaked after expanding: %q", h.tt.Texts())
	}
	if !h.hasText("Listed available agents") {
		t.Fatalf("the expanded read-only query is not a clean Workstream row: %q", h.tt.Texts())
	}
	h.click("Script: list_agents")
	h.until("the Script detail and output", func() bool {
		return h.hasText("SOURCE") && h.hasText("Available agents: gRPC endpoints, Client switch")
	})
}

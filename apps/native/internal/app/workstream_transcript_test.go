package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

func wsUse(id, name string, input map[string]any) map[string]any {
	return map[string]any{"type": "tool_use", "id": id, "name": "droi-workstream___" + name, "input": input}
}

func wsResult(id, text string, failed bool) fakedaemon.Message {
	return fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": id, "content": text, "isError": failed}}}
}

// orchestratorTalks gives the orchestrator the history of one that started
// agents, asked after them, wrote to one, and heard back.
func orchestratorTalks() fakedaemon.Scenario {
	sc := workstreamsScenario()
	sc.Sessions[1].Messages = []fakedaemon.Message{
		{Role: "user", Text: "Go on"},
		{Role: "assistant", Content: []map[string]any{
			wsUse("t1", "spawn_agent", map[string]any{"title": "Docs sweep", "prompt": "Update the docs for the new API."}),
			wsUse("t2", "spawn_agent", map[string]any{"title": "Billing", "prompt": "Move billing."}),
			wsUse("t3", "spawn_agent", map[string]any{"title": "Too many", "prompt": "One more."}),
			wsUse("t4", "list_agents", map[string]any{}),
			wsUse("t5", "send_message", map[string]any{"agent_id": "agent-1", "message": "Please add **tests**."}),
		}},
		wsResult("t1", `Started agent "Docs sweep" (agent-9). It works in the workspace /Users/dev/pay.`, false),
		wsResult("t2", `Started agent "Billing" (agent-8). It works in the workspace /Users/dev/pay.`, false),
		wsResult("t3", "The agent was not started: no room", true),
		wsResult("t4", "[]", false),
		wsResult("t5", `Sent to agent "gRPC endpoints" (agent-1). Its report arrives as a message.`, false),
		{Role: "user", Text: "[From agent \"gRPC endpoints\" (agent-1)] done\nMoved the first endpoint.\n\nTests pass."},
	}
	return sc
}

// The orchestrator's tools read as what they did, not as MCP calls: agents
// started, listed, written to, and an agent's report as a card that opens.
func TestTheOrchestratorsToolCallsHaveTheirOwnRows(t *testing.T) {
	h := workstreamsHarnessOf(t, orchestratorTalks(), &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
	h.openOrchestrator()
	var header string
	h.until("the Thinking State", func() bool {
		var ok bool
		header, ok = h.findPrefix("Messaged 1 agent · Spawned 2 agents · Looked up 1 time")
		return ok && strings.Contains(header, "1 failed")
	})
	if h.hasText("Steps") || h.hasText("Failed to start") || h.hasText("Docs sweep") {
		t.Fatalf("a failed turn showed its steps before clicking: %q", h.tt.Texts())
	}
	h.click(header)
	h.until("the expanded tool rows", func() bool {
		return h.hasText("Steps") && h.hasText("Docs sweep") && h.hasText("Looked up 1 time") && h.hasText("Failed to start")
	})
	h.click("Failed to start")
	h.until("the failed spawn error", func() bool { return h.hasText("The agent was not started: no room") })
	h.click("Failed to start")
	h.until("the failed spawn closed", func() bool { return !h.hasText("The agent was not started: no room") })
	for _, want := range []string{"Docs sweep", "Billing", "Too many", "Failed to start", "Looked up 1 time", "Messaged gRPC endpoints", "Received message from"} {
		if !h.hasText(want) {
			t.Errorf("no %q in %q", want, h.tt.Texts())
		}
	}
	if h.hasText("droi-workstream") || h.hasText("spawn_agent") {
		t.Errorf("a generic MCP row: %q", h.tt.Texts())
	}
	if h.hasText("Moved the first endpoint.") {
		t.Fatal("the report is open before a click")
	}
	h.shot("workstream-transcript")
	h.tt.Scroll(ui.Point{X: 450, Y: 320}, 0, -800)
	h.frame()
	h.click("Started")
	h.until("the prompt", func() bool { return h.hasText("Update the docs for the new API.") })
	h.click("Started")
	h.until("the prompt hidden", func() bool { return !h.hasText("Update the docs for the new API.") })
	h.tt.Scroll(ui.Point{X: 450, Y: 320}, 0, 2000)
	h.frame()
	h.click("Received message from gRPC endpoints")
	h.until("the report", func() bool { return h.hasText("Moved the first endpoint.") })
}

func TestTheListAgentsRowOpensThePanel(t *testing.T) {
	h := workstreamsHarnessOf(t, orchestratorTalks(), &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
	h.openOrchestrator()
	var header string
	h.until("the summary", func() bool {
		var ok bool
		header, ok = h.findPrefix("Messaged 1 agent · Spawned 2 agents · Looked up 1 time")
		return ok
	})
	h.click(header)
	h.until("the row", func() bool { return h.finds("Looked up 1 time") })
	h.click("Hide panel")
	h.until("the panel gone", func() bool { return h.finds("Show panel") })
	h.click("list_agents")
	h.until("the panel", func() bool { return h.finds("Workstream panel") })
}

func TestAgentsStartedFromAScriptShowAsRows(t *testing.T) {
	sc := workstreamsScenario()
	nested := func(id, title string) map[string]any {
		use := wsUse(id, "spawn_agent", map[string]any{"title": title, "prompt": "Do " + title})
		use["scriptExecution"] = map[string]any{"runId": "s1", "outerToolUseId": "s1"}
		return use
	}
	sc.Sessions[1].Messages = []fakedaemon.Message{
		{Role: "user", Text: "Go on"},
		{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "s1", "name": "Script", "input": map[string]any{"script": "await tools.droi_workstream.spawn_agent({})"}},
			nested("n1", "Alpha"), nested("n2", "Beta"),
		}},
		wsResult("n1", `Started agent "Alpha" (agent-7). It works in the workspace /Users/dev/pay.`, false),
		wsResult("n2", `Started agent "Beta" (agent-6). It works in the workspace /Users/dev/pay.`, false),
		{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "s1", "content": []map[string]any{
			{"type": "text", "text": "[Script completed · 2 calls]"},
			{"type": "text", "text": "{\"toolCallId\":\"s1\",\"status\":\"completed\"}"},
		}}}},
	}
	h := workstreamsHarnessOf(t, sc, &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
	h.openOrchestrator()
	var header string
	h.until("the summary", func() bool {
		var ok bool
		header, ok = h.findPrefix("Spawned 2 agents")
		return ok
	})
	if h.textCount("Alpha") > 0 || h.textCount("Beta") > 1 {
		t.Fatalf("agent chips showed before expanding: %q", h.tt.Texts())
	}
	h.click(header)
	h.until("the Script step and chips", func() bool {
		return h.hasText("Script · spawn_agent") && h.textCount("Alpha") > 0 && h.textCount("Beta") > 1
	})
	h.click("Script · spawn_agent")
	h.until("the nested agent rows", func() bool {
		return h.hasText("Alpha: Started") && h.hasText("Beta: Started")
	})
	if h.hasText("Used") {
		t.Fatalf("a Used row over the agents: %q", h.tt.Texts())
	}
}

func TestAnAgentsReportIsARow(t *testing.T) {
	sc := workstreamsScenario()
	sc.Sessions[2].Messages = []fakedaemon.Message{
		{Role: "user", Text: "Move the endpoint"},
		{Role: "assistant", Content: []map[string]any{wsUse("r1", "report", map[string]any{"kind": "blocked", "message": "Need the proto **schema**."})}},
		wsResult("r1", "The orchestrator has your report.", false),
	}
	h := workstreamsHarnessOf(t, sc, &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
	h.openOrchestrator()
	h.until("the row", func() bool { return h.finds("gRPC endpoints, Idle") })
	h.click("gRPC endpoints, Idle")
	var header string
	h.until("the report summary", func() bool {
		var ok bool
		header, ok = h.findPrefix("Sent 1 report")
		return ok
	})
	h.click(header)
	h.until("the report step", func() bool {
		return h.hasText("Sent report back to the orchestrator") && h.hasText("Blocked")
	})
	h.click("Sent report back to the orchestrator")
	h.until("the message", func() bool { return h.hasText("Need the proto") })
}

func TestARowNamesTheAgentByTheWindowsRecord(t *testing.T) {
	sc := workstreamsScenario()
	sc.Sessions[1].Messages = []fakedaemon.Message{
		{Role: "user", Text: "Go on"},
		{Role: "assistant", Content: []map[string]any{wsUse("t5", "send_message", map[string]any{"agent_id": "agent-1", "message": "hi"})}},
		wsResult("t5", `Sent to agent "gRPC \"endpoints" (agent-1). Its report arrives.`, false),
	}
	h := workstreamsHarnessOf(t, sc, &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
	h.openOrchestrator()
	var header string
	h.until("the summary", func() bool {
		var ok bool
		header, ok = h.findPrefix("Messaged 1 agent")
		return ok
	})
	h.click(header)
	h.until("the step", func() bool { return h.hasText("Messaged gRPC endpoints") })
}

func TestAScriptWithOtherCallsOrFailureFoldsWithVisibleError(t *testing.T) {
	nested := func(id, name string, input map[string]any) map[string]any {
		use := wsUse(id, name, input)
		if name == "Read" {
			use["name"] = "Read"
		}
		use["scriptExecution"] = map[string]any{"runId": "s1", "outerToolUseId": "s1"}
		return use
	}
	build := func(script string, calls []map[string]any, results []fakedaemon.Message, status string, printed ...string) *harness {
		sc := workstreamsScenario()
		msgs := []fakedaemon.Message{{Role: "user", Text: "Go on"},
			{Role: "assistant", Content: append([]map[string]any{{"type": "tool_use", "id": "s1", "name": "Script", "input": map[string]any{"script": script}}}, calls...)}}
		msgs = append(msgs, results...)
		msgs = append(msgs, fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "s1", "content": []map[string]any{
			{"type": "text", "text": "[Script " + status + " · 2 calls]"},
			{"type": "text", "text": "{\"toolCallId\":\"s1\",\"status\":\"" + status + "\"}"},
		}}}})
		if len(printed) > 0 {
			parts := msgs[len(msgs)-1].Content[0]["content"].([]map[string]any)
			msgs[len(msgs)-1].Content[0]["content"] = append([]map[string]any{{"type": "text", "text": printed[0]}}, parts...)
		}
		sc.Sessions[1].Messages = msgs
		h := workstreamsHarnessOf(t, sc, &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
		h.openOrchestrator()
		return h
	}
	mixed := build("// Run\nawait tools.droi_workstream.spawn_agent({ title: 'Alpha' });\nawait tools.Read({ file_path: '/x' });",
		[]map[string]any{nested("n1", "spawn_agent", map[string]any{"title": "Alpha", "prompt": "a"}), nested("n2", "Read", map[string]any{"file_path": "/x"})},
		[]fakedaemon.Message{wsResult("n1", `Started agent "Alpha" (agent-7).`, false), wsResult("n2", "text", false)}, "completed")
	var header string
	mixed.until("the summary", func() bool {
		var ok bool
		header, ok = mixed.findPrefix("Spawned 1 agent · Read 1 file")
		return ok
	})
	mixed.click(header)
	mixed.until("the Script step", func() bool { return mixed.hasText("Script · spawn_agent · Read") })
	mixed.click("Script · spawn_agent · Read")
	mixed.until("the nested rows", func() bool { return mixed.hasText("Alpha: Started") && mixed.hasText("Read: /x") })

	failed := build("// Run\nawait tools.droi_workstream.spawn_agent({ title: 'Alpha' });",
		[]map[string]any{nested("n1", "spawn_agent", map[string]any{"title": "Alpha", "prompt": "a"})},
		[]fakedaemon.Message{wsResult("n1", `Started agent "Alpha" (agent-7).`, false)}, "failed")
	var failedHeader string
	failed.until("the failed summary", func() bool {
		for _, s := range failed.tt.Texts() {
			if strings.Contains(s, "1 failed") {
				failedHeader = s
			}
		}
		return failedHeader != "" && failed.hasText("Go on")
	})
	if failed.hasText("Steps") || failed.hasText("Failed to run Script") || failed.hasText("Alpha: Started") {
		t.Fatalf("a failed Script opened by default: %q", failed.tt.Texts())
	}
	failed.click(failedHeader)
	failed.until("the failed step", func() bool { return failed.hasText("Failed to run Script") })
	if failed.hasText("Alpha: Started") {
		t.Fatalf("the failed Script detail opened by default: %q", failed.tt.Texts())
	}
	failed.click("Failed to run Script")
	failed.until("the Script failure detail", func() bool { return failed.hasText("Alpha: Started") })

	printed := build("// Run\nawait tools.droi_workstream.spawn_agent({ title: 'Alpha' });",
		[]map[string]any{nested("n1", "spawn_agent", map[string]any{"title": "Alpha", "prompt": "a"})},
		[]fakedaemon.Message{wsResult("n1", `Started agent "Alpha" (agent-7).`, false)}, "completed", "hello from the script")
	printed.until("the summary", func() bool {
		var ok bool
		header, ok = printed.findPrefix("Spawned 1 agent")
		return ok
	})
	printed.click(header)
	printed.until("the Script step", func() bool { return printed.hasText("Script · spawn_agent") })
	printed.click("Script · spawn_agent")
	printed.until("the printed output", func() bool { return printed.hasText("hello from the script") })
}

func TestWorkstreamScriptWithTodoWriteAndOutputKeepsCleanRows(t *testing.T) {
	sc := workstreamsScenario()
	nested := func(id, name string, input map[string]any) map[string]any {
		use := wsUse(id, name, input)
		use["scriptExecution"] = map[string]any{"runId": "s1", "outerToolUseId": "s1"}
		return use
	}
	todo := map[string]any{"type": "tool_use", "id": "n3", "name": "TodoWrite", "input": map[string]any{"todos": []any{}}, "scriptExecution": map[string]any{"runId": "s1", "outerToolUseId": "s1"}}
	script := "// Plan and delegate\nawait tools.droi_workstream.create_task({ title: 'Audit theme' });\nawait tools.droi_workstream.spawn_agent({ title: 'Theme worker', prompt: 'Audit' });\nawait tools.TodoWrite({ todos: [] });"
	sc.Sessions[1].Messages = []fakedaemon.Message{
		{Role: "user", Text: "Go on"},
		{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "s1", "name": "Script", "input": map[string]any{"script": script}},
			nested("n1", "create_task", map[string]any{"title": "Audit theme"}),
			nested("n2", "spawn_agent", map[string]any{"title": "Theme worker", "prompt": "Audit"}),
			todo,
		}},
		wsResult("n1", "Created task TASK-1", false),
		wsResult("n2", `Started agent "Theme worker" (agent-7). It works in /Users/dev/pay.`, false),
		{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "n3", "content": "ok"}}},
		{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "s1", "content": []map[string]any{
			{"type": "text", "text": "Created task and started the worker."},
			{"type": "text", "text": "[Script completed · 3 calls]"},
			{"type": "text", "text": `{"toolCallId":"s1","status":"completed"}`},
		}}}},
		{Role: "assistant", Text: "Done."},
	}
	h := workstreamsHarnessOf(t, sc, &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
	h.openOrchestrator()
	var header string
	h.until("the summary", func() bool {
		var ok bool
		header, ok = h.findPrefix("Created 1 task · Spawned 1 agent")
		return ok
	})
	h.click(header)
	h.until("the Script step and chips", func() bool {
		return h.hasText("Script · create_task · spawn_agent · TodoWrite") && h.hasText("Audit theme") && h.hasText("Theme worker")
	})
	if h.hasText("droi-workstream") {
		t.Fatalf("a raw Workstream MCP row leaked: %q", h.tt.Texts())
	}
	h.click("Script · create_task · spawn_agent · TodoWrite")
	h.until("the Script detail", func() bool {
		return h.hasText("SOURCE") && h.hasText("Created task and started the worker.") &&
			h.hasText("Audit theme: Created task") && h.hasText("Theme worker: Started") && h.hasText("TodoWrite")
	})
}

func TestRenameAgentStepsShowTitlesAndFailure(t *testing.T) {
	sc := workstreamsScenario()
	sc.Sessions[1].Messages = []fakedaemon.Message{
		{Role: "user", Text: "Rename them"},
		{Role: "assistant", Content: []map[string]any{
			wsUse("r1", "rename_agent", map[string]any{"agent_id": "agent-1", "title": "gRPC API"}),
			wsUse("r2", "rename_agent", map[string]any{"agent_id": "agent-2", "title": "SDK switch"}),
		}},
		wsResult("r1", `Renamed agent "gRPC API" (agent-1) (was "gRPC endpoints").`, false),
		wsResult("r2", `The user renamed agent "Client switch" (agent-2), so its title stays.`, true),
	}
	h := workstreamsHarnessOf(t, sc, &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
	h.openOrchestrator()
	var header string
	h.until("the failed summary", func() bool {
		var ok bool
		header, ok = h.findPrefix("Ran 1 tool")
		return ok && strings.Contains(header, "1 failed")
	})
	if h.hasText("Steps") || h.hasText("Renamed gRPC API") || h.hasText("Failed to rename SDK switch") || h.hasText("The user renamed agent") {
		t.Fatalf("a failed rename opened by default: %q", h.tt.Texts())
	}
	h.click(header)
	h.until("the rename steps", func() bool {
		return h.hasText("Steps") && h.hasText("Renamed gRPC API") && h.hasText("Failed to rename SDK switch")
	})
	if h.hasText("The user renamed agent") {
		t.Fatalf("the failed rename step opened by default: %q", h.tt.Texts())
	}
	h.click("Failed to rename SDK switch")
	h.until("the failure reason", func() bool { return h.hasText("The user renamed agent") })
	h.click(header)
	h.until("collapsed", func() bool { return !h.hasText("Renamed gRPC API") && !h.hasText("The user renamed agent") })
	h.click(header)
	h.until("expanded", func() bool { return h.hasText("Renamed gRPC API") && h.hasText("Failed to rename SDK switch") })
}

func TestOrchestratorTranscriptFoldsConsecutiveActivity(t *testing.T) {
	sc := workstreamsScenario()
	sc.Sessions[1].Messages = []fakedaemon.Message{
		{Role: "user", Text: "Inspect and delegate"},
		{Role: "assistant", Content: []map[string]any{
			{"type": "thinking", "thinking": "Checking files first.", "signature": "sig1"},
			{"type": "tool_use", "id": "t1", "name": "Read", "input": map[string]any{"file_path": "/a.go"}},
			{"type": "tool_use", "id": "t2", "name": "Grep", "input": map[string]any{"pattern": "foo"}},
		}},
		wsResult("t1", "ok", false),
		wsResult("t2", "boom", true),
		{Role: "assistant", Content: []map[string]any{
			wsUse("s1", "spawn_agent", map[string]any{"title": "Worker", "prompt": "Do it"}),
		}},
		wsResult("s1", `Started agent "Worker" (agent-9).`, false),
		{Role: "assistant", Content: []map[string]any{{"type": "text", "text": "Delegated to Worker."}}},
	}
	sc.Sessions[2].Messages = []fakedaemon.Message{
		{Role: "user", Text: "Run checks"},
		{Role: "assistant", Content: []map[string]any{
			{"type": "thinking", "thinking": "Agent thinking.", "signature": "sig2"},
			{"type": "tool_use", "id": "a1", "name": "Read", "input": map[string]any{"file_path": "/b.go"}},
		}},
		wsResult("a1", "ok", false),
	}
	h := workstreamsHarnessOf(t, sc, &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
	h.openOrchestrator()
	var summaryLabel string
	h.until("activity summary", func() bool {
		for _, txt := range h.tt.Texts() {
			if strings.HasPrefix(txt, "Spawned 1 agent · Read 1 file") && strings.Contains(txt, "1 failed") {
				summaryLabel = txt
				return true
			}
		}
		return false
	})
	if summaryLabel == "" || !h.hasText("Worker") || !h.hasText("Delegated to Worker.") {
		t.Fatalf("activity summary or rows missing: %q", h.tt.Texts())
	}
	if h.hasText("Steps") || h.hasText("Reasoning") || h.hasText("Read: /a.go") || h.hasText("Failed to run Grep") || h.hasText("boom") {
		t.Fatalf("a failed turn showed its steps before clicking: %q", h.tt.Texts())
	}
	h.click(summaryLabel)
	h.until("the expanded failed segment", func() bool {
		return h.hasText("Steps") && h.hasText("Failed to run Grep")
	})
	if h.hasText("boom") {
		t.Fatalf("the failed Grep step opened by default: %q", h.tt.Texts())
	}
	h.click("Failed to run Grep")
	h.until("the failed Grep step", func() bool { return h.hasText("boom") })
	h.click("Thought")
	h.until("thinking text", func() bool { return h.hasText("Checking files first.") })

	// An agent tab uses the same Thinking State syntax.
	h.until("the agent's row", func() bool { return h.finds("gRPC endpoints, Idle") })
	h.click("gRPC endpoints, Idle")
	var agentHeader string
	h.until("agent transcript", func() bool {
		var ok bool
		agentHeader, ok = h.findPrefix("Read 1 file · ")
		return ok
	})
	if h.hasText("Used Read") || h.hasText("Activity ·") {
		t.Fatalf("agent tab kept the old summary syntax: %q", h.tt.Texts())
	}
	h.click(agentHeader)
	h.until("agent timeline", func() bool { return h.hasText("Steps") && h.hasText("Read 1 file") && h.hasText("b.go") })
}

func TestAgentTranscriptRendersFromOrchestratorAsCollapsibleCard(t *testing.T) {
	sc := workstreamsScenario()
	sc.Sessions[2].Messages = []fakedaemon.Message{
		{Role: "user", Text: "[From orchestrator]\nImplement the gRPC **charges** handler."},
		{Role: "assistant", Text: "On it."},
	}
	h := workstreamsHarnessOf(t, sc, &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
	h.openOrchestrator()
	h.until("the agent's row", func() bool { return h.finds("gRPC endpoints, Idle") })
	h.click("gRPC endpoints, Idle")
	h.until("from orchestrator card", func() bool {
		return h.finds("From orchestrator") && h.hasText("Implement the gRPC charges handler.") && h.hasText("On it.")
	})
	h.click("From orchestrator")
	h.until("collapsed orchestrator card", func() bool {
		return h.finds("From orchestrator") && !h.hasText("Implement the gRPC charges handler.")
	})
}

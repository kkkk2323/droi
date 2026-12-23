package sessionview

import (
	"encoding/json"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
	"github.com/kkkk2323/droi/apps/native/pkg/subagents"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

func waitForMsg(t *testing.T, id string, at float64, content ...map[string]any) protocol.FactoryDroidMessage {
	t.Helper()
	return activityRegressionMsg(t, id, protocol.MessageRoleAssistant, at, content...)
}

func waitForResult(t *testing.T, id string, at float64, content ...map[string]any) protocol.FactoryDroidMessage {
	t.Helper()
	return activityRegressionMsg(t, id, protocol.MessageRoleTool, at, content...)
}

func waitForContent(texts ...string) []map[string]any {
	out := make([]map[string]any, len(texts))
	for i, text := range texts {
		out[i] = map[string]any{"type": "text", "text": text}
	}
	return out
}

func TestWaitForScriptTargetUsesWaitStep(t *testing.T) {
	t.Parallel()
	msgs := []protocol.FactoryDroidMessage{
		activityRegressionMsg(t, "u1", protocol.MessageRoleUser, 1000,
			map[string]any{"type": "text", "text": "go"}),
		waitForMsg(t, "a1", 2000,
			map[string]any{"type": "tool_use", "id": "s1", "name": transcript.ScriptTool, "input": map[string]any{"script": "await tools.Read({})"}},
			map[string]any{"type": "tool_use", "id": "n1", "name": "Read", "input": map[string]any{"file_path": "/repo/a.go"},
				"scriptExecution": map[string]any{"runId": "s1", "outerToolUseId": "s1"}}),
		waitForResult(t, "t1", 3000,
			map[string]any{"type": "tool_result", "toolUseId": "n1", "content": "package a"}),
		waitForResult(t, "t2", 4000,
			map[string]any{"type": "tool_result", "toolUseId": "s1", "content": waitForContent(`{"toolCallId":"s1","status":"running"}`)}),
		waitForMsg(t, "a2", 5000,
			map[string]any{"type": "tool_use", "id": "w1", "name": transcript.WaitForTool, "input": map[string]any{"id": "s1", "action": "wait"}}),
		waitForResult(t, "t3", 6000,
			map[string]any{"type": "tool_result", "toolUseId": "w1", "content": waitForContent("finished", `{"toolCallId":"s1","status":"completed"}`)}),
	}
	entries := transcript.Build(msgs)
	rows := newViewForRows().cachedRows(entries, "", false)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 {
		t.Fatalf("groups = %d, want 1", len(groups))
	}
	g := groups[0]
	if len(g.items) != 2 || g.items[0].kind != actScript || g.items[1].kind != actWait {
		t.Fatalf("items = %+v", g.items)
	}
	if len(g.steps) != 2 || g.steps[0].kind != stepScript || g.steps[1].kind != stepWait {
		t.Fatalf("steps = %+v", g.steps)
	}
	if g.steps[1].call == nil || g.steps[1].call.Use.Name != transcript.WaitForTool {
		t.Fatalf("wait step call = %+v", g.steps[1].call)
	}
	if got := activityStepDoneLabel(&g.steps[1]); got != "Waited for Script" {
		t.Errorf("wait step label = %q", got)
	}
}

func TestWaitForNestedTargetDoesNotCloseTheWholeScript(t *testing.T) {
	t.Parallel()
	msgs := []protocol.FactoryDroidMessage{
		activityRegressionMsg(t, "u1", protocol.MessageRoleUser, 1000,
			map[string]any{"type": "text", "text": "go"}),
		waitForMsg(t, "a1", 2000,
			map[string]any{"type": "tool_use", "id": "s1", "name": transcript.ScriptTool, "input": map[string]any{"script": "await tools.Read({})"}}),
		waitForResult(t, "t1", 3000,
			map[string]any{"type": "tool_result", "toolUseId": "s1", "content": waitForContent(`{"toolCallId":"s1","status":"running"}`)}),
		waitForMsg(t, "a2", 4000,
			map[string]any{"type": "tool_use", "id": "w1", "name": transcript.WaitForTool, "input": map[string]any{"id": "s1_0", "action": "wait"}}),
		waitForResult(t, "t2", 5000,
			map[string]any{"type": "tool_result", "toolUseId": "w1", "content": waitForContent(`{"toolCallId":"s1_0","status":"completed"}`)}),
	}
	entries := transcript.Build(msgs)
	wait := waitForTestFindCall(entries, "w1")
	if wait == nil || !wait.Lifecycle || !wait.WaitNested {
		t.Fatalf("nested WaitFor binding = %+v", wait)
	}
	rows := newViewForRows().cachedRows(entries, "", true)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 {
		t.Fatalf("groups = %d, want 1", len(groups))
	}
	g := groups[0]
	if !g.running || g.current.kind != curScript {
		t.Fatalf("Script closed early after nested WaitFor: running=%v current=%+v steps=%+v", g.running, g.current, g.steps)
	}
	if len(g.items) < 1 || !g.items[0].running {
		t.Fatalf("Script item stopped early: %+v", g.items)
	}
}

func waitForTestFindCall(entries []*transcript.Entry, id string) *transcript.ToolCall {
	var find func([]*transcript.ToolCall) *transcript.ToolCall
	find = func(calls []*transcript.ToolCall) *transcript.ToolCall {
		for _, c := range calls {
			if c.Use.ID == id {
				return c
			}
			if n := find(c.Nested); n != nil {
				return n
			}
		}
		return nil
	}
	for _, e := range entries {
		for _, b := range e.Blocks {
			if b.Call != nil && b.Call.Use.ID == id {
				return b.Call
			}
			if n := find(b.Calls); n != nil {
				return n
			}
		}
	}
	return nil
}

func TestWaitForNonScriptTargetsStayOrdinaryTools(t *testing.T) {
	t.Parallel()
	for _, target := range []string{"task-1", "97178"} {
		t.Run(target, func(t *testing.T) {
			msgs := []protocol.FactoryDroidMessage{
				activityRegressionMsg(t, "u1", protocol.MessageRoleUser, 1000,
					map[string]any{"type": "text", "text": "check"}),
				waitForMsg(t, "a1", 2000,
					map[string]any{"type": "tool_use", "id": "w1", "name": transcript.WaitForTool,
						"input": map[string]any{"id": target, "action": "status"}}),
				waitForResult(t, "t1", 3000,
					map[string]any{"type": "tool_result", "toolUseId": "w1", "content": "Status: running"}),
			}
			entries := transcript.Build(msgs)
			wait := waitForTestFindCall(entries, "w1")
			if wait == nil || wait.Lifecycle || wait.WaitNested {
				t.Fatalf("non-Script WaitFor = %+v", wait)
			}
			if got := activityItemKindOf(wait); got != actTool {
				t.Fatalf("kind = %v, want actTool", got)
			}
			rows := newViewForRows().cachedRows(entries, "", true)
			if len(activitySummaryRows(rows)) != 0 {
				t.Fatalf("non-Script WaitFor folded into a Signal wait step: %+v", rows)
			}
			var callRows int
			for _, r := range rows {
				if r.kind == rowCall && r.call == wait {
					callRows++
				}
			}
			if callRows != 1 {
				t.Fatalf("ordinary tool rows = %d, want 1: %+v", callRows, rows)
			}
			if got := transcript.Summary(wait); got != "id: "+target+" · action: status" {
				t.Errorf("summary = %q", got)
			}
		})
	}

	// A failed non-Script WaitFor is an ordinary tool failure, not a Script envelope.
	yes := true
	failed := &transcript.ToolCall{
		Use:    protocol.ToolUse{ID: "w2", Name: transcript.WaitForTool},
		Input:  map[string]any{"id": "task-1", "action": "wait"},
		Result: &protocol.ToolResult{IsError: &yes, Content: json.RawMessage(`"Task failed"`)},
	}
	if transcript.HasScriptEnvelope(failed) {
		t.Error("failed WaitFor result treated as a Script envelope")
	}
	if got := activityItemKindOf(failed); got != actTool {
		t.Errorf("failed non-Script WaitFor kind = %v, want actTool", got)
	}
}

func TestWaitForFailedLabelUsesActualToolName(t *testing.T) {
	t.Parallel()
	for _, name := range []string{transcript.WaitForTool, transcript.WaitForScriptTool} {
		step := &thinkingStep{kind: stepWait, call: &transcript.ToolCall{Use: protocol.ToolUse{Name: name}}}
		if got, want := activityStepFailedLabel(step), "Failed to run "+name; got != want {
			t.Errorf("failed wait label = %q, want %q", got, want)
		}
	}
}

func TestWaitForSubagentTargetOnlyMatchesSubagentLinks(t *testing.T) {
	t.Parallel()
	v := newViewForRows()
	v.env.OpenSession = func(string) {}
	links := &subagents.Links{
		Latest: map[string]string{"child-session-id": "task-call"},
		ByToolUse: map[string]sessions.Summary{
			"task-call": {Title: "Worker: Translate"},
		},
	}
	wait := func(id string) (string, string) {
		return v.taskTarget(&transcript.ToolCall{
			Use:   protocol.ToolUse{Name: transcript.WaitForTool},
			Input: map[string]any{"id": id, "action": "status"},
		}, links)
	}
	if id, title := wait("child-session-id"); id != "child-session-id" || title != "Worker: Translate" {
		t.Errorf("subagent WaitFor target = %q, %q", id, title)
	}
	if id, title := wait("s1_0"); id != "" || title != "" {
		t.Errorf("Script id matched a subagent: %q, %q", id, title)
	}
	if id, title := wait("97178"); id != "" || title != "" {
		t.Errorf("PID matched a subagent: %q, %q", id, title)
	}
}
func TestWaitForUIScriptTargetShowsScriptDetail(t *testing.T) {
	h := newHarness(t, thinkingScenario(
		fakedaemon.Message{Role: "user", Text: "wait for the script"},
		fakedaemon.Message{Role: "assistant", Content: []map[string]any{
			thinkingToolUse("s1", transcript.ScriptTool, map[string]any{"script": "await tools.Read({})"}),
		}},
		fakedaemon.Message{Role: "tool", Content: []map[string]any{
			{"type": "tool_result", "toolUseId": "s1", "content": []map[string]any{{"type": "text", "text": `{"toolCallId":"s1","status":"running"}`}}},
		}},
		fakedaemon.Message{Role: "assistant", Content: []map[string]any{
			thinkingToolUse("w1", transcript.WaitForTool, map[string]any{"id": "s1", "action": "wait"}),
		}},
		fakedaemon.Message{Role: "tool", Content: []map[string]any{
			{"type": "tool_result", "toolUseId": "w1", "content": []map[string]any{
				{"type": "text", "text": "finished output"},
				{"type": "text", "text": `{"toolCallId":"s1","status":"completed"}`},
			}},
		}},
		fakedaemon.Message{Role: "assistant", Text: "Done."},
	))
	h.until("the completed summary", func() bool { return h.hasText("Done.") })
	h.clickPrefix("Ran script")
	h.until("the WaitFor script step", func() bool { return h.hasText("Waited for Script") })
	h.click("Waited for Script")
	h.until("the WaitFor script detail", func() bool { return h.hasText("OUTPUT") && h.hasText("finished output") })
}

func TestWaitForUINonScriptTargetIsAnOrdinaryToolRow(t *testing.T) {
	h := newHarness(t, thinkingScenario(
		fakedaemon.Message{Role: "user", Text: "check the process"},
		fakedaemon.Message{Role: "assistant", Content: []map[string]any{
			thinkingToolUse("w1", transcript.WaitForTool, map[string]any{"id": "97178", "action": "status"}),
		}},
		thinkingToolResult("w1", "Process still running"),
		fakedaemon.Message{Role: "assistant", Text: "Still running."},
	))
	h.until("the ordinary WaitFor row", func() bool {
		return h.hasText("WaitFor") && !h.hasText("Waited for Script") && !h.hasText("Waiting for Script")
	})
	if err := h.tt.Click("WaitFor: id: 97178 · action: status"); err != nil {
		t.Fatalf("click WaitFor row: %v; texts %q; access %+v", err, h.tt.Texts(), h.tt.AccessAll())
	}
	h.frame()
	h.until("the WaitFor input and output", func() bool {
		return h.hasText("Process still running") && h.hasText("id") && h.hasText("97178")
	})
}

package transcript

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/protocol"
)

func TestIsWaitToolAndScriptRunOf(t *testing.T) {
	t.Parallel()
	if !IsWaitTool(WaitForTool) || !IsWaitTool(WaitForScriptTool) || IsWaitTool(TaskTool) || IsWaitTool(ScriptTool) {
		t.Fatal("IsWaitTool")
	}
	wait := protocol.ToolUse{ID: "w1", Name: WaitForTool}
	eq(t, ScriptRunOf(wait, map[string]any{"id": " s1 "}), "s1")
	eq(t, ScriptRunOf(wait, map[string]any{"toolCallId": "s2"}), "s2")
	eq(t, ScriptRunOf(wait, map[string]any{"id": "task-1"}), "task-1")
	legacy := protocol.ToolUse{ID: "w2", Name: WaitForScriptTool}
	eq(t, ScriptRunOf(legacy, map[string]any{"toolCallId": "run-1"}), "run-1")
	eq(t, ScriptRunOf(legacy, map[string]any{"id": "run-2"}), "run-2")
	eq(t, ScriptRunOf(protocol.ToolUse{ID: "s1", Name: ScriptTool}, nil), "s1")
	nested := protocol.ToolUse{ID: "n1", Name: "Read", ScriptExecution: &protocol.ToolUseScriptExecution{OuterToolUseID: "s1"}}
	eq(t, ScriptRunOf(nested, map[string]any{"id": "s1"}), "")
}

func TestScriptWatchOfNestedIDsAndNonScriptIDs(t *testing.T) {
	t.Parallel()
	known := func(id string) bool { return id == "s1" || id == "run_1" }
	wait := func(input map[string]any) (string, bool) {
		return ScriptWatchOf(protocol.ToolUse{ID: "w", Name: WaitForTool}, input, known)
	}
	run, nested := wait(map[string]any{"id": "s1"})
	eq(t, []any{run, nested}, []any{"s1", false})
	run, nested = wait(map[string]any{"id": "s1_0"})
	eq(t, []any{run, nested}, []any{"s1", true})
	run, nested = wait(map[string]any{"id": "s1_12"})
	eq(t, []any{run, nested}, []any{"s1", true})
	run, nested = wait(map[string]any{"id": "task_1"})
	eq(t, []any{run, nested}, []any{"", false})
	run, nested = wait(map[string]any{"id": "12345"})
	eq(t, []any{run, nested}, []any{"", false})
	run, nested = wait(map[string]any{"id": "s1_0_1"})
	eq(t, []any{run, nested}, []any{"", false})
	run, nested = wait(map[string]any{"id": "s1_abc"})
	eq(t, []any{run, nested}, []any{"", false})
	// An exact known id that itself ends in _<digits> is the whole run.
	run, nested = wait(map[string]any{"id": "run_1"})
	eq(t, []any{run, nested}, []any{"run_1", false})
	run, nested = wait(map[string]any{"id": "run_1_0"})
	eq(t, []any{run, nested}, []any{"run_1", true})
	// WaitForScript always binds its direct target, even when no Script call
	// is present in the loaded transcript.
	run, nested = ScriptWatchOf(protocol.ToolUse{ID: "w", Name: WaitForScriptTool}, map[string]any{"toolCallId": "gone"}, known)
	eq(t, []any{run, nested}, []any{"gone", false})
	run, nested = ScriptWatchOf(protocol.ToolUse{ID: "w", Name: WaitForTool}, map[string]any{"id": "s1"}, nil)
	eq(t, []any{run, nested}, []any{"", false})
}

func waitForNestedMsg(id, name, outer string) protocol.FactoryDroidMessage {
	return msg("assistant", `[{"type":"tool_use","id":"`+id+`","name":"`+name+`","input":{},"scriptExecution":{"runId":"`+outer+`","outerToolUseId":"`+outer+`"}}]`)
}

func waitForTestCall(entries []*Entry, id string) *ToolCall {
	var find func([]*ToolCall) *ToolCall
	find = func(calls []*ToolCall) *ToolCall {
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
			if b.Call != nil {
				if b.Call.Use.ID == id {
					return b.Call
				}
				if n := find(b.Call.Nested); n != nil {
					return n
				}
			}
			if n := find(b.Calls); n != nil {
				return n
			}
		}
	}
	return nil
}

func TestWaitForBindsScriptRunsAndIgnoresOtherTargets(t *testing.T) {
	t.Parallel()
	msgs := []protocol.FactoryDroidMessage{
		msg("user", `[{"type":"text","text":"go"}]`),
		msg("assistant", `[{"type":"tool_use","id":"s1","name":"Script","input":{"script":"await tools.Read({})"}}]`),
		waitForNestedMsg("s1-1", "Read", "s1"),
		msg("assistant", `[{"type":"tool_use","id":"w1","name":"WaitFor","input":{"id":"s1","action":"wait"}}]`),
		waitForNestedMsg("s1-2", "Execute", "s1"),
		msg("assistant", `[{"type":"tool_use","id":"w2","name":"WaitFor","input":{"id":"s1_0","action":"wait"}}]`),
		waitForNestedMsg("s1-3", "Grep", "s1"),
		msg("assistant", `[{"type":"tool_use","id":"w3","name":"WaitFor","input":{"id":"task_1","action":"status"}}]`),
		waitForNestedMsg("s1-4", "LS", "s1"),
	}
	es := Build(msgs)
	script := waitForTestCall(es, "s1")
	w1 := waitForTestCall(es, "w1")
	w2 := waitForTestCall(es, "w2")
	w3 := waitForTestCall(es, "w3")
	if script == nil || w1 == nil || w2 == nil || w3 == nil {
		t.Fatalf("calls missing: %+v", es)
	}
	eq(t, callIDs(script.Nested), []string{"s1-1"})
	eq(t, []any{w1.Lifecycle, w1.WaitNested, callIDs(w1.Nested)}, []any{true, false, []string{"s1-2"}})
	eq(t, []any{w2.Lifecycle, w2.WaitNested, callIDs(w2.Nested)}, []any{true, true, []string{"s1-3", "s1-4"}})
	eq(t, []any{w3.Lifecycle, w3.WaitNested, w3.Nested == nil}, []any{false, false, true})
}

func TestWaitForMatchesReferenceAsMessagesGrow(t *testing.T) {
	t.Parallel()
	msgs := []protocol.FactoryDroidMessage{
		msg("user", `[{"type":"text","text":"go"}]`),
		msg("assistant", `[{"type":"tool_use","id":"s1","name":"Script","input":{"script":"await tools.Read({})"}}]`),
		waitForNestedMsg("s1-1", "Read", "s1"),
		msg("tool", `[{"type":"tool_result","toolUseId":"s1","content":[{"type":"text","text":"{\"toolCallId\":\"s1\",\"status\":\"running\"}"}]}]`),
		msg("assistant", `[{"type":"tool_use","id":"w1","name":"WaitFor","input":{"id":"s1","action":"wait"}}]`),
		waitForNestedMsg("s1-2", "Execute", "s1"),
		msg("assistant", `[{"type":"tool_use","id":"w2","name":"WaitFor","input":{"id":"s1_0","action":"wait"}}]`),
		waitForNestedMsg("s1-3", "Grep", "s1"),
		msg("assistant", `[{"type":"tool_use","id":"w3","name":"WaitFor","input":{"id":"task_1","action":"status"}}]`),
		msg("tool", `[{"type":"tool_result","toolUseId":"w3","content":"Status: running"}]`),
		waitForNestedMsg("s1-4", "LS", "s1"),
		msg("assistant", `[{"type":"tool_use","id":"run_1","name":"Script","input":{"script":"await tools.Read({})"}}]`),
		msg("assistant", `[{"type":"tool_use","id":"w4","name":"WaitFor","input":{"id":"run_1"}}]`),
		waitForNestedMsg("run_1-1", "Read", "run_1"),
		msg("assistant", `[{"type":"tool_use","id":"w5","name":"WaitFor","input":{"id":"run_1_0"}}]`),
		waitForNestedMsg("run_1-2", "Execute", "run_1"),
	}
	var b Builder
	for k := 1; k <= len(msgs); k++ {
		got, want := b.Build(msgs[:k]), referenceBuild(msgs[:k])
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("prefix %d differs from reference:\n got %s\nwant %s", k, describeEntries(got), describeEntries(want))
		}
	}
}

func describeEntries(es []*Entry) string {
	b, _ := json.Marshal(es)
	return string(b)
}

func TestWaitForScriptSummaryPartsAndEnvelope(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		input string
		want  string
	}{
		{`{"id":"s1"}`, "continued"},
		{`{"id":"s1","action":"wait"}`, "continued"},
		{`{"id":"s1","action":"status"}`, "checked"},
		{`{"id":"s1","action":"kill"}`, "stopped"},
		{`{"id":"s1","kill":true}`, "stopped"},
	} {
		eq(t, ScriptSummary(call(WaitForTool, tc.input)), tc.want)
	}
	parts := &ToolCall{Use: protocol.ToolUse{Name: WaitForTool}, Input: map[string]any{"id": "task-1", "action": "status"}}
	eq(t, SummaryParts(parts), []SummaryPart{{Key: "id", Value: "task-1"}, {Key: "action", Value: "status"}})
	eq(t, Summary(parts), "id: task-1 · action: status")
	legacy := &ToolCall{Use: protocol.ToolUse{Name: WaitForScriptTool}, Input: map[string]any{"toolCallId": "s1", "kill": true}}
	eq(t, SummaryParts(legacy), []SummaryPart{{Key: "id", Value: "s1"}, {Key: "action", Value: "kill"}})

	if !HasScriptEnvelope(call(WaitForTool, `{"id":"s1"}`, `"{\"toolCallId\":\"s1\",\"status\":\"completed\"}"`)) {
		t.Error("valid Script envelope not detected")
	}
	if HasScriptEnvelope(call(WaitForTool, `{"id":"task-1"}`, `"plain output"`)) ||
		HasScriptEnvelope(call(WaitForTool, `{"id":"task-1"}`, `"boom"`, "error")) ||
		HasScriptEnvelope(call(WaitForTool, `{"id":"s1"}`)) {
		t.Error("plain or error result treated as Script envelope")
	}
}

func TestJobsWaitForEndsScriptAndNestedWaitDoesNot(t *testing.T) {
	t.Parallel()
	running := []map[string]any{{"type": "text", "text": `{"toolCallId":"s7","status":"running"}`}}
	base := []protocol.FactoryDroidMessage{
		msg("assistant", `[{"type":"tool_use","id":"s7","name":"Script","input":{"script":"await tools.Read({})"}}]`),
		msg("tool", resultOf("s7", running), at(2000)),
	}
	waited := append(append([]protocol.FactoryDroidMessage{}, base...),
		msg("assistant", `[{"type":"tool_use","id":"w1","name":"WaitFor","input":{"id":"s7","action":"wait"}}]`),
		msg("tool", resultOf("w1", []map[string]any{{"type": "text", "text": `{"toolCallId":"s7","status":"failed","error":"boom"}`}}), at(3000)))
	j := Jobs(waited)[0]
	eq(t, []any{j.Done, j.Status, j.EndedAt, j.Failed()}, []any{true, "failed", 3000.0, true})

	var jr JobReader
	for k := 1; k <= len(waited); k++ {
		eq(t, jr.Read(waited[:k]), Jobs(waited[:k]))
	}

	// Waiting on one nested call <runId>_<n> does not end the whole Script.
	nestedWait := append(append([]protocol.FactoryDroidMessage{}, base...),
		msg("assistant", `[{"type":"tool_use","id":"w2","name":"WaitFor","input":{"id":"s7_0","action":"wait"}}]`),
		msg("tool", resultOf("w2", []map[string]any{{"type": "text", "text": `{"toolCallId":"s7_0","status":"completed"}`}}), at(3500)))
	j = Jobs(nestedWait)[0]
	eq(t, []any{j.Done, j.Status}, []any{false, ""})
}
func TestReadJobMessageWaitForMatchesReference(t *testing.T) {
	t.Parallel()
	msg := protocol.FactoryDroidMessage{
		ID:        "m-wait",
		Role:      protocol.MessageRoleAssistant,
		CreatedAt: 10,
		Content: []protocol.ContentBlock{
			{Type: protocol.ContentBlockTypeToolUse, Raw: json.RawMessage(`{"type":"tool_use","id":"w1","name":"WaitFor","input":{"id":"s1","action":"wait"}}`)},
			{Type: protocol.ContentBlockTypeToolResult, Raw: json.RawMessage(`{"type":"tool_result","toolUseId":"w1","content":[{"type":"text","text":"finished"},{"type":"text","text":"{\"toolCallId\":\"s1\",\"status\":\"completed\"}"}]}`)},
		},
	}
	got, want := readJobMessage(&msg), refReadJobMessage(&msg)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("readJobMessage = %#v, want %#v", got, want)
	}
	if got == nil || len(got.steps) != 2 || !got.steps[0].isUse || got.steps[1].run != "s1" || got.steps[1].status != "completed" {
		t.Fatalf("WaitFor job steps = %#v", got)
	}
	plain := protocol.FactoryDroidMessage{
		ID:        "m-plain",
		Role:      protocol.MessageRoleAssistant,
		CreatedAt: 11,
		Content: []protocol.ContentBlock{
			{Type: protocol.ContentBlockTypeToolUse, Raw: json.RawMessage(`{"type":"tool_use","id":"w2","name":"WaitFor","input":{"id":"12345","action":"status"}}`)},
			{Type: protocol.ContentBlockTypeToolResult, Raw: json.RawMessage(`{"type":"tool_result","toolUseId":"w2","content":"still running"}`)},
		},
	}
	if got, want := readJobMessage(&plain), refReadJobMessage(&plain); !reflect.DeepEqual(got, want) {
		t.Fatalf("plain WaitFor = %#v, want %#v", got, want)
	}
}

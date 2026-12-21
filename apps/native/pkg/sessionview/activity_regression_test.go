package sessionview

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

func (h *harness) clickPrefix(prefix string) {
	h.t.Helper()
	for _, s := range h.tt.Texts() {
		if strings.HasPrefix(s, prefix) {
			h.click(s)
			return
		}
	}
	h.t.Fatalf("no text starting with %q in %q", prefix, h.tt.Texts())
}

func (h *harness) click(name string) {
	h.t.Helper()
	if err := h.tt.Click(name); err != nil {
		h.t.Fatalf("click %q: %v; texts %q", name, err, h.tt.Texts())
	}
	h.frame()
}

func activityRegressionMsg(t *testing.T, id string, role protocol.MessageRole, at float64, content ...map[string]any) protocol.FactoryDroidMessage {
	t.Helper()
	raw, err := json.Marshal(content)
	if err != nil {
		t.Fatal(err)
	}
	var blocks []protocol.ContentBlock
	if err := json.Unmarshal(raw, &blocks); err != nil {
		t.Fatal(err)
	}
	return protocol.FactoryDroidMessage{ID: id, Role: role, Content: blocks, CreatedAt: at, UpdatedAt: at}
}

func activitySummaryRows(rows []transcriptRow) []*activityGroup {
	var out []*activityGroup
	for _, r := range rows {
		if r.kind == rowActivitySummary && r.activity != nil {
			out = append(out, r.activity)
		}
	}
	return out
}

func TestActivitySummaryUsesRealMergedEntryTimestamps(t *testing.T) {
	t.Parallel()
	msgs := []protocol.FactoryDroidMessage{
		activityRegressionMsg(t, "u1", protocol.MessageRoleUser, 1000,
			map[string]any{"type": "text", "text": "go"}),
		activityRegressionMsg(t, "a1", protocol.MessageRoleAssistant, 1000,
			map[string]any{"type": "tool_use", "id": "task1", "name": "Task", "input": map[string]any{"description": "delegate"}}),
		activityRegressionMsg(t, "t1", protocol.MessageRoleTool, 601000,
			map[string]any{"type": "tool_result", "toolUseId": "task1", "content": "done"}),
		activityRegressionMsg(t, "a2", protocol.MessageRoleAssistant, 601000,
			map[string]any{"type": "thinking", "thinking": "check", "signature": "sig", "durationMs": 1000},
			map[string]any{"type": "tool_use", "id": "r1", "name": "Read", "input": map[string]any{"file_path": "/repo/a.go"}}),
		activityRegressionMsg(t, "t2", protocol.MessageRoleTool, 606000,
			map[string]any{"type": "tool_result", "toolUseId": "r1", "content": "package a"}),
		activityRegressionMsg(t, "a3", protocol.MessageRoleAssistant, 606000,
			map[string]any{"type": "text", "text": "done"}),
	}
	entries := transcript.Build(msgs)
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want user + one merged assistant entry", len(entries))
	}
	e := entries[1]
	if e.CreatedAt != 606000 {
		t.Fatalf("merged entry CreatedAt = %v, want 606000", e.CreatedAt)
	}
	if len(e.Blocks) != 4 || e.Blocks[0].Kind != transcript.Subagent || e.Blocks[1].Kind != transcript.Thinking || e.Blocks[2].Kind != transcript.Tools || e.Blocks[3].Kind != transcript.Text {
		t.Fatalf("blocks = %+v", e.Blocks)
	}
	task := e.Blocks[0].Call
	if task.StartedAt != 1000 || task.EndedAt != 601000 {
		t.Fatalf("Task timestamps = %v..%v, want 1000..601000", task.StartedAt, task.EndedAt)
	}
	if e.Blocks[1].CreatedAt != 601000 {
		t.Fatalf("Thinking CreatedAt = %v, want 601000", e.Blocks[1].CreatedAt)
	}
	read := e.Blocks[2].Calls[0]
	if read.StartedAt != 601000 || read.EndedAt != 606000 {
		t.Fatalf("Read timestamps = %v..%v, want 601000..606000", read.StartedAt, read.EndedAt)
	}
	rows := newViewForRows().cachedRows(entries, "", false)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 {
		t.Fatalf("summaries = %d, want 1: %+v", len(groups), rows)
	}
	g := groups[0]
	if g.startedAt != 601000 || g.endedAt != 606000 {
		t.Fatalf("summary span = %v..%v, want 601000..606000", g.startedAt, g.endedAt)
	}
	if got := activityDurationMs(g); got != 5000 {
		t.Fatalf("summary duration = %v, want 5000ms", got)
	}
	if got := activityCompletedLabel(g); got != "Read 1 file · 5s" {
		t.Fatalf("completed label = %q, want Read 1 file · 5s", got)
	}
	// The Task card stays outside the fold, above the final reply.
	var cards int
	for _, r := range rows {
		if r.kind == rowBlock && r.e == e && r.block == 0 {
			cards++
		}
	}
	if cards != 1 {
		t.Fatalf("Task card rows = %d, want 1: %+v", cards, rows)
	}
}

func TestActivitySummaryBackgroundScriptDoesNotStayRunningAfterTerminalWait(t *testing.T) {
	t.Parallel()
	msgs := []protocol.FactoryDroidMessage{
		activityRegressionMsg(t, "u1", protocol.MessageRoleUser, 1000,
			map[string]any{"type": "text", "text": "go"}),
		activityRegressionMsg(t, "a1", protocol.MessageRoleAssistant, 2000,
			map[string]any{"type": "tool_use", "id": "s1", "name": "Script", "input": map[string]any{"script": "// Read\nawait tools.Read({});"}},
			map[string]any{"type": "tool_use", "id": "n1", "name": "Read", "input": map[string]any{"file_path": "/repo/a.go"},
				"scriptExecution": map[string]any{"runId": "s1", "outerToolUseId": "s1"}}),
		activityRegressionMsg(t, "t1", protocol.MessageRoleTool, 3000,
			map[string]any{"type": "tool_result", "toolUseId": "n1", "content": "package a"}),
		activityRegressionMsg(t, "t2", protocol.MessageRoleTool, 4000,
			map[string]any{"type": "tool_result", "toolUseId": "s1", "content": []any{
				map[string]any{"type": "text", "text": `{"toolCallId":"s1","status":"running"}`},
			}}),
		activityRegressionMsg(t, "a2", protocol.MessageRoleAssistant, 5000,
			map[string]any{"type": "tool_use", "id": "w1", "name": "WaitForScript", "input": map[string]any{"toolCallId": "s1", "action": "wait"}}),
		activityRegressionMsg(t, "t3", protocol.MessageRoleTool, 6000,
			map[string]any{"type": "tool_result", "toolUseId": "w1", "content": []any{
				map[string]any{"type": "text", "text": `{"toolCallId":"s1","status":"running"}`},
			}}),
		activityRegressionMsg(t, "a3", protocol.MessageRoleAssistant, 7000,
			map[string]any{"type": "tool_use", "id": "w2", "name": "WaitForScript", "input": map[string]any{"toolCallId": "s1", "action": "wait"}}),
		activityRegressionMsg(t, "t4", protocol.MessageRoleTool, 8000,
			map[string]any{"type": "tool_result", "toolUseId": "w2", "content": []any{
				map[string]any{"type": "text", "text": "finished"},
				map[string]any{"type": "text", "text": `{"toolCallId":"s1","status":"completed"}`},
			}}),
	}
	liveEntries := transcript.Build(msgs[:6])
	liveRows := newViewForRows().cachedRows(liveEntries, "", true)
	liveGroups := activitySummaryRows(liveRows)
	if len(liveGroups) != 1 || !liveGroups[0].running || liveGroups[0].current.kind != curScript {
		t.Fatalf("live background Script before terminal Wait = %+v", liveGroups)
	}

	entries := transcript.Build(msgs)
	rows := newViewForRows().cachedRows(entries, "", true)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 {
		t.Fatalf("summaries = %d, want 1: %+v", len(groups), rows)
	}
	g := groups[0]
	// The session is still working, but no Script or Wait step stays running.
	if !g.running || g.current.kind != curNone {
		t.Fatalf("live summary after terminal Wait = running %v current %+v", g.running, g.current)
	}
	if !hasRunningActivity(rows) {
		t.Fatal("a running Thinking State without a current action should hide the bottom activity row")
	}
	if got := activityCompletedLabel(g); got != "Read 1 file · 6s" {
		t.Fatalf("completed label = %q, want Read 1 file · 6s", got)
	}
	if got := newViewForRows().activityAccessibleLabel(g, time.UnixMilli(9000)); strings.HasPrefix(got, "Running") {
		t.Fatalf("accessible label = %q, want completed", got)
	}
	if len(g.items) != 3 || g.items[0].kind != actScript || g.items[1].kind != actWait || g.items[2].kind != actWait {
		t.Fatalf("items = %+v", g.items)
	}
	for _, it := range g.items {
		if it.running {
			t.Fatalf("historical item still running: %+v", it)
		}
	}

	endedRows := newViewForRows().cachedRows(entries, "", false)
	endedGroups := activitySummaryRows(endedRows)
	if len(endedGroups) != 1 || endedGroups[0].running {
		t.Fatalf("ended turn summary = %+v", endedGroups)
	}
}

func TestActivitySummaryEndedLastDanglingCallsStayCompleted(t *testing.T) {
	t.Parallel()
	t.Run("dangling wait", func(t *testing.T) {
		msgs := []protocol.FactoryDroidMessage{
			activityRegressionMsg(t, "u1", protocol.MessageRoleUser, 1000,
				map[string]any{"type": "text", "text": "go"}),
			activityRegressionMsg(t, "a1", protocol.MessageRoleAssistant, 2000,
				map[string]any{"type": "tool_use", "id": "r1", "name": "Read", "input": map[string]any{"file_path": "/repo/a.go"}},
				map[string]any{"type": "tool_use", "id": "w1", "name": "WaitForScript", "input": map[string]any{"toolCallId": "s1", "action": "wait"}}),
			activityRegressionMsg(t, "t1", protocol.MessageRoleTool, 3000,
				map[string]any{"type": "tool_result", "toolUseId": "r1", "content": "package a"}),
		}
		entries := transcript.Build(msgs)
		rows := newViewForRows().cachedRows(entries, "", false)
		groups := activitySummaryRows(rows)
		if len(groups) != 1 || groups[0].running {
			t.Fatalf("ended dangling Wait summary = %+v", groups)
		}
		if hasRunningActivity(rows) {
			t.Fatal("ended dangling Wait still has a running activity row")
		}
		for _, it := range groups[0].items {
			if it.running {
				t.Fatalf("ended dangling Wait item still running: %+v", it)
			}
		}
	})
	t.Run("dangling script", func(t *testing.T) {
		msgs := []protocol.FactoryDroidMessage{
			activityRegressionMsg(t, "u1", protocol.MessageRoleUser, 1000,
				map[string]any{"type": "text", "text": "go"}),
			activityRegressionMsg(t, "a1", protocol.MessageRoleAssistant, 2000,
				map[string]any{"type": "tool_use", "id": "r1", "name": "Read", "input": map[string]any{"file_path": "/repo/a.go"}},
				map[string]any{"type": "tool_use", "id": "s1", "name": "Script", "input": map[string]any{"script": "// Read\nawait tools.Read({});"}},
				map[string]any{"type": "tool_use", "id": "n1", "name": "Read", "input": map[string]any{"file_path": "/repo/b.go"},
					"scriptExecution": map[string]any{"runId": "s1", "outerToolUseId": "s1"}}),
			activityRegressionMsg(t, "t1", protocol.MessageRoleTool, 3000,
				map[string]any{"type": "tool_result", "toolUseId": "r1", "content": "package a"}),
			activityRegressionMsg(t, "t2", protocol.MessageRoleTool, 4000,
				map[string]any{"type": "tool_result", "toolUseId": "n1", "content": "package b"}),
		}
		entries := transcript.Build(msgs)
		rows := newViewForRows().cachedRows(entries, "", false)
		groups := activitySummaryRows(rows)
		if len(groups) != 1 || groups[0].running {
			t.Fatalf("ended dangling Script summary = %+v", groups)
		}
		if hasRunningActivity(rows) {
			t.Fatal("ended dangling Script still has a running activity row")
		}
		for _, it := range groups[0].items {
			if it.running {
				t.Fatalf("ended dangling Script item still running: %+v", it)
			}
		}
	})
}

func TestActivitySummaryScriptWithoutResultDoesNotStayRunningAfterTerminalWait(t *testing.T) {
	t.Parallel()
	msgs := []protocol.FactoryDroidMessage{
		activityRegressionMsg(t, "u1", protocol.MessageRoleUser, 1000,
			map[string]any{"type": "text", "text": "go"}),
		activityRegressionMsg(t, "a1", protocol.MessageRoleAssistant, 2000,
			map[string]any{"type": "tool_use", "id": "s1", "name": "Script", "input": map[string]any{"script": "// Read\nawait tools.Read({});"}},
			map[string]any{"type": "tool_use", "id": "n1", "name": "Read", "input": map[string]any{"file_path": "/repo/a.go"},
				"scriptExecution": map[string]any{"runId": "s1", "outerToolUseId": "s1"}}),
		activityRegressionMsg(t, "t1", protocol.MessageRoleTool, 3000,
			map[string]any{"type": "tool_result", "toolUseId": "n1", "content": "package a"}),
		activityRegressionMsg(t, "a2", protocol.MessageRoleAssistant, 4000,
			map[string]any{"type": "tool_use", "id": "w1", "name": "WaitForScript", "input": map[string]any{"toolCallId": "s1", "action": "wait"}}),
		activityRegressionMsg(t, "t2", protocol.MessageRoleTool, 5000,
			map[string]any{"type": "tool_result", "toolUseId": "w1", "content": []any{
				map[string]any{"type": "text", "text": `{"toolCallId":"s1","status":"completed"}`},
			}}),
	}
	liveEntries := transcript.Build(msgs[:3])
	liveGroups := activitySummaryRows(newViewForRows().cachedRows(liveEntries, "", true))
	if len(liveGroups) != 1 || !liveGroups[0].running || liveGroups[0].current.kind != curScript {
		t.Fatalf("live Script without result before terminal Wait = %+v", liveGroups)
	}

	entries := transcript.Build(msgs)
	rows := newViewForRows().cachedRows(entries, "", true)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 || !groups[0].running || groups[0].current.kind != curNone {
		t.Fatalf("live Script without result after terminal Wait = %+v", groups)
	}
	if !hasRunningActivity(rows) {
		t.Fatal("a live Script without result should hide the bottom activity row after terminal Wait")
	}
	for _, it := range groups[0].items {
		if it.running {
			t.Fatalf("item still running after terminal Wait: %+v", it)
		}
	}
	ended := activitySummaryRows(newViewForRows().cachedRows(entries, "", false))
	if len(ended) != 1 || ended[0].running {
		t.Fatalf("ended Script without result after terminal Wait = %+v", ended)
	}
}

// Between steps the Thinking State header owns the Thinking label; the bottom
// activity row must not render a second Thinking label below it.
func TestRunningThinkingStateOwnsTheThinkingLabel(t *testing.T) {
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "Run the tests"},
		{Role: "assistant", Content: []map[string]any{
			thinkingToolUse("r1", "Read", map[string]any{"file_path": "apps/a.go"}),
		}},
		thinkingToolResult("r1", "package a"),
	}
	h := newHarness(t, thinkingScenario(msgs...))
	h.markWorking(protocol.DroidWorkingStateThinking)
	h.until("the running Thinking State", func() bool {
		return h.hasText("Thinking") && h.hasText("Steps")
	})
	n := 0
	for _, s := range h.tt.Texts() {
		if s == "Thinking" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("Thinking appears %d times, want only the header: %q", n, h.tt.Texts())
	}
}

func TestActivityWaitHasDetail(t *testing.T) {
	t.Parallel()
	if activityWaitHasDetail(transcript.ScriptRun{}) {
		t.Fatal("empty WaitForScript result has no detail")
	}
	for _, run := range []transcript.ScriptRun{
		{Output: "out"},
		{Value: "value"},
		{Error: "boom"},
		{Images: []transcript.Image{{MediaType: "image/png", Data: "AA=="}}},
		{Stats: "1 call"},
		{LogPath: "/tmp/script.log"},
	} {
		if !activityWaitHasDetail(run) {
			t.Fatalf("WaitForScript detail %+v should render", run)
		}
	}
}

func TestMCPWorkstreamWriteFoldsIntoTheThinkingState(t *testing.T) {
	t.Parallel()
	read := doneCall("r1", "Read", map[string]any{"file_path": "/repo/a.go"}, false)
	grep := doneCall("g1", "Grep", map[string]any{"pattern": "foo"}, false)
	write := doneCall("w1", "mcp__droi-workstream___update_task", map[string]any{"task_id": "TASK-1"}, false)
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{read, grep, write}}}},
	}
	rows := newViewForRows().cachedRows(entries, "", false)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 || groups[0].counts.reads != 1 || groups[0].counts.searches != 1 || groups[0].counts.updatedTasks != 1 {
		t.Fatalf("summary = %+v, want read, search and the folded Workstream write", groups)
	}
	found := false
	for _, r := range rows {
		if r.kind == rowActivitySummary {
			for _, it := range r.activity.items {
				if it.call == write {
					found = true
				}
			}
		}
		if r.kind == rowCall {
			t.Fatalf("a call stayed outside the Thinking State: %+v", r)
		}
	}
	if !found {
		t.Fatalf("MCP Workstream write did not fold: %+v", rows)
	}
}

func TestActivityWaitWithOnlyStatusEnvelopeRendersNoEmptyCard(t *testing.T) {
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "wait for the background script"},
		{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "w1", "name": transcript.WaitForScriptTool, "input": map[string]any{"toolCallId": "s1", "action": "wait"}},
			{"type": "tool_use", "id": "r1", "name": "Read", "input": map[string]any{"file_path": "/repo/a.go"}},
		}},
		{Role: "tool", Content: []map[string]any{
			{"type": "tool_result", "toolUseId": "w1", "content": []map[string]any{
				{"type": "text", "text": `{"toolCallId":"s1","status":"completed"}`},
			}},
			{"type": "tool_result", "toolUseId": "r1", "content": "package a"},
		}},
		{Role: "assistant", Text: "done"},
	}
	h := newHarness(t, fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Empty wait", Cwd: "/repo", Messages: msgs}}})
	var summary string
	h.until("the folded summary", func() bool {
		for _, s := range h.tt.Texts() {
			if strings.HasPrefix(s, "Read 1 file") {
				summary = s
				return true
			}
		}
		return false
	})
	h.click(summary)
	h.until("the WaitForScript step", func() bool { return h.hasText("Waited for Script") })
	h.click("Waited for Script")
	if h.hasText("OUTPUT") || h.hasText("SOURCE") {
		t.Fatalf("empty WaitForScript rendered a detail card: %q", h.tt.Texts())
	}
}

func TestSingleThinkingUsesThinkingStateAndMultipleThinkingSteps(t *testing.T) {
	t.Parallel()
	single := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{
			{Kind: transcript.Thinking, ID: "a1:0", Text: "one"},
			{Kind: transcript.Text, ID: "a1:1", Text: "done"},
		}},
	}
	rows := newViewForRows().cachedRows(single, "", false)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 || groups[0].steps[0].kind != stepThinking {
		t.Fatalf("single thinking rows = %+v", rows)
	}
	if rows[1].kind != rowActivitySummary {
		t.Fatalf("single thinking did not use the Thinking State: %+v", rows)
	}

	three, two := 3000.0, 2000.0
	multi := []*transcript.Entry{
		{ID: "u2", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u2:0", Text: "go"}}},
		{ID: "a2", CreatedAt: 2000, Blocks: []transcript.Block{
			{Kind: transcript.Thinking, ID: "a2:0", Text: "one", DurationMs: &three},
			{Kind: transcript.Thinking, ID: "a2:1", Text: "two", DurationMs: &two},
			{Kind: transcript.Text, ID: "a2:2", Text: "done"},
		}},
	}
	rows = newViewForRows().cachedRows(multi, "", false)
	groups = activitySummaryRows(rows)
	if len(groups) != 1 || groups[0].thoughts != 2 || len(groups[0].steps) != 1 {
		t.Fatalf("multiple thinking summary = %+v", groups)
	}
	if st := groups[0].steps[0]; len(st.items) != 2 || st.durationMs != 5000 {
		t.Fatalf("consecutive thinking did not merge: %+v", st)
	}
}

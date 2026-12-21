package sessionview

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

func newViewForRows() *View {
	return &View{flags: map[string]*ui.Signal[bool]{}, calls: map[*transcript.ToolCall]*callView{}}
}

func imageResultCall(id, name string) *transcript.ToolCall {
	c := doneCall(id, name, map[string]any{"file_path": "/repo/picture.png"}, false)
	c.Result.Content = json.RawMessage(`[{"type":"image","source":{"type":"base64","mediaType":"image/png","data":"AA=="}}]`)
	return c
}

func scriptTestCall(id, script string, nested []*transcript.ToolCall, content []map[string]any) *transcript.ToolCall {
	raw, _ := json.Marshal(content)
	ok := false
	return &transcript.ToolCall{
		Use:    protocol.ToolUse{ID: id, Name: transcript.ScriptTool},
		Input:  map[string]any{"script": script},
		Nested: nested,
		Result: &protocol.ToolResult{IsError: &ok, Content: raw},
	}
}

func scriptCompletedContent(id, status string, output ...string) []map[string]any {
	content := make([]map[string]any, 0, len(output)+2)
	for _, text := range output {
		content = append(content, map[string]any{"type": "text", "text": text})
	}
	content = append(content,
		map[string]any{"type": "text", "text": "[Script completed · 4 calls · log: /tmp/script.log]"},
		map[string]any{"type": "text", "text": fmt.Sprintf(`{"toolCallId":%q,"status":%q}`, id, status)},
	)
	return content
}

func floatPtr(v float64) *float64 { return &v }

func TestActivityCurrentText(t *testing.T) {
	cases := []struct {
		cur  activityCurrent
		main string
		mono string
	}{
		{activityCurrent{kind: curTool, tool: "Read", arg: "theme.go"}, "Reading theme.go", ""},
		{activityCurrent{kind: curTool, tool: "Grep", arg: "\"TrimOlderMessages\""}, "Searching for \"TrimOlderMessages\"", ""},
		{activityCurrent{kind: curTool, tool: "Glob", arg: "apps/native/pkg"}, "Listing apps/native/pkg", ""},
		{activityCurrent{kind: curTool, tool: "LS", arg: "."}, "Listing .", ""},
		{activityCurrent{kind: curTool, tool: "WebFetch", arg: "example.com"}, "Reading webpage example.com", ""},
		{activityCurrent{kind: curTool, tool: "WebSearch", arg: "\"golang\""}, "Searching the web for \"golang\"", ""},
		{activityCurrent{kind: curTool, tool: "list_agents"}, "Listing available agents", ""},
		{activityCurrent{kind: curTool, tool: "list_tasks"}, "Listing tasks", ""},
		{activityCurrent{kind: curTool, tool: "read_task"}, "Reading task", ""},
		{activityCurrent{kind: curTool, tool: "Execute", arg: "go test ./..."}, "Running go test ./...", ""},
		{activityCurrent{kind: curTool, tool: "Execute"}, "Running a command", ""},
		{activityCurrent{kind: curTool, tool: "Edit", arg: "a.go"}, "Editing a.go", ""},
		{activityCurrent{kind: curTool, tool: "ApplyPatch", arg: "a.go"}, "Editing a.go", ""},
		{activityCurrent{kind: curTool, tool: "Edit"}, "Editing a file", ""},
		{activityCurrent{kind: curTool, tool: "Create", arg: "b.go"}, "Creating b.go", ""},
		{activityCurrent{kind: curTool, tool: "Create"}, "Creating a file", ""},
		{activityCurrent{kind: curTool, tool: "memory_search"}, "Running memory_search", ""},
		{activityCurrent{kind: curScript, comment: "// Read every theme surface"}, "Running Script", "// Read every theme surface"},
		{activityCurrent{kind: curScript, summary: "Read · Grep"}, "Running Script", "· Read · Grep"},
		{activityCurrent{kind: curThinking}, "Thinking", ""},
	}
	for _, c := range cases {
		main, mono := activityCurrentText(c.cur)
		if main != l10n.L(c.main) || mono != c.mono {
			t.Errorf("%+v: got (%q, %q), want (%q, %q)", c.cur, main, mono, l10n.L(c.main), c.mono)
		}
	}
	upd := &transcript.ToolCall{Use: protocol.ToolUse{ID: "u", Name: "droi-workstream__update_task"}, Input: map[string]any{"task_id": "TASK-7"}}
	if main, _ := activityCurrentText(currentOfTool(upd)); main != l10n.L("Updating task") {
		t.Errorf("workstream current = %q, want Updating task", main)
	}
}

func TestCurrentOfToolUsesShortPathsAndHosts(t *testing.T) {
	if c := currentOfTool(doneCall("r", "Read", map[string]any{"file_path": "/repo/pkg/theme/theme.go"}, false)); c.arg != "theme.go" {
		t.Errorf("Read arg = %q", c.arg)
	}
	if c := currentOfTool(doneCall("w", "WebFetch", map[string]any{"url": "https://docs.example.com/a/b?q=1"}, false)); c.arg != "docs.example.com" {
		t.Errorf("WebFetch arg = %q", c.arg)
	}
	if c := currentOfTool(doneCall("g", "Grep", map[string]any{"pattern": "x"}, false)); c.arg != "\"x\"" {
		t.Errorf("Grep arg = %q", c.arg)
	}
	if c := currentOfTool(doneCall("x", "Execute", map[string]any{"command": "go test ./...", "summary": "Run tests"}, false)); c.arg != "Run tests" {
		t.Errorf("Execute summary arg = %q", c.arg)
	}
	if c := currentOfTool(doneCall("x2", "Execute", map[string]any{"command": "go test ./..."}, false)); c.arg != "go test ./..." {
		t.Errorf("Execute command arg = %q", c.arg)
	}
	if c := currentOfTool(doneCall("e", "Edit", map[string]any{"file_path": "/repo/pkg/a.go"}, false)); c.arg != "a.go" {
		t.Errorf("Edit arg = %q", c.arg)
	}
	if c := currentOfTool(doneCall("c", "Create", map[string]any{"file_path": "/repo/pkg/b.go"}, false)); c.arg != "b.go" {
		t.Errorf("Create arg = %q", c.arg)
	}
	if c := currentOfTool(doneCall("m", "memory___memory_search", map[string]any{"query": "x"}, false)); c.tool != "memory_search" {
		t.Errorf("MCP tool = %q", c.tool)
	}
}

func TestActivityCountsDedupeReadPathsAndOnlyCompleted(t *testing.T) {
	read := func(id, path string, pending, failed bool) *transcript.ToolCall {
		c := &transcript.ToolCall{Use: protocol.ToolUse{ID: id, Name: "Read"}, Input: map[string]any{"file_path": path}}
		if !pending {
			isErr := failed
			c.Result = &protocol.ToolResult{IsError: &isErr}
		}
		return c
	}
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{
			read("r1", "/repo/a.go", false, false),
			read("r2", "/repo/a.go", false, false),
			read("r3", "/repo/b.go", false, false),
			read("r4", "/repo/c.go", true, false),
		}}}},
	}
	rows := newViewForRows().cachedRows(entries, "", true)
	if len(rows) != 2 || rows[1].kind != rowActivitySummary || rows[1].activity == nil {
		t.Fatalf("rows = %+v", rows)
	}
	g := rows[1].activity
	if g.counts.reads != 2 || !g.running || g.current.kind != curTool || g.current.arg != "c.go" {
		t.Fatalf("group = %+v", g)
	}
	if got := activityPlainSummary(g); got != "Read 2 files" {
		t.Fatalf("running summary = %q, want Read 2 files", got)
	}
}

func TestUnifiedTurnFoldsAllProcessIntoOneThinkingState(t *testing.T) {
	read := func(id, path string) *transcript.ToolCall {
		return doneCall(id, "Read", map[string]any{"file_path": path}, false)
	}
	script := scriptTestCall("s1", "// Read and edit\nawait tools.Read({}); await tools.Edit({});", []*transcript.ToolCall{
		read("n1", "/repo/a.go"),
		doneCall("n2", "Edit", map[string]any{"file_path": "/repo/a.go"}, false),
	}, scriptCompletedContent("s1", "completed", "printed output"))
	wait := &transcript.ToolCall{
		Use:    protocol.ToolUse{ID: "w1", Name: transcript.WaitForScriptTool},
		Input:  map[string]any{"toolCallId": "s1"},
		Result: &protocol.ToolResult{Content: json.RawMessage(`[{"type":"text","text":"printed output"},{"type":"text","text":"{\"toolCallId\":\"s1\",\"status\":\"completed\"}"}]`)},
	}
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{
			{Kind: transcript.Thinking, ID: "a1:0", Text: "plan"},
			{Kind: transcript.Tools, ID: "a1:1", Calls: []*transcript.ToolCall{read("r1", "/repo/a.go"), read("r2", "/repo/b.go"), doneCall("g1", "Grep", map[string]any{"pattern": "foo"}, false)}},
			{Kind: transcript.Text, ID: "a1:2", Text: "Working on it now."},
			{Kind: transcript.Tools, ID: "a1:3", Calls: []*transcript.ToolCall{script, wait, doneCall("e1", "Edit", map[string]any{"file_path": "/repo/a.go"}, false)}},
			{Kind: transcript.Text, ID: "a1:4", Text: "Final answer."},
		}},
	}
	rows := newViewForRows().cachedRows(entries, "", false)
	// The assistant text separates two Thinking States: process → body →
	// process → final reply → turn end.
	if len(rows) != 6 {
		t.Fatalf("rows = %d, want user + 2 Thinking States + 2 bodies + turn end: %+v", len(rows), rows)
	}
	if rows[1].kind != rowActivitySummary || rows[1].activity == nil || rows[3].kind != rowActivitySummary || rows[3].activity == nil {
		t.Fatalf("rows = %+v, want Thinking States at 1 and 3", rows)
	}
	if rows[2].kind != rowBlock || entries[1].Blocks[rows[2].block].Text != "Working on it now." ||
		rows[4].kind != rowBlock || entries[1].Blocks[rows[4].block].Text != "Final answer." {
		t.Fatalf("bodies = %+v, want the assistant texts outside the folds", rows)
	}
	g := rows[1].activity
	g2 := rows[3].activity
	if len(activitySummaryRows(rows)) != 2 {
		t.Fatalf("summaries = %d, want 2", len(activitySummaryRows(rows)))
	}
	kinds := make([]thinkingStepKind, len(g.steps))
	for i, st := range g.steps {
		kinds[i] = st.kind
	}
	want := []thinkingStepKind{stepThinking, stepTool, stepTool}
	if len(kinds) != len(want) {
		t.Fatalf("steps = %v, want %v", kinds, want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("step %d = %v, want %v (all %v)", i, kinds[i], want[i], kinds)
		}
	}
	if g.steps[1].cat != catRead || g.steps[1].counts.reads != 2 || g.steps[2].cat != catSearch {
		t.Fatalf("tool steps = %+v", g.steps[:3])
	}
	if g.counts.reads != 2 || g.counts.searches != 1 || g2.counts.edits != 1 {
		t.Fatalf("counts = %+v / %+v, want 2 reads, 1 search in the first segment and 1 edit in the second", g.counts, g2.counts)
	}
	kinds2 := make([]thinkingStepKind, len(g2.steps))
	for i, st := range g2.steps {
		kinds2[i] = st.kind
	}
	want2 := []thinkingStepKind{stepScript, stepWait, stepTool}
	if len(kinds2) != len(want2) {
		t.Fatalf("second segment steps = %v, want %v", kinds2, want2)
	}
	if rows[5].kind != rowTurnEnd || rows[5].reply != "Working on it now.\n\nFinal answer." {
		t.Fatalf("turn end = %+v, want both visible bodies", rows[5])
	}
}

func TestSingleThinkingAndSingleToolUseThinkingState(t *testing.T) {
	single := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{
			{Kind: transcript.Thinking, ID: "a1:0", Text: "one", DurationMs: floatPtr(3000)},
			{Kind: transcript.Text, ID: "a1:1", Text: "done"},
		}},
	}
	rows := newViewForRows().cachedRows(single, "", false)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 || len(groups[0].steps) != 1 || groups[0].steps[0].kind != stepThinking {
		t.Fatalf("single thinking rows = %+v", rows)
	}
	if got := activityCompletedLabel(groups[0]); got != "Thought for 3s" {
		t.Fatalf("single thinking label = %q, want Thought for 3s", got)
	}
	if rows[1].kind != rowActivitySummary || rows[2].kind != rowBlock {
		t.Fatalf("single thinking row kinds = %+v", rows)
	}

	read := doneCall("r1", "Read", map[string]any{"file_path": "/repo/a.go"}, false)
	oneTool := []*transcript.Entry{
		{ID: "u2", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u2:0", Text: "go"}}},
		{ID: "a2", CreatedAt: 2000, Blocks: []transcript.Block{
			{Kind: transcript.Tools, ID: "a2:0", Calls: []*transcript.ToolCall{read}},
			{Kind: transcript.Text, ID: "a2:1", Text: "done"},
		}},
	}
	rows = newViewForRows().cachedRows(oneTool, "", false)
	groups = activitySummaryRows(rows)
	if len(groups) != 1 || len(groups[0].steps) != 1 || groups[0].steps[0].cat != catRead {
		t.Fatalf("single tool rows = %+v", rows)
	}
	if got := activityCompletedLabel(groups[0]); !strings.HasPrefix(got, "Read 1 file") {
		t.Fatalf("single tool label = %q", got)
	}
}

func TestFailedStepStaysCollapsedAndHeaderShowsFailed(t *testing.T) {
	isErr := true
	failed := &transcript.ToolCall{
		Use:    protocol.ToolUse{ID: "x1", Name: "Execute"},
		Input:  map[string]any{"command": "go test ./..."},
		Result: &protocol.ToolResult{IsError: &isErr, Content: json.RawMessage(`[{"type":"text","text":"FAIL: exit status 1"}]`)},
	}
	read := doneCall("r1", "Read", map[string]any{"file_path": "/repo/a.go"}, false)
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{
			{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{read, failed}},
			{Kind: transcript.Text, ID: "a1:1", Text: "It failed."},
		}},
	}
	rows := newViewForRows().cachedRows(entries, "", false)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 {
		t.Fatalf("groups = %d, want 1", len(groups))
	}
	g := groups[0]
	if g.failed != 1 {
		t.Fatalf("failed = %d, want 1", g.failed)
	}
	if thinkingDefaultOpen(g) {
		t.Fatal("a failed turn is open by default")
	}
	var failedStep *thinkingStep
	for i := range g.steps {
		if g.steps[i].status == stepFailedStatus {
			failedStep = &g.steps[i]
		}
	}
	if failedStep == nil || failedStep.kind != stepTool || !strings.Contains(failedStep.error, "FAIL") {
		t.Fatalf("failed step = %+v", failedStep)
	}
	if got := activityStepLabel(failedStep); got != "Failed to run Execute" {
		t.Fatalf("failed label = %q", got)
	}
	if newViewForRows().stepAutoOpen(failedStep) {
		t.Fatal("a failed step is open by default")
	}
	label := activityCompletedLabel(g)
	if !strings.Contains(label, "1 failed") || strings.Contains(label, "Ran 1 command") {
		t.Fatalf("completed label = %q, want failed count and no command count", label)
	}
}

func TestWaitingOnAskUserAndPrompts(t *testing.T) {
	ask := &transcript.ToolCall{
		Use:   protocol.ToolUse{ID: "q1", Name: transcript.AskUserTool},
		Input: map[string]any{"question": "Which one?"},
	}
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{ask}}}},
	}
	rows := newViewForRows().cachedRows(entries, "", true)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 || !groups[0].waiting || !groups[0].running {
		t.Fatalf("pending AskUser group = %+v", groups)
	}
	step := groups[0].steps[0]
	if step.kind != stepAsk || step.status != stepWaitingStatus {
		t.Fatalf("ask step = %+v", step)
	}
	if got := activityStepLabel(&step); got != "Needs your answer" {
		t.Fatalf("ask label = %q", got)
	}
	entries = append(entries, &transcript.Entry{ID: "u2", User: true, CreatedAt: 3000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u2:0", Text: "next"}}})
	groups = activitySummaryRows(newViewForRows().cachedRows(entries, "", true))
	if len(groups) != 1 || groups[0].waiting {
		t.Fatalf("historical pending AskUser group = %+v", groups)
	}
}

func TestImageArtifactsCollectedForTurn(t *testing.T) {
	photo := "AA=="
	imgCall := imageResultCall("i1", "Read")
	imgCall.Result.Content = json.RawMessage(`[{"type":"image","source":{"type":"base64","mediaType":"image/png","data":"` + photo + `"}}]`)
	script := scriptTestCall("s1", "// Shot\nawait tools.Read({});", []*transcript.ToolCall{doneCall("n1", "Read", map[string]any{"file_path": "/repo/a.go"}, false)}, []map[string]any{
		{"type": "image", "source": map[string]any{"type": "base64", "mediaType": "image/png", "data": photo}},
		{"type": "text", "text": `{"toolCallId":"s1","status":"completed"}`},
	})
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{
			{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{imgCall, script}},
			{Kind: transcript.Text, ID: "a1:1", Text: "Here it is."},
		}},
	}
	groups := activitySummaryRows(newViewForRows().cachedRows(entries, "", false))
	if len(groups) != 1 {
		t.Fatalf("groups = %d, want 1 (images fold into the turn)", len(groups))
	}
	g := groups[0]
	if len(g.artifacts) != 2 {
		t.Fatalf("artifacts = %d, want 2: %+v", len(g.artifacts), g.artifacts)
	}
	if g.artifacts[0].id != "i1:0" || g.artifacts[0].source != "Read" {
		t.Fatalf("tool artifact = %+v", g.artifacts[0])
	}
	if g.artifacts[1].id != "s1:run:0" || g.artifacts[1].source != "Script" {
		t.Fatalf("script artifact = %+v", g.artifacts[1])
	}
	if got := activityCompletedLabel(g); !strings.Contains(got, "2 images") {
		t.Fatalf("completed label = %q, want image count", got)
	}
}

func TestWorkstreamActionsFoldWithCountsAndSteps(t *testing.T) {
	calls := []*transcript.ToolCall{
		doneCall("w1", "droi-workstream__update_task", map[string]any{"task_id": "TASK-7"}, false),
		doneCall("w2", "droi-workstream___update_task", map[string]any{"task_id": "TASK-8"}, false),
		doneCall("w3", "droi-workstream__create_task", map[string]any{"title": "Audit theme"}, false),
		doneCall("w4", "droi-workstream__write_shared_file", map[string]any{"path": "plan.md"}, false),
		doneCall("w5", "droi-workstream__send_message", map[string]any{"agent_id": "agent-1", "message": "hi"}, false),
		doneCall("w6", "droi-workstream__spawn_agent", map[string]any{"title": "Worker", "prompt": "do"}, false),
		doneCall("w7", "droi-workstream__report", map[string]any{"kind": "done", "message": "done"}, false),
		doneCall("l1", "droi-workstream__list_agents", map[string]any{}, false),
	}
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: calls}}},
	}
	rows := newViewForRows().cachedRows(entries, "", false)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 {
		t.Fatalf("groups = %d, want 1: %+v", len(groups), rows)
	}
	g := groups[0]
	c := g.counts
	if c.updatedTasks != 2 || c.createdTasks != 1 || c.wroteSharedFiles != 1 || c.messagedAgents != 1 || c.spawnedAgents != 1 || c.reports != 1 || c.lookups != 1 {
		t.Fatalf("counts = %+v", c)
	}
	if got := activityCompletedLabel(g); !strings.HasPrefix(got, "Updated 2 tasks · Created 1 task · Messaged 1 agent") {
		t.Fatalf("completed label = %q", got)
	}
	var workstreamSteps, lookupSteps int
	for i := range g.steps {
		switch g.steps[i].kind {
		case stepWorkstream:
			workstreamSteps++
		case stepTool:
			if g.steps[i].cat == catLookup {
				lookupSteps++
			}
		}
	}
	if workstreamSteps != 7 || lookupSteps != 1 {
		t.Fatalf("workstream steps = %d, lookup steps = %d", workstreamSteps, lookupSteps)
	}
	if got := activityStepDoneLabel(&g.steps[0]); got != "Updated task" {
		t.Fatalf("update step label = %q", got)
	}
	v := newViewForRows()
	chips, total := v.stepChips(g, &g.steps[0], 3)
	if total != 1 || len(chips) != 1 || chips[0].kind != chipTask || chips[0].id != "TASK-7" || chips[0].label != "TASK-7" {
		t.Fatalf("task chips = %+v (total %d)", chips, total)
	}
	chips, _ = v.stepChips(g, &g.steps[3], 3)
	if len(chips) != 1 || chips[0].kind != chipFile || chips[0].label != "plan.md" || chips[0].badge != "md" {
		t.Fatalf("shared file chips = %+v", chips)
	}
	chips, _ = v.stepChips(g, &g.steps[4], 3)
	if len(chips) != 1 || chips[0].kind != chipAgent || chips[0].id != "agent-1" {
		t.Fatalf("agent chips = %+v", chips)
	}
}

func TestStepChipsPaginateWithoutBuildingEverything(t *testing.T) {
	nested := make([]*transcript.ToolCall, 0, 200)
	for i := range 200 {
		nested = append(nested, doneCall(fmt.Sprintf("n%d", i), "Read", map[string]any{"file_path": fmt.Sprintf("/repo/file%03d.go", i)}, false))
	}
	script := scriptTestCall("s1", "// Read all\nfor (const f of files) await tools.Read({ file_path: f });", nested, scriptCompletedContent("s1", "completed"))
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{script}}}},
	}
	v := newViewForRows()
	groups := activitySummaryRows(v.cachedRows(entries, "", false))
	if len(groups) != 1 || len(groups[0].steps) != 1 {
		t.Fatalf("groups = %+v", groups)
	}
	g := groups[0]
	chips, total := v.stepChips(g, &g.steps[0], thinkingChipsDefault)
	if total != 200 || len(chips) != 3 {
		t.Fatalf("default chips = %d of %d, want 3 of 200", len(chips), total)
	}
	if chips[0].label != "file000.go" || chips[0].badge != "go" {
		t.Fatalf("first chip = %+v", chips[0])
	}
	chips, total = v.stepChips(g, &g.steps[0], thinkingChipsDefault+thinkingChipsPage)
	if total != 200 || len(chips) != 53 {
		t.Fatalf("paged chips = %d of %d, want 53 of 200", len(chips), total)
	}
}

func TestActivitySummaryPhrasesPriorityAndSingularPlural(t *testing.T) {
	cases := []struct {
		counts activityCounts
		want   string
	}{
		{activityCounts{edits: 1}, "Edited 1 file"},
		{activityCounts{edits: 2}, "Edited 2 files"},
		{activityCounts{creates: 1}, "Created 1 file"},
		{activityCounts{creates: 2}, "Created 2 files"},
		{activityCounts{updatedTasks: 1}, "Updated 1 task"},
		{activityCounts{updatedTasks: 2}, "Updated 2 tasks"},
		{activityCounts{createdTasks: 1}, "Created 1 task"},
		{activityCounts{deletedTasks: 2}, "Deleted 2 tasks"},
		{activityCounts{messagedAgents: 1}, "Messaged 1 agent"},
		{activityCounts{spawnedAgents: 2}, "Spawned 2 agents"},
		{activityCounts{wroteSharedFiles: 1}, "Wrote 1 shared file"},
		{activityCounts{reports: 1}, "Sent 1 report"},
		{activityCounts{commands: 1}, "Ran 1 command"},
		{activityCounts{commands: 2}, "Ran 2 commands"},
		{activityCounts{reads: 1}, "Read 1 file"},
		{activityCounts{reads: 2}, "Read 2 files"},
		{activityCounts{searches: 1}, "Searched 1 time"},
		{activityCounts{searches: 2}, "Searched 2 times"},
		{activityCounts{lookups: 1}, "Looked up 1 time"},
		{activityCounts{lookups: 2}, "Looked up 2 times"},
		{activityCounts{other: 1}, "Ran 1 tool"},
		{activityCounts{other: 2}, "Ran 2 tools"},
	}
	for _, c := range cases {
		g := &activityGroup{counts: c.counts}
		if got := activityCompletedLabel(g); got != c.want {
			t.Errorf("%+v: got %q, want %q", c.counts, got, c.want)
		}
	}
	full := &activityGroup{counts: activityCounts{edits: 1, creates: 1, commands: 1, reads: 5, searches: 2}}
	if got := activityCompletedLabel(full); got != "Edited 1 file · Created 1 file · Ran 1 command" {
		t.Fatalf("max three phrases = %q", got)
	}
	only := &activityGroup{counts: activityCounts{}, thoughts: 1, thinkingMs: 5000, startedAt: 1000, endedAt: 6000}
	if got := activityCompletedLabel(only); got != "Thought for 5s" {
		t.Fatalf("only thinking label = %q, want Thought for 5s", got)
	}
	k := kit.New(theme.Parse("light"), theme.FontChoice(""), theme.TextSize(""), 1)
	var parts []string
	for _, span := range activityCompletedSpans(k, k.T, only) {
		parts = append(parts, span.Text)
	}
	if got := strings.Join(parts, ""); got != "Thought for 5s" {
		t.Fatalf("only thinking spans = %q", got)
	}
}

func TestThinkingOpenTriStateAndSync(t *testing.T) {
	v := newViewForRows()
	v.thinkingOpen = map[string]*ui.Signal[bool]{}
	v.thinkingUser = map[string]int8{}
	g := &activityGroup{key: "think:1", running: true, atTail: true}
	v.rowCache.rows = []transcriptRow{{kind: rowActivitySummary, key: g.key, activity: g}}
	v.syncThinkingOpen()
	open := v.thinkingOpen[g.key]
	if open == nil || !open.Peek() {
		t.Fatal("running turn is not auto-open")
	}
	g = &activityGroup{key: "think:1", atTail: true}
	v.rowCache.rows = []transcriptRow{{kind: rowActivitySummary, key: g.key, activity: g}}
	v.syncThinkingOpen()
	if open.Peek() {
		t.Fatal("completed turn did not auto-collapse")
	}
	g = &activityGroup{key: "think:1", running: true, failed: 1, atTail: true}
	v.rowCache.rows = []transcriptRow{{kind: rowActivitySummary, key: g.key, activity: g}}
	v.syncThinkingOpen()
	if !open.Peek() {
		t.Fatal("a running turn with a failure did not auto-open")
	}
	g = &activityGroup{key: "think:1", failed: 1, atTail: true}
	v.rowCache.rows = []transcriptRow{{kind: rowActivitySummary, key: g.key, activity: g}}
	v.syncThinkingOpen()
	if open.Peek() {
		t.Fatal("a finished failed turn did not auto-collapse")
	}
	g = &activityGroup{key: "think:1", waiting: true, atTail: true}
	v.rowCache.rows = []transcriptRow{{kind: rowActivitySummary, key: g.key, activity: g}}
	v.syncThinkingOpen()
	if !open.Peek() {
		t.Fatal("waiting turn did not auto-open")
	}
	v.thinkingUser[g.key] = -1
	open.Set(false)
	g = &activityGroup{key: "think:1", running: true, failed: 1, waiting: true, atTail: true}
	v.rowCache.rows = []transcriptRow{{kind: rowActivitySummary, key: g.key, activity: g}}
	v.syncThinkingOpen()
	if open.Peek() {
		t.Fatal("syncThinkingOpen overrode the user's manual close")
	}
	v.thinkingUser[g.key] = 1
	open.Set(true)
	g = &activityGroup{key: "think:1", failed: 1, atTail: true}
	v.rowCache.rows = []transcriptRow{{kind: rowActivitySummary, key: g.key, activity: g}}
	v.syncThinkingOpen()
	if !open.Peek() {
		t.Fatal("syncThinkingOpen overrode the user's manual open")
	}
	v.rowCache.rows = nil
	v.syncThinkingOpen()
	if len(v.thinkingOpen) != 0 || len(v.thinkingUser) != 0 {
		t.Fatal("stale Thinking State open state was not cleared")
	}
}

func TestActivityGroupDurationUsesFirstItemTimeNotTurnStart(t *testing.T) {
	v := newViewForRows()
	grep := doneCall("g1", "Grep", map[string]any{"pattern": "x"}, false)
	entry := &transcript.Entry{ID: "a1", CreatedAt: 602000}
	items := []activityItem{{kind: actTool, e: entry, call: grep, startedAt: 600000, endedAt: 602000, key: "a1/0/g1"}}
	g := v.buildActivityGroup("think:g1", items, "", 0, 0, activityRunState{})
	if g.startedAt != 600000 {
		t.Fatalf("startedAt = %v, want first item time 600000", g.startedAt)
	}
	if got := activityDurationMs(g); got != 2000 {
		t.Fatalf("duration = %v, want 2000ms (not the turn start)", got)
	}
	if label := activityCompletedLabel(g); !strings.Contains(label, "2s") || strings.Contains(label, "10m") {
		t.Fatalf("completed label = %q", label)
	}
	sameEntry := &activityGroup{startedAt: 600000, endedAt: 600000, thinkingMs: 2000, counts: activityCounts{searches: 1}}
	if got := activityDurationMs(sameEntry); got != 2000 {
		t.Fatalf("single-entry duration with thinkingMs = %v, want 2000ms", got)
	}
}

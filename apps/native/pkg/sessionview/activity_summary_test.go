package sessionview

import (
	"encoding/json"
	"fmt"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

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
		{activityCurrent{kind: curThinking}, "Thinking…", ""},
	}
	for _, c := range cases {
		main, mono := activityCurrentText(c.cur)
		if main != l10n.L(c.main) || mono != c.mono {
			t.Errorf("%+v: got (%q, %q), want (%q, %q)", c.cur, main, mono, l10n.L(c.main), c.mono)
		}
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

func newViewForRows() *View {
	return &View{flags: map[string]*ui.Signal[bool]{}, calls: map[*transcript.ToolCall]*callView{}}
}

func imageResultCall(id, name string) *transcript.ToolCall {
	c := doneCall(id, name, map[string]any{"file_path": "/repo/picture.png"}, false)
	c.Result.Content = json.RawMessage(`[{"type":"image","source":{"type":"base64","mediaType":"image/png","data":"AA=="}}]`)
	return c
}

func TestHighSignalCallsStayStandalone(t *testing.T) {
	high := []*transcript.ToolCall{
		doneCall("t", "Task", map[string]any{"description": "do"}, false),
		doneCall("q", "AskUser", map[string]any{"question": "ok?"}, false),
		doneCall("s", "ExitSpecMode", map[string]any{"plan": "1. Ship"}, false),
		doneCall("f", "Execute", map[string]any{"command": "go test"}, true),
		imageResultCall("i", "Read"),
	}
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: high}}},
	}
	rows := newViewForRows().cachedRows(entries, "", false)
	for _, r := range rows {
		if r.kind == rowActivitySummary {
			t.Fatalf("high-signal calls folded into a summary: %+v", r.activity)
		}
	}
	found := map[*transcript.ToolCall]bool{}
	for _, r := range rows {
		if r.kind == rowCall && r.call != nil && r.standalone {
			found[r.call] = true
		}
	}
	for _, c := range high {
		if !found[c] {
			t.Errorf("%s is not a standalone row: %+v", c.Use.Name, rows)
		}
	}
}

func TestCustomToolViewStaysStandalone(t *testing.T) {
	name := "custom___tool"
	RegisterToolView(name, ToolView{Icon: "list-filter", Open: true, Detail: func(ToolContext) {}})
	t.Cleanup(func() { delete(toolViews, name) })
	call := doneCall("c", name, map[string]any{}, false)
	v := newViewForRows()
	if got := v.classifyActivityCall(call); got != actClassHigh {
		t.Fatalf("custom ToolView class = %v, want standalone", got)
	}
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{call}}}},
	}
	rows := v.cachedRows(entries, "", false)
	if len(rows) != 3 || rows[1].kind != rowCall || rows[1].call != call || !rows[1].standalone {
		t.Fatalf("custom ToolView rows = %+v", rows)
	}
}

func TestExecutionProcessFoldsIntoActivitySummary(t *testing.T) {
	calls := []*transcript.ToolCall{
		doneCall("r1", "Read", map[string]any{"file_path": "/repo/a.go"}, false),
		doneCall("g1", "Grep", map[string]any{"pattern": "foo"}, false),
		doneCall("e1", "Edit", map[string]any{"file_path": "/repo/a.go"}, false),
		doneCall("e2", "Write", map[string]any{"file_path": "/repo/a.go"}, false),
		doneCall("c1", "Create", map[string]any{"file_path": "/repo/new.go"}, false),
		doneCall("x1", "Execute", map[string]any{"command": "go test ./..."}, false),
		doneCall("x2", "Execute", map[string]any{"command": "go vet ./..."}, false),
		doneCall("m1", "memory___memory_search", map[string]any{"query": "x"}, false),
		doneCall("s1", "Skill", map[string]any{"skill": "code-review"}, false),
	}
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{
			{Kind: transcript.Thinking, ID: "a1:0", Text: "plan"},
			{Kind: transcript.Tools, ID: "a1:1", Calls: calls},
			{Kind: transcript.Text, ID: "a1:2", Text: "done"},
		}},
	}
	rows := newViewForRows().cachedRows(entries, "", false)
	if len(rows) != 4 || rows[1].kind != rowActivitySummary || rows[1].activity == nil {
		t.Fatalf("rows = %+v", rows)
	}
	g := rows[1].activity
	want := activityCounts{reads: 1, searches: 1, edits: 1, creates: 1, commands: 2, other: 2}
	if g.counts != want {
		t.Fatalf("counts = %+v, want %+v", g.counts, want)
	}
	if len(g.items) != len(calls)+1 {
		t.Fatalf("items = %d, want %d", len(g.items), len(calls)+1)
	}
	if got := activityPlainSummary(g); got != "Edited 1 file · Created 1 file · Ran 2 commands" {
		t.Fatalf("summary = %q", got)
	}
}

func TestScriptWithExecuteEditAndCreateFoldsIntoSummary(t *testing.T) {
	script := scriptTestCall("s1", "// Run and edit\nawait tools.Execute({}); await tools.Edit({}); await tools.Create({}); await tools.Read({}); await tools.memory.memory_search({});", []*transcript.ToolCall{
		doneCall("n1", "Execute", map[string]any{"command": "go test"}, false),
		doneCall("n2", "Edit", map[string]any{"file_path": "/repo/a.go"}, false),
		doneCall("n3", "Create", map[string]any{"file_path": "/repo/new.go"}, false),
		doneCall("n4", "Read", map[string]any{"file_path": "/repo/a.go"}, false),
		doneCall("n5", "memory__memory_search", map[string]any{"query": "x"}, false),
	}, scriptCompletedContent("s1", "completed", "output"))
	script.Lifecycle = true
	v := newViewForRows()
	if got := v.classifyActivityCall(script); got != actClassScript {
		t.Fatalf("Script with Execute/Edit/Create class = %v, want actClassScript", got)
	}
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{script}}}},
	}
	rows := v.cachedRows(entries, "", false)
	if len(rows) != 3 || rows[1].kind != rowActivitySummary || rows[1].activity == nil {
		t.Fatalf("rows = %+v", rows)
	}
	g := rows[1].activity
	want := activityCounts{reads: 1, edits: 1, creates: 1, commands: 1, other: 1}
	if g.counts != want {
		t.Fatalf("counts = %+v, want %+v", g.counts, want)
	}
	if got := activityPlainSummary(g); got != "Edited 1 file · Created 1 file · Ran 1 command" {
		t.Fatalf("summary = %q", got)
	}
	if run := v.scriptRun(script); run.Output != "output" {
		t.Fatalf("script output lost: %q", run.Output)
	}
}

func TestPureWaitForScriptIsTransparentBesideAScript(t *testing.T) {
	nested := doneCall("n1", "Read", map[string]any{"file_path": "/a.go"}, false)
	script := &transcript.ToolCall{
		Use:    protocol.ToolUse{ID: "s1", Name: transcript.ScriptTool},
		Input:  map[string]any{"script": "// Read\nawait tools.Read({})"},
		Nested: []*transcript.ToolCall{nested},
		Result: &protocol.ToolResult{Content: json.RawMessage(`[{"type":"text","text":"{\"toolCallId\":\"s1\",\"status\":\"completed\"}"}]`)},
	}
	wait := &transcript.ToolCall{
		Use:    protocol.ToolUse{ID: "w1", Name: transcript.WaitForScriptTool},
		Input:  map[string]any{"toolCallId": "s1", "action": "status"},
		Result: &protocol.ToolResult{Content: json.RawMessage(`[{"type":"text","text":"{\"toolCallId\":\"s1\",\"status\":\"completed\"}"}]`)},
	}
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{script, wait}}}},
	}
	rows := newViewForRows().cachedRows(entries, "", false)
	if len(rows) != 3 || rows[1].kind != rowActivitySummary {
		t.Fatalf("rows = %+v", rows)
	}
	if len(rows[1].activity.items) != 2 || rows[1].activity.items[0].kind != actScript || rows[1].activity.items[1].kind != actWait {
		t.Fatalf("items = %+v", rows[1].activity.items)
	}
}

func (h *harness) click(name string) {
	h.t.Helper()
	if err := h.tt.Click(name); err != nil {
		h.t.Fatalf("click %q: %v; texts %q", name, err, h.tt.Texts())
	}
	h.frame()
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

func TestScriptWithTextOutputStillFoldsAndKeepsDetailData(t *testing.T) {
	script := "// Search and read\nawait tools.exa.web_search_exa({ query: 'theme' });\nawait tools.Read({ file_path: 'theme.go' });\nawait tools.Grep({ pattern: 'color' });\nawait tools.TodoWrite({ todos: [] });"
	call := scriptTestCall("s1", script, []*transcript.ToolCall{
		doneCall("n1", "exa__web_search_exa", map[string]any{"query": "theme"}, false),
		doneCall("n2", "Read", map[string]any{"file_path": "/repo/theme.go"}, false),
		doneCall("n3", "Grep", map[string]any{"pattern": "color"}, false),
		doneCall("n4", "TodoWrite", map[string]any{"todos": []any{}}, false),
	}, scriptCompletedContent("s1", "completed", "web search hits"))
	v := newViewForRows()
	if got := v.classifyActivityCall(call); got != actClassScript {
		t.Fatalf("Script with text output class = %v, want actClassScript", got)
	}
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{call}}}},
	}
	rows := v.cachedRows(entries, "", false)
	if len(rows) != 3 || rows[1].kind != rowActivitySummary || rows[1].activity == nil {
		t.Fatalf("rows = %+v", rows)
	}
	g := rows[1].activity
	if g.counts.reads != 1 || g.counts.searches != 2 || g.counts.other != 0 {
		t.Fatalf("counts = %+v, want 1 read, 2 searches, 0 other", g.counts)
	}
	if got := activityPlainSummary(g); got != "Read 1 file · Searched 2 times" {
		t.Fatalf("summary = %q", got)
	}
	run := v.scriptRun(call)
	if run.Output != "web search hits" || run.LogPath != "/tmp/script.log" || !strings.Contains(run.Stats, "4 calls") {
		t.Fatalf("detail data = %+v", run)
	}
}

func TestScriptNeedsStandaloneOnlyForFailureErrorImagesOrHighSignalNested(t *testing.T) {
	read := doneCall("n1", "Read", map[string]any{"file_path": "/repo/a.go"}, false)
	okScript := func(id string) *transcript.ToolCall {
		return scriptTestCall(id, "await tools.Read({})", []*transcript.ToolCall{read}, scriptCompletedContent(id, "completed", "printed output"))
	}
	v := newViewForRows()
	if got := v.classifyActivityCall(okScript("s1")); got != actClassScript {
		t.Fatalf("output-only Script class = %v", got)
	}
	failed := scriptTestCall("s2", "await tools.Read({})", []*transcript.ToolCall{read}, scriptCompletedContent("s2", "failed", "printed output"))
	if got := v.classifyActivityCall(failed); got != actClassHigh {
		t.Fatalf("failed Script class = %v", got)
	}
	errored := scriptTestCall("s3", "await tools.Read({})", []*transcript.ToolCall{read}, []map[string]any{
		{"type": "text", "text": `{"toolCallId":"s3","status":"failed","error":"boom"}`},
	})
	if got := v.classifyActivityCall(errored); got != actClassHigh {
		t.Fatalf("errored Script class = %v", got)
	}
	withImage := scriptTestCall("s4", "await tools.Read({})", []*transcript.ToolCall{read}, []map[string]any{
		{"type": "image", "source": map[string]any{"type": "base64", "mediaType": "image/png", "data": "AA=="}},
		{"type": "text", "text": `{"toolCallId":"s4","status":"completed"}`},
	})
	if got := v.classifyActivityCall(withImage); got != actClassHigh {
		t.Fatalf("image Script class = %v", got)
	}
	withEdit := scriptTestCall("s5", "await tools.Read({}); await tools.Edit({}); await tools.Execute({}); await tools.Create({})", []*transcript.ToolCall{
		read,
		doneCall("n2", "Edit", map[string]any{"file_path": "/repo/a.go"}, false),
		doneCall("n3", "Execute", map[string]any{"command": "go test"}, false),
		doneCall("n4", "Create", map[string]any{"file_path": "/repo/new.go"}, false),
	}, scriptCompletedContent("s5", "completed", "printed output"))
	if got := v.classifyActivityCall(withEdit); got != actClassScript {
		t.Fatalf("Script with Edit/Execute/Create class = %v, want actClassScript", got)
	}
	for _, tc := range []struct {
		name   string
		nested *transcript.ToolCall
	}{
		{"write Workstream", doneCall("nw", "droi-workstream__update_task", map[string]any{"task_id": "TASK-1"}, false)},
		{"AskUser", doneCall("na", "AskUser", map[string]any{"question": "ok?"}, false)},
		{"Task", doneCall("nt", "Task", map[string]any{"description": "do"}, false)},
		{"ExitSpecMode", doneCall("ns", "ExitSpecMode", map[string]any{"plan": "1. Ship"}, false)},
		{"nested image", imageResultCall("ni", "Read")},
		{"nested failure", doneCall("nf", "Read", map[string]any{"file_path": "/repo/a.go"}, true)},
	} {
		s := scriptTestCall("sx", "await tools.Read({})", []*transcript.ToolCall{read, tc.nested}, scriptCompletedContent("sx", "completed", "printed output"))
		if got := v.classifyActivityCall(s); got != actClassHigh {
			t.Errorf("Script with %s class = %v, want standalone", tc.name, got)
		}
	}
	waitOutput := &transcript.ToolCall{
		Use:    protocol.ToolUse{ID: "w1", Name: transcript.WaitForScriptTool},
		Input:  map[string]any{"toolCallId": "s1"},
		Result: &protocol.ToolResult{Content: json.RawMessage(`[{"type":"text","text":"printed output"},{"type":"text","text":"{\"toolCallId\":\"s1\",\"status\":\"completed\"}"}]`)},
	}
	if got := v.classifyActivityCall(waitOutput); got != actClassWait {
		t.Fatalf("WaitForScript with output class = %v, want actClassWait", got)
	}
	waitError := &transcript.ToolCall{
		Use:    protocol.ToolUse{ID: "w2", Name: transcript.WaitForScriptTool},
		Input:  map[string]any{"toolCallId": "s1"},
		Result: &protocol.ToolResult{Content: json.RawMessage(`[{"type":"text","text":"{\"toolCallId\":\"s1\",\"status\":\"failed\",\"error\":\"boom\"}"}]`)},
	}
	if got := v.classifyActivityCall(waitError); got != actClassHigh {
		t.Fatalf("WaitForScript with error class = %v", got)
	}
	waitImage := &transcript.ToolCall{
		Use:    protocol.ToolUse{ID: "w3", Name: transcript.WaitForScriptTool},
		Input:  map[string]any{"toolCallId": "s1"},
		Result: &protocol.ToolResult{Content: json.RawMessage(`[{"type":"image","source":{"type":"base64","mediaType":"image/png","data":"AA=="}},{"type":"text","text":"{\"toolCallId\":\"s1\",\"status\":\"completed\"}"}]`)},
	}
	if got := v.classifyActivityCall(waitImage); got != actClassHigh {
		t.Fatalf("WaitForScript with image class = %v, want standalone", got)
	}
}

func TestWaitForScriptWithOutputFoldsBesideReadAndKeepsOutput(t *testing.T) {
	wait := &transcript.ToolCall{
		Use:    protocol.ToolUse{ID: "w1", Name: transcript.WaitForScriptTool},
		Input:  map[string]any{"toolCallId": "s1"},
		Result: &protocol.ToolResult{Content: json.RawMessage(`[{"type":"text","text":"printed output"},{"type":"text","text":"{\"toolCallId\":\"s1\",\"status\":\"completed\"}"}]`)},
	}
	read := doneCall("r1", "Read", map[string]any{"file_path": "/repo/a.go"}, false)
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{wait, read}}}},
	}
	v := newViewForRows()
	rows := v.cachedRows(entries, "", false)
	if len(rows) != 3 || rows[1].kind != rowActivitySummary || rows[1].activity == nil {
		t.Fatalf("rows = %+v", rows)
	}
	if len(rows[1].activity.items) != 2 || rows[1].activity.items[0].kind != actWait || rows[1].activity.items[1].kind != actTool {
		t.Fatalf("items = %+v", rows[1].activity.items)
	}
	if got := v.result(wait).Text; !strings.Contains(got, "printed output") {
		t.Fatalf("WaitForScript result lost its output: %q", got)
	}
	if got := v.scriptRun(wait).Output; got != "printed output" {
		t.Fatalf("WaitForScript run output = %q", got)
	}
}

func TestSingleWaitForScriptWithTextOutputStaysStandalone(t *testing.T) {
	wait := &transcript.ToolCall{
		Use:    protocol.ToolUse{ID: "w1", Name: transcript.WaitForScriptTool},
		Input:  map[string]any{"toolCallId": "s1"},
		Result: &protocol.ToolResult{Content: json.RawMessage(`[{"type":"text","text":"printed output"},{"type":"text","text":"{\"toolCallId\":\"s1\",\"status\":\"completed\"}"}]`)},
	}
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{wait}}}},
	}
	rows := newViewForRows().cachedRows(entries, "", false)
	if len(rows) != 3 || rows[1].kind != rowCall || rows[1].call != wait || !rows[1].standalone {
		t.Fatalf("single WaitForScript rows = %+v", rows)
	}
}

func TestZeroNestedScriptWithOutputStaysStandaloneAndLabelsNeverBlank(t *testing.T) {
	v := newViewForRows()
	script := scriptTestCall("s1", "await text('hello');", nil, scriptCompletedContent("s1", "completed", "printed output"))
	if got := v.classifyActivityCall(script); got != actClassHigh {
		t.Fatalf("zero-nested Script class = %v, want standalone", got)
	}
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{script}}}},
	}
	rows := v.cachedRows(entries, "", false)
	if len(rows) != 3 || rows[1].kind != rowCall || rows[1].call != script || !rows[1].standalone {
		t.Fatalf("zero-nested rows = %+v", rows)
	}
	if run := v.scriptRun(script); run.Output != "printed output" {
		t.Fatalf("zero-nested Script output = %q", run.Output)
	}
	g := &activityGroup{startedAt: 1000, endedAt: 2000}
	if got := activityCompletedLabel(g); got == "" {
		t.Fatal("completed label is empty for an empty group")
	}
	if got := v.activityAccessibleLabel(g, time.UnixMilli(2000)); got == "" {
		t.Fatal("accessible label is empty for an empty group")
	}
	if got := v.activityAccessibleLabel(&activityGroup{running: true}, time.UnixMilli(2000)); got == "" {
		t.Fatal("accessible label is empty for a running group with no current action")
	}
	k := kit.New(theme.Parse("light"), theme.FontChoice(""), theme.TextSize(""), 1)
	if spans := activityCompletedSpans(k, k.T, g); len(spans) == 0 {
		t.Fatal("completed spans are empty for an empty group")
	}
}

func TestMetadataToolsFoldQuietlyAndStayAloneWhenOnlyMetadata(t *testing.T) {
	v := newViewForRows()
	mixed := []*transcript.ToolCall{
		doneCall("t1", "ToolSearch", map[string]any{"query": "web"}, false),
		doneCall("r1", "Read", map[string]any{"file_path": "/repo/a.go"}, false),
		doneCall("g1", "Grep", map[string]any{"pattern": "x"}, false),
		doneCall("d1", "TodoWrite", map[string]any{"todos": []any{}}, false),
	}
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: mixed}}},
	}
	rows := v.cachedRows(entries, "", false)
	if len(rows) != 3 || rows[1].kind != rowActivitySummary || rows[1].activity == nil {
		t.Fatalf("mixed rows = %+v", rows)
	}
	if got := activityPlainSummary(rows[1].activity); got != "Read 1 file · Searched 1 time" {
		t.Fatalf("mixed summary = %q, metadata leaked a count", got)
	}
	onlyTodo := []*transcript.ToolCall{
		doneCall("d1", "TodoWrite", map[string]any{"todos": []any{}}, false),
		doneCall("d2", "TodoWrite", map[string]any{"todos": []any{}}, false),
	}
	onlyEntries := []*transcript.Entry{
		{ID: "u2", User: true, CreatedAt: 3000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u2:0", Text: "go"}}},
		{ID: "a2", CreatedAt: 4000, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a2:0", Calls: onlyTodo}}},
	}
	onlyRows := newViewForRows().cachedRows(onlyEntries, "", false)
	if len(onlyRows) != 4 || onlyRows[1].kind != rowCall || onlyRows[2].kind != rowCall || onlyRows[3].kind != rowTurnEnd {
		t.Fatalf("metadata-only rows = %+v", onlyRows)
	}
	onlyScript := scriptTestCall("s9", "await tools.TodoWrite({})", []*transcript.ToolCall{doneCall("d9", "TodoWrite", map[string]any{"todos": []any{}}, false)}, scriptCompletedContent("s9", "completed"))
	if got := v.classifyActivityCall(onlyScript); got != actClassHigh {
		t.Fatalf("metadata-only Script class = %v, want standalone", got)
	}
}

func TestReadOnlyWorkstreamQueriesFoldAndWritesStayHighSignal(t *testing.T) {
	v := newViewForRows()
	readOnly := []*transcript.ToolCall{
		doneCall("l1", "droi-workstream__list_agents", map[string]any{}, false),
		doneCall("l2", "droi-workstream___list_tasks", map[string]any{}, false),
		doneCall("l3", "mcp__droi-workstream__read_task", map[string]any{"task_id": "TASK-1"}, false),
	}
	writes := []*transcript.ToolCall{
		doneCall("w1", "droi-workstream__update_task", map[string]any{"task_id": "TASK-1"}, false),
		doneCall("w2", "droi-workstream__write_shared_file", map[string]any{"path": "plan.md"}, false),
	}
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: append(append([]*transcript.ToolCall{}, readOnly...), writes...)}}},
	}
	rows := v.cachedRows(entries, "", false)
	var summary *activityGroup
	lifted := map[string]bool{}
	for _, r := range rows {
		switch r.kind {
		case rowActivitySummary:
			summary = r.activity
		case rowCall:
			if r.call != nil {
				lifted[r.call.Use.ID] = r.lifted
			}
		}
	}
	if summary == nil || summary.counts.lookups != 3 || summary.counts.reads != 0 {
		t.Fatalf("summary = %+v", summary)
	}
	if got := activityCompletedLabel(summary); !strings.HasPrefix(got, "Looked up 3 times") || strings.Contains(got, "Read") {
		t.Fatalf("completed label = %q", got)
	}
	if got := v.activityAccessibleLabel(summary, time.UnixMilli(2000)); got == "" {
		t.Fatal("accessible label is empty")
	}
	for _, c := range readOnly {
		if _, ok := lifted[c.Use.ID]; ok {
			t.Errorf("read-only query %s rendered as a lifted row", c.Use.Name)
		}
	}
	for _, c := range writes {
		if !lifted[c.Use.ID] {
			t.Errorf("write call %s did not lift", c.Use.Name)
		}
	}
	block := func(calls ...*transcript.ToolCall) transcript.Block {
		return transcript.Block{Kind: transcript.Tools, ID: "b", Calls: calls}
	}
	if v.lifted(block(readOnly...)) {
		t.Fatal("read-only Workstream queries lifted")
	}
	if !v.lifted(block(writes...)) {
		t.Fatal("write Workstream calls did not lift")
	}
	readScript := scriptTestCall("s1", "// List agents\nawait tools.droi_workstream.list_agents({});", []*transcript.ToolCall{
		doneCall("n1", "droi-workstream__list_agents", map[string]any{}, false),
	}, scriptCompletedContent("s1", "completed", "listed agents"))
	readScript.Lifecycle = true
	if got := v.classifyActivityCall(readScript); got != actClassScript {
		t.Fatalf("read-only Workstream Script class = %v, want actClassScript", got)
	}
	if v.lifted(block(readScript)) {
		t.Fatal("Script with a read-only Workstream query lifted")
	}
	writeScript := scriptTestCall("s2", "// Update task\nawait tools.droi_workstream.update_task({});", []*transcript.ToolCall{
		doneCall("n2", "droi-workstream__update_task", map[string]any{"task_id": "TASK-1"}, false),
	}, scriptCompletedContent("s2", "completed"))
	writeScript.Lifecycle = true
	if !v.lifted(block(writeScript)) {
		t.Fatal("Script with only write Workstream calls did not lift")
	}
	if cur := currentOfTool(doneCall("l4", "droi-workstream__list_agents", map[string]any{}, false)); cur.tool != transcript.ToolListAgents {
		t.Fatalf("currentOfTool(list_agents) = %+v", cur)
	}
}

func TestReadOnlyWebMCPAndRegularMCPFoldIntoSummary(t *testing.T) {
	calls := []*transcript.ToolCall{
		doneCall("s1", "exa__web_search_exa", map[string]any{"query": "go"}, false),
		doneCall("s2", "metaso__web_reader", map[string]any{"url": "https://example.com"}, false),
		doneCall("w1", "exa__web_search_write", map[string]any{"query": "go"}, false),
		doneCall("m1", "memory___memory_search", map[string]any{"query": "go"}, false),
	}
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: calls}}},
	}
	rows := newViewForRows().cachedRows(entries, "", false)
	if len(rows) != 3 || rows[1].kind != rowActivitySummary || rows[1].activity == nil {
		t.Fatalf("rows = %+v", rows)
	}
	g := rows[1].activity
	if g.counts.searches != 2 || g.counts.other != 2 || len(g.items) != 4 {
		t.Fatalf("summary = %+v", g)
	}
	if got := activityPlainSummary(g); got != "Searched 2 times · Ran 2 tools" {
		t.Fatalf("summary = %q", got)
	}
}

func TestActivitySummaryCompletedRowAndExpandedReads(t *testing.T) {
	var msgs []fakedaemon.Message
	msgs = append(msgs, fakedaemon.Message{Role: "user", Text: "fix the timeout"})
	var calls []map[string]any
	var results []fakedaemon.Message
	for i := range 5 {
		id := fmt.Sprintf("r%d", i)
		calls = append(calls, map[string]any{"type": "tool_use", "id": id, "name": "Read", "input": map[string]any{"file_path": fmt.Sprintf("apps/native/pkg/auth/file%d.go", i)}})
		results = append(results, fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": id, "content": "package auth"}}})
	}
	calls = append(calls,
		map[string]any{"type": "tool_use", "id": "g1", "name": "Grep", "input": map[string]any{"pattern": "timeout"}},
		map[string]any{"type": "tool_use", "id": "e1", "name": "Edit", "input": map[string]any{"file_path": "apps/native/pkg/auth/session.go", "old_string": "a", "new_string": "b"}},
		map[string]any{"type": "tool_use", "id": "x1", "name": "Execute", "input": map[string]any{"command": "go test ./apps/native/pkg/auth"}},
	)
	msgs = append(msgs, fakedaemon.Message{Role: "assistant", Content: calls})
	results = append(results,
		fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "g1", "content": "a.go:1: timeout"}}},
		fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "e1", "content": `{"success":true,"file_path":"apps/native/pkg/auth/session.go","diffLines":[{"type":"removed","content":"timeout := 1s","lineNumber":{"old":10}},{"type":"added","content":"timeout := 5s","lineNumber":{"new":10}}]}`}}},
		fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "x1", "content": "ok\nPASS"}}},
	)
	msgs = append(msgs, results...)
	msgs = append(msgs, fakedaemon.Message{Role: "assistant", Text: "Fixed the timeout."})
	h := newHarness(t, fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Ordinary", Cwd: "/repo", Messages: msgs}}})
	var summaryLabel string
	h.until("the summary", func() bool {
		for _, txt := range h.tt.Texts() {
			if strings.HasPrefix(txt, "Edited 1 file") {
				summaryLabel = txt
				return true
			}
		}
		return false
	})
	if !strings.Contains(summaryLabel, "Ran 1 command") || !strings.Contains(summaryLabel, "Read 5 files") {
		t.Fatalf("summary = %q", summaryLabel)
	}
	if h.hasText("Edit: apps/native/pkg/auth/session.go") || h.hasText("Execute: go test ./apps/native/pkg/auth") {
		t.Fatalf("folded Edit/Execute rows visible before expanding: %q", h.tt.Texts())
	}
	if h.hasText("Read: apps/native/pkg/auth/file0.go") || h.hasText("Grep: timeout") {
		t.Fatalf("low-noise rows visible before expanding: %q", h.tt.Texts())
	}
	h.click(summaryLabel)
	h.until("expanded reads and searches", func() bool {
		return h.hasText("Read: apps/native/pkg/auth/file0.go") && h.hasText("Grep: timeout") &&
			h.hasText("Read files · 5") && h.hasText("Search · 1") &&
			h.hasText("Edit: apps/native/pkg/auth/session.go") && h.hasText("Execute: go test ./apps/native/pkg/auth") &&
			h.hasText("Edited file · 1") && h.hasText("Command · 1")
	})
	h.click("Edit: apps/native/pkg/auth/session.go")
	h.until("the Edit diff", func() bool { return h.hasText("timeout := 1s") && h.hasText("timeout := 5s") })
	h.click("Execute: go test ./apps/native/pkg/auth")
	h.until("the Execute output", func() bool { return h.hasText("PASS") })
}

func TestActivitySummaryExpandedShowsCreateAndOtherMCP(t *testing.T) {
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "create a file and search memory"},
		{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "c1", "name": "Create", "input": map[string]any{"file_path": "apps/native/pkg/auth/new.go", "content": "package auth\n\nfunc newThing() {}\n"}},
			{"type": "tool_use", "id": "m1", "name": "memory___memory_search", "input": map[string]any{"query": "timeout"}},
		}},
		{Role: "tool", Content: []map[string]any{
			{"type": "tool_result", "toolUseId": "c1", "content": `{"success":true}`},
			{"type": "tool_result", "toolUseId": "m1", "content": "memory hit: timeout"},
		}},
		{Role: "assistant", Text: "Created it."},
	}
	h := newHarness(t, fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Create and MCP", Cwd: "/repo", Messages: msgs}}})
	var summaryLabel string
	h.until("the summary", func() bool {
		for _, txt := range h.tt.Texts() {
			if strings.HasPrefix(txt, "Created 1 file") {
				summaryLabel = txt
				return true
			}
		}
		return false
	})
	if !strings.Contains(summaryLabel, "Ran 1 tool") {
		t.Fatalf("summary = %q", summaryLabel)
	}
	h.click(summaryLabel)
	h.until("the expanded Create and MCP rows", func() bool {
		return h.hasText("Create: apps/native/pkg/auth/new.go") && h.hasText("memory___memory_search: timeout")
	})
	h.click("Create: apps/native/pkg/auth/new.go")
	h.until("the Create diff", func() bool { return h.hasText("package auth") && h.hasText("func newThing() {}") })
	h.click("memory___memory_search: timeout")
	h.until("the MCP result", func() bool { return h.hasText("memory hit: timeout") })
}

func TestActivitySummaryScriptRunningShowsCommentAndCompletedCounts(t *testing.T) {
	script := "// Read every theme surface\nfor (const f of files) await tools.Read({ file_path: f });"
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "check the theme"},
		{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "s1", "name": "Script", "input": map[string]any{"script": script}},
		}},
		{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "n1", "name": "Read", "input": map[string]any{"file_path": "apps/native/pkg/theme/theme.go"},
				"scriptExecution": map[string]any{"runId": "s1", "outerToolUseId": "s1"}},
		}},
		{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "n1", "content": "package theme"}}},
		{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "n2", "name": "Read", "input": map[string]any{"file_path": "apps/native/pkg/theme/contrast.go"},
				"scriptExecution": map[string]any{"runId": "s1", "outerToolUseId": "s1"}},
		}},
	}
	h := newHarness(t, fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Running script", Cwd: "/repo", Messages: msgs}}})
	h.markWorking(protocol.DroidWorkingStateExecutingTool)
	h.until("the running summary", func() bool {
		return h.hasText("Running Script") && h.hasText("// Read every theme surface") && h.hasText("Read 1 file")
	})
	if h.hasText("活动") || h.hasText("events") {
		t.Fatalf("old event count shown: %q", h.tt.Texts())
	}
	h.click("Running Script // Read every theme surface, Read 1 file")
	h.until("the expanded script", func() bool {
		return h.hasText("2 files") && h.hasText("Read: apps/native/pkg/theme/theme.go") && h.hasText("Read: apps/native/pkg/theme/contrast.go")
	})
}

func TestActivitySummaryCompletedScriptWithRunningNestedCallShowsIt(t *testing.T) {
	script := "// Read every theme surface\nfor (const f of files) await tools.Read({ file_path: f });"
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "check the theme"},
		{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "s1", "name": "Script", "input": map[string]any{"script": script}},
		}},
		{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "n1", "name": "Read", "input": map[string]any{"file_path": "apps/native/pkg/theme/theme.go"},
				"scriptExecution": map[string]any{"runId": "s1", "outerToolUseId": "s1"}},
		}},
		{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "n1", "content": "package theme"}}},
		{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "n2", "name": "Read", "input": map[string]any{"file_path": "apps/native/pkg/theme/contrast.go"},
				"scriptExecution": map[string]any{"runId": "s1", "outerToolUseId": "s1"}},
		}},
		{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "s1", "content": []map[string]any{
			{"type": "text", "text": "[Script completed · 1 call]"},
			{"type": "text", "text": `{"toolCallId":"s1","status":"completed"}`},
		}}}},
	}
	h := newHarness(t, fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Running nested", Cwd: "/repo", Messages: msgs}}})
	h.markWorking(protocol.DroidWorkingStateExecutingTool)
	h.until("the running nested action", func() bool {
		return h.hasText("Reading contrast.go") && h.hasText("Read 1 file")
	})
}

func TestActivitySummaryScriptCompletedSectionsAndPagination(t *testing.T) {
	script := "// Read the three configs\nawait tools.Read({ file_path: 'a' });\nawait tools.Read({ file_path: 'b' });\nawait tools.Read({ file_path: 'c' });\n" +
		"// Read every theme surface\nfor (const f of files) await tools.Read({ file_path: f });"
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "audit the theme"},
		{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "s1", "name": "Script", "input": map[string]any{"script": script}},
		}},
	}
	const reads = 60
	for i := range reads {
		use := fmt.Sprintf("n%d", i)
		msgs = append(msgs,
			fakedaemon.Message{Role: "assistant", Content: []map[string]any{
				{"type": "tool_use", "id": use, "name": "Read", "input": map[string]any{"file_path": fmt.Sprintf("apps/native/pkg/theme/file%02d.go", i)},
					"scriptExecution": map[string]any{"runId": "s1", "outerToolUseId": "s1"}},
			}},
			fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": use, "content": "package theme"}}},
		)
	}
	msgs = append(msgs, fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "s1", "content": []map[string]any{
		{"type": "text", "text": "[Script completed · 60 calls · log: /tmp/script.log]"},
		{"type": "text", "text": "{\"toolCallId\":\"s1\",\"status\":\"completed\"}"},
	}}}})
	h := newHarness(t, fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Script", Cwd: "/repo", Messages: msgs}}})
	var summaryLabel string
	h.until("the summary", func() bool {
		for _, txt := range h.tt.Texts() {
			if strings.HasPrefix(txt, "Read 60 files") {
				summaryLabel = txt
				return true
			}
		}
		return false
	})
	h.click(summaryLabel)
	h.until("the first section open", func() bool {
		return h.hasText("// Read the three configs") && h.hasText("Read: apps/native/pkg/theme/file00.go")
	})
	if h.hasText("Read: apps/native/pkg/theme/file03.go") {
		t.Fatalf("the 57-file section is open before its head is clicked: %q", h.tt.Texts())
	}
	h.click("// Read every theme surface 57 files")
	h.until("the first 50 files", func() bool {
		return h.hasText("Read: apps/native/pkg/theme/file52.go") && h.hasText("Show the other 7 files")
	})
	if h.hasText("Read: apps/native/pkg/theme/file53.go") {
		t.Fatalf("more than 50 files rendered before show more: %q", h.tt.Texts())
	}
	h.tt.Scroll(ui.Point{X: 450, Y: 320}, 0, 1200)
	h.frame()
	h.click("Show the other 7 files")
	h.until("all 57 files", func() bool {
		return h.hasText("Read: apps/native/pkg/theme/file59.go") && !h.hasText("Show the other")
	})

	// The Script header opens the Script detail: source, stats and log path.
	h.tt.Scroll(ui.Point{X: 450, Y: 320}, 0, -100000)
	h.frame()
	h.click("Script: Read")
	h.until("the script detail", func() bool {
		_, copyOK := h.tt.Find("Copy log path")
		return h.hasText("SOURCE") && h.hasText("60 calls") && h.hasText("/tmp/script.log") && copyOK
	})
}

func TestActivityOnlyThinkingDoesNotRepeatDuration(t *testing.T) {
	g := &activityGroup{counts: activityCounts{}, thoughts: 1, thinkingMs: 5000, startedAt: 1000, endedAt: 6000}
	if got := activityCompletedLabel(g); got != "Thought for 5s" {
		t.Fatalf("completed label = %q, want Thought for 5s", got)
	}
	k := kit.New(theme.Parse("light"), theme.FontChoice(""), theme.TextSize(""), 1)
	var parts []string
	for _, span := range activityCompletedSpans(k, k.T, g) {
		parts = append(parts, span.Text)
	}
	if got := strings.Join(parts, ""); got != "Thought for 5s" {
		t.Fatalf("completed spans = %q, want Thought for 5s", got)
	}
}

func TestImageOnlyScriptStaysStandaloneAndShowsPicture(t *testing.T) {
	photo := solidPhoto(t, color.RGBA{R: 200, G: 30, B: 30, A: 255})
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "show the picture"},
		{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "s1", "name": "Script", "input": map[string]any{"script": "// Read and show\nawait tools.Read({ file_path: 'a.go' });"}},
			{"type": "tool_use", "id": "n1", "name": "Read", "input": map[string]any{"file_path": "a.go"},
				"scriptExecution": map[string]any{"runId": "s1", "outerToolUseId": "s1"}},
		}},
		{Role: "tool", Content: []map[string]any{
			{"type": "tool_result", "toolUseId": "n1", "content": "package a"},
			{"type": "tool_result", "toolUseId": "s1", "content": []map[string]any{
				{"type": "image", "source": map[string]any{"type": "base64", "mediaType": "image/png", "data": photo}},
			}},
		}},
	}
	h := newHarness(t, fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Picture script", Cwd: "/repo", Messages: msgs}}})
	h.until("the standalone Script row", func() bool {
		_, ok := h.tt.Find("Script: Read")
		return ok
	})
	if h.hasText("Read 1 file") {
		t.Fatalf("image-only Script was folded into an Activity Summary: %q", h.tt.Texts())
	}
	h.click("Script: Read")
	h.until("the picture from the Script", func() bool {
		_, ok := h.tt.Find("Picture from Script")
		return ok && h.hasText("OUTPUT")
	})
}

func TestActivitySummaryCountsUseSingularForOne(t *testing.T) {
	cases := []struct {
		counts activityCounts
		want   string
	}{
		{activityCounts{edits: 1}, "Edited 1 file"},
		{activityCounts{edits: 2}, "Edited 2 files"},
		{activityCounts{creates: 1}, "Created 1 file"},
		{activityCounts{creates: 2}, "Created 2 files"},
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
	ok := false
	call := func(id, name string) *transcript.ToolCall {
		return &transcript.ToolCall{Use: protocol.ToolUse{ID: id, Name: name}, Result: &protocol.ToolResult{IsError: &ok}}
	}
	sectionCases := []struct {
		calls []*transcript.ToolCall
		want  string
	}{
		{[]*transcript.ToolCall{call("r1", "Read")}, "1 file"},
		{[]*transcript.ToolCall{call("r1", "Read"), call("r2", "Read")}, "2 files"},
		{[]*transcript.ToolCall{call("g1", "Grep")}, "Searched 1 time"},
		{[]*transcript.ToolCall{call("g1", "Grep"), call("g2", "Grep")}, "Searched 2 times"},
		{[]*transcript.ToolCall{call("l1", "droi-workstream__list_agents")}, "Looked up 1 time"},
		{[]*transcript.ToolCall{call("l1", "droi-workstream__list_agents"), call("l2", "droi-workstream___read_task")}, "Looked up 2 times"},
		{[]*transcript.ToolCall{call("l1", "Task")}, "1 call"},
		{[]*transcript.ToolCall{call("e1", "Edit")}, "1 call"},
	}
	for _, c := range sectionCases {
		if got := activitySectionCallsLabel(c.calls); got != c.want {
			t.Errorf("section %d calls: got %q, want %q", len(c.calls), got, c.want)
		}
	}
}

func TestActivityGroupDurationUsesFirstItemTimeNotTurnStart(t *testing.T) {
	v := newViewForRows()
	grep := doneCall("g1", "Grep", map[string]any{"pattern": "x"}, false)
	entry := &transcript.Entry{ID: "a1", CreatedAt: 602000}
	items := []activityItem{{kind: actTool, e: entry, call: grep, startedAt: 600000, endedAt: 602000, key: "a1/0/g1"}}
	g := v.buildActivityGroup("actsum:g1", items, "", 0, 0, activityRunState{})
	if g.startedAt != 600000 {
		t.Fatalf("startedAt = %v, want first item time 600000", g.startedAt)
	}
	if got := activityDurationMs(g); got != 2000 {
		t.Fatalf("duration = %v, want 2000ms (not the turn start)", got)
	}
	if label := activityCompletedLabel(g); !strings.Contains(label, "Took 2s") || strings.Contains(label, "10m") {
		t.Fatalf("completed label = %q", label)
	}
	sameEntry := &activityGroup{startedAt: 600000, endedAt: 600000, thinkingMs: 2000, counts: activityCounts{searches: 1}}
	if got := activityDurationMs(sameEntry); got != 2000 {
		t.Fatalf("single-entry duration with thinkingMs = %v, want 2000ms", got)
	}
}

func TestActivitySummaryMoreButtonUsesSingularForOne(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tool   string
		script string
		header string
		want   string
	}{
		{"files", "Read", "// Read every theme surface\nfor (const f of files) await tools.Read({ file_path: f });", "// Read every theme surface 51 files", "Show the other 1 file"},
		{"items", "Grep", "// Search for colors\nfor (const f of files) await tools.Grep({ pattern: f });", "// Search for colors Searched 51 times", "Show the other 1 item"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msgs := []fakedaemon.Message{
				{Role: "user", Text: "go"},
				{Role: "assistant", Content: []map[string]any{
					{"type": "tool_use", "id": "s1", "name": "Script", "input": map[string]any{"script": tc.script}},
				}},
			}
			for i := range 51 {
				id := fmt.Sprintf("n%d", i)
				input := map[string]any{"file_path": fmt.Sprintf("file%02d.go", i)}
				if tc.tool == "Grep" {
					input = map[string]any{"pattern": fmt.Sprintf("p%d", i)}
				}
				msgs = append(msgs,
					fakedaemon.Message{Role: "assistant", Content: []map[string]any{
						{"type": "tool_use", "id": id, "name": tc.tool, "input": input,
							"scriptExecution": map[string]any{"runId": "s1", "outerToolUseId": "s1"}},
					}},
					fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": id, "content": "ok"}}},
				)
			}
			msgs = append(msgs, fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "s1", "content": []map[string]any{
				{"type": "text", "text": "[Script completed · 51 calls]"},
				{"type": "text", "text": "{\"toolCallId\":\"s1\",\"status\":\"completed\"}"},
			}}}})
			h := newHarness(t, fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Script", Cwd: "/repo", Messages: msgs}}})
			var summary string
			h.until("the summary", func() bool {
				for _, txt := range h.tt.Texts() {
					if strings.HasPrefix(txt, "Read 51 files") || strings.HasPrefix(txt, "Searched 51 times") {
						summary = txt
						return true
					}
				}
				return false
			})
			h.click(summary)
			h.until("the section", func() bool { _, ok := h.tt.Find(tc.header); return ok })
			h.click(tc.header)
			h.until("the singular more button", func() bool { return h.hasText(tc.want) })
		})
	}
}

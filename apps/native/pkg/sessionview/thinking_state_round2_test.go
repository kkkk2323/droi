package sessionview

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

// Every singular and plural count key carries its %d: a label must never
// read "1 tool%!(EXTRA int=1)".
func TestActivityCountLabelsKeepTheirCounts(t *testing.T) {
	stepDone := []struct {
		name string
		step thinkingStep
		want string
	}{
		{"read 1", thinkingStep{kind: stepTool, cat: catRead, counts: activityCounts{reads: 1}}, "Read 1 file"},
		{"read 2", thinkingStep{kind: stepTool, cat: catRead, counts: activityCounts{reads: 2}}, "Read 2 files"},
		{"search 1", thinkingStep{kind: stepTool, cat: catSearch, counts: activityCounts{searches: 1}}, "Searched 1 time"},
		{"search 2", thinkingStep{kind: stepTool, cat: catSearch, counts: activityCounts{searches: 2}}, "Searched 2 times"},
		{"edit 1", thinkingStep{kind: stepTool, cat: catEdit, counts: activityCounts{edits: 1}}, "Edited 1 file"},
		{"edit 2", thinkingStep{kind: stepTool, cat: catEdit, counts: activityCounts{edits: 2}}, "Edited 2 files"},
		{"create 1", thinkingStep{kind: stepTool, cat: catCreate, counts: activityCounts{creates: 1}}, "Created 1 file"},
		{"create 2", thinkingStep{kind: stepTool, cat: catCreate, counts: activityCounts{creates: 2}}, "Created 2 files"},
		{"command 1", thinkingStep{kind: stepTool, cat: catCommand, counts: activityCounts{commands: 1}}, "Ran 1 command"},
		{"command 2", thinkingStep{kind: stepTool, cat: catCommand, counts: activityCounts{commands: 2}}, "Ran 2 commands"},
		{"lookup 1", thinkingStep{kind: stepTool, cat: catLookup, counts: activityCounts{lookups: 1}}, "Looked up 1 time"},
		{"lookup 2", thinkingStep{kind: stepTool, cat: catLookup, counts: activityCounts{lookups: 2}}, "Looked up 2 times"},
		{"other 1", thinkingStep{kind: stepTool, cat: catOther, counts: activityCounts{other: 1}}, "Ran 1 tool"},
		{"other 2", thinkingStep{kind: stepTool, cat: catOther, counts: activityCounts{other: 2}}, "Ran 2 tools"},
	}
	for _, c := range stepDone {
		got := activityStepDoneLabel(&c.step)
		if got != c.want || strings.Contains(got, "%!") {
			t.Errorf("%s = %q, want %q", c.name, got, c.want)
		}
	}

	phrases := []struct {
		name string
		c    activityCounts
		want string
	}{
		{"edited 1", activityCounts{edits: 1}, "Edited 1 file"},
		{"edited 2", activityCounts{edits: 2}, "Edited 2 files"},
		{"created file 1", activityCounts{creates: 1}, "Created 1 file"},
		{"created file 2", activityCounts{creates: 2}, "Created 2 files"},
		{"updated task 1", activityCounts{updatedTasks: 1}, "Updated 1 task"},
		{"updated task 2", activityCounts{updatedTasks: 2}, "Updated 2 tasks"},
		{"created task 1", activityCounts{createdTasks: 1}, "Created 1 task"},
		{"created task 2", activityCounts{createdTasks: 2}, "Created 2 tasks"},
		{"deleted task 1", activityCounts{deletedTasks: 1}, "Deleted 1 task"},
		{"deleted task 2", activityCounts{deletedTasks: 2}, "Deleted 2 tasks"},
		{"messaged 1", activityCounts{messagedAgents: 1}, "Messaged 1 agent"},
		{"messaged 2", activityCounts{messagedAgents: 2}, "Messaged 2 agents"},
		{"spawned 1", activityCounts{spawnedAgents: 1}, "Spawned 1 agent"},
		{"spawned 2", activityCounts{spawnedAgents: 2}, "Spawned 2 agents"},
		{"wrote 1", activityCounts{wroteSharedFiles: 1}, "Wrote 1 shared file"},
		{"wrote 2", activityCounts{wroteSharedFiles: 2}, "Wrote 2 shared files"},
		{"report 1", activityCounts{reports: 1}, "Sent 1 report"},
		{"report 2", activityCounts{reports: 2}, "Sent 2 reports"},
		{"command 1", activityCounts{commands: 1}, "Ran 1 command"},
		{"command 2", activityCounts{commands: 2}, "Ran 2 commands"},
		{"read 1", activityCounts{reads: 1}, "Read 1 file"},
		{"read 2", activityCounts{reads: 2}, "Read 2 files"},
		{"search 1", activityCounts{searches: 1}, "Searched 1 time"},
		{"search 2", activityCounts{searches: 2}, "Searched 2 times"},
		{"lookup 1", activityCounts{lookups: 1}, "Looked up 1 time"},
		{"lookup 2", activityCounts{lookups: 2}, "Looked up 2 times"},
		{"other 1", activityCounts{other: 1}, "Ran 1 tool"},
		{"other 2", activityCounts{other: 2}, "Ran 2 tools"},
	}
	for _, c := range phrases {
		got := activityPhrases(&activityGroup{counts: c.c})
		if len(got) != 1 || got[0] != c.want || strings.Contains(got[0], "%!") {
			t.Errorf("%s = %q, want [%q]", c.name, got, c.want)
		}
	}

	failed := []struct {
		items int
		want  string
	}{
		{1, "Failed to run 1 tool"},
		{2, "Failed to run 2 tools"},
	}
	for _, c := range failed {
		items := make([]activityItem, c.items)
		got := activityStepFailedLabel(&thinkingStep{kind: stepTool, items: items})
		if got != c.want || strings.Contains(got, "%!") {
			t.Errorf("failed %d items = %q, want %q", c.items, got, c.want)
		}
	}

	for n, want := range map[int]string{1: "1 image", 2: "2 images"} {
		arts := make([]thinkingArtifact, n)
		for i := range arts {
			arts[i] = thinkingArtifact{source: "Read"}
		}
		got := activityCompletedLabel(&activityGroup{artifacts: arts})
		if !strings.Contains(got, want) || strings.Contains(got, "%!") {
			t.Errorf("%d images label = %q, want %q", n, got, want)
		}
	}
}

// The turn's key is anchored on its first entry, so streaming a text block
// ahead of the first tool call does not change the key or lose a manual
// collapse.
func TestActivityTurnKeyIsStableWhenFirstItemChanges(t *testing.T) {
	u := &transcript.Entry{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go", CreatedAt: 1000}}}
	read := doneCall("r1", "Read", map[string]any{"file_path": "a.go"}, false)
	read.StartedAt, read.EndedAt = 2000, 2100
	stage1 := []*transcript.Entry{u, {ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{
		{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{read}, CreatedAt: 2000},
	}}}
	stage2 := []*transcript.Entry{u, {ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{
		{Kind: transcript.Text, ID: "a1:0", Text: "Looking now.", CreatedAt: 2000},
		{Kind: transcript.Tools, ID: "a1:1", Calls: []*transcript.ToolCall{read}, CreatedAt: 2000},
	}}}
	v := newViewForRows()
	rows1 := v.cachedRows(stage1, "", true)
	g1 := activitySummaryRows(rows1)
	if len(g1) != 1 {
		t.Fatalf("stage 1 groups = %d", len(g1))
	}
	v.thinkingOpen = map[string]*ui.Signal[bool]{g1[0].key: ui.NewSignal(false)}
	v.thinkingUser = map[string]int8{g1[0].key: -1}
	rows2 := v.cachedRows(stage2, "a1", true)
	g2 := activitySummaryRows(rows2)
	if len(g2) != 1 {
		t.Fatalf("stage 2 groups = %d", len(g2))
	}
	if g1[0].key != g2[0].key {
		t.Fatalf("the turn key drifted across streaming: %q -> %q", g1[0].key, g2[0].key)
	}
	v.syncThinkingOpen()
	if sig := v.thinkingOpen[g2[0].key]; sig == nil || sig.Peek() {
		t.Fatalf("the manual collapse was lost across streaming: %+v", v.thinkingOpen)
	}
}

func thinkingNotifyMessage(t *testing.T, h *harness, msg map[string]any) {
	t.Helper()
	id := h.v.ID()
	var parent string
	h.ctl.Store().Session(id).ReadMessages(func(ms []protocol.FactoryDroidMessage) {
		if n := len(ms); n > 0 {
			parent = ms[n-1].ID
		}
	})
	msg["parentId"] = parent
	msg["createdAt"] = 1
	msg["updatedAt"] = 1
	msg["visibility"] = "both"
	if err := h.d.Notify(id, map[string]any{"type": "create_message", "message": msg}); err != nil {
		t.Fatal(err)
	}
}

func thinkingNotifyToolResult(t *testing.T, h *harness, callID, content string, isError bool) {
	t.Helper()
	block := map[string]any{"type": "tool_result", "toolUseId": callID, "content": content}
	if isError {
		block["isError"] = true
	}
	thinkingNotifyMessage(t, h, map[string]any{
		"id": "res-" + callID, "role": "tool", "content": []any{block},
	})
}

func thinkingNotifyText(t *testing.T, h *harness, id, text string) {
	t.Helper()
	thinkingNotifyMessage(t, h, map[string]any{
		"id": id, "role": "assistant", "content": []any{map[string]any{"type": "text", "text": text}},
	})
}

// A step that fails while the turn runs opens itself, for a tool, a Script
// and a WaitForScript alike.
func TestThinkingStateUIRunningStepOpensWhenItFails(t *testing.T) {
	cases := []struct {
		name   string
		tool   string
		input  map[string]any
		output string
	}{
		{"tool", "Execute", map[string]any{"command": "go test ./..."}, "boom-output"},
		{"script", transcript.ScriptTool, map[string]any{"script": "// boom\nthrow new Error('x')"}, "boom-script-output"},
		{"wait", transcript.WaitForScriptTool, map[string]any{"runId": "run-1"}, "boom-wait-output"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			msgs := []fakedaemon.Message{
				{Role: "user", Text: "Run it"},
				{Role: "assistant", Content: []map[string]any{thinkingToolUse("c1", c.tool, c.input)}},
			}
			h := newHarness(t, thinkingScenario(msgs...))
			h.markWorking(protocol.DroidWorkingStateExecutingTool)
			h.until("the running timeline", func() bool { return h.hasText("Steps") })
			if h.hasText(c.output) {
				t.Fatalf("the failure output showed while running: %q", h.tt.Texts())
			}
			thinkingNotifyToolResult(t, h, "c1", c.output, true)
			h.until("the failed step auto-opened", func() bool { return h.hasText(c.output) })
		})
	}
}

// A user who closed a failed step keeps it closed through later updates.
func TestThinkingStateUIStepManualCloseSurvivesUpdate(t *testing.T) {
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "Run it"},
		{Role: "assistant", Content: []map[string]any{thinkingToolUse("c1", "Execute", map[string]any{"command": "go test ./..."})}},
	}
	h := newHarness(t, thinkingScenario(msgs...))
	h.markWorking(protocol.DroidWorkingStateExecutingTool)
	h.until("the running timeline", func() bool { return h.hasText("Steps") })
	thinkingNotifyToolResult(t, h, "c1", "boom-output", true)
	h.until("the failed step auto-opened", func() bool { return h.hasText("boom-output") })
	h.click("Failed to run Execute")
	h.until("the manual collapse", func() bool { return !h.hasText("boom-output") })
	thinkingNotifyText(t, h, "later", "Still here.")
	h.until("the later text", func() bool { return h.hasText("Still here.") })
	if h.hasText("boom-output") {
		t.Fatalf("the later update reopened the step: %q", h.tt.Texts())
	}
}

// A user-only notice merged into an assistant entry (a model change or a
// compaction record, here 21 days later) is not the turn's reply: the real
// reply stays outside the process and the duration stays the turn's own.
func TestActivityNoticeBlocksStayOutOfTheTurn(t *testing.T) {
	base := 1_700_000_000_000.0
	day := 24 * 3600 * 1000.0
	read := doneCall("r1", "Read", map[string]any{"file_path": "a.go"}, false)
	read.StartedAt, read.EndedAt = base+1000, base+3000
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: base, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "Do it", CreatedAt: base}}},
		{ID: "a1", CreatedAt: base + 21*day, Blocks: []transcript.Block{
			{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{read}, CreatedAt: base + 1000},
			{Kind: transcript.Text, ID: "a1:1", Text: "The real final answer.", CreatedAt: base + 3000},
			{Kind: transcript.Text, ID: "a1:2", Text: "Model changed to X", Notice: true, CreatedAt: base + 21*day},
			{Kind: transcript.Text, ID: "a1:3", Text: "Conversation history has been compacted", Notice: true, CreatedAt: base + 21*day},
		}},
	}
	rows := newViewForRows().cachedRows(entries, "", false)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 {
		t.Fatalf("groups = %d, want 1", len(groups))
	}
	g := groups[0]
	label := activityCompletedLabel(g)
	if strings.Contains(label, "503h") || strings.Contains(label, "21d") || strings.Contains(label, "h 22m") {
		t.Fatalf("a notice stretched the turn: %q", label)
	}
	if !strings.Contains(label, "Took 2s") {
		t.Fatalf("summary = %q, want Took 2s", label)
	}
	for i := range g.steps {
		step := &g.steps[i]
		if step.kind == stepCommentary {
			t.Fatalf("a notice became commentary: %q", activityStepLabel(step))
		}
	}
	var blocks []string
	seenSummary := false
	for _, r := range rows {
		if r.kind == rowActivitySummary {
			seenSummary = true
			continue
		}
		if seenSummary && r.kind == rowBlock && r.e != nil && r.block >= 0 && r.block < len(r.e.Blocks) {
			blocks = append(blocks, r.e.Blocks[r.block].Text)
		}
	}
	want := []string{"The real final answer.", "Model changed to X", "Conversation history has been compacted"}
	if strings.Join(blocks, "|") != strings.Join(want, "|") {
		t.Fatalf("outside blocks = %q, want %q", blocks, want)
	}
}

// A queued AskUser returns at once: the turn keeps running and never claims
// the agent waits on the user.
func TestQueuedAskDoesNotMarkTheTurnWaiting(t *testing.T) {
	ask := &transcript.ToolCall{
		Use:    protocol.ToolUse{ID: "q1", Name: transcript.AskUserTool},
		Input:  map[string]any{"question": "Which region?"},
		Result: &protocol.ToolResult{},
		Queued: transcript.QueuedWaiting,
	}
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go", CreatedAt: 1000}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{ask}, CreatedAt: 2000}}},
		{ID: "a2", CreatedAt: 3000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "a2:0", Text: "Building meanwhile.", CreatedAt: 3000}}},
	}
	rows := newViewForRows().cachedRows(entries, "", true)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 {
		t.Fatalf("groups = %d, want 1", len(groups))
	}
	g := groups[0]
	if g.waiting {
		t.Fatalf("a queued AskUser marked the turn waiting: %+v", g)
	}
	if len(g.steps) != 1 {
		t.Fatalf("steps = %d, want 1", len(g.steps))
	}
	if st := g.steps[0]; st.status == stepRunningStatus || st.status == stepWaitingStatus {
		t.Fatalf("a queued AskUser step is %v", st.status)
	}
	if got := activityStepLabel(&g.steps[0]); got != "Asked you a question" {
		t.Fatalf("queued AskUser label = %q", got)
	}
}

// stepsScenario builds a failed turn with n alternating Execute and Read
// steps, where the Execute step at failedAt fails.
func stepsScenario(t *testing.T, n, failedAt int) []fakedaemon.Message {
	t.Helper()
	var uses, results []map[string]any
	for i := range n {
		if i%2 == 0 {
			id := fmt.Sprintf("x%d", i)
			uses = append(uses, thinkingToolUse(id, "Execute", map[string]any{"command": fmt.Sprintf("echo %d", i)}))
			r := map[string]any{"type": "tool_result", "toolUseId": id, "content": fmt.Sprintf("out %d", i)}
			if i == failedAt {
				r["isError"] = true
				r["content"] = "boom-output"
			}
			results = append(results, r)
		} else {
			id := fmt.Sprintf("r%d", i)
			uses = append(uses, thinkingToolUse(id, "Read", map[string]any{"file_path": fmt.Sprintf("pkg/file%03d.go", i)}))
			results = append(results, map[string]any{"type": "tool_result", "toolUseId": id, "content": "package pkg"})
		}
	}
	return []fakedaemon.Message{
		{Role: "user", Text: "Run everything"},
		{Role: "assistant", Content: uses},
		{Role: "tool", Content: results},
		{Role: "assistant", Text: "Done."},
	}
}

// A long failed turn mounts its first page plus the failed step, and each
// "Show more" reveals the next page until every step shows.
func TestThinkingStateUILongTurnPagesSteps(t *testing.T) {
	h := newHarness(t, thinkingScenario(stepsScenario(t, 120, 100)...))
	h.until("the failed turn", func() bool {
		return h.hasText("1 failed") && h.hasText("Failed to run Execute") && h.hasText("boom-output")
	})
	if !h.hasText("file001.go") {
		t.Fatalf("the first page is missing: %q", h.tt.Texts())
	}
	if h.hasText("file081.go") || h.hasText("file111.go") {
		t.Fatalf("a step beyond the first page mounted: %q", h.tt.Texts())
	}
	h.tt.Scroll(ui.Point{X: 450, Y: 320}, 0, 2000)
	h.frame()
	h.click("Show 69 more steps")
	h.until("the second page", func() bool { return h.hasText("file081.go") && h.hasText("Show 19 more steps") })
	if h.hasText("file111.go") {
		t.Fatalf("the second page mounted too much: %q", h.tt.Texts())
	}
	h.tt.Scroll(ui.Point{X: 450, Y: 320}, 0, 4000)
	h.frame()
	h.click("Show 19 more steps")
	h.until("every step", func() bool { return h.hasText("file111.go") && !h.hasText("Show 19 more steps") })
}

// A 954-step failed turn mounts one page at first: the frame and scroll stay
// cheap, and the failed step deep in the turn is still on screen.
func TestThinkingStateUILongTurnStaysCheap(t *testing.T) {
	theme.RegisterFonts()
	const sessionID = "sess-long-turn"
	const steps = 954
	start := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	ts := float64(start.UnixMilli())
	block := func(m map[string]any) protocol.ContentBlock {
		b, err := protocol.NewContentBlock(m)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	var uses, results []protocol.ContentBlock
	for i := range steps {
		if i%2 == 0 {
			id := fmt.Sprintf("x%d", i)
			uses = append(uses, block(map[string]any{"type": "tool_use", "id": id, "name": "Execute", "input": map[string]any{"command": fmt.Sprintf("echo %d", i)}}))
			r := map[string]any{"type": "tool_result", "toolUseId": id, "content": fmt.Sprintf("out %d", i)}
			if i == 900 {
				r["isError"] = true
				r["content"] = "boom-output"
			}
			results = append(results, block(r))
		} else {
			id := fmt.Sprintf("r%d", i)
			uses = append(uses, block(map[string]any{"type": "tool_use", "id": id, "name": "Read", "input": map[string]any{"file_path": fmt.Sprintf("pkg/file%03d.go", i)}}))
			results = append(results, block(map[string]any{"type": "tool_result", "toolUseId": id, "content": "package pkg"}))
		}
	}
	msgs := []protocol.FactoryDroidMessage{
		{ID: "u1", Role: protocol.MessageRoleUser, Visibility: protocol.MessageVisibilityBoth, Content: []protocol.ContentBlock{block(map[string]any{"type": "text", "text": "Run everything"})}, CreatedAt: ts, UpdatedAt: ts},
		{ID: "a1", ParentID: "u1", Role: protocol.MessageRoleAssistant, Visibility: protocol.MessageVisibilityBoth, Content: uses, CreatedAt: ts + 1, UpdatedAt: ts + 1},
		{ID: "t1", ParentID: "a1", Role: protocol.MessageRoleTool, Visibility: protocol.MessageVisibilityBoth, Content: results, CreatedAt: ts + 2, UpdatedAt: ts + 2},
		{ID: "a2", ParentID: "t1", Role: protocol.MessageRoleAssistant, Visibility: protocol.MessageVisibilityBoth, Content: []protocol.ContentBlock{block(map[string]any{"type": "text", "text": "Done."})}, CreatedAt: ts + 3, UpdatedAt: ts + 3},
	}
	ctl := controller.New(controller.Config{})
	defer ctl.Close()
	store := ctl.Store()
	store.LoadSession(sessionID, msgs, session.LoadOptions{})
	k := kit.New(theme.Parse("light"), theme.FontChoice(""), theme.TextSize(""), 1)
	v := New(sessionID, Env{Controller: ctl, Ctx: context.Background(), Kit: func() *kit.Kit { return k }})
	v.disableAutoTrim = true
	tt := ui.NewTesterWith(func() {
		k.BindTheme()
		v.Build(nil)
	}, 900, 640, ui.TesterOptions{Now: start})
	defer assertCleanReactive(t, tt)

	t0 := time.Now()
	tt.Frame()
	first := time.Since(t0)
	stats := tt.Stats()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "Failed to run Execute") || !strings.Contains(texts, "boom-output") {
		t.Fatalf("the failed step is missing: %q", texts)
	}
	if !strings.Contains(texts, "Show 903 more steps") {
		t.Fatalf("the pager is missing: %q", texts)
	}
	if strings.Contains(texts, "file701.go") {
		t.Fatalf("a hidden step mounted: %q", texts)
	}
	t1 := time.Now()
	tt.Scroll(ui.Point{X: 450, Y: 320}, 0, 600)
	tt.Frame()
	scroll := time.Since(t1)
	t.Logf("954 steps: first frame %v, scroll frame %v, made=%d measured=%d arranged=%d painted=%d texts=%d",
		first, scroll, stats.Made, stats.Measured, stats.Arranged, stats.Painted, len(tt.Texts()))
	if first > 150*time.Millisecond {
		t.Errorf("first frame took %v, want under 150ms", first)
	}
	if scroll > 150*time.Millisecond {
		t.Errorf("scroll frame took %v, want under 150ms", scroll)
	}
	if stats.Made > 8000 {
		t.Errorf("first frame made %d widgets, want under 8000", stats.Made)
	}
}

// Chips dedupe by kind and label, so "+N more" counts what expanding reveals;
// read-only Workstream queries read as "# TASK-37" and "Tasks".
func TestStepChipsDeduplicateAndCleanReadOnlyQueries(t *testing.T) {
	calls := []*transcript.ToolCall{
		doneCall("r1", "Read", map[string]any{"file_path": "/repo/a.go"}, false),
		doneCall("r2", "Read", map[string]any{"file_path": "/repo/a.go"}, false),
		doneCall("r3", "Read", map[string]any{"file_path": "/repo/b.go"}, false),
		doneCall("r4", "Read", map[string]any{"file_path": "/repo/c.go"}, false),
		doneCall("r5", "Read", map[string]any{"file_path": "/repo/d.go"}, false),
	}
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: calls}}},
	}
	v := newViewForRows()
	groups := activitySummaryRows(v.cachedRows(entries, "", false))
	if len(groups) != 1 || len(groups[0].steps) != 1 {
		t.Fatalf("groups = %+v", groups)
	}
	g := groups[0]
	chips, total := v.stepChips(g, &g.steps[0], 3)
	if len(chips) != 3 || total != 4 {
		t.Fatalf("default chips = %d of %d, want 3 of 4: %+v", len(chips), total, chips)
	}
	chips, total = v.stepChips(g, &g.steps[0], thinkingChipsDefault+thinkingChipsPage)
	if len(chips) != 4 || total != 4 {
		t.Fatalf("paged chips = %d of %d, want 4 of 4: %+v", len(chips), total, chips)
	}

	queries := []*transcript.ToolCall{
		doneCall("q1", "droi-workstream___read_task", map[string]any{"task_id": "TASK-37"}, false),
		doneCall("q2", "droi-workstream___list_tasks", map[string]any{}, false),
	}
	entries[1].Blocks = []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: queries}}
	groups = activitySummaryRows(newViewForRows().cachedRows(entries, "", false))
	if len(groups) != 1 {
		t.Fatalf("query groups = %d", len(groups))
	}
	seenTask, seenTasks := false, false
	for i := range groups[0].steps {
		got, _ := newViewForRows().stepChips(groups[0], &groups[0].steps[i], 10)
		for _, chip := range got {
			if strings.Contains(chip.label, "task_id:") || strings.Contains(chip.label, "TASK-37:") {
				t.Fatalf("an uncleaned query chip: %+v", chip)
			}
			if chip.kind == chipTask && chip.label == "TASK-37" && chip.badge == "#" {
				seenTask = true
			}
			if chip.kind == chipQuery && chip.label == "Tasks" && chip.icon == "search" {
				seenTasks = true
			}
		}
	}
	if !seenTask || !seenTasks {
		t.Fatalf("read-only query chips = task %v tasks %v", seenTask, seenTasks)
	}
}

// A Workstream step still running says what it is doing, even when its call
// already carries a result.
func TestWorkstreamStepsUsePresentTenseWhileRunning(t *testing.T) {
	ok := false
	cases := []struct {
		name  string
		tool  string
		input map[string]any
		want  string
	}{
		{"update", "droi-workstream___update_task", map[string]any{"task_id": "TASK-7"}, "Updating task"},
		{"create", "droi-workstream___create_task", map[string]any{"title": "x"}, "Creating task"},
		{"delete", "droi-workstream___delete_task", map[string]any{"task_id": "TASK-7"}, "Deleting task"},
		{"message", "droi-workstream___send_message", map[string]any{"agent_id": "agent-1"}, "Messaging agent"},
		{"spawn", "droi-workstream___spawn_agent", map[string]any{"title": "Alpha"}, "Spawning Alpha"},
		{"write", "droi-workstream___write_shared_file", map[string]any{"path": "plan.md"}, "Writing shared file"},
		{"report", "droi-workstream___report", map[string]any{"kind": "progress"}, "Sending report"},
	}
	for _, c := range cases {
		call := &transcript.ToolCall{
			Use:    protocol.ToolUse{ID: "c1", Name: c.tool},
			Input:  c.input,
			Result: &protocol.ToolResult{IsError: &ok},
		}
		running := thinkingStep{kind: stepWorkstream, status: stepRunningStatus, call: call}
		if got := activityStepLabel(&running); got != c.want {
			t.Errorf("%s running = %q, want %q", c.name, got, c.want)
		}
		done := thinkingStep{kind: stepWorkstream, status: stepDoneStatus, call: call}
		if got := activityStepLabel(&done); got == c.want {
			t.Errorf("%s done still says %q", c.name, got)
		}
	}
}

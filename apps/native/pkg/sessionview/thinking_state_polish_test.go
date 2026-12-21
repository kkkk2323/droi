package sessionview

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

// triggerRect finds the Thinking State header trigger's box for the last
// summary row, from its accessible label.
func triggerRect(t *testing.T, h *harness) image.Rectangle {
	t.Helper()
	var g *activityGroup
	for i := range h.v.rowCache.rows {
		r := &h.v.rowCache.rows[i]
		if r.kind == rowActivitySummary && r.activity != nil {
			g = r.activity
		}
	}
	if g == nil {
		t.Fatal("no Thinking State")
	}
	label := h.v.activityAccessibleLabel(g, h.clock)
	rect, ok := h.tt.Find(label)
	if !ok {
		t.Fatalf("no header trigger %q in %q", label, h.tt.Texts())
	}
	img := h.tt.Image()
	// The 3×3 mark sits in the trigger's left padding + 16px, away from the
	// text that starts after the 10px gap.
	r := image.Rect(int(rect.X)+4, int(rect.Y), int(rect.X)+28, int(rect.Y+rect.H))
	return r.Intersect(img.Bounds())
}

func pixelDiff(a, b *image.RGBA, r image.Rectangle) int {
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				n++
			}
		}
	}
	return n
}

// The 3×3 mark ripples while the turn runs, rests under Reduce Motion and
// when completed, and starts moving when the turn flips to running.
func TestThinkingMarkAnimatesWhileRunning(t *testing.T) {
	running := []fakedaemon.Message{
		{Role: "user", Text: "Run the tests"},
		{Role: "assistant", Content: []map[string]any{thinkingToolUse("x1", "Execute", map[string]any{"command": "go test ./..."})}},
	}
	h := newHarness(t, thinkingScenario(running...))
	h.markWorking(protocol.DroidWorkingStateExecutingTool)
	h.until("the running timeline", func() bool { return h.hasText("Steps") })
	r := triggerRect(t, h)
	if r.Empty() {
		t.Fatal("empty mark rect")
	}
	a := h.tt.Image()
	h.tt.Advance(300 * time.Millisecond)
	b := h.tt.Image()
	if pixelDiff(a, b, r) == 0 {
		t.Fatalf("the running 3×3 mark did not change between frames")
	}
	h.tt.SetReduceMotion(true)
	h.frame()
	r = triggerRect(t, h)
	c := h.tt.Image()
	h.tt.Advance(300 * time.Millisecond)
	d := h.tt.Image()
	if pixelDiff(c, d, r) != 0 {
		t.Fatalf("Reduce Motion still animated the mark (%d pixels)", pixelDiff(c, d, r))
	}

	done := []fakedaemon.Message{
		{Role: "user", Text: "Read it"},
		{Role: "assistant", Content: []map[string]any{thinkingToolUse("r1", "Read", map[string]any{"file_path": "apps/a.go"})}},
		thinkingToolResult("r1", "package a"),
		{Role: "assistant", Text: "Done."},
	}
	h2 := newHarness(t, thinkingScenario(done...))
	h2.until("the completed summary", func() bool { return h2.hasText("Read 1 file") })
	r2 := triggerRect(t, h2)
	e := h2.tt.Image()
	h2.tt.Advance(300 * time.Millisecond)
	f := h2.tt.Image()
	if pixelDiff(e, f, r2) != 0 {
		t.Fatalf("a completed mark animated (%d pixels)", pixelDiff(e, f, r2))
	}

	// Flipping the same mounted turn from completed to running repaints the
	// mark and starts its animation.
	h3 := newHarness(t, thinkingScenario(running...))
	h3.until("the summary before running", func() bool {
		for i := range h3.v.rowCache.rows {
			r := &h3.v.rowCache.rows[i]
			if r.kind == rowActivitySummary && r.activity != nil && !r.activity.running {
				return true
			}
		}
		return false
	})
	r3 := triggerRect(t, h3)
	before := h3.tt.Image()
	h3.markWorking(protocol.DroidWorkingStateExecutingTool)
	h3.until("the running state", func() bool {
		for i := range h3.v.rowCache.rows {
			r := &h3.v.rowCache.rows[i]
			if r.kind == rowActivitySummary && r.activity != nil && r.activity.running {
				return true
			}
		}
		return false
	})
	r3 = triggerRect(t, h3)
	after := h3.tt.Image()
	if pixelDiff(before, after, r3) == 0 {
		t.Fatalf("false→true did not repaint the mark")
	}
	h3.tt.Advance(300 * time.Millisecond)
	later := h3.tt.Image()
	if pixelDiff(after, later, r3) == 0 {
		t.Fatalf("false→true did not start the mark animation")
	}
}

// A live turn stays running between steps, while the model thinks after a
// tool result, and stops running once its reply streams outside.
func TestActivityRunningStaysTrueBetweenSteps(t *testing.T) {
	read := doneCall("r1", "Read", map[string]any{"file_path": "a.go"}, false)
	read.StartedAt, read.EndedAt = 2000, 3000
	u := &transcript.Entry{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go", CreatedAt: 1000}}}
	gap := []*transcript.Entry{u, {ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{
		{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{read}, CreatedAt: 2000},
	}}}
	groups := activitySummaryRows(newViewForRows().cachedRows(gap, "", true))
	if len(groups) != 1 || !groups[0].running || groups[0].current.kind != curNone {
		t.Fatalf("live gap group = %+v", groups)
	}
	if got := newViewForRows().activityAccessibleLabel(groups[0], time.UnixMilli(4000)); !strings.HasPrefix(got, "Thinking") {
		t.Fatalf("live gap label = %q, want Thinking", got)
	}
	withReply := []*transcript.Entry{u, {ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{
		{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{read}, CreatedAt: 2000},
		{Kind: transcript.Text, ID: "a1:1", Text: "Streaming reply.", CreatedAt: 3500},
	}}}
	groups = activitySummaryRows(newViewForRows().cachedRows(withReply, "a1", true))
	if len(groups) != 1 || groups[0].running {
		t.Fatalf("reply streaming group = %+v, want finished while the reply streams", groups)
	}
}

// Earlier process segments finish and collapse while the last, running one
// opens itself; a user's choice for any segment still wins.
func TestActivitySegmentsCollapseEarlierAndOpenTheRunningTail(t *testing.T) {
	read := doneCall("r1", "Read", map[string]any{"file_path": "a.go"}, false)
	read.StartedAt, read.EndedAt = 2000, 3000
	run := &transcript.ToolCall{Use: protocol.ToolUse{ID: "x1", Name: "Execute"}, Input: map[string]any{"command": "go test ./..."}, StartedAt: 4000}
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go", CreatedAt: 1000}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{
			{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{read}, CreatedAt: 2000},
			{Kind: transcript.Text, ID: "a1:1", Text: "First part done.", CreatedAt: 3500},
			{Kind: transcript.Tools, ID: "a1:2", Calls: []*transcript.ToolCall{run}, CreatedAt: 4000},
		}},
	}
	v := newViewForRows()
	rows := v.cachedRows(entries, "", true)
	groups := activitySummaryRows(rows)
	if len(groups) != 2 {
		t.Fatalf("segments = %d, want 2: %+v", len(groups), rows)
	}
	if groups[0].running || groups[0].atTail || !groups[1].running || !groups[1].atTail {
		t.Fatalf("segment states = %+v / %+v", groups[0], groups[1])
	}
	if groups[0].key == groups[1].key || !strings.HasPrefix(groups[0].key, "think:a1/0/r1") || !strings.HasPrefix(groups[1].key, "think:a1/2/x1") {
		t.Fatalf("segment keys = %q, %q", groups[0].key, groups[1].key)
	}
	v.syncThinkingOpen()
	if v.thinkingOpen[groups[0].key].Peek() {
		t.Fatal("the earlier finished segment opened by itself")
	}
	if !v.thinkingOpen[groups[1].key].Peek() {
		t.Fatal("the running tail segment did not open by itself")
	}
	v.thinkingUser[groups[0].key] = 1
	v.thinkingOpen[groups[0].key].Set(true)
	v.syncThinkingOpen()
	if !v.thinkingOpen[groups[0].key].Peek() {
		t.Fatal("the user's open choice for an earlier segment was lost")
	}
}

// Spacing around Thinking States is tight: cards and wake lines 4px, user
// bubbles 8px, bodies 6px under a summary and 8px elsewhere, turn end 4px.
func TestActivitySummarySpacingIsTight(t *testing.T) {
	read := doneCall("r1", "Read", map[string]any{"file_path": "a.go"}, false)
	read.StartedAt, read.EndedAt = 2000, 3000
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "[From agent \"Docs\" (a1b2)] done\nMoved it."}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{
			{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{read}},
			{Kind: transcript.Text, ID: "a1:1", Text: "Final reply."},
		}},
	}
	rows := newViewForRows().cachedRows(entries, "", false)
	if len(rows) != 4 || rows[1].kind != rowActivitySummary || rows[2].kind != rowBlock || rows[3].kind != rowTurnEnd {
		t.Fatalf("rows = %+v, want user + summary + body + turnEnd", rows)
	}
	if rows[1].top != 4 || rows[1].bottom != 0 {
		t.Fatalf("summary after card = top %v bottom %v, want 4/0", rows[1].top, rows[1].bottom)
	}
	if rows[2].top != 6 || rows[2].bottom != 8 {
		t.Fatalf("body after summary = top %v bottom %v, want 6/8", rows[2].top, rows[2].bottom)
	}
	if rows[3].top != 4 || rows[3].reply != "Final reply." {
		t.Fatalf("turn end = top %v reply %q, want 4 / Final reply.", rows[3].top, rows[3].reply)
	}
	entries[0].Blocks[0].Text = "Plain message"
	rows = newViewForRows().cachedRows(entries, "", false)
	if rows[1].top != 8 {
		t.Fatalf("summary after bubble top = %v, want 8", rows[1].top)
	}
	entries[0].Blocks[0].Text = "[From orchestrator]\nDo it."
	rows = newViewForRows().cachedRows(entries, "", false)
	if rows[1].top != 4 {
		t.Fatalf("summary after orchestrator card top = %v, want 4", rows[1].top)
	}
	entries[1].Blocks = entries[1].Blocks[:1]
	rows = newViewForRows().cachedRows(entries, "", false)
	if len(rows) != 2 || rows[1].bottom != 8 {
		t.Fatalf("summary without body = %+v, want bottom 8", rows)
	}
}

// A folded turn without a visible reply has no turn end row and no ghost
// copy button; blank text blocks are skipped; the footer copies only the
// visible bodies.
func TestFoldedTurnWithoutVisibleReplyHasNoFooter(t *testing.T) {
	update := doneCall("w1", "droi-workstream___update_task", map[string]any{"task_id": "TASK-7"}, false)
	send := doneCall("w2", "droi-workstream___send_message", map[string]any{"agent_id": "agent-1"}, false)
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{
			{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{update, send}},
			{Kind: transcript.Text, ID: "a1:1", Text: "  \n\t"},
		}},
	}
	rows := newViewForRows().cachedRows(entries, "", false)
	if len(rows) != 2 || rows[1].kind != rowActivitySummary {
		t.Fatalf("rows = %+v, want user + summary and no footer", rows)
	}
	for _, r := range rows {
		if r.kind == rowTurnEnd {
			t.Fatalf("a folded turn without a body rendered a footer: %+v", rows)
		}
	}
	// A commentary body before a blank final block stays visible, and the
	// footer copies only it.
	entries[1].Blocks = []transcript.Block{
		{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{update, send}},
		{Kind: transcript.Text, ID: "a1:1", Text: "Working on it."},
		{Kind: transcript.Text, ID: "a1:2", Text: "   "},
	}
	rows = newViewForRows().cachedRows(entries, "", false)
	if len(rows) != 4 || rows[2].kind != rowBlock || rows[3].kind != rowTurnEnd || rows[3].reply != "Working on it." {
		t.Fatalf("rows = %+v, want summary + Working on it. + turnEnd", rows)
	}
}

func TestThinkingStateUINoGhostCopyReplyWithoutFinalText(t *testing.T) {
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "Update the task and ping the agent"},
		{Role: "assistant", Content: []map[string]any{
			thinkingToolUse("w1", "droi-workstream___update_task", map[string]any{"task_id": "TASK-7"}),
			thinkingToolUse("w2", "droi-workstream___send_message", map[string]any{"agent_id": "agent-1", "message": "hi"}),
		}},
		{Role: "tool", Content: []map[string]any{
			{"type": "tool_result", "toolUseId": "w1", "content": "Updated task TASK-7"},
			{"type": "tool_result", "toolUseId": "w2", "content": `Sent to agent "gRPC endpoints" (agent-1).`},
		}},
	}
	h := newHarness(t, thinkingScenario(msgs...))
	h.until("the summary", func() bool { return h.hasText("Updated 1 task") && h.hasText("Messaged 1 agent") })
	if h.hasText("Copy reply") {
		t.Fatalf("a pure tool turn showed a ghost copy button: %q", h.tt.Texts())
	}
	for _, r := range h.v.rowCache.rows {
		if r.kind == rowTurnEnd {
			t.Fatalf("a pure tool turn rendered a turn end footer: %+v", r)
		}
	}
}

func TestThinkingStateUICopyReplyCopiesOnlyVisibleBodies(t *testing.T) {
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "Inspect"},
		{Role: "assistant", Content: []map[string]any{
			{"type": "text", "text": "Intermediate note."},
			thinkingToolUse("r1", "Read", map[string]any{"file_path": "apps/a.go"}),
		}},
		thinkingToolResult("r1", "package a"),
		{Role: "assistant", Text: "Final answer."},
	}
	h := newHarness(t, thinkingScenario(msgs...))
	h.until("the body and footer", func() bool {
		return h.hasText("Intermediate note.") && h.hasText("Final answer.") && h.hasText("Copy reply")
	})
	if h.hasText("Steps") {
		t.Fatalf("a completed turn opened by itself: %q", h.tt.Texts())
	}
	h.tt.Scroll(ui.Point{X: 450, Y: 320}, 0, 1200)
	h.frame()
	if err := h.tt.Click("Copy reply"); err != nil {
		t.Fatal(err)
	}
	h.frame()
	if got := h.tt.Clipboard(); got != "Intermediate note.\n\nFinal answer." {
		t.Fatalf("Copy reply = %q, want the visible bodies only", got)
	}
}

package sessionview

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

func tailTestBlock(t *testing.T, m map[string]any) protocol.ContentBlock {
	t.Helper()
	b, err := protocol.NewContentBlock(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func tailTestMessages(t *testing.T, streamText string) []protocol.FactoryDroidMessage {
	t.Helper()
	ts := float64(1767225600000)
	mk := func(id, parent string, role protocol.MessageRole, blocks ...map[string]any) protocol.FactoryDroidMessage {
		ts += 1000
		cb := make([]protocol.ContentBlock, len(blocks))
		for i, m := range blocks {
			cb[i] = tailTestBlock(t, m)
		}
		return protocol.FactoryDroidMessage{ID: id, ParentID: parent, Role: role, Visibility: protocol.MessageVisibilityBoth, Content: cb, CreatedAt: ts, UpdatedAt: ts}
	}
	return []protocol.FactoryDroidMessage{
		mk("u1", "", protocol.MessageRoleUser, map[string]any{"type": "text", "text": "go"}),
		mk("a1", "u1", protocol.MessageRoleAssistant, map[string]any{"type": "tool_use", "id": "c1", "name": "Read", "input": map[string]any{"file_path": "a.go"}}),
		mk("r1", "a1", protocol.MessageRoleTool, map[string]any{"type": "tool_result", "toolUseId": "c1", "content": "ok"}),
		mk("a2", "r1", protocol.MessageRoleAssistant, map[string]any{"type": "text", "text": "## Step 250 reply"}),
		mk("s1", "a2", protocol.MessageRoleAssistant, map[string]any{"type": "text", "text": streamText, "isStreaming": true}),
	}
}

// Growing the trailing streaming text block keeps the turn's folded Thinking
// State row and the rows before the streaming row untouched.
func TestStreamingTailTextKeepsFold(t *testing.T) {
	msgs := tailTestMessages(t, "seed")
	var bl transcript.Builder
	v := newViewForRows()
	d := bl.BuildWithNoticesDelta(msgs, nil)
	rows := v.cachedRows(d.Entries, "a1", true)
	summaryIdx := -1
	streamIdx := -1
	for i := range rows {
		switch rows[i].kind {
		case rowActivitySummary:
			summaryIdx = i
		case rowBlock:
			streamIdx = i
		}
	}
	if summaryIdx < 0 || streamIdx < 0 {
		t.Fatalf("rows lack summary/stream: %+v", rows)
	}
	summary := rows[summaryIdx]
	group := summary.activity
	oldEntry := d.Entries[len(d.Entries)-1]

	msgs[4].Content = []protocol.ContentBlock{tailTestBlock(t, map[string]any{"type": "text", "text": "seed and more", "isStreaming": true})}
	d = bl.BuildWithNoticesDelta(msgs, nil)
	rows2 := v.cachedRows(d.Entries, "a1", true)
	if len(rows2) != len(rows) {
		t.Fatalf("row count changed: %d -> %d", len(rows), len(rows2))
	}
	newEntry := d.Entries[len(d.Entries)-1]
	if newEntry == oldEntry {
		t.Fatal("Builder did not replace the streaming entry")
	}
	if got := rows2[summaryIdx]; got.activity != group || got.e != newEntry {
		t.Fatalf("the fold was rebuilt or kept its old entry on a tail text delta: activity %p -> %p, entry %p -> %p", group, got.activity, newEntry, got.e)
	}
	if got := rows2[streamIdx]; got.e != newEntry || !got.streaming || got.key != rows[streamIdx].key {
		t.Fatalf("streaming row not updated: %+v", got)
	}
	if got := rows2[streamIdx].e.Blocks[rows2[streamIdx].block].Text; got != "seed and more" {
		t.Fatalf("streaming text = %q", got)
	}

	// Appending a block changes the entry's structure, so rows are re-cut.
	oldBlock := rows2[streamIdx].block
	msgs[4].Content = []protocol.ContentBlock{
		tailTestBlock(t, map[string]any{"type": "text", "text": "should not leak", "isStreaming": true}),
		tailTestBlock(t, map[string]any{"type": "text", "text": "second block"}),
	}
	d = bl.BuildWithNoticesDelta(msgs, nil)
	rows3 := v.cachedRows(d.Entries, "a1", true)
	stream := rows3[len(rows3)-1]
	if stream.kind != rowBlock || !stream.streaming || stream.block != oldBlock+1 {
		t.Fatalf("appending a block did not re-cut the streaming row: %+v", rows3)
	}
	if rows3[summaryIdx].activity == group {
		t.Fatalf("appending a block did not rebuild the fold: %+v", rows3[summaryIdx].activity)
	}
}

func tailTestMessage(t *testing.T, id, parent string, ts float64, role protocol.MessageRole, blocks ...map[string]any) protocol.FactoryDroidMessage {
	t.Helper()
	cb := make([]protocol.ContentBlock, len(blocks))
	for i, m := range blocks {
		cb[i] = tailTestBlock(t, m)
	}
	return protocol.FactoryDroidMessage{ID: id, ParentID: parent, Role: role, Visibility: protocol.MessageVisibilityBoth, Content: cb, CreatedAt: ts, UpdatedAt: ts}
}

// Growing a multi-block streaming entry updates every row of that entry to
// the new entry pointer, matching a fresh cut for rowOf and ReadingEntry.
func TestStreamingTailTextUpdatesEarlierBlockRows(t *testing.T) {
	for name, first := range map[string]map[string]any{
		"thinking": {"type": "thinking", "thinking": "plan", "signature": "s", "durationMs": 1000},
		"text":     {"type": "text", "text": "intro"},
	} {
		t.Run(name, func(t *testing.T) {
			msgs := []protocol.FactoryDroidMessage{
				tailTestMessage(t, "u1", "", 1767225601000, protocol.MessageRoleUser, map[string]any{"type": "text", "text": "go"}),
				tailTestMessage(t, "a1", "u1", 1767225602000, protocol.MessageRoleAssistant, first, map[string]any{"type": "text", "text": "seed", "isStreaming": true}),
			}
			var bl transcript.Builder
			v := newViewForRows()
			d := bl.BuildWithNoticesDelta(msgs, nil)
			_ = v.cachedRows(d.Entries, "a1", true)

			msgs[1].Content = []protocol.ContentBlock{
				tailTestBlock(t, first),
				tailTestBlock(t, map[string]any{"type": "text", "text": "seed and more", "isStreaming": true}),
			}
			d = bl.BuildWithNoticesDelta(msgs, nil)
			rows := v.cachedRows(d.Entries, "a1", true)
			cur := d.Entries[len(d.Entries)-1]
			for i, r := range rows {
				if r.e != nil && r.e.ID == cur.ID && r.e != cur {
					t.Fatalf("row %d (%s) kept the old entry %p, want %p", i, r.key, r.e, cur)
				}
			}
			fresh := newViewForRows().cutRows(&rowCache{}, d.Entries, "a1", true)
			if got, want := rowOf(rows, cur), rowOf(fresh, cur); got < 0 || got != want {
				t.Fatalf("rowOf(cached) = %d, rowOf(fresh) = %d", got, want)
			}
			stream := rows[len(rows)-1]
			if stream.kind != rowBlock || !stream.streaming || stream.e != cur {
				t.Fatalf("streaming row = %+v", stream)
			}
			if got := stream.e.Blocks[stream.block].Text; got != "seed and more" {
				t.Fatalf("streaming text = %q", got)
			}
		})
	}
}

// A prompt that resolves while the same entry streams must re-cut the fold so
// the Thinking State does not keep its stale waiting state.
func TestStreamingTailTextRecutsWhenWaitingChanges(t *testing.T) {
	v := newViewForRows()
	v.permsSig = ui.NewSignalFunc[[]controller.Permission]([]controller.Permission{{RequestID: "p1"}}, nil)
	msgs := tailTestMessages(t, "seed")
	var bl transcript.Builder
	d := bl.BuildWithNoticesDelta(msgs, nil)
	rows := v.cachedRows(d.Entries, "a1", true)
	summaryIdx := -1
	for i := range rows {
		if rows[i].kind == rowActivitySummary {
			summaryIdx = i
			break
		}
	}
	if summaryIdx < 0 || rows[summaryIdx].activity == nil || !rows[summaryIdx].activity.waiting {
		t.Fatalf("waiting fold missing: %+v", rows)
	}
	v.permsSig.Set(nil)
	msgs[4].Content = []protocol.ContentBlock{tailTestBlock(t, map[string]any{"type": "text", "text": "seed and more", "isStreaming": true})}
	d = bl.BuildWithNoticesDelta(msgs, nil)
	rows2 := v.cachedRows(d.Entries, "a1", true)
	if rows2[summaryIdx].activity == nil || rows2[summaryIdx].activity.waiting {
		t.Fatalf("stale waiting fold: %+v", rows2[summaryIdx].activity)
	}
}

// A streaming Text block that becomes whitespace-only falls back to a full cut
// because the fold skips whitespace-only text pieces.
func TestStreamingTailTextRecutsWhenTailBecomesBlank(t *testing.T) {
	msgs := tailTestMessages(t, "seed")
	var bl transcript.Builder
	v := newViewForRows()
	d := bl.BuildWithNoticesDelta(msgs, nil)
	_ = v.cachedRows(d.Entries, "a1", true)
	msgs[4].Content = []protocol.ContentBlock{tailTestBlock(t, map[string]any{"type": "text", "text": "   ", "isStreaming": true})}
	d = bl.BuildWithNoticesDelta(msgs, nil)
	rows := v.cachedRows(d.Entries, "a1", true)
	fresh := newViewForRows().cutRows(&rowCache{}, d.Entries, "a1", true)
	if len(rows) != len(fresh) {
		t.Fatalf("blank tail kept rows: cached %d, fresh %d", len(rows), len(fresh))
	}
	for _, r := range rows {
		if r.streaming {
			t.Fatalf("blank streaming text kept a streaming row: %+v", rows)
		}
	}
}

// A re-cut that keeps the same row count but changes an activity group's key
// or steps still prunes the removed Thinking State keys.
func TestThinkingOpenPrunesRemovedKeysWhenRowCountUnchanged(t *testing.T) {
	msgs := []protocol.FactoryDroidMessage{
		tailTestMessage(t, "u1", "", 1767225601000, protocol.MessageRoleUser, map[string]any{"type": "text", "text": "one"}),
		tailTestMessage(t, "a1", "u1", 1767225602000, protocol.MessageRoleAssistant, map[string]any{"type": "tool_use", "id": "c1", "name": "Read", "input": map[string]any{"file_path": "a.go"}}),
		tailTestMessage(t, "r1", "a1", 1767225603000, protocol.MessageRoleTool, map[string]any{"type": "tool_result", "toolUseId": "c1", "content": "ok"}),
		tailTestMessage(t, "u2", "r1", 1767225604000, protocol.MessageRoleUser, map[string]any{"type": "text", "text": "two"}),
		tailTestMessage(t, "a2", "u2", 1767225605000, protocol.MessageRoleAssistant, map[string]any{"type": "tool_use", "id": "c2", "name": "Read", "input": map[string]any{"file_path": "b.go"}}),
		tailTestMessage(t, "r2", "a2", 1767225606000, protocol.MessageRoleTool, map[string]any{"type": "tool_result", "toolUseId": "c2", "content": "ok"}),
	}
	var bl transcript.Builder
	v := newViewForRows()
	d := bl.BuildWithNoticesDelta(msgs, nil)
	v.cachedRows(d.Entries, "", false)
	v.syncThinkingOpen()
	var oldGroup, oldStep string
	for i := range v.rowCache.rows {
		r := &v.rowCache.rows[i]
		if r.kind == rowActivitySummary && r.activity != nil && r.e != nil && r.e.ID == "a2" {
			oldGroup = r.activity.key
			if len(r.activity.steps) > 0 {
				oldStep = r.activity.steps[0].id
			}
		}
	}
	if oldGroup == "" || oldStep == "" {
		t.Fatalf("second turn has no summary or step: %+v", v.rowCache.rows)
	}
	v.stepOpen = map[string]*ui.Signal[bool]{oldStep: ui.NewSignal(true)}
	v.stepUser = map[string]int8{oldStep: 1}

	newEntries := slices.Clone(d.Entries)
	last := newEntries[len(newEntries)-1]
	cp := *last
	cp.ID = "a9"
	newEntries[len(newEntries)-1] = &cp
	oldRows := len(v.rowCache.rows)
	rows, rowDirtyFrom, _, tailText := v.cutRowsIncremental(&v.rowCache, newEntries, len(newEntries)-1, true, "", false)
	if len(rows) != oldRows || rowDirtyFrom == 0 || tailText {
		t.Fatalf("cut rows=%d (was %d) dirtyFrom=%d tail=%v", len(rows), oldRows, rowDirtyFrom, tailText)
	}
	v.syncThinkingOpenFor(rows, rowDirtyFrom, oldRows, tailText)
	if _, ok := v.thinkingOpen[oldGroup]; ok {
		t.Fatalf("stale group key %q kept: %v", oldGroup, v.thinkingOpen)
	}
	if _, ok := v.stepOpen[oldStep]; ok {
		t.Fatalf("stale step key %q kept", oldStep)
	}
	if _, ok := v.stepUser[oldStep]; ok {
		t.Fatalf("stale step user choice %q kept", oldStep)
	}
	var newGroup string
	for i := range rows {
		r := &rows[i]
		if r.kind == rowActivitySummary && r.activity != nil && r.e != nil && r.e.ID == "a9" {
			newGroup = r.activity.key
		}
	}
	if newGroup == "" || newGroup == oldGroup {
		t.Fatalf("new group key = %q, old = %q", newGroup, oldGroup)
	}
	if v.thinkingOpen[newGroup] == nil {
		t.Fatalf("new group key %q not added: %v", newGroup, v.thinkingOpen)
	}
}

// A background Execute stays a step of the same Thinking State before and
// after its start result arrives: the group key, step key and the user's open
// choices survive, and no standalone row leaves the fold.
func TestBackgroundExecuteStaysInFoldAcrossStartResult(t *testing.T) {
	msgs := []protocol.FactoryDroidMessage{
		tailTestMessage(t, "u0", "", 1767225601000, protocol.MessageRoleUser, map[string]any{"type": "text", "text": "one"}),
		tailTestMessage(t, "a0", "u0", 1767225602000, protocol.MessageRoleAssistant, map[string]any{"type": "text", "text": "done"}),
		tailTestMessage(t, "u1", "a0", 1767225603000, protocol.MessageRoleUser, map[string]any{"type": "text", "text": "two"}),
		tailTestMessage(t, "a1", "u1", 1767225604000, protocol.MessageRoleAssistant, map[string]any{"type": "tool_use", "id": "x1", "name": "Execute", "input": map[string]any{"summary": "Sleep", "command": "sleep 100", "fireAndForget": true}}),
	}
	var bl transcript.Builder
	v := newViewForRows()
	d := bl.BuildWithNoticesDelta(msgs, nil)
	v.cachedRows(d.Entries, "", true)
	v.syncThinkingOpen()
	var oldGroup, oldStep string
	for i := range v.rowCache.rows {
		r := &v.rowCache.rows[i]
		if r.kind == rowActivitySummary && r.activity != nil {
			oldGroup = r.activity.key
			if len(r.activity.steps) > 0 {
				oldStep = r.activity.steps[0].id
			}
		}
	}
	if oldGroup == "" || oldStep == "" {
		t.Fatalf("running background Execute is not folded: %+v", v.rowCache.rows)
	}
	if step := v.rowCache.rows[len(v.rowCache.rows)-1].activity.steps[0]; !step.background {
		t.Fatalf("background Execute is not a background step before its result: %+v", step)
	}
	v.thinkingUser = map[string]int8{oldGroup: 1}
	v.stepOpen = map[string]*ui.Signal[bool]{oldStep: ui.NewSignal(true)}
	v.stepUser = map[string]int8{oldStep: -1}

	msgs = append(msgs, tailTestMessage(t, "r1", "a1", 1767225605000, protocol.MessageRoleTool,
		map[string]any{"type": "tool_result", "toolUseId": "x1", "content": "Background process started (PID: 42)\nCommand: sleep 100\nOutput: /tmp/x1.out"}))
	d = bl.BuildWithNoticesDelta(msgs, nil)
	oldRows := len(v.rowCache.rows)
	rows, rowDirtyFrom, _, tailText := v.cutRowsIncremental(&v.rowCache, d.Entries, len(d.Entries)-1, true, "", true)
	if len(rows) != oldRows || rowDirtyFrom == 0 || tailText {
		t.Fatalf("cut rows=%d (was %d) dirtyFrom=%d tail=%v", len(rows), oldRows, rowDirtyFrom, tailText)
	}
	for i := rowDirtyFrom; i < len(rows); i++ {
		r := &rows[i]
		if r.kind == rowCall && r.call != nil && r.call.Use.ID == "x1" {
			t.Fatalf("background Execute left the fold: %+v", rows)
		}
	}
	var summary *transcriptRow
	for i := range rows {
		if rows[i].kind == rowActivitySummary && rows[i].activity != nil && rows[i].e != nil && rows[i].e.ID == "a1" {
			summary = &rows[i]
		}
	}
	if summary == nil || len(summary.activity.steps) != 1 {
		t.Fatalf("background Execute step missing: %+v", rows)
	}
	step := summary.activity.steps[0]
	if summary.activity.key != oldGroup || step.id != oldStep || !step.background {
		t.Fatalf("group/step keys changed: group %q -> %q, step %q -> %q, step %+v", oldGroup, summary.activity.key, oldStep, step.id, step)
	}
	v.syncThinkingOpenFor(rows, rowDirtyFrom, oldRows, tailText)
	if v.thinkingOpen[oldGroup] == nil || !v.thinkingOpen[oldGroup].Peek() {
		t.Fatalf("user's group open state lost: %v", v.thinkingOpen)
	}
	if v.thinkingUser[oldGroup] != 1 {
		t.Fatalf("user's group choice lost: %v", v.thinkingUser)
	}
	if v.stepOpen[oldStep] == nil || !v.stepOpen[oldStep].Peek() || v.stepUser[oldStep] != -1 {
		t.Fatalf("user's step open state lost: open=%v user=%v", v.stepOpen, v.stepUser)
	}
}

func TestResultImagesFastPathMatchesReader(t *testing.T) {
	mk := func(content string) *protocol.ToolResult {
		return &protocol.ToolResult{Content: json.RawMessage(content)}
	}
	cases := []*protocol.ToolResult{
		nil,
		mk(""),
		mk(`"plain text"`),
		mk(`{"success":true,"lines":[]}`),
		mk(` [{"type":"text","text":"hello"}]`),
		mk(`[{"type":"image","source":{"type":"base64","mediaType":"image/png","data":"AA=="}}]`),
		mk(`[{"type":"\\u0069mage","source":{"type":"base64","mediaType":"image/png","data":"AA=="}}]`),
		mk(`not json`),
	}
	for i, r := range cases {
		got := resultImages(r)
		want := transcript.ResultImages(r)
		if !slices.Equal(got, want) {
			t.Errorf("case %d: got %+v, want %+v", i, got, want)
		}
	}
}

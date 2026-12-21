package sessionview

import (
	"encoding/json"
	"slices"
	"testing"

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
	if got := rows2[summaryIdx]; got.activity != group || got.e != summary.e {
		t.Fatalf("the fold was rebuilt on a tail text delta: activity %p -> %p", group, got.activity)
	}
	newEntry := d.Entries[len(d.Entries)-1]
	if newEntry == oldEntry {
		t.Fatal("Builder did not replace the streaming entry")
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

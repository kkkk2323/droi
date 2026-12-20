package sessionview

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

func doneCall(id, name string, input map[string]any, err bool) *transcript.ToolCall {
	isErr := err
	return &transcript.ToolCall{
		Use:    protocol.ToolUse{ID: id, Name: name},
		Input:  input,
		Result: &protocol.ToolResult{IsError: &isErr},
	}
}

func TestRowsFoldExecutionIntoActivitySummaryAndKeepHighSignalRows(t *testing.T) {
	read := doneCall("r1", "Read", map[string]any{"file_path": "/repo/a.go"}, false)
	grep := doneCall("g1", "Grep", map[string]any{"pattern": "foo"}, false)
	edit := doneCall("e1", "Edit", map[string]any{"file_path": "/repo/a.go"}, false)
	exec := doneCall("x1", "Execute", map[string]any{"command": "go test"}, false)
	task := doneCall("t1", "Task", map[string]any{"description": "delegate"}, false)
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{
			{Kind: transcript.Thinking, ID: "a1:0", Text: "hmm"},
			{Kind: transcript.Tools, ID: "a1:1", Calls: []*transcript.ToolCall{read, grep, edit, exec, task}},
			{Kind: transcript.Text, ID: "a1:2", Text: "Final answer"},
		}},
	}
	v := &View{flags: map[string]*ui.Signal[bool]{}}
	rows := v.cachedRows(entries, "", false)
	// user, summary (thinking + read + grep + edit + execute), Task, text, turn end
	if len(rows) != 5 {
		t.Fatalf("got %d rows, want 5: %+v", len(rows), rows)
	}
	seg := rows[1]
	if seg.kind != rowActivitySummary || seg.activity == nil {
		t.Fatalf("summary row = %+v", seg)
	}
	want := activityCounts{reads: 1, searches: 1, edits: 1, commands: 1}
	if seg.activity.counts != want || len(seg.activity.items) != 5 {
		t.Fatalf("summary = %+v", seg.activity)
	}
	if rows[2].kind != rowCall || rows[2].call != task || !rows[2].standalone {
		t.Fatalf("Task row = %+v", rows[2])
	}
	if rows[3].kind != rowBlock || entries[1].Blocks[rows[3].block].Kind != transcript.Text {
		t.Fatalf("reply row = %+v", rows[3])
	}
}

func TestSingleLowNoiseToolStaysANativeRow(t *testing.T) {
	read := doneCall("r1", "Read", map[string]any{"file_path": "/repo/a.go"}, false)
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{
			{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{read}},
			{Kind: transcript.Text, ID: "a1:1", Text: "done"},
		}},
	}
	v := &View{flags: map[string]*ui.Signal[bool]{}}
	rows := v.cachedRows(entries, "", false)
	if len(rows) != 4 || rows[1].kind != rowCall || rows[1].call != read || !rows[1].standalone {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestSingleExplorationScriptGetsASummaryGroup(t *testing.T) {
	nested := doneCall("n1", "Read", map[string]any{"file_path": "/repo/a.go"}, false)
	script := &transcript.ToolCall{
		Use:    protocol.ToolUse{ID: "s1", Name: transcript.ScriptTool},
		Input:  map[string]any{"script": "// Read it\nawait tools.Read({})"},
		Nested: []*transcript.ToolCall{nested},
		Result: &protocol.ToolResult{Content: json.RawMessage(`[{"type":"text","text":"{\"toolCallId\":\"s1\",\"status\":\"completed\"}"}]`)},
	}
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{script}}}},
	}
	v := &View{flags: map[string]*ui.Signal[bool]{}}
	rows := v.cachedRows(entries, "", false)
	if len(rows) != 3 || rows[1].kind != rowActivitySummary || rows[1].activity == nil {
		t.Fatalf("rows = %+v", rows)
	}
	if rows[1].activity.counts.reads != 1 || len(rows[1].activity.items) != 1 || rows[1].activity.running {
		t.Fatalf("summary = %+v", rows[1].activity)
	}
}

// Cut again only from where the entries changed, the rows are those a fresh
// cut makes, whatever changed: a turn appended, the last entry streaming or
// replaced, an older page put in front, the Session starting or stopping, a
// fold closed.
func TestCachedRowsAreAFreshCut(t *testing.T) {
	for seed := range uint64(20) {
		cachedRowsAgainstFreshCuts(t, seed)
	}
}

func cachedRowsAgainstFreshCuts(t *testing.T, seed uint64) {
	rnd := rand.New(rand.NewPCG(seed, 2))
	n := 0
	entry := func(user bool) *transcript.Entry {
		n++
		id := fmt.Sprintf("e%d", n)
		if user {
			if rnd.IntN(3) == 0 {
				return &transcript.Entry{ID: id, User: true, CreatedAt: float64(n * 1000), Blocks: []transcript.Block{{Kind: transcript.Wake, ID: "wake:" + id, Notices: []transcript.Notice{{ID: "n:" + id, Kind: transcript.CommandEnded, Summary: "dev server"}}}}}
			}
			return &transcript.Entry{ID: id, User: true, CreatedAt: float64(n * 1000), Blocks: []transcript.Block{{Kind: transcript.Text, ID: id + ":0", Text: "do it"}}}
		}
		var blocks []transcript.Block
		for b := range 1 + rnd.IntN(3) {
			bid := fmt.Sprintf("%s:%d", id, b)
			if rnd.IntN(2) == 0 {
				blocks = append(blocks, transcript.Block{Kind: transcript.Text, ID: bid, Text: "done"})
				continue
			}
			var calls []*transcript.ToolCall
			for c := range 1 + rnd.IntN(3) {
				calls = append(calls, &transcript.ToolCall{Use: protocol.ToolUse{ID: fmt.Sprintf("%s-%d", bid, c), Name: "Read"}})
			}
			blocks = append(blocks, transcript.Block{Kind: transcript.Tools, ID: bid, Calls: calls})
		}
		return &transcript.Entry{ID: id, CreatedAt: float64(n * 1000), Blocks: blocks}
	}
	v := &View{flags: map[string]*ui.Signal[bool]{}, calls: map[*transcript.ToolCall]*callView{}}
	var entries []*transcript.Entry
	streaming, running := "", false
	for step := range 400 {
		switch op := rnd.IntN(7); {
		case op <= 1 || len(entries) == 0:
			entries = append(slices.Clone(entries), entry(rnd.IntN(3) == 0))
		case op == 2:
			entries = append(slices.Clone(entries[:len(entries)-1]), entry(entries[len(entries)-1].User))
		case op == 3:
			entries = append([]*transcript.Entry{entry(false), entry(true)}, entries...)
		case op == 4:
			running = !running
			streaming = ""
			if running && !entries[len(entries)-1].User {
				streaming = entries[len(entries)-1].ID
			}
		case op == 5:
			for _, e := range entries {
				for _, b := range e.Blocks {
					if b.Kind == transcript.Tools && rnd.IntN(4) == 0 {
						open := v.flag("cluster:"+b.ID, true)
						open.Set(!open.Peek())
						v.rowsGen++
					}
				}
			}
		default:
			if len(entries) > 3 {
				entries = slices.Clone(entries[:len(entries)-1-rnd.IntN(2)])
			}
		}
		got := v.cachedRows(entries, streaming, running)
		want := v.cutRows(&rowCache{}, entries, streaming, running)
		if len(got) != len(want) {
			t.Fatalf("seed %d, step %d: %d rows, a fresh cut has %d", seed, step, len(got), len(want))
		}
		for i := range want {
			g, w := got[i], want[i]
			if g.kind != w.kind || g.key != w.key || g.e != w.e || g.block != w.block || g.call != w.call || g.top != w.top || g.bottom != w.bottom ||
				g.first != w.first || g.streaming != w.streaming || g.end != w.end || g.standalone != w.standalone ||
				!sameActivityGroup(g.activity, w.activity) || g.groupKey != w.groupKey ||
				len(g.turn) != len(w.turn) || len(g.turn) > 0 && g.turn[0] != w.turn[0] {
				t.Fatalf("seed %d, step %d, row %d: %+v, a fresh cut has %+v", seed, step, i, g, w)
			}
		}
	}
}

func TestWorkstreamGroupRowsFoldAndUnfold(t *testing.T) {
	spawn := func(id, title string) *transcript.ToolCall {
		failed := false
		raw, _ := json.Marshal(`Started agent "` + title + `"` + " (" + id + ").")
		return &transcript.ToolCall{
			Use:    protocol.ToolUse{ID: id, Name: transcript.WorkstreamServer + "___spawn_agent"},
			Input:  map[string]any{"title": title, "prompt": "go"},
			Result: &protocol.ToolResult{Content: raw, IsError: &failed},
		}
	}
	e := &transcript.Entry{ID: "e1", Blocks: []transcript.Block{
		{Kind: transcript.Tools, ID: "b1", Calls: []*transcript.ToolCall{spawn("a1", "Alpha"), spawn("a2", "Beta")}},
	}}
	v := &View{flags: map[string]*ui.Signal[bool]{}}
	rows := v.cachedRows([]*transcript.Entry{e}, "", false)
	if len(rows) != 3 || rows[0].kind != rowGroup || rows[1].kind != rowCall || rows[2].kind != rowCall {
		t.Fatalf("expanded group rows = %+v", rows)
	}
	v.flag("wsgroup:"+rows[0].groupKey, true).Set(false)
	v.rowsGen++
	rows = v.cachedRows([]*transcript.Entry{e}, "", false)
	if len(rows) != 1 || rows[0].kind != rowGroup {
		t.Fatalf("folded group rows = %+v", rows)
	}
}

func TestFoldActivityCollapsesConsecutiveActivityAndLeavesBoundariesOutside(t *testing.T) {
	fail := true
	ok := false
	readOK := &transcript.ToolCall{Use: protocol.ToolUse{ID: "t1", Name: "Read"}, Input: map[string]any{"file_path": "/a.go"}, Result: &protocol.ToolResult{IsError: &ok}}
	grepFail := &transcript.ToolCall{Use: protocol.ToolUse{ID: "t2", Name: "Grep"}, Input: map[string]any{"pattern": "foo"}, Result: &protocol.ToolResult{IsError: &fail}}
	spawn := &transcript.ToolCall{Use: protocol.ToolUse{ID: "t3", Name: transcript.WorkstreamServer + "___spawn_agent"}, Input: map[string]any{"title": "Docs"}, Result: &protocol.ToolResult{IsError: &ok}}
	entries := []*transcript.Entry{
		{ID: "u1", User: true, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 1000, Blocks: []transcript.Block{
			{Kind: transcript.Thinking, ID: "a1:0", Text: "hmm"},
			{Kind: transcript.Tools, ID: "a1:1", Calls: []*transcript.ToolCall{readOK, grepFail}},
			{Kind: transcript.Tools, ID: "a1:2", Calls: []*transcript.ToolCall{spawn}},
			{Kind: transcript.Thinking, ID: "a1:3", Text: "single"},
			{Kind: transcript.Text, ID: "a1:4", Text: "Final answer"},
		}},
	}
	v := &View{env: Env{FoldActivity: true}, flags: map[string]*ui.Signal[bool]{}}
	rows := v.cachedRows(entries, "", false)
	// user, summary (thinking + Read, 1 failed), failed Grep row, lifted spawn,
	// summary (single thinking), text, turn end.
	if len(rows) != 7 {
		t.Fatalf("got %d rows, want 7: %+v", len(rows), rows)
	}
	seg := rows[1]
	if seg.kind != rowActivitySummary || seg.activity == nil || seg.activity.failed != 1 || seg.activity.running {
		t.Fatalf("summary = %+v", seg)
	}
	if seg.activity.counts.reads != 1 || len(seg.activity.items) != 2 {
		t.Fatalf("summary counts = %+v", seg.activity)
	}
	if rows[2].kind != rowCall || rows[2].call != grepFail || !rows[2].standalone {
		t.Fatalf("failed Grep row = %+v", rows[2])
	}
	if rows[3].kind != rowCall || !rows[3].lifted {
		t.Fatalf("lifted spawn = %+v", rows[3])
	}
	if rows[4].kind != rowActivitySummary || rows[4].activity == nil || len(rows[4].activity.items) != 1 || rows[4].activity.items[0].kind != actThinking {
		t.Fatalf("single thinking should fold into a summary: %+v", rows[4])
	}
}

func TestCachedRowsAreAFreshCutWhenFoldingActivity(t *testing.T) {
	for seed := range uint64(20) {
		rnd := rand.New(rand.NewPCG(seed+100, 7))
		n := 0
		entry := func(user bool) *transcript.Entry {
			n++
			id := fmt.Sprintf("e%d", n)
			if user {
				if rnd.IntN(3) == 0 {
					return &transcript.Entry{ID: id, User: true, CreatedAt: float64(n * 1000), Blocks: []transcript.Block{{Kind: transcript.Wake, ID: "wake:" + id, Notices: []transcript.Notice{{ID: "n:" + id, Kind: transcript.CommandEnded, Summary: "dev server"}}}}}
				}
				return &transcript.Entry{ID: id, User: true, CreatedAt: float64(n * 1000), Blocks: []transcript.Block{{Kind: transcript.Text, ID: id + ":0", Text: "do it"}}}
			}
			var blocks []transcript.Block
			for b := range 1 + rnd.IntN(4) {
				bid := fmt.Sprintf("%s:%d", id, b)
				switch rnd.IntN(4) {
				case 0:
					blocks = append(blocks, transcript.Block{Kind: transcript.Text, ID: bid, Text: "done"})
				case 1:
					blocks = append(blocks, transcript.Block{Kind: transcript.Thinking, ID: bid, Text: "think"})
				case 2:
					var calls []*transcript.ToolCall
					for c := range 1 + rnd.IntN(3) {
						ok := rnd.IntN(3) != 0
						isErr := !ok
						calls = append(calls, &transcript.ToolCall{
							Use:    protocol.ToolUse{ID: fmt.Sprintf("%s-%d", bid, c), Name: "Read"},
							Result: &protocol.ToolResult{IsError: &isErr},
						})
					}
					if rnd.IntN(3) == 0 {
						ok := false
						calls = append(calls, &transcript.ToolCall{Use: protocol.ToolUse{ID: bid + "-mix", Name: transcript.WorkstreamServer + "___spawn_agent"}, Input: map[string]any{"title": "Mix"}, Result: &protocol.ToolResult{IsError: &ok}})
					}
					blocks = append(blocks, transcript.Block{Kind: transcript.Tools, ID: bid, Calls: calls})
				default:
					ok := false
					blocks = append(blocks, transcript.Block{Kind: transcript.Tools, ID: bid, Calls: []*transcript.ToolCall{
						{Use: protocol.ToolUse{ID: bid + "-ws1", Name: transcript.WorkstreamServer + "___spawn_agent"}, Input: map[string]any{"title": "A"}, Result: &protocol.ToolResult{IsError: &ok}},
						{Use: protocol.ToolUse{ID: bid + "-ws2", Name: transcript.WorkstreamServer + "___spawn_agent"}, Input: map[string]any{"title": "B"}, Result: &protocol.ToolResult{IsError: &ok}},
					}})
				}
			}
			return &transcript.Entry{ID: id, CreatedAt: float64(n * 1000), Blocks: blocks}
		}
		v := &View{env: Env{FoldActivity: true}, flags: map[string]*ui.Signal[bool]{}, calls: map[*transcript.ToolCall]*callView{}}
		var entries []*transcript.Entry
		streaming, running := "", false
		for step := range 300 {
			switch op := rnd.IntN(7); {
			case op <= 1 || len(entries) == 0:
				entries = append(slices.Clone(entries), entry(rnd.IntN(3) == 0))
			case op == 2:
				entries = append(slices.Clone(entries[:len(entries)-1]), entry(entries[len(entries)-1].User))
			case op == 3:
				entries = append([]*transcript.Entry{entry(false), entry(true)}, entries...)
			case op == 4:
				running = !running
				streaming = ""
				if running && !entries[len(entries)-1].User {
					streaming = entries[len(entries)-1].ID
				}
			case op == 5:
				for k, fl := range v.flags {
					if rnd.IntN(3) == 0 && (strings.HasPrefix(k, "actseg:") || strings.HasPrefix(k, "wsgroup:") || strings.HasPrefix(k, "cluster:")) {
						fl.Set(!fl.Peek())
						v.rowsGen++
					}
				}
			default:
				if len(entries) > 3 {
					entries = slices.Clone(entries[:len(entries)-1-rnd.IntN(2)])
				}
			}
			got := v.cachedRows(entries, streaming, running)
			want := v.cutRows(&rowCache{}, entries, streaming, running)
			if len(got) != len(want) {
				t.Fatalf("seed %d, step %d: %d rows, fresh cut has %d", seed, step, len(got), len(want))
			}
			for i := range want {
				g, w := got[i], want[i]
				if g.kind != w.kind || g.key != w.key || g.e != w.e || g.block != w.block || g.call != w.call || g.top != w.top || g.bottom != w.bottom ||
					g.first != w.first || g.streaming != w.streaming || g.end != w.end || g.standalone != w.standalone ||
					!sameActivityGroup(g.activity, w.activity) || g.groupKey != w.groupKey ||
					len(g.turn) != len(w.turn) || len(g.turn) > 0 && g.turn[0] != w.turn[0] {
					t.Fatalf("seed %d, step %d, row %d: %+v, fresh cut has %+v", seed, step, i, g, w)
				}
			}
		}
	}
}

func TestWakeAdjacentEntriesKeepTightSpacing(t *testing.T) {
	wake := &transcript.Entry{ID: "w1", User: true, CreatedAt: 2000, Blocks: []transcript.Block{{
		Kind:    transcript.Wake,
		ID:      "wake:w1",
		Notices: []transcript.Notice{{ID: "n1", Kind: transcript.CommandEnded, Summary: "dev server"}},
	}}}
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "start"}}},
		{ID: "a1", CreatedAt: 1500, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{{Use: protocol.ToolUse{ID: "t1", Name: "Execute"}}}}}},
		wake,
		{ID: "a2", CreatedAt: 2500, Blocks: []transcript.Block{
			{Kind: transcript.Thinking, ID: "a2:0", Text: "let me check"},
			{Kind: transcript.Text, ID: "a2:1", Text: "done"},
		}},
	}
	v := &View{flags: map[string]*ui.Signal[bool]{}}
	rows := v.cachedRows(entries, "", false)
	// rows: [0]=u1, [1]=a1 Execute, [2]=w1, [3]=a2 thinking, [4]=a2 text, [5]=a2 turnEnd
	if len(rows) != 6 {
		t.Fatalf("got %d rows, want 6: %+v", len(rows), rows)
	}
	if rows[1].top != 20 {
		t.Fatalf("entry after normal user bubble top = %v, want 20", rows[1].top)
	}
	if rows[1].bottom != 2 {
		t.Fatalf("entry before wake bottom = %v, want 2", rows[1].bottom)
	}
	if rows[3].top != 2 {
		t.Fatalf("entry after wake top = %v, want 2", rows[3].top)
	}
	if rows[5].bottom != 12 {
		t.Fatalf("closing entry bottom = %v, want 12", rows[5].bottom)
	}
}

func TestRowsMarkScriptNestedFirstLastAndHasNested(t *testing.T) {
	high := func(id string) *transcript.ToolCall {
		return doneCall(id, "Task", map[string]any{"description": "do " + id}, false)
	}
	// Scripts with a high-signal nested Task stay standalone rows with their nested calls.
	sEmpty := &transcript.ToolCall{Use: protocol.ToolUse{ID: "s0", Name: "Script"}, Nested: []*transcript.ToolCall{high("e0")}}
	sOne := &transcript.ToolCall{Use: protocol.ToolUse{ID: "s1", Name: "Script"}, Nested: []*transcript.ToolCall{high("n1")}}
	sThree := &transcript.ToolCall{Use: protocol.ToolUse{ID: "s3", Name: "Script"}, Nested: []*transcript.ToolCall{high("a"), high("b"), high("c")}}
	e := &transcript.Entry{ID: "e1", Blocks: []transcript.Block{
		{Kind: transcript.Tools, ID: "c1", Calls: []*transcript.ToolCall{sEmpty, sOne, sThree}},
	}}
	v := &View{flags: map[string]*ui.Signal[bool]{}}
	rows := v.cachedRows([]*transcript.Entry{e}, "", false)
	// [0]=s0, [1]=e0, [2]=s1, [3]=n1, [4]=s3, [5]=a, [6]=b, [7]=c
	if len(rows) != 8 {
		t.Fatalf("got %d rows, want 8: %+v", len(rows), rows)
	}
	if rows[0].kind != rowCall || !rows[0].standalone || !rows[0].hasNested {
		t.Fatalf("s0 = %+v", rows[0])
	}
	if !rows[2].hasNested || !rows[4].hasNested {
		t.Fatalf("Scripts missing hasNested: s1=%v s3=%v", rows[2].hasNested, rows[4].hasNested)
	}
	if !rows[3].first || !rows[3].last {
		t.Fatalf("single nested call first=%v last=%v, want true/true", rows[3].first, rows[3].last)
	}
	if !rows[5].first || rows[5].last {
		t.Fatalf("first of 3 first=%v last=%v, want true/false", rows[5].first, rows[5].last)
	}
	if rows[6].first || rows[6].last {
		t.Fatalf("middle of 3 first=%v last=%v, want false/false", rows[6].first, rows[6].last)
	}
	if rows[7].first || !rows[7].last {
		t.Fatalf("last of 3 first=%v last=%v, want false/true", rows[7].first, rows[7].last)
	}
}

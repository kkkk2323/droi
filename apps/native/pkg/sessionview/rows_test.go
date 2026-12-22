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

func TestRowsFoldExecutionIntoActivitySummaryAndKeepCardsOutside(t *testing.T) {
	read := doneCall("r1", "Read", map[string]any{"file_path": "/repo/a.go"}, false)
	grep := doneCall("g1", "Grep", map[string]any{"pattern": "foo"}, false)
	edit := doneCall("e1", "Edit", map[string]any{"file_path": "/repo/a.go"}, false)
	exec := doneCall("x1", "Execute", map[string]any{"command": "go test"}, false)
	ask := doneCall("q1", "AskUser", map[string]any{"question": "ok?"}, false)
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 2000, Blocks: []transcript.Block{
			{Kind: transcript.Thinking, ID: "a1:0", Text: "hmm"},
			{Kind: transcript.Tools, ID: "a1:1", Calls: []*transcript.ToolCall{read, grep, edit, exec, ask}},
			{Kind: transcript.Text, ID: "a1:2", Text: "Final answer"},
		}},
	}
	v := &View{flags: map[string]*ui.Signal[bool]{}}
	rows := v.cachedRows(entries, "", false)
	// user, one Thinking State (thinking + 5 calls), text, turn end
	if len(rows) != 4 {
		t.Fatalf("got %d rows, want 4: %+v", len(rows), rows)
	}
	seg := rows[1]
	if seg.kind != rowActivitySummary || seg.activity == nil {
		t.Fatalf("summary row = %+v", seg)
	}
	want := activityCounts{reads: 1, searches: 1, edits: 1, commands: 1}
	if seg.activity.counts != want || len(seg.activity.items) != 6 {
		t.Fatalf("summary = %+v", seg.activity)
	}
	if rows[2].kind != rowBlock || entries[1].Blocks[rows[2].block].Kind != transcript.Text {
		t.Fatalf("reply row = %+v", rows[2])
	}
}

func TestSingleLowNoiseToolStillUsesThinkingState(t *testing.T) {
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
	if len(rows) != 4 || rows[1].kind != rowActivitySummary || rows[1].activity == nil {
		t.Fatalf("rows = %+v", rows)
	}
	if len(rows[1].activity.steps) != 1 || rows[1].activity.steps[0].cat != catRead {
		t.Fatalf("steps = %+v", rows[1].activity.steps)
	}
}

func TestWorkstreamActionsBecomeStepsWithCounts(t *testing.T) {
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
	if len(rows) != 1 || rows[0].kind != rowActivitySummary || rows[0].activity == nil {
		t.Fatalf("workstream rows = %+v", rows)
	}
	g := rows[0].activity
	if g.counts.spawnedAgents != 2 || len(g.steps) != 2 || g.steps[0].kind != stepWorkstream {
		t.Fatalf("workstream summary = %+v", g)
	}
	if got := activityCompletedLabel(g); got != "Spawned 2 agents" {
		t.Fatalf("completed label = %q", got)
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
	// No final reply outside the Thinking State: no footer row either.
	if len(rows) != 2 || rows[1].kind != rowActivitySummary || rows[1].activity == nil {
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
				g.streaming != w.streaming || g.end != w.end ||
				!sameActivityGroup(g.activity, w.activity) ||
				len(g.turn) != len(w.turn) || len(g.turn) > 0 && g.turn[0] != w.turn[0] {
				t.Fatalf("seed %d, step %d, row %d: %+v, a fresh cut has %+v", seed, step, i, g, w)
			}
		}
	}
}

func TestFoldActivityCollapsesWholeTurnIntoOneThinkingState(t *testing.T) {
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
	if len(rows) != 4 {
		t.Fatalf("got %d rows, want 4: %+v", len(rows), rows)
	}
	seg := rows[1]
	if seg.kind != rowActivitySummary || seg.activity == nil || seg.activity.failed != 1 || seg.activity.running {
		t.Fatalf("summary = %+v", seg)
	}
	g := seg.activity
	if g.counts.reads != 1 || g.counts.spawnedAgents != 1 || len(g.steps) != 5 {
		t.Fatalf("summary = %+v", g)
	}
	kinds := make([]thinkingStepKind, len(g.steps))
	for i, st := range g.steps {
		kinds[i] = st.kind
	}
	want := []thinkingStepKind{stepThinking, stepTool, stepTool, stepWorkstream, stepThinking}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("steps = %v, want %v", kinds, want)
		}
	}
	if g.steps[2].status != stepFailedStatus || g.steps[2].cat != catSearch {
		t.Fatalf("failed Grep step = %+v", g.steps[2])
	}
	if rows[2].kind != rowBlock || entries[1].Blocks[rows[2].block].Kind != transcript.Text {
		t.Fatalf("final reply row = %+v", rows[2])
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
					g.streaming != w.streaming || g.end != w.end ||
					!sameActivityGroup(g.activity, w.activity) ||
					len(g.turn) != len(w.turn) || len(g.turn) > 0 && g.turn[0] != w.turn[0] {
					t.Fatalf("seed %d, step %d, row %d: %+v, fresh cut has %+v", seed, step, i, g, w)
				}
			}
		}
	}
}

func TestWakeFoldsIntoThinkingState(t *testing.T) {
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
	// rows: [0]=u1, [1]=one Thinking State (Execute, wake, thinking), [2]=a2 text, [3]=turnEnd
	if len(rows) != 4 {
		t.Fatalf("got %d rows, want 4: %+v", len(rows), rows)
	}
	users := 0
	for _, r := range rows {
		if r.kind == rowUser {
			users++
		}
	}
	if users != 1 {
		t.Fatalf("row users = %d, want only u1 (wake has no row of its own): %+v", users, rows)
	}
	if rows[1].kind != rowActivitySummary || rows[1].activity == nil {
		t.Fatalf("row 1 = %+v, want a Thinking State", rows[1])
	}
	g := rows[1].activity
	if len(g.steps) != 3 || g.steps[0].kind != stepTool || g.steps[1].kind != stepWake || g.steps[2].kind != stepThinking {
		t.Fatalf("steps = %+v, want Execute, wake, thinking", g.steps)
	}
	if rows[1].top != 8 || rows[2].kind != rowBlock || rows[2].top != 6 {
		t.Fatalf("spacing after wake fold = %+v, want summary top 8 and body top 6", rows)
	}
}

func TestScriptsFoldIntoStepsWithoutNestedRows(t *testing.T) {
	task := func(id string) *transcript.ToolCall {
		return doneCall(id, "Task", map[string]any{"description": "do " + id}, false)
	}
	sEmpty := &transcript.ToolCall{Use: protocol.ToolUse{ID: "s0", Name: "Script"}, Nested: []*transcript.ToolCall{task("e0")}}
	sOne := &transcript.ToolCall{Use: protocol.ToolUse{ID: "s1", Name: "Script"}, Nested: []*transcript.ToolCall{task("n1")}}
	e := &transcript.Entry{ID: "e1", Blocks: []transcript.Block{
		{Kind: transcript.Tools, ID: "c1", Calls: []*transcript.ToolCall{sEmpty, sOne}},
	}}
	v := &View{flags: map[string]*ui.Signal[bool]{}}
	rows := v.cachedRows([]*transcript.Entry{e}, "", false)
	if len(rows) != 1 || rows[0].kind != rowActivitySummary || rows[0].activity == nil {
		t.Fatalf("script rows = %+v, want one Thinking State", rows)
	}
	g := rows[0].activity
	if len(g.steps) != 2 || g.steps[0].kind != stepScript || g.steps[1].kind != stepScript {
		t.Fatalf("steps = %+v", g.steps)
	}
	if g.steps[0].call != sEmpty || g.steps[1].call != sOne {
		t.Fatalf("script steps lost their calls: %+v", g.steps)
	}
}

// rowOf still finds a row whose cached entry pointer is stale when an entry
// with the same ID replaced it, so jumps keep working across incremental cuts.
func TestRowOfMatchesEntryIDWhenPointerDiffers(t *testing.T) {
	stored := &transcript.Entry{ID: "a1"}
	rows := []transcriptRow{{kind: rowBlock, key: "a1/0", e: stored}}
	fresh := &transcript.Entry{ID: "a1"}
	if got := rowOf(rows, fresh); got != 1 {
		t.Fatalf("rowOf(stale pointer) = %d, want 1", got)
	}
	if got := rowOf(rows, &transcript.Entry{ID: "other"}); got != -1 {
		t.Fatalf("rowOf(other entry) = %d, want -1", got)
	}
}

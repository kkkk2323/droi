package sessionview

import (
	"slices"
	"strings"
	"testing"

	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

func wakeTestEntry(id string, at float64, notices []transcript.Notice, calls []*transcript.ToolCall) *transcript.Entry {
	return &transcript.Entry{
		ID: id, User: true, CreatedAt: at,
		Blocks: []transcript.Block{{Kind: transcript.Wake, ID: id, Notices: notices, Calls: calls}},
	}
}

func wakeTestCall(id, name string) *transcript.ToolCall {
	return doneCall(id, name, map[string]any{"command": "go test ./..."}, false)
}

func TestWakeInProcessFoldsIntoOneThinkingState(t *testing.T) {
	exec := doneCall("x1", "Execute", map[string]any{"command": "go test ./..."}, false)
	script := scriptTestCall("s1", "// Execute and Grep\nawait tools.Execute({}); await tools.Grep({});", []*transcript.ToolCall{
		doneCall("n1", "Execute", map[string]any{"command": "grep -r wake"}, false),
		doneCall("n2", "Grep", map[string]any{"pattern": "wake"}, false),
	}, scriptCompletedContent("s1", "completed"))
	wake := wakeTestEntry("wake:bg", 2000, []transcript.Notice{{
		ID: "n1", Kind: transcript.ScriptEnded, Run: "bg", Status: "completed", Summary: "Execute", Text: "script finished",
	}}, nil)
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "Fix it"}}},
		{ID: "a1", CreatedAt: 1500, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{exec}}}},
		wake,
		{ID: "a2", CreatedAt: 2500, Blocks: []transcript.Block{
			{Kind: transcript.Thinking, ID: "a2:0", Text: "look at the output"},
			{Kind: transcript.Tools, ID: "a2:1", Calls: []*transcript.ToolCall{script}},
			{Kind: transcript.Thinking, ID: "a2:2", Text: "now plan"},
		}},
	}
	rows := newViewForRows().cachedRows(entries, "", false)
	if len(rows) != 2 || rows[0].kind != rowUser || rows[1].kind != rowActivitySummary || rows[1].activity == nil {
		t.Fatalf("rows = %+v, want user + one Thinking State", rows)
	}
	groups := activitySummaryRows(rows)
	if len(groups) != 1 {
		t.Fatalf("Thinking States = %d, want 1", len(groups))
	}
	g := groups[0]
	var wakeStep *thinkingStep
	for i := range g.steps {
		if g.steps[i].kind == stepWake {
			wakeStep = &g.steps[i]
		}
	}
	if wakeStep == nil {
		t.Fatalf("steps = %+v, want a wake step", g.steps)
	}
	label, detail := transcript.WakeLabel(wake.Blocks[0])
	if activityStepLabel(wakeStep) != label {
		t.Fatalf("wake step label = %q, want %q", activityStepLabel(wakeStep), label)
	}
	if detail != "Execute" || wakeStep.e != wake || wakeStep.block != 0 {
		t.Fatalf("wake step = %+v, want detail Execute on the wake entry", wakeStep)
	}
	if g.failed != 0 || g.counts.other != 0 {
		t.Fatalf("group counts = %+v failed %d, wake must not add other or failures", g.counts, g.failed)
	}
	if got := activityCompletedLabel(g); strings.Contains(got, "Background Script finished") || strings.Contains(got, "Ran 1 tool") {
		t.Fatalf("mixed header = %q, want only the process counts", got)
	}
}

func TestWakeAfterReplySplitsBelowReply(t *testing.T) {
	read := doneCall("r1", "Read", map[string]any{"file_path": "/repo/a.go"}, false)
	wake := wakeTestEntry("wake:cmd", 3000, []transcript.Notice{{
		ID: "n1", Kind: transcript.CommandEnded, Summary: "dev server", Text: "ready",
	}}, nil)
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "start"}}},
		{ID: "a1", CreatedAt: 1500, Blocks: []transcript.Block{
			{Kind: transcript.Thinking, ID: "a1:0", Text: "plan"},
			{Kind: transcript.Text, ID: "a1:1", Text: "First answer."},
		}},
		wake,
		{ID: "a2", CreatedAt: 3500, Blocks: []transcript.Block{
			{Kind: transcript.Thinking, ID: "a2:0", Text: "check"},
			{Kind: transcript.Tools, ID: "a2:1", Calls: []*transcript.ToolCall{read}},
		}},
	}
	rows := newViewForRows().cachedRows(entries, "", false)
	groups := activitySummaryRows(rows)
	if len(groups) != 2 {
		t.Fatalf("rows = %+v, want 2 Thinking States", rows)
	}
	firstBody := -1
	for i, r := range rows {
		if r.kind == rowBlock && r.e == entries[1] && r.block == 1 {
			firstBody = i
		}
		if r.kind == rowTurnEnd && i < len(rows)-2 {
			t.Fatalf("redundant turn end before the wake segment: %+v", rows)
		}
	}
	if firstBody < 0 {
		t.Fatalf("reply body missing: %+v", rows)
	}
	first, second := -1, -1
	for i, r := range rows {
		if r.kind != rowActivitySummary {
			continue
		}
		if first < 0 {
			first = i
		} else {
			second = i
		}
	}
	if first >= firstBody || firstBody >= second {
		t.Fatalf("row order = %+v, want first Thinking State, reply body, wake Thinking State", rows)
	}
	for i := range groups[0].steps {
		if groups[0].steps[i].kind == stepWake {
			t.Fatalf("first Thinking State includes the wake: %+v", groups[0].steps)
		}
	}
	g := groups[1]
	if len(g.steps) < 3 || g.steps[0].kind != stepWake || g.steps[1].kind != stepThinking || g.steps[2].kind != stepTool {
		t.Fatalf("second Thinking State steps = %+v, want wake, thinking, read", g.steps)
	}
	if g.counts.reads != 1 || g.counts.other != 0 {
		t.Fatalf("second Thinking State counts = %+v", g.counts)
	}
	if got := activityCompletedLabel(g); !strings.HasPrefix(got, "Read 1 file") || strings.Contains(got, "Background command") {
		t.Fatalf("second header = %q, want Read 1 file", got)
	}
}

func TestIsolatedWakeUsesWakeLabelHeader(t *testing.T) {
	wake := wakeTestEntry("wake:only", 5000, []transcript.Notice{{
		ID: "n1", Kind: transcript.ScriptEnded, Run: "bg", Status: "completed", Summary: "Execute",
	}}, nil)
	rows := newViewForRows().cachedRows([]*transcript.Entry{wake}, "", false)
	if len(rows) != 1 || rows[0].kind != rowActivitySummary || rows[0].activity == nil {
		t.Fatalf("rows = %+v, want one Thinking State", rows)
	}
	g := rows[0].activity
	if len(g.steps) != 1 || g.steps[0].kind != stepWake {
		t.Fatalf("steps = %+v, want one wake step", g.steps)
	}
	if got := activityCompletedLabel(g); got != "Background Script finished" {
		t.Fatalf("isolated wake header = %q, want Background Script finished", got)
	}
	if thinkingDefaultOpen(g) {
		t.Fatal("an isolated wake Thinking State opened by default")
	}
}

func TestFailedWakeCountsAndStaysCollapsed(t *testing.T) {
	code := 2
	cases := []struct {
		name string
		note transcript.Notice
		want string
	}{
		{
			name: "script failed",
			note: transcript.Notice{ID: "n1", Kind: transcript.ScriptEnded, Run: "bg", Status: "failed", Summary: "Grep", Text: "boom"},
			want: "Background Script failed",
		},
		{
			name: "command exit code",
			note: transcript.Notice{ID: "n2", Kind: transcript.CommandEnded, ExitCode: &code, Summary: "Build the app", Text: "make: *** [all] Error 2"},
			want: "Background command exited with code 2",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wake := wakeTestEntry("wake:failed", 5000, []transcript.Notice{tc.note}, nil)
			rows := newViewForRows().cachedRows([]*transcript.Entry{wake}, "", false)
			if len(rows) != 1 || rows[0].kind != rowActivitySummary || rows[0].activity == nil {
				t.Fatalf("rows = %+v", rows)
			}
			g := rows[0].activity
			if g.failed != 1 {
				t.Fatalf("failed = %d, want 1", g.failed)
			}
			if len(g.steps) != 1 || g.steps[0].kind != stepWake || g.steps[0].status != stepFailedStatus {
				t.Fatalf("steps = %+v", g.steps)
			}
			if activityStepLabel(&g.steps[0]) != tc.want {
				t.Fatalf("failed step label = %q, want %q", activityStepLabel(&g.steps[0]), tc.want)
			}
			if thinkingDefaultOpen(g) {
				t.Fatal("a failed wake opened by default")
			}
			if newViewForRows().stepAutoOpen(&g.steps[0]) {
				t.Fatal("a failed wake step opened by default")
			}
			parts := activityCompletedParts(g)
			if len(parts) != 2 || parts[0].text != tc.want || parts[1].text != "1 failed" || parts[1].kind != partFailed {
				t.Fatalf("completed parts = %+v, want %q + 1 failed", parts, tc.want)
			}

			read := doneCall("r1", "Read", map[string]any{"file_path": "/repo/a.go"}, false)
			entries := []*transcript.Entry{
				{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
				{ID: "a1", CreatedAt: 1500, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{read}}}},
				wake,
			}
			mixed := activitySummaryRows(newViewForRows().cachedRows(entries, "", false))
			if len(mixed) != 1 || mixed[0].failed != 1 || mixed[0].counts.reads != 1 || mixed[0].counts.other != 0 {
				t.Fatalf("mixed group = %+v", mixed)
			}
			if got := activityCompletedLabel(mixed[0]); !strings.Contains(got, "Read 1 file") || !strings.Contains(got, "1 failed") || strings.Contains(got, "Ran 1 tool") {
				t.Fatalf("mixed header = %q, want Read 1 file and 1 failed without a wake tool count", got)
			}
		})
	}
}

func TestWakeBlockEqualityDetectsStreamedChanges(t *testing.T) {
	base := wakeTestEntry("wake:eq", 1000, []transcript.Notice{{
		ID: "n1", Kind: transcript.ScriptNotified, Run: "bg", Text: "first", Summary: "Execute",
	}}, []*transcript.ToolCall{wakeTestCall("bg-1", "Execute")})
	b := base.Blocks[0]
	if !wakeHasDetail(b) {
		t.Fatal("a wake with output and calls has no detail")
	}
	if !sameBlockData(b, b) || !sameWakeBlockData(b, b) {
		t.Fatal("same wake block compared unequal")
	}

	moreNotice := b
	moreNotice.Notices = append(slices.Clone(b.Notices), transcript.Notice{ID: "n2", Kind: transcript.ScriptEnded, Run: "bg", Status: "completed"})
	if sameBlockData(b, moreNotice) {
		t.Fatal("appended notice compared equal")
	}
	moreCall := b
	moreCall.Calls = append(slices.Clone(b.Calls), wakeTestCall("bg-2", "Grep"))
	if sameBlockData(b, moreCall) {
		t.Fatal("appended call compared equal")
	}
	changedText := b
	changedText.Notices = slices.Clone(b.Notices)
	changedText.Notices[0].Text = "second"
	if sameBlockData(b, changedText) {
		t.Fatal("changed notice text compared equal")
	}
	changedDetail := b
	changedDetail.Notices = slices.Clone(b.Notices)
	changedDetail.Notices[0].Summary = "Execute · Grep"
	if sameBlockData(b, changedDetail) {
		t.Fatal("changed wake detail compared equal")
	}

	// A wake without output or calls is static.
	static := wakeTestEntry("wake:static", 1000, []transcript.Notice{{
		ID: "n1", Kind: transcript.CommandEnded, Summary: "dev server",
	}}, nil).Blocks[0]
	if wakeHasDetail(static) {
		t.Fatal("a summary-only wake reported expandable detail")
	}

	// In-place block changes still make a new activity group unequal.
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		base,
	}
	g1 := activitySummaryRows(newViewForRows().cachedRows(entries, "", false))[0]
	key1 := activityTimelineKey(g1)
	base.Blocks[0].Notices = moreNotice.Notices
	g2 := activitySummaryRows(newViewForRows().cachedRows(entries, "", false))[0]
	if sameActivityGroup(g1, g2) {
		t.Fatal("in-place notice change compared equal")
	}
	if key2 := activityTimelineKey(g2); key1 == key2 {
		t.Fatal("in-place wake change kept the same timeline key")
	}
}

func TestWakeIncrementalRowsMatchFullCut(t *testing.T) {
	v := newViewForRows()
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 1500, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{
			doneCall("x1", "Execute", map[string]any{"command": "go test"}, false),
		}}}},
	}
	running := false
	check := func(what string) {
		t.Helper()
		got := v.cachedRows(entries, "", running)
		want := v.cutRows(&rowCache{}, entries, "", running)
		if len(got) != len(want) {
			t.Fatalf("%s: %d rows, fresh cut has %d\ngot:  %+v\nwant: %+v", what, len(got), len(want), got, want)
		}
		for i := range want {
			g, w := got[i], want[i]
			if g.kind != w.kind || g.key != w.key || g.e != w.e || g.block != w.block || g.call != w.call ||
				g.top != w.top || g.bottom != w.bottom || g.streaming != w.streaming || g.end != w.end ||
				!sameActivityGroup(g.activity, w.activity) || len(g.turn) != len(w.turn) ||
				len(g.turn) > 0 && (g.turn[0] != w.turn[0] || g.turn[len(g.turn)-1] != w.turn[len(w.turn)-1]) {
				t.Fatalf("%s row %d: %+v, fresh cut has %+v", what, i, g, w)
			}
		}
	}
	check("after tool")

	wake := wakeTestEntry("wake:bg", 2000, []transcript.Notice{{
		ID: "n1", Kind: transcript.ScriptNotified, Run: "bg", Text: "half done", Summary: "Execute",
	}}, nil)
	entries = append(slices.Clone(entries), wake)
	check("after wake")

	next := slices.Clone(entries)
	appended := *wake
	appended.Blocks = slices.Clone(wake.Blocks)
	appended.Blocks[0].Notices = append(slices.Clone(wake.Blocks[0].Notices), transcript.Notice{
		ID: "n2", Kind: transcript.ScriptEnded, Run: "bg", Status: "completed",
	})
	next[len(next)-1] = &appended
	entries = next
	check("after appended notice")

	next = slices.Clone(entries)
	withCall := *next[len(next)-1]
	withCall.Blocks = slices.Clone(withCall.Blocks)
	withCall.Blocks[0].Calls = append(slices.Clone(withCall.Blocks[0].Calls), wakeTestCall("bg-1", "Execute"))
	next[len(next)-1] = &withCall
	entries = next
	check("after appended call")

	next = append(slices.Clone(entries), &transcript.Entry{ID: "a2", CreatedAt: 3000, Blocks: []transcript.Block{
		{Kind: transcript.Thinking, ID: "a2:0", Text: "next"},
		{Kind: transcript.Tools, ID: "a2:1", Calls: []*transcript.ToolCall{doneCall("r1", "Read", map[string]any{"file_path": "/repo/a.go"}, false)}},
	}})
	entries = next
	check("after following tool")

	running = true
	check("running")
	running = false
	check("stopped")
}

package sessionview

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

func intPtr(v int) *int { return &v }

func bgTestCall(id, summary, command string, start, end float64, started bool) *transcript.ToolCall {
	c := &transcript.ToolCall{
		Use:       protocol.ToolUse{ID: id, Name: "Execute"},
		Input:     map[string]any{"summary": summary, "command": command, "fireAndForget": true},
		StartedAt: start,
		EndedAt:   end,
	}
	if started {
		ok := false
		raw, _ := json.Marshal("Background process started (PID: 42)\nCommand: " + command + "\nOutput: /tmp/" + id + ".out\nStatus: Running in background")
		c.Result = &protocol.ToolResult{IsError: &ok, Content: raw}
	}
	return c
}

func bgTestJob(id, summary string, start, end float64, done bool, code *int) transcript.Job {
	return transcript.Job{
		ID: id, Summary: summary, Command: "cmd " + id, StartedAt: start, EndedAt: end,
		Done: done, ExitCode: code,
	}
}

func newBgTestView(jobs []transcript.Job) *View {
	v := newViewForRows()
	v.jobsSig = ui.NewSignalFunc[[]transcript.Job](jobs, sameJobs)
	return v
}

func bgTestEntries(calls []*transcript.ToolCall, reply string) []*transcript.Entry {
	blocks := []transcript.Block{
		{Kind: transcript.Thinking, ID: "a1:0", Text: "plan", DurationMs: floatPtr(5), CreatedAt: 1500},
		{Kind: transcript.Tools, ID: "a1:1", Calls: calls, CreatedAt: 1600},
	}
	if reply != "" {
		blocks = append(blocks, transcript.Block{Kind: transcript.Text, ID: "a1:2", Text: reply, CreatedAt: 6000})
	}
	return []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 1500, Blocks: blocks},
	}
}

func assertSameRows(t *testing.T, got, want []transcriptRow) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("row count = %d, want %d: got %+v, want %+v", len(got), len(want), got, want)
	}
	for i := range got {
		g, w := got[i], want[i]
		if g.kind != w.kind || g.key != w.key || g.top != w.top || g.bottom != w.bottom ||
			g.streaming != w.streaming || g.end != w.end || !sameActivityGroup(g.activity, w.activity) {
			t.Fatalf("row %d differs:\n got %+v\nwant %+v", i, g, w)
		}
	}
}

func TestBackgroundCommandsFoldIntoOneThinkingState(t *testing.T) {
	bg1 := bgTestCall("bg1", "Start datacenter", "start-datacenter", 1500, 2000, true)
	normal := doneCall("n1", "Execute", map[string]any{"summary": "Echo", "command": "echo ok"}, false)
	normal.StartedAt, normal.EndedAt = 2000, 2500
	bg2 := bgTestCall("bg2", "Start Redis", "start-redis", 2600, 3000, true)
	bg3 := bgTestCall("bg3", "Restart datacenter", "restart-datacenter", 3100, 3500, true)
	bg4 := bgTestCall("bg4", "Start Vite", "start-vite", 3600, 4000, true)
	read := doneCall("r1", "Read", map[string]any{"file_path": "/repo/a.go"}, false)
	read.StartedAt, read.EndedAt = 4000, 4050
	bg5 := bgTestCall("bg5", "Start Vite again", "start-vite-2", 4100, 4500, true)
	bg6 := bgTestCall("bg6", "Start proxy", "start-proxy", 4500, 5000, true)
	entries := bgTestEntries([]*transcript.ToolCall{bg1, normal, bg2, bg3, bg4, read, bg5, bg6}, "All started.")
	jobs := []transcript.Job{
		bgTestJob("bg1", "Start datacenter", 1500, 0, false, nil),
		bgTestJob("bg2", "Start Redis", 2600, 3000, true, intPtr(1)),
		bgTestJob("bg3", "Restart datacenter", 3100, 3500, true, intPtr(143)),
		bgTestJob("bg4", "Start Vite", 3600, 4000, true, intPtr(0)),
		bgTestJob("bg5", "Start Vite again", 4100, 0, false, nil),
		bgTestJob("bg6", "Start proxy", 4500, 5000, true, intPtr(0)),
	}
	v := newBgTestView(jobs)
	rows := v.cachedRows(entries, "", false)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 {
		t.Fatalf("Thinking States = %d, want 1: %+v", len(groups), rows)
	}
	g := groups[0]
	if g.failed != 1 {
		t.Fatalf("failed = %d, want 1 (exit 1 only; 143 is not a failure)", g.failed)
	}
	if got := activityCompletedLabel(g); !strings.Contains(got, "1 failed") || strings.Contains(got, "2 failed") {
		t.Fatalf("header = %q, want one failed", got)
	}
	if g.counts.commands != 7 {
		t.Fatalf("commands = %d, want 7 (6 background + 1 normal)", g.counts.commands)
	}
	var bgSteps []thinkingStep
	for _, st := range g.steps {
		if st.background {
			bgSteps = append(bgSteps, st)
		}
	}
	if len(bgSteps) != 6 {
		t.Fatalf("background steps = %d, want 6: %+v", len(bgSteps), g.steps)
	}
	wantStatus := map[string]stepStatus{
		"bg1": stepRunningStatus, "bg2": stepFailedStatus, "bg3": stepDoneStatus,
		"bg4": stepDoneStatus, "bg5": stepRunningStatus, "bg6": stepDoneStatus,
	}
	for i := range bgSteps {
		st := &bgSteps[i]
		if st.status != wantStatus[st.jobID] {
			t.Errorf("%s status = %v, want %v", st.jobID, st.status, wantStatus[st.jobID])
		}
	}
	if got := activityStepLabel(&bgSteps[2]); got != l10n.L("Terminated") {
		t.Fatalf("143 step label = %q, want Terminated", got)
	}
	if !thinkingStepHighSignal(&bgSteps[0]) || !thinkingStepHighSignal(&bgSteps[1]) {
		t.Fatal("running and failed background steps must be high signal")
	}
	if thinkingStepHighSignal(&bgSteps[2]) {
		t.Fatal("terminated background step is not high signal")
	}
	if g.running || g.live {
		t.Fatalf("completed turn with running background jobs still reads live: running=%v live=%v", g.running, g.live)
	}
	// The running jobs live far beyond the turn's own work: their process
	// lifetime must not stretch the Thinking State's duration.
	if got := activityElapsedMs(g, time.UnixMilli(1_000_000_000)); got != activityDurationMs(g) || got > 10000 {
		t.Fatalf("elapsed = %v, duration = %v; background process time leaked into the header", got, activityDurationMs(g))
	}
}

func TestBackgroundExecuteIncrementalMatchesFullCutAndLateJobState(t *testing.T) {
	msgs := []protocol.FactoryDroidMessage{
		tailTestMessage(t, "u1", "", 1000, protocol.MessageRoleUser, map[string]any{"type": "text", "text": "start"}),
		tailTestMessage(t, "a1", "u1", 1500, protocol.MessageRoleAssistant, map[string]any{
			"type": "tool_use", "id": "bg1", "name": "Execute",
			"input": map[string]any{"summary": "Start datacenter", "command": "start-datacenter", "fireAndForget": true},
		}),
		tailTestMessage(t, "r1", "a1", 2000, protocol.MessageRoleTool, map[string]any{
			"type": "tool_result", "toolUseId": "bg1",
			"content": "Background process started (PID: 42)\nCommand: start-datacenter\nOutput: /tmp/bg1.out",
		}),
		tailTestMessage(t, "a2", "r1", 2500, protocol.MessageRoleAssistant, map[string]any{
			"type": "thinking", "thinking": "continue", "signature": "s", "durationMs": 1000,
		}),
		tailTestMessage(t, "a3", "a2", 3000, protocol.MessageRoleAssistant, map[string]any{
			"type": "tool_use", "id": "bg2", "name": "Execute",
			"input": map[string]any{"summary": "Start Vite", "command": "start-vite", "fireAndForget": true},
		}),
		tailTestMessage(t, "r2", "a3", 3500, protocol.MessageRoleTool, map[string]any{
			"type": "tool_result", "toolUseId": "bg2",
			"content": "Background process started (PID: 43)\nCommand: start-vite\nOutput: /tmp/bg2.out",
		}),
		tailTestMessage(t, "a4", "r2", 4000, protocol.MessageRoleAssistant, map[string]any{
			"type": "text", "text": "All started.",
		}),
	}
	var bl transcript.Builder
	running := []transcript.Job{
		bgTestJob("bg1", "Start datacenter", 1500, 0, false, nil),
		bgTestJob("bg2", "Start Vite", 3000, 0, false, nil),
	}
	v := newBgTestView(running)
	d := bl.BuildWithNoticesDelta(msgs, nil)
	rows := v.cachedRows(d.Entries, "", false)
	if groups := activitySummaryRows(rows); len(groups) != 1 || groups[0].failed != 0 {
		t.Fatalf("running jobs groups = %+v", groups)
	}
	fresh := newBgTestView(running).cutRows(&rowCache{}, d.Entries, "", false)
	assertSameRows(t, rows, fresh)

	// Job states arrive later (exit 1 and SIGTERM 143) without new visible
	// transcript entries: the cached rows must rebuild, not keep the old state.
	done := []transcript.Job{
		bgTestJob("bg1", "Start datacenter", 1500, 5000, true, intPtr(1)),
		bgTestJob("bg2", "Start Vite", 3000, 6000, true, intPtr(143)),
	}
	v.jobsChanged(v.setJobs(done))
	rows = v.cachedRows(d.Entries, "", false)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 || groups[0].failed != 1 {
		t.Fatalf("late job state left stale header: %+v", groups)
	}
	if got := activityCompletedLabel(groups[0]); !strings.Contains(got, "1 failed") {
		t.Fatalf("late header = %q, want 1 failed", got)
	}
	fresh = newBgTestView(done).cutRows(&rowCache{}, d.Entries, "", false)
	assertSameRows(t, rows, fresh)
}

func TestBackgroundWakeDoesNotDoubleCountFailure(t *testing.T) {
	bg := bgTestCall("bg1", "Build the app", "make all", 1500, 2000, true)
	failed := []transcript.Job{bgTestJob("bg1", "Build the app", 1500, 2500, true, intPtr(1))}
	wake := wakeTestEntry("wake:bg1", 3000, []transcript.Notice{{
		ID: "n1", Kind: transcript.CommandEnded, Run: "bg1", ExitCode: intPtr(1), Summary: "Build the app",
	}}, nil)

	// Same segment: the background step and its wake share one Thinking State.
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 1500, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{bg}}}},
		wake,
	}
	rows := newBgTestView(failed).cachedRows(entries, "", false)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 || groups[0].failed != 1 {
		t.Fatalf("same segment groups = %+v, want failed 1", groups)
	}
	var wakeStep *thinkingStep
	for i := range groups[0].steps {
		if groups[0].steps[i].kind == stepWake {
			wakeStep = &groups[0].steps[i]
		}
	}
	if wakeStep == nil || wakeStep.status != stepFailedStatus {
		t.Fatalf("wake step = %+v, want failed visual state", wakeStep)
	}

	// Wake in another segment, below the reply: only the background step's
	// Thinking State counts the failure.
	entries = []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 1500, Blocks: []transcript.Block{
			{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{bg}},
			{Kind: transcript.Text, ID: "a1:1", Text: "Running in the background."},
		}},
		wake,
		{ID: "a2", CreatedAt: 3500, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "a2:0", Text: "It failed."}}},
	}
	rows = newBgTestView(failed).cachedRows(entries, "", false)
	groups = activitySummaryRows(rows)
	if len(groups) != 2 {
		t.Fatalf("cross segment groups = %d, want 2: %+v", len(groups), groups)
	}
	totalFailed := 0
	for _, g := range groups {
		totalFailed += g.failed
	}
	if groups[0].failed != 1 || groups[1].failed != 0 || totalFailed != 1 {
		t.Fatalf("cross segment failed counts = %d/%d (total %d), want 1/0 (total 1)", groups[0].failed, groups[1].failed, totalFailed)
	}
	if got := activityCompletedLabel(groups[1]); strings.Contains(got, "failed") && strings.Contains(got, "1 failed") {
		t.Fatalf("wake segment header counts the failure again: %q", got)
	}
	var otherWake *thinkingStep
	for i := range groups[1].steps {
		if groups[1].steps[i].kind == stepWake {
			otherWake = &groups[1].steps[i]
		}
	}
	if otherWake == nil || otherWake.status != stepFailedStatus {
		t.Fatalf("cross segment wake step = %+v, want failed visual state", otherWake)
	}

	// A wake for a different failed command still counts when no background
	// step in the turn already counted it.
	other := wakeTestEntry("wake:other", 3000, []transcript.Notice{{
		ID: "n2", Kind: transcript.CommandEnded, Run: "other", ExitCode: intPtr(1), Summary: "Other command",
	}}, nil)
	rows = newBgTestView(failed).cachedRows([]*transcript.Entry{other}, "", false)
	if groups := activitySummaryRows(rows); len(groups) != 1 || groups[0].failed != 1 {
		t.Fatalf("unmatched failed wake groups = %+v, want failed 1", groups)
	}
}

func TestBackgroundStepPaginationKeepsRunningAndFailedSteps(t *testing.T) {
	calls := make([]*transcript.ToolCall, 60)
	jobs := make([]transcript.Job, 60)
	for i := range calls {
		id := "bg" + strconv.Itoa(i)
		calls[i] = bgTestCall(id, "Command "+id, "cmd "+id, float64(1500+i*10), float64(1500+i*10+5), true)
		code := 0
		jobs[i] = bgTestJob(id, "Command "+id, float64(1500+i*10), float64(1500+i*10+5), true, &code)
	}
	jobs[50] = bgTestJob("bg50", "Command bg50", 2000, 0, false, nil)
	jobs[51] = bgTestJob("bg51", "Command bg51", 2010, 2050, true, intPtr(1))
	rows := newBgTestView(jobs).cachedRows(bgTestEntries(calls, "done"), "", false)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 || len(groups[0].steps) != 61 {
		t.Fatalf("groups = %d steps = %d, want 1/61 (thinking + 60 commands)", len(groups), len(groups[0].steps))
	}
	steps := groups[0].steps
	at := map[string]int{}
	for i := range steps {
		if steps[i].background {
			at[steps[i].jobID] = i
		}
	}
	if at["bg50"] <= thinkingStepsDefault || at["bg51"] <= thinkingStepsDefault {
		t.Fatalf("running/failed background steps are within the first page: bg50=%d bg51=%d", at["bg50"], at["bg51"])
	}
	visible := visibleSteps(steps, thinkingStepsDefault)
	has := map[int]bool{}
	for _, idx := range visible {
		has[idx] = true
	}
	if !has[at["bg50"]] || !has[at["bg51"]] {
		t.Fatalf("running/failed background steps hidden: visible = %v", visible)
	}
	if has[at["bg52"]] || len(visible) != thinkingStepsDefault+2 {
		t.Fatalf("visible steps = %v, want first 50 plus running and failed", visible)
	}
}

func TestTerminated143IsNeutralAnd137StillFails(t *testing.T) {
	v := newBgTestView(nil)
	terminated := bgTestJob("t1", "Restart", 1000, 1000, true, intPtr(143))
	if !terminated.Terminated() || terminated.Failed() {
		t.Fatalf("143 job: terminated=%v failed=%v, want true/false", terminated.Terminated(), terminated.Failed())
	}
	if got := v.JobState(terminated); got != l10n.L("Terminated") {
		t.Fatalf("143 JobState = %q, want %q", got, l10n.L("Terminated"))
	}
	failed137 := bgTestJob("t2", "Crash", 1000, 1000, true, intPtr(137))
	if failed137.Terminated() || !failed137.Failed() {
		t.Fatalf("137 job: terminated=%v failed=%v, want false/true", failed137.Terminated(), failed137.Failed())
	}
	if got := v.JobState(failed137); got != l10n.L("Exited with code %d", 137) {
		t.Fatalf("137 JobState = %q", got)
	}
	ok := bgTestJob("t3", "Done", 1000, 1000, true, intPtr(0))
	if ok.Failed() || ok.Terminated() {
		t.Fatalf("exit 0 job: failed=%v terminated=%v", ok.Failed(), ok.Terminated())
	}

	wake143 := transcript.Block{Kind: transcript.Wake, Notices: []transcript.Notice{{Kind: transcript.CommandEnded, ExitCode: intPtr(143)}}}
	if label, _ := transcript.WakeLabel(wake143); label != l10n.L("Terminated") {
		t.Fatalf("143 wake label = %q, want Terminated", label)
	}
	if transcript.WakeFailed(wake143) {
		t.Fatal("143 wake counted as failed")
	}
	wake137 := transcript.Block{Kind: transcript.Wake, Notices: []transcript.Notice{{Kind: transcript.CommandEnded, ExitCode: intPtr(137)}}}
	if label, _ := transcript.WakeLabel(wake137); label != l10n.L("Background command exited with code %d", 137) {
		t.Fatalf("137 wake label = %q", label)
	}
	if !transcript.WakeFailed(wake137) {
		t.Fatal("137 wake is not failed")
	}

	bg143 := bgTestCall("bg143", "Restart", "restart", 1500, 2000, true)
	rows := newBgTestView([]transcript.Job{bgTestJob("bg143", "Restart", 1500, 2000, true, intPtr(143))}).cachedRows(bgTestEntries([]*transcript.ToolCall{bg143}, "ok"), "", false)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 || groups[0].failed != 0 {
		t.Fatalf("143 background step failed count = %+v", groups)
	}
	step := groups[0].steps[len(groups[0].steps)-1]
	if !step.background || step.status != stepDoneStatus || activityStepLabel(&step) != l10n.L("Terminated") {
		t.Fatalf("143 background step = %+v label %q", step, activityStepLabel(&step))
	}
	if got := activityCompletedLabel(groups[0]); strings.Contains(got, "failed") {
		t.Fatalf("143 turn header says failed: %q", got)
	}
	bg137 := bgTestCall("bg137", "Crash", "crash", 1500, 2000, true)
	rows = newBgTestView([]transcript.Job{bgTestJob("bg137", "Crash", 1500, 2000, true, intPtr(137))}).cachedRows(bgTestEntries([]*transcript.ToolCall{bg137}, "ok"), "", false)
	groups = activitySummaryRows(rows)
	if len(groups) != 1 || groups[0].failed != 1 {
		t.Fatalf("137 background step failed count = %+v", groups)
	}
	if got := activityCompletedLabel(groups[0]); !strings.Contains(got, "1 failed") {
		t.Fatalf("137 turn header = %q, want 1 failed", got)
	}
}

func TestScriptNestedBackgroundExecuteStateAndPagination(t *testing.T) {
	var nested []*transcript.ToolCall
	for i := range 5 {
		id := "n" + strconv.Itoa(i)
		c := doneCall(id, "Execute", map[string]any{"summary": "Command " + id, "command": "echo " + id}, false)
		c.StartedAt, c.EndedAt = float64(2000+i*10), float64(2000+i*10+5)
		nested = append(nested, c)
	}
	bgRunning := bgTestCall("bgRun", "Watch build", "watch-build", 2500, 2550, true)
	bgFailed := bgTestCall("bgFail", "Broken build", "make all", 2600, 2650, true)
	bgTerminated := bgTestCall("bgTerm", "Stopped build", "sleep 100", 2700, 2750, true)
	nested = append(nested, bgRunning, bgFailed, bgTerminated)
	script := scriptTestCall("s1", "await tools.Execute({});", nested, scriptCompletedContent("s1", "completed"))
	jobs := []transcript.Job{
		bgTestJob("bgRun", "Watch build", 2500, 0, false, nil),
		bgTestJob("bgFail", "Broken build", 2600, 3000, true, intPtr(1)),
		bgTestJob("bgTerm", "Stopped build", 2700, 3100, true, intPtr(143)),
	}
	v := newBgTestView(jobs)
	rows := v.cachedRows(bgTestEntries([]*transcript.ToolCall{script}, "done"), "", false)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 || groups[0].failed != 1 {
		t.Fatalf("nested background groups = %+v, want failed 1", groups)
	}
	g := groups[0]
	if g.running || g.live {
		t.Fatalf("nested running background job kept the turn live: running=%v live=%v", g.running, g.live)
	}
	var scriptStep *thinkingStep
	for i := range g.steps {
		if g.steps[i].kind == stepScript {
			scriptStep = &g.steps[i]
		}
	}
	if scriptStep == nil || !scriptStep.hasNestedFailure || scriptStep.status == stepRunningStatus {
		t.Fatalf("script step = %+v, want completed with nested failure", scriptStep)
	}
	stt := v.scriptActivity(script)
	if stt.failed != 1 || stt.running != 0 || stt.counts.commands != 8 {
		t.Fatalf("script activity = failed %d running %d commands %d, want 1/0/8", stt.failed, stt.running, stt.counts.commands)
	}
	calls, _ := v.scriptSubstepsFor(scriptStep)
	visible, hidden := v.scriptSubstepsPage(calls, 0)
	seen := map[string]bool{}
	for _, c := range visible {
		seen[c.Use.ID] = true
	}
	if !seen["bgRun"] || !seen["bgFail"] {
		t.Fatalf("nested running/failed background steps hidden: visible %v hidden %d", seen, hidden)
	}
	if seen["bgTerm"] {
		t.Fatalf("terminated nested background step should stay behind the page: %v", seen)
	}
	if !v.scriptSubstepBackgroundHighSignal(bgRunning) || !v.scriptSubstepBackgroundHighSignal(bgFailed) || v.scriptSubstepBackgroundHighSignal(bgTerminated) {
		t.Fatal("nested background high-signal states are wrong")
	}
	// Late job failure updates the cached Script activity without double counting.
	v.jobsChanged(v.setJobs([]transcript.Job{
		bgTestJob("bgRun", "Watch build", 2500, 3000, true, intPtr(0)),
		bgTestJob("bgFail", "Broken build", 2600, 3000, true, intPtr(1)),
		bgTestJob("bgTerm", "Stopped build", 2700, 3100, true, intPtr(143)),
	}))
	stt = v.scriptActivity(script)
	if stt.failed != 1 || stt.counts.commands != 8 {
		t.Fatalf("script activity after late job state = failed %d commands %d, want 1/8", stt.failed, stt.counts.commands)
	}
}

func TestHistoryReopenBackgroundFailureCountsOnce(t *testing.T) {
	ended := "<system-reminder>Background Execute command finished.\ntool_use_id: bg1\nsummary: Build the app\nexit_status: code 1\noutput_file: /tmp/bg1.out\noutput: boom</system-reminder>"
	msgs := []protocol.FactoryDroidMessage{
		tailTestMessage(t, "u1", "", 1000, protocol.MessageRoleUser, map[string]any{"type": "text", "text": "go"}),
		tailTestMessage(t, "a1", "u1", 1500, protocol.MessageRoleAssistant, map[string]any{
			"type": "tool_use", "id": "bg1", "name": "Execute",
			"input": map[string]any{"summary": "Build the app", "command": "make all", "fireAndForget": true},
		}),
		tailTestMessage(t, "r1", "a1", 2000, protocol.MessageRoleTool, map[string]any{
			"type": "tool_result", "toolUseId": "bg1",
			"content": "Background process started (PID: 42)\nCommand: make all\nOutput: /tmp/bg1.out",
		}),
		tailTestMessage(t, "a2", "r1", 2500, protocol.MessageRoleAssistant, map[string]any{
			"type": "text", "text": "Building in the background.",
		}),
	}
	completion := tailTestMessage(t, "execute-completion:bg1", "a2", 3000, protocol.MessageRoleUser,
		map[string]any{"type": "text", "text": ended})
	completion.Visibility = protocol.MessageVisibilityLLMOnly
	msgs = append(msgs, completion)

	jobs := transcript.Jobs(msgs)
	if len(jobs) != 1 || !jobs[0].Done || !jobs[0].Failed() || jobs[0].ExitCode == nil || *jobs[0].ExitCode != 1 {
		t.Fatalf("reopened jobs = %+v, want one failed background command", jobs)
	}
	var nr transcript.NoticeReader
	notices, _ := nr.ReadPrefix(msgs)
	var bl transcript.Builder
	d := bl.BuildWithNoticesDelta(msgs, notices)
	rows := newBgTestView(jobs).cachedRows(d.Entries, "", false)
	groups := activitySummaryRows(rows)
	if len(groups) != 2 {
		t.Fatalf("reopened Thinking States = %d, want 2 (process, then wake segment): %+v", len(groups), rows)
	}
	total := 0
	for _, g := range groups {
		total += g.failed
	}
	if groups[0].failed != 1 || groups[1].failed != 0 || total != 1 {
		t.Fatalf("reopened failed counts = %d/%d total %d, want 1/0 total 1", groups[0].failed, groups[1].failed, total)
	}
	if got := activityCompletedLabel(groups[0]); !strings.Contains(got, "1 failed") {
		t.Fatalf("reopened header = %q, want 1 failed", got)
	}
}

func TestBackgroundWakeInLaterTurnCountsOnce(t *testing.T) {
	bg := bgTestCall("bg1", "Build the app", "make all", 1500, 2000, true)
	failed := []transcript.Job{bgTestJob("bg1", "Build the app", 1500, 2500, true, intPtr(1))}
	wake := wakeTestEntry("wake:bg1", 4000, []transcript.Notice{{
		ID: "n1", Kind: transcript.CommandEnded, Run: "bg1", ExitCode: intPtr(1), Summary: "Build the app",
	}}, nil)
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 1500, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{bg}}}},
		{ID: "u2", User: true, CreatedAt: 3000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u2:0", Text: "next"}}},
		wake,
	}
	v := newBgTestView(failed)
	rows := v.cachedRows(entries, "", false)
	groups := activitySummaryRows(rows)
	if len(groups) != 2 || groups[0].failed != 1 || groups[1].failed != 0 {
		t.Fatalf("later turn groups failed = %+v, want 1/0", groups)
	}
	// Incremental cut with the wake appended to an already folded session
	// seeds the earlier failed background step and still dedups it.
	v2 := newBgTestView(failed)
	rc := &rowCache{}
	_ = v2.cutRows(rc, entries[:2], "", false)
	rows, _, _, _ = v2.cutRowsIncremental(rc, entries, len(entries)-1, true, "", false)
	groups = activitySummaryRows(rows)
	if len(groups) != 2 || groups[0].failed != 1 || groups[1].failed != 0 {
		t.Fatalf("incremental later turn groups failed = %+v, want 1/0", groups)
	}
}

func TestWakeCountsEachFailedCommandNoticeOnce(t *testing.T) {
	bg1 := bgTestCall("bg1", "Build the app", "make all", 1500, 2000, true)
	jobs := []transcript.Job{bgTestJob("bg1", "Build the app", 1500, 2500, true, intPtr(1))}
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 1500, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:0", Calls: []*transcript.ToolCall{bg1}}}},
		wakeTestEntry("wake:multi", 3000, []transcript.Notice{
			{ID: "n2", Kind: transcript.CommandEnded, Run: "bg2", ExitCode: intPtr(1), Summary: "Other command"},
			{ID: "n1", Kind: transcript.CommandEnded, Run: "bg1", ExitCode: intPtr(1), Summary: "Build the app"},
			{ID: "n3", Kind: transcript.CommandEnded, Run: "bg3", ExitCode: intPtr(143), Summary: "Stopped command"},
		}, nil),
	}
	rows := newBgTestView(jobs).cachedRows(entries, "", false)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 || groups[0].failed != 2 {
		t.Fatalf("multi-notice wake groups = %+v, want failed 2 (bg1 step + bg2 notice, 143 ignored)", groups)
	}
	// Only the bg1 notice is covered by the visible background step; the
	// other failed command notice still counts once.
	rows = newBgTestView(jobs).cachedRows(entries[:2], "", false)
	if groups := activitySummaryRows(rows); len(groups) != 1 || groups[0].failed != 1 {
		t.Fatalf("background step failed count = %+v, want 1", groups)
	}
	covered := wakeTestEntry("wake:covered", 3000, []transcript.Notice{
		{ID: "n1", Kind: transcript.CommandEnded, Run: "bg1", ExitCode: intPtr(1), Summary: "Build the app"},
	}, nil)
	rows = newBgTestView(jobs).cachedRows(append(entries[:2:2], covered), "", false)
	if groups := activitySummaryRows(rows); len(groups) != 1 || groups[0].failed != 1 {
		t.Fatalf("covered wake count = %+v, want failed 1", groups)
	}
}

func TestBackgroundStartPendingShowsRunningUntilJobRecordArrives(t *testing.T) {
	call := bgTestCall("bg1", "Start service", "start-service", 1500, 2000, true)
	entries := bgTestEntries([]*transcript.ToolCall{call}, "done")
	v := newBgTestView(nil)
	rows := v.cachedRows(entries, "", false)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 {
		t.Fatalf("groups = %+v", groups)
	}
	find := func(g *activityGroup) *thinkingStep {
		for i := range g.steps {
			if g.steps[i].background {
				return &g.steps[i]
			}
		}
		return nil
	}
	step := find(groups[0])
	if step == nil || step.status != stepRunningStatus || !step.jobPending || !thinkingStepHighSignal(step) {
		t.Fatalf("pending start step = %+v, want running and high signal", step)
	}
	if got := backgroundStepFallbackMark(call, step.jobPending); got != 0 {
		t.Fatalf("pending start fallback mark = %d, want running (0), not success", got)
	}

	// The job record arrives running: the step keeps running without the
	// pending fallback.
	v.jobsChanged(v.setJobs([]transcript.Job{bgTestJob("bg1", "Start service", 1500, 0, false, nil)}))
	rows = v.cachedRows(entries, "", false)
	step = find(activitySummaryRows(rows)[0])
	if step == nil || step.status != stepRunningStatus || step.jobPending || !step.hasJob {
		t.Fatalf("running job step = %+v", step)
	}

	// Jobs have been read and the record is absent (a reopened history whose
	// record never appears): do not stay running forever.
	v.jobs.byID = map[string]int{}
	v.jobsChanged(v.setJobs(nil))
	rows = v.cachedRows(entries, "", false)
	step = find(activitySummaryRows(rows)[0])
	if step == nil || step.status == stepRunningStatus || step.jobPending || thinkingStepHighSignal(step) {
		t.Fatalf("missing history job step = %+v, want done and not high signal", step)
	}

	// A failed start keeps its failed state, not running.
	isErr := true
	failedCall := bgTestCall("bgFail", "Bad start", "bad", 1500, 2000, false)
	failedCall.Result = &protocol.ToolResult{IsError: &isErr, Content: json.RawMessage(`"permission denied"`)}
	rows = newBgTestView(nil).cachedRows(bgTestEntries([]*transcript.ToolCall{failedCall}, "done"), "", false)
	step = find(activitySummaryRows(rows)[0])
	if step == nil || step.status != stepFailedStatus || step.jobPending {
		t.Fatalf("failed start step = %+v, want failed", step)
	}

	// A rejected or cancelled start that finished without a start result
	// keeps its done state, not running.
	rejected := bgTestCall("bgReject", "Rejected start", "reject", 1500, 2000, false)
	ok := false
	rejected.Result = &protocol.ToolResult{IsError: &ok, Content: json.RawMessage(`"cancelled"`)}
	rows = newBgTestView(nil).cachedRows(bgTestEntries([]*transcript.ToolCall{rejected}, "done"), "", false)
	step = find(activitySummaryRows(rows)[0])
	if step == nil || step.status != stepDoneStatus || step.jobPending || thinkingStepHighSignal(step) {
		t.Fatalf("rejected start step = %+v, want original done state", step)
	}
}

func TestScriptNestedBackgroundStartPendingStaysHighSignal(t *testing.T) {
	var nested []*transcript.ToolCall
	for i := range 4 {
		id := "n" + strconv.Itoa(i)
		c := doneCall(id, "Execute", map[string]any{"summary": "Command " + id, "command": "echo " + id}, false)
		c.StartedAt, c.EndedAt = float64(2000+i*10), float64(2000+i*10+5)
		nested = append(nested, c)
	}
	bg := bgTestCall("bgPend", "Start service", "start-service", 2500, 2550, true)
	nested = append(nested, bg)
	script := scriptTestCall("s1", "await tools.Execute({});", nested, scriptCompletedContent("s1", "completed"))
	v := newBgTestView(nil)
	rows := v.cachedRows(bgTestEntries([]*transcript.ToolCall{script}, "done"), "", false)
	groups := activitySummaryRows(rows)
	var scriptStep *thinkingStep
	for i := range groups[0].steps {
		if groups[0].steps[i].kind == stepScript {
			scriptStep = &groups[0].steps[i]
		}
	}
	if scriptStep == nil {
		t.Fatalf("script step missing: %+v", groups[0].steps)
	}
	calls, _ := v.scriptSubstepsFor(scriptStep)
	visible, _ := v.scriptSubstepsPage(calls, 0)
	seen := map[string]bool{}
	for _, c := range visible {
		seen[c.Use.ID] = true
	}
	if !seen["bgPend"] {
		t.Fatalf("pending nested background step hidden behind +N more: %v", seen)
	}
	if !v.scriptSubstepBackgroundHighSignal(bg) {
		t.Fatal("pending nested background step is not high signal")
	}
	failed, running, terminated := v.scriptSubstepState(bg)
	if failed || !running || terminated {
		t.Fatalf("pending nested background state = failed %v running %v terminated %v, want running", failed, running, terminated)
	}

	// Once jobs have been read and the record is absent, the nested step
	// falls back to its original done state and can page normally.
	v.jobs.byID = map[string]int{}
	if v.scriptSubstepBackgroundHighSignal(bg) {
		t.Fatal("missing history nested job stayed high signal")
	}
	failed, running, terminated = v.scriptSubstepState(bg)
	if failed || running || terminated {
		t.Fatalf("missing history nested background state = failed %v running %v terminated %v, want done", failed, running, terminated)
	}
}

func TestOnlyCommandToolsRecognizeBackgroundStart(t *testing.T) {
	ok := false
	raw, _ := json.Marshal("Background process started (PID: 1)\nCommand: x")
	read := &transcript.ToolCall{
		Use:    protocol.ToolUse{ID: "r1", Name: "Read"},
		Input:  map[string]any{"file_path": "/repo/a.go"},
		Result: &protocol.ToolResult{IsError: &ok, Content: raw},
	}
	v := newBgTestView([]transcript.Job{{ID: "r1", Summary: "x"}})
	if isBackgroundExecuteCall(read) || v.isBackgroundExecute(read) {
		t.Fatal("a non-command tool was recognized as a background Execute")
	}
	rows := v.cachedRows(bgTestEntries([]*transcript.ToolCall{read}, "done"), "", false)
	groups := activitySummaryRows(rows)
	for i := range groups[0].steps {
		if groups[0].steps[i].background {
			t.Fatalf("Read became a background step: %+v", groups[0].steps[i])
		}
	}
	if groups[0].counts.reads != 1 {
		t.Fatalf("Read counts = %+v", groups[0].counts)
	}
}

func TestOnlyExit143OverridesStatusFailure(t *testing.T) {
	v := newBgTestView(nil)
	cases := []struct {
		code       *int
		status     string
		failed     bool
		terminated bool
		state      string
	}{
		{intPtr(0), "failed", true, false, l10n.L("Failed")},
		{intPtr(0), "cancelled", true, false, l10n.L("Cancelled")},
		{intPtr(143), "failed", false, true, l10n.L("Terminated")},
		{intPtr(143), "cancelled", false, true, l10n.L("Terminated")},
		{intPtr(137), "cancelled", true, false, l10n.L("Exited with code %d", 137)},
		{nil, "failed", true, false, l10n.L("Failed")},
	}
	for _, c := range cases {
		j := transcript.Job{Done: true, ExitCode: c.code, Status: c.status}
		if j.Failed() != c.failed || j.Terminated() != c.terminated || v.JobState(j) != c.state {
			t.Errorf("job code=%v status=%q: failed=%v terminated=%v state=%q, want %v/%v/%q",
				c.code, c.status, j.Failed(), j.Terminated(), v.JobState(j), c.failed, c.terminated, c.state)
		}
	}
	wake := func(code *int, status string) transcript.Block {
		return transcript.Block{Kind: transcript.Wake, Notices: []transcript.Notice{{Kind: transcript.CommandEnded, ExitCode: code, Status: status}}}
	}
	if !transcript.WakeFailed(wake(intPtr(0), "failed")) {
		t.Fatal("exit 0 + status failed must stay failed")
	}
	if label, _ := transcript.WakeLabel(wake(intPtr(0), "failed")); label != l10n.L("Background command finished") {
		t.Fatalf("exit 0 + failed wake label = %q, want main behavior", label)
	}
	if transcript.WakeFailed(wake(intPtr(143), "failed")) {
		t.Fatal("143 + status failed must stay terminated, not failed")
	}
	if label, _ := transcript.WakeLabel(wake(intPtr(143), "failed")); label != l10n.L("Terminated") {
		t.Fatalf("143 wake label = %q, want Terminated", label)
	}
}

func TestSpacingAfterSummaryMatchesBodyNoticeAndStandaloneRow(t *testing.T) {
	bodyEntries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 1500, Blocks: []transcript.Block{
			{Kind: transcript.Thinking, ID: "a1:0", Text: "plan"},
			{Kind: transcript.Text, ID: "a1:1", Text: "Working on it."},
		}},
	}
	rows := newViewForRows().cachedRows(bodyEntries, "", false)
	if rows[1].kind != rowActivitySummary || rows[2].kind != rowBlock || rows[1].top != 8 || rows[2].top != 6 {
		t.Fatalf("body spacing = %+v, want summary top 8 and body top 6", rows)
	}
	bodyTop := rows[2].top

	noticeEntries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 1500, Blocks: []transcript.Block{
			{Kind: transcript.Thinking, ID: "a1:0", Text: "plan"},
			{Kind: transcript.Text, ID: "a1:1", Text: "Model changed", Notice: true},
		}},
	}
	rows = newViewForRows().cachedRows(noticeEntries, "", false)
	if rows[1].kind != rowActivitySummary || rows[2].kind != rowBlock || rows[2].top != bodyTop {
		t.Fatalf("notice spacing = %+v, want notice top %v", rows, bodyTop)
	}

	task := doneCall("task1", "Task", map[string]any{"description": "delegate"}, false)
	cardEntries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 1500, Blocks: []transcript.Block{
			{Kind: transcript.Thinking, ID: "a1:0", Text: "plan"},
			{Kind: transcript.Subagent, ID: "a1:1", Call: task},
		}},
	}
	rows = newViewForRows().cachedRows(cardEntries, "", false)
	if rows[1].kind != rowActivitySummary || rows[2].kind != rowBlock || rows[2].top != bodyTop {
		t.Fatalf("standalone card spacing = %+v, want top %v", rows, bodyTop)
	}
}

func TestBackgroundStepUIExpandsWithJobStateOutputAndKeyboard(t *testing.T) {
	out := filepath.Join(t.TempDir(), "droid-bg.out")
	if err := os.WriteFile(out, []byte("building\nstep 2 of 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	started := "Background process started (PID: " + strconv.Itoa(os.Getpid()) + ")\nCommand: scripts/release.sh 1.59.0\nOutput: " + out + "\nStatus: Running in background"
	sc := thinkingScenario(
		fakedaemon.Message{Role: "user", Text: "Ship it"},
		fakedaemon.Message{Role: "assistant", Content: []map[string]any{
			{"type": "thinking", "thinking": "Start the release.", "signature": "s1", "durationMs": 1200},
			{"type": "tool_use", "id": "toolu_bg", "name": "Execute", "input": map[string]any{
				"summary": "Release Droi 1.59.0", "command": "scripts/release.sh 1.59.0", "fireAndForget": true,
			}},
		}},
		fakedaemon.Message{Role: "tool", Content: []map[string]any{
			{"type": "tool_result", "toolUseId": "toolu_bg", "content": started},
		}},
		fakedaemon.Message{Role: "assistant", Text: "The release runs in the background."},
	)
	h := newHarnessWithEnv(t, sc, func(env *Env) {
		env.Local = func() bool { return true }
	})
	h.until("the background step folded into the turn", func() bool {
		return h.hasText("The release runs in the background.") && !h.hasText("Steps")
	})
	if h.hasText("Running in background") {
		t.Fatalf("collapsed Thinking State exposed the background step: %q", h.tt.Texts())
	}
	// The turn is over while the job still runs: the header's time must not
	// keep counting the process's life.
	header := ""
	for _, text := range h.tt.Texts() {
		if strings.Contains(text, "Ran 1 command") || text == "Completed" {
			header = text
			break
		}
	}
	if header == "" {
		t.Fatalf("no completed Thinking State header: %q", h.tt.Texts())
	}
	h.tt.Advance(5 * time.Second)
	h.frame()
	after := ""
	for _, text := range h.tt.Texts() {
		if strings.Contains(text, "Ran 1 command") || text == "Completed" {
			after = text
			break
		}
	}
	if after != header {
		t.Fatalf("completed header changed while the background job ran: %q -> %q", header, after)
	}

	// Open the Thinking State and the background step from the keyboard.
	if err := h.tt.Focus(header); err != nil {
		t.Fatalf("focus Thinking State %q: %v", header, err)
	}
	h.tt.Key(0, ui.KeyEnter)
	h.until("the expanded timeline", func() bool {
		return h.hasText("Steps") && h.hasText("Running in background · ")
	})
	trigger := "Execute: Release Droi 1.59.0"
	if err := h.tt.Focus(trigger); err != nil {
		t.Fatalf("focus background step %q: %v; texts %q", trigger, err, h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEnter)
	h.until("the background step detail", func() bool {
		return h.hasText("step 2 of 3")
	})
}

// A background Execute that is still running when the turn ends stays a
// running step, never keeps the turn's header live, and still shows in the
// top background tasks entry.
func TestBackgroundCommandRunningAfterTurnEndsStaysStep(t *testing.T) {
	started := "Background process started (PID: " + strconv.Itoa(os.Getpid()) + ")\nCommand: sleep 100\nOutput: /tmp/sleep.out\nStatus: Running in background"
	sc := thinkingScenario(
		fakedaemon.Message{Role: "user", Text: "Start it"},
		fakedaemon.Message{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "toolu_bg", "name": "Execute", "input": map[string]any{
				"summary": "Sleep", "command": "sleep 100", "fireAndForget": true,
			}},
		}},
		fakedaemon.Message{Role: "tool", Content: []map[string]any{
			{"type": "tool_result", "toolUseId": "toolu_bg", "content": started},
		}},
		fakedaemon.Message{Role: "assistant", Text: "Sleeping in the background."},
	)
	h := newHarness(t, sc)
	h.until("the completed turn", func() bool {
		return h.hasText("Sleeping in the background.") && h.hasText("Ran 1 command")
	})
	if h.hasText("Running in background") || h.hasText("Steps") {
		t.Fatalf("running background step leaked into the collapsed row: %q", h.tt.Texts())
	}
	// Expanding shows the step's live state, while the turn header stays done.
	h.clickPrefix("Ran 1 command")
	h.until("the running step", func() bool {
		return h.hasText("Steps") && h.hasText("Running in background · ")
	})
}

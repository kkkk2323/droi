package sessionview

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

func withLanguage(t *testing.T, pick, system string) {
	t.Helper()
	before := l10n.Code()
	l10n.Set(pick, system)
	t.Cleanup(func() {
		if before == l10n.Chinese {
			l10n.Set("zh-Hans", "zh-CN")
		} else {
			l10n.Set("en", "en-US")
		}
	})
}

func scriptResultCall(id, name string, input map[string]any, text string, isErr bool) *transcript.ToolCall {
	c := doneCall(id, name, input, isErr)
	raw, _ := json.Marshal([]map[string]any{{"type": "text", "text": text}})
	c.Result.Content = raw
	return c
}

func TestScriptParentSemanticLabels(t *testing.T) {
	withLanguage(t, "en", "en-US")
	done := func(c activityCounts) string {
		return activityStepDoneLabel(&thinkingStep{kind: stepScript, counts: c})
	}
	cases := []struct {
		name string
		c    activityCounts
		want string
	}{
		{"edit 1", activityCounts{edits: 1}, "Edited 1 file"},
		{"edit 2", activityCounts{edits: 2}, "Edited 2 files"},
		{"create 1", activityCounts{creates: 1}, "Created 1 file"},
		{"create 2", activityCounts{creates: 2}, "Created 2 files"},
		{"change 2", activityCounts{edits: 1, creates: 1}, "Changed 2 files"},
		{"change 3", activityCounts{edits: 2, creates: 1}, "Changed 3 files"},
		{"command 1", activityCounts{commands: 1}, "Ran 1 command"},
		{"command 2", activityCounts{commands: 2}, "Ran 2 commands"},
		{"read 1", activityCounts{reads: 1}, "Read 1 file"},
		{"read 3", activityCounts{reads: 3}, "Read 3 files"},
		{"search 2", activityCounts{searches: 2}, "Searched 2 times"},
		{"lookup 2", activityCounts{lookups: 2}, "Looked up 2 times"},
		{"other 2", activityCounts{other: 2}, "Ran 2 tools"},
		{"task 2", activityCounts{updatedTasks: 2}, "Updated 2 tasks"},
		{"mixed change and commands", activityCounts{edits: 1, creates: 1, commands: 2}, "Changed 2 files, ran 2 commands"},
		{"mixed commands and reads", activityCounts{commands: 2, reads: 5}, "Ran 2 commands, read 5 files"},
		{"mixed reads searches lookups", activityCounts{reads: 2, searches: 3, lookups: 1, other: 1}, "Read 2 files, searched 3 times"},
		{"pure script", activityCounts{}, "Ran script"},
	}
	for _, c := range cases {
		got := done(c.c)
		if got != c.want {
			t.Errorf("%s = %q, want %q", c.name, got, c.want)
		}
		if strings.Contains(got, "Script") || strings.Contains(got, " · ") {
			t.Errorf("%s leaks tool wording: %q", c.name, got)
		}
	}
	if got := activityFallbackPhrase(&activityGroup{steps: []thinkingStep{{kind: stepScript}}}); got != "Ran script" {
		t.Errorf("pure script fallback = %q, want Ran script", got)
	}
	if got := activityStepRunningLabel(&thinkingStep{kind: stepScript}); got != "Running script" {
		t.Errorf("running = %q, want Running script", got)
	}
	if main, mono := activityCurrentText(activityCurrent{kind: curScript, comment: "// Read"}); main != "Running script" || mono != "// Read" {
		t.Errorf("curScript current = (%q, %q), want (Running script, // Read)", main, mono)
	}
	if got := activityStepFailedLabel(&thinkingStep{kind: stepScript}); got != "Failed to run script" {
		t.Errorf("failed fallback = %q, want Failed to run script", got)
	}
	if got := activityStepFailedLabel(&thinkingStep{kind: stepScript, counts: activityCounts{commands: 1}}); got != "Ran 1 command" {
		t.Errorf("failed with counts = %q, want Ran 1 command", got)
	}

	withLanguage(t, "zh-Hans", "zh-CN")
	zhCases := []struct {
		name string
		c    activityCounts
		want string
	}{
		{"edit", activityCounts{edits: 1}, "编辑 1 个文件"},
		{"create", activityCounts{creates: 1}, "新建 1 个文件"},
		{"change", activityCounts{edits: 1, creates: 1}, "修改 2 个文件"},
		{"commands", activityCounts{commands: 2}, "运行 2 条命令"},
		{"mixed", activityCounts{edits: 1, creates: 1, commands: 2}, "修改 2 个文件，运行 2 条命令"},
		{"mixed command read", activityCounts{commands: 1, reads: 2}, "运行 1 条命令，读取 2 个文件"},
		{"mixed read search", activityCounts{reads: 2, searches: 3}, "读取 2 个文件，搜索 3 次"},
		{"pure script", activityCounts{}, "运行脚本"},
	}
	for _, c := range zhCases {
		got := done(c.c)
		if got != c.want {
			t.Errorf("zh %s = %q, want %q", c.name, got, c.want)
		}
		if strings.Contains(got, "Script") || strings.Contains(got, " · ") {
			t.Errorf("zh %s leaks tool wording: %q", c.name, got)
		}
	}
	if got := activityStepRunningLabel(&thinkingStep{kind: stepScript}); got != "正在运行脚本" {
		t.Errorf("zh running = %q, want 正在运行脚本", got)
	}
	if got := activityStepFailedLabel(&thinkingStep{kind: stepScript}); got != "脚本运行失败" {
		t.Errorf("zh failed fallback = %q, want 脚本运行失败", got)
	}
	if got := activityFallbackPhrase(&activityGroup{steps: []thinkingStep{{kind: stepScript}}}); got != "运行脚本" {
		t.Errorf("zh pure script fallback = %q, want 运行脚本", got)
	}
	if got := scriptMoreCommandsLabel(2); got != "+2 条命令" {
		t.Errorf("zh more commands = %q, want +2 条命令", got)
	}
	withLanguage(t, "en", "en-US")
	if got := scriptMoreCommandsLabel(2); got != "+2 more" {
		t.Errorf("en more commands = %q, want +2 more", got)
	}
}

func TestScriptSubstepTextAndExitCode(t *testing.T) {
	withLanguage(t, "en", "en-US")
	cmd := func(summary, command string) *transcript.ToolCall {
		input := map[string]any{"command": command}
		if summary != "" {
			input["summary"] = summary
		}
		return doneCall("c", "Execute", input, false)
	}
	if got := scriptSubstepTextOf(cmd("Run tests", "go test ./...")); got.main != "Run tests" || got.mono != "go test ./..." || got.mainMono || got.accessible != "Run tests go test ./..." {
		t.Errorf("summary+command = %+v", got)
	}
	if got := scriptSubstepTextOf(cmd("go test ./...", "go test ./...")); got.main != "go test ./..." || got.mono != "" || !got.mainMono {
		t.Errorf("summary==command = %+v", got)
	}
	if got := scriptSubstepTextOf(cmd("", "gofmt -l .")); got.main != "gofmt -l ." || got.mono != "" || !got.mainMono {
		t.Errorf("command only = %+v", got)
	}
	if got := scriptSubstepTextOf(cmd("Only summary", "")); got.main != "Only summary" || got.mono != "" || got.mainMono {
		t.Errorf("summary only = %+v", got)
	}

	failedRead := scriptResultCall("r1", "Read", map[string]any{"file_path": "/repo/a.go"}, "permission denied\nmore detail", true)
	if got := scriptSubstepTextOf(failedRead); got.main != "Reading a.go" || got.mono != "permission denied" || got.accessible != "Reading a.go permission denied" {
		t.Errorf("failed Read = %+v", got)
	}

	exitCases := []struct {
		text string
		want int
		ok   bool
	}{
		{"ok\n\n[Process exited with code 0]", 0, false},
		{"fail\n\n[Process exited with code 2]", 2, true},
		{"FAIL: test (exit status 1)", 1, true},
		{"Process exited with code -3", -3, true},
		{"{\"exitCode\":4}", 4, true},
		{"{\"exit_code\":5}", 5, true},
		{"failed without a code", 0, false},
	}
	for _, c := range exitCases {
		call := scriptResultCall("x", "Execute", map[string]any{"command": "cmd"}, c.text, c.want != 0)
		got, ok := scriptSubstepExitCode(call)
		if got != c.want || ok != c.ok {
			t.Errorf("exit code of %q = (%d, %v), want (%d, %v)", c.text, got, ok, c.want, c.ok)
		}
	}
	if out := scriptSubstepOutput(scriptResultCall("x", "Execute", nil, "line one\nline two\n\n[Process exited with code 1]", true)); out != "line one\nline two" {
		t.Errorf("output = %q", out)
	}
	if out := scriptSubstepOutput(scriptResultCall("x", "Execute", nil, "[Process exited with code 0]", false)); out != "" {
		t.Errorf("status-only output = %q, want empty", out)
	}

	done := doneCall("d", "Execute", map[string]any{"command": "cmd"}, false)
	done.StartedAt, done.EndedAt = 1000, 1890
	if got := scriptSubstepDurationMs(done, time.UnixMilli(9000)); got != 890 {
		t.Errorf("done duration = %v, want 890", got)
	}
	running := &transcript.ToolCall{Use: protocol.ToolUse{ID: "r", Name: "Execute"}, Input: map[string]any{"command": "cmd"}, StartedAt: 1000}
	if got := scriptSubstepDurationMs(running, time.UnixMilli(1500)); got != 500 {
		t.Errorf("running duration = %v, want 500", got)
	}
	if got := scriptSubstepDurationMs(&transcript.ToolCall{}, time.UnixMilli(1500)); got != 0 {
		t.Errorf("zero duration = %v, want 0", got)
	}
}

func TestVisibleScriptSubstepsKeepsHighSignal(t *testing.T) {
	calls := []*transcript.ToolCall{
		doneCall("c1", "Execute", map[string]any{"command": "one"}, false),
		doneCall("c2", "Execute", map[string]any{"command": "two"}, false),
		doneCall("c3", "Execute", map[string]any{"command": "three"}, false),
		doneCall("c4", "Execute", map[string]any{"command": "four"}, true),
		doneCall("c5", "Execute", map[string]any{"command": "five"}, false),
		{Use: protocol.ToolUse{ID: "c6", Name: "Execute"}, Input: map[string]any{"command": "six"}},
	}
	shown, hidden := visibleScriptSubsteps(calls, 0)
	if len(shown) != 5 || hidden != 1 {
		t.Fatalf("page 0 shown=%d hidden=%d, want 5 shown and 1 hidden", len(shown), hidden)
	}
	ids := make([]string, len(shown))
	for i, c := range shown {
		ids[i] = c.Use.ID
	}
	if strings.Join(ids, ",") != "c1,c2,c3,c4,c6" {
		t.Fatalf("page 0 shown = %v, want first 3 + failed + running", ids)
	}
	shown, hidden = visibleScriptSubsteps(calls, 1)
	if len(shown) != 6 || hidden != 0 {
		t.Fatalf("page 1 shown=%d hidden=%d, want all 6", len(shown), hidden)
	}
}

func TestScriptSubstepsCacheUpdatesRelevantCallsOnly(t *testing.T) {
	v := newViewForRows()
	script := scriptTestCall("s1", "// x", nil, scriptCompletedContent("s1", "completed"))
	step := &thinkingStep{id: "step", kind: stepScript, call: script}
	read1 := doneCall("r1", "Read", map[string]any{"file_path": "/a.go"}, false)
	read2 := doneCall("r2", "Read", map[string]any{"file_path": "/b.go"}, false)
	script.Nested = []*transcript.ToolCall{read1, read2}
	_, version := v.scriptSubstepsFor(step)
	if calls, _ := v.scriptSubstepsFor(step); len(calls) != 0 {
		t.Fatalf("reads are not substeps: %+v", calls)
	}
	// A replaced read that is still not relevant keeps the version.
	read1b := doneCall("r1", "Read", map[string]any{"file_path": "/a.go"}, false)
	script.Nested[0] = read1b
	if _, next := v.scriptSubstepsFor(step); next != version {
		t.Fatalf("irrelevant read update bumped version: %d -> %d", version, next)
	}
	// Appending a command adds it and bumps the version.
	cmd1 := doneCall("c1", "Execute", map[string]any{"command": "go test"}, false)
	script.Nested = append(script.Nested, cmd1)
	calls, version2 := v.scriptSubstepsFor(step)
	if len(calls) != 1 || calls[0] != cmd1 || version2 == version {
		t.Fatalf("after command: calls=%v version %d -> %d", calls, version, version2)
	}
	// A failed read appears in nested order before the command.
	failedRead := scriptResultCall("r3", "Read", map[string]any{"file_path": "/c.go"}, "denied", true)
	script.Nested = []*transcript.ToolCall{read1b, read2, failedRead, cmd1}
	calls, version3 := v.scriptSubstepsFor(step)
	if len(calls) != 2 || calls[0] != failedRead || calls[1] != cmd1 || version3 == version2 {
		t.Fatalf("after failed read: calls=%v version %d -> %d", calls, version2, version3)
	}
	// Replacing the command with a failed version keeps one row and bumps.
	cmd1Failed := doneCall("c1", "Execute", map[string]any{"command": "go test"}, true)
	script.Nested[3] = cmd1Failed
	calls, version4 := v.scriptSubstepsFor(step)
	if len(calls) != 2 || calls[1] != cmd1Failed || version4 == version3 {
		t.Fatalf("after failed command: calls=%v version %d -> %d", calls, version3, version4)
	}
	// Truncating the nested list rebuilds and drops the removed rows.
	script.Nested = []*transcript.ToolCall{read1b}
	calls, _ = v.scriptSubstepsFor(step)
	if len(calls) != 0 {
		t.Fatalf("after truncation calls = %v, want none", calls)
	}
}

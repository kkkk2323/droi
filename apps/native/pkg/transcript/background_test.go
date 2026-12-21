package transcript

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/protocol"
)

func withID(id string) func(*protocol.FactoryDroidMessage) {
	return func(m *protocol.FactoryDroidMessage) { m.ID = id }
}

func resultOf(id string, content any) string {
	b, _ := json.Marshal([]map[string]any{{"type": "tool_result", "toolUseId": id, "content": content}})
	return string(b)
}

const started = "Background process started (PID: 97178)\nCommand: cd /repo && scripts/release.sh 1.57.1\nOutput: /tmp/droid-bg-1.out\nStatus: Running in background\n\nThe command's result will be delivered automatically when it finishes."

func TestJobsReadABackgroundCommand(t *testing.T) {
	t.Parallel()
	msgs := []protocol.FactoryDroidMessage{
		msg("assistant", `[{"type":"tool_use","id":"s1","name":"Script","input":{"script":"await tools.Execute({})"}}]`),
		msg("assistant", `[{"type":"tool_use","id":"s1-1","name":"Execute","input":{"summary":"Release Droi 1.57.1","command":"cd /repo && scripts/release.sh 1.57.1","fireAndForget":true},"scriptExecution":{"runId":"s1","outerToolUseId":"s1"}}]`),
		msg("user", resultOf("s1-1", started), at(1000)),
		// The Script's own answer quotes the start; it is no job of its own.
		msg("tool", resultOf("s1", []map[string]any{{"type": "text", "text": "exit null · pid 97178\n" + started}, {"type": "text", "text": "[Script completed · 0.2 s elapsed · 1 call · 1 background execute running]"}}), at(1001)),
	}
	jobs := Jobs(msgs)
	eq(t, len(jobs), 1)
	j := jobs[0]
	eq(t, []any{j.ID, j.Script, j.Summary, j.Command, j.PID, j.OutputFile, j.StartedAt, j.Done}, []any{"s1-1", false, "Release Droi 1.57.1", "cd /repo && scripts/release.sh 1.57.1", 97178, "/tmp/droid-bg-1.out", 1000.0, false})
	eq(t, RunningJobs(jobs), 1)

	// Live, the end comes without its text.
	live := append(msgs, msg("user", `[]`, withID("execute-completion:s1-1"), at(5000)))
	j = Jobs(live)[0]
	eq(t, []any{j.Done, j.EndedAt, j.ExitCode == nil, j.Failed()}, []any{true, 5000.0, true, false})

	// Loaded, it says how the command exited.
	ended := "<system-reminder>Background Execute command finished.\ntool_use_id: s1-1\nsummary: Release Droi 1.57.1\nexit_status: code 1\nstopped_by: process\noutput_file: /tmp/droid-bg-1.out\noutput: release: main is behind origin/main\n</system-reminder>"
	b, _ := json.Marshal([]map[string]any{{"type": "text", "text": ended}})
	loaded := append(msgs, msg("user", string(b), withID("execute-completion:s1-1"), at(5000), func(m *protocol.FactoryDroidMessage) {
		m.Visibility = protocol.MessageVisibilityLLMOnly
	}))
	j = Jobs(loaded)[0]
	eq(t, []any{j.Done, *j.ExitCode, j.Failed(), RunningJobs(Jobs(loaded))}, []any{true, 1, true, 0})
}

func TestJobsReadAScriptLeftRunning(t *testing.T) {
	t.Parallel()
	running := []map[string]any{{"type": "text", "text": "[Script running · 30.0 s elapsed · 1 pending call]"}, {"type": "text", "text": `{"toolCallId":"s2","status":"running"}`}}
	msgs := []protocol.FactoryDroidMessage{
		msg("assistant", `[{"type":"tool_use","id":"s2","name":"Script","input":{"script":"await tools.Execute({}); await tools.Read({})"}}]`),
		msg("tool", resultOf("s2", running), at(2000)),
	}
	jobs := Jobs(msgs)
	eq(t, len(jobs), 1)
	eq(t, []any{jobs[0].ID, jobs[0].Script, jobs[0].Summary, jobs[0].Done}, []any{"s2", true, "Execute · Read", false})

	// A wait that saw it end ends it.
	waited := append(msgs,
		msg("assistant", `[{"type":"tool_use","id":"w1","name":"WaitForScript","input":{"toolCallId":"s2"}}]`),
		msg("tool", resultOf("w1", []map[string]any{{"type": "text", "text": `{"toolCallId":"s2","status":"failed","error":"boom"}`}}), at(3000)))
	j := Jobs(waited)[0]
	eq(t, []any{j.Done, j.Status, j.EndedAt, j.Failed()}, []any{true, "failed", 3000.0, true})

	// So does the Daemon's record of its end.
	b, _ := json.Marshal([]map[string]any{{"type": "text", "text": `Script s2 reached its terminal state with result {"toolCallId":"s2","status":"completed","result":null}. This is a new asynchronous lifecycle event.`}})
	recorded := append(msgs, msg("user", string(b), withID("script-completion:sess:s2:s2"), at(4000)))
	j = Jobs(recorded)[0]
	eq(t, []any{j.Done, j.Status, j.EndedAt, j.Failed()}, []any{true, "completed", 4000.0, false})
	j = Jobs(append(msgs, msg("user", `[]`, withID("script-completion:sess:s2:s2"), at(4000))))[0]
	eq(t, []any{j.Done, j.Status}, []any{true, ""})
}

func TestAScriptCanAskToStartInTheBackground(t *testing.T) {
	t.Parallel()
	for script, want := range map[string]bool{
		"// @script: {\"startInBackground\": true}\nawait tools.Execute({})":                      true,
		"// @input: x <<'EOF'\nhi\nEOF\n  //  @script: {\"startInBackground\":true}\nnotify('x')": true,
		"// @script: {\"startInBackground\": false}\nawait tools.Execute({})":                     false,
		"await tools.Execute({}) // @script: {\"startInBackground\": true}":                       false,
		"await tools.Execute({})": false,
	} {
		if got := StartsInBackground(script); got != want {
			t.Errorf("%q: %v", script, got)
		}
	}
	running := []map[string]any{{"type": "text", "text": `{"toolCallId":"s4","status":"running"}`}}
	jobs := Jobs([]protocol.FactoryDroidMessage{
		msg("assistant", `[{"type":"tool_use","id":"s4","name":"Script","input":{"script":"// @script: {\"startInBackground\": true}\nnotify('x')"}}]`),
		msg("tool", resultOf("s4", running)),
	})
	eq(t, []any{len(jobs), jobs[0].Script, jobs[0].Background}, []any{1, true, true})
}

func TestJobsIgnoreOtherAnswers(t *testing.T) {
	t.Parallel()
	msgs := []protocol.FactoryDroidMessage{
		msg("assistant", `[{"type":"tool_use","id":"s3","name":"Script","input":{"script":"x"}}]`),
		msg("tool", resultOf("s3", []map[string]any{{"type": "text", "text": `{"toolCallId":"s3","status":"completed"}`}})),
		msg("assistant", `[{"type":"tool_use","id":"e1","name":"Execute","input":{"command":"echo Background process started"}}]`),
		msg("tool", resultOf("e1", "Background process started is what it printed")),
	}
	eq(t, len(Jobs(msgs)), 0)
}

// A JobReader kept across reads tells what Jobs tells of each list, while
// messages come one by one, a record of an end comes later, and a message
// changes under its id.
func TestAJobReaderReadsWhatJobsReads(t *testing.T) {
	t.Parallel()
	running := []map[string]any{{"type": "text", "text": "[Script running · 30.0 s elapsed · 1 pending call]"}, {"type": "text", "text": `{"toolCallId":"s2","status":"running"}`}}
	b, _ := json.Marshal([]map[string]any{{"type": "text", "text": `Script s2 reached its terminal state with result {"toolCallId":"s2","status":"completed","result":null}. This is a new asynchronous lifecycle event.`}})
	msgs := []protocol.FactoryDroidMessage{
		msg("assistant", `[{"type":"tool_use","id":"s1-1","name":"Execute","input":{"summary":"Release Droi 1.57.1","command":"cd /repo && scripts/release.sh 1.57.1","fireAndForget":true}}]`, withID("a1")),
		msg("user", resultOf("s1-1", started), at(1000), withID("u1")),
		msg("assistant", `[{"type":"tool_use","id":"s2","name":"Script","input":{"script":"await tools.Execute({}); await tools.Read({})"}}]`, withID("a2")),
		msg("tool", resultOf("s2", running), at(2000), withID("t2")),
		msg("assistant", `[{"type":"tool_use","id":"w1","name":"WaitForScript","input":{"toolCallId":"s2"}}]`, withID("a3")),
		msg("tool", resultOf("w1", []map[string]any{{"type": "text", "text": `{"toolCallId":"s2","status":"failed","error":"boom"}`}}), at(3000), withID("t3")),
		msg("user", `[]`, withID("execute-completion:s1-1"), at(5000)),
		msg("user", string(b), withID("script-completion:sess:s2:s2"), at(6000)),
		// An answer before its call finds no call.
		msg("user", resultOf("late", started), at(7000), withID("u4")),
		msg("assistant", `[{"type":"tool_use","id":"late","name":"Execute","input":{"summary":"Late"}}]`, withID("a4")),
	}
	var r JobReader
	for k := 1; k <= len(msgs); k++ {
		eq(t, r.Read(msgs[:k]), Jobs(msgs[:k]))
	}
	// The command's answer changes under its id: it is read again.
	changed := slices.Clone(msgs)
	changed[1] = msg("user", resultOf("s1-1", strings.Replace(started, "97178", "11111", 1)), at(1000), withID("u1"))
	eq(t, r.Read(changed), Jobs(changed))
	eq(t, r.Read(changed)[0].PID, 11111)
	// Messages gone are forgotten.
	eq(t, r.Read(changed[2:]), Jobs(changed[2:]))
	eq(t, len(r.seen), len(changed[2:]))
}

// Reading a Session with no jobs must not reallocate the reader's buffers on
// every update.
func TestJobReaderNoJobReadDoesNotReallocate(t *testing.T) {
	small := makeWorkingTranscript(10)
	large := makeWorkingTranscript(1000)
	var r JobReader
	eq(t, len(r.Read(small)), 0)
	eq(t, len(r.Read(large)), 0)
	if allocs := testing.AllocsPerRun(10, func() { _ = r.Read(large) }); allocs != 0 {
		t.Fatalf("unchanged no-job Read allocated %.1f times, want 0", allocs)
	}
}

func TestScriptCompletionMatchesRunIDWhenDifferentFromToolUse(t *testing.T) {
	running := []map[string]any{{"type": "text", "text": "[Script running · 1.0 s elapsed]"}, {"type": "text", "text": `{"toolCallId":"run-99","status":"running"}`}}
	b, _ := json.Marshal([]map[string]any{{"type": "text", "text": `Script run-99 reached its terminal state with result {"toolCallId":"run-99","status":"completed","result":null}.`}})
	msgs := []protocol.FactoryDroidMessage{
		msg("assistant", `[{"type":"tool_use","id":"use-1","name":"Script","input":{"script":"x"}}]`, withID("a1")),
		msg("tool", resultOf("use-1", running), at(1000), withID("t1")),
		msg("user", string(b), withID("script-completion:sess:run-99:use-1"), at(2000)),
	}
	jobs := Jobs(msgs)
	if len(jobs) != 1 || !jobs[0].Done || jobs[0].Status != "completed" {
		t.Fatalf("expected Done completed script job, got %+v", jobs)
	}
}

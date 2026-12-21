package sessionview

import (
	"encoding/json"
	"slices"
	"strconv"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

func TestStartedBackgroundFastPathMatchesTranscript(t *testing.T) {
	v := newViewForRows()
	yes := true
	cases := []*protocol.ToolResult{
		nil,
		{Content: json.RawMessage("\"Background process started (PID: 42)\\nCommand: x\"")},
		{Content: json.RawMessage(`[{"type":"text","text":"Background process started (PID: 7)"}]`)},
		{Content: json.RawMessage(`"Background process started (PID: nope)"`)},
		{Content: json.RawMessage(`"started\\nBackground process started (PID: 9)"`)},
		{Content: json.RawMessage(`"done"`)},
		{Content: json.RawMessage(`"Background process started (PID: 42)"`), IsError: &yes},
	}
	for i, res := range cases {
		call := &transcript.ToolCall{Use: protocol.ToolUse{ID: string(rune('a' + i)), Name: "Execute"}, Result: res}
		want := transcript.StartedBackground(call)
		if got := v.startedBackground(call); got != want {
			t.Fatalf("case %d: startedBackground = %v, want %v", i, got, want)
		}
		if got := v.startedBackground(call); got != want {
			t.Fatalf("case %d cached: startedBackground = %v, want %v", i, got, want)
		}
	}
	if v.startedBackground(nil) {
		t.Fatal("nil call reported a background start")
	}
}

// referenceSafeTrimKeep is the straightforward full scan the bounded
// backwards scan must agree with.
func referenceSafeTrimKeep(msgs []protocol.FactoryDroidMessage) int {
	n := len(msgs)
	var starts []int
	for i := range msgs {
		if transcript.IsUserTurnStartAt(msgs, i) {
			starts = append(starts, i)
		}
	}
	if len(starts) == 0 {
		return n
	}
	keepFrom := starts[len(starts)-1]
	turns := 1
	for j := len(starts) - 2; j >= 0; j-- {
		keepFrom = starts[j]
		turns++
		if n-keepFrom >= LoadedMessageLimit && turns >= recentTurns {
			break
		}
	}
	return n - keepFrom
}

func TestSafeTrimKeepMatchesFullScan(t *testing.T) {
	var msgs []protocol.FactoryDroidMessage
	at := 1000.0
	add := func(id string, role protocol.MessageRole, content map[string]any) {
		at += 1000
		msgs = append(msgs, activityRegressionMsg(t, id, role, at, content))
	}
	for turn := 0; turn < 50; turn++ {
		if turn == 3 {
			add("ask-user-receipt:q1", protocol.MessageRoleSystem, map[string]any{"type": "text", "text": "Answered queued questions (AskUser call q1)"})
		}
		add("u"+strconv.Itoa(turn), protocol.MessageRoleUser, map[string]any{"type": "text", "text": "question " + strconv.Itoa(turn)})
		for j := 0; j < 10; j++ {
			add("a"+strconv.Itoa(turn)+"_"+strconv.Itoa(j), protocol.MessageRoleAssistant, map[string]any{"type": "text", "text": "answer"})
		}
	}
	if got, want := safeTrimKeep(msgs), referenceSafeTrimKeep(msgs); got != want {
		t.Fatalf("safeTrimKeep = %d, want %d", got, want)
	}
	if keep := safeTrimKeep(msgs); keep < LoadedMessageLimit || keep >= len(msgs) {
		t.Fatalf("keep = %d, want between %d and %d", keep, LoadedMessageLimit, len(msgs))
	}

	// A queued record counts as a turn even when its role is not user.
	var odd []protocol.FactoryDroidMessage
	for i := 0; i < 30; i++ {
		odd = append(odd, activityRegressionMsg(t, "o"+strconv.Itoa(i), protocol.MessageRoleSystem, float64(i),
			map[string]any{"type": "text", "text": "other"}))
		if i == 10 || i == 20 || i == 29 {
			odd = append(odd, activityRegressionMsg(t, "ask-user-answer:q"+strconv.Itoa(i), protocol.MessageRoleSystem, float64(i),
				map[string]any{"type": "text", "text": "Answered queued questions (AskUser call q" + strconv.Itoa(i) + "):\nQ: \"Go?\"\nA: \"yes\""}))
		}
	}
	if got, want := safeTrimKeep(odd), referenceSafeTrimKeep(odd); got != want {
		t.Fatalf("queued system record safeTrimKeep = %d, want %d", got, want)
	}
}

func TestScriptChipCacheMatchesStepChips(t *testing.T) {
	v := newViewForRows()
	script := doneCall("script_1", transcript.ScriptTool, map[string]any{"script": "// x"}, false)
	step := thinkingStep{id: "step-1", kind: stepScript, call: script}
	check := func(what string) {
		for _, limit := range []int{1, 3, 10} {
			got, gotTotal, _ := v.renderedStepChips(&step, limit)
			want, wantTotal := v.stepChips(nil, &step, limit)
			if gotTotal != wantTotal || !slices.Equal(got, want) {
				t.Fatalf("%s limit %d: got %d %+v, want %d %+v", what, limit, gotTotal, got, wantTotal, want)
			}
		}
	}
	add := func(id, name string, input map[string]any) {
		script.Nested = append(script.Nested, doneCall(id, name, input, false))
	}
	add("n1", "Read", map[string]any{"file_path": "/repo/a.go"})
	check("first")
	add("n2", "Read", map[string]any{"file_path": "/repo/b.go"})
	check("second")
	add("n3", "Grep", map[string]any{"pattern": "foo"})
	check("search")
	add("n4", "Read", map[string]any{"file_path": "/repo/a.go"})
	check("duplicate")
	add("n5", "Edit", map[string]any{"file_path": "/repo/a.go"})
	check("edit")

	_, before := v.cachedScriptChips(&step)
	script.Nested = slices.Clone(script.Nested)
	patched := *script.Nested[0]
	patched.Result = &protocol.ToolResult{}
	script.Nested[0] = &patched
	check("patched result")
	if _, after := v.cachedScriptChips(&step); after != before {
		t.Fatalf("patched result changed chip version %d -> %d", before, after)
	}

	script.Nested = script.Nested[:2]
	check("shrunk")
	if _, after := v.cachedScriptChips(&step); after == before {
		t.Fatal("shrinking nested calls did not change chip version")
	}
}

// A nested Workstream call's chip label comes from its result (the agent's
// title). Patching the result onto the call must refresh the cached chip.
func TestScriptChipCacheRefreshesAgentChipWhenResultArrives(t *testing.T) {
	v := newViewForRows()
	script := doneCall("script_1", transcript.ScriptTool, map[string]any{"script": "// x"}, false)
	send := &transcript.ToolCall{
		Use:   protocol.ToolUse{ID: "w1", Name: transcript.WorkstreamServer + "___send_message"},
		Input: map[string]any{"agent_id": "agent-1", "message": "hi"},
	}
	script.Nested = []*transcript.ToolCall{send}
	step := thinkingStep{id: "step-1", kind: stepScript, call: script}
	check := func(what string) ([]thinkingChip, uint64) {
		got, gotTotal, version := v.renderedStepChips(&step, 10)
		want, wantTotal := v.stepChips(nil, &step, 10)
		if gotTotal != wantTotal || !slices.Equal(got, want) {
			t.Fatalf("%s: got %d %+v, want %d %+v", what, gotTotal, got, wantTotal, want)
		}
		return got, version
	}
	got, before := check("before result")
	if len(got) != 1 || got[0].kind != chipAgent || got[0].label != "agent-1" {
		t.Fatalf("before result chip = %+v, want agent-1", got)
	}

	done := *send
	done.Result = &protocol.ToolResult{Content: json.RawMessage(`"Sent to agent \"gRPC endpoints\" (agent-1). Its report arrives."`)}
	script.Nested = []*transcript.ToolCall{&done}
	got, after := check("after result")
	if len(got) != 1 || got[0].label != "gRPC endpoints" {
		t.Fatalf("after result chip = %+v, want gRPC endpoints", got)
	}
	if after == before {
		t.Fatalf("result-derived chip change kept version %d", after)
	}
}

func TestActivityTimelineKeyIgnoresLiveScriptCounts(t *testing.T) {
	call := doneCall("script_1", transcript.ScriptTool, map[string]any{"script": "// x"}, false)
	step := thinkingStep{id: "think:s1/0", kind: stepScript, status: stepRunningStatus, call: call}
	g1 := &activityGroup{key: "think:s1", running: true, steps: []thinkingStep{step}}
	g2 := &activityGroup{key: "think:s1", running: true, steps: []thinkingStep{step}}
	g2.steps[0].counts = activityCounts{reads: 4}
	g2.steps[0].endedAt += 500
	if activityTimelineKey(g1) != activityTimelineKey(g2) {
		t.Fatal("live Script counts or elapsed time changed the timeline structure key")
	}
	g3 := &activityGroup{key: "think:s1", running: true, steps: []thinkingStep{step}}
	g3.steps[0].status = stepFailedStatus
	if activityTimelineKey(g1) == activityTimelineKey(g3) {
		t.Fatal("step status change kept the timeline structure key")
	}
	g4 := &activityGroup{key: "think:s1", running: true, steps: []thinkingStep{step, {id: "think:s1/1", kind: stepTool}}}
	if activityTimelineKey(g1) == activityTimelineKey(g4) {
		t.Fatal("adding a step kept the timeline structure key")
	}
}

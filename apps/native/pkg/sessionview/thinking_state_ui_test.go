package sessionview

import (
	"image/color"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

func thinkingToolUse(id, name string, input map[string]any) map[string]any {
	return map[string]any{"type": "tool_use", "id": id, "name": name, "input": input}
}

func thinkingToolResult(id string, content any) fakedaemon.Message {
	return fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": id, "content": content}}}
}

func thinkingScenario(msgs ...fakedaemon.Message) fakedaemon.Scenario {
	return fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Thinking", Cwd: "/repo", Messages: msgs}}}
}

func TestThinkingStateUIPureReplyHasNoThinkingState(t *testing.T) {
	h := newHarness(t, thinkingScenario(
		fakedaemon.Message{Role: "user", Text: "hello"},
		fakedaemon.Message{Role: "assistant", Text: "Just a reply."},
	))
	h.until("the reply", func() bool { return h.hasText("Just a reply.") })
	if h.hasText("Steps") || h.hasText("Completed") {
		t.Fatalf("a pure text reply rendered a Thinking State: %q", h.tt.Texts())
	}
}

func TestThinkingStateUICompletedExpandedAndKeepsStepDetail(t *testing.T) {
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "Inspect and edit"},
		{Role: "assistant", Content: []map[string]any{
			{"type": "thinking", "thinking": "Check the files first.", "signature": "s1", "durationMs": 2000},
			thinkingToolUse("r1", "Read", map[string]any{"file_path": "apps/a.go"}),
			thinkingToolUse("r2", "Read", map[string]any{"file_path": "apps/b.go"}),
			thinkingToolUse("g1", "Grep", map[string]any{"pattern": "timeout"}),
		}},
		thinkingToolResult("r1", "package a"),
		thinkingToolResult("r2", "package b"),
		thinkingToolResult("g1", "a.go:1: timeout"),
		{Role: "assistant", Content: []map[string]any{
			thinkingToolUse("e1", "Edit", map[string]any{"file_path": "apps/a.go", "old_string": "old", "new_string": "new"}),
			thinkingToolUse("x1", "Execute", map[string]any{"command": "go test ./..."}),
		}},
		{Role: "tool", Content: []map[string]any{
			{"type": "tool_result", "toolUseId": "e1", "content": `{"success":true,"diffLines":[{"type":"removed","content":"old","lineNumber":{"old":1}},{"type":"added","content":"new","lineNumber":{"new":1}}]}`},
			{"type": "tool_result", "toolUseId": "x1", "content": "PASS"},
		}},
		{Role: "assistant", Text: "Fixed the timeout."},
	}
	h := newHarness(t, thinkingScenario(msgs...))
	h.until("the completed header", func() bool { return h.hasText("Fixed the timeout.") })
	var header string
	h.until("the summary", func() bool {
		for _, s := range h.tt.Texts() {
			if strings.HasPrefix(s, "Edited 1 file") {
				header = s
				return true
			}
		}
		return false
	})
	for _, want := range []string{"Ran 1 command", "Read 2 files"} {
		if !strings.Contains(header, want) {
			t.Fatalf("header = %q, want %q", header, want)
		}
	}
	if h.hasText("Steps") {
		t.Fatalf("a completed turn is open before clicking: %q", h.tt.Texts())
	}
	h.click(header)
	h.until("the flat timeline", func() bool {
		return h.hasText("Steps") && h.hasText("Thought") && h.hasText("Read 2 files") &&
			h.hasText("Searched 1 time") && h.hasText("Edited 1 file") && h.hasText("Ran 1 command")
	})
	if h.hasText("Completed") {
		t.Fatalf("the timeline still ends with a done row: %q", h.tt.Texts())
	}
	if !h.hasText("a.go") || !h.hasText("b.go") || !h.hasText("go") {
		t.Fatalf("resource chips missing: %q", h.tt.Texts())
	}
	h.click("Read 2 files")
	h.until("the Read step detail", func() bool { return h.hasText("package a") && h.hasText("package b") })
	// Collapsing and expanding keeps the step's detail open.
	h.click(header)
	h.until("collapsed", func() bool { return !h.hasText("Steps") && !h.hasText("package a") })
	h.click(header)
	h.until("detail kept open", func() bool { return h.hasText("Steps") && h.hasText("package a") })
}

func TestThinkingStateUIFailedTurnStaysCollapsedUntilOpened(t *testing.T) {
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "Run the tests"},
		{Role: "assistant", Content: []map[string]any{
			thinkingToolUse("r1", "Read", map[string]any{"file_path": "apps/a.go"}),
			thinkingToolUse("x1", "Execute", map[string]any{"command": "go test ./..."}),
		}},
		{Role: "tool", Content: []map[string]any{
			{"type": "tool_result", "toolUseId": "r1", "content": "package a"},
			{"type": "tool_result", "toolUseId": "x1", "isError": true, "content": "FAIL: boom"},
		}},
		{Role: "assistant", Text: "The tests failed."},
	}
	h := newHarness(t, thinkingScenario(msgs...))
	var header string
	h.until("the failed summary stays collapsed", func() bool {
		for _, s := range h.tt.Texts() {
			if strings.HasPrefix(s, "Read 1 file") && strings.Contains(s, "1 failed") {
				header = s
			}
		}
		return header != "" && h.hasText("The tests failed.")
	})
	if h.hasText("Steps") || h.hasText("Failed to run Execute") || h.hasText("FAIL: boom") {
		t.Fatalf("a failed turn opened by default: %q", h.tt.Texts())
	}
	h.click(header)
	h.until("the failed segment opened manually", func() bool {
		return h.hasText("Steps") && h.hasText("Failed to run Execute")
	})
	if h.hasText("FAIL: boom") {
		t.Fatalf("the failed step opened by default: %q", h.tt.Texts())
	}
	h.click("Failed to run Execute")
	h.until("the failed step opened manually", func() bool { return h.hasText("FAIL: boom") })
	h.click(header)
	h.until("manual collapse", func() bool { return !h.hasText("Steps") && !h.hasText("FAIL: boom") })
	// A later update to the same turn must not reopen it over the user's choice.
	id := h.v.ID()
	var parent string
	h.ctl.Store().Session(id).ReadMessages(func(ms []protocol.FactoryDroidMessage) { parent = ms[len(ms)-1].ID })
	if err := h.d.Notify(id, map[string]any{"type": "create_message", "message": map[string]any{
		"id": "more", "parentId": parent, "role": "assistant", "createdAt": 1, "updatedAt": 1, "visibility": "both",
		"content": []any{map[string]any{"type": "text", "text": "More details."}},
	}}); err != nil {
		t.Fatal(err)
	}
	h.until("the later text", func() bool { return h.hasText("More details.") })
	if h.hasText("Steps") {
		t.Fatalf("the user's manual collapse was overridden: %q", h.tt.Texts())
	}
}

func TestThinkingStateUIWaitingHeaderAndAskStep(t *testing.T) {
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "Choose one"},
		{Role: "assistant", Content: []map[string]any{
			thinkingToolUse("q1", transcript.AskUserTool, map[string]any{"question": "Which one?"}),
		}},
	}
	h := newHarness(t, thinkingScenario(msgs...))
	h.markWorking(protocol.DroidWorkingStateWaitingForToolConfirmation)
	h.until("the waiting header and step", func() bool {
		return h.hasText("Waiting for you") && h.hasText("Needs your answer")
	})
}

func TestPromptsWaitingDetectsPermissionsAndQueuedAsks(t *testing.T) {
	v := newViewForRows()
	if v.promptsWaiting() {
		t.Fatal("no prompts is not waiting")
	}
	v.permsSig = ui.NewSignalFunc[[]controller.Permission]([]controller.Permission{{RequestID: "p1"}}, nil)
	if !v.promptsWaiting() {
		t.Fatal("a pending permission is waiting")
	}
	v.permsSig.Set(nil)
	v.asksSig = ui.NewSignalFunc[[]controller.AskUser]([]controller.AskUser{{RequestID: "q1"}}, nil)
	if !v.promptsWaiting() {
		t.Fatal("a blocking AskUser is waiting")
	}
	v.asksSig.Set([]controller.AskUser{{RequestID: "q1", Queued: true}})
	if v.promptsWaiting() {
		t.Fatal("a queued AskUser alone is not waiting")
	}
}

func TestThinkingStateUIArtifactsAlwaysVisibleAndZoom(t *testing.T) {
	photo := solidPhoto(t, color.RGBA{R: 200, G: 30, B: 30, A: 255})
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "Show the picture"},
		{Role: "assistant", Content: []map[string]any{
			thinkingToolUse("i1", "Read", map[string]any{"file_path": "shot.png"}),
		}},
		{Role: "tool", Content: []map[string]any{
			{"type": "tool_result", "toolUseId": "i1", "content": []map[string]any{
				{"type": "image", "source": map[string]any{"type": "base64", "mediaType": "image/png", "data": photo}},
			}},
		}},
		{Role: "assistant", Text: "Here it is."},
	}
	h := newHarness(t, thinkingScenario(msgs...))
	h.until("the collapsed artifact strip", func() bool {
		_, ok := h.tt.Find("Picture from Read")
		return ok && h.hasText("1 image")
	})
	if h.hasText("Steps") {
		t.Fatalf("the turn opened by itself: %q", h.tt.Texts())
	}
	if err := h.tt.Click("Picture from Read"); err != nil {
		t.Fatalf("click the artifact: %v", err)
	}
	h.frame()
	h.until("the image viewer", func() bool { return h.hasText("Enlarged image") })
}

func TestThinkingStateUIWorkstreamChipsAndJump(t *testing.T) {
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "Update the task and ping the agent"},
		{Role: "assistant", Content: []map[string]any{
			thinkingToolUse("w1", "droi-workstream___update_task", map[string]any{"task_id": "TASK-7", "status": "in_progress"}),
			thinkingToolUse("w2", "droi-workstream___write_shared_file", map[string]any{"path": "plan.md", "content": "Updated plan"}),
			thinkingToolUse("w3", "droi-workstream___send_message", map[string]any{"agent_id": "agent-1", "message": "Please check."}),
			thinkingToolUse("w4", "droi-workstream___list_agents", map[string]any{}),
		}},
		{Role: "tool", Content: []map[string]any{
			{"type": "tool_result", "toolUseId": "w1", "content": "Updated task TASK-7"},
			{"type": "tool_result", "toolUseId": "w2", "content": "Wrote plan.md"},
			{"type": "tool_result", "toolUseId": "w3", "content": `Sent to agent "gRPC endpoints" (agent-1).`},
			{"type": "tool_result", "toolUseId": "w4", "content": "[]"},
		}},
		{Role: "assistant", Text: "Done."},
	}
	var opened []string
	h := newHarnessWithEnv(t, thinkingScenario(msgs...), func(env *Env) {
		env.OnLink = func(u string) bool {
			opened = append(opened, u)
			return strings.HasPrefix(u, "task://") || strings.HasPrefix(u, "agent://")
		}
		env.OpenSession = func(id string) { opened = append(opened, "session:"+id) }
		env.Task = func(id string) (TaskInfo, bool) {
			if id == "TASK-7" {
				return TaskInfo{ID: id, Title: "Fix the login race", Status: "in_progress"}, true
			}
			return TaskInfo{}, false
		}
		env.Agent = func(id string) (AgentInfo, bool) {
			if id == "agent-1" {
				return AgentInfo{Title: "gRPC endpoints", State: AgentStateIdle}, true
			}
			return AgentInfo{}, false
		}
	})
	var header string
	h.until("the orchestrator summary", func() bool {
		for _, s := range h.tt.Texts() {
			if strings.HasPrefix(s, "Updated 1 task") {
				header = s
				return true
			}
		}
		return false
	})
	for _, want := range []string{"Wrote 1 shared file", "Messaged 1 agent"} {
		if !strings.Contains(header, want) {
			t.Fatalf("header = %q, want %q", header, want)
		}
	}
	h.click(header)
	h.until("the Workstream steps", func() bool {
		return h.hasText("Updated task") && h.hasText("Wrote shared file") &&
			h.hasText("Messaged gRPC endpoints") && h.hasText("Looked up 1 time")
	})
	if err := h.tt.Click("TASK-7"); err != nil {
		t.Fatalf("click the task chip: %v", err)
	}
	h.frame()
	if err := h.tt.Click("gRPC endpoints"); err != nil {
		t.Fatalf("click the agent chip: %v", err)
	}
	h.frame()
	joined := strings.Join(opened, ",")
	if !strings.Contains(joined, "task://TASK-7") {
		t.Fatalf("task chip did not open task://TASK-7: %q", opened)
	}
	if !strings.Contains(joined, "agent://agent-1") && !strings.Contains(joined, "session:agent-1") {
		t.Fatalf("agent chip did not open the agent: %q", opened)
	}
	if h.hasText("droi-workstream") {
		t.Fatalf("a raw Workstream tool name leaked: %q", h.tt.Texts())
	}
}

func TestThinkingStateUINestedCallsPagination(t *testing.T) {
	script := "// Read every theme surface\nfor (const f of files) await tools.Read({ file_path: f });"
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "audit the theme"},
		{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "s1", "name": "Script", "input": map[string]any{"script": script}},
		}},
	}
	for i := range 60 {
		id := "n" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		msgs = append(msgs,
			fakedaemon.Message{Role: "assistant", Content: []map[string]any{
				{"type": "tool_use", "id": id, "name": "Read", "input": map[string]any{"file_path": "apps/native/pkg/theme/file" + pad2(i) + ".go"},
					"scriptExecution": map[string]any{"runId": "s1", "outerToolUseId": "s1"}},
			}},
			fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": id, "content": "package theme"}}},
		)
	}
	msgs = append(msgs, fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "s1", "content": []map[string]any{
		{"type": "text", "text": "[Script completed · 60 calls · log: /tmp/script.log]"},
		{"type": "text", "text": `{"toolCallId":"s1","status":"completed"}`},
	}}}}, fakedaemon.Message{Role: "assistant", Text: "Read them all."})
	h := newHarness(t, thinkingScenario(msgs...))
	var header string
	h.until("the summary", func() bool {
		for _, s := range h.tt.Texts() {
			if strings.HasPrefix(s, "Read 60 files") {
				header = s
				return true
			}
		}
		return false
	})
	h.click(header)
	h.until("the Script step", func() bool { return h.hasText("Script · Read") })
	h.click("Script · Read")
	h.until("the first page of nested calls", func() bool {
		return h.hasText("Read: apps/native/pkg/theme/file00.go") && h.hasText("Show the other 10 files")
	})
	if h.hasText("Read: apps/native/pkg/theme/file53.go") {
		t.Fatalf("more than 50 nested calls mounted before show more: %q", h.tt.Texts())
	}
	h.tt.Scroll(ui.Point{X: 450, Y: 320}, 0, 1400)
	h.frame()
	h.click("Show the other 10 files")
	h.until("all 60 nested calls", func() bool {
		return h.hasText("Read: apps/native/pkg/theme/file59.go") && !h.hasText("Show the other")
	})
}

func pad2(i int) string {
	if i < 10 {
		return "0" + string(rune('0'+i))
	}
	return string(rune('0'+i/10)) + string(rune('0'+i%10))
}

func TestThinkingStateUISingleThinkingNoReasonedRow(t *testing.T) {
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "Think"},
		{Role: "assistant", Content: []map[string]any{
			{"type": "thinking", "thinking": "A quiet line of reasoning.", "signature": "s", "durationMs": 3000},
			{"type": "text", "text": "Answer."},
		}},
	}
	h := newHarness(t, thinkingScenario(msgs...))
	h.until("the Thinking State header", func() bool { return h.hasText("Thought for 3s") })
	if h.hasText("Reasoned for") {
		t.Fatalf("single thinking still rendered an independent Reasoned row: %q", h.tt.Texts())
	}
	h.click("Thought for 3s")
	h.until("the thinking step", func() bool { return h.hasText("Thought") })
	h.click("Thought")
	h.until("the reasoning", func() bool { return h.hasText("A quiet line of reasoning.") })
}

func TestThinkingStateUIMetadataOnly(t *testing.T) {
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "Track the work"},
		{Role: "assistant", Content: []map[string]any{
			thinkingToolUse("t1", "TodoWrite", map[string]any{"todos": []any{map[string]any{"content": "Check login", "status": "in_progress"}}}),
		}},
		thinkingToolResult("t1", "ok"),
		{Role: "assistant", Text: "Tracked."},
	}
	h := newHarness(t, thinkingScenario(msgs...))
	h.until("the metadata header", func() bool { return h.hasText("Updated todos") })
	h.clickPrefix("Updated todos")
	h.until("the metadata step", func() bool { return h.hasText("Steps") && h.hasText("Updated todos") })
}

func TestThinkingStateUICommentaryExpands(t *testing.T) {
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "Fix it"},
		{Role: "assistant", Content: []map[string]any{
			{"type": "thinking", "thinking": "Let me look.", "signature": "s", "durationMs": 1000},
			{"type": "text", "text": "Working on the fix now.\n\nSecond paragraph with details."},
			thinkingToolUse("r1", "Read", map[string]any{"file_path": "apps/a.go"}),
		}},
		thinkingToolResult("r1", "package a"),
		{Role: "assistant", Text: "All done."},
	}
	h := newHarness(t, thinkingScenario(msgs...))
	h.until("the bodies and both Thinking States", func() bool {
		return h.hasText("Working on the fix now.") && h.hasText("Second paragraph with details.") &&
			h.hasText("All done.") && h.hasText("Thought for 1s") && h.hasText("Read 1 file")
	})
	if h.hasText("Steps") {
		t.Fatalf("a completed turn opened by itself: %q", h.tt.Texts())
	}
	var second string
	for _, s := range h.tt.Texts() {
		if strings.HasPrefix(s, "Read 1 file") {
			second = s
		}
	}
	h.click(second)
	h.until("the second segment's step", func() bool { return h.hasText("Steps") && h.hasText("Read 1 file") })
}

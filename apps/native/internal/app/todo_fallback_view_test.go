package app

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

const todoFallbackTestSessionID = "longtodo-0000-4000-8000-000000000061"

func longTodoScenario(messages []fakedaemon.Message) fakedaemon.Scenario {
	return fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{
		Title:    "Long todo session",
		Cwd:      "/Users/dev/long",
		Messages: messages,
		Extra:    map[string]any{"sessionId": todoFallbackTestSessionID, "updatedAt": time.Now().Unix()},
	}}}
}

func longTodoMessages(n int) []fakedaemon.Message {
	msgs := make([]fakedaemon.Message, 0, n)
	for i := 0; i < n; i++ {
		if i%2 == 0 {
			msgs = append(msgs, fakedaemon.Message{Role: "user", Text: fmt.Sprintf("Step %d", i/2+1)})
		} else {
			msgs = append(msgs, fakedaemon.Message{Role: "assistant", Text: "Working."})
		}
	}
	return msgs
}

func todoFallbackHarness(t *testing.T, sc fakedaemon.Scenario, file string) (*harness, *atomic.Int32) {
	t.Helper()
	var reads atomic.Int32
	h := startHarnessGateway(t, sc, "", "", func(o *gateway.Options) {
		prev := o.FindSessionFile
		o.FindSessionFile = func(id string) string {
			reads.Add(1)
			return prev(id)
		}
	}, nil)
	if file != "" {
		h.mu.Lock()
		h.transcripts[todoFallbackTestSessionID] = file
		h.mu.Unlock()
	}
	return h, &reads
}

// waitTodoFallbackLoadSettled waits for the long Session's automatic top-up:
// if it finishes after a short reload, it sets HasOlderMessages again and the
// fallback read starts over.
func waitTodoFallbackLoadSettled(t *testing.T, h *harness) {
	t.Helper()
	h.until("Session load and top-up settled", func() bool {
		v := h.a.views[todoFallbackTestSessionID]
		return v != nil && !v.Busy()
	})
}

func notifyTodoWrite(t *testing.T, h *harness, id, useID, todos string) {
	t.Helper()
	now := float64(time.Now().UnixMilli())
	msg := map[string]any{
		"id":         "repl-tool-call:" + useID,
		"role":       "assistant",
		"visibility": "user_only",
		"createdAt":  now,
		"updatedAt":  now,
		"content": []any{map[string]any{
			"type": "tool_use", "id": useID, "name": "TodoWrite",
			"input":           map[string]any{"todos": todos},
			"scriptExecution": map[string]any{"runId": "call_" + useID, "outerToolUseId": "call_" + useID},
		}},
	}
	if err := h.d.Notify(id, map[string]any{"type": "create_message", "message": msg}); err != nil {
		t.Fatal(err)
	}
	if err := h.d.Notify(id, map[string]any{
		"type": "tool_result", "messageId": "repl-tool-result:" + useID,
		"toolUseId": useID, "content": "TODO List Updated", "isError": false,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestTodoFallbackLongSessionShowsAndLiveUpdatesOverride(t *testing.T) {
	file := writeTodoStateTestFile(t,
		`{"type":"todo_state","todos":{"todos":[{"id":"1","status":"completed","content":"Check login","priority":"high"},{"id":"2","status":"in_progress","content":"Fix it","priority":"high"},{"id":"3","status":"pending","content":"Run tests","priority":"high"},{"id":"4","status":"pending","content":"Ship it","priority":"high"}]}}`,
	)
	h, reads := todoFallbackHarness(t, longTodoScenario(longTodoMessages(405)), file)
	h.a.Go(Route{Name: "session", SessionID: todoFallbackTestSessionID})
	h.until("fallback tasks shelf", func() bool { return h.hasText("Tasks, 1 of 4 done") })
	h.click("Tasks, 1 of 4 done")
	h.until("fallback todo rows", func() bool {
		return h.hasText("Check login") && h.hasText("Fix it") && h.hasText("Run tests") && h.hasText("Ship it")
	})
	if n := reads.Load(); n != 1 {
		t.Fatalf("fallback looked up the transcript %d times, want 1", n)
	}

	notifyTodoWrite(t, h, todoFallbackTestSessionID, "todo-live-1",
		"1. [completed] Check login\n2. [completed] Fix it\n3. [in_progress] Run tests\n4. [pending] Ship it")
	h.until("live todo shelf", func() bool { return h.hasText("Tasks, 2 of 4 done") })
	h.until("live todo rows", func() bool { return h.hasText("Run tests") && h.hasText("Ship it") })

	notifyTodoWrite(t, h, todoFallbackTestSessionID, "todo-live-2",
		"1. [completed] Check login\n2. [completed] Fix it\n3. [completed] Run tests\n4. [completed] Ship it")
	h.until("shelf hidden once live todos are all done", func() bool { return !h.hasText("Tasks,") })
	if n := reads.Load(); n != 1 {
		t.Fatalf("live TodoWrite re-read the transcript: %d reads", n)
	}
	h.assertClean()
}

func TestTodoFallbackLoadedCompletedTodoWriteWins(t *testing.T) {
	msgs := longTodoMessages(403)
	msgs = append(msgs,
		fakedaemon.Message{Role: "assistant", Content: []map[string]any{{
			"type": "tool_use", "id": "todo-done", "name": "TodoWrite",
			"input": map[string]any{"todos": "1. [completed] Finished one\n2. [completed] Finished two"},
		}}},
		fakedaemon.Message{Role: "tool", Content: []map[string]any{{
			"type": "tool_result", "toolUseId": "todo-done", "content": "TODO List Updated",
		}}},
	)
	file := writeTodoStateTestFile(t,
		`{"type":"todo_state","todos":{"todos":[{"id":"1","status":"in_progress","content":"Stale fallback task","priority":"high"}]}}`,
	)
	h, reads := todoFallbackHarness(t, longTodoScenario(msgs), file)
	h.a.Go(Route{Name: "session", SessionID: todoFallbackTestSessionID})
	h.until("loaded completed todo list", func() bool {
		s := h.a.ctl.Store().Session(todoFallbackTestSessionID)
		return s != nil && s.LoadState() == session.Loaded && s.HasOlderMessages() && len(s.Todos()) == 2
	})
	h.settle()
	if h.hasText("Tasks,") {
		t.Fatalf("fallback overrode loaded completed todos: %q", h.tt.Texts())
	}
	if n := reads.Load(); n != 0 {
		t.Fatalf("loaded todos still read the transcript %d times", n)
	}
	h.assertClean()
}

func TestTodoFallbackShortSessionDoesNotReadTranscript(t *testing.T) {
	file := writeTodoStateTestFile(t,
		`{"type":"todo_state","todos":{"todos":[{"id":"1","status":"in_progress","content":"Should stay hidden","priority":"high"}]}}`,
	)
	sc := longTodoScenario([]fakedaemon.Message{
		{Role: "user", Text: "Hello"},
		{Role: "assistant", Text: "Hi"},
	})
	h, reads := todoFallbackHarness(t, sc, file)
	h.a.Go(Route{Name: "session", SessionID: todoFallbackTestSessionID})
	h.until("short session loaded", func() bool {
		s := h.a.ctl.Store().Session(todoFallbackTestSessionID)
		return s != nil && s.LoadState() == session.Loaded && !s.HasOlderMessages()
	})
	h.settle()
	if h.hasText("Tasks,") {
		t.Fatalf("short session showed fallback todos: %q", h.tt.Texts())
	}
	if n := reads.Load(); n != 0 {
		t.Fatalf("short session read the transcript %d times", n)
	}
	h.assertClean()
}

func TestTodoFallbackRemoteFollowingDoesNotReadLocalFile(t *testing.T) {
	var reads atomic.Int32
	o := startOtherComputerWith(t, longTodoScenario(longTodoMessages(405)), "", func(o *gateway.Options) {
		o.FindSessionFile = func(string) string {
			reads.Add(1)
			return "/should/not/be/read.jsonl"
		}
	})
	h := followHarness(t, localSessions(), o.paired(), nil, nil)
	h.until("remote session listed", func() bool { return h.hasText("Long todo session") })
	h.click("Long todo session")
	h.until("remote long session loaded", func() bool {
		s := h.a.ctl.Store().Session(todoFallbackTestSessionID)
		return s != nil && s.LoadState() == session.Loaded && s.HasOlderMessages() && len(s.Todos()) == 0
	})
	h.settle()
	if h.hasText("Tasks,") {
		t.Fatalf("remote session showed fallback todos: %q", h.tt.Texts())
	}
	if n := reads.Load(); n != 0 {
		t.Fatalf("following a remote computer looked up its transcript %d times", n)
	}
	if v := h.a.views[todoFallbackTestSessionID]; v == nil || v.todoFallback.attempted {
		t.Fatalf("remote session marked fallback attempted: %+v", v)
	}
	h.assertClean()
}

func TestTodoFallbackReloadShortClearsFallback(t *testing.T) {
	file := writeTodoStateTestFile(t,
		`{"type":"todo_state","todos":{"todos":[{"id":"1","status":"completed","content":"Check login","priority":"high"},{"id":"2","status":"in_progress","content":"Fix it","priority":"high"},{"id":"3","status":"pending","content":"Run tests","priority":"high"},{"id":"4","status":"pending","content":"Ship it","priority":"high"}]}}`,
	)
	h, reads := todoFallbackHarness(t, longTodoScenario(longTodoMessages(405)), file)
	h.a.Go(Route{Name: "session", SessionID: todoFallbackTestSessionID})
	h.until("fallback tasks shelf", func() bool { return h.hasText("Tasks, 1 of 4 done") })
	h.until("fallback stored", func() bool {
		v := h.a.views[todoFallbackTestSessionID]
		return v != nil && len(v.fallbackTodosSig.Peek()) == 4
	})
	waitTodoFallbackLoadSettled(t, h)
	sess := h.a.ctl.Store().Session(todoFallbackTestSessionID)
	msgs := sess.Messages()
	short := append(msgs[:0:0], msgs[len(msgs)-2:]...)
	h.a.ctl.Store().MarkAllNotLoaded()
	h.frame()
	h.a.ctl.Store().LoadSession(todoFallbackTestSessionID, short, session.LoadOptions{
		HasOlderMessages: false, LoadedMessageLimit: LoadedMessageLimit,
	})
	h.until("short reload clears fallback", func() bool {
		s := h.a.ctl.Store().Session(todoFallbackTestSessionID)
		v := h.a.views[todoFallbackTestSessionID]
		return s != nil && s.LoadState() == session.Loaded && !s.HasOlderMessages() &&
			v != nil && len(v.fallbackTodosSig.Peek()) == 0 && !h.hasText("Tasks,")
	})
	if n := reads.Load(); n != 1 {
		t.Fatalf("short reload read the transcript %d times, want 1", n)
	}
	h.assertClean()
}

func TestTodoFallbackInflightReadDroppedAfterShortReload(t *testing.T) {
	file := writeTodoStateTestFile(t,
		`{"type":"todo_state","todos":{"todos":[{"id":"1","status":"completed","content":"Check login","priority":"high"},{"id":"2","status":"in_progress","content":"Fix it","priority":"high"},{"id":"3","status":"pending","content":"Run tests","priority":"high"},{"id":"4","status":"pending","content":"Ship it","priority":"high"}]}}`,
	)
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }
	defer release()
	started := make(chan struct{})
	var startedOnce sync.Once
	var reads atomic.Int32
	h := startHarnessGateway(t, longTodoScenario(longTodoMessages(405)), "", "", func(o *gateway.Options) {
		prev := o.FindSessionFile
		o.FindSessionFile = func(id string) string {
			reads.Add(1)
			if id == todoFallbackTestSessionID {
				startedOnce.Do(func() { close(started) })
				<-releaseCh
			}
			return prev(id)
		}
	}, nil)
	h.mu.Lock()
	h.transcripts[todoFallbackTestSessionID] = file
	h.mu.Unlock()
	h.a.Go(Route{Name: "session", SessionID: todoFallbackTestSessionID})
	h.until("fallback lookup started", func() bool {
		select {
		case <-started:
			return true
		default:
			return false
		}
	})
	waitTodoFallbackLoadSettled(t, h)
	sess := h.a.ctl.Store().Session(todoFallbackTestSessionID)
	msgs := sess.Messages()
	short := append(msgs[:0:0], msgs[len(msgs)-2:]...)
	h.a.ctl.Store().MarkAllNotLoaded()
	h.frame()
	h.a.ctl.Store().LoadSession(todoFallbackTestSessionID, short, session.LoadOptions{
		HasOlderMessages: false, LoadedMessageLimit: LoadedMessageLimit,
	})
	h.until("short reload while fallback read is in flight", func() bool {
		s := h.a.ctl.Store().Session(todoFallbackTestSessionID)
		v := h.a.views[todoFallbackTestSessionID]
		return s != nil && s.LoadState() == session.Loaded && !s.HasOlderMessages() &&
			v != nil && len(v.fallbackTodosSig.Peek()) == 0
	})
	release()
	deadline := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(deadline) {
		h.frame()
		time.Sleep(10 * time.Millisecond)
	}
	v := h.a.views[todoFallbackTestSessionID]
	if len(v.fallbackTodosSig.Peek()) != 0 {
		t.Fatalf("in-flight read wrote stale fallback after short reload: %+v", v.fallbackTodosSig.Peek())
	}
	if h.hasText("Tasks,") {
		t.Fatalf("stale tasks shelf shown after short reload: %q", h.tt.Texts())
	}
	if n := reads.Load(); n != 1 {
		t.Fatalf("transcript lookups = %d, want 1", n)
	}
	h.assertClean()
}

func TestTodoFallbackReloadReadErrorClearsStale(t *testing.T) {
	file := writeTodoStateTestFile(t,
		`{"type":"todo_state","todos":{"todos":[{"id":"1","status":"completed","content":"Check login","priority":"high"},{"id":"2","status":"in_progress","content":"Fix it","priority":"high"},{"id":"3","status":"pending","content":"Run tests","priority":"high"},{"id":"4","status":"pending","content":"Ship it","priority":"high"}]}}`,
	)
	h, reads := todoFallbackHarness(t, longTodoScenario(longTodoMessages(405)), file)
	h.a.Go(Route{Name: "session", SessionID: todoFallbackTestSessionID})
	h.until("fallback tasks shelf", func() bool { return h.hasText("Tasks, 1 of 4 done") })
	h.until("fallback stored", func() bool {
		v := h.a.views[todoFallbackTestSessionID]
		return v != nil && len(v.fallbackTodosSig.Peek()) == 4
	})
	waitTodoFallbackLoadSettled(t, h)
	sess := h.a.ctl.Store().Session(todoFallbackTestSessionID)
	msgs := sess.Messages()
	h.mu.Lock()
	h.transcripts[todoFallbackTestSessionID] = filepath.Join(t.TempDir(), "missing.jsonl")
	h.mu.Unlock()
	h.a.ctl.Store().MarkAllNotLoaded()
	h.frame()
	h.a.ctl.Store().LoadSession(todoFallbackTestSessionID, msgs, session.LoadOptions{
		HasOlderMessages: true, LoadedMessageLimit: LoadedMessageLimit,
	})
	h.until("reload read error clears stale fallback", func() bool {
		s := h.a.ctl.Store().Session(todoFallbackTestSessionID)
		v := h.a.views[todoFallbackTestSessionID]
		return s != nil && s.LoadState() == session.Loaded && s.HasOlderMessages() && len(s.Todos()) == 0 &&
			v != nil && reads.Load() == 2 && len(v.fallbackTodosSig.Peek()) == 0 && !h.hasText("Tasks,")
	})
	h.settle()
	if h.hasText("Tasks,") {
		t.Fatalf("stale tasks shelf survived read error: %q", h.tt.Texts())
	}
	h.assertClean()
}

func TestTodoFallbackLongSessionScreenshot(t *testing.T) {
	out := os.Getenv("DROI_TODO_FALLBACK_SHOT")
	if out == "" {
		t.Skip("set DROI_TODO_FALLBACK_SHOT to write the comparison image")
	}
	file := writeTodoStateTestFile(t,
		`{"type":"todo_state","todos":{"todos":[{"id":"1","status":"completed","content":"Check login","priority":"high"},{"id":"2","status":"in_progress","content":"Fix the token refresh","priority":"high"},{"id":"3","status":"pending","content":"Run the auth test suite","priority":"high"},{"id":"4","status":"pending","content":"Ship the fix","priority":"high"}]}}`,
	)
	h, _ := todoFallbackHarness(t, longTodoScenario(longTodoMessages(405)), file)
	h.a.Go(Route{Name: "session", SessionID: todoFallbackTestSessionID})
	h.until("fallback tasks shelf", func() bool { return h.hasText("Tasks, 1 of 4 done") })
	h.tt.Resize(1280, 900)
	h.settle()
	collapsed := h.tt.Image()
	h.click("Tasks, 1 of 4 done")
	h.until("fallback todo rows", func() bool {
		return h.hasText("Check login") && h.hasText("Fix the token refresh") &&
			h.hasText("Run the auth test suite") && h.hasText("Ship the fix")
	})
	h.settle()
	expanded := h.tt.Image()
	writePNG(out, sideBySide(collapsed, expanded))
}

func sideBySide(a, b image.Image) image.Image {
	ab, bb := a.Bounds(), b.Bounds()
	const gap = 12
	width := ab.Dx() + gap + bb.Dx()
	height := max(ab.Dy(), bb.Dy())
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(out, out.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(out, image.Rect(0, 0, ab.Dx(), ab.Dy()), a, ab.Min, draw.Src)
	draw.Draw(out, image.Rect(ab.Dx()+gap, 0, ab.Dx()+gap+bb.Dx(), bb.Dy()), b, bb.Min, draw.Src)
	return out
}

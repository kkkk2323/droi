package sessionview

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	droid "github.com/kkkk2323/droid-sdk-go"
	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

func trimTestMsg(id, role, text string) protocol.FactoryDroidMessage {
	raw, _ := json.Marshal(map[string]any{"type": "text", "text": text})
	return protocol.FactoryDroidMessage{
		ID:      id,
		Role:    protocol.MessageRole(role),
		Content: []protocol.ContentBlock{{Type: protocol.ContentBlockTypeText, Raw: raw}},
	}
}

func trimTestTurns(turns, perTurn int) []protocol.FactoryDroidMessage {
	var msgs []protocol.FactoryDroidMessage
	n := 0
	for turn := range turns {
		n++
		msgs = append(msgs, trimTestMsg(fmt.Sprintf("u%d", turn), "user", fmt.Sprintf("turn %d", turn)))
		for k := 1; k < perTurn; k++ {
			n++
			msgs = append(msgs, trimTestMsg(fmt.Sprintf("a%d-%d", turn, k), "assistant", "work"))
		}
	}
	return msgs
}

func firstKeptTurn(t *testing.T, msgs []protocol.FactoryDroidMessage, keep int) (int, int) {
	t.Helper()
	from := len(msgs) - keep
	if from < 0 || from >= len(msgs) {
		t.Fatalf("keep %d out of %d messages", keep, len(msgs))
	}
	if !transcript.IsUserTurnStartAt(msgs, from) {
		t.Fatalf("kept window starts at %d, not a user turn start", from)
	}
	turns := 0
	for i := from; i < len(msgs); i++ {
		if transcript.IsUserTurnStartAt(msgs, i) {
			turns++
		}
	}
	return from, turns
}

func TestSafeTrimKeep(t *testing.T) {
	t.Run("no user turns keeps all", func(t *testing.T) {
		msgs := []protocol.FactoryDroidMessage{
			trimTestMsg("a1", "assistant", "hi"),
			trimTestMsg("t1", "tool", "ok"),
		}
		if got := safeTrimKeep(msgs); got != len(msgs) {
			t.Fatalf("keep = %d, want %d", got, len(msgs))
		}
	})
	t.Run("one turn keeps it whole", func(t *testing.T) {
		msgs := []protocol.FactoryDroidMessage{trimTestMsg("u1", "user", "go")}
		for i := range 40 {
			msgs = append(msgs, trimTestMsg(fmt.Sprintf("a%d", i), "assistant", "work"))
		}
		if got := safeTrimKeep(msgs); got != len(msgs) {
			t.Fatalf("keep = %d, want %d", got, len(msgs))
		}
	})
	t.Run("short session keeps every turn", func(t *testing.T) {
		msgs := trimTestTurns(2, 5)
		if got := safeTrimKeep(msgs); got != len(msgs) {
			t.Fatalf("keep = %d, want %d", got, len(msgs))
		}
	})
	t.Run("keeps at least 400 messages and 3 turns", func(t *testing.T) {
		msgs := trimTestTurns(20, 25)
		keep := safeTrimKeep(msgs)
		if keep < LoadedMessageLimit {
			t.Fatalf("keep = %d, want at least %d", keep, LoadedMessageLimit)
		}
		from, turns := firstKeptTurn(t, msgs, keep)
		if from != 100 || turns != 16 {
			t.Fatalf("from = %d turns = %d, want 100 and 16", from, turns)
		}
	})
	t.Run("big active turn is never cut", func(t *testing.T) {
		msgs := trimTestTurns(5, 10)
		userAt := len(msgs)
		msgs = append(msgs, trimTestMsg("u-big", "user", "核对一下主题里所有写死的颜色"))
		for i := range 2000 {
			msgs = append(msgs, trimTestMsg(fmt.Sprintf("a-big-%d", i), "assistant", "read"))
		}
		keep := safeTrimKeep(msgs)
		if keep < 2001 {
			t.Fatalf("keep = %d, want the whole active turn", keep)
		}
		from, turns := firstKeptTurn(t, msgs, keep)
		if from > userAt {
			t.Fatalf("kept window starts at %d, after the active turn's question at %d", from, userAt)
		}
		if turns < recentTurns {
			t.Fatalf("turns = %d, want at least %d", turns, recentTurns)
		}
	})
	t.Run("leading non-user messages are trimmed to the first turn", func(t *testing.T) {
		msgs := []protocol.FactoryDroidMessage{
			trimTestMsg("s1", "system", "setup"),
			trimTestMsg("s2", "system", "setup"),
			trimTestMsg("u1", "user", "go"),
			trimTestMsg("a1", "assistant", "ok"),
		}
		if got := safeTrimKeep(msgs); got != len(msgs)-2 {
			t.Fatalf("keep = %d, want %d", got, len(msgs)-2)
		}
	})
}

const trimQuestion = "核对一下主题里所有写死的颜色，把该收进 token 的地方整理出来。"

// bigTurnScenario is oldTurns turns, earlyTurns short turns and one active
// turn of 1,620 tool messages: past keepLoadedAtEnd, so trimAtEnd runs on it.
func bigTurnScenario(oldTurns, earlyTurns int) fakedaemon.Scenario {
	var msgs []fakedaemon.Message
	for turn := 1; turn <= oldTurns; turn++ {
		msgs = append(msgs,
			fakedaemon.Message{Role: "user", Text: fmt.Sprintf("Old turn %d", turn)},
			fakedaemon.Message{Role: "assistant", Text: fmt.Sprintf("Old done %d.", turn)},
		)
	}
	for turn := 1; turn <= earlyTurns; turn++ {
		msgs = append(msgs,
			fakedaemon.Message{Role: "user", Text: fmt.Sprintf("Earlier turn %d", turn)},
			fakedaemon.Message{Role: "assistant", Text: fmt.Sprintf("Done %d.", turn)},
		)
	}
	msgs = append(msgs, fakedaemon.Message{Role: "user", Text: trimQuestion})
	for i := range 810 {
		use := fmt.Sprintf("n-%04d", i)
		msgs = append(msgs,
			fakedaemon.Message{Role: "assistant", Content: []map[string]any{
				{"type": "tool_use", "id": use, "name": "Read", "input": map[string]any{"file_path": fmt.Sprintf("/repo/file%d.go", i)}},
			}},
			fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": use, "content": "ok"}}},
		)
	}
	return fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{
		Title: "Big turn", Cwd: "/Users/dev/theme", Messages: msgs,
	}}}
}

func entryHasText(entries []*transcript.Entry, sub string) bool {
	for _, e := range entries {
		for _, b := range e.Blocks {
			if b.Kind == transcript.Text && b.Text == sub {
				return true
			}
		}
	}
	return false
}

func TestTrimAtEndIsDebouncedOnABigActiveTurn(t *testing.T) {
	h := newHarness(t, bigTurnScenario(0, 1))
	h.until("the top-up", func() bool {
		s := h.ctl.Store().Session(h.v.ID())
		return s != nil && s.MessageCount() == 1623 && !h.v.Busy() && entryHasText(h.v.Entries(), trimQuestion)
	})
	s := h.ctl.Store().Session(h.v.ID())
	h.frame()
	n := s.MessageCount()
	h.v.trimAfter = 0
	h.v.trimAtEnd()
	if s.MessageCount() != n {
		t.Fatalf("trimAtEnd cut the active turn: %d messages, want %d", s.MessageCount(), n)
	}
	if h.v.trimAfter != n+olderPage {
		t.Fatalf("trimAfter = %d, want %d", h.v.trimAfter, n+olderPage)
	}
	h.v.trimAtEnd()
	if h.v.trimAfter != n+olderPage || s.MessageCount() != n {
		t.Fatalf("trimAtEnd scanned again below the debounce: trimAfter %d count %d", h.v.trimAfter, s.MessageCount())
	}

	// A new user message resets the debounce.
	now := time.Now().UnixMilli()
	parent := lastMsgID(s.Messages())
	m := map[string]any{"id": "live-user-1", "parentId": parent, "role": "user", "createdAt": now, "updatedAt": now, "visibility": "both",
		"content": []any{map[string]any{"type": "text", "text": "next question"}}}
	if err := h.d.Notify(h.v.ID(), map[string]any{"type": "create_message", "message": m}); err != nil {
		t.Fatal(err)
	}
	h.until("the new user entry", func() bool { return entryHasText(h.v.Entries(), "next question") })
	if h.v.trimAfter != 0 {
		t.Fatalf("a new user message left trimAfter = %d, want 0", h.v.trimAfter)
	}

	// The first user entry after a release also resets the debounce.
	h.v.lastUserEntryID = ""
	h.v.trimAfter = 1234
	m2 := map[string]any{"id": "live-user-2", "parentId": "live-user-1", "role": "user", "createdAt": now + 1, "updatedAt": now + 1, "visibility": "both",
		"content": []any{map[string]any{"type": "text", "text": "first after release"}}}
	if err := h.d.Notify(h.v.ID(), map[string]any{"type": "create_message", "message": m2}); err != nil {
		t.Fatal(err)
	}
	h.until("the first user entry", func() bool { return entryHasText(h.v.Entries(), "first after release") })
	if h.v.trimAfter != 0 {
		t.Fatalf("the first user entry left trimAfter = %d, want 0", h.v.trimAfter)
	}
}

func TestReleaseKeepsTheActiveTurnWhole(t *testing.T) {
	h := newHarness(t, bigTurnScenario(200, 5))
	h.until("the top-up", func() bool {
		s := h.ctl.Store().Session(h.v.ID())
		return s != nil && s.MessageCount() >= 1620 && !h.v.Busy() && entryHasText(h.v.Entries(), trimQuestion)
	})
	s := h.ctl.Store().Session(h.v.ID())
	h.frame()
	h.v.Release()
	msgs := s.Messages()
	if len(msgs) < 1620 {
		t.Fatalf("Release left %d messages, want the active turn whole (1620+)", len(msgs))
	}
	if !transcript.IsUserTurnStartAt(msgs, 0) {
		t.Fatal("Release left a window that does not start at a user turn")
	}
	found := false
	for _, m := range msgs {
		if m.Role != protocol.MessageRoleUser || len(m.Content) == 0 || m.Content[0].Type != protocol.ContentBlockTypeText {
			continue
		}
		var t0 struct{ Text string }
		_ = json.Unmarshal(m.Content[0].Raw, &t0)
		if t0.Text == trimQuestion {
			found = true
		}
	}
	if !found {
		t.Fatal("Release dropped the active turn's question")
	}
	if !s.HasOlderMessages() {
		t.Fatal("Release dropped the older messages")
	}
}

// reviewer509Scenario is the window the review reproduced: an old turn, a
// big question with 500 assistant messages, and three short turns. A 400
// message load starts in the middle of the big turn while already holding
// three visible user turns.
func reviewer509Scenario() fakedaemon.Scenario {
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "Old question"},
		{Role: "assistant", Text: "Old answer"},
		{Role: "user", Text: "Big question"},
	}
	for i := range 500 {
		msgs = append(msgs, fakedaemon.Message{Role: "assistant", Text: fmt.Sprintf("big work %d", i)})
	}
	for turn := 1; turn <= 3; turn++ {
		msgs = append(msgs,
			fakedaemon.Message{Role: "user", Text: fmt.Sprintf("Short %d", turn)},
			fakedaemon.Message{Role: "assistant", Text: fmt.Sprintf("Done %d", turn)},
		)
	}
	return fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Mid turn", Cwd: "/repo", Messages: msgs}}}
}

func TestAutoTopUpStopsOnTheRetainedWindow(t *testing.T) {
	h := newHarness(t, reviewer509Scenario())
	h.until("the top-up", func() bool {
		s := h.ctl.Store().Session(h.v.ID())
		return s != nil && !h.v.Busy() && entryHasText(h.v.Entries(), "Big question") && s.MessageCount() >= LoadedMessageLimit
	})
	s := h.ctl.Store().Session(h.v.ID())
	msgs := s.Messages()
	if len(msgs) < LoadedMessageLimit {
		t.Fatalf("retained %d messages, want at least %d", len(msgs), LoadedMessageLimit)
	}
	if !transcript.IsUserTurnStartAt(msgs, 0) {
		t.Fatalf("retained window starts at %s, not a user turn", trimTestText(msgs[0]))
	}
	if turns := countUserTurns(msgs); turns < recentTurns {
		t.Fatalf("retained %d turns, want at least %d", turns, recentTurns)
	}
	if !entryHasText(h.v.Entries(), "Big question") {
		t.Fatal("the big question is not in the transcript")
	}
}

func trimTestText(m protocol.FactoryDroidMessage) string {
	if len(m.Content) == 0 {
		return string(m.Role)
	}
	var t struct{ Text string }
	_ = json.Unmarshal(m.Content[0].Raw, &t)
	return t.Text
}

// midTurnBoundaryScenario is 900 messages whose 600-message tail starts in
// the middle of an earlier turn and has a safe boundary 50 messages in.
func midTurnBoundaryScenario() fakedaemon.Scenario {
	var msgs []fakedaemon.Message
	for i := range 2 {
		msgs = append(msgs,
			fakedaemon.Message{Role: "user", Text: fmt.Sprintf("Old question %d", i)},
			fakedaemon.Message{Role: "assistant", Text: fmt.Sprintf("Old answer %d", i)},
		)
	}
	msgs = append(msgs, fakedaemon.Message{Role: "user", Text: "Huge earlier question"})
	for i := range 295 {
		msgs = append(msgs, fakedaemon.Message{Role: "assistant", Text: fmt.Sprintf("earlier work %d", i)})
	}
	for i := range 50 {
		msgs = append(msgs, fakedaemon.Message{Role: "assistant", Text: fmt.Sprintf("earlier tail %d", i)})
	}
	msgs = append(msgs, fakedaemon.Message{Role: "user", Text: "Question one"})
	for i := range 200 {
		msgs = append(msgs, fakedaemon.Message{Role: "assistant", Text: fmt.Sprintf("q1 work %d", i)})
	}
	msgs = append(msgs, fakedaemon.Message{Role: "user", Text: "Question two"})
	for range 100 {
		msgs = append(msgs, fakedaemon.Message{Role: "assistant", Text: "q2 work"})
	}
	msgs = append(msgs, fakedaemon.Message{Role: "user", Text: "Question three"})
	for range 100 {
		msgs = append(msgs, fakedaemon.Message{Role: "assistant", Text: "q3 work"})
	}
	msgs = append(msgs, fakedaemon.Message{Role: "user", Text: "Question four"})
	for range 146 {
		msgs = append(msgs, fakedaemon.Message{Role: "assistant", Text: "q4 work"})
	}
	return fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Mid boundary", Cwd: "/repo", Messages: msgs}}}
}

func newTrimView(t *testing.T, sc fakedaemon.Scenario, limit int64, withEnv func(*Env), withView func(*View)) (*View, *controller.Controller, *session.Session, context.Context) {
	t.Helper()
	d := fakedaemon.Start(t, sc)
	ctl := controller.New(controller.Config{
		URL:                 d.URL,
		Credential:          func(context.Context) (*droid.Credential, error) { return &droid.Credential{APIKey: "fk-test"}, nil },
		DefaultMessageLimit: LoadedMessageLimit,
	})
	t.Cleanup(func() { ctl.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	if err := ctl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	id := d.Sessions[0].SessionID
	k := kit.New(theme.Parse("light"), theme.FontChoice(""), theme.TextSize(""), 1)
	env := Env{Controller: ctl, Ctx: ctx, Kit: func() *kit.Kit { return k }}
	if withEnv != nil {
		withEnv(&env)
	}
	v := New(id, env)
	if withView != nil {
		withView(v)
	}
	if _, err := ctl.LoadSession(ctx, protocol.LoadSessionParams{SessionID: id, MessageLimit: &limit}); err != nil {
		t.Fatal(err)
	}
	return v, ctl, ctl.Store().Session(id), ctx
}

func TestFetchOlderContextKeepsMessagesStreamedDuringTopUp(t *testing.T) {
	limit := int64(600)
	v, ctl, sess, ctx := newTrimView(t, midTurnBoundaryScenario(), limit, nil, nil)
	cl, err := ctl.Client()
	if err != nil {
		t.Fatal(err)
	}
	store := ctl.Store()
	if _, ok := sess.OlderMessagesCursor(); !ok {
		t.Fatal("no older cursor")
	}
	msgsBefore := sess.Messages()
	parent := lastMsgID(msgsBefore)
	lastAt := msgsBefore[len(msgsBefore)-1].CreatedAt
	injected := false
	fetch := func(cur string) (*protocol.GetSessionMessagesResult, error) {
		pageLimit := float64(olderPage)
		res, err := cl.GetSessionMessages(ctx, protocol.GetSessionMessagesParams{SessionID: v.ID(), Cursor: cur, Limit: &pageLimit})
		if err != nil || injected {
			return res, err
		}
		injected = true
		for i := 1; i <= 3; i++ {
			block, _ := protocol.NewContentBlock(map[string]any{"type": "text", "text": fmt.Sprintf("streamed delta %d", i)})
			m := protocol.FactoryDroidMessage{
				ID: fmt.Sprintf("delta-%d", i), ParentID: parent, Role: protocol.MessageRoleAssistant,
				Visibility: protocol.MessageVisibilityBoth, Content: []protocol.ContentBlock{block},
				CreatedAt: lastAt + float64(i), UpdatedAt: lastAt + float64(i),
			}
			parent = m.ID
			notifyStore(t, store, v.ID(), protocol.CreateMessageNotification{Type: "create_message", Message: m})
		}
		return res, nil
	}
	v.fetchOlderContextWith(store, sess, 5, fetch)
	msgs := sess.Messages()
	if len(msgs) < LoadedMessageLimit {
		t.Fatalf("retained %d messages, want at least %d", len(msgs), LoadedMessageLimit)
	}
	if !transcript.IsUserTurnStartAt(msgs, 0) || trimTestText(msgs[0]) != "Question one" {
		t.Fatalf("first kept message = %q, want the Question one turn start", trimTestText(msgs[0]))
	}
	if got := trimTestText(msgs[len(msgs)-1]); got != "streamed delta 3" {
		t.Fatalf("last message = %q, the streamed messages were lost", got)
	}
	foundQuestion := false
	q4 := 0
	for _, m := range msgs {
		switch trimTestText(m) {
		case "Question four":
			foundQuestion = true
		case "q4 work":
			if foundQuestion {
				q4++
			}
		}
	}
	if !foundQuestion || q4 != 146 {
		t.Fatalf("active turn Question four is not whole: found=%v q4=%d", foundQuestion, q4)
	}
}

func TestTopUpAtPageCapKeepsOlderAvailable(t *testing.T) {
	limit := int64(LoadedMessageLimit)
	v, ctl, sess, ctx := newTrimView(t, reviewer509Scenario(), limit, nil, nil)
	cl, err := ctl.Client()
	if err != nil {
		t.Fatal(err)
	}
	cursor, ok := sess.OlderMessagesCursor()
	if !ok {
		t.Fatal("no older cursor")
	}
	fetch := func(cur string) (*protocol.GetSessionMessagesResult, error) {
		pageLimit := float64(olderPage)
		return cl.GetSessionMessages(ctx, protocol.GetSessionMessagesParams{SessionID: v.ID(), Cursor: cur, Limit: &pageLimit})
	}
	v.fetchOlderContextWith(ctl.Store(), sess, 1, fetch)
	if got := sess.MessageCount(); got != LoadedMessageLimit {
		t.Fatalf("capped top-up changed the Store to %d messages, want %d", got, LoadedMessageLimit)
	}
	if !sess.HasOlderMessages() {
		t.Fatal("capped top-up dropped HasOlderMessages")
	}
	if next, ok := sess.OlderMessagesCursor(); !ok || next == "" || next != cursor {
		t.Fatalf("older cursor = %q, ok=%v; want %q for Load previous messages", next, ok, cursor)
	}
}

func TestReleaseRequestedDuringTopUpRunsAfterItFinishes(t *testing.T) {
	limit := int64(600)
	var mu sync.Mutex
	var queue []func()
	drain := func() {
		for {
			mu.Lock()
			if len(queue) == 0 {
				mu.Unlock()
				return
			}
			fn := queue[0]
			queue = queue[1:]
			mu.Unlock()
			fn()
		}
	}
	started := make(chan struct{})
	unblock := make(chan struct{})
	v, _, _, _ := newTrimView(t, midTurnBoundaryScenario(), limit, func(env *Env) {
		env.Update = func(fn func()) {
			mu.Lock()
			queue = append(queue, fn)
			mu.Unlock()
		}
	}, func(v *View) {
		v.entries = []*transcript.Entry{{ID: "held"}}
		v.entriesSig.Set(v.entries)
		v.fetchOlderPage = func(string) (*protocol.GetSessionMessagesResult, error) {
			close(started)
			<-unblock
			return &protocol.GetSessionMessagesResult{}, nil
		}
	})
	v.Open()
	<-started
	v.Release()
	if len(v.Entries()) == 0 {
		t.Fatal("Release cleared the view while the top-up was still running")
	}
	v.mu.Lock()
	pending, busy := v.releasePending, v.olderLoading
	v.mu.Unlock()
	if !busy || !pending {
		t.Fatalf("release pending=%v olderLoading=%v, want both true", pending, busy)
	}
	close(unblock)
	deadline := time.Now().Add(8 * time.Second)
	for len(v.Entries()) != 0 {
		drain()
		if len(v.Entries()) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the deferred Release did not run after the top-up finished")
		}
		time.Sleep(10 * time.Millisecond)
	}
	v.mu.Lock()
	pending, checked := v.releasePending, v.contextChecked
	v.mu.Unlock()
	if pending || checked {
		t.Fatalf("after deferred Release: pending=%v contextChecked=%v, want false", pending, checked)
	}
	if strings.TrimSpace(v.ID()) == "" {
		t.Fatal("view lost its Session id")
	}
}

func TestCancelReleaseDuringTopUpKeepsShownTranscript(t *testing.T) {
	limit := int64(600)
	var mu sync.Mutex
	var queue []func()
	drain := func() {
		for {
			mu.Lock()
			if len(queue) == 0 {
				mu.Unlock()
				return
			}
			fn := queue[0]
			queue = queue[1:]
			mu.Unlock()
			fn()
		}
	}
	started := make(chan struct{})
	unblock := make(chan struct{})
	v, _, _, _ := newTrimView(t, midTurnBoundaryScenario(), limit, func(env *Env) {
		env.Update = func(fn func()) {
			mu.Lock()
			queue = append(queue, fn)
			mu.Unlock()
		}
	}, func(v *View) {
		v.entries = []*transcript.Entry{{ID: "held"}}
		v.entriesSig.Set(v.entries)
		v.fetchOlderPage = func(string) (*protocol.GetSessionMessagesResult, error) {
			close(started)
			<-unblock
			return &protocol.GetSessionMessagesResult{}, nil
		}
	})
	v.Open()
	<-started
	// Switching away while the top-up runs defers Release; switching back
	// before it finishes cancels that deferred Release.
	v.Release()
	v.mu.Lock()
	pending := v.releasePending
	v.mu.Unlock()
	if !pending {
		t.Fatal("Release during the top-up was not deferred")
	}
	// A hidden view's Open (a reconnect) must not clear the pending Release.
	v.Open()
	v.mu.Lock()
	pending = v.releasePending
	v.mu.Unlock()
	if !pending {
		t.Fatal("Open on a hidden view cleared the pending Release")
	}
	v.CancelRelease()
	v.Open()
	v.mu.Lock()
	pending = v.releasePending
	v.mu.Unlock()
	if pending {
		t.Fatal("CancelRelease did not clear the pending Release")
	}
	close(unblock)
	deadline := time.Now().Add(8 * time.Second)
	for {
		drain()
		entries := v.Entries()
		if len(entries) > 0 && entries[0].ID != "held" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the shown transcript was not rebuilt after top-up: %d entries", len(entries))
		}
		time.Sleep(10 * time.Millisecond)
	}
	drain()
	if entries := v.Entries(); len(entries) == 0 {
		t.Fatal("the shown transcript was cleared by a stale deferred Release")
	}
	v.mu.Lock()
	pending = v.releasePending
	v.mu.Unlock()
	if pending {
		t.Fatal("releasePending stayed set after the shown view kept its transcript")
	}
}

func lastMsgID(msgs []protocol.FactoryDroidMessage) string {
	if len(msgs) == 0 {
		return ""
	}
	return msgs[len(msgs)-1].ID
}

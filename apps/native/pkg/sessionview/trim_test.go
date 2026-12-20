package sessionview

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"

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
	if !transcript.IsUserTurnStart(msgs[from]) {
		t.Fatalf("kept window starts at %d, not a user turn start", from)
	}
	turns := 0
	for i := from; i < len(msgs); i++ {
		if transcript.IsUserTurnStart(msgs[i]) {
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
	s := h.ctl.Store().Session(h.v.ID())
	h.until("the top-up", func() bool {
		return s.MessageCount() == 1623 && !h.v.Busy() && entryHasText(h.v.Entries(), trimQuestion)
	})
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
}

func TestReleaseKeepsTheActiveTurnWhole(t *testing.T) {
	h := newHarness(t, bigTurnScenario(200, 5))
	s := h.ctl.Store().Session(h.v.ID())
	h.until("the top-up", func() bool {
		return s.MessageCount() >= 1620 && !h.v.Busy() && entryHasText(h.v.Entries(), trimQuestion)
	})
	h.frame()
	h.v.Release()
	msgs := s.Messages()
	if len(msgs) < 1620 {
		t.Fatalf("Release left %d messages, want the active turn whole (1620+)", len(msgs))
	}
	if !transcript.IsUserTurnStart(msgs[0]) {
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

func lastMsgID(msgs []protocol.FactoryDroidMessage) string {
	if len(msgs) == 0 {
		return ""
	}
	return msgs[len(msgs)-1].ID
}

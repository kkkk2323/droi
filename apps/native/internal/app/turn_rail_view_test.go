package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
)

func railScenario(turns int) fakedaemon.Scenario {
	var msgs []fakedaemon.Message
	for i := range turns {
		msgs = append(msgs, fakedaemon.Message{Role: "user", Text: fmt.Sprintf("Question %d", i)})
		msgs = append(msgs, fakedaemon.Message{Role: "assistant", Text: fmt.Sprintf("Answer %d.\n\n%s", i, strings.Repeat("A line of the answer that wraps.\n\n", 6))})
	}
	return fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Long", Cwd: "/Users/dev/acme-web", Messages: msgs}}}
}

// railCurrentMark returns the rail's active message number, or "".
func railCurrentMark(h *harness) string {
	for _, s := range h.tt.Texts() {
		if strings.HasPrefix(s, "Jump to message ") && strings.HasSuffix(s, ", current") {
			return strings.TrimSuffix(strings.TrimPrefix(s, "Jump to message "), ", current")
		}
	}
	return ""
}

// railWantedMark returns the message number the rail should highlight for the
// transcript's current reading entry.
func railWantedMark(t *testing.T, h *harness) string {
	t.Helper()
	v := h.a.views[h.a.Route().SessionID]
	items := v.rail.itemsIncremental(v.Entries(), unloadedUserMessages(v.rail.allSig.Peek(), v.Entries()))
	reading := -1
	if e := v.ReadingEntry(); e != nil {
		reading = v.entryIndex(e)
	}
	return fmt.Sprintf("%d", activeRailItem(items, reading)+1)
}

func assertRailFollowsReading(t *testing.T, h *harness, what string) {
	t.Helper()
	for range 3 {
		h.frame()
	}
	got, want := railCurrentMark(h), railWantedMark(t, h)
	if got != want {
		v := h.a.views[h.a.Route().SessionID]
		reading := "<nil>"
		if e := v.ReadingEntry(); e != nil {
			reading = fmt.Sprintf("%s %q", e.ID, entryText(e))
		}
		t.Fatalf("%s: current mark %s, want %s (reading %s)", what, got, want, reading)
	}
}

// The active turn-rail mark follows the transcript through wheel scrolling,
// stays on the first message when the lead row is in view, follows jumps
// while already away from the end, and returns to the last message at the end.
func TestTurnRailActiveMarkFollowsScrollAndJumps(t *testing.T) {
	h := newHarness(t, railScenario(40), "")
	h.tt.Resize(1400, 800)
	h.openSession("Long")
	h.until("the rail", func() bool { _, ok := h.tt.Find("Jump to message 1"); return ok })
	h.settle()
	if got := railCurrentMark(h); got != "40" {
		t.Fatalf("initial current mark = %q, want 40", got)
	}
	pt := ui.Point{X: 600, Y: 400}
	firstScrolled := ""
	for i := 1; i <= 6; i++ {
		h.tt.Scroll(pt, 0, -800)
		h.frame()
		h.frame()
		assertRailFollowsReading(t, h, fmt.Sprintf("scroll %d", i))
		cur := railCurrentMark(h)
		if cur == "40" {
			t.Fatalf("scroll %d left the mark at the last message", i)
		}
		if i == 1 {
			firstScrolled = cur
		}
	}
	if last := railCurrentMark(h); last == firstScrolled {
		t.Fatalf("the mark stayed at %q after six scroll steps (reading %q)", last, entryText(h.a.views[h.a.Route().SessionID].ReadingEntry()))
	}
	// With the lead row in view, first is 0: the mark must be the first message,
	// not fall back to the last one as an unknown reading entry.
	h.tt.Scroll(pt, 0, -100000)
	h.frame()
	h.frame()
	if got := railCurrentMark(h); got != "1" {
		t.Fatalf("at the top the current mark = %q, want 1", got)
	}
	assertRailFollowsReading(t, h, "scroll to top")
	// Jump while already scrolled away from the end: the previous scroll kept the
	// mark away from 40, so this only passes when the jump updates it too.
	h.click("Jump to message 10")
	h.settle()
	h.until("message 10 current", func() bool { return railCurrentMark(h) == "10" })
	v := h.a.views[h.a.Route().SessionID]
	if e := v.ReadingEntry(); e == nil || entryText(e) != "Question 9" {
		t.Fatalf("after jump 10 reading entry = %v, want Question 9", e)
	}
	h.tt.Scroll(pt, 0, 100000)
	h.frame()
	h.frame()
	h.settle()
	if got := railCurrentMark(h); got != "40" {
		t.Fatalf("back at the end the current mark = %q, want 40", got)
	}
}

// Expanding and scrolling a folded Thinking State keeps the active mark in
// sync with the first row in view.
func TestTurnRailActiveMarkFollowsFoldedTurnScroll(t *testing.T) {
	h := newHarness(t, railFoldScenario(30), "")
	h.tt.Resize(1400, 800)
	h.openSession("Folded")
	h.until("the rail", func() bool { _, ok := h.tt.Find("Jump to message 1"); return ok })
	h.settle()
	if got := railCurrentMark(h); got != "30" {
		t.Fatalf("initial current mark = %q, want 30", got)
	}
	pt := ui.Point{X: 600, Y: 400}
	for range 8 {
		h.tt.Scroll(pt, 0, -400)
		h.frame()
	}
	h.settle()
	assertRailFollowsReading(t, h, "scrolled middle")
	header, ok := h.findPrefix("Read 1 file")
	if !ok {
		t.Fatalf("no Thinking State header in %q", h.tt.Texts())
	}
	h.click(header)
	h.until("expanded Thinking State", func() bool { return h.hasText("Steps") })
	assertRailFollowsReading(t, h, "expanded Thinking State")
	h.tt.Scroll(pt, 0, -400)
	h.frame()
	h.frame()
	assertRailFollowsReading(t, h, "scrolled after expanding")
	h.tt.Scroll(pt, 0, 400)
	h.frame()
	h.frame()
	assertRailFollowsReading(t, h, "scrolled back")
	h.click(header)
	h.until("collapsed Thinking State", func() bool { return !h.hasText("Steps") })
	assertRailFollowsReading(t, h, "collapsed Thinking State")
}

func railFoldScenario(turns int) fakedaemon.Scenario {
	var msgs []fakedaemon.Message
	for i := range turns {
		use := fmt.Sprintf("r%d", i)
		msgs = append(msgs,
			fakedaemon.Message{Role: "user", Text: fmt.Sprintf("Question %d", i)},
			fakedaemon.Message{Role: "assistant", Content: []map[string]any{
				{"type": "thinking", "thinking": "Plan the read.", "signature": "sig"},
				{"type": "tool_use", "id": use, "name": "Read", "input": map[string]any{"file_path": fmt.Sprintf("pkg/file%d.go", i)}},
			}},
			fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": use, "content": "package pkg"}}},
			fakedaemon.Message{Role: "assistant", Text: fmt.Sprintf("Answer %d.\n\n%s", i, strings.Repeat("A line of the answer that wraps.\n\n", 4))},
		)
	}
	return fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Folded", Cwd: "/repo", Messages: msgs}}}
}

// A message from the middle of the unloaded range loads its pages and lands
// with its mark highlighted.
func TestTurnRailLoadsAnUnloadedMiddleMessage(t *testing.T) {
	const turns = 210
	h := newHarness(t, railScenario(turns), "")
	h.tt.Resize(1400, 800)
	h.openSession("Long")
	h.until("the rail", func() bool { _, ok := h.tt.Find("Jump to message 1"); return ok })
	h.until("the rail's whole list", func() bool {
		return len(h.a.views[h.a.Route().SessionID].rail.allSig.Peek()) == turns
	})
	h.settle()
	cur, _ := h.tt.Find(fmt.Sprintf("Jump to message %d, current", turns))
	pt := ui.Point{X: cur.X + cur.W - 4, Y: cur.Y + cur.H/2}
	h.tt.MoveTo(pt)
	h.tt.Scroll(pt, 0, -100000)
	h.frame()
	h.frame()
	first, ok := h.tt.Find("Jump to message 5")
	if !ok || first.H == 0 {
		t.Fatalf("message 5 is not in view: %+v", first)
	}
	h.click("Jump to message 5")
	h.until("message 5 current", func() bool { return railCurrentMark(h) == "5" })
	h.settle()
	if got := railCurrentMark(h); got != "5" {
		t.Fatalf("after loading message 5 the current mark = %q, want 5", got)
	}
	v := h.a.views[h.a.Route().SessionID]
	if e := v.ReadingEntry(); e == nil || entryText(e) != "Question 4" {
		t.Fatalf("reading entry after loading message 5 = %v, want Question 4", e)
	}
}
func TestTurnRailJumpsToAMessage(t *testing.T) {
	h := newHarness(t, railScenario(12), "")
	h.tt.Resize(1400, 800)
	h.openSession("Long")
	h.until("the rail", func() bool { _, ok := h.tt.Find("Jump to message 1"); return ok })
	h.settle()
	if _, ok := h.tt.Find("Jump to message 12, current"); !ok {
		t.Fatalf("the last message is not current: %q", h.tt.Texts())
	}
	h.tt.MoveTo(ui.Point{X: 0, Y: 0})
	r, _ := h.tt.Find("Jump to message 2")
	h.tt.MoveTo(ui.Point{X: r.X + r.W - 4, Y: r.Y + r.H/2})
	h.frame()
	if !h.hasText("Question 1") || !h.hasText("Answer 1.") {
		t.Errorf("no preview of message 2")
	}
	h.click("Jump to message 2")
	h.settle()
	h.settle()
	if _, ok := h.tt.Find("Jump to message 2, current"); !ok {
		t.Fatalf("the jump did not land on message 2: %q", h.tt.Texts())
	}
	// A second jump, while already away from the end, must move the mark too.
	h.click("Jump to message 4")
	h.settle()
	h.settle()
	if got := railCurrentMark(h); got != "4" {
		t.Fatalf("the second jump left the current mark at %q, want 4: %q", got, h.tt.Texts())
	}
	if e := h.a.views[h.a.Route().SessionID].ReadingEntry(); e == nil || entryText(e) != "Question 3" {
		t.Fatalf("after jump 4 reading entry = %v, want Question 3", e)
	}
}

// A message from before the loaded ones is on the rail too; a click loads
// the way to it.
func TestTurnRailLoadsAnOlderMessage(t *testing.T) {
	// Older pages than the transcript loads on its own at the first frame.
	h := newHarness(t, railScenario(LoadedMessageLimit), "")
	h.tt.Resize(1400, 800)
	h.openSession("Long")
	h.until("every message on the rail", func() bool { _, ok := h.tt.Find("Jump to message 1"); return ok })
	v := h.a.views[h.a.Route().SessionID]
	before := len(v.Entries())
	h.until("the rail's whole list", func() bool { return len(v.rail.allSig.Peek()) == LoadedMessageLimit })
	h.settle()
	// Scroll the rail to its first mark, the pointer over it.
	cur, _ := h.tt.Find(fmt.Sprintf("Jump to message %d, current", LoadedMessageLimit))
	pt := ui.Point{X: cur.X + cur.W - 4, Y: cur.Y + cur.H/2}
	h.tt.MoveTo(pt)
	h.tt.Scroll(pt, 0, -100000)
	h.frame()
	h.frame()
	first, ok := h.tt.Find("Jump to message 1")
	if !ok || first.H == 0 {
		t.Fatalf("the first mark is not in view: %+v", first)
	}
	h.click("Jump to message 1")
	h.until("the first message loaded", func() bool {
		return len(v.Entries()) > before && v.Entries()[0].User && entryText(v.Entries()[0]) == "Question 0"
	})
	h.settle()
	h.settle()
	if !h.hasText("Question 0") {
		t.Fatalf("the jump did not show the first message")
	}
	if got := railCurrentMark(h); got != "1" {
		t.Fatalf("after loading the first message the current mark = %q, want 1", got)
	}
	if e := v.ReadingEntry(); e == nil || entryText(e) != "Question 0" {
		t.Fatalf("after loading the first message reading entry = %v, want Question 0", e)
	}
}

package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
)

const replyFirstParagraph = "login() calls refreshToken() without awaiting it, so session() can run with the stale token."

func dragReplySelection(t *testing.T, h *harness, from, to ui.Point) {
	t.Helper()
	h.tt.Drag(from, to)
	h.frame()
}

func replyMenuAt(t *testing.T, h *harness, p ui.Point, item string) {
	t.Helper()
	h.tt.RightClickAt(p)
	h.frame()
	if err := h.tt.ChooseMenuItem(item); err != nil {
		t.Fatalf("%s: %v (menu %v)", item, err, h.tt.Menu())
	}
	h.frame()
}

// A selection inside a reply quotes only what it holds, with its Markdown,
// and appends it after a draft with the focus back in the composer.
func TestQuoteInMessageQuotesOnlySelectedMarkdown(t *testing.T) {
	h := newHarness(t, sessionsScenario(), "")
	h.openSession("Fix the login race")
	h.until("the reply", func() bool { return h.hasText("regression test") })
	h.settle()
	h.focusComposer()
	h.tt.Type("Draft")
	h.frame()
	r, ok := h.tt.Find(replyFirstParagraph)
	if !ok {
		t.Fatalf("no paragraph %q in %q", replyFirstParagraph, h.tt.Texts())
	}
	start := ui.Point{X: r.X + 1, Y: r.Y + r.H/2}
	end := ui.Point{X: r.X + r.W*0.4, Y: r.Y + r.H/2}
	dragReplySelection(t, h, start, end)
	inside := ui.Point{X: (start.X + end.X) / 2, Y: start.Y}
	replyMenuAt(t, h, inside, "Copy as Markdown")
	md := h.tt.Clipboard()
	if !strings.HasPrefix(md, "`login()` calls `refreshToken()`") || strings.Contains(md, "stale token") {
		t.Fatalf("selected Markdown %q is not the partial selection", md)
	}
	replyMenuAt(t, h, inside, "Quote in message")
	v := h.a.views[h.a.Route().SessionID]
	want := "Draft\n\n> " + strings.ReplaceAll(strings.TrimSpace(md), "\n", "\n> ") + "\n\n"
	if got := v.composer.textSig.Peek(); got != want {
		t.Fatalf("composer %q, want %q", got, want)
	}
	if !h.tt.Focused("Message") {
		t.Fatal("the composer does not have the focus after quoting")
	}
}

// A selection across paragraphs, a code block and a list quotes the same
// Markdown that Copy as Markdown copies.
func TestQuoteInMessageMatchesCopyAsMarkdownAcrossBlocks(t *testing.T) {
	h := newHarness(t, sessionsScenario(), "")
	h.openSession("Fix the login race")
	h.until("the reply", func() bool { return h.hasText("regression test") })
	h.settle()
	const first = "login() calls refreshToken() without awaiting it, so session() can run with the stale token."
	const last = "src/auth/login.test.ts: cover the expired-token path"
	from, ok := h.tt.Find(first)
	if !ok {
		t.Fatalf("no paragraph %q", first)
	}
	to, ok := h.tt.Find(last)
	if !ok {
		t.Fatalf("no list item %q", last)
	}
	start := ui.Point{X: from.X + 1, Y: from.Y + 4}
	end := ui.Point{X: to.X + to.W - 1, Y: to.Y + to.H - 4}
	dragReplySelection(t, h, start, end)
	inside := ui.Point{X: from.X + 8, Y: from.Y + from.H/2}
	replyMenuAt(t, h, inside, "Copy as Markdown")
	md := h.tt.Clipboard()
	if !strings.Contains(md, "```ts\n") || !strings.Contains(md, "- `src/auth/login.ts`") || !strings.Contains(md, "cover the expired-token path") {
		t.Fatalf("copied Markdown %q lacks the blocks", md)
	}
	replyMenuAt(t, h, inside, "Quote in message")
	v := h.a.views[h.a.Route().SessionID]
	want := "> " + strings.ReplaceAll(strings.TrimSpace(md), "\n", "\n> ") + "\n\n"
	if got := v.composer.textSig.Peek(); got != want {
		t.Fatalf("composer %q, want %q", got, want)
	}
}

// Right-clicking outside the selection clears it, as MyGo does, so Quote in
// message quotes the whole reply block.
func TestQuoteInMessageOutsideSelectionQuotesWholeReply(t *testing.T) {
	h := newHarness(t, sessionsScenario(), "")
	h.openSession("Fix the login race")
	h.until("the reply", func() bool { return h.hasText("regression test") })
	h.settle()
	r, ok := h.tt.Find(replyFirstParagraph)
	if !ok {
		t.Fatalf("no paragraph %q", replyFirstParagraph)
	}
	dragReplySelection(t, h, ui.Point{X: r.X + 1, Y: r.Y + r.H/2}, ui.Point{X: r.X + r.W*0.4, Y: r.Y + r.H/2})
	other, ok := h.tt.Find("I will add the missing await and a regression test:")
	if !ok {
		t.Fatal("no second paragraph")
	}
	replyMenuAt(t, h, ui.Point{X: other.X + 4, Y: other.Y + other.H/2}, "Quote in message")
	v := h.a.views[h.a.Route().SessionID]
	got := v.composer.textSig.Peek()
	if !strings.HasPrefix(got, "> `login()` calls `refreshToken()`") || !strings.Contains(got, "stale token") || !strings.Contains(got, "regression test:") {
		t.Fatalf("composer %q is not the whole reply block", got)
	}
}

// Quoting a whole reply without a selection removes visualization tags, as
// Copy as Markdown does.
func TestQuoteInMessageStripsVisualizationTagsForWholeReply(t *testing.T) {
	sc := sessionsScenario()
	sc.Sessions[2].Messages = []fakedaemon.Message{
		{Role: "user", Text: "Show the chart."},
		{Role: "assistant", Text: "Summary:\n\n<droid-visualization>\n<div class=\"vis-card\"><div class=\"vis-title\">Top-1 Accuracy</div></div>\n</droid-visualization>\n\nDone."},
	}
	h := newHarness(t, sc, "")
	h.openSession("Fix the login race")
	h.until("the visualization reply", func() bool { return h.hasText("Summary:") && h.hasText("Done.") })
	h.settle()
	if err := h.tt.RightClick("Summary:"); err != nil {
		t.Fatal(err)
	}
	h.frame()
	if err := h.tt.ChooseMenuItem("Quote in message"); err != nil {
		t.Fatal(err)
	}
	h.frame()
	v := h.a.views[h.a.Route().SessionID]
	got := v.composer.textSig.Peek()
	if strings.Contains(got, "<droid-visualization>") || !strings.Contains(got, "> Summary:") || !strings.Contains(got, "> Done.") {
		t.Fatalf("composer %q kept a visualization tag or lost the prose", got)
	}
}

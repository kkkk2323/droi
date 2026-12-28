package sessionview

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
)

func TestPlainComposerQuoteInMessageQuotesOnlySelectedMarkdown(t *testing.T) {
	sc := fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{
		Title: "Login", Cwd: "/Users/dev/acme-web",
		Messages: []fakedaemon.Message{
			{Role: "user", Text: "Why does login fail?"},
			{Role: "assistant", Text: "`login()` calls `refreshToken()` without awaiting it, so `session()` can run with the stale token."},
		},
	}}}
	h := newHarness(t, sc)
	h.until("the reply", func() bool { return h.hasText("stale token") })
	h.until("the composer", func() bool { _, ok := h.tt.Find("Message"); return ok })
	h.frame()
	if err := h.tt.Click("Message"); err != nil {
		t.Fatal(err)
	}
	h.frame()
	h.tt.Type("Draft")
	h.frame()
	const para = "login() calls refreshToken() without awaiting it, so session() can run with the stale token."
	r, ok := h.tt.Find(para)
	if !ok {
		t.Fatalf("no paragraph %q in %q", para, h.tt.Texts())
	}
	start := ui.Point{X: r.X + 1, Y: r.Y + r.H/2}
	end := ui.Point{X: r.X + r.W*0.4, Y: r.Y + r.H/2}
	h.tt.Drag(start, end)
	h.frame()
	inside := ui.Point{X: (start.X + end.X) / 2, Y: start.Y}
	h.tt.RightClickAt(inside)
	h.frame()
	if err := h.tt.ChooseMenuItem("Copy as Markdown"); err != nil {
		t.Fatal(err)
	}
	h.frame()
	md := h.tt.Clipboard()
	if !strings.HasPrefix(md, "`login()` calls `refreshToken()`") || strings.Contains(md, "stale token") {
		t.Fatalf("selected Markdown %q is not the partial selection", md)
	}
	h.tt.RightClickAt(inside)
	h.frame()
	if err := h.tt.ChooseMenuItem("Quote in message"); err != nil {
		t.Fatal(err)
	}
	h.frame()
	want := "Draft\n\n> " + strings.ReplaceAll(strings.TrimSpace(md), "\n", "\n> ") + "\n\n"
	if got := h.v.plain.text.Peek(); got != want {
		t.Fatalf("composer %q, want %q", got, want)
	}
	if !h.tt.Focused("Message") {
		t.Fatal("the plain composer does not have the focus after quoting")
	}
}

package sessionview

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

type replyImageFixture struct {
	tt       *ui.Tester
	m        *Markdown
	loads    atomic.Int32
	enlarged []string
}

func replyImagePNG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 60, G: 130, B: 210, A: 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(err)
	}
	return b.Bytes()
}

func replyImageBitmap(t *testing.T, w, h int) *ui.Bitmap {
	t.Helper()
	bm, err := ui.DecodeBitmap(replyImagePNG(w, h))
	if err != nil {
		t.Fatal(err)
	}
	return bm
}

func newReplyImageFixture(t *testing.T, th theme.Name, src *ui.Signal[string], streaming *ui.Signal[bool], load func(string) (ui.ImageSource, error)) *replyImageFixture {
	t.Helper()
	ui.TakeTurn(t)
	theme.RegisterFonts()
	k := kit.New(th, theme.FontChoice(""), theme.TextSize(""), 1)
	f := &replyImageFixture{}
	f.m = &Markdown{Load: func(url string) (ui.ImageSource, error) {
		f.loads.Add(1)
		if load == nil {
			return nil, errors.New("no loader")
		}
		return load(url)
	}}
	f.m.Enlarge = func(_ *ui.Bitmap, label string) {
		f.enlarged = append(f.enlarged, label)
	}
	o := f.m.Options(k, MarkdownStyle{Size: 13, Roomy: 15, Wide: true})
	v := &View{}
	f.tt = ui.NewTester(func() {
		k.BindTheme()
		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Padding(k.Px(20), k.Px(24)),
			s.Background(k.T.Background),
		).Children(func() {
			v.richReply(k, o, src.Get, func() bool { return !streaming.Get() }, streaming.Get)
		})
	}, 900, 640)
	t.Cleanup(func() { assertCleanReactive(t, f.tt) })
	f.tt.Frame()
	return f
}

func replyImageWait(t *testing.T, tt *ui.Tester, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s; texts=%q", what, tt.Texts())
		}
		time.Sleep(time.Millisecond)
		tt.Frame()
	}
}

func replyImageRoles(tt *ui.Tester) []string {
	var out []string
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleButton {
			out = append(out, n.Name)
		}
	}
	return out
}

func replyImageButton(tt *ui.Tester, name string) bool {
	for _, n := range replyImageRoles(tt) {
		if n == name {
			return true
		}
	}
	return false
}

func replyImageTextY(t *testing.T, tt *ui.Tester, part string) float32 {
	t.Helper()
	for _, a := range tt.AccessAll() {
		if strings.Contains(a.Name, part) && a.Bounds.H > 0 {
			return a.Bounds.Y
		}
	}
	t.Fatalf("no laid-out text %q in %+v", part, tt.AccessAll())
	return 0
}

// A screenshot on its own line after a heading, without a blank line,
// shows as the same enlargeable image as a standalone image paragraph.
func TestReplyImageOnOwnLineWithoutBlankLineRendersAsImage(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	src := ui.NewSignal("**1. 清洁能源默认态（MMSI `636025511`）**\n![清洁能源默认态](document://evidence/clean-fuel-default.png)")
	streaming := ui.NewSignal(false)
	f := newReplyImageFixture(t, theme.Light, src, streaming, func(url string) (ui.ImageSource, error) {
		if url != "document://evidence/clean-fuel-default.png" {
			t.Fatalf("LoadImage(%q)", url)
		}
		return replyImageBitmap(t, 800, 400), nil
	})
	replyImageWait(t, f.tt, "the image button", func() bool {
		return replyImageButton(f.tt, "清洁能源默认态")
	})
	if got := f.loads.Load(); got != 1 {
		t.Fatalf("loads = %d, want 1", got)
	}
	for _, text := range f.tt.Texts() {
		if strings.Contains(text, "[清洁能源默认态]") {
			t.Fatalf("the image stayed as text: %q", f.tt.Texts())
		}
	}
	img, ok := f.tt.Find("清洁能源默认态")
	if !ok || img.W < 150 || img.H <= 0 {
		t.Fatalf("image bounds = %+v (found %v)", img, ok)
	}
	if ratio := img.W / img.H; ratio < 1.9 || ratio > 2.1 {
		t.Fatalf("image lost its 2:1 shape: %+v", img)
	}
	if err := f.tt.Focus("清洁能源默认态"); err != nil {
		t.Fatal(err)
	}
	f.tt.Key(0, ui.KeyEnter)
	f.tt.Frame()
	if len(f.enlarged) != 1 || f.enlarged[0] != "清洁能源默认态" {
		t.Fatalf("enlarged = %v", f.enlarged)
	}
}

// Text before and after an image line without blank lines keeps its
// formatting, links and order.
func TestReplyMixedParagraphKeepsTextLinksAndOrder(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	src := ui.NewSignal("Intro **bold** and [link](https://example.com)\n![Shot](document://evidence/shot.png)\nAfter *italic* and [after](https://example.org)")
	streaming := ui.NewSignal(false)
	f := newReplyImageFixture(t, theme.Light, src, streaming, func(url string) (ui.ImageSource, error) {
		return replyImageBitmap(t, 400, 200), nil
	})
	replyImageWait(t, f.tt, "the image button", func() bool {
		return replyImageButton(f.tt, "Shot")
	})
	for _, want := range []string{"Intro", "bold", "link", "After", "italic", "after"} {
		if !f.tt.HasText(want) {
			t.Errorf("missing text %q in %q", want, f.tt.Texts())
		}
	}
	for _, link := range []string{"link", "after"} {
		if _, ok := f.tt.AccessByRole(ui.RoleLink, link); !ok {
			t.Errorf("missing link %q in %+v", link, f.tt.AccessAll())
		}
	}
	intro := replyImageTextY(t, f.tt, "Intro")
	shot, _ := f.tt.Find("Shot")
	after := replyImageTextY(t, f.tt, "After")
	if !(intro < shot.Y && shot.Y < after) {
		t.Fatalf("order changed: intro=%v shot=%v after=%v", intro, shot, after)
	}
}

func TestReplyMultipleImagesAndTextOrder(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	src := ui.NewSignal("![First](document://evidence/first.png)\nMiddle text\n![Second](document://evidence/second.png)\nTail text")
	streaming := ui.NewSignal(false)
	f := newReplyImageFixture(t, theme.Light, src, streaming, func(url string) (ui.ImageSource, error) {
		return replyImageBitmap(t, 300, 150), nil
	})
	replyImageWait(t, f.tt, "both images", func() bool {
		return replyImageButton(f.tt, "First") && replyImageButton(f.tt, "Second")
	})
	if got := f.loads.Load(); got != 2 {
		t.Fatalf("loads = %d, want 2", got)
	}
	first, _ := f.tt.Find("First")
	middle, _ := f.tt.Find("Middle text")
	second, _ := f.tt.Find("Second")
	tail, _ := f.tt.Find("Tail text")
	if !(first.Y < middle.Y && middle.Y < second.Y && second.Y < tail.Y) {
		t.Fatalf("order changed: first=%v middle=%v second=%v tail=%v", first, middle, second, tail)
	}
}

// An image inside a sentence stays the inline description it always was.
func TestReplyInlineImageInSentenceStaysText(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	src := ui.NewSignal("Before ![Mid](document://evidence/mid.png) after\n![Start](document://evidence/start.png) caption")
	streaming := ui.NewSignal(false)
	f := newReplyImageFixture(t, theme.Light, src, streaming, func(url string) (ui.ImageSource, error) {
		t.Fatalf("inline image loaded %q", url)
		return nil, nil
	})
	f.tt.Frame()
	f.tt.Frame()
	if got := f.loads.Load(); got != 0 {
		t.Fatalf("loads = %d, want 0", got)
	}
	for _, want := range []string{"[Mid]", "[Start]"} {
		if !f.tt.HasText(want) {
			t.Errorf("missing %q in %q", want, f.tt.Texts())
		}
	}
	if replyImageButton(f.tt, "Mid") || replyImageButton(f.tt, "Start") {
		t.Fatalf("inline images became buttons: %v", replyImageRoles(f.tt))
	}
}

func TestReplyImagesDoNotTouchCodeTablesQuotesLists(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	reply := strings.Join([]string{
		"Inline `![Inline](document://evidence/inline.png)` code.",
		"",
		"```md",
		"![Code](document://evidence/code.png)",
		"```",
		"",
		"| A | B |",
		"| --- | --- |",
		"| ![Cell](document://evidence/cell.png) | x |",
		"",
		"> Quote text",
		"> ![Quote](document://evidence/quote.png)",
		"",
		"- List text",
		"  ![List](document://evidence/list.png)",
	}, "\n")
	src := ui.NewSignal(reply)
	streaming := ui.NewSignal(false)
	f := newReplyImageFixture(t, theme.Light, src, streaming, func(url string) (ui.ImageSource, error) {
		return replyImageBitmap(t, 200, 100), nil
	})
	f.tt.Frame()
	f.tt.Frame()
	if got := f.loads.Load(); got != 0 {
		t.Fatalf("protected content loaded %d images: %v", got, replyImageRoles(f.tt))
	}
	for _, name := range []string{"Inline", "Code", "Cell", "Quote", "List"} {
		if replyImageButton(f.tt, name) {
			t.Errorf("%s became an image button", name)
		}
	}
	for _, want := range []string{"![Inline]", "![Code]", "Quote text", "List text"} {
		if !f.tt.HasText(want) {
			t.Errorf("missing protected text %q in %q", want, f.tt.Texts())
		}
	}
}

func TestReplyImageStreamingKeepsImageAndLoadsOnce(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	src := ui.NewSignal("Heading\n![Shot](document://evidence/shot.png")
	streaming := ui.NewSignal(true)
	release := make(chan struct{})
	f := newReplyImageFixture(t, theme.Light, src, streaming, func(url string) (ui.ImageSource, error) {
		<-release
		return replyImageBitmap(t, 500, 250), nil
	})
	src.Set("Heading\n![Shot](document://evidence/shot.png)")
	f.tt.Frame()
	replyImageWait(t, f.tt, "the pending image load", func() bool { return f.loads.Load() == 1 })
	src.Set("Heading\n![Shot](document://evidence/shot.png)\nAfter text")
	f.tt.Frame()
	if got := f.loads.Load(); got != 1 {
		t.Fatalf("loads while pending = %d, want 1", got)
	}
	close(release)
	replyImageWait(t, f.tt, "the streamed image", func() bool { return replyImageButton(f.tt, "Shot") })
	for _, step := range []string{
		"Heading\n![Shot](document://evidence/shot.png)\nAfter text **bold**",
		"Heading\n![Shot](document://evidence/shot.png)\nAfter text **bold** and more",
	} {
		src.Set(step)
		f.tt.Frame()
		if !replyImageButton(f.tt, "Shot") {
			t.Fatalf("the streamed image disappeared after %q: %q", step, f.tt.Texts())
		}
		if got := f.loads.Load(); got != 1 {
			t.Fatalf("loads after %q = %d, want 1", step, got)
		}
	}
	streaming.Set(false)
	f.tt.Frame()
	if !replyImageButton(f.tt, "Shot") {
		t.Fatalf("the image disappeared when streaming ended: %q", f.tt.Texts())
	}
	if got := f.loads.Load(); got != 1 {
		t.Fatalf("loads after done = %d, want 1", got)
	}
}

func TestReplyImageLoadFailureShowsMessageAfterLoading(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	src := ui.NewSignal("Title\n![Shot](document://evidence/missing.png)")
	streaming := ui.NewSignal(false)
	release := make(chan struct{})
	f := newReplyImageFixture(t, theme.Light, src, streaming, func(url string) (ui.ImageSource, error) {
		<-release
		return nil, errors.New("not found")
	})
	f.tt.Frame()
	f.tt.Frame()
	if f.tt.HasText("Couldn't load image") {
		t.Fatalf("failure flashed before the load failed: %q", f.tt.Texts())
	}
	if !f.tt.HasText("Shot") {
		t.Fatalf("the loading placeholder is missing: %q", f.tt.Texts())
	}
	close(release)
	replyImageWait(t, f.tt, "the failure message", func() bool {
		return f.tt.HasText("Couldn't load image: Shot")
	})
	if replyImageButton(f.tt, "Shot") {
		t.Fatalf("a failed image is still a button")
	}
}

func TestReplyImageLoadFailureMessagesAndEmptyAlt(t *testing.T) {
	prev := l10n.Code()
	defer l10n.Set(string(prev), "")
	cases := []struct {
		lang, alt, want string
	}{
		{"en", "Shot", "Couldn't load image: Shot"},
		{"en", "", "Couldn't load image"},
		{"zh-Hans", "截图", "图片无法加载：截图"},
		{"zh-Hans", "", "图片无法加载"},
	}
	for _, c := range cases {
		l10n.Set(c.lang, "")
		src := ui.NewSignal("![](document://evidence/missing.png)")
		if c.alt != "" {
			src.Set("![" + c.alt + "](document://evidence/missing.png)")
		}
		streaming := ui.NewSignal(false)
		f := newReplyImageFixture(t, theme.Light, src, streaming, func(url string) (ui.ImageSource, error) {
			return nil, errors.New("missing")
		})
		replyImageWait(t, f.tt, c.want, func() bool { return f.tt.HasText(c.want) })
		if c.alt == "" && (f.tt.HasText("Couldn't load image:") || f.tt.HasText("图片无法加载：")) {
			t.Errorf("%s empty alt kept the colon: %q", c.lang, f.tt.Texts())
		}
	}
}

func TestReplyCorruptImageShowsFailure(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	src := ui.NewSignal("![Broken](document://evidence/broken.png)")
	streaming := ui.NewSignal(false)
	f := newReplyImageFixture(t, theme.Light, src, streaming, func(url string) (ui.ImageSource, error) {
		return ui.DecodeBitmap([]byte("not an image"))
	})
	replyImageWait(t, f.tt, "the corrupt image failure", func() bool {
		return f.tt.HasText("Couldn't load image: Broken")
	})
	if replyImageButton(f.tt, "Broken") {
		t.Fatalf("a corrupt image became a button")
	}
}

func TestReplyImageFailureCanRetryOnRemount(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	ui.TakeTurn(t)
	theme.RegisterFonts()
	k := kit.New(theme.Light, theme.FontChoice(""), theme.TextSize(""), 1)
	var calls atomic.Int32
	m := &Markdown{Load: func(url string) (ui.ImageSource, error) {
		if calls.Add(1) == 1 {
			return nil, errors.New("not written yet")
		}
		return replyImageBitmap(t, 300, 150), nil
	}}
	m.Enlarge = func(*ui.Bitmap, string) {}
	o := m.Options(k, MarkdownStyle{Size: 13, Roomy: 15, Wide: true})
	v := &View{}
	render := func() *ui.Tester {
		tt := ui.NewTester(func() {
			k.BindTheme()
			ui.Column().Children(func() {
				v.richReply(k, o, func() string { return "![Later](document://evidence/later.png)" }, func() bool { return true }, func() bool { return false })
			})
		}, 600, 400)
		t.Cleanup(func() { assertCleanReactive(t, tt) })
		tt.Frame()
		return tt
	}
	first := render()
	replyImageWait(t, first, "the first failure", func() bool {
		return first.HasText("Couldn't load image: Later")
	})
	second := render()
	replyImageWait(t, second, "the retried image", func() bool {
		return replyImageButton(second, "Later")
	})
	if got := calls.Load(); got != 2 {
		t.Fatalf("loads = %d, want 2", got)
	}
}

func TestReplyRemoteHTTPImageKeepsPlaceholder(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	src := ui.NewSignal("![Remote](https://example.com/remote.png)")
	streaming := ui.NewSignal(false)
	f := newReplyImageFixture(t, theme.Light, src, streaming, func(url string) (ui.ImageSource, error) {
		return nil, errNotLocalImage
	})
	f.tt.Frame()
	f.tt.Frame()
	if !f.tt.HasText("Remote") {
		t.Fatalf("remote placeholder missing: %q", f.tt.Texts())
	}
	if f.tt.HasText("Couldn't load image") {
		t.Fatalf("remote image reported as a failure: %q", f.tt.Texts())
	}
	if replyImageButton(f.tt, "Remote") {
		t.Fatalf("remote image became a button: %v", replyImageRoles(f.tt))
	}
}

func TestReplyMixedImageCopyReplyKeepsRawMarkdown(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	reply := "**1. 清洁能源默认态（MMSI `636025511`）**\n![清洁能源默认态](/tmp/missing-reply-image.png)"
	h := newHarness(t, wideTableScenario(reply))
	h.until("the reply", func() bool { return h.hasText("清洁能源默认态") })
	if err := h.tt.Click("Copy reply"); err != nil {
		t.Fatal(err)
	}
	if got := h.tt.Clipboard(); got != reply {
		t.Errorf("Copy reply = %q, want raw Markdown %q", got, reply)
	}
}

package sessionview

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"

	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

func testImagePNG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 240, 160))
	for y := 0; y < 160; y++ {
		for x := 0; x < 240; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 120, A: 255})
		}
	}
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func testImageJPEG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 240, 160))
	for y := 0; y < 160; y++ {
		for x := 0; x < 240; x++ {
			img.Set(x, y, color.RGBA{R: 200, G: uint8(y), B: uint8(x), A: 255})
		}
	}
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func testImageGIF(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	img := image.NewPaletted(image.Rect(0, 0, 12, 8), color.Palette{
		color.RGBA{A: 255}, color.RGBA{R: 220, G: 40, B: 60, A: 255},
	})
	for i := range img.Pix {
		img.Pix[i] = uint8(i % 2)
	}
	if err := gif.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// hugePNGHeader declares a picture over imageDecodeMaxPixels without
// allocating its pixels.
func hugePNGHeader() []byte {
	var b bytes.Buffer
	b.Write([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a})
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], 20000)
	binary.BigEndian.PutUint32(ihdr[4:8], 20000)
	ihdr[8], ihdr[9], ihdr[10], ihdr[11], ihdr[12] = 8, 2, 0, 0, 0
	var chunk bytes.Buffer
	_ = binary.Write(&chunk, binary.BigEndian, uint32(len(ihdr)))
	chunk.WriteString("IHDR")
	chunk.Write(ihdr)
	_ = binary.Write(&chunk, binary.BigEndian, crc32.ChecksumIEEE(chunk.Bytes()[4:]))
	b.Write(chunk.Bytes())
	return b.Bytes()
}

func TestImageDragFileNameFormatAndLazyWrite(t *testing.T) {
	pngRaw, jpgRaw, gifRaw := testImagePNG(t), testImageJPEG(t), testImageGIF(t)
	long := strings.Repeat("x", 200)
	cases := []struct {
		name string
		file imageDragFile
		want string
		raw  []byte
	}{
		{"path stripped and format corrected", imageDragFile{name: "/tmp/secret/photo.jpeg", img: transcript.Image{MediaType: "image/jpeg", Data: base64.StdEncoding.EncodeToString(pngRaw)}}, "photo.png", pngRaw},
		{"windows path and jpeg", imageDragFile{name: `C:\Users\clive\Pictures\holiday.PNG`, img: transcript.Image{MediaType: "image/png", Data: base64.StdEncoding.EncodeToString(jpgRaw)}}, "holiday.jpg", jpgRaw},
		{"illegal characters removed", imageDragFile{name: `a:b*c?"<>|.png`, img: transcript.Image{MediaType: "image/png", Data: base64.StdEncoding.EncodeToString(gifRaw)}}, "abc.gif", gifRaw},
		{"missing name uses readable default", imageDragFile{img: transcript.Image{MediaType: "image/png", Data: base64.StdEncoding.EncodeToString(pngRaw)}}, "droi-image.png", pngRaw},
		{"reserved windows name", imageDragFile{name: "CON.png", img: transcript.Image{MediaType: "image/png", Data: base64.StdEncoding.EncodeToString(pngRaw)}}, "_CON.png", pngRaw},
		{"reserved windows base before dots", imageDragFile{name: "CON.tar.png", img: transcript.Image{MediaType: "image/png", Data: base64.StdEncoding.EncodeToString(pngRaw)}}, "_CON.tar.png", pngRaw},
		{"reserved windows device before dots", imageDragFile{name: "COM1.foo.png", img: transcript.Image{MediaType: "image/png", Data: base64.StdEncoding.EncodeToString(pngRaw)}}, "_COM1.foo.png", pngRaw},
		{"literal percent in local name stays", imageDragFile{name: "/tmp/100%20done.png", raw: pngRaw}, "100%20done.png", pngRaw},
		{"dot only uses default", imageDragFile{name: "../..", img: transcript.Image{MediaType: "image/jpeg", Data: base64.StdEncoding.EncodeToString(jpgRaw)}}, "droi-image.jpg", jpgRaw},
		{"long name bounded", imageDragFile{name: long + ".png", img: transcript.Image{MediaType: "image/png", Data: base64.StdEncoding.EncodeToString(pngRaw)}}, strings.Repeat("x", 120) + ".png", pngRaw},
		{"raw bytes preserve original format", imageDragFile{name: "checkout.jpg", raw: pngRaw}, "checkout.png", pngRaw},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.file
			promise, err := f.prepare()
			if err != nil {
				t.Fatalf("prepare: %v", err)
			}
			if promise.Name != tc.want {
				t.Fatalf("Name = %q, want %q", promise.Name, tc.want)
			}
			if strings.ContainsAny(promise.Name, `/\`) || strings.Contains(promise.Name, "secret") || strings.Contains(promise.Name, "Users") {
				t.Fatalf("Name leaks a path or separator: %q", promise.Name)
			}
			if promise.Write == nil {
				t.Fatal("promise has no Write")
			}
			// Writing happens only when the destination asks, and can happen
			// more than once.
			for range 2 {
				var out bytes.Buffer
				if err := promise.Write(context.Background(), &out); err != nil {
					t.Fatalf("Write: %v", err)
				}
				if !bytes.Equal(out.Bytes(), tc.raw) {
					t.Fatalf("written bytes differ: got %d, want %d", out.Len(), len(tc.raw))
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			var out bytes.Buffer
			if err := promise.Write(ctx, &out); !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled Write = %v, want context.Canceled", err)
			}
		})
	}
}

func TestImageDragRejectsBadAndOversizedImages(t *testing.T) {
	for name, f := range map[string]*imageDragFile{
		"invalid base64": {img: transcript.Image{Data: "not base64!"}},
		"not an image":   {img: transcript.Image{Data: base64.StdEncoding.EncodeToString([]byte("not an image"))}},
		"empty":          {},
		"oversized":      {raw: hugePNGHeader()},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := f.prepare(); err == nil {
				t.Fatal("prepare accepted an unusable image")
			}
		})
	}
	if _, err := (&imageDragFile{raw: hugePNGHeader()}).prepare(); !errors.Is(err, errImageTooLarge) {
		t.Fatalf("oversized image error = %v, want errImageTooLarge", err)
	}
	if _, err := DecodeImageBitmap(hugePNGHeader()); !errors.Is(err, errImageTooLarge) {
		t.Fatalf("display decode of oversized image = %v, want errImageTooLarge", err)
	}
}

func TestImageNameFromLocalPathKeepsLiteralPercent(t *testing.T) {
	if got := imageNameFromPath(`/repo/100%20done.png`); got != "100%20done.png" {
		t.Fatalf("imageNameFromPath = %q, want literal percent kept", got)
	}
	call := &transcript.ToolCall{Input: map[string]any{"file_path": `C:\shots\a%20b.png`}}
	if got := callImageName(call); got != "a%20b.png" {
		t.Fatalf("callImageName = %q, want literal percent kept", got)
	}
}

func TestImageDragCacheIsBoundedAndLRU(t *testing.T) {
	cache := &imageDragCache{maxEntries: 2, maxBytes: 12}
	file := func(name, raw string) *imageDragFile {
		return &imageDragFile{name: name, raw: []byte(raw)}
	}
	a, b, c := file("a", "1234"), file("b", "1234"), file("c", "1234")
	cache.remember("a", a)
	cache.remember("b", b)
	if cache.get("a") != a {
		t.Fatal("cache lost a")
	}
	cache.remember("c", c) // b is least recently used and leaves.
	if cache.get("b") != nil {
		t.Fatal("cache kept the least recently used entry")
	}
	if cache.get("a") != a || cache.get("c") != c {
		t.Fatal("cache lost the recent entries")
	}
	if cache.count() != 2 || cache.byteLen() != 8 {
		t.Fatalf("cache = %d entries, %d bytes; want 2, 8", cache.count(), cache.byteLen())
	}
	// Replacing an entry counts the new size only, and moves it to the front.
	a2 := file("a2", "123456")
	cache.remember("a", a2)
	if cache.get("a") != a2 || cache.count() != 2 || cache.byteLen() != 10 {
		t.Fatalf("replaced cache = %d entries, %d bytes", cache.count(), cache.byteLen())
	}
	d := file("d", "1234")
	cache.remember("d", d) // 6 + 4 + 4 > 12: c leaves.
	if cache.get("c") != nil || cache.get("a") != a2 || cache.get("d") != d {
		t.Fatal("byte limit did not evict the oldest entry")
	}
	if cache.byteLen() > 12 {
		t.Fatalf("cache bytes = %d, over limit", cache.byteLen())
	}
	cache.remember("big", file("big", "1234567890123"))
	if cache.get("big") != nil || cache.byteLen() > 12 {
		t.Fatalf("oversized entry entered cache: bytes=%d", cache.byteLen())
	}
	cache.clear()
	if cache.count() != 0 || cache.byteLen() != 0 {
		t.Fatalf("cleared cache = %d entries, %d bytes", cache.count(), cache.byteLen())
	}

	// The default Markdown cache keeps a bounded number of recent images.
	m := &Markdown{}
	for i := 0; i < imageDragCacheMaxEntries+1; i++ {
		m.rememberImageDrag(fmt.Sprintf("u%d", i), "x.png", []byte("x"))
	}
	if m.rawImages.count() != imageDragCacheMaxEntries {
		t.Fatalf("default cache entries = %d, want %d", m.rawImages.count(), imageDragCacheMaxEntries)
	}
	if m.imageDragFor("u0") != nil || m.imageDragFor(fmt.Sprintf("u%d", imageDragCacheMaxEntries)) == nil {
		t.Fatal("default cache did not evict the oldest image")
	}
}

func TestReleaseClearsMarkdownImageCaches(t *testing.T) {
	h := newHarness(t, replyScenario("Hello"))
	h.until("the reply", func() bool { return h.hasText("Hello") && !h.v.Busy() })
	h.v.md.rememberImageDrag("document://evidence/a.png", "a.png", []byte("bytes"))
	h.v.md.images.Store("document://evidence/a.png", &mdImageEntry{})
	if h.v.md.imageDragFor("document://evidence/a.png") == nil {
		t.Fatal("image drag bytes were not remembered")
	}
	h.v.Release()
	if h.v.md.imageDragFor("document://evidence/a.png") != nil {
		t.Fatal("Release kept image drag bytes")
	}
	if _, ok := h.v.md.images.Load("document://evidence/a.png"); ok {
		t.Fatal("Release kept decoded image entries")
	}
	if h.v.md.rawImages.count() != 0 {
		t.Fatalf("Release left %d drag entries", h.v.md.rawImages.count())
	}
}

type dragRecorder struct {
	mu     sync.Mutex
	calls  []dragCall
	err    error
	errCtx context.Context
}

type dragCall struct {
	ctx   context.Context
	files []transfer.FilePromise
	opts  mygo.FileDragOptions
}

func (r *dragRecorder) start(ctx context.Context, files []transfer.FilePromise, opts mygo.FileDragOptions) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		r.errCtx = ctx
		return r.err
	}
	r.calls = append(r.calls, dragCall{ctx: ctx, files: files, opts: opts})
	return nil
}

func (r *dragRecorder) failedContext(t *testing.T) context.Context {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.errCtx == nil {
		t.Fatal("no failed drag start recorded")
	}
	return r.errCtx
}

func (r *dragRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func (r *dragRecorder) last(t *testing.T) dragCall {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.calls) == 0 {
		t.Fatal("no file drag started")
	}
	return r.calls[len(r.calls)-1]
}

func dragPoint(tt *ui.Tester, p ui.Point, dx float32) {
	tt.PressButton(p, 0, 1)
	tt.MoveTo(ui.Point{X: p.X + dx, Y: p.Y})
	tt.ReleaseButton(ui.Point{X: p.X + dx, Y: p.Y}, 0)
	tt.Frame()
}

func TestImageDragControllerClickDragAndSuppression(t *testing.T) {
	raw := testImagePNG(t)
	bm, err := ui.DecodeBitmap(raw)
	if err != nil {
		t.Fatal(err)
	}
	rec := &dragRecorder{}
	ctrl := &imageDragController{start: rec.start, ctx: context.Background()}
	clicks := 0
	source := &imageDragFile{name: "/tmp/secret/pic.png", raw: raw}
	tt := ui.NewTester(func() {
		el := ui.Image(bm).Style(
			// 120x80 picture in a 200x200 window.
			s.Width(120), s.Height(80),
		)
		ctrl.attach(el, "pic", func() *imageDragFile { return source }, func() { clicks++ })
	}, 200, 200)
	tt.Frame()
	p := ui.Point{X: 60, Y: 40}

	tt.ClickAt(p)
	if clicks != 1 || rec.count() != 0 {
		t.Fatalf("click: clicks=%d drags=%d", clicks, rec.count())
	}
	// Moving less than the threshold stays a click.
	dragPoint(tt, p, 2)
	if clicks != 2 || rec.count() != 0 {
		t.Fatalf("small move: clicks=%d drags=%d", clicks, rec.count())
	}
	// Crossing the threshold starts one file promise and suppresses the click.
	dragPoint(tt, p, 10)
	if clicks != 2 || rec.count() != 1 {
		t.Fatalf("drag: clicks=%d drags=%d", clicks, rec.count())
	}
	call := rec.last(t)
	if len(call.files) != 1 {
		t.Fatalf("file promises = %d, want 1", len(call.files))
	}
	if call.files[0].Name != "pic.png" {
		t.Fatalf("promise Name = %q", call.files[0].Name)
	}
	var out bytes.Buffer
	if err := call.files[0].Write(call.ctx, &out); err != nil || !bytes.Equal(out.Bytes(), raw) {
		t.Fatalf("promise Write: err=%v bytes=%d", err, out.Len())
	}
	if call.opts.OnRelease == nil {
		t.Fatal("drag has no OnRelease")
	}
	if call.ctx.Err() != nil {
		t.Fatal("drag context canceled before release")
	}
	call.opts.OnRelease()
	if call.ctx.Err() == nil {
		t.Fatal("OnRelease did not cancel the drag context")
	}
	// The next click works again.
	tt.ClickAt(p)
	if clicks != 3 {
		t.Fatalf("click after drag: clicks=%d, want 3", clicks)
	}
	// A real drag cancels the pointer instead of clicking; the next click
	// must still work after the cancel.
	dragPoint(tt, p, 10)
	ctrl.pointer("pic", func() *imageDragFile { return source }, ui.PointerEvent{Kind: ui.PointerCancel})
	tt.ClickAt(p)
	if clicks != 4 {
		t.Fatalf("click after canceled drag: clicks=%d, want 4", clicks)
	}

	// A failed drag start does not click either, and the next click works.
	fail := &dragRecorder{err: errors.New("drag busy")}
	ctrl2 := &imageDragController{start: fail.start, ctx: context.Background()}
	clicks = 0
	tt2 := ui.NewTester(func() {
		el := ui.Image(bm).Style(s.Width(120), s.Height(80))
		ctrl2.attach(el, "pic", func() *imageDragFile { return source }, func() { clicks++ })
	}, 200, 200)
	tt2.Frame()
	dragPoint(tt2, p, 10)
	if clicks != 0 {
		t.Fatalf("failed drag clicked %d times", clicks)
	}
	if err := fail.failedContext(t).Err(); err == nil {
		t.Fatal("failed drag start did not cancel its context")
	}
	tt2.ClickAt(p)
	if clicks != 1 {
		t.Fatalf("click after failed drag = %d, want 1", clicks)
	}

	// A failed drag released outside the picture leaves no release click to
	// suppress; keyboard activation must still work.
	clicks = 0
	tt4 := ui.NewTester(func() {
		el := ui.Image(bm).Label("pic").Role(ui.RoleButton).Focusable().Style(s.Width(120), s.Height(80))
		ctrl2.attach(el, "pic", func() *imageDragFile { return source }, func() { clicks++ })
	}, 200, 200)
	tt4.Frame()
	tt4.PressButton(p, 0, 1)
	tt4.MoveTo(ui.Point{X: p.X + 10, Y: p.Y})
	tt4.ReleaseButton(ui.Point{X: 190, Y: 190}, 0)
	tt4.Frame()
	if clicks != 0 {
		t.Fatalf("failed drag released outside clicked %d times", clicks)
	}
	if err := tt4.Focus("pic"); err != nil {
		t.Fatal(err)
	}
	tt4.Key(0, ui.KeyEnter)
	tt4.Frame()
	if clicks != 1 {
		t.Fatalf("keyboard activation after failed drag = %d, want 1", clicks)
	}

	// Without a starter the picture stays click-only.
	clicks = 0
	tt3 := ui.NewTester(func() {
		el := ui.Image(bm).Style(s.Width(120), s.Height(80))
		(&imageDragController{}).attach(el, "pic", func() *imageDragFile { return source }, func() { clicks++ })
	}, 200, 200)
	tt3.Frame()
	tt3.ClickAt(p)
	if clicks != 1 {
		t.Fatalf("click-only picture clicks = %d, want 1", clicks)
	}
}

func TestReplyImagesDragOutFromTranscriptAndZoom(t *testing.T) {
	withLanguage(t, "en", "en-US")
	raw, b64 := imgHeavyPatternJPEG(42, 120, 80, color.RGBA{R: 180, G: 90, B: 60, A: 255})
	sc := fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Images", Cwd: "/repo", Messages: []fakedaemon.Message{
		{Role: "user", Text: "Show images"},
		{Role: "assistant", Content: []map[string]any{
			{"type": "text", "text": "Here is a picture."},
			{"type": "image", "source": map[string]any{"type": "base64", "mediaType": "image/jpeg", "data": b64}},
		}},
		{Role: "assistant", Content: []map[string]any{
			thinkingToolUse("r1", "Read", map[string]any{"file_path": "/repo/photos/cat.jpeg"}),
		}},
		thinkingToolResult("r1", []any{
			map[string]any{"type": "text", "text": "Image file: cat.jpeg"},
			map[string]any{"type": "image", "source": map[string]any{"type": "base64", "mediaType": "image/jpeg", "data": b64}},
		}),
		{Role: "assistant", Text: "Done."},
	}}}}
	rec := &dragRecorder{}
	h := newHarnessWithEnv(t, sc, func(env *Env) {
		env.StartFileDrag = rec.start
	})
	h.until("the reply picture", func() bool {
		_, ok := h.tt.Find("Image from Droid")
		return ok
	})
	h.until("the artifact picture", func() bool {
		_, ok := h.tt.Find("Picture from Read")
		return ok
	})

	checkPromise := func(t *testing.T, call dragCall, wantName string) {
		t.Helper()
		if len(call.files) != 1 {
			t.Fatalf("file promises = %d, want 1", len(call.files))
		}
		if call.files[0].Name != wantName {
			t.Fatalf("promise Name = %q, want %q", call.files[0].Name, wantName)
		}
		var out bytes.Buffer
		if err := call.files[0].Write(call.ctx, &out); err != nil {
			t.Fatalf("promise Write: %v", err)
		}
		if !bytes.Equal(out.Bytes(), raw) {
			t.Fatalf("written bytes differ: got %d, want %d", out.Len(), len(raw))
		}
	}

	// Reply picture: drag starts a file drag and does not enlarge it.
	reply, _ := h.tt.Find("Image from Droid")
	dragPoint(h.tt, reply.Center(), 12)
	if h.v.Zoomed() {
		t.Fatal("dragging the reply picture opened the enlargement")
	}
	if rec.count() != 1 {
		t.Fatalf("reply picture drags = %d, want 1", rec.count())
	}
	checkPromise(t, rec.last(t), "droi-image.jpg")

	// Clicking still enlarges it.
	h.tt.ClickAt(reply.Center())
	h.frame()
	h.until("the enlargement", func() bool { return h.v.Zoomed() })
	big, ok := h.tt.Find("Enlarged image")
	if !ok {
		t.Fatal("enlarged image dialog not found")
	}
	// Dragging inside the enlargement does not close it.
	dragPoint(h.tt, big.Center(), 12)
	if !h.v.Zoomed() {
		t.Fatal("dragging inside the enlargement closed it")
	}
	if rec.count() != 2 {
		t.Fatalf("zoom drags = %d, want 2", rec.count())
	}
	checkPromise(t, rec.last(t), "droi-image.jpg")
	// Clicking the picture itself no longer closes the Lightbox; Escape does.
	h.tt.ClickAt(big.Center())
	h.frame()
	if !h.v.Zoomed() {
		t.Fatal("clicking the picture closed the enlargement")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.frame()
	if h.v.Zoomed() {
		t.Fatal("Escape did not close the enlargement")
	}

	// Artifact strip picture: its original Read file name is used.
	artifact, _ := h.tt.Find("Picture from Read")
	dragPoint(h.tt, artifact.Center(), 12)
	if h.v.Zoomed() {
		t.Fatal("dragging the artifact picture opened the enlargement")
	}
	if rec.count() != 3 {
		t.Fatalf("artifact drags = %d, want 3", rec.count())
	}
	checkPromise(t, rec.last(t), "cat.jpg")
	h.tt.ClickAt(artifact.Center())
	h.frame()
	h.until("the artifact enlargement", func() bool { return h.v.Zoomed() })
	big, ok = h.tt.Find("Enlarged image")
	if !ok {
		t.Fatal("enlarged artifact dialog not found")
	}
	dragPoint(h.tt, big.Center(), 12)
	if !h.v.Zoomed() {
		t.Fatal("dragging inside the artifact enlargement closed it")
	}
	if rec.count() != 4 {
		t.Fatalf("artifact zoom drags = %d, want 4", rec.count())
	}
	checkPromise(t, rec.last(t), "cat.jpg")
	h.tt.ClickAt(big.Center())
	h.frame()
	if !h.v.Zoomed() {
		t.Fatal("clicking the artifact picture closed the enlargement")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.frame()
	if h.v.Zoomed() {
		t.Fatal("Escape did not close the artifact enlargement")
	}
}

func TestMarkdownReplyImageDragOut(t *testing.T) {
	withLanguage(t, "en", "en-US")
	raw := testImagePNG(t)
	b64 := base64.StdEncoding.EncodeToString(raw)
	sc := fakedaemon.Scenario{
		Sessions: []fakedaemon.SessionSpec{{Title: "Shots", Cwd: "/repo", Messages: []fakedaemon.Message{
			{Role: "user", Text: "show me"},
			{Role: "assistant", Text: "Here it is:\n\n![The banner](/repo/my%20shot.png)"},
		}}},
		Input: map[string]any{"files": map[string]any{
			"/repo/my shot.png": map[string]any{"mimeType": "image/png", "base64": b64},
		}},
	}
	rec := &dragRecorder{}
	h := newHarnessWithEnv(t, sc, func(env *Env) {
		env.StartFileDrag = rec.start
	})
	h.until("the reply image", func() bool {
		_, ok := h.tt.AccessByRole(ui.RoleButton, "The banner")
		return ok
	})
	h.frame()
	img, ok := h.tt.Find("The banner")
	if !ok || img.W <= 0 || img.H <= 0 {
		t.Fatalf("loaded reply image not found: %+v ok=%v", img, ok)
	}
	dragPoint(h.tt, img.Center(), 12)
	if h.v.Zoomed() {
		t.Fatal("dragging the reply image opened the enlargement")
	}
	if rec.count() != 1 {
		t.Fatalf("reply image drags = %d, want 1", rec.count())
	}
	call := rec.last(t)
	if len(call.files) != 1 || call.files[0].Name != "my shot.png" {
		t.Fatalf("promise = %+v", call.files)
	}
	var out bytes.Buffer
	if err := call.files[0].Write(call.ctx, &out); err != nil || !bytes.Equal(out.Bytes(), raw) {
		t.Fatalf("promise Write: err=%v bytes=%d", err, out.Len())
	}
	// Click opens the enlargement; dragging inside it does not close it.
	h.tt.ClickAt(img.Center())
	h.frame()
	h.until("the enlargement", func() bool { return h.v.Zoomed() })
	big, ok := h.tt.Find("Enlarged image")
	if !ok {
		t.Fatal("enlarged image dialog not found")
	}
	dragPoint(h.tt, big.Center(), 12)
	if !h.v.Zoomed() || rec.count() != 2 {
		t.Fatalf("zoom drag: zoomed=%v drags=%d", h.v.Zoomed(), rec.count())
	}
	if name := rec.last(t).files[0].Name; name != "my shot.png" {
		t.Fatalf("zoom promise Name = %q", name)
	}
	h.tt.ClickAt(big.Center())
	h.frame()
	if !h.v.Zoomed() {
		t.Fatal("clicking the picture closed the enlargement")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.frame()
	if h.v.Zoomed() {
		t.Fatal("Escape did not close the enlargement")
	}
}

func TestDocumentImageDragReusesLoadedBytes(t *testing.T) {
	withLanguage(t, "en", "en-US")
	raw := testImagePNG(t)
	bm, err := ui.DecodeBitmap(raw)
	if err != nil {
		t.Fatal(err)
	}
	const url = "document://evidence/shot.png"
	loads := 0
	rec := &dragRecorder{}
	h := newHarnessWithEnv(t, replyScenario("Here:\n\n![Evidence](document://evidence/shot.png)"), func(env *Env) {
		env.StartFileDrag = rec.start
		env.LoadImageWithBytes = func(u string) (ui.ImageSource, []byte, string, error) {
			loads++
			if u != url {
				return nil, nil, "", fmt.Errorf("unexpected image URL %q", u)
			}
			return bm, raw, "shot.png", nil
		}
	})
	h.until("the document image", func() bool {
		_, ok := h.tt.AccessByRole(ui.RoleButton, "Evidence")
		return ok
	})
	if loads != 1 {
		t.Fatalf("document image loads = %d, want 1", loads)
	}
	img, ok := h.tt.Find("Evidence")
	if !ok || img.W <= 0 || img.H <= 0 {
		t.Fatalf("loaded document image not found: %+v ok=%v", img, ok)
	}
	dragPoint(h.tt, img.Center(), 12)
	if rec.count() != 1 {
		t.Fatalf("document image drags = %d, want 1", rec.count())
	}
	call := rec.last(t)
	if len(call.files) != 1 || call.files[0].Name != "shot.png" {
		t.Fatalf("document image promise = %+v", call.files)
	}
	var out bytes.Buffer
	if err := call.files[0].Write(call.ctx, &out); err != nil || !bytes.Equal(out.Bytes(), raw) {
		t.Fatalf("document image Write: err=%v bytes=%d", err, out.Len())
	}
	if loads != 1 {
		t.Fatalf("dragging reloaded the document image: loads=%d", loads)
	}
}

func TestArtifactGalleryDragKeepsPagingAndCurrentPicture(t *testing.T) {
	withLanguage(t, "en", "en-US")
	rawA := testImagePNG(t)
	rawB := testImageJPEG(t)
	b64A := base64.StdEncoding.EncodeToString(rawA)
	b64B := base64.StdEncoding.EncodeToString(rawB)
	sc := fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Gallery", Cwd: "/repo", Messages: []fakedaemon.Message{
		{Role: "user", Text: "Show both"},
		{Role: "assistant", Content: []map[string]any{
			thinkingToolUse("r1", "Read", map[string]any{"file_path": "/repo/a.png"}),
			thinkingToolUse("r2", "Read", map[string]any{"file_path": "/repo/b.jpeg"}),
		}},
		{Role: "tool", Content: []map[string]any{
			{"type": "tool_result", "toolUseId": "r1", "content": []any{
				map[string]any{"type": "text", "text": "Image file: a.png"},
				map[string]any{"type": "image", "source": map[string]any{"type": "base64", "mediaType": "image/png", "data": b64A}},
			}},
			{"type": "tool_result", "toolUseId": "r2", "content": []any{
				map[string]any{"type": "text", "text": "Image file: b.jpeg"},
				map[string]any{"type": "image", "source": map[string]any{"type": "base64", "mediaType": "image/jpeg", "data": b64B}},
			}},
		}},
		{Role: "assistant", Text: "Done."},
	}}}}
	rec := &dragRecorder{}
	h := newHarnessWithEnv(t, sc, func(env *Env) {
		env.StartFileDrag = rec.start
	})
	var pics []ui.AccessInfo
	h.until("two artifact pictures", func() bool {
		pics = nil
		for _, a := range h.tt.AccessAll() {
			if a.Role == ui.RoleButton && a.Name == "Picture from Read" {
				pics = append(pics, a)
			}
		}
		return len(pics) == 2
	})
	h.tt.ClickAt(pics[0].Bounds.Center())
	h.frame()
	h.until("the gallery", func() bool { return h.v.Zoomed() && h.tt.HasText("1 / 2") })
	big, ok := h.tt.Find("Enlarged image")
	if !ok {
		t.Fatal("gallery dialog not found")
	}
	// Drag on page 1 exports the first picture and keeps the gallery open.
	dragPoint(h.tt, big.Center(), 12)
	if !h.v.Zoomed() || !h.tt.HasText("1 / 2") || rec.count() != 1 {
		t.Fatalf("drag page 1: zoomed=%v page=%q drags=%d", h.v.Zoomed(), h.tt.Texts(), rec.count())
	}
	if call := rec.last(t); len(call.files) != 1 || call.files[0].Name != "a.png" {
		t.Fatalf("page 1 promise = %+v", call.files)
	}
	// Paging still works with the keyboard.
	h.tt.Key(0, ui.KeyRight)
	h.frame()
	h.until("page 2", func() bool { return h.tt.HasText("2 / 2") })
	dragPoint(h.tt, big.Center(), 12)
	if !h.v.Zoomed() || !h.tt.HasText("2 / 2") || rec.count() != 2 {
		t.Fatalf("drag page 2: zoomed=%v page=%q drags=%d", h.v.Zoomed(), h.tt.Texts(), rec.count())
	}
	call := rec.last(t)
	if len(call.files) != 1 || call.files[0].Name != "b.jpg" {
		t.Fatalf("page 2 promise = %+v", call.files)
	}
	var out bytes.Buffer
	if err := call.files[0].Write(call.ctx, &out); err != nil || !bytes.Equal(out.Bytes(), rawB) {
		t.Fatalf("page 2 Write: err=%v bytes=%d", err, out.Len())
	}
	h.tt.Key(0, ui.KeyLeft)
	h.frame()
	h.until("back to page 1", func() bool { return h.tt.HasText("1 / 2") })
	h.tt.Key(0, ui.KeyEscape)
	h.frame()
	h.tt.Frame()
	if h.v.Zoomed() {
		t.Fatal("Escape did not close the gallery")
	}
}

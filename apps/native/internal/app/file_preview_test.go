package app

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
)

func filePreviewScenario(text string) fakedaemon.Scenario {
	sc := workstreamsScenario()
	sc.Sessions[1].Messages = []fakedaemon.Message{
		{Role: "user", Text: "Show the file."},
		{Role: "assistant", Text: text},
	}
	return sc
}

func previewPNGBase64(t *testing.T, w, h int, c color.RGBA) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

func clickPreviewLink(t *testing.T, h *harness, label string) {
	t.Helper()
	var link ui.AccessInfo
	h.until("the document link "+label, func() bool {
		var ok bool
		link, ok = h.tt.AccessByRole(ui.RoleLink, label)
		return ok && link.Bounds.W > 0 && link.Bounds.H > 0
	})
	h.tt.ClickAt(ui.Point{X: link.Bounds.X + link.Bounds.W/2, Y: link.Bounds.Y + link.Bounds.H/2})
	h.frame()
}

func openFilePreviewLink(t *testing.T, h *harness, label string) {
	t.Helper()
	h.until("the Session list", func() bool { return h.hasText("Payment migration lead") })
	h.a.Go(Route{Name: "session", SessionID: "orch-1"})
	clickPreviewLink(t, h, label)
}

func TestOpeningImageDocumentLinkShowsImagePreview(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	for _, tc := range []struct {
		name      string
		w, h      int
		noUpscale bool
	}{
		{"small", 120, 60, true},
		{"medium", 320, 160, true},
		{"large", 3000, 1500, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b64 := previewPNGBase64(t, tc.w, tc.h, color.RGBA{R: 72, G: 142, B: 198, A: 255})
			fake := &fakeWorkstreams{
				list: []gateway.Workstream{paymentWorkstream()},
				sharedData: map[string]gateway.SharedFileContent{
					"evidence/shot.png": {Path: "evidence/shot.png", Content: b64, Encoding: "base64"},
				},
			}
			h := workstreamsHarnessOf(t, filePreviewScenario("See [Preview](document://evidence/shot.png)."), fake, nil)
			openFilePreviewLink(t, h, "Preview")
			h.until("the image preview", func() bool {
				_, ok := h.tt.AccessByRole(ui.RoleImage, "shot.png")
				return ok
			})
			texts := strings.Join(h.tt.Texts(), "\n")
			if strings.Contains(texts, b64[:32]) || strings.Contains(texts, "iVBORw0KGgo") {
				t.Fatalf("base64 leaked into the preview: %q", texts)
			}
			img, ok := h.tt.AccessByRole(ui.RoleImage, "shot.png")
			if !ok || img.Bounds.W <= 0 || img.Bounds.H <= 0 {
				t.Fatalf("image preview missing: %+v", h.tt.AccessAll())
			}
			if ratio := img.Bounds.W / img.Bounds.H; math.Abs(float64(ratio)-float64(tc.w)/float64(tc.h)) > 0.05 {
				t.Fatalf("image aspect ratio = %v, want %v", ratio, float64(tc.w)/float64(tc.h))
			}
			panel, ok := h.tt.AccessByRole(ui.RoleDialog, "evidence/shot.png")
			if !ok {
				t.Fatalf("preview dialog missing: %+v", h.tt.AccessAll())
			}
			b := img.Bounds
			p := panel.Bounds
			if b.X < p.X || b.Y < p.Y || b.X+b.W > p.X+p.W+0.5 || b.Y+b.H > p.Y+p.H+0.5 {
				t.Fatalf("image %+v overflows dialog %+v", b, p)
			}
			if tc.noUpscale && (b.W > float32(tc.w)+0.5 || b.H > float32(tc.h)+0.5) {
				t.Fatalf("small image upscaled: %+v, natural %dx%d", b, tc.w, tc.h)
			}
		})
	}
}

func TestOpeningBinaryDocumentLinkShowsUnpreviewable(t *testing.T) {
	prev := l10n.Code()
	defer l10n.Set(string(prev), "")
	for _, c := range []struct {
		lang, msg, button string
	}{
		{"en", "This file can't be previewed", "Open with default app"},
		{"zh-Hans", "无法预览此文件", "用默认应用打开"},
	} {
		t.Run(c.lang, func(t *testing.T) {
			t.Cleanup(func() { l10n.Set("", "") })
			dir := t.TempDir()
			w := paymentWorkstream()
			w.SharedFolder = dir
			raw := []byte("%PDF-1.7\n\x00\x01\x02\xff")
			if err := os.MkdirAll(filepath.Join(dir, "evidence"), 0o755); err != nil {
				t.Fatal(err)
			}
			pdfPath := filepath.Join(dir, "evidence", "demo.pdf")
			if err := os.WriteFile(pdfPath, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			b64 := base64.StdEncoding.EncodeToString(raw)
			fake := &fakeWorkstreams{
				list: []gateway.Workstream{w},
				sharedData: map[string]gateway.SharedFileContent{
					"evidence/demo.pdf": {Path: "evidence/demo.pdf", Content: b64, Encoding: "base64"},
				},
			}
			opened := make(chan string, 1)
			h := workstreamsHarnessOf(t, filePreviewScenario("See [PDF](document://evidence/demo.pdf)."), fake, func(cfg *Config) {
				cfg.OpenPath = func(p string) error { opened <- p; return nil }
				prefs.Language.Set(cfg.Prefs, c.lang)
			})
			openFilePreviewLink(t, h, "PDF")
			h.until("the unpreviewable message", func() bool { return h.hasText(c.msg) })
			texts := strings.Join(h.tt.Texts(), "\n")
			if strings.Contains(texts, b64[:16]) || strings.Contains(texts, "JVBERi0") {
				t.Fatalf("base64 leaked into the preview: %q", texts)
			}
			h.click(c.button)
			select {
			case got := <-opened:
				if got != pdfPath {
					t.Fatalf("OpenPath(%q), want %q", got, pdfPath)
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("timed out waiting for OpenPath(%q)", pdfPath)
			}
		})
	}
}

func TestOpeningCorruptImageDocumentLinkShowsError(t *testing.T) {
	prev := l10n.Code()
	defer l10n.Set(string(prev), "")
	for _, c := range []struct {
		lang, msg string
	}{
		{"en", "Failed to load image"},
		{"zh-Hans", "图片加载失败"},
	} {
		t.Run(c.lang, func(t *testing.T) {
			t.Cleanup(func() { l10n.Set("", "") })
			raw := []byte("not an image")
			b64 := base64.StdEncoding.EncodeToString(raw)
			fake := &fakeWorkstreams{
				list: []gateway.Workstream{paymentWorkstream()},
				sharedData: map[string]gateway.SharedFileContent{
					"evidence/broken.png": {Path: "evidence/broken.png", Content: b64, Encoding: "base64"},
				},
			}
			h := workstreamsHarnessOf(t, filePreviewScenario("See [Broken](document://evidence/broken.png)."), fake, func(cfg *Config) {
				prefs.Language.Set(cfg.Prefs, c.lang)
			})
			openFilePreviewLink(t, h, "Broken")
			h.until("the corrupt image error", func() bool { return h.hasText(c.msg) })
			texts := strings.Join(h.tt.Texts(), "\n")
			if strings.Contains(texts, b64) || strings.Contains(texts, "bm90IGFuIGltYWdl") {
				t.Fatalf("base64 leaked into the preview: %q", texts)
			}
			if _, ok := h.tt.AccessByRole(ui.RoleImage, "broken.png"); ok {
				t.Fatal("a corrupt image showed an image element")
			}
		})
	}
}

func TestOpeningTextAndSVGDocumentLinksStayText(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	svg := `<svg xmlns="http://www.w3.org/2000/svg"><rect width="10" height="10"/></svg>`
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		sharedData: map[string]gateway.SharedFileContent{
			"notes/plan.md":    {Path: "notes/plan.md", Content: "# Plan\nDetails.", Encoding: "utf8"},
			"evidence/map.svg": {Path: "evidence/map.svg", Content: svg, Encoding: "utf8"},
		},
	}
	h := workstreamsHarnessOf(t, filePreviewScenario("See [Plan](document://notes/plan.md) and [Map](document://evidence/map.svg)."), fake, nil)
	openFilePreviewLink(t, h, "Plan")
	h.until("the text preview", func() bool { return h.hasText("# Plan\nDetails.") })
	if h.hasText("This file can't be previewed") {
		t.Fatalf("text preview showed the binary message: %q", h.tt.Texts())
	}
	h.click("Close")
	h.until("preview closed", func() bool { return !h.hasText("# Plan\nDetails.") })
	clickPreviewLink(t, h, "Map")
	h.until("the SVG source", func() bool {
		return strings.Contains(strings.Join(h.tt.Texts(), "\n"), "<svg")
	})
	if _, ok := h.tt.AccessByRole(ui.RoleImage, "map.svg"); ok {
		t.Fatal("SVG was rendered as an image instead of text")
	}
}

func TestFilePreviewStaleReadDoesNotOverwriteNewer(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	b64 := previewPNGBase64(t, 200, 100, color.RGBA{R: 72, G: 142, B: 198, A: 255})
	gateA, gateB := make(chan struct{}), make(chan struct{})
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		sharedData: map[string]gateway.SharedFileContent{
			"evidence/a.png": {Path: "evidence/a.png", Content: b64, Encoding: "base64"},
			"notes/b.md":     {Path: "notes/b.md", Content: "# B\nDone.", Encoding: "utf8"},
		},
		readGates: map[string]chan struct{}{
			"evidence/a.png": gateA,
			"notes/b.md":     gateB,
		},
	}
	h := workstreamsHarnessOf(t, filePreviewScenario("Nothing."), fake, nil)
	h.openOrchestrator()
	h.a.openRemoteFilePreview("ws-1", "evidence/a.png")
	h.until("A loading", func() bool {
		return h.hasText("evidence/a.png") && h.hasText("Loading file…")
	})
	h.click("Close")
	h.until("dialog closed", func() bool { return !h.hasText("evidence/a.png") })
	h.a.openRemoteFilePreview("ws-1", "notes/b.md")
	h.until("B loading", func() bool {
		return h.hasText("notes/b.md") && h.hasText("Loading file…")
	})
	close(gateA)
	for range 5 {
		h.frame()
		time.Sleep(5 * time.Millisecond)
	}
	if h.hasText("iVBORw0KGgo") || strings.Contains(strings.Join(h.tt.Texts(), "\n"), b64[:24]) {
		t.Fatalf("stale A result overwrote B: %q", h.tt.Texts())
	}
	if !h.hasText("notes/b.md") || !h.hasText("Loading file…") {
		t.Fatalf("B was replaced by the stale read: %q", h.tt.Texts())
	}
	close(gateB)
	h.until("B content", func() bool { return h.hasText("# B\nDone.") })
}

func TestFilePreviewImageZoomAndSwitchResets(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	b64A := previewPNGBase64(t, 800, 600, color.RGBA{R: 72, G: 142, B: 198, A: 255})
	b64B := previewPNGBase64(t, 640, 360, color.RGBA{R: 180, G: 90, B: 60, A: 255})
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		sharedData: map[string]gateway.SharedFileContent{
			"evidence/a.png": {Path: "evidence/a.png", Content: b64A, Encoding: "base64"},
			"evidence/b.png": {Path: "evidence/b.png", Content: b64B, Encoding: "base64"},
		},
	}
	h := workstreamsHarnessOf(t, filePreviewScenario("See [Preview](document://evidence/a.png)."), fake, nil)
	openFilePreviewLink(t, h, "Preview")
	h.until("the image preview", func() bool {
		_, ok := h.tt.AccessByRole(ui.RoleImage, "a.png")
		return ok
	})
	for range 3 {
		h.frame()
	}
	ws := &h.a.workstreams
	st := ws.filePreview
	if st == nil || st.zoomCtl == nil {
		t.Fatal("preview zoom controller missing")
	}
	ctl := st.zoomCtl
	if got := ctl.Peek(); got.Zoom != 1 || got.PanX != 0 || got.PanY != 0 {
		t.Fatalf("initial preview zoom = %+v", got)
	}
	img, ok := h.tt.AccessByRole(ui.RoleImage, "a.png")
	if !ok || img.Bounds.W <= 0 || img.Bounds.H <= 0 {
		t.Fatalf("preview image missing: %+v", img)
	}
	for _, name := range []string{"Zoom out", "Reset zoom to fit", "Zoom in", "Fit width"} {
		if _, ok := h.tt.AccessByRole(ui.RoleButton, name); !ok {
			t.Fatalf("preview toolbar button %q missing: %q", name, h.tt.Texts())
		}
	}
	h.tt.Key(0, ui.KeyEqual)
	h.frame()
	if ctl.Peek().Zoom <= 1 {
		t.Fatalf("+ did not zoom the preview: %+v", ctl.Peek())
	}
	h.click("Reset zoom to fit")
	h.frame()
	if ctl.Peek().Zoom != 1 {
		t.Fatalf("reset button = %+v", ctl.Peek())
	}
	h.click("Zoom in")
	h.frame()
	if ctl.Peek().Zoom <= 1 {
		t.Fatal("Zoom in button did not zoom")
	}
	zBefore := ctl.Peek().Zoom
	center := ui.Point{X: img.Bounds.X + img.Bounds.W/2, Y: img.Bounds.Y + img.Bounds.H/2}
	h.tt.Pinch(center, 1.5)
	h.frame()
	if ctl.Peek().Zoom <= zBefore {
		t.Fatalf("pinch did not zoom the preview: %v -> %+v", zBefore, ctl.Peek())
	}
	panBefore := ctl.Peek()
	h.tt.PressButton(center, 0, 1)
	h.tt.MoveTo(ui.Point{X: center.X + 24, Y: center.Y + 18})
	h.tt.ReleaseButton(ui.Point{X: center.X + 24, Y: center.Y + 18}, 0)
	h.frame()
	panAfter := ctl.Peek()
	if panAfter.PanX == panBefore.PanX && panAfter.PanY == panBefore.PanY {
		t.Fatalf("drag did not pan the preview: %+v -> %+v", panBefore, panAfter)
	}
	// Switching files resets zoom on a fresh controller.
	h.a.openRemoteFilePreview("ws-1", "evidence/b.png")
	h.until("the second image preview", func() bool {
		_, ok := h.tt.AccessByRole(ui.RoleImage, "b.png")
		return ok
	})
	for range 3 {
		h.frame()
	}
	st2 := ws.filePreview
	if st2 == nil || st2.zoomCtl == nil {
		t.Fatal("second preview zoom controller missing")
	}
	if st2.zoomCtl == ctl {
		t.Fatal("switching files reused the zoom controller")
	}
	if got := st2.zoomCtl.Peek(); got.Zoom != 1 || got.PanX != 0 || got.PanY != 0 {
		t.Fatalf("switching files kept zoom: %+v", got)
	}
	imgB, ok := h.tt.AccessByRole(ui.RoleImage, "b.png")
	if !ok {
		t.Fatal("b.png image missing")
	}
	h.tt.ClickAt(imgB.Bounds.Center())
	h.frame()
	if !h.hasText("evidence/b.png") {
		t.Fatal("clicking the preview image closed the dialog")
	}
	h.click("Close")
	h.until("preview closed", func() bool { return !h.hasText("evidence/b.png") })
}

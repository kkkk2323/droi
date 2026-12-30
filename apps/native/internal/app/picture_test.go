package app

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
)

func pngOf(w, h int) string {
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)))
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

// A wide screenshot attached to a message stays inside the transcript's
// column, as the web Client's max-w-full does.
func TestAWideAttachedImageFitsTheColumn(t *testing.T) {
	sc := fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Shots", Cwd: "/Users/dev/acme-web",
		Messages: []fakedaemon.Message{{Role: "user", Content: []map[string]any{
			{"type": "text", "text": "look"},
			{"type": "image", "source": map[string]any{"type": "base64", "mediaType": "image/png", "data": pngOf(3000, 300)}},
		}}}}}}
	h := newHarness(t, sc, "")
	h.openSession("Shots")
	h.until("the image", func() bool { _, ok := h.tt.Find("Attached image"); return ok })
	h.frame()
	img, _ := h.tt.Find("Attached image")
	list, _ := h.tt.Find("Transcript")
	if img.W <= 0 || img.X+img.W > list.X+list.W-24 || img.X < list.X {
		t.Fatalf("image %+v outside the transcript %+v", img, list)
	}
	if ratio := img.W / img.H; ratio < 9.5 || ratio > 10.5 {
		t.Fatalf("image %+v lost its 10:1 shape", img)
	}
}

// An image a reply names by its path on the computer, as Droid writes a
// screenshot it took, comes through the Daemon and shows in the transcript;
// one that is not there shows its description.
func TestAReplysImageByPathIsShown(t *testing.T) {
	sc := fakedaemon.Scenario{
		Sessions: []fakedaemon.SessionSpec{{Title: "Shots", Cwd: "/Users/dev/acme-web", Messages: []fakedaemon.Message{
			{Role: "user", Text: "show me"},
			{Role: "assistant", Text: "Here it is:\n\n![The banner](/Users/dev/acme-web/my%20shot.png)\n\n![Old shot](/tmp/missing.png)"},
		}}},
		Input: map[string]any{"files": map[string]any{
			"/Users/dev/acme-web/my shot.png": map[string]any{"mimeType": "image/png", "base64": pngOf(800, 400)},
		}},
	}
	h := newHarness(t, sc, "")
	h.openSession("Shots")
	h.until("the image in its 2:1 shape", func() bool {
		img, ok := h.tt.Find("The banner")
		return ok && img.H > 0 && img.W/img.H > 1.9 && img.W/img.H < 2.1
	})
	h.until("the missing image's description", func() bool { return h.hasText("Old shot") })
	if h.hasText("[image]") {
		t.Fatalf("the reply still reads [image]: %q", h.tt.Texts())
	}
}

// Clicking a picture in the transcript shows it enlarged; clicking the
// picture does not close the Lightbox, while clicking the backdrop does.
func TestClickingAPictureEnlargesIt(t *testing.T) {
	sc := fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Shots", Cwd: "/Users/dev/acme-web",
		Messages: []fakedaemon.Message{{Role: "user", Content: []map[string]any{
			{"type": "text", "text": "look"},
			{"type": "image", "source": map[string]any{"type": "base64", "mediaType": "image/png", "data": pngOf(800, 600)}},
		}}}}}}
	h := newHarness(t, sc, "")
	h.openSession("Shots")
	h.until("the image", func() bool { _, ok := h.tt.Find("Attached image"); return ok })
	h.frame()
	small, _ := h.tt.Find("Attached image")
	h.click("Attached image")
	v := h.a.view(h.a.Route().SessionID)
	if !v.Zoomed() {
		t.Fatal("the picture did not open")
	}
	h.frame()
	big, ok := h.tt.AccessByRole(ui.RoleImage, "Attached image")
	if !ok || big.Bounds.W <= small.W*1.5 {
		t.Fatalf("enlarged %+v (found %v), thumbnail %+v", big, ok, small)
	}
	h.tt.ClickAt(big.Bounds.Center())
	h.frame()
	if !v.Zoomed() {
		t.Fatal("clicking the picture closed the Lightbox")
	}
	h.tt.ClickAt(ui.Point{X: 20, Y: 20})
	h.frame()
	if v.Zoomed() {
		t.Fatal("clicking the backdrop did not close the picture")
	}
}

// Clicking an image a reply names shows it enlarged, as an attached one.
func TestClickingAReplysImageEnlargesIt(t *testing.T) {
	sc := fakedaemon.Scenario{
		Sessions: []fakedaemon.SessionSpec{{Title: "Shots", Cwd: "/Users/dev/acme-web", Messages: []fakedaemon.Message{
			{Role: "user", Text: "show me"},
			{Role: "assistant", Text: "Here it is:\n\n![The banner](/Users/dev/acme-web/shot.png)"},
		}}},
		Input: map[string]any{"files": map[string]any{
			"/Users/dev/acme-web/shot.png": map[string]any{"mimeType": "image/png", "base64": pngOf(800, 400)},
		}},
	}
	h := newHarness(t, sc, "")
	h.openSession("Shots")
	h.until("the image in its 2:1 shape", func() bool {
		img, ok := h.tt.Find("The banner")
		return ok && img.H > 0 && img.W/img.H > 1.9 && img.W/img.H < 2.1
	})
	h.frame()
	small, _ := h.tt.Find("The banner")
	h.click("The banner")
	v := h.a.view(h.a.Route().SessionID)
	if !v.Zoomed() {
		t.Fatal("the picture did not open")
	}
	h.frame()
	big, ok := h.tt.AccessByRole(ui.RoleImage, "The banner")
	if !ok || big.Bounds.W <= small.W {
		t.Fatalf("enlarged %+v (found %v), image %+v", big, ok, small)
	}
}

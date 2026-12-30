package app

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
)

// TestFilePreviewScreenshot writes before/after crops of the shared-file
// preview dialog for a visual comparison.
func TestFilePreviewScreenshot(t *testing.T) {
	dir := os.Getenv("DROI_FILE_PREVIEW_SHOTS")
	if dir == "" {
		t.Skip("set DROI_FILE_PREVIEW_SHOTS to write the comparison images")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	prev := l10n.Code()
	defer l10n.Set(string(prev), "")

	shot := previewShotPNG()
	b64 := base64.StdEncoding.EncodeToString(shot)
	for _, c := range []struct {
		name string
		th   string
	}{
		{"light", "light"},
		{"dark", "dark"},
	} {
		fake := &fakeWorkstreams{
			list: []gateway.Workstream{paymentWorkstream()},
			sharedData: map[string]gateway.SharedFileContent{
				"evidence/checkout.png": {Path: "evidence/checkout.png", Content: b64, Encoding: "base64"},
			},
		}
		h := workstreamsHarnessOf(t, filePreviewScenario("Check the checkout screen:\n\n[Preview](document://evidence/checkout.png)"), fake, func(cfg *Config) {
			prefs.Theme.Set(cfg.Prefs, c.th)
			prefs.Language.Set(cfg.Prefs, string(l10n.Chinese))
		})
		openFilePreviewLink(t, h, "Preview")
		h.until("the image preview", func() bool {
			_, ok := h.tt.AccessByRole(ui.RoleImage, "checkout.png")
			return ok
		})
		h.settle()
		writePNG(filepath.Join(dir, "file-preview-after-"+c.name+".png"), previewDialogCrop(t, h))

		ws := &h.a.workstreams
		st := ws.filePreview
		if st == nil {
			t.Fatal("no preview state")
		}
		// The old dialog put the base64 content straight into the text view.
		st.kind, st.content, st.image, st.err, st.loading = filePreviewText, b64, nil, "", false
		ws.filePreviewVerSig.Set(ws.filePreviewVerSig.Peek() + 1)
		h.frame()
		h.settle()
		writePNG(filepath.Join(dir, "file-preview-before-"+c.name+".png"), previewDialogCrop(t, h))
	}
}

func previewShotPNG() []byte {
	const w, h = 960, 600
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{R: 246, G: 248, B: 251, A: 255}
	draw.Draw(img, img.Bounds(), image.NewUniform(bg), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(0, 0, w, 48), image.NewUniform(color.RGBA{R: 27, G: 43, B: 65, A: 255}), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(24, 72, 296, h-24), image.NewUniform(color.RGBA{R: 255, G: 255, B: 255, A: 255}), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(320, 72, w-24, 230), image.NewUniform(color.RGBA{R: 255, G: 255, B: 255, A: 255}), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(320, 254, w-24, 430), image.NewUniform(color.RGBA{R: 255, G: 255, B: 255, A: 255}), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(320, 454, w-24, h-24), image.NewUniform(color.RGBA{R: 255, G: 255, B: 255, A: 255}), image.Point{}, draw.Src)
	blue := color.RGBA{R: 1, G: 105, B: 204, A: 255}
	draw.Draw(img, image.Rect(320, 72, w-24, 120), image.NewUniform(blue), image.Point{}, draw.Src)
	for y := 150; y < 430; y += 44 {
		draw.Draw(img, image.Rect(348, y, 760, y+16), image.NewUniform(color.RGBA{R: 215, G: 223, B: 233, A: 255}), image.Point{}, draw.Src)
	}
	for i := 0; i < 5; i++ {
		y := 104 + i*86
		draw.Draw(img, image.Rect(48, y, 250, y+18), image.NewUniform(color.RGBA{R: 170, G: 185, B: 203, A: 255}), image.Point{}, draw.Src)
	}
	for i := 0; i < 8; i++ {
		x := 348 + i*68
		draw.Draw(img, image.Rect(x, 500, x+48, 600), image.NewUniform(color.RGBA{R: 226, G: 234, B: 243, A: 255}), image.Point{}, draw.Src)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(err)
	}
	return b.Bytes()
}

func previewDialogCrop(t *testing.T, h *harness) image.Image {
	t.Helper()
	return previewDialogCropOf(t, h, "evidence/checkout.png")
}

func previewDialogCropOf(t *testing.T, h *harness, label string) image.Image {
	t.Helper()
	img := h.tt.Image()
	dialog, ok := h.tt.AccessByRole(ui.RoleDialog, label)
	if !ok {
		t.Fatalf("no preview dialog %q in %+v", label, h.tt.AccessAll())
	}
	scale := float32(img.Bounds().Dx()) / refW
	b := dialog.Bounds
	x0 := int(float32(b.X-24) * scale)
	y0 := int(float32(b.Y-24) * scale)
	x1 := int(float32(b.X+b.W+24) * scale)
	y1 := int(float32(b.Y+b.H+24) * scale)
	x0, y0 = max(0, x0), max(0, y0)
	x1, y1 = min(img.Bounds().Dx(), x1), min(img.Bounds().Dy(), y1)
	out := image.NewRGBA(image.Rect(0, 0, x1-x0, y1-y0))
	draw.Draw(out, out.Bounds(), img, image.Point{X: x0, Y: y0}, draw.Src)
	return out
}

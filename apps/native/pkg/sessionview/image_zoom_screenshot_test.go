package sessionview

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
)

var zoomShotDigits = map[rune][7]string{
	'0': {"01110", "10001", "10011", "10101", "11001", "10001", "01110"},
	'1': {"00100", "01100", "00100", "00100", "00100", "00100", "01110"},
	'2': {"01110", "10001", "00001", "00010", "00100", "01000", "11111"},
	'3': {"11110", "00001", "00001", "01110", "00001", "00001", "11110"},
	'4': {"00010", "00110", "01010", "10010", "11111", "00010", "00010"},
	'5': {"11111", "10000", "11110", "00001", "00001", "10001", "01110"},
	'6': {"00110", "01000", "10000", "11110", "10001", "10001", "01110"},
	'7': {"11111", "00001", "00010", "00100", "01000", "01000", "01000"},
	'8': {"01110", "10001", "10001", "01110", "10001", "10001", "01110"},
	'9': {"01110", "10001", "10001", "01111", "00001", "00010", "01100"},
}

func imageZoomSyntheticLongPNG() []byte {
	const w, h = 1200, 3200
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	rect := func(x0, y0, x1, y1 int, c color.RGBA) {
		draw.Draw(img, image.Rect(x0, y0, x1, y1), image.NewUniform(c), image.Point{}, draw.Src)
	}
	text := func(s string, x, y, scale int, c color.RGBA) {
		for _, r := range s {
			pat, ok := zoomShotDigits[r]
			if !ok {
				x += 4 * scale
				continue
			}
			for row := 0; row < 7; row++ {
				for col := 0; col < 5; col++ {
					if pat[row][col] == '1' {
						rect(x+col*scale, y+row*scale, x+(col+1)*scale, y+(row+1)*scale, c)
					}
				}
			}
			x += 6 * scale
		}
	}
	ink := color.RGBA{15, 23, 42, 255}
	muted := color.RGBA{100, 116, 139, 255}
	line := color.RGBA{226, 232, 240, 255}
	palette := []color.RGBA{
		{1, 105, 204, 255}, {16, 185, 129, 255}, {245, 158, 11, 255},
		{139, 92, 246, 255}, {239, 68, 68, 255},
	}
	rect(0, 0, w, h, color.RGBA{246, 248, 251, 255})
	// Header.
	rect(0, 0, w, 190, color.RGBA{15, 23, 42, 255})
	rect(0, 0, 18, 190, palette[0])
	text("2026", 70, 44, 13, color.RGBA{255, 255, 255, 255})
	rect(470, 52, 1080, 74, color.RGBA{71, 85, 105, 255})
	rect(470, 96, 880, 112, color.RGBA{51, 65, 85, 255})
	rect(470, 128, 720, 140, color.RGBA{51, 65, 85, 255})
	text("01", 1010, 44, 9, color.RGBA{51, 156, 255, 255})

	for i := 0; i < 5; i++ {
		y := 230 + i*580
		accent := palette[i%len(palette)]
		rect(40, y, w-40, y+520, color.RGBA{255, 255, 255, 255})
		rect(40, y, w-40, y+2, line)
		rect(40, y+518, w-40, y+520, line)
		rect(40, y, 42, y+520, line)
		rect(w-42, y, w-40, y+520, line)
		rect(40, y, 54, y+520, accent)
		text(fmt.Sprintf("%02d", i+1), 78, y+30, 6, ink)
		rect(190, y+34, 560, y+62, ink)
		rect(190, y+74, 420, y+88, muted)
		rect(900, y+34, 1060, y+64, accent)
		text(fmt.Sprintf("%d", 90+i*2), 930, y+42, 3, color.RGBA{255, 255, 255, 255})
		switch i % 4 {
		case 0:
			for b := 0; b < 10; b++ {
				bh := 70 + ((b*53 + i*29) % 190)
				x := 120 + b*95
				rect(x, y+420-bh, x+62, y+420, palette[(b+i)%len(palette)])
			}
			rect(100, y+420, w-140, y+424, color.RGBA{203, 213, 225, 255})
			for g := 0; g < 4; g++ {
				rect(100, y+420-(g+1)*70, w-140, y+420-(g+1)*70+2, line)
			}
		case 1:
			rect(100, y+126, w-140, y+174, color.RGBA{226, 238, 252, 255})
			rect(120, y+142, 300, y+158, muted)
			rect(420, y+142, 640, y+158, muted)
			rect(900, y+142, 1040, y+158, muted)
			for r := 0; r < 7; r++ {
				ry := y + 190 + r*44
				rect(100, ry+42, w-140, ry+44, line)
				rect(120, ry+14, 330, ry+28, muted)
				rect(420, ry+14, 720, ry+28, color.RGBA{148, 163, 184, 255})
				text(fmt.Sprintf("%02d", r+1), 770, ry+10, 3, ink)
				st := []color.RGBA{{16, 185, 129, 255}, {245, 158, 11, 255}, {239, 68, 68, 255}}[r%3]
				rect(900, ry+10, 1010, ry+32, st)
			}
		case 2:
			text(fmt.Sprintf("%d", 98-i*4), 110, y+150, 13, accent)
			rect(420, y+150, 1080, y+170, muted)
			for r := 0; r < 6; r++ {
				ry := y + 210 + r*44
				rect(420, ry, 1080, ry+18, line)
				rect(420, ry, 420+((r*97+i*41)%420)+180, ry+18, accent)
			}
			for c := 0; c < 3; c++ {
				rect(110+c*98, y+340, 180+c*98, y+460, palette[(c+i)%len(palette)])
			}
		case 3:
			rect(100, y+126, w-140, y+474, color.RGBA{11, 18, 32, 255})
			codeColors := []color.RGBA{{125, 211, 252, 255}, {134, 239, 172, 255}, {253, 224, 71, 255}, {203, 213, 225, 255}}
			for r := 0; r < 13; r++ {
				ry := y + 150 + r*24
				indent := 124 + ((r*3+i)%5)*24
				rect(indent, ry, indent+120+((r*67+i*31)%420), ry+12, codeColors[r%len(codeColors)])
			}
		}
	}
	// Footer.
	rect(0, 3120, w, h, color.RGBA{15, 23, 42, 255})
	text("2026", 60, 3150, 4, color.RGBA{255, 255, 255, 255})
	rect(400, 3150, 900, 3164, color.RGBA{71, 85, 105, 255})
	text("05", 1090, 3150, 4, color.RGBA{51, 156, 255, 255})

	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// TestImageZoomLightboxScreenshot writes the Lightbox zoomed to fit width
// on a synthetic long screenshot when DROI_IMAGE_ZOOM_SHOTS names a folder.
func TestImageZoomLightboxScreenshot(t *testing.T) {
	dir := os.Getenv("DROI_IMAGE_ZOOM_SHOTS")
	if dir == "" {
		t.Skip("set DROI_IMAGE_ZOOM_SHOTS to write the screenshot")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	prev := l10n.Code()
	l10n.Set(string(l10n.Chinese), "")
	defer l10n.Set(string(prev), "")
	raw := imageZoomSyntheticLongPNG()
	b64 := base64.StdEncoding.EncodeToString(raw)
	sc := fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Shots", Cwd: "/repo", Messages: []fakedaemon.Message{
		{Role: "user", Text: "Show the long screenshot"},
		{Role: "assistant", Text: "Here it is:\n\n![Long screenshot](/repo/long-shot.png)"},
	}}}, Input: map[string]any{"files": map[string]any{
		"/repo/long-shot.png": map[string]any{"mimeType": "image/png", "base64": b64},
	}}}
	h := newHarness(t, sc)
	h.tt.SetScale(2)
	h.frame()
	h.until("the long screenshot", func() bool {
		a, ok := h.tt.AccessByRole(ui.RoleButton, "Long screenshot")
		return ok && a.Bounds.W > 0
	})
	thumb, _ := h.tt.AccessByRole(ui.RoleButton, "Long screenshot")
	h.tt.ClickAt(thumb.Bounds.Center())
	h.frame()
	h.until("the Lightbox", func() bool { return h.v.Zoomed() })
	for range 3 {
		h.frame()
	}
	fit, ok := h.tt.AccessByRole(ui.RoleButton, "适应宽度")
	if !ok {
		t.Fatalf("Fit width button missing: %q", h.tt.Texts())
	}
	h.tt.ClickAt(fit.Bounds.Center())
	h.frame()
	for range 4 {
		h.frame()
	}
	if st := h.v.zoomCtl.Peek(); st.Zoom <= 1 {
		t.Fatalf("Fit width did not zoom: %+v", st)
	}
	out := filepath.Join(dir, "image-zoom-lightbox.png")
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img := h.tt.Image()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s: %dx%d", out, img.Bounds().Dx(), img.Bounds().Dy())
}

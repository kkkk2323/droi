package sessionview

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

const replyImagesShotReply = "**1. 清洁能源默认态（MMSI `636025511`）**\n" +
	"![清洁能源默认态](document://evidence/clean-fuel-default.png)\n\n" +
	"**2. 悬浮提示态（显示绿叶图标 + `燃料类型: LNG双燃料`）**\n" +
	"![清洁能源悬浮提示态](document://evidence/clean-fuel-hover.png)\n\n" +
	"**3. 传统燃油对照（MMSI `477765900` / 中远亚丁，`com_fuel_type: 传统燃油`，无树叶标识）**\n" +
	"![传统燃油对照态](document://evidence/traditional-fuel.png)"

func replyImagesPlaceholderPNG(c color.RGBA) []byte {
	const w, h = 800, 400
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
	light := color.RGBA{R: uint8(min(255, int(c.R)+45)), G: uint8(min(255, int(c.G)+45)), B: uint8(min(255, int(c.B)+45)), A: 255}
	dark := color.RGBA{R: uint8(max(0, int(c.R)-35)), G: uint8(max(0, int(c.G)-35)), B: uint8(max(0, int(c.B)-35)), A: 255}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if x%80 < 3 || y%80 < 3 {
				img.SetRGBA(x, y, light)
			}
			if (x+y)%160 < 6 {
				img.SetRGBA(x, y, dark)
			}
		}
	}
	// A simple framed panel so the placeholder reads as a picture, not a solid fill.
	for i := 0; i < 12; i++ {
		img.SetRGBA(60+i, 60+i, color.RGBA{R: 245, G: 245, B: 245, A: 255})
		img.SetRGBA(w-61-i, 60+i, color.RGBA{R: 245, G: 245, B: 245, A: 255})
		img.SetRGBA(60+i, h-61-i, color.RGBA{R: 245, G: 245, B: 245, A: 255})
		img.SetRGBA(w-61-i, h-61-i, color.RGBA{R: 245, G: 245, B: 245, A: 255})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(err)
	}
	return b.Bytes()
}

func renderReplyImagesShot(t *testing.T, th theme.Name, label string, old bool, load func(string) (ui.ImageSource, error)) *ui.Tester {
	t.Helper()
	ui.TakeTurn(t)
	theme.RegisterFonts()
	k := kit.New(th, theme.FontChoice(""), theme.TextSize(""), 1)
	m := &Markdown{Load: load}
	var o *markdown.Options
	if old {
		// Before the fix the image block was not set: markdown's default
		// image handling showed the description instead.
		o = m.Options(k, MarkdownStyle{Size: 13, Roomy: 15})
	} else {
		m.Enlarge = func(*ui.Bitmap, string) {}
		o = m.Options(k, MarkdownStyle{Size: 13, Roomy: 15, Wide: true})
	}
	v := &View{}
	tt := ui.NewTester(func() {
		k.BindTheme()
		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Padding(k.Px(16)), s.Gap(k.Px(8)),
			s.Background(k.T.Background),
		).Children(func() {
			ui.Text(label).Style(
				s.FontSize(k.Px(12)), s.FontWeight(s.Medium), s.TextColor(k.T.MutedForeground),
			)
			if old {
				markdown.View(replyImagesShotReply, o)
			} else {
				v.richReply(k, o, func() string { return replyImagesShotReply }, func() bool { return true }, func() bool { return false })
			}
		})
	}, 440, 840)
	tt.Frame()
	return tt
}

func replyImagesSideBySide(panels ...image.Image) image.Image {
	const gap = 12
	width, height := 0, 0
	for _, p := range panels {
		b := p.Bounds()
		width += b.Dx()
		height = max(height, b.Dy())
	}
	width += gap * (len(panels) - 1)
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(out, out.Bounds(), image.NewUniform(color.RGBA{R: 236, G: 236, B: 236, A: 255}), image.Point{}, draw.Src)
	x := 0
	for _, p := range panels {
		b := p.Bounds()
		draw.Draw(out, image.Rect(x, 0, x+b.Dx(), b.Dy()), p, b.Min, draw.Src)
		x += b.Dx() + gap
	}
	return out
}

func TestReplyImagesScreenshot(t *testing.T) {
	dir := os.Getenv("DROI_REPLY_IMAGES_SHOTS")
	if dir == "" {
		t.Skip("set DROI_REPLY_IMAGES_SHOTS to write the comparison images")
	}
	prev := l10n.Code()
	l10n.Set(string(l10n.Chinese), "")
	defer l10n.Set(string(prev), "")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	placeholders := map[string]color.RGBA{
		"document://evidence/clean-fuel-default.png": {R: 72, G: 142, B: 198, A: 255},
		"document://evidence/clean-fuel-hover.png":   {R: 76, G: 165, B: 132, A: 255},
		"document://evidence/traditional-fuel.png":   {R: 170, G: 112, B: 82, A: 255},
	}
	load := func(url string) (ui.ImageSource, error) {
		c, ok := placeholders[url]
		if !ok {
			return nil, errors.New("unknown placeholder")
		}
		return ui.DecodeBitmap(replyImagesPlaceholderPNG(c))
	}
	for _, c := range []struct {
		name string
		th   theme.Name
	}{
		{"reply-images-light.png", theme.Light},
		{"reply-images-dark.png", theme.Dark},
	} {
		before := renderReplyImagesShot(t, c.th, "修改前", true, load)
		before.Frame()
		after := renderReplyImagesShot(t, c.th, "修改后", false, load)
		replyImageWait(t, after, "the three reply images", func() bool {
			return replyImageButton(after, "清洁能源默认态") &&
				replyImageButton(after, "清洁能源悬浮提示态") &&
				replyImageButton(after, "传统燃油对照态")
		})
		after.Frame()
		failed := renderReplyImagesShot(t, c.th, "加载失败", false, func(string) (ui.ImageSource, error) {
			return nil, errors.New("not found")
		})
		replyImageWait(t, failed, "the three load failures", func() bool {
			return failed.HasText("图片无法加载：清洁能源默认态") &&
				failed.HasText("图片无法加载：清洁能源悬浮提示态") &&
				failed.HasText("图片无法加载：传统燃油对照态")
		})
		failed.Frame()
		out := replyImagesSideBySide(before.Image(), after.Image(), failed.Image())
		path := filepath.Join(dir, c.name)
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, out); err != nil {
			f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %dx%d", path, out.Bounds().Dx(), out.Bounds().Dy())
	}
}

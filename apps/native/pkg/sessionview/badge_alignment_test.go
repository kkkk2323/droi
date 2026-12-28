package sessionview

import (
	"math"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

type badgePixels struct {
	asked                          float32
	size, side, gap, icon          float32
	badgeTop, badgeBot, badgeMid   float64
	textTop, textBot, textMid      float64
	textLeft                       float64
	topMargin, bottomMargin, delta float64
}

func measureBadgePixels(t *testing.T, th theme.Name, density theme.Density, scale float32, label, dest string) badgePixels {
	t.Helper()
	ui.TakeTurn(t)
	k := kit.NewAppearance(kit.Appearance{
		Theme: th, Font: theme.FontChoice(""), Size: theme.TextSize(""), Density: density, Zoom: 1,
	})
	m := linkTestMarkdown()
	m.Local = func() bool { return true }
	o := m.Options(k, MarkdownStyle{Size: 13, Roomy: 15})
	o.OnLink = func(string) bool { return true }
	var objR ui.Rect
	var got markdown.InlineObject
	var asked float32
	o.LinkIcon = func(d string, size float32) (markdown.InlineObject, bool) {
		obj, ok := m.linkIcon(k, d, size)
		if !ok {
			return obj, false
		}
		asked, got = size, obj
		orig := obj.Draw
		obj.Draw = func(p *ui.Painter, r ui.Rect) {
			objR = r
			orig(p, r)
		}
		return obj, true
	}
	src := "1. [" + label + "](" + dest + ")\n"
	tt := ui.NewTester(func() {
		k.BindTheme()
		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Padding(k.Px(20), k.Px(32)),
			s.Background(k.T.Background),
		).Children(func() { markdown.View(src, o) })
	}, 420, 140)
	tt.SetScale(scale)
	tt.Frame()
	if got.Width == 0 {
		t.Fatal("badge was not drawn")
	}
	wantSide, wantGap, _ := badgeMetrics(asked)
	if got.Width != wantSide+wantGap || got.Height+got.Depth != wantSide {
		t.Fatalf("badge box = %.1fx%.1f, want %.1fx%.1f", got.Width, got.Height+got.Depth, wantSide+wantGap, wantSide)
	}
	img := tt.Image()
	sc := float64(scale)
	bg := k.T.Background
	side := got.Height + got.Depth
	x0 := max(0, int(math.Floor(float64(objR.X*scale)))-2)
	x1 := min(img.Bounds().Dx(), int(math.Ceil(float64((objR.X+side)*scale)))+2)
	y0 := max(0, int(math.Floor(float64(objR.Y*scale)))-6)
	y1 := min(img.Bounds().Dy(), int(math.Ceil(float64((objR.Y+got.Height+got.Depth)*scale)))+6)
	bTop, bBot := -1, -1
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			d := absInt(int(c.R)-int(bg.R)) + absInt(int(c.G)-int(bg.G)) + absInt(int(c.B)-int(bg.B))
			if d > 12 {
				if bTop < 0 || y < bTop {
					bTop = y
				}
				if y > bBot {
					bBot = y
				}
			}
		}
	}
	xText := min(img.Bounds().Dx(), int(math.Ceil(float64((objR.X+got.Width)*scale))))
	tTop, tBot, tLeft := -1, -1, -1
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := xText; x < img.Bounds().Dx(); x++ {
			c := img.RGBAAt(x, y)
			if int(c.B)-int(c.R) > 12 {
				if tTop < 0 || y < tTop {
					tTop = y
				}
				if y > tBot {
					tBot = y
				}
				if tLeft < 0 || x < tLeft {
					tLeft = x
				}
			}
		}
	}
	if bTop < 0 || tTop < 0 {
		t.Fatalf("pixels missing: badge=[%d,%d] text=[%d,%d]", bTop, bBot, tTop, tBot)
	}
	side, gap, icon := badgeMetrics(asked)
	return badgePixels{
		asked: asked, size: asked, side: side, gap: gap, icon: icon,
		badgeTop: float64(bTop) / sc, badgeBot: float64(bBot) / sc,
		badgeMid: (float64(bTop) + float64(bBot)) / 2 / sc,
		textTop:  float64(tTop) / sc, textBot: float64(tBot) / sc,
		textMid:      (float64(tTop) + float64(tBot)) / 2 / sc,
		textLeft:     float64(tLeft) / sc,
		topMargin:    float64(tTop-bTop) / sc,
		bottomMargin: float64(bBot-tBot) / sc,
		delta:        (float64(bTop) + float64(bBot) - float64(tTop) - float64(tBot)) / 2 / sc,
	}
}

// measureDotPixels renders a Workstream agent link and scans its 6px status
// dot and neutral text ink separately, returning their vertical centers and
// the text's left ink edge.
func measureDotPixels(t *testing.T, th theme.Name, density theme.Density, scale float32, label, dest string) badgePixels {
	t.Helper()
	ui.TakeTurn(t)
	k := kit.NewAppearance(kit.Appearance{
		Theme: th, Font: theme.FontChoice(""), Size: theme.TextSize(""), Density: density, Zoom: 1,
	})
	m := linkTestMarkdown()
	o := m.Options(k, MarkdownStyle{Size: 13, Roomy: 15})
	o.OnLink = func(string) bool { return true }
	var objR ui.Rect
	var got markdown.InlineObject
	var asked float32
	o.LinkIcon = func(d string, size float32) (markdown.InlineObject, bool) {
		obj, ok := m.linkIcon(k, d, size)
		if !ok {
			return obj, false
		}
		asked, got = size, obj
		orig := obj.Draw
		obj.Draw = func(p *ui.Painter, r ui.Rect) {
			objR = r
			orig(p, r)
		}
		return obj, true
	}
	src := "1. [" + label + "](" + dest + ")\n"
	tt := ui.NewTester(func() {
		k.BindTheme()
		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Padding(k.Px(20), k.Px(32)),
			s.Background(k.T.Background),
		).Children(func() { markdown.View(src, o) })
	}, 420, 140)
	tt.SetScale(scale)
	tt.Frame()
	if got.Width == 0 {
		t.Fatal("dot icon was not drawn")
	}
	wantSlot, wantGap, _ := badgeMetrics(asked)
	if got.Width != wantSlot+wantGap {
		t.Fatalf("dot slot width = %.1f, want %.1f", got.Width, wantSlot+wantGap)
	}
	img := tt.Image()
	sc := float64(scale)
	bg := k.T.Background
	x0 := max(0, int(math.Floor(float64(objR.X*scale)))-2)
	x1 := min(img.Bounds().Dx(), int(math.Ceil(float64((objR.X+wantSlot)*scale)))+2)
	y0 := max(0, int(math.Floor(float64(objR.Y*scale)))-6)
	y1 := min(img.Bounds().Dy(), int(math.Ceil(float64((objR.Y+got.Height)*scale)))+6)
	dTop, dBot := -1, -1
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			d := absInt(int(c.R)-int(bg.R)) + absInt(int(c.G)-int(bg.G)) + absInt(int(c.B)-int(bg.B))
			if d > 12 {
				if dTop < 0 || y < dTop {
					dTop = y
				}
				if y > dBot {
					dBot = y
				}
			}
		}
	}
	xText := min(img.Bounds().Dx(), int(math.Ceil(float64((objR.X+got.Width)*scale))))
	tTop, tBot, tLeft := -1, -1, -1
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := xText; x < img.Bounds().Dx(); x++ {
			c := img.RGBAAt(x, y)
			d := absInt(int(c.R)-int(bg.R)) + absInt(int(c.G)-int(bg.G)) + absInt(int(c.B)-int(bg.B))
			if d > 12 {
				if tTop < 0 || y < tTop {
					tTop = y
				}
				if y > tBot {
					tBot = y
				}
				if tLeft < 0 || x < tLeft {
					tLeft = x
				}
			}
		}
	}
	if dTop < 0 || tTop < 0 {
		t.Fatalf("pixels missing: dot=[%d,%d] text=[%d,%d]", dTop, dBot, tTop, tBot)
	}
	side, gap, icon := badgeMetrics(asked)
	return badgePixels{
		asked: asked, size: asked, side: side, gap: gap, icon: icon,
		badgeTop: float64(dTop) / sc, badgeBot: float64(dBot) / sc,
		badgeMid: (float64(dTop) + float64(dBot)) / 2 / sc,
		textTop:  float64(tTop) / sc, textBot: float64(tBot) / sc,
		textMid:  (float64(tTop) + float64(tBot)) / 2 / sc,
		textLeft: float64(tLeft) / sc,
		delta:    (float64(dTop) + float64(dBot) - float64(tTop) - float64(tBot)) / 2 / sc,
	}
}

func TestBadgeOpticalAlignment(t *testing.T) {
	theme.RegisterFonts()
	root := t.TempDir()
	file := filepath.Join(root, "PDF 图文版（4 页）.pdf")
	if err := os.WriteFile(file, []byte("%PDF-1.4"), 0o644); err != nil {
		t.Fatal(err)
	}
	fileURL := (&url.URL{Scheme: "file", Path: file}).String()
	webURL := "https://github.com/kkkk2323/droi"

	cases := []struct {
		name    string
		theme   theme.Name
		density theme.Density
		scale   float32
		label   string
		dest    string
		size    float32
	}{
		{"comf15-light-1x", theme.Light, theme.DensityComfortable, 1, "PDF 图文版（4 页）", fileURL, 15},
		{"comf15-light-2x", theme.Light, theme.DensityComfortable, 2, "PDF 图文版（4 页）", fileURL, 15},
		{"comf15-dark-2x", theme.Dark, theme.DensityComfortable, 2, "PDF 图文版（4 页）", fileURL, 15},
		{"comf15-web-light-2x", theme.Light, theme.DensityComfortable, 2, "网页", webURL, 15},
		{"comf15-web-dark-2x", theme.Dark, theme.DensityComfortable, 2, "网页", webURL, 15},
		{"comp13-light-1x", theme.Light, theme.DensityCompact, 1, "PDF 图文版（4 页）", fileURL, 13},
		{"comp13-light-2x", theme.Light, theme.DensityCompact, 2, "PDF 图文版（4 页）", fileURL, 13},
		{"comp13-dark-2x", theme.Dark, theme.DensityCompact, 2, "PDF 图文版（4 页）", fileURL, 13},
		{"comp13-web-light-2x", theme.Light, theme.DensityCompact, 2, "网页", webURL, 13},
	}
	for _, c := range cases {
		m := measureBadgePixels(t, c.theme, c.density, c.scale, c.label, c.dest)
		t.Logf("%s: size=%.0f badge %.0fpx icon %.0fpx | badgeY=[%.2f, %.2f] mid=%.2f | textY=[%.2f, %.2f] mid=%.2f | deltaMid=%+.2f margins top/bottom=%.2f/%.2f",
			c.name, m.size, m.side, m.icon, m.badgeTop, m.badgeBot, m.badgeMid, m.textTop, m.textBot, m.textMid, m.delta, m.topMargin, m.bottomMargin)
		wantSide, wantGap, wantIcon := badgeMetrics(c.size)
		if m.asked != c.size {
			t.Errorf("%s: LinkIcon size = %.2f, want %.0f", c.name, m.asked, c.size)
		}
		if m.side != wantSide || m.gap != wantGap || m.icon != wantIcon {
			t.Errorf("%s: badge metrics = (%.1f, %.1f, %.1f), want (%.1f, %.1f, %.1f)",
				c.name, m.side, m.gap, m.icon, wantSide, wantGap, wantIcon)
		}
		if math.Abs(m.delta) > 1.0 {
			t.Errorf("%s: badge mid %.2f vs text mid %.2f differ by %.2fpx, want <= 1.0px", c.name, m.badgeMid, m.textMid, m.delta)
		}
		if m.badgeTop > m.textTop || m.badgeBot < m.textBot {
			t.Errorf("%s: badge [%.2f,%.2f] does not enclose text [%.2f,%.2f]", c.name, m.badgeTop, m.badgeBot, m.textTop, m.textBot)
		}
		if m.topMargin < 0.5 || m.bottomMargin < 0.5 {
			t.Errorf("%s: badge margins top=%.2f bottom=%.2f, want both >= 0.5px", c.name, m.topMargin, m.bottomMargin)
		}
		if math.Abs(m.topMargin-m.bottomMargin) > 1.5 {
			t.Errorf("%s: badge margins top=%.2f bottom=%.2f are not symmetric", c.name, m.topMargin, m.bottomMargin)
		}
	}
}

func TestWorkstreamDotAlignment(t *testing.T) {
	theme.RegisterFonts()
	root := t.TempDir()
	file := filepath.Join(root, "PDF 图文版（4 页）.pdf")
	if err := os.WriteFile(file, []byte("%PDF-1.4"), 0o644); err != nil {
		t.Fatal(err)
	}
	fileURL := (&url.URL{Scheme: "file", Path: file}).String()
	const agentURL = "agent://7b1f6a5c-1111-2222-3333-444455556666"

	// The status dot shares the badge slot width and must put the text on
	// the same left edge as local/web rows.
	k := kit.NewAppearance(kit.Appearance{Theme: theme.Light, Density: theme.DensityComfortable})
	m := linkTestMarkdown()
	for _, size := range []float32{13, 15} {
		obj, ok := m.linkIcon(k, agentURL, size)
		if !ok {
			t.Fatalf("dot icon missing at size %.0f", size)
		}
		slot, gap, _ := badgeMetrics(size)
		wantHeight := max(k.Px(6), 2*size*inkCenterAboveBaseline)
		if obj.Width != slot+gap || obj.Height != wantHeight || obj.Depth != 0 {
			t.Errorf("agent@%.0f = %.1fx%.1f depth %.1f, want %.1fx%.1f depth 0",
				size, obj.Width, obj.Height, obj.Depth, slot+gap, wantHeight)
		}
	}

	cases := []struct {
		name    string
		theme   theme.Name
		density theme.Density
		scale   float32
		size    float32
	}{
		{"comf15-light-2x", theme.Light, theme.DensityComfortable, 2, 15},
		{"comf15-dark-2x", theme.Dark, theme.DensityComfortable, 2, 15},
		{"comf15-light-1x", theme.Light, theme.DensityComfortable, 1, 15},
		{"comp13-light-2x", theme.Light, theme.DensityCompact, 2, 13},
		{"comp13-light-1x", theme.Light, theme.DensityCompact, 1, 13},
	}
	for _, c := range cases {
		// Both rows use the same label so their ink left edges are comparable;
		// width equality is asserted separately in the object geometry check.
		const label = "PDF 图文版（4 页）"
		dot := measureDotPixels(t, c.theme, c.density, c.scale, label, agentURL)
		badge := measureBadgePixels(t, c.theme, c.density, c.scale, label, fileURL)
		t.Logf("%s: dot %.0fpx in %.0fpx slot | dotY=[%.2f, %.2f] mid=%.2f | textY=[%.2f, %.2f] mid=%.2f | deltaMid=%+.2f | textLeft dot/badge=%.2f/%.2f",
			c.name, 6.0, dot.side, dot.badgeTop, dot.badgeBot, dot.badgeMid, dot.textTop, dot.textBot, dot.textMid, dot.delta, dot.textLeft, badge.textLeft)
		if dot.asked != c.size {
			t.Errorf("%s: LinkIcon size = %.2f, want %.0f", c.name, dot.asked, c.size)
		}
		if math.Abs(dot.delta) > 1.0 {
			t.Errorf("%s: dot mid %.2f vs text mid %.2f differ by %.2fpx, want <= 1.0px", c.name, dot.badgeMid, dot.textMid, dot.delta)
		}
		if dot.side != badge.side || dot.gap != badge.gap {
			t.Errorf("%s: dot slot/gap = %.1f/%.1f, badge = %.1f/%.1f", c.name, dot.side, dot.gap, badge.side, badge.gap)
		}
		if math.Abs(dot.textLeft-badge.textLeft) > 0.5 {
			t.Errorf("%s: dot text starts at %.2f, badge row text at %.2f, want aligned", c.name, dot.textLeft, badge.textLeft)
		}
	}
}

package dashkit

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// DrawRing strokes a ring around (cx, cy) in track, and over it, in color,
// the arc of ratio of it, clockwise from the top.
func DrawRing(p *ui.Painter, cx, cy, rad, width float32, ratio float64, track, color s.Color) {
	p.StrokePath(new(ui.Path).Circle(cx, cy, rad), width, track)
	if ratio <= 0 {
		return
	}
	ratio = math.Min(ratio, 1)
	arc := new(ui.Path)
	steps := max(2, int(48*ratio))
	for i := 0; i <= steps; i++ {
		a := -math.Pi/2 + 2*math.Pi*ratio*float64(i)/float64(steps)
		x, y := cx+rad*float32(math.Cos(a)), cy+rad*float32(math.Sin(a))
		if i == 0 {
			arc.MoveTo(x, y)
		} else {
			arc.LineTo(x, y)
		}
	}
	p.StrokePath(arc, width, color)
}

// Ring draws a retained circular progress ring of size DIPs and stroke width,
// repainting automatically when ratio changes without triggering layout.
func (u Look) Ring(size, width float32, ratio ui.Reader[float64], tone Tone) ui.Element {
	dim := u.Px(size)
	stroke := u.Px(width)
	track, fill := u.P.Track, u.Tone(tone)
	el := ui.Box().BaseStyle(s.Width(dim), s.Height(dim), s.NoShrink(true)).Role(ui.RoleMeter)
	if ratio == nil {
		return el.Draw(func(p *ui.Painter, r ui.Rect) {
			rad := min(r.W, r.H)/2 - stroke/2
			if rad > 0 {
				DrawRing(p, r.X+r.W/2, r.Y+r.H/2, rad, stroke, 0, track, fill)
			}
		})
	}
	el.Range(0, 1, ratio.Get).Draw(func(p *ui.Painter, r ui.Rect) {
		rad := min(r.W, r.H)/2 - stroke/2
		if rad > 0 {
			DrawRing(p, r.X+r.W/2, r.Y+r.H/2, rad, stroke, ratio.Peek(), track, fill)
		}
	})
	ui.Effect(func() {
		_ = ratio.Get()
		el.Repaint()
	})
	return el
}

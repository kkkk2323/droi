package sessionview

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/mermaid"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// diagram is a Mermaid block laid out once with its shapes as the Painter
// draws them.
type diagram struct {
	scene *mermaid.Scene
	err   error
	draws []shapeDraw // per shape
}

// shapeDraw is a shape as the Painter draws it. The Painter draws a path
// from a mask of its bounds in the text atlas, which a few long edges or
// big boxes fill up, leaving the frame's later shapes and new glyphs
// undrawn; so a box of axis-aligned sides draws as a rectangle, and a big
// outline strokes in pieces: its horizontal and vertical sides as lines,
// the rest as short paths.
type shapeDraw struct {
	box    *ui.Rect
	fill   *ui.Path
	stroke []*ui.Path   // the outline, its pieces, or its dashes
	lines  [][4]float32 // x0, y0, x1, y1
}

// splitArea is the area of an outline's bounds, in DIPs, past which it
// strokes in pieces, and maxPiece the longest of its slanted lines.
const (
	splitArea = 160 * 160
	maxPiece  = 128
)

func layoutDiagram(src string, size float32) *diagram {
	d := &diagram{}
	d.scene, d.err = mermaid.Render(src, mermaid.Options{FontSize: size})
	if d.err == nil {
		d.draws = make([]shapeDraw, len(d.scene.Shapes))
		for i, sh := range d.scene.Shapes {
			d.draws[i] = drawOf(sh)
		}
	}
	return d
}

// mermaidBlock mounts a ```mermaid code block ONCE: while streaming (b.Open)
// or when layout fails it shows DefaultCodeBlock; once closed and rendered it
// shows the diagram with a reactive toggle to its source.
func (m *Markdown) mermaidBlock(k *kit.Kit, b *markdown.CodeBlockView, em float32) {
	size := float32(math.Round(float64(em*0.8*2))) / 2
	diag := ui.NewMemoFunc(func() *diagram {
		if b.Open() {
			return nil
		}
		return layoutDiagram(b.Code(), size)
	}, func(a, b *diagram) bool { return a == b })

	ui.Show(func() bool {
		d := diag.Get()
		return d != nil && d.err == nil
	}, func() {
		t := k.T
		showCode := ui.NewSignal(false)
		labelFn := func() string {
			if showCode.Get() {
				return l10n.L("Show diagram")
			}
			return l10n.L("Show source")
		}
		box := ui.Column().Direction(ui.LeftToRight).Role(ui.RoleGroup).Label(l10n.L("Mermaid diagram")).Style(
			theme.Surface(t.Background, t.Border, k.Px(10)), s.AlignSelf(s.Stretch), s.Overflow(s.Clip),
		)
		box.Children(func() {
			ui.Row().Style(
				s.Align(s.Center), s.Gap(em*0.25), s.Padding(em*0.35, em*0.4, 0, em*0.75),
			).Children(func() {
				ui.Text("mermaid").Unselectable().Style(s.FontSize(em*0.8), s.TextColor(t.MutedForeground))
				ui.Spacer()
				btn := ui.ButtonBase().Label(labelFn).Style(
					s.Padding(em*0.2, em*0.45), s.Radius(5), s.Cursor(s.CursorPointer),
					s.Hover(s.Background(t.Foreground.Alpha(0.08))),
				).OnClick(func() { showCode.Set(!showCode.Peek()) })
				btn.Children(func() {
					ui.Text(labelFn).Style(s.FontSize(em*0.8), s.TextColor(t.MutedForeground))
				})
				b.CopyButton()
			})
			ui.Show(showCode, func() {
				b.Body()
			}, func() {
				ui.DynamicOn(diag.Get, func(d *diagram) {
					if d == nil || d.err != nil {
						return
					}
					sc := d.scene
					pad := em * 0.75
					ui.ScrollView().Style(
						s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.AlignSelf(s.Stretch),
					).Children(func() {
						ui.Box().Role(ui.RoleImage).Label(l10n.L("Diagram: %s", sc.Kind)).Style(
							s.Width(sc.Width+2*pad), s.Height(sc.Height+2*pad), s.NoShrink(true),
						).Draw(func(p *ui.Painter, r ui.Rect) {
							paintDiagram(p, k, d, r.X+pad, r.Y+pad)
						})
					})
				})
			})
		})
	}, func() {
		markdown.DefaultCodeBlock(b)
	})
}

// paintDiagram draws a laid-out diagram with its top-left corner at (x, y),
// in the theme's colors, its labels in the monospace font it was measured for.
func paintDiagram(p *ui.Painter, k *kit.Kit, d *diagram, x, y float32) {
	p.Transform(ui.Translation(x, y), func() {
		for i, sh := range d.scene.Shapes {
			dr := d.draws[i]
			fill, filled := diagramColor(k, sh.Fill)
			stroke, stroked := diagramColor(k, sh.Stroke)
			stroked = stroked && sh.StrokeWidth > 0
			if r := dr.box; r != nil {
				if filled {
					p.Fill(*r, fill, 0)
				}
				if w := sh.StrokeWidth; stroked {
					// Border draws inside the rectangle; a path's stroke is
					// centred on its outline. Width precedes radius in MyGo 1.0!
					p.Border(ui.Rect{X: r.X - w/2, Y: r.Y - w/2, W: r.W + w, H: r.H + w}, stroke, w, 0)
				}
				continue
			}
			if filled && dr.fill != nil {
				p.FillPath(dr.fill, fill)
			}
			if stroked {
				for _, path := range dr.stroke {
					p.StrokePath(path, sh.StrokeWidth, stroke)
				}
				for _, l := range dr.lines {
					p.Line(l[0], l[1], l[2], l[3], sh.StrokeWidth, stroke)
				}
			}
		}
		for _, tx := range d.scene.Texts {
			color, ok := diagramColor(k, tx.Color)
			if !ok {
				continue
			}
			weight := s.Regular
			if tx.Bold {
				weight = s.Semibold
			}
			l := p.ShapeText(tx.Text, s.Of(s.Font(k.Mono), s.FontSize(tx.Size), s.FontWeight(weight)), 0)
			w, h := l.Width, l.Height
			left := tx.X
			switch tx.Align {
			case mermaid.AlignCenter:
				left += (tx.W - w) / 2
			case mermaid.AlignEnd:
				left += tx.W - w
			}
			p.Text(l, left, tx.Y+(tx.H-h)/2, color)
		}
	})
}

// diagramColor is a diagram's paint in the theme; false for none. Every
// color is opaque, so that the segments of an outline do not show darker
// where they meet.
func diagramColor(k *kit.Kit, paint mermaid.Paint) (s.Color, bool) {
	t := k.T
	switch paint {
	case mermaid.PaintBackground:
		return t.Background, true
	case mermaid.PaintSurface:
		return t.Card, true
	case mermaid.PaintSurfaceAlt:
		return t.Muted.Alpha(0.6).Over(t.Background), true
	case mermaid.PaintBorder:
		return t.Foreground.Alpha(0.45).Over(t.Background), true
	case mermaid.PaintLine:
		return t.MutedForeground, true
	case mermaid.PaintForeground:
		return t.Foreground, true
	case mermaid.PaintMuted:
		return t.MutedForeground, true
	case mermaid.PaintAccent:
		return t.Primary, true
	}
	return s.Color{}, false
}

// drawOf is how a shape draws: dashed, as one path per dash (the Painter
// strokes paths solid) and unfilled.
func drawOf(sh mermaid.Shape) shapeDraw {
	if len(sh.Dash) > 0 {
		return shapeDraw{stroke: dashes(flatten(sh.Path), sh.Dash)}
	}
	if r, ok := axisBox(sh.Path); ok {
		return shapeDraw{box: &r}
	}
	whole := new(ui.Path)
	for _, op := range sh.Path {
		switch op.Kind {
		case mermaid.MoveTo:
			whole.MoveTo(op.X, op.Y)
		case mermaid.LineTo:
			whole.LineTo(op.X, op.Y)
		case mermaid.QuadTo:
			whole.QuadTo(op.X1, op.Y1, op.X, op.Y)
		case mermaid.CubicTo:
			whole.CubeTo(op.X1, op.Y1, op.X2, op.Y2, op.X, op.Y)
		case mermaid.Close:
			whole.Close()
		}
	}
	d := shapeDraw{fill: whole, stroke: []*ui.Path{whole}}
	if b := whole.Bounds(); b.W*b.H > splitArea {
		d.lines, d.stroke = pieces(sh.Path)
	}
	return d
}

// axisBox is the rectangle of an outline that is one closed run of four
// axis-aligned sides.
func axisBox(ops []mermaid.Op) (ui.Rect, bool) {
	var pts [][2]float32
	closed := false
	for i, op := range ops {
		switch {
		case op.Kind == mermaid.MoveTo && i == 0, op.Kind == mermaid.LineTo:
			pts = append(pts, [2]float32{op.X, op.Y})
		case op.Kind == mermaid.Close && i == len(ops)-1:
			closed = true
		default:
			return ui.Rect{}, false
		}
	}
	if len(pts) == 5 && pts[4] == pts[0] {
		pts, closed = pts[:4], true
	}
	if !closed || len(pts) != 4 {
		return ui.Rect{}, false
	}
	for i, a := range pts {
		b := pts[(i+1)%4]
		if (a[0] == b[0]) == (a[1] == b[1]) {
			return ui.Rect{}, false
		}
	}
	x0, x1 := min(pts[0][0], pts[2][0]), max(pts[0][0], pts[2][0])
	y0, y1 := min(pts[0][1], pts[2][1]), max(pts[0][1], pts[2][1])
	return ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, true
}

// pieces cuts an outline into its horizontal and vertical lines, and
// paths of its curves and of its slanted lines, cut maxPiece long.
func pieces(ops []mermaid.Op) (lines [][4]float32, paths []*ui.Path) {
	var start, at [2]float32
	line := func(to [2]float32) {
		if at == to {
			return
		}
		if at[0] == to[0] || at[1] == to[1] {
			lines = append(lines, [4]float32{at[0], at[1], to[0], to[1]})
			return
		}
		n := math.Ceil(math.Hypot(float64(to[0]-at[0]), float64(to[1]-at[1])) / maxPiece)
		from := at
		for i := 1.0; i <= n; i++ {
			next := to
			if i < n {
				k := float32(i / n)
				next = [2]float32{at[0] + (to[0]-at[0])*k, at[1] + (to[1]-at[1])*k}
			}
			paths = append(paths, new(ui.Path).MoveTo(from[0], from[1]).LineTo(next[0], next[1]))
			from = next
		}
	}
	for _, op := range ops {
		to := [2]float32{op.X, op.Y}
		switch op.Kind {
		case mermaid.MoveTo:
			start = to
		case mermaid.LineTo:
			line(to)
		case mermaid.QuadTo:
			paths = append(paths, new(ui.Path).MoveTo(at[0], at[1]).QuadTo(op.X1, op.Y1, op.X, op.Y))
		case mermaid.CubicTo:
			paths = append(paths, new(ui.Path).MoveTo(at[0], at[1]).CubeTo(op.X1, op.Y1, op.X2, op.Y2, op.X, op.Y))
		case mermaid.Close:
			line(start)
			to = start
		}
		at = to
	}
	return lines, paths
}

// flatten turns a path's curves into lines: polylines, one per subpath.
func flatten(ops []mermaid.Op) [][][2]float32 {
	var lines [][][2]float32
	var cur [][2]float32
	var start, at [2]float32
	end := func() {
		if len(cur) > 1 {
			lines = append(lines, cur)
		}
		cur = nil
	}
	const steps = 8
	for _, op := range ops {
		switch op.Kind {
		case mermaid.MoveTo:
			end()
			at = [2]float32{op.X, op.Y}
			start = at
			cur = [][2]float32{at}
		case mermaid.LineTo:
			at = [2]float32{op.X, op.Y}
			cur = append(cur, at)
		case mermaid.QuadTo:
			p0 := at
			for i := 1; i <= steps; i++ {
				t := float32(i) / steps
				u := 1 - t
				cur = append(cur, [2]float32{u*u*p0[0] + 2*u*t*op.X1 + t*t*op.X, u*u*p0[1] + 2*u*t*op.Y1 + t*t*op.Y})
			}
			at = [2]float32{op.X, op.Y}
		case mermaid.CubicTo:
			p0 := at
			for i := 1; i <= steps; i++ {
				t := float32(i) / steps
				u := 1 - t
				cur = append(cur, [2]float32{
					u*u*u*p0[0] + 3*u*u*t*op.X1 + 3*u*t*t*op.X2 + t*t*t*op.X,
					u*u*u*p0[1] + 3*u*u*t*op.Y1 + 3*u*t*t*op.Y2 + t*t*t*op.Y,
				})
			}
			at = [2]float32{op.X, op.Y}
		case mermaid.Close:
			cur = append(cur, start)
			at = start
		}
	}
	end()
	return lines
}

// dashes cuts polylines into the dashes of an on/off pattern, which runs on
// across their corners.
func dashes(lines [][][2]float32, pattern []float32) []*ui.Path {
	var total float32
	for _, d := range pattern {
		total += d
	}
	if total <= 0 {
		return nil
	}
	var out []*ui.Path
	for _, line := range lines {
		idx, left, on := 0, pattern[0], true
		var dash *ui.Path
		for i := 1; i < len(line); i++ {
			a, b := line[i-1], line[i]
			seg := float32(math.Hypot(float64(b[0]-a[0]), float64(b[1]-a[1])))
			pos := float32(0)
			for seg-pos > 0 {
				step := min(left, seg-pos)
				x0, y0 := a[0]+(b[0]-a[0])*pos/seg, a[1]+(b[1]-a[1])*pos/seg
				x1, y1 := a[0]+(b[0]-a[0])*(pos+step)/seg, a[1]+(b[1]-a[1])*(pos+step)/seg
				if on {
					if dash == nil {
						dash = new(ui.Path).MoveTo(x0, y0)
					}
					dash.LineTo(x1, y1)
				}
				pos += step
				left -= step
				if left <= 0 {
					if on && dash != nil {
						out = append(out, dash)
						dash = nil
					}
					idx = (idx + 1) % len(pattern)
					left, on = pattern[idx], !on
				}
			}
		}
		if dash != nil {
			out = append(out, dash)
		}
	}
	return out
}

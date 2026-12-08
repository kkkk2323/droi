package dashkit

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// AxisLabel draws a tick's label of a chart.Plot's axes.
func (u Look) AxisLabel() func(chart.Side, chart.Tick) {
	return func(_ chart.Side, t chart.Tick) {
		u.Text(t.Label, 10).Style(s.TextColor(u.P.Tertiary), s.FontFeatures("tnum"), s.NoWrap(true))
	}
}

// GridLines paints a hairline across the plot at each tick.
func (u Look) GridLines(area ui.Element, ticks []chart.Tick) {
	line := u.P.Line
	area.Draw(func(p *ui.Painter, r ui.Rect) {
		for _, t := range ticks {
			y := chart.Y(r, t.At)
			p.Line(r.X, y, r.X+r.W, y, 1, line)
		}
	})
}

// ChartTip attaches a pass-through tooltip card beside target (or above when !side).
func (u Look) ChartTip(target ui.Element, side bool, build func()) {
	p := u.P
	place := ui.Placement{Side: ui.SideTop, Align: s.Center, Offset: u.Px(6)}
	if side {
		place = ui.Placement{Side: ui.SideRight, Align: s.Center, Offset: u.Px(8)}
	}
	ui.AttachTo(target, place, func(panel ui.Element) {
		panel.Role(ui.RoleTooltip).PassThrough(true).BaseStyle(
			s.Gap(u.Px(4)), s.Padding(u.Px(8), u.Px(10)), s.MaxWidth(u.Px(320)),
			theme.Surface(p.Card, p.Line, u.Px(8)),
			s.Shadow(s.BoxShadow{Y: u.Px(6), Blur: u.Px(16), Spread: -u.Px(4), Color: p.Shadow}),
		).Children(build)
	})
}

// bandStep is the i-th band of x with half the gap to each neighbour.
func bandStep(x chart.Band, i int) chart.Span {
	b := x.Band(i)
	pad := x.Width() * x.Inner / (1 - x.Inner) / 2
	return chart.Span{Lo: b.Lo - pad, Hi: b.Hi + pad}
}

// Chart is v's bars against its limit, a dashed line; today's bar is the
// accent, a bar over the limit amber.
func (u Look) Chart(v ChartView, height float32) ui.Element {
	n := len(v.Bars)
	if v.Top <= 0 || n == 0 {
		return ui.Element{}
	}
	p := u.P
	height = u.Px(height)
	x := chart.NewBand(make([]string, n)...).Padding(0.3, 0.05)
	k := v.Scale
	y := chart.NewLinear(0, v.Top*k).Nice(3)
	y.Format = v.Tick
	ticks := y.Ticks(3)
	xs := make([]float32, n)
	for i := range xs {
		xs[i] = x.At(i)
	}
	names := []chart.Tick{{At: xs[0], Label: v.First}, {At: xs[n-1], Label: v.Last}}
	sel := ui.NewSignal(-1)
	return chart.Plot(chart.Axes{Left: ticks, Bottom: names, Label: u.AxisLabel(), Gap: u.Px(6)}, func(area ui.Element) {
		u.GridLines(area, ticks)
		limit, dash := y.At(v.Limit*k), p.Secondary.Alpha(0.8)
		area.DrawOver(func(pt *ui.Painter, r ui.Rect) {
			ly := chart.Y(r, limit)
			for lx := r.X; lx < r.X+r.W; lx += 7 {
				pt.Line(lx, ly, min(lx+4, r.X+r.W), ly, 1, dash)
			}
		})
		chart.Select(area, chart.Selection{
			Index: sel, Xs: func() []float32 { return xs }, Label: v.Label,
			Describe: func(i int) string { return v.Bars[i].Help },
		})
		ui.DynamicOn(sel.Get, func(at int) {
			if at < 0 || at >= n {
				return
			}
			band := chart.Rect(bandStep(x, at), chart.Span{Hi: 1}).Key("hovered").Style(s.Radius(u.Px(4)), s.Background(p.Hover))
			u.ChartTip(band, true, func() { u.Text(v.Bars[at].Help, 12).Style(s.FontFeatures("tnum"), s.NoWrap(true)) })
		})
		for i, b := range v.Bars {
			color := p.Accent.Alpha(0.28)
			switch {
			case b.Today && b.Over:
				color = p.Danger
			case b.Today:
				color = p.Accent
			case b.Over:
				color = p.Warning.Alpha(0.6)
			}
			top := max(y.At(b.Value*k), 2/height)
			chart.Rect(x.Band(i), chart.Span{Hi: top}).Key(i).Role(ui.RoleMeter).Label(b.Help).Style(s.Radius(u.Px(3)), s.Background(color))
		}
	}).Label(v.Label).Style(s.Height(height))
}

func (u Look) trendColors() []s.Color {
	p := u.P
	return []s.Color{p.Accent, p.Series[0], p.Series[1], p.Series[2], p.Series[3], p.Faint}
}

// PartColor is the color of part i of parts, the last being Other.
func (u Look) PartColor(i, parts int) s.Color {
	colors := u.trendColors()
	if i == parts-1 {
		return colors[len(colors)-1]
	}
	return colors[min(i, len(colors)-2)]
}

// TrendChart is a bar per bucket, stacked by legend parts when v.Stacked.
func (u Look) TrendChart(v TrendView, height float32) ui.Element {
	n := len(v.Bars)
	if n == 0 {
		return ui.Element{}
	}
	p := u.P
	x := chart.NewBand(make([]string, n)...).Padding(0.25, 0.05)
	y := chart.NewLinear(0, max(v.Top, 4)).Nice(4)
	y.Format = v.Tick
	ticks := y.Ticks(4)
	xs := make([]float32, n)
	var names []chart.Tick
	for i, b := range v.Bars {
		xs[i] = x.At(i)
		if b.Label != "" {
			names = append(names, chart.Tick{At: xs[i], Label: b.Label})
		}
	}
	sel := ui.NewSignal(-1)
	selected := ui.NewSelector(sel)
	return chart.Plot(chart.Axes{Left: ticks, Bottom: names, Label: u.AxisLabel(), Gap: u.Px(6)}, func(area ui.Element) {
		u.GridLines(area, ticks)
		chart.Select(area, chart.Selection{
			Index: sel, Xs: func() []float32 { return xs }, Label: v.Label,
			Describe: func(i int) string { return v.Bars[i].Help },
		})
		ui.DynamicOn(sel.Get, func(at int) {
			if at < 0 || at >= n {
				return
			}
			band := chart.Rect(bandStep(x, at), chart.Span{Hi: 1}).Key("hovered").Style(s.Radius(u.Px(4)), s.Background(p.Hover))
			u.ChartTip(band, true, func() { u.trendTip(v, v.Bars[at]) })
		})
		for i, b := range v.Bars {
			barIdx, current, lo := i, b.Current, 0.0
			for j, part := range b.Parts {
				if part <= 0 {
					continue
				}
				base := p.Accent
				if v.Stacked {
					base = u.PartColor(j, len(b.Parts))
				}
				rect := chart.Rect(x.Band(barIdx), y.Span(lo, lo+part)).Key([2]int{barIdx, j})
				if current {
					rect.Style(s.Background(base))
				} else {
					dim := base.Alpha(0.82)
					rect.Style(s.Background(func() s.Color {
						if selected.Is(barIdx) {
							return base
						}
						return dim
					}))
				}
				lo += part
			}
		}
	}).Label(v.Label).Description(v.About).Style(s.Height(u.Px(height)))
}

func (u Look) trendTip(v TrendView, b TrendBar) {
	p := u.P
	u.Text(b.Title, 12).Style(s.FontWeight(s.Semibold), s.NoWrap(true))
	u.Text(b.Total, 11).Style(s.TextColor(p.Secondary), s.FontFeatures("tnum"), s.NoWrap(true))
	if len(b.Lines) == 0 {
		return
	}
	ui.Column().Style(s.Gap(u.Px(3)), s.PaddingTop(u.Px(2))).Children(func() {
		for _, l := range b.Lines {
			ui.Row().Key(l.Part).Style(s.Gap(u.Px(6))).Children(func() {
				ui.Box().Style(s.Width(u.Px(8)), s.Height(u.Px(8)), s.Radius(u.Px(2)), s.Background(u.PartColor(l.Part, len(v.Legend))))
				name := u.Text(l.Name, 11).Style(s.TextColor(p.Secondary), s.NoWrap(true))
				if l.Part < len(v.Legend)-1 {
					name.Style(s.Font(u.K.Mono))
				}
				ui.Box().Style(s.Grow(1), s.MinWidth(u.Px(16)))
				u.Text(l.Value, 11).Style(s.FontFeatures("tnum"), s.NoWrap(true))
			})
		}
	})
}

// Legend is the parts' names by their colors; all but Other, the last, in mono.
func (u Look) Legend(names []string) ui.Element {
	return ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Wrap(true), s.Gap(u.Px(14))).Children(func() {
		for i, name := range names {
			ui.Row().Key(i).Style(s.Gap(u.Px(5))).Children(func() {
				ui.Box().Style(s.Width(u.Px(8)), s.Height(u.Px(8)), s.Radius(u.Px(2)), s.Background(u.PartColor(i, len(names))))
				t := u.Text(name, 11).Style(s.TextColor(u.P.Secondary), s.NoWrap(true))
				if i < len(names)-1 {
					t.Style(s.Font(u.K.Mono))
				}
			})
		}
	})
}

// HeatMap is v's rows by the 24 hours; hovering a cell shows its card.
func (u Look) HeatMap(v HeatView) ui.Element {
	days := len(v.Rows)
	if days == 0 {
		return ui.Element{}
	}
	p := u.P
	levels := [5]s.Color{p.Track, p.Accent.Alpha(0.22), p.Accent.Alpha(0.45), p.Accent.Alpha(0.7), p.Accent}
	row := func(d int) int { return days - 1 - d }
	y := chart.NewBand(make([]string, days)...).Padding(0.18, 0)
	x := chart.NewBand(make([]string, 24)...).Padding(0.12, 0)
	var left, bottom []chart.Tick
	for d, r := range v.Rows {
		left = append(left, chart.Tick{At: y.At(row(d)), Label: r.Label})
	}
	for h := 0; h < 24; h += 3 {
		bottom = append(bottom, chart.Tick{At: x.At(h), Label: strconv.Itoa(h)})
	}
	hovered := ui.NewSignal([2]int{-1, -1})
	selected := ui.NewSelector(hovered)
	return chart.Plot(chart.Axes{Left: left, Bottom: bottom, Label: u.AxisLabel(), Gap: u.Px(6)}, func(area ui.Element) {
		cells := make([][24]ui.Element, days)
		area.OnPointerMove(func(px, py float32) {
			b := area.Bounds()
			if b.W <= 0 || b.H <= 0 {
				return
			}
			h, inX := x.Index(px / b.W)
			r, inY := y.Index(1 - py/b.H)
			if inX && inY {
				hovered.Set([2]int{row(r), h})
			} else {
				hovered.Set([2]int{-1, -1})
			}
		}).OnHover(func(in bool) {
			if !in {
				hovered.Set([2]int{-1, -1})
			}
		})
		hiBorder := s.Of(s.BorderWidth(1.5), s.BorderColor(p.Text.Alpha(0.55)))
		for d, r := range v.Rows {
			for h, cell := range r.Cells {
				coord := [2]int{d, h}
				lvl := max(0, min(cell.Level, len(levels)-1))
				cells[d][h] = chart.Rect(x.Band(h), y.Band(row(d))).Key(d*24+h).Role(ui.RoleMeter).Label(cell.Help).
					Style(s.Radius(u.Px(3)), s.Background(levels[lvl]), s.When(func() bool { return selected.Is(coord) }, hiBorder))
			}
		}
		ui.DynamicOn(hovered.Get, func(coord [2]int) {
			hd, hh := coord[0], coord[1]
			if hd < 0 || hd >= days || hh < 0 || hh >= 24 {
				return
			}
			cell := v.Rows[hd].Cells[hh]
			u.ChartTip(cells[hd][hh], false, func() {
				u.Text(cell.Title, 12).Style(s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.NoWrap(true))
				u.Text(cell.Value, 11).Style(s.TextColor(p.Secondary), s.FontFeatures("tnum"), s.NoWrap(true))
			})
		})
	}).Label(v.Label).Description(v.Note).Style(s.Height(u.Px(float32(days*17 + 16))))
}

package sessionview

import (
	"fmt"
	"maps"
	"math"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/mdblocks"
)

// plotBlock mounts a plot code block: parsed reactively from the block's
// code, with series visibility kept across streaming updates.
func (m *Markdown) plotBlock(k *kit.Kit, b *markdown.CodeBlockView) {
	info := b.Info
	dataMemo := ui.NewMemoFunc(func() mdblocks.PlotData {
		return mdblocks.ParsePlot(info, b.Code())
	}, mdblocks.EqualPlot)
	hidden := ui.NewSignalFunc(map[string]bool{}, maps.Equal)
	width := ui.NewSignal(float32(0))
	c := ui.Current()
	toggle := func(key string) {
		next := maps.Clone(hidden.Peek())
		if next == nil {
			next = map[string]bool{}
		}
		if next[key] {
			delete(next, key)
		} else {
			next[key] = true
		}
		hidden.Set(next)
	}
	ui.Dynamic(func() {
		data := dataMemo.Get()
		open := b.Open()
		renderPlot(k, c, data, hidden.Get(), open, toggle, width)
	})
}

func renderPlot(k *kit.Kit, c *ui.Context, data mdblocks.PlotData, hidden map[string]bool, open bool, toggle func(string), width *ui.Signal[float32]) {
	seriesKeys := plotSeriesKeys(data)
	pieKeys := plotPieKeys(data)
	card := ui.Column().Style(plotCardStyle(k), s.Padding(k.Px(12)), s.Gap(k.Px(10)), s.MinWidth(0), s.AlignSelf(s.Stretch))
	card.Role(ui.RoleGroup).Label(l10n.L("Plot: %s", plotTitle(data)))
	card.Draw(func(_ *ui.Painter, r ui.Rect) {
		if r.W > 0 && r.W != width.Peek() {
			w := r.W
			c.Post(func() { width.Set(w) })
		}
	})
	card.Children(func() {
		plotHeader(k, data, hidden, toggle, seriesKeys, pieKeys)
		if !data.HasData() {
			plotPlaceholder(k, data, open)
			return
		}
		if data.Type == "pie" {
			plotPie(k, data, hidden, pieKeys)
			return
		}
		plotAxes(k, data, hidden, seriesKeys, width.Get())
	})
}

// plotSeriesKeys names each series for its legend toggle: the series name,
// with an ordinal when two series share a name. A stream that adds a series
// ahead of others therefore keeps the existing toggles attached to their
// series.
func plotSeriesKeys(data mdblocks.PlotData) []string {
	keys := make([]string, len(data.Series))
	seen := map[string]int{}
	for i, ser := range data.Series {
		base := strings.TrimSpace(ser.Name)
		if base == "" {
			base = fmt.Sprintf("series:%d", i+1)
		}
		seen[base]++
		if seen[base] > 1 {
			keys[i] = fmt.Sprintf("%s#%d", base, seen[base])
		} else {
			keys[i] = base
		}
	}
	return keys
}

func plotPieKeys(data mdblocks.PlotData) []string {
	keys := make([]string, len(data.Labels))
	seen := map[string]int{}
	for i, label := range data.Labels {
		base := strings.TrimSpace(label)
		if base == "" {
			base = fmt.Sprintf("slice:%d", i+1)
		}
		seen[base]++
		if seen[base] > 1 {
			keys[i] = fmt.Sprintf("%s#%d", base, seen[base])
		} else {
			keys[i] = base
		}
	}
	return keys
}

func plotTitle(data mdblocks.PlotData) string {
	if data.Title != "" {
		return data.Title
	}
	return l10n.L("Chart")
}

func plotHeader(k *kit.Kit, data mdblocks.PlotData, hidden map[string]bool, toggle func(string), seriesKeys, pieKeys []string) {
	t := k.T
	ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(k.Px(10)), s.Wrap(true), s.MinWidth(0)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(8)), s.Wrap(true), s.MinWidth(0)).Children(func() {
			if data.Title != "" {
				k.Text(data.Title, 13, 18).Style(s.FontWeight(s.Semibold), s.TextColor(t.Foreground))
			}
			if data.Subtitle != "" {
				k.Text(data.Subtitle, 12, 18).Style(s.TextColor(t.MutedForeground))
			}
			if data.Unit != "" {
				k.Text(l10n.L("Unit: %s", data.Unit), 11, 16).Style(s.TextColor(t.MutedForeground))
			}
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(2)), s.Wrap(true), s.MinWidth(0)).Children(func() {
			if data.Type == "pie" {
				for i, label := range data.Labels {
					if len(data.Series) == 0 {
						break
					}
					key := pieKeys[i]
					plotLegendPill(k, label, plotColor(k, i), !hidden[key], func() { toggle(key) })
				}
				return
			}
			for i, ser := range data.Series {
				key := seriesKeys[i]
				plotLegendPill(k, ser.Name, plotColor(k, i), !hidden[key], func() { toggle(key) })
			}
		})
	})
}

func plotLegendPill(k *kit.Kit, label string, color s.Color, visible bool, onClick func()) {
	t := k.T
	if label == "" {
		label = l10n.L("Series")
	}
	fg := t.Foreground
	dot := color
	bg := t.Muted
	if !visible {
		fg = t.MutedForeground
		dot = t.MutedForeground.Alpha(0.4)
		bg = s.Transparent
	}
	b := ui.ButtonBase().Role(ui.RoleToggleButton).Label(l10n.L("Toggle %s", label)).Checked(visible).OnClick(onClick)
	b.Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(k.Px(5)),
		s.Padding(k.Px(3), k.Px(7)), s.Radius(k.Px(6)), s.Cursor(s.CursorPointer),
		s.Background(bg), s.Hover(s.Background(t.Foreground.Alpha(0.08))),
	)
	b.Children(func() {
		ui.Box().Style(s.Width(k.Px(8)), s.Height(k.Px(8)), s.Radius(k.Px(4)), s.Background(dot), s.NoShrink(true))
		k.Text(label, 11, 16).Style(s.TextColor(fg), s.NoWrap(true))
	})
}

func plotPlaceholder(k *kit.Kit, data mdblocks.PlotData, open bool) {
	t := k.T
	msg := l10n.L("No data to plot")
	if open {
		msg = l10n.L("Waiting for data…")
	}
	ui.Box().Role(ui.RoleGroup).Label(msg).Style(
		s.Height(k.Px(data.Height)), s.Align(s.Center), s.Justify(s.Center), s.MinWidth(0),
	).Draw(func(p *ui.Painter, r ui.Rect) {
		for i := 1; i <= 3; i++ {
			y := r.Y + r.H*float32(i)/4
			p.Line(r.X+r.W*0.04, y, r.X+r.W*0.96, y, 1, t.Border.Alpha(0.55))
		}
	}).Children(func() {
		k.Text(msg, 11, 16).Style(s.TextColor(t.MutedForeground))
	})
}

func plotAxes(k *kit.Kit, data mdblocks.PlotData, hidden map[string]bool, seriesKeys []string, width float32) {
	t := k.T
	n := len(data.Labels)
	if n == 0 {
		plotPlaceholder(k, data, false)
		return
	}
	visible := make([]int, 0, len(data.Series))
	for i := range data.Series {
		if !hidden[seriesKeys[i]] {
			visible = append(visible, i)
		}
	}
	if len(visible) == 0 {
		plotPlaceholder(k, data, false)
		return
	}
	var values []float64
	for _, si := range visible {
		for _, v := range data.Series[si].Values {
			if !math.IsNaN(v) && !math.IsInf(v, 0) {
				values = append(values, v)
			}
		}
	}
	lo, hi := 0.0, 1.0
	if len(values) > 0 {
		lo, hi = chart.Extent(values...)
	}
	if data.Type == "area" || data.Type == "bar" {
		lo, hi = min(lo, 0), max(hi, 0)
	}
	if hi == lo {
		d := math.Abs(hi) * 0.1
		if d == 0 {
			d = 1
		}
		lo, hi = lo-d, hi+d
	}
	// Keep at least 20% headroom above the largest visible value.
	hi += (hi - lo) * 0.2
	lo, hi, yvals := niceTicks(lo, hi)
	y := chart.NewLinear(lo, hi)
	yTicks := make([]chart.Tick, len(yvals))
	for i, v := range yvals {
		yTicks[i] = chart.Tick{At: y.At(v), Value: v, Label: plotTickLabel(v)}
	}
	x := chart.NewBand(data.Labels...).Padding(0.24, 0.06)
	xFrac := make([]float32, n)
	for i := range xFrac {
		if data.Type == "bar" {
			xFrac[i] = x.At(i)
		} else if n == 1 {
			xFrac[i] = 0.5
		} else {
			xFrac[i] = float32(i) / float32(n-1)
		}
	}
	bottom := plotBottomTicks(data.Labels, xFrac, width)
	label := func(_ chart.Side, tick chart.Tick) {
		k.Text(tick.Label, 10, 14).Style(s.TextColor(t.MutedForeground), s.FontFeatures("tnum"), s.NoWrap(true))
	}
	chart.Plot(chart.Axes{Left: yTicks, Bottom: bottom, Label: label, Gap: k.Px(6)}, func(area ui.Element) {
		if data.Type == "bar" {
			slot := float32(1) / float32(len(visible))
			for j, si := range visible {
				color := plotColor(k, si)
				ser := data.Series[si]
				for i := 0; i < n && i < len(ser.Values); i++ {
					v := ser.Values[i]
					if math.IsNaN(v) || math.IsInf(v, 0) {
						continue
					}
					band := x.Band(i)
					w := band.Hi - band.Lo
					loF := band.Lo + w*slot*float32(j) + w*slot*0.1
					hiF := band.Lo + w*slot*float32(j+1) - w*slot*0.1
					help := plotPointLabel(ser.Name, data.Labels[i], v, data.Unit)
					chart.Rect(chart.Span{Lo: loF, Hi: hiF}, y.Span(0, v)).Key([2]int{si, i}).
						Role(ui.RoleMeter).Label(help).Style(s.Background(color), s.Radius(k.Px(3)))
				}
			}
			return
		}
		xs := make([]float32, n)
		copy(xs, xFrac)
		zero := make([]float32, n)
		for i := range zero {
			zero[i] = y.At(0)
		}
		ysBySeries := make([][]float32, len(data.Series))
		for si := range data.Series {
			ys := make([]float32, n)
			for i := 0; i < n; i++ {
				if i < len(data.Series[si].Values) && !math.IsNaN(data.Series[si].Values[i]) && !math.IsInf(data.Series[si].Values[i], 0) {
					ys[i] = y.At(data.Series[si].Values[i])
				} else {
					ys[i] = float32(math.NaN())
				}
			}
			ysBySeries[si] = ys
		}
		area.Draw(func(p *ui.Painter, r ui.Rect) {
			for _, tick := range yTicks {
				gy := chart.Y(r, tick.At)
				p.Line(r.X, gy, r.X+r.W, gy, 1, t.Border.Alpha(0.55))
			}
			if data.Type == "area" {
				for _, si := range visible {
					color := plotColor(k, si)
					p.FillPath(chart.Area(r, xs, zero, ysBySeries[si], chart.CurveMonotone), color.Alpha(0.14))
				}
			}
			for _, si := range visible {
				color := plotColor(k, si)
				p.StrokePath(chart.Line(r, xs, ysBySeries[si], chart.CurveMonotone), 2, color)
				if n <= 16 {
					for i := range xs {
						yy := ysBySeries[si][i]
						if yy != yy {
							continue
						}
						cx, cy := chart.X(r, xs[i]), chart.Y(r, yy)
						p.Fill(ui.Rect{X: cx - 2.5, Y: cy - 2.5, W: 5, H: 5}, color, 2.5)
					}
				}
			}
		})
	}).Label(l10n.L("Plot: %s", plotTitle(data))).Style(s.Height(k.Px(data.Height)), s.Width(s.Fill))
}

// plotBottomTicks chooses the labels along the x axis: all of them while
// they fit the plot's width (a week shows every day), else a uniform stride
// so the remaining labels are evenly spaced and never overlap.
func plotBottomTicks(labels []string, xs []float32, width float32) []chart.Tick {
	n := len(labels)
	if n == 0 {
		return nil
	}
	maxTicks := n
	if width > 0 {
		avail := width - 70 // card padding and the left axis
		if avail < 60 {
			avail = 60
		}
		var sum float32
		for _, label := range labels {
			r := []rune(truncateRunes(label, 9))
			sum += float32(len(r))*6.2 + 14
		}
		avg := sum / float32(n)
		if avg > 0 {
			maxTicks = int(avail / avg)
		}
		if maxTicks < 2 {
			maxTicks = 2
		}
		if maxTicks > n {
			maxTicks = n
		}
	}
	var idx []int
	if n <= maxTicks {
		for i := range labels {
			idx = append(idx, i)
		}
	} else {
		step := int(math.Ceil(float64(n-1) / float64(maxTicks-1)))
		if step < 1 {
			step = 1
		}
		for i := 0; i < n; i += step {
			idx = append(idx, i)
		}
	}
	out := make([]chart.Tick, len(idx))
	for j, i := range idx {
		out[j] = chart.Tick{At: xs[i], Value: float64(i), Label: truncateRunes(labels[i], 9)}
	}
	return out
}

func plotPie(k *kit.Kit, data mdblocks.PlotData, hidden map[string]bool, pieKeys []string) {
	if len(data.Series) == 0 {
		plotPlaceholder(k, data, false)
		return
	}
	vals := data.Series[0].Values
	labels := data.Labels
	if len(labels) < len(vals) {
		labels = append([]string(nil), labels...)
		for len(labels) < len(vals) {
			labels = append(labels, strconv.Itoa(len(labels)+1))
		}
	}
	shown := make([]float64, len(vals))
	total := 0.0
	for i, v := range vals {
		if i < len(pieKeys) && hidden[pieKeys[i]] || math.IsNaN(v) || v <= 0 {
			continue
		}
		shown[i] = v
		total += v
	}
	if total <= 0 {
		plotPlaceholder(k, data, false)
		return
	}
	slices := chart.Pie(shown, 0.02)
	ui.Box().Role(ui.RoleImage).Label(l10n.L("Plot: %s", plotTitle(data))).Style(
		s.Height(k.Px(data.Height)), s.Width(s.Fill), s.MinWidth(0),
	).Draw(func(p *ui.Painter, r ui.Rect) {
		outer := min(r.W, r.H) * 0.44
		if outer <= 0 {
			return
		}
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		inner := outer * 0.56
		for i, sl := range slices {
			if shown[i] <= 0 {
				continue
			}
			p.FillPath(chart.Sector(cx, cy, inner, outer, sl), plotColor(k, i))
		}
	})
}

func plotPointLabel(series, label string, v float64, unit string) string {
	val := plotTickLabel(v)
	if unit != "" {
		val += " " + unit
	}
	if series == "" {
		return label + ": " + val
	}
	return series + " · " + label + ": " + val
}

func plotTickLabel(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return ""
	}
	if v == 0 {
		return "0"
	}
	av := math.Abs(v)
	switch {
	case av >= 1e9:
		return trimZero(v/1e9) + "B"
	case av >= 1e6:
		return trimZero(v/1e6) + "M"
	case av >= 1e4:
		return trimZero(v/1e3) + "k"
	}
	s := strconv.FormatFloat(v, 'f', -1, 64)
	if len(s) > 8 {
		s = strconv.FormatFloat(v, 'g', 4, 64)
	}
	return s
}

func trimZero(v float64) string {
	s := strconv.FormatFloat(v, 'f', 1, 64)
	return strings.TrimSuffix(s, ".0")
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 1 {
		return string(r[:max])
	}
	return string(r[:max-1]) + "…"
}

func niceStep(raw float64) float64 {
	if raw <= 0 || math.IsNaN(raw) || math.IsInf(raw, 0) {
		return 1
	}
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	norm := raw / mag
	var step float64
	switch {
	case norm <= 1:
		step = 1
	case norm <= 2:
		step = 2
	case norm <= 2.5:
		step = 2.5
	case norm <= 5:
		step = 5
	default:
		step = 10
	}
	return step * mag
}

// niceTicks returns a round domain with about four ticks, keeping at least
// the headroom the caller added.
func niceTicks(lo, hi float64) (float64, float64, []float64) {
	if hi <= lo {
		hi = lo + 1
	}
	span := hi - lo
	step := niceStep(span / 3)
	if step <= 0 {
		step = 1
	}
	var nlo, nhi float64
	var ticks []float64
	for iter := 0; iter < 8; iter++ {
		nlo = math.Floor(lo/step) * step
		nhi = math.Ceil(hi/step) * step
		count := int(math.Round((nhi-nlo)/step)) + 1
		if count == 4 {
			break
		}
		if count < 4 {
			step /= 2
		} else {
			step *= 2
		}
	}
	if nhi <= nlo {
		nhi = nlo + step
	}
	count := int(math.Round((nhi-nlo)/step)) + 1
	if count < 2 {
		count = 2
	}
	if count > 12 {
		count = 12
	}
	ticks = make([]float64, 0, count)
	for i := 0; i < count; i++ {
		v := nlo + float64(i)*step
		if math.Abs(v) < step*1e-9 {
			v = 0
		}
		ticks = append(ticks, v)
	}
	return nlo, nhi, ticks
}

package sessionview

import (
	"math"
	"sort"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	jr "github.com/kkkk2323/droi/apps/native/pkg/jsonrender"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// renderTree draws a json-render block of a reply: the CLI's terminal
// components, as the web Client's RenderTree draws them.
func renderTree(k *kit.Kit, spec *jr.Spec) {
	if spec == nil {
		return
	}
	r := treeRenderer{k: k, spec: spec}
	ui.Column().Style(s.MarginY(k.Px(4)), s.Gap(k.Px(8)), s.FontSize(k.Px(13))).Children(func() {
		r.node(spec.Root, map[string]bool{})
	})
}

type treeRenderer struct {
	k    *kit.Kit
	spec *jr.Spec
}

func (r treeRenderer) toneText(t jr.Tone, fallback s.Color) s.Color {
	th := r.k.T
	switch t {
	case jr.ToneMuted:
		return th.MutedForeground
	case jr.ToneSuccess:
		return th.Success
	case jr.ToneWarning:
		return th.AttentionForeground
	case jr.ToneError:
		return th.DestructiveForeground
	case jr.ToneInfo:
		return th.InfoForeground
	}
	return fallback
}

func (r treeRenderer) toneFill(t jr.Tone) s.Color {
	th := r.k.T
	switch t {
	case jr.ToneMuted:
		return th.MutedForeground.Alpha(0.6)
	case jr.ToneSuccess:
		return th.Success
	case jr.ToneWarning:
		return th.Attention
	case jr.ToneError:
		return th.Destructive
	case jr.ToneInfo:
		return th.Info
	}
	return th.Foreground.Alpha(0.7)
}

func toneIcon(t jr.Tone) string {
	switch t {
	case jr.ToneSuccess:
		return "circle-check"
	case jr.ToneWarning:
		return "triangle-alert"
	case jr.ToneError:
		return "circle-x"
	}
	return "info"
}

// cells is the CLI's terminal cells of spacing, 4px each, up to 8.
func (r treeRenderer) cells(p map[string]any, key string, def float64) float32 {
	n, ok := jr.Num(p, key)
	if !ok {
		n = def
	}
	return r.k.Px(float32(math.Min(8, math.Max(0, n)) * 4))
}

func (r treeRenderer) children(id string, seen map[string]bool) {
	for _, ch := range jr.ChildrenOf(r.spec, id, seen) {
		r.node(ch, seen)
	}
}

func (r treeRenderer) node(id string, seen map[string]bool) {
	el, ok := r.spec.Elements[id]
	if !ok {
		return
	}
	below := make(map[string]bool, len(seen)+1)
	for k := range seen {
		below[k] = true
	}
	below[id] = true
	k, t, p := r.k, r.k.T, el.Props
	text := func(str string, size, lh float32) ui.Element { return k.Text(str, size, lh) }
	switch el.Type {
	case "Box":
		st := s.Of(s.Wrap(true), s.MinWidth(0), s.Gap(r.cells(p, "gap", 0)), s.Padding(r.cells(p, "padding", 0)))
		if jr.Str(p, "flexDirection") == "row" {
			st = s.Of(st, s.Direction(s.Horizontal))
		}
		if bs := jr.Str(p, "borderStyle"); bs != "" && bs != "none" {
			st = s.Of(st, theme.Border(t.Border), s.Radius(k.Px(8)))
		}
		ui.Column().Style(st).Children(func() { r.children(id, below) })
	case "Text":
		st := s.Of(s.TextColor(r.toneText(jr.ToneOf(jr.Str(p, "color")), t.Foreground)), s.MinWidth(0))
		if p["bold"] == true {
			st = s.Of(st, s.FontWeight(s.Semibold))
		}
		text(jr.Str(p, "text"), 13, 20).Style(st)
	case "Heading":
		level, _ := jr.Num(p, "level")
		size := float32(13.5)
		if level == 1 {
			size = 15
		}
		text(jr.Str(p, "text"), size, 20).Role(ui.RoleHeading).Style(s.FontWeight(s.Semibold))
	case "Divider":
		title := jr.Str(p, "title")
		if title == "" {
			ui.Box().Style(theme.Hairline(t.Border))
			return
		}
		ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Height(1), s.Grow(1), s.Background(t.Border))
			text(title, 11, 16.5).Style(s.TextColor(t.MutedForeground))
			ui.Box().Style(s.Height(1), s.Grow(1), s.Background(t.Border))
		})
	case "Newline":
		ui.Box().Style(s.Height(k.Px(8)))
	case "Spacer":
		ui.Spacer()
	case "List":
		ordered := p["ordered"] == true
		ui.Column().Style(s.Gap(k.Px(2)), s.PaddingLeft(k.Px(20))).Children(func() {
			for i, item := range jr.Strings(p, "items") {
				ui.Row().Style(s.Align(s.Start)).Children(func() {
					if ordered {
						text(strconv.Itoa(i+1)+".", 13, 20).Style(
							s.TextColor(t.MutedForeground), s.Position(s.Absolute), s.Left(-k.Px(20)),
						)
					} else {
						kit.Dot(k.Px(5), t.Foreground).Style(
							s.Position(s.Absolute), s.Left(-k.Px(12)), s.Top(k.Px(7.5)),
						)
					}
					text(item, 13, 20)
				})
			}
		})
	case "Card":
		title := jr.Str(p, "title")
		card := ui.Column().Style(
			s.Gap(k.Px(8)), s.Padding(r.cells(p, "padding", 3)),
			theme.Surface(t.Card.Alpha(0.6), t.Border, k.Px(12)),
		)
		if title != "" {
			card.Role(ui.RoleGroup).Label(title)
		}
		card.Children(func() {
			if title != "" {
				text(title, 12, 16).Style(s.FontWeight(s.Semibold), s.TextColor(t.MutedForeground))
			}
			r.children(id, below)
		})
	case "StatusLine":
		tone := jr.ToneOf(jr.Str(p, "status"))
		ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
			label := jr.Str(p, "status")
			if label == "" {
				label = l10n.L("Status")
			}
			k.Icon(toneIcon(tone), 14, r.toneText(tone, t.Foreground)).Label(label)
			text(jr.Str(p, "text"), 13, 20)
		})
	case "KeyValue":
		ui.Row().Style(s.Align(s.Start), s.Gap(k.Px(12))).Children(func() {
			text(jr.Str(p, "label"), 13, 20).Style(s.TextColor(t.MutedForeground), s.Width(k.Px(128)), s.NoShrink(true))
			text(jr.Str(p, "value"), 12.5, 20).Style(s.Font(k.Mono), s.MinWidth(0))
		})
	case "Badge":
		tone := jr.ToneOf(jr.Str(p, "variant"))
		ui.Row().Style(
			s.AlignSelf(s.Start), s.Align(s.Center), s.Height(k.Px(20)), s.PaddingX(k.Px(6)),
			theme.Border(t.Border), s.Radius(k.Px(6)),
		).Children(func() {
			text(jr.Str(p, "label"), 11, 16.5).Style(s.FontWeight(s.Medium), s.TextColor(r.toneText(tone, t.Foreground)))
		})
	case "ProgressBar":
		prog, _ := jr.Num(p, "progress")
		value := jr.Fraction(prog, 1)
		label := jr.Str(p, "label")
		ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Center)).Children(func() {
			if label != "" {
				text(label, 13, 20).Style(s.TextColor(t.MutedForeground), s.NoShrink(true))
			}
			name := label
			if name == "" {
				name = l10n.L("Progress")
			}
			ui.Box().Role(ui.RoleProgress).Label(name).Style(
				s.Height(k.Px(6)), s.MinWidth(k.Px(64)), s.Grow(1),
				s.Radius(k.Px(3)), s.Background(t.Muted), s.Overflow(s.Clip),
			).Children(func() {
				ui.Box().Style(
					s.Height(s.Fill), s.Width(s.Percent(float32(value*100))),
					s.Radius(k.Px(3)), s.Background(t.Primary),
				)
			})
			text(strconv.Itoa(int(math.Round(value*100)))+"%", 11.5, 17.25).Style(
				s.TextColor(t.MutedForeground), s.TextAlign(s.End), s.Width(k.Px(36)), s.FontFeatures("tnum"),
			)
		})
	case "Metric":
		trend := jr.Str(p, "trend")
		ui.Column().Children(func() {
			text(jr.Str(p, "label"), 11.5, 17.25).Style(s.TextColor(t.MutedForeground))
			ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
				text(jr.Str(p, "value"), 18, 28).Style(s.FontWeight(s.Semibold), s.FontFeatures("tnum"))
				if trend == "up" || trend == "down" {
					k.Icon("trending-"+trend, 16, t.MutedForeground).Label(l10n.L("Trend %s", trend))
				}
			})
		})
	case "Callout":
		kind := jr.Str(p, "type")
		tone := jr.ToneOf(kind)
		icon := toneIcon(tone)
		switch {
		case kind == "tip":
			icon = "lightbulb"
		case tone == jr.ToneDefault:
			icon = "circle-alert"
		}
		title := jr.Str(p, "title")
		name := title
		if name == "" {
			name = kind
		}
		if name == "" {
			name = l10n.L("Note")
		}
		ui.Row().Role(ui.RoleGroup).Label(name).Style(
			s.Align(s.Start), s.Gap(k.Px(8)), s.Padding(k.Px(8), k.Px(12)),
			theme.Surface(t.Card.Alpha(0.6), t.Border, k.Px(8)),
		).Children(func() {
			k.Icon(icon, 14, r.toneText(tone, t.Foreground)).Style(s.MarginTop(k.Px(2)))
			ui.Column().Style(s.MinWidth(0)).Children(func() {
				if title != "" {
					text(title, 13, 20).Style(s.FontWeight(s.Semibold))
				}
				text(jr.Str(p, "content"), 13, 20).Style(s.TextColor(t.MutedForeground))
			})
		})
	case "Table":
		r.table(p)
	case "BarChart":
		r.barChart(p)
	case "Sparkline":
		r.sparkline(p)
	case "Timeline":
		r.timeline(p)
	default:
		children := func() { r.children(id, below) }
		if draw := componentOf(el.Type); draw != nil {
			draw(k, p, children)
			return
		}
		ui.Column().Style(s.Gap(k.Px(8))).Children(children)
	}
}

func (r treeRenderer) table(p map[string]any) {
	k, t := r.k, r.k.T
	rows := jr.Records(p, "rows")
	type col struct{ key, header string }
	var cols []col
	for _, d := range jr.Records(p, "columns") {
		h := jr.Str(d, "header")
		if h == "" {
			h = jr.Str(d, "key")
		}
		cols = append(cols, col{jr.Str(d, "key"), h})
	}
	if len(cols) == 0 && len(rows) > 0 {
		// Go maps keep no order: the columns go alphabetically.
		keys := make([]string, 0, len(rows[0]))
		for key := range rows[0] {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			cols = append(cols, col{key, key})
		}
	}
	if len(cols) == 0 {
		return
	}
	// As the web Client's w-full table with auto layout: columns as wide as
	// their content within the reading column, long cells wrapping.
	tracks := make([]s.Track, len(cols))
	for i := range tracks {
		tracks[i] = s.FitContent()
	}
	ui.Column().Style(s.Width(s.Fill), theme.Border(t.Border), s.Radius(k.Px(8)), s.Overflow(s.Clip)).Children(func() {
		ui.Box().Style(s.Width(s.Fill), s.Columns(s.Tracks(tracks...))).Children(func() {
			for _, col := range cols {
				ui.Box().Style(
					s.Padding(k.Px(6), k.Px(10)), s.Background(t.Muted.Alpha(0.4)),
					s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border),
				).Children(func() {
					k.Text(col.header, 12.5, 18.75).Style(s.FontWeight(s.Medium), s.NoWrap(true))
				})
			}
			for i, row := range rows {
				for _, col := range cols {
					cellStyle := s.Padding(k.Px(6), k.Px(10))
					if i < len(rows)-1 {
						cellStyle = s.Of(cellStyle, s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border))
					}
					ui.Box().Style(cellStyle).Children(func() { k.Text(jr.Cell(row[col.key]), 12.5, 18.75) })
				}
			}
		})
	})
}

func (r treeRenderer) barChart(p map[string]any) {
	k, t := r.k, r.k.T
	type bar struct {
		label string
		value float64
		tone  jr.Tone
	}
	var data []bar
	maxV, total := 0.0, 0.0
	for _, d := range jr.Records(p, "data") {
		v, _ := jr.Num(d, "value")
		data = append(data, bar{jr.Str(d, "label"), v, jr.ToneOf(jr.Str(d, "color"))})
		maxV = math.Max(maxV, v)
		total += math.Max(0, v)
	}
	percent := p["showPercentage"] == true
	ui.Box().Role(ui.RoleList).Label(l10n.L("Bar chart")).Style(
		s.Columns(s.Tracks(s.FitContent(), s.Fr(1), s.FitContent())), s.GapX(k.Px(10)), s.GapY(k.Px(4)),
	).Children(func() {
		for _, d := range data {
			shown := jsNum(d.value)
			if percent {
				shown = strconv.Itoa(int(math.Round(jr.Fraction(d.value, total)*100))) + "%"
			}
			k.Text(d.label, 13, 20).Label(d.label+": "+shown).Style(s.TextColor(t.MutedForeground), s.SingleLine(true))
			ui.Box().Style(
				s.Height(k.Px(8)), s.AlignSelf(s.Center), s.Radius(k.Px(4)), s.Background(t.Muted), s.Overflow(s.Clip),
			).Children(func() {
				ui.Box().Style(
					s.Height(s.Fill), s.Width(s.Percent(float32(jr.Fraction(d.value, maxV)*100))),
					s.Radius(k.Px(4)), s.Background(r.toneFill(d.tone)),
				)
			})
			k.Text(shown, 11.5, 17.25).Style(s.TextAlign(s.End), s.FontFeatures("tnum"))
		}
	})
}

func jsNum(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func (r treeRenderer) sparkline(p map[string]any) {
	k, t := r.k, r.k.T
	data := jr.Numbers(p, "data")
	if len(data) < 2 {
		return
	}
	lo, hi := data[0], data[0]
	for _, v := range data {
		lo, hi = math.Min(lo, v), math.Max(hi, v)
	}
	color := r.toneText(jr.ToneOf(jr.Str(p, "color")), t.Foreground.Alpha(0.7))
	label := l10n.L("Sparkline from %s to %s, range %s to %s", jsNum(data[0]), jsNum(data[len(data)-1]), jsNum(lo), jsNum(hi))
	ui.Box().Role(ui.RoleImage).Label(label).Style(s.Width(k.Px(120)), s.Height(k.Px(24))).Draw(func(pt *ui.Painter, b ui.Rect) {
		path := new(ui.Path)
		for i, v := range data {
			x := b.X + float32(i)/float32(len(data)-1)*b.W
			y := b.Y + b.H - k.Px(2) - float32(jr.Fraction(v-lo, hi-lo))*(b.H-k.Px(4))
			if i == 0 {
				path.MoveTo(x, y)
			} else {
				path.LineTo(x, y)
			}
		}
		pt.StrokePath(path, k.Px(1.5), color)
	})
}

func (r treeRenderer) timeline(p map[string]any) {
	k, t := r.k, r.k.T
	items := jr.Records(p, "items")
	ui.Column().Role(ui.RoleList).Children(func() {
		for i, item := range items {
			tone := jr.ToneOf(jr.Str(item, "status"))
			dot := tone
			if dot == jr.ToneDefault {
				dot = jr.ToneMuted
			}
			last := i == len(items)-1
			pad := k.Px(8)
			if last {
				pad = 0
			}
			ui.Row().Style(s.Align(s.Start), s.Gap(k.Px(10)), s.PaddingBottom(pad)).Children(func() {
				ui.Column().Style(
					s.Width(k.Px(8)), s.AlignSelf(s.Stretch), s.Align(s.Center), s.NoShrink(true),
				).Children(func() {
					kit.Dot(k.Px(8), r.toneFill(dot)).Style(s.MarginTop(k.Px(6)))
					if !last {
						ui.Box().Style(s.Width(1), s.Grow(1), s.Margin(k.Px(2), 0, -pad-k.Px(4), 0), s.Background(t.Border))
					}
				})
				ui.Column().Style(s.MinWidth(0)).Children(func() {
					spans := []ui.Span{{Text: jr.Str(item, "title"), Style: s.FontWeight(s.Medium)}}
					if st := jr.Str(item, "status"); st != "" {
						spans = append(spans, ui.Span{
							Text:  "  " + st,
							Style: s.Of(s.FontSize(k.Px(11)), s.TextColor(r.toneText(tone, t.MutedForeground))),
						})
					}
					ui.Spans(spans).Style(s.FontSize(k.Px(13)), s.FixedLineHeight(k.Px(20)))
					if d := jr.Str(item, "description"); d != "" {
						k.Text(d, 13, 20).Style(s.TextColor(t.MutedForeground))
					}
				})
			})
		}
	})
}

package dashkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

var (
	btnRowCenter = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer))
	btnRowStart  = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start), s.NoShrink(true), s.Cursor(s.CursorPointer))
	btnRowSpace  = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween), s.NoShrink(true), s.Cursor(s.CursorPointer))
)

// Look draws droid-proxy's controls and surfaces in P, at K's text size.
type Look struct {
	K *kit.Kit
	P *Palette
}

// New returns a Look at k's text size backed by the Adaptive LightDark palette,
// so elements follow light/dark theme changes automatically without bindings.
func New(k *kit.Kit) Look { return Look{K: k, P: &Adaptive} }

// NewPalette returns a Look pinned to a concrete Palette (e.g. &Light or &Dark).
func NewPalette(k *kit.Kit, p *Palette) Look {
	if p == nil {
		p = &Adaptive
	}
	return Look{K: k, P: p}
}

// Px is v pixels at the kit's size.
func (u Look) Px(v float32) float32 { return u.K.Px(v) }

func (u Look) concretePalette(dark bool) *Palette {
	if u.P == nil || u.P == &Adaptive {
		return PaletteFor(dark)
	}
	return u.P
}

// Themed returns MyGo's theme set to the palette, for built-in widgets.
func (u Look) Themed(base *ui.Theme) *ui.Theme {
	var t ui.Theme
	if base != nil {
		t = *base
	} else {
		t = *ui.LightTheme()
	}
	p := u.concretePalette(t.Dark)
	t.Background, t.Surface = p.Card, p.Card
	t.SurfaceHover, t.SurfacePressed = p.Hover, p.Selected
	t.Border = p.Line
	t.Text, t.TextMuted = p.Text, p.Secondary
	t.Accent, t.Danger, t.Warning, t.Success = p.Accent, p.Danger, p.Warning, p.Green
	t.Radius = u.Px(7)
	t.FontSize = u.Px(13)
	return &t
}

// TableTheme derives a ui.Theme whose selected-row accent keeps cell colors readable.
func (u Look) TableTheme(base *ui.Theme) *ui.Theme {
	t := u.Themed(base)
	p := u.concretePalette(t.Dark)
	t.Accent = p.Accent.Alpha(0.12).Over(p.Card)
	t.AccentText = p.Text
	return t
}

// Tables wraps fn in a transparent ui.Themed scope using TableTheme.
func (u Look) Tables(fn func()) ui.Element {
	c := ui.Current()
	return ui.Themed(func() *ui.Theme { return u.TableTheme(c.Theme()) }).
		BaseStyle(s.Background(s.Transparent)).Children(fn)
}

// Tone is t's color in the palette.
func (u Look) Tone(t Tone) s.Color {
	p := u.P
	switch t {
	case TonePrimary:
		return p.Text
	case ToneTertiary:
		return p.Tertiary
	case ToneAccent:
		return p.Accent
	case ToneGreen:
		return p.Green
	case ToneWarning:
		return p.Warning
	case ToneDanger:
		return p.Danger
	case ToneTrack:
		return p.Track
	}
	return p.Secondary
}

// TextStyle returns a FontSize attribute at size pixels of the kit's size.
func (u Look) TextStyle(size float32) s.Attr { return s.FontSize(u.Px(size)) }

// Text is text at size pixels of the kit's size.
func (u Look) Text(text string, size float32) ui.Element {
	return ui.Text(text).BaseStyle(s.FontSize(u.Px(size)))
}

// Icon is svg, size pixels square, in color (zero color inherits TextColor).
func (u Look) Icon(svg *ui.SVG, size float32, color s.Color) ui.Element {
	if color.IsSet() {
		return ui.Icon(svg).BaseStyle(s.Width(u.Px(size)), s.Height(u.Px(size)), s.NoShrink(true), s.TextColor(color))
	}
	return ui.Icon(svg).BaseStyle(s.Width(u.Px(size)), s.Height(u.Px(size)), s.NoShrink(true))
}

// Card is a white/dark surface a hairline from the page.
func (u Look) Card() ui.Element {
	return ui.Column().BaseStyle(theme.Surface(u.P.Card, u.P.Line, u.Px(12)), s.Overflow(s.Clip))
}

// Hairline separates the rows of a card.
func (u Look) Hairline() ui.Element { return ui.Box().BaseStyle(theme.Hairline(u.P.Line)) }

// VHairline separates the cells of a card's row.
func (u Look) VHairline() ui.Element { return ui.Box().BaseStyle(theme.VHairline(u.P.Line)) }

// Caps is a small section label above a group.
func (u Look) Caps(text string) ui.Element {
	return ui.Text(text).BaseStyle(s.FontSize(u.Px(11)), s.FontWeight(s.Semibold), s.LetterSpacing(0.4), s.TextColor(u.P.Tertiary), s.NoWrap(true))
}

// SectionHead is a group's label, a note after it, and what goes on the right.
func (u Look) SectionHead(title, note string, right func()) ui.Element {
	return ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(u.Px(8)), s.Padding(u.Px(2), u.Px(4), 0)).Children(func() {
		u.Caps(title).Role(ui.RoleHeading)
		if note != "" {
			u.Text(note, 11).Style(s.TextColor(u.P.Tertiary), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1))
		}
		ui.Spacer()
		if right != nil {
			right()
		}
	})
}

// Info is the info icon whose tooltip explains a section.
func (u Look) Info(label, tip string, size float32) ui.Element {
	return ui.Box().Tooltip(tip).Label(label).Children(func() { u.Icon(IconInfo, size, u.P.Tertiary) })
}

func drawMeter(p *ui.Painter, r ui.Rect, value, mark float64, h float32, fill, track, tick s.Color) {
	v := float32(min(max(value, 0), 100)) / 100
	bar := ui.Rect{X: r.X, Y: r.Y + 2, W: r.W, H: h}
	p.Fill(bar, track, h/2)
	if v > 0 {
		p.Fill(ui.Rect{X: bar.X, Y: bar.Y, W: max(bar.W*v, h), H: h}, fill, h/2)
	}
	if mark >= 0 && mark <= 100 {
		x := bar.X + bar.W*float32(mark)/100
		p.Line(x, r.Y, x, r.Y+r.H, 1.5, tick)
	}
}

// Meter is a capsule filled to value (0…100); mark (0…100) draws a pace tick.
func (u Look) Meter(value float64, tone Tone, height float32, mark float64) ui.Element {
	h := u.Px(height)
	fill, track, tick := u.Tone(tone), u.P.Track, u.P.Text.Alpha(0.55)
	return ui.Box().Role(ui.RoleMeter).BaseStyle(s.Grow(1), s.Basis(0), s.MinWidth(u.Px(24)), s.Height(h+4)).
		Draw(func(p *ui.Painter, r ui.Rect) { drawMeter(p, r, value, mark, h, fill, track, tick) })
}

// MeterWith is a retained Meter whose value, tone, and pace mark update via Draw + Repaint.
func (u Look) MeterWith(value func() float64, tone func() Tone, height float32, mark func() float64) ui.Element {
	h := u.Px(height)
	track, tick := u.P.Track, u.P.Text.Alpha(0.55)
	el := ui.Box().Role(ui.RoleMeter).BaseStyle(s.Grow(1), s.Basis(0), s.MinWidth(u.Px(24)), s.Height(h+4))
	var curVal, curMark float64
	var curTone Tone
	ui.Effect(func() {
		curVal, curTone, curMark = value(), tone(), -1
		if mark != nil {
			curMark = mark()
		}
		el.Repaint()
	})
	return el.Draw(func(p *ui.Painter, r ui.Rect) { drawMeter(p, r, curVal, curMark, h, u.Tone(curTone), track, tick) })
}

// MetricStrip is numbers side by side in one card, a hairline apart.
func (u Look) MetricStrip(metrics []MetricView) ui.Element {
	p := u.P
	return u.Card().Style(s.NoShrink(true)).Children(func() {
		ui.Row().Style(s.Align(s.Stretch)).Children(func() {
			for i, m := range metrics {
				if i > 0 {
					u.VHairline()
				}
				ui.Column().Key(i).Role(ui.RoleGroup).Label(m.Title).Style(
					s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(u.Px(3)), s.Padding(u.Px(14), u.Px(16)),
				).Children(func() {
					ui.Row().Style(s.Gap(u.Px(6)), s.Align(s.End)).Children(func() {
						u.Text(m.Value, 22).Style(
							s.FontWeight(s.Semibold), s.LetterSpacing(-0.3),
							s.TextColor(u.Tone(PrimaryTone(m.Tone))), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1),
						)
						if m.Sub != "" {
							u.Text(m.Sub, 13).Style(s.FontWeight(s.Medium), s.TextColor(p.Secondary), s.FontFeatures("tnum"), s.NoWrap(true), s.PaddingBottom(u.Px(3)))
						}
					})
					u.Text(m.Title, 11).Style(s.FontWeight(s.Semibold), s.TextColor(p.Secondary), s.SingleLine(true))
					note := m.Note
					if note == "" {
						note = "\u00a0"
					}
					u.Text(note, 11).Style(s.TextColor(p.Tertiary), s.FontFeatures("tnum"), s.SingleLine(true))
				})
			}
		})
	})
}

// Badge is b's label on a tint of its tone; compact makes it smaller.
func (u Look) Badge(b Badge, compact bool) ui.Element {
	size, padX := float32(11), float32(7)
	if compact {
		size, padX = 10, 6
	}
	c := u.Tone(b.Tone)
	return ui.Text(b.Label).BaseStyle(
		s.FontSize(u.Px(size)), s.FontWeight(s.Medium), s.TextColor(c),
		s.Padding(1, u.Px(padX)), s.Radius(u.Px(6)), s.Background(c.Alpha(0.12)), s.NoWrap(true),
	)
}

// Unavailable is a page's empty state: an icon, a title, a description and optional action.
func (u Look) Unavailable(svg *ui.SVG, title, description string, action func()) ui.Element {
	return ui.Column().Role(ui.RoleStatus).BaseStyle(
		s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(u.Px(8)), s.Padding(u.Px(24)),
	).Children(func() {
		u.Icon(svg, 28, u.P.Faint)
		u.Text(title, 15).Style(s.FontWeight(s.Semibold))
		u.Text(description, 12).Style(s.TextColor(u.P.Secondary), s.TextAlign(s.Center), s.MaxWidth(u.Px(420)))
		if action != nil {
			action()
		}
	})
}

func (u Look) pressableAttr() s.Attr {
	return s.Of(s.Cursor(s.CursorPointer), s.Hover(s.Background(u.P.Hover)), s.Pressed(s.Background(u.P.Selected)), s.Disabled(s.Opacity(0.4)))
}

// Pressable gives a control declarative hover, pressed, and disabled styles.
func (u Look) Pressable(e ui.Element) ui.Element { return e.Style(u.pressableAttr()) }

// ToolButton is a borderless icon button of the toolbar.
func (u Look) ToolButton(svg *ui.SVG, label, tip string, onClick func()) ui.Element {
	b := ui.ButtonBase().Label(label).Tooltip(tip).BaseStyle(
		btnRowCenter, s.Width(u.Px(30)), s.Height(u.Px(28)), s.Radius(u.Px(8)), u.pressableAttr(),
	)
	if onClick != nil {
		b.OnClick(onClick)
	}
	return b.Children(func() { u.Icon(svg, 15, u.P.Secondary) })
}

// TextButton is a borderless text button.
func (u Look) TextButton(label string, onClick func()) ui.Element {
	b := ui.ButtonBase().Label(label).BaseStyle(
		btnRowCenter, s.Padding(u.Px(3), u.Px(6)), s.Radius(u.Px(6)), u.pressableAttr(),
	)
	if onClick != nil {
		b.OnClick(onClick)
	}
	return b.Children(func() { u.Text(label, 12).Style(s.TextColor(u.P.Secondary)) })
}

// PushButton is a bordered button; primary fills it with the accent.
func (u Look) PushButton(label, name string, primary bool, onClick func()) ui.Element {
	p := u.P
	if name == "" {
		name = label
	}
	var look s.Attr
	color := p.Text
	if primary {
		color = p.OnAccent
		pressedBg := adaptivePushPrimaryPressed
		if p != &Adaptive {
			pressedBg = p.Accent.Mix(p.Text, 0.15)
		}
		look = s.Of(s.Background(p.Accent), s.Pressed(s.Background(pressedBg)))
	} else {
		hoverBg := adaptivePushHover
		if p != &Adaptive {
			hoverBg = p.Hover.Over(p.Card)
		}
		look = s.Of(s.Background(p.Card), theme.Border(p.Line), s.Hover(s.Background(hoverBg)), s.Pressed(s.Background(p.Selected)))
	}
	b := ui.ButtonBase().Label(name).BaseStyle(
		btnRowCenter, s.Height(u.Px(26)), s.PaddingX(u.Px(12)), s.Radius(u.Px(8)), look, s.Disabled(s.Opacity(0.45)),
	)
	if onClick != nil {
		b.OnClick(onClick)
	}
	return b.Children(func() { u.Text(label, 12).Style(s.FontWeight(s.Medium), s.TextColor(color), s.NoWrap(true)) })
}

// Segmented chooses one of labels using MyGo's retained SegmentedBase.
func (u Look) Segmented(selected *ui.Signal[int], labels []string, label, tip string, fill bool, onChange ...func(int)) ui.Element {
	p := u.P
	parts := ui.SegmentedBase(selected)
	parts.Group.Label(label).BaseStyle(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Padding(2), s.Gap(2), s.Radius(u.Px(8)), s.Background(p.SegTrack),
	)
	if tip != "" {
		parts.Group.Tooltip(tip)
	}
	segDim := s.PaddingX(u.Px(12))
	if fill {
		segDim = s.Of(s.Grow(1), s.Basis(0), s.PaddingX(u.Px(6)))
	}
	segStyle := s.Of(
		btnRowCenter, s.Height(u.Px(24)), segDim, s.Radius(u.Px(6)),
		s.TextColor(p.SegText), s.FontWeight(s.Regular),
		s.Hover(s.TextColor(p.Text)), s.Disabled(s.Opacity(0.5)),
		s.Checked(
			s.Background(p.SegThumb),
			s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: p.SegShadow}, s.BoxShadow{Spread: 0.5, Color: p.Line}),
			s.TextColor(p.Text), s.FontWeight(s.Medium),
		),
	)
	parts.Group.Children(func() {
		for _, l := range labels {
			parts.Segment().Label(l).BaseStyle(segStyle).Children(func() { u.Text(l, 12).Style(s.NoWrap(true)) })
		}
	})
	if len(onChange) > 0 {
		mounted := false
		ui.Watch(selected.Get, func(v, _ int) {
			if !mounted {
				mounted = true
				return
			}
			for _, fn := range onChange {
				if fn != nil {
					fn(v)
				}
			}
		})
	}
	return parts.Group
}

// Dropdown is a select in the segmented controls' groove backed by signals.
func (u Look) Dropdown(open *ui.Signal[bool], label string, value *ui.Signal[string], options []Option, onSelect ...func(string)) ui.Element {
	return u.DropdownWith(open, label, value.Get, func() []Option { return options }, func(v string) {
		value.Set(v)
		for _, fn := range onSelect {
			if fn != nil {
				fn(v)
			}
		}
	})
}

// DropdownWith is Dropdown backed by reactive value and options getters.
func (u Look) DropdownWith(open *ui.Signal[bool], label string, value func() string, options func() []Option, onSelect func(string)) ui.Element {
	p := u.P
	current := func() string {
		val := value()
		for _, o := range options() {
			if o.Value == val {
				return o.Label
			}
		}
		return val
	}
	hoverBg := adaptiveDropdownHover
	if p != &Adaptive {
		hoverBg = p.SegTrack.Mix(p.Text, 0.06)
	}
	tr := ui.ButtonBase().Role(ui.RoleComboBox).Label(label).Expanded(open.Get).BaseStyle(
		btnRowSpace, s.Height(u.Px(28)), s.MinWidth(u.Px(128)), s.MaxWidth(u.Px(240)),
		s.Gap(u.Px(8)), s.PaddingX(u.Px(10)), s.Radius(u.Px(8)),
		s.Background(p.SegTrack), s.TextColor(p.SegText),
		s.Hover(s.Background(hoverBg), s.TextColor(p.Text)),
	).Style(s.When(open.Get, s.Background(hoverBg), s.TextColor(p.Text))).
		OnClick(func() { open.Set(!open.Peek()) })
	tr.Children(func() {
		ui.Text(current).BaseStyle(s.FontSize(u.Px(12)), s.SingleLine(true), s.Shrink(1))
		u.Icon(IconChevronDown, 12, p.Secondary)
	})
	rowStyle := s.Of(
		btnRowStart, s.Height(u.Px(28)), s.Gap(u.Px(6)), s.PaddingX(u.Px(8)), s.Radius(u.Px(6)),
		s.Hover(s.Background(p.Hover)), s.Focused(s.Background(p.Hover)),
	)
	ui.PopoverBase(tr, open, func(panel ui.Element) {
		panel.Role(ui.RoleList).Label(label).BaseStyle(
			s.Padding(u.Px(4)), theme.Surface(p.Card, p.Line, u.Px(10)),
			s.Shadow(s.BoxShadow{Y: u.Px(8), Blur: u.Px(20), Spread: -u.Px(4), Color: p.Shadow}),
		)
		ui.ScrollView().Style(s.MaxHeight(u.Px(312)), s.Shrink(1)).Children(func() {
			ui.Column().Style(s.Gap(1)).Children(func() {
				ui.For(options, func(o Option) string { return o.Value }, func(o Option) {
					opt := o
					isOn := func() bool { return value() == opt.Value }
					ui.ButtonBase().Key(opt.Value).Role(ui.RoleListItem).Label(opt.Label).
						Checked(isOn).BaseStyle(rowStyle).
						OnClick(func() {
							open.Set(false)
							if ui.Untrack(value) != opt.Value && onSelect != nil {
								onSelect(opt.Value)
							}
						}).
						Children(func() {
							ui.Box().Style(s.Width(u.Px(14)), s.Height(u.Px(14)), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
								Children(func() { ui.Show(isOn, func() { u.Icon(IconTick, 12, p.Accent) }) })
							u.Text(opt.Label, 12).Style(s.TextColor(p.Text), s.SingleLine(true))
						})
				})
			})
		})
	}, ui.Placement{Side: ui.SideBottom, Offset: u.Px(4), MatchWidth: true})
	return tr
}

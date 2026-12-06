package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Option is a choice of a select or segmented control.
type Option struct {
	Value, Label string
	Disabled     bool
}

// QuietTrigger is the composer's text-button trigger: h-7, rounded-md,
// px-2, 13px in the foreground at 75%, muted background while hovered or open.
func (k *Kit) QuietTrigger(label string, open ui.Reader[bool]) ui.Element {
	t := k.T
	b := ui.ButtonBase().Label(label).BaseStyle(
		btnRowCenter, s.Height(k.Px(28)), s.Gap(k.Px(6)), s.PaddingX(k.Px(8)),
		s.Radius(k.Px(8)), s.FontSize(k.Px(13)), s.Background(s.Transparent),
		s.Hover(s.Background(t.Muted)),
	)
	if open != nil {
		b.Expanded(open.Get).Style(s.When(open.Get, s.Background(t.Muted)))
	}
	return b
}

// QuietSelect is the web Client's Select with quiet: an icon, the chosen
// label and a chevron, opening a menu of options with the chosen one marked.
func (k *Kit) QuietSelect(label, icon string, value *ui.Signal[string], options []Option, onSelect ...func(string)) ui.Element {
	return k.QuietSelectWith(label, icon, value.Get, func() []Option { return options }, bindSignal(value, onSelect))
}

// QuietSelectWith is QuietSelect backed by reactive value and options getters.
func (k *Kit) QuietSelectWith(label, icon string, value func() string, options func() []Option, onSelect func(string)) ui.Element {
	return k.quietSelect(label, icon, value, options, onSelect, false)
}

// QuietIconSelect is a QuietSelect showing only its icon with the label as tooltip.
func (k *Kit) QuietIconSelect(label, icon string, value *ui.Signal[string], options []Option, onSelect ...func(string)) ui.Element {
	return k.QuietIconSelectWith(label, icon, value.Get, func() []Option { return options }, bindSignal(value, onSelect))
}

// QuietIconSelectWith is QuietIconSelect backed by reactive getters.
func (k *Kit) QuietIconSelectWith(label, icon string, value func() string, options func() []Option, onSelect func(string)) ui.Element {
	return k.quietSelect(label, icon, value, options, onSelect, true)
}

func (k *Kit) quietSelect(label, icon string, value func() string, options func() []Option, onSelect func(string), iconOnly bool) ui.Element {
	t := k.T
	items := func() []Option {
		opts, val := options(), value()
		if val == "" {
			return opts
		}
		for _, o := range opts {
			if o.Value == val {
				return opts
			}
		}
		return append([]Option{{Value: val, Label: val}}, opts...)
	}
	current := func() string {
		val := value()
		for _, o := range items() {
			if o.Value == val {
				return o.Label
			}
		}
		return label
	}
	return k.menuThemed(func() {
		tr := k.QuietTrigger(label, nil).
			Disabled(func() bool { return len(items()) == 0 }).
			Style(
				s.Gap(k.Px(4)), s.MaxWidth(k.Px(208)),
				s.TextColor(t.Foreground.Alpha(0.75)),
				s.Hover(s.Background(t.Muted), s.TextColor(t.Foreground)),
			)
		if iconOnly {
			tr.Label(func() string { return label + ": " + current() }).Tooltip(current)
		}
		tr.Children(func() {
			if icon != "" {
				k.Icon(icon, 14, s.Color{})
			}
			if iconOnly {
				return
			}
			TextOf(k, current, 13, 19.5).Style(s.SingleLine(true), s.Shrink(1))
			k.Icon("chevron-down", 12, s.Color{}).Style(s.Opacity(0.6))
		})
		tr.PopoverMenuButton(optionMenu(items, value, func(str string) string { return str }, onSelect))
	})
}

// RaisedStyle returns the style of the choice in force among its neighbours.
func (k *Kit) RaisedStyle() s.Attr {
	t := k.T
	return s.Of(
		s.Background(t.SegmentThumb),
		s.Shadow(
			s.BoxShadow{Y: 1, Blur: 2, Color: t.SegmentShadow},
			s.BoxShadow{Spread: 0.5, Color: t.Border.Alpha(0.7)},
		),
	)
}

// Raised gives e the face of the choice in force among its neighbours.
func (k *Kit) Raised(e ui.Element) ui.Element { return e.Style(k.RaisedStyle()) }

// Segmented is every choice named at once, one click each, in a groove with
// the chosen one raised.
func (k *Kit) Segmented(label string, value *ui.Signal[string], options []Option, onSelect ...func(string)) ui.Element {
	return k.SegmentedWith(label, value.Get, func() []Option { return options }, bindSignal(value, onSelect))
}

// SegmentedWith is Segmented backed by reactive value and options getters.
func (k *Kit) SegmentedWith(label string, value func() string, options func() []Option, onSelect func(string)) ui.Element {
	t := k.T
	segBase := s.Of(
		btnRowCenter, s.Height(k.Px(24)), s.Grow(1), s.Basis(0), s.MinWidth(0),
		s.PaddingX(k.Px(6)), s.Radius(k.Px(6)), s.Background(s.Transparent),
		s.TextColor(t.MutedForeground), s.FontWeight(s.Regular),
		s.Hover(s.TextColor(t.Foreground)),
		s.Checked(k.RaisedStyle(), s.TextColor(t.Foreground), s.FontWeight(s.Medium)),
	)
	return ui.Row().Role(ui.RoleRadioGroup).Label(label).BaseStyle(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Grow(1), s.MinWidth(0),
		s.Gap(k.Px(2)), s.Padding(k.Px(2)), s.Radius(k.Px(8)), s.Background(t.SegmentTrack),
	).Children(func() {
		ui.For(options, func(o Option) string { return o.Value }, func(o Option) {
			opt := o
			ui.ButtonBase().Key(opt.Value).Role(ui.RoleRadio).Label(opt.Label).
				Disabled(opt.Disabled).
				Checked(func() bool { return value() == opt.Value }).
				BaseStyle(segBase).
				OnClick(func() {
					if ui.Untrack(value) != opt.Value && onSelect != nil {
						onSelect(opt.Value)
					}
				}).
				Children(func() { k.Text(opt.Label, 12, 16).Style(s.SingleLine(true)) })
		})
	})
}

package kit

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// SettingGroup keeps related settings together with subtle row separators.
func (k *Kit) SettingGroup(title, footer string, rows ...func()) ui.Element {
	t, line := k.T, k.T.Border.Alpha(0.7)
	return ui.Column().Role(ui.RoleGroup).Label(title).BaseStyle(s.Gap(k.Px(8))).Children(func() {
		if title != "" {
			k.Text(title, 13, 18).Style(s.FontWeight(s.Semibold), s.TextColor(t.Foreground))
		}
		ui.Column().Style(s.BorderWidth(1, 0, 1, 0), s.BorderColor(line)).Children(func() {
			for i, row := range rows {
				if i > 0 {
					ui.Box().Style(theme.Hairline(line))
				}
				row()
			}
		})
		if footer != "" {
			k.Text(footer, 12, 18).Style(s.TextColor(t.MutedForeground))
		}
	})
}

// SettingRow is a setting: title and explanation on the left, its control on
// the right, and what goes under them.
func (k *Kit) SettingRow(title, description string, control, below func()) ui.Element {
	return k.SettingRowWith(func() {
		k.Text(title, k.Dense(13, 14), k.Dense(18, 20)).Role(ui.RoleHeading).Style(s.FontWeight(s.Medium))
	}, description, control, below)
}

// SettingRowWith is a SettingRow whose title is drawn by title.
func (k *Kit) SettingRowWith(title func(), description string, control, below func()) ui.Element {
	t := k.T
	return ui.Column().BaseStyle(s.Padding(k.Px(12), 0)).Children(func() {
		ui.Row().Style(s.Wrap(true), s.GapX(k.Px(16)), s.GapY(k.Px(8))).Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(k.Px(192))).Children(func() {
				title()
				if description != "" {
					k.Text(description, k.Dense(12, 13), k.Dense(18, 20)).Style(s.TextColor(t.MutedForeground), s.MarginTop(k.Px(3)))
				}
			})
			if control != nil {
				ui.Row().Style(s.MinWidth(0), s.Gap(k.Px(8)), s.NoShrink(true)).Children(control)
			}
		})
		if below != nil {
			ui.Column().Style(s.MarginTop(k.Px(10))).Children(below)
		}
	})
}

// FieldSelect is a compact, framed select for a settings row backed by a signal.
func (k *Kit) FieldSelect(label string, value *ui.Signal[string], options []Option, onSelect ...func(string)) ui.Element {
	return k.FieldSelectWith(label, value.Get, func() []Option { return options }, nil, bindSignal(value, onSelect))
}

// FieldSelectWith is FieldSelect backed by reactive value, options, and disabled getters.
func (k *Kit) FieldSelectWith(label string, value func() string, options func() []Option, disabled func() bool, onSelect func(string)) ui.Element {
	t := k.T
	current := func() string {
		val := value()
		for _, o := range options() {
			if o.Value == val {
				return l10n.T(o.Label)
			}
		}
		return val
	}
	return k.menuThemed(func() {
		tr := ui.ButtonBase().Label(l10n.T(label)).BaseStyle(
			btnRowSpace, s.Height(k.Px(k.Dense(28, 32))), s.MinWidth(k.Px(144)), s.Gap(k.Px(8)),
			s.PaddingX(k.Px(8)), s.Radius(k.Px(5)), theme.Border(t.Border),
			s.Background(s.Transparent), s.Hover(s.Background(t.Muted)),
		)
		if disabled != nil {
			tr.Disabled(disabled)
		}
		tr.Children(func() {
			TextOf(k, current, k.Dense(12, 14), k.Dense(18, 20)).Style(s.TextColor(t.Foreground), s.SingleLine(true))
			k.Icon("chevron-down", 12, t.MutedForeground).Style(s.Opacity(0.9))
		})
		tr.PopoverMenuButton(optionMenu(options, value, l10n.T, onSelect))
	})
}

// Toggle is a compact switch with a white knob in every theme backed by a signal.
func (k *Kit) Toggle(label string, on *ui.Signal[bool], onChange ...func(bool)) ui.Element {
	set := bindSignal(on, onChange)
	return k.ToggleWith(label, on.Get, nil, func() { set(!on.Peek()) })
}

// ToggleWith is Toggle backed by reactive on and disabled getters plus an onToggle callback.
func (k *Kit) ToggleWith(label string, on func() bool, disabled func() bool, onToggle func()) ui.Element {
	t := k.T
	b := ui.ButtonBase().Role(ui.RoleSwitch).Label(label).Checked(on).BaseStyle(
		btnRowStart, s.Width(k.Px(30)), s.Height(k.Px(18)), s.Radius(k.Px(9)),
		theme.Border(t.Border), s.Background(t.Input),
		s.Checked(s.Background(t.Tint), s.BorderColor(t.Tint)),
	)
	if disabled != nil {
		b.Disabled(disabled)
	}
	if onToggle != nil {
		b.OnClick(onToggle)
	}
	knobX := ui.AnimateTo(func() float32 {
		if on() {
			return k.Px(13)
		}
		return 0
	}, ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut})
	b.Children(func() {
		ui.Box().Style(
			s.Width(k.Px(14)), s.Height(k.Px(14)), s.Radius(k.Px(7)), s.Background(t.OnFill),
			s.Position(s.Absolute), s.Top(k.Px(1)), s.Left(k.Px(1)),
			ui.LivePose(ui.AnimatedPose{X: knobX}),
		)
	})
	return b
}

// Field is a compact settings input with a hairline and a tinted focus border.
func (k *Kit) Field(value *ui.Signal[string], label, placeholder string, mono, password bool) *ui.TextInputElement {
	t := k.T
	in := ui.TextInputBase(value).Placeholder(placeholder)
	if password {
		in.Password(true)
	}
	font := k.Sans
	if mono {
		font = k.Mono
	}
	in.Label(label).BaseStyle(
		s.Cursor(s.CursorText), s.Height(k.Px(k.Dense(30, 36))), s.Grow(1), s.MinWidth(0),
		s.PaddingX(k.Px(k.Dense(8, 12))), s.Radius(k.Px(5)), theme.Border(t.Border),
		s.Background(s.Transparent), s.Font(font), s.FontSize(k.Px(k.Dense(13, 14))),
		s.TextColor(t.Foreground), s.Focused(s.BorderColor(t.Tint.Alpha(0.6))),
	)
	return in
}

// SmallButton is a compact settings button with an optional leading icon.
func (k *Kit) SmallButton(v Variant, label, icon string) ui.Element {
	t := k.T
	b := ui.ButtonBase().Label(label).BaseStyle(k.buttonStyle(v, k.Dense(28, 32), false, k.Px(5), k.Px(k.Dense(12, 13))))
	color := t.Foreground
	switch v {
	case Primary:
		color = t.PrimaryForeground
	case Destructive:
		color = t.Destructive
	}
	b.Children(func() {
		if icon != "" {
			k.Icon(icon, 14, color)
		}
		k.Text(label, k.Dense(12, 13), k.Dense(18, 20)).Style(s.FontWeight(s.Medium), s.TextColor(color))
	})
	return b
}

// StatusPill is a dot and a word for a setting's state, green when ok.
func (k *Kit) StatusPill(ok bool, label string) ui.Element {
	t := k.T
	color, bg := t.MutedForeground, t.Muted
	if ok {
		color, bg = t.Success, t.Success.Alpha(0.1)
	}
	return ui.Row().BaseStyle(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Height(k.Px(20)),
		s.Gap(k.Px(6)), s.PaddingX(k.Px(7)), s.Radius(k.Px(10)), s.Background(bg),
	).Children(func() {
		Dot(k.Px(6), color)
		k.Text(label, 12, 16).Style(s.FontWeight(s.Medium), s.TextColor(color))
	})
}

// StatusPillWith is StatusPill backed by reactive ok and label getters.
func (k *Kit) StatusPillWith(ok func() bool, label func() string) ui.Element {
	t := k.T
	fg := func() s.Color {
		if ok() {
			return t.Success
		}
		return t.MutedForeground
	}
	bg := func() s.Color {
		if ok() {
			return t.Success.Alpha(0.1)
		}
		return t.Muted
	}
	return ui.Row().BaseStyle(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Height(k.Px(20)),
		s.Gap(k.Px(6)), s.PaddingX(k.Px(7)), s.Radius(k.Px(10)),
	).Style(s.Background(bg)).Children(func() {
		ui.Box().BaseStyle(s.Width(k.Px(6)), s.Height(k.Px(6)), s.Radius(k.Px(3)), s.NoShrink(true)).Style(s.Background(fg))
		TextOf(k, label, 12, 16).Style(s.FontWeight(s.Medium), s.TextColor(fg))
	})
}

package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// MenuPopup is Base UI's Menu.Popup: a popover panel 6px below anchor,
// aligned to its end when end is set. fn builds the items.
func (k *Kit) MenuPopup(anchor ui.Element, open *ui.Signal[bool], end bool, label string, fn func()) {
	t := k.T
	place := ui.Placement{Side: ui.SideBottom, Offset: k.Px(6)}
	if end {
		place.Align = s.End
	}
	ui.PopoverBase(anchor, open, func(p ui.Element) {
		p.Role(ui.RoleMenu).Label(label).BaseStyle(
			s.MinWidth(k.Px(176)), s.Padding(k.Px(4)), theme.Surface(t.Popover, t.Border, k.Px(8)),
			s.TextColor(t.PopoverForeground), s.FontSize(k.Px(14)),
			s.Shadow(s.BoxShadow{Y: k.Px(10), Blur: k.Px(15), Spread: -k.Px(3), Color: t.Shadow}),
		)
		ui.Column().Children(fn)
	}, place)
}

// MenuItem is an item of a MenuPopup; clicking closes the menu and runs onClick.
func (k *Kit) MenuItem(open *ui.Signal[bool], icon, label string, onClick func()) ui.Element {
	t := k.T
	hi := s.Of(s.Background(t.Accent), s.TextColor(t.AccentForeground))
	b := ui.ButtonBase().Role(ui.RoleMenuItem).Label(label).BaseStyle(
		btnRowStart, s.Gap(k.Px(8)), s.Padding(k.Px(6), k.Px(8), k.Px(6), k.Px(10)),
		s.Radius(k.Px(6)), s.TextColor(t.PopoverForeground), s.Hover(hi), s.Focused(hi),
	).OnClick(func() {
		if open != nil {
			open.Set(false)
		}
		if onClick != nil {
			onClick()
		}
	})
	return b.Children(func() {
		if icon != "" {
			k.Icon(icon, 16, t.MutedForeground)
		}
		k.Text(label, 14, 20).Style(s.SingleLine(true), s.Grow(1))
	})
}

// Dialog shows a Droi-styled modal dialog while open is true.
func (k *Kit) Dialog(open *ui.Signal[bool], label string, fn func(panel ui.Element)) {
	t := k.T
	ui.Dialog(open, func(panel ui.Element) {
		panel.Label(label).BaseStyle(
			s.Padding(k.Px(20)), theme.Surface(t.Popover, t.Border, k.Px(12)),
			s.TextColor(t.PopoverForeground),
			s.Shadow(s.BoxShadow{Y: k.Px(10), Blur: k.Px(25), Spread: -k.Px(5), Color: t.Shadow}),
		)
		fn(panel)
	})
}

// menuThemed wraps a popover menu trigger in a transparent ui.Themed scope so
// drawn menus use Popover surface and subtle Accent highlights.
func (k *Kit) menuThemed(fn func()) ui.Element {
	c := ui.Current()
	return ui.Themed(func() *ui.Theme {
		k.Track()
		return k.MenuTheme(c.Theme())
	}).BaseStyle(s.Background(s.Transparent), s.NoShrink(true)).Children(fn)
}

func optionMenu(options func() []Option, value func() string, label func(string) string, onSelect func(string)) func(m *ui.Menu) {
	return func(m *ui.Menu) {
		cur := value()
		for _, o := range options() {
			opt := o
			m.Item(label(opt.Label)).Radio(opt.Value == cur).Disabled(opt.Disabled).OnClick(func() {
				if opt.Value != cur && onSelect != nil {
					onSelect(opt.Value)
				}
			})
		}
	}
}

package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// narrowWidth is the web Client's md breakpoint in CSS pixels: below it the
// sidebar is a drawer and the conversation takes the whole window.
const narrowWidth = 768

// openSessionsButton is the narrow header's button that opens the drawer,
// clear of the traffic lights.
func (a *App) openSessionsButton() {
	k := a.kit
	if a.cfg.Phone {
		k.IconButton("chevron-left", L("Sessions"), 32).OnClick(func() {
			a.Go(Route{Name: "home"})
		})
		return
	}
	if a.cfg.InsetTop {
		ui.Box().Style(s.Width(func() s.Length {
			if w := a.trafficLightClearance() - 4; w > 0 {
				return s.Px(w)
			}
			return s.Px(0)
		}), s.NoShrink(true))
	}
	k.IconButton("panel-left", L("Open sessions"), 28).
		Expanded(a.drawerOpenSig).
		OnClick(func() { a.drawerOpenSig.Set(true) })
}

// drawer is the sidebar from the left edge over a dimmed page.
func (a *App) drawer(sidebar func()) {
	t := a.kit.T
	sizeR := ui.Current().Size()
	ui.DialogBase(a.drawerOpenSig, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(t.Scrim))
		panel.Label(L("Sessions")).Style(
			s.Position(s.Absolute),
			s.Left(0),
			s.Top(0),
			s.Bottom(0),
			s.Width(func() s.Length { return s.Px(min(sizeR.Get().Width*0.85, a.kit.Px(288))) }),
			s.Background(t.Sidebar),
			s.TextColor(t.Foreground),
			s.Overflow(s.Clip),
			s.Shadow(s.BoxShadow{X: 0, Y: a.kit.Px(20), Blur: a.kit.Px(25), Spread: -a.kit.Px(5), Color: t.Shadow}),
		)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(sidebar)
	})
}

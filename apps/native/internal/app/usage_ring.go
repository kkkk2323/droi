package app

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/llmusage"
	"github.com/kkkk2323/droi/apps/native/pkg/dashkit"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
)

// keyPoolRing sits beside Settings while the Key Pool serves the Daemon: a
// ring filled to the share of the monthly quota the keys have left, the
// menu bar item's figure, as Synara's rail draws a provider's quota. A click
// opens Settings → Usage.
func (a *App) keyPoolRing() {
	ui.Show(a.usageTabShown, func() {
		k, t := a.kit, a.kit.T
		ui.Current().Post(func() { a.readPool(false) })
		tick := kit.Clock(poolRefresh)
		ui.Watch(tick.Get, func(_, _ time.Time) {
			a.readPool(false)
		})

		type ringState struct {
			remaining float64
			ok        bool
			color     s.Color
			tip       string
		}
		state := ui.NewMemo(func() ringState {
			remaining, ok := llmusage.MonthlyRemaining(keyStates(a.poolState()), a.now())
			tip := L("Open Usage")
			color := t.Success
			switch {
			case !ok:
				color = t.Border
			case remaining < llmusage.DangerRemaining:
				color = t.Destructive
			case remaining < llmusage.WarningRemaining:
				color = t.Attention
			}
			if ok {
				tip = L("Key Pool: %s of the monthly quota left", llmusage.FormatPercent(remaining))
			}
			return ringState{remaining: remaining, ok: ok, color: color, tip: tip}
		})

		size := k.Px(k.Dense(28, 32))
		b := ui.ButtonBase().Label(L("Open Usage")).Tooltip(func() string { return state.Get().tip }).
			OnClick(func() { a.OpenUsage() }).
			BaseStyle(
				s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
				s.Width(size), s.Height(size), s.Radius(k.Px(8)), s.NoShrink(true),
				s.Cursor(s.CursorPointer), s.TextColor(t.SidebarMutedForeground),
				s.Hover(s.Background(t.SidebarAccent.Alpha(0.5)), s.TextColor(t.SidebarForeground)),
			)
		b.Children(func() {
			ring := ui.Box().Style(
				s.Width(k.Px(20)), s.Height(k.Px(20)),
				s.Align(s.Center), s.Justify(s.Center),
			)
			ui.Effect(func() {
				_ = state.Get()
				ring.Repaint()
			})
			ring.Draw(func(p *ui.Painter, r ui.Rect) {
				st := state.Peek()
				sc := r.W / 20
				dashkit.DrawRing(p, r.X+10*sc, r.Y+10*sc, 8.75*sc, 2.5*sc, st.remaining/100, t.Border, st.color)
			})
			ring.Children(func() {
				k.IconStroke("key-round", 1.6, 10, s.Color{})
			})
		})
	})
}

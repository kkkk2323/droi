package app

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// agentCountsText summarizes the agents of the panel: the ones that wait on
// the user, work or rest, with the empty parts left out.
func agentCountsText(rows []paneRow) string {
	var waiting, working, idle int
	for _, r := range rows {
		switch r.group {
		case "waiting":
			waiting++
		case "working":
			working++
		case "idle":
			idle++
		}
	}
	var parts []string
	if waiting > 0 {
		parts = append(parts, L("%d waiting", waiting))
	}
	if working > 0 {
		parts = append(parts, L("%d working", working))
	}
	if idle > 0 {
		parts = append(parts, L("%d idle", idle))
	}
	return strings.Join(parts, " · ")
}

// stoppableWorkingRows are the working agents Stop all can interrupt: a
// starting agent has no Session to interrupt yet.
func stoppableWorkingRows(rows []paneRow) []paneRow {
	var out []paneRow
	for _, r := range rows {
		if r.group == "working" && !r.starting && r.tab != "" {
			out = append(out, r)
		}
	}
	return out
}

func (a *App) stoppableWorkingRowsNow(wsID string) []paneRow {
	w := a.findWorkstream(wsID)
	if w == nil {
		return nil
	}
	return stoppableWorkingRows(a.paneRowsNow(w, a.listedNow()))
}

// agentRoleBadge is the restrained Lead or Worker tag at the end of an
// agent's row.
func (a *App) agentRoleBadge(lead func() bool) {
	k, t := a.kit, a.kit.T
	row := ui.Row().Style(
		s.Height(k.Px(16)), s.PaddingX(k.Px(5)), s.Align(s.Center),
		s.Radius(k.Px(4)), s.Background(t.Muted.Alpha(0.55)), s.NoShrink(true),
	)
	row.Children(func() {
		kit.TextOf(k, func() string {
			if lead() {
				return L("Lead")
			}
			return L("Worker")
		}, k.Dense(9.5, 10), k.Dense(14, 15)).Style(
			s.FontWeight(s.Medium), s.TextColor(t.MutedForeground),
		)
	})
}

// stopAllAgentsDialog asks before Stop all interrupts the working agents. It
// lists them by name and says that the agents waiting on the user stay open.
func (a *App) stopAllAgentsDialog(wsID string, rowsMemo *ui.Memo[[]paneRow]) {
	k, t := a.kit, a.kit.T
	c := ui.Current()
	ws := &a.workstreams
	ws.ensure()

	ui.DialogBase(ws.stopAllOpenSig, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(t.Scrim))
		panel.Role(ui.RoleAlertDialog).Label(L("Stop all working agents?")).Style(
			s.Width(func() s.Length { return s.Px(min(k.Px(420), c.Size().Get().Width-k.Px(32))) }),
			s.Padding(k.Px(20)), theme.Surface(t.Popover, t.Border, k.Px(12)),
			s.TextColor(t.PopoverForeground),
			s.Shadow(s.BoxShadow{Y: k.Px(20), Blur: k.Px(25), Spread: -k.Px(5), Color: t.Shadow}),
		)
		ui.Column().Style(s.Width(s.Fill), s.Gap(k.Px(6))).Children(func() {
			k.Text(L("Stop all working agents?"), k.Dense(14, 15), 22).Role(ui.RoleHeading).Style(s.FontWeight(s.Semibold))
			ui.Dynamic(func() {
				working := stoppableWorkingRows(rowsMemo.Get())
				names := make([]string, 0, len(working))
				for _, r := range working {
					names = append(names, r.title)
				}
				text := L("%d working agents will stop: %s", len(working), strings.Join(names, ", "))
				if len(working) == 1 {
					text = L("1 working agent will stop: %s", names[0])
				}
				k.Text(text, k.Dense(12, 13), k.Dense(18, 20)).Style(s.TextColor(t.MutedForeground))
			})
			k.Text(L("Agents waiting on you stay open."), k.Dense(12, 13), k.Dense(18, 20)).Style(s.TextColor(t.MutedForeground))
			ui.Row().Style(s.Gap(k.Px(8)), s.Justify(s.End), s.MarginTop(k.Px(14))).Children(func() {
				k.SmallButton(kit.Outline, L("Cancel"), "").OnClick(func() { ws.stopAllOpenSig.Set(false) })
				a.dangerButton(L("Stop all"), func() bool {
					return ws.stopAllBusySig.Get() || len(stoppableWorkingRows(rowsMemo.Get())) == 0
				}, func() {
					a.stopAllWorkingAgents(wsID)
				})
			})
		})
	})
}

// stopAllToast is the result of Stop all, shown in the Agents panel until it
// fades or the next Stop all runs.
type stopAllToast struct {
	text string
	err  bool
}

func (a *App) setStopAllToast(text string, isErr bool) {
	ws := &a.workstreams
	ws.ensure()
	toast := stopAllToast{text: text, err: isErr}
	ws.stopAllToastSig.Set(toast)
	if text == "" {
		return
	}
	a.after(6*time.Second, func() {
		if cur := ws.stopAllToastSig.Peek(); cur == toast {
			ws.stopAllToastSig.Set(stopAllToast{})
		}
	})
}

// stopAllWorkingAgents interrupts the agents working now, and none that wait
// on the user. It says which ones failed in the toast.
func (a *App) stopAllWorkingAgents(wsID string) {
	ws := &a.workstreams
	ws.ensure()
	gw := a.cfg.Gateway
	ws.stopAllOpenSig.Set(false)
	if gw == nil || ws.stopAllBusySig.Peek() {
		return
	}
	working := a.stoppableWorkingRowsNow(wsID)
	if len(working) == 0 {
		return
	}
	ws.stopAllBusySig.Set(true)
	a.setStopAllToast("", false)
	go func() {
		var failed []string
		for _, r := range working {
			if err := gw.InterruptWorkstreamAgent(a.ctx, wsID, r.tab); err != nil {
				failed = append(failed, r.title)
			}
		}
		a.post(func() {
			ws.stopAllBusySig.Set(false)
			switch {
			case len(failed) > 0:
				a.setStopAllToast(L("Could not stop: %s", strings.Join(failed, ", ")), true)
			case len(working) == 1:
				a.setStopAllToast(L("Stopped 1 agent."), false)
			default:
				a.setStopAllToast(L("Stopped %d agents.", len(working)), false)
			}
			a.loadWorkstreams(true)
		})
	}()
}

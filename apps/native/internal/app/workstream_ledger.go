package app

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

type ledgersCache struct {
	wsID    string
	at      time.Time
	have    bool
	reading bool
	unavail bool
	err     string
	gen     uint64
	found   gateway.WorkstreamLedgers
}

func (a *App) loadLedgers(wsID string, force bool) {
	ws := &a.workstreams
	gw := a.cfg.Gateway
	if gw == nil || wsID == "" {
		return
	}
	ws.ensure()
	lc := &ws.ledgers
	switching := lc.wsID != wsID
	stale := force || !lc.have || switching || a.cfg.Now().Sub(lc.at) >= panelPollInterval
	if !stale || (lc.reading && !switching) {
		return
	}
	if switching {
		lc.have, lc.unavail, lc.err, lc.found = false, false, "", gateway.WorkstreamLedgers{}
	}
	lc.reading = true
	lc.wsID = wsID
	lc.gen++
	gen := lc.gen
	if force || switching {
		ws.ledgersVerSig.Set(ws.ledgersVerSig.Peek() + 1)
	}

	go func() {
		found, err := gw.WorkstreamLedgers(a.ctx, wsID)
		a.post(func() {
			if lc.gen != gen || lc.wsID != wsID {
				return
			}
			lc.reading, lc.have, lc.at = false, true, a.cfg.Now()
			switch {
			case errors.Is(err, gateway.ErrNotFound):
				lc.unavail, lc.err, lc.found = true, "", gateway.WorkstreamLedgers{}
			case err != nil:
				lc.unavail, lc.err = false, L("Could not load ledgers: %s", err)
			default:
				lc.unavail, lc.err, lc.found = false, "", found
			}
			ws.ledgersVerSig.Set(ws.ledgersVerSig.Peek() + 1)
		})
	}()
}

func ledgerStateTitle(state string) string {
	switch state {
	case "done":
		return L("Done")
	case "dropped":
		return L("Dropped")
	default:
		return L("Open")
	}
}

func ledgerPercentText(estimate *float64) string {
	if estimate == nil {
		return ""
	}
	pct := int(math.Round(max(0.0, min(1.0, *estimate)) * 100))
	return strconv.Itoa(pct) + "%"
}

func (a *App) ledgerPanel(wsID string) {
	ws := &a.workstreams
	ws.ensure()
	k, t := a.kit, a.kit.T
	c := ui.Current()

	var cancel func()
	alive := true
	ui.OnCleanup(func() {
		alive = false
		if cancel != nil {
			cancel()
			cancel = nil
		}
	})
	var schedule func()
	schedule = func() {
		if !alive || wsID == "" || a.cfg.Gateway == nil {
			return
		}
		cancel = c.After(panelPollInterval, func() {
			if !alive {
				return
			}
			a.loadLedgers(wsID, false)
			schedule()
		})
	}
	ui.Watch(func() bool {
		return a.workstreamReactive(wsID) != nil && a.cfg.Gateway != nil
	}, func(ready, _ bool) {
		if cancel != nil {
			cancel()
			cancel = nil
		}
		if !ready {
			return
		}
		a.loadLedgers(wsID, false)
		schedule()
	})

	empty := func(title, body string) {
		ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(k.Px(4)), s.PaddingX(k.Px(24))).Children(func() {
			k.Text(title, k.Dense(12, 13), k.Dense(18, 20)).Role(ui.RoleStatus).Style(s.FontWeight(s.Medium))
			if body != "" {
				k.Text(body, k.Dense(11, 12), k.Dense(16, 18)).Style(s.TextColor(t.MutedForeground), s.TextAlign(s.Center))
			}
		})
	}

	ui.DynamicOn(ws.ledgersVerSig.Get, func(_ uint64) {
		lc := ws.ledgers
		if lc.wsID != wsID || !lc.have {
			empty(L("Loading ledgers…"), "")
			return
		}
		if lc.unavail {
			empty(L("The computer this workstream runs on has an older Droi that cannot read ledgers. Update Droi there to see them."), "")
			return
		}
		if lc.err != "" && len(lc.found.Ledgers) == 0 {
			empty(lc.err, "")
			return
		}

		ui.Row().Style(
			s.NoShrink(true), s.Height(k.Px(34)), s.PaddingX(k.Px(12)), s.Gap(k.Px(6)),
			s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border.Alpha(0.6)),
		).Children(func() {
			n := len(lc.found.Ledgers)
			count := L("%d ledgers", n)
			if n == 1 {
				count = L("1 ledger")
			}
			k.Text(count, k.Dense(11, 12), 16).Style(s.TextColor(t.MutedForeground), s.Grow(1))
			k.IconButton("refresh-cw", L("Refresh ledgers"), 26).
				Disabled(func() bool { return ws.ledgers.reading }).
				OnClick(func() { a.loadLedgers(wsID, true) })
		})

		if len(lc.found.Ledgers) == 0 && len(lc.found.Unreadable) == 0 {
			empty(L("No ledgers yet"), L("Run /ledger in the orchestrator to agree a promise and track progress here."))
			return
		}

		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(k.Px(8), k.Px(8), k.Px(12), k.Px(8))).Children(func() {
			ui.Column().Role(ui.RoleList).Label(L("Ledgers")).Style(s.Gap(k.Px(8))).Children(func() {
				for _, l := range lc.found.Ledgers {
					a.ledgerCard(wsID, l)
				}
				if n := len(lc.found.Unreadable); n > 0 {
					var why []string
					for _, u := range lc.found.Unreadable {
						why = append(why, u.Path+": "+u.Reason)
					}
					msg := L("%d ledger files could not be read", n)
					if n == 1 {
						msg = L("1 ledger file could not be read")
					}
					ui.Row().Role(ui.RoleStatus).Label(msg).Tooltip(strings.Join(why, "\n")).Style(s.Gap(k.Px(5)), s.Align(s.Center), s.PaddingX(k.Px(4))).Children(func() {
						k.Icon("triangle-alert", 12, t.AttentionForeground)
						k.Text(msg, k.Dense(11, 12), 16).Style(s.TextColor(t.AttentionForeground))
					})
				}
			})
		})
	})
}

func (a *App) ledgerCard(wsID string, l gateway.WorkstreamLedger) {
	k, t := a.kit, a.kit.T
	title := cmp.Or(l.Title, l.ID)
	stTitle := ledgerStateTitle(l.State)
	stColor := t.Info
	switch l.State {
	case "done":
		stColor = t.Success
	case "dropped":
		stColor = t.MutedForeground
	}
	pctText := ledgerPercentText(l.ProgressEstimate)

	ui.Column().Key("ledger:"+l.Path).Role(ui.RoleListItem).Label(fmt.Sprintf("%s, %s", title, stTitle)).Style(
		s.Padding(k.Px(8), k.Px(10)), s.Gap(k.Px(6)),
		s.Radius(k.Px(8)), theme.Border(t.Border.Alpha(0.6)),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(6)), s.MinWidth(0)).Children(func() {
			k.Text(title, k.Dense(12, 13), k.Dense(18, 19.5)).Style(s.FontWeight(s.Semibold), s.TextColor(t.Foreground), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			if l.Promised {
				ui.Box().Style(s.Height(k.Px(16)), s.PaddingX(k.Px(5)), s.Align(s.Center), s.Radius(k.Px(4)), s.Background(t.Muted)).Children(func() {
					k.Text(L("Promised"), 10, 14).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground))
				})
			}
			k.Text(stTitle, 10, 14).Style(s.FontWeight(s.Medium), s.TextColor(stColor), s.NoShrink(true))
		})

		if l.ProgressEstimate != nil {
			frac := float32(max(0.0, min(1.0, *l.ProgressEstimate)))
			ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(8))).Children(func() {
				ui.Box().Style(s.Grow(1), s.Height(k.Px(5)), s.Radius(k.Px(3)), s.Background(t.Muted)).Children(func() {
					ui.Box().Style(s.Width(s.Percent(frac*100)), s.Height(s.Fill), s.Radius(k.Px(3)), s.Background(stColor))
				})
				k.Text(pctText, 10, 14).Style(s.Font(k.Mono), s.FontFeatures("tnum"), s.TextColor(t.MutedForeground), s.NoShrink(true))
			})
		}

		if l.Status != "" {
			k.Text(l.Status, k.Dense(11, 12), k.Dense(16, 18)).Style(s.FontWeight(s.Medium), s.TextColor(t.Foreground))
		}
		if l.Summary != "" {
			k.Text(l.Summary, k.Dense(11, 12), k.Dense(16, 18)).Style(s.TextColor(t.MutedForeground))
		}
		if l.RemainingWork != "" {
			k.Text(L("Remaining: %s", l.RemainingWork), k.Dense(11, 12), k.Dense(16, 18)).Style(s.TextColor(t.MutedForeground))
		}

		if len(l.Documents) > 0 {
			ui.Row().Style(s.Wrap(true), s.Gap(k.Px(6))).Children(func() {
				for _, doc := range l.Documents {
					p := doc.Path
					lbl := cmp.Or(doc.Label, doc.Path)
					ui.ButtonBase().Label(L("Open document %s", lbl)).Style(
						s.Height(k.Px(20)), s.PaddingX(k.Px(6)), s.Align(s.Center), s.Radius(k.Px(4)),
						theme.Border(t.Border), s.Cursor(s.CursorPointer), s.Hover(s.Background(t.Muted)),
					).OnClick(func() { a.openRemoteFilePreview(wsID, p) }).Children(func() {
						k.Text(lbl, 10, 14).Style(s.Font(k.Mono), s.TextColor(t.Foreground))
					})
				}
			})
		}

		if len(l.Efforts) > 0 {
			ui.Column().Style(s.Gap(k.Px(3)), s.MarginTop(k.Px(2))).Children(func() {
				k.Text(L("Current efforts"), 10, 14).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground))
				for _, eff := range l.Efforts {
					ui.Column().Key("effort:"+eff.ID).Style(s.Padding(k.Px(4), k.Px(6)), s.Radius(k.Px(6)), s.Background(t.Muted.Alpha(0.5)), s.Gap(k.Px(2))).Children(func() {
						k.Text(eff.Title, k.Dense(11, 12), 16).Style(s.FontWeight(s.Medium), s.TextColor(t.Foreground))
						if eff.Description != "" {
							k.Text(eff.Description, 10, 14).Style(s.TextColor(t.MutedForeground))
						}
						if len(eff.Agents) > 0 {
							ui.Row().Style(s.Wrap(true), s.Gap(k.Px(4))).Children(func() {
								for _, ag := range eff.Agents {
									sid := ag.SessionID
									lbl := cmp.Or(ag.Assignment, sid)
									ui.ButtonBase().Label(L("Open agent %s", lbl)).Style(
										s.Height(k.Px(18)), s.PaddingX(k.Px(5)), s.Align(s.Center), s.Radius(k.Px(4)),
										s.Background(t.Info.Alpha(0.1)), s.Cursor(s.CursorPointer), s.Hover(s.Background(t.Info.Alpha(0.18))),
									).OnClick(func() { a.openAgent(wsID, sid) }).Children(func() {
										k.Text(lbl, 10, 14).Style(s.FontWeight(s.Medium), s.TextColor(t.Info))
									})
								}
							})
						}
					})
				}
			})
		}

		if len(l.History) > 0 {
			ui.Column().Style(s.Gap(k.Px(2)), s.MarginTop(k.Px(2))).Children(func() {
				k.Text(L("History"), 10, 14).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground))
				start := max(0, len(l.History)-4)
				for i := len(l.History) - 1; i >= start; i-- {
					h := l.History[i]
					ui.Row().Key("hist:"+h.ID).Style(s.Align(s.Center), s.Gap(k.Px(6)), s.MinWidth(0)).Children(func() {
						if h.Kind == "decision" {
							ui.Box().Style(s.Height(k.Px(15)), s.PaddingX(k.Px(4)), s.Align(s.Center), s.Radius(k.Px(3)), s.Background(t.Info.Alpha(0.12))).Children(func() {
								k.Text(L("Decision"), 9, 13).Style(s.FontWeight(s.Medium), s.TextColor(t.Info))
							})
						}
						k.Text(h.Title, 11, 15).Style(s.TextColor(t.Foreground), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
					})
				}
			})
		}
	})
}

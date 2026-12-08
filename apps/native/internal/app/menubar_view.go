package app

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/llmusage"
	"github.com/kkkk2323/droi/apps/native/pkg/dashkit"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
)

// MenuBar is what the Key Pool's menu bar item needs from the shell, which
// owns the icon and the panel it opens. Every func may be nil.
type MenuBar struct {
	// Fit sizes the open panel to its content, in DIPs.
	Fit func(width, height float32)
	// Close closes the panel.
	Close func()
	// OpenUsage brings the window forward on Settings → Usage.
	OpenUsage func()
	// Quit quits Droi.
	Quit func()
}

// The panel is as wide as droid-proxy's; it scrolls its keys past
// panelKeyRows of them.
const (
	// MenuBarPanelWidth is the panel's width at the default text size.
	MenuBarPanelWidth = 372
	panelKeyRows      = 8
	panelRowH         = 28
	panelPoolColW     = 64
)

var iconWindow = dashkit.StrokeIcon(`<rect x="3.5" y="5" width="17" height="14" rx="2.5"/><path d="M3.5 9h17"/>`)

// MenuBarShown is whether the shell shows the menu bar item: Advanced's
// setting is on and the Key Pool serves the Daemon.
func (a *App) MenuBarShown() bool {
	_ = a.prefsRev()
	return a.cfg.MenuBar != nil && a.usageTabShown() && prefs.MenuBarUsage.Get(a.prefs)
}

// MenuBarItem is the item's title, icon and tooltip. Main thread only.
func (a *App) MenuBarItem() llmusage.MenuBarView {
	a.readPool(false)
	a.loadSpend(false)
	now := a.cfg.Now()
	pool := keyStates(a.usage.poolSig.Peek())
	return llmusage.BuildMenuBar(pool, llmusage.BuildExpiring(pool, now, a.spendOrNil()), now)
}

func (a *App) spendOrNil() *llmusage.Spend {
	if a.usage.spendSig == nil {
		return nil
	}
	sp := a.usage.spendSig.Peek()
	if !sp.has {
		return nil
	}
	v := sp.spend
	return &v
}

// OpenUsage shows Settings → Usage. Main thread only.
func (a *App) OpenUsage() { a.Go(Route{Name: "settings", Tab: "usage"}) }

// RefreshKeyPool reads every key's quota and the spend log now. Main
// thread only.
func (a *App) RefreshKeyPool() {
	a.refreshQuota()
	a.loadSpend(true)
}

func (a *App) menuBarDo(fn func(*MenuBar) func()) {
	if a.cfg.MenuBar != nil {
		if f := fn(a.cfg.MenuBar); f != nil {
			f()
		}
	}
}

// MenuBarPanel is the panel the menu bar item opens, drawn as
// droid-proxy's: today's spend first, then the pools, what is about to be
// lost, the keys and the cache warming mode.
func (a *App) MenuBarPanel() {
	c := ui.Current()
	a.usage.init(a)
	ui.Watch(a.kit.Appearance, func(_, _ kit.Appearance) {
		c.SetTheme(a.kit.UITheme(c.Theme()))
	})
	c.Root().Style(s.Background(s.Transparent))
	c.Post(func() {
		a.readPool(false)
		a.loadSpend(false)
	})
	tick := kit.Clock(poolRefresh)
	ui.Watch(tick.Get, func(_, _ time.Time) {
		a.readPool(false)
		a.loadSpend(false)
	})

	type visualKey struct {
		app  kit.Appearance
		lang l10n.Language
	}
	ui.DynamicOn(func() visualKey {
		_ = a.langSig.Get()
		return visualKey{app: a.kit.Appearance(), lang: l10n.Code()}
	}, func(_ visualKey) {
		a.mountMenuBarPanel()
	})
}

func (a *App) mountMenuBarPanel() {
	u := a.usageLook()
	p := u.P
	modelMemo := a.usageModelMemo()
	width := u.Px(MenuBarPanelWidth)
	c := ui.Current()
	vib := c.Vibrancy()

	ui.Themed(func() *ui.Theme { return u.Themed(c.Theme()) }).Style(s.Background(s.Transparent)).Children(func() {
		box := ui.Column().Style(
			s.Width(width),
			s.When(func() bool { return !vib.Get() }, s.Background(p.Bg)),
			s.TextColor(p.Text), s.FontSize(u.Px(13)),
			s.Padding(0, u.Px(12), u.Px(4)), s.Gap(u.Px(10)),
		)
		box.Children(func() {
			a.panelHeader(u)
			ui.Show(func() bool { return len(a.poolState().Keys) == 0 }, func() {
				u.Card().Style(s.Padding(u.Px(22), u.Px(14)), s.Gap(u.Px(8)), s.Align(s.Center)).Children(func() {
					u.Icon(dashkit.IconKey, 22, p.Faint)
					u.Text(L("The Key Pool has no key yet. Open Usage to add one."), 12).Style(s.TextColor(p.Secondary), s.TextAlign(s.Center))
				})
			}, func() {
				ui.Dynamic(func() {
					m := modelMemo.Get()
					u.budgetCard(m.runway, m.cycle)
					u.panelPools(m.pools)
					if e := m.expiring; e.Summary != "" {
						u.expiringLine(e)
					}
					a.panelKeys(u, m)
				})
			})
			ui.Show(func() bool { return modelMemo.Get().warming.Available }, func() {
				ui.Column().Style(s.Gap(u.Px(6))).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(u.Px(8)), s.Padding(u.Px(2), u.Px(4), 0)).Children(func() {
						u.Caps(L("Cache warming")).Role(ui.RoleHeading)
						ui.Text(func() string { return modelMemo.Get().warming.Summary }).BaseStyle(u.TextStyle(11)).Style(
							s.TextColor(p.Tertiary), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1),
						)
					})
					a.warmingModeControl(u, modelMemo)
				})
			})
			ui.Row().Style(s.Gap(u.Px(4)), s.Padding(0, 0, u.Px(6), u.Px(2))).Children(func() {
				ui.Show(func() bool { return modelMemo.Get().checked != "" }, func() {
					ui.Text(func() string { return modelMemo.Get().checked }).BaseStyle(u.TextStyle(11)).Style(
						s.TextColor(p.Tertiary), s.SingleLine(true), s.Shrink(1),
					)
				})
				ui.Spacer()
				u.TextButton(L("Open Usage"), func() {
					a.menuBarDo(func(mb *MenuBar) func() { return mb.OpenUsage })
				})
				u.TextButton(L("Quit Droi"), func() {
					a.menuBarDo(func(mb *MenuBar) func() { return mb.Quit })
				})
			})
		})
		if mb := a.cfg.MenuBar; mb != nil && mb.Fit != nil {
			boxSize := box.Size()
			ui.Effect(func() {
				if h := boxSize.Get().Height; h > 0 {
					mb.Fit(width, h)
				}
			})
		}
	})
}

// panelHeader is whether the Key Pool runs, and with which key, beside
// refresh and the way to the Usage tab.
func (a *App) panelHeader(u usageLook) {
	p := u.P
	type headState struct {
		tone s.Color
		note string
	}
	headMemo := ui.NewMemo(func() headState {
		st := a.poolState()
		_ = a.langSig.Get()
		tone, note := p.Green, ""
		for _, k := range st.Keys {
			if k.Current {
				note = k.Masked
			}
		}
		switch {
		case len(st.Keys) == 0:
			tone, note = p.Warning, L("No key yet")
		case !st.Running:
			tone, note = p.Danger, L("Not running")
		}
		return headState{tone: tone, note: note}
	})

	ui.Row().Style(s.Gap(u.Px(8)), s.Padding(u.Px(12), u.Px(2), 0)).Children(func() {
		ui.Box().Style(
			s.Width(u.Px(7)), s.Height(u.Px(7)), s.Radius(999),
			s.Background(func() s.Color { return headMemo.Get().tone }),
		)
		u.Text(L("Key Pool"), 14).Style(s.FontWeight(s.Semibold), s.LetterSpacing(-0.2))
		ui.Text(func() string { return headMemo.Get().note }).BaseStyle(u.TextStyle(11)).Style(
			s.Font(u.K.Mono), s.TextColor(p.Tertiary), s.SingleLine(true), s.Shrink(1),
		)
		ui.Spacer()
		u.ToolButton(dashkit.IconRefresh, L("Refresh"), L("Read the quota and the records again"), a.RefreshKeyPool).
			Disabled(a.usage.refreshingSig)
		u.ToolButton(iconWindow, L("Open Usage"), L("Open Usage"), func() {
			a.menuBarDo(func(mb *MenuBar) func() { return mb.OpenUsage })
		})
	})
}

// budgetCard is today's spend against the daily limit, with a tick at what
// is usual by now, how long the pool lasts at today's spend, and whether
// to speed up or slow down before the monthly resets.
func (u usageLook) budgetCard(r llmusage.RunwayView, cycle llmusage.CycleView) {
	p := u.P
	u.Card().Tooltip(r.Help).Style(s.Padding(u.Px(12), u.Px(14)), s.Gap(u.Px(8))).Children(func() {
		defer u.cycleLine(cycle)
		if !r.Available {
			u.Text(r.Empty, 12).Style(s.TextColor(p.Secondary))
			return
		}
		b := r.Budget
		ui.Row().Style(s.Gap(u.Px(6)), s.Align(s.End)).Children(func() {
			ui.Column().Style(s.Gap(1)).Children(func() {
				u.Text(L("Used today"), 11).Style(s.FontWeight(s.Semibold), s.TextColor(p.Secondary))
				ui.Row().Style(s.Gap(u.Px(6)), s.Align(s.End)).Children(func() {
					u.Text(b.Spent, 20).Style(s.FontWeight(s.Semibold), s.LetterSpacing(-0.3), s.FontFeatures("tnum"))
					u.Text(b.SpentShare, 12).Style(s.FontWeight(s.Medium), s.TextColor(p.Secondary), s.FontFeatures("tnum"), s.Padding(0, 0, u.Px(3)))
				})
			})
			ui.Spacer()
			u.Text(L("Daily limit %s", b.Limit), 11).Style(s.TextColor(p.Tertiary), s.FontFeatures("tnum"), s.Padding(0, 0, u.Px(3)), s.SingleLine(true), s.Shrink(1))
		})
		mark := -1.0
		if b.HasUsual {
			mark = b.Usual
		}
		ui.Row().Children(func() { u.Meter(b.Bar.Value, b.Bar.Tone, 6, mark).Label(L("Used today")) })
		u.Text(b.Note, 11).Style(s.TextColor(u.Tone(b.NoteTone)), s.FontFeatures("tnum"))
		if len(r.Lines) > 0 {
			l := r.Lines[0]
			ui.Row().Style(s.Gap(u.Px(6))).Children(func() {
				u.Text(l.Label, 11).Style(s.TextColor(p.Tertiary), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1))
				ui.Spacer()
				u.Text(l.Value, 11).Style(s.FontWeight(s.Semibold), s.TextColor(u.Tone(l.Tone)), s.FontFeatures("tnum"), s.NoWrap(true))
			})
		}
	})
}

// cycleLine is the even pace to the monthly resets and, once the log holds
// the last days, whether to speed up or slow down; the tooltip says why.
func (u usageLook) cycleLine(v llmusage.CycleView) {
	if !v.Available {
		return
	}
	p := u.P
	tip := v.Stage
	for _, part := range []string{v.Verdict, v.Advice} {
		if part != "" {
			tip += "\n" + part
		}
	}
	ui.Row().Tooltip(tip).Style(s.Gap(u.Px(6))).Children(func() {
		u.Text(v.Target, 11).Style(s.TextColor(p.Tertiary), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1))
		ui.Spacer()
		if v.Short != "" {
			u.Text(v.Short, 11).Style(s.FontWeight(s.Semibold), s.TextColor(u.Tone(dashkit.PrimaryTone(v.Tone))), s.FontFeatures("tnum"), s.NoWrap(true))
		}
	})
}

// panelPools are the pools side by side, with the even-pace tick but
// without the resets and the pace in words, which their tooltips say.
func (u usageLook) panelPools(pools []llmusage.PoolSummaryView) {
	p := u.P
	u.Card().Children(func() {
		ui.Row().Style(s.Align(s.Stretch)).Children(func() {
			for i, pool := range pools {
				if i > 0 {
					u.VHairline()
				}
				pad := u.Px(11)
				ui.Column().Key(pool.Title).Role(ui.RoleGroup).Label(pool.Title).Style(
					s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(u.Px(7)), s.Padding(pad-2, pad, pad),
				).Children(func() {
					ui.Row().Style(s.Gap(u.Px(6))).Children(func() {
						u.Text(pool.Title, 13).Style(s.FontWeight(s.Semibold))
						ui.Spacer()
						u.Text(pool.Note, 11).Style(s.TextColor(p.Tertiary), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1))
					})
					for _, w := range pool.Windows {
						ui.Row().Key(w.Label).Tooltip(w.Help + "\n" + w.Reset).Style(s.Gap(u.Px(8))).Children(func() {
							u.Text(w.Label, 11).Style(s.TextColor(p.Secondary), s.Width(u.Px(36)), s.NoWrap(true))
							u.Meter(w.Bar.Value, w.Bar.Tone, 5, paceMark(w)).Label(w.Name)
							u.Text(w.Percent, 12).Style(
								s.FontWeight(s.Semibold), s.TextColor(u.Tone(dashkit.PrimaryTone(w.PercentTone))),
								s.FontFeatures("tnum"), s.Width(u.Px(38)), s.TextAlign(s.End),
							)
						})
					}
				})
			}
		})
	})
}

// expiringLine is the panel's one line about monthly quota about to be lost.
func (u usageLook) expiringLine(e llmusage.ExpiringView) {
	p := u.P
	u.Card().Tooltip(e.Help).Style(s.Padding(u.Px(10), u.Px(14)), s.Gap(u.Px(4))).Children(func() {
		ui.Row().Style(s.Gap(u.Px(6))).Children(func() {
			u.Icon(dashkit.IconClock, 12, u.Tone(e.SummaryTone))
			u.Text(L("Expiring"), 12).Style(s.FontWeight(s.Semibold), s.TextColor(u.Tone(dashkit.PrimaryTone(dashkit.QuietTone(e.SummaryTone)))))
			u.Text(e.Summary, 11).Style(s.TextColor(p.Secondary), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1))
		})
		ui.Row().Style(s.Gap(u.Px(6)), s.Padding(0, 0, 0, u.Px(18)), s.Align(s.End)).Children(func() {
			u.Text(e.Credits, 14).Style(s.FontWeight(s.Semibold), s.FontFeatures("tnum"))
			u.Text(L("credits expire"), 11).Style(s.TextColor(p.Tertiary))
			if e.Loss != "" {
				ui.Spacer()
				u.Text(e.Loss, 11).Style(s.FontWeight(s.Medium), s.TextColor(p.Danger), s.FontFeatures("tnum"))
			} else if e.RiskLoss != "" {
				ui.Spacer()
				u.Text(e.RiskLoss, 11).Style(s.FontWeight(s.Medium), s.TextColor(p.Warning), s.FontFeatures("tnum"))
			}
		})
	})
}

// panelKeys are the keys, a line each, scrolling past panelKeyRows.
func (a *App) panelKeys(u usageLook, m usageModel) {
	note := countL(len(m.rows), l10n.N("%d key"), l10n.N("%d keys"))
	if m.problems > 0 {
		note = L("%s · %d need attention", note, m.problems)
	}
	ui.Column().Style(s.Gap(u.Px(6))).Children(func() {
		u.SectionHead(L("Keys"), note, func() {
			u.Caps("Standard").Style(s.Width(u.Px(panelPoolColW)), s.TextAlign(s.End))
			u.Caps("Core").Style(s.Width(u.Px(panelPoolColW)), s.TextAlign(s.End))
		})
		u.Card().Children(func() {
			rows := func() {
				for i, row := range m.rows {
					if i > 0 {
						u.Hairline()
					}
					u.panelKeyRow(row)
				}
			}
			if len(m.rows) > panelKeyRows {
				ui.ScrollView().Style(s.Height((u.Px(panelRowH) + 1) * panelKeyRows)).Children(rows)
			} else {
				ui.Column().Children(rows)
			}
		})
	})
}

// panelKeyRow is one key: its number, the masked key, a star on the one
// droid sends with, then a small bar per pool or what is wrong.
func (u usageLook) panelKeyRow(row llmusage.KeyRowView) {
	p := u.P
	ui.Row().Key(row.Index).Role(ui.RoleGroup).Label(row.Key).Tooltip(row.Help).Style(
		s.Gap(u.Px(8)), s.Height(u.Px(panelRowH)), s.Padding(0, u.Px(12)),
	).Children(func() {
		u.Text(itoa(row.Index), 10).Style(s.TextColor(p.Tertiary), s.FontFeatures("tnum"), s.Width(u.Px(14)))
		u.Text(row.Key, 11).Style(s.Font(u.K.Mono), s.SingleLine(true), s.Shrink(1))
		star := u.Icon(dashkit.IconStar, 9, p.Warning).Label(L("Current"))
		if !row.Active {
			star.Style(s.Invisible(true))
		}
		ui.Spacer()
		if row.Problem {
			u.Badge(row.Badge, true)
			return
		}
		for i, b := range row.Pools {
			ui.Row().Key(i).Style(s.Width(u.Px(panelPoolColW)), s.Gap(u.Px(4))).Children(func() {
				if b.HasValue {
					u.Meter(b.Bar.Value, b.Bar.Tone, 4, -1)
				} else {
					ui.Spacer()
				}
				u.Text(b.Percent, 10).Style(s.TextColor(u.Tone(b.PercentTone)), s.FontFeatures("tnum"), s.Width(u.Px(30)), s.TextAlign(s.End))
			})
		}
	})
}

// MenuBarRefresh is how often the shell reads the item again while nothing
// else redraws the window: the quota changes without telling it.
const MenuBarRefresh = 30 * time.Second

package app

import (
	"context"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/llmusage"
	"github.com/kkkk2323/droi/apps/native/pkg/dashkit"
	"github.com/kkkk2323/droi/apps/native/pkg/keypool"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/llmproxy/keys"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// The Usage tab's pages, in the order of its segmented control.
const (
	usageKeys    = "keys"
	usageWarming = "warming"
	usageObserve = "observe"
	usageEvents  = "events"
)

// How often the tab reads what is not pushed to it: the Key Pool's
// snapshot is cheap, the spend log is a file.
const (
	poolRefresh  = 2 * time.Second
	spendRefresh = 30 * time.Second
)

type spendState struct {
	spend llmusage.Spend
	has   bool
}

// usageState is the Usage tab's reactive state, kept across mounts.
type usageState struct {
	sectionSig *ui.Signal[string]

	poolSig      *ui.Signal[keypool.State]
	poolAt       time.Time
	spendSig     *ui.Signal[spendState]
	spendAt      time.Time
	spendBusySig *ui.Signal[bool]

	observe observeState

	// expanded holds the keys shown in full, by key ID.
	expanded *ui.Set[string]

	addOpenSig *ui.Signal[bool]
	addKeySig  *ui.Signal[string]
	addErrSig  *ui.Signal[string]
	addingSig  *ui.Signal[bool]

	// acting is what an action runs on, err what the last one said.
	actingSig     *ui.Signal[string]
	errSig        *ui.Signal[string]
	refreshingSig *ui.Signal[bool]
}

func (us *usageState) init(a *App) {
	if us.sectionSig == nil {
		us.sectionSig = ui.NewSignal(usageKeys)
	}
	if us.poolSig == nil {
		var initial keypool.State
		if pool := a.keyPool(); pool != nil {
			initial = pool.State()
			us.poolAt = a.cfg.Now()
		}
		us.poolSig = ui.NewSignalFunc(initial, nil)
	}
	if us.spendSig == nil {
		us.spendSig = ui.NewSignalFunc(spendState{}, nil)
	}
	if us.spendBusySig == nil {
		us.spendBusySig = ui.NewSignal(false)
	}
	if us.expanded == nil {
		us.expanded = ui.NewSet[string]()
	}
	if us.addOpenSig == nil {
		us.addOpenSig = ui.NewSignal(false)
	}
	if us.addKeySig == nil {
		us.addKeySig = ui.NewSignal("")
	}
	if us.addErrSig == nil {
		us.addErrSig = ui.NewSignal("")
	}
	if us.addingSig == nil {
		us.addingSig = ui.NewSignal(false)
	}
	if us.actingSig == nil {
		us.actingSig = ui.NewSignal("")
	}
	if us.errSig == nil {
		us.errSig = ui.NewSignal("")
	}
	if us.refreshingSig == nil {
		us.refreshingSig = ui.NewSignal(false)
	}
}

// usageModel is what the tab shows, derived reactively from pool, spend and language.
type usageModel struct {
	pools    []llmusage.PoolSummaryView
	runway   llmusage.RunwayView
	cycle    llmusage.CycleView
	expiring llmusage.ExpiringView
	cards    []usageCard
	rows     []llmusage.KeyRowView
	problems int
	checked  string
	events   []llmusage.EventRowView
	warming  llmusage.CacheWarmingView
}

type usageCard struct {
	id, masked string
	current    bool
	view       llmusage.KeyCardView
}

// usageTabShown: Settings has the Usage tab once Droi's droid runs the
// Daemon, since only then does the Key Pool serve its requests.
func (a *App) usageTabShown() bool {
	_ = a.hostRev()
	return a.cfg.Host != nil && !a.settingHidden("usage") && a.cfg.Host.DroiDroidState().Enabled
}

// usageAddOpen is whether the Add key sheet is open.
func (a *App) usageAddOpen() bool {
	return a.usage.addOpenSig != nil && a.usage.addOpenSig.Peek()
}

func (a *App) keyPool() *keypool.Pool {
	if a.cfg.Host == nil {
		return nil
	}
	return a.cfg.Host.KeyPool()
}

// poolState is the Key Pool's reactive snapshot.
func (a *App) poolState() keypool.State {
	a.usage.init(a)
	return a.usage.poolSig.Get()
}

// readPool reads the Key Pool's snapshot into poolSig at most every
// poolRefresh unless forced.
func (a *App) readPool(force bool) {
	us := &a.usage
	us.init(a)
	pool := a.keyPool()
	if pool == nil {
		return
	}
	now := a.cfg.Now()
	if !force && !us.poolAt.IsZero() && now.Sub(us.poolAt) < poolRefresh {
		return
	}
	us.poolAt = now
	us.poolSig.Set(pool.State())
}

// refreshPool reads the Key Pool's snapshot now.
func (a *App) refreshPool() { a.readPool(true) }

func (a *App) loadSpend(force bool) {
	us := &a.usage
	us.init(a)
	pool := a.keyPool()
	if pool == nil || us.spendBusySig.Peek() || !force && !us.spendAt.IsZero() && a.cfg.Now().Sub(us.spendAt) < spendRefresh {
		return
	}
	us.spendBusySig.Set(true)
	path := pool.UsageLog()
	log := a.requestLog()
	go func() {
		var logged llmusage.Logged
		if log != nil && log.Refresh() == nil {
			logged = log.StandardSpend
		}
		spend, ok := llmusage.ReadSpend(path, time.Now(), logged)
		a.post(func() {
			us.spendAt = a.cfg.Now()
			us.spendSig.Set(spendState{spend: spend, has: ok})
			us.spendBusySig.Set(false)
		})
	}()
}

// enterUsage forgets what the last visit read, so the tab opens on what is
// true now.
func (a *App) enterUsage() {
	us := &a.usage
	us.init(a)
	us.poolAt, us.spendAt, us.observe.at = time.Time{}, time.Time{}, time.Time{}
	us.errSig.Set("")
	us.addErrSig.Set("")
	a.refreshPool()
	a.refreshQuota()
}

// refreshQuota reads every key's quota from Factory now.
func (a *App) refreshQuota() {
	us := &a.usage
	us.init(a)
	pool := a.keyPool()
	if pool == nil || us.refreshingSig.Peek() {
		return
	}
	us.refreshingSig.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		pool.RefreshUsage(ctx)
		a.post(func() {
			us.refreshingSig.Set(false)
			a.refreshPool()
		})
	}()
}

// poolAct runs one of the tab's actions off the UI thread and keeps what it
// said.
func (a *App) poolAct(what string, fn func() error) {
	us := &a.usage
	us.init(a)
	us.actingSig.Set(what)
	us.errSig.Set("")
	go func() {
		err := fn()
		a.post(func() {
			us.actingSig.Set("")
			if err != nil {
				us.errSig.Set(err.Error())
			}
			a.refreshPool()
		})
	}()
}

// keyStates are the keys as the display math reads them.
func keyStates(st keypool.State) []keys.KeyState {
	out := make([]keys.KeyState, 0, len(st.Keys))
	for _, k := range st.Keys {
		out = append(out, k.State)
	}
	return out
}

func buildUsageModel(st keypool.State, spend *llmusage.Spend, now time.Time) usageModel {
	pool := keyStates(st)
	var m usageModel
	m.pools = llmusage.PoolSummaries(pool, now)
	m.runway = llmusage.BuildRunway(pool, spend, now)
	m.cycle = llmusage.BuildCycle(pool, spend, now)
	m.expiring = llmusage.BuildExpiring(pool, now, spend)
	for _, k := range st.Keys {
		m.cards = append(m.cards, usageCard{id: k.ID, masked: k.Masked, current: k.Current, view: llmusage.BuildKeyCard(k.State, now)})
		m.rows = append(m.rows, llmusage.BuildKeyRow(k.State, now))
		if llmusage.KeyDisplayOf(k.State, now).IsProblem() {
			m.problems++
		}
	}
	if checked := llmusage.UsageCheckedAt(pool); checked != nil {
		m.checked = L("Quota checked %s", llmusage.FormatRelative(*checked, now))
	}
	m.events = llmusage.EventRows(st.Events)
	m.warming = llmusage.BuildCacheWarming(st.CacheWarming, now)
	return m
}

func (a *App) usageModelMemo() *ui.Memo[usageModel] {
	us := &a.usage
	us.init(a)
	return ui.NewMemoFunc(func() usageModel {
		st := a.poolState()
		sp := us.spendSig.Get()
		_ = a.langSig.Get()
		var spend *llmusage.Spend
		if sp.has {
			v := sp.spend
			spend = &v
		}
		return buildUsageModel(st, spend, a.cfg.Now())
	}, nil)
}

type usageSection struct{ id, label string }

func usageSections() []usageSection {
	return []usageSection{
		{usageKeys, L("Keys and quota")},
		{usageWarming, L("Cache warming")},
		{usageObserve, L("Observability")},
		{usageEvents, L("Event log")},
	}
}

// usageTab is Settings → Usage, drawn as droid-proxy's window: the pages
// as segments with the actions beside them, the page, and the status bar.
func (a *App) usageTab() {
	u := a.usageLook()
	us := &a.usage
	us.init(a)

	c := ui.Current()
	c.Post(func() {
		a.enterUsage()
		a.loadSpend(false)
	})
	tick := kit.Clock(poolRefresh)
	ui.Watch(tick.Get, func(_, _ time.Time) {
		a.readPool(false)
		a.loadSpend(false)
	})

	modelMemo := a.usageModelMemo()

	ui.Themed(func() *ui.Theme { return u.Themed(c.Theme()) }).Style(
		s.Direction(s.Vertical), s.Grow(1), s.MinWidth(0), s.Height(s.Fill),
	).Children(func() {
		ui.Column().Role(ui.RoleGroup).Label(L("Usage")).Style(
			s.Grow(1), s.MinWidth(0), s.Height(s.Fill),
			s.Background(u.P.Bg), s.TextColor(u.P.Text), s.FontSize(u.Px(13)),
		).Children(func() {
			a.usageHeader(u)
			ui.Show(func() bool { return us.errSig.Get() != "" }, func() {
				ui.Row().Role(ui.RoleStatus).Style(s.NoShrink(true), s.Gap(u.Px(8)), s.Padding(0, u.Px(24), u.Px(6))).Children(func() {
					u.Icon(dashkit.IconWarning, 13, u.P.Danger)
					ui.Text(us.errSig).BaseStyle(u.TextStyle(12)).Selectable().Style(s.TextColor(u.P.Danger), s.Shrink(1))
				})
			})
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
				ui.DynamicOn(us.sectionSig.Get, func(sec string) {
					switch sec {
					case usageWarming:
						a.warmingPage(u, modelMemo)
					case usageObserve:
						a.observePage(u, a.poolState)
					case usageEvents:
						a.eventsPage(u, modelMemo)
					default:
						a.keysPage(u, modelMemo)
					}
				})
			})
			a.usageStatusBar(u)
		})
		a.addKeySheet(u)
	})
}

// usageHeader is the pages in the middle and the page's actions on the
// right.
func (a *App) usageHeader(u usageLook) {
	us := &a.usage
	ui.Row().DragWindow().Style(
		s.Height(u.Px(52)), s.NoShrink(true), s.Padding(0, u.Px(14)), s.Gap(u.Px(12)),
	).Children(func() {
		ui.Box().Style(s.Grow(1), s.Basis(0))
		sections := usageSections()
		labels := make([]string, len(sections))
		for i, sec := range sections {
			labels[i] = sec.label
		}
		secIdx := ui.NewSignal(max(0, slices.IndexFunc(sections, func(sec usageSection) bool { return sec.id == us.sectionSig.Peek() })))
		ui.Watch(func() int {
			cur := us.sectionSig.Get()
			return max(0, slices.IndexFunc(sections, func(sec usageSection) bool { return sec.id == cur }))
		}, func(idx, _ int) {
			secIdx.Set(idx)
		})
		u.Segmented(secIdx, labels, L("Usage pages"), "", false, func(idx int) {
			if idx >= 0 && idx < len(sections) && sections[idx].id != us.sectionSig.Peek() {
				us.sectionSig.Set(sections[idx].id)
			}
		})
		ui.Row().Style(s.Grow(1), s.Basis(0), s.Gap(2), s.Justify(s.End)).Children(func() {
			ui.Show(func() bool { return us.sectionSig.Get() == usageKeys }, func() {
				u.ToolButton(dashkit.IconPlus, L("Add key"), L("Add a Factory API key"), a.openAddKey)
			})
			u.ToolButton(dashkit.IconRefresh, L("Refresh"), L("Read the quota and the records again"), func() {
				a.refreshQuota()
				a.loadSpend(true)
				if us.sectionSig.Peek() == usageObserve {
					a.loadObservation(true)
				}
			}).Disabled(us.refreshingSig)
		})
	})
}

// page is a page's scrolling column, as wide as droid-proxy's window at
// most.
func (u usageLook) page(fn func()) {
	ui.ScrollView().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(
			s.Width(s.Fill), s.MaxWidth(u.Px(960)), s.AlignSelf(s.Center),
			s.Padding(u.Px(4), u.Px(20), u.Px(20)), s.Gap(u.Px(10)),
		).Children(fn)
	})
}

// tablePage is a page whose table grows to the room left.
func (u usageLook) tablePage(fn func()) {
	ui.Column().Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.MaxWidth(u.Px(960)), s.AlignSelf(s.Center),
		s.Padding(u.Px(4), u.Px(20), u.Px(16)), s.Gap(u.Px(10)),
	).Children(fn)
}

func (a *App) keysPage(u usageLook, modelMemo *ui.Memo[usageModel]) {
	u.page(func() {
		ui.Dynamic(func() {
			m := modelMemo.Get()
			u.runwaySection(m.runway)
			ui.Box().Style(s.Height(u.Px(6)))
			u.SectionHead(L("Quota"), m.checked, nil)
			u.poolCards(m.pools)
			u.cycleCard(m.cycle)
			if len(m.expiring.Urgent) > 0 {
				ui.Box().Style(s.Height(u.Px(6)))
				u.urgentExpiring(m.expiring)
			}
			ui.Box().Style(s.Height(u.Px(6)))
			u.expiring(m.expiring)
		})
		ui.Box().Style(s.Height(u.Px(6)))
		a.keyList(u, modelMemo)
	})
}

// runwaySection is today's spend, the last days' spend against the daily
// limit, and how long the pool lasts.
func (u usageLook) runwaySection(r llmusage.RunwayView) {
	p := u.P
	u.SectionHead(L("Today"), "", func() { u.Info(L("About the forecast"), r.Help, 12) })
	if !r.Available {
		u.Card().Style(s.Padding(u.Px(16))).Children(func() {
			u.Text(r.Empty, 12).Style(s.TextColor(p.Secondary))
		})
		return
	}
	u.MetricStrip(r.Metrics)
	u.Card().Style(s.Padding(u.Px(14), u.Px(16), u.Px(12)), s.Gap(u.Px(12))).Children(func() {
		ui.Row().Style(s.Gap(u.Px(8))).Children(func() {
			u.Text(L("Last %d days", llmusage.SpendChartDays), 12).Style(s.FontWeight(s.Semibold), s.TextColor(p.Secondary))
			ui.Spacer()
			ui.Row().Style(s.Gap(u.Px(6))).Children(func() {
				ui.Box().Style(s.Width(u.Px(14)), s.Height(u.Px(8))).Draw(func(pt *ui.Painter, rc ui.Rect) {
					y := rc.Y + rc.H/2
					pt.Line(rc.X, y, rc.X+5, y, 1, p.Secondary)
					pt.Line(rc.X+8, y, rc.X+13, y, 1, p.Secondary)
				})
				u.Text(r.Chart.LimitLabel, 11).Style(s.TextColor(p.Secondary), s.FontFeatures("tnum"))
			})
		})
		u.Chart(r.Chart, 96)
		u.Hairline()
		for i, l := range r.Lines {
			ui.Row().Key(i).Style(s.Gap(u.Px(8))).Children(func() {
				u.Text(l.Label, 12).Style(s.TextColor(p.Secondary), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1))
				ui.Spacer()
				u.Text(l.Note, 12).Tooltip(l.Note).Style(s.TextColor(p.Tertiary), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1))
				u.Text(l.Value, 12).Style(
					s.FontWeight(s.Semibold), s.TextColor(u.Tone(l.Tone)), s.FontFeatures("tnum"),
					s.NoWrap(true), s.NoShrink(true), s.MinWidth(u.Px(150)), s.TextAlign(s.End),
				)
			})
		}
	})
}

// poolCard is one pool: its name, how many keys it routes, then a row per
// window with what is left on average against an even pace (the tick), how
// far off that pace the keys under way are, and the soonest reset.
func (u usageLook) poolCard(pool llmusage.PoolSummaryView) {
	p := u.P
	pad := u.Px(14)
	ui.Column().Key(pool.Title).Role(ui.RoleGroup).Label(pool.Title).Style(
		s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(u.Px(10)), s.Padding(pad-2, pad, pad),
	).Children(func() {
		ui.Row().Style(s.Gap(u.Px(6))).Children(func() {
			u.Text(pool.Title, 13).Style(s.FontWeight(s.Semibold))
			ui.Spacer()
			u.Text(pool.Note, 11).Style(s.TextColor(p.Tertiary), s.FontFeatures("tnum"), s.SingleLine(true))
		})
		paced := false
		for _, w := range pool.Windows {
			paced = paced || w.HasPace
		}
		for _, w := range pool.Windows {
			ui.Row().Key(w.Label).Tooltip(w.Help).Style(s.Gap(u.Px(8))).Children(func() {
				u.Text(w.Label, 11).Style(s.TextColor(p.Secondary), s.Width(u.Px(36)), s.NoWrap(true))
				u.Meter(w.Bar.Value, w.Bar.Tone, 5, paceMark(w)).Label(w.Name).Style(s.MinWidth(u.Px(48)))
				u.Text(w.Percent, 12).Style(
					s.FontWeight(s.Semibold), s.TextColor(u.Tone(dashkit.PrimaryTone(w.PercentTone))),
					s.FontFeatures("tnum"), s.Width(u.Px(38)), s.TextAlign(s.End),
				)
				if paced {
					u.Text(w.Pace, 11).Style(s.TextColor(u.Tone(w.PaceTone)), s.FontFeatures("tnum"), s.Width(u.Px(64)), s.SingleLine(true))
				}
				// The reset gives way first: it is in the tooltip too.
				u.Text(w.Reset, 11).Style(
					s.TextColor(p.Tertiary), s.FontFeatures("tnum"),
					s.Width(u.Px(150)), s.Shrink(1), s.MinWidth(0), s.SingleLine(true),
				)
			})
		}
	})
}

// paceMark is where a pool row's meter draws its even-pace tick, or -1 for
// none.
func paceMark(w llmusage.PoolSummaryWindow) float64 {
	if !w.HasPace {
		return -1
	}
	return w.Even
}

// cycleCard is the Standard pool's live months until they reset: how far
// through them it is, the even pace to the resets, and whether the last
// days' spend should speed up or slow down.
func (u usageLook) cycleCard(v llmusage.CycleView) {
	if !v.Available {
		return
	}
	p := u.P
	u.Card().Role(ui.RoleGroup).Label(L("Before the monthly resets")).Tooltip(v.Help).Style(
		s.Padding(u.Px(12), u.Px(16)), s.Gap(u.Px(8)),
	).Children(func() {
		ui.Row().Style(s.Gap(u.Px(8))).Children(func() {
			u.Text(L("Before the monthly resets"), 12).Style(s.FontWeight(s.Semibold), s.TextColor(p.Secondary), s.NoWrap(true))
			u.Text(v.Stage, 11).Style(s.TextColor(p.Tertiary), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1))
			ui.Spacer()
			if v.Waiting != "" {
				u.Text(v.Waiting, 11).Style(s.TextColor(p.Tertiary), s.FontFeatures("tnum"), s.NoWrap(true))
			}
		})
		ui.Row().Style(s.Gap(u.Px(10))).Children(func() {
			u.Meter(v.Bar.Value, v.Bar.Tone, 5, v.Even).Label(L("Before the monthly resets"))
			u.Text(v.Target, 12).Style(s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.NoWrap(true))
		})
		if v.Verdict != "" {
			u.Text(v.Verdict, 12).Style(s.TextColor(u.Tone(v.Tone)), s.FontFeatures("tnum"))
		}
		if v.Advice != "" {
			u.Text(v.Advice, 12).Style(s.FontWeight(s.Medium), s.FontFeatures("tnum"))
		}
	})
}

// poolCards puts the pools side by side in one card.
func (u usageLook) poolCards(pools []llmusage.PoolSummaryView) {
	u.Card().Children(func() {
		ui.Row().Style(s.Align(s.Stretch)).Children(func() {
			for i, pool := range pools {
				if i > 0 {
					u.VHairline()
				}
				u.poolCard(pool)
			}
		})
	})
}

// urgentExpiring is the dedicated section for keys that already have
// guaranteed monthly loss or must start soon before weekly/5-hour caps cause
// loss: real start-by countdown, required spend before the next cutoff, and
// each remaining weekly/tail window's cap.
func (u usageLook) urgentExpiring(v llmusage.ExpiringView) {
	u.SectionHead(L("Start soon"), v.UrgentSummary, func() { u.Info(L("About early-use keys"), v.UrgentHelp, 12) })
	u.Card().Children(func() {
		for i, k := range v.Urgent {
			if i > 0 {
				u.Hairline()
			}
			u.urgentExpiringRow(k)
		}
	})
}

func (u usageLook) urgentExpiringRow(k llmusage.ExpiringUrgentView) {
	p := u.P
	ui.Column().Key(k.Index).Role(ui.RoleGroup).Label("#"+itoa(k.Index)).Tooltip(k.Help).Style(
		s.Padding(u.Px(12), u.Px(16)), s.Gap(u.Px(8)),
	).Children(func() {
		ui.Row().Style(s.Gap(u.Px(6))).Children(func() {
			u.Text("#"+itoa(k.Index), 12).Style(s.FontWeight(s.Semibold), s.FontFeatures("tnum"))
			if k.Active {
				ui.Row().Tooltip(L("Model requests use this key")).Style(s.Gap(u.Px(3))).Children(func() {
					u.Icon(dashkit.IconStar, 10, p.Warning)
					u.Text(L("Current"), 11).Style(s.FontWeight(s.Medium), s.TextColor(p.Warning))
				})
			}
			u.Text(k.Key, 11).Style(s.Font(u.K.Mono), s.TextColor(p.Secondary), s.SingleLine(true), s.Shrink(1))
			if k.Plan != "" {
				u.Badge(llmusage.Badge{Label: k.Plan, Tone: llmusage.ToneSecondary}, true)
			}
			ui.Spacer()
			u.Text(k.Percent, 11).Style(s.TextColor(p.Secondary), s.FontFeatures("tnum"), s.NoWrap(true))
			u.Text(k.Credits, 12).Style(s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.NoWrap(true))
			u.tokensInfo(k.Tokens)
			u.Text(k.MonthEnd, 11).Style(s.TextColor(p.Tertiary), s.FontFeatures("tnum"), s.NoWrap(true))
		})
		u.Meter(k.Bar.Value, k.Bar.Tone, 3, -1).Label(k.Percent)
		ui.Column().Style(s.Gap(u.Px(3))).Children(func() {
			ui.Row().Style(s.Gap(u.Px(7))).Children(func() {
				ui.Box().Style(s.Width(u.Px(6)), s.Height(u.Px(6)), s.Radius(999), s.Background(u.Tone(k.Tone)))
				u.Text(k.Headline, 12).Style(s.FontWeight(s.Semibold), s.TextColor(u.Tone(k.Tone)), s.FontFeatures("tnum"))
			})
			if k.Reason != "" {
				u.Text(k.Reason, 12).Style(s.TextColor(p.Secondary), s.FontFeatures("tnum"), s.Padding(0, 0, 0, u.Px(13)))
			}
		})
		if len(k.Breakdown) > 0 {
			ui.Row().Style(s.Padding(0, 0, 0, u.Px(13)), s.Gap(u.Px(6)), s.Align(s.Stretch)).Children(func() {
				for i, seg := range k.Breakdown {
					if i > 0 {
						u.Text("→", 11).Style(s.TextColor(p.Faint), s.AlignSelf(s.Center))
					}
					ui.Column().Key(i).Style(
						s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(2),
						s.Padding(u.Px(6), u.Px(9)), s.Radius(u.Px(6)), s.Background(p.Bg),
					).Children(func() {
						u.Text(seg.Label, 10).Style(s.TextColor(p.Secondary), s.FontFeatures("tnum"), s.SingleLine(true))
						u.Text(seg.Value, 11).Style(s.FontWeight(s.Semibold), s.TextColor(u.Tone(seg.Tone)), s.FontFeatures("tnum"), s.SingleLine(true))
					})
				}
			})
		}
	})
}

// expiring is the monthly quota each key has left before its month ends:
// key counts by urgency first, then one group per deadline with its keys
// as chips, the most left first.
func (u usageLook) expiring(v llmusage.ExpiringView) {
	p := u.P
	u.SectionHead(L("Expiring"), v.MonthlySummary, func() { u.Info(L("About expiring quota"), v.Help, 12) })
	u.Card().Style(s.Padding(u.Px(14), u.Px(16)), s.Gap(u.Px(14))).Children(func() {
		if len(v.Pools) == 0 {
			ui.Row().Style(s.Gap(u.Px(6))).Children(func() {
				u.Icon(dashkit.IconCheck, 13, p.Green)
				u.Text(v.Empty, 12).Style(s.TextColor(p.Secondary))
			})
			return
		}
		for i, pool := range v.Pools {
			if i > 0 {
				u.Hairline()
			}
			ui.Column().Key(pool.Title).Style(s.Gap(u.Px(12))).Children(func() {
				ui.Row().Style(s.Gap(u.Px(8)), s.Align(s.End)).Children(func() {
					u.Text(v.Credits, 20).Style(s.FontWeight(s.Semibold), s.LetterSpacing(-0.3), s.FontFeatures("tnum"))
					u.Text(L("credits expire"), 11).Style(s.TextColor(p.Tertiary), s.Padding(0, 0, u.Px(3)))
					if v.Loss != "" {
						u.Text(v.Loss, 11).Style(s.FontWeight(s.Medium), s.TextColor(p.Danger), s.FontFeatures("tnum"), s.Padding(0, 0, u.Px(3)))
					}
					ui.Spacer()
					ui.Column().Tooltip(pool.PaceHelp).Style(s.Align(s.End), s.Gap(2)).Children(func() {
						u.Text(pool.Pace, 12).Style(s.FontWeight(s.Medium), s.TextColor(u.Tone(dashkit.PrimaryTone(pool.PaceTone))), s.FontFeatures("tnum"))
						if pool.Recent != "" {
							u.Text(pool.Recent, 11).Style(s.TextColor(p.Tertiary), s.FontFeatures("tnum"))
						}
					})
				})
				ui.Row().Style(s.Gap(u.Px(8))).Children(func() {
					for _, b := range pool.Buckets {
						u.expiringBucket(b)
					}
				})
				for gi, g := range pool.Groups {
					u.expiringGroup(gi, g)
				}
			})
		}
	})
}

func (u usageLook) expiringBucket(b llmusage.ExpiringBucketView) {
	p := u.P
	ui.Column().Key(b.Label).Role(ui.RoleGroup).Label(b.Label).Style(
		s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(2),
		s.Padding(u.Px(9), u.Px(12)), s.Radius(u.Px(8)), s.Background(p.Bg),
	).Children(func() {
		u.Text(b.Label, 11).Style(s.TextColor(p.Secondary))
		u.Text(b.Value, 17).Style(s.FontWeight(s.Semibold), s.TextColor(u.Tone(b.Tone)), s.FontFeatures("tnum"))
		u.Text(b.Note, 10).Style(s.TextColor(p.Tertiary), s.FontFeatures("tnum"), s.SingleLine(true))
	})
}

// expiringGroup is one deadline: when, how many keys, then the keys.
func (u usageLook) expiringGroup(key int, g llmusage.ExpiringGroupView) {
	p := u.P
	ui.Column().Key(key).Style(s.Gap(u.Px(8))).Children(func() {
		ui.Row().Style(s.Gap(u.Px(8))).Children(func() {
			ui.Box().Style(s.Width(u.Px(6)), s.Height(u.Px(6)), s.Radius(999), s.Background(u.Tone(g.Tone)))
			u.Text(g.Countdown, 13).Style(
				s.FontWeight(s.Semibold),
				s.TextColor(u.Tone(dashkit.PrimaryTone(dashkit.QuietTone(g.Tone)))),
				s.FontFeatures("tnum"),
			)
			u.Text(g.At, 11).Style(s.TextColor(p.Tertiary), s.FontFeatures("tnum"))
			ui.Spacer()
			u.Text(g.Note, 11).Style(s.TextColor(p.Secondary), s.FontFeatures("tnum"))
		})
		ui.Box().Style(s.Columns(s.Repeat(6, s.Fr(1))), s.Gap(u.Px(6))).Children(func() {
			for _, k := range g.Keys {
				u.expiringChip(k)
			}
		})
	})
}

// expiringChip is one key: its number and what is left, a bar under them,
// then what needs attention.
func (u usageLook) expiringChip(k llmusage.ExpiringChipView) {
	p := u.P
	ui.Column().Key(k.Index).Tooltip(k.Help).Style(
		s.MinWidth(0), s.Gap(u.Px(6)), s.Padding(u.Px(7), u.Px(9)),
		s.Radius(u.Px(8)), s.Background(p.Bg),
	).Children(func() {
		ui.Row().Style(s.Gap(u.Px(4))).Children(func() {
			u.Text("#"+itoa(k.Index), 12).Style(s.FontWeight(s.Semibold), s.FontFeatures("tnum"))
			if k.Active {
				u.Icon(dashkit.IconStar, 9, p.Warning)
			}
			ui.Spacer()
			u.Text(k.Credits, 11).Style(s.TextColor(p.Secondary), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1))
			u.tokensInfo(k.Tokens)
		})
		u.Meter(k.Bar.Value, k.Bar.Tone, 3, -1).Label(k.Percent)
		if k.Note != "" {
			u.Text(k.Note, 10).Style(s.FontWeight(s.Medium), s.TextColor(u.Tone(k.NoteTone)), s.FontFeatures("tnum"), s.SingleLine(true))
		}
	})
}

// keyList is the pool's keys, with how the pool switches between them.
func (a *App) keyList(u usageLook, modelMemo *ui.Memo[usageModel]) {
	us := &a.usage
	p := u.P
	noteFn := func() string {
		m := modelMemo.Get()
		note := countL(len(m.cards), l10n.N("%d key"), l10n.N("%d keys"))
		if m.problems > 0 {
			note = L("%s · %d need attention", note, m.problems)
		}
		return note
	}
	allOpen := func() bool {
		cards := modelMemo.Get().cards
		if len(cards) == 0 {
			return false
		}
		for _, k := range cards {
			if !us.expanded.Has(k.id) {
				return false
			}
		}
		return true
	}
	toggleLabel := func() string {
		if allOpen() {
			return L("Collapse all")
		}
		return L("Expand all")
	}

	ui.Row().Style(s.Align(s.Center), s.Gap(u.Px(8)), s.Padding(u.Px(2), u.Px(4), 0)).Children(func() {
		u.Caps(L("Keys")).Role(ui.RoleHeading)
		ui.Text(noteFn).BaseStyle(u.TextStyle(11)).Style(
			s.TextColor(p.Tertiary), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1),
		)
		ui.Spacer()
		a.keyModePicker(u)
		ui.Show(func() bool { return len(modelMemo.Get().cards) > 0 }, func() {
			b := ui.ButtonBase().Label(toggleLabel).OnClick(func() {
				cards := modelMemo.Peek().cards
				open := !ui.Untrack(allOpen)
				for _, k := range cards {
					us.expanded.Set(k.id, open)
				}
			}).BaseStyle(
				s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
				s.NoShrink(true), s.Padding(u.Px(3), u.Px(6)), s.Radius(u.Px(6)),
			)
			u.Pressable(b)
			b.Children(func() {
				ui.Text(toggleLabel).BaseStyle(u.TextStyle(12)).Style(s.TextColor(p.Secondary))
			})
		})
	})

	cardIDs := ui.NewMemoFunc(func() []string {
		cards := modelMemo.Get().cards
		ids := make([]string, len(cards))
		for i, k := range cards {
			ids[i] = k.id
		}
		return ids
	}, slices.Equal)

	u.Card().Children(func() {
		ui.Show(func() bool { return len(cardIDs.Get()) > 0 }, func() {
			ui.For(cardIDs, func(id string) string { return id }, func(id string) {
				a.keyRow(u, modelMemo, id)
			})
		}, func() {
			u.Unavailable(dashkit.IconKey, L("The Key Pool has no key yet"), L("Model requests are sent with the keys you add here. Add a Factory API key to start."), nil)
		})
	})
}

// keyModePicker is whether the Key Pool moves droid off a key that runs
// out.
func (a *App) keyModePicker(u usageLook) {
	modeOf := func(m keypool.Mode) int {
		if m == keypool.Manual {
			return 1
		}
		return 0
	}
	modeIdx := ui.NewSignal(modeOf(a.usage.poolSig.Peek().Mode))
	ui.Watch(func() int {
		return modeOf(a.poolState().Mode)
	}, func(idx, _ int) {
		modeIdx.Set(idx)
	})
	u.Segmented(modeIdx, []string{L("Automatic"), L("Manual")}, L("Key switching"), "", false, func(idx int) {
		mode := keypool.Auto
		if idx == 1 {
			mode = keypool.Manual
		}
		if mode == a.usage.poolSig.Peek().Mode {
			return
		}
		pool := a.keyPool()
		if pool == nil {
			return
		}
		a.poolAct("mode", func() error { return pool.SetMode(mode) })
	}).Tooltip(func() string { return modeDescription(a.poolState().Mode) }).
		Disabled(func() bool { return a.usage.actingSig.Get() != "" })
}

func modeDescription(mode keypool.Mode) string {
	if mode == keypool.Manual {
		return L("Manual: Droi keeps the key you chose. When it runs out, the session shows the error.")
	}
	return L("Automatic: when a key runs out, Droi switches to the next one and the request is retried.")
}

type keyCardRow struct {
	card  usageCard
	index int
	ok    bool
}

// keyRow is one key. Collapsed, it is one line ending with the week and
// month left in each pool; a click shows every window and what can be done
// with the key.
func (a *App) keyRow(u usageLook, modelMemo *ui.Memo[usageModel], id string) {
	us := &a.usage
	p := u.P
	rowMemo := ui.NewMemoFunc(func() keyCardRow {
		for i, c := range modelMemo.Get().cards {
			if c.id == id {
				return keyCardRow{card: c, index: i, ok: true}
			}
		}
		return keyCardRow{}
	}, nil)
	open := func() bool { return us.expanded.Has(id) }
	tipFn := func() string {
		if open() {
			return ""
		}
		r := rowMemo.Get()
		if !r.ok {
			return ""
		}
		k := r.card.view
		var tip []string
		for _, part := range []string{k.PlanHelp, k.Cooldown, k.Checked} {
			if part != "" {
				tip = append(tip, part)
			}
		}
		return strings.Join(tip, "\n")
	}

	ui.Column().Key(id).Style(
		s.When(func() bool { return rowMemo.Get().index > 0 }, s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.Line)),
	).Children(func() {
		head := ui.ButtonBase().
			Label(func() string { return rowMemo.Get().card.view.Key }).
			Expanded(open).
			Tooltip(tipFn).
			OnClick(func() { us.expanded.Toggle(id) }).
			BaseStyle(
				s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start),
				s.Gap(u.Px(8)), s.Padding(u.Px(9), u.Px(16), u.Px(9), u.Px(12)),
			)
		u.Pressable(head)
		head.Children(func() {
			u.Icon(dashkit.IconChevron, 10, p.Tertiary).Style(s.When(open, s.Rotate(90)))
			ui.Dynamic(func() {
				r := rowMemo.Get()
				if !r.ok {
					return
				}
				k := r.card.view
				u.Text(itoa(k.Index), 11).Style(s.TextColor(p.Tertiary), s.FontFeatures("tnum"), s.Width(u.Px(18)), s.TextAlign(s.End))
				u.Text(k.Key, 12).Style(s.Font(u.K.Mono), s.SingleLine(true), s.Shrink(1))
				if k.Plan != "" {
					u.Badge(llmusage.Badge{Label: k.Plan, Tone: llmusage.ToneSecondary}, true)
				}
				if k.Active {
					ui.Row().Tooltip(L("Model requests use this key")).Style(s.Gap(u.Px(3))).Children(func() {
						u.Icon(dashkit.IconStar, 10, p.Warning)
						u.Text(L("Current"), 11).Style(s.FontWeight(s.Medium), s.TextColor(p.Warning))
					})
				}
				u.Badge(k.Badge, false)
				ui.Spacer()
				if open() {
					if k.Cooldown != "" {
						ui.Row().Style(s.Gap(u.Px(4))).Children(func() {
							u.Icon(dashkit.IconSnowflake, 11, p.Warning)
							u.Text(k.Cooldown, 11).Style(s.TextColor(p.Warning))
						})
					}
					if k.Checked != "" {
						u.Text(k.Checked, 11).Style(s.TextColor(p.Tertiary))
					}
					return
				}
				for _, pool := range k.Pools {
					u.collapsedPool(pool)
				}
			})
		})
		ui.Show(open, func() {
			ui.Column().Key("detail").Style(
				s.Gap(u.Px(12)), s.Padding(u.Px(2), u.Px(16), u.Px(14), u.Px(42)),
				s.Enter(s.Collapse(true)), s.Exit(s.Collapse(true)),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut}, Size: true}),
			).Children(func() {
				ui.Dynamic(func() {
					r := rowMemo.Get()
					if !r.ok {
						return
					}
					card := r.card
					ui.Row().Style(s.Gap(u.Px(28)), s.Align(s.Start)).Children(func() {
						for _, pool := range card.view.Pools {
							u.poolWindows(pool)
						}
					})
					ui.Row().Style(s.Gap(u.Px(8))).Children(func() {
						busy := func() bool { return us.actingSig.Get() != "" }
						if !card.current {
							u.PushButton(L("Use this key"), L("Use %s", card.masked), false, func() {
								pool := a.keyPool()
								if pool == nil {
									return
								}
								a.poolAct(card.id, func() error { return pool.Use(card.id) })
							}).Disabled(busy)
						}
						u.PushButton(L("Remove"), L("Remove %s", card.masked), false, func() {
							pool := a.keyPool()
							if pool == nil {
								return
							}
							a.poolAct(card.id, func() error { return pool.Remove(card.id) })
						}).Disabled(busy)
					})
				})
			})
		})
	})
}

// collapsedPool is a pool's week and month left on a collapsed key row.
func (u usageLook) collapsedPool(pool llmusage.PoolWindowsView) {
	p := u.P
	ui.Row().Key(pool.Title).Style(s.Gap(u.Px(6)), s.Padding(0, 0, 0, u.Px(10))).Children(func() {
		u.Text(pool.Title, 10).Style(s.FontWeight(s.Semibold), s.TextColor(p.Tertiary), s.Width(u.Px(52)), s.NoWrap(true))
		if !pool.HasLimits {
			u.Text(L("No data yet"), 11).Style(s.TextColor(p.Tertiary), s.Width(u.Px(118)), s.TextAlign(s.End))
			return
		}
		for _, w := range []llmusage.Window{llmusage.Weekly, llmusage.Monthly} {
			text, tone := "—", llmusage.ToneTertiary
			for _, row := range pool.Rows {
				if row.Label == w.Label() && row.Live {
					text, tone = row.Percent, dashkit.PrimaryTone(row.PercentTone)
				}
			}
			u.Text(w.Label(), 10).Style(s.TextColor(p.Tertiary))
			u.Text(text, 12).Style(s.TextColor(u.Tone(tone)), s.FontFeatures("tnum"), s.Width(u.Px(36)), s.TextAlign(s.End))
		}
	})
}

// poolWindows is a pool's windows in full: what is left against an even
// pace (the tick), in credits, and when it resets.
func (u usageLook) poolWindows(pool llmusage.PoolWindowsView) {
	p := u.P
	ui.Column().Key(pool.Title).Role(ui.RoleGroup).Label(pool.Title).Style(
		s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(u.Px(7)),
	).Children(func() {
		ui.Row().Children(func() {
			u.Text(pool.Title, 12).Style(s.FontWeight(s.Semibold), s.TextColor(p.Secondary))
			ui.Spacer()
			if pool.Available != "" {
				u.Text(pool.Available, 11).Tooltip(L("The lowest quota left across the windows. The Key Pool uses it to decide whether to use this key.")).
					Style(s.TextColor(u.Tone(pool.AvailableTone)))
			}
		})
		if !pool.HasLimits {
			u.Text(L("No quota data"), 11).Style(s.TextColor(p.Tertiary))
			return
		}
		for _, row := range pool.Rows {
			r := ui.Row().Key(row.Label).Style(s.Gap(u.Px(8)))
			if row.HasPace {
				r.Tooltip(L("The tick is where an even pace would be. %s", row.Pace))
			}
			r.Children(func() {
				u.Text(row.Label, 11).Style(s.TextColor(p.Secondary), s.Width(u.Px(36)), s.NoWrap(true))
				mark := -1.0
				if row.HasPace {
					mark = row.Even
				}
				u.Meter(row.Bar.Value, row.Bar.Tone, 5, mark).Label(row.Label).Style(s.MinWidth(u.Px(64)))
				u.Text(row.Percent, 11).Style(
					s.FontWeight(s.Medium), s.TextColor(u.Tone(dashkit.PrimaryTone(row.PercentTone))),
					s.FontFeatures("tnum"), s.Width(u.Px(36)), s.TextAlign(s.End),
				)
				ui.Row().Style(s.Width(u.Px(80)), s.Gap(u.Px(4))).Children(func() {
					if row.Credits == "" {
						return
					}
					u.Text(row.Credits, 11).Style(s.TextColor(p.Tertiary), s.FontFeatures("tnum"), s.SingleLine(true))
					ui.Spacer()
					u.tokensInfo(row.Tokens)
				})
				// The note gives way first when the column is narrower than
				// droid-proxy's window, which has no Settings sections beside it.
				u.Text(row.Note, 11).Style(
					s.TextColor(p.Tertiary), s.FontFeatures("tnum"),
					s.Width(u.Px(120)), s.Shrink(1), s.MinWidth(0), s.SingleLine(true),
				)
			})
		}
	})
}

func (a *App) warmingModeControl(u usageLook, modelMemo *ui.Memo[usageModel]) {
	initOpts := modelMemo.Peek().warming.Options
	labels := make([]string, len(initOpts))
	selected := 0
	for i, o := range initOpts {
		labels[i] = o.Label
		if o.Selected {
			selected = i
		}
	}
	modeIdx := ui.NewSignal(selected)
	ui.Watch(func() int {
		for i, o := range modelMemo.Get().warming.Options {
			if o.Selected {
				return i
			}
		}
		return 0
	}, func(idx, _ int) {
		modeIdx.Set(idx)
	})
	u.Segmented(modeIdx, labels, L("Cache warming mode"), "", true, func(idx int) {
		opts := modelMemo.Peek().warming.Options
		if idx < 0 || idx >= len(opts) || opts[idx].Selected {
			return
		}
		pool, mode := a.keyPool(), opts[idx].Value
		if pool == nil {
			return
		}
		a.poolAct("warming", func() error { return pool.SetCacheWarmingMode(mode) })
	}).Tooltip(func() string { return modelMemo.Get().warming.Help }).
		Disabled(func() bool { return a.usage.actingSig.Get() != "" })
}

func (a *App) warmingPage(u usageLook, modelMemo *ui.Memo[usageModel]) {
	p := u.P
	ui.Show(func() bool { return modelMemo.Get().warming.Available }, func() {
		u.page(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(u.Px(8)), s.Padding(u.Px(2), u.Px(4), 0)).Children(func() {
				u.Caps(L("Mode")).Role(ui.RoleHeading)
				ui.Text(func() string { return modelMemo.Get().warming.Summary }).BaseStyle(u.TextStyle(11)).Style(
					s.TextColor(p.Tertiary), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1),
				)
			})
			u.Card().Style(s.Padding(u.Px(12), u.Px(14)), s.Gap(u.Px(10))).Children(func() {
				a.warmingModeControl(u, modelMemo)
				ui.Text(func() string { return modelMemo.Get().warming.Help }).BaseStyle(u.TextStyle(12)).Style(s.TextColor(p.Secondary))
			})
			ui.Dynamic(func() {
				v := modelMemo.Get().warming
				u.MetricStrip(v.Metrics)
				ui.Box().Style(s.Height(u.Px(6)))
				u.SectionHead(L("Sessions"), v.SessionsNote, nil)
				if len(v.Sessions) == 0 {
					u.Card().Style(s.Padding(u.Px(16))).Children(func() {
						u.Text(v.EmptyText, 12).Style(s.TextColor(p.Secondary))
					})
					return
				}
				cols := []struct {
					title string
					width float32
					end   bool
				}{{L("Session"), 90, false}, {L("Model"), 0, false}, {L("Context"), 72, true}, {L("Renewed"), 56, true}, {L("Next check"), 96, true}, {L("Status"), 64, false}}
				cell := func(i int, text string, color s.Color) ui.Element {
					st := []s.Attr{s.TextColor(color), s.SingleLine(true)}
					if cols[i].width > 0 {
						st = append(st, s.Width(u.Px(cols[i].width)))
					} else {
						st = append(st, s.Grow(1), s.Basis(0))
					}
					if cols[i].end {
						st = append(st, s.TextAlign(s.End))
					}
					return u.Text(text, 12).Style(st...)
				}
				u.Card().Style(s.Padding(2, u.Px(16))).Children(func() {
					ui.Row().Style(s.Gap(u.Px(10)), s.Height(u.Px(32))).Children(func() {
						for i, col := range cols {
							cell(i, col.title, p.Tertiary).Style(s.FontWeight(s.Semibold), s.FontSize(u.Px(11)))
						}
					})
					for _, sess := range v.Sessions {
						u.Hairline()
						ui.Row().Key(sess.ID).Style(s.Gap(u.Px(10)), s.Height(u.Px(32))).Children(func() {
							cell(0, sess.Session, p.Text).Tooltip(sess.ID).Style(s.Font(u.K.Mono))
							cell(1, sess.Model, p.Text)
							cell(2, sess.Context, p.Text).Style(s.FontFeatures("tnum"))
							cell(3, sess.Refreshes, p.Text).Style(s.FontFeatures("tnum"))
							cell(4, sess.Next, p.Secondary).Style(s.FontFeatures("tnum"))
							cell(5, sess.State, u.Tone(sess.StateTone))
						})
					}
				})
			})
		})
	}, func() {
		u.Unavailable(dashkit.IconWaveform, L("Cache warming is not running"), L("Cache warming runs with the Key Pool, which starts once it has a key."), nil)
	})
}

func (a *App) requestsTable(u usageLook, rows func() []llmusage.RequestRowView, sel *ui.Signal[string]) ui.Element {
	p := u.P
	columns := []ui.TableColumn{
		{ID: "time", Title: L("Time"), Width: u.Px(126)},
		{ID: "model", Title: L("Model"), MinWidth: u.Px(112)},
		{ID: "status", Title: L("Status"), Width: u.Px(64)},
		{ID: "input", Title: L("Input"), Width: u.Px(70), Align: s.End},
		{ID: "cache", Title: L("Cache"), Width: u.Px(52), Align: s.End},
		{ID: "output", Title: L("Output"), Width: u.Px(60), Align: s.End},
		{ID: "credits", Title: L("Credits"), Width: u.Px(76), Align: s.End},
		{ID: "duration", Title: L("Time / first byte"), Width: u.Px(96), Align: s.End},
		{ID: "speed", Title: L("Output speed"), Width: u.Px(72), Align: s.End},
	}
	numeric := func(cell llmusage.Cell) {
		ui.Text(cell.Text).Tooltip(cell.Help).Style(
			s.TextColor(u.Tone(cell.Tone)), s.FontFeatures("tnum"), s.SingleLine(true),
		)
	}
	return u.Tables(func() {
		ui.Table(rows, func(r llmusage.RequestRowView) string { return r.ID }, columns, func(r llmusage.RequestRowView, col int) {
			switch col {
			case 0:
				ui.Text(r.Time).Tooltip(r.TimeHelp).Style(s.TextColor(p.Secondary), s.FontFeatures("tnum"), s.SingleLine(true))
			case 1:
				ui.Row().Style(s.Gap(u.Px(6))).Children(func() {
					u.Text(r.ProviderMark, 9).Tooltip(r.ProviderHelp).Style(
						s.FontWeight(s.Bold), s.TextColor(p.OnAccent), s.TextAlign(s.Center),
						s.Width(u.Px(20)), s.Height(u.Px(16)), s.FixedLineHeight(u.Px(16)),
						s.Radius(u.Px(4)), s.Background(providerColor(p, r.ProviderClass)), s.NoWrap(true),
					)
					u.Text(r.Model, 11).Tooltip(r.Model).Style(s.Font(u.K.Mono), s.SingleLine(true), s.Shrink(1))
					if r.Kind != "" {
						u.Text(r.Kind, 10).Style(s.TextColor(p.Tertiary), s.NoWrap(true))
					}
				})
			case 2:
				ui.Row().Tooltip(r.StatusHelp).Style(s.Gap(u.Px(4))).Children(func() {
					u.Badge(llmusage.Badge{Label: r.Status, Tone: r.StatusTone}, true).Style(s.FontWeight(s.Semibold))
					if r.Stream {
						u.Icon(dashkit.IconWaveform, 10, p.Tertiary).Label(L("Streamed response"))
					}
				})
			case 3:
				numeric(r.Input)
			case 4:
				numeric(r.Cache)
			case 5:
				numeric(r.Output)
			case 6:
				numeric(r.Credits)
			case 7:
				ui.Column().Tooltip(L("Top: the total time. Bottom: the time to the first byte, how long Factory took to start answering.")).
					Style(s.Align(s.End)).Children(func() {
					ui.Text(r.Duration).Style(s.TextColor(u.Tone(r.DurationTone)), s.FontFeatures("tnum"))
					if r.TTFB != "" {
						u.Text(r.TTFB, 10).Style(s.TextColor(p.Tertiary), s.FontFeatures("tnum"))
					}
				})
			case 8:
				numeric(r.TokensPerSec)
			}
		}).Select(sel).Label(L("Requests")).Style(s.Grow(1), s.MinHeight(0))
	}).Style(s.Direction(s.Vertical), s.Grow(1), s.MinHeight(0))
}

func (a *App) eventsPage(u usageLook, modelMemo *ui.Memo[usageModel]) {
	p := u.P
	eventsFn := func() []llmusage.EventRowView { return modelMemo.Get().events }
	u.tablePage(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(u.Px(8)), s.Padding(u.Px(2), u.Px(4), 0)).Children(func() {
			u.Caps(L("Events")).Role(ui.RoleHeading)
			ui.Text(func() string {
				return countL(len(eventsFn()), l10n.N("%d event"), l10n.N("%d events"))
			}).BaseStyle(u.TextStyle(11)).Style(
				s.TextColor(p.Tertiary), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1),
			)
		})
		u.Card().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Show(func() bool { return len(eventsFn()) > 0 }, func() {
				columns := []ui.TableColumn{
					{ID: "time", Title: L("Time"), Width: u.Px(80)},
					{ID: "kind", Title: L("Type"), Width: u.Px(200)},
					{ID: "key", Title: L("Key"), Width: u.Px(140)},
					{ID: "pool", Title: L("Pool"), Width: u.Px(70)},
					{ID: "model", Title: L("Model"), MinWidth: u.Px(100)},
					{ID: "status", Title: L("Status"), Width: u.Px(56)},
					{ID: "details", Title: L("Details"), MinWidth: u.Px(120)},
				}
				ui.Table(eventsFn, func(e llmusage.EventRowView) string { return e.ID }, columns, func(e llmusage.EventRowView, col int) {
					switch col {
					case 0:
						ui.Text(e.Time).Style(s.TextColor(p.Secondary), s.FontFeatures("tnum"))
					case 1:
						ui.Text(e.Name).Tooltip(e.Kind).Style(s.SingleLine(true))
					case 2:
						u.Text(e.Key, 11).Style(s.Font(u.K.Mono), s.TextColor(p.Secondary), s.SingleLine(true))
					case 3:
						ui.Text(e.Pool).Style(s.SingleLine(true))
					case 4:
						ui.Text(e.Model).Style(s.SingleLine(true))
					case 5:
						ui.Text(e.Status).Style(s.TextColor(u.Tone(e.StatusTone)), s.FontFeatures("tnum"))
					case 6:
						ui.Text(e.Detail).Tooltip(e.Detail).Style(s.TextColor(p.Secondary), s.SingleLine(true))
					}
				}).Label(L("Event log")).Style(s.Grow(1), s.MinHeight(0))
			}, func() {
				u.Unavailable(dashkit.IconList, L("No events yet"), L("Key switches, key cooldowns, and errors from Factory are logged here."), nil)
			})
		})
	})
}

// usageStatusBar is whether the Key Pool runs and with which key, and how
// the Key Pool switches keys.
func (a *App) usageStatusBar(u usageLook) {
	p := u.P
	type barStatus struct {
		kind uint8
		text string
		mode string
	}
	const (
		barEmpty uint8 = iota
		barRunning
		barStopped
	)
	statusMemo := ui.NewMemo(func() barStatus {
		st := a.poolState()
		_ = a.langSig.Get()
		out := barStatus{
			kind: barEmpty,
			text: L("The Key Pool starts once it has a key."),
			mode: L("Switches keys automatically"),
		}
		switch {
		case st.Running:
			current := "—"
			for _, k := range st.Keys {
				if k.Current {
					current = k.Masked
				}
			}
			out.kind, out.text = barRunning, L("Key Pool running · current key %s", current)
		case st.Err != "" && len(st.Keys) > 0:
			out.kind, out.text = barStopped, L("The Key Pool is not running: %s", st.Err)
		case len(st.Keys) > 0:
			out.kind, out.text = barStopped, L("The Key Pool is not running")
		}
		if st.Mode == keypool.Manual {
			out.mode = L("Keeps the key you chose")
		}
		return out
	})

	ui.Row().Role(ui.RoleStatus).Style(
		s.NoShrink(true), s.Gap(u.Px(8)), s.Padding(u.Px(7), u.Px(20)),
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.Line),
	).Children(func() {
		ui.DynamicOn(func() uint8 { return statusMemo.Get().kind }, func(kind uint8) {
			switch kind {
			case barRunning:
				u.Icon(dashkit.IconCheck, 13, u.Tone(llmusage.ToneGreen))
			case barStopped:
				u.Icon(dashkit.IconWarning, 13, u.Tone(llmusage.ToneDanger))
			default:
				u.Icon(dashkit.IconClock, 13, u.Tone(llmusage.ToneWarning))
			}
		})
		ui.Text(func() string { return statusMemo.Get().text }).BaseStyle(u.TextStyle(12)).Style(
			s.TextColor(p.Secondary), s.SingleLine(true), s.Shrink(1),
		)
		ui.Spacer()
		ui.Text(func() string { return statusMemo.Get().mode }).BaseStyle(u.TextStyle(12)).Style(
			s.TextColor(p.Tertiary), s.NoWrap(true),
		)
	})
}

func (a *App) openAddKey() {
	us := &a.usage
	us.init(a)
	us.addKeySig.Set("")
	us.addErrSig.Set("")
	us.addOpenSig.Set(true)
}

// submitAddKey checks the key with Factory's billing endpoint before it
// joins the pool, so a key that cannot serve is refused here and not in a
// session.
func (a *App) submitAddKey() {
	us := &a.usage
	us.init(a)
	key := strings.TrimSpace(us.addKeySig.Peek())
	pool := a.keyPool()
	if key == "" || us.addingSig.Peek() || pool == nil {
		return
	}
	us.addingSig.Set(true)
	us.addErrSig.Set("")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := a.cfg.Host.AddPoolKey(ctx, key)
		a.post(func() {
			us.addingSig.Set(false)
			if err != nil {
				us.addErrSig.Set(err.Error())
				return
			}
			us.addOpenSig.Set(false)
			us.addKeySig.Set("")
			a.refreshPool()
		})
	}()
}

func (a *App) addKeySheet(u usageLook) {
	us := &a.usage
	p := u.P
	// Escape and clicks outside close the sheet, unless a check is under way.
	ui.Watch(us.addOpenSig.Get, func(open, prev bool) {
		if !open && prev && us.addingSig.Peek() {
			us.addOpenSig.Set(true)
		}
	})
	ui.Dialog(us.addOpenSig, func(panel ui.Element) {
		panel.Label(L("Add key")).BaseStyle(
			s.Padding(u.Px(20)),
			theme.Surface(p.Card, p.Line, u.Px(12)),
			s.TextColor(p.Text),
		)
		ui.Column().Style(s.Width(u.Px(380)), s.Gap(u.Px(12))).Children(func() {
			ui.Column().Style(s.Gap(u.Px(4))).Children(func() {
				u.Text(L("Add key"), 14).Role(ui.RoleHeading).Style(s.FontWeight(s.Semibold))
				u.Text(L("Droi checks the key's quota with Factory first, then adds it to the Key Pool."), 12).Style(s.TextColor(p.Secondary))
			})
			ui.TextInput(us.addKeySig).Password(true).Placeholder("fk-…").OnSubmit(func() {
				if strings.TrimSpace(us.addKeySig.Peek()) != "" && !us.addingSig.Peek() {
					a.submitAddKey()
				}
			}).AutoFocus().Label(L("Factory API key to add")).Disabled(us.addingSig)
			ui.Show(func() bool { return us.addErrSig.Get() != "" }, func() {
				ui.Row().Role(ui.RoleStatus).Style(s.Gap(u.Px(4))).Children(func() {
					u.Icon(dashkit.IconWarning, 13, p.Danger)
					ui.Text(us.addErrSig).BaseStyle(u.TextStyle(12)).Style(s.TextColor(p.Danger), s.Shrink(1))
				})
			})
			empty := func() bool { return strings.TrimSpace(us.addKeySig.Get()) == "" }
			ui.Row().Style(s.Gap(u.Px(8))).Children(func() {
				ui.Show(us.addingSig, func() {
					ui.Spinner()
					u.Text(L("Checking the key's quota…"), 12).Style(s.TextColor(p.Secondary))
				})
				ui.Spacer()
				u.PushButton(L("Cancel"), "", false, func() {
					us.addOpenSig.Set(false)
				}).Disabled(us.addingSig)
				u.PushButton(L("Add key"), "", true, func() {
					a.submitAddKey()
				}).Disabled(func() bool { return empty() || us.addingSig.Get() })
			})
		})
	})
}

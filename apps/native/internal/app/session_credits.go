package app

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/internal/llmusage"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

type observedTurnCredits struct {
	own, children *float64
	// ownTokens and childTokens are the turn's, which say whether the
	// request log holds all of its calls.
	ownTokens, childTokens *protocol.TokenUsage
	at                     time.Time
	// took is how long the turn ran, 0 when the Daemon did not say.
	took time.Duration
}

// creditValue keeps a reported zero distinct from a missing field. Do not
// derive Session credits from its current model: it may have used others.
func creditValue(u *protocol.TokenUsage) *float64 {
	if u == nil || u.FactoryCredits == nil {
		return nil
	}
	n := *u.FactoryCredits
	if n < 0 || math.IsNaN(n) || math.IsInf(n, 0) {
		return nil
	}
	return &n
}

// covers says the log's calls are those behind u.
func covers(l llmusage.LoggedCredits, u *protocol.TokenUsage) bool {
	return u != nil && l.Covers(u.OutputTokens, u.CacheReadTokens, u.CacheCreationTokens)
}

// loggedCredits replace the Daemon's figures with the request log's when
// the log holds every call behind them: droid's factoryCredits miss what
// Factory bills (a Gemini call's cache reads counted twice, Anthropic's
// hour-long cache writes at the 5-minute price), while the log prices the
// tokens each response reported (TestLiveRequestLogCreditsMatchFactoryBilling).
// Each is kept as the difference from the Daemon's figure it was worked out
// against, so that the figures between two reads move with the Daemon's;
// nil keeps the Daemon's. They are worked out again at most every
// observeRefresh, in the background.
type loggedCredits struct {
	own, inclusive, turn, children *float64
	// turnAt is the turn the turn figures are for.
	turnAt time.Time
	// of is what they were worked out for, and changed when that changed:
	// they are read again only when it changes, and for a little while
	// after, as the proxy may write a call down after the Daemon reports it.
	of      loggedKey
	changed time.Time
	at      time.Time
	busy    bool
}

type loggedKey struct {
	own, inclusive float64
	turnAt         time.Time
}

// logSettles is how long after the Daemon's figures change the log is read
// again for calls the proxy had not written down yet.
const logSettles = 30 * time.Second

func (l loggedCredits) any() bool {
	return l.own != nil || l.inclusive != nil || l.turn != nil || l.children != nil
}

// subagentsOf are the Sessions id started, and theirs, as the list knows
// them.
func (a *App) subagentsOf(id string) map[string]bool {
	a.mu.Lock()
	byCaller := map[string][]string{}
	for _, x := range a.listed {
		if x.CallingSessionID != "" {
			byCaller[x.CallingSessionID] = append(byCaller[x.CallingSessionID], x.SessionID)
		}
	}
	a.mu.Unlock()
	out := map[string]bool{}
	next := []string{id}
	for len(next) > 0 {
		cur := next[len(next)-1]
		next = next[:len(next)-1]
		for _, ch := range byCaller[cur] {
			if !out[ch] && ch != id {
				out[ch] = true
				next = append(next, ch)
			}
		}
	}
	return out
}

// readLog works the request log's figures out again for those shown.
func (v *sessionView) readLog(u session.Usage, turn observedTurnCredits) {
	a := v.a
	l := &v.logged
	now := a.cfg.Now()
	key := loggedKey{turnAt: turn.at}
	if n := creditValue(u.Session); n != nil {
		key.own = *n
	}
	if n := creditValue(u.Inclusive); n != nil {
		key.inclusive = *n
	}
	if key != l.of {
		l.of, l.changed = key, now
	}
	if l.busy || !l.at.IsZero() && (now.Sub(l.at) < observeRefresh || l.at.After(l.changed.Add(logSettles))) {
		return
	}
	log := a.requestLog()
	if log == nil {
		return
	}
	if a.cfg.Host != nil {
		llmusage.UseDroidModels(a.cfg.Host.DroidModels())
	}
	l.busy = true
	own, inclusive := creditValue(u.Session), creditValue(u.Inclusive)
	id, kids := v.id, a.subagentsOf(v.id)
	go func() {
		_ = log.Refresh()
		self := map[string]bool{id: true}
		all := map[string]bool{id: true}
		for k := range kids {
			all[k] = true
		}
		diff := func(daemon *float64, tokens *protocol.TokenUsage, ids map[string]bool, from, to time.Time) *float64 {
			if daemon == nil {
				return nil
			}
			got := log.SessionCredits(ids, from, to)
			if !covers(got, tokens) {
				return nil
			}
			d := got.Credits - *daemon
			return &d
		}
		next := loggedCredits{own: diff(own, u.Session, self, time.Time{}, time.Time{}), inclusive: diff(inclusive, u.Inclusive, all, time.Time{}, time.Time{})}
		if turn.took > 0 {
			// The log times a call when it ends; the slack covers the clocks
			// of the Daemon's notification and the proxy's record.
			from, to := turn.at.Add(-turn.took-5*time.Second), turn.at.Add(5*time.Second)
			next.turn, next.turnAt = diff(turn.own, turn.ownTokens, self, from, to), turn.at
			next.children = diff(turn.children, turn.childTokens, kids, from, to)
		}
		a.post(func() {
			next.of, next.changed, next.at = v.logged.of, v.logged.changed, a.cfg.Now()
			v.logged = next
			v.loggedSig.Set(next)
		})
	}()
}

// moved is value moved by diff, nil kept nil.
func moved(value, diff *float64) *float64 {
	if value == nil || diff == nil {
		return value
	}
	n := max(*value+*diff, 0)
	return &n
}

type creditsSnapshot struct {
	own, inclusive     *float64
	turn               observedTurnCredits
	total, daemonTotal *float64
	logged             loggedCredits
	visible            bool
}

func sameOptFloat(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func sameCreditsSnapshot(a, b creditsSnapshot) bool {
	if !a.visible && !b.visible {
		return true
	}
	return a.visible == b.visible &&
		sameOptFloat(a.own, b.own) &&
		sameOptFloat(a.inclusive, b.inclusive) &&
		sameOptFloat(a.total, b.total) &&
		sameOptFloat(a.daemonTotal, b.daemonTotal) &&
		a.turn.at.Equal(b.turn.at) &&
		a.turn.took == b.turn.took &&
		sameOptFloat(a.turn.own, b.turn.own) &&
		sameOptFloat(a.turn.children, b.turn.children) &&
		a.logged.at.Equal(b.logged.at) &&
		a.logged.turnAt.Equal(b.logged.turnAt) &&
		sameOptFloat(a.logged.own, b.logged.own) &&
		sameOptFloat(a.logged.inclusive, b.logged.inclusive) &&
		sameOptFloat(a.logged.turn, b.logged.turn) &&
		sameOptFloat(a.logged.children, b.logged.children)
}

func (v *sessionView) creditsSnapshot() creditsSnapshot {
	_ = v.statsRevSig.Get()
	sess := v.Session()
	if sess == nil {
		return creditsSnapshot{}
	}
	u := sess.Usage()
	daemonOwn, daemonInc := creditValue(u.Session), creditValue(u.Inclusive)
	turn := v.turnCreditsSig.Get()
	logged := v.loggedSig.Get()
	own, inclusive := moved(daemonOwn, logged.own), moved(daemonInc, logged.inclusive)
	if logged.turnAt.Equal(turn.at) {
		turn.own, turn.children = moved(turn.own, logged.turn), moved(turn.children, logged.children)
	}
	total, daemonTotal := inclusive, daemonInc
	if total == nil {
		total, daemonTotal = own, daemonOwn
	}
	visible := total != nil || turn.own != nil || turn.children != nil
	return creditsSnapshot{
		own: own, inclusive: inclusive, turn: turn,
		total: total, daemonTotal: daemonTotal, logged: logged, visible: visible,
	}
}

// creditsMeter shows a Session's credits: the request log's, priced from
// what each response reported, when the log holds all of its calls, else the
// Daemon's counters. Its totals are lifetime Session figures, never
// substituted for a request or a filtered period in Usage.
func (v *sessionView) creditsMeter() {
	k, t := v.a.kit, v.a.kit.T

	// Refresh request-log credits whenever Daemon usage or last turn changes,
	// and briefly afterward while the proxy flushes recent calls.
	tick := kit.Clock(observeRefresh)
	type logTrigger struct {
		meta uint64
		turn time.Time
		tick time.Time
	}
	ui.Watch(func() logTrigger {
		return logTrigger{
			meta: v.statsRevSig.Get(),
			turn: v.turnCreditsSig.Get().at,
			tick: tick.Get(),
		}
	}, func(_, _ logTrigger) {
		sess := v.Session()
		if sess == nil {
			return
		}
		u := sess.Usage()
		turn := v.turnCreditsSig.Peek()
		if creditValue(u.Session) != nil || creditValue(u.Inclusive) != nil || turn.own != nil {
			v.readLog(u, turn)
		}
	})

	snap := ui.NewMemoFunc(v.creditsSnapshot, sameCreditsSnapshot)

	ui.Show(func() bool { return snap.Get().visible }, func() {
		label := func() string {
			if total := snap.Get().total; total != nil {
				return L("%s Credits", llmusage.FormatCredits(*total))
			}
			return L("Credits")
		}
		b := ui.ButtonBase().Label(L("Session credits")).Expanded(v.creditsOpenSig).
			OnClick(func() { v.creditsOpenSig.Set(!v.creditsOpenSig.Peek()) }).
			BaseStyle(
				s.Direction(s.Horizontal),
				s.Align(s.Center),
				s.Height(k.Px(24)),
				s.PaddingX(k.Px(6)),
				s.Radius(k.Px(6)),
				s.NoShrink(true),
				s.Cursor(s.CursorPointer),
				s.TextColor(t.MutedForeground),
				s.Hover(s.Background(t.Muted), s.TextColor(t.Foreground)),
			).
			Style(s.When(v.creditsOpenSig, s.Background(t.Muted), s.TextColor(t.Foreground)))
		b.Children(func() {
			kit.TextOf(k, label, 12, 16).Style(s.FontFeatures("tnum"), s.SingleLine(true))
		})
		ui.PopoverBase(b, v.creditsOpenSig, func(p ui.Element) {
			p.Role(ui.RoleDialog).Label(L("Session credits")).Style(
				s.Width(k.Px(300)),
				s.Padding(k.Px(10), k.Px(12)),
				theme.Surface(t.Popover, t.Border, k.Px(8)),
				s.TextColor(t.PopoverForeground),
				s.Shadow(s.BoxShadow{Y: k.Px(10), Blur: k.Px(15), Spread: -k.Px(3), Color: s.RGBA(0, 0, 0, 0.1)}),
			)
			ui.Dynamic(func() {
				cs := snap.Get()
				ui.Column().Style(s.Width(s.Fill), s.Gap(k.Px(6))).Children(func() {
					row := func(lbl string, value *float64) {
						if value == nil {
							return
						}
						ui.Row().Style(s.Width(s.Fill), s.Gap(k.Px(8))).Children(func() {
							k.Text(lbl, 13, 18).Style(s.SingleLine(true), s.Grow(1), s.MinWidth(0))
							k.Text(groupDigits(*value), 13, 18).Style(s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
						})
					}
					row(L("This Session"), cs.own)
					row(L("Including subagents"), cs.inclusive)
					row(L("Last observed turn"), cs.turn.own)
					row(L("Subagents in that turn"), cs.turn.children)
					if cs.turn.own != nil || cs.turn.children != nil {
						k.Text(L("Turn observed %s", cs.turn.at.Local().Format("2006-01-02 15:04:05")), 12, 16).Style(s.TextColor(t.MutedForeground))
					}
					muted := func(msg string) { k.Text(msg, 12, 16).Style(s.TextColor(t.MutedForeground)) }
					if cs.logged.any() {
						muted(L("Priced from the request log: the tokens each response reported, at droid's prices, as Factory bills them."))
						if cs.total != nil && cs.daemonTotal != nil && math.Abs(*cs.total-*cs.daemonTotal) > 0.01*max(*cs.total, 1) {
							muted(L("droid reports %s, which misses how Factory bills some calls.", groupDigits(*cs.daemonTotal)))
						}
					} else {
						muted(L("Reported by the Daemon."))
						muted(L("Already counted at each model's multiplier and promotion, as the quota counts them."))
					}
					muted(L("Session totals cover its full history. Usage shows separate request estimates."))
				})
			})
		}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: k.Px(6)})
	})
}

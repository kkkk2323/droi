package app

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/internal/loops"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
)

// loopCommand is `/loop <interval> <prompt>`, `/loop <prompt> every
// <interval>` or `/loop stop`, which the composer runs itself.
var loopCommand = regexp.MustCompile(`^/loop(?:\s+([\s\S]*))?$`)

// loopsState is the Daemon's loops, as daemon.list_crons and
// daemon.cron.state_changed tell them. byID and kept are guarded by App.mu;
// sig is the main-thread reactive mirror updated via App.post.
type loopsState struct {
	byID map[string]loops.Loop
	// kept are the Sessions loaded without the Daemon's inactivity timeout
	// for their loops: a loop fires only while its Session has a worker,
	// and the Daemon closes an idle one after 30 minutes.
	kept map[string]bool
	// gen increments across Daemon connections so stale readLoops / keepWorker
	// callbacks never clobber a newer connection's state.
	gen uint64
	// inFlight and queued serialize DisableInactivityTimeout RPCs per session.
	inFlight map[string]uint64
	queued   map[string]bool

	sigOnce sync.Once
	sig     *ui.Signal[map[string]loops.Loop]
}

func (a *App) loopsSig() *ui.Signal[map[string]loops.Loop] {
	a.loops.sigOnce.Do(func() {
		a.mu.Lock()
		snap := maps.Clone(a.loops.byID)
		a.mu.Unlock()
		a.loops.sig = ui.NewSignalFunc(snap, nil)
	})
	return a.loops.sig
}

func (a *App) publishLoops() {
	a.post(func() {
		a.mu.Lock()
		snap := maps.Clone(a.loops.byID)
		a.mu.Unlock()
		a.loopsSig().Set(snap)
	})
}

func sameLoop(a, b loops.Loop) bool {
	return a.ID == b.ID &&
		a.SessionID == b.SessionID &&
		a.Prompt == b.Prompt &&
		a.Expression == b.Expression &&
		a.Status == b.Status &&
		a.NextRunAt.Equal(b.NextRunAt) &&
		a.LastError == b.LastError &&
		a.CreatedAt == b.CreatedAt
}

// readLoops reads every loop once connected, and keeps the worker of each
// Session with one that runs or waits to run. Loading a Session also
// resumes the loops the Daemon held when it started, or when the worker
// was closed. A Session kept before whose loops ended while the window was
// not connected gets the timeout back.
func (a *App) readLoops() {
	a.mu.Lock()
	if a.loops.gen == 0 {
		a.loops.gen = 1
	}
	gen := a.loops.gen
	a.mu.Unlock()
	cl, err := a.ctl.Client()
	if err != nil {
		return
	}
	res, err := cl.ListCrons(a.ctx, protocol.ListCronsParams{})
	if err != nil {
		return
	}
	byID := map[string]loops.Loop{}
	for _, r := range res.Crons {
		if l, ok := loops.FromRecord(r); ok {
			byID[l.ID] = l
		}
	}
	a.mu.Lock()
	if gen != a.loops.gen {
		a.mu.Unlock()
		return
	}
	sessions := map[string]bool{}
	for _, l := range a.loops.byID {
		sessions[l.SessionID] = true
	}
	for _, l := range byID {
		sessions[l.SessionID] = true
	}
	a.loops.byID = byID
	// A new connection may be to a new Daemon, which has no worker yet.
	wasKept := a.loops.kept
	a.loops.kept = nil
	a.mu.Unlock()
	a.keepWorkers(sessions)
	if !a.following() {
		a.mu.Lock()
		if gen == a.loops.gen {
			for id := range wasKept {
				if !a.loops.kept[id] {
					a.enqueueKeepWorkerLocked(id, false)
				}
			}
		}
		a.mu.Unlock()
	}
	a.publishLoops()
}

// loopsChanged takes a daemon.cron.state_changed.
func (a *App) loopsChanged(raw json.RawMessage) {
	var p protocol.CronStateChangedParams
	if jsonUnmarshal(raw, &p) != nil {
		return
	}
	sessions := map[string]bool{}
	a.mu.Lock()
	if a.loops.byID == nil {
		a.loops.byID = map[string]loops.Loop{}
	}
	for _, id := range p.CronIDs {
		if l, ok := a.loops.byID[id]; ok {
			sessions[l.SessionID] = true
		}
		if p.Reason == protocol.CronStateChangedParamsReasonDeleted {
			delete(a.loops.byID, id)
		}
	}
	a.mu.Unlock()
	if p.Reason == protocol.CronStateChangedParamsReasonDeleted {
		a.publishLoops()
	} else {
		for id := range a.takeRecords(p.Crons...) {
			sessions[id] = true
		}
	}
	a.keepWorkers(sessions)
}

// takeRecords puts records in place of the loops of their ids, and returns
// the Sessions they are of.
func (a *App) takeRecords(records ...protocol.CronRecord) map[string]bool {
	sessions := map[string]bool{}
	a.mu.Lock()
	if a.loops.byID == nil {
		a.loops.byID = map[string]loops.Loop{}
	}
	for _, r := range records {
		if l, ok := loops.FromRecord(r); ok {
			a.loops.byID[l.ID] = l
			sessions[l.SessionID] = true
			continue
		}
		var head struct {
			ID string `json:"id"`
		}
		if jsonUnmarshal(r.Raw, &head) == nil {
			if l, ok := a.loops.byID[head.ID]; ok {
				sessions[l.SessionID] = true
				delete(a.loops.byID, head.ID)
			}
		}
	}
	a.mu.Unlock()
	a.publishLoops()
	return sessions
}

// keepWorkers loads each of sessions that has a loop to run without the
// Daemon's inactivity timeout, again when one of its loops is held, and
// with it once none is left to run, so that its worker can close again.
// Another computer's Daemon outlives this window, which would then never
// give the timeout back: there a Session with a held loop is only loaded,
// which resumes it, as droid keeps the timeout for a remote Session.
func (a *App) keepWorkers(sessions map[string]bool) {
	remote := a.following()
	a.mu.Lock()
	defer a.mu.Unlock()
	for id := range sessions {
		live, held := false, false
		for _, l := range a.loops.byID {
			if l.SessionID == id {
				live = live || l.Live()
				held = held || l.Status == protocol.CronStatusHeld
			}
		}
		keep := live && !remote
		kept := a.loops.kept[id]
		switch {
		case keep && (!kept || held):
			if a.loops.kept == nil {
				a.loops.kept = map[string]bool{}
			}
			a.loops.kept[id] = true
		case !keep && kept:
			delete(a.loops.kept, id)
		case remote && held:
		default:
			continue
		}
		a.enqueueKeepWorkerLocked(id, keep)
	}
}

func (a *App) enqueueKeepWorkerLocked(id string, keep bool) {
	if a.loops.gen == 0 {
		a.loops.gen = 1
	}
	if a.loops.inFlight == nil {
		a.loops.inFlight = map[string]uint64{}
	}
	if a.loops.queued == nil {
		a.loops.queued = map[string]bool{}
	}
	gen := a.loops.gen
	if a.loops.inFlight[id] == gen {
		a.loops.queued[id] = keep
		return
	}
	a.loops.inFlight[id] = gen
	delete(a.loops.queued, id)
	go a.runKeepWorker(id, keep, gen)
}

func (a *App) runKeepWorker(id string, keep bool, gen uint64) {
	for {
		limit := int64(LoadedMessageLimit)
		_, err := a.ctl.LoadSession(a.ctx, protocol.LoadSessionParams{SessionID: id, MessageLimit: &limit, DisableInactivityTimeout: &keep})
		a.mu.Lock()
		if gen != a.loops.gen {
			if a.loops.inFlight[id] == gen {
				delete(a.loops.inFlight, id)
			}
			a.mu.Unlock()
			return
		}
		next, hasNext := a.loops.queued[id]
		if hasNext {
			delete(a.loops.queued, id)
			keep = next
			a.mu.Unlock()
			continue
		}
		if err != nil && keep {
			delete(a.loops.kept, id)
		}
		delete(a.loops.inFlight, id)
		a.mu.Unlock()
		return
	}
}

// loopsForSession are the loops of Session id, as they were made. Reactive.
func (a *App) loopsForSession(id string) []loops.Loop {
	byID := a.loopsSig().Get()
	var out []loops.Loop
	for _, l := range byID {
		if l.SessionID == id {
			out = append(out, l)
		}
	}
	loops.Sort(out)
	return out
}

// loopsForSessionNow is the non-tracking snapshot of Session id's loops for
// handlers and background work.
func (a *App) loopsForSessionNow(id string) []loops.Loop {
	a.mu.Lock()
	var out []loops.Loop
	for _, l := range a.loops.byID {
		if l.SessionID == id {
			out = append(out, l)
		}
	}
	a.mu.Unlock()
	loops.Sort(out)
	return out
}

// loopErr is what the composer says of a `/loop` it cannot run.
func loopErr(err error) string {
	switch {
	case errors.Is(err, loops.ErrTooShort):
		return L("A loop can run at most once a minute.")
	case errors.Is(err, loops.ErrTooLong):
		return L("A loop has to run at least once a day.")
	case errors.Is(err, loops.ErrUneven):
		return L("A loop runs every 1, 2, 3, 4, 5, 6, 10, 12, 15, 20 or 30 minutes, or every 1, 2, 3, 4, 6, 8, 12 or 24 hours.")
	}
	return L("Include an interval, e.g. /loop 10m check the build or /loop check the build every 2h.")
}

// loop runs `/loop args`, true once it started: a loop of this Session, or
// `stop`, which deletes them.
func (v *sessionView) loop(sess *session.Session, args string) bool {
	a := v.a
	cmd, err := loops.ParseCommand(args)
	if err != nil {
		v.SetErr(loopErr(err))
		return false
	}
	if cmd.Stop {
		ls := a.loopsForSessionNow(v.id)
		if len(ls) == 0 {
			v.SetErr(L("This session has no loops."))
			return false
		}
		v.SetErr("")
		for _, l := range ls {
			go v.deleteLoop(l)
		}
		return true
	}
	cwd := sess.Cwd()
	if cwd == "" {
		a.mu.Lock()
		if sum := findSummary(a.listed, v.id); sum != nil {
			cwd = sum.Cwd
		}
		a.mu.Unlock()
	}
	prompt := cmd.Prompt
	if prompt == "" {
		prompt = loops.BuiltInPrompt
		// Another computer's files are not on this one.
		if !a.following() {
			home, _ := os.UserHomeDir()
			prompt = loops.DefaultPrompt(cwd, home)
		}
	}
	v.SetErr("")
	yes := true
	params, err := protocol.NewDaemonCreateCronRequestParams(protocol.DaemonCreateCronRequestParamsSessionPrompt{
		Kind:           protocol.DaemonCreateCronRequestParamsKindSessionPrompt,
		Source:         protocol.CronSourceLoopCommand,
		Schedule:       protocol.DaemonCreateCronRequestParamsSessionPromptSchedule{Expression: loops.Cron(cmd.Interval, a.cfg.Now()), Recurring: true},
		RunImmediately: &yes,
		RunPolicy:      &protocol.DaemonCreateCronRequestParamsSessionPromptRunPolicy{WhenSessionInactive: "hold"},
		Scope:          protocol.CronCreateSessionScope{Type: "session", SessionID: v.id, SessionCwd: cwd},
		Payload:        protocol.SameSessionPromptPayload{Type: "prompt", Prompt: prompt, Target: protocol.SameSessionPromptPayloadTarget{Type: "same_session"}},
	})
	if err != nil {
		v.SetErr(err.Error())
		return false
	}
	go func() {
		cl, err := a.ctl.Client()
		var res *protocol.CreateCronResult
		if err == nil {
			res, err = cl.CreateCron(a.ctx, params)
		}
		if err != nil {
			v.Fail(err)
			return
		}
		a.keepWorkers(a.takeRecords(res.Cron))
	}()
	return true
}

// pauseLoop pauses a loop, or lets a paused one run again.
func (v *sessionView) pauseLoop(l loops.Loop, pause bool) {
	a := v.a
	status := protocol.UserUpdatableCronStatusActive
	if pause {
		status = protocol.UserUpdatableCronStatusPaused
	}
	cl, err := a.ctl.Client()
	var res *protocol.UpdateCronResult
	if err == nil {
		res, err = cl.UpdateCron(a.ctx, protocol.UpdateCronParams{CronID: l.ID, Status: status})
	}
	if err != nil {
		v.Fail(err)
		return
	}
	if res.Cron != nil {
		a.keepWorkers(a.takeRecords(*res.Cron))
	}
}

func (v *sessionView) deleteLoop(l loops.Loop) {
	a := v.a
	cl, err := a.ctl.Client()
	if err == nil {
		_, err = cl.DeleteCron(a.ctx, protocol.DeleteCronParams{CronID: l.ID, SessionID: l.SessionID})
	}
	if err != nil {
		v.Fail(err)
		return
	}
	a.mu.Lock()
	delete(a.loops.byID, l.ID)
	a.mu.Unlock()
	a.keepWorkers(map[string]bool{l.SessionID: true})
	a.publishLoops()
}

// loopCadence is how often a loop runs.
func loopCadence(expression string) string {
	d, hour, minute, ok := loops.Interval(expression)
	switch {
	case !ok:
		return L("On a custom schedule")
	case d == 24*time.Hour:
		at := time.Date(2000, 1, 1, hour, minute, 0, 0, time.UTC).Local()
		return L("Daily at %s", at.Format("15:04"))
	case d == time.Hour:
		return L("Every hour")
	case d%time.Hour == 0:
		return L("Every %d hours", int(d/time.Hour))
	case d == time.Minute:
		return L("Every minute")
	}
	return L("Every %d minutes", int(d/time.Minute))
}

// loopStatus is where a loop is: its next run, or why it does not run.
func loopStatus(l loops.Loop, now time.Time) string {
	switch l.Status {
	case protocol.CronStatusRunning:
		return L("Running")
	case protocol.CronStatusPaused:
		return L("Paused")
	case protocol.CronStatusHeld:
		return L("Waiting for the session")
	case protocol.CronStatusError:
		return L("Failed")
	}
	if l.NextRunAt.After(now) {
		return L("Next at %s", l.NextRunAt.Local().Format("15:04"))
	}
	return ""
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i]) + "…"
	}
	return s
}

// loopList is the Session's loops, in the shelf: up to two as a list, more
// folded behind the first.
func (v *sessionView) loopList() {
	a := v.a
	k, t := a.kit, a.kit.T
	ls := ui.NewMemoFunc(func() []loops.Loop {
		return a.loopsForSession(v.id)
	}, func(x, y []loops.Loop) bool {
		return slices.EqualFunc(x, y, sameLoop)
	})
	info := func(cur *ui.Memo[loops.Loop]) {
		kit.TextOf(k, func() string {
			l := cur.Get()
			text := loopCadence(l.Expression)
			if st := loopStatus(l, a.now()); st != "" {
				text += " · " + st
			}
			return text
		}, 11, 16.5).Tooltip(func() string {
			l := cur.Get()
			if l.Status == protocol.CronStatusError {
				return l.LastError
			}
			return ""
		}).Style(
			s.TextColor(func() s.Color {
				if cur.Get().Status == protocol.CronStatusError {
					return t.DestructiveForeground
				}
				return t.MutedForeground
			}),
			s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
		)
	}
	list := func() {
		ui.Column().Role(ui.RoleList).Label(L("Loops")).Children(func() {
			ui.For(ls, func(l loops.Loop) string { return l.ID }, func(initial loops.Loop) {
				id := initial.ID
				cur := ui.NewMemoFunc(func() loops.Loop {
					if latest, ok := a.loopsSig().Get()[id]; ok {
						return latest
					}
					return initial
				}, sameLoop)
				paused := ui.NewMemo(func() bool { return cur.Get().Status == protocol.CronStatusPaused })
				ui.Row().Key(id).Style(
					s.Height(k.Px(30)), s.Gap(k.Px(8)),
					s.Padding(0, k.Px(6), 0, k.Px(12)), s.Align(s.Center),
				).Children(func() {
					k.Icon("repeat", 12, t.MutedForeground)
					kit.TextOf(k, func() string { return firstLine(cur.Get().Prompt) }, 12.5, 18.75).
						Tooltip(func() string { return cur.Get().Prompt }).
						Selectable().
						Style(s.TextColor(t.Foreground), s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0))
					info(cur)
					ui.Show(paused, func() {
						k.IconButton("play", L("Resume loop"), 24).OnClick(func() {
							go v.pauseLoop(cur.Peek(), false)
						})
					}, func() {
						k.IconButton("pause", L("Pause loop"), 24).OnClick(func() {
							go v.pauseLoop(cur.Peek(), true)
						})
					})
					k.IconButton("x", L("Delete loop"), 24).OnClick(func() {
						go v.deleteLoop(cur.Peek())
					})
				})
			})
		})
	}
	many := ui.NewMemo(func() bool { return len(ls.Get()) > 2 })
	ui.Column().Style(s.PaddingY(k.Px(4))).Children(func() {
		ui.Show(many, func() {
			open := v.Flag("loops", false)
			p := ui.CollapsibleBase(open)
			p.Trigger.Label(func() string { return L("Loops, %d", len(ls.Get())) }).Style(
				s.Direction(s.Horizontal), s.Align(s.Center),
				s.Width(s.Fill), s.Height(k.Px(30)), s.Gap(k.Px(8)),
				s.Padding(0, k.Px(6), 0, k.Px(12)), s.Cursor(s.CursorPointer),
			).Children(func() {
				k.Icon("repeat", 12, t.MutedForeground)
				ui.Show(open, func() {
					k.Text(L("Loops"), 12.5, 18.75).Style(s.TextColor(t.MutedForeground), s.Grow(1))
				}, func() {
					kit.TextOf(k, func() string {
						if cur := ls.Get(); len(cur) > 0 {
							return firstLine(cur[0].Prompt)
						}
						return ""
					}, 12.5, 18.75).Style(s.TextColor(t.Foreground), s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0))
				})
				kit.TextOf(k, func() string { return L("%d loops", len(ls.Get())) }, 11, 16.5).Style(
					s.TextColor(t.MutedForeground), s.FontFeatures("tnum"), s.NoShrink(true),
				)
				ui.Box().Style(
					s.Width(k.Px(24)), s.Height(k.Px(24)),
					s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				).Children(func() {
					k.Icon("chevron-down", 12, t.MutedForeground).Style(
						s.Rotate(func() float32 {
							if open.Get() {
								return 180
							}
							return 0
						}),
						ui.Animate(&ui.Transition{
							Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut},
							Pose:      true,
						}),
					)
				})
			})
			p.Panel(func(_ ui.Element) { list() })
		}, list)
	})
}

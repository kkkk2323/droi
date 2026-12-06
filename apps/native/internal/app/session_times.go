package app

import (
	"errors"
	"maps"
	"time"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
)

// timesState is the Session Times the window follows through its Gateway
// (ADR 0032). Guarded by App.mu.
type timesState struct {
	// ok: the Gateway keeps them. One of an older Droi keeps none, and the
	// window then dates Sessions as the Daemon does and keeps its own
	// unread marks.
	ok    bool
	times map[string]sessions.Times
	// viewed are the Sessions this window showed, at when, ahead of the
	// Gateway's answer that has them.
	viewed map[string]int64
}

// timesSnapshot is the immutable snapshot pushed from mu-guarded timesState
// onto App.timesSig on the main thread.
type timesSnapshot struct {
	ok     bool
	times  map[string]sessions.Times
	viewed map[string]int64
}

// timesView is the derived merged Session Times map read by UI memos.
type timesView struct {
	times map[string]sessions.Times
	ok    bool
}

// timesRetry is the wait before asking a Gateway that did not answer again.
const timesRetry = 2 * time.Second

// followTimes keeps the window's Session Times up to date until the App
// closes: every Session's first, then each change as the Gateway has it.
func (a *App) followTimes() {
	gw := a.cfg.Gateway
	var rev uint64
	var times map[string]sessions.Times
	for !a.closed() {
		snap, err := gw.SessionTimes(a.ctx, rev)
		if errors.Is(err, gateway.ErrNotFound) {
			return
		}
		if err != nil {
			select {
			case <-a.ctx.Done():
				return
			case <-time.After(timesRetry):
			}
			continue
		}
		changed := snap.Full || len(snap.Sessions) > 0
		times, rev = snap.Apply(times), snap.Rev
		a.mu.Lock()
		first := !a.times.ok
		a.times.ok = true
		if changed || first {
			a.times.times = times
			a.timesVer++
		}
		a.mu.Unlock()
		if changed || first {
			a.scheduleSync()
		}
	}
}

func (a *App) computeSessionTimes() timesView {
	snap := a.timesSig.Get()
	if len(snap.viewed) == 0 {
		return timesView{times: snap.times, ok: snap.ok}
	}
	merged := maps.Clone(snap.times)
	if merged == nil {
		merged = map[string]sessions.Times{}
	}
	for id, at := range snap.viewed {
		t := merged[id]
		if at > t.ViewedAt {
			t.ViewedAt = at
			merged[id] = t
		}
	}
	return timesView{times: merged, ok: snap.ok}
}

// sessionTimes returns the merged Session Times reactively, and whether the
// Gateway keeps them. Callers must not mutate the returned map.
func (a *App) sessionTimes() (map[string]sessions.Times, bool) {
	v := a.timesMemo.Get()
	return v.times, v.ok
}

// viewed tells the Gateway that the Session is on screen, which reads it
// on every Client; the window reads it at once.
func (a *App) viewed(id string) {
	if id == "" {
		return
	}
	a.mu.Lock()
	if a.times.viewed == nil {
		a.times.viewed = map[string]int64{}
	}
	a.times.viewed[id] = a.cfg.Now().UnixMilli()
	a.timesVer++
	snap := timesSnapshot{
		ok:     a.times.ok,
		times:  maps.Clone(a.times.times),
		viewed: maps.Clone(a.times.viewed),
	}
	a.syncedTimesVer = a.timesVer
	a.mu.Unlock()
	a.timesSig.Set(snap)
	if gw := a.cfg.Gateway; gw != nil {
		go func() { _ = gw.SessionViewed(a.ctx, id) }()
	}
}

func (a *App) computeUnreadSessions() map[string]bool {
	tv := a.timesMemo.Get()
	r := a.routeSig.Get()
	if !tv.ok {
		local := a.unreadSig.Get()
		if r.Name == "session" && local[r.SessionID] {
			out := maps.Clone(local)
			delete(out, r.SessionID)
			return out
		}
		return local
	}
	unread := map[string]bool{}
	for id, t := range tv.times {
		if t.Unread() {
			unread[id] = true
		}
	}
	if r.Name == "session" {
		delete(unread, r.SessionID)
	}
	return unread
}

// unreadSessions are the Sessions with a result nobody has seen: by the
// Session Times when the Gateway keeps them, else by this window's marks.
// The Session on screen is never one: the end of its turn can reach the
// Session Times before this window notes it seen. Callers must not change the map.
func (a *App) unreadSessions() map[string]bool {
	return a.unreadMemo.Get()
}

package app

import (
	"testing"
	"time"

	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/internal/loops"
)

func TestSessionTimesClientClockAheadNeverSuppressesFutureUnread(t *testing.T) {
	h := newHarness(t, fakedaemon.Scenario{
		Sessions: []fakedaemon.SessionSpec{{Title: "Main"}},
	}, "dark")
	id := h.d.Sessions[0].SessionID

	// Host turn ends at Host time T.
	h.times.Working(id)
	h.times.Ended(id)
	hostEnded := h.times.Snapshot().Sessions[id].EndedAt

	// Client clock is 1 hour ahead of Host clock.
	h.a.cfg.Now = func() time.Time { return time.UnixMilli(hostEnded + 3600_000) }
	h.until("session times received", func() bool {
		times, ok, _ := h.a.sessionTimes()
		return ok && times[id].EndedAt == hostEnded
	})

	// Viewing marks current turn read without pinning client wall clock ahead of Host.
	h.a.viewed(id)
	if h.a.unreadSessions()[id] {
		t.Fatal("viewed session still marked unread")
	}

	// Later, Host finishes a new turn at Host clock (still far behind Client clock).
	time.Sleep(5 * time.Millisecond)
	h.times.Working(id)
	h.times.Ended(id)
	newEnded := h.times.Snapshot().Sessions[id].EndedAt
	if newEnded <= hostEnded {
		t.Fatalf("host EndedAt did not advance: %d <= %d", newEnded, hostEnded)
	}
	h.until("new turn becomes unread despite client clock skew", func() bool {
		return h.a.unreadSessions()[id]
	})
}

func TestLoopKeepWorkerSerializesRapidToggle(t *testing.T) {
	h := newHarness(t, fakedaemon.Scenario{
		Sessions: []fakedaemon.SessionSpec{{Title: "LoopSession"}},
	}, "dark")
	id := h.d.Sessions[0].SessionID

	h.a.mu.Lock()
	h.a.loops.gen = 1
	h.a.loops.byID = map[string]loops.Loop{
		"c1": {ID: "c1", SessionID: id, Status: protocol.CronStatusActive},
	}
	h.a.mu.Unlock()

	h.a.keepWorkers(map[string]bool{id: true})

	// Pause immediately before the first RPC finishes.
	h.a.mu.Lock()
	h.a.loops.byID["c1"] = loops.Loop{ID: "c1", SessionID: id, Status: protocol.CronStatusPaused}
	h.a.mu.Unlock()
	h.a.keepWorkers(map[string]bool{id: true})

	h.until("queued keepWorker finishes cleanly", func() bool {
		h.a.mu.Lock()
		defer h.a.mu.Unlock()
		return h.a.loops.inFlight[id] == 0 && !h.a.loops.kept[id]
	})
}

func TestViewBusyIncludesRailJumpingAndRejectsConcurrentCompact(t *testing.T) {
	h := newHarness(t, fakedaemon.Scenario{
		Sessions: []fakedaemon.SessionSpec{{Title: "Main"}},
	}, "dark")
	id := h.d.Sessions[0].SessionID
	sv := h.a.view(id)

	sv.SetRailBusy(true)
	if !sv.Busy() {
		t.Fatal("View.Busy() should be true while TurnRail loadUntil is active")
	}
	sv.SetRailBusy(false)
	if sv.Busy() {
		t.Fatal("View.Busy() stayed true after SetRailBusy(false)")
	}

	// Synchronous /compact guard rejects concurrent /compact.
	sv.SetCompacting(true)
	if sv.send(nil, "/compact again", nil, "") {
		t.Fatal("concurrent /compact was not rejected")
	}
	sv.SetCompacting(false)
}

func TestDraftSessionRecoversAfterDisconnectBeforeFirstLoaded(t *testing.T) {
	dir := t.TempDir()
	h := newHarness(t, fakedaemon.Scenario{
		Sessions:         []fakedaemon.SessionSpec{{Title: "Main", Cwd: dir}},
		ValidDirectories: []string{dir},
	}, "dark")
	h.a.Go(Route{Name: "new", Workspace: dir})
	h.frame()
	h.until("draft id assigned", func() bool {
		h.a.newPage.mu.Lock()
		defer h.a.newPage.mu.Unlock()
		return h.a.newPage.draft != nil && h.a.newPage.draft.id != ""
	})
	h.a.newPage.mu.Lock()
	firstID := h.a.newPage.draft.id
	h.a.newPage.draft.loaded = false
	h.a.newPage.mu.Unlock()

	// Simulate reconnect generation bump without frame ever having seen Loaded=true.
	h.a.mu.Lock()
	h.a.loops.gen++
	h.a.mu.Unlock()
	h.frame()

	h.until("dead unloaded draft replaced", func() bool {
		h.a.newPage.mu.Lock()
		defer h.a.newPage.mu.Unlock()
		return h.a.newPage.draft != nil && h.a.newPage.draft.id != "" && h.a.newPage.draft.id != firstID
	})
}

func TestStartSessionDoesNotHijackAfterLeavingNewPage(t *testing.T) {
	h := newHarness(t, fakedaemon.Scenario{
		Sessions: []fakedaemon.SessionSpec{{Title: "Existing"}},
	}, "dark")
	existing := h.d.Sessions[0].SessionID
	h.a.Go(Route{Name: "new", Scratch: true})
	h.frame()

	h.a.newPage.mu.Lock()
	h.a.newPage.creating = true
	visitGen := h.a.newPage.visitGen
	h.a.newPage.mu.Unlock()

	// User navigates to an existing session before startSession finishes.
	h.a.Go(Route{Name: "session", SessionID: existing})
	h.a.startSession(visitGen, scratchPick, protocol.InitializeSessionParams{}, "hello", nil)
	h.frame()

	if got := h.a.Route(); got.Name != "session" || got.SessionID != existing {
		t.Fatalf("stale startSession hijacked route to %+v", got)
	}
}

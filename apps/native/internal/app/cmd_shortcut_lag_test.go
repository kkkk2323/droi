package app

import (
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
)

const (
	// cmdHoldAllocBudget is far below one numberedSessions() grouping pass over
	// the long history (~19 MB), so a row calling it per Cmd press fails here.
	cmdHoldAllocBudget = 1 << 20
	// cmdInteractionAllocBudget allows one list regroup (~18 MB, ~63 MB under
	// -race) on hover, but not one numberedSessions() per row (~175 MB+).
	cmdInteractionAllocBudget = 128 << 20
	cmdScrollAllocBudget      = 4 << 20
)

type cmdLagStats struct {
	Made, Measured, Arranged, Shaped, Painted, Reused, Moved, Bindings, Restyled, Layers int
}

func cmdLagDiff(a, b ui.Stats) cmdLagStats {
	return cmdLagStats{
		Made: b.Made - a.Made, Measured: b.Measured - a.Measured, Arranged: b.Arranged - a.Arranged,
		Shaped: b.Shaped - a.Shaped, Painted: b.Painted - a.Painted, Reused: b.Reused - a.Reused,
		Moved: b.Moved - a.Moved, Bindings: b.Bindings - a.Bindings, Restyled: b.Restyled - a.Restyled,
		Layers: b.Layers - a.Layers,
	}
}

func cmdLagAlloc(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func cmdLagLongHistory(t *testing.T, height float32) *harness {
	t.Helper()
	sc, store := longHistory(4379, 372)
	h := newHarnessWith(t, sc, "", func(cfg *Config) { cfg.Prefs = store })
	if height != refH {
		h.tt.Resize(refW, height)
	}
	h.until("the list", func() bool { return h.hasText("Task 0") })
	h.until("all listed", func() bool { return len(h.a.allListed()) >= 4751 })
	for range 5 {
		h.tt.Frame()
	}
	return h
}

func cmdLagCheckShortcuts(t *testing.T, h *harness) {
	t.Helper()
	ids := h.a.numberedSessions()
	if len(ids) > 9 {
		t.Fatalf("numberedSessions returned %d ids, want at most 9", len(ids))
	}
	want := make(map[string]int, len(ids))
	for i, id := range ids {
		want[id] = i + 1
		if got := h.a.sessionShortcutIndex(id); got != i+1 {
			t.Fatalf("sessionShortcutIndex(%q) = %d, want %d", id, got, i+1)
		}
	}
	for _, sum := range h.a.allListed() {
		got := h.a.sessionShortcutIndex(sum.SessionID)
		if wantIdx, ok := want[sum.SessionID]; ok {
			if got != wantIdx {
				t.Fatalf("sessionShortcutIndex(%q) = %d, want %d", sum.SessionID, got, wantIdx)
			}
		} else if got != 0 {
			t.Fatalf("sessionShortcutIndex(%q) = %d, want 0 (not among the first 9)", sum.SessionID, got)
		}
	}
}

func TestHoldingCmdOverALongHistoryStaysCheap(t *testing.T) {
	h := cmdLagLongHistory(t, 1200)
	cmdLagCheckShortcuts(t, h)
	if h.hasText(shortcut(sessionCommand(1))) {
		t.Fatal("shortcuts shown without Cmd held")
	}

	st := h.tt.Stats()
	allocDown := cmdLagAlloc(func() { h.tt.HoldModifiers(ui.Cmd) })
	dDown := cmdLagDiff(st, h.tt.Stats())
	if allocDown > cmdHoldAllocBudget {
		t.Errorf("holding Cmd allocated %d KB, want <= %d KB", allocDown>>10, cmdHoldAllocBudget>>10)
	}
	if dDown.Made != 0 {
		t.Errorf("holding Cmd made %d nodes, want 0", dDown.Made)
	}
	if dDown.Bindings > 18 {
		t.Errorf("holding Cmd ran %d bindings, want <= 18 (9 rows x 2)", dDown.Bindings)
	}
	if !h.hasText(shortcut(sessionCommand(1))) {
		t.Fatal("no shortcut 1 shown with Cmd held")
	}

	// While Cmd is held, hovering the sidebar list or a clock tick may regroup
	// once, but never recompute numberedSessions() per row.
	outPt, listPt := ui.Point{X: 900, Y: 900}, ui.Point{X: 100, Y: 400}
	h.tt.MoveTo(outPt)
	st = h.tt.Stats()
	allocHover := cmdLagAlloc(func() { h.tt.MoveTo(listPt) })
	dHover := cmdLagDiff(st, h.tt.Stats())
	if allocHover > cmdInteractionAllocBudget {
		t.Errorf("hover with Cmd held allocated %d KB, want <= %d KB", allocHover>>10, cmdInteractionAllocBudget>>10)
	}
	if dHover.Bindings > 18 {
		t.Errorf("hover with Cmd held ran %d bindings, want <= 18", dHover.Bindings)
	}

	st = h.tt.Stats()
	allocTick := cmdLagAlloc(func() {
		h.a.syncClock()
		h.tt.Frame()
	})
	dTick := cmdLagDiff(st, h.tt.Stats())
	if allocTick > cmdHoldAllocBudget {
		t.Errorf("clock tick with Cmd held allocated %d KB, want <= %d KB", allocTick>>10, cmdHoldAllocBudget>>10)
	}
	if dTick.Made != 0 {
		t.Errorf("clock tick with Cmd held made %d nodes, want 0", dTick.Made)
	}

	h.tt.Scroll(listPt, 0, -100000)
	h.tt.Scroll(listPt, 0, -100000)
	st = h.tt.Stats()
	allocScroll := cmdLagAlloc(func() { h.tt.Scroll(listPt, 0, 600) })
	dScroll := cmdLagDiff(st, h.tt.Stats())
	if allocScroll > cmdScrollAllocBudget {
		t.Errorf("scroll with Cmd held allocated %d KB, want <= %d KB", allocScroll>>10, cmdScrollAllocBudget>>10)
	}
	if dScroll.Made == 0 {
		t.Fatal("scroll did not mount any rows; test would not exercise the path")
	}

	st = h.tt.Stats()
	allocUp := cmdLagAlloc(func() { h.tt.HoldModifiers(0) })
	dUp := cmdLagDiff(st, h.tt.Stats())
	if allocUp > cmdHoldAllocBudget {
		t.Errorf("releasing Cmd allocated %d KB, want <= %d KB", allocUp>>10, cmdHoldAllocBudget>>10)
	}
	if dUp.Made != 0 {
		t.Errorf("releasing Cmd made %d nodes, want 0", dUp.Made)
	}
	if dUp.Bindings > 18 {
		t.Errorf("releasing Cmd ran %d bindings, want <= 18", dUp.Bindings)
	}
	h.assertClean()

	t.Run("time view", func(t *testing.T) {
		sc, store := longHistory(200, 0)
		prefs.SessionView.Set(store, "time")
		h := newHarnessWith(t, sc, "", func(cfg *Config) { cfg.Prefs = store })
		h.until("the list", func() bool { return h.hasText("Task 0") })
		h.until("all listed", func() bool { return len(h.a.allListed()) >= 200 })
		for range 5 {
			h.tt.Frame()
		}
		cmdLagCheckShortcuts(t, h)
		st := h.tt.Stats()
		alloc := cmdLagAlloc(func() { h.tt.HoldModifiers(ui.Cmd) })
		d := cmdLagDiff(st, h.tt.Stats())
		if alloc > cmdHoldAllocBudget {
			t.Errorf("holding Cmd in time view allocated %d KB, want <= %d KB", alloc>>10, cmdHoldAllocBudget>>10)
		}
		if d.Bindings > 18 {
			t.Errorf("holding Cmd in time view ran %d bindings, want <= 18", d.Bindings)
		}
		if !h.hasText(shortcut(sessionCommand(1))) {
			t.Fatal("no shortcut 1 shown in time view with Cmd held")
		}
		h.tt.HoldModifiers(0)
		h.assertClean()
	})
}

func cmdLagWorkstreamHistory(t *testing.T, sessionsN, wsN int) *harness {
	t.Helper()
	sc, store := longHistory(sessionsN, 0)
	at := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	var wsList []gateway.Workstream
	for i := range wsN {
		id := fmt.Sprintf("ws-%d", i)
		sc.Sessions[i].Extra["tags"] = []map[string]any{workstreamTag(id, sessions.WorkstreamOrchestrator, "")}
		wsList = append(wsList, gateway.Workstream{
			ID: id, Title: fmt.Sprintf("Workstream %d", i), Workspace: fmt.Sprintf("/Users/dev/project-%d", i),
			OrchestratorID: historyID(i), CreatedAt: at,
		})
	}
	h := workstreamsHarnessOf(t, sc, &fakeWorkstreams{list: wsList}, func(cfg *Config) { cfg.Prefs = store })
	h.tt.Resize(refW, 1000)
	h.until("the list", func() bool { return h.hasText("Task 0") })
	h.until("all listed", func() bool { return len(h.a.allListed()) >= sessionsN })
	for range 10 {
		h.frame()
	}
	return h
}

func TestHoldingCmdWithWorkstreamsStaysCheap(t *testing.T) {
	h := cmdLagWorkstreamHistory(t, 4379, 8)
	cmdLagCheckShortcuts(t, h)

	st := h.tt.Stats()
	allocDown := cmdLagAlloc(func() { h.tt.HoldModifiers(ui.Cmd) })
	dDown := cmdLagDiff(st, h.tt.Stats())
	if allocDown > cmdHoldAllocBudget {
		t.Errorf("holding Cmd with workstreams allocated %d KB, want <= %d KB", allocDown>>10, cmdHoldAllocBudget>>10)
	}
	if dDown.Made != 0 {
		t.Errorf("holding Cmd with workstreams made %d nodes, want 0", dDown.Made)
	}
	if dDown.Bindings > 18 {
		t.Errorf("holding Cmd with workstreams ran %d bindings, want <= 18", dDown.Bindings)
	}
	if !h.hasText(shortcut(sessionCommand(1))) {
		t.Fatal("no shortcut 1 shown with Cmd held")
	}

	st = h.tt.Stats()
	allocUp := cmdLagAlloc(func() { h.tt.HoldModifiers(0) })
	dUp := cmdLagDiff(st, h.tt.Stats())
	if allocUp > cmdHoldAllocBudget {
		t.Errorf("releasing Cmd with workstreams allocated %d KB, want <= %d KB", allocUp>>10, cmdHoldAllocBudget>>10)
	}
	if dUp.Made != 0 {
		t.Errorf("releasing Cmd with workstreams made %d nodes, want 0", dUp.Made)
	}
	if dUp.Bindings > 18 {
		t.Errorf("releasing Cmd with workstreams ran %d bindings, want <= 18", dUp.Bindings)
	}

	// Without Cmd, hovering the sidebar list must not recompute shortcuts per
	// Workstream row.
	outPt, listPt := ui.Point{X: 900, Y: 900}, ui.Point{X: 100, Y: 400}
	h.tt.MoveTo(outPt)
	st = h.tt.Stats()
	allocHover := cmdLagAlloc(func() { h.tt.MoveTo(listPt) })
	dHover := cmdLagDiff(st, h.tt.Stats())
	if allocHover > cmdInteractionAllocBudget {
		t.Errorf("hover without Cmd allocated %d KB, want <= %d KB", allocHover>>10, cmdInteractionAllocBudget>>10)
	}
	if dHover.Bindings > 8 {
		t.Errorf("hover without Cmd ran %d bindings, want <= 8", dHover.Bindings)
	}
	h.assertClean()
}

func cmdLagSend(t *testing.T, cmdEnter bool) (bindings int, keyAlloc, pressAlloc uint64, requests int) {
	t.Helper()
	sc, store := longHistory(4379, 372)
	h := newHarnessWith(t, sc, "", func(cfg *Config) { cfg.Prefs = store })
	h.tt.Resize(refW, 1000)
	h.until("the list", func() bool { return h.hasText("Task 0") })
	h.until("all listed", func() bool { return len(h.a.allListed()) >= 4751 })
	h.openSession("Task 0")
	h.focusComposer()
	h.typeInto("hello")
	before := h.count(protocol.MethodAddUserMessage)
	if cmdEnter {
		pressAlloc = cmdLagAlloc(func() { h.tt.HoldModifiers(ui.Cmd) })
		st := h.tt.Stats()
		keyAlloc = cmdLagAlloc(func() { h.tt.Key(ui.Cmd, ui.KeyEnter) })
		bindings = cmdLagDiff(st, h.tt.Stats()).Bindings
		h.tt.HoldModifiers(0)
	} else {
		st := h.tt.Stats()
		keyAlloc = cmdLagAlloc(func() { h.tt.Key(0, ui.KeyEnter) })
		bindings = cmdLagDiff(st, h.tt.Stats()).Bindings
	}
	h.until("the sent message", func() bool { return h.count(protocol.MethodAddUserMessage) > before })
	requests = h.count(protocol.MethodAddUserMessage) - before
	h.assertClean()
	return bindings, keyAlloc, pressAlloc, requests
}

func TestCmdEnterSendOverALongHistoryStaysCheap(t *testing.T) {
	enterBindings, enterAlloc, _, enterReqs := cmdLagSend(t, false)
	cmdBindings, cmdAlloc, cmdPressAlloc, cmdReqs := cmdLagSend(t, true)
	if enterReqs != 1 || cmdReqs != 1 {
		t.Fatalf("requests: Enter %d, Cmd+Enter %d; want 1 each", enterReqs, cmdReqs)
	}
	if cmdPressAlloc > cmdHoldAllocBudget {
		t.Errorf("holding Cmd before Cmd+Enter allocated %d KB, want <= %d KB", cmdPressAlloc>>10, cmdHoldAllocBudget>>10)
	}
	// Shared macOS runners add a few megabytes and one or two binding
	// dispatches of scheduling noise to one key frame; both allowances stay
	// far below a per-row shortcut recomputation.
	if cmdAlloc > enterAlloc+8<<20 {
		t.Errorf("Cmd+Enter key frame allocated %d KB, Enter allocated %d KB; want Cmd+Enter within 8 MB of Enter",
			cmdAlloc>>10, enterAlloc>>10)
	}
	if cmdBindings > enterBindings+12 {
		t.Errorf("Cmd+Enter key frame ran %d bindings, Enter ran %d; want within 12", cmdBindings, enterBindings)
	}
}

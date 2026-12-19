package app

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/internal/alerts"
)

func accessNamedRole(tt *ui.Tester, role ui.AccessRole, name string) (ui.AccessInfo, bool) {
	for _, a := range tt.AccessAll() {
		if a.Role == role && a.Name == name {
			return a, true
		}
	}
	return ui.AccessInfo{}, false
}

func accessWithPrefix(tt *ui.Tester, role ui.AccessRole, prefix string) (ui.AccessInfo, bool) {
	for _, a := range tt.AccessAll() {
		if a.Role == role && strings.HasPrefix(a.Name, prefix) && !a.Disabled {
			return a, true
		}
	}
	return ui.AccessInfo{}, false
}

func unreadMarks(tt *ui.Tester) int {
	n := 0
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleImage && a.Name == "Unread" {
			n++
		}
	}
	return n
}

func automationUnreadDescription(tt *ui.Tester) string {
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleButton && a.Name == "Automations" {
			return a.Description
		}
	}
	return ""
}

func waitTimesBaseline(t *testing.T, h *harness) {
	t.Helper()
	h.until("Session Times baseline", func() bool {
		h.a.mu.Lock()
		defer h.a.mu.Unlock()
		return h.a.times.ok
	})
}

// An automation run that ends in the background marks the Automations
// sidebar row, its row in the list, and its Run record, and opening the run
// clears all three marks.
func TestUnreadAutomationRunShowsOnSidebarListAndRunRow(t *testing.T) {
	h := automationsHarness(t, newFakeAutomations(t), nil)
	waitTimesBaseline(t, h)
	if got := automationUnreadDescription(h.tt); got != "" {
		t.Fatalf("unread automation run before any run ended: %q", got)
	}
	if got := unreadMarks(h.tt); got != 0 {
		t.Fatalf("unread marks before any run ended: %d", got)
	}

	h.times.Working("run-1")
	h.times.Ended("run-1")
	h.until("the sidebar unread mark", func() bool {
		return automationUnreadDescription(h.tt) == "1 unread automation run"
	})

	h.openAutomations()
	if got := unreadMarks(h.tt); got != 1 {
		t.Fatalf("Automations list unread dots = %d, want 1; texts %q", got, h.tt.Texts())
	}
	if got := automationUnreadDescription(h.tt); got != "1 unread automation run" {
		t.Errorf("the sidebar unread description on the Automations list = %q", got)
	}

	h.click("Daily review")
	h.until("the runs", func() bool { return h.hasText("Interrupted") })
	if got := unreadMarks(h.tt); got != 1 {
		t.Fatalf("Run record unread dots = %d, want 1; texts %q", got, h.tt.Texts())
	}
	row, ok := accessWithPrefix(h.tt, ui.RoleListItem, "Open run from")
	if !ok {
		t.Fatalf("no enabled run row: %+v", h.tt.AccessAll())
	}
	dot, ok := accessNamedRole(h.tt, ui.RoleImage, "Unread")
	if !ok {
		t.Fatal("no unread dot on the Succeeded run row")
	}
	if dot.Bounds.Y+dot.Bounds.H < row.Bounds.Y || dot.Bounds.Y > row.Bounds.Y+row.Bounds.H {
		t.Fatalf("unread dot %+v is outside the run row %+v", dot.Bounds, row.Bounds)
	}
	h.tt.ClickAt(ui.Point{X: row.Bounds.X + row.Bounds.W/2, Y: row.Bounds.Y + row.Bounds.H/2})
	h.frame()
	h.until("the run session", func() bool {
		r := h.a.Route()
		return r.Name == "session" && r.SessionID == "run-1"
	})
	h.until("the run read", func() bool { return !h.a.unreadSessions()["run-1"] })
	if got := automationUnreadDescription(h.tt); got != "" {
		t.Errorf("the sidebar unread description stayed after opening the run: %q", got)
	}

	h.openAutomations()
	if got := unreadMarks(h.tt); got != 0 {
		t.Fatalf("the list still has %d unread dots after opening the run", got)
	}
	h.click("Daily review")
	h.until("the runs", func() bool { return h.hasText("Interrupted") })
	if got := unreadMarks(h.tt); got != 0 {
		t.Fatalf("the run record still has %d unread dots after opening the run", got)
	}
}

// A background automation run that ends notifies once with the Automation's
// name, plays the completion sound, and leaves the run unread.
func TestBackgroundAutomationCompletionNotifiesOnce(t *testing.T) {
	var mu sync.Mutex
	var notes []Alert
	var sounds []string
	h := automationsHarness(t, newFakeAutomations(t), func(cfg *Config) {
		cfg.Focused = func() bool { return true }
		cfg.PlaySound = func(s string) {
			mu.Lock()
			sounds = append(sounds, s)
			mu.Unlock()
		}
		cfg.Notify = func(n Alert) {
			mu.Lock()
			notes = append(notes, n)
			mu.Unlock()
		}
	})
	waitTimesBaseline(t, h)
	h.click("Fix the login race")
	h.until("another session open", func() bool {
		r := h.a.Route()
		return r.Name == "session" && r.SessionID != "run-1"
	})

	h.times.Working("run-1")
	h.times.Ended("run-1")
	h.until("the background automation notification", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(notes) > 0
	})
	h.settle()
	mu.Lock()
	defer mu.Unlock()
	if len(notes) != 1 {
		t.Fatalf("notifications = %d %+v, want 1", len(notes), notes)
	}
	if n := notes[0]; n.SessionID != "run-1" || n.Title != "Droid finished" || n.Body != "Daily review" {
		t.Errorf("notification %+v", n)
	}
	if len(sounds) != 1 || sounds[0] != "fx-ok01" {
		t.Errorf("sounds = %q, want [fx-ok01]", sounds)
	}
}

// The first full Session Times snapshot only sets the baseline: an already
// ended automation run is unread but makes no completion alert.
func TestFirstFullSessionTimesSnapshotDoesNotNotifyAutomations(t *testing.T) {
	var mu sync.Mutex
	var recording bool
	var notes []Alert
	var sounds []string
	h := automationsHarness(t, newFakeAutomations(t), func(cfg *Config) {
		cfg.Focused = func() bool { return true }
		cfg.PlaySound = func(s string) {
			mu.Lock()
			if recording {
				sounds = append(sounds, s)
			}
			mu.Unlock()
		}
		cfg.Notify = func(n Alert) {
			mu.Lock()
			if recording {
				notes = append(notes, n)
			}
			mu.Unlock()
		}
	})
	waitTimesBaseline(t, h)
	h.times.Working("run-1")
	h.times.Ended("run-1")
	h.until("the old end", func() bool {
		return h.times.Snapshot().Sessions["run-1"].EndedAt > 0
	})
	// A fresh window over the same Gateway sees that end in its first Full
	// snapshot, which must not alert.
	h.switchTo(nil)
	h.until("the new window", func() bool { return h.a != nil })
	mu.Lock()
	notes, sounds = nil, nil
	recording = true
	mu.Unlock()
	h.until("the new Session Times baseline", func() bool {
		h.a.mu.Lock()
		defer h.a.mu.Unlock()
		return h.a.times.ok
	})
	h.settle()
	mu.Lock()
	defer mu.Unlock()
	if len(notes) != 0 || len(sounds) != 0 {
		t.Fatalf("baseline alerted: notes=%+v sounds=%q", notes, sounds)
	}
}

// When watchAlerts reports a loaded run's completion and the Gateway's
// Session Times also advances for the same turn, only one alert sounds.
func TestAutomationStoreAlertAndSessionTimesAlertOnlyOnce(t *testing.T) {
	var mu sync.Mutex
	var notes []Alert
	var sounds []string
	h := automationsHarness(t, newFakeAutomations(t), func(cfg *Config) {
		cfg.Focused = func() bool { return true }
		cfg.PlaySound = func(s string) {
			mu.Lock()
			sounds = append(sounds, s)
			mu.Unlock()
		}
		cfg.Notify = func(n Alert) {
			mu.Lock()
			notes = append(notes, n)
			mu.Unlock()
		}
	})
	waitTimesBaseline(t, h)

	// Load the run's Session, then show another one so it is not in view.
	h.a.Go(Route{Name: "session", SessionID: "run-1"})
	h.until("the run loaded", func() bool {
		return h.a.ctl.Store().LoadState("run-1") == session.Loaded
	})
	fixID := ""
	for _, s := range h.d.Sessions {
		if s.Title == "Fix the login race" {
			fixID = s.SessionID
		}
	}
	if fixID == "" {
		t.Fatal("no Fix the login race session")
	}
	h.openRow("Fix the login race", fixID)
	h.until("another session open", func() bool {
		r := h.a.Route()
		return r.Name == "session" && r.SessionID != "run-1"
	})

	for _, state := range []string{"thinking", "idle"} {
		if err := h.d.Notify("run-1", map[string]any{"type": "droid_working_state_changed", "newState": state}); err != nil {
			t.Fatal(err)
		}
		if state == "thinking" {
			h.until("the run working", func() bool {
				return h.a.ctl.Store().Session("run-1") != nil && string(h.a.ctl.Store().Session("run-1").WorkingState()) == state
			})
		}
	}
	h.until("the completion alert", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(notes) > 0
	})
	h.settle()
	// Give a duplicate alert posted from the long poll a chance to land.
	for range 20 {
		h.frame()
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(notes) != 1 || len(sounds) != 1 {
		t.Fatalf("duplicate alert: notes=%+v sounds=%q", notes, sounds)
	}
	if notes[0].SessionID != "run-1" {
		t.Errorf("alert for %q, want run-1", notes[0].SessionID)
	}
	_ = alerts.Completion
}

package app

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/internal/alerts"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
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

func droiAutomationRunSpec(sessionID, title, automationID, name, runID string) fakedaemon.SessionSpec {
	return fakedaemon.SessionSpec{
		Title: title,
		Cwd:   "/data/automations/" + automationID,
		Messages: []fakedaemon.Message{
			{Role: "user", Text: "Run the automation."},
			{Role: "assistant", Text: "Finished."},
		},
		Extra: map[string]any{
			"sessionId": sessionID,
			"tags": []map[string]any{{"name": sessions.DroiAutomationTag, "metadata": map[string]string{
				"automationId": automationID, "automationName": name, "trigger": "schedule", "runId": runID,
			}}},
		},
	}
}

func daemonAutomationRunSpec(sessionID, title, automationID, name string) fakedaemon.SessionSpec {
	return fakedaemon.SessionSpec{
		Title: title,
		Cwd:   "/data/automations/" + automationID,
		Messages: []fakedaemon.Message{
			{Role: "user", Text: "Run the automation."},
			{Role: "assistant", Text: "Finished."},
		},
		Extra: map[string]any{
			"sessionId": sessionID,
			"tags": []map[string]any{{"name": sessions.AutomationTag, "metadata": map[string]string{
				"automationId": automationID, "automationName": name, "type": "run",
			}}},
		},
	}
}

func sessionIDByTitle(h *harness, title string) string {
	for _, s := range h.d.Sessions {
		if s.Title == title {
			return s.SessionID
		}
	}
	return ""
}

func openOrdinarySession(t *testing.T, h *harness) string {
	t.Helper()
	id := sessionIDByTitle(h, "Fix the login race")
	if id == "" {
		t.Fatal("no Fix the login race Session")
	}
	h.openRow("Fix the login race", id)
	h.until("an ordinary Session open", func() bool {
		r := h.a.Route()
		return r.Name == "session" && r.SessionID == id
	})
	return id
}

func endAutomationRun(h *harness, ids ...string) {
	for _, id := range ids {
		h.times.Working(id)
		h.times.Ended(id)
	}
}

func sidebarRunY(t *testing.T, tt *ui.Tester, title string) float32 {
	t.Helper()
	info, ok := accessNamedRole(tt, ui.RoleButton, title)
	if !ok {
		t.Fatalf("no sidebar run button %q", title)
	}
	return info.Bounds.Y
}

func hasSidebarRun(tt *ui.Tester, title string) bool {
	_, ok := accessNamedRole(tt, ui.RoleButton, title)
	return ok
}

// Finished Automation runs stay in the outermost sidebar as clickable
// Sessions with their status and unread mark; opening each clears it and
// removes it from the group.
func TestSidebarShowsFinishedAutomationStatesAndOpensRuns(t *testing.T) {
	started := yesterdayNoon()
	next := nextNineInHostZone(t)
	run := func(runID, sessionID, status string) *gateway.AutomationRun {
		return &gateway.AutomationRun{RunID: runID, SessionID: sessionID, Trigger: "schedule", Status: status, StartedAt: started, EndedAt: started}
	}
	sc := fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{
		{Title: "Fix the login race", Cwd: "/Users/dev/acme-web", Messages: []fakedaemon.Message{{Role: "user", Text: "Fix it"}}},
		droiAutomationRunSpec("run-ok", "[Automation] Build report", "auto-ok", "Build report", "r-ok"),
		droiAutomationRunSpec("run-fail", "[Automation] Deploy failed", "auto-fail", "Deploy failed", "r-fail"),
		droiAutomationRunSpec("run-int", "[Automation] Sync interrupted", "auto-int", "Sync interrupted", "r-int"),
		daemonAutomationRunSpec("run-legacy", "[Automation] Legacy digest", "legacy", "Legacy digest"),
	}}
	fake := &fakeAutomations{
		list: []gateway.Automation{
			{ID: "auto-ok", Name: "Build report", Prompt: "Build it.", Schedule: "0 9 * * *", NextRunAt: next, LastRun: run("r-ok", "run-ok", "succeeded")},
			{ID: "auto-fail", Name: "Deploy failed", Prompt: "Deploy it.", Schedule: "0 9 * * *", NextRunAt: next},
			{ID: "auto-int", Name: "Sync interrupted", Prompt: "Sync it.", Schedule: "0 9 * * *", NextRunAt: next, LastRun: run("r-int", "run-int", "interrupted")},
		},
		runs: map[string][]gateway.AutomationRun{
			"auto-fail": {*run("r-fail", "run-fail", "failed")},
		},
	}
	h := automationsHarnessOn(t, sc, fake, nil)
	waitTimesBaseline(t, h)
	openOrdinarySession(t, h)
	endAutomationRun(h, "run-ok", "run-fail", "run-int", "run-legacy")

	runs := []struct{ title, id string }{
		{"[Automation] Build report", "run-ok"},
		{"[Automation] Deploy failed", "run-fail"},
		{"[Automation] Sync interrupted", "run-int"},
		{"[Automation] Legacy digest", "run-legacy"},
	}
	h.until("the finished Automation runs in the sidebar", func() bool {
		return h.hasText("Automation runs") && !h.hasText("Running automations") &&
			h.hasText("[Automation] Build report") && h.hasText("[Automation] Deploy failed") &&
			h.hasText("[Automation] Sync interrupted") && h.hasText("[Automation] Legacy digest") &&
			h.hasText("Succeeded") && h.hasText("Failed") && h.hasText("Interrupted") && h.hasText("Finished")
	})
	if fake.runsRead() == 0 {
		t.Fatal("the sidebar did not load the missing run status")
	}

	byY := append([]struct{ title, id string }(nil), runs...)
	slices.SortStableFunc(byY, func(a, b struct{ title, id string }) int {
		return cmp.Compare(sidebarRunY(t, h.tt, a.title), sidebarRunY(t, h.tt, b.title))
	})
	shortcuts := h.a.numberedSessions()
	if len(shortcuts) < len(runs) {
		t.Fatalf("shortcuts = %v", shortcuts)
	}
	for i, run := range byY {
		if shortcuts[i] != run.id {
			t.Errorf("shortcut %d = %q, want %q (%v)", i+1, shortcuts[i], run.id, shortcuts)
		}
	}

	for _, run := range runs {
		h.click(run.title)
		h.until("the run Session open", func() bool {
			r := h.a.Route()
			return r.Name == "session" && r.SessionID == run.id
		})
		h.until("the run marked read", func() bool { return !h.a.unreadSessions()[run.id] })
		h.until("the run row gone", func() bool { return !hasSidebarRun(h.tt, run.title) })
	}
	h.until("the Automation runs group hidden", func() bool { return !h.hasText("Automation runs") })
}

// Working and waiting Automation runs show in the Running automations group
// with their status, and the Automations row describes both.
func TestSidebarShowsRunningAndWaitingAutomations(t *testing.T) {
	sc := fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{
		{Title: "Fix the login race", Cwd: "/Users/dev/acme-web", Messages: []fakedaemon.Message{{Role: "user", Text: "Fix it"}}},
		droiAutomationRunSpec("run-live", "[Automation] Live check", "auto-live", "Live check", "r-live"),
		droiAutomationRunSpec("run-wait", "[Automation] Waiting check", "auto-wait", "Waiting check", "r-wait"),
	}}
	fake := &fakeAutomations{list: []gateway.Automation{
		{ID: "auto-live", Name: "Live check", Prompt: "Check it.", Schedule: "0 9 * * *", NextRunAt: nextNineInHostZone(t)},
		{ID: "auto-wait", Name: "Waiting check", Prompt: "Check it.", Schedule: "0 9 * * *", NextRunAt: nextNineInHostZone(t)},
	}}
	h := automationsHarnessOn(t, sc, fake, nil)
	waitTimesBaseline(t, h)
	openOrdinarySession(t, h)
	for id, state := range map[string]string{"run-live": "thinking", "run-wait": "waiting_for_tool_confirmation"} {
		if err := h.d.Notify(id, map[string]any{"type": "droid_working_state_changed", "newState": state}); err != nil {
			t.Fatal(err)
		}
	}
	h.until("the running and waiting Automations", func() bool {
		return h.hasText("Running automations") && !h.hasText("Automation runs") &&
			h.hasText("[Automation] Live check") && h.hasText("[Automation] Waiting check") &&
			h.hasText("Working") && h.hasText("Needs input")
	})
	h.until("the Automations row busy description", func() bool {
		return automationUnreadDescription(h.tt) == "1 working · 1 waiting for input"
	})
	h.click("[Automation] Live check")
	h.until("the live run open", func() bool {
		r := h.a.Route()
		return r.Name == "session" && r.SessionID == "run-live"
	})
}

// A working run, a waiting run and unread finished runs share the sidebar
// group, live first, and both marks on the Automations row.
func TestSidebarShowsLiveAndUnreadAutomationRunsTogether(t *testing.T) {
	started := yesterdayNoon()
	next := nextNineInHostZone(t)
	run := func(runID, sessionID, status string) *gateway.AutomationRun {
		return &gateway.AutomationRun{RunID: runID, SessionID: sessionID, Trigger: "schedule", Status: status, StartedAt: started, EndedAt: started}
	}
	sc := fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{
		{Title: "Fix the login race", Cwd: "/Users/dev/acme-web", Messages: []fakedaemon.Message{{Role: "user", Text: "Fix it"}}},
		droiAutomationRunSpec("run-live", "[Automation] Live check", "auto-live", "Live check", "r-live"),
		droiAutomationRunSpec("run-wait", "[Automation] Waiting check", "auto-wait", "Waiting check", "r-wait"),
		droiAutomationRunSpec("run-ok", "[Automation] Build report", "auto-ok", "Build report", "r-ok"),
		droiAutomationRunSpec("run-fail", "[Automation] Deploy failed", "auto-fail", "Deploy failed", "r-fail"),
	}}
	fake := &fakeAutomations{list: []gateway.Automation{
		{ID: "auto-live", Name: "Live check", Prompt: "Check it.", Schedule: "0 9 * * *", NextRunAt: next},
		{ID: "auto-wait", Name: "Waiting check", Prompt: "Check it.", Schedule: "0 9 * * *", NextRunAt: next},
		{ID: "auto-ok", Name: "Build report", Prompt: "Build it.", Schedule: "0 9 * * *", NextRunAt: next, LastRun: run("r-ok", "run-ok", "succeeded")},
		{ID: "auto-fail", Name: "Deploy failed", Prompt: "Deploy it.", Schedule: "0 9 * * *", NextRunAt: next, LastRun: run("r-fail", "run-fail", "failed")},
	}}
	h := automationsHarnessOn(t, sc, fake, nil)
	waitTimesBaseline(t, h)
	openOrdinarySession(t, h)
	for id, state := range map[string]string{"run-live": "thinking", "run-wait": "waiting_for_tool_confirmation"} {
		if err := h.d.Notify(id, map[string]any{"type": "droid_working_state_changed", "newState": state}); err != nil {
			t.Fatal(err)
		}
	}
	endAutomationRun(h, "run-ok", "run-fail")

	h.until("the mixed Automations group", func() bool {
		return h.hasText("Automation runs") && !h.hasText("Running automations") &&
			h.hasText("[Automation] Live check") && h.hasText("[Automation] Waiting check") &&
			h.hasText("[Automation] Build report") && h.hasText("[Automation] Deploy failed") &&
			h.hasText("Working") && h.hasText("Needs input") && h.hasText("Succeeded") && h.hasText("Failed")
	})
	h.until("the Automations row with both marks", func() bool {
		return automationUnreadDescription(h.tt) == "2 unread automation runs · 1 working · 1 waiting for input"
	})

	live := map[string]bool{"[Automation] Live check": true, "[Automation] Waiting check": true}
	finished := []string{"[Automation] Build report", "[Automation] Deploy failed"}
	for liveTitle := range live {
		for _, doneTitle := range finished {
			if sidebarRunY(t, h.tt, liveTitle) >= sidebarRunY(t, h.tt, doneTitle) {
				t.Errorf("%q is not above finished run %q", liveTitle, doneTitle)
			}
		}
	}
	got := h.a.numberedSessions()
	if len(got) < 4 {
		t.Fatalf("shortcuts = %v", got)
	}
	first := map[string]bool{got[0]: true, got[1]: true}
	if !first["run-live"] || !first["run-wait"] {
		t.Errorf("the first two shortcuts = %v, want the live runs first", got[:4])
	}
	if !slices.Contains(got[:4], "run-ok") || !slices.Contains(got[:4], "run-fail") {
		t.Errorf("the unread runs are not among the first four shortcuts: %v", got[:4])
	}
}

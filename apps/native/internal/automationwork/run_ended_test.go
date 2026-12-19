package automationwork

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
)

// A started run reports its ended Session to RunEnded for succeeded, failed
// and interrupted ends, but not for a start that failed without a Session or
// for a leftover interrupted when Droi was not running.
func TestRunEndedReportsStartedRunsOnly(t *testing.T) {
	h := newHarness(t, "08:00")
	a := h.save(automations.Automation{Name: "Daily", Schedule: "0 9 * * *"})
	ctx := context.Background()

	for _, c := range []struct {
		status automations.RunStatus
		err    string
		sid    string
	}{
		{automations.RunSucceeded, "", "session-1"},
		{automations.RunFailed, "boom", "session-2"},
		{automations.RunInterrupted, "stopped", "session-3"},
	} {
		run, err := h.s.RunNow(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		h.s.Finished(run.RunID, c.status, c.err)
		got := h.endedRuns()
		if len(got) == 0 {
			t.Fatalf("%s did not report RunEnded", c.status)
		}
		last := got[len(got)-1]
		if last.RunID != run.RunID || last.SessionID != c.sid || last.Status != c.status || last.AutomationID != a.ID {
			t.Fatalf("%s reported %+v", c.status, last)
		}
	}

	// A start that fails before a Session exists reports nothing.
	before := len(h.endedRuns())
	h.starter.mu.Lock()
	h.starter.fail = append(h.starter.fail, errors.New("no such model"))
	h.starter.mu.Unlock()
	if run, err := h.s.RunNow(ctx, a.ID); err == nil || run.SessionID != "" {
		t.Fatalf("failed start: %+v %v", run, err)
	}
	if got := len(h.endedRuns()); got != before {
		t.Fatalf("failed start reported %d runs, want none", got-before)
	}

	// A run still marked running when Droi quit is interrupted without a
	// RunEnded report: the old run is history, not a fresh unread result.
	if _, err := h.s.RunNow(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	h.set("09:10")
	h.open()
	if got := len(h.endedRuns()); got != before {
		t.Fatalf("leftover interruption reported %d runs, want none", got-before)
	}
}

// A real SessionStarter turn end reaches RunEnded through the Scheduler.
func TestSessionStarterEndReachesRunEnded(t *testing.T) {
	h, _ := hostHarness(t, &earlyEnd{})
	h.save(automations.Automation{Name: "Quick", Schedule: "0 9 * * *", Prompt: "p"})
	h.tick("09:00")
	h.waitRun("failed run", func(r automations.Run) bool { return r.Status == automations.RunFailed })
	deadline := time.Now().Add(5 * time.Second)
	for {
		got := h.endedRuns()
		if len(got) == 1 {
			if got[0].SessionID != "s1" || got[0].Status != automations.RunFailed {
				t.Fatalf("RunEnded = %+v", got[0])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("RunEnded = %+v, want one failed s1", got)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

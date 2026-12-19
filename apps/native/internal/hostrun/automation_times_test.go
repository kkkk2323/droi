package hostrun

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/internal/automationwork"
	"github.com/kkkk2323/droi/apps/native/pkg/sessiontimes"
)

type timesStarter struct {
	err error
	sid string
}

func (s *timesStarter) Start(context.Context, automationwork.RunSpec) (string, error) {
	if s.err != nil {
		return "", s.err
	}
	return s.sid, nil
}

// An automation run that ends marks its Session's turn ended in the Host's
// Session Times, so Clients see it unread even without a Gateway socket open
// on that Session; failed starts without a Session change nothing.
func TestAutomationRunEndMarksHostSessionTimes(t *testing.T) {
	now := time.UnixMilli(1000)
	times := sessiontimes.Open("", func() time.Time { return now })
	starter := &timesStarter{sid: "auto-session"}
	sched := automationwork.New(automationwork.Config{
		Dir:     t.TempDir(),
		Starter: starter,
		RunEnded: func(run automations.Run) {
			markAutomationRunEnded(times, run)
		},
	})
	a, err := sched.Save(automations.Automation{Name: "Daily", Prompt: "Report.", Schedule: "0 9 * * *"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	for _, c := range []struct {
		status automations.RunStatus
		err    string
	}{
		{automations.RunSucceeded, ""},
		{automations.RunFailed, "boom"},
		{automations.RunInterrupted, "stopped"},
	} {
		times.Viewed(starter.sid)
		now = now.Add(time.Second)
		run, err := sched.RunNow(ctx, a.ID)
		if err != nil {
			t.Fatalf("%s start: %v", c.status, err)
		}
		sched.Finished(run.RunID, c.status, c.err)
		got := times.Snapshot().Sessions[run.SessionID]
		if got.EndedAt != now.UnixMilli() || !got.Unread() {
			t.Fatalf("%s: Session Times = %+v, want ended at %d and unread", c.status, got, now.UnixMilli())
		}
	}

	// A start that fails before opening a Session does not create Times.
	starter.err = errors.New("no such model")
	before := len(times.Snapshot().Sessions)
	if _, err := sched.RunNow(ctx, a.ID); err == nil {
		t.Fatal("failed start succeeded")
	}
	if got := len(times.Snapshot().Sessions); got != before {
		t.Fatalf("failed start changed Session Times: %d sessions, want %d", got, before)
	}
	// Runs that have not started or have no Session are left out.
	markAutomationRunEnded(times, automations.Run{SessionID: "running", Status: automations.RunRunning})
	markAutomationRunEnded(times, automations.Run{Status: automations.RunSucceeded})
	if _, ok := times.Snapshot().Sessions["running"]; ok {
		t.Fatal("a running run was marked ended")
	}
}

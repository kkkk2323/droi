package memorywork

import (
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kkkk2323/droi/apps/native/internal/memory"
)

func TestUpdateNowQueuedBehindPassingAbortsOnStop(t *testing.T) {
	f := newFixture(t)
	_, _ = memory.WriteNote(f.dir, "The user asked to remember: tabs", "", f.now)

	firstEntered := make(chan struct{})
	firstRelease := make(chan struct{})
	var runs atomic.Int32
	c := New(Options{
		MemoryDir: f.dir,
		Home:      f.root,
		Now:       func() time.Time { return f.now },
		Runner: func() Run {
			return func(ctx context.Context, r Request) (Reply, error) {
				if runs.Add(1) == 1 {
					close(firstEntered)
					select {
					case <-firstRelease:
					case <-ctx.Done():
						return Reply{}, ctx.Err()
					}
					return Reply{}, context.Canceled
				}
				return f.run(ctx, r)
			}
		},
	})
	c.Start()
	<-firstEntered

	updateDone := make(chan error, 1)
	go func() { updateDone <- c.UpdateNow() }()
	// Let UpdateNow block on c.passing before Stop runs.
	time.Sleep(30 * time.Millisecond)

	close(firstRelease)
	c.Stop()

	if err := <-updateDone; err == nil {
		t.Fatal("UpdateNow completed a pass after Stop")
	}
	if got := runs.Load(); got != 1 {
		t.Fatalf("expected 1 run before Stop, got %d", got)
	}
}

func TestResumedSessionGetsFreshRetryBudgetAfterMaxFailures(t *testing.T) {
	f := newFixture(t)
	path := f.session("s1", f.root, 7*time.Hour, "first")
	f.summary = func(Request) (string, error) { return `"prose"`, nil }

	for i := 0; i < MaxFailures; i++ {
		f.now = f.now.Add(4 * time.Hour)
		_ = f.pass(MinIdle)
	}
	st := memory.LoadState(f.dir)
	eq(t, st.Sessions["s1"].Failures, MaxFailures)

	// User resumes the session (transcript modified); the next pass should allow
	// a fresh retry budget rather than permanently giving up on the first failure.
	mtime2 := f.now.Add(-7 * time.Hour)
	_ = f.session("s1", f.root, 7*time.Hour, "resumed")
	if err := os.Chtimes(path, mtime2, mtime2); err != nil {
		t.Fatal(err)
	}
	_ = f.pass(MinIdle)
	st = memory.LoadState(f.dir)
	eq(t, st.Sessions["s1"].Failures, 1)
	if st.Sessions["s1"].RetryAt == "" {
		t.Fatal("expected RetryAt to be scheduled for a fresh retry after resume")
	}
}

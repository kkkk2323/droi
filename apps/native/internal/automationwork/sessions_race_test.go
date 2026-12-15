package automationwork

import (
	"context"
	"sync"
	"testing"
	"time"

	droid "github.com/kkkk2323/droid-sdk-go"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/internal/hostsession"
)

type raceSessions struct {
	mu     sync.Mutex
	sub    func(hostsession.Event)
	follow bool
	opened hostsession.Opened
	closed chan string
}

func (s *raceSessions) Client() (*droid.Client, error) { return &droid.Client{}, nil }
func (s *raceSessions) Open(context.Context, hostsession.Spec) (hostsession.Opened, error) {
	return s.opened, nil
}
func (s *raceSessions) Load(context.Context, string, ...string) error { return nil }
func (s *raceSessions) Send(context.Context, string, string) error    { return nil }
func (s *raceSessions) Close(_ context.Context, id string) error {
	if s.closed != nil {
		s.closed <- id
	}
	return nil
}
func (s *raceSessions) Subscribe(fn func(hostsession.Event)) func() {
	s.mu.Lock()
	s.sub = fn
	s.mu.Unlock()
	return func() {}
}
func (s *raceSessions) Following(string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.follow
}

func TestSessionStarterTurnEndedIsNotAbandonableWhileFinishing(t *testing.T) {
	rs := &raceSessions{follow: true, opened: hostsession.Opened{SessionID: "sess-1"}}
	st := NewSessionStarter(rs, nil)
	finishEntered := make(chan struct{})
	finishRelease := make(chan struct{})
	finishDone := make(chan struct{})
	var gotStatus automations.RunStatus
	st.mu.Lock()
	st.finished = func(_ string, status automations.RunStatus, _ string) {
		close(finishEntered)
		<-finishRelease
		gotStatus = status
		close(finishDone)
	}
	st.mu.Unlock()

	if _, err := st.Start(context.Background(), RunSpec{RunID: "run-1"}); err != nil {
		t.Fatal(err)
	}

	rs.mu.Lock()
	rs.follow = false
	sub := rs.sub
	rs.mu.Unlock()
	sub(hostsession.TurnEnded{SessionID: "sess-1", Reason: protocol.AgentTurnCompletionReasonCompleted})
	<-finishEntered

	if st.Abandon(automations.Run{RunID: "run-1", SessionID: "sess-1"}) {
		t.Fatal("Abandon claimed a run whose TurnEnded is already finishing")
	}
	close(finishRelease)
	<-finishDone
	if gotStatus != automations.RunSucceeded {
		t.Fatalf("status = %q, want %q", gotStatus, automations.RunSucceeded)
	}
}

type blockingStarter struct {
	entered chan struct{}
	release chan struct{}
	done    chan struct{}
}

func (b *blockingStarter) Start(context.Context, RunSpec) (string, error) {
	close(b.entered)
	<-b.release
	close(b.done)
	return "sess-1", nil
}

func TestSchedulerRunWaitsForInFlightStartOnCancel(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	bs := &blockingStarter{
		entered: make(chan struct{}),
		release: make(chan struct{}),
		done:    make(chan struct{}),
	}
	s := New(Config{
		Dir:      dir,
		Starter:  bs,
		Now:      func() time.Time { return now },
		Location: time.UTC,
	})
	if _, err := s.Save(automations.Automation{
		Name:      "minute",
		Prompt:    "check",
		Schedule:  "* * * * *",
		CreatedAt: now.Add(-time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan struct{})
	go func() {
		s.Run(ctx)
		close(runDone)
	}()

	<-bs.entered
	cancel()
	select {
	case <-runDone:
		t.Fatal("Scheduler.Run returned while start goroutine was still in flight")
	case <-time.After(40 * time.Millisecond):
	}
	close(bs.release)
	<-bs.done
	<-runDone
}

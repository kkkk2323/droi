package automationwork

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	droid "github.com/kkkk2323/droid-sdk-go"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/internal/hostsession"
)

// Sessions is what a SessionStarter needs of the Host's Sessions
// (hostsession.Runner).
type Sessions interface {
	Client() (*droid.Client, error)
	Open(ctx context.Context, s hostsession.Spec) (hostsession.Opened, error)
	Load(ctx context.Context, sessionID string, disabledTools ...string) error
	Send(ctx context.Context, sessionID, text string) error
	Close(ctx context.Context, sessionID string) error
	Subscribe(fn func(hostsession.Event)) (unsubscribe func())
	Following(sessionID string) bool
}

// closeTimeout bounds closing a run's Session once its turn ended.
const closeTimeout = 30 * time.Second

// SessionStarter is the Starter of the Host: it opens (or resumes) a run's
// Session on the Host's own connection to its Daemon, reports the end of its
// turn to the Scheduler, and closes the Session then; the Session stays listed,
// for the Automations page to open or for a follow-up webhook on the same PR
// to resume.
type SessionStarter struct {
	sessions    Sessions
	log         func(string)
	unsubscribe func()

	mu       sync.Mutex
	finished func(runID string, status automations.RunStatus, errText string)
	// runs are the open runs' ids, by Session.
	runs map[string]string
	// completing tracks runs whose TurnEnded arrived and are closing/invoking
	// finished, so Abandon does not race and mark them interrupted.
	completing map[string]bool
	// opening counts the Opens/Resumes under way; early keeps the turn ends
	// that came meanwhile for Sessions not yet known, as one may come before
	// Open or Send returns.
	opening int
	early   map[string]hostsession.TurnEnded
}

// NewSessionStarter is a SessionStarter over sessions; Attach gives it the
// Scheduler to report to.
func NewSessionStarter(sessions Sessions, log func(string)) *SessionStarter {
	if log == nil {
		log = func(string) {}
	}
	st := &SessionStarter{
		sessions:   sessions,
		log:        log,
		runs:       map[string]string{},
		completing: map[string]bool{},
		early:      map[string]hostsession.TurnEnded{},
	}
	st.unsubscribe = sessions.Subscribe(st.see)
	return st
}

// Attach reports the runs' ends to s.
func (st *SessionStarter) Attach(s *Scheduler) {
	st.mu.Lock()
	st.finished = s.Finished
	st.mu.Unlock()
}

// Close stops hearing the Sessions' turn ends.
func (st *SessionStarter) Close() { st.unsubscribe() }

// Start opens (or resumes, when run.ResumeSessionID is set) the run's Session
// and sends its prompt. Without a connection to the Daemon, or when the Daemon
// did not answer, it fails with ErrUnavailable, a *HalfStartedError when the
// Session had opened; a refusal of the Daemon's is any other error. A Session
// that started but did not take its prompt is closed.
func (st *SessionStarter) Start(ctx context.Context, run RunSpec) (string, error) {
	if _, err := st.sessions.Client(); err != nil {
		return "", fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if run.ResumeSessionID != "" {
		if sid, resumed, err := st.tryResume(ctx, run); resumed || err != nil {
			return sid, err
		}
	}
	st.mu.Lock()
	st.opening++
	st.mu.Unlock()
	opened, err := st.sessions.Open(ctx, hostsession.Spec{
		Title:           run.Title,
		Cwd:             run.Cwd,
		ModelID:         run.ModelID,
		ReasoningEffort: run.ReasoningEffort,
		AutonomyLevel:   run.AutonomyLevel,
		SkipPermissions: run.SkipPermissions,
		Tags:            run.Tags,
		Prompt:          run.Prompt,
		DisabledTools:   run.DisabledTools,
	})
	st.mu.Lock()
	st.opening--
	ended, endedEarly := st.early[opened.SessionID]
	delete(st.early, opened.SessionID)
	if err == nil {
		if endedEarly {
			st.completing[run.RunID] = true
		} else {
			st.runs[opened.SessionID] = run.RunID
		}
	}
	if st.opening == 0 {
		clear(st.early)
	}
	st.mu.Unlock()
	if err != nil {
		if opened.SessionID != "" {
			st.close(opened.SessionID)
		}
		var refused *droid.RPCError
		switch {
		case errors.As(err, &refused):
		case opened.SessionID != "":
			err = &HalfStartedError{Err: err}
		default:
			err = fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		return "", err
	}
	if endedEarly {
		go st.finish(run.RunID, ended)
	}
	return opened.SessionID, nil
}

// tryResume loads run.ResumeSessionID and sends run.ResumePrompt. If loading
// fails because the previous Session is gone or cannot be loaded on a live
// Daemon, it returns ("", false, nil) so Start falls back to opening a fresh
// Session with the full run.Prompt.
func (st *SessionStarter) tryResume(ctx context.Context, run RunSpec) (string, bool, error) {
	sid := run.ResumeSessionID
	if err := st.sessions.Load(ctx, sid, run.DisabledTools...); err != nil {
		if ctx.Err() != nil {
			return "", false, fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		if _, cerr := st.sessions.Client(); cerr != nil {
			return "", false, fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		st.log("could not resume Session " + sid + ", opening a new Session: " + err.Error())
		return "", false, nil
	}
	prompt := run.ResumePrompt
	if prompt == "" {
		prompt = run.Prompt
	}
	st.mu.Lock()
	st.opening++
	delete(st.early, sid)
	st.mu.Unlock()
	err := st.sessions.Send(ctx, sid, prompt)
	st.mu.Lock()
	st.opening--
	ended, endedEarly := st.early[sid]
	delete(st.early, sid)
	if err == nil {
		if endedEarly {
			st.completing[run.RunID] = true
		} else {
			st.runs[sid] = run.RunID
		}
	}
	if st.opening == 0 {
		clear(st.early)
	}
	st.mu.Unlock()
	if err != nil {
		st.close(sid)
		var refused *droid.RPCError
		if !errors.As(err, &refused) {
			if ctx.Err() != nil {
				return "", true, fmt.Errorf("%w: %w", ErrUnavailable, err)
			}
			return "", true, &HalfStartedError{Err: err}
		}
		return "", true, err
	}
	if endedEarly {
		go st.finish(run.RunID, ended)
	}
	return sid, true, nil
}

// Abandon gives up a run whose Session the Runner no longer follows (the
// Daemon lost it, or the Runner could not load it again), so that no turn
// end will come for it.
func (st *SessionStarter) Abandon(run automations.Run) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.completing[run.RunID] {
		return false
	}
	if st.runs[run.SessionID] != run.RunID || st.sessions.Following(run.SessionID) {
		return false
	}
	delete(st.runs, run.SessionID)
	return true
}

// see hears the Runner's events on the Controller's event goroutine, so it
// hands a run's end to a goroutine of its own.
func (st *SessionStarter) see(e hostsession.Event) {
	t, ok := e.(hostsession.TurnEnded)
	if !ok {
		return
	}
	st.mu.Lock()
	runID, known := st.runs[t.SessionID]
	if known {
		delete(st.runs, t.SessionID)
		st.completing[runID] = true
	} else if st.opening > 0 {
		st.early[t.SessionID] = t
	}
	st.mu.Unlock()
	if known {
		go st.finish(runID, t)
	}
}

func (st *SessionStarter) finish(runID string, t hostsession.TurnEnded) {
	// Close before notifying finished so a queued follow-up webhook for the
	// same PR never races its LoadSession against this Close.
	st.close(t.SessionID)
	status, text := Outcome(t)
	st.mu.Lock()
	finished := st.finished
	st.mu.Unlock()
	if finished != nil {
		finished(runID, status, text)
	}
	st.mu.Lock()
	delete(st.completing, runID)
	st.mu.Unlock()
}

func (st *SessionStarter) close(sessionID string) {
	ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
	defer cancel()
	if err := st.sessions.Close(ctx, sessionID); err != nil {
		st.log("close the run's Session " + sessionID + ": " + err.Error())
	}
}

// Outcome is how a run whose turn ended this way ended: succeeded when
// the turn completed, interrupted when someone stopped it or when the turn
// ended while the Host was not connected (hostsession.LostTouch), else
// failed with the turn's error or, without one, its reason (a worker that
// stopped mid-turn reads hostsession.WorkerStopped).
func Outcome(t hostsession.TurnEnded) (automations.RunStatus, string) {
	switch t.Reason {
	case protocol.AgentTurnCompletionReasonCompleted:
		return automations.RunSucceeded, ""
	case protocol.AgentTurnCompletionReasonCancelled:
		return automations.RunInterrupted, t.Error
	}
	if t.Error == hostsession.LostTouch {
		return automations.RunInterrupted, lost
	}
	if t.Error != "" {
		return automations.RunFailed, t.Error
	}
	return automations.RunFailed, string(t.Reason)
}

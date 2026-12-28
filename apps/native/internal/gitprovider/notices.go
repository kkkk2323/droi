package gitprovider

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Notice is a merged or closed pull request event for a Workstream's
// Orchestrator. It is not a user message and starts no model turn.
type Notice struct {
	Ref            Ref
	State          State // StateMerged or StateClosed
	Title          string
	URL            string
	Number         int
	WorkstreamID   string
	OrchestratorID string
	At             time.Time
}

// noticeState is the last state a PR was seen in and whether its current
// merged/closed state has already been notified.
type noticeState struct {
	State     State  `json:"state"`
	Notified  bool   `json:"notified"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

// NoticeStore deduplicates merged/closed notifications per pull request and
// keeps the state across restarts. The first time a PR is seen already
// merged or closed, it is recorded without notifying; a reopen followed by
// another close is a new event.
type NoticeStore struct {
	mu      sync.Mutex
	file    string
	entries map[string]noticeState
}

// OpenNoticeStore loads file, or starts empty when it is missing or
// unreadable.
func OpenNoticeStore(file string) *NoticeStore {
	s := &NoticeStore{file: file, entries: map[string]noticeState{}}
	if file == "" {
		return s
	}
	if b, err := os.ReadFile(file); err == nil {
		var loaded map[string]noticeState
		if json.Unmarshal(b, &loaded) == nil && loaded != nil {
			s.entries = loaded
		}
	}
	return s
}

func (s *NoticeStore) saveLocked() error {
	if s.file == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.file), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s.entries, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.file)
}

func noticeKey(ref Ref) string {
	if k := ref.Key(); k != "unknown:#0" {
		return k
	}
	return "url:" + ref.URL
}

func terminalState(state State) bool {
	return state == StateMerged || state == StateClosed
}

func activeState(state State) bool {
	return state == StateOpen || state == StateDraft
}

// Observe records that ref is now in state and reports whether a merged or
// closed notification should be sent. It returns the previous entry so a
// failed delivery can be reverted with Revert. Unknown and unavailable
// states are ignored.
func (s *NoticeStore) Observe(ref Ref, state State, now time.Time) (notify bool, key string, prev *noticeState) {
	if !terminalState(state) && !activeState(state) {
		return false, noticeKey(ref), nil
	}
	key = noticeKey(ref)
	s.mu.Lock()
	defer s.mu.Unlock()
	old, had := s.entries[key]
	cur := old
	if terminalState(state) {
		switch {
		case !had:
			// First sight is already merged or closed: baseline, no notice.
			cur = noticeState{State: state, Notified: true, UpdatedAt: now.UTC().Format(time.RFC3339)}
		case !terminalState(old.State):
			// Open/draft -> merged/closed: notify once.
			cur = noticeState{State: state, Notified: true, UpdatedAt: now.UTC().Format(time.RFC3339)}
			notify = true
		default:
			// Still merged/closed: keep the existing state and flag.
			cur.State = state
		}
	} else {
		if terminalState(old.State) || !had {
			// Reopened (or first seen open): a later close is a new event.
			cur = noticeState{State: state, Notified: false, UpdatedAt: now.UTC().Format(time.RFC3339)}
		} else {
			cur.State = state
		}
	}
	s.entries[key] = cur
	_ = s.saveLocked()
	if had {
		p := old
		prev = &p
	}
	return notify, key, prev
}

// Revert restores the entry before Observe, when delivering the notice
// failed and should be retried.
func (s *NoticeStore) Revert(key string, prev *noticeState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if prev == nil {
		delete(s.entries, key)
	} else {
		s.entries[key] = *prev
	}
	_ = s.saveLocked()
}

// ObserveOpen records a non-terminal state without notifying, used when a
// webhook says a PR reopened so polling includes it again.
func (s *NoticeStore) ObserveOpen(ref Ref, now time.Time) {
	_, _, _ = s.Observe(ref, StateOpen, now)
}

// Terminal reports whether the PR's last recorded state is merged or
// closed, so polling can stop querying it.
func (s *NoticeStore) Terminal(ref Ref) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[noticeKey(ref)]
	return ok && terminalState(e.State)
}

// StateOf returns the last recorded state and whether the entry exists.
func (s *NoticeStore) StateOf(ref Ref) (State, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[noticeKey(ref)]
	return e.State, ok
}

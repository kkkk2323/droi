package gitprovider

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func testRef(t *testing.T, raw string) Ref {
	t.Helper()
	ref, ok := ParseURL(raw)
	if !ok {
		t.Fatalf("bad test URL %q", raw)
	}
	return ref
}

func TestNoticeDedupeAcrossRestartsAndReopen(t *testing.T) {
	file := filepath.Join(t.TempDir(), "notices.json")
	now := time.Now()
	ref := testRef(t, "https://github.com/acme/pay/pull/7")
	s := OpenNoticeStore(file)

	if notify, _, _ := s.Observe(ref, StateOpen, now); notify {
		t.Fatal("first open notified")
	}
	if notify, _, _ := s.Observe(ref, StateMerged, now); !notify {
		t.Fatal("open -> merged did not notify")
	}
	if notify, _, _ := s.Observe(ref, StateMerged, now); notify {
		t.Fatal("merged -> merged notified twice")
	}
	// Restart: same file, no duplicate.
	s2 := OpenNoticeStore(file)
	if notify, _, _ := s2.Observe(ref, StateMerged, now); notify {
		t.Fatal("restart notified again")
	}
	if !s2.Terminal(ref) {
		t.Fatal("merged PR not terminal after restart")
	}
	// Reopened, then closed again: a new event.
	if notify, _, _ := s2.Observe(ref, StateOpen, now); notify {
		t.Fatal("reopen notified")
	}
	if s2.Terminal(ref) {
		t.Fatal("reopened PR still terminal")
	}
	if notify, _, _ := s2.Observe(ref, StateClosed, now); !notify {
		t.Fatal("reopen -> closed did not notify")
	}
	s3 := OpenNoticeStore(file)
	if notify, _, _ := s3.Observe(ref, StateClosed, now); notify {
		t.Fatal("closed notified again after restart")
	}
}

func TestNoticeFirstSightTerminalDoesNotNotify(t *testing.T) {
	s := OpenNoticeStore("")
	now := time.Now()
	ref := testRef(t, "https://codeup.aliyun.com/org/repo/change/9")
	if notify, _, _ := s.Observe(ref, StateClosed, now); notify {
		t.Fatal("first sight of closed PR notified")
	}
	if notify, _, _ := s.Observe(ref, StateClosed, now); notify {
		t.Fatal("second sight notified")
	}
	// Reopened then closed is new.
	_, _, _ = s.Observe(ref, StateOpen, now)
	if notify, _, _ := s.Observe(ref, StateClosed, now); !notify {
		t.Fatal("reopened then closed did not notify")
	}
	// Unknown/unavailable states do not change the baseline.
	_, _, _ = s.Observe(ref, StateOpen, now)
	_, _, _ = s.Observe(ref, StateUnknown, now)
	if notify, _, _ := s.Observe(ref, StateClosed, now); !notify {
		t.Fatal("unknown state disturbed the baseline")
	}
}

func TestPollerNotifiesOnceAndSkipsTerminalPRs(t *testing.T) {
	file := filepath.Join(t.TempDir(), "notices.json")
	store := OpenNoticeStore(file)
	now := time.Now()
	ref := testRef(t, "https://codeup.aliyun.com/org/repo/change/12")
	var mu sync.Mutex
	state := StateOpen
	calls := 0
	var notices []Notice
	lookup := func(ctx context.Context, q Query) (Snapshot, error) {
		mu.Lock()
		calls++
		st := state
		mu.Unlock()
		return Snapshot{Ref: ref, State: st, Title: "Codeup PR", Number: 12, URL: ref.URL, FetchedAt: now}, nil
	}
	notify := func(ctx context.Context, orch string, n Notice) error {
		mu.Lock()
		notices = append(notices, n)
		mu.Unlock()
		return nil
	}
	targets := func(ctx context.Context) ([]PollTarget, error) {
		return []PollTarget{{WorkstreamID: "ws-1", OrchestratorID: "orch-1", URLs: []string{ref.URL}}}, nil
	}
	clock := now
	p := NewPoller(PollerConfig{
		Now:     func() time.Time { return clock },
		Targets: targets,
		Lookup:  lookup,
		Notify:  notify,
		Store:   store,
	})
	p.PollOnce(context.Background())
	if len(notices) != 0 || calls != 1 {
		t.Fatalf("open poll: calls=%d notices=%d", calls, len(notices))
	}
	mu.Lock()
	state = StateMerged
	mu.Unlock()
	clock = now.Add(PollInterval)
	p.PollOnce(context.Background())
	if len(notices) != 1 || notices[0].State != StateMerged || notices[0].Number != 12 || notices[0].OrchestratorID != "orch-1" || notices[0].WorkstreamID != "ws-1" {
		t.Fatalf("merge notices = %+v", notices)
	}
	// Polling stops for a merged PR.
	before := calls
	clock = clock.Add(PollInterval)
	p.PollOnce(context.Background())
	if calls != before {
		t.Fatalf("merged PR queried again: %d -> %d", before, calls)
	}
	// Restart: still no duplicate and no query.
	store2 := OpenNoticeStore(file)
	p2 := NewPoller(PollerConfig{Now: func() time.Time { return clock }, Targets: targets, Lookup: lookup, Notify: notify, Store: store2})
	p2.PollOnce(context.Background())
	if len(notices) != 1 || calls != before {
		t.Fatalf("after restart notices=%d calls=%d", len(notices), calls)
	}
	// Webhook reports a reopen: polling includes the PR again, and its next
	// close is a new notice.
	store2.ObserveOpen(ref, clock)
	mu.Lock()
	state = StateClosed
	mu.Unlock()
	clock = clock.Add(PollInterval)
	p2.PollOnce(context.Background())
	if len(notices) != 2 || notices[1].State != StateClosed {
		t.Fatalf("reopen->close notices = %+v", notices)
	}
}

func TestPollerFirstScanMergedDoesNotNotify(t *testing.T) {
	store := OpenNoticeStore("")
	ref := testRef(t, "https://gitlab.com/group/repo/-/merge_requests/3")
	notices := 0
	p := NewPoller(PollerConfig{
		Targets: func(context.Context) ([]PollTarget, error) {
			return []PollTarget{{WorkstreamID: "ws", OrchestratorID: "orch", URLs: []string{ref.URL}}}, nil
		},
		Lookup: func(context.Context, Query) (Snapshot, error) {
			return Snapshot{Ref: ref, State: StateMerged, Title: "old", Number: 3, URL: ref.URL}, nil
		},
		Notify: func(context.Context, string, Notice) error { notices++; return nil },
		Store:  store,
	})
	p.PollOnce(context.Background())
	if notices != 0 {
		t.Fatalf("first scan of merged PR notified %d times", notices)
	}
}

func TestPollerBackoffRetryAndNoBackoffWhenNotConnected(t *testing.T) {
	now := time.Now()
	ref := testRef(t, "https://codeup.aliyun.com/org/repo/change/4")
	calls := 0
	reason := ReasonLookupFailed
	p := NewPoller(PollerConfig{
		Now: func() time.Time { return now },
		Targets: func(context.Context) ([]PollTarget, error) {
			return []PollTarget{{WorkstreamID: "ws", OrchestratorID: "orch", URLs: []string{ref.URL}}}, nil
		},
		Lookup: func(context.Context, Query) (Snapshot, error) {
			calls++
			if reason == ReasonNone {
				return Snapshot{Ref: ref, State: StateOpen, Title: "x", Number: 4, URL: ref.URL}, nil
			}
			return Snapshot{Ref: ref, State: StateUnavailable, Reason: reason}, nil
		},
		Store: OpenNoticeStore(""),
	})
	p.PollOnce(context.Background())
	if calls != 1 {
		t.Fatalf("calls = %d", calls)
	}
	// Failure backs off: before the first backoff no new lookup.
	now = now.Add(PollInterval / 2)
	p.PollOnce(context.Background())
	if calls != 1 {
		t.Fatalf("backoff not honored: calls = %d", calls)
	}
	now = now.Add(PollInterval / 2)
	p.PollOnce(context.Background())
	if calls != 2 {
		t.Fatalf("retry after backoff: calls = %d", calls)
	}
	// Success resets the failure count.
	reason = ReasonNone
	now = now.Add(10 * time.Minute)
	p.PollOnce(context.Background())
	before := calls
	// Not connected makes no backoff (cheap local check, no network).
	reason = ReasonNotConnected
	now = now.Add(PollInterval)
	p.PollOnce(context.Background())
	if calls != before+1 {
		t.Fatalf("not-connected check was backed off: %d -> %d", before, calls)
	}
}

func TestPollerNotifyFailureRetries(t *testing.T) {
	now := time.Now()
	ref := testRef(t, "https://github.com/acme/pay/pull/8")
	store := OpenNoticeStore("")
	state := StateOpen
	failNotify := true
	notices := 0
	p := NewPoller(PollerConfig{
		Now: func() time.Time { return now },
		Targets: func(context.Context) ([]PollTarget, error) {
			return []PollTarget{{WorkstreamID: "ws", OrchestratorID: "orch", URLs: []string{ref.URL}}}, nil
		},
		Lookup: func(context.Context, Query) (Snapshot, error) {
			return Snapshot{Ref: ref, State: state, Title: "x", Number: 8, URL: ref.URL}, nil
		},
		Notify: func(context.Context, string, Notice) error {
			if failNotify {
				return errors.New("daemon down")
			}
			notices++
			return nil
		},
		Store: store,
	})
	p.PollOnce(context.Background())
	state = StateMerged
	now = now.Add(PollInterval)
	p.PollOnce(context.Background())
	if notices != 0 {
		t.Fatalf("failed notify counted: %d", notices)
	}
	failNotify = false
	now = now.Add(PollInterval)
	p.PollOnce(context.Background())
	if notices != 1 {
		t.Fatalf("notify not retried: %d", notices)
	}
}

func TestPollerSupportsAllServicesAndBranches(t *testing.T) {
	now := time.Now()
	gh := testRef(t, "https://github.com/acme/pay/pull/1")
	gl := testRef(t, "https://gitlab.com/group/repo/-/merge_requests/2")
	cu := testRef(t, "https://codeup.aliyun.com/org/repo/change/3")
	seen := map[ProviderID]int{}
	var seenMu sync.Mutex
	p := NewPoller(PollerConfig{
		Now: func() time.Time { return now },
		Targets: func(context.Context) ([]PollTarget, error) {
			return []PollTarget{{
				WorkstreamID: "ws", OrchestratorID: "orch",
				URLs: []string{gh.URL, gl.URL, cu.URL, "https://git.corp.example/team/repo/pull/9"},
				Branches: []BranchQuery{
					{Provider: Codeup, Host: "codeup.aliyun.com", Repo: "org/repo", Branch: "feat/x"},
					{Provider: Codeup, Host: "codeup.aliyun.com", Repo: "org/repo", Branch: "main"},
				},
			}}, nil
		},
		Lookup: func(_ context.Context, q Query) (Snapshot, error) {
			seenMu.Lock()
			defer seenMu.Unlock()
			if q.Ref != nil {
				seen[q.Ref.Provider]++
				return Snapshot{Ref: *q.Ref, State: StateOpen, Title: "x", Number: q.Ref.Number, URL: q.Ref.URL}, nil
			}
			seen[q.Provider]++
			return Snapshot{Ref: cu, State: StateOpen, Title: "from branch", Number: 3, URL: cu.URL}, nil
		},
		Store: OpenNoticeStore(""),
	})
	p.PollOnce(context.Background())
	if seen[GitHub] != 1 || seen[GitLab] != 1 || seen[Codeup] != 2 {
		t.Fatalf("lookups by provider = %+v", seen)
	}
	// No active Workstreams means no lookups at all.
	calls := 0
	p2 := NewPoller(PollerConfig{
		Targets: func(context.Context) ([]PollTarget, error) { return nil, nil },
		Lookup: func(context.Context, Query) (Snapshot, error) {
			calls++
			return Snapshot{}, nil
		},
	})
	p2.PollOnce(context.Background())
	if calls != 0 {
		t.Fatalf("no-target poll made %d lookups", calls)
	}
	if PollInterval != 60*time.Second {
		t.Fatalf("PollInterval = %v, want 60s", PollInterval)
	}
}

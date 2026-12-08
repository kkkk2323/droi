package workstream

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
)

func TestWakeGateDefersUpdatesAndFlushesOnDoneOrDeadline(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	f := newFixture(t, fakedaemon.Scenario{Turn: long(10)})
	f.c.cfg.Now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	f.c.cfg.Wake = WakeConfig{
		MaxDeferral:       120 * time.Millisecond,
		MaxDeferred:       3,
		CacheTTL:          5 * time.Minute,
		CacheExpiryMargin: 60 * time.Second,
	}
	made := f.create("", "")
	a1 := f.spawn(made.OrchestratorID, "API", "Work 1")
	a2 := f.spawn(made.OrchestratorID, "Web", "Work 2")
	f.waitFor("both agents working", func() bool { return working(f.r.Session(a1)) && working(f.r.Session(a2)) })

	// 1. Update from a1 while a2 is working is deferred (0 orchestrator messages yet).
	if _, err := f.call(ToolReport, map[string]any{"kind": "update", "message": "Step 1"}, a1); err != nil {
		t.Fatal(err)
	}
	// Duplicate update is ignored without waking.
	if _, err := f.call(ToolReport, map[string]any{"kind": "update", "message": "Step 1"}, a1); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	for _, m := range f.messages(made.OrchestratorID) {
		if strings.HasPrefix(m, "[From agent") {
			t.Fatalf("expected update to be deferred while sibling works, got %q", m)
		}
	}

	// 2. When a1 reports done, both the buffered update AND done flush to orchestrator.
	if _, err := f.call(ToolReport, map[string]any{"kind": "done", "message": "API finished"}, a1); err != nil {
		t.Fatal(err)
	}
	f.waitFor("orchestrator gets flushed update and done", func() bool {
		var reports []string
		for _, m := range f.messages(made.OrchestratorID) {
			if strings.HasPrefix(m, "[From agent") {
				reports = append(reports, m)
			}
		}
		return len(reports) == 2 && strings.Contains(reports[0], "Step 1") && strings.Contains(reports[1], "API finished")
	})

	// 3. Another update while sibling works flushes automatically on deadline timer.
	if _, err := f.call(ToolReport, map[string]any{"kind": "update", "message": "Web step 1"}, a2); err != nil {
		t.Fatal(err)
	}
	f.waitFor("deadline timer flushes update", func() bool {
		return slices.ContainsFunc(f.messages(made.OrchestratorID), func(m string) bool { return strings.Contains(m, "Web step 1") })
	})
}

func TestDeferralDeadlineRespectsPromptCacheExpiryMargin(t *testing.T) {
	oldest := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	cfg := WakeConfig{
		MaxDeferral:       2 * time.Minute,
		MaxDeferred:       5,
		CacheTTL:          5 * time.Minute,
		CacheExpiryMargin: 60 * time.Second,
	}
	// Orchestrator active 3m50s ago -> cache expires at +1m10s -> cache margin (60s before expiry) is +10s!
	lastOrch := oldest.Add(-3*time.Minute - 50*time.Second)
	got := deferralDeadline(oldest, lastOrch, cfg)
	want := oldest.Add(10 * time.Second)
	if !got.Equal(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	// If cache already expired before oldest, cache term is ignored and maxDeferral wins.
	expiredOrch := oldest.Add(-6 * time.Minute)
	if got := deferralDeadline(oldest, expiredOrch, cfg); !got.Equal(oldest.Add(2 * time.Minute)) {
		t.Fatalf("expired cache should fall back to maxDeferral, got %v", got)
	}
}

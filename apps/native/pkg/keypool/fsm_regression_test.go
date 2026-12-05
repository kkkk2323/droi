package keypool

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"
)

func TestPoolRouteDoesNotRevertBoundSessionToStalePresentedKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(usageBody))
	}))
	defer srv.Close()

	p := Open(Options{Dir: t.TempDir(), UsageURL: srv.URL})
	k1 := "fk-key-one-1111111111"
	k2 := "fk-key-two-2222222222"
	if err := p.Add(context.Background(), k1); err != nil {
		t.Fatal(err)
	}
	if err := p.Add(context.Background(), k2); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Start(); err != nil {
		t.Fatal(err)
	}
	defer p.Stop()

	p.RefreshUsage(context.Background())

	// Bind session S1 to k1, then evict k1 -> S1 moves to k2.
	p.Route("S1", k1, "claude-sonnet-4-5")
	p.rotator.MarkKeyPoolError(k1, "standard", http.StatusTooManyRequests)
	next := p.EvictAndSwitch("S1", k1, "claude-sonnet-4-5", "429", false)
	if next != k2 {
		t.Fatalf("EvictAndSwitch=%q, want %q", next, k2)
	}

	// Simulate k1 cooldown expiring while droid still sends stale presentedKey=k1.
	p.mu.Lock()
	p.sessions["S1"] = sessionBinding{key: k2, pool: "standard", lastSeen: p.now()}
	p.mu.Unlock()
	u1 := *p.rotator.UsageForTest(k1)
	u1.StandardPoolCooldownUntil = time.Time{}
	p.rotator.SetUsageForTest(&u1)

	want, _, _ := p.Route("S1", k1, "claude-sonnet-4-5")
	if want != k2 {
		t.Fatalf("Route reverted bound session S1 to stale presentedKey %q instead of %q", want, k2)
	}
}

func TestPoolStopDoesNotCloseNewStartSink(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(usageBody))
	}))
	defer srv.Close()

	p := Open(Options{Dir: t.TempDir(), UsageURL: srv.URL})
	if err := p.Add(context.Background(), "fk-key-one-1111111111"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Start(); err != nil {
		t.Fatal(err)
	}

	p.mu.Lock()
	oldSink := p.sinks[0]
	p.mu.Unlock()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		p.Stop()
	}()
	// Wait briefly until Stop clears p.px and start again immediately.
	for {
		p.mu.Lock()
		stopped := p.px == nil
		p.mu.Unlock()
		if stopped {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := p.Start(); err != nil {
		t.Fatal(err)
	}
	wg.Wait()

	p.mu.Lock()
	newSink := p.sinks[0]
	p.mu.Unlock()
	if err := newSink.Write([]byte(`{"ok":true}`)); err != nil {
		t.Fatalf("new Start sink was closed by prior Stop: %v", err)
	}
	if err := oldSink.Write([]byte(`{"stale":true}`)); err != os.ErrClosed {
		t.Fatalf("oldSink.Write err=%v, want os.ErrClosed", err)
	}
	p.Stop()
}

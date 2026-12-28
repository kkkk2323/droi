package updates

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
)

type blockingRelease struct {
	v       string
	entered chan struct{}
	release chan struct{}
	calls   atomic.Int32
}

func (r *blockingRelease) Version() string { return r.v }
func (r *blockingRelease) Notes() string   { return "notes" }
func (r *blockingRelease) Install(ctx context.Context, progress func(int64, int64)) error {
	r.calls.Add(1)
	select {
	case r.entered <- struct{}{}:
	default:
	}
	<-r.release
	progress(100, 100)
	return nil
}

func TestUpdaterCheckInstallSkipDoNotClobberDownloading(t *testing.T) {
	rel := &blockingRelease{
		v:       "2.0.0",
		entered: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	u := New(fakeSource{rel: rel})
	if st := u.Check(context.Background()); st.Status != Available {
		t.Fatalf("Check=%+v", st)
	}

	var mu sync.Mutex
	var clobbered, downloading bool
	u.OnChange(func(s State) {
		mu.Lock()
		defer mu.Unlock()
		if s.Status == Downloading {
			downloading = true
			return
		}
		if downloading && (s.Status == Idle || s.Status == Checking) {
			clobbered = true
		}
	})

	done := make(chan State, 1)
	go func() {
		done <- u.Install(context.Background())
	}()
	<-rel.entered

	// Concurrent Check, Install, and Skip while Downloading must not clobber Downloading.
	var wg sync.WaitGroup
	wg.Add(3)
	go func() { defer wg.Done(); _ = u.Check(context.Background()) }()
	go func() { defer wg.Done(); _ = u.Install(context.Background()) }()
	go func() { defer wg.Done(); u.Skip("2.0.0") }()
	wg.Wait()

	if st := u.State(); st.Status != Downloading {
		t.Fatalf("Downloading clobbered to %+v", st)
	}
	close(rel.release)
	final := <-done
	if final.Status != Ready {
		t.Fatalf("final=%+v, want Ready", final)
	}
	if rel.calls.Load() != 1 {
		t.Fatalf("rel.Install calls=%d, want 1", rel.calls.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	if clobbered {
		t.Fatal("OnChange observed Idle/Checking after Downloading started")
	}
}

type preflightSource struct {
	mu      sync.Mutex
	calls   int
	first   Release
	second  Release
	entered chan struct{}
	release chan struct{}
}

func (s *preflightSource) Check(ctx context.Context) (Release, error) {
	s.mu.Lock()
	s.calls++
	n := s.calls
	s.mu.Unlock()
	if n == 1 {
		return s.first, nil
	}
	if n == 2 {
		select {
		case s.entered <- struct{}{}:
		default:
		}
		<-s.release
		return s.second, nil
	}
	return s.second, nil
}

func (s *preflightSource) Calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// Concurrent Check, Install and Skip during Install's preflight must not
// clobber Checking or start a second install or check.
func TestUpdaterCheckInstallSkipDoNotClobberPreflight(t *testing.T) {
	oldRel := &blockingRelease{v: "1.0.0", entered: make(chan struct{}, 1), release: make(chan struct{})}
	newRel := &blockingRelease{v: "2.0.0", entered: make(chan struct{}, 1), release: make(chan struct{})}
	close(oldRel.release) // the cached release is never installed
	src := &preflightSource{
		first:   oldRel,
		second:  newRel,
		entered: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	u := New(src)
	if st := u.Check(context.Background()); st.Status != Available || st.Version != "1.0.0" {
		t.Fatalf("Check=%+v", st)
	}

	var mu sync.Mutex
	var clobbered bool
	u.OnChange(func(s State) {
		mu.Lock()
		defer mu.Unlock()
		if s.Status == Idle {
			clobbered = true
		}
	})

	done := make(chan State, 1)
	go func() {
		done <- u.Install(context.Background())
	}()
	<-src.entered
	if st := u.State(); st.Status != Checking {
		t.Fatalf("preflight state=%+v, want Checking", st)
	}

	var wg sync.WaitGroup
	wg.Add(3)
	go func() { defer wg.Done(); _ = u.Check(context.Background()) }()
	go func() { defer wg.Done(); _ = u.Install(context.Background()) }()
	// A Skip of another version leaves this preflight running; skipping the
	// version being installed aborts it (TestSkipDuringPreflightAbortsInstall).
	go func() { defer wg.Done(); u.Skip("0.9.0") }()
	wg.Wait()

	if st := u.State(); st.Status != Checking {
		t.Fatalf("preflight clobbered to %+v", st)
	}
	if src.Calls() != 2 {
		t.Fatalf("source checked %d times during preflight, want 2", src.Calls())
	}
	close(src.release)
	<-newRel.entered
	close(newRel.release)
	final := <-done
	if final.Status != Ready || final.Version != "2.0.0" {
		t.Fatalf("final=%+v, want Ready 2.0.0", final)
	}
	if newRel.calls.Load() != 1 {
		t.Fatalf("new release installed %d times, want 1", newRel.calls.Load())
	}
	if oldRel.calls.Load() != 0 {
		t.Fatalf("cached release installed %d times, want 0", oldRel.calls.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	if clobbered {
		t.Fatal("OnChange observed Idle during preflight/Downloading")
	}
}

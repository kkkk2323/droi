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
	var clobbered bool
	u.OnChange(func(s State) {
		mu.Lock()
		defer mu.Unlock()
		if s.Status == Idle || s.Status == Checking {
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
		t.Fatal("OnChange observed Idle/Checking during Downloading")
	}
}

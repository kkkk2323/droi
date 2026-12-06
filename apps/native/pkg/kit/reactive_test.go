package kit

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestSubscribeCoalescesAndUnsubscribesOnCleanup(t *testing.T) {
	show := ui.NewSignal(true)
	var (
		mu       sync.Mutex
		val      = 1
		listener func()
		unsubs   atomic.Int32
		reads    atomic.Int32
		gotSig   *ui.Signal[int]
	)
	read := func() int {
		reads.Add(1)
		mu.Lock()
		defer mu.Unlock()
		return val
	}
	sub := func(notify func()) func() {
		mu.Lock()
		listener = notify
		mu.Unlock()
		return func() { unsubs.Add(1) }
	}

	tt := ui.NewTester(func() {
		ui.Show(show, func() {
			sig := SubscribeComparable(read, sub)
			gotSig = sig
			ui.Textf("val=%d", sig)
		})
	}, 200, 80)
	tt.Frame()
	assertCleanGraph(t, tt)
	if !tt.HasText("val=1") {
		t.Fatalf("initial text missing: %q", tt.Texts())
	}

	// Simulate a burst of background notifications before the next UI frame.
	done := make(chan struct{})
	go func() {
		defer close(done)
		mu.Lock()
		fn := listener
		for i := 2; i <= 20; i++ {
			val = i
			fn()
		}
		mu.Unlock()
	}()
	<-done
	tt.Frame()
	if gotSig.Peek() != 20 || !tt.HasText("val=20") {
		t.Fatalf("coalesced value=%d texts=%q", gotSig.Peek(), tt.Texts())
	}
	if r := reads.Load(); r != 2 {
		t.Fatalf("expected 2 reads (init + 1 coalesced flush), got %d", r)
	}

	// Unmounting cancels the subscription and ignores late notifications.
	show.Set(false)
	tt.Frame()
	if unsubs.Load() != 1 {
		t.Fatalf("unsubs=%d want 1", unsubs.Load())
	}
	mu.Lock()
	val = 99
	listener()
	mu.Unlock()
	tt.Frame()
	if gotSig.Peek() != 20 {
		t.Fatalf("late notification mutated unmounted signal: %d", gotSig.Peek())
	}
}

func TestSubscribeValuesAndScopeAndClock(t *testing.T) {
	show := ui.NewSignal(true)
	var (
		mu      sync.Mutex
		emitVal func(string)
		sc      *Scope
		clock   *ui.Signal[time.Time]
		events  atomic.Int32
		emitEvt func()
	)
	tt := ui.NewTester(func() {
		ui.Show(show, func() {
			sc = NewScope()
			pushed := SubscribeValues("init", func(emit func(string)) func() {
				mu.Lock()
				emitVal = emit
				mu.Unlock()
				return func() {}
			}, func(a, b string) bool { return a == b })
			OnEvent(func(notify func()) func() {
				mu.Lock()
				emitEvt = notify
				mu.Unlock()
				return func() {}
			}, func() { events.Add(1) })
			clock = Clock(500 * time.Millisecond)
			ui.Text(pushed)
		})
	}, 200, 80)
	tt.Frame()
	assertCleanGraph(t, tt)

	mu.Lock()
	emitVal("first")
	emitVal("second")
	emitEvt()
	emitEvt()
	mu.Unlock()
	tt.Frame()
	if !tt.HasText("second") {
		t.Fatalf("expected coalesced 'second', got %q", tt.Texts())
	}
	if events.Load() != 1 {
		t.Fatalf("events=%d want 1", events.Load())
	}

	t0 := clock.Peek()
	tt.Advance(500 * time.Millisecond)
	if !clock.Peek().After(t0) {
		t.Fatalf("clock did not advance: t0=%v now=%v", t0, clock.Peek())
	}

	postedAfterUnmount := atomic.Bool{}
	ctxDone := make(chan struct{})
	sc.Go(func(ctx context.Context) {
		<-ctx.Done()
		close(ctxDone)
	})
	show.Set(false)
	tt.Frame()
	<-ctxDone
	sc.Post(func() { postedAfterUnmount.Store(true) })
	tt.Frame()
	if postedAfterUnmount.Load() {
		t.Fatal("Scope.Post ran after unmount")
	}
}

package kit

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
)

// Scope ties background goroutines and main-thread Post callbacks to the
// lifetime of the current MyGo component owner. When the component unmounts,
// Ctx is cancelled and any late Post calls become no-ops.
type Scope struct {
	c      *ui.Context
	ctx    context.Context
	cancel context.CancelFunc
	alive  atomic.Bool
}

// NewScope creates a Scope bound to the active component via ui.OnCleanup.
func NewScope() *Scope {
	ctx, cancel := context.WithCancel(context.Background())
	sc := &Scope{c: ui.Current(), ctx: ctx, cancel: cancel}
	sc.alive.Store(true)
	ui.OnCleanup(func() {
		sc.alive.Store(false)
		sc.cancel()
	})
	return sc
}

// Ctx returns a context cancelled when the owning component unmounts.
func (sc *Scope) Ctx() context.Context { return sc.ctx }

// Alive reports whether the owning component is still mounted.
func (sc *Scope) Alive() bool { return sc.alive.Load() }

// Post runs fn on the main UI thread if the owning component is still mounted.
func (sc *Scope) Post(fn func()) {
	if !sc.alive.Load() {
		return
	}
	sc.c.Post(func() {
		if sc.alive.Load() {
			fn()
		}
	})
}

// Go starts fn in a goroutine with sc.Ctx().
func (sc *Scope) Go(fn func(ctx context.Context)) { go fn(sc.ctx) }

// OnEvent bridges a background notification subscription to a main-thread
// handler, coalescing bursts into one c.Post and unsubscribing on cleanup.
func OnEvent(subscribe func(notify func()) (unsubscribe func()), handle func()) {
	c := ui.Current()
	var alive, pending atomic.Bool
	alive.Store(true)
	unsub := subscribe(func() {
		if !alive.Load() || !pending.CompareAndSwap(false, true) {
			return
		}
		c.Post(func() {
			pending.Store(false)
			if alive.Load() {
				handle()
			}
		})
	})
	ui.OnCleanup(func() {
		alive.Store(false)
		if unsub != nil {
			unsub()
		}
	})
}

// Subscribe bridges a pull-style subscription (such as host.Host.OnChange or
// store.Subscribe) into a MyGo ui.Signal[T]. Bursts coalesce into one
// main-thread read and the subscription is torn down automatically on cleanup.
func Subscribe[T any](read func() T, subscribe func(notify func()) (unsubscribe func()), equal func(a, b T) bool) *ui.Signal[T] {
	sig := ui.NewSignalFunc(read(), equal)
	OnEvent(subscribe, func() { sig.Set(read()) })
	return sig
}

// SubscribeComparable is Subscribe for comparable snapshot types using ==.
func SubscribeComparable[T comparable](read func() T, subscribe func(notify func()) (unsubscribe func())) *ui.Signal[T] {
	return Subscribe(read, subscribe, func(a, b T) bool { return a == b })
}

// SubscribeValues bridges a push-style subscription (such as updater.OnChange)
// into a MyGo ui.Signal[T], coalescing bursts to the latest pushed value.
func SubscribeValues[T any](initial T, subscribe func(emit func(T)) (unsubscribe func()), equal func(a, b T) bool) *ui.Signal[T] {
	var (
		mu     sync.Mutex
		latest = initial
	)
	return Subscribe(
		func() T {
			mu.Lock()
			defer mu.Unlock()
			return latest
		},
		func(notify func()) func() {
			return subscribe(func(v T) {
				mu.Lock()
				latest = v
				mu.Unlock()
				notify()
			})
		},
		equal,
	)
}

// Clock returns a signal holding the window clock time, updated every interval
// via Context.After (deterministic under Tester.Advance) and stopped on cleanup.
func Clock(interval time.Duration) *ui.Signal[time.Time] {
	c := ui.Current()
	sig := ui.NewSignal(c.Now())
	if interval <= 0 {
		return sig
	}
	alive := true
	var cancel func()
	var schedule func()
	schedule = func() {
		cancel = c.After(interval, func() {
			if !alive {
				return
			}
			sig.Set(c.Now())
			schedule()
		})
	}
	schedule()
	ui.OnCleanup(func() {
		alive = false
		if cancel != nil {
			cancel()
		}
	})
	return sig
}

// bindSignal returns a callback that writes v to sig and fans out to callbacks.
func bindSignal[T any](sig *ui.Signal[T], callbacks []func(T)) func(T) {
	return func(v T) {
		sig.Set(v)
		for _, fn := range callbacks {
			if fn != nil {
				fn(v)
			}
		}
	}
}

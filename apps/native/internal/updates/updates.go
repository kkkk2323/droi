// Package updates is the in-app update: the Desktop Shell's UpdateState
// (check → download → restart), driven by MyGo's updater, which installs
// signed builds, downloading only the delta from the running version when
// a release has one. The new version runs after a relaunch.
package updates

import (
	"context"
	"sync"
	"time"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
)

// installRefreshTimeout bounds the check Install makes before downloading,
// so a slow or offline network cannot block installing a cached release.
var installRefreshTimeout = 8 * time.Second

// Status is where an update is.
type Status string

const (
	Idle        Status = "idle"
	Checking    Status = "checking"
	UpToDate    Status = "up-to-date"
	Available   Status = "available"
	Downloading Status = "downloading"
	Ready       Status = "ready"
	Failed      Status = "error"
)

// State is the Shell's UpdateState.
type State struct {
	Status  Status
	Version string
	// Notes are the release's, in Markdown, while it is available,
	// downloads or is installed.
	Notes string
	// Percent is the download's, 0 to 100.
	Percent int
	// Message says why it failed.
	Message string
}

// Release is a newer version found by a check.
type Release interface {
	Version() string
	// Notes say what changed, in Markdown.
	Notes() string
	// Install downloads, verifies and puts the release in place of the
	// app; progress reports the bytes downloaded of total.
	Install(ctx context.Context, progress func(downloaded, total int64)) error
}

// Source finds releases newer than the running app; nil and no error when
// there is none.
type Source interface {
	Check(ctx context.Context) (Release, error)
}

// Updater walks one update through its states. Its methods are safe from
// any goroutine; OnChange hears every new state.
type Updater struct {
	src Source

	mu      sync.Mutex
	state   State
	release Release
	// skipped is the version background checks pass over.
	skipped string
	// automatic is whether background checks install what they find, for
	// the app to restart into once idle. Off, a release waits for the
	// user's Update or Skip this version.
	automatic bool
	// checking is whether a source Check is in flight (a manual Check, a
	// background refresh or Install's preflight); installing is whether an
	// Install is in flight, including its preflight.
	checking   bool
	installing bool
	// quietDone is closed when the quiet background recheck of an Available
	// release finishes; waitingInstall is whether Install is waiting for it.
	quietDone      chan struct{}
	waitingInstall bool
	listeners      []func(State)
}

func New(src Source) *Updater { return &Updater{src: src, state: State{Status: Idle}} }

func (u *Updater) State() State {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.state
}

// OnChange adds a listener for new states.
func (u *Updater) OnChange(fn func(State)) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.listeners = append(u.listeners, fn)
}

func (u *Updater) setLocked(s State) []func(State) {
	u.state = s
	return append([]func(State){}, u.listeners...)
}

func notify(ls []func(State), s State) {
	for _, fn := range ls {
		fn(s)
	}
}

// Check looks for a release, unless one is downloading or installed.
func (u *Updater) Check(ctx context.Context) State {
	s, _ := u.check(ctx)
	return s
}

func (u *Updater) check(ctx context.Context) (State, Release) {
	u.mu.Lock()
	if u.checking || u.installing {
		s := u.state
		u.mu.Unlock()
		return s, nil
	}
	if st := u.state.Status; st == Checking || st == Downloading || st == Ready {
		s := u.state
		u.mu.Unlock()
		return s, nil
	}
	u.checking = true
	ls := u.setLocked(State{Status: Checking})
	u.mu.Unlock()
	notify(ls, State{Status: Checking})

	rel, err := u.src.Check(ctx)
	u.mu.Lock()
	u.checking = false
	if u.state.Status != Checking {
		s := u.state
		u.mu.Unlock()
		return s, nil
	}
	var next State
	switch {
	case err != nil:
		next = State{Status: Failed, Message: l10n.L("Could not check for updates: %s", err.Error())}
	case rel == nil:
		u.release = nil
		next = State{Status: UpToDate}
	default:
		u.release = rel
		next = State{Status: Available, Version: rel.Version(), Notes: rel.Notes()}
	}
	ls = u.setLocked(next)
	u.mu.Unlock()
	notify(ls, next)
	return next, rel
}

// Install checks once more for the latest release, then downloads it and
// puts it in place; the app runs it after a relaunch. The check has a short
// timeout and falls back to the cached release when it fails, so a network
// hiccup does not block installing. If a quiet background recheck is in
// flight while the release is Available, Install waits for it and reuses
// its result instead of dropping the click.
func (u *Updater) Install(ctx context.Context) State {
	u.mu.Lock()
	cached := u.release
	if cached == nil || u.installing ||
		u.state.Status == Checking || u.state.Status == Downloading || u.state.Status == Ready {
		s := u.state
		u.mu.Unlock()
		return s
	}
	if ctx.Err() != nil {
		s := u.state
		u.mu.Unlock()
		return s
	}
	if u.checking && u.quietDone != nil {
		u.installing = true
		u.waitingInstall = true
		done := u.quietDone
		u.mu.Unlock()

		timer := time.NewTimer(installRefreshTimeout)
		defer timer.Stop()
		finished := false
		select {
		case <-done:
			finished = true
		case <-ctx.Done():
			u.mu.Lock()
			u.waitingInstall = false
			u.installing = false
			s := u.state
			u.mu.Unlock()
			return s
		case <-timer.C:
		}

		u.mu.Lock()
		u.waitingInstall = false
		if ctx.Err() != nil {
			u.installing = false
			s := u.state
			u.mu.Unlock()
			return s
		}
		if !finished && u.quietDone == done {
			// The quiet check is still running; install the cached release
			// now and let its late result be discarded.
			rel := u.release
			if rel == nil {
				rel = cached
			}
			return u.downloadLocked(ctx, rel)
		}
		if u.state.Status == UpToDate && u.release == nil {
			u.installing = false
			s := u.state
			u.mu.Unlock()
			return s
		}
		rel := u.release
		if rel == nil {
			rel = cached
		}
		return u.downloadLocked(ctx, rel)
	}
	prev := u.state
	u.installing = true
	u.checking = true
	ls := u.setLocked(State{Status: Checking})
	u.mu.Unlock()
	notify(ls, State{Status: Checking})

	checkCtx, cancel := context.WithTimeout(ctx, installRefreshTimeout)
	fresh, err := u.src.Check(checkCtx)
	cancel()

	u.mu.Lock()
	u.checking = false
	if u.state.Status != Checking {
		u.installing = false
		s := u.state
		u.mu.Unlock()
		return s
	}
	if ctx.Err() != nil {
		u.installing = false
		ls = u.setLocked(prev)
		u.mu.Unlock()
		notify(ls, prev)
		return prev
	}
	rel := cached
	if err == nil {
		if fresh == nil {
			u.installing = false
			u.release = nil
			next := State{Status: UpToDate}
			ls = u.setLocked(next)
			u.mu.Unlock()
			notify(ls, next)
			return next
		}
		rel = fresh
		u.release = fresh
	}
	return u.downloadLocked(ctx, rel)
}

// downloadLocked starts installing rel and returns the final state. It
// expects u.mu held and u.installing set.
func (u *Updater) downloadLocked(ctx context.Context, rel Release) State {
	v, notes := rel.Version(), rel.Notes()
	downloading := State{Status: Downloading, Version: v, Notes: notes}
	ls := u.setLocked(downloading)
	u.mu.Unlock()
	notify(ls, downloading)

	last := -1
	err := rel.Install(ctx, func(done, total int64) {
		if total <= 0 {
			return
		}
		if p := int(done * 100 / total); p != last {
			last = p
			u.mu.Lock()
			if u.state.Status != Downloading {
				u.mu.Unlock()
				return
			}
			st := State{Status: Downloading, Version: v, Notes: notes, Percent: p}
			ls := u.setLocked(st)
			u.mu.Unlock()
			notify(ls, st)
		}
	})
	u.mu.Lock()
	u.installing = false
	var next State
	if err != nil {
		next = State{Status: Failed, Message: l10n.L("The update did not install: %s", err.Error())}
	} else {
		next = State{Status: Ready, Version: v, Notes: notes}
	}
	ls = u.setLocked(next)
	u.mu.Unlock()
	notify(ls, next)
	return next
}

// SetAutomatic turns automatic installs on or off.
func (u *Updater) SetAutomatic(on bool) {
	u.mu.Lock()
	u.automatic = on
	u.mu.Unlock()
}

// Automatic is whether background checks install what they find.
func (u *Updater) Automatic() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.automatic
}

// BackgroundCheck is a scheduled check. It passes over a skipped version
// and installs the release it finds only when updates are automatic;
// otherwise the release waits, Available, for the user.
//
// While a release is Available, the recheck stays quiet: a failure keeps
// that release, and finding the same version changes nothing visible. A
// newer version replaces it, so a long-running app catches up even if the
// user has not installed the earlier one yet.
func (u *Updater) BackgroundCheck(ctx context.Context) State {
	u.mu.Lock()
	if u.checking || u.installing ||
		u.state.Status == Checking || u.state.Status == Downloading || u.state.Status == Ready {
		s := u.state
		u.mu.Unlock()
		return s
	}
	if u.state.Status == Available {
		u.checking = true
		done := make(chan struct{})
		u.quietDone = done
		prev := u.state
		u.mu.Unlock()

		rel, err := u.src.Check(ctx)
		u.mu.Lock()
		u.checking = false
		u.quietDone = nil
		waiting := u.waitingInstall
		abandoned := !waiting && (u.installing || u.state.Status != Available && u.state.Status != Idle)
		if err != nil || abandoned {
			u.mu.Unlock()
			close(done)
			return u.State()
		}
		if rel == nil {
			u.release = nil
			next := State{Status: UpToDate}
			ls := u.setLocked(next)
			u.mu.Unlock()
			notify(ls, next)
			close(done)
			return next
		}
		u.release = rel
		s := u.state
		if rel.Version() != prev.Version {
			next := State{Status: Available, Version: rel.Version(), Notes: rel.Notes()}
			ls := u.setLocked(next)
			u.mu.Unlock()
			notify(ls, next)
			s = next
		} else {
			u.mu.Unlock()
		}
		close(done)
		if waiting {
			return u.State()
		}
		if s.Status != Available {
			return s
		}
		return u.afterBackgroundAvailable(ctx, s, rel)
	}
	u.mu.Unlock()

	s, rel := u.check(ctx)
	if s.Status != Available || rel == nil {
		return s
	}
	return u.afterBackgroundAvailable(ctx, s, rel)
}

// afterBackgroundAvailable handles an Available release a background check
// found: a skipped one goes back to Idle, and an automatic updater installs
// the release the check just fetched without checking again.
func (u *Updater) afterBackgroundAvailable(ctx context.Context, s State, rel Release) State {
	u.mu.Lock()
	skipped, automatic := s.Version == u.skipped, u.automatic
	if skipped {
		if u.state.Status == Available && u.state.Version == s.Version {
			ls := u.setLocked(State{Status: Idle})
			u.mu.Unlock()
			notify(ls, State{Status: Idle})
			return u.State()
		}
		u.mu.Unlock()
		return u.State()
	}
	u.mu.Unlock()
	if !automatic {
		return s
	}
	u.mu.Lock()
	if u.installing || u.checking || u.state.Status != Available || rel == nil {
		st := u.state
		u.mu.Unlock()
		return st
	}
	u.installing = true
	return u.downloadLocked(ctx, rel)
}

// Skip keeps background checks from offering or installing version, as
// Skip this version asks; a check by hand still offers it.
func (u *Updater) Skip(version string) {
	u.mu.Lock()
	u.skipped = version
	if version != "" && u.state.Status == Available && u.state.Version == version {
		ls := u.setLocked(State{Status: Idle})
		u.mu.Unlock()
		notify(ls, State{Status: Idle})
		return
	}
	u.mu.Unlock()
}

// ShouldRecheck is whether the hourly check may run: not while a check,
// download or install is under way, or an installed release waits for a
// restart. An Available release is rechecked so it can move to a newer one.
func ShouldRecheck(s State) bool {
	switch s.Status {
	case Downloading, Ready, Checking:
		return false
	}
	return true
}

// Package updates is the in-app update: the Desktop Shell's UpdateState
// (check → download → restart), driven by MyGo's updater, which installs
// signed builds, downloading only the delta from the running version when
// a release has one. The new version runs after a relaunch.
package updates

import (
	"context"
	"sync"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
)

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
	listeners []func(State)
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

func (u *Updater) set(s State) {
	u.mu.Lock()
	ls := u.setLocked(s)
	u.mu.Unlock()
	notify(ls, s)
}

// Check looks for a release, unless one is downloading or installed.
func (u *Updater) Check(ctx context.Context) State {
	u.mu.Lock()
	if st := u.state.Status; st == Checking || st == Downloading || st == Ready {
		s := u.state
		u.mu.Unlock()
		return s
	}
	ls := u.setLocked(State{Status: Checking})
	u.mu.Unlock()
	notify(ls, State{Status: Checking})

	rel, err := u.src.Check(ctx)
	u.mu.Lock()
	if u.state.Status != Checking {
		s := u.state
		u.mu.Unlock()
		return s
	}
	var next State
	switch {
	case err != nil:
		next = State{Status: Failed, Message: l10n.L("Could not check for updates: %s", err.Error())}
	case rel == nil:
		next = State{Status: UpToDate}
	default:
		u.release = rel
		next = State{Status: Available, Version: rel.Version(), Notes: rel.Notes()}
	}
	ls = u.setLocked(next)
	u.mu.Unlock()
	notify(ls, next)
	return next
}

// Install downloads the release Check found and puts it in place; the app
// runs it after a relaunch.
func (u *Updater) Install(ctx context.Context) State {
	u.mu.Lock()
	rel := u.release
	if rel == nil || u.state.Status == Checking || u.state.Status == Downloading || u.state.Status == Ready {
		s := u.state
		u.mu.Unlock()
		return s
	}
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
	if err != nil {
		u.set(State{Status: Failed, Message: l10n.L("The update did not install: %s", err.Error())})
		return u.State()
	}
	u.set(State{Status: Ready, Version: v, Notes: notes})
	return u.State()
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
func (u *Updater) BackgroundCheck(ctx context.Context) State {
	s := u.Check(ctx)
	if s.Status != Available {
		return s
	}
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
	return u.Install(ctx)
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

// ShouldRecheck is whether the hourly check may run: not while a release
// waits for the user, downloads or is installed.
func ShouldRecheck(s State) bool {
	switch s.Status {
	case Available, Downloading, Ready, Checking:
		return false
	}
	return true
}

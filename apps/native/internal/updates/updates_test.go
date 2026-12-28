package updates

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeRelease struct {
	v        string
	notes    string
	err      error
	installs *atomic.Int32
}

func (r fakeRelease) Version() string { return r.v }
func (r fakeRelease) Notes() string {
	if r.notes != "" {
		return r.notes
	}
	return "- Faster"
}
func (r fakeRelease) Install(_ context.Context, progress func(int64, int64)) error {
	if r.installs != nil {
		r.installs.Add(1)
	}
	progress(50, 100)
	progress(100, 100)
	return r.err
}

type fakeSource struct {
	rel Release
	err error
}

func (s fakeSource) Check(context.Context) (Release, error) { return s.rel, s.err }

func TestUpdaterWalksCheckDownloadReady(t *testing.T) {
	u := New(fakeSource{rel: fakeRelease{v: "1.34.0"}})
	var seen []Status
	var percents []int
	u.OnChange(func(s State) {
		seen = append(seen, s.Status)
		if s.Status == Downloading {
			percents = append(percents, s.Percent)
		}
	})
	if s := u.Check(context.Background()); s.Status != Available || s.Version != "1.34.0" {
		t.Fatalf("check: %+v", s)
	}
	if s := u.Install(context.Background()); s.Status != Ready {
		t.Fatalf("install: %+v", s)
	}
	want := []Status{Checking, Available, Checking, Downloading, Downloading, Downloading, Ready}
	if len(seen) != len(want) {
		t.Fatalf("states %v, want %v", seen, want)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("states %v, want %v", seen, want)
		}
	}
	if len(percents) != 3 || percents[2] != 100 {
		t.Errorf("percents %v", percents)
	}
	// An installed release is not checked over.
	if s := u.Check(context.Background()); s.Status != Ready {
		t.Errorf("check after ready: %+v", s)
	}
	if ShouldRecheck(u.State()) {
		t.Error("no recheck once ready")
	}
}

// A background check installs what it finds only when updates are
// automatic; otherwise the release waits for the user.
func TestABackgroundCheckInstallsOnlyWhenAutomatic(t *testing.T) {
	asks := New(fakeSource{rel: fakeRelease{v: "1.34.0"}})
	if s := asks.BackgroundCheck(context.Background()); s.Status != Available || s.Version != "1.34.0" {
		t.Errorf("not automatic: %+v", s)
	}
	auto := New(fakeSource{rel: fakeRelease{v: "1.34.0"}})
	auto.SetAutomatic(true)
	if s := auto.BackgroundCheck(context.Background()); s.Status != Ready || s.Version != "1.34.0" {
		t.Errorf("automatic: %+v", s)
	}
	if s := New(fakeSource{}).BackgroundCheck(context.Background()); s.Status != UpToDate {
		t.Errorf("none: %+v", s)
	}
}

func TestUpdaterSaysWhatFailed(t *testing.T) {
	if s := New(fakeSource{}).Check(context.Background()); s.Status != UpToDate {
		t.Errorf("no release: %+v", s)
	}
	if s := New(fakeSource{err: errors.New("offline")}).Check(context.Background()); s.Status != Failed || s.Message == "" {
		t.Errorf("check error: %+v", s)
	}
	u := New(fakeSource{rel: fakeRelease{v: "2", err: errors.New("bad signature")}})
	u.Check(context.Background())
	if s := u.Install(context.Background()); s.Status != Failed || !ShouldRecheck(s) {
		t.Errorf("install error: %+v", s)
	}
}

// A skipped version is passed over by the background check, which can
// then find a newer one; a check by hand still offers it.
func TestSkippedVersion(t *testing.T) {
	u := New(fakeSource{rel: fakeRelease{v: "1.34.0"}})
	u.SetAutomatic(true)
	u.Skip("1.34.0")
	if s := u.BackgroundCheck(context.Background()); s.Status != Idle || !ShouldRecheck(s) {
		t.Fatalf("the background check went to %+v", s)
	}
	if s := u.Check(context.Background()); s.Status != Available || s.Version != "1.34.0" || s.Notes != "- Faster" {
		t.Fatalf("a check by hand found %+v", s)
	}
	u.Skip("1.34.0")
	if s := u.State(); s.Status != Idle {
		t.Fatalf("skipping the available version left %+v", s)
	}
	u.Skip("1.33.0")
	if s := u.BackgroundCheck(context.Background()); s.Status != Ready || s.Notes != "- Faster" {
		t.Fatalf("another skipped version kept 1.34.0 from installing: %+v", s)
	}
}

type funcSource struct {
	mu    sync.Mutex
	calls int
	fn    func(ctx context.Context, n int) (Release, error)
}

func (s *funcSource) Check(ctx context.Context) (Release, error) {
	s.mu.Lock()
	s.calls++
	n, fn := s.calls, s.fn
	s.mu.Unlock()
	return fn(ctx, n)
}

func (s *funcSource) Calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// An Available release is rechecked hourly: the same version and a failed
// check stay quiet, while a newer version replaces it.
func TestAvailableRecheckStaysQuietOrUpgrades(t *testing.T) {
	src := &funcSource{fn: func(_ context.Context, n int) (Release, error) {
		switch n {
		case 1, 2:
			return fakeRelease{v: "1.0.0", notes: "old notes"}, nil
		case 3:
			return nil, errors.New("offline")
		default:
			return fakeRelease{v: "2.0.0", notes: "new notes"}, nil
		}
	}}
	u := New(src)
	if s := u.Check(context.Background()); s.Status != Available || s.Version != "1.0.0" || s.Notes != "old notes" {
		t.Fatalf("check: %+v", s)
	}
	if !ShouldRecheck(u.State()) {
		t.Fatal("Available is not rechecked")
	}
	var events atomic.Int32
	u.OnChange(func(State) { events.Add(1) })
	before := events.Load()
	if s := u.BackgroundCheck(context.Background()); s.Status != Available || s.Version != "1.0.0" || s.Notes != "old notes" {
		t.Fatalf("same version changed state: %+v", s)
	}
	if events.Load() != before {
		t.Fatalf("same version notified %d times", events.Load()-before)
	}
	if s := u.BackgroundCheck(context.Background()); s.Status != Available || s.Version != "1.0.0" || s.Notes != "old notes" {
		t.Fatalf("failed recheck lost Available: %+v", s)
	}
	if events.Load() != before {
		t.Fatalf("failed recheck notified %d times", events.Load()-before)
	}
	if s := u.BackgroundCheck(context.Background()); s.Status != Available || s.Version != "2.0.0" || s.Notes != "new notes" {
		t.Fatalf("newer version not offered: %+v", s)
	}
	if events.Load() == before {
		t.Fatal("newer version did not notify")
	}
}

// Skipping one version does not hide a newer one found later.
func TestSkippedVersionDoesNotHideANewerOne(t *testing.T) {
	src := &funcSource{fn: func(_ context.Context, n int) (Release, error) {
		if n == 1 {
			return fakeRelease{v: "1.0.0"}, nil
		}
		return fakeRelease{v: "2.0.0", notes: "new"}, nil
	}}
	u := New(src)
	u.Check(context.Background())
	u.Skip("1.0.0")
	if s := u.State(); s.Status != Idle {
		t.Fatalf("skip left %+v", s)
	}
	if s := u.BackgroundCheck(context.Background()); s.Status != Available || s.Version != "2.0.0" || s.Notes != "new" {
		t.Fatalf("newer version after skipping 1.0.0: %+v", s)
	}
}

// Install checks once for the latest release first and installs that one
// when it is newer than the cached release.
func TestInstallRefreshesToLatestRelease(t *testing.T) {
	src := &funcSource{fn: func(_ context.Context, n int) (Release, error) {
		if n == 1 {
			return fakeRelease{v: "1.0.0", notes: "old"}, nil
		}
		return fakeRelease{v: "2.0.0", notes: "new"}, nil
	}}
	u := New(src)
	u.Check(context.Background())
	var seen []State
	u.OnChange(func(s State) { seen = append(seen, s) })
	s := u.Install(context.Background())
	if s.Status != Ready || s.Version != "2.0.0" || s.Notes != "new" {
		t.Fatalf("install: %+v", s)
	}
	if src.Calls() != 2 {
		t.Fatalf("source checked %d times, want 2", src.Calls())
	}
	var sawChecking, sawDownloading bool
	for _, st := range seen {
		if st.Status == Checking {
			sawChecking = true
		}
		if st.Status == Downloading && st.Version == "2.0.0" {
			sawDownloading = true
		}
	}
	if !sawChecking || !sawDownloading {
		t.Fatalf("states %+v", seen)
	}
}

// A failed or timed-out preflight falls back to the cached release.
func TestInstallFallsBackWhenRefreshFailsOrTimesOut(t *testing.T) {
	t.Run("error", func(t *testing.T) {
		src := &funcSource{fn: func(_ context.Context, n int) (Release, error) {
			if n == 1 {
				return fakeRelease{v: "1.0.0", notes: "cached"}, nil
			}
			return nil, errors.New("offline")
		}}
		u := New(src)
		u.Check(context.Background())
		if s := u.Install(context.Background()); s.Status != Ready || s.Version != "1.0.0" || s.Notes != "cached" {
			t.Fatalf("install after failed refresh: %+v", s)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		old := installRefreshTimeout
		installRefreshTimeout = 20 * time.Millisecond
		t.Cleanup(func() { installRefreshTimeout = old })
		src := &funcSource{fn: func(ctx context.Context, n int) (Release, error) {
			if n == 1 {
				return fakeRelease{v: "1.0.0"}, nil
			}
			<-ctx.Done()
			return nil, ctx.Err()
		}}
		u := New(src)
		u.Check(context.Background())
		if s := u.Install(context.Background()); s.Status != Ready || s.Version != "1.0.0" {
			t.Fatalf("install after timed-out refresh: %+v", s)
		}
	})
}

// When the refresh finds no newer release, Install stops at UpToDate.
func TestInstallRefreshFindingNoneGoesUpToDate(t *testing.T) {
	var installs atomic.Int32
	src := &funcSource{fn: func(_ context.Context, n int) (Release, error) {
		if n == 1 {
			return fakeRelease{v: "1.0.0", installs: &installs}, nil
		}
		return nil, nil
	}}
	u := New(src)
	u.Check(context.Background())
	if s := u.Install(context.Background()); s.Status != UpToDate {
		t.Fatalf("install after empty refresh: %+v", s)
	}
	if installs.Load() != 0 {
		t.Fatalf("installed %d times", installs.Load())
	}
	if s := u.State(); s.Status != UpToDate {
		t.Fatalf("state: %+v", s)
	}
}

// Automatic installs right after a background check reuse that check
// instead of making a second request.
func TestAutomaticBackgroundInstallDoesNotRecheck(t *testing.T) {
	src := &funcSource{fn: func(context.Context, int) (Release, error) {
		return fakeRelease{v: "1.0.0"}, nil
	}}
	u := New(src)
	u.SetAutomatic(true)
	if s := u.BackgroundCheck(context.Background()); s.Status != Ready || s.Version != "1.0.0" {
		t.Fatalf("background install: %+v", s)
	}
	if src.Calls() != 1 {
		t.Fatalf("source checked %d times, want 1", src.Calls())
	}
}

// Clicking Update while the quiet background recheck is still running
// waits for it, installs the release it finds, and never installs twice
// when automatic updates are on.
func TestInstallDuringQuietBackgroundCheckWaitsAndInstalls(t *testing.T) {
	var firstInstalls, secondInstalls atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	src := &funcSource{fn: func(_ context.Context, n int) (Release, error) {
		if n == 1 {
			return fakeRelease{v: "1.0.0", installs: &firstInstalls}, nil
		}
		if n == 2 {
			close(entered)
			<-release
			return fakeRelease{v: "2.0.0", notes: "new", installs: &secondInstalls}, nil
		}
		return fakeRelease{v: "2.0.0", notes: "new", installs: &secondInstalls}, nil
	}}
	u := New(src)
	u.SetAutomatic(true)
	if s := u.Check(context.Background()); s.Status != Available || s.Version != "1.0.0" {
		t.Fatalf("check: %+v", s)
	}
	bgDone := make(chan State, 1)
	go func() { bgDone <- u.BackgroundCheck(context.Background()) }()
	<-entered
	if s := u.State(); s.Status != Available || s.Version != "1.0.0" {
		t.Fatalf("quiet check changed state: %+v", s)
	}

	u.waitSignal = make(chan struct{}, 1)
	installDone := make(chan State, 1)
	go func() { installDone <- u.Install(context.Background()) }()
	<-u.waitSignal
	if s := u.State(); s.Status != Available {
		t.Fatalf("state during wait: %+v", s)
	}
	close(release)
	final := <-installDone
	<-bgDone
	if final.Status != Ready || final.Version != "2.0.0" || final.Notes != "new" {
		t.Fatalf("final=%+v, want Ready 2.0.0", final)
	}
	if src.Calls() != 2 {
		t.Fatalf("source checked %d times, want 2", src.Calls())
	}
	if firstInstalls.Load() != 0 || secondInstalls.Load() != 1 {
		t.Fatalf("installs first=%d second=%d, want 0 and 1", firstInstalls.Load(), secondInstalls.Load())
	}
	assertInstallFlagsClear(t, u)
}

func assertInstallFlagsClear(t *testing.T, u *Updater) {
	t.Helper()
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.installing || u.waitingInstall || u.installAbort != nil || u.installVersion != "" {
		t.Fatalf("install flags left set: installing=%v waiting=%v abort=%v version=%q",
			u.installing, u.waitingInstall, u.installAbort != nil, u.installVersion)
	}
}

// Waiting for the quiet check handles the same version, nil and an error.
func TestInstallDuringQuietWaitResults(t *testing.T) {
	cases := []struct {
		name    string
		result  func(*atomic.Int32) (Release, error)
		status  Status
		version string
		install int32
	}{
		{
			name: "same version",
			result: func(installs *atomic.Int32) (Release, error) {
				return fakeRelease{v: "1.0.0", notes: "new notes", installs: installs}, nil
			},
			status:  Ready,
			version: "1.0.0",
			install: 1,
		},
		{
			name:   "nil",
			result: func(*atomic.Int32) (Release, error) { return nil, nil },
			status: UpToDate,
		},
		{
			name: "error",
			result: func(*atomic.Int32) (Release, error) {
				return nil, errors.New("offline")
			},
			status:  Ready,
			version: "1.0.0",
			install: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var installs atomic.Int32
			entered := make(chan struct{})
			release := make(chan struct{})
			src := &funcSource{fn: func(_ context.Context, n int) (Release, error) {
				if n == 1 {
					return fakeRelease{v: "1.0.0", installs: &installs}, nil
				}
				close(entered)
				<-release
				return tc.result(&installs)
			}}
			u := New(src)
			u.Check(context.Background())
			bgDone := make(chan State, 1)
			go func() { bgDone <- u.BackgroundCheck(context.Background()) }()
			<-entered

			u.waitSignal = make(chan struct{}, 1)
			installDone := make(chan State, 1)
			go func() { installDone <- u.Install(context.Background()) }()
			<-u.waitSignal
			close(release)
			final := <-installDone
			<-bgDone
			if final.Status != tc.status || final.Version != tc.version {
				t.Fatalf("final=%+v, want %s %q", final, tc.status, tc.version)
			}
			if installs.Load() != tc.install {
				t.Fatalf("installed %d times, want %d", installs.Load(), tc.install)
			}
			if src.Calls() != 2 {
				t.Fatalf("source checked %d times, want 2", src.Calls())
			}
			assertInstallFlagsClear(t, u)
		})
	}
}

// Skipping the version while Install waits cancels it. A newer release
// found by the same check is offered again, not installed automatically.
func TestSkipDuringQuietWaitAbortsInstall(t *testing.T) {
	t.Run("same version", func(t *testing.T) {
		var installs atomic.Int32
		entered := make(chan struct{})
		release := make(chan struct{})
		src := &funcSource{fn: func(_ context.Context, n int) (Release, error) {
			if n == 1 {
				return fakeRelease{v: "1.0.0", installs: &installs}, nil
			}
			close(entered)
			<-release
			return fakeRelease{v: "1.0.0", installs: &installs}, nil
		}}
		u := New(src)
		u.SetAutomatic(true)
		u.Check(context.Background())
		bgDone := make(chan State, 1)
		go func() { bgDone <- u.BackgroundCheck(context.Background()) }()
		<-entered

		u.waitSignal = make(chan struct{}, 1)
		installDone := make(chan State, 1)
		go func() { installDone <- u.Install(context.Background()) }()
		<-u.waitSignal
		u.Skip("1.0.0")
		if s := <-installDone; s.Status != Idle {
			t.Fatalf("install after skip: %+v", s)
		}
		close(release)
		<-bgDone
		if s := u.State(); s.Status != Idle {
			t.Fatalf("state after quiet result: %+v", s)
		}
		if installs.Load() != 0 {
			t.Fatalf("installed %d times", installs.Load())
		}
		assertInstallFlagsClear(t, u)
	})
	t.Run("newer version", func(t *testing.T) {
		var installs atomic.Int32
		entered := make(chan struct{})
		release := make(chan struct{})
		src := &funcSource{fn: func(_ context.Context, n int) (Release, error) {
			if n == 1 {
				return fakeRelease{v: "1.0.0", installs: &installs}, nil
			}
			close(entered)
			<-release
			return fakeRelease{v: "2.0.0", notes: "new", installs: &installs}, nil
		}}
		u := New(src)
		u.SetAutomatic(true)
		u.Check(context.Background())
		bgDone := make(chan State, 1)
		go func() { bgDone <- u.BackgroundCheck(context.Background()) }()
		<-entered

		u.waitSignal = make(chan struct{}, 1)
		installDone := make(chan State, 1)
		go func() { installDone <- u.Install(context.Background()) }()
		<-u.waitSignal
		u.Skip("1.0.0")
		if s := <-installDone; s.Status != Idle {
			t.Fatalf("install after skip: %+v", s)
		}
		close(release)
		<-bgDone
		if s := u.State(); s.Status != Available || s.Version != "2.0.0" || s.Notes != "new" {
			t.Fatalf("newer release after skip: %+v", s)
		}
		if installs.Load() != 0 {
			t.Fatalf("installed %d times", installs.Load())
		}
		assertInstallFlagsClear(t, u)
	})
}

// Skipping during Install's preflight aborts it and leaves Idle, even if
// the source ignores the canceled request.
func TestSkipDuringPreflightAbortsInstall(t *testing.T) {
	var installs atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	src := &funcSource{fn: func(_ context.Context, n int) (Release, error) {
		if n == 1 {
			return fakeRelease{v: "1.0.0", installs: &installs}, nil
		}
		close(entered)
		<-release
		return fakeRelease{v: "2.0.0", installs: &installs}, nil
	}}
	u := New(src)
	u.Check(context.Background())
	installDone := make(chan State, 1)
	go func() { installDone <- u.Install(context.Background()) }()
	<-entered
	if s := u.State(); s.Status != Checking {
		t.Fatalf("state during preflight: %+v", s)
	}
	u.Skip("1.0.0")
	if s := u.State(); s.Status != Idle {
		t.Fatalf("state after skip: %+v", s)
	}
	select {
	case s := <-installDone:
		if s.Status != Idle {
			t.Fatalf("install after skip: %+v", s)
		}
	case <-time.After(time.Second):
		t.Fatal("Install did not return after Skip")
	}
	close(release)
	if installs.Load() != 0 {
		t.Fatalf("installed %d times", installs.Load())
	}
	assertInstallFlagsClear(t, u)
}

// Two concurrent manual Install calls and a concurrent Check during the
// quiet wait: only the first Install proceeds.
func TestConcurrentInstallsAndCheckDuringQuietWait(t *testing.T) {
	var firstInstalls, secondInstalls atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	src := &funcSource{fn: func(_ context.Context, n int) (Release, error) {
		if n == 1 {
			return fakeRelease{v: "1.0.0", installs: &firstInstalls}, nil
		}
		if n == 2 {
			close(entered)
			<-release
			return fakeRelease{v: "2.0.0", installs: &secondInstalls}, nil
		}
		return fakeRelease{v: "2.0.0", installs: &secondInstalls}, nil
	}}
	u := New(src)
	u.Check(context.Background())
	bgDone := make(chan State, 1)
	go func() { bgDone <- u.BackgroundCheck(context.Background()) }()
	<-entered

	u.waitSignal = make(chan struct{}, 1)
	installDone := make(chan State, 1)
	go func() { installDone <- u.Install(context.Background()) }()
	<-u.waitSignal
	if s := u.Install(context.Background()); s.Status != Available {
		t.Fatalf("second Install=%+v, want Available", s)
	}
	if s := u.Check(context.Background()); s.Status != Available {
		t.Fatalf("Check during wait=%+v, want Available", s)
	}
	if src.Calls() != 2 {
		t.Fatalf("source checked %d times during wait, want 2", src.Calls())
	}
	close(release)
	final := <-installDone
	<-bgDone
	if final.Status != Ready || final.Version != "2.0.0" {
		t.Fatalf("final=%+v, want Ready 2.0.0", final)
	}
	if firstInstalls.Load() != 0 || secondInstalls.Load() != 1 {
		t.Fatalf("installs first=%d second=%d, want 0 and 1", firstInstalls.Load(), secondInstalls.Load())
	}
	assertInstallFlagsClear(t, u)
}

// A quiet result arriving while the fallback download is still running is
// discarded instead of clobbering Downloading.
func TestLateQuietResultDuringDownloadingIsDiscarded(t *testing.T) {
	old := installRefreshTimeout
	installRefreshTimeout = 30 * time.Millisecond
	t.Cleanup(func() { installRefreshTimeout = old })

	first := &blockingRelease{v: "1.0.0", entered: make(chan struct{}, 1), release: make(chan struct{})}
	second := &blockingRelease{v: "2.0.0", entered: make(chan struct{}, 1), release: make(chan struct{})}
	close(second.release)
	entered := make(chan struct{})
	bgRelease := make(chan struct{})
	src := &funcSource{fn: func(_ context.Context, n int) (Release, error) {
		if n == 1 {
			return first, nil
		}
		close(entered)
		<-bgRelease
		return second, nil
	}}
	u := New(src)
	u.Check(context.Background())
	bgDone := make(chan State, 1)
	go func() { bgDone <- u.BackgroundCheck(context.Background()) }()
	<-entered

	installDone := make(chan State, 1)
	go func() { installDone <- u.Install(context.Background()) }()
	<-first.entered
	if s := u.State(); s.Status != Downloading || s.Version != "1.0.0" {
		t.Fatalf("state while downloading: %+v", s)
	}
	close(bgRelease)
	<-bgDone
	if s := u.State(); s.Status != Downloading || s.Version != "1.0.0" {
		t.Fatalf("late quiet result clobbered downloading: %+v", s)
	}
	if second.calls.Load() != 0 {
		t.Fatalf("late release installed %d times", second.calls.Load())
	}
	close(first.release)
	final := <-installDone
	if final.Status != Ready || final.Version != "1.0.0" {
		t.Fatalf("final=%+v, want Ready 1.0.0", final)
	}
	if first.calls.Load() != 1 {
		t.Fatalf("first release installed %d times, want 1", first.calls.Load())
	}
	assertInstallFlagsClear(t, u)
}

// If the quiet background recheck takes longer than the install preflight
// timeout, Install falls back to the cached release and its late result is
// discarded instead of overwriting Downloading/Ready.
func TestInstallDuringQuietCheckTimeoutFallsBack(t *testing.T) {
	old := installRefreshTimeout
	installRefreshTimeout = 30 * time.Millisecond
	t.Cleanup(func() { installRefreshTimeout = old })

	var firstInstalls, secondInstalls atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	src := &funcSource{fn: func(_ context.Context, n int) (Release, error) {
		if n == 1 {
			return fakeRelease{v: "1.0.0", installs: &firstInstalls}, nil
		}
		if n == 2 {
			close(entered)
			<-release
			return fakeRelease{v: "2.0.0", installs: &secondInstalls}, nil
		}
		return fakeRelease{v: "2.0.0", installs: &secondInstalls}, nil
	}}
	u := New(src)
	u.SetAutomatic(true)
	u.Check(context.Background())
	bgDone := make(chan State, 1)
	go func() { bgDone <- u.BackgroundCheck(context.Background()) }()
	<-entered

	final := u.Install(context.Background())
	if final.Status != Ready || final.Version != "1.0.0" {
		t.Fatalf("install after quiet timeout: %+v", final)
	}
	close(release)
	<-bgDone
	if s := u.State(); s.Status != Ready || s.Version != "1.0.0" {
		t.Fatalf("late quiet result overwrote state: %+v", s)
	}
	if firstInstalls.Load() != 1 || secondInstalls.Load() != 0 {
		t.Fatalf("installs first=%d second=%d, want 1 and 0", firstInstalls.Load(), secondInstalls.Load())
	}
}

// A canceled caller context stops Install without falling back to the
// cached release.
func TestInstallWithCanceledContextDoesNotInstall(t *testing.T) {
	t.Run("already canceled", func(t *testing.T) {
		var installs atomic.Int32
		src := &funcSource{fn: func(context.Context, int) (Release, error) {
			return fakeRelease{v: "1.0.0", installs: &installs}, nil
		}}
		u := New(src)
		u.Check(context.Background())
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if s := u.Install(ctx); s.Status != Available {
			t.Fatalf("install with canceled ctx: %+v", s)
		}
		if installs.Load() != 0 {
			t.Fatalf("installed %d times", installs.Load())
		}
		if src.Calls() != 1 {
			t.Fatalf("source checked %d times, want 1", src.Calls())
		}
	})
	t.Run("canceled during preflight", func(t *testing.T) {
		var installs atomic.Int32
		entered := make(chan struct{})
		src := &funcSource{fn: func(ctx context.Context, n int) (Release, error) {
			if n == 1 {
				return fakeRelease{v: "1.0.0", installs: &installs}, nil
			}
			close(entered)
			<-ctx.Done()
			return nil, ctx.Err()
		}}
		u := New(src)
		u.Check(context.Background())
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan State, 1)
		go func() { done <- u.Install(ctx) }()
		<-entered
		cancel()
		if s := <-done; s.Status != Available {
			t.Fatalf("install after preflight cancel: %+v", s)
		}
		if installs.Load() != 0 {
			t.Fatalf("installed %d times", installs.Load())
		}
		u.mu.Lock()
		checking, installing := u.checking, u.installing
		u.mu.Unlock()
		if checking || installing {
			t.Fatalf("flags left set: checking=%v installing=%v", checking, installing)
		}
	})
}

package app

import (
	"context"
	"sync"
	"testing"

	"github.com/kkkk2323/droi/apps/native/internal/updates"
	"github.com/kkkk2323/droi/apps/native/pkg/defaults"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
)

type testRelease struct{}

func (testRelease) Version() string { return "9.9.9" }
func (testRelease) Notes() string   { return "- Copy a reply as Markdown" }
func (testRelease) Install(_ context.Context, p func(int64, int64)) error {
	p(1, 1)
	return nil
}

type testSource struct{ rel updates.Release }

func (s testSource) Check(context.Context) (updates.Release, error) { return s.rel, nil }

type versionedRelease struct {
	v, notes string
}

func (r versionedRelease) Version() string { return r.v }
func (r versionedRelease) Notes() string   { return r.notes }
func (r versionedRelease) Install(_ context.Context, p func(int64, int64)) error {
	p(1, 1)
	return nil
}

type mutableSource struct {
	mu  sync.Mutex
	rel updates.Release
}

func (s *mutableSource) Check(context.Context) (updates.Release, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rel, nil
}

func (s *mutableSource) Set(rel updates.Release) {
	s.mu.Lock()
	s.rel = rel
	s.mu.Unlock()
}

type blockingCheckSource struct {
	mu      sync.Mutex
	calls   int
	first   updates.Release
	second  updates.Release
	entered chan struct{}
	release chan struct{}
}

func (s *blockingCheckSource) Check(context.Context) (updates.Release, error) {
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

func updateHarness(t *testing.T, focused *bool, relaunched *int) (*harness, *updates.Updater) {
	t.Helper()
	u := updates.New(testSource{rel: testRelease{}})
	h := newHarnessWith(t, fakedaemon.Scenario{}, "", func(cfg *Config) {
		cfg.Updater = u
		cfg.Relaunch = func() { *relaunched++ }
		cfg.Focused = func() bool { return *focused }
	})
	return h, u
}

func TestTheAboutRowWalksTheUpdate(t *testing.T) {
	focused, relaunched := true, 0
	h, u := updateHarness(t, &focused, &relaunched)
	h.a.Go(Route{Name: "settings", Tab: "about"})
	h.settle()
	h.click("Check for updates")
	h.until("an update is found", func() bool { return u.State().Status == updates.Available })
	h.settle()
	if !h.hasText("9.9.9 is available") {
		t.Fatalf("the About row does not say an update is available: %q", h.tt.Texts())
	}
	h.click("Update to 9.9.9")
	h.until("the update is installed", func() bool { return u.State().Status == updates.Ready })
	h.settle()
	if !h.hasText("9.9.9 is installed") {
		t.Fatal("the About row does not say the update is installed")
	}
	h.click("Restart to update")
	if relaunched != 1 {
		t.Fatalf("Restart relaunched %d times", relaunched)
	}
	h.assertClean()
}

func TestTheCornerCardOffersTheUpdate(t *testing.T) {
	focused, relaunched := true, 0
	h, u := updateHarness(t, &focused, &relaunched)
	u.Check(context.Background())
	h.settle()
	if _, ok := h.tt.Find("Update"); !ok || !h.hasText("Droi 9.9.9 is available") {
		t.Fatal("no update card")
	}
	u.Install(context.Background())
	h.settle()
	if !h.hasText("Droi 9.9.9 is ready") {
		t.Fatal("the card does not say the update is ready")
	}
	h.click("Dismiss")
	h.settle()
	if h.hasText("Droi 9.9.9 is ready") {
		t.Fatal("Dismiss kept the card")
	}
	h.assertClean()
}

// A newer release found after an old one was available replaces the card
// and About, even if the user closed the old card.
func TestANewerReleaseUpdatesTheCardAndAbout(t *testing.T) {
	focused, relaunched := true, 0
	src := &mutableSource{rel: versionedRelease{v: "9.9.8", notes: "- First change"}}
	u := updates.New(src)
	h := newHarnessWith(t, fakedaemon.Scenario{}, "", func(cfg *Config) {
		cfg.Updater = u
		cfg.Relaunch = func() { relaunched++ }
		cfg.Focused = func() bool { return focused }
	})
	u.Check(context.Background())
	h.settle()
	if !h.hasText("Droi 9.9.8 is available") {
		t.Fatalf("no card for the first release: %q", h.tt.Texts())
	}
	h.a.Go(Route{Name: "settings", Tab: "about"})
	h.settle()
	if !h.hasText("9.9.8 is available") || !h.hasButton("Update to 9.9.8") || !h.hasText("First change") {
		t.Fatalf("About does not show the first release: %q", h.tt.Texts())
	}
	h.a.Go(Route{Name: "home"})
	h.settle()
	h.click("Dismiss")
	h.settle()
	if h.hasText("Droi 9.9.8 is available") {
		t.Fatal("Dismiss kept the old card")
	}

	src.Set(versionedRelease{v: "9.9.9", notes: "- Second change"})
	if s := u.BackgroundCheck(context.Background()); s.Status != updates.Available || s.Version != "9.9.9" {
		t.Fatalf("background recheck: %+v", s)
	}
	h.settle()
	if !h.hasText("Droi 9.9.9 is available") || h.hasText("Droi 9.9.8 is available") {
		t.Fatalf("card did not move to the newer release: %q", h.tt.Texts())
	}
	h.a.Go(Route{Name: "settings", Tab: "about"})
	h.settle()
	if !h.hasText("9.9.9 is available") || !h.hasButton("Update to 9.9.9") ||
		!h.hasText("What’s new in 9.9.9") || !h.hasText("Second change") || h.hasText("First change") {
		t.Fatalf("About did not move to the newer release: %q", h.tt.Texts())
	}
	h.click("Update to 9.9.9")
	h.until("the newer update is installed", func() bool { return u.State().Status == updates.Ready })
	h.settle()
	if !h.hasText("9.9.9 is installed") {
		t.Fatal("About does not say the newer release is installed")
	}
	h.assertClean()
}

// Clicking Update while a quiet background recheck is running must not be
// dropped: the card moves to Ready once the check and install finish.
func TestUpdateClickDuringQuietBackgroundCheckInstalls(t *testing.T) {
	focused, relaunched := true, 0
	src := &blockingCheckSource{
		first:   versionedRelease{v: "9.9.8", notes: "- First change"},
		second:  versionedRelease{v: "9.9.9", notes: "- Second change"},
		entered: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	u := updates.New(src)
	h := newHarnessWith(t, fakedaemon.Scenario{}, "", func(cfg *Config) {
		cfg.Updater = u
		cfg.Relaunch = func() { relaunched++ }
		cfg.Focused = func() bool { return focused }
	})
	u.Check(context.Background())
	h.settle()
	if !h.hasText("Droi 9.9.8 is available") {
		t.Fatalf("no card: %q", h.tt.Texts())
	}
	bgDone := make(chan updates.State, 1)
	go func() { bgDone <- u.BackgroundCheck(context.Background()) }()
	<-src.entered
	h.settle()
	if !h.hasText("Droi 9.9.8 is available") {
		t.Fatalf("quiet check hid the card: %q", h.tt.Texts())
	}
	h.click("Update")
	h.settle()
	close(src.release)
	h.until("the update is ready", func() bool { return u.State().Status == updates.Ready })
	<-bgDone
	h.settle()
	if !h.hasText("Droi 9.9.9 is ready") {
		t.Fatalf("card did not become ready for the newer release: %q", h.tt.Texts())
	}
	h.assertClean()
}

// Clicking Skip while Install waits for the quiet background recheck
// cancels that install; a newer release the check finds is offered again.
func TestSkipDuringQuietBackgroundCheckCancelsInstall(t *testing.T) {
	focused, relaunched := true, 0
	src := &blockingCheckSource{
		first:   versionedRelease{v: "9.9.8", notes: "- First change"},
		second:  versionedRelease{v: "9.9.9", notes: "- Second change"},
		entered: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	u := updates.New(src)
	h := newHarnessWith(t, fakedaemon.Scenario{}, "", func(cfg *Config) {
		cfg.Updater = u
		cfg.Relaunch = func() { relaunched++ }
		cfg.Focused = func() bool { return focused }
	})
	u.Check(context.Background())
	h.settle()
	bgDone := make(chan updates.State, 1)
	go func() { bgDone <- u.BackgroundCheck(context.Background()) }()
	<-src.entered
	h.settle()
	h.click("Update")
	h.settle()
	h.click("Skip this version")
	h.settle()
	if s := u.State(); s.Status != updates.Idle {
		t.Fatalf("state after Skip: %+v", s)
	}
	if h.hasText("Droi 9.9.8 is available") || h.hasText("Droi 9.9.8 is ready") {
		t.Fatalf("skipped version stayed on the card: %q", h.tt.Texts())
	}
	close(src.release)
	<-bgDone
	h.settle()
	if s := u.State(); s.Status != updates.Available || s.Version != "9.9.9" {
		t.Fatalf("state after quiet check: %+v", s)
	}
	if !h.hasText("Droi 9.9.9 is available") || h.hasText("Droi 9.9.9 is ready") {
		t.Fatalf("newer release was not offered for Update: %q", h.tt.Texts())
	}
	h.assertClean()
}

// Skipping one version still lets a newer one show the card again.
func TestSkipOldVersionStillShowsANewerRelease(t *testing.T) {
	focused, relaunched := true, 0
	src := &mutableSource{rel: versionedRelease{v: "9.9.8", notes: "- First change"}}
	u := updates.New(src)
	h := newHarnessWith(t, fakedaemon.Scenario{}, "", func(cfg *Config) {
		cfg.Updater = u
		cfg.Relaunch = func() { relaunched++ }
		cfg.Focused = func() bool { return focused }
	})
	u.Check(context.Background())
	h.settle()
	h.click("Skip this version")
	h.settle()
	if h.hasText("Droi 9.9.8 is available") {
		t.Fatal("Skip this version kept the old card")
	}
	src.Set(versionedRelease{v: "9.9.9", notes: "- Second change"})
	if s := u.BackgroundCheck(context.Background()); s.Status != updates.Available || s.Version != "9.9.9" {
		t.Fatalf("background recheck after skip: %+v", s)
	}
	h.settle()
	if !h.hasText("Droi 9.9.9 is available") {
		t.Fatalf("newer release did not show the card after skip: %q", h.tt.Texts())
	}
	h.assertClean()
}

func TestAnInstalledUpdateRestartsOnlyWhenIdle(t *testing.T) {
	focused, relaunched := true, 0
	h, u := updateHarness(t, &focused, &relaunched)
	u.SetAutomatic(true)
	if h.a.RelaunchIfIdle() {
		t.Fatal("relaunched with nothing installed")
	}
	u.Check(context.Background())
	u.Install(context.Background())
	if h.a.RelaunchIfIdle() {
		t.Fatal("relaunched while the window has the focus")
	}
	focused = false
	if !h.a.RelaunchIfIdle() || relaunched != 1 {
		t.Fatal("did not relaunch an idle app in the background")
	}
	h.assertClean()
}

// Updates are not automatic until About's switch turns them on: a
// background check leaves the release on the card for Update or Skip, and
// an installed one waits for Restart now.
func TestUpdatesWaitForTheUserUntilTheSwitchIsOn(t *testing.T) {
	focused, relaunched := false, 0
	h, u := updateHarness(t, &focused, &relaunched)
	if u.Automatic() {
		t.Fatal("updates start automatic")
	}
	if s := u.BackgroundCheck(context.Background()); s.Status != updates.Available {
		t.Fatalf("the background check went to %+v", s)
	}
	h.settle()
	if !h.hasText("Droi 9.9.9 is available") || !h.hasButton("Skip this version") {
		t.Fatalf("no card asking: %q", h.tt.Texts())
	}
	u.Install(context.Background())
	if h.a.RelaunchIfIdle() || relaunched != 0 {
		t.Fatal("relaunched without asking")
	}
	h.a.Go(Route{Name: "settings", Tab: "about"})
	h.settle()
	clickSwitchBeside(h, []string{"When off, Droi asks before it updates"}, func() bool { return prefs.AutoUpdate.Get(h.a.prefs) })
	if !u.Automatic() {
		t.Fatal("the switch did not turn automatic updates on")
	}
	if !h.a.RelaunchIfIdle() || relaunched != 1 {
		t.Fatal("did not relaunch once updates are automatic")
	}
	h.assertClean()
}

// An app's Presets can turn automatic updates on, here and after an
// update, until the user turns them off: then they stay off.
func TestPresetsTurnAutomaticUpdatesOnUntilTheUserTurnsThemOff(t *testing.T) {
	focused, relaunched := false, 0
	u := updates.New(testSource{rel: testRelease{}})
	presets := &defaults.Presets{AutoUpdate: true}
	h := newHarnessWith(t, fakedaemon.Scenario{}, "", func(cfg *Config) {
		cfg.Updater = u
		cfg.Relaunch = func() { relaunched++ }
		cfg.Focused = func() bool { return focused }
		cfg.Presets = presets
	})
	if !u.Automatic() {
		t.Fatal("the presets did not turn automatic updates on")
	}
	if _, ok := h.cfg.Prefs.Get(prefs.AutoUpdate.Key); ok {
		t.Fatal("the presets were saved as the user's choice")
	}
	h.a.Go(Route{Name: "settings", Tab: "about"})
	h.settle()
	clickSwitchBeside(h, []string{"When off, Droi asks before it updates"}, func() bool { return !u.Automatic() })
	if prefs.AutoUpdate.Get(h.cfg.Prefs) {
		t.Fatal("the switch did not keep automatic updates off")
	}
	next := updates.New(testSource{rel: testRelease{}})
	New(Config{Prefs: h.cfg.Prefs, Updater: next, Presets: presets})
	if next.Automatic() {
		t.Fatal("the presets overrode the user's choice")
	}
	h.assertClean()
}

// The About row shows what the release changes, and Skip this version
// on the card hides it and keeps the background check from installing it,
// after a restart too.
func TestReleaseNotesAndSkipThisVersion(t *testing.T) {
	focused, relaunched := true, 0
	h, u := updateHarness(t, &focused, &relaunched)
	u.Check(context.Background())
	h.a.Go(Route{Name: "settings", Tab: "about"})
	h.settle()
	if !h.hasText("What’s new in 9.9.9") || !h.hasText("Copy a reply as Markdown") {
		t.Fatalf("no release notes: %q", h.tt.Texts())
	}
	h.a.Go(Route{Name: "home"})
	h.settle()
	h.click("Skip this version")
	h.settle()
	if h.hasText("Droi 9.9.9 is available") {
		t.Fatal("Skip this version kept the card")
	}
	if got := prefs.SkippedUpdate.Get(h.a.prefs); got != "9.9.9" {
		t.Fatalf("skipped %q", got)
	}
	next := updates.New(testSource{rel: testRelease{}})
	New(Config{Prefs: h.a.prefs, Updater: next})
	next.SetAutomatic(true)
	if s := next.BackgroundCheck(context.Background()); s.Status == updates.Ready {
		t.Fatal("the next launch installed the skipped version")
	}
	h.assertClean()
}

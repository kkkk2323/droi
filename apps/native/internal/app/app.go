// Package app is the native window: the sidebar of Sessions, the Session
// view with its transcript and composer, the New session page and
// Settings, drawn in MyGo to look as the web Client does (apps/desktop/src/
// renderer). It talks to the Daemon through the Go SDK's Controller; the
// Host (package host) starts the Daemon and supplies the credential.
package app

import (
	"context"
	"maps"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/internal/activity"
	"github.com/kkkk2323/droi/apps/native/internal/computer"
	"github.com/kkkk2323/droi/apps/native/internal/updates"
	"github.com/kkkk2323/droi/apps/native/pkg/compaction"
	"github.com/kkkk2323/droi/apps/native/pkg/defaults"
	"github.com/kkkk2323/droi/apps/native/pkg/drafts"
	"github.com/kkkk2323/droi/apps/native/pkg/extension"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/host"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/llmproxy/diag"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
	"github.com/kkkk2323/droi/apps/native/pkg/sessionview"
	"github.com/kkkk2323/droi/apps/native/pkg/settingsview"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// LoadedMessageLimit is how many of a Session's latest messages a load
// brings, as the web Client's LOADED_MESSAGE_LIMIT.
const LoadedMessageLimit = sessionview.LoadedMessageLimit

// sessionPage is how many Sessions one daemon.list_available_sessions reads.
const sessionPage = 100

// Route is the page the main panel shows.
type Route struct {
	Name      string // "home", "new", "session", "settings", "automations", "readiness", "page"
	SessionID string
	// Page is the id of the extension's Page that "page" shows.
	Page      string
	Workspace string
	Scratch   bool
	Tab       string
	// Automation is the one the Automations page shows, "" for the list.
	Automation string
	// Factory is the Factory automation the Automations page shows.
	Factory string
}

// Config is what the window needs from main: a Controller to the Daemon,
// the preferences file and the System Prompt Addition for new Sessions.
type Config struct {
	Controller *controller.Controller
	Prefs      *prefs.Store
	// Update runs fn on the main UI thread when the View is not mounted;
	// while mounted, updates marshal directly through MyGo's Context.Post.
	Update func(fn func())
	// Now is the clock, for the sidebar's relative times; time.Now when nil.
	Now func() time.Time
	// InsetTop: the traffic lights sit over the sidebar's top strip.
	InsetTop bool
	// LiveTitleBar reads the live window's TitleBar inset (MyGo's
	// Context.TitleBar) so macOS traffic-light clearance adapts to full
	// screen and exact control positions; false keeps fixed fallbacks for
	// headless tests.
	LiveTitleBar bool
	// StatsFile keeps each Session's speed and time across runs; "" keeps
	// them in memory, as in tests.
	StatsFile string
	// ReadinessFile keeps locally captured Agent Readiness reports and score
	// history across runs; "" keeps them in memory, as in tests.
	ReadinessFile string
	// OpenPath, ShowInFolder and Beep reach the desktop; nil in tests.
	OpenPath     func(path string) error
	ShowInFolder func(path string)
	// OpenInApps lists the apps that open a folder; the installed ones when nil.
	OpenInApps func() []host.OpenInApp
	// FileIcon is an app's icon as a PNG of size px; nil in tests, which
	// show the apps without icons.
	FileIcon func(path string, size int) ([]byte, error)
	// Gateway is the Client's side of the Gateway's plain endpoints: the
	// Scratch Workspaces of Sessions started without a Workspace and where
	// a Session's transcript is. It is made from the address and token the
	// Daemon socket uses; nil without a Gateway.
	Gateway *gateway.Client
	// Computer is the other computer the window follows, from the Computer
	// preference; nil for this computer. The Controller and Gateway are then
	// those of that computer's Gateway.
	Computer *computer.Paired
	// Switch builds the window's insides again for the computer to follow,
	// nil for this computer, once the Computer preference names it: a new
	// Controller, Gateway Client and App, in place of this App, which it
	// closes. The window stays open; Droi does not relaunch.
	Switch func(to *computer.Paired)
	// Host is the Daemon's supervisor and the login, for Settings; nil in
	// tests, which leaves out the sections that need it.
	Host *host.Host
	// Version is the app's version, for About.
	Version string
	// Env reads the environment, for settings it can override.
	Env func(string) string
	// PlaySound plays an alert sound: a built-in name, "bell", or a file.
	PlaySound func(sound string)
	// Notify shows a desktop notification; nil shows none.
	Notify func(Alert)
	// Focused reports whether the window has the focus.
	Focused func() bool
	// NewWebView creates an embedded web view in the host window for
	// <droid-visualization> blocks; nil in tests.
	NewWebView func(mygo.WebViewOptions) (*mygo.WebView, error)
	// StartFileDrag starts a native drag of promised files from the window;
	// nil leaves pictures click-only.
	StartFileDrag sessionview.FileDragStart
	// Suspended reports whether the host window is hidden or minimized, so
	// embedded web views can call Page.Suspend while idle.
	Suspended ui.Reader[bool]
	// PickFolder asks for a folder, "" for none; the system's dialog when nil.
	PickFolder func(title string) string
	// ReadImage is the clipboard's image as PNG, nil without one.
	ReadImage func() []byte
	// ReadFiles is the paths of the files on the clipboard, nil without any.
	ReadFiles func() []string
	// ModelCalls stands in for the Key Pool's measure of a Session's model
	// calls, in tests; nil reads the Host's Key Pool.
	ModelCalls func(id string) (diag.SessionCalls, *diag.LiveCall, bool)
	// Updater is the in-app update, nil where the app cannot update
	// itself (a development build); Relaunch starts the installed one.
	Updater  *updates.Updater
	Relaunch func()
	// Memory is the Host's Memory; nil without a Host.
	Memory Memory
	// SessionList, optional, hears the Workspace order the window shows for
	// this computer, for the Gateway to give paired phones.
	SessionList *SessionListShare
	// Remote is the Gateway for paired phones; nil without a Host.
	Remote Remote
	// AutomationsChanged, optional, calls fn when the Host's Automations or
	// their runs change, and returns a function that stops it; nil for
	// another computer, whose Automations the page reads again now and then.
	AutomationsChanged func(fn func()) (unsubscribe func())
	// WorkstreamsChanged, optional, calls fn when what the Host's Workstreams
	// list changes, and returns a function that stops it; nil for another
	// computer, whose Workstreams the window reads again now and then.
	WorkstreamsChanged func(fn func()) (unsubscribe func())
	// MenuBar is the shell's menu bar item of the Key Pool; nil where there
	// is none, which leaves its setting out.
	MenuBar *MenuBar
	// Pages are an app's own pages, in the sidebar under Automations.
	Pages []extension.Page
	// SettingsTabs are an app's own Settings sections.
	SettingsTabs []extension.SettingsTab
	// SignIn, optional, is an app's own sign-in page, drawn in place of
	// Droi's (extension.Extension.SignIn).
	SignIn func(env extension.Env)
	// HiddenSettings are the ids of Droi's Settings sections the app leaves
	// out; About stays.
	HiddenSettings []string
	// Presets, optional, are an app's defaults for a new install, given to
	// this computer's Daemon and this device once per Version.
	Presets *defaults.Presets
	// Phone draws the window for a phone's screen and fingers (ADR 0040).
	Phone bool
	// PickImages, optional, asks for images to attach and returns their
	// files; the system's file dialog when nil.
	PickImages func() ([]string, error)
	// ScanQR, optional, reads a pairing code with the camera: "" when the
	// user cancelled. Nil leaves Settings → Computer without the button.
	ScanQR func() (string, error)
	// Alerted, optional, hears each alert: whether the Session waits for an
	// answer (else it finished), and whether the alert's sound is on.
	Alerted func(waiting, sound bool)
}

// App is the window's reactive state, lasting across mounts and updates.
type App struct {
	cfg   Config
	ctl   *controller.Controller
	prefs *prefs.Store
	// ctx ends with Close, and with it every call the App still makes.
	ctx    context.Context
	cancel context.CancelFunc
	// unsubscribe are Start's subscriptions, which Close ends.
	unsubscribe []func()

	kit *kit.Kit
	// notesMD shows the release notes.
	notesMD sessionview.Markdown
	// locale is the system's (SetLocale); "" keeps the last one told.
	locale string
	// languageChanged hears a change of the language, for what the window
	// does not draw, such as the menu bar.
	languageChanged func()

	// UI thread posting while App.View is mounted.
	postMu  sync.Mutex
	mainCtx *ui.Context
	postFn  func(func())

	// Coalesced background-to-UI sync counters.
	bgScheduled  atomic.Bool
	bgDirty      atomic.Bool
	prefsVer     atomic.Uint64
	hostVer      atomic.Uint64
	storeMetaVer atomic.Uint64
	updaterVer   atomic.Uint64
	sessionDirty sync.Map // session ID -> *atomic.Bool

	// Guarded by mu: written by the Controller's / Gateway's goroutines and
	// copied into reactive UI signals on the main thread by syncBackground.
	mu            sync.Mutex
	status        controller.Status
	everConnected bool
	listed        []sessions.Summary
	listErr       string
	listDone      bool
	// listGen counts the reads of the first page, so that a slower, older
	// read does not overwrite a newer one's list.
	listGen uint64
	// listVer/busyVer/bgWorkVer/timesVer increment under mu whenever
	// listed/busy/bgWork/times change, so syncBackground only clones changed
	// snapshots.
	listVer   uint64
	busyVer   uint64
	bgWorkVer uint64
	timesVer  uint64
	// pageIDs are the Sessions of the first page last read.
	pageIDs map[string]bool
	// older is how far the pages after the first are read; olderGen counts
	// their reads, so that one made stale is dropped.
	older    olderState
	olderGen uint64
	busy     map[string]string // working states the Daemon reported
	// bgWork is the Daemon's count of background work per Session, for
	// Sessions with no view kept here.
	bgWork map[string]int
	// times are the Session Times the window follows.
	times timesState
	// unlisted are the Sessions that started working before the list had
	// them, a run of an Automation or a subagent, that readUntilListed reads
	// the list for.
	unlisted map[string]bool
	// Automation completion alerts; main thread only. alertedEnded is the
	// last Host EndedAt alerted per run Session; storeAlertPending is a
	// watchAlerts completion whose EndedAt may not have reached times yet;
	// pendingRunCompletions are runs waiting for their Session summary.
	alertedEnded          map[string]int64
	storeAlertPending     map[string]int64
	pendingRunCompletions map[string]runCompletion

	// Synced versions observed on the main thread by syncBackground.
	syncedListVer   uint64
	syncedBusyVer   uint64
	syncedBgWorkVer uint64
	syncedTimesVer  uint64

	// Core reactive signals (main thread only; initialized in New).
	routeSig                *ui.Signal[Route]
	statusSig               *ui.Signal[controller.Status]
	everConnectedSig        *ui.Signal[bool]
	listedSig               *ui.Signal[[]sessions.Summary]
	listErrSig              *ui.Signal[string]
	listDoneSig             *ui.Signal[bool]
	busySig                 *ui.Signal[map[string]string]
	bgWorkSig               *ui.Signal[map[string]int]
	unreadSig               *ui.Signal[map[string]bool]
	timesSig                *ui.Signal[timesSnapshot]
	narrowSig               *ui.Signal[bool]
	drawerOpenSig           *ui.Signal[bool]
	sidebarDragWidthSig     *ui.Signal[float32]
	shownSessionSig         *ui.Signal[string]
	langSig                 *ui.Signal[l10n.Language]
	hostRevSig              *ui.Signal[uint64]
	prefsRevSig             *ui.Signal[uint64]
	storeMetaRevSig         *ui.Signal[uint64]
	updaterRevSig           *ui.Signal[uint64]
	elsewhereRevSig         *ui.Signal[uint64]
	viewsRevSig             *ui.Signal[uint64]
	droidUpdateDismissedSig *ui.Signal[bool]
	droiUpdateDismissedSig  *ui.Signal[string]
	updateDismissedSig      *ui.Signal[string]
	clockSig                *ui.Signal[time.Time]
	connGenSig              *ui.Signal[uint64]

	// Core derived reactive memos (initialized in New).
	knownSubagentsMemo   *ui.Memo[[]sessions.Summary]
	allListedMemo        *ui.Memo[[]sessions.Summary]
	activityMemo         *ui.Memo[map[string]activity.Activity]
	timesMemo            *ui.Memo[timesView]
	unreadMemo           *ui.Memo[map[string]bool]
	subagentsRunningMemo *ui.Memo[map[string]int]
	sidebarVisibleMemo   *ui.Memo[bool]
	sidebarWidthMemo     *ui.Memo[float32]
	needsSignInMemo      *ui.Memo[bool]

	sidebar sidebarState
	views   map[string]*sessionView
	// recent are the Sessions whose view is kept, opened last at the end.
	recent []string
	// bgWorkBusy paces the read of opened Sessions' background work; the
	// main thread only.
	bgWorkBusy  bool
	bgWorkAgain bool
	bgWorkAt    time.Time
	settings    settingsState
	newPage     newSessionState
	// defaults are the Session Defaults, which Settings and the New session
	// page share.
	defaults *settingsview.Defaults
	// presetting is held while applyPresets saves the Presets.
	presetting sync.Mutex
	// subagentFirstSeen records when this window first saw an unlisted subagent.
	subagentFirstSeen map[string]int64

	drafts      *drafts.Drafts
	pending     drafts.Pending
	compactions *compaction.Log

	signIn      signInState
	accounts    accountsState
	elsewhere   elsewhereState
	memory      memoryState
	automations automationsState
	readiness   readinessState
	workstreams workstreamsState
	usage       usageState
	remote      remoteState
	// loops are the Daemon's loops. Guarded by mu.
	loops loopsState
	// worktreeAsk asks before a worktree is deleted. Main thread only.
	worktreeAsk worktreeDialog

	listOnce sync.Once
}

func sameStatus(a, b controller.Status) bool {
	if a.Connected != b.Connected || a.Reconnecting != b.Reconnecting {
		return false
	}
	if (a.Failure == nil) != (b.Failure == nil) {
		return false
	}
	if a.Failure == nil {
		return true
	}
	return a.Failure.Reason == b.Failure.Reason && a.Failure.Retryable == b.Failure.Retryable && a.Failure.Error() == b.Failure.Error()
}

// New makes the window's state; Start connects it.
func New(cfg Config) *App {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Update == nil {
		cfg.Update = func(fn func()) { fn() }
	}
	if cfg.Prefs == nil {
		cfg.Prefs = prefs.Memory()
	}
	if cfg.Computer != nil {
		// This computer's Host, Memory, Gateway and Automations are not the
		// followed computer's, so the views that need one are left out.
		cfg.Host, cfg.Memory, cfg.Remote, cfg.AutomationsChanged, cfg.WorkstreamsChanged = nil, nil, nil, nil, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	a := &App{
		cfg:    cfg,
		ctl:    cfg.Controller,
		prefs:  cfg.Prefs,
		ctx:    ctx,
		cancel: cancel,
		busy:   map[string]string{},
		bgWork: map[string]int{},
		views:  map[string]*sessionView{},
		loops:  loopsState{gen: 1},

		routeSig:                ui.NewSignal(Route{Name: "home"}),
		statusSig:               ui.NewSignalFunc(controller.Status{}, sameStatus),
		everConnectedSig:        ui.NewSignal(false),
		listedSig:               ui.NewSignalFunc[[]sessions.Summary](nil, nil),
		listErrSig:              ui.NewSignal(""),
		listDoneSig:             ui.NewSignal(false),
		busySig:                 ui.NewSignalFunc(map[string]string{}, maps.Equal),
		bgWorkSig:               ui.NewSignalFunc(map[string]int{}, maps.Equal),
		unreadSig:               ui.NewSignalFunc(map[string]bool{}, maps.Equal),
		timesSig:                ui.NewSignalFunc(timesSnapshot{}, nil),
		narrowSig:               ui.NewSignal(cfg.Phone),
		drawerOpenSig:           ui.NewSignal(false),
		sidebarDragWidthSig:     ui.NewSignal[float32](0),
		shownSessionSig:         ui.NewSignal(""),
		langSig:                 ui.NewSignal(l10n.Code()),
		hostRevSig:              ui.NewSignal[uint64](0),
		prefsRevSig:             ui.NewSignal[uint64](0),
		storeMetaRevSig:         ui.NewSignal[uint64](0),
		updaterRevSig:           ui.NewSignal[uint64](0),
		elsewhereRevSig:         ui.NewSignal[uint64](0),
		viewsRevSig:             ui.NewSignal[uint64](0),
		droidUpdateDismissedSig: ui.NewSignal(false),
		droiUpdateDismissedSig:  ui.NewSignal(""),
		updateDismissedSig:      ui.NewSignal(""),
		clockSig:                ui.NewSignal(cfg.Now()),
		connGenSig:              ui.NewSignal[uint64](1),

		drafts:      drafts.New(cfg.Prefs),
		notesMD:     sessionview.Markdown{Own: true},
		compactions: compaction.NewLog(),
	}
	a.applyPrefs()
	a.defaults = &settingsview.Defaults{Controller: cfg.Controller, Ctx: ctx, Update: a.post}
	pickFolder := a.pickFolder
	if cfg.Computer != nil {
		// Another computer's Daemon cannot use a folder picked on this one.
		pickFolder = nil
	}
	a.settings.Settings = settingsview.New(settingsview.Env{
		Kit:        func() *kit.Kit { return a.kit },
		Prefs:      cfg.Prefs,
		Update:     a.post,
		Defaults:   a.defaults,
		Failed:     func(msg string) { a.setSettingsErr(msg) },
		PickFolder: pickFolder,
	})
	a.initMemos()
	if cfg.Updater != nil {
		cfg.Updater.Skip(prefs.SkippedUpdate.Get(cfg.Prefs))
		cfg.Updater.SetAutomatic(autoUpdate(cfg))
	}
	return a
}

func (a *App) initMemos() {
	a.knownSubagentsMemo = ui.NewMemoFunc(a.computeKnownSubagents, nil)
	a.allListedMemo = ui.NewMemoFunc(func() []sessions.Summary {
		return a.mergeElsewhere(a.knownSubagentsMemo.Get())
	}, nil)
	a.activityMemo = ui.NewMemoFunc(a.computeActivity, maps.Equal)
	a.timesMemo = ui.NewMemoFunc(a.computeSessionTimes, nil)
	a.unreadMemo = ui.NewMemoFunc(a.computeUnreadSessions, maps.Equal)
	a.subagentsRunningMemo = ui.NewMemoFunc(a.computeSubagentsRunning, maps.Equal)
	a.sidebarVisibleMemo = ui.NewMemo(func() bool {
		a.prefsRevSig.Get()
		return !a.narrowSig.Get() && prefs.SidebarVisible.Get(a.prefs)
	})
	a.sidebarWidthMemo = ui.NewMemo(func() float32 {
		a.kit.Track()
		a.prefsRevSig.Get()
		w := a.sidebarDragWidthSig.Get()
		if w == 0 {
			w = float32(prefs.SidebarWidth.Get(a.prefs))
		}
		return a.kit.Px(min(max(w, sidebarMinWidth), sidebarMaxWidth))
	})
	a.needsSignInMemo = ui.NewMemo(func() bool {
		a.hostRevSig.Get()
		h := a.cfg.Host
		return h != nil && !h.HasCredential()
	})
}

// autoUpdate is About's "Install updates automatically": the user's own
// choice, else the app's Presets.
func autoUpdate(cfg Config) bool {
	p := prefs.AutoUpdate
	p.Fallback = cfg.Presets != nil && cfg.Presets.AutoUpdate
	return p.Get(cfg.Prefs)
}

func (a *App) appearance() kit.Appearance {
	return kit.Appearance{
		Theme:   theme.Parse(prefs.Theme.Get(a.prefs)),
		Font:    theme.FontChoice(prefs.Font.Get(a.prefs)),
		Size:    theme.TextSize(prefs.TextSize.Get(a.prefs)),
		Density: theme.Density(prefs.Density.Get(a.prefs)),
		Zoom:    prefs.Zoom.Get(a.prefs),
		Phone:   a.cfg.Phone,
	}
}

func (a *App) applyPrefs() {
	app := a.appearance()
	if a.kit == nil {
		a.kit = kit.NewAppearance(app)
	} else {
		a.kit.Apply(app)
	}
	if l10n.Set(prefs.Language.Get(a.prefs), a.locale) && a.languageChanged != nil {
		a.languageChanged()
	}
	if a.langSig != nil {
		a.langSig.Set(l10n.Code())
	}
	if a.prefsRevSig != nil {
		ver := a.prefsVer.Load()
		if ver <= a.prefsRevSig.Peek() {
			ver = a.prefsVer.Add(1)
		}
		a.prefsRevSig.Set(ver)
	}
}

// syncPrefs pulls preference changes written outside applyPrefs (e.g. from the
// Gateway or direct prefs writes) into kit, l10n and prefsRevSig on the main thread.
func (a *App) syncPrefs() {
	ver := a.prefsVer.Load()
	if ver == a.prefsRevSig.Peek() {
		return
	}
	a.applyPrefs()
	a.prefsRevSig.Set(a.prefsVer.Load())
}

// SetLanguageChanged sets what hears a change of the app's language, on
// the main thread.
func (a *App) SetLanguageChanged(fn func()) { a.languageChanged = fn }

// SetLocale tells the system's locale, such as "zh-CN", which the app's
// language follows unless Settings picks one. Main thread only.
func (a *App) SetLocale(locale string) {
	a.locale = locale
	a.applyPrefs()
}

// post marshals fn onto the UI thread: via MyGo's Context.Post while App.View
// is mounted, falling back to Config.Update when unmounted. Safe from any goroutine.
func (a *App) post(fn func()) {
	if a.closed() {
		return
	}
	a.postMu.Lock()
	post := a.postFn
	a.postMu.Unlock()
	if post != nil {
		post(fn)
		return
	}
	if a.cfg.Update != nil {
		a.cfg.Update(fn)
	}
}

// scheduleSync coalesces background state updates onto one main-thread syncBackground call.
func (a *App) scheduleSync() {
	a.bgDirty.Store(true)
	if !a.bgScheduled.CompareAndSwap(false, true) {
		return
	}
	a.post(func() {
		a.bgScheduled.Store(false)
		a.syncBackground()
	})
}

// syncBackground copies changed mu-guarded background state and atomic version
// counters into main-thread reactive signals. Main thread only.
func (a *App) syncBackground() {
	a.bgDirty.Store(false)

	a.syncPrefs()
	if hv := a.hostVer.Load(); hv != a.hostRevSig.Peek() {
		a.hostRevSig.Set(hv)
	}
	if sv := a.storeMetaVer.Load(); sv != a.storeMetaRevSig.Peek() {
		a.storeMetaRevSig.Set(sv)
	}
	if uv := a.updaterVer.Load(); uv != a.updaterRevSig.Peek() {
		a.updaterRevSig.Set(uv)
	}

	a.mu.Lock()
	status := a.status
	ever := a.everConnected
	listErr := a.listErr
	listDone := a.listDone
	listChanged := a.listVer != a.syncedListVer
	var listed []sessions.Summary
	if listChanged {
		listed = slices.Clip(slices.Clone(a.listed))
		a.syncedListVer = a.listVer
	}
	busyChanged := a.busyVer != a.syncedBusyVer
	var busy map[string]string
	if busyChanged {
		busy = maps.Clone(a.busy)
		a.syncedBusyVer = a.busyVer
	}
	bgWorkChanged := a.bgWorkVer != a.syncedBgWorkVer
	var bgWork map[string]int
	if bgWorkChanged {
		bgWork = maps.Clone(a.bgWork)
		a.syncedBgWorkVer = a.bgWorkVer
	}
	connGen := a.loops.gen
	timesChanged := a.timesVer != a.syncedTimesVer
	var timesSnap timesSnapshot
	if timesChanged {
		timesSnap = timesSnapshot{
			ok:     a.times.ok,
			times:  maps.Clone(a.times.times),
			viewed: maps.Clone(a.times.viewed),
		}
		a.syncedTimesVer = a.timesVer
	}
	a.mu.Unlock()

	a.statusSig.Set(status)
	a.everConnectedSig.Set(ever)
	if connGen != a.connGenSig.Peek() {
		a.connGenSig.Set(connGen)
	}
	if listChanged {
		a.listedSig.Set(listed)
		a.flushPendingRunCompletions()
	}
	a.listErrSig.Set(listErr)
	a.listDoneSig.Set(listDone)
	if busyChanged {
		a.busySig.Set(busy)
	}
	if bgWorkChanged {
		a.bgWorkSig.Set(bgWork)
	}
	if timesChanged {
		a.timesSig.Set(timesSnap)
	}
}

func (a *App) bumpStoreMeta() {
	a.storeMetaVer.Add(1)
	a.scheduleSync()
}

const (
	sessionDirtyMeta uint32 = 1 << iota
	sessionDirtySettings
	sessionDirtyStats
	sessionDirtyTodos
	sessionDirtyQueued
	sessionDirtyAll = sessionDirtyMeta | sessionDirtySettings | sessionDirtyStats | sessionDirtyTodos | sessionDirtyQueued
)

func (a *App) notifySessionView(id string, mask uint32) {
	if id == "" || mask == 0 {
		return
	}
	v, _ := a.sessionDirty.LoadOrStore(id, new(atomic.Uint32))
	bits := v.(*atomic.Uint32)
	if bits.Or(mask) != 0 {
		return
	}
	a.post(func() {
		dirty := bits.Swap(0)
		if sv := a.views[id]; sv != nil {
			sv.bumpDirty(dirty)
		}
	})
}

// notifyElsewhere wakes memos and views that depend on other accounts' session state.
func (a *App) notifyElsewhere() {
	a.elsewhereRevSig.Update(func(n uint64) uint64 { return n + 1 })
}

// hostRev reads the Host change revision reactively.
func (a *App) hostRev() uint64 { return a.hostRevSig.Get() }

// prefsRev reads the preferences change revision reactively.
func (a *App) prefsRev() uint64 { return a.prefsRevSig.Get() }

// storeMetaRev reads the Store metadata/activity revision reactively.
func (a *App) storeMetaRev() uint64 { return a.storeMetaRevSig.Get() }

// updaterRev reads the Updater change revision reactively.
func (a *App) updaterRev() uint64 { return a.updaterRevSig.Get() }

// copyToClipboard writes text to the window clipboard on the UI thread.
func (a *App) copyToClipboard(text string) {
	if text == "" {
		return
	}
	a.postMu.Lock()
	c := a.mainCtx
	a.postMu.Unlock()
	if c != nil {
		c.WriteClipboard(text)
	}
}

// now reads the current clock reactively (updated periodically while mounted).
func (a *App) now() time.Time {
	_ = a.clockSig.Get()
	return a.cfg.Now()
}

// syncClock pushes cfg.Now() into clockSig so relative times refresh. Main thread only.
func (a *App) syncClock() {
	a.clockSig.Set(a.cfg.Now())
	a.mu.Lock()
	connGen := a.loops.gen
	a.mu.Unlock()
	if connGen != a.connGenSig.Peek() {
		a.connGenSig.Set(connGen)
	}
}

// allListed returns the merged session list (Daemon + Store subagents + elsewhere) reactively.
func (a *App) allListed() []sessions.Summary { return a.allListedMemo.Get() }

// listedNow returns the merged session list without tracking (for handlers/non-UI code).
func (a *App) listedNow() []sessions.Summary { return a.allListedMemo.Peek() }

// rawListed returns a thread-safe clone of the Daemon's own listed sessions.
func (a *App) rawListed() []sessions.Summary {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.listed)
}

// currentActivity returns the active working states map reactively.
func (a *App) currentActivity() map[string]activity.Activity { return a.activityMemo.Get() }

// activityNow returns the active working states map without tracking.
func (a *App) activityNow() map[string]activity.Activity { return a.activityMemo.Peek() }

// subagentsRunning returns running subagent counts per listed session reactively.
func (a *App) subagentsRunning() map[string]int { return a.subagentsRunningMemo.Get() }

// mergeReportedBusy records Daemon working states learned outside notifications
// (e.g. from opened-session polls) without overwriting heard states.
func (a *App) mergeReportedBusy(working map[string]string) {
	changed := false
	a.mu.Lock()
	for id, state := range working {
		if _, heard := a.busy[id]; !heard {
			a.busy[id] = state
			changed = true
		}
	}
	if changed {
		a.busyVer++
	}
	a.mu.Unlock()
	if changed {
		a.scheduleSync()
	}
}

// markUnread marks Session id unread in the local fallback map. Main thread only.
func (a *App) markUnread(id string) {
	if id == "" {
		return
	}
	cur := a.unreadSig.Peek()
	if cur[id] {
		return
	}
	next := maps.Clone(cur)
	if next == nil {
		next = map[string]bool{}
	}
	next[id] = true
	a.unreadSig.Set(next)
}

// clearUnread clears Session id from the local fallback unread map. Main thread only.
func (a *App) clearUnread(id string) {
	cur := a.unreadSig.Peek()
	if !cur[id] {
		return
	}
	next := maps.Clone(cur)
	delete(next, id)
	a.unreadSig.Set(next)
}

// setShownSession records which Session's transcript is currently shown;
// switching away releases the previous sessionView's heavy caches while its
// list element is still mounted so Release() can inspect AtEnd(). Main thread only.
func (a *App) setShownSession(id string) {
	prev := a.shownSessionSig.Peek()
	if prev != "" && prev != id {
		if v := a.views[prev]; v != nil {
			v.Release()
		}
	}
	if id != "" {
		if v := a.views[id]; v != nil {
			v.CancelRelease()
		}
	}
	a.shownSessionSig.Set(id)
}

// setRouteTab updates Route.Tab while keeping the rest of Route unchanged. Main thread only.
func (a *App) setRouteTab(tab string) {
	r := a.routeSig.Peek()
	if r.Tab == tab {
		return
	}
	r.Tab = tab
	a.routeSig.Set(r)
}

// isNarrow reports reactively whether the window is below the narrow breakpoint (or a phone).
func (a *App) isNarrow() bool { return a.narrowSig.Get() }

// narrowNow reports whether the window is narrow without tracking (for handlers).
func (a *App) narrowNow() bool { return a.narrowSig.Peek() }

// sidebarShown reports reactively whether the desktop sidebar is open beside the page.
func (a *App) sidebarShown() bool { return a.sidebarVisibleMemo.Get() }

// sidebarWidth reports reactively the scaled sidebar width in DIPs.
func (a *App) sidebarWidth() float32 { return a.sidebarWidthMemo.Get() }

// startingUp reports reactively whether the Daemon has never connected yet.
func (a *App) startingUp() bool {
	return startingUp(a.statusSig.Get(), a.everConnectedSig.Get())
}

// computeActivity computes what each busy Session is doing, from the Daemon's
// reports, the Store's loaded sessions, and active compactions.
func (a *App) computeActivity() map[string]activity.Activity {
	reported := a.busySig.Get()
	_ = a.storeMetaRevSig.Get()
	_ = a.viewsRevSig.Get()
	loaded := map[string]string{}
	if a.ctl != nil {
		store := a.ctl.Store()
		for _, id := range store.SessionIDs() {
			if st := store.Session(id); st != nil && st.LoadState() == session.Loaded {
				loaded[id] = string(a.attentionState(st))
			}
		}
	}
	compacting := map[string]bool{}
	for id, v := range a.views {
		if v.Compacting() {
			compacting[id] = true
		}
	}
	return activity.Snapshot(reported, loaded, compacting)
}

// Start subscribes to the Controller and reads the Session list once
// connected. Call it once the Controller is connecting.
func (a *App) Start() {
	a.unsubscribe = append(a.unsubscribe, a.prefs.OnChange(func() {
		a.prefsVer.Add(1)
		a.scheduleSync()
	}))
	if a.cfg.Host != nil {
		a.unsubscribe = append(a.unsubscribe, a.cfg.Host.OnChange(func() {
			a.hostVer.Add(1)
			a.scheduleSync()
		}))
	}
	if a.cfg.Updater != nil {
		a.cfg.Updater.OnChange(func(updates.State) {
			if a.closed() {
				return
			}
			a.updaterVer.Add(1)
			a.scheduleSync()
		})
	}
	if a.ctl == nil {
		return
	}
	a.unsubscribe = append(a.unsubscribe, a.ctl.Subscribe(a.onEvent), a.watchAlerts())
	stats := openSessionStats(a.cfg.StatsFile)
	a.ctl.Store().SetStatsSeed(stats.get)
	a.unsubscribe = append(a.unsubscribe, a.ctl.Store().Subscribe(func(e session.Event) {
		switch e.Kind {
		case session.EventStatsUpdated:
			if st := a.ctl.Store().Session(e.SessionID); st != nil {
				stats.put(e.SessionID, st.Stats())
			}
			a.notifySessionView(e.SessionID, sessionDirtyStats)
		case session.EventSettingsUpdated:
			a.notifySessionView(e.SessionID, sessionDirtySettings)
		case session.EventTodosUpdated:
			a.notifySessionView(e.SessionID, sessionDirtyTodos)
		case session.EventQueuedMessagesUpdated:
			a.notifySessionView(e.SessionID, sessionDirtyQueued)
		case session.EventRegistered, session.EventRemoved, session.EventLoadStateChanged:
			a.bumpStoreMeta()
			a.notifySessionView(e.SessionID, sessionDirtyAll)
		case session.EventMetadataUpdated:
			a.bumpStoreMeta()
			a.notifySessionView(e.SessionID, sessionDirtyMeta|sessionDirtyStats)
		case session.EventWorkingStateChanged:
			a.bumpStoreMeta()
			a.notifySessionView(e.SessionID, sessionDirtyMeta)
			a.maybeCaptureReadiness(e.SessionID)
		case session.EventSubagentSummaryUpdated:
			a.bumpStoreMeta()
			a.notifySessionView(e.SessionID, sessionDirtyMeta)
		}
	}))
	st := a.ctl.Status()
	a.mu.Lock()
	a.status = st
	a.everConnected = a.everConnected || st.Connected
	if a.loops.gen == 0 {
		a.loops.gen = 1
	}
	connGen := a.loops.gen
	a.mu.Unlock()
	a.statusSig.Set(st)
	a.connGenSig.Set(connGen)
	if st.Connected {
		a.everConnectedSig.Set(true)
		go a.refreshList()
		go a.readLoops()
		go a.applyPresets()
		a.readBackgroundWork(false)
	}
	if a.cfg.Gateway != nil {
		go a.followTimes()
	}
	if a.cfg.AutomationsChanged != nil {
		a.unsubscribe = append(a.unsubscribe, a.cfg.AutomationsChanged(func() {
			a.post(func() { a.onAutomationsChanged() })
		}))
	}
	if a.cfg.WorkstreamsChanged != nil {
		a.unsubscribe = append(a.unsubscribe, a.cfg.WorkstreamsChanged(func() {
			a.post(func() { a.loadWorkstreams(true) })
		}))
	}
}

// Close stops the App once the window shows another: it hears its
// Controller no more and the calls it makes end. The Controller is the
// caller's to close, after this. Main thread only.
func (a *App) Close() {
	a.dropDraft()
	if a.workstreams.watchCancel != nil {
		a.workstreams.watchCancel()
		a.workstreams.watchCancel = nil
	}
	a.cancel()
	for _, fn := range a.unsubscribe {
		fn()
	}
	a.unsubscribe = nil
}

// closed reports whether Close was called, for work that ends after it.
func (a *App) closed() bool { return a.ctx.Err() != nil }

func (a *App) onEvent(e controller.Event) {
	switch ev := e.(type) {
	case controller.StatusChanged:
		a.mu.Lock()
		wasConnected := a.status.Connected
		a.status = ev.Status
		a.everConnected = a.everConnected || ev.Status.Connected
		if ev.Status.Connected != wasConnected {
			a.loops.gen++
			a.loops.queued = nil
		}
		a.mu.Unlock()
		a.scheduleSync()
		if ev.Status.Connected {
			a.post(func() {
				for _, v := range a.views {
					v.ClearLoadErr()
				}
				a.readBackgroundWork(true)
			})
			go a.reloadList()
			go a.readLoops()
			go a.applyPresets()
		}
	case controller.PermissionRequested, controller.PermissionResolved,
		controller.AskUserRequested, controller.AskUserResolved:
		a.bumpStoreMeta()
	case controller.SpecHandoffStarted:
		// The plan goes on in a new Session: follow it there, unless the
		// user went elsewhere meanwhile.
		go a.refreshList()
		a.post(func() {
			r := a.routeSig.Peek()
			if r.Name == "session" && r.SessionID == ev.SessionID {
				a.Go(Route{Name: "session", SessionID: ev.NewSessionID})
			}
		})
	case controller.SpecHandoffFailed:
		a.post(func() {
			if v := a.views[ev.SessionID]; v != nil && ev.Err != nil {
				v.SetErr(L("The new session did not start: %s", ev.Err.Error()))
			}
		})
	case controller.DaemonNotification:
		switch ev.Method {
		case protocol.NotificationWorktreeRemoved, protocol.NotificationWorktreeBranchChanged:
			go a.reloadList()
		case protocol.NotificationCronStateChanged:
			a.loopsChanged(ev.Params)
		}
	case controller.SessionNotification:
		if ev.Raw.Type == "droid_working_state_changed" {
			var n struct {
				NewState       string `json:"newState"`
				BackgroundWork *int64 `json:"backgroundWork"`
			}
			_ = jsonUnmarshal(ev.Raw.Raw, &n)
			a.mu.Lock()
			if a.busy[ev.SessionID] != n.NewState {
				a.busy[ev.SessionID] = n.NewState
				a.busyVer++
			}
			fresh := n.NewState != "idle" && a.listDone && !a.unlisted[ev.SessionID] && findSummary(a.listed, ev.SessionID) == nil
			if fresh {
				if a.unlisted == nil {
					a.unlisted = map[string]bool{}
				}
				a.unlisted[ev.SessionID] = true
			}
			a.mu.Unlock()
			if n.BackgroundWork != nil {
				a.noteBackgroundWork(ev.SessionID, int(*n.BackgroundWork))
			}
			a.scheduleSync()
			if fresh {
				go a.readUntilListed(ev.SessionID)
			} else if n.NewState == "idle" {
				go a.refreshList()
			}
		}
		switch ev.Raw.Type {
		case "session_inactivity", "session_process_exited", "session_closed":
			a.noteBackgroundWork(ev.SessionID, 0)
		}
		if ev.Raw.Type == "child_session_available" {
			go a.refreshList()
		}
		if ev.Raw.Type == "session_title_updated" {
			go a.refreshList()
		}
		switch ev.Raw.Type {
		case "agent_turn_completed":
			var n protocol.AgentTurnCompletedNotification
			if jsonUnmarshal(ev.Raw.Raw, &n) == nil {
				turn := observedTurnCredits{
					own: creditValue(&n.TokenUsage), children: creditValue(n.ChildTokenUsage),
					ownTokens: &n.TokenUsage, childTokens: n.ChildTokenUsage,
					at: a.cfg.Now(),
				}
				if n.DurationMs != nil && *n.DurationMs > 0 {
					turn.took = time.Duration(*n.DurationMs * float64(time.Millisecond))
				}
				id := ev.SessionID
				a.post(func() {
					if v := a.views[id]; v != nil {
						v.setTurnCredits(turn)
					}
				})
			}
		case "tool_result":
			// The Daemon edits files while a turn runs.
			id := ev.SessionID
			a.post(func() {
				if v := a.views[id]; v != nil {
					v.gitStale()
				}
			})
		case "mcp_status_changed", "mcp_auth_required", "mcp_auth_completed":
			id := ev.SessionID
			a.post(func() {
				if v := a.views[id]; v != nil {
					v.toolsStale()
				}
			})
		}
	}
}

type olderState int

const (
	olderUnread olderState = iota
	olderReading
	olderRead
)

// olderPages are the pages a read of the first page leaves: the cursor
// after it, and edge, its oldest Session's date in Unix seconds.
type olderPages struct {
	gen    uint64
	cursor float64
	edge   int64
}

// refreshList reads the first page of Sessions again and keeps the older
// ones read before. The first time, or once reloadList made them stale,
// it reads every page after it as well, which can take a while.
func (a *App) refreshList() {
	cl, err := a.ctl.Client()
	if err != nil {
		return
	}
	gen := a.startList()
	limit := float64(sessionPage)
	show := prefs.ShowArchived.Get(a.prefs)
	res, err := cl.ListAvailableSessions(a.ctx, protocol.ListAvailableSessionsParams{Limit: &limit, IncludeArchived: &show})
	if p := a.setList(gen, res, err); p != nil {
		a.readOlder(*p, show)
	}
}

// unlistedReads are the waits between reads of the list for a Session
// that works before the Daemon lists it, the last one repeated: the Daemon
// announces a run of an Automation before it is on disk.
var unlistedReads = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second}

// readUntilListed reads the list until it has the Session id, the Session
// stops working, or the connection is gone.
func (a *App) readUntilListed(id string) {
	defer func() {
		a.mu.Lock()
		delete(a.unlisted, id)
		a.mu.Unlock()
	}()
	for i := 0; ; i++ {
		if _, err := a.ctl.Client(); err != nil {
			return
		}
		a.refreshList()
		a.mu.Lock()
		done := a.busy[id] == "idle" || findSummary(a.listed, id) != nil
		a.mu.Unlock()
		if done {
			return
		}
		select {
		case <-a.ctx.Done():
			return
		case <-time.After(unlistedReads[min(i, len(unlistedReads)-1)]):
		}
	}
}

// reloadList reads every page again, for a change the first page may not
// show: an older Session archived or renamed, another connection.
func (a *App) reloadList() {
	a.mu.Lock()
	a.older = olderUnread
	a.olderGen++
	a.mu.Unlock()
	a.refreshList()
}

// startList counts a read of the first page, which setList then takes.
func (a *App) startList() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.listGen++
	return a.listGen
}

// setList takes the first page of read gen, unless a newer read started,
// with the older Sessions kept. It returns the pages left to read, if
// they are to be read.
func (a *App) setList(gen uint64, res *protocol.ListAvailableSessionsResult, err error) *olderPages {
	a.mu.Lock()
	if gen != a.listGen {
		a.mu.Unlock()
		return nil
	}
	a.listDone = true
	if err != nil {
		a.listErr = err.Error()
		a.mu.Unlock()
		a.scheduleSync()
		return nil
	}
	a.listErr = ""
	page := summariesOf(res.Sessions)
	a.pageIDs = make(map[string]bool, len(page))
	for _, s := range page {
		a.pageIDs[s.SessionID] = true
	}
	a.listVer++
	if !res.HasMore || res.NextCursor == nil || len(res.Sessions) == 0 {
		a.listed = page
		a.older = olderRead
		a.olderGen++
		full := slices.Clone(a.listed)
		a.mu.Unlock()
		a.keepList(full)
		a.scheduleSync()
		return nil
	}
	edge := int64(res.Sessions[0].UpdatedAt)
	for _, s := range res.Sessions {
		edge = min(edge, int64(s.UpdatedAt))
	}
	list := page
	for _, s := range a.listed {
		if !a.pageIDs[s.SessionID] && s.UpdatedAt <= edge {
			list = append(list, s)
		}
	}
	a.listed = list
	var next *olderPages
	if a.older == olderUnread {
		a.older = olderReading
		a.olderGen++
		next = &olderPages{gen: a.olderGen, cursor: *res.NextCursor, edge: edge}
	}
	a.mu.Unlock()
	a.scheduleSync()
	return next
}

// readOlder reads the pages p leaves, then puts them in place of the
// older Sessions kept until then.
func (a *App) readOlder(p olderPages, show bool) {
	failed := func() {
		a.mu.Lock()
		if a.olderGen == p.gen {
			a.older = olderUnread
		}
		a.mu.Unlock()
	}
	cl, err := a.ctl.Client()
	if err != nil {
		failed()
		return
	}
	var read []protocol.DaemonAvailableSessionInfo
	limit, cursor := float64(sessionPage), p.cursor
	for {
		res, err := cl.ListAvailableSessions(a.ctx, protocol.ListAvailableSessionsParams{Limit: &limit, IncludeArchived: &show, EndBefore: &cursor})
		if err != nil {
			failed()
			return
		}
		a.mu.Lock()
		stale := a.olderGen != p.gen
		a.mu.Unlock()
		if stale {
			return
		}
		read = append(read, res.Sessions...)
		if !res.HasMore || res.NextCursor == nil || *res.NextCursor == cursor {
			break
		}
		cursor = *res.NextCursor
	}
	older := summariesOf(read)
	a.mu.Lock()
	if a.olderGen != p.gen {
		a.mu.Unlock()
		return
	}
	var list []sessions.Summary
	kept := map[string]bool{}
	for _, s := range a.listed {
		if a.pageIDs[s.SessionID] || s.UpdatedAt > p.edge {
			list = append(list, s)
			kept[s.SessionID] = true
		}
	}
	for _, s := range older {
		if !kept[s.SessionID] {
			list = append(list, s)
		}
	}
	a.listed = list
	a.listVer++
	a.older = olderRead
	full := slices.Clone(a.listed)
	a.mu.Unlock()
	a.keepList(full)
	a.scheduleSync()
}

func summariesOf(list []protocol.DaemonAvailableSessionInfo) []sessions.Summary {
	out := make([]sessions.Summary, 0, len(list))
	for _, s := range list {
		tags := make([]sessions.Tag, len(s.Tags))
		for i, t := range s.Tags {
			tags[i] = sessions.Tag{Name: t.Name, Metadata: t.Metadata}
		}
		if sessions.IsDraft(tags) || sessions.IsMemory(tags) {
			continue
		}
		sum := sessions.Summary{
			SessionID:        s.SessionID,
			Title:            trimOr(s.Title, L("Untitled session")),
			Cwd:              s.Cwd,
			RepoRoot:         s.RepoRoot,
			UpdatedAt:        int64(s.UpdatedAt),
			ArchivedAt:       s.ArchivedAt,
			Tags:             tags,
			ParentID:         sessions.ContinuationParent(tags),
			CallingSessionID: s.CallingSessionID,
			CallingToolUseID: s.CallingToolUseID,
			OrganizationID:   s.OrganizationID,
		}
		if s.MessagesCount != nil {
			n := int(*s.MessagesCount)
			sum.MessagesCount = &n
		}
		if w := s.Worktree; w != nil && w.RemovedAt == "" && w.Path != "" {
			sum.Worktree = &sessions.Worktree{Path: w.Path, Branch: w.Branch, RepoRoot: w.RepoRoot, Lifecycle: string(w.Lifecycle)}
		}
		for _, art := range s.Artifacts {
			if art.URL != "" {
				sum.Artifacts = append(sum.Artifacts, sessions.Artifact{
					Kind:  string(art.Kind),
					URL:   art.URL,
					Title: art.Title,
				})
			}
		}
		out = append(out, sum)
	}
	return out
}

// Go shows another page. Main thread only.
func (a *App) Go(r Route) {
	prev := a.routeSig.Peek()
	if r.Name == "settings" && prev.Name != "settings" {
		a.setSettingsBack(prev)
	}
	r = a.inWorkstream(r)
	if r != prev {
		if r.Name == "automations" && prev.Name == "automations" && r.Automation != "" {
			a.keepOnlyFreshAutomationSecret(r.Automation)
		} else {
			a.clearFreshAutomationSecrets()
		}
	}
	a.closeWorkstreamDrawer()
	if r.Name == "session" {
		a.setShownSession(r.SessionID)
	} else if r.Name != "workstream" {
		a.setShownSession("")
	}
	a.routeSig.Set(r)
	// Picking anything in the drawer is the end of the drawer's job.
	a.drawerOpenSig.Set(false)
	if r.Name == "session" {
		a.clearUnread(r.SessionID)
		a.viewed(r.SessionID)
		prefs.LastSessionID.Set(a.prefs, r.SessionID)
		if !a.openElsewhereSession(r.SessionID) {
			a.view(r.SessionID).Open()
			a.remember(r.SessionID)
		}
	}
	if r.Name == "new" {
		a.newPage.reset(r)
	} else {
		a.newPage.init()
		a.newPage.mu.Lock()
		a.newPage.creating = false
		a.newPage.visitGen++
		a.newPage.mu.Unlock()
		a.newPage.creatingSig.Set(false)
		a.dropDraft()
	}
	if r.Name == "automations" {
		a.enterAutomations(r)
	}
	if r.Name == "readiness" {
		a.refreshReadiness()
	}
}

// Route is the page shown (non-tracking snapshot for callers and tests).
func (a *App) Route() Route { return a.routeSig.Peek() }

// View mounts the retained window tree.
func (a *App) View() {
	c := ui.Current()
	var alive atomic.Bool
	alive.Store(true)
	a.postMu.Lock()
	a.mainCtx = c
	a.postFn = func(fn func()) {
		if !alive.Load() {
			return
		}
		c.Post(func() {
			if alive.Load() {
				fn()
			}
		})
	}
	a.postMu.Unlock()
	ui.OnCleanup(func() {
		alive.Store(false)
		a.postMu.Lock()
		if a.mainCtx == c {
			a.mainCtx = nil
			a.postFn = nil
		}
		a.postMu.Unlock()
	})
	if a.bgDirty.Load() || a.prefsVer.Load() != a.prefsRevSig.Peek() || a.hostVer.Load() != a.hostRevSig.Peek() ||
		a.storeMetaVer.Load() != a.storeMetaRevSig.Peek() || a.updaterVer.Load() != a.updaterRevSig.Peek() {
		c.Post(a.syncBackground)
	}

	// Keep the window's theme synchronized with Kit's Appearance and the phone
	// root background rule.
	type themeKey struct {
		app       kit.Appearance
		onSidebar bool
	}
	ui.Watch(func() themeKey {
		r := a.routeSig.Get()
		onSidebar := r.Name == "home" || (r.Name == "settings" && r.Tab == "")
		return themeKey{app: a.kit.Appearance(), onSidebar: onSidebar}
	}, func(tk, _ themeKey) {
		ut := a.kit.UITheme(c.Theme())
		if a.cfg.Phone && !tk.onSidebar {
			ut.Background = a.kit.T.Background
		}
		c.SetTheme(ut)
	})

	// Track window width & zoom -> narrowSig, closing drawer when widened.
	sizeR := c.Size()
	ui.Watch(func() bool {
		w := sizeR.Get().Width
		a.prefsRevSig.Get()
		if a.cfg.Phone {
			return true
		}
		zoom := float32(prefs.Zoom.Get(a.prefs))
		if zoom <= 0 {
			zoom = 1
		}
		return w > 0 && w/zoom < narrowWidth
	}, func(narrow, _ bool) {
		a.narrowSig.Set(narrow)
		if !narrow || a.cfg.Phone {
			a.drawerOpenSig.Set(false)
		}
	})

	// Periodic clock tick for relative timestamps in the sidebar.
	clock := kit.Clock(30 * time.Second)
	ui.Watch(clock.Get, func(_, _ time.Time) {
		a.clockSig.Set(a.cfg.Now())
	})

	// Restore the last opened Session once the first list arrives.
	ui.Watch(a.listDoneSig.Get, func(done, _ bool) {
		if done {
			a.restoreLast(a.allListedMemo.Peek(), true)
		}
	})

	// Keep elsewhere, live automation runs and Workstreams synchronized with the
	// merged session list and activity map.
	type listActivity struct {
		listed []sessions.Summary
		doing  map[string]activity.Activity
	}
	ui.WatchFunc(func() listActivity {
		return listActivity{
			listed: a.allListed(),
			doing:  a.currentActivity(),
		}
	}, func(la, _ listActivity) {
		a.syncElsewhereOpened(la.listed)
		a.noteLiveRuns(la.listed, la.doing)
		a.noteWorkstreams(la.listed, la.doing)
	}, nil)

	// Window-scoped ⌘1…⌘9 shortcuts to jump to sidebar Sessions.
	for n, key := range []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9} {
		cmd := sessionCommand(n + 1)
		ui.Shortcut(ui.Cmd, key, func() { a.Run(cmd) })
	}

	// Remount the visual tree only when Appearance (theme/font/size/density/zoom)
	// or Language changes; all normal interaction stays fine-grained and retained.
	type visualKey struct {
		app  kit.Appearance
		lang l10n.Language
	}
	ui.DynamicOn(func() visualKey {
		return visualKey{app: a.kit.Appearance(), lang: a.langSig.Get()}
	}, func(_ visualKey) {
		a.mountShell()
	})
}

func (a *App) mountShell() {
	a.worktreeDialogView()

	type shellKind uint8
	const (
		shellMain shellKind = iota
		shellSettings
		shellSignIn
		shellPhoneHome
	)
	ui.DynamicOn(func() shellKind {
		r := a.routeSig.Get()
		if r.Name == "settings" {
			return shellSettings
		}
		if a.needsSignIn() {
			return shellSignIn
		}
		if a.cfg.Phone && r.Name == "home" {
			return shellPhoneHome
		}
		return shellMain
	}, func(kind shellKind) {
		switch kind {
		case shellSettings:
			a.settingsPage()
		case shellSignIn:
			a.signInPage()
		case shellPhoneHome:
			a.phoneList()
		default:
			a.mountMainShell()
		}
	})
}

func (a *App) mountMainShell() {
	t := a.kit.T
	root := t.Sidebar
	if a.cfg.Phone {
		root = t.Background
	}

	open := ui.AnimateTo(func() float32 {
		if a.sidebarVisibleMemo.Get() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut})

	ui.Row().Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Align(s.Stretch),
		s.Background(root),
		s.TextColor(t.Foreground),
	).Children(func() {
		ui.Show(func() bool { return !a.narrowSig.Get() }, func() {
			// Animated here, not with a Transition: that moves the box after
			// the layout, so the main panel would jump to its new width. The
			// share shown animates, not the width, so that the width follows
			// a drag of the edge at once.
			ui.Column().Style(
				s.Height(s.Fill),
				s.Overflow(s.ClipX),
				s.NoShrink(true),
				s.Width(func() s.Length { return s.Px(open.Get() * a.sidebarWidth()) }),
				s.Invisible(func() bool { return open.Get() == 0 }),
			).Children(func() {
				ui.Column().Style(
					s.Width(func() s.Length { return s.Px(a.sidebarWidth()) }),
					s.Height(s.Fill),
				).Children(func() {
					a.sidebarView()
				})
			})
		}, func() {
			a.drawer(a.sidebarView)
		})

		// The web Client keeps the main panel's left border while the sidebar is
		// hidden; a phone's page has no sidebar beside it, only the screen's edge.
		mainStyle := []s.Attr{
			s.Grow(1),
			s.MinWidth(0),
			s.Height(s.Fill),
			s.Background(t.Background),
			s.Overflow(s.Clip),
		}
		if !a.cfg.Phone {
			mainStyle = append(mainStyle, s.BorderWidth(0, 0, 0, 1), s.BorderColor(t.Border))
		}
		ui.Column().Style(mainStyle...).Children(func() {
			ui.Show(func() bool { return !a.startingUp() }, func() {
				a.banner()
			})
			type pageKey struct {
				kind      string
				sessionID string
				pageID    string
			}
			ui.DynamicOn(func() pageKey {
				r := a.routeSig.Get()
				starting := a.startingUp()
				switch {
				case r.Name == "session":
					if _, _, ok := a.elsewhereOf(r.SessionID, a.allListed()); ok {
						return pageKey{kind: "elsewhere", sessionID: r.SessionID}
					}
					return pageKey{kind: "session", sessionID: r.SessionID}
				case r.Name == "automations":
					return pageKey{kind: "automations"}
				case r.Name == "readiness":
					return pageKey{kind: "readiness"}
				case r.Name == "page" && a.extensionPage(r.Page) != nil:
					return pageKey{kind: "page", pageID: r.Page}
				case starting && a.following():
					return pageKey{kind: "following-start"}
				case starting && a.cfg.Host != nil && func() bool { a.hostRevSig.Get(); return a.cfg.Host.HasCredential() }():
					// Home with nothing to show yet; the New session page would flash.
					return pageKey{kind: "starting-up"}
				default:
					return pageKey{kind: "new"}
				}
			}, func(pk pageKey) {
				switch pk.kind {
				case "elsewhere":
					a.elsewhereView(pk.sessionID)
				case "session":
					a.sessionPage(pk.sessionID)
				case "automations":
					a.automationsPage()
				case "readiness":
					a.readinessPage()
				case "page":
					if p := a.extensionPage(pk.pageID); p != nil {
						a.extensionPageView(p)
					}
				case "following-start":
					a.followingStartView()
				case "starting-up":
					a.startingUpView()
				default:
					a.newSessionPage()
				}
			})
		})

		a.cornerCards()
		a.workstreamToast()

		ui.Show(func() bool { return !a.narrowSig.Get() && open.Get() == 1 }, func() {
			a.sidebarEdge()
		})
	})
	a.newWorkstreamDialog()
	a.workstreamSettingsDialog()
	a.archiveWorkstreamDialog()
	a.renameAgentDialog()
	a.archiveAgentForceDialog()
	a.remoteFilePreviewDialog()
	a.editTaskDialog()
	if a.cfg.Phone {
		a.phoneEdgeBack()
	}

	// The toggle stays put at the window's top left; the sidebar slides under it.
	ui.Show(func() bool { return !a.narrowSig.Get() }, func() {
		ui.Overlay(func() {
			left := func() s.Length { return s.Px(a.trafficLightClearance() + 8) }
			label := func() string {
				if a.sidebarVisibleMemo.Get() {
					return L("Hide sidebar")
				}
				return L("Show sidebar")
			}
			a.kit.IconButton("panel-left", L("Hide sidebar"), 32).
				Label(label).
				Tooltip(func() string { return withShortcut(label(), CmdToggleSidebar) }).
				Expanded(a.sidebarVisibleMemo).
				OnClick(func() { a.Run(CmdToggleSidebar) }).
				Style(s.Position(s.Absolute), s.Left(left), s.Top(6))
		})
	})
}

// trafficLightClearance returns the horizontal room occupied by the macOS
// window controls (traffic lights) at the window's top-left corner.
// In a live hidden-inset window it reads MyGo's TitleBar signal so full-screen
// windows collapse cleanly to 0 and non-default control positions stay aligned.
// In headless tests (LiveTitleBar == false) it returns the reference 68px width
// whenever InsetTop is set.
func (a *App) trafficLightClearance() float32 {
	if !a.cfg.InsetTop {
		return 0
	}
	if a.cfg.LiveTitleBar {
		return ui.Current().TitleBar().Get().Left
	}
	return 68
}

// The sidebar's edge resizes it between these widths, in px of the default
// text size, as prefs.SidebarWidth keeps it.
const (
	sidebarMinWidth = 180
	sidebarMaxWidth = 480
)

// sidebarEdge is the line between the sidebar and the page.
// Dragged, or moved with the arrows once it has the focus, it resizes the
// sidebar; a double click puts back the default width. A drag is saved as it
// ends, not at each move: the preferences are one file, written whole.
func (a *App) sidebarEdge() {
	k, t := a.kit, a.kit.T
	grip := k.Px(6)
	px := func() float32 { return a.sidebarWidth() * 16 / k.Rem }
	heldSig := ui.NewSignal(false)
	var dragStartX, dragStartPx float32
	var edge ui.Element

	edge = ui.Box().Ref(&edge).Group().
		Role(ui.RoleSplitter).
		Label(L("Resize sidebar")).
		Focusable().
		FocusRing(false).
		Range(sidebarMinWidth, sidebarMaxWidth, func() float64 { return math.Round(float64(px())) }).
		Step(16).
		OnPointer(func(ev ui.PointerEvent) {
			if ev.Button != 0 && (ev.Kind == ui.PointerPress || ev.Kind == ui.PointerMove) {
				return
			}
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Clicks == 2 {
					heldSig.Set(false)
					a.sidebarDragWidthSig.Set(0)
					a.prefs.Remove(prefs.SidebarWidth.Key)
					a.syncPrefs()
					return
				}
				dragStartX = ev.Window.X
				dragStartPx = a.sidebarWidthMemo.Peek() * 16 / k.Rem
				heldSig.Set(true)
			case ui.PointerMove:
				if heldSig.Peek() {
					// The drag adds up unclamped, so the edge comes back only with the
					// pointer once it was dragged past either end.
					dx := (ev.Window.X - dragStartX) * 16 / k.Rem
					a.sidebarDragWidthSig.Set(dragStartPx + dx)
				}
			case ui.PointerRelease, ui.PointerCancel:
				if heldSig.Peek() {
					heldSig.Set(false)
					if w := a.sidebarDragWidthSig.Peek(); w != 0 {
						a.saveSidebarWidth(w)
						a.sidebarDragWidthSig.Set(0)
					}
				}
			}
		}).
		OnKey(func(ev ui.KeyEvent) bool {
			if ev.Mods != 0 {
				return false
			}
			cur := a.sidebarWidthMemo.Peek() * 16 / k.Rem
			switch ev.Key {
			case ui.KeyLeft:
				a.saveSidebarWidth(cur - 16)
				return true
			case ui.KeyRight:
				a.saveSidebarWidth(cur + 16)
				return true
			}
			return false
		}).
		Style(
			s.Position(s.Absolute),
			s.Left(func() s.Length { return s.Px(a.sidebarWidth() - grip/2) }),
			s.Top(0),
			s.Bottom(0),
			s.Width(grip),
			s.Cursor(s.CursorResizeEW),
		).
		Children(func() {
			// Over the main panel's left border, which starts at sidebarWidth.
			ui.Box().PassThrough(true).Style(
				s.Position(s.Absolute),
				s.Left(grip/2-0.5),
				s.Top(0),
				s.Bottom(0),
				s.Width(2),
				s.Background(s.Transparent),
				s.GroupHover(s.Background(t.Tint)),
				s.When(func() bool { return heldSig.Get() || edge.FocusVisible() }, s.Background(t.Tint)),
			)
		})
}

// saveSidebarWidth keeps px, in px of the default text size, as the
// sidebar's width.
func (a *App) saveSidebarWidth(px float32) {
	px = min(max(px, sidebarMinWidth), sidebarMaxWidth)
	prefs.SidebarWidth.Set(a.prefs, math.Round(float64(px)))
	a.syncPrefs()
}

// restoreLast reopens the Session that was open last, once the first list
// confirms it still exists; going home on purpose afterwards sticks.
func (a *App) restoreLast(listed []sessions.Summary, listDone bool) {
	if !listDone {
		return
	}
	a.listOnce.Do(func() {
		if a.routeSig.Peek().Name != "home" {
			return
		}
		if last := prefs.LastSessionID.Get(a.prefs); last != "" && findSummary(listed, last) != nil {
			a.Go(Route{Name: "session", SessionID: last})
		}
	})
}

func findSummary(list []sessions.Summary, id string) *sessions.Summary {
	for i := range list {
		if list[i].SessionID == id {
			return &list[i]
		}
	}
	return nil
}

// banner says the connection dropped, as the web Client's ReconnectingBanner.
func (a *App) banner() {
	k, t := a.kit, a.kit.T
	show := func() bool {
		st := a.statusSig.Get()
		return !st.Connected && (st.Reconnecting || st.Failure != nil)
	}
	ui.Show(show, func() {
		ui.Row().Role(ui.RoleStatus).Style(
			s.Gap(k.Px(8)),
			s.Padding(k.Px(6), k.Px(16)),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(t.Border),
			s.Background(t.Attention.Alpha(0.1)),
			s.Align(s.Center),
		).Children(func() {
			ui.Show(func() bool { return a.statusSig.Get().Reconnecting }, func() {
				k.Spinner(14, t.AttentionForeground)
			})
			kit.TextOf(k, func() string {
				st := a.statusSig.Get()
				if !st.Reconnecting && st.Failure != nil {
					return L("Not connected to Droid: %s", failureText(st.Failure))
				}
				return L("Reconnecting to Droid…")
			}, 12, 16).Style(s.TextColor(t.AttentionForeground))
		})
	})
}

// Package sessionview draws one Session as Droi's window does: its
// transcript with tool calls, Markdown, pictures and subagent cards, the
// Prompts the Daemon asks (permission requests and AskUser questions), and
// a plain-text composer. It reaches the Daemon through the Go SDK's
// Controller and the rest of its app through an Env, so another app draws
// it too.
package sessionview

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	droid "github.com/kkkk2323/droid-sdk-go"
	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
	"github.com/kkkk2323/droi/apps/native/pkg/subagents"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

// LoadedMessageLimit is how many of a Session's latest messages a load
// brings, as the web Client's LOADED_MESSAGE_LIMIT.
const LoadedMessageLimit = 400

// olderPage is how many messages one daemon.get_session_messages brings.
const olderPage = 100

// keepLoadedAtEnd is how many messages a Session may hold loaded while its
// transcript shows its end: past it, the older ones the user read back to
// are let go of, down to LoadedMessageLimit. releaseAbove is how many a
// Session not shown may hold even away from its end.
const (
	keepLoadedAtEnd = 4 * LoadedMessageLimit
	releaseAbove    = 5 * LoadedMessageLimit
)

// recentTurns is how many visible user turns trimming always keeps: the
// current or last turn and the two before it.
const recentTurns = 3

// autoTopUpMaxPages bounds how many older pages Open pulls to find the turn
// boundaries of the loaded window.
const autoTopUpMaxPages = 100

// ColumnWidth is the reading column's max-w-3xl, which the transcript,
// the Prompts and the composer share.
const ColumnWidth = 768

// Env is what a View needs from its app.
type Env struct {
	// Controller is the Daemon's.
	Controller *controller.Controller
	// Ctx ends the calls the View makes; context.Background when nil.
	Ctx context.Context
	// Kit is what to draw with, read as the View mounts and when its
	// Appearance changes.
	Kit func() *kit.Kit
	// Update, optional, runs fn on the UI thread when the View is not mounted;
	// while mounted, updates marshal directly through MyGo's Context.Post.
	Update func(fn func())
	// Now is the clock, for the turns' times; time.Now when nil.
	Now func() time.Time
	// Revisions, optional, counts the Store's changes to each Session
	// (preserved for ADR 0022 callers; mounted Views subscribe directly).
	Revisions *Revisions

	// OpenSession opens a subagent's Session from its card; nil leaves the
	// card without its Open button.
	OpenSession func(id string)
	// Quote takes a reply the transcript's menu quotes; nil quotes it in the
	// plain composer.
	Quote func(text string)
	// ScrollShortcut is how the shortcut that scrolls to the latest reads,
	// such as "⌘J", for the button's tooltip; "" tells none.
	ScrollShortcut string
	// Overlay mounts over the transcript's list, in a box the list fills;
	// width follows the list's outer width reactively.
	Overlay func(sess ui.Reader[*session.Session], width ui.Reader[float32])
	// Agent tells of the Workstream agent whose Session is id, for the rows
	// of the orchestrator's tools and for agent:// links; nil when no
	// Workstream is shown.
	Agent func(id string) (AgentInfo, bool)
	// Task tells of the Workstream task whose id is target, for task:// links
	// and TASK-n references; nil when no Workstream or tasks are loaded.
	Task func(id string) (TaskInfo, bool)
	// WorkstreamRev, optional, returns the revision of the Workstream's agents
	// and tasks. It is read inside a reactive effect, so a getter backed by a
	// signal makes agent:// and task:// dots follow state changes in place.
	WorkstreamRev func() uint64
	// OpenAgents shows the list of the Workstream's agents; nil leaves the
	// list_agents row without the click.
	OpenAgents func()
	// OnLink handles clicks on Markdown links; returning false falls back to
	// opening http/https/mailto URLs in the system browser, or local files
	// and folders with the system's default application.
	OnLink func(url string) bool
	// OpenLocal, optional, opens a local path with the system's default
	// application; nil uses the platform's opener. Tests inject it.
	OpenLocal func(path string) error
	// RevealLocal, optional, shows a local path in the file manager; nil uses
	// the platform's revealer. Tests inject it.
	RevealLocal func(path string) error
	// CodeLink turns an inline-code span into a link destination when it
	// returns ok == true (e.g. `TASK-1` -> task://TASK-1).
	CodeLink func(code string) (dest string, ok bool)
	// LoadImage, optional, loads an image URL (such as document://evidence/...)
	// before falling back to local workspace image files.
	LoadImage func(url string) (ui.ImageSource, error)
	// LoadImageWithBytes, optional, loads an image URL once and returns the
	// decoded image with its original bytes and file name, so dragging it out
	// does not read the image again. It takes precedence over LoadImage and
	// LoadImageFile.
	LoadImageWithBytes func(url string) (src ui.ImageSource, data []byte, name string, err error)
	// LoadImageFile, optional, loads an image URL's original bytes and file
	// name for dragging it out. Nil leaves those images clickable but not
	// draggable.
	LoadImageFile func(url string) (data []byte, name string, err error)
	// StartFileDrag, optional, starts a native drag of promised files from
	// the host window; nil leaves pictures click-only.
	StartFileDrag FileDragStart
	// Local tells whether the Daemon runs on this computer, where a
	// background command's output file and process can be looked at; nil
	// when it never does.
	Local func() bool
	// Empty mounts what stands in for a Session with no messages yet, and
	// reports whether it did; false keeps the prompt to start.
	Empty func() bool
	// FoldActivity is kept for callers that set it. Activity Summary
	// folding now applies to every Session, orchestrator or not.
	FoldActivity bool
	// NewWebView creates a sandboxed embedded web view in the host window
	// for rendering <droid-visualization> blocks; nil falls back to a native
	// summary card.
	NewWebView func(mygo.WebViewOptions) (*mygo.WebView, error)
	// Suspended reports whether the host window is hidden or minimized, so
	// embedded visualization web views can suspend to save memory on
	// platforms that support Page.Suspend (WebView2 on Windows).
	Suspended ui.Reader[bool]
}

// Revisions counts each Session's changes in the Store. Kept as a public
// ADR 0022 bridge; mounted Views subscribe directly to the Store.
type Revisions struct {
	m sync.Map // Session id → *revision
}

type revision struct {
	all, messages atomic.Int64
}

func (r *Revisions) of(id string) *revision {
	n, _ := r.m.LoadOrStore(id, new(revision))
	return n.(*revision)
}

// Bump counts a change to Session id, which may be to its messages. Any goroutine.
func (r *Revisions) Bump(id string) {
	n := r.of(id)
	n.all.Add(1)
	n.messages.Add(1)
}

// Note counts the change e reports, as a change to the Session's messages
// only when it can be one. Any goroutine.
func (r *Revisions) Note(e session.Event) {
	n := r.of(e.SessionID)
	n.all.Add(1)
	switch e.Kind {
	case session.EventMessagesUpdated, session.EventLoadStateChanged, session.EventRegistered, session.EventRemoved:
		n.messages.Add(1)
	}
}

// Load is the count of Session id's changes.
func (r *Revisions) Load(id string) int64 { return r.of(id).all.Load() }

// Messages is the count of the changes that could change Session id's messages.
func (r *Revisions) Messages(id string) int64 { return r.of(id).messages.Load() }

// Watch counts every change the Store reports, then calls changed, until
// the returned function is called.
func (r *Revisions) Watch(store *session.Store, changed func()) (unsubscribe func()) {
	return store.Subscribe(func(e session.Event) {
		r.Note(e)
		if changed != nil {
			changed()
		}
	})
}

type loadStatus struct {
	loading      bool
	loadErr      string
	olderLoading bool
	olderErr     string
}

type zoomState struct {
	bm     *ui.Bitmap
	label  string
	origW  int
	origH  int
	failed bool
	drag   *imageDragFile
}

// zoomItem is one picture in a strip's Lightbox gallery: a snapshot of an
// artifact and its accessible label, with its original image for decoding.
type zoomItem struct {
	id    string
	label string
	img   transcript.Image
	drag  *imageDragFile
}

// zoomGallery is the multi-picture Lightbox's snapshot of one Thinking
// State's artifacts and the index showing now. An empty items list is the
// single-picture zoom.
type zoomGallery struct {
	items []zoomItem
	idx   int
}

func sameZoomGallery(a, b zoomGallery) bool {
	if a.idx != b.idx || len(a.items) != len(b.items) {
		return false
	}
	if len(a.items) == 0 {
		return true
	}
	return &a.items[0] == &b.items[0]
}

// View is the state of one Session's page, kept while its app shows it so
// that going back finds it where it was.
type View struct {
	env Env
	id  string

	builder      transcript.Builder
	noticeReader transcript.NoticeReader
	notices      []transcript.Notice
	entries      []*transcript.Entry
	built        int64
	rowCache     rowCache
	rowsGen      uint64
	// rowSlots backs listItems: [0]=lead, [1..n]=rows, [n+1]=activity.
	rowSlots     []*rowSlot
	slotMap      map[string]*rowSlot
	leadSlot     *rowSlot
	activitySlot *rowSlot

	// Reactive signals driving the retained UI.
	sessionSig         *ui.Signal[*session.Session]
	loadedSig          *ui.Signal[bool]
	hasLoadedSig       *ui.Signal[bool]
	loadSig            *ui.Signal[loadStatus]
	workingSig         *ui.Signal[string]
	compactingSig      *ui.Signal[bool]
	retryAttemptSig    *ui.Signal[int]
	hasOlderSig        *ui.Signal[bool]
	msgCountSig        *ui.Signal[int]
	hasEntriesSig      *ui.Signal[bool]
	entriesSig         *ui.Signal[[]*transcript.Entry]
	noticesSig         *ui.Signal[[]transcript.Notice]
	listItems          *ui.Signal[[]*rowSlot]
	listWidthSig       *ui.Signal[float32]
	permsSig           *ui.Signal[[]controller.Permission]
	asksSig            *ui.Signal[[]controller.AskUser]
	errSig             *ui.Signal[string]
	promptErrSig       *ui.Signal[string]
	foldActivitySig    *ui.Signal[bool]
	pendingJumpSig     *ui.Signal[string]
	zoomOpenSig        *ui.Signal[bool]
	zoomImgSig         *ui.Signal[zoomState]
	zoomGallerySig     *ui.Signal[zoomGallery]
	zoomCtl            *ZoomController
	listedSig          *ui.Signal[[]sessions.Summary]
	linksMemo          *ui.Memo[*subagents.Links]
	jobsSig            *ui.Signal[[]transcript.Job]
	jobsStopping       *ui.Set[string]
	bgWorkSig          *ui.Signal[bgWorkState]
	runningActivitySig *ui.Signal[bool]

	// Currently mounted virtual list element (nil while unmounted).
	listEl *ui.ListElement[*rowSlot, string]
	// listScroll tracks the transcript list's scroll offsets reactively, so the
	// TurnRail's active mark follows wheel and scrollbar movement.
	listScroll      *ui.ScrollState
	disableAutoTrim bool
	// fetchOlderPage and topUpPages replace the controller's older-page fetch
	// and page cap in tests; nil and 0 use the controller and autoTopUpMaxPages.
	fetchOlderPage func(cursor string) (*protocol.GetSessionMessagesResult, error)
	topUpPages     int
	// trimAfter holds off trimAtEnd until the Session has this many messages,
	// so a big active turn is not rescanned on every new message.
	trimAfter       int
	lastUserEntryID string

	// Guarded by mu: written by background goroutines (Open, loadOlder, Fail,
	// answerFailed, StopJob) and synced onto UI signals on the main thread.
	mu           sync.Mutex
	loading      bool
	loadErr      string
	olderLoading bool
	olderErr     string
	errMsg       string
	promptErrMsg string
	// contextChecked marks the current load cycle as checked for a turn
	// boundary at the top of the loaded window; autoTopping holds transcript
	// building while older pages are fetched to reach it.
	contextChecked bool
	autoTopping    bool
	// releasePending asks a Release that arrived while a load or top-up was
	// running to run again once it finishes.
	releasePending bool

	// Mount / subscription lifecycle (ref-counted on UI thread).
	mountCount int
	postMu     sync.Mutex
	postFn     func(func())
	subCancel  func()
	dirtyBg    atomic.Bool

	// flags are the disclosures' open signals, by the block or call they open.
	flags map[string]*ui.Signal[bool]
	// md holds the transcript's Markdown state and caches.
	md Markdown
	// calls memoizes decoded tool call views per immutable *transcript.ToolCall.
	calls map[*transcript.ToolCall]*callView
	// scriptSectionsCache and activityPages keep a Script's parsed sections
	// and each expanded group's page counts for the life of the view.
	scriptSectionsCache map[string][]transcript.ScriptSection
	scriptActivityCache map[string]*scriptActivityState
	chipCaches          map[string]*scriptChipCache
	substepCaches       map[string]*scriptSubstepCache
	activityPages       map[string]*ui.Signal[int]
	// thinkingOpen holds each turn's Thinking State open signal, and
	// thinkingUser whether the user chose it: 1 open, -1 closed, 0 auto.
	thinkingOpen map[string]*ui.Signal[bool]
	thinkingUser map[string]int8
	// stepOpen holds each timeline step's open signal, and stepUser whether
	// the user chose it: 1 open, -1 closed, 0 auto.
	stepOpen map[string]*ui.Signal[bool]
	stepUser map[string]int8
	// thinkingLive and stepLive are scratch sets of the keys still present,
	// reused when pruning removed turns or steps.
	thinkingLive map[string]struct{}
	stepLive     map[string]struct{}
	// images caches decoded bitmaps by block/call id until Release(); an
	// entry whose picture content changed is decoded again.
	images map[string]cachedBitmap
	// imageMu guards results delivered from background decode workers.
	imageMu      sync.Mutex
	imageEpoch   uint64
	imageResults []imageResult
	imageFlush   bool
	// thumbCache holds the artifact strip's background-decoded thumbnails by
	// artifact id; fullJobs dedupes full-resolution enlargements.
	thumbCache  map[string]*artifactThumbEntry
	fullJobs    map[string]*fullDecodeJob
	zoomGen     uint64
	zoomJob     *fullDecodeJob
	zoomSrc     *zoomSource
	zoomSettled bool
	zoomPending *zoomPendingOpen
	imageDrag   imageDragController
	// subagentSigs holds per-subagent reactive revision signals.
	subagentMu   sync.Mutex
	subagentSigs map[string]*ui.Signal[int64]

	jobs      jobsState
	railBusy  bool
	sendGen   uint64
	answering *ui.Set[string]
	asks      map[string]*askState
	specs     map[string]*specAnswer
	plain     plainComposer
}

// New makes the view of Session id; Open loads it.
func New(id string, env Env) *View {
	if env.Ctx == nil {
		env.Ctx = context.Background()
	}
	if env.Now == nil {
		env.Now = time.Now
	}
	lead := &rowSlot{key: "lead", kind: rowLead}
	activity := &rowSlot{key: "activity", kind: rowActivity}
	initialSlots := []*rowSlot{lead, activity}
	v := &View{
		answering:          ui.NewSet[string](),
		env:                env,
		id:                 id,
		leadSlot:           lead,
		activitySlot:       activity,
		rowSlots:           initialSlots,
		slotMap:            map[string]*rowSlot{},
		sessionSig:         ui.NewSignalFunc[*session.Session](nil, sameSessionHandle),
		loadedSig:          ui.NewSignal(false),
		hasLoadedSig:       ui.NewSignal(false),
		loadSig:            ui.NewSignal(loadStatus{}),
		workingSig:         ui.NewSignal(string(protocol.DroidWorkingStateIdle)),
		compactingSig:      ui.NewSignal(false),
		retryAttemptSig:    ui.NewSignal(0),
		hasOlderSig:        ui.NewSignal(false),
		msgCountSig:        ui.NewSignal(0),
		hasEntriesSig:      ui.NewSignal(false),
		entriesSig:         ui.NewSignalFunc[[]*transcript.Entry](nil, nil),
		noticesSig:         ui.NewSignalFunc[[]transcript.Notice](nil, sameNoticesSlice),
		listItems:          ui.NewSignalFunc[[]*rowSlot](initialSlots, nil),
		listWidthSig:       ui.NewSignal[float32](0),
		listScroll:         ui.NewScrollState(),
		permsSig:           ui.NewSignalFunc[[]controller.Permission](nil, nil),
		asksSig:            ui.NewSignalFunc[[]controller.AskUser](nil, nil),
		errSig:             ui.NewSignal(""),
		promptErrSig:       ui.NewSignal(""),
		foldActivitySig:    ui.NewSignal(env.FoldActivity),
		pendingJumpSig:     ui.NewSignal(""),
		zoomOpenSig:        ui.NewSignal(false),
		zoomImgSig:         ui.NewSignal(zoomState{}),
		zoomGallerySig:     ui.NewSignalFunc(zoomGallery{}, sameZoomGallery),
		listedSig:          ui.NewSignalFunc[[]sessions.Summary](nil, sameSummarySlice),
		jobsSig:            ui.NewSignalFunc[[]transcript.Job](nil, nil),
		jobsStopping:       ui.NewSet[string](),
		bgWorkSig:          ui.NewSignal(bgWorkState{}),
		runningActivitySig: ui.NewSignal(false),
		flags:              map[string]*ui.Signal[bool]{},
		calls:              map[*transcript.ToolCall]*callView{},
		images:             map[string]cachedBitmap{},
		thumbCache:         map[string]*artifactThumbEntry{},
		fullJobs:           map[string]*fullDecodeJob{},
		subagentSigs:       map[string]*ui.Signal[int64]{},
		plain:              plainComposer{text: ui.NewSignal("")},
	}
	v.imageDrag = imageDragController{start: env.StartFileDrag, ctx: env.Ctx}
	emptyLinks := &subagents.Links{RunOf: v.subagentRun}
	v.linksMemo = ui.NewMemoFunc(func() *subagents.Links {
		listed := v.listedSig.Get()
		by := subagents.ByToolUse(listed)
		if len(by) == 0 {
			return emptyLinks
		}
		entries := v.entriesSig.Get()
		return &subagents.Links{ByToolUse: by, RunOf: v.subagentRun, Latest: subagents.LatestCalls(entries, by)}
	}, func(a, b *subagents.Links) bool { return a == b })
	v.md.Load = v.loadImage
	onLink := env.OnLink
	v.md.OnLink = func(u string) bool {
		if onLink != nil && onLink(u) {
			return true
		}
		v.md.openLink(u)
		return true
	}
	v.md.Local = env.Local
	v.md.Cwd = v.sessionCwd
	v.md.OpenLocal = env.OpenLocal
	v.md.RevealLocal = env.RevealLocal
	v.md.CodeLink = env.CodeLink
	v.md.Agent = env.Agent
	v.md.Task = env.Task
	v.md.WorkstreamRev = env.WorkstreamRev
	v.md.drag = &v.imageDrag
	v.md.Enlarge = func(bm *ui.Bitmap, label string) {
		v.showZoom(zoomState{bm: bm, label: label})
	}
	v.md.EnlargeImage = func(bm *ui.Bitmap, label string, drag *imageDragFile) {
		v.showZoom(zoomState{bm: bm, label: label, drag: drag})
	}
	v.syncAll()
	return v
}

func sameSessionHandle(a, b *session.Session) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.ID() == b.ID()
}

func sameNoticesSlice(a, b []transcript.Notice) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.ID != y.ID || x.Kind != y.Kind || x.Run != y.Run || x.Text != y.Text ||
			x.Status != y.Status || x.CreatedAt != y.CreatedAt || x.Summary != y.Summary {
			return false
		}
		if (x.ExitCode == nil) != (y.ExitCode == nil) || (x.ExitCode != nil && *x.ExitCode != *y.ExitCode) {
			return false
		}
	}
	return true
}

func sameSummarySlice(a, b []sessions.Summary) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return true
	}
	if &a[0] == &b[0] {
		return true
	}
	return slices.EqualFunc(a, b, func(x, y sessions.Summary) bool {
		return x.SessionID == y.SessionID && x.Title == y.Title && x.CallingSessionID == y.CallingSessionID && x.CallingToolUseID == y.CallingToolUseID
	})
}

// ID is the Session's id.
func (v *View) ID() string { return v.id }

// sessionCwd returns the Session's working directory for relative local links.
func (v *View) sessionCwd() string {
	if sess := v.sessionSig.Peek(); sess != nil {
		if cwd := sess.Cwd(); cwd != "" {
			return cwd
		}
	}
	if ctl := v.env.Controller; ctl != nil {
		if sess := ctl.Store().Session(v.id); sess != nil {
			return sess.Cwd()
		}
	}
	return ""
}

// Session returns the current *session.Session reactively (nil until the Store has it).
func (v *View) Session() *session.Session { return v.sessionSig.Get() }

// Permissions returns pending permission requests for this Session reactively.
func (v *View) Permissions() []controller.Permission { return v.permsSig.Get() }

// AskUsers returns pending AskUser prompts for this Session reactively.
func (v *View) AskUsers() []controller.AskUser { return v.asksSig.Get() }

func (v *View) kit() *kit.Kit { return v.env.Kit() }

func (v *View) look() (*kit.Kit, *theme.Tokens) {
	k := v.env.Kit()
	return k, k.T
}

// postUI runs fn on the UI thread when mounted; otherwise records dirtyBg and
// uses Env.Update if provided.
func (v *View) postUI(fn func()) {
	v.postMu.Lock()
	post := v.postFn
	v.postMu.Unlock()
	if post != nil {
		post(fn)
		return
	}
	v.dirtyBg.Store(true)
	if v.env.Update != nil {
		v.env.Update(fn)
	}
}

// Mount attaches the View's Store and Controller subscriptions to the current
// component owner. Calling Mount is optional when using Build, Transcript, or
// Composer (each ensures the View is mounted), and safe to call at the top of
// a custom session page so header/composer share one subscription.
func (v *View) Mount() {
	v.ensureMounted()
}

func (v *View) ensureMounted() {
	c := ui.Current()
	v.mountCount++
	if v.mountCount == 1 {
		v.CancelRelease()
		var alive atomic.Bool
		alive.Store(true)
		post := func(fn func()) {
			if !alive.Load() {
				return
			}
			c.Post(func() {
				if alive.Load() {
					fn()
				}
			})
		}
		v.postMu.Lock()
		v.postFn = post
		v.postMu.Unlock()

		var (
			pending  atomic.Bool
			dirtyMsg atomic.Bool
			dirtyAll atomic.Bool
			dirtySub struct {
				mu  sync.Mutex
				ids map[string]struct{}
			}
		)
		flush := func() {
			if !alive.Load() || !pending.CompareAndSwap(false, true) {
				return
			}
			post(func() {
				pending.Store(false)
				if !alive.Load() {
					return
				}
				msgs := dirtyMsg.Swap(false)
				all := dirtyAll.Swap(false)
				if all {
					v.syncAll()
				} else if msgs {
					v.syncSession(true)
					v.syncJobs(true)
				} else {
					v.syncSession(false)
					v.syncJobs(false)
				}
				dirtySub.mu.Lock()
				ids := dirtySub.ids
				dirtySub.ids = nil
				dirtySub.mu.Unlock()
				for sid := range ids {
					v.bumpSubagent(sid)
				}
			})
		}

		var unsubs []func()
		if ctl := v.env.Controller; ctl != nil {
			unsubs = append(unsubs, ctl.Store().Subscribe(func(e session.Event) {
				if e.SessionID == v.id {
					switch e.Kind {
					case session.EventMessagesUpdated, session.EventLoadStateChanged, session.EventRegistered, session.EventRemoved:
						dirtyMsg.Store(true)
						flush()
					case session.EventWorkingStateChanged, session.EventMetadataUpdated, session.EventSettingsUpdated, session.EventStreamingPlaceholderUpdated:
						flush()
					}
					return
				}
				// Subagent session updates wake only that subagent card's signal.
				switch e.Kind {
				case session.EventSubagentSummaryUpdated, session.EventMessagesUpdated, session.EventWorkingStateChanged,
					session.EventSettingsUpdated, session.EventLoadStateChanged, session.EventRegistered, session.EventRemoved:
					if v.hasSubagentWatcher(e.SessionID) {
						dirtySub.mu.Lock()
						if dirtySub.ids == nil {
							dirtySub.ids = map[string]struct{}{}
						}
						dirtySub.ids[e.SessionID] = struct{}{}
						dirtySub.mu.Unlock()
						flush()
					}
				}
			}))
			unsubs = append(unsubs, ctl.Subscribe(func(e controller.Event) {
				switch ev := e.(type) {
				case controller.PermissionRequested:
					if ev.Permission.SessionID == v.id {
						dirtyAll.Store(true)
						flush()
					}
				case controller.PermissionResolved:
					if ev.SessionID == v.id {
						dirtyAll.Store(true)
						flush()
					}
				case controller.AskUserRequested:
					if ev.AskUser.SessionID == v.id {
						dirtyAll.Store(true)
						flush()
					}
				case controller.AskUserResolved:
					if ev.SessionID == v.id {
						dirtyAll.Store(true)
						flush()
					}
				case controller.SessionNotification:
					if ev.SessionID == v.id {
						flush()
					}
				case controller.SessionLoaded:
					if ev.SessionID == v.id {
						dirtyMsg.Store(true)
						flush()
					}
				case controller.SessionNotFound:
					if ev.SessionID == v.id {
						dirtyAll.Store(true)
						flush()
					}
				}
			}))
		}

		// Sync any state that changed between New() and mount, outside the view body.
		post(func() {
			v.dirtyBg.Store(false)
			v.syncAll()
		})

		v.subCancel = func() {
			alive.Store(false)
			v.postMu.Lock()
			v.postFn = nil
			v.postMu.Unlock()
			v.stopImageWork(false)
			for _, u := range unsubs {
				if u != nil {
					u()
				}
			}
		}
	}
	ui.OnCleanup(func() {
		v.mountCount--
		if v.mountCount == 0 && v.subCancel != nil {
			v.subCancel()
			v.subCancel = nil
		}
	})
}

func (v *View) syncErr() {
	v.mu.Lock()
	e, pe := v.errMsg, v.promptErrMsg
	v.mu.Unlock()
	v.errSig.Set(e)
	v.promptErrSig.Set(pe)
}

func (v *View) syncLoad() {
	v.mu.Lock()
	st := loadStatus{
		loading:      v.loading,
		loadErr:      v.loadErr,
		olderLoading: v.olderLoading,
		olderErr:     v.olderErr,
	}
	v.mu.Unlock()
	v.loadSig.Set(st)
}

func (v *View) syncPrompts() {
	ctl := v.env.Controller
	if ctl == nil {
		return
	}
	perms := ctl.PendingPermissions(v.id)
	asks := ctl.PendingAskUsers(v.id)
	if len(v.specs) > 0 {
		keep := make(map[string]bool, len(perms))
		for _, p := range perms {
			keep[p.RequestID] = true
		}
		for id := range v.specs {
			if !keep[id] {
				delete(v.specs, id)
			}
		}
	}
	if len(v.asks) > 0 {
		keep := make(map[string]bool, len(asks))
		for _, q := range asks {
			keep[q.RequestID] = true
		}
		for id := range v.asks {
			if !keep[id] {
				delete(v.asks, id)
			}
		}
	}
	v.permsSig.Set(perms)
	v.asksSig.Set(asks)
	v.syncThinkingOpen()
}

func (v *View) syncAll() {
	v.syncLoad()
	v.syncErr()
	v.syncSession(true)
	v.syncPrompts()
	v.syncJobs(true)
}

// syncSession updates session metadata signals and, when msgsChanged is true,
// incrementally updates the transcript via BuildWithNoticesDelta and updates
// ONLY the dirty row signals from DirtyFrom.
func (v *View) syncSession(msgsChanged bool) {
	var sess *session.Session
	if ctl := v.env.Controller; ctl != nil {
		sess = ctl.Store().Session(v.id)
	}
	v.sessionSig.Set(sess)
	// While a load or its top-up runs, keep showing the loading state rather
	// than an empty transcript or a half-loaded window of tool rows.
	loaded := sess != nil && sess.LoadState() == session.Loaded && !v.isLoadingNow()
	v.loadedSig.Set(loaded)
	if loaded {
		v.hasLoadedSig.Set(true)
	}
	if sess == nil && v.hasLoadedSig.Peek() && !v.loadFailed() {
		// The Store drops a Session another connection closed
		// (session_closed), also while its page is open: load it again.
		v.Open()
	}

	ws := string(protocol.DroidWorkingStateIdle)
	retryAttempt := 0
	hasOlder := false
	msgCount := 0
	if sess != nil {
		ws = string(sess.WorkingState())
		if r := sess.LLMRetry(); r != nil {
			retryAttempt = r.Attempt
		}
		hasOlder = sess.HasOlderMessages()
		msgCount = sess.MessageCount()
	}
	v.workingSig.Set(ws)
	v.retryAttemptSig.Set(retryAttempt)
	v.hasOlderSig.Set(hasOlder)
	v.msgCountSig.Set(msgCount)

	// A window of recent messages can start in the middle of a turn, or hold
	// fewer than recentTurns user turns: pull older pages before showing it.
	if loaded && sess != nil && hasOlder && v.maybeStartTopUp(sess) {
		v.syncRows(0, false)
		return
	}

	dirtyFrom := len(v.entries)
	entriesChanged := false
	if msgsChanged && sess != nil && !v.autoTopUpNow() {
		var delta transcript.BuildDelta
		js := &v.jobs
		now := v.env.Now()
		wantJobs := js.byID == nil || msgCount != js.count || now.Sub(js.at) >= jobsRead
		sess.ReadMessages(func(msgs []protocol.FactoryDroidMessage) {
			var prefix int
			v.notices, prefix = v.noticeReader.ReadPrefix(msgs)
			if wantJobs {
				known := 0
				if js.syncedWithNotice {
					known = prefix
				}
				js.count, js.at = len(msgs), now
				js.list = js.reader.ReadFrom(msgs, known)
				js.rebuildIndex()
				js.syncedWithNotice = true
			} else {
				js.syncedWithNotice = false
			}
		})
		sess.ReadDisplayMessages(func(msgs []protocol.FactoryDroidMessage) {
			delta = v.builder.BuildWithNoticesDelta(msgs, v.notices)
		})
		if delta.Changed || len(delta.Entries) != len(v.entries) {
			v.built++
			v.entries = delta.Entries
			dirtyFrom = delta.DirtyFrom
			entriesChanged = true
			v.hasEntriesSig.Set(len(v.entries) > 0)
			v.entriesSig.Set(v.entries)
			v.noticesSig.Set(v.notices)
			if uid := lastUserEntryID(v.entries); uid != "" && uid != v.lastUserEntryID {
				v.trimAfter = 0
				v.lastUserEntryID = uid
			}
		}
	}
	v.syncRows(dirtyFrom, entriesChanged)
}

func (v *View) effectiveWorking() (ws string, running bool, streamingID string) {
	ws = v.workingSig.Peek()
	if v.compactingSig.Peek() {
		ws = string(protocol.DroidWorkingStateCompactingConversation)
	}
	running = ws != string(protocol.DroidWorkingStateIdle)
	if ws == string(protocol.DroidWorkingStateStreamingAssistantMessage) && len(v.entries) > 0 && !v.entries[len(v.entries)-1].User {
		streamingID = v.entries[len(v.entries)-1].ID
	}
	return ws, running, streamingID
}

// syncRows incrementally updates rowCache from dirtyFrom and propagates ONLY
// dirty rows into their *rowSlot signals (never touching unchanged rows).
func (v *View) syncRows(dirtyFrom int, entriesChanged bool) {
	_, running, streamingID := v.effectiveWorking()
	oldRows := len(v.rowCache.rows)
	rows, rowDirtyFrom, changed, tailText := v.cutRowsIncremental(&v.rowCache, v.entries, dirtyFrom, entriesChanged, streamingID, running)
	v.syncThinkingOpenFor(rows, rowDirtyFrom, oldRows, tailText)
	v.runningActivitySig.Set(hasRunningActivity(rows))
	if !changed && len(v.rowSlots) == len(rows)+2 {
		return
	}
	v.applyRowDelta(rows, rowDirtyFrom)
}

// applyRowDelta updates v.rowSlots and row signals from rowDirtyFrom onward.
// Unchanged/same-key prefixes are updated in place without touching listItems;
// structural tail changes mutate v.rowSlots in place to avoid O(N) full-slice
// copies on every live tool call or streaming append.
func (v *View) applyRowDelta(rows []transcriptRow, rowDirtyFrom int) {
	if rowDirtyFrom < 0 {
		rowDirtyFrom = 0
	}
	oldRowsLen := len(v.rowSlots) - 2
	if rowDirtyFrom > oldRowsLen {
		rowDirtyFrom = oldRowsLen
	}

	// Advance past any dirty-suffix prefix whose row keys/kinds match in place.
	for rowDirtyFrom < oldRowsLen && rowDirtyFrom < len(rows) {
		sl := v.rowSlots[1+rowDirtyFrom]
		r := rows[rowDirtyFrom]
		if sl.key != r.key || sl.kind != r.kind || sl.blockKind != rowBlockKind(r) {
			break
		}
		sl.data.Set(r)
		rowDirtyFrom++
	}

	// Fast path: identical row count & keys/kinds across the entire dirty suffix.
	if rowDirtyFrom == len(rows) && len(rows) == oldRowsLen {
		return
	}

	slotFor := func(r transcriptRow) *rowSlot {
		bk := rowBlockKind(r)
		sl := v.slotMap[r.key]
		if sl == nil || sl.kind != r.kind || sl.blockKind != bk {
			sl = &rowSlot{
				key:       r.key,
				kind:      r.kind,
				blockKind: bk,
				data:      ui.NewSignalFunc(r, sameTranscriptRow),
			}
			v.slotMap[r.key] = sl
		} else {
			sl.data.Set(r)
		}
		return sl
	}

	// Pure tail append: nothing removed from oldTail; append directly in place.
	if rowDirtyFrom == oldRowsLen && len(rows) > oldRowsLen {
		need := len(rows) + 2
		if cap(v.rowSlots) < need {
			grow := need - len(v.rowSlots) + 64
			v.rowSlots = slices.Grow(v.rowSlots, grow)
		}
		v.rowSlots = v.rowSlots[:1+oldRowsLen]
		for i := oldRowsLen; i < len(rows); i++ {
			v.rowSlots = append(v.rowSlots, slotFor(rows[i]))
		}
		v.rowSlots = append(v.rowSlots, v.activitySlot)
		v.listItems.Set(v.rowSlots)
		return
	}

	// Pure tail truncation: nothing added; evict removed tail slots in place.
	if rowDirtyFrom == len(rows) && len(rows) < oldRowsLen {
		for i := rowDirtyFrom; i < oldRowsLen; i++ {
			old := v.rowSlots[1+i]
			if cur, exists := v.slotMap[old.key]; exists && cur == old {
				delete(v.slotMap, old.key)
			}
		}
		v.rowSlots[1+len(rows)] = v.activitySlot
		clear(v.rowSlots[len(rows)+2:])
		v.rowSlots = v.rowSlots[:len(rows)+2]
		v.listItems.Set(v.rowSlots)
		return
	}

	// General structural change: rebuild only the dirty tail [1+rowDirtyFrom ..].
	oldTail := v.rowSlots[1+rowDirtyFrom : len(v.rowSlots)-1]
	newTailLen := len(rows) - rowDirtyFrom
	newTail := make([]*rowSlot, newTailLen)
	var kept map[string]struct{}
	if len(oldTail) > 0 && newTailLen > 8 {
		kept = make(map[string]struct{}, newTailLen)
	}
	for j := range newTailLen {
		r := rows[rowDirtyFrom+j]
		sl := slotFor(r)
		newTail[j] = sl
		if kept != nil {
			kept[r.key] = struct{}{}
		}
	}
	for _, old := range oldTail {
		keep := false
		if kept != nil {
			_, keep = kept[old.key]
		} else {
			for _, sl := range newTail {
				if sl.key == old.key {
					keep = true
					break
				}
			}
		}
		if !keep {
			if cur, exists := v.slotMap[old.key]; exists && cur == old {
				delete(v.slotMap, old.key)
			}
		}
	}
	need := len(rows) + 2
	if cap(v.rowSlots) < need {
		v.rowSlots = slices.Grow(v.rowSlots, need-len(v.rowSlots)+64)
	}
	oldLen := len(v.rowSlots)
	v.rowSlots = v.rowSlots[:need]
	copy(v.rowSlots[1+rowDirtyFrom:], newTail)
	v.rowSlots[need-1] = v.activitySlot
	if need < oldLen {
		clear(v.rowSlots[need:oldLen])
	}
	v.listItems.Set(v.rowSlots)
}

// Open loads the Session from the Daemon unless it is loaded or loading.
// Once loaded, it pulls older pages when the loaded window starts inside a
// turn or holds fewer than recentTurns user turns.
func (v *View) Open() {
	ctl := v.env.Controller
	if ctl == nil {
		return
	}
	if sess := ctl.Store().Session(v.id); sess != nil && sess.LoadState() == session.Loaded {
		v.mu.Lock()
		check := !v.contextChecked
		if check {
			v.contextChecked = true
		}
		v.mu.Unlock()
		if check {
			v.startTopUpIfNeeded(ctl, sess)
		}
		return
	}
	v.mu.Lock()
	if v.loading {
		v.mu.Unlock()
		return
	}
	v.loading, v.loadErr = true, ""
	v.contextChecked = true
	v.mu.Unlock()
	v.postUI(func() { v.syncLoad() })
	go func() {
		limit := int64(LoadedMessageLimit)
		load := func() error {
			return loadKeepingArchived(v.env.Ctx, v.id, func() error {
				// A load the Daemon refused marked the Session unknown.
				ctl.Store().ClearNotFound(v.id)
				_, err := ctl.LoadSession(v.env.Ctx, protocol.LoadSessionParams{SessionID: v.id, MessageLimit: &limit})
				return err
			}, func() (archiver, error) {
				c, err := ctl.Client()
				if err != nil {
					return nil, err
				}
				return c, nil
			})
		}
		err := loadRetryingClose(v.env.Ctx, load)
		if err == nil {
			sess := ctl.Store().Session(v.id)
			if v.topUpNeeded(sess) {
				v.mu.Lock()
				v.loading = false
				v.autoTopping = true
				v.olderLoading = true
				v.olderErr = ""
				v.mu.Unlock()
				v.postUI(func() {
					v.syncLoad()
					v.syncSession(false)
				})
				v.fetchOlderContext(ctl, sess)
				v.mu.Lock()
				v.autoTopping = false
				v.olderLoading = false
				v.mu.Unlock()
				v.postUI(func() {
					v.syncLoad()
					v.syncSession(true)
					v.releaseIfPending()
				})
				return
			}
		}
		v.mu.Lock()
		v.loading = false
		if err != nil {
			v.loadErr = err.Error()
		}
		v.mu.Unlock()
		v.postUI(func() {
			v.syncLoad()
			v.syncSession(true)
			v.releaseIfPending()
		})
	}()
}

// sessionClosingCode is the Daemon's JSON-RPC CONFLICT code, which a load
// gets while another connection is still closing the Session.
const sessionClosingCode = -32006

// closingRetryWait bounds how long Open keeps trying a load the Daemon
// refused because the Session is closing. A Session closed by another
// connection (an Automation run's Session closes as its turn ends) refuses
// a load until the close finishes, which is short unless its worker hangs.
const closingRetryWait = 30 * time.Second

// isSessionClosing reports whether err is the Daemon's refusal of a load
// while the Session is closing (SessionClosingError).
func isSessionClosing(err error) bool {
	var rpc *droid.RPCError
	return errors.As(err, &rpc) && rpc.Code == sessionClosingCode && rpc.Message == "The session is closing"
}

// loadRetryingClose runs load, trying again while the Daemon answers that
// the Session is still closing.
func loadRetryingClose(ctx context.Context, load func() error) error {
	deadline := time.Now().Add(closingRetryWait)
	wait := 150 * time.Millisecond
	for {
		err := load()
		if err == nil || !isSessionClosing(err) || !time.Now().Before(deadline) {
			return err
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return err
		case <-timer.C:
		}
		if wait *= 2; wait > 500*time.Millisecond {
			wait = 500 * time.Millisecond
		}
	}
}

// archiver is what loadKeepingArchived needs of the Daemon besides the load.
type archiver interface {
	UnarchiveSession(ctx context.Context, params protocol.UnarchiveSessionParams) (*protocol.UnarchiveSessionResult, error)
	ArchiveSession(ctx context.Context, params protocol.ArchiveSessionParams) (*protocol.ArchiveSessionResult, error)
}

// loadKeepingArchived loads Session id with load. The Daemon refuses to load
// an archived Session, answering as for one it does not know (droid 1.0's
// handleLoadSession), so a refused Session is unarchived, loaded and archived
// again: opening a Session to read it leaves it archived, and a Memory Session
// stays out of the droid CLI's list. An unarchive that fails means the
// Session is unknown indeed.
func loadKeepingArchived(ctx context.Context, id string, load func() error, daemon func() (archiver, error)) error {
	err := load()
	if !errors.Is(err, controller.ErrSessionNotFound) {
		return err
	}
	c, cerr := daemon()
	if cerr != nil {
		return err
	}
	if _, uerr := c.UnarchiveSession(ctx, protocol.UnarchiveSessionParams{SessionID: id}); uerr != nil {
		return err
	}
	err = load()
	if _, aerr := c.ArchiveSession(ctx, protocol.ArchiveSessionParams{SessionID: id}); aerr != nil && err == nil {
		err = aerr
	}
	return err
}

// loadOlder brings the messages before the first one shown: a page while
// few are loaded, more pages at once the more are (olderPages).
func (v *View) loadOlder() {
	ctl := v.env.Controller
	if ctl == nil {
		return
	}
	sess := ctl.Store().Session(v.id)
	if sess == nil || !sess.HasOlderMessages() {
		return
	}
	cursor, ok := sess.OlderMessagesCursor()
	v.mu.Lock()
	if !ok || v.olderLoading {
		v.mu.Unlock()
		return
	}
	v.olderLoading, v.olderErr = true, ""
	v.mu.Unlock()
	v.syncLoad()
	pages := olderPages(sess.MessageCount())
	go func() {
		var newest []protocol.FactoryDroidMessage // newest first, as the Daemon pages
		more := true
		cl, err := ctl.Client()
		for range pages {
			if err != nil || !more {
				break
			}
			var res *protocol.GetSessionMessagesResult
			limit := float64(olderPage)
			res, err = cl.GetSessionMessages(v.env.Ctx, protocol.GetSessionMessagesParams{SessionID: v.id, Cursor: cursor, Limit: &limit})
			if err != nil {
				break
			}
			newest = append(newest, res.Messages...)
			more = res.HasMore
			cursor = res.NextCursor
			if cursor == "" && len(res.Messages) > 0 {
				cursor = res.Messages[len(res.Messages)-1].ID
			}
			if cursor == "" {
				more = false
			}
		}
		v.mu.Lock()
		v.olderLoading = false
		if err != nil && len(newest) == 0 {
			v.olderErr = err.Error()
			v.mu.Unlock()
			v.postUI(func() {
				v.syncLoad()
				v.releaseIfPending()
			})
			return
		}
		if err != nil {
			// What came is kept, and the next call asks again from there.
			more = true
		}
		v.mu.Unlock()
		page := make([]protocol.FactoryDroidMessage, len(newest))
		for i, m := range newest {
			page[len(page)-1-i] = m
		}
		ctl.Store().PrependOlderMessages(v.id, page, more)
		v.postUI(func() {
			v.syncLoad()
			v.releaseIfPending()
		})
	}()
}

// olderPages is how many pages of older messages one loadOlder brings with
// loaded messages in the Store.
func olderPages(loaded int) int {
	return min(max(1, loaded/(4*olderPage)), 50)
}

// Hold stops the transcript following its end for the next layout so a fold
// opened near the end grows below the row clicked instead of pushing it up.
// Scrolling back to the end follows again automatically.
func (v *View) Hold() {
	if v.listEl != nil && v.listEl.Valid() {
		v.listEl.HoldPlace()
	}
}

func (v *View) hold() { v.Hold() }

// ScrollToLatest scrolls the transcript to its end and follows it again.
func (v *View) ScrollToLatest() {
	if v.listEl != nil && v.listEl.Valid() {
		v.listEl.ScrollToEnd()
	}
}

// Flag is the open state signal kept under key, initialized to def until set:
// the transcript's folds keep theirs here, and so can the page's own.
func (v *View) Flag(key string, def bool) *ui.Signal[bool] {
	sig := v.flags[key]
	if sig == nil {
		sig = ui.NewSignal(def)
		v.flags[key] = sig
	}
	return sig
}

func (v *View) flag(key string, def bool) *ui.Signal[bool] { return v.Flag(key, def) }

// flagPeek reads a fold flag without allocating a Signal or string when no
// flag has been stored under prefix+id.
func (v *View) flagPeek(prefix, id string, def bool) bool {
	if len(v.flags) == 0 {
		return def
	}
	if sig := v.flags[prefix+id]; sig != nil {
		return sig.Peek()
	}
	return def
}

// SetFoldActivity keeps the old setting for callers that still set it;
// Activity Summary folding is always on now.
func (v *View) SetFoldActivity(on bool) {
	if v.foldActivitySig.Peek() != on {
		v.env.FoldActivity = on
		v.foldActivitySig.Set(on)
	}
}

// Release lets go of what the view holds of its Session while it is not shown.
// A release asked for while a load or top-up runs is done when it finishes.
func (v *View) Release() {
	if v.Busy() {
		v.mu.Lock()
		if v.loading || v.olderLoading {
			v.releasePending = true
		}
		v.mu.Unlock()
		return
	}
	v.mu.Lock()
	v.releasePending = false
	v.mu.Unlock()
	atEnd := v.listEl == nil || !v.listEl.Valid() || ui.Untrack(func() bool { return v.listEl.AtEnd() })
	if ctl := v.env.Controller; ctl != nil {
		if sess := ctl.Store().Session(v.id); sess != nil {
			if n := sess.MessageCount(); n > LoadedMessageLimit && (atEnd || n > releaseAbove) {
				keep := n
				sess.ReadMessages(func(msgs []protocol.FactoryDroidMessage) { keep = safeTrimKeep(msgs) })
				if keep < n {
					ctl.Store().TrimOlderMessages(v.id, keep)
				}
			}
		}
	}
	v.trimAfter = 0
	v.lastUserEntryID = ""
	v.mu.Lock()
	v.contextChecked = false
	v.mu.Unlock()
	v.builder.Reset()
	v.noticeReader, v.notices = transcript.NoticeReader{}, nil
	v.entries, v.rowCache = nil, rowCache{}
	clear(v.slotMap)
	v.rowSlots = []*rowSlot{v.leadSlot, v.activitySlot}
	v.listItems.Set(v.rowSlots)
	v.hasEntriesSig.Set(false)
	v.entriesSig.Set(nil)
	v.noticesSig.Set(nil)
	clear(v.calls)
	clear(v.scriptSectionsCache)
	clear(v.scriptActivityCache)
	clear(v.chipCaches)
	clear(v.substepCaches)
	clear(v.activityPages)
	clearSubstepFlags(v.flags)
	clearArtifactFlags(v.flags)
	clear(v.thinkingOpen)
	clear(v.thinkingUser)
	clear(v.stepOpen)
	clear(v.stepUser)
	clear(v.thinkingLive)
	clear(v.stepLive)
	clear(v.images)
	v.md.images.Clear()
	v.md.rawImages.clear()
	v.stopImageWork(true)
	v.jobs.reader, v.jobs.byID, v.jobs.list, v.jobs.syncedWithNotice = transcript.JobReader{}, nil, nil, false
	v.jobsSig.Set(nil)
	v.bgWorkSig.Set(bgWorkState{})
}

// CancelRelease drops a Release that was deferred while a load or top-up ran,
// for a view that is shown again before it finishes. A hidden view keeps its
// pending Release.
func (v *View) CancelRelease() {
	v.mu.Lock()
	v.releasePending = false
	v.mu.Unlock()
}

func (v *View) releaseIfPending() {
	v.mu.Lock()
	pending := v.releasePending
	v.mu.Unlock()
	if !pending || v.Busy() {
		return
	}
	v.Release()
}

// trimAtEnd lets go of the older messages the user read back to once the
// transcript follows its end again, and keeps a running Session's loaded
// messages from growing without end while it is watched.
func (v *View) trimAtEnd() {
	ctl := v.env.Controller
	if v.disableAutoTrim || ctl == nil || v.Busy() {
		return
	}
	sess := ctl.Store().Session(v.id)
	if sess == nil {
		return
	}
	n := sess.MessageCount()
	if n <= keepLoadedAtEnd || n < v.trimAfter {
		return
	}
	keep := n
	sess.ReadMessages(func(msgs []protocol.FactoryDroidMessage) { keep = safeTrimKeep(msgs) })
	if keep >= n-olderPage {
		// Not enough to let go of, or the active turn holds all of it: wait
		// until a page more arrived before scanning again.
		v.trimAfter = n + olderPage
		return
	}
	ctl.Store().TrimOlderMessages(v.id, keep)
	v.trimAfter = 0
}

// Busy: the view holds what would be lost with it, a load or a compaction
// under way, or the answers to a question still open.
func (v *View) Busy() bool {
	v.mu.Lock()
	loading := v.loading || v.olderLoading
	v.mu.Unlock()
	ctl := v.env.Controller
	asking := len(v.asks) > 0 && ctl != nil && len(ctl.PendingAskUsers(v.id)) > 0
	v.mu.Lock()
	railBusy := v.railBusy
	v.mu.Unlock()
	return loading || v.compactingSig.Peek() || railBusy || asking
}

// SetRailBusy marks an in-flight TurnRail jump/load so eviction/trimming holds off.
func (v *View) SetRailBusy(on bool) {
	v.mu.Lock()
	v.railBusy = on
	v.mu.Unlock()
}

// ClearLoadErr clears a transient load error so reconnect can retry Open.
func (v *View) ClearLoadErr() {
	v.mu.Lock()
	v.loadErr = ""
	v.mu.Unlock()
	v.postUI(func() { v.syncLoad() })
}

// SetCompacting tells the view that its app compacts the Session, which the
// transcript's activity row and the composer then show as a running turn.
func (v *View) SetCompacting(on bool) {
	if v.compactingSig.Peek() == on {
		return
	}
	v.compactingSig.Set(on)
	v.syncRows(len(v.entries), false)
}

// Compacting reports what SetCompacting set. Reactive when read in a binding.
func (v *View) Compacting() bool { return v.compactingSig.Get() }

// Ready reports whether the Session was loaded once, which keeps the
// composer usable while the Controller loads it again. Reactive.
func (v *View) Ready() bool { return v.hasLoadedSig.Get() }

// Built is the number of transcript builds performed so far.
func (v *View) Built() int64 { return v.built }

// Entries are the transcript's entries, as last built. Reactive.
func (v *View) Entries() []*transcript.Entry { return v.entriesSig.Get() }

// ReadingEntry is the entry of the first row in view, nil while the list
// shows its end.
func (v *View) ReadingEntry() *transcript.Entry {
	if v.listEl == nil || !v.listEl.Valid() {
		return nil
	}
	// Visible() reads the virtual list's last laid-out bounds without a
	// signal; reading the scroll offset subscribes a reactive caller to
	// every wheel or scrollbar movement so the TurnRail mark follows it.
	if v.listScroll != nil {
		_ = v.listScroll.Y()
	}
	if v.listEl.AtEnd() {
		return nil
	}
	rows := v.rowCache.rows
	first, _ := v.listEl.Visible()
	row := max(first-1, 0)
	if row < len(rows) {
		return rows[row].e
	}
	return nil
}

// ScrollToEntry scrolls the transcript to where entry e starts, among the
// current rows, and holds it there.
func (v *View) ScrollToEntry(e *transcript.Entry) {
	if v.listEl == nil || !v.listEl.Valid() {
		return
	}
	if row := rowOf(v.rowCache.rows, e); row >= 0 {
		v.hold()
		v.listEl.ScrollTo(row, s.Start)
	}
}

// JumpTo scrolls to the message with id once it is in the transcript,
// for a message whose page is loading.
func (v *View) JumpTo(id string) {
	v.pendingJumpSig.Set(id)
}

// Zoomed reports whether a picture is shown enlarged. Reactive.
func (v *View) Zoomed() bool { return v.zoomOpenSig.Get() }

type callView struct {
	result  *transcript.ToolResultView
	run     *transcript.ScriptRun
	summary *string
	started *bool
}

func (v *View) callView(call *transcript.ToolCall) *callView {
	if v.calls == nil {
		v.calls = map[*transcript.ToolCall]*callView{}
	}
	cv := v.calls[call]
	if cv == nil {
		cv = &callView{}
		v.calls[call] = cv
	}
	return cv
}

// backgroundStartedNeedle is the start of the text transcript.StartedBackground
// matches; a result without it cannot be a background start, so skip decoding
// every tool result's JSON.
var backgroundStartedNeedle = []byte("Background process started (PID:")

func (v *View) startedBackground(call *transcript.ToolCall) bool {
	if call == nil {
		return false
	}
	cv := v.callView(call)
	if cv.started == nil {
		b := false
		if r := call.Result; r != nil && (r.IsError == nil || !*r.IsError) &&
			bytes.Contains(r.Content, backgroundStartedNeedle) {
			b = transcript.StartedBackground(call)
		}
		cv.started = &b
	}
	return *cv.started
}

func (v *View) result(call *transcript.ToolCall) transcript.ToolResultView {
	cv := v.callView(call)
	if cv.result == nil {
		r := transcript.ReadResult(call)
		cv.result = &r
	}
	return *cv.result
}

func (v *View) scriptRun(call *transcript.ToolCall) transcript.ScriptRun {
	cv := v.callView(call)
	if cv.run == nil {
		r := transcript.ReadScriptRun(call)
		cv.run = &r
	}
	return *cv.run
}

func (v *View) scriptSummary(call *transcript.ToolCall) string {
	cv := v.callView(call)
	if cv.summary == nil {
		str := transcript.ScriptSummary(call)
		cv.summary = &str
	}
	return *cv.summary
}

type cachedBitmap struct {
	img transcript.Image
	bm  *ui.Bitmap
}

func (v *View) image(id string, img transcript.Image) *ui.Bitmap {
	if c, ok := v.images[id]; ok && c.img == img {
		return c.bm
	}
	bm := decodeBitmap(img)
	v.images[id] = cachedBitmap{img: img, bm: bm}
	return bm
}

// CachedBitmap decodes img once per id; a failed decode is cached as nil.
// The id must name one picture for the life of cache; ids whose picture can
// change, like a message's positional block ids, need content checks.
func CachedBitmap(cache map[string]*ui.Bitmap, id string, img transcript.Image) *ui.Bitmap {
	if b, ok := cache[id]; ok {
		return b
	}
	b := decodeBitmap(img)
	cache[id] = b
	return b
}

func decodeBitmap(img transcript.Image) *ui.Bitmap {
	data, err := base64.StdEncoding.DecodeString(img.Data)
	if err != nil {
		return nil
	}
	b, _ := DecodeImageBitmap(data)
	return b
}

func (v *View) loadFailed() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.loadErr != ""
}

// Transcript is the room under a page's header: the transcript, a spinner
// while the Session loads, or why it did not load. It grows to fill its
// column. listed is a reactive getter for the Sessions the app lists, for the
// subagents' cards; nil reads the subagents from the Store alone.
func (v *View) Transcript(listed func() []sessions.Summary) {
	v.ensureMounted()
	if listed != nil {
		ui.WatchFunc(listed, func(next, _ []sessions.Summary) {
			v.listedSig.Set(next)
		}, sameSummarySlice)
	}
	ui.Box().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.DynamicOn(func() kit.Appearance { return v.kit().Appearance() }, func(_ kit.Appearance) {
			k, t := v.look()
			mode := ui.NewMemo(func() int {
				ls := v.loadSig.Get()
				if ls.loadErr != "" {
					return 1 // error
				}
				sess := v.sessionSig.Get()
				loaded := v.loadedSig.Get()
				hasEntries := v.hasEntriesSig.Get()
				if sess == nil || (!loaded && !hasEntries) {
					if ls.loading || sess == nil || !loaded {
						return 2 // loading
					}
					return 0 // blank
				}
				return 3 // transcript
			})
			ui.DynamicOn(mode.Get, func(m int) {
				switch m {
				case 1:
					ui.Column().Style(
						s.Width(s.Fill), s.MaxWidth(k.Px(ColumnWidth)), s.AlignSelf(s.Center), s.Padding(k.Px(24)),
					).Children(func() {
						kit.TextOf(k, func() string { return v.loadSig.Get().loadErr }, 14, 20).Role(ui.RoleStatus).Style(
							s.TextColor(t.DestructiveForeground),
						)
					})
				case 2:
					ui.Row().Style(
						s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(k.Px(8)),
					).Children(func() {
						k.Spinner(16, t.MutedForeground)
						k.Text(l10n.L("Loading session…"), 14, 20).Style(s.TextColor(t.MutedForeground))
					})
				case 3:
					v.transcriptView()
				}
			})
		})
	})
}

// Zoom is the picture clicked in the transcript, enlarged over the window
// while it is open. Mount it after the rest of the page.
func (v *View) Zoom() {
	v.ensureMounted()
	v.zoomView()
}

// Build is the whole view: the transcript over the plain composer, filling
// the room it is given, and the enlarged picture.
func (v *View) Build(listed func() []sessions.Summary) {
	v.ensureMounted()
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		v.Transcript(listed)
		v.Composer()
	})
	v.Zoom()
}

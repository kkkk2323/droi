package app

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/internal/activity"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/models"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
	"github.com/kkkk2323/droi/apps/native/pkg/sessionview"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// The Host tells of no change to its Workstream records, such as an agent's
// report, and the Daemon of no change to the prompts it counts: the window
// reads them again now and then, and whenever one of the Workstream Sessions
// it lists starts, stops, waits or is archived.
const workstreamsRefresh = 30 * time.Second

// restedRetry is how long after an agent rested its prompts are read again,
// and the gap to the read after that.
const restedRetry = time.Second

// workspaceCheckDelay is how long typing pauses before the form asks the
// Daemon about the folder typed.
const workspaceCheckDelay = 400 * time.Millisecond

// How a Workstream agent waits on the user.
const (
	waitsApproval = "approval"
	waitsQuestion = "question"
)

type wsNotice struct {
	text  string
	isErr bool
	at    time.Time
}

type formErr struct {
	msg, on, forVal string
}

// workstreamsState is the Workstreams page's, and what the sidebar and the
// Session header take from it, kept between renders. Zero value is ready to use.
type workstreamsState struct {
	// Reactive signals (lazily initialized by ensure()).
	listSig             *ui.Signal[[]gateway.Workstream]
	listErrSig          *ui.Signal[string]
	olderSig            *ui.Signal[bool]
	activityVerSig      *ui.Signal[uint64]
	actingSig           *ui.Signal[string]
	noticeSig           *ui.Signal[wsNotice]
	newOpenSig          *ui.Signal[bool]
	archiveForSig       *ui.Signal[string]
	archiveOpenSig      *ui.Signal[bool]
	settingsForSig      *ui.Signal[string]
	settingsOpenSig     *ui.Signal[bool]
	querySig            *ui.Signal[string]
	fileQuerySig        *ui.Signal[string]
	paneDrawerSig       *ui.Signal[bool]
	paneDragSig         *ui.Signal[float32]
	tabMenuOpenSig      *ui.Signal[bool]
	renamingSig         *ui.Signal[string]
	renameSig           *ui.Signal[string]
	checksVerSig        *ui.Signal[uint64]
	scriptVerSig        *ui.Signal[uint64]
	wsUIVerSig          *ui.Signal[uint64]
	scrollToTabSig      *ui.Signal[string]
	scrollToAgentSig    *ui.Signal[string]
	expandedDirsSet     *ui.Set[string]
	goalSig             *ui.Signal[goalSnapshot]
	filesSig            *ui.Signal[filesSnapshot]
	prsSig              *ui.Signal[prSnapshot]
	tasksSig            *ui.Signal[tasksSnapshot]
	experimentsVerSig   *ui.Signal[uint64]
	ledgersVerSig       *ui.Signal[uint64]
	remoteGoalSig       *ui.Signal[remoteGoalSnapshot]
	remoteFilesSig      *ui.Signal[remoteFilesSnapshot]
	ghPRVerSig          *ui.Signal[uint64]
	renameAgentOpenSig  *ui.Signal[bool]
	renameAgentVerSig   *ui.Signal[uint64]
	archiveForceOpenSig *ui.Signal[bool]
	archiveForceVerSig  *ui.Signal[uint64]
	filePreviewOpenSig  *ui.Signal[bool]
	filePreviewVerSig   *ui.Signal[uint64]
	editTaskOpenSig     *ui.Signal[bool]
	editTaskVerSig      *ui.Signal[uint64]
	tasksQuerySig       *ui.Signal[string]
	tasksStatusSig      *ui.Signal[string]
	tasksAgentSig       *ui.Signal[string]
	tasksViewSig        *ui.Signal[string]
	stopAllOpenSig      *ui.Signal[bool]
	stopAllBusySig      *ui.Signal[bool]
	stopAllToastSig     *ui.Signal[stopAllToast]
	archivingSig        *ui.Signal[map[string]bool]
	toastSig            *ui.Signal[wsNotice]

	// archiving are Workstreams whose archive request is in flight, main
	// thread only; the sidebar hides them at once and a failure restores them.
	archiving map[string]bool
	// listMu guards list and knownOrch for background readers (image loader,
	// slash/tools skill filtering) while the UI thread writes via setList.
	listMu      sync.RWMutex
	knownOrch   map[string]bool
	knownStream map[string]bool
	// list is nil until the first answer; older is a Host without
	// Workstreams, an older Droi.
	list      []gateway.Workstream
	listErr   string
	older     bool
	listAt    time.Time
	loading   bool
	listAgain bool

	// pending are the prompts the Daemon counts for its opened Sessions.
	// The Daemon sends Prompts only to the Sessions this window loaded, and
	// counts a queued question only while the agent rests, so this is how
	// the window knows that an agent it has not loaded waits on a question.
	pending            map[string]pendingPrompts
	pendingAt          time.Time
	pendingBusy        bool
	pendingAgain       bool
	retries            int
	retryAt            time.Time
	retryCancel        func()
	pendingTimerCancel func()
	probed             map[string]bool
	// openedSessions reads the Daemon's opened Sessions; nil asks the
	// Daemon. Tests stand in for it: the Fake Daemon counts no prompts.
	openedSessions func(context.Context) (*protocol.ListOpenedSessionsResult, error)

	// members are the listed Workstream Sessions, and children the listed
	// continuations by the Session they continue; membersKey names the members
	// and which are archived.
	members    []sessions.Summary
	children   map[string][]sessions.Summary
	membersKey string
	// seen is what each member was doing when last noted.
	seen map[string]activity.Activity
	// busy is the current activity of the Sessions.
	busy map[string]activity.Activity
	// waiting counts the agents, not archived, that wait on the user;
	// lifted is what an orchestrator's agents make it in the sidebar, and
	// orchWaiting and orchWorking how many of them wait and work, all by the
	// orchestrator's newest Session.
	waiting                  int
	lifted                   map[string]activity.Activity
	orchWaiting, orchWorking map[string]int

	form             workstreamForm
	acting           string
	pendingAgentSave *gateway.WorkstreamSettings
	script           scriptModels
	noticeCancel     func()
	toastCancel      func()
	settings         settingsForm

	// paneDrawer mirrors paneDrawerSig for tests; files, goal and prs hold
	// cached reads updated via background goroutines + a.post.
	paneDrawer     bool
	files          filesCache
	goal           goalCache
	goalMD         sessionview.Markdown
	prs            prCache
	resolvePRs     func(context.Context, protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error)
	ghView         func(context.Context, prGHQuery) (prGHMeta, error)
	subagentBFS    map[string][]sessions.Summary
	subagentBFSSrc []sessions.Summary
	subagentBFSSet bool
	tasks          tasksCache
	// experiments are the Experiments read for a task, and experimentsOpen
	// whether the user opened or closed them, both by experimentsKey.
	experiments              map[string]*experimentsCache
	experimentsOpen          map[string]bool
	experimentsHideDiscarded map[string]bool
	remoteFiles              remoteFilesCache
	remoteGoal               remoteGoalCache
	ledgers                  ledgersCache
	filePreview              *filePreviewState
	filePreviewGen           uint64
	renameAgent              *renameAgentState
	editTask                 *editTaskState
	pendingEditTaskWS        string
	pendingEditTaskID        string
	archiveForce             *archiveAgentForceState
	watchCancel              context.CancelFunc
	watchGateway             *gateway.Client
	watchStopped             bool

	// agentEls tracks Agent row elements for keyboard navigation.
	agentEls map[string]ui.Element

	// uiRaw is the saved state of the Workstreams' windows as last decoded into ui.
	uiRaw string
	ui    map[string]workstreamUI

	// checks are the Daemon's answers about folders checked as a workspace.
	checks map[string]workspaceCheck
	// The form's fields, for focus to go to the one in error.
	nameEl, workspaceEl ui.Element
}

func (ws *workstreamsState) ensure() {
	if ws.listSig == nil {
		ws.listSig = ui.NewSignalFunc(ws.list, nil)
	}
	if ws.listErrSig == nil {
		ws.listErrSig = ui.NewSignal(ws.listErr)
	}
	if ws.olderSig == nil {
		ws.olderSig = ui.NewSignal(ws.older)
	}
	if ws.activityVerSig == nil {
		ws.activityVerSig = ui.NewSignal[uint64](0)
	}
	if ws.actingSig == nil {
		ws.actingSig = ui.NewSignal(ws.acting)
	}
	if ws.noticeSig == nil {
		ws.noticeSig = ui.NewSignal(wsNotice{})
	}
	if ws.newOpenSig == nil {
		ws.newOpenSig = ui.NewSignal(false)
	}
	if ws.archiveForSig == nil {
		ws.archiveForSig = ui.NewSignal("")
	}
	if ws.archiveOpenSig == nil {
		ws.archiveOpenSig = ui.NewSignal(false)
	}
	if ws.settingsForSig == nil {
		ws.settingsForSig = ui.NewSignal("")
	}
	if ws.settingsOpenSig == nil {
		ws.settingsOpenSig = ui.NewSignal(false)
	}
	if ws.querySig == nil {
		ws.querySig = ui.NewSignal("")
	}
	if ws.fileQuerySig == nil {
		ws.fileQuerySig = ui.NewSignal("")
	}
	if ws.paneDrawerSig == nil {
		ws.paneDrawerSig = ui.NewSignal(ws.paneDrawer)
	}
	if ws.paneDragSig == nil {
		ws.paneDragSig = ui.NewSignal[float32](0)
	}
	if ws.tabMenuOpenSig == nil {
		ws.tabMenuOpenSig = ui.NewSignal(false)
	}
	if ws.renamingSig == nil {
		ws.renamingSig = ui.NewSignal("")
	}
	if ws.renameSig == nil {
		ws.renameSig = ui.NewSignal("")
	}
	if ws.checksVerSig == nil {
		ws.checksVerSig = ui.NewSignal[uint64](0)
	}
	if ws.scriptVerSig == nil {
		ws.scriptVerSig = ui.NewSignal[uint64](0)
	}
	if ws.wsUIVerSig == nil {
		ws.wsUIVerSig = ui.NewSignal[uint64](0)
	}
	if ws.scrollToTabSig == nil {
		ws.scrollToTabSig = ui.NewSignal("")
	}
	if ws.scrollToAgentSig == nil {
		ws.scrollToAgentSig = ui.NewSignal("")
	}
	if ws.expandedDirsSet == nil {
		ws.expandedDirsSet = ui.NewSet[string]()
	}
	if ws.goalSig == nil {
		ws.goalSig = ui.NewSignalFunc(goalSnapshot{}, sameGoalSnapshot)
	}
	if ws.filesSig == nil {
		ws.filesSig = ui.NewSignalFunc(filesSnapshot{}, sameFilesSnapshot)
	}
	if ws.prsSig == nil {
		ws.prsSig = ui.NewSignalFunc(prSnapshot{}, samePRSnapshot)
	}
	if ws.tasksSig == nil {
		ws.tasksSig = ui.NewSignalFunc(tasksSnapshot{}, sameTasksSnapshot)
	}
	if ws.experimentsVerSig == nil {
		ws.experimentsVerSig = ui.NewSignal[uint64](0)
	}
	if ws.ledgersVerSig == nil {
		ws.ledgersVerSig = ui.NewSignal[uint64](0)
	}
	if ws.experiments == nil {
		ws.experiments = map[string]*experimentsCache{}
	}
	if ws.experimentsOpen == nil {
		ws.experimentsOpen = map[string]bool{}
	}
	if ws.experimentsHideDiscarded == nil {
		ws.experimentsHideDiscarded = map[string]bool{}
	}
	if ws.remoteGoalSig == nil {
		ws.remoteGoalSig = ui.NewSignalFunc(remoteGoalSnapshot{}, sameRemoteGoalSnapshot)
	}
	if ws.remoteFilesSig == nil {
		ws.remoteFilesSig = ui.NewSignalFunc(remoteFilesSnapshot{}, sameRemoteFilesSnapshot)
	}
	if ws.ghPRVerSig == nil {
		ws.ghPRVerSig = ui.NewSignal[uint64](0)
	}
	if ws.renameAgentOpenSig == nil {
		ws.renameAgentOpenSig = ui.NewSignal(false)
	}
	if ws.renameAgentVerSig == nil {
		ws.renameAgentVerSig = ui.NewSignal[uint64](0)
	}
	if ws.archiveForceOpenSig == nil {
		ws.archiveForceOpenSig = ui.NewSignal(false)
	}
	if ws.archiveForceVerSig == nil {
		ws.archiveForceVerSig = ui.NewSignal[uint64](0)
	}
	if ws.filePreviewOpenSig == nil {
		ws.filePreviewOpenSig = ui.NewSignal(false)
	}
	if ws.filePreviewVerSig == nil {
		ws.filePreviewVerSig = ui.NewSignal[uint64](0)
	}
	if ws.editTaskOpenSig == nil {
		ws.editTaskOpenSig = ui.NewSignal(false)
	}
	if ws.editTaskVerSig == nil {
		ws.editTaskVerSig = ui.NewSignal[uint64](0)
	}
	if ws.tasksQuerySig == nil {
		ws.tasksQuerySig = ui.NewSignal("")
	}
	if ws.tasksStatusSig == nil {
		ws.tasksStatusSig = ui.NewSignal("")
	}
	if ws.tasksAgentSig == nil {
		ws.tasksAgentSig = ui.NewSignal("")
	}
	if ws.tasksViewSig == nil {
		ws.tasksViewSig = ui.NewSignal("")
	}
	if ws.stopAllOpenSig == nil {
		ws.stopAllOpenSig = ui.NewSignal(false)
	}
	if ws.stopAllBusySig == nil {
		ws.stopAllBusySig = ui.NewSignal(false)
	}
	if ws.stopAllToastSig == nil {
		ws.stopAllToastSig = ui.NewSignal(stopAllToast{})
	}
	if ws.archiving == nil {
		ws.archiving = map[string]bool{}
	}
	if ws.archivingSig == nil {
		ws.archivingSig = ui.NewSignalFunc(maps.Clone(ws.archiving), maps.Equal)
	}
	if ws.toastSig == nil {
		ws.toastSig = ui.NewSignal(wsNotice{})
	}
}

func sameGoalSnapshot(a, b goalSnapshot) bool {
	return a.dir == b.dir && a.have == b.have &&
		a.doc.file == b.doc.file && a.doc.fullPath == b.doc.fullPath &&
		a.doc.size == b.doc.size && a.doc.modTime.Equal(b.doc.modTime) &&
		a.doc.text == b.doc.text
}

func sameFilesSnapshot(a, b filesSnapshot) bool {
	if a.dir != b.dir || a.query != b.query || a.have != b.have || len(a.list) != len(b.list) {
		return false
	}
	for i := range a.list {
		if a.list[i].rel != b.list[i].rel || !a.list[i].modTime.Equal(b.list[i].modTime) {
			return false
		}
	}
	return true
}

func samePRSnapshot(a, b prSnapshot) bool {
	return a.wsID == b.wsID && a.have == b.have && a.reading == b.reading && slices.Equal(a.list, b.list)
}

func (ws *workstreamsState) trackActivity() {
	ws.ensure()
	ws.activityVerSig.Get()
}

func (ws *workstreamsState) bumpActivity() {
	if ws.activityVerSig != nil {
		ws.activityVerSig.Update(func(n uint64) uint64 { return n + 1 })
	}
}

func (ws *workstreamsState) bumpExperimentsVer() {
	if ws.experimentsVerSig != nil {
		ws.experimentsVerSig.Update(func(n uint64) uint64 { return n + 1 })
	}
}

func (ws *workstreamsState) bumpChecksVer() {
	if ws.checksVerSig != nil {
		ws.checksVerSig.Update(func(n uint64) uint64 { return n + 1 })
	}
}

func (ws *workstreamsState) bumpScriptVer() {
	if ws.scriptVerSig != nil {
		ws.scriptVerSig.Update(func(n uint64) uint64 { return n + 1 })
	}
}

func (ws *workstreamsState) bumpWSUI() {
	if ws.wsUIVerSig != nil {
		ws.wsUIVerSig.Update(func(n uint64) uint64 { return n + 1 })
	}
}

func (ws *workstreamsState) setList(list []gateway.Workstream) {
	ws.listMu.Lock()
	ws.list = list
	if len(list) > 0 {
		if ws.knownOrch == nil {
			ws.knownOrch = map[string]bool{}
		}
		if ws.knownStream == nil {
			ws.knownStream = map[string]bool{}
		}
		for _, w := range list {
			if w.OrchestratorID != "" {
				ws.knownOrch[w.OrchestratorID] = true
			}
			if w.ID != "" {
				ws.knownStream[w.ID] = true
			}
		}
	}
	ws.listMu.Unlock()
	if ws.listSig != nil {
		ws.listSig.Set(list)
	}
}

func (ws *workstreamsState) listSnapshot() []gateway.Workstream {
	ws.listMu.RLock()
	snap := ws.list
	ws.listMu.RUnlock()
	return snap
}

func (ws *workstreamsState) seenWorkstream(id string) bool {
	if id == "" {
		return false
	}
	ws.listMu.RLock()
	defer ws.listMu.RUnlock()
	return ws.knownStream[id]
}

func (ws *workstreamsState) markOrchestrator(sessionID string) {
	if sessionID == "" {
		return
	}
	ws.listMu.Lock()
	if ws.knownOrch == nil {
		ws.knownOrch = map[string]bool{}
	}
	ws.knownOrch[sessionID] = true
	ws.listMu.Unlock()
}

func (ws *workstreamsState) isOrchestrator(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	ws.listMu.RLock()
	ok := ws.knownOrch[sessionID]
	if !ok {
		for _, w := range ws.list {
			if w.OrchestratorID == sessionID {
				ok = true
				break
			}
		}
	}
	ws.listMu.RUnlock()
	return ok
}

type pendingPrompts struct{ permissions, questions int }

// workspaceCheck is what the Daemon of the computer the window shows says
// of a folder: why it cannot work there, and whether it is in a git
// repository. unknown is a Daemon that could not be asked.
type workspaceCheck struct {
	done, git, unknown bool
	problem            string
	// branch is the repository's current branch.
	branch string
}

// workstreamForm is what the New Workstream dialog's fields hold.
type workstreamForm struct {
	nameSig       *ui.Signal[string]
	workspaceSig  *ui.Signal[string]
	symbolSig     *ui.Signal[string]
	symbolOpenSig *ui.Signal[bool]
	// starterSig is starterBlank or a gateway.NewWorkstream.Starter.
	starterSig *ui.Signal[string]
	errSig     *ui.Signal[formErr]
	// orchModelSig, orchEffortSig, agentModelSig and agentEffortSig are the
	// Models block of the New Workstream dialog: the Workstreams defaults
	// when it opens, editable for this Workstream alone.
	orchModelSig   *ui.Signal[string]
	orchEffortSig  *ui.Signal[string]
	agentModelSig  *ui.Signal[string]
	agentEffortSig *ui.Signal[string]
	orchOpenSig    *ui.Signal[bool]
	agentOpenSig   *ui.Signal[bool]
	orchPicker     pickerState
	agentPicker    pickerState
}

func (f *workstreamForm) ensure() {
	if f.nameSig == nil {
		f.nameSig = ui.NewSignal("")
	}
	if f.workspaceSig == nil {
		f.workspaceSig = ui.NewSignal("")
	}
	if f.symbolSig == nil {
		f.symbolSig = ui.NewSignal(sessions.DefaultWorkstreamSymbol)
	}
	if f.symbolOpenSig == nil {
		f.symbolOpenSig = ui.NewSignal(false)
	}
	if f.starterSig == nil {
		f.starterSig = ui.NewSignal(starterBlank)
	}
	if f.errSig == nil {
		f.errSig = ui.NewSignal(formErr{})
	}
	if f.orchModelSig == nil {
		f.orchModelSig = ui.NewSignal("")
	}
	if f.orchEffortSig == nil {
		f.orchEffortSig = ui.NewSignal("")
	}
	if f.agentModelSig == nil {
		f.agentModelSig = ui.NewSignal("")
	}
	if f.agentEffortSig == nil {
		f.agentEffortSig = ui.NewSignal("")
	}
	if f.orchOpenSig == nil {
		f.orchOpenSig = ui.NewSignal(false)
	}
	if f.agentOpenSig == nil {
		f.agentOpenSig = ui.NewSignal(false)
	}
}

// after schedules fn on the mounted window's clock after d, returning a cancel func.
func (a *App) after(d time.Duration, fn func()) func() {
	a.postMu.Lock()
	c := a.mainCtx
	a.postMu.Unlock()
	if c == nil {
		return nil
	}
	return c.After(d, func() {
		if !a.closed() {
			fn()
		}
	})
}

func (a *App) setWsNotice(msg string, isErr bool) {
	ws := &a.workstreams
	ws.ensure()
	if ws.noticeCancel != nil {
		ws.noticeCancel()
		ws.noticeCancel = nil
	}
	now := a.cfg.Now()
	ws.noticeSig.Set(wsNotice{text: msg, isErr: isErr, at: now})
	if msg != "" && !isErr {
		ws.noticeCancel = a.after(noticeFor, func() {
			if cur := ws.noticeSig.Peek(); cur.at.Equal(now) && !cur.isErr {
				ws.noticeSig.Set(wsNotice{})
			}
		})
	}
}

func (a *App) clearWsNotice() {
	ws := &a.workstreams
	if ws.noticeCancel != nil {
		ws.noticeCancel()
		ws.noticeCancel = nil
	}
	if ws.noticeSig != nil {
		ws.noticeSig.Set(wsNotice{})
	}
}

// setWsToast shows an action's result on the main window, whatever page or
// dialog is open. A success fades after a few seconds; an error waits for
// Dismiss or the next toast.
func (a *App) setWsToast(msg string, isErr bool) {
	ws := &a.workstreams
	ws.ensure()
	if ws.toastCancel != nil {
		ws.toastCancel()
		ws.toastCancel = nil
	}
	n := wsNotice{text: msg, isErr: isErr, at: a.cfg.Now()}
	ws.toastSig.Set(n)
	if msg == "" || isErr {
		return
	}
	ws.toastCancel = a.after(6*time.Second, func() {
		if cur := ws.toastSig.Peek(); cur.at.Equal(n.at) && !cur.isErr {
			ws.toastSig.Set(wsNotice{})
		}
	})
}

func (a *App) clearWsToast() {
	ws := &a.workstreams
	if ws.toastCancel != nil {
		ws.toastCancel()
		ws.toastCancel = nil
	}
	if ws.toastSig != nil {
		ws.toastSig.Set(wsNotice{})
	}
}

// workstreamToast draws the main window's toast for Workstream actions.
func (a *App) workstreamToast() {
	ws := &a.workstreams
	ws.ensure()
	k, t := a.kit, a.kit.T
	ui.DynamicOn(ws.toastSig.Get, func(n wsNotice) {
		if n.text == "" {
			return
		}
		icon, color := "circle-check", t.Success
		if n.isErr {
			icon, color = "circle-alert", t.DestructiveForeground
		}
		ui.Row().Key("workstream-toast").Role(ui.RoleStatus).Label(n.text).Style(
			s.Position(s.Absolute), s.Right(k.Px(16)), s.Bottom(k.Px(48)),
			s.Width(k.Px(360)), s.Gap(k.Px(8)), s.Align(s.Center),
			s.Padding(k.Px(10), k.Px(12)), s.Radius(k.Px(8)),
			theme.Border(t.Border), s.Background(t.Popover), s.TextColor(t.PopoverForeground),
			s.Shadow(s.BoxShadow{Y: k.Px(10), Blur: k.Px(15), Spread: -k.Px(3), Color: t.Shadow}),
			s.Enter(s.Opacity(0), s.Y(k.Px(4))),
			s.Exit(s.Opacity(0)),
			ui.Animate(&ui.Transition{
				Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut},
				Opacity:   true,
				Pose:      true,
			}),
		).Children(func() {
			k.Icon(icon, 14, color).Style(s.NoShrink(true))
			k.Text(n.text, k.Dense(12, 13), k.Dense(18, 20)).Style(s.TextColor(t.PopoverForeground), s.Grow(1), s.MinWidth(0))
			k.IconButton("x", L("Dismiss"), 24).OnClick(func() { a.clearWsToast() })
		})
	})
}

// loadWorkstreams reads the Workstreams from the Gateway of the computer the
// window shows, and the prompts its Daemon counts.
func (a *App) loadWorkstreams(force bool) {
	ws := &a.workstreams
	gw := a.cfg.Gateway
	if gw == nil {
		return
	}
	if a.following() && !ws.watchStopped && ws.watchGateway != gw {
		a.startWorkstreamWatcher(gw)
	}
	a.loadPending(force)
	if ws.loading {
		ws.listAgain = ws.listAgain || force
		return
	}
	if !force && !ws.listAt.IsZero() && a.cfg.Now().Sub(ws.listAt) < workstreamsRefresh {
		return
	}
	ws.loading = true
	go func() {
		list, err := gw.Workstreams(a.ctx)
		a.post(func() {
			ws.ensure()
			ws.loading, ws.listAt = false, a.cfg.Now()
			switch {
			case errors.Is(err, gateway.ErrNotFound):
				ws.older, ws.listErr = true, ""
				ws.olderSig.Set(true)
				ws.listErrSig.Set("")
				ws.setList(nil)
			case err != nil:
				msg := L("Workstreams did not load: %s", err)
				ws.listErr = msg
				ws.listErrSig.Set(msg)
				// Soon again: the Gateway may only be starting.
				ws.listAt = ws.listAt.Add(5*time.Second - workstreamsRefresh)
			default:
				if list == nil {
					list = []gateway.Workstream{}
				}
				ws.older, ws.listErr = false, ""
				ws.olderSig.Set(false)
				ws.listErrSig.Set("")
				ws.tasks.at = time.Time{}
				ws.remoteFiles.at = time.Time{}
				ws.remoteGoal.at = time.Time{}
				ws.ledgers.at = time.Time{}
				prevActive := activeWorkstreamIDs(ws.listSnapshot())
				var newOrchs []string
				for _, w := range list {
					if w.OrchestratorID != "" && !ws.isOrchestrator(w.OrchestratorID) {
						newOrchs = append(newOrchs, w.OrchestratorID)
					}
				}
				ws.setList(list)
				nextActive := activeWorkstreamIDs(list)
				var removed []string
				for id := range prevActive {
					if !nextActive[id] {
						removed = append(removed, id)
					}
				}
				for _, id := range removed {
					a.pruneWorkstreamSessions(id)
				}
				if len(removed) > 0 {
					go a.reloadList()
				}
				for _, id := range newOrchs {
					if v := a.views[id]; v != nil {
						v.slashStale()
						v.toolsStale()
					}
				}
				a.pruneWsStates()
			}
			a.recomputeWaiting()
			if ws.listAgain {
				ws.listAgain = false
				a.loadWorkstreams(true)
			}
		})
	}()
}

func (a *App) startWorkstreamWatcher(gw *gateway.Client) {
	s := &a.workstreams
	if s.watchCancel != nil {
		s.watchCancel()
		s.watchCancel = nil
	}
	s.watchGateway = gw
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	wctx, cancel := context.WithCancel(parent)
	s.watchCancel = cancel
	go func() {
		backoff := time.Second
		for {
			err := gw.WatchWorkstreams(wctx, func() {
				a.post(func() {
					a.workstreams.tasks.at = time.Time{}
					a.workstreams.remoteFiles.at = time.Time{}
					a.workstreams.remoteGoal.at = time.Time{}
					a.workstreams.files.at = time.Time{}
					a.workstreams.goal.at = time.Time{}
					a.workstreams.ledgers.at = time.Time{}
					a.loadWorkstreams(true)
				})
			})
			if wctx.Err() != nil {
				return
			}
			if errors.Is(err, gateway.ErrNotFound) {
				a.post(func() {
					if a.workstreams.watchGateway == gw {
						a.workstreams.watchStopped = true
					}
				})
				return
			}
			if err == nil {
				backoff = time.Second
			} else {
				backoff = min(backoff*2, 15*time.Second)
			}
			t := time.NewTimer(backoff)
			select {
			case <-wctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
		}
	}()
}

// loadPending reads the prompts each opened Session of the Daemon waits on,
// one read at a time.
func (a *App) loadPending(force bool) {
	ws := &a.workstreams
	if a.ctl == nil {
		return
	}
	if ws.pendingBusy {
		ws.pendingAgain = ws.pendingAgain || force
		return
	}
	if !force && !ws.pendingAt.IsZero() && a.cfg.Now().Sub(ws.pendingAt) < workstreamsRefresh {
		return
	}
	read := ws.openedSessions
	if read == nil {
		read = func(ctx context.Context) (*protocol.ListOpenedSessionsResult, error) {
			cl, err := a.ctl.Client()
			if err != nil {
				return nil, err
			}
			return cl.ListOpenedSessions(ctx, protocol.ListOpenedSessionsParams{})
		}
	}
	ws.pendingBusy = true
	go func() {
		res, err := read(a.ctx)
		var pending map[string]pendingPrompts
		var working map[string]string
		var bgWork map[string]int
		if err == nil {
			pending = map[string]pendingPrompts{}
			working = map[string]string{}
			bgWork = map[string]int{}
			for _, o := range res.Sessions {
				if o.WorkingState != "" && o.WorkingState != protocol.DroidWorkingStateIdle {
					working[o.SessionID] = string(o.WorkingState)
				}
				if o.BackgroundWorkCount != nil {
					bgWork[o.SessionID] = int(*o.BackgroundWorkCount)
				}
				var p pendingPrompts
				if o.PendingPermissionRequestCount != nil {
					p.permissions = int(*o.PendingPermissionRequestCount)
				}
				if o.PendingAskUserRequestCount != nil {
					p.questions = int(*o.PendingAskUserRequestCount)
				}
				if p != (pendingPrompts{}) {
					pending[o.SessionID] = p
				}
			}
		}
		a.post(func() {
			ws.pendingBusy, ws.pendingAt = false, a.cfg.Now()
			if err == nil {
				ws.pending = pending
				a.mergeReportedBusy(working)
				a.mergeBackgroundWork(bgWork)
				a.recomputeWaiting()
			}
			if ws.pendingAgain {
				ws.pendingAgain = false
				a.loadPending(true)
			}
		})
	}()
}

// loaded reports whether this window has Session id loaded, and so hears
// its Prompts.
func (a *App) loaded(id string) bool {
	if a.ctl == nil {
		return false
	}
	sess := a.ctl.Store().Session(id)
	return sess != nil && sess.LoadState() == session.Loaded
}

// noteWorkstreams follows the listed Workstream Sessions: it reads the
// Workstreams again when one of them starts, stops, waits or is archived, or
// a new one is listed, and counts the agents waiting on the user.
func (a *App) noteWorkstreams(listed []sessions.Summary, busy map[string]activity.Activity) {
	ws := &a.workstreams
	ws.ensure()
	ws.busy = busy
	changed := false

	var members []sessions.Summary
	children := map[string][]sessions.Summary{}
	var key strings.Builder
	for _, x := range listed {
		if x.ParentID != "" && x.ParentID != x.SessionID {
			children[x.ParentID] = append(children[x.ParentID], x)
		}
		if id, _, _ := sessions.Workstream(x.Tags); id != "" {
			members = append(members, x)
			key.WriteString(x.SessionID)
			if x.ArchivedAt != "" {
				key.WriteString("/archived")
			}
			key.WriteByte(',')
		}
	}
	ws.members, ws.children = members, children
	if k := key.String(); k != ws.membersKey {
		ws.membersKey, changed = k, true
	}

	if ws.seen == nil {
		ws.seen = map[string]activity.Activity{}
	}
	rested := false
	for _, x := range ws.members {
		now := busy[x.SessionID]
		was, known := ws.seen[x.SessionID]
		if known && was == now {
			continue
		}
		ws.seen[x.SessionID], changed = now, true
		if !known || !sessions.IsWorkstreamAgent(x.Tags) || a.loaded(x.SessionID) {
			continue
		}
		// The prompts the Daemon counted for an agent this window has not
		// loaded hold until it works again; a question it asked during the
		// turn is counted once it rests.
		switch {
		case was != "" && now == "":
			rested = true
		case was == "" && now != "":
			delete(ws.pending, x.SessionID)
		}
	}
	if rested {
		a.loadPending(true)
		ws.retries = 2
		ws.retryAt = a.cfg.Now().Add(restedRetry)
		a.scheduleRestedRetry(restedRetry)
	}
	for id, state := range busy {
		if state == "" || ws.probed[id] || a.knownToWorkstreams(id, listed) {
			continue
		}
		if ws.probed == nil || len(ws.probed) > 256 {
			ws.probed = map[string]bool{}
		}
		ws.probed[id] = true
		changed = true
	}
	if changed {
		a.loadWorkstreams(true)
	}
	a.recomputeWaiting()
}

func (a *App) scheduleRestedRetry(delay time.Duration) {
	ws := &a.workstreams
	if ws.retryCancel != nil {
		ws.retryCancel()
		ws.retryCancel = nil
	}
	if ws.retries <= 0 {
		return
	}
	ws.retryCancel = a.after(delay, func() {
		ws.retryCancel = nil
		if ws.retries <= 0 {
			return
		}
		if rem := ws.retryAt.Sub(a.cfg.Now()); rem > 0 {
			a.scheduleRestedRetry(rem)
			return
		}
		ws.retries--
		a.loadPending(true)
		if ws.retries > 0 {
			ws.retryAt = a.cfg.Now().Add(2 * restedRetry)
			a.scheduleRestedRetry(2 * restedRetry)
		}
	})
}

// knownToWorkstreams reports whether Session id is one the list or the
// records have: a Session heard working that neither has may be an agent the
// Host just started, whose Session the Daemon lists late.
func (a *App) knownToWorkstreams(id string, listed []sessions.Summary) bool {
	for _, w := range a.workstreams.list {
		if w.OrchestratorID == id {
			return true
		}
		for _, ag := range w.Agents {
			if ag.SessionID == id {
				return true
			}
		}
	}
	return findSummary(listed, id) != nil
}

func (a *App) recomputeWaiting() {
	ws := &a.workstreams
	fromList := a.countWaiting()
	ws.bumpActivity()
	if ws.pendingTimerCancel != nil {
		ws.pendingTimerCancel()
		ws.pendingTimerCancel = nil
	}
	if fromList {
		// The count comes from the Daemon's list, which tells of no change.
		if left := workstreamsRefresh - a.cfg.Now().Sub(ws.pendingAt); left > 0 {
			ws.pendingTimerCancel = a.after(left, func() {
				ws.pendingTimerCancel = nil
				a.loadPending(false)
			})
		} else {
			a.loadPending(false)
		}
	}
}

// countWaiting counts the agents waiting on the user and lifts their
// orchestrators. It reports whether a count comes from the Daemon's list of
// opened Sessions.
func (a *App) countWaiting() (fromList bool) {
	ws := &a.workstreams
	if ws.lifted == nil {
		ws.lifted, ws.orchWaiting, ws.orchWorking = map[string]activity.Activity{}, map[string]int{}, map[string]int{}
	}
	clear(ws.lifted)
	clear(ws.orchWaiting)
	clear(ws.orchWorking)
	ws.waiting = 0
	for _, w := range ws.list {
		if w.ArchivedAt != "" {
			continue
		}
		var lift activity.Activity
		n, working := 0, 0
		for _, ag := range w.Agents {
			if ag.ArchivedAt != "" {
				continue
			}
			id := a.resolve(ag.SessionID)
			how, listed := a.waitsOn(id)
			switch {
			case how != "":
				n++
				fromList = fromList || listed
			case ws.busy[id] != "":
				lift = activity.Working
				working++
			}
		}
		ws.waiting += n
		if n > 0 {
			lift = activity.NeedsInput
		}
		if lift != "" && w.OrchestratorID != "" {
			orch := a.resolve(w.OrchestratorID)
			ws.lifted[orch] = lift
			ws.orchWaiting[orch], ws.orchWorking[orch] = n, working
		}
	}
	return fromList
}

// liftOrchestrators makes an orchestrator whose agent waits on the user
// count as needing input in busy, and one whose agent works as working, so
// that the sidebar ranks and marks it as it would its agents.
func (a *App) liftOrchestrators(busy map[string]activity.Activity) {
	a.workstreams.trackActivity()
	for id, lift := range a.workstreams.lifted {
		if lift == activity.NeedsInput || busy[id] == "" {
			busy[id] = lift
		}
	}
}

// liftedStatus is what the sidebar row of an orchestrator says while it is
// idle itself and its agents are not: how many wait on the user, else how
// many work. ok is false when its own state is the one to show.
func (a *App) liftedStatus(id string) (label string, waiting, ok bool) {
	ws := &a.workstreams
	ws.trackActivity()
	if _, lifted := ws.lifted[id]; !lifted || ws.busy[id] != "" {
		return "", false, false
	}
	if n := ws.orchWaiting[id]; n > 0 {
		return L("%d waiting on you", n), true, true
	}
	n := ws.orchWorking[id]
	if n == 1 {
		return L("1 agent working"), false, true
	}
	return L("%d agents working", n), false, true
}

// resolve is the newest listed continuation of Session id, id itself when
// none is listed: a handoff goes on in a new Session, which the Host's
// records may not name yet.
func (a *App) resolve(id string) string {
	children := a.workstreams.children
	for range 64 {
		kids := children[id]
		if len(kids) == 0 {
			return id
		}
		next := kids[0]
		for _, k := range kids[1:] {
			if k.UpdatedAt > next.UpdatedAt {
				next = k
			}
		}
		id = next.SessionID
	}
	return id
}

// waitsOn is how the Session id waits on the user, "" when it does not: a
// permission request, or a question. fromList is whether that comes from the
// Daemon's list of opened Sessions, read now and then, rather than from
// what this window hears.
func (a *App) waitsOn(id string) (how string, fromList bool) {
	ws := &a.workstreams
	doing := ws.busy[id]
	if a.loaded(id) {
		if doing != activity.NeedsInput {
			return "", false
		}
		if len(a.ctl.PendingAskUsers(id)) > 0 && len(a.ctl.PendingPermissions(id)) == 0 {
			return waitsQuestion, false
		}
		return waitsApproval, false
	}
	p := ws.pending[id]
	switch {
	case doing == activity.NeedsInput && p.questions > 0 && p.permissions == 0:
		return waitsQuestion, true
	case doing == activity.NeedsInput:
		return waitsApproval, false
	case doing == "" && p.questions > 0:
		return waitsQuestion, true
	}
	return "", false
}

func (a *App) findWorkstream(id string) *gateway.Workstream {
	if id == "" {
		return nil
	}
	for i := range a.workstreams.list {
		if a.workstreams.list[i].ID == id {
			return &a.workstreams.list[i]
		}
	}
	return nil
}

func (a *App) workstreamReactive(id string) *gateway.Workstream {
	a.workstreams.ensure()
	list := a.workstreams.listSig.Get()
	if id == "" {
		return nil
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}

// wsAct runs one action on the Workstreams off the frame, then reads them
// again and says how it went: fn answers the notice of its success, failed
// the notice of its error; then runs on success.
func (a *App) wsAct(action string, fn func() (string, error), failed func(error) string, then func()) {
	ws := &a.workstreams
	ws.ensure()
	if ws.acting != "" {
		return
	}
	ws.acting = action
	ws.actingSig.Set(action)
	a.clearWsNotice()
	go func() {
		done, err := fn()
		a.post(func() {
			ws.acting = ""
			ws.actingSig.Set("")
			if err == nil && then != nil {
				// then may go to another page, which drops the notice.
				then()
			}
			msg := done
			if err != nil {
				msg = failed(err)
			}
			a.setWsNotice(msg, err != nil)
			if pending := ws.pendingAgentSave; pending != nil {
				ws.pendingAgentSave = nil
				a.saveAgentModel(pending.ID, pending.AgentModel, pending.AgentReasoningEffort)
				return
			}
			a.loadWorkstreams(true)
		})
	}()
}

// workstreamNotice is what the last action said: an error until the next
// action, a success for a few seconds.
func (a *App) workstreamNotice() {
	k, t := a.kit, a.kit.T
	ws := &a.workstreams
	ws.ensure()

	ui.DynamicOn(ws.noticeSig.Get, func(n wsNotice) {
		if n.text == "" {
			return
		}
		icon, color := "circle-check", t.Success
		if n.isErr {
			icon, color = "circle-alert", t.DestructiveForeground
		}
		ui.Row().Key("notice").Role(ui.RoleStatus).Label(n.text).Style(
			s.Gap(k.Px(8)), s.Align(s.Start),
			s.Enter(s.Opacity(0), s.Y(-4)),
			s.Exit(s.Opacity(0)),
			ui.Animate(&ui.Transition{
				Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut},
				Opacity:   true,
				Pose:      true,
			}),
		).Children(func() {
			k.Icon(icon, 14, color).Style(s.MarginTop(k.Px(3)))
			k.Text(n.text, k.Dense(12, 13), k.Dense(18, 20)).Style(s.TextColor(t.Foreground), s.Grow(1), s.MinWidth(0))
		})
	})
}

// listName joins the parts of an accessible name with the language's comma.
func listName(parts ...string) string {
	name := parts[0]
	for _, p := range parts[1:] {
		name = L("%s, %s", name, p)
	}
	return name
}

// agentStatus is where an agent's row goes: "archived", "waiting",
// "working" or "idle", and how a waiting one waits. An agent handed off to
// a new Session is that Session.
func (a *App) agentStatus(ag gateway.WorkstreamAgent) (string, string) {
	if ag.ArchivedAt != "" {
		return "archived", ""
	}
	id := a.resolve(ag.SessionID)
	if how, _ := a.waitsOn(id); how != "" {
		return "waiting", how
	}
	if a.workstreams.busy[id] != "" {
		return "working", ""
	}
	return "idle", ""
}

// fitEffort keeps effort for the model id when it supports it, else "".
func fitEffort(choices []models.Choice, id, effort string) string {
	if effort != "" && slices.Contains(models.ReasoningEffortsOf(choices, id), effort) {
		return effort
	}
	return ""
}

// saveAgentModel sets a Workstream's agent model settings, shown at once.
// Rapid consecutive changes while a save is already in flight queue the latest
// choice instead of dropping it.
func (a *App) saveAgentModel(id, model, effort string) {
	gw := a.cfg.Gateway
	if gw == nil {
		return
	}
	ws := &a.workstreams
	ws.ensure()
	if w := a.findWorkstream(id); w != nil {
		w.AgentModel, w.AgentReasoningEffort = model, effort
		ws.listSig.Set(ws.list)
	}
	if ws.acting != "" {
		ws.pendingAgentSave = &gateway.WorkstreamSettings{ID: id, AgentModel: model, AgentReasoningEffort: effort}
		return
	}
	a.wsAct("save", func() (string, error) {
		err := gw.SetWorkstreamAgentSettings(a.ctx, gateway.WorkstreamSettings{ID: id, AgentModel: model, AgentReasoningEffort: effort})
		return L("Saved. Agents switch before their next turn."), err
	}, func(err error) string { return L("Could not save the agent model: %s", err) }, nil)
}

func (a *App) openArchiveWorkstream(id string) {
	ws := &a.workstreams
	ws.ensure()
	ws.archiveForSig.Set(id)
	ws.archiveOpenSig.Set(id != "")
}

// archiveWorkstreamDialog asks before the Workstream archiveFor names is
// archived.
func (a *App) archiveWorkstreamDialog() {
	ws := &a.workstreams
	ws.ensure()
	k, t := a.kit, a.kit.T
	c := ui.Current()

	ui.Watch(ws.archiveOpenSig.Get, func(open, prev bool) {
		if prev && !open {
			ws.archiveForSig.Set("")
		}
	})

	ui.DialogBase(ws.archiveOpenSig, func(backdrop, panel ui.Element) {
		titleMemo := ui.NewMemo(func() string {
			id := ws.archiveForSig.Get()
			if w := a.workstreamReactive(id); w != nil {
				return trimOr(w.Title, w.ID)
			}
			return id
		})
		heading := func() string { return L("Archive “%s”?", titleMemo.Get()) }

		backdrop.Style(s.Background(t.Scrim))
		panel.Role(ui.RoleAlertDialog).Label(heading).Style(
			s.Width(func() s.Length { return s.Px(min(k.Px(420), c.Size().Get().Width-k.Px(32))) }),
			s.Padding(k.Px(20)), theme.Surface(t.Popover, t.Border, k.Px(12)),
			s.TextColor(t.PopoverForeground),
			s.Shadow(s.BoxShadow{Y: k.Px(20), Blur: k.Px(25), Spread: -k.Px(5), Color: t.Shadow}),
		)
		ui.Column().Style(s.Width(s.Fill), s.Gap(k.Px(6))).Children(func() {
			kit.TextOf(k, heading, k.Dense(14, 15), 22).Role(ui.RoleHeading).Style(s.FontWeight(s.Semibold))
			k.Text(L("Its agents stop and are archived with the orchestrator. Worktrees without changes are deleted; ones with changes stay, and Droi lists them. The shared folder stays."), k.Dense(12, 13), k.Dense(18, 20)).
				Style(s.TextColor(t.MutedForeground))
			ui.Row().Style(s.Gap(k.Px(8)), s.Justify(s.End), s.MarginTop(k.Px(14))).Children(func() {
				a.kit.SmallButton(kit.Outline, L("Cancel"), "").OnClick(func() { ws.archiveOpenSig.Set(false) })
				a.dangerButton(L("Archive Workstream"), func() bool {
					return ws.archivingSig.Get()[ws.archiveForSig.Get()]
				}, func() {
					id := ws.archiveForSig.Peek()
					ws.archiveOpenSig.Set(false)
					a.archiveWorkstream(id)
				})
			})
		})
	})
}

// archivedNotice says a Workstream was archived, with the worktrees kept.
func archivedNotice(kept []string) string {
	switch len(kept) {
	case 0:
		return L("Archived.")
	case 1:
		return L("Archived. Kept 1 worktree with changes: %s", kept[0])
	}
	return L("Archived. Kept %d worktrees with changes: %s", len(kept), strings.Join(kept, ", "))
}

// setWorkstreamArchiving records that id's archive request is in flight,
// hiding it from the sidebar at once and updating the reactive signal.
func (a *App) setWorkstreamArchiving(id string, on bool) {
	ws := &a.workstreams
	ws.ensure()
	if on {
		ws.archiving[id] = true
	} else {
		delete(ws.archiving, id)
	}
	ws.archivingSig.Set(maps.Clone(ws.archiving))
}

func activeWorkstreamIDs(list []gateway.Workstream) map[string]bool {
	active := make(map[string]bool, len(list))
	for _, w := range list {
		if w.ArchivedAt == "" {
			active[w.ID] = true
		}
	}
	return active
}

// routeInWorkstream reports whether the open Session is id's orchestrator,
// an agent, or a continuation of either.
func (a *App) routeInWorkstream(id string) bool {
	r := a.routeSig.Peek()
	if r.Name != "session" || r.SessionID == "" {
		return false
	}
	if w := a.findWorkstream(id); w != nil {
		if w.OrchestratorID == r.SessionID {
			return true
		}
		for _, ag := range w.Agents {
			if ag.SessionID == r.SessionID {
				return true
			}
		}
	}
	for _, s := range a.rawListed() {
		if s.SessionID == r.SessionID {
			wid, _, _ := sessions.Workstream(s.Tags)
			return wid == id
		}
	}
	return false
}

// pruneWorkstreamSessions removes id's listed Sessions, including their
// continuation chain, until the Daemon list is read again.
func (a *App) pruneWorkstreamSessions(id string) {
	if id == "" {
		return
	}
	members := map[string]bool{}
	if w := a.findWorkstream(id); w != nil {
		if w.OrchestratorID != "" {
			members[w.OrchestratorID] = true
		}
		for _, ag := range w.Agents {
			if ag.SessionID != "" {
				members[ag.SessionID] = true
			}
		}
	}
	a.mu.Lock()
	removed := map[string]bool{}
	for _, s := range a.listed {
		if wid, _, _ := sessions.Workstream(s.Tags); wid == id || members[s.SessionID] {
			removed[s.SessionID] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for _, s := range a.listed {
			if !removed[s.SessionID] && s.ParentID != "" && removed[s.ParentID] {
				removed[s.SessionID] = true
				changed = true
			}
		}
	}
	if len(removed) == 0 {
		a.mu.Unlock()
		return
	}
	kept := make([]sessions.Summary, 0, len(a.listed))
	for _, s := range a.listed {
		if !removed[s.SessionID] {
			kept = append(kept, s)
		}
	}
	a.listed = kept
	a.listVer++
	a.mu.Unlock()
	a.scheduleSync()
}

// markWorkstreamArchived marks id archived in the loaded Host list until the
// list is read again.
func (a *App) markWorkstreamArchived(id string) {
	ws := &a.workstreams
	ws.ensure()
	list := ws.listSnapshot()
	if list == nil {
		return
	}
	next := slices.Clone(list)
	changed := false
	for i := range next {
		if next[i].ID == id && next[i].ArchivedAt == "" {
			next[i].ArchivedAt = a.cfg.Now().UTC().Format(time.RFC3339)
			changed = true
		}
	}
	if changed {
		ws.setList(next)
	}
}

func (a *App) archiveWorkstream(id string) {
	gw := a.cfg.Gateway
	if gw == nil || id == "" {
		return
	}
	ws := &a.workstreams
	ws.ensure()
	if ws.archiving[id] {
		return
	}
	a.setWorkstreamArchiving(id, true)
	a.clearWsToast()
	if a.routeInWorkstream(id) {
		prefs.LastSessionID.Set(a.prefs, "")
		a.Go(Route{Name: "home"})
	}
	go func() {
		kept, err := gw.ArchiveWorkstream(a.ctx, id)
		a.post(func() {
			if err != nil {
				a.setWorkstreamArchiving(id, false)
				msg := archiveFailed(err)
				a.setWsNotice(msg, true)
				a.setWsToast(msg, true)
				a.loadWorkstreams(true)
				return
			}
			a.pruneWorkstreamSessions(id)
			a.markWorkstreamArchived(id)
			a.setWorkstreamArchiving(id, false)
			go a.reloadList()
			a.loadWorkstreams(true)
			msg := archivedNotice(kept)
			a.setWsNotice(msg, false)
			a.setWsToast(msg, false)
		})
	}()
}

func (a *App) interruptAgent(wsID, agentID string) {
	gw := a.cfg.Gateway
	if gw == nil {
		return
	}
	a.wsAct("interrupt-agent", func() (string, error) {
		return L("Interrupted agent."), gw.InterruptWorkstreamAgent(a.ctx, wsID, agentID)
	}, func(err error) string { return L("Could not interrupt the agent: %s", err) }, nil)
}

func (a *App) openRenameAgent(wsID, agentID, current string) {
	ws := &a.workstreams
	ws.ensure()
	ws.renameAgent = &renameAgentState{
		wsID:     wsID,
		agentID:  agentID,
		titleSig: ui.NewSignal(current),
	}
	ws.renameAgentVerSig.Set(ws.renameAgentVerSig.Peek() + 1)
	ws.renameAgentOpenSig.Set(true)
}

func (a *App) submitRenameAgent() {
	ws := &a.workstreams
	ws.ensure()
	st := ws.renameAgent
	gw := a.cfg.Gateway
	if st == nil || st.saving || gw == nil {
		return
	}
	title := strings.TrimSpace(st.titleSig.Peek())
	if title == "" {
		st.err = L("Enter an agent name.")
		ws.renameAgentVerSig.Set(ws.renameAgentVerSig.Peek() + 1)
		return
	}
	st.saving, st.err = true, ""
	ws.renameAgentVerSig.Set(ws.renameAgentVerSig.Peek() + 1)
	wsID, agentID := st.wsID, st.agentID
	go func() {
		err := gw.RenameWorkstreamAgent(a.ctx, wsID, agentID, title)
		a.post(func() {
			cur := ws.renameAgent
			if cur == nil || cur.wsID != wsID || cur.agentID != agentID {
				return
			}
			cur.saving = false
			if err != nil {
				cur.err = L("Could not rename the agent: %s", err)
				ws.renameAgentVerSig.Set(ws.renameAgentVerSig.Peek() + 1)
				return
			}
			ws.renameAgent = nil
			ws.renameAgentOpenSig.Set(false)
			a.loadWorkstreams(true)
			go a.reloadList()
		})
	}()
}

func (a *App) archiveAgent(wsID, agentID, title string, force bool) {
	gw := a.cfg.Gateway
	if gw == nil {
		return
	}
	ws := &a.workstreams
	ws.ensure()
	if !force && ws.acting != "" {
		return
	}
	if force && ws.archiveForce != nil {
		ws.archiveForce.archiving = true
		ws.archiveForceVerSig.Set(ws.archiveForceVerSig.Peek() + 1)
	}
	ws.acting = "archive-agent"
	ws.actingSig.Set("archive-agent")
	a.clearWsNotice()
	go func() {
		_, err := gw.ArchiveWorkstreamAgent(a.ctx, wsID, agentID, force)
		a.post(func() {
			ws.acting = ""
			ws.actingSig.Set("")
			if err == nil {
				if ws.archiveForce != nil && ws.archiveForce.wsID == wsID && ws.archiveForce.agentID == agentID {
					ws.archiveForce = nil
					ws.archiveForceOpenSig.Set(false)
				}
				a.setWsNotice(L("Archived %s.", title), false)
				a.loadWorkstreams(true)
				go a.reloadList()
				return
			}
			var status *gateway.StatusError
			if !force && errors.As(err, &status) && status.Status == 409 {
				ws.archiveForce = &archiveAgentForceState{
					wsID:    wsID,
					agentID: agentID,
					title:   title,
					reason:  archiveConflictMessage(status.Message),
				}
				ws.archiveForceVerSig.Set(ws.archiveForceVerSig.Peek() + 1)
				ws.archiveForceOpenSig.Set(true)
				return
			}
			if ws.archiveForce != nil {
				ws.archiveForce.archiving = false
				ws.archiveForceVerSig.Set(ws.archiveForceVerSig.Peek() + 1)
			}
			a.setWsNotice(L("Could not archive the agent: %s", err), true)
		})
	}()
}

func archiveConflictMessage(body string) string {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return L("This agent is still running or has unmerged changes.")
	}
	if strings.Contains(trimmed, "agent_busy") {
		return L("This agent is currently running. Archiving now will interrupt it.")
	}
	if strings.Contains(trimmed, "unmerged") {
		return L("This agent has unmerged commits on its worktree branch.")
	}
	return trimmed
}

// archiveFailed is what the window says of an archive that failed: one the
// Host's bound, or the window's own wait, cut short is finished by
// archiving again.
func archiveFailed(err error) string {
	if errors.Is(err, gateway.ErrWorkstreamArchiveUnfinished) || errors.Is(err, context.DeadlineExceeded) {
		return L("Archiving took too long, and some agents are not archived yet. Archive the workstream again to finish.")
	}
	return L("Could not archive the workstream: %s", err)
}

// workspaceRetry is how long the form waits to ask a Daemon that could not
// be asked again.
const workspaceRetry = 2 * time.Second

// askWorkspace asks the Daemon whether it can work in dir, and whether dir
// is in a git repository. An answer a Daemon that could not be asked leaves
// is kept as none, to ask again.
func (a *App) askWorkspace(dir string) {
	ws := &a.workstreams
	if ws.checks == nil {
		ws.checks = map[string]workspaceCheck{}
	}
	if a.ctl == nil {
		return
	}
	ws.checks[dir] = workspaceCheck{}
	go func() {
		ch := workspaceCheck{done: true}
		cl, err := a.ctl.Client()
		var valid *protocol.ValidateWorkingDirectoryResult
		if err == nil {
			valid, err = cl.ValidateWorkingDirectory(a.ctx, protocol.ValidateWorkingDirectoryParams{WorkingDirectory: dir})
		}
		switch {
		case err != nil:
			ch.unknown = true
		case !valid.IsValid:
			ch.problem = valid.Error
			if ch.problem == "" {
				ch.problem = L("%s is not a usable directory.", dir)
			}
		default:
			resolved := cmp.Or(valid.ResolvedPath, dir)
			res, gerr := cl.ListGitBranches(a.ctx, protocol.ListGitBranchesParams{Cwd: resolved})
			ch.git, ch.unknown = gerr == nil && res.IsGitRepository, gerr != nil
			if ch.git {
				ch.branch = res.CurrentBranch
			}
		}
		a.post(func() {
			if !ch.unknown {
				if ws.checks == nil {
					ws.checks = map[string]workspaceCheck{}
				}
				ws.checks[dir] = ch
				ws.bumpChecksVer()
				return
			}
			delete(ws.checks, dir)
			ws.bumpChecksVer()
			a.after(workspaceRetry, func() {
				if ws.newOpenSig != nil && ws.newOpenSig.Peek() && ws.form.workspaceSig != nil &&
					strings.TrimSpace(ws.form.workspaceSig.Peek()) == dir {
					if _, ok := ws.checks[dir]; !ok {
						a.askWorkspace(dir)
					}
				}
			})
		})
	}()
}

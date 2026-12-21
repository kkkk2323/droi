package app

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/internal/activity"
	"github.com/kkkk2323/droi/apps/native/internal/archive"
	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
	"github.com/kkkk2323/droi/apps/native/pkg/subagents"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// Folded like a Workspace group, in the same preference; no Workspace key has
// these prefixes.
const (
	pinnedSectionKey     = "droi:pinned"
	workspacesSectionKey = "droi:workspaces"
	liveRunsSectionKey   = "droi:running-automations"
)

type sidebarState struct {
	querySig         *ui.Signal[string]
	search           searchState
	revealedSig      *ui.Signal[map[string]int]
	renamingSig      *ui.Signal[string]
	renameSig        *ui.Signal[string]
	staleShownSig    *ui.Signal[bool]
	draftsRevSig     *ui.Signal[uint64]
	shortcutIndexSig *ui.Signal[map[string]int]
	// searchBox is the search's text field, for the composer to leave the focus in.
	searchBox ui.Element
	// heldSig holds row sort keys while the pointer hovers the list so rows
	// never move between aiming and clicking.
	heldSig *ui.Signal[map[string]sessions.Key]
	// firstSeenCache avoids re-decoding prefs.SessionsFirstSeen unless raw changed.
	firstSeenRaw string
	firstSeenMap map[string]float64
	// slots caches stable per-key slot pointers for the virtualized sidebar ui.List.
	slots map[string]*sidebarSlot
}

func (st *sidebarState) init() {
	if st.querySig == nil {
		st.querySig = ui.NewSignal("")
	}
	if st.revealedSig == nil {
		st.revealedSig = ui.NewSignalFunc(map[string]int{}, maps.Equal)
	}
	if st.renamingSig == nil {
		st.renamingSig = ui.NewSignal("")
	}
	if st.renameSig == nil {
		st.renameSig = ui.NewSignal("")
	}
	if st.staleShownSig == nil {
		st.staleShownSig = ui.NewSignal(false)
	}
	if st.draftsRevSig == nil {
		st.draftsRevSig = ui.NewSignal[uint64](0)
	}
	if st.shortcutIndexSig == nil {
		st.shortcutIndexSig = ui.NewSignalFunc[map[string]int](nil, maps.Equal)
	}
	if st.heldSig == nil {
		st.heldSig = ui.NewSignalFunc[map[string]sessions.Key](nil, nil)
	}
	if st.slots == nil {
		st.slots = map[string]*sidebarSlot{}
	}
	st.search.init()
}

// notifyDrafts wakes sidebar draft badges when a session draft is saved or cleared.
func (a *App) notifyDrafts() {
	a.sidebar.init()
	a.sidebar.draftsRevSig.Update(func(n uint64) uint64 { return n + 1 })
}

type sidebarItemKind uint8

const (
	sbErr sidebarItemKind = iota
	sbSkeleton
	sbEmpty
	sbSectionHeader
	sbWorkstreams
	sbWorkspaceHeader
	sbSession
	sbShowOlder
	sbStaleToggle
)

type sidebarItem struct {
	key        string
	kind       sidebarItemKind
	label      string
	tooltip    string
	foldKey    string
	open       bool
	isScratch  bool
	flat       bool
	pinned     bool
	pinnedWS   bool
	manual     bool
	manualKeys []string
	group      sessions.Group
	busyList   []sessions.Summary
	session    sessions.Summary
	place      string
	hidden     int
	staleCount int
	staleShown bool
}

type sidebarSlot struct {
	key  string
	kind sidebarItemKind
	data *ui.Signal[sidebarItem]
}

// sidebarModel is what computeItems returns: the flattened rows and the
// ⌘1…⌘9 shortcut numbers of the first nine visible Sessions.
type sidebarModel struct {
	items     []sidebarItem
	shortcuts map[string]int
}

func shortcutMap(ids []string) map[string]int {
	out := make(map[string]int, len(ids))
	for i, id := range ids {
		out[id] = i + 1
	}
	return out
}

func sameSidebarItem(a, b sidebarItem) bool {
	if a.key != b.key || a.kind != b.kind || a.label != b.label || a.tooltip != b.tooltip ||
		a.foldKey != b.foldKey || a.open != b.open || a.isScratch != b.isScratch ||
		a.flat != b.flat || a.pinned != b.pinned || a.pinnedWS != b.pinnedWS ||
		a.manual != b.manual || a.place != b.place || a.hidden != b.hidden ||
		a.staleCount != b.staleCount || a.staleShown != b.staleShown {
		return false
	}
	if !slices.Equal(a.manualKeys, b.manualKeys) {
		return false
	}
	switch a.kind {
	case sbSession:
		return sameSummary(a.session, b.session)
	case sbWorkspaceHeader:
		return a.group.Key == b.group.Key && a.group.Label == b.group.Label &&
			a.group.Path == b.group.Path && len(a.group.Sessions) == len(b.group.Sessions)
	case sbSectionHeader:
		return len(a.busyList) == len(b.busyList)
	}
	return true
}

func sameSummary(a, b sessions.Summary) bool {
	if a.SessionID != b.SessionID || a.Title != b.Title || a.Cwd != b.Cwd ||
		a.UpdatedAt != b.UpdatedAt || a.ArchivedAt != b.ArchivedAt ||
		a.CallingSessionID != b.CallingSessionID || a.ParentID != b.ParentID {
		return false
	}
	if (a.MessagesCount == nil) != (b.MessagesCount == nil) {
		return false
	}
	if a.MessagesCount != nil && *a.MessagesCount != *b.MessagesCount {
		return false
	}
	if (a.Worktree == nil) != (b.Worktree == nil) {
		return false
	}
	if a.Worktree != nil && *a.Worktree != *b.Worktree {
		return false
	}
	return true
}

func (a *App) reconcileSidebarSlots(items []sidebarItem) []*sidebarSlot {
	a.sidebar.init()
	out := make([]*sidebarSlot, len(items))
	next := make(map[string]*sidebarSlot, len(items))
	for i, it := range items {
		slot := a.sidebar.slots[it.key]
		if slot == nil || slot.kind != it.kind {
			slot = &sidebarSlot{
				key:  it.key,
				kind: it.kind,
				data: ui.NewSignalFunc(it, sameSidebarItem),
			}
		} else {
			slot.data.Set(it)
		}
		out[i] = slot
		next[it.key] = slot
	}
	a.sidebar.slots = next
	return out
}

func (a *App) firstSeen() map[string]float64 {
	if a.prefsRevSig != nil {
		_ = a.prefsRevSig.Get()
	}
	raw, _ := a.prefs.Get(prefs.SessionsFirstSeen.Key)
	if a.sidebar.firstSeenMap == nil || a.sidebar.firstSeenRaw != raw {
		a.sidebar.firstSeenRaw = raw
		a.sidebar.firstSeenMap = prefs.SessionsFirstSeen.Get(a.prefs)
	}
	return a.sidebar.firstSeenMap
}

func (a *App) noteFirstSeen(listed []sessions.Summary) {
	if len(listed) == 0 {
		return
	}
	seen := a.firstSeen()
	if next := sessions.NoteFirstSeen(seen, listed, float64(a.cfg.Now().UnixMilli())); next != nil {
		prefs.SessionsFirstSeen.Set(a.prefs, next)
		if a.prefsRevSig != nil {
			a.syncPrefs()
		}
	}
}

func (a *App) liveAutomationRuns() []sessions.Summary {
	listed := a.allListed()
	busy := a.currentActivity()
	var live []sessions.Summary
	for _, x := range listed {
		if x.CallingSessionID != "" || busy[x.SessionID] == "" {
			continue
		}
		if id, _ := sessions.AutomationRun(x.Tags); id != "" && x.ArchivedAt == "" {
			live = append(live, x)
		}
	}
	slices.SortStableFunc(live, func(x, y sessions.Summary) int {
		return cmp.Or(cmp.Compare(y.UpdatedAt, x.UpdatedAt), cmp.Compare(x.SessionID, y.SessionID))
	})
	return live
}

// unreadAutomationRuns are the Automation runs that finished with a result
// nobody has seen: listed, not a subagent, not archived, not working, and
// unread in the Session Times.
func (a *App) unreadAutomationRuns() []sessions.Summary {
	listed := a.allListed()
	unread := a.unreadSessions()
	busy := a.currentActivity()
	var runs []sessions.Summary
	for _, x := range listed {
		if x.CallingSessionID != "" || x.ArchivedAt != "" || busy[x.SessionID] != "" || !unread[x.SessionID] {
			continue
		}
		if id, _ := sessions.AutomationRun(x.Tags); id != "" {
			runs = append(runs, x)
		}
	}
	slices.SortStableFunc(runs, func(x, y sessions.Summary) int {
		return cmp.Or(cmp.Compare(y.UpdatedAt, x.UpdatedAt), cmp.Compare(x.SessionID, y.SessionID))
	})
	return runs
}

// automationHasUnreadRun says whether the Automation id has an unread run.
func (a *App) automationHasUnreadRun(id string) bool {
	for _, run := range a.unreadAutomationRuns() {
		if aid, _ := sessions.AutomationRun(run.Tags); aid == id {
			return true
		}
	}
	return false
}

// automationRunID is a run Session's run id from its Automation tag, "" when
// it has none.
func automationRunID(tags []sessions.Tag) string {
	for _, t := range tags {
		if t.Name == sessions.AutomationTag && t.Metadata["type"] == "run" || t.Name == sessions.DroiAutomationTag {
			return t.Metadata["runId"]
		}
	}
	return ""
}

func automationRunMatches(r gateway.AutomationRun, sessionID, runID string) bool {
	return r.SessionID != "" && r.SessionID == sessionID || runID != "" && r.RunID == runID
}

// finishedAutomationStatus is a run status in words, "" for one that is not
// finished or not known.
func finishedAutomationStatus(status string) string {
	if status == "" {
		return ""
	}
	switch automations.RunLabel(status) {
	case "Succeeded":
		return "Succeeded"
	case "Failed":
		return "Failed"
	case "Interrupted":
		return "Interrupted"
	}
	return ""
}

func automationRunStatusIn(list []gateway.Automation, runs []gateway.AutomationRun, aid, sessionID, runID string) string {
	for _, r := range runs {
		if automationRunMatches(r, sessionID, runID) {
			if status := finishedAutomationStatus(r.Status); status != "" {
				return status
			}
		}
	}
	for i := range list {
		e := list[i]
		if e.ID != aid || e.LastRun == nil || !automationRunMatches(*e.LastRun, sessionID, runID) {
			continue
		}
		if status := finishedAutomationStatus(e.LastRun.Status); status != "" {
			return status
		}
	}
	return ""
}

// automationRunStatus is the finished status of an Automation run Session
// from the read runs first and the Automation's LastRun second. Reactive.
func (a *App) automationRunStatus(sum sessions.Summary) string {
	aid, _ := sessions.AutomationRun(sum.Tags)
	if aid == "" {
		return ""
	}
	st := &a.automations
	st.init()
	return automationRunStatusIn(st.listSig.Get(), st.runsSig.Get()[aid], aid, sum.SessionID, automationRunID(sum.Tags))
}

// automationRunNeedsLoading names the Automation whose runs the sidebar
// should read to know sum's status: a listed Automation whose status neither
// its runs nor LastRun has. Reactive.
func (a *App) automationRunNeedsLoading(sum sessions.Summary) string {
	aid, _ := sessions.AutomationRun(sum.Tags)
	if aid == "" {
		return ""
	}
	st := &a.automations
	st.init()
	list := st.listSig.Get()
	if list == nil {
		return ""
	}
	if automationRunStatusIn(list, st.runsSig.Get()[aid], aid, sum.SessionID, automationRunID(sum.Tags)) != "" {
		return ""
	}
	for i := range list {
		if list[i].ID == aid {
			return aid
		}
	}
	return ""
}

func automationRunSession(sum sessions.Summary) bool {
	if sum.CallingSessionID != "" {
		return false
	}
	id, _ := sessions.AutomationRun(sum.Tags)
	return id != ""
}

// automationSidebarRuns are the Automation runs the sidebar's own section
// shows: live runs first, then unread finished runs, newest first, deduped.
func (a *App) automationSidebarRuns() (live, unread, all []sessions.Summary) {
	live = a.liveAutomationRuns()
	unread = a.unreadAutomationRuns()
	seen := make(map[string]bool, len(live)+len(unread))
	all = make([]sessions.Summary, 0, len(live)+len(unread))
	for _, list := range [][]sessions.Summary{live, unread} {
		for _, x := range list {
			if seen[x.SessionID] {
				continue
			}
			seen[x.SessionID] = true
			all = append(all, x)
		}
	}
	return live, unread, all
}

// automationRuns is the sidebar's Automation run lists, cached so an activity
// change outside the runs does not rebuild the sidebar items.
type automationRuns struct {
	live, unread, all []sessions.Summary
}

func (a *App) automationRunsSnapshot() automationRuns {
	live, unread, all := a.automationSidebarRuns()
	return automationRuns{live: live, unread: unread, all: all}
}

func sameAutomationRuns(a, b automationRuns) bool {
	return sameSummaryList(a.live, b.live) && sameSummaryList(a.unread, b.unread) && sameSummaryList(a.all, b.all)
}

func sameSummaryList(a, b []sessions.Summary) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !sameSummaryFull(a[i], b[i]) {
			return false
		}
	}
	return true
}

func sameSummaryFull(a, b sessions.Summary) bool {
	if !sameSummary(a, b) || a.RepoRoot != b.RepoRoot ||
		a.CallingToolUseID != b.CallingToolUseID || a.OrganizationID != b.OrganizationID {
		return false
	}
	if !slices.Equal(a.Artifacts, b.Artifacts) || len(a.Tags) != len(b.Tags) {
		return false
	}
	for i := range a.Tags {
		if a.Tags[i].Name != b.Tags[i].Name || !maps.Equal(a.Tags[i].Metadata, b.Tags[i].Metadata) {
			return false
		}
	}
	return true
}

func (a *App) liftedActivity() map[string]activity.Activity {
	base := a.currentActivity()
	out := maps.Clone(base)
	if out == nil {
		out = map[string]activity.Activity{}
	}
	a.liftOrchestrators(out)
	return out
}

func (a *App) sortOrder(busy map[string]activity.Activity, held map[string]sessions.Key) sessions.Order {
	if a.prefsRevSig != nil {
		_ = a.prefsRevSig.Get()
	}
	o := sessions.DefaultOrder
	if w := prefs.WorkspaceSort.Get(a.prefs); w != "" {
		o.Workspaces = sessions.WorkspaceSort(w)
	}
	if ss := prefs.SessionSort.Get(a.prefs); ss != "" {
		o.Sessions = sessions.SessionSort(ss)
	}
	o.Manual = a.manualWorkspaces().Get(a.prefs)
	o.FirstSeen = a.firstSeen()
	if a.timesMemo != nil {
		o.Times, _ = a.sessionTimes()
	}
	if a.unreadMemo != nil {
		o.Unread = a.unreadSessions()
	}
	o.Held = held
	if len(busy) > 0 {
		o.Busy = make(map[string]bool, len(busy))
		for id, doing := range busy {
			o.Busy[id] = doing != ""
		}
	}
	return o
}

// sameOrder reports whether two Orders place the sidebar's Sessions alike.
func sameOrder(a, b sessions.Order) bool {
	return a.Workspaces == b.Workspaces && a.Sessions == b.Sessions &&
		slices.Equal(a.Manual, b.Manual) &&
		maps.Equal(a.FirstSeen, b.FirstSeen) &&
		maps.Equal(a.Times, b.Times) &&
		maps.Equal(a.Busy, b.Busy) &&
		maps.Equal(a.Unread, b.Unread) &&
		maps.Equal(a.Held, b.Held)
}

func (a *App) pins() sessions.Pins {
	_ = a.prefsRevSig.Get()
	return sessions.Pins{
		Workspaces: set(a.pinnedWorkspaces().Get(a.prefs)),
		Sessions:   set(prefs.PinnedSessions.Get(a.prefs)),
	}
}

// mainListed is the listed Sessions the sidebar's workspace and time views
// show: the main Sessions, not Automation runs or Workstream Sessions, with
// continuations folded into the newest of their chain.
func mainListed(listed []sessions.Summary) []sessions.Summary {
	return sessions.FoldContinued(sessions.WithoutAutomationRuns(sessions.WithoutWorkstreamSessions(sessions.MainSessions(listed))))
}

func (a *App) workspaceGroups(main []sessions.Summary, pins sessions.Pins, order sessions.Order) []sessions.Group {
	return sessions.GroupByWorkspace(main, pins, order, true)
}

func (a *App) timeGroups(main []sessions.Summary, pins sessions.Pins, order sessions.Order, now time.Time) []sessions.Group {
	return sessions.GroupByTime(main, pins, order, now)
}

// recentWorkspaces returns the recently used workspaces for the New session picker.
func (a *App) recentWorkspaces(listed []sessions.Summary) []sessions.RecentWorkspace {
	times, _ := a.sessionTimes()
	return sessions.RecentWorkspaces(listed, times)
}

// computeSubagentsRunning backs App.subagentsRunningMemo.
func (a *App) computeSubagentsRunning() map[string]int {
	listed := a.allListed()
	busy := a.currentActivity()
	_ = a.storeMetaRevSig.Get()
	runs := map[string]subagents.Run{}
	for _, x := range listed {
		if x.CallingSessionID == "" {
			continue
		}
		run, ok := a.subagentRun(x.SessionID)
		if !ok && busy[x.SessionID] != "" {
			run, ok = subagents.Run{Status: subagents.Running}, true
		}
		if ok && subagents.IsRunning(run.Status) {
			runs[x.SessionID] = run
		}
	}
	return subagents.RunningCounts(listed, runs)
}

// numberedSessions computes up to 9 visible Session IDs in sidebar display order
// for ⌘1…⌘9 shortcuts.
func (a *App) numberedSessions() []string {
	a.sidebar.init()
	listed := a.allListed()
	if len(listed) == 0 {
		return nil
	}
	busy := a.liftedActivity()
	pins := a.pins()
	order := a.sortOrder(busy, a.sidebar.heldSig.Get())
	main := mainListed(listed)
	revealed := a.sidebar.revealedSig.Get()
	now := a.cfg.Now()
	selected := ""
	if r := a.routeSig.Get(); r.Name == "session" {
		selected = r.SessionID
	}
	var out []string
	add := func(id string) bool {
		out = append(out, id)
		return len(out) >= 9
	}
	// 1. Automation runs: live runs, then unread finished runs
	if _, _, runs := a.automationSidebarRuns(); len(runs) > 0 && !a.foldedWorkspaces().Has(a.prefs, liveRunsSectionKey) {
		for _, x := range runs {
			if add(x.SessionID) {
				return out
			}
		}
	}
	// 2. Workstreams
	if prefs.ShowWorkstreams.Get(a.prefs) && !a.foldedWorkspaces().Has(a.prefs, workstreamsSectionKey) {
		times, _ := a.sessionTimes()
		leads := append([]sessions.Summary(nil), a.liveOrchestrators(listed)...)
		slices.SortStableFunc(leads, func(x, y sessions.Summary) int {
			return cmp.Compare(sessions.UsedAt(y, times), sessions.UsedAt(x, times))
		})
		for _, x := range leads {
			if add(x.SessionID) {
				return out
			}
		}
	}
	byTime := sessions.View(prefs.SessionView.Get(a.prefs)) == sessions.ViewTime
	if byTime {
		for _, g := range a.timeGroups(main, pins, order, now) {
			if a.foldedWorkspaces().Has(a.prefs, g.Key) {
				continue
			}
			rows := g.Sessions
			if g.Key == sessions.EarlierGroupKey {
				shown := min(len(rows), sessions.OlderBatch+revealed[g.Key])
				rows = rows[:shown]
			}
			for _, x := range rows {
				if add(x.SessionID) {
					return out
				}
			}
		}
		return out
	}
	groups := a.workspaceGroups(main, pins, order)
	var recents, loose *sessions.Group
	var pinned, rest []sessions.Group
	for i := range groups {
		g := &groups[i]
		switch {
		case g.Scratch:
			recents = g
		case g.Key == sessions.PinnedSessionsGroupKey:
			loose = g
		case pins.Workspaces[g.Key]:
			pinned = append(pinned, *g)
		default:
			rest = append(rest, *g)
		}
	}
	addGroup := func(g sessions.Group) bool {
		if g.Key != sessions.PinnedSessionsGroupKey && a.foldedWorkspaces().Has(a.prefs, g.Key) {
			return false
		}
		visible, _ := sessions.VisibleSessions(g.Sessions, revealed[g.Key], now.UnixMilli(), pins.Sessions, order)
		for _, x := range visible {
			if add(x.SessionID) {
				return true
			}
		}
		return false
	}
	if loose != nil || len(pinned) > 0 {
		if !a.foldedWorkspaces().Has(a.prefs, pinnedSectionKey) {
			if loose != nil && addGroup(*loose) {
				return out
			}
			for _, g := range pinned {
				if addGroup(g) {
					return out
				}
			}
		}
	}
	active, stale := sessions.SplitStale(rest, now.UnixMilli(), selected, order)
	showWorkspaces := !(len(rest) > 0 && (loose != nil || len(pinned) > 0 || recents != nil)) || !a.foldedWorkspaces().Has(a.prefs, workspacesSectionKey)
	if showWorkspaces {
		for _, g := range active {
			if addGroup(g) {
				return out
			}
		}
		if a.sidebar.staleShownSig.Get() {
			for _, g := range stale {
				if addGroup(g) {
					return out
				}
			}
		}
	}
	if recents != nil {
		addGroup(*recents)
	}
	return out
}

// sessionShortcutIndex returns 1..9 if id is among the first 9 visible sidebar
// sessions (for ⌘1…⌘9), or 0 otherwise.
func (a *App) sessionShortcutIndex(id string) int {
	a.sidebar.init()
	return a.sidebar.shortcutIndexSig.Get()[id]
}

// sidebarView is the web Client's SessionSidebar.
func (a *App) sidebarView() {
	a.sidebar.init()
	k, t := a.kit, a.kit.T

	// Persist first-seen timestamps outside render/memos whenever new sessions arrive.
	ui.WatchFunc(func() []sessions.Summary {
		_ = a.firstSeen()
		return a.allListed()
	}, func(listed, _ []sessions.Summary) {
		a.noteFirstSeen(listed)
	}, nil)

	// The outermost sidebar reads the status of unread Automation runs even
	// before the Automations page was opened; load what is missing from its
	// Watch apply, never from a memo or during render.
	a.automations.init()
	a.workstreams.ensure()
	ui.WatchFunc(func() []string {
		unread := a.unreadAutomationRuns()
		if len(unread) == 0 {
			return nil
		}
		st := &a.automations
		list := st.listSig.Get()
		_ = st.runsSig.Get()
		if list == nil {
			return []string{""}
		}
		var need []string
		seen := map[string]bool{}
		for _, run := range unread {
			if aid := a.automationRunNeedsLoading(run); aid != "" && !seen[aid] {
				seen[aid] = true
				need = append(need, aid)
			}
		}
		slices.Sort(need)
		return need
	}, func(need, _ []string) {
		for _, aid := range need {
			if aid == "" {
				a.loadAutomations(false)
				continue
			}
			a.loadRuns(aid, false)
		}
	}, slices.Equal)

	dayKeyMemo := ui.NewMemo(func() string {
		return a.now().Format(time.DateOnly)
	})
	selectedMemo := ui.NewMemo(func() string {
		if r := a.routeSig.Get(); r.Name == "session" {
			return r.SessionID
		}
		return ""
	})
	selectedSel := ui.NewSelector(selectedMemo)
	renamingSel := ui.NewSelector(a.sidebar.renamingSig)

	liftedBusyMemo := ui.NewMemoFunc(a.liftedActivity, maps.Equal)
	pinsMemo := ui.NewMemoFunc(a.pins, nil)
	mainMemo := ui.NewMemoFunc(func() []sessions.Summary {
		return mainListed(a.allListed())
	}, nil)
	mainIDsMemo := ui.NewMemoFunc(func() map[string]bool {
		main := mainMemo.Get()
		ids := make(map[string]bool, len(main))
		for _, s := range main {
			ids[s.SessionID] = true
		}
		return ids
	}, nil)
	// Only Sessions in the main list can move or change rank in the sidebar's
	// workspace and time groups; activity elsewhere must not invalidate them.
	mainBusyMemo := ui.NewMemoFunc(func() map[string]activity.Activity {
		busy := liftedBusyMemo.Get()
		if len(busy) == 0 {
			return nil
		}
		ids := mainIDsMemo.Get()
		var out map[string]activity.Activity
		for id, doing := range busy {
			if doing == "" || !ids[id] {
				continue
			}
			if out == nil {
				out = make(map[string]activity.Activity, len(busy))
			}
			out[id] = doing
		}
		return out
	}, maps.Equal)
	orderMemo := ui.NewMemoFunc(func() sessions.Order {
		return a.sortOrder(mainBusyMemo.Get(), a.sidebar.heldSig.Get())
	}, sameOrder)
	runsMemo := ui.NewMemoFunc(a.automationRunsSnapshot, sameAutomationRuns)
	wsGroupsMemo := ui.NewMemoFunc(func() []sessions.Group {
		return a.workspaceGroups(mainMemo.Get(), pinsMemo.Get(), orderMemo.Get())
	}, nil)
	timeGroupsMemo := ui.NewMemoFunc(func() []sessions.Group {
		_ = dayKeyMemo.Get()
		return a.timeGroups(mainMemo.Get(), pinsMemo.Get(), orderMemo.Get(), a.cfg.Now())
	}, nil)
	// workstreamLeads is shared by the sidebar's shortcut numbering and the
	// Workstreams section so both list the same orchestrators.
	workstreamLeads := ui.NewMemoFunc(func() []sessions.Summary {
		return a.sortedByUse(a.liveOrchestrators(a.allListed()))
	}, nil)

	// Share the workspace order with paired phones whenever it changes.
	ui.WatchFunc(wsGroupsMemo.Get, func(groups, _ []sessions.Group) {
		if a.cfg.SessionList != nil && a.cfg.Computer == nil {
			a.cfg.SessionList.show(groups)
		}
	}, nil)

	// Flatten sidebar sections into a keyed slice for the virtualized ui.List.
	// Slot signals are reconciled in WatchFunc's apply callback (never inside a
	// Memo) so MyGo's OwnedWrites invariant stays strictly zero.
	slotsSig := ui.NewSignalFunc[[]*sidebarSlot](nil, nil)
	computeItems := func() sidebarModel {
		listErr := a.listErrSig.Get()
		listDone := a.listDoneSig.Get()
		pins := pinsMemo.Get()
		order := orderMemo.Get()
		revealed := a.sidebar.revealedSig.Get()
		staleShown := a.sidebar.staleShownSig.Get()
		selected := selectedMemo.Get()
		_ = a.prefsRevSig.Get()
		byTime := sessions.View(prefs.SessionView.Get(a.prefs)) == sessions.ViewTime

		var groups []sessions.Group
		if byTime {
			groups = timeGroupsMemo.Get()
		} else {
			groups = wsGroupsMemo.Get()
		}

		var items []sidebarItem
		var shortcutIDs []string
		addShortcut := func(id string) {
			if len(shortcutIDs) < 9 {
				shortcutIDs = append(shortcutIDs, id)
			}
		}
		if listErr != "" {
			items = append(items, sidebarItem{key: "err", kind: sbErr, label: listErr})
		}
		if !listDone && len(groups) == 0 {
			items = append(items, sidebarItem{key: "skeleton", kind: sbSkeleton})
		}
		if listDone && len(groups) == 0 && listErr == "" {
			items = append(items, sidebarItem{key: "empty", kind: sbEmpty})
		}

		// Automation runs: live working or waiting runs, then unread
		// finished runs that stay clickable until seen.
		if autoRuns := runsMemo.Get(); len(autoRuns.all) > 0 {
			open := !a.foldedWorkspaces().Has(a.prefs, liveRunsSectionKey)
			label := L("Running automations")
			if len(autoRuns.unread) > 0 {
				label = L("Automation runs")
			}
			items = append(items, sidebarItem{
				key: "hdr:" + liveRunsSectionKey, kind: sbSectionHeader,
				label: label, foldKey: liveRunsSectionKey, open: open, busyList: autoRuns.all,
			})
			if open {
				for _, x := range autoRuns.all {
					items = append(items, sidebarItem{
						key: "live:" + x.SessionID, kind: sbSession,
						session: x, flat: true,
					})
					addShortcut(x.SessionID)
				}
			}
		}

		// Workstreams section (mounted via workstream_sidebar.go)
		items = append(items, sidebarItem{key: "workstreams-block", kind: sbWorkstreams})
		if prefs.ShowWorkstreams.Get(a.prefs) && !a.foldedWorkspaces().Has(a.prefs, workstreamsSectionKey) {
			for _, x := range workstreamLeads.Get() {
				addShortcut(x.SessionID)
			}
		}

		if byTime {
			for _, g := range groups {
				open := !a.foldedWorkspaces().Has(a.prefs, g.Key)
				items = append(items, sidebarItem{
					key: "time-hdr:" + g.Key, kind: sbSectionHeader,
					label: g.Label, foldKey: g.Key, open: open, busyList: g.Sessions,
				})
				if !open {
					continue
				}
				rows, hidden := g.Sessions, 0
				if g.Key == sessions.EarlierGroupKey {
					shown := min(len(rows), sessions.OlderBatch+revealed[g.Key])
					rows, hidden = rows[:shown], len(rows)-shown
				}
				for _, x := range rows {
					items = append(items, sidebarItem{
						key: "session:" + x.SessionID, kind: sbSession,
						session: x, flat: true, pinned: pins.Sessions[x.SessionID], place: g.Places[x.SessionID],
					})
					addShortcut(x.SessionID)
				}
				if hidden > 0 {
					items = append(items, sidebarItem{
						key: "older:" + g.Key, kind: sbShowOlder,
						foldKey: g.Key, hidden: hidden, flat: true,
					})
				}
			}
			return sidebarModel{items: items, shortcuts: shortcutMap(shortcutIDs)}
		}

		// Workspace view
		var recents, loose *sessions.Group
		var pinned, rest []sessions.Group
		for i := range groups {
			g := &groups[i]
			switch {
			case g.Scratch:
				recents = g
			case g.Key == sessions.PinnedSessionsGroupKey:
				loose = g
			case pins.Workspaces[g.Key]:
				pinned = append(pinned, *g)
			default:
				rest = append(rest, *g)
			}
		}
		var manualKeys []string
		manual := order.Workspaces == sessions.SortManual
		if manual {
			for _, x := range groups {
				if !x.Scratch && x.Key != sessions.PinnedSessionsGroupKey {
					manualKeys = append(manualKeys, x.Key)
				}
			}
		}
		nowMs := a.cfg.Now().UnixMilli()
		appendWorkspace := func(g sessions.Group) {
			isLoose := g.Key == sessions.PinnedSessionsGroupKey
			flat := g.Scratch || isLoose
			open := isLoose || !a.foldedWorkspaces().Has(a.prefs, g.Key)
			switch {
			case isLoose:
			case g.Scratch:
				items = append(items, sidebarItem{
					key: "ws-hdr:" + g.Key, kind: sbSectionHeader,
					label: L("Recents"), tooltip: L("Sessions without a workspace"),
					foldKey: g.Key, open: open, isScratch: true, busyList: g.Sessions, group: g,
				})
			default:
				items = append(items, sidebarItem{
					key: "ws-hdr:" + g.Key, kind: sbWorkspaceHeader,
					label: g.Label, tooltip: g.Path, foldKey: g.Key, open: open,
					pinnedWS: pins.Workspaces[g.Key], manual: manual, manualKeys: manualKeys,
					group: g, busyList: g.Sessions,
				})
			}
			if !open {
				return
			}
			visible, hidden := sessions.VisibleSessions(g.Sessions, revealed[g.Key], nowMs, pins.Sessions, order)
			for _, x := range visible {
				items = append(items, sidebarItem{
					key: "session:" + x.SessionID, kind: sbSession,
					session: x, flat: flat, pinned: pins.Sessions[x.SessionID],
				})
				addShortcut(x.SessionID)
			}
			if hidden > 0 {
				items = append(items, sidebarItem{
					key: "older:" + g.Key, kind: sbShowOlder,
					foldKey: g.Key, hidden: hidden, flat: flat,
				})
			}
		}

		if loose != nil || len(pinned) > 0 {
			all := pinned
			if loose != nil {
				all = append([]sessions.Group{*loose}, pinned...)
			}
			open := !a.foldedWorkspaces().Has(a.prefs, pinnedSectionKey)
			var busyList []sessions.Summary
			if !open {
				for _, g := range all {
					busyList = append(busyList, g.Sessions...)
				}
			}
			items = append(items, sidebarItem{
				key: "hdr:" + pinnedSectionKey, kind: sbSectionHeader,
				label: L("Pinned"), foldKey: pinnedSectionKey, open: open, busyList: busyList,
			})
			if open {
				for _, g := range all {
					appendWorkspace(g)
				}
			}
		}

		active, stale := sessions.SplitStale(rest, nowMs, selected, order)
		appendRest := func() {
			for _, g := range active {
				appendWorkspace(g)
			}
			if len(stale) > 0 {
				items = append(items, sidebarItem{
					key: "stale-toggle", kind: sbStaleToggle,
					staleCount: len(stale), staleShown: staleShown,
				})
				if staleShown {
					for _, g := range stale {
						appendWorkspace(g)
					}
				}
			}
		}
		if len(rest) > 0 && (loose != nil || len(pinned) > 0 || recents != nil) {
			open := !a.foldedWorkspaces().Has(a.prefs, workspacesSectionKey)
			var busyList []sessions.Summary
			if !open {
				for _, g := range rest {
					busyList = append(busyList, g.Sessions...)
				}
			}
			items = append(items, sidebarItem{
				key: "hdr:" + workspacesSectionKey, kind: sbSectionHeader,
				label: L("Workspaces"), foldKey: workspacesSectionKey, open: open, busyList: busyList,
			})
			if open {
				appendRest()
			}
		} else {
			appendRest()
		}
		if recents != nil {
			appendWorkspace(*recents)
		}
		return sidebarModel{items: items, shortcuts: shortcutMap(shortcutIDs)}
	}
	ui.WatchFunc(computeItems, func(m, _ sidebarModel) {
		slotsSig.Set(a.reconcileSidebarSlots(m.items))
		a.sidebar.shortcutIndexSig.Set(m.shortcuts)
	}, nil)

	ui.Column().Role(ui.RoleGroup).Label(L("Sessions")).Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(t.Sidebar),
		s.TextColor(t.SidebarForeground),
	).Children(func() {
		if a.cfg.Phone {
			ui.Box().Style(s.Height(k.Px(8)), s.NoShrink(true))
		} else {
			ui.Box().DragWindow().Style(s.Height(44), s.NoShrink(true))
		}
		a.sidebarHeader()
		ui.Column().Style(
			s.Gap(k.Px(2)),
			s.Padding(k.Px(8), k.Px(8), k.Px(12), k.Px(8)),
			s.NoShrink(true),
		).Children(func() {
			a.sidebarRow("plus", L("New session"), nil, nil, func() {
				a.Run(CmdNewSession)
			}).Tooltip(withShortcut(L("New session"), CmdNewSession))

			automationBusy := func() (activity.Busy, bool) {
				return activity.CountBusy(a.liveAutomationRuns(), liftedBusyMemo.Get(), a.subagentsRunning())
			}
			a.sidebarRow("clock", L("Automations"),
				func() bool { return a.routeSig.Get().Name == "automations" },
				func() {
					k := a.kit
					ui.Row().Style(
						s.Gap(k.Px(6)), s.MarginLeft(s.AutoMargin), s.Align(s.Center),
					).Children(func() {
						a.automationUnreadMark()
						a.busyMarkWith(automationBusy, false)
					})
				},
				func() { a.Go(Route{Name: "automations"}) },
			).Description(func() string {
				busy, isBusy := automationBusy()
				return automationNavDescription(len(a.unreadAutomationRuns()), busy, isBusy)
			})

			a.sidebarRow("shield-check", L("Readiness"),
				func() bool { return a.routeSig.Get().Name == "readiness" },
				nil,
				func() { a.Go(Route{Name: "readiness"}) },
			)

			for _, p := range a.cfg.Pages {
				page := p
				label := l10n.T(page.Label)
				a.sidebarRow(page.Icon, label,
					func() bool {
						r := a.routeSig.Get()
						return r.Name == "page" && r.Page == page.ID
					},
					nil,
					func() { a.Go(Route{Name: "page", Page: page.ID}) },
				).Key("page:" + page.ID)
			}

			ui.Row().Style(s.Gap(k.Px(4)), s.Align(s.Center)).Children(func() {
				a.searchBox()
				a.sortMenu(wsGroupsMemo.Get)
			})
		})

		searching := func() bool { return strings.TrimSpace(a.sidebar.querySig.Get()) != "" }
		ui.Show(searching, func() {
			ui.ScrollView().Style(
				s.Grow(1),
				s.MinHeight(0),
				s.Padding(0, k.Px(8), k.Px(8), k.Px(8)),
			).Children(func() {
				a.searchResults(selectedSel, wsGroupsMemo.Get, orderMemo.Get, liftedBusyMemo.Get)
			})
		}, func() {
			ui.List(slotsSig, func(sl *sidebarSlot) string { return sl.key }, func(sl *sidebarSlot, _ ui.ListRow) {
				a.renderSidebarSlot(sl, selectedSel, renamingSel, liftedBusyMemo.Get, workstreamLeads)
			}).
				EstimatedRowHeight(k.Px(44)).
				Overscan(6).
				OnHover(func(in bool) {
					if in && a.sidebar.heldSig.Peek() == nil {
						ord := orderMemo.Peek()
						a.sidebar.heldSig.Set(ord.HoldKeys(a.listedNow()))
					} else if !in && a.sidebar.heldSig.Peek() != nil {
						a.sidebar.heldSig.Set(nil)
					}
				}).
				Style(
					s.Grow(1),
					s.MinHeight(0),
					s.Padding(0, k.Px(8), k.Px(8), k.Px(8)),
				)
		})

		ui.Row().Style(
			s.Padding(k.Px(6), k.Px(8)),
			s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(t.SidebarBorder),
			s.NoShrink(true),
			s.Align(s.Center),
		).Children(func() {
			a.sidebarRow("settings", L("Settings"), nil, nil, func() {
				a.Run(CmdSettings)
			}).Tooltip(withShortcut(L("Settings"), CmdSettings)).Style(s.Grow(1))
			a.keyPoolRing()
		})
	})
}

func (a *App) renderSidebarSlot(
	sl *sidebarSlot,
	selectedSel *ui.Selector[string],
	renamingSel *ui.Selector[string],
	liftedBusy func() map[string]activity.Activity,
	workstreamLeads *ui.Memo[[]sessions.Summary],
) {
	k, t := a.kit, a.kit.T
	switch sl.kind {
	case sbErr:
		kit.TextOf(k, func() string { return sl.data.Get().label }, 12, 16).Style(
			s.TextColor(t.DestructiveForeground),
			s.Padding(k.Px(4), k.Px(8)),
		)
	case sbSkeleton:
		a.skeleton()
	case sbEmpty:
		k.Text(L("No sessions yet."), 12, 16).Style(
			s.TextColor(t.MutedForeground),
			s.Padding(k.Px(4), k.Px(8)),
		)
	case sbWorkstreams:
		a.workstreamsSection(workstreamLeads)
	case sbSectionHeader:
		a.renderSectionHeaderSlot(sl, liftedBusy)
	case sbWorkspaceHeader:
		a.renderWorkspaceHeaderSlot(sl, liftedBusy)
	case sbSession:
		a.renderSessionSlot(sl, selectedSel, renamingSel)
	case sbShowOlder:
		a.renderShowOlderSlot(sl)
	case sbStaleToggle:
		a.renderStaleToggleSlot(sl)
	}
}

func (a *App) renderSectionHeaderSlot(sl *sidebarSlot, liftedBusy func() map[string]activity.Activity) {
	k, t := a.kit, a.kit.T
	open := func() bool { return sl.data.Get().open }
	label := func() string { return sl.data.Get().label }
	toggle := func() {
		it := sl.data.Peek()
		a.foldedWorkspaces().Toggle(a.prefs, it.foldKey)
		a.syncPrefs()
	}
	isScratch := sl.data.Peek().isScratch
	row := ui.Row().Group().Style(
		s.Height(k.Px(28)),
		s.MarginTop(k.Px(4)),
		s.Radius(k.Px(10)),
		s.Align(s.Center),
		s.Hover(s.Background(t.SidebarAccent.Alpha(0.6))),
	)
	if isScratch {
		row.ContextMenu(func(m *ui.Menu) {
			m.Item(L("New session here")).OnClick(func() {
				a.Go(Route{Name: "new", Scratch: true})
			})
		})
	}
	row.Children(func() {
		b := ui.ButtonBase().Expanded(open).OnClick(toggle).BaseStyle(
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Grow(1),
			s.Height(s.Fill),
			s.PaddingX(k.Px(8)),
			s.Gap(k.Px(4)),
			s.Radius(k.Px(10)),
			s.Cursor(s.CursorPointer),
			s.TextColor(t.MutedForeground),
			s.GroupHover(s.TextColor(t.Foreground)),
		)
		if tip := sl.data.Peek().tooltip; tip != "" {
			b.Tooltip(tip)
		}
		b.Children(func() {
			kit.TextOf(k, label, 11, 16.5).Style(s.FontWeight(s.Medium), s.SingleLine(true))
			k.Icon("chevron-right", 12, s.Color{}).Style(
				s.Opacity(0),
				s.GroupHover(s.Opacity(1)),
				s.Rotate(func() float32 {
					if open() {
						return 90
					}
					return 0
				}),
			)
			ui.Show(func() bool { return !open() }, func() {
				a.busyMark(func() (activity.Busy, bool) {
					return activity.CountBusy(sl.data.Get().busyList, liftedBusy(), a.subagentsRunning())
				})
			})
		})
		if isScratch {
			a.newInWorkspaceButton(func() string { return L("Recents") }, func() {
				a.Go(Route{Name: "new", Scratch: true})
			})
		}
	})
}

func (a *App) newInWorkspaceButton(name func() string, onClick func()) {
	k, t := a.kit, a.kit.T
	tip := func() string { return L("New session in %s", name()) }
	b := ui.ButtonBase().Label(tip).Tooltip(tip).OnClick(onClick).BaseStyle(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Width(k.Px(24)),
		s.Height(k.Px(24)),
		s.Radius(k.Px(8)),
		s.MarginRight(k.Px(4)),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		s.TextColor(t.MutedForeground),
		s.Opacity(0),
		s.GroupHover(s.Opacity(1)),
		s.Focused(s.Opacity(1)),
		s.Hover(s.Background(t.SidebarAccent), s.TextColor(t.Foreground)),
	)
	b.Children(func() { k.Icon("square-pen", 14, s.Color{}) })
}

func (a *App) renderWorkspaceHeaderSlot(sl *sidebarSlot, liftedBusy func() map[string]activity.Activity) {
	k, t := a.kit, a.kit.T
	open := func() bool { return sl.data.Get().open }
	label := func() string { return sl.data.Get().label }
	tip := func() string { return sl.data.Get().tooltip }
	newHere := func() {
		a.Go(Route{Name: "new", Workspace: sl.data.Peek().group.Path})
	}
	toggle := func() {
		a.foldedWorkspaces().Toggle(a.prefs, sl.data.Peek().foldKey)
		a.syncPrefs()
	}
	hoveredSig := ui.NewSignal(false)
	h := ui.Row().Group().Role(ui.RoleHeading).
		OnHover(func(in bool) { hoveredSig.Set(in) }).
		ContextMenu(func(m *ui.Menu) {
			it := sl.data.Peek()
			if it.manual {
				at := indexOf(it.manualKeys, it.group.Key)
				if at >= 0 && len(it.manualKeys) > 1 {
					m.Item(L("Move up")).Disabled(at == 0).OnClick(func() {
						a.manualWorkspaces().Set(a.prefs, sessions.MoveWorkspace(it.manualKeys, it.group.Key, it.manualKeys[at-1], false))
						a.syncPrefs()
					})
					m.Item(L("Move down")).Disabled(at == len(it.manualKeys)-1).OnClick(func() {
						a.manualWorkspaces().Set(a.prefs, sessions.MoveWorkspace(it.manualKeys, it.group.Key, it.manualKeys[at+1], true))
						a.syncPrefs()
					})
					m.Separator()
				}
			}
			pinLbl := L("Pin workspace")
			if it.pinnedWS {
				pinLbl = L("Unpin workspace")
			}
			m.Item(pinLbl).OnClick(func() {
				a.pinnedWorkspaces().Toggle(a.prefs, it.group.Key)
				a.syncPrefs()
			})
			m.Item(L("New session here")).OnClick(newHere)
		}).
		Style(
			s.Height(k.Px(k.Dense(28, 32))),
			s.MarginTop(k.Px(6)),
			s.Radius(k.Px(8)),
			s.Align(s.Center),
			s.Hover(s.Background(t.SidebarAccent)),
		)
	h.Children(func() {
		b := ui.ButtonBase().Expanded(open).Tooltip(tip).OnClick(toggle).BaseStyle(
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Grow(1),
			s.MinWidth(0),
			s.Height(s.Fill),
			s.PaddingX(k.Px(8)),
			s.Gap(k.Px(8)),
			s.Radius(k.Px(8)),
			s.Cursor(s.CursorPointer),
		)
		b.Children(func() {
			ui.Box().Style(
				s.Width(k.Px(16)),
				s.Height(k.Px(16)),
				s.NoShrink(true),
				s.Align(s.Center),
				s.Justify(s.Center),
			).Children(func() {
				ui.Show(hoveredSig, func() {
					k.Icon("chevron-right", 14, t.MutedForeground).Style(
						s.Rotate(func() float32 {
							if open() {
								return 90
							}
							return 0
						}),
					)
				}, func() {
					k.DynamicIcon(func() string {
						if open() {
							return "folder-open"
						}
						return "folder"
					}, 14, t.MutedForeground)
				})
			})
			kit.TextOf(k, label, k.Dense(12, 13), k.Dense(18, 19.5)).Style(
				s.FontWeight(s.Medium),
				s.TextColor(t.SidebarForeground),
				s.SingleLine(true),
				s.Shrink(1),
			)
			ui.Show(func() bool { return !open() }, func() {
				a.busyMark(func() (activity.Busy, bool) {
					return activity.CountBusy(sl.data.Get().busyList, liftedBusy(), a.subagentsRunning())
				})
			})
		})
		a.newInWorkspaceButton(label, newHere)
	})
}

func (a *App) renderShowOlderSlot(sl *sidebarSlot) {
	k, t := a.kit, a.kit.T
	flat := sl.data.Peek().flat
	b := ui.ButtonBase().OnClick(func() {
		key := sl.data.Peek().foldKey
		next := maps.Clone(a.sidebar.revealedSig.Peek())
		if next == nil {
			next = map[string]int{}
		}
		next[key] += sessions.OlderBatch
		a.sidebar.revealedSig.Set(next)
	}).BaseStyle(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Justify(s.Start),
		s.Height(k.Px(28)),
		s.Radius(k.Px(10)),
		s.Padding(0, k.Px(8), 0, k.Px(indent(flat))),
		s.Cursor(s.CursorPointer),
		s.TextColor(t.MutedForeground),
		s.Hover(s.Background(t.SidebarAccent.Alpha(0.6)), s.TextColor(t.Foreground)),
	)
	b.Children(func() {
		kit.TextOf(k, func() string { return L("Show %d older", sl.data.Get().hidden) }, 11, 16.5)
	})
}

func (a *App) renderStaleToggleSlot(sl *sidebarSlot) {
	k, t := a.kit, a.kit.T
	label := func() string {
		it := sl.data.Get()
		if it.staleShown {
			return L("Hide older workspaces")
		}
		if it.staleCount == 1 {
			return L("Show 1 older workspace")
		}
		return L("Show %d older workspaces", it.staleCount)
	}
	b := ui.ButtonBase().Label(label).
		Expanded(func() bool { return sl.data.Get().staleShown }).
		Tooltip(L("Workspaces with no session in the last 30 days")).
		OnClick(func() { a.sidebar.staleShownSig.Set(!a.sidebar.staleShownSig.Peek()) }).
		BaseStyle(
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Height(k.Px(28)),
			s.PaddingX(k.Px(8)),
			s.Gap(k.Px(6)),
			s.Radius(k.Px(8)),
			s.Cursor(s.CursorPointer),
			s.TextColor(t.MutedForeground),
			s.Hover(s.Background(t.SidebarAccent.Alpha(0.6)), s.TextColor(t.Foreground)),
		)
	b.Children(func() {
		k.DynamicIcon(func() string {
			if sl.data.Get().staleShown {
				return "chevron-up"
			}
			return "chevron-down"
		}, 14, s.Color{})
		kit.TextOf(k, label, 12, 16)
	})
}

func (a *App) renderSessionSlot(
	sl *sidebarSlot,
	selectedSel *ui.Selector[string],
	renamingSel *ui.Selector[string],
) {
	id := sl.data.Peek().session.SessionID
	ui.Show(func() bool { return renamingSel.Is(id) }, func() {
		a.renameField(sl.data.Peek().session, sl.data.Peek().flat)
	}, func() {
		a.sessionRowElement(sl.data, selectedSel)
	})
}

func (a *App) sessionRowElement(itemSig *ui.Signal[sidebarItem], selectedSel *ui.Selector[string]) {
	k, t := a.kit, a.kit.T
	c := ui.Current()
	id := itemSig.Peek().session.SessionID
	selected := func() bool { return selectedSel.Is(id) }
	titleFn := func() string { return itemSig.Get().session.Title }
	elsewhereAcc := func() (acc struct {
		ok   bool
		name string
	}) {
		if info, ok := a.elsewhereAccount(id); ok {
			return struct {
				ok   bool
				name string
			}{ok: true, name: accountWho(info)}
		}
		return
	}

	b := ui.ButtonBase().Key(id).Label(titleFn).Tooltip(titleFn).AccessSelected(selected).
		OnClick(func() { a.Go(Route{Name: "session", SessionID: id}) }).
		ContextMenu(func(m *ui.Menu) {
			sum := itemSig.Peek().session
			if info, ok := a.elsewhereAccount(id); ok {
				// The Daemon runs as another account and cannot act on it.
				m.Item(L("Switch to %s", accountWho(info))).OnClick(func() {
					a.askSwitchFor(id)
				})
				m.Separator()
				m.Item(L("Copy session ID")).OnClick(func() {
					c.WriteClipboard(id)
				})
				return
			}
			pinned := itemSig.Peek().pinned
			m.Item(L("Rename")).OnClick(func() {
				a.sidebar.renameSig.Set(sum.Title)
				a.sidebar.renamingSig.Set(id)
			})
			pinLbl := L("Pin")
			if pinned {
				pinLbl = L("Unpin")
			}
			m.Item(pinLbl).OnClick(func() {
				prefs.PinnedSessions.Toggle(a.prefs, id)
				a.syncPrefs()
			})
			m.Separator()
			m.Item(L("Copy session ID")).OnClick(func() {
				c.WriteClipboard(id)
			})
			m.Item(L("Copy session details")).OnClick(func() {
				a.copySessionDetails(sum)
			})
			m.Separator()
			archLbl := L("Archive")
			if sum.ArchivedAt != "" {
				archLbl = L("Unarchive")
			}
			m.Item(archLbl).OnClick(func() {
				if sum.ArchivedAt == "" && sum.Worktree.Ephemeral() {
					a.askArchive(sum)
				} else {
					go a.toggleArchive(sum)
				}
			})
		}).
		BaseStyle(
			s.Direction(s.Vertical),
			s.Align(s.Stretch),
			s.Justify(s.Start),
			s.Gap(k.Px(2)),
			s.Padding(k.Px(6), k.Px(8), k.Px(6), k.Px(indent(itemSig.Peek().flat))),
			s.Radius(k.Px(6)),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(t.SidebarAccent.Alpha(0.5))),
		).
		Style(s.When(selected, s.Background(t.SidebarAccent)))

	b.Children(func() {
		unread := func() bool { return a.unreadSessions()[id] }
		ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
			kit.TextOf(k, titleFn, k.Dense(12, 13), k.Dense(18, 19.5)).Style(
				s.TextColor(func() s.Color {
					if elsewhereAcc().ok {
						return t.MutedForeground
					}
					return t.Foreground
				}),
				s.SingleLine(true),
				s.Grow(1),
				s.Shrink(1),
				s.When(unread, s.FontWeight(s.Medium)),
			)
			ui.Show(func() bool { return elsewhereAcc().ok }, func() {
				if info, ok := a.elsewhereAccount(id); ok {
					a.elsewhereMark(info)
				}
			})
			ui.Show(unread, func() {
				kit.Dot(k.Px(6), t.Info).Role(ui.RoleImage).Label(L("Unread")).Style(s.NoShrink(true))
			})
			ui.Show(func() bool { return itemSig.Get().pinned }, func() {
				k.Icon("pin", 12, t.Foreground).Label(L("Pinned")).Style(s.Opacity(0.7))
			})
			ui.Show(func() bool { return itemSig.Get().session.ArchivedAt != "" }, func() {
				k.Icon("archive", 12, t.Foreground).Label(L("Archived")).Style(s.Opacity(0.7))
			})
		})

		ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
			ui.Show(func() bool {
				_ = a.sidebar.draftsRevSig.Get()
				return !selected() && a.drafts.Has(id)
			}, func() {
				ui.Row().Role(ui.RoleStatus).Label(L("Draft")).Style(s.Gap(k.Px(4)), s.NoShrink(true), s.Align(s.Center)).Children(func() {
					k.Icon("pencil", 12, t.Foreground)
					k.Text(L("Draft"), 11, 16.5).Style(s.FontWeight(s.Medium), s.TextColor(t.Foreground), s.SingleLine(true))
				})
			})

			type statusDesc struct {
				kind  string
				label string
				extra string
				ephem bool
			}
			ui.DynamicOn(func() statusDesc {
				it := itemSig.Get()
				sum := it.session
				doing := a.currentActivity()[id]
				lifted, waiting, isLifted := a.liftedStatus(id)
				switch {
				case isLifted && waiting:
					return statusDesc{kind: "warn", label: lifted}
				case isLifted:
					return statusDesc{kind: "spin", label: lifted}
				case doing == activity.NeedsInput:
					return statusDesc{kind: "warn", label: L("Needs input")}
				case doing == activity.Compacting:
					return statusDesc{kind: "spin", label: L("Compacting")}
				case a.subagentsRunning()[id] > 0:
					return statusDesc{kind: "spin", label: countL(a.subagentsRunning()[id], l10n.N("%d subagent running"), l10n.N("%d subagents running"))}
				case doing == activity.Working:
					return statusDesc{kind: "spin", label: L("Working")}
				case a.jobsRunning(id) > 0:
					return statusDesc{kind: "spin", label: countL(a.jobsRunning(id), l10n.N("%d background task running"), l10n.N("%d background tasks running"))}
				case automationRunSession(sum):
					switch a.automationRunStatus(sum) {
					case "Succeeded":
						return statusDesc{kind: "ok", label: L("Succeeded")}
					case "Failed":
						return statusDesc{kind: "fail", label: L("Failed")}
					case "Interrupted":
						return statusDesc{kind: "interrupted", label: L("Interrupted")}
					default:
						return statusDesc{kind: "finished", label: L("Finished")}
					}
				case it.place != "":
					return statusDesc{kind: "place", label: it.place}
				case sum.Worktree != nil && sum.Worktree.Branch != "":
					return statusDesc{kind: "worktree", label: sum.Worktree.Branch, ephem: sum.Worktree.Ephemeral()}
				case sum.MessagesCount != nil:
					return statusDesc{kind: "msgs", label: plural(*sum.MessagesCount, L("message"), L("messages"))}
				default:
					return statusDesc{}
				}
			}, func(sd statusDesc) {
				switch sd.kind {
				case "warn":
					ui.Row().Role(ui.RoleStatus).Label(sd.label).Style(s.Gap(k.Px(4)), s.Shrink(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
						k.Icon("circle-alert", 12, t.Attention)
						k.Text(sd.label, 11, 16.5).Style(s.TextColor(t.Attention), s.SingleLine(true))
					})
				case "spin":
					ui.Row().Role(ui.RoleStatus).Label(sd.label).Style(s.Gap(k.Px(4)), s.Shrink(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
						k.Spinner(12, t.Info)
						k.Text(sd.label, 11, 16.5).Style(s.TextColor(t.Info), s.SingleLine(true))
					})
				case "place":
					ui.Row().Role(ui.RoleImage).Label(L("In %s", sd.label)).Style(s.Gap(k.Px(4)), s.Shrink(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
						k.IconStroke("folder", 1.75, 12, t.MutedForeground)
						k.Text(sd.label, k.Dense(10, 11), k.Dense(15, 16.5)).Style(s.TextColor(t.SidebarMutedForeground), s.SingleLine(true))
					})
				case "worktree":
					lbl := L("Worktree on %s", sd.label)
					if sd.ephem {
						lbl = L("Ephemeral worktree on %s", sd.label)
					}
					ui.Row().Role(ui.RoleImage).Label(lbl).Tooltip(lbl).Style(s.Gap(k.Px(4)), s.Shrink(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
						k.Icon("git-branch", 12, t.MutedForeground)
						k.Text(sd.label, 11, 16.5).Style(s.TextColor(t.MutedForeground), s.SingleLine(true))
					})
				case "msgs":
					ui.Row().Style(s.Gap(k.Px(4)), s.Shrink(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
						k.Icon("message-square", 12, t.MutedForeground)
						k.Text(sd.label, k.Dense(10, 11), k.Dense(15, 16.5)).Style(s.TextColor(t.SidebarMutedForeground), s.SingleLine(true))
					})
				case "ok", "fail", "interrupted", "finished":
					icon, color := "circle-check", t.Success
					switch sd.kind {
					case "fail":
						icon, color = "circle-x", t.DestructiveForeground
					case "interrupted":
						icon, color = "circle-slash", t.MutedForeground
					case "finished":
						icon, color = "circle-check", t.MutedForeground
					}
					ui.Row().Role(ui.RoleStatus).Label(sd.label).Style(s.Gap(k.Px(4)), s.Shrink(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
						k.Icon(icon, 12, color)
						k.Text(sd.label, 11, 16.5).Style(s.TextColor(color), s.SingleLine(true))
					})
				}
			})

			ui.Spacer()
			kit.TextOf(k, func() string {
				if n := a.sessionShortcutIndex(id); n > 0 && c.Modifiers() == ui.Cmd {
					return shortcut(sessionCommand(n))
				}
				times, _ := a.sessionTimes()
				return relativeTime(time.UnixMilli(sessions.UsedAt(itemSig.Get().session, times)), a.now())
			}, k.Dense(10, 11), k.Dense(15, 16.5)).Style(
				s.TextColor(func() s.Color {
					if a.sessionShortcutIndex(id) > 0 && c.Modifiers() == ui.Cmd {
						return t.Foreground
					}
					return t.SidebarMutedForeground
				}),
				s.FontFeatures("tnum"),
				s.NoShrink(true),
			)
		})
	})
}

// sidebarRow is a SidebarRow: an icon and a label, h-7, rounded-lg, as the
// reference's list rows.
func (a *App) sidebarRow(icon, label string, selected func() bool, trailing func(), onClick func()) ui.Element {
	k, t := a.kit, a.kit.T
	st := []s.Attr{
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Justify(s.Start),
		s.Height(k.Px(k.Dense(28, 32))),
		s.PaddingX(k.Px(8)),
		s.Gap(k.Px(8)),
		s.Radius(k.Px(8)),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(t.SidebarAccent.Alpha(0.5))),
	}
	b := ui.ButtonBase().Label(label).BaseStyle(st...)
	if selected != nil {
		b.AccessSelected(selected)
		b.Style(s.When(selected, s.Background(t.SidebarAccent)))
	}
	if onClick != nil {
		b.OnClick(onClick)
	}
	b.Children(func() {
		k.IconStroke(icon, 1.6, 14, t.SidebarForeground)
		k.Text(label, k.Dense(12, 13), k.Dense(18, 19.5)).Style(s.TextColor(t.SidebarForeground))
		if trailing != nil {
			trailing()
		}
	})
	return b
}

// sortMenu is the list-filter button and its menu of views and orders.
func (a *App) sortMenu(workspaces func() []sessions.Group) {
	k, t := a.kit, a.kit.T
	size := k.Px(k.Dense(28, 32))
	b := ui.ButtonBase().Label(L("Sort")).Tooltip(L("Sort")).BaseStyle(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Width(size),
		s.Height(size),
		s.Radius(k.Px(8)),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		s.TextColor(t.MutedForeground),
		s.Hover(s.Background(t.SidebarAccent), s.TextColor(t.Foreground)),
	)
	b.Children(func() { k.Icon("list-filter", 16, s.Color{}) })
	b.Menu(func(m *ui.Menu) {
		o := a.sortOrder(nil, nil)
		view := sessions.View(prefs.SessionView.Get(a.prefs))
		if view != sessions.ViewTime {
			view = sessions.ViewWorkspaces
		}
		m.Item(L("View")).Disabled(true)
		for _, v := range sessions.Views {
			vv := v
			m.Item(l10n.T(sessions.ViewLabels[vv])).Checked(view == vv).OnClick(func() {
				if vv == sessions.ViewWorkspaces {
					prefs.SessionView.Set(a.prefs, "")
				} else {
					prefs.SessionView.Set(a.prefs, string(vv))
				}
				a.syncPrefs()
			})
		}
		m.Separator()
		m.Item(L("Sort workspaces")).Disabled(true)
		for _, w := range sessions.WorkspaceSorts {
			ww := w
			m.Item(l10n.T(sessions.WorkspaceSortLabels[ww])).Checked(o.Workspaces == ww).OnClick(func() {
				if ww == sessions.SortManual && len(o.Manual) == 0 {
					var keys []string
					for _, g := range workspaces() {
						if !g.Scratch && g.Key != sessions.PinnedSessionsGroupKey {
							keys = append(keys, g.Key)
						}
					}
					a.manualWorkspaces().Set(a.prefs, keys)
				}
				prefs.WorkspaceSort.Set(a.prefs, string(ww))
				a.syncPrefs()
			})
		}
		m.Separator()
		m.Item(L("Sort sessions")).Disabled(true)
		for _, ss := range sessions.SessionSorts {
			sortVal := ss
			m.Item(l10n.T(sessions.SessionSortLabels[sortVal])).Checked(o.Sessions == sortVal).OnClick(func() {
				prefs.SessionSort.Set(a.prefs, string(sortVal))
				a.syncPrefs()
			})
		}
	})
}

// automationUnreadMark is the Automations row's restrained count of
// finished runs nobody has seen: a 6px info dot, with a tabular count when
// more than one is unread.
func (a *App) automationUnreadMark() {
	k, t := a.kit, a.kit.T
	unread := func() []sessions.Summary { return a.unreadAutomationRuns() }
	ui.Show(func() bool { return len(unread()) > 0 }, func() {
		label := func() string { return automationUnreadTitle(len(unread())) }
		ui.Row().Role(ui.RoleStatus).Label(label).Tooltip(label).Style(
			s.Gap(k.Px(4)), s.Align(s.Center), s.NoShrink(true),
		).Children(func() {
			kit.Dot(k.Px(6), t.Info)
			ui.Show(func() bool { return len(unread()) > 1 }, func() {
				kit.TextOf(k, func() string { return itoa(len(unread())) }, 11, 16.5).Style(
					s.TextColor(t.Info), s.FontFeatures("tnum"), s.SingleLine(true),
				)
			})
		})
	})
}

// automationUnreadTitle names n unread automation runs for assistive
// technology and tooltips.
func automationUnreadTitle(n int) string {
	if n == 1 {
		return L("1 unread automation run")
	}
	return L("%d unread automation runs", n)
}

// automationNavDescription names the Automations row's unread runs and busy
// runs together for assistive technology.
func automationNavDescription(unread int, busy activity.Busy, isBusy bool) string {
	var parts []string
	if unread > 0 {
		parts = append(parts, automationUnreadTitle(unread))
	}
	if isBusy {
		if busy.Working > 0 {
			parts = append(parts, L("%d working", busy.Working))
		}
		if busy.NeedsInput > 0 {
			parts = append(parts, L("%d waiting for input", busy.NeedsInput))
		}
	}
	return strings.Join(parts, " · ")
}

// busyMark is a folded group's count of Sessions working or waiting.
func (a *App) busyMark(get func() (activity.Busy, bool)) {
	a.busyMarkWith(get, true)
}

// busyMarkWith is busyMark, with AutoMargin when the caller does not group it.
func (a *App) busyMarkWith(get func() (activity.Busy, bool), autoMargin bool) {
	k, t := a.kit, a.kit.T
	ui.Show(func() bool { _, ok := get(); return ok }, func() {
		attrs := []s.Attr{
			s.Gap(k.Px(8)),
			s.Align(s.Center),
		}
		if autoMargin {
			attrs = append(attrs, s.PaddingX(k.Px(4)), s.MarginLeft(s.AutoMargin))
		}
		ui.Row().Role(ui.RoleStatus).Style(attrs...).Children(func() {
			ui.Show(func() bool { n, ok := get(); return ok && n.NeedsInput > 0 }, func() {
				ui.Row().Style(s.Gap(k.Px(4)), s.Align(s.Center)).Children(func() {
					k.Icon("circle-alert", 12, t.Attention)
					kit.TextOf(k, func() string { n, _ := get(); return itoa(n.NeedsInput) }, 11, 16.5).Style(s.TextColor(t.Attention))
				})
			})
			ui.Show(func() bool { n, ok := get(); return ok && n.Working > 0 }, func() {
				ui.Row().Style(s.Gap(k.Px(4)), s.Align(s.Center)).Children(func() {
					k.Spinner(12, t.Info)
					kit.TextOf(k, func() string { n, _ := get(); return itoa(n.Working) }, 11, 16.5).Style(s.TextColor(t.Info))
				})
			})
		})
	})
}

func indent(flat bool) float32 {
	if flat {
		return 8
	}
	return 12
}

// renameField is a row's title as a field: Enter saves, Escape keeps the title.
func (a *App) renameField(sum sessions.Summary, flat bool) {
	k, t := a.kit, a.kit.T
	done := func(save bool) {
		title := strings.TrimSpace(a.sidebar.renameSig.Peek())
		a.sidebar.renamingSig.Set("")
		if save && title != "" && title != sum.Title {
			go a.renameSession(sum.SessionID, title)
		}
	}
	ui.Row().Key(sum.SessionID).Style(
		s.Radius(k.Px(10)),
		s.Background(t.SidebarAccent),
		s.Padding(k.Px(6), k.Px(8), k.Px(6), k.Px(indent(flat))),
	).Children(func() {
		ui.TextInputBase(a.sidebar.renameSig).
			OnSubmit(func() { done(true) }).
			Label(L("Session title")).
			AutoFocus().
			OnKey(func(ev ui.KeyEvent) bool {
				if ev.Mods == 0 && ev.Key == ui.KeyEscape {
					done(false)
					return true
				}
				return false
			}).
			Style(
				s.Grow(1),
				s.Height(k.Px(32)),
				s.PaddingX(k.Px(6)),
				theme.Surface(t.Background, t.Border, k.Px(8)),
				s.FontSize(k.Px(13)),
				s.TextColor(t.Foreground),
			)
	})
}

func (a *App) renameSession(id, title string) {
	cl, err := a.ctl.Client()
	if err != nil {
		return
	}
	if _, err := cl.RenameSession(a.ctx, protocol.RenameSessionParams{SessionID: id, Title: title}); err == nil {
		a.reloadList()
	}
}

func (a *App) toggleArchive(sum sessions.Summary) { _ = a.archive(sum) }

// archive archives the Session, or unarchives an archived one. A Scratch
// Session's conversation goes with its folder, through the Gateway.
func (a *App) archive(sum sessions.Summary) error {
	cl, err := a.ctl.Client()
	if err != nil {
		return err
	}
	listed := a.rawListed()
	var scratch archive.Scratch = noScratch{}
	if a.cfg.Gateway != nil {
		scratch = a.cfg.Gateway
	}
	if sum.ArchivedAt != "" {
		err = archive.Unarchive(a.ctx, cl, scratch, listed, sum)
	} else {
		err = archive.Conversation(a.ctx, cl, scratch, listed, sum)
		if err == nil {
			a.post(func() {
				if a.routeSig.Peek().SessionID == sum.SessionID {
					prefs.LastSessionID.Set(a.prefs, "")
					a.Go(Route{Name: "home"})
				}
			})
		}
	}
	a.reloadList()
	return err
}

// noScratch is a window without a Gateway: it has no folders to move.
type noScratch struct{}

func (noScratch) TrashScratch(context.Context, string) error   { return nil }
func (noScratch) RestoreScratch(context.Context, string) error { return nil }

// skeleton stands in for the list while it loads.
func (a *App) skeleton() {
	k, t := a.kit, a.kit.T
	ui.Column().Style(s.Gap(k.Px(8)), s.Padding(k.Px(4), k.Px(8))).Children(func() {
		for i := range 4 {
			ui.Box().Style(
				s.Height(k.Px(24)),
				s.Width(s.Percent(float32(70+(i%3)*10))),
				s.Radius(k.Px(8)),
				s.Background(t.SidebarAccent.Alpha(0.7)),
			)
		}
	})
}

func set(list []string) map[string]bool {
	m := make(map[string]bool, len(list))
	for _, x := range list {
		m[x] = true
	}
	return m
}

func indexOf(list []string, target string) int {
	for i, x := range list {
		if x == target {
			return i
		}
	}
	return -1
}

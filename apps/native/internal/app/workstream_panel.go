package app

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
	"github.com/kkkk2323/droi/apps/native/pkg/sessionview"
	"github.com/kkkk2323/droi/apps/native/pkg/subagents"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

// startingFor is how long a row stands in for an agent whose Session the
// Host is still starting.
const startingFor = 60 * time.Second

// paneRow is a row of the side panel's list of agents.
type paneRow struct {
	// tab is the id of the agent's tab: the Host's record of its Session.
	tab   string
	id    string
	title string
	// group is "waiting", "working", "listeners", "idle" or "archived".
	group string
	// status is the agent's own state: "waiting", "working", "idle" or "archived".
	status string
	// listener marks a read-only listener Agent.
	listener bool
	// activity says what it waits for or does, "" for an idle one.
	activity string
	at       time.Time
	unread   bool
	starting bool
	// index numbers the starting rows, which have no Session to name them.
	index int
	// reportKind is the agent's last report kind ("done", "blocked", "update", "").
	reportKind string
	// lead marks the Workstream's orchestrator when it appears in the list.
	lead bool
	// subagents lists Task subagents invoked by this agent (or its continuations).
	subagents []subagentTreeRow
}

func paneRowKey(r paneRow) string {
	if r.starting {
		return "starting:" + strconv.Itoa(r.index)
	}
	return r.tab
}

type subagentTreeRow struct {
	id     string
	title  string
	at     time.Time
	run    subagents.Run
	hasRun bool
}

// groupOrder is the groups of the agents list, with read-only listeners
// between working and idle agents.
var groupOrder = []string{"waiting", "working", "listeners", "idle"}

// paneRows are the agents of Workstream w in the groups of the list.
func (a *App) paneRows(wsID string, w *gateway.Workstream, listed []sessions.Summary) []paneRow {
	_ = wsID
	if w == nil {
		return nil
	}
	a.prefsRev()
	unread := a.unreadSessions()
	times, _ := a.sessionTimes()
	now := a.now()
	return a.paneRowsWith(w, listed, unread, times, now)
}

func (a *App) paneRowsNow(w *gateway.Workstream, listed []sessions.Summary) []paneRow {
	if w == nil {
		return nil
	}
	var unread map[string]bool
	if a.unreadMemo != nil {
		unread = a.unreadMemo.Peek()
	}
	var times map[string]sessions.Times
	if a.timesMemo != nil {
		times = a.timesMemo.Peek().times
	}
	return a.paneRowsWith(w, listed, unread, times, a.cfg.Now())
}

func (a *App) paneRowsWith(w *gateway.Workstream, listed []sessions.Summary, unread map[string]bool, times map[string]sessions.Times, now time.Time) []paneRow {
	var rows []paneRow
	for _, ag := range w.Agents {
		status, how := a.agentStatus(ag)
		group := status
		if status != "archived" && ag.Unattended {
			group = "listeners"
		}
		id := a.resolve(ag.SessionID)
		reportKind := ""
		if ag.LastReport != nil {
			reportKind = ag.LastReport.Kind
		}
		lead := w.OrchestratorID != "" &&
			(ag.SessionID == w.OrchestratorID || (id != "" && id == a.resolve(w.OrchestratorID)))
		row := paneRow{
			tab:        ag.SessionID,
			id:         id,
			title:      trimOr(ag.Title, L("Agent")),
			group:      group,
			status:     status,
			listener:   ag.Unattended,
			unread:     unread[id],
			reportKind: reportKind,
			lead:       lead,
			subagents:  a.workstreamSubagents(ag.SessionID, listed, times),
		}
		if sum := findSummary(listed, id); sum != nil && sum.Title != "" && ag.Title == "" {
			row.title = sum.Title
		}
		row.activity = a.agentActivity(id, status, how)
		row.at = a.agentTime(ag, id, listed, times)
		rows = append(rows, row)
	}
	for i, st := range w.Starting {
		at, err := time.Parse(time.RFC3339, st.StartedAt)
		if err == nil && now.Sub(at) > startingFor {
			continue
		}
		rows = append(rows, paneRow{title: trimOr(st.Title, L("New agent")), group: "working", status: "working", activity: L("Starting"), at: at, starting: true, index: i})
	}
	return rows
}

// agentTime is when an agent last did something: the Host's note of it, else
// its Session's last use, else its start.
func (a *App) agentTime(ag gateway.WorkstreamAgent, id string, listed []sessions.Summary, times map[string]sessions.Times) time.Time {
	if t, err := time.Parse(time.RFC3339, ag.LastActivityAt); err == nil {
		return t
	}
	if sum := findSummary(listed, id); sum != nil {
		if at := sessions.UsedAt(*sum, times); at > 0 {
			return time.UnixMilli(at)
		}
	}
	t, _ := time.Parse(time.RFC3339, ag.CreatedAt)
	return t
}

// agentActivity is what the list says of an agent: what it waits for, or
// what it does; nothing for an idle one. Non-tracking so agentInfo can call it.
func (a *App) agentActivity(id, group, how string) string {
	switch group {
	case "waiting":
		return a.waitingText(id, how)
	case "working":
		if sess := a.sessionOf(id); sess != nil {
			if st := string(sess.WorkingState()); st != "" && st != "idle" {
				return transcript.WorkingLabel(st)
			}
		}
		return L("Working")
	}
	return ""
}

// waitingText is why an agent waits on the user, as the list says it.
func (a *App) waitingText(id, how string) string {
	if how == waitsQuestion {
		n := a.workstreams.pending[id].questions
		if a.loaded(id) {
			n = len(a.ctl.PendingAskUsers(id))
		}
		switch n {
		case 0, 1:
			return L("Has 1 question for you")
		}
		return L("Has %d questions for you", n)
	}
	if a.loaded(id) {
		perms := a.ctl.PendingPermissions(id)
		if len(perms) > 0 && len(perms[0].ToolUses) > 0 {
			use := perms[0].ToolUses[0]
			if use.ToolUse.Name == transcript.SpecTool {
				return L("Needs spec approval")
			}
			if len(perms[0].ToolUses) > 1 {
				return L("Needs approval to run %s and %d more", use.ToolUse.Name, len(perms[0].ToolUses)-1)
			}
			return L("Needs approval to run %s", use.ToolUse.Name)
		}
	}
	return L("Needs your approval")
}

// workstreamPane is the side panel of a Workstream's page: the tabs that
// pick what it lists, the agents or the shared folder's files.
func (a *App) workstreamPane(wsID, orchID string, drawer bool) {
	k, t := a.kit, a.kit.T
	a.workstreams.ensure()

	panelMemo := ui.NewMemo(func() string {
		return a.wsStateReactive(wsID).panel()
	})

	expanded := func() bool { return a.wsStateReactive(wsID).Expanded }
	col := ui.Column().Key("pane")
	if drawer {
		col.Style(s.Width(s.Fill), s.Height(s.Fill))
	} else {
		col.Role(ui.RoleGroup).Label(L("Workstream panel")).Style(
			s.Width(func() s.Length {
				if expanded() {
					return s.Fill
				}
				return s.Px(a.paneWidth())
			}),
			s.Grow(func() float32 {
				if expanded() {
					return 1
				}
				return 0
			}),
			s.NoShrink(true), s.Height(s.Fill), s.Background(t.Background),
			s.When(func() bool { return !expanded() }, s.BorderWidth(0, 0, 0, 1), s.BorderColor(t.Border)),
		)
	}
	col.Children(func() {
		if !drawer {
			ui.Show(func() bool { return !expanded() }, func() { a.paneEdge() })
		}
		ui.Row().DragWindow().Style(
			s.MinHeight(k.Px(44)), s.NoShrink(true), s.Padding(k.Px(5), k.Px(6), k.Px(5), k.Px(6)), s.Gap(k.Px(2)),
			s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border),
		).Children(func() {
			ui.Row().Role(ui.RoleTabList).Label(L("Panel tabs")).Style(
				s.Align(s.Center), s.Gap(k.Px(1)), s.Grow(1), s.MinWidth(0), s.Wrap(true),
			).Children(func() {
				for _, tab := range [][3]string{
					{panelAgents, "bot", L("Agents")},
					{panelTasks, "list-checks", L("Tasks")},
					{panelGoal, "target", L("Goal")},
					{panelLedger, "layers", L("Ledger")},
					{panelPRs, "git-pull-request", L("PRs")},
					{panelFiles, "file", L("Files")},
					{panelAutomations, "zap", L("Automations")},
				} {
					name, icon, title := tab[0], tab[1], tab[2]
					on := func() bool { return panelMemo.Get() == name }
					ui.ButtonBase().Role(ui.RoleTab).Label(title).AccessSelected(on).Style(
						s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
						s.Height(k.Px(28)), s.PaddingX(k.Px(7)), s.Radius(k.Px(7)), s.Gap(k.Px(4)),
						s.Cursor(s.CursorPointer), s.TextColor(t.MutedForeground),
						s.Hover(s.Background(t.SidebarAccent.Alpha(0.5)), s.TextColor(t.Foreground)),
						s.When(on, s.Background(t.SidebarAccent), s.TextColor(t.Foreground)),
					).OnClick(func() {
						a.setWsState(wsID, func(u *workstreamUI) { u.Panel = name })
					}).Children(func() {
						if name == panelAutomations {
							k.Icon(icon, 12, s.Color{})
						}
						k.Text(title, k.Dense(11, 12), k.Dense(16, 18)).Style(s.SingleLine(true), s.When(on, s.FontWeight(s.Medium)))
					})
				}
			})
			if !drawer {
				ui.Show(func() bool { return !expanded() }, func() {
					k.IconButton("maximize-2", L("Expand panel"), 28).Tooltip(L("Expand panel")).OnClick(func() {
						a.setWsState(wsID, func(u *workstreamUI) { u.Expanded = true })
					})
				})
				ui.Show(expanded, func() {
					k.IconButton("minimize-2", L("Restore panel"), 28).Tooltip(L("Restore panel")).OnClick(func() {
						a.setWsState(wsID, func(u *workstreamUI) { u.Expanded = false })
					})
				})
			}
			k.IconButton("panel-right-close", L("Hide panel"), 28).OnClick(func() {
				if drawer {
					a.closeWorkstreamDrawer()
				} else {
					a.setWsState(wsID, func(u *workstreamUI) {
						u.Closed = true
						u.Expanded = false
					})
				}
			})
		})

		ui.DynamicOn(panelMemo.Get, func(panel string) {
			switch panel {
			case panelTasks:
				a.tasksPanel(wsID)
			case panelGoal:
				a.goalPanel(wsID)
			case panelLedger:
				a.ledgerPanel(wsID)
			case panelPRs:
				a.prsPanel(wsID)
			case panelFiles:
				a.filesPanel(wsID)
			case panelAutomations:
				a.workstreamAutomationsPanel(wsID)
			default:
				a.agentsPanel(wsID, orchID)
			}
		})
	})
}

// agentsPanel is the Agents tab: a search box, and the agents in groups.
func (a *App) agentsPanel(wsID, orchID string) {
	k, t := a.kit, a.kit.T
	ws := &a.workstreams
	ws.ensure()
	a.automations.init()
	ui.Current().Post(func() { a.loadAutomations(false) })

	a.watchWorkstreamPRs(wsID)

	rowsMemo := ui.NewMemoFunc(func() []paneRow {
		w := a.workstreamReactive(wsID)
		ws.trackActivity()
		a.currentActivity()
		a.storeMetaRev()
		return a.paneRows(wsID, w, a.allListed())
	}, nil)

	queryMemo := ui.NewMemo(func() string {
		return strings.ToLower(strings.TrimSpace(ws.querySig.Get()))
	})

	shownMemo := ui.NewMemoFunc(func() []paneRow {
		rows := rowsMemo.Get()
		query := queryMemo.Get()
		if query == "" {
			return rows
		}
		var shown []paneRow
		for _, r := range rows {
			if strings.Contains(strings.ToLower(r.title), query) || strings.Contains(strings.ToLower(r.id), query) {
				shown = append(shown, r)
			}
		}
		return shown
	}, nil)

	orchSubsMemo := ui.NewMemoFunc(func() []subagentTreeRow {
		ws.trackActivity()
		a.currentActivity()
		a.storeMetaRev()
		times, _ := a.sessionTimes()
		return a.workstreamSubagents(orchID, a.allListed(), times)
	}, nil)

	ui.Row().Style(s.NoShrink(true), s.Padding(k.Px(10), k.Px(12), k.Px(6), k.Px(12))).Children(func() {
		ui.Row().Style(
			s.Grow(1), s.MinWidth(0), s.Radius(k.Px(8)), theme.Border(t.Input), s.Background(t.Background),
			s.Align(s.Center), s.PaddingX(k.Px(8)), s.Gap(k.Px(6)),
		).Children(func() {
			k.Icon("search", 14, t.MutedForeground)
			ui.TextInputBase(ws.querySig).Placeholder(L("Search agents…")).
				Label(L("Search agents")).Style(
				s.Grow(1), s.MinWidth(0), s.Height(k.Px(k.Dense(30, 34))),
				s.FontSize(k.Px(k.Dense(12, 13))), s.TextColor(t.Foreground),
			)
		})
	})

	ui.Show(func() bool { return len(rowsMemo.Get()) > 0 }, func() {
		stopSize := func() s.Attr {
			return s.Of(s.Width(k.Px(24)), s.Height(k.Px(k.Dense(24, 26))), s.NoShrink(true))
		}
		ui.Row().Style(
			s.NoShrink(true), s.Padding(0, k.Px(8), k.Px(4), k.Px(12)),
			s.Align(s.Center), s.Gap(k.Px(6)),
		).Children(func() {
			kit.TextOf(k, func() string { return agentCountsText(rowsMemo.Get()) }, k.Dense(11, 12), k.Dense(16, 18)).Role(ui.RoleStatus).Style(
				s.TextColor(t.MutedForeground), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
			)
			ui.Show(func() bool { return ws.stopAllBusySig.Get() }, func() {
				ui.Box().Style(stopSize(), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					k.Spinner(12, t.MutedForeground).Label(func() string { return L("Stopping…") })
				})
			}, func() {
				ui.Box().Style(stopSize(), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					hoverBg := t.Muted
					if t.Dark {
						hoverBg = hoverBg.Alpha(0.5)
					}
					b := ui.ButtonBase().
						Label(func() string { return L("Stop all") }).
						Tooltip(func() string { return L("Stop all") }).
						Disabled(func() bool { return len(stoppableWorkingRows(rowsMemo.Get())) == 0 }).
						Style(
							s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
							s.Width(k.Px(24)), s.Height(k.Px(24)), s.Radius(k.Px(8)),
							s.Background(s.Transparent), s.Cursor(s.CursorPointer),
							s.Hover(s.Background(hoverBg)),
							s.Disabled(s.Cursor(s.CursorDefault)),
						).
						OnClick(func() {
							if ws.stopAllBusySig.Peek() || len(stoppableWorkingRows(rowsMemo.Peek())) == 0 {
								return
							}
							ws.stopAllOpenSig.Set(true)
						})
					b.Group().Children(func() {
						ui.Box().Style(
							s.Width(k.Px(10)), s.Height(k.Px(10)), s.Radius(k.Px(2)),
							s.Background(t.MutedForeground), s.GroupHover(s.Background(t.Foreground)),
						)
					})
				})
			})
		})
	})

	ui.DynamicOn(ws.stopAllToastSig.Get, func(toast stopAllToast) {
		if toast.text == "" {
			return
		}
		icon, color := "circle-check", t.Success
		if toast.err {
			icon, color = "circle-alert", t.DestructiveForeground
		}
		ui.Row().Key("stop-all-toast").Role(ui.RoleStatus).Label(toast.text).Style(
			s.NoShrink(true), s.Margin(k.Px(0), k.Px(12), k.Px(6), k.Px(12)),
			s.Padding(k.Px(7), k.Px(10)), s.Gap(k.Px(6)), s.Align(s.Center),
			theme.Surface(t.Popover, t.Border, k.Px(8)),
		).Children(func() {
			k.Icon(icon, 14, color)
			k.Text(toast.text, k.Dense(11, 12), k.Dense(16, 18)).Style(
				s.TextColor(t.Foreground), s.Grow(1), s.MinWidth(0),
			)
		})
	})

	ui.Show(func() bool { return len(shownMemo.Get()) == 0 }, func() {
		emptyState := ui.NewMemo(func() [2]string {
			w := a.workstreamReactive(wsID)
			errMsg := ws.listErrSig.Get()
			q := queryMemo.Get()
			rows := rowsMemo.Get()
			switch {
			case w == nil && errMsg == "":
				return [2]string{L("Loading agents…"), ""}
			case w == nil:
				return [2]string{L("Could not load agents"), ""}
			case q != "" && len(rows) > 0:
				return [2]string{L("No agents match your search"), ""}
			default:
				return [2]string{L("No agents yet"), L("Agents show up here as the orchestrator delegates work.")}
			}
		})
		ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(k.Px(2)), s.PaddingX(k.Px(24))).Children(func() {
			kit.TextOf(k, func() string { return emptyState.Get()[0] }, k.Dense(12, 13), k.Dense(18, 20)).Role(ui.RoleStatus).Style(s.FontWeight(s.Medium))
			ui.Show(func() bool { return emptyState.Get()[1] != "" }, func() {
				kit.TextOf(k, func() string { return emptyState.Get()[1] }, k.Dense(11, 12), k.Dense(16, 18)).Style(s.TextColor(t.MutedForeground), s.TextAlign(s.Center))
			})
		})
	}, func() {
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(0, k.Px(8), k.Px(12), k.Px(8))).Children(func() {
			for _, g := range groupOrder {
				a.paneGroup(wsID, g, shownMemo)
			}
			a.paneGroup(wsID, "archived", shownMemo)
			ui.Show(func() bool { return len(orchSubsMemo.Get()) > 0 && queryMemo.Get() == "" }, func() {
				a.orchSubagentsGroup(wsID, orchID, orchSubsMemo)
			})
		})
	})

	a.stopAllAgentsDialog(wsID, rowsMemo)
}

// navigateAgentsPanel moves focus and previews the agent tab on ArrowUp,
// ArrowDown, Home and End when an agent row holds the keyboard focus.
func (a *App) navigateAgentsPanel(wsID, currentTab string, ev ui.KeyEvent) bool {
	if ev.Mods != 0 {
		return false
	}
	switch ev.Key {
	case ui.KeyDown, ui.KeyUp, ui.KeyHome, ui.KeyEnd:
	default:
		return false
	}
	ws := &a.workstreams
	w := a.findWorkstream(wsID)
	if w == nil {
		return false
	}
	rows := a.paneRowsNow(w, a.listedNow())
	query := strings.ToLower(strings.TrimSpace(ws.querySig.Peek()))
	var shown []paneRow
	for _, r := range rows {
		if query == "" || strings.Contains(strings.ToLower(r.title), query) || strings.Contains(strings.ToLower(r.id), query) {
			shown = append(shown, r)
		}
	}
	st := a.wsState(wsID)
	var navOrder []string
	for _, g := range append(slices.Clone(groupOrder), "archived") {
		if st.folded(g) {
			continue
		}
		for _, r := range sortedGroupRows(shown, g) {
			if !r.starting && r.tab != "" {
				navOrder = append(navOrder, r.tab)
			}
		}
	}
	cur := slices.Index(navOrder, currentTab)
	if cur < 0 {
		return false
	}
	next := cur
	switch ev.Key {
	case ui.KeyDown:
		next = min(cur+1, len(navOrder)-1)
	case ui.KeyUp:
		next = max(cur-1, 0)
	case ui.KeyHome:
		next = 0
	case ui.KeyEnd:
		next = len(navOrder) - 1
	}
	target := navOrder[next]
	if el, ok := ws.agentEls[target]; ok && el.Valid() {
		el.Focus()
	}
	ws.scrollToAgentSig.Set(target)
	if target != st.Active {
		// Keep keyboard focus on the panel list rather than jumping into the
		// newly opened agent's composer.
		a.view(target).focused = true
		drawerOpen := ws.paneDrawer
		a.openAgent(wsID, target)
		if drawerOpen {
			a.setPaneDrawer(true)
		}
	}
	return true
}

func sortedGroupRows(rows []paneRow, group string) []paneRow {
	var list []paneRow
	for _, r := range rows {
		if r.group == group {
			list = append(list, r)
		}
	}
	if group == "working" {
		slices.SortStableFunc(list, func(x, y paneRow) int { return cmp.Compare(strings.ToLower(x.title), strings.ToLower(y.title)) })
	} else if group == "listeners" {
		rank := func(status string) int {
			switch status {
			case "waiting":
				return 0
			case "working":
				return 1
			default:
				return 2
			}
		}
		slices.SortStableFunc(list, func(x, y paneRow) int {
			if c := cmp.Compare(rank(x.status), rank(y.status)); c != 0 {
				return c
			}
			if x.status == "working" {
				return cmp.Compare(strings.ToLower(x.title), strings.ToLower(y.title))
			}
			return y.at.Compare(x.at)
		})
	} else {
		slices.SortStableFunc(list, func(x, y paneRow) int { return y.at.Compare(x.at) })
	}
	return list
}

// groupTitle is a group of the agents list as it is named.
func groupTitle(group string) string {
	switch group {
	case "waiting":
		return L("Waiting on you")
	case "working":
		return L("Working")
	case "listeners":
		return L("Listeners")
	case "idle":
		return L("Idle")
	}
	return L("Archived")
}

// paneGroup is a group of the agents list: its title with the count, and
// its rows. The archived agents stay folded until opened.
func (a *App) paneGroup(wsID, group string, shownMemo *ui.Memo[[]paneRow]) {
	k, t := a.kit, a.kit.T
	listMemo := ui.NewMemoFunc(func() []paneRow {
		return sortedGroupRows(shownMemo.Get(), group)
	}, nil)
	title := groupTitle(group)
	open := func() bool { return !a.wsStateReactive(wsID).folded(group) }

	ui.Show(func() bool { return len(listMemo.Get()) > 0 }, func() {
		ui.Column().Key("group:" + group).Style(s.MarginTop(k.Px(4))).Children(func() {
			ui.ButtonBase().Group().Label(title).Expanded(open).Style(
				s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start), s.AlignSelf(s.Stretch),
				s.Height(k.Px(k.Dense(24, 28))), s.Gap(k.Px(6)), s.PaddingX(k.Px(6)), s.Radius(k.Px(8)),
				s.Cursor(s.CursorPointer), s.TextColor(t.MutedForeground),
				s.Hover(s.Background(t.Muted.Alpha(0.5)), s.TextColor(t.Foreground)),
			).OnClick(func() {
				a.setWsState(wsID, func(u *workstreamUI) { u.toggleFold(group) })
			}).Children(func() {
				switch group {
				case "waiting":
					k.Icon("circle-alert", 12, t.AttentionForeground)
				case "working":
					k.Spinner(12, t.Info)
				case "listeners":
					k.Icon("activity", 12, t.MutedForeground)
				case "idle":
					k.Icon("circle-check", 12, t.Success)
				case "archived":
					k.Icon("archive", 12, t.MutedForeground)
				}
				k.Text(title, k.Dense(11, 12), k.Dense(16, 18)).Role(ui.RoleHeading).Style(s.FontWeight(s.Medium))
				kit.TextOf(k, func() string { return strconv.Itoa(len(listMemo.Get())) }, k.Dense(11, 12), k.Dense(16, 18)).Style(
					s.TextColor(t.MutedForeground), s.FontFeatures("tnum"),
				)
				k.Icon("chevron-right", 12, s.Color{}).Style(
					s.Rotate(func() float32 {
						if open() {
							return 90
						}
						return 0
					}),
					s.Opacity(func() float32 {
						if !open() {
							return 1
						}
						return 0
					}),
					s.GroupHover(s.Opacity(1)),
					s.GroupFocusWithin(s.Opacity(1)),
				)
			})

			ui.Show(open, func() {
				ui.Column().Role(ui.RoleList).Label(title).Style(s.Gap(1)).Children(func() {
					ui.For(listMemo.Get, paneRowKey, func(initial paneRow) {
						a.paneAgentRow(wsID, paneRowKey(initial), listMemo, initial)
					})
				})
			})
		})
	})
}

// paneAgentRow is an agent's row: what it is doing or waiting for under its
// name, and when it last did anything unless it works or waits. A click
// shows its Session in a tab.
func (a *App) paneAgentRow(wsID, key string, listMemo *ui.Memo[[]paneRow], initial paneRow) {
	k, t := a.kit, a.kit.T
	c := ui.Current()
	ws := &a.workstreams
	ws.ensure()

	rowMemo := ui.NewMemoFunc(func() paneRow {
		for _, r := range listMemo.Get() {
			if paneRowKey(r) == key {
				return r
			}
		}
		return initial
	}, nil)

	selected := func() bool {
		r := rowMemo.Get()
		if r.starting {
			return false
		}
		st := a.wsStateReactive(wsID)
		return st.Active != "" && slices.Contains(st.Tabs, st.Active) && st.Active == r.tab
	}

	nameFn := func() string {
		r := rowMemo.Get()
		if r.listener && r.status != "archived" {
			if r.activity != "" {
				return listName(r.title, L("Listener"), r.activity)
			}
			return listName(r.title, L("Listener"))
		}
		if r.activity != "" {
			return listName(r.title, r.activity)
		}
		return listName(r.title, groupTitle(r.group))
	}

	prsMemo := ui.NewMemoFunc(func() []workstreamPR {
		r := rowMemo.Get()
		return a.agentPRsReactive(wsID, r.tab, r.id)
	}, nil)
	autosMemo := ui.NewMemoFunc(func() []gateway.Automation {
		r := rowMemo.Get()
		if r.tab == "" {
			return nil
		}
		w := a.workstreamReactive(wsID)
		if w == nil {
			return nil
		}
		return wsAutomationsBySession(a.automations.listSig.Get(), *w)[r.tab]
	}, nil)
	autosOpen := ui.NewSignal(false)
	autosErr := ui.NewSignal("")

	ui.Column().Key(key).Role(ui.RoleListItem).Children(func() {
		ui.Row().Group().Style(
			s.Align(s.Center), s.Gap(k.Px(4)), s.AlignSelf(s.Stretch),
			s.MinHeight(k.Px(k.Dense(36, 40))), s.Padding(0, k.Px(2), 0, 0),
			s.Radius(k.Px(8)),
			s.When(func() bool { return !rowMemo.Get().starting },
				s.Hover(s.Background(t.Muted.Alpha(0.6))),
				s.GroupFocusWithin(s.Background(t.Muted.Alpha(0.6))),
			),
			s.When(selected, s.Background(t.SidebarAccent)),
		).Children(func() {
			var b ui.Element
			b = ui.ButtonBase().Ref(&b).
				Label(nameFn).
				AccessSelected(selected).
				Disabled(func() bool { return rowMemo.Get().starting }).
				Style(
					s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start),
					s.Grow(1), s.MinWidth(0), s.MinHeight(k.Px(k.Dense(36, 40))),
					s.Padding(k.Px(5), 0, k.Px(5), k.Px(8)), s.Gap(k.Px(8)),
					s.Radius(k.Px(8)), s.Cursor(s.CursorPointer),
					s.Background(s.Transparent),
					s.Disabled(s.Background(s.Transparent)),
				).
				OnClick(func() {
					r := rowMemo.Peek()
					if !r.starting {
						a.openAgent(wsID, r.tab)
					}
				})

			if !initial.starting && initial.tab != "" {
				tab := initial.tab
				if ws.agentEls == nil {
					ws.agentEls = map[string]ui.Element{}
				}
				ws.agentEls[tab] = b
				ui.OnCleanup(func() {
					if ws.agentEls[tab] == b {
						delete(ws.agentEls, tab)
					}
				})
				b.OnKey(func(ev ui.KeyEvent) bool {
					return a.navigateAgentsPanel(wsID, tab, ev)
				})
				ui.Watch(ws.scrollToAgentSig.Get, func(target, _ string) {
					if target != tab {
						return
					}
					ws.scrollToAgentSig.Set("")
					if b.Valid() {
						if b.Bounds().W > 0 {
							b.ScrollIntoView(ui.ScrollIntoViewOptions{})
						} else {
							c.Post(func() {
								if b.Valid() {
									b.ScrollIntoView(ui.ScrollIntoViewOptions{})
								}
							})
						}
					}
				})
				b.ContextMenu(func(m *ui.Menu) {
					r := rowMemo.Peek()
					if r.starting || r.tab == "" {
						return
					}
					var worktreePath string
					if w := a.findWorkstream(wsID); w != nil {
						for _, ag := range w.Agents {
							if ag.SessionID == r.tab {
								worktreePath = ag.WorktreePath
								break
							}
						}
					}
					m.Item(L("Open tab")).OnClick(func() {
						a.openAgent(wsID, r.tab)
					})
					if r.status == "working" && a.cfg.Gateway != nil {
						m.Item(L("Interrupt")).OnClick(func() {
							a.interruptAgent(wsID, r.tab)
						})
					}
					if a.cfg.Gateway != nil {
						m.Item(L("Rename…")).OnClick(func() {
							a.openRenameAgent(wsID, r.tab, r.title)
						})
					}
					if r.status != "archived" && a.cfg.Gateway != nil {
						m.Item(L("Archive")).OnClick(func() {
							a.archiveAgent(wsID, r.tab, r.title, false)
						})
					}
					if !a.following() && a.cfg.OpenPath != nil && worktreePath != "" {
						p := worktreePath
						m.Item(L("Open worktree")).OnClick(func() {
							go func() { _ = a.cfg.OpenPath(p) }()
						})
					}
					m.Item(L("Copy session ID")).OnClick(func() {
						c.WriteClipboard(r.tab)
					})
				})
			}

			b.Children(func() {
				type iconKind struct {
					status     string
					reportKind string
					listener   bool
				}
				ui.Box().Style(s.Width(k.Px(16)), s.Height(k.Px(16)), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
					ui.DynamicOn(func() iconKind {
						r := rowMemo.Get()
						return iconKind{status: r.status, reportKind: r.reportKind, listener: r.listener}
					}, func(ik iconKind) {
						switch {
						case ik.status == "waiting":
							k.Icon("circle-alert", 14, t.AttentionForeground).Role(ui.RoleImage).Label(L("Waiting for your response"))
						case ik.status == "working":
							k.Spinner(12, t.Info).Role(ui.RoleStatus).Label(L("Working"))
						case ik.status == "archived":
							k.Icon("archive", 14, t.MutedForeground).Role(ui.RoleImage).Label(L("Archived"))
						case ik.listener:
							k.Icon("activity", 14, t.MutedForeground).Role(ui.RoleImage).Label(L("Listener"))
						case ik.reportKind == "done":
							k.Icon("circle-check", 14, t.Success).Role(ui.RoleImage).Label(L("Done"))
						case ik.reportKind == "blocked":
							k.Icon("circle-alert", 14, t.AttentionForeground).Role(ui.RoleImage).Label(L("Blocked"))
						default:
							k.Icon("circle-pause", 14, t.MutedForeground).Role(ui.RoleImage).Label(L("Idle"))
						}
					})
				})

				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(k.Px(1))).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(5)), s.MinWidth(0)).Children(func() {
						kit.TextOf(k, func() string { return rowMemo.Get().title }, k.Dense(12, 13), k.Dense(18, 19.5)).Style(
							s.TextColor(t.Foreground), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
							s.FontWeight(func() s.Weight {
								if rowMemo.Get().unread {
									return s.Medium
								}
								return s.Regular
							}),
						)
						ui.Show(func() bool { return rowMemo.Get().unread }, func() {
							kit.Dot(k.Px(6), t.Info).Role(ui.RoleImage).Label(L("Unread messages"))
						})
					})
					ui.Show(func() bool { return rowMemo.Get().activity != "" }, func() {
						kit.TextOf(k, func() string { return rowMemo.Get().activity }, k.Dense(11, 12), k.Dense(16, 17)).Style(
							s.TextColor(func() s.Color {
								if rowMemo.Get().status == "waiting" {
									return t.AttentionForeground
								}
								return t.MutedForeground
							}),
							s.SingleLine(true),
						)
					})
				})

				ui.Show(func() bool {
					r := rowMemo.Get()
					return (r.status == "idle" || r.status == "archived") && !r.at.IsZero()
				}, func() {
					kit.TextOf(k, func() string { return relativeTime(rowMemo.Get().at, a.now()) }, k.Dense(10, 11), k.Dense(15, 16.5)).Style(
						s.TextColor(t.MutedForeground), s.FontFeatures("tnum"), s.NoShrink(true),
						s.MinWidth(k.Px(32)), s.TextAlign(s.End),
					)
				})

				ui.Show(func() bool { return rowMemo.Get().lead }, func() {
					a.agentRoleBadge()
				})
			})
			ui.Box().Style(
				s.Width(k.Px(24)), s.Height(k.Px(24)), s.NoShrink(true),
				s.Align(s.Center), s.Justify(s.Center),
			).Children(func() {
				ui.Show(func() bool { return len(autosMemo.Get()) > 0 }, func() {
					allPaused := func() bool {
						list := autosMemo.Get()
						if len(list) == 0 {
							return false
						}
						for _, e := range list {
							if !e.Paused {
								return false
							}
						}
						return true
					}
					trigger := k.Button(kit.Ghost, 24, true, L("Session automations")).
						Label(func() string {
							name := L("View automations for %s", trimOr(rowMemo.Get().title, rowMemo.Get().tab))
							if allPaused() {
								return L("%s (all paused)", name)
							}
							return name
						}).
						Tooltip(func() string { return L("Automations") }).
						Expanded(autosOpen).
						OnClick(func() {
							autosErr.Set("")
							autosOpen.Set(!autosOpen.Peek())
						}).
						Style(s.TextColor(func() s.Color {
							if allPaused() {
								return t.MutedForeground
							}
							if autosOpen.Get() {
								return t.Foreground
							}
							return t.Tint
						}))
					trigger.Children(func() {
						ui.DynamicOn(func() string { return wsAutomationRowIcon(autosMemo.Get()) }, func(icon string) {
							k.Icon(icon, 12, s.Color{})
						})
					})
					ui.PopoverBase(trigger, autosOpen, func(pop ui.Element) {
						a.agentAutomationPopover(pop, autosMemo, autosOpen, autosErr)
					}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: k.Px(6)})
				})
			})
		})

		ui.Show(func() bool { return len(prsMemo.Get()) > 0 }, func() {
			shownPRs := ui.NewMemoFunc(func() []workstreamPR {
				prs := prsMemo.Get()
				if len(prs) > 2 {
					return prs[:2]
				}
				return prs
			}, nil)
			ui.Row().Key("prs:"+key).Style(
				s.Margin(0, k.Px(8), k.Px(3), k.Px(32)), s.Gap(k.Px(4)), s.Align(s.Center),
			).Children(func() {
				ui.For(shownPRs.Get, func(pr workstreamPR) string { return pr.URL }, func(initialPR workstreamPR) {
					a.agentPRBadge(initialPR.URL, shownPRs, initialPR)
				})
				ui.Show(func() bool { return len(prsMemo.Get()) > 2 }, func() {
					a.agentMorePRsBadge(wsID, func() (int, int) {
						total := len(prsMemo.Get())
						return max(0, total-2), total
					})
				})
			})
		})

		ui.Show(func() bool {
			r := rowMemo.Get()
			return len(r.subagents) > 0 && !r.starting && r.tab != ""
		}, func() {
			subsMemo := ui.NewMemoFunc(func() []subagentTreeRow { return rowMemo.Get().subagents }, nil)
			a.subagentsToggleAndList(wsID, initial.tab, func() string { return rowMemo.Get().title }, subsMemo)
		})
	})
}

// agentAutomationPopover lists the Automations delivering to one agent
// Session, with their status, source, latest delivery and next run.
func (a *App) agentAutomationPopover(p ui.Element, autosMemo *ui.Memo[[]gateway.Automation], open *ui.Signal[bool], errSig *ui.Signal[string]) {
	k, t := a.kit, a.kit.T
	p.Role(ui.RoleDialog).Label(L("Session automations")).Style(
		s.Width(k.Px(320)), s.Padding(k.Px(4)),
		theme.Surface(t.Popover, t.Border, k.Px(8)),
		s.TextColor(t.PopoverForeground),
		s.Shadow(s.BoxShadow{Y: k.Px(10), Blur: k.Px(15), Spread: -k.Px(3), Color: t.Shadow}),
	)
	ui.Column().Style(s.Gap(k.Px(2)), s.Padding(k.Px(4))).Children(func() {
		ui.For(autosMemo.Get, func(e gateway.Automation) string { return e.ID }, func(initial gateway.Automation) {
			a.agentAutomationPopoverRow(initial, open, errSig)
		})
		ui.Show(func() bool { return errSig.Get() != "" }, func() {
			kit.TextOf(k, func() string { return errSig.Get() }, 11, 16).Style(s.TextColor(t.DestructiveForeground))
		})
	})
}

func (a *App) agentAutomationPopoverRow(initial gateway.Automation, open *ui.Signal[bool], errSig *ui.Signal[string]) {
	k, t := a.kit, a.kit.T
	cur := func() gateway.Automation {
		if e := a.findAutomation(initial.ID); e != nil {
			return *e
		}
		return initial
	}
	name := func() string { return trimOr(cur().Name, cur().ID) }
	detail := func() string {
		e := cur()
		if e.LastDelivery == nil {
			return L("No deliveries yet")
		}
		return deliveryStatusLabel(e.LastDelivery.Status)
	}
	ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(4))).Children(func() {
		main := ui.ButtonBase().Role(ui.RoleListItem).Label(name).OnClick(func() {
			open.Set(false)
			a.Go(Route{Name: "automations", Automation: initial.ID})
		}).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Grow(1), s.MinWidth(0),
			s.Gap(k.Px(8)), s.Padding(k.Px(6), k.Px(6)), s.Radius(k.Px(8)),
			s.Cursor(s.CursorPointer), s.Hover(s.Background(t.Muted.Alpha(0.6))),
		)
		main.Children(func() {
			ui.DynamicOn(func() string {
				if cur().Paused {
					return "paused"
				}
				return "active"
			}, func(state string) {
				if state == "paused" {
					kit.Dot(k.Px(7), t.MutedForeground)
				} else {
					kit.Dot(k.Px(7), t.Success)
				}
			})
			ui.Column().Style(s.Gap(k.Px(1)), s.Grow(1), s.MinWidth(0)).Children(func() {
				kit.TextOf(k, name, k.Dense(12, 13), k.Dense(17, 19)).Style(
					s.SingleLine(true), s.Shrink(1), s.MinWidth(0), s.FontWeight(s.Medium),
				)
				ui.Row().Style(s.Gap(k.Px(4)), s.Align(s.Center), s.MinWidth(0)).Children(func() {
					kit.TextOf(k, func() string { return wsAutomationSourceLabel(cur()) }, 10, 15).Style(
						s.TextColor(t.MutedForeground), s.NoShrink(true),
					)
					kit.TextOf(k, detail, 10, 15).Style(
						s.TextColor(t.MutedForeground), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
					)
				})
				ui.Show(func() bool { return a.automationNextRun(cur()) != "" }, func() {
					kit.TextOf(k, func() string { return a.automationNextRun(cur()) }, 10, 15).Style(
						s.TextColor(t.MutedForeground), s.SingleLine(true),
					)
				})
			})
		})
		ui.DynamicOn(func() string {
			if cur().Paused {
				return "resume"
			}
			return "pause"
		}, func(action string) {
			if action == "resume" {
				k.IconButton("play", L("Resume automation"), 24).
					Tooltip(L("Resume")).
					OnClick(func() { a.agentAutomationSetPaused(initial.ID, false, errSig) })
			} else {
				k.IconButton("pause", L("Pause automation"), 24).
					Tooltip(L("Pause")).
					OnClick(func() { a.agentAutomationSetPaused(initial.ID, true, errSig) })
			}
		})
	})
}

func (a *App) agentAutomationSetPaused(id string, pause bool, errSig *ui.Signal[string]) {
	gw := a.cfg.Gateway
	if gw == nil {
		return
	}
	name := id
	if e := a.findAutomationNow(id); e != nil {
		name = trimOr(e.Name, e.ID)
	}
	action := "resume"
	if pause {
		action = "pause"
	}
	go func() {
		err := gw.PauseAutomation(a.ctx, id, pause)
		a.post(func() {
			if err != nil {
				errSig.Set(a.failure(action, name, err))
				return
			}
			errSig.Set("")
			a.loadAutomations(true)
		})
	}()
}

func (a *App) orchSubagentsGroup(wsID, orchID string, subsMemo *ui.Memo[[]subagentTreeRow]) {
	k, t := a.kit, a.kit.T
	key := "orch:" + orchID
	title := L("Orchestrator subagents")
	open := func() bool { return a.wsStateReactive(wsID).subagentsExpanded(key) }
	runningCount := ui.NewMemo(func() int {
		n := 0
		for _, sub := range subsMemo.Get() {
			if sub.hasRun && subagents.IsRunning(sub.run.Status) {
				n++
			}
		}
		return n
	})

	ui.Column().Key("group:orch-subagents").Style(s.MarginTop(k.Px(4))).Children(func() {
		ui.ButtonBase().Group().Label(title).Expanded(open).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start), s.AlignSelf(s.Stretch),
			s.Height(k.Px(k.Dense(24, 28))), s.Gap(k.Px(6)), s.PaddingX(k.Px(6)), s.Radius(k.Px(8)),
			s.Cursor(s.CursorPointer), s.TextColor(t.MutedForeground),
			s.Hover(s.Background(t.Muted.Alpha(0.5)), s.TextColor(t.Foreground)),
		).OnClick(func() {
			a.setWsState(wsID, func(u *workstreamUI) { u.toggleSubagents(key) })
		}).Children(func() {
			ui.Show(func() bool { return runningCount.Get() > 0 }, func() {
				k.Spinner(12, t.Info)
			}, func() {
				k.Icon("git-fork", 12, s.Color{})
			})
			k.Text(title, k.Dense(11, 12), k.Dense(16, 18)).Role(ui.RoleHeading).Style(s.FontWeight(s.Medium), s.SingleLine(true))
			kit.TextOf(k, func() string { return strconv.Itoa(len(subsMemo.Get())) }, k.Dense(11, 12), k.Dense(16, 18)).Style(
				s.TextColor(t.MutedForeground), s.FontFeatures("tnum"),
			)
			k.Icon("chevron-right", 12, s.Color{}).Style(
				s.Rotate(func() float32 {
					if open() {
						return 90
					}
					return 0
				}),
				s.Opacity(func() float32 {
					if !open() {
						return 1
					}
					return 0
				}),
				s.GroupHover(s.Opacity(1)),
				s.GroupFocusWithin(s.Opacity(1)),
			)
		})

		ui.Show(open, func() {
			ui.Column().Key("sublist:"+key).Role(ui.RoleList).Label(title).Style(
				s.Gap(1), s.Margin(0, 0, k.Px(4), k.Px(12)),
				s.BorderWidth(0, 0, 0, 1), s.BorderColor(t.Border.Alpha(0.7)), s.PaddingLeft(k.Px(6)),
			).Children(func() {
				ui.For(subsMemo.Get, func(sub subagentTreeRow) string { return sub.id }, func(initial subagentTreeRow) {
					a.subagentItemRow(initial.id, subsMemo, initial)
				})
			})
		})
	})
}

func (a *App) subagentsToggleAndList(wsID, key string, ownerTitle func() string, subsMemo *ui.Memo[[]subagentTreeRow]) {
	k, t := a.kit, a.kit.T
	open := func() bool { return a.wsStateReactive(wsID).subagentsExpanded(key) }
	labelMemo := ui.NewMemo(func() string {
		subs := subsMemo.Get()
		running := 0
		for _, sub := range subs {
			if sub.hasRun && subagents.IsRunning(sub.run.Status) {
				running++
			}
		}
		label := L("%d subagents", len(subs))
		if len(subs) == 1 {
			label = L("1 subagent")
		}
		if running > 0 {
			label = L("%s · %d running", label, running)
		}
		return label
	})
	a11y := func() string { return L("%s, %s", ownerTitle(), labelMemo.Get()) }

	ui.ButtonBase().Key("subtog:"+key).Label(a11y).Expanded(open).Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start),
		s.Margin(0, 0, k.Px(2), k.Px(24)), s.Height(k.Px(k.Dense(22, 24))),
		s.PaddingX(k.Px(6)), s.Gap(k.Px(5)), s.Radius(k.Px(6)),
		s.Cursor(s.CursorPointer), s.TextColor(t.MutedForeground),
		s.Hover(s.Background(t.Muted.Alpha(0.5)), s.TextColor(t.Foreground)),
	).OnClick(func() {
		a.setWsState(wsID, func(u *workstreamUI) { u.toggleSubagents(key) })
	}).Children(func() {
		k.Icon("chevron-right", 11, s.Color{}).Style(s.Rotate(func() float32 {
			if open() {
				return 90
			}
			return 0
		}))
		k.Icon("git-fork", 11, s.Color{})
		kit.TextOf(k, labelMemo.Get, k.Dense(11, 12), k.Dense(15, 17)).Style(s.SingleLine(true))
	})

	ui.Show(open, func() {
		ui.Column().Key("sublist:"+key).Role(ui.RoleList).Label(a11y).Style(
			s.Gap(1), s.Margin(0, 0, k.Px(4), k.Px(30)),
			s.BorderWidth(0, 0, 0, 1), s.BorderColor(t.Border.Alpha(0.7)), s.PaddingLeft(k.Px(6)),
		).Children(func() {
			ui.For(subsMemo.Get, func(sub subagentTreeRow) string { return sub.id }, func(initial subagentTreeRow) {
				a.subagentItemRow(initial.id, subsMemo, initial)
			})
		})
	})
}

func (a *App) subagentItemRow(subID string, subsMemo *ui.Memo[[]subagentTreeRow], initial subagentTreeRow) {
	k, t := a.kit, a.kit.T
	subMemo := ui.NewMemoFunc(func() subagentTreeRow {
		for _, sub := range subsMemo.Get() {
			if sub.id == subID {
				return sub
			}
		}
		return initial
	}, nil)

	statusText := func() string {
		sub := subMemo.Get()
		switch {
		case sub.hasRun && subagents.IsRunning(sub.run.Status):
			return L("Running")
		case sub.hasRun && sub.run.Status == subagents.Failed:
			return L("Failed")
		case sub.hasRun && sub.run.Status == subagents.Cancelled:
			return L("Stopped")
		case !sub.hasRun:
			return L("Subagent")
		default:
			return L("Completed")
		}
	}

	ui.ButtonBase().Key("sub:"+subID).
		Label(func() string { return listName(subMemo.Get().title, statusText()) }).
		Tooltip(func() string { return subMemo.Get().title }).
		Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start),
			s.Grow(1), s.MinWidth(0), s.Height(k.Px(k.Dense(26, 28))),
			s.PaddingX(k.Px(6)), s.Gap(k.Px(6)), s.Radius(k.Px(6)), s.Cursor(s.CursorPointer),
			s.Hover(s.Background(t.Muted.Alpha(0.55))),
		).
		OnClick(func() { a.Go(Route{Name: "session", SessionID: subID}) }).
		Children(func() {
			type subIcon struct {
				hasRun bool
				status subagents.Status
			}
			ui.Box().Style(s.Width(k.Px(14)), s.Height(k.Px(14)), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
				ui.DynamicOn(func() subIcon {
					sub := subMemo.Get()
					return subIcon{hasRun: sub.hasRun, status: sub.run.Status}
				}, func(si subIcon) {
					switch {
					case si.hasRun && subagents.IsRunning(si.status):
						k.Spinner(11, t.Info).Role(ui.RoleStatus).Label(L("Running"))
					case si.hasRun && si.status == subagents.Completed:
						k.Icon("circle-check", 12, t.Success).Role(ui.RoleImage).Label(L("Completed"))
					case si.hasRun && si.status == subagents.Failed:
						k.Icon("circle-x", 12, t.DestructiveForeground).Role(ui.RoleImage).Label(L("Failed"))
					case si.hasRun && si.status == subagents.Cancelled:
						k.Icon("circle-slash", 12, t.AttentionForeground).Role(ui.RoleImage).Label(L("Stopped"))
					default:
						k.Icon("circle-dashed", 12, t.MutedForeground).Role(ui.RoleImage).Label(L("Subagent"))
					}
				})
			})
			kit.TextOf(k, func() string { return subMemo.Get().title }, k.Dense(11, 12), k.Dense(16, 18)).Style(
				s.TextColor(t.Foreground), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
			ui.Show(func() bool { return !subMemo.Get().at.IsZero() }, func() {
				kit.TextOf(k, func() string { return relativeTime(subMemo.Get().at, a.now()) }, k.Dense(10, 11), k.Dense(14, 16)).Style(
					s.TextColor(t.MutedForeground), s.FontFeatures("tnum"), s.NoShrink(true),
				)
			})
		})
}

func sameListedSlice(a, b []sessions.Summary) bool {
	if len(a) != len(b) || cap(a) != cap(b) {
		return false
	}
	return len(a) == 0 || &a[0] == &b[0]
}

func (a *App) cachedSubagentSummaries(parentID string, listed []sessions.Summary) []sessions.Summary {
	ws := &a.workstreams
	if !ws.subagentBFSSet || !sameListedSlice(listed, ws.subagentBFSSrc) {
		ws.subagentBFS = map[string][]sessions.Summary{}
		ws.subagentBFSSrc = listed
		ws.subagentBFSSet = true
	}
	if found, ok := ws.subagentBFS[parentID]; ok {
		return found
	}
	resolved := a.resolve(parentID)
	callers := []string{parentID}
	if resolved != "" && resolved != parentID {
		callers = append(callers, resolved)
	}
	for _, seed := range slices.Clone(callers) {
		if sel := findSummary(listed, seed); sel != nil {
			for _, cont := range sessions.ContinuationChain(listed, *sel) {
				if !slices.Contains(callers, cont.SessionID) {
					callers = append(callers, cont.SessionID)
				}
			}
		}
	}
	callerSet := map[string]bool{}
	for _, id := range callers {
		callerSet[id] = true
	}
	seen := map[string]bool{}
	var found []sessions.Summary
	// BFS so nested Task subagents under a Worker's subagents stay grouped under that Worker.
	for frontier := callers; len(frontier) > 0; {
		var next []string
		for _, sum := range listed {
			if sum.CallingSessionID == "" || !callerSet[sum.CallingSessionID] || seen[sum.SessionID] {
				continue
			}
			if sessions.IsWorkstreamOrchestrator(sum.Tags) || sessions.IsWorkstreamAgent(sum.Tags) {
				continue
			}
			seen[sum.SessionID] = true
			found = append(found, sum)
			callerSet[sum.SessionID] = true
			next = append(next, sum.SessionID)
		}
		frontier = next
	}
	ws.subagentBFS[parentID] = found
	return found
}

func (a *App) workstreamSubagents(parentID string, listed []sessions.Summary, times map[string]sessions.Times) []subagentTreeRow {
	if parentID == "" || len(listed) == 0 {
		return nil
	}
	found := a.cachedSubagentSummaries(parentID, listed)
	if len(found) == 0 {
		return nil
	}
	out := make([]subagentTreeRow, 0, len(found))
	for _, sum := range found {
		run, ok := a.subagentRun(sum.SessionID)
		if a.workstreams.busy[sum.SessionID] != "" {
			run, ok = subagents.Run{Status: subagents.Running}, true
		}
		var at time.Time
		if ms := sessions.UsedAt(sum, times); ms > 0 {
			at = time.UnixMilli(ms)
		}
		out = append(out, subagentTreeRow{
			id:     sum.SessionID,
			title:  trimOr(sum.Title, L("Subagent")),
			at:     at,
			run:    run,
			hasRun: ok,
		})
	}
	slices.SortStableFunc(out, func(x, y subagentTreeRow) int { return y.at.Compare(x.at) })
	return out
}

const panelPollInterval = 3 * time.Second

type tasksSnapshot struct {
	wsID    string
	have    bool
	reading bool
	unavail bool
	err     string
	list    []gateway.WorkstreamTask
}

func sameTasksSnapshot(a, b tasksSnapshot) bool {
	return a.wsID == b.wsID && a.have == b.have && a.reading == b.reading &&
		a.unavail == b.unavail && a.err == b.err && slices.EqualFunc(a.list, b.list, sameWorkstreamTask)
}

func sameWorkstreamTask(a, b gateway.WorkstreamTask) bool {
	return a.ID == b.ID && a.Title == b.Title && a.Status == b.Status && a.Stage == b.Stage &&
		a.Notes == b.Notes && a.Version == b.Version && slices.Equal(a.Links, b.Links)
}

type tasksCache struct {
	wsID    string
	at      time.Time
	list    []gateway.WorkstreamTask
	have    bool
	reading bool
	unavail bool
	err     string
	gen     uint64
}

func (a *App) loadTasks(wsID string, force bool) {
	ws := &a.workstreams
	tc := &ws.tasks
	gw := a.cfg.Gateway
	if gw == nil || wsID == "" {
		return
	}
	stale := force || !tc.have || tc.wsID != wsID || a.cfg.Now().Sub(tc.at) >= panelPollInterval
	if !stale || tc.reading {
		return
	}
	if tc.wsID != wsID {
		tc.list, tc.have, tc.unavail, tc.err = nil, false, false, ""
	}
	tc.reading = true
	tc.gen++
	gen := tc.gen
	tc.wsID = wsID
	ws.ensure()
	ws.tasksSig.Set(tasksSnapshot{
		wsID: wsID, have: tc.have && tc.wsID == wsID, reading: true, unavail: tc.unavail, err: tc.err, list: tc.list,
	})
	go func() {
		tasks, err := gw.WorkstreamTasks(a.ctx, wsID)
		a.post(func() {
			ws.ensure()
			if tc.gen != gen {
				return
			}
			tc.reading, tc.have, tc.wsID, tc.at = false, true, wsID, a.cfg.Now()
			switch {
			case errors.Is(err, gateway.ErrNotFound):
				tc.unavail, tc.err, tc.list = true, "", nil
			case err != nil:
				tc.unavail, tc.err = false, L("Could not load tasks: %s", err)
			default:
				tc.unavail, tc.err, tc.list = false, "", tasks
			}
			ws.tasksSig.Set(tasksSnapshot{
				wsID: wsID, have: true, reading: false, unavail: tc.unavail, err: tc.err, list: tc.list,
			})
			if ws.pendingEditTaskWS == wsID && ws.pendingEditTaskID != "" {
				target := ws.pendingEditTaskID
				ws.pendingEditTaskWS, ws.pendingEditTaskID = "", ""
				if err == nil {
					for _, tk := range tc.list {
						if tk.ID == target {
							a.openEditTaskDialog(wsID, tk)
							break
						}
					}
				}
			}
		})
	}()
}

func taskStatusTitle(status string) string {
	switch status {
	case "in_progress":
		return L("In progress")
	case "in_review":
		return L("In review")
	case "todo":
		return L("Todo")
	case "done":
		return L("Done")
	case "canceled":
		return L("Canceled")
	}
	return status
}

func (a *App) tasksPanel(wsID string) {
	k, t := a.kit, a.kit.T
	c := ui.Current()
	ws := &a.workstreams
	ws.ensure()

	a.watchWorkstreamPRs(wsID)

	var cancel func()
	alive := true
	ui.OnCleanup(func() {
		alive = false
		if cancel != nil {
			cancel()
			cancel = nil
		}
	})
	var schedule func()
	schedule = func() {
		if !alive || wsID == "" || a.cfg.Gateway == nil {
			return
		}
		cancel = c.After(panelPollInterval, func() {
			if !alive {
				return
			}
			if a.findWorkstream(wsID) != nil {
				a.loadTasks(wsID, false)
				a.pollExperiments(wsID)
			}
			schedule()
		})
	}
	ui.Watch(func() bool {
		return a.workstreamReactive(wsID) != nil && a.cfg.Gateway != nil
	}, func(ready, _ bool) {
		if cancel != nil {
			cancel()
			cancel = nil
		}
		if !ready {
			return
		}
		a.loadTasks(wsID, false)
		schedule()
	})

	empty := func(title, text string) {
		ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(k.Px(2)), s.PaddingX(k.Px(24))).Children(func() {
			k.Text(title, k.Dense(12, 13), k.Dense(18, 20)).Role(ui.RoleStatus).Style(s.FontWeight(s.Medium))
			if text != "" {
				k.Text(text, k.Dense(11, 12), k.Dense(16, 18)).Style(s.TextColor(t.MutedForeground), s.TextAlign(s.Center))
			}
		})
	}

	type tasksViewKind uint8
	const (
		tasksLoading tasksViewKind = iota
		tasksUnavailable
		tasksError
		tasksEmpty
		tasksList
	)
	kindMemo := ui.NewMemo(func() tasksViewKind {
		w := a.workstreamReactive(wsID)
		if w == nil || a.cfg.Gateway == nil {
			return tasksLoading
		}
		snap := ws.tasksSig.Get()
		if !snap.have || snap.wsID != wsID {
			return tasksLoading
		}
		if snap.unavail {
			return tasksUnavailable
		}
		if snap.err != "" && len(snap.list) == 0 {
			return tasksError
		}
		if len(snap.list) == 0 {
			return tasksEmpty
		}
		return tasksList
	})

	queryMemo := ui.NewMemo(func() string {
		return strings.ToLower(strings.TrimSpace(ws.tasksQuerySig.Get()))
	})
	statusMemo := ui.NewMemo(func() string { return ws.tasksStatusSig.Get() })
	agentMemo := ui.NewMemo(func() string { return ws.tasksAgentSig.Get() })
	viewMemo := ui.NewMemo(func() string {
		if ws.tasksViewSig.Get() == "board" {
			return "board"
		}
		return "list"
	})

	filteredMemo := ui.NewMemoFunc(func() []gateway.WorkstreamTask {
		tasks := ws.tasksSig.Get().list
		q, st, ag := queryMemo.Get(), statusMemo.Get(), agentMemo.Get()
		if q == "" && st == "" && ag == "" {
			return tasks
		}
		var out []gateway.WorkstreamTask
		for _, tk := range tasks {
			if a.taskMatches(wsID, tk, q, st, ag) {
				out = append(out, tk)
			}
		}
		return out
	}, nil)

	agentOptsMemo := ui.NewMemoFunc(func() []taskAgentOption {
		return a.taskAgentOptions(wsID, ws.tasksSig.Get().list)
	}, nil)

	hasFilter := func() bool {
		return strings.TrimSpace(ws.tasksQuerySig.Get()) != "" ||
			ws.tasksStatusSig.Get() != "" || ws.tasksAgentSig.Get() != ""
	}
	clearFilters := func() {
		ws.tasksQuerySig.Set("")
		ws.tasksStatusSig.Set("")
		ws.tasksAgentSig.Set("")
	}

	ui.DynamicOn(kindMemo.Get, func(kind tasksViewKind) {
		switch kind {
		case tasksLoading:
			empty(L("Loading tasks…"), "")
		case tasksUnavailable:
			empty(L("Not available for this workstream"), "")
		case tasksError:
			empty(ws.tasksSig.Peek().err, "")
		case tasksEmpty, tasksList:
			ui.Row().Style(
				s.NoShrink(true), s.Height(k.Px(34)), s.PaddingX(k.Px(12)), s.Gap(k.Px(6)),
				s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border.Alpha(0.6)),
			).Children(func() {
				kit.TextOf(k, func() string {
					count := len(ws.tasksSig.Get().list)
					if count == 1 {
						return L("1 task")
					}
					return L("%d tasks", count)
				}, k.Dense(11, 12), 16).Style(s.TextColor(t.MutedForeground), s.Grow(1), s.MinWidth(0))
				if kind == tasksList {
					ui.Box().Style(s.Width(k.Px(k.Dense(100, 112))), s.NoShrink(true)).Children(func() {
						k.SegmentedWith(L("Task view"), func() string { return viewMemo.Get() }, func() []kit.Option {
							return []kit.Option{
								{Value: "list", Label: L("List")},
								{Value: "board", Label: L("Board")},
							}
						}, func(next string) {
							if next == "board" {
								ws.tasksViewSig.Set("board")
							} else {
								ws.tasksViewSig.Set("list")
							}
						})
					})
				}
				k.IconButton("refresh-cw", L("Refresh tasks"), 26).
					Disabled(func() bool { return ws.tasksSig.Get().reading }).
					OnClick(func() {
						a.loadTasks(wsID, true)
						for _, task := range ws.tasksSig.Peek().list {
							if experimentLinks(task) > 0 && ui.Untrack(func() bool { return a.experimentsShown(wsID, task) }) {
								a.loadExperiments(wsID, task.ID, true)
							}
						}
					})
			})
			if kind == tasksEmpty {
				empty(L("No tasks yet"), L("Tasks created by the orchestrator show up here."))
				return
			}
			ui.Row().Style(s.NoShrink(true), s.Padding(k.Px(8), k.Px(12), k.Px(2), k.Px(12))).Children(func() {
				ui.Row().Style(
					s.Grow(1), s.MinWidth(0), s.Radius(k.Px(8)), theme.Border(t.Input), s.Background(t.Background),
					s.Align(s.Center), s.PaddingX(k.Px(8)), s.Gap(k.Px(6)),
				).Children(func() {
					k.Icon("search", 14, t.MutedForeground)
					ui.TextInputBase(ws.tasksQuerySig).Placeholder(L("Search tasks…")).
						Label(L("Search tasks")).Style(
						s.Grow(1), s.MinWidth(0), s.Height(k.Px(k.Dense(30, 34))),
						s.FontSize(k.Px(k.Dense(12, 13))), s.TextColor(t.Foreground),
					)
				})
			})
			ui.Row().Style(
				s.NoShrink(true), s.Padding(k.Px(2), k.Px(12), k.Px(6), k.Px(12)),
				s.Align(s.Center), s.Gap(k.Px(6)), s.Wrap(true),
			).Children(func() {
				k.QuietSelectWith(L("Status"), "", func() string { return statusMemo.Get() }, func() []kit.Option {
					opts := []kit.Option{{Value: "", Label: L("All statuses")}}
					for _, st := range taskStatusOrder {
						opts = append(opts, kit.Option{Value: st, Label: taskStatusTitle(st)})
					}
					return opts
				}, func(next string) { ws.tasksStatusSig.Set(next) })
				k.QuietSelectWith(L("Agent"), "", func() string { return agentMemo.Get() }, func() []kit.Option {
					opts := []kit.Option{{Value: "", Label: L("All agents")}}
					for _, o := range agentOptsMemo.Get() {
						opts = append(opts, kit.Option{Value: o.key, Label: o.label})
					}
					return opts
				}, func(next string) { ws.tasksAgentSig.Set(next) })
				ui.Show(hasFilter, func() {
					ui.ButtonBase().Label(L("Clear filters")).Style(
						s.Direction(s.Horizontal), s.Align(s.Center), s.Height(k.Px(28)), s.PaddingX(k.Px(8)),
						s.Gap(k.Px(4)), s.Radius(k.Px(7)), s.Cursor(s.CursorPointer),
						s.TextColor(t.MutedForeground),
						s.Hover(s.Background(t.Muted), s.TextColor(t.Foreground)),
					).OnClick(clearFilters).Children(func() {
						k.Icon("x", 12, s.Color{})
						k.Text(L("Clear filters"), k.Dense(11, 12), 16).Style(s.FontWeight(s.Medium))
					})
				})
			})
			ui.DynamicOn(viewMemo.Get, func(view string) {
				ui.Dynamic(func() {
					a.workstreamReactive(wsID)
					ws.trackActivity()
					a.currentActivity()
					a.storeMetaRev()
					tasks := filteredMemo.Get()
					if len(tasks) == 0 {
						empty(L("No tasks match your filters"), "")
						return
					}
					if view == "board" {
						a.tasksBoardView(wsID, tasks)
					} else {
						a.tasksListView(wsID, tasks)
					}
				})
			})
		}
	})
}

type remoteGoalSnapshot struct {
	wsID    string
	have    bool
	unavail bool
	file    string
	text    string
}

func sameRemoteGoalSnapshot(a, b remoteGoalSnapshot) bool {
	return a.wsID == b.wsID && a.have == b.have && a.unavail == b.unavail && a.file == b.file && a.text == b.text
}

type remoteGoalCache struct {
	wsID    string
	at      time.Time
	file    string
	text    string
	have    bool
	reading bool
	unavail bool
	gen     uint64
}

func (a *App) loadRemoteGoal(wsID string, force bool) {
	ws := &a.workstreams
	rg := &ws.remoteGoal
	gw := a.cfg.Gateway
	if gw == nil || wsID == "" {
		return
	}
	stale := force || !rg.have || rg.wsID != wsID || a.cfg.Now().Sub(rg.at) >= panelPollInterval
	if !stale || rg.reading {
		return
	}
	rg.reading = true
	rg.gen++
	gen := rg.gen
	rg.wsID = wsID
	go func() {
		entries, err := gw.WorkstreamFiles(a.ctx, wsID, "")
		var picked, content string
		var uerr error
		switch {
		case err != nil:
			uerr = err
		default:
			byPath := map[string]bool{}
			for _, e := range entries {
				byPath[e.Path] = true
			}
			for _, cand := range goalCandidates {
				if byPath[cand] {
					picked = cand
					break
				}
			}
			if picked != "" {
				var res gateway.SharedFileContent
				res, uerr = gw.ReadWorkstreamFile(a.ctx, wsID, picked)
				if uerr == nil {
					if text, ok := sharedFileText(res); ok {
						content = text
					} else {
						picked, uerr = "", nil
					}
				} else if errors.Is(uerr, gateway.ErrNotFound) {
					picked, uerr = "", nil
				}
			}
		}
		a.post(func() {
			ws.ensure()
			if rg.gen != gen {
				return
			}
			rg.reading, rg.have, rg.wsID, rg.at = false, true, wsID, a.cfg.Now()
			if errors.Is(uerr, gateway.ErrNotFound) {
				rg.unavail, rg.file, rg.text = true, "", ""
			} else if uerr == nil {
				rg.unavail, rg.file, rg.text = false, picked, content
			}
			ws.remoteGoalSig.Set(remoteGoalSnapshot{
				wsID: wsID, have: true, unavail: rg.unavail, file: rg.file, text: rg.text,
			})
		})
	}()
}

func (a *App) remoteGoalPanel(wsID string) {
	k, t := a.kit, a.kit.T
	c := ui.Current()
	ws := &a.workstreams
	ws.ensure()

	ws.goalMD.Own = true
	ui.Watch(func() float32 {
		return max(k.Px(200), a.paneRoomWidth(wsID, c)-k.Px(28))
	}, func(room, _ float32) {
		ws.goalMD.SetRoom(room, room)
	})

	var cancel func()
	alive := true
	ui.OnCleanup(func() {
		alive = false
		if cancel != nil {
			cancel()
			cancel = nil
		}
	})
	var schedule func()
	schedule = func() {
		if !alive || wsID == "" || a.cfg.Gateway == nil {
			return
		}
		cancel = c.After(panelPollInterval, func() {
			if !alive {
				return
			}
			if a.findWorkstream(wsID) != nil {
				a.loadRemoteGoal(wsID, false)
			}
			schedule()
		})
	}
	ui.Watch(func() bool {
		return a.workstreamReactive(wsID) != nil && a.cfg.Gateway != nil
	}, func(ready, _ bool) {
		if cancel != nil {
			cancel()
			cancel = nil
		}
		if !ready {
			return
		}
		a.loadRemoteGoal(wsID, false)
		schedule()
	})

	empty := func(title, text string) {
		ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(k.Px(2)), s.PaddingX(k.Px(24))).Children(func() {
			k.Text(title, k.Dense(12, 13), k.Dense(18, 20)).Role(ui.RoleStatus).Style(s.FontWeight(s.Medium))
			if text != "" {
				k.Text(text, k.Dense(11, 12), k.Dense(16, 18)).Style(s.TextColor(t.MutedForeground), s.TextAlign(s.Center))
			}
		})
	}

	type goalViewKind uint8
	const (
		goalUnavailable goalViewKind = iota
		goalLoading
		goalEmpty
		goalReady
	)
	kindMemo := ui.NewMemo(func() goalViewKind {
		w := a.workstreamReactive(wsID)
		if w == nil || a.cfg.Gateway == nil {
			return goalUnavailable
		}
		snap := ws.remoteGoalSig.Get()
		if !snap.have || snap.wsID != wsID {
			return goalLoading
		}
		if snap.unavail {
			return goalUnavailable
		}
		if snap.file == "" || strings.TrimSpace(snap.text) == "" {
			return goalEmpty
		}
		return goalReady
	})

	ui.DynamicOn(kindMemo.Get, func(kind goalViewKind) {
		switch kind {
		case goalUnavailable:
			empty(L("Not available for this workstream"), "")
		case goalLoading:
			return
		case goalEmpty:
			empty(L("No plan yet"), L("The orchestrator’s plan.md in the shared folder shows up here."))
		case goalReady:
			fileFn := func() string { return ws.remoteGoalSig.Get().file }
			ui.Row().Style(
				s.NoShrink(true), s.Height(k.Px(36)), s.PaddingX(k.Px(12)), s.Gap(k.Px(8)),
				s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border.Alpha(0.6)),
			).Children(func() {
				k.Icon("file-text", 14, t.MutedForeground)
				kit.TextOf(k, fileFn, k.Dense(12, 13), 18).Style(
					s.FontWeight(s.Medium), s.TextColor(t.Foreground), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
			})
			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(k.Px(12), k.Px(14), k.Px(16), k.Px(14))).Children(func() {
				markdown.View(func() string { return ws.remoteGoalSig.Get().text }, ws.goalMD.Options(k, sessionview.MarkdownStyle{Size: 13}))
			})
		}
	})
}

// goalPanel is the Goal tab: renders plan.md (or PLAN.md / promise.md)
// from the Workstream's shared folder, or an empty state when absent.
func (a *App) goalPanel(wsID string) {
	if a.following() {
		a.remoteGoalPanel(wsID)
		return
	}
	k, t := a.kit, a.kit.T
	c := ui.Current()
	ws := &a.workstreams
	ws.ensure()

	dirMemo := ui.NewMemo(func() string {
		if a.following() {
			return ""
		}
		if w := a.workstreamReactive(wsID); w != nil {
			return w.SharedFolder
		}
		return ""
	})

	ws.goalMD.Own = true
	ui.Watch(func() float32 {
		return max(k.Px(200), a.paneRoomWidth(wsID, c)-k.Px(28))
	}, func(room, _ float32) {
		ws.goalMD.SetRoom(room, room)
	})

	// Background poll scoped to goalPanel's mounted lifetime (no render-time polling).
	var cancel func()
	alive := true
	ui.OnCleanup(func() {
		alive = false
		if cancel != nil {
			cancel()
			cancel = nil
		}
	})
	var schedule func(dir string)
	schedule = func(dir string) {
		if !alive || dir == "" {
			return
		}
		cancel = c.After(panelPollInterval, func() {
			if !alive || dirMemo.Peek() != dir {
				return
			}
			a.loadGoal(dir, false)
			schedule(dir)
		})
	}
	ui.Watch(dirMemo.Get, func(dir, _ string) {
		if cancel != nil {
			cancel()
			cancel = nil
		}
		if dir == "" {
			return
		}
		a.loadGoal(dir, false)
		schedule(dir)
	})

	empty := func(title, text string) {
		ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(k.Px(2)), s.PaddingX(k.Px(24))).Children(func() {
			k.Text(title, k.Dense(12, 13), k.Dense(18, 20)).Role(ui.RoleStatus).Style(s.FontWeight(s.Medium))
			if text != "" {
				k.Text(text, k.Dense(11, 12), k.Dense(16, 18)).Style(s.TextColor(t.MutedForeground), s.TextAlign(s.Center))
			}
		})
	}

	type goalViewKind uint8
	const (
		goalUnavailable goalViewKind = iota
		goalLoading
		goalEmpty
		goalReady
	)
	kindMemo := ui.NewMemo(func() goalViewKind {
		dir := dirMemo.Get()
		if dir == "" {
			return goalUnavailable
		}
		snap := ws.goalSig.Get()
		if !snap.have || snap.dir != dir {
			return goalLoading
		}
		if snap.doc.file == "" || strings.TrimSpace(snap.doc.text) == "" {
			return goalEmpty
		}
		return goalReady
	})

	ui.DynamicOn(kindMemo.Get, func(kind goalViewKind) {
		switch kind {
		case goalUnavailable:
			empty(L("Not available for this workstream"), "")
		case goalLoading:
			return
		case goalEmpty:
			empty(L("No plan yet"), L("The orchestrator’s plan.md in the shared folder shows up here."))
		case goalReady:
			fileFn := func() string { return ws.goalSig.Get().doc.file }
			ui.Row().Style(
				s.NoShrink(true), s.Height(k.Px(36)), s.PaddingX(k.Px(12)), s.Gap(k.Px(8)),
				s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border.Alpha(0.6)),
			).Children(func() {
				k.Icon("file-text", 14, t.MutedForeground)
				kit.TextOf(k, fileFn, k.Dense(12, 13), 18).Style(
					s.FontWeight(s.Medium), s.TextColor(t.Foreground), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
				if a.cfg.OpenPath != nil {
					k.IconButton("arrow-up-right", L("Open"), 28).
						Label(func() string { return L("Open %s", fileFn()) }).
						OnClick(func() {
							p := ws.goalSig.Peek().doc.fullPath
							if p != "" {
								go func() { _ = a.cfg.OpenPath(p) }()
							}
						})
				}
			})
			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(k.Px(12), k.Px(14), k.Px(16), k.Px(14))).Children(func() {
				markdown.View(func() string { return ws.goalSig.Get().doc.text }, ws.goalMD.Options(k, sessionview.MarkdownStyle{Size: 13}))
			})
		}
	})
}

var goalCandidates = []string{"plan.md", "PLAN.md", "promise.md"}

type goalSnapshot struct {
	dir  string
	have bool
	doc  goalDoc
}

type goalCache struct {
	dir      string
	at       time.Time
	file     string
	fullPath string
	modTime  time.Time
	size     int64
	text     string
	have     bool
	reading  bool
}

type goalDoc struct {
	file, fullPath string
	modTime        time.Time
	size           int64
	text           string
}

func (a *App) loadGoal(dir string, force bool) {
	gc := &a.workstreams.goal
	stale := force || !gc.have || gc.dir != dir || a.cfg.Now().Sub(gc.at) >= panelPollInterval
	if !stale || gc.reading {
		return
	}
	gc.reading = true
	prevPath, prevMod, prevSize := gc.fullPath, gc.modTime, gc.size
	prevFile, prevText := gc.file, gc.text
	go func() {
		doc := readGoalDoc(dir, prevPath, prevMod, prevSize, prevFile, prevText)
		a.post(func() {
			a.workstreams.ensure()
			gc.reading, gc.have = false, true
			gc.dir, gc.at = dir, a.cfg.Now()
			gc.file, gc.fullPath, gc.modTime, gc.size, gc.text = doc.file, doc.fullPath, doc.modTime, doc.size, doc.text
			a.workstreams.goalSig.Set(goalSnapshot{dir: dir, have: true, doc: doc})
		})
	}()
}

func readGoalDoc(dir, prevPath string, prevMod time.Time, prevSize int64, prevFile, prevText string) goalDoc {
	for _, name := range goalCandidates {
		p := filepath.Join(dir, name)
		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			continue
		}
		if p == prevPath && info.ModTime().Equal(prevMod) && info.Size() == prevSize && prevFile == name {
			return goalDoc{file: name, fullPath: p, modTime: info.ModTime(), size: info.Size(), text: prevText}
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return goalDoc{}
		}
		return goalDoc{file: name, fullPath: p, modTime: info.ModTime(), size: info.Size(), text: string(b)}
	}
	return goalDoc{}
}

type remoteFilesSnapshot struct {
	wsID    string
	have    bool
	reading bool
	unavail bool
	err     string
	list    []gateway.SharedFileEntry
}

func sameRemoteFilesSnapshot(a, b remoteFilesSnapshot) bool {
	return a.wsID == b.wsID && a.have == b.have && a.reading == b.reading &&
		a.unavail == b.unavail && a.err == b.err && slices.Equal(a.list, b.list)
}

type remoteFilesCache struct {
	wsID    string
	at      time.Time
	list    []gateway.SharedFileEntry
	have    bool
	reading bool
	unavail bool
	err     string
	gen     uint64
}

func (a *App) loadRemoteFiles(wsID string, force bool) {
	ws := &a.workstreams
	rf := &ws.remoteFiles
	gw := a.cfg.Gateway
	if gw == nil || wsID == "" {
		return
	}
	stale := force || !rf.have || rf.wsID != wsID || a.cfg.Now().Sub(rf.at) >= panelPollInterval
	if !stale || rf.reading {
		return
	}
	rf.reading = true
	rf.gen++
	gen := rf.gen
	rf.wsID = wsID
	ws.ensure()
	ws.remoteFilesSig.Set(remoteFilesSnapshot{
		wsID: wsID, have: rf.have && rf.wsID == wsID, reading: true, unavail: rf.unavail, err: rf.err, list: rf.list,
	})
	go func() {
		entries, err := gw.WorkstreamFiles(a.ctx, wsID, "")
		a.post(func() {
			ws.ensure()
			if rf.gen != gen {
				return
			}
			rf.reading, rf.have, rf.wsID, rf.at = false, true, wsID, a.cfg.Now()
			switch {
			case errors.Is(err, gateway.ErrNotFound):
				rf.unavail, rf.err, rf.list = true, "", nil
			case err != nil:
				rf.unavail, rf.err = false, L("Could not load files: %s", err)
			default:
				rf.unavail, rf.err, rf.list = false, "", entries
			}
			ws.remoteFilesSig.Set(remoteFilesSnapshot{
				wsID: wsID, have: true, reading: false, unavail: rf.unavail, err: rf.err, list: rf.list,
			})
		})
	}()
}

func (a *App) openRemoteFilePreview(wsID, rel string) {
	gw := a.cfg.Gateway
	if gw == nil || wsID == "" || rel == "" {
		return
	}
	ws := &a.workstreams
	ws.ensure()
	ws.filePreviewGen++
	gen := ws.filePreviewGen
	ws.filePreview = &filePreviewState{
		wsID:      wsID,
		path:      rel,
		localPath: a.localSharedFilePath(wsID, rel),
		zoomCtl:   sessionview.NewZoomController(),
		loading:   true,
		gen:       gen,
	}
	ws.filePreviewVerSig.Set(ws.filePreviewVerSig.Peek() + 1)
	ws.filePreviewOpenSig.Set(true)
	go func() {
		res, err := gw.ReadWorkstreamFile(a.ctx, wsID, rel)
		tooLarge := err != nil && workstreamFileTooLarge(err)
		var kind filePreviewKind
		var content string
		var bm *ui.Bitmap
		imageFailed := false
		if err == nil {
			switch {
			case isWorkstreamImagePath(rel):
				data, derr := decodeSharedFileContent(res)
				if derr == nil {
					bm, derr = decodeWorkstreamImage(data)
				}
				if derr != nil {
					imageFailed = true
				} else {
					kind = filePreviewImage
				}
			default:
				if text, ok := sharedFileText(res); ok {
					kind = filePreviewText
					content = text
				} else {
					kind = filePreviewBinary
				}
			}
		} else if tooLarge {
			kind = filePreviewBinary
		}
		a.post(func() {
			cur := ws.filePreview
			if cur == nil || cur.gen != gen {
				return
			}
			cur.loading = false
			switch {
			case err != nil && !tooLarge:
				cur.err = L("Could not read file: %s", err)
			case imageFailed:
				cur.err = L("Failed to load image")
			default:
				cur.kind, cur.content, cur.image = kind, content, bm
				if kind == filePreviewImage && bm != nil && cur.zoomCtl != nil {
					w, h := bm.Size()
					cur.zoomCtl.SetContent(float32(w), float32(h))
				}
			}
			ws.filePreviewVerSig.Set(ws.filePreviewVerSig.Peek() + 1)
		})
	}()
}

func (a *App) remoteFilesPanel(wsID string) {
	k, t := a.kit, a.kit.T
	c := ui.Current()
	ws := &a.workstreams
	ws.ensure()

	queryMemo := ui.NewMemo(func() string {
		return strings.ToLower(strings.TrimSpace(ws.fileQuerySig.Get()))
	})

	var cancel func()
	alive := true
	ui.OnCleanup(func() {
		alive = false
		if cancel != nil {
			cancel()
			cancel = nil
		}
	})
	var schedule func()
	schedule = func() {
		if !alive || wsID == "" || a.cfg.Gateway == nil {
			return
		}
		cancel = c.After(panelPollInterval, func() {
			if !alive {
				return
			}
			if a.findWorkstream(wsID) != nil {
				a.loadRemoteFiles(wsID, false)
			}
			schedule()
		})
	}
	ui.Watch(func() bool {
		return a.workstreamReactive(wsID) != nil && a.cfg.Gateway != nil
	}, func(ready, _ bool) {
		if cancel != nil {
			cancel()
			cancel = nil
		}
		if !ready {
			return
		}
		a.loadRemoteFiles(wsID, false)
		schedule()
	})

	empty := func(title, text string) {
		ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(k.Px(2)), s.PaddingX(k.Px(24))).Children(func() {
			k.Text(title, k.Dense(12, 13), k.Dense(18, 20)).Role(ui.RoleStatus).Style(s.FontWeight(s.Medium))
			if text != "" {
				k.Text(text, k.Dense(11, 12), k.Dense(16, 18)).Style(s.TextColor(t.MutedForeground), s.TextAlign(s.Center))
			}
		})
	}

	ui.Show(func() bool { return a.workstreamReactive(wsID) == nil || a.cfg.Gateway == nil }, func() {
		empty(L("Not available for this workstream"), "")
	}, func() {
		ui.Column().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Row().Style(s.NoShrink(true), s.Padding(k.Px(10), k.Px(12), k.Px(6), k.Px(12))).Children(func() {
				ui.Row().Style(
					s.Grow(1), s.MinWidth(0), s.Radius(k.Px(8)), theme.Border(t.Input), s.Background(t.Background),
					s.Align(s.Center), s.PaddingX(k.Px(8)), s.Gap(k.Px(6)),
				).Children(func() {
					k.Icon("search", 14, t.MutedForeground)
					ui.TextInputBase(ws.fileQuerySig).Placeholder(L("Search files")).
						Label(L("Search files")).Style(
						s.Grow(1), s.MinWidth(0), s.Height(k.Px(k.Dense(30, 34))),
						s.FontSize(k.Px(k.Dense(12, 13))), s.TextColor(t.Foreground),
					)
				})
			})

			filteredMemo := ui.NewMemoFunc(func() []sharedFile {
				snap := ws.remoteFilesSig.Get()
				q := queryMemo.Get()
				var files []sharedFile
				for _, ent := range snap.list {
					if ent.IsDir {
						continue
					}
					if q != "" && !strings.Contains(strings.ToLower(ent.Path), q) {
						continue
					}
					var mt time.Time
					if ent.ModifiedAtMs > 0 {
						mt = time.UnixMilli(ent.ModifiedAtMs)
					}
					files = append(files, sharedFile{rel: filepath.FromSlash(ent.Path), modTime: mt})
				}
				return files
			}, nil)

			type filesViewKind uint8
			const (
				filesLoading filesViewKind = iota
				filesUnavailable
				filesError
				filesEmpty
				filesNoMatch
				filesTree
			)
			kindMemo := ui.NewMemo(func() filesViewKind {
				snap := ws.remoteFilesSig.Get()
				if !snap.have || snap.wsID != wsID {
					return filesLoading
				}
				if snap.unavail {
					return filesUnavailable
				}
				if snap.err != "" && len(snap.list) == 0 {
					return filesError
				}
				if len(filteredMemo.Get()) == 0 {
					if queryMemo.Get() != "" {
						return filesNoMatch
					}
					return filesEmpty
				}
				return filesTree
			})

			treeMemo := ui.NewMemoFunc(func() *fileTreeNode {
				return buildFileTree(filteredMemo.Get())
			}, nil)

			ui.Column().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.DynamicOn(kindMemo.Get, func(kind filesViewKind) {
					switch kind {
					case filesLoading:
						return
					case filesUnavailable:
						empty(L("Not available for this workstream"), "")
					case filesError:
						empty(ws.remoteFilesSig.Peek().err, "")
					case filesNoMatch:
						empty(L("No files match your search"), "")
					case filesEmpty:
						empty(L("No shared files yet"), L("Files the workstream’s agents save to its shared folder show up here."))
					case filesTree:
						ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(0, k.Px(8), k.Px(12), k.Px(8))).Children(func() {
							ui.Column().Role(ui.RoleList).Label(L("Files")).Style(s.Gap(1)).Children(func() {
								ui.Dynamic(func() {
									tree := treeMemo.Get()
									a.renderFileTree(wsID, tree, 0, func() bool { return queryMemo.Get() != "" })
								})
							})
						})
					}
				})
			})
		})
	})
}

// filesPanel is the Files tab: the Workstream's shared folder, searched by
// name. Reads local folder or remote shared folder via Gateway.
func (a *App) filesPanel(wsID string) {
	if a.following() {
		a.remoteFilesPanel(wsID)
		return
	}
	k, t := a.kit, a.kit.T
	c := ui.Current()
	ws := &a.workstreams
	ws.ensure()

	dirMemo := ui.NewMemo(func() string {
		if a.following() {
			return ""
		}
		if w := a.workstreamReactive(wsID); w != nil {
			return w.SharedFolder
		}
		return ""
	})
	queryMemo := ui.NewMemo(func() string {
		return strings.ToLower(strings.TrimSpace(ws.fileQuerySig.Get()))
	})

	type filesKey struct {
		dir   string
		query string
	}
	var cancel func()
	alive := true
	ui.OnCleanup(func() {
		alive = false
		if cancel != nil {
			cancel()
			cancel = nil
		}
	})
	var schedule func(fk filesKey)
	schedule = func(fk filesKey) {
		if !alive || fk.dir == "" {
			return
		}
		cancel = c.After(panelPollInterval, func() {
			if !alive {
				return
			}
			cur := filesKey{dir: dirMemo.Peek(), query: queryMemo.Peek()}
			if cur != fk {
				return
			}
			a.loadSharedFiles(fk.dir, fk.query, false)
			schedule(fk)
		})
	}
	ui.Watch(func() filesKey {
		return filesKey{dir: dirMemo.Get(), query: queryMemo.Get()}
	}, func(fk, prev filesKey) {
		if cancel != nil {
			cancel()
			cancel = nil
		}
		if fk.dir == "" {
			return
		}
		a.loadSharedFiles(fk.dir, fk.query, fk != prev)
		schedule(fk)
	})

	empty := func(title, text string) {
		ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(k.Px(2)), s.PaddingX(k.Px(24))).Children(func() {
			k.Text(title, k.Dense(12, 13), k.Dense(18, 20)).Role(ui.RoleStatus).Style(s.FontWeight(s.Medium))
			if text != "" {
				k.Text(text, k.Dense(11, 12), k.Dense(16, 18)).Style(s.TextColor(t.MutedForeground), s.TextAlign(s.Center))
			}
		})
	}

	ui.Show(func() bool { return dirMemo.Get() == "" }, func() {
		empty(L("Not available for this workstream"), "")
	}, func() {
		ui.Column().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Row().Style(s.NoShrink(true), s.Padding(k.Px(10), k.Px(12), k.Px(6), k.Px(12))).Children(func() {
				ui.Row().Style(
					s.Grow(1), s.MinWidth(0), s.Radius(k.Px(8)), theme.Border(t.Input), s.Background(t.Background),
					s.Align(s.Center), s.PaddingX(k.Px(8)), s.Gap(k.Px(6)),
				).Children(func() {
					k.Icon("search", 14, t.MutedForeground)
					ui.TextInputBase(ws.fileQuerySig).Placeholder(L("Search files")).
						Label(L("Search files")).Style(
						s.Grow(1), s.MinWidth(0), s.Height(k.Px(k.Dense(30, 34))),
						s.FontSize(k.Px(k.Dense(12, 13))), s.TextColor(t.Foreground),
					)
				})
			})

			type filesViewKind uint8
			const (
				filesLoading filesViewKind = iota
				filesEmpty
				filesNoMatch
				filesTree
			)
			kindMemo := ui.NewMemo(func() filesViewKind {
				dir := dirMemo.Get()
				snap := ws.filesSig.Get()
				if !snap.have || snap.dir != dir {
					return filesLoading
				}
				if len(snap.list) == 0 {
					if queryMemo.Get() != "" {
						return filesNoMatch
					}
					return filesEmpty
				}
				return filesTree
			})

			treeMemo := ui.NewMemoFunc(func() *fileTreeNode {
				snap := ws.filesSig.Get()
				return buildFileTree(snap.list)
			}, nil)

			ui.Column().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.DynamicOn(kindMemo.Get, func(kind filesViewKind) {
					switch kind {
					case filesLoading:
						return
					case filesNoMatch:
						empty(L("No files match your search"), "")
					case filesEmpty:
						empty(L("No shared files yet"), L("Files the workstream’s agents save to its shared folder show up here."))
					case filesTree:
						ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(0, k.Px(8), k.Px(12), k.Px(8))).Children(func() {
							ui.Column().Role(ui.RoleList).Label(L("Files")).Style(s.Gap(1)).Children(func() {
								ui.Dynamic(func() {
									dir := dirMemo.Get()
									tree := treeMemo.Get()
									a.renderFileTree(dir, tree, 0, func() bool { return queryMemo.Get() != "" })
								})
							})
						})
					}
				})
			})
		})
	})
}

type fileTreeNode struct {
	name      string
	path      string
	dirs      []*fileTreeNode
	files     []sharedFile
	fileCount int
}

func buildFileTree(files []sharedFile) *fileTreeNode {
	root := &fileTreeNode{}
	dirMap := map[string]*fileTreeNode{"": root}
	ensureDir := func(relDir string) *fileTreeNode {
		if n, ok := dirMap[relDir]; ok {
			return n
		}
		parts := strings.Split(filepath.ToSlash(relDir), "/")
		cur := root
		var acc string
		for _, p := range parts {
			if p == "" || p == "." {
				continue
			}
			if acc == "" {
				acc = p
			} else {
				acc += "/" + p
			}
			child, ok := dirMap[acc]
			if !ok {
				child = &fileTreeNode{name: p, path: acc}
				dirMap[acc] = child
				cur.dirs = append(cur.dirs, child)
			}
			cur = child
		}
		return cur
	}
	for _, f := range files {
		slash := filepath.ToSlash(f.rel)
		dir := filepath.ToSlash(filepath.Dir(slash))
		if dir == "." {
			dir = ""
		}
		parent := ensureDir(dir)
		parent.files = append(parent.files, f)
	}
	var finalize func(*fileTreeNode) int
	finalize = func(n *fileTreeNode) int {
		slices.SortFunc(n.dirs, func(x, y *fileTreeNode) int {
			return cmp.Compare(strings.ToLower(x.name), strings.ToLower(y.name))
		})
		slices.SortFunc(n.files, func(x, y sharedFile) int {
			return y.modTime.Compare(x.modTime)
		})
		total := len(n.files)
		for _, d := range n.dirs {
			total += finalize(d)
		}
		n.fileCount = total
		return total
	}
	finalize(root)
	return root
}

func (a *App) renderFileTree(rootDir string, node *fileTreeNode, depth int, forceOpen func() bool) {
	k, t := a.kit, a.kit.T
	ws := &a.workstreams
	ws.ensure()
	for _, d := range node.dirs {
		d := d
		dirKey := rootDir + "\x00" + d.path
		open := func() bool { return forceOpen() || ws.expandedDirsSet.Has(dirKey) }
		ui.Column().Key("dir:" + d.path).Children(func() {
			ui.ButtonBase().Label(d.name).Expanded(open).Style(
				s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start),
				s.Grow(1), s.MinWidth(0), s.Height(k.Px(k.Dense(28, 32))),
				s.Padding(0, k.Px(8), 0, k.Px(8+float32(depth)*14)), s.Gap(k.Px(6)),
				s.Radius(k.Px(8)), s.Cursor(s.CursorPointer),
				s.Hover(s.Background(t.Muted.Alpha(0.6))),
			).OnClick(func() {
				ws.expandedDirsSet.Toggle(dirKey)
			}).Children(func() {
				k.Icon("chevron-right", 12, t.MutedForeground).Style(s.Rotate(func() float32 {
					if open() {
						return 90
					}
					return 0
				}))
				k.DynamicIcon(func() string {
					if open() {
						return "folder-open"
					}
					return "folder"
				}, 14, t.MutedForeground)
				k.Text(d.name, k.Dense(12, 13), k.Dense(18, 19.5)).Style(
					s.FontWeight(s.Medium), s.TextColor(t.Foreground), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
				k.Text(strconv.Itoa(d.fileCount), k.Dense(10, 11), k.Dense(15, 16.5)).Style(
					s.TextColor(t.MutedForeground), s.FontFeatures("tnum"), s.NoShrink(true),
				)
			})
			ui.Show(open, func() {
				a.renderFileTree(rootDir, d, depth+1, forceOpen)
			})
		})
	}
	for _, f := range node.files {
		a.fileTreeRow(rootDir, f, depth)
	}
}

// sharedFile is a file of the shared folder, by its path under it.
type sharedFile struct {
	rel     string
	modTime time.Time
}

type filesSnapshot struct {
	dir, query string
	have       bool
	list       []sharedFile
}

// filesCache is the last read of a shared folder.
type filesCache struct {
	dir, query string
	at         time.Time
	have       bool
	reading    bool
	// reads counts the folder's reads, for a test of how often they are.
	reads int
}

// loadSharedFiles reads the shared folder in the background at most once a second
// unless dir or query changed.
func (a *App) loadSharedFiles(dir, query string, force bool) {
	fc := &a.workstreams.files
	stale := force || !fc.have || fc.dir != dir || fc.query != query || a.cfg.Now().Sub(fc.at) >= panelPollInterval
	if !stale || fc.reading {
		return
	}
	fc.reading = true
	fc.reads++
	go func() {
		found := sharedFiles(dir, query)
		a.post(func() {
			a.workstreams.ensure()
			fc.reading, fc.have = false, true
			fc.dir, fc.query, fc.at = dir, query, a.cfg.Now()
			a.workstreams.filesSig.Set(filesSnapshot{dir: dir, query: query, have: true, list: found})
		})
	}()
}

// sharedFiles lists the files under dir whose path has query, newest first,
// at most maxSharedFiles of them: all are read before the newest are kept.
func sharedFiles(dir, query string) []sharedFile {
	var out []sharedFile
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") && path != dir {
				return filepath.SkipDir
			}
			return nil
		}
		rel, rerr := filepath.Rel(dir, path)
		if rerr != nil || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		if query != "" && !strings.Contains(strings.ToLower(rel), query) {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		out = append(out, sharedFile{rel: rel, modTime: info.ModTime()})
		return nil
	})
	slices.SortFunc(out, func(x, y sharedFile) int { return y.modTime.Compare(x.modTime) })
	return out[:min(len(out), maxSharedFiles)]
}

const maxSharedFiles = 500

// fileTreeRow is a shared file's row in the folder tree: it opens in the app that takes it.
func (a *App) fileTreeRow(dir string, f sharedFile, depth int) {
	k, t := a.kit, a.kit.T
	name := filepath.Base(f.rel)
	ui.Row().Key(f.rel).Role(ui.RoleListItem).Children(func() {
		ui.ButtonBase().Label(f.rel).Tooltip(f.rel).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start),
			s.Grow(1), s.MinWidth(0), s.Height(k.Px(k.Dense(28, 32))),
			s.Padding(0, k.Px(8), 0, k.Px(8+float32(depth)*14)), s.Gap(k.Px(8)),
			s.Radius(k.Px(8)), s.Cursor(s.CursorPointer),
			s.Hover(s.Background(t.Muted.Alpha(0.6))),
		).OnClick(func() {
			if a.following() {
				a.openRemoteFilePreview(dir, filepath.ToSlash(f.rel))
			} else if a.cfg.OpenPath != nil {
				path := filepath.Join(dir, f.rel)
				go func() { _ = a.cfg.OpenPath(path) }()
			}
		}).Children(func() {
			k.Icon("file-text", 14, t.MutedForeground)
			k.Text(name, k.Dense(12, 13), k.Dense(18, 19.5)).Style(
				s.TextColor(t.Foreground), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
			kit.TextOf(k, func() string { return relativeTime(f.modTime, a.now()) }, k.Dense(10, 11), k.Dense(15, 16.5)).Style(
				s.TextColor(t.MutedForeground), s.FontFeatures("tnum"), s.NoShrink(true),
			)
		})
	})
}

// sessionOf is Session id as the Store has it, nil when it is not loaded.
func (a *App) sessionOf(id string) *session.Session {
	if a.ctl == nil {
		return nil
	}
	return a.ctl.Store().Session(id)
}

package app

import (
	"encoding/json"
	"math"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
)

// The side panel's tabs.
const (
	panelAgents = "agents"
	panelTasks  = "tasks"
	panelGoal   = "goal"
	panelLedger = "ledger"
	panelPRs    = "prs"
	panelFiles  = "files"
)

// workstreamUI is what the window keeps of one Workstream's page between
// runs: the agent tabs open beside the orchestrator's, the one shown ("" for
// the orchestrator's), and the side panel.
type workstreamUI struct {
	Tabs   []string `json:"tabs,omitempty"`
	Active string   `json:"active,omitempty"`
	// Panel is the side panel's tab, Agents when empty; Closed is the
	// panel put away, which the orchestrator's page opens by default.
	Panel  string `json:"panel,omitempty"`
	Closed bool   `json:"closed,omitempty"`
	// Expanded fills the main area with the panel, hiding the chat column.
	Expanded bool `json:"expanded,omitempty"`
	// ArchivedOpen unfolds the panel's archived agents; Folded are the other
	// groups the user folded; SubagentsOpen lists agents whose Task
	// subagents tree is expanded (collapsed by default).
	ArchivedOpen  bool     `json:"archivedOpen,omitempty"`
	Folded        []string `json:"folded,omitempty"`
	SubagentsOpen []string `json:"subagentsOpen,omitempty"`
}

// folded is whether the panel keeps group folded: the archived agents until
// opened, any other group once folded.
func (u workstreamUI) folded(group string) bool {
	if group == "archived" {
		return !u.ArchivedOpen
	}
	return slices.Contains(u.Folded, group)
}

// toggleFold folds group, or unfolds it.
func (u *workstreamUI) toggleFold(group string) {
	if group == "archived" {
		u.ArchivedOpen = !u.ArchivedOpen
		return
	}
	if i := slices.Index(u.Folded, group); i >= 0 {
		u.Folded = slices.Delete(u.Folded, i, i+1)
		return
	}
	u.Folded = append(u.Folded, group)
}

func (u workstreamUI) subagentsExpanded(id string) bool {
	return slices.Contains(u.SubagentsOpen, id)
}

func (u *workstreamUI) toggleSubagents(id string) {
	if i := slices.Index(u.SubagentsOpen, id); i >= 0 {
		u.SubagentsOpen = slices.Delete(u.SubagentsOpen, i, i+1)
		return
	}
	u.SubagentsOpen = append(u.SubagentsOpen, id)
}

func (u workstreamUI) panel() string {
	switch u.Panel {
	case panelTasks:
		return panelTasks
	case panelFiles:
		return panelFiles
	case panelGoal:
		return panelGoal
	case panelLedger:
		return panelLedger
	case panelPRs:
		return panelPRs
	}
	return panelAgents
}

// wsState is the saved state of Workstream id's page (non-tracking, safe on zero-value App).
func (a *App) wsState(id string) workstreamUI {
	ws := &a.workstreams
	if raw := prefs.WorkstreamUI.Get(a.prefs); ws.ui == nil || raw != ws.uiRaw {
		ws.ui = map[string]workstreamUI{}
		_ = json.Unmarshal([]byte(raw), &ws.ui)
		if ws.ui == nil {
			ws.ui = map[string]workstreamUI{}
		}
		ws.uiRaw = raw
	}
	return ws.ui[id]
}

// wsStateReactive reads the saved state of Workstream id reactively.
func (a *App) wsStateReactive(id string) workstreamUI {
	a.workstreams.ensure()
	a.workstreams.wsUIVerSig.Get()
	a.prefsRev()
	return a.wsState(id)
}

// setWsState changes the saved state of Workstream id's page.
func (a *App) setWsState(id string, change func(*workstreamUI)) {
	ws := &a.workstreams
	u := a.wsState(id)
	change(&u)
	if u.Active != "" && !slices.Contains(u.Tabs, u.Active) {
		u.Active = ""
	}
	if len(u.Tabs) == 0 && u.Panel == "" && !u.Closed && !u.Expanded && !u.ArchivedOpen && len(u.Folded) == 0 && len(u.SubagentsOpen) == 0 {
		delete(ws.ui, id)
	} else {
		ws.ui[id] = u
	}
	b, _ := json.Marshal(ws.ui)
	ws.uiRaw = string(b)
	prefs.WorkstreamUI.Set(a.prefs, ws.uiRaw)
	ws.bumpWSUI()
	if a.prefsRevSig != nil {
		a.syncPrefs()
	}
}

// sessionWorkstream is the Workstream Session id belongs to, its role in it
// and, for an agent, its orchestrator, as the list tags it.
func (a *App) sessionWorkstream(id string) (wsID, role, orchestrator string) {
	a.mu.Lock()
	sel := findSummary(a.listed, id)
	a.mu.Unlock()
	if sel == nil {
		return "", "", ""
	}
	return sessions.Workstream(sel.Tags)
}

// orchestratorSession is the newest Session of Workstream wsID's
// orchestrator, "" when neither the list nor the records name one.
func (a *App) orchestratorSession(wsID string) string {
	for _, m := range a.workstreams.members {
		if id, role, _ := sessions.Workstream(m.Tags); id == wsID && role == sessions.WorkstreamOrchestrator {
			return a.resolve(m.SessionID)
		}
	}
	if w := a.findWorkstream(wsID); w != nil && w.OrchestratorID != "" {
		return a.resolve(w.OrchestratorID)
	}
	return ""
}

func (a *App) orchestratorSummaryNow(orchID string) sessions.Summary {
	if sel := findSummary(a.listedNow(), orchID); sel != nil {
		return *sel
	}
	return sessions.Summary{SessionID: orchID}
}

func (a *App) orchestratorSummaryReactive(orchID string, fallback sessions.Summary) sessions.Summary {
	if sel := findSummary(a.allListed(), orchID); sel != nil {
		return *sel
	}
	return fallback
}

// openAgent shows agent's Session in a tab of its Workstream's page, the
// orchestrator's, opening the tab when there is none.
func (a *App) openAgent(wsID, agent string) {
	a.workstreams.ensure()
	a.closeWorkstreamDrawer()
	a.workstreams.scrollToTabSig.Set(agent)
	a.setWsState(wsID, func(u *workstreamUI) {
		if !slices.Contains(u.Tabs, agent) {
			u.Tabs = append(u.Tabs, agent)
		}
		u.Active = agent
	})
	a.showAgent(agent)
	cur := a.routeSig.Peek()
	if orch := a.orchestratorSession(wsID); orch != "" && (cur.Name != "session" || cur.SessionID != orch) {
		a.Go(Route{Name: "session", SessionID: orch})
	}
}

// openOrchestratorInSidebar shows a Workstream on its orchestrator Session
// from the sidebar's or a shortcut's choice, keeping the agent tabs that were
// open.
func (a *App) openOrchestratorInSidebar(wsID, orchID string) {
	if st := a.wsState(wsID); st.Active != "" {
		a.setWsState(wsID, func(u *workstreamUI) { u.Active = "" })
	}
	a.Go(Route{Name: "session", SessionID: orchID})
}

// showAgent loads agent's Session for the tab that shows it, and marks it
// seen.
func (a *App) showAgent(agent string) {
	id := a.resolve(agent)
	a.clearUnread(id)
	a.viewed(id)
	v := a.view(id)
	v.CancelRelease()
	v.Open()
	a.remember(id)
}

// showTab makes the tab of agent the shown one, "" the orchestrator's.
func (a *App) showTab(wsID, agent string) {
	a.workstreams.ensure()
	if agent != "" {
		a.workstreams.scrollToTabSig.Set(agent)
	}
	a.setWsState(wsID, func(u *workstreamUI) { u.Active = agent })
	if agent != "" {
		a.showAgent(agent)
		return
	}
	if orch := a.orchestratorSession(wsID); orch != "" {
		a.showAgent(orch)
	}
}

// closeTabs closes the agent tabs that drop picks, and shows the tab beside
// the shown one if it went, the orchestrator's when none is left.
func (a *App) closeTabs(wsID string, drop func(i int, tab string) bool) {
	var next string
	a.setWsState(wsID, func(u *workstreamUI) {
		at := slices.Index(u.Tabs, u.Active)
		var kept []string
		for i, tab := range u.Tabs {
			if !drop(i, tab) {
				kept = append(kept, tab)
			}
		}
		if u.Active != "" && !slices.Contains(kept, u.Active) {
			switch {
			case len(kept) == 0:
				u.Active = ""
			case at < len(kept):
				u.Active = kept[at]
			default:
				u.Active = kept[len(kept)-1]
			}
		}
		u.Tabs = kept
		next = u.Active
	})
	a.showTab(wsID, next)
}

// inWorkstream is route r, but for an agent's Session: that is a tab of its
// Workstream's page, the orchestrator's, which opens the tab.
func (a *App) inWorkstream(r Route) Route {
	if r.Name != "session" {
		return r
	}
	wsID, role, _ := a.sessionWorkstream(r.SessionID)
	if wsID == "" || role != sessions.WorkstreamAgent {
		return r
	}
	orch := a.orchestratorSession(wsID)
	if orch == "" || orch == r.SessionID {
		return r
	}
	tab := a.agentTabID(wsID, r.SessionID)
	a.setWsState(wsID, func(u *workstreamUI) {
		if !slices.Contains(u.Tabs, tab) {
			u.Tabs = append(u.Tabs, tab)
		}
		u.Active = tab
	})
	a.showAgent(tab)
	r.SessionID = orch
	return r
}

// closeWorkstreamDrawer hides the narrow-window side panel drawer.
func (a *App) closeWorkstreamDrawer() {
	a.workstreams.paneDrawer = false
	if a.workstreams.paneDrawerSig != nil {
		a.workstreams.paneDrawerSig.Set(false)
	}
}

func (a *App) setPaneDrawer(open bool) {
	a.workstreams.ensure()
	a.workstreams.paneDrawer = open
	a.workstreams.paneDrawerSig.Set(open)
}

// agentTabID is the id that names the tab of the agent whose Session is id:
// the Host's record of it, which a handoff may have left on an older Session.
func (a *App) agentTabID(wsID, id string) string {
	if w := a.findWorkstream(wsID); w != nil {
		for _, ag := range w.Agents {
			if ag.SessionID == id || a.resolve(ag.SessionID) == id {
				return ag.SessionID
			}
		}
	}
	return id
}

// sessionPage is Session id's page: a Workstream's when it is the
// orchestrator of one, else the Session alone.
func (a *App) sessionPage(id string) {
	a.workstreams.ensure()

	wsIDMemo := ui.NewMemo(func() string {
		sel := findSummary(a.allListed(), id)
		if sel != nil && sessions.IsWorkstreamOrchestrator(sel.Tags) {
			wsID, _, _ := sessions.Workstream(sel.Tags)
			return wsID
		}
		return ""
	})

	type activeSession struct {
		sessionID  string
		isWS       bool
		agentShown bool
	}
	activeMemo := ui.NewMemo(func() activeSession {
		wsID := wsIDMemo.Get()
		if wsID == "" {
			return activeSession{sessionID: id}
		}
		a.workstreams.trackActivity()
		st := a.wsStateReactive(wsID)
		if st.Active != "" && slices.Contains(st.Tabs, st.Active) {
			return activeSession{sessionID: a.resolve(st.Active), isWS: true, agentShown: true}
		}
		return activeSession{sessionID: id, isWS: true}
	})

	// Update shownSessionSig and FoldActivity outside tracked ownership before
	// DynamicOn mounts the active session view.
	ui.Watch(activeMemo.Get, func(cur, _ activeSession) {
		a.setShownSession(cur.sessionID)
		v := a.view(cur.sessionID)
		if cur.isWS {
			v.SetFoldActivity(!cur.agentShown)
			// Go opens only the orchestrator's Session. A Workstream that opens
			// on a saved agent tab must load that agent too, or its view stays
			// on the loading placeholder forever.
			if cur.agentShown {
				a.showAgent(cur.sessionID)
			}
		}
	})

	ui.DynamicOn(wsIDMemo.Get, func(wsID string) {
		if wsID != "" {
			a.workstreamPage(wsID, id)
			return
		}
		v := a.view(id)
		v.setWorkstream(nil, nil)
		v.build()
	})
}

// workstreamPage is a Workstream's page: the orchestrator's Session, or the
// Session of an agent whose tab is shown, under the tab bar, with the side
// panel beside them.
func (a *App) workstreamPage(wsID, orchID string) {
	a.workstreams.ensure()

	ui.Watch(a.isNarrow, func(narrow, _ bool) {
		if !narrow {
			a.closeWorkstreamDrawer()
		}
	})

	type wsTabKey struct {
		activeID   string
		agentShown bool
	}
	tabKey := ui.NewMemo(func() wsTabKey {
		a.workstreams.trackActivity()
		st := a.wsStateReactive(wsID)
		if st.Active != "" && slices.Contains(st.Tabs, st.Active) {
			return wsTabKey{activeID: a.resolve(st.Active), agentShown: true}
		}
		return wsTabKey{activeID: orchID}
	})

	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
		ui.Show(func() bool { return !a.wsPanelExpanded(wsID) }, func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
				ui.DynamicOn(tabKey.Get, func(tk wsTabKey) {
					ctx := &wsContext{
						id:         wsID,
						orchID:     orchID,
						orch:       a.orchestratorSummaryNow(orchID),
						agentShown: tk.agentShown,
					}
					v := a.view(tk.activeID)
					v.setWorkstream(ctx, func() {
						a.workstreamTabs(ctx, v)
					})
					v.build()
				})
			})
		})
		ui.Show(func() bool {
			return !a.isNarrow() && !a.wsStateReactive(wsID).Closed
		}, func() {
			a.workstreamPane(wsID, orchID, false)
		})
	})

	a.panelDrawer(wsID, orchID)
}

// showPanel brings the side panel into view, on tab when it is not "": beside
// the page, or over it in a narrow window.
func (a *App) showPanel(wsID, tab string) {
	// A drawer is not the panel beside the page: opening it leaves the
	// saved choice of the wide window as it was.
	narrow := a.narrowNow()
	a.setWsState(wsID, func(u *workstreamUI) {
		if !narrow {
			u.Closed = false
		}
		if tab != "" {
			u.Panel = tab
		}
	})
	if narrow {
		a.setPaneDrawer(true)
	}
}

// panelDrawer is the side panel from the right edge over a dimmed page, as
// the sidebar's drawer is from the left.
func (a *App) panelDrawer(wsID, orchID string) {
	ws := &a.workstreams
	ws.ensure()
	k, t := a.kit, a.kit.T
	c := ui.Current()

	ui.Watch(ws.paneDrawerSig.Get, func(open, _ bool) {
		ws.paneDrawer = open
	})

	ui.DialogBase(ws.paneDrawerSig, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(t.Scrim))
		panel.Role(ui.RoleDialog).Label(L("Workstream panel")).Style(
			s.Position(s.Absolute), s.Right(0), s.Top(0), s.Bottom(0),
			s.Width(func() s.Length { return s.Px(min(c.Size().Get().Width*0.9, k.Px(360))) }),
			s.Background(t.Background), s.TextColor(t.Foreground), s.Overflow(s.Clip),
			s.Shadow(s.BoxShadow{Y: k.Px(20), Blur: k.Px(25), Spread: -k.Px(5), Color: t.Shadow}),
		)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			a.workstreamPane(wsID, orchID, true)
		})
	})
}

// wsContext is the Workstream the page being drawn belongs to.
type wsContext struct {
	id     string
	orchID string
	orch   sessions.Summary
	// agentShown: the page shows an agent's Session, not the orchestrator's.
	agentShown bool
}

func (a *App) workstreamTitleReactive(ctx *wsContext) string {
	orch := a.orchestratorSummaryReactive(ctx.orchID, ctx.orch)
	if orch.Title != "" {
		return orch.Title
	}
	if w := a.workstreamReactive(ctx.id); w != nil && w.Title != "" {
		return w.Title
	}
	return ctx.id
}

// agentTitle is what an agent's tab and rows call it: the Host's record of
// it, else its listed Session's title.
func (a *App) agentTitle(w *gateway.Workstream, id string, listed []sessions.Summary) string {
	if w != nil {
		for _, ag := range w.Agents {
			if ag.SessionID == id && ag.Title != "" {
				return ag.Title
			}
		}
	}
	if sum := findSummary(listed, a.resolve(id)); sum != nil && sum.Title != "" {
		return sum.Title
	}
	return L("Agent")
}

// workstreamTabs is the tab bar, in the place of a Session's header: the
// orchestrator's tab that stays, the agents' tabs, and what the shown
// Session's header has at its right, with the Workstream's settings and the
// side panel's switch.
func (a *App) workstreamTabs(ctx *wsContext, v *sessionView) {
	k, t := a.kit, a.kit.T
	tabsMemo := ui.NewMemoFunc(func() []string {
		return a.wsStateReactive(ctx.id).Tabs
	}, slices.Equal)

	leadingAnim := ui.AnimateTo(func() float32 {
		if a.sidebarShown() {
			return 0
		}
		return a.trafficLightClearance() + 32
	}, ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut})

	ui.Row().DragWindow().Style(
		s.Height(k.Px(44)), s.NoShrink(true),
		s.PaddingX(func() float32 {
			if a.isNarrow() {
				return k.Px(8)
			}
			return k.Px(12)
		}),
		s.Gap(k.Px(4)), s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border), s.Align(s.Center),
	).Children(func() {
		ui.Show(a.isNarrow, func() {
			a.openSessionsButton()
		}, func() {
			ui.Box().Style(s.NoShrink(true), s.Width(func() s.Length { return s.Px(leadingAnim.Get()) }))
		})

		var tabList, orchEl ui.Element
		tabList = ui.Row().Ref(&tabList).Role(ui.RoleTabList).Label(L("Workstream tabs")).Style(
			s.Grow(1), s.MinWidth(0), s.Gap(k.Px(4)), s.Align(s.Center), s.Overflow(s.Clip),
		)
		tabListSize := tabList.Size()

		minTabW := k.Px(112)
		maxTabW := k.Px(180)
		orchMax := ui.NewMemo(func() float32 {
			base := k.Px(240)
			nTabs := len(tabsMemo.Get())
			lw := tabListSize.Get().Width
			if nTabs > 0 && lw > 0 && lw-base-k.Px(4) < minTabW {
				return max(k.Px(96), lw-minTabW-k.Px(8))
			}
			return base
		})

		tabList.Children(func() {
			orchEl = a.orchestratorTab(ctx, orchMax)
			orchSize := orchEl.Size()

			tabWidth := ui.NewMemo(func() float32 {
				nTabs := len(tabsMemo.Get())
				if nTabs == 0 {
					return 0
				}
				om := orchMax.Get()
				ow := orchSize.Get().Width
				if ow == 0 || ow > om {
					ow = om
				}
				avail := tabListSize.Get().Width - ow - k.Px(4)
				if nTabs == 1 {
					if avail > 0 && avail < maxTabW {
						return max(k.Px(72), avail)
					}
					return 0
				}
				w := minTabW
				if avail > 0 {
					if avail < minTabW+k.Px(20) {
						w = max(k.Px(88), avail)
					} else {
						per := (avail - float32(nTabs-1)*k.Px(4)) / float32(nTabs)
						w = min(maxTabW, max(minTabW, per))
					}
				}
				return w
			})

			ui.Show(func() bool { return len(tabsMemo.Get()) > 0 }, func() {
				renderTabs := func() {
					ui.For(tabsMemo.Get, func(tab string) string { return tab }, func(tab string) {
						a.agentTab(ctx, tab, tabsMemo, tabWidth)
					})
				}
				ui.Show(func() bool { return len(tabsMemo.Get()) > 1 }, func() {
					ui.ScrollView().Style(
						s.Direction(s.Horizontal), s.Overflow(s.ScrollX),
						s.Grow(1), s.MinWidth(0), s.Height(k.Px(32)), s.Gap(k.Px(4)), s.Align(s.Center),
					).Children(renderTabs)
				}, func() {
					ui.Row().Style(
						s.Grow(1), s.MinWidth(0), s.Gap(k.Px(4)), s.Align(s.Center), s.Overflow(s.Clip),
					).Children(renderTabs)
				})
			})
		})

		ui.Row().Style(s.Gap(k.Px(2)), s.NoShrink(true)).Children(func() {
			v.jobsMenu()
			v.subagentMenu(v.subagentNav)
			v.gitButton(
				func() *session.Session {
					a.storeMetaRev()
					return a.sessionOf(v.id)
				},
				func() bool {
					a.storeMetaRev()
					return a.loaded(v.id)
				},
			)
			v.openInButton(v.workspace)
			k.IconButton("settings", L("Workstream settings"), 32).OnClick(func() {
				a.openWorkstreamSettings(ctx.id)
			})
			ui.Show(func() bool {
				return a.wsStateReactive(ctx.id).Closed || a.isNarrow()
			}, func() {
				k.IconButton("panel-right-open", L("Show panel"), 32).OnClick(func() {
					a.showPanel(ctx.id, "")
				})
			})
		})
	})
}

// orchestratorTab is the tab of the Workstream's orchestrator: its symbol and
// name, in the tint that marks it, and the menu of the Workstream.
func (a *App) orchestratorTab(ctx *wsContext, orchMax *ui.Memo[float32]) ui.Element {
	k, t := a.kit, a.kit.T
	a.workstreams.ensure()
	selected := !ctx.agentShown
	titleFn := func() string { return a.workstreamTitleReactive(ctx) }
	symFn := func() string {
		return sessions.WorkstreamSymbol(a.orchestratorSummaryReactive(ctx.orchID, ctx.orch).Tags)
	}
	menuOpen := a.workstreams.tabMenuOpenSig

	var tab ui.Element
	tab = ui.Row().Ref(&tab).Key("tab:orchestrator").Style(
		s.Height(k.Px(30)), s.NoShrink(true),
		s.MaxWidth(func() s.Length { return s.Px(orchMax.Get()) }),
		s.Radius(k.Px(8)), s.Align(s.Center),
		s.Hover(s.Background(t.Info.Alpha(0.07))),
		s.When(selected, s.Background(t.Info.Alpha(0.14))),
	)
	tab.Children(func() {
		ui.ButtonBase().Role(ui.RoleTab).Label(titleFn).Tooltip(titleFn).AccessSelected(selected).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start),
			s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.PaddingX(k.Px(10)), s.Gap(k.Px(6)),
			s.Radius(k.Px(8)), s.Cursor(s.CursorPointer),
		).OnClick(func() {
			if !selected {
				a.showTab(ctx.id, "")
			}
		}).Children(func() {
			k.DynamicIcon(symFn, 14, t.Info)
			kit.TextOf(k, titleFn, k.Dense(12, 13), k.Dense(18, 19.5)).Style(
				s.FontWeight(s.Medium), s.TextColor(t.Info), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
			)
			directMemo := ui.NewMemo(func() string {
				a.prefsRev()
				if direct, hint := a.orchestratorDirect(a.workstreamReactive(ctx.id)); direct {
					return hint
				}
				return ""
			})
			ui.Show(func() bool { return directMemo.Get() != "" }, func() {
				a.directBadge(directMemo.Get)
			})
		})

		var more ui.Element
		more = k.IconButton("ellipsis", L("Workstream menu"), 24).Ref(&more).Expanded(menuOpen).Style(s.MarginRight(k.Px(3))).OnClick(func() {
			menuOpen.Set(!menuOpen.Peek())
		})
		k.MenuPopup(more, menuOpen, false, L("Workstream menu"), func() {
			k.MenuItem(menuOpen, "settings", L("Workstream settings"), func() {
				a.openWorkstreamSettings(ctx.id)
			})
			sharedFolder := func() string {
				if a.following() || a.cfg.OpenPath == nil {
					return ""
				}
				if w := a.workstreamReactive(ctx.id); w != nil {
					return w.SharedFolder
				}
				return ""
			}
			ui.Show(func() bool { return sharedFolder() != "" }, func() {
				k.MenuItem(menuOpen, "folder-open", L("Open shared folder"), func() {
					if w := a.findWorkstream(ctx.id); w != nil && w.SharedFolder != "" {
						dir := w.SharedFolder
						go func() { _ = a.cfg.OpenPath(dir) }()
					}
				})
			})
			k.MenuItem(menuOpen, "archive", L("Archive Workstream…"), func() {
				a.openArchiveWorkstream(ctx.id)
			})
		})
	})
	return tab
}

// agentTab is an agent's tab: its name and a button that closes it; the menu
// of the right button closes this tab, those after it, or all.
func (a *App) agentTab(ctx *wsContext, id string, tabsMemo *ui.Memo[[]string], tabWidth *ui.Memo[float32]) {
	k, t := a.kit, a.kit.T
	c := ui.Current()
	ws := &a.workstreams
	ws.ensure()

	titleMemo := ui.NewMemo(func() string {
		ws.trackActivity()
		return a.agentTitle(a.workstreamReactive(ctx.id), id, a.allListed())
	})
	selected := func() bool {
		return ctx.agentShown && a.wsStateReactive(ctx.id).Active == id
	}
	dotMemo := ui.NewMemoFunc(func() struct {
		has   bool
		color s.Color
	} {
		ws.trackActivity()
		w := a.workstreamReactive(ctx.id)
		unread := a.unreadSig.Get()
		if w != nil {
			for _, ag := range w.Agents {
				if ag.SessionID == id {
					group, _ := a.agentStatus(ag)
					rid := a.resolve(id)
					switch {
					case group == "waiting":
						return struct {
							has   bool
							color s.Color
						}{true, t.Attention}
					case group == "working":
						return struct {
							has   bool
							color s.Color
						}{true, t.Info}
					case unread[rid]:
						return struct {
							has   bool
							color s.Color
						}{true, t.Primary}
					}
					break
				}
			}
		}
		return struct {
			has   bool
			color s.Color
		}{}
	}, nil)

	var tab ui.Element
	tab = ui.Row().Ref(&tab).Key("tab:"+id).Style(
		s.Height(k.Px(30)), s.Radius(k.Px(8)), s.Align(s.Center),
		s.Dynamic(func() s.Attr {
			if w := tabWidth.Get(); w > 0 {
				return s.Of(s.Width(w), s.NoShrink(true))
			}
			return s.Of(s.Shrink(1), s.MinWidth(k.Px(112)), s.MaxWidth(k.Px(180)))
		}),
		s.Hover(s.Background(t.SidebarAccent.Alpha(0.5))),
		s.When(selected, s.Background(t.SidebarAccent)),
	)

	ui.Watch(ws.scrollToTabSig.Get, func(target, _ string) {
		if target != id {
			return
		}
		ws.scrollToTabSig.Set("")
		if tab.Valid() {
			if tab.Bounds().W > 0 {
				tab.ScrollIntoView(ui.ScrollIntoViewOptions{})
			} else {
				c.Post(func() {
					if tab.Valid() {
						tab.ScrollIntoView(ui.ScrollIntoViewOptions{})
					}
				})
			}
		}
	})

	tab.Children(func() {
		b := ui.ButtonBase().Role(ui.RoleTab).
			Label(titleMemo.Get).
			Tooltip(func() string { return a.workstreamTitleReactive(ctx) + " › " + titleMemo.Get() }).
			AccessSelected(selected).
			Style(
				s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start),
				s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.PaddingX(k.Px(8)), s.Gap(k.Px(6)),
				s.Radius(k.Px(8)), s.Cursor(s.CursorPointer),
			).
			OnClick(func() {
				if !selected() {
					a.showTab(ctx.id, id)
				}
			}).
			Children(func() {
				ui.Show(func() bool { return dotMemo.Get().has }, func() {
					kit.Dot(k.Px(6), s.Color{}).Style(s.Background(func() s.Color { return dotMemo.Get().color }))
				})
				k.Icon("bot", 14, t.MutedForeground)
				kit.TextOf(k, titleMemo.Get, k.Dense(12, 13), k.Dense(18, 19.5)).Style(
					s.TextColor(t.Foreground), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				)
			})

		b.ContextMenu(func(m *ui.Menu) {
			tabs := tabsMemo.Peek()
			idx := slices.Index(tabs, id)
			last := idx < 0 || idx == len(tabs)-1
			m.Item(L("Close")).OnClick(func() {
				a.closeTabs(ctx.id, func(_ int, tab string) bool { return tab == id })
			})
			m.Item(L("Close tabs to the right")).Disabled(last).OnClick(func() {
				if idx >= 0 {
					a.closeTabs(ctx.id, func(j int, _ string) bool { return j > idx })
				}
			})
			m.Item(L("Close all")).OnClick(func() {
				a.closeTabs(ctx.id, func(int, string) bool { return true })
			})
		})

		k.IconButton("x", L("Close"), 24).
			Label(func() string { return L("Close %s", titleMemo.Get()) }).
			Style(s.MarginRight(k.Px(3))).
			OnClick(func() {
				a.closeTabs(ctx.id, func(_ int, tab string) bool { return tab == id })
			})
	})
}

const (
	paneMinWidth = 300
	paneMaxWidth = 640
)

// wsPanelExpanded reports whether wsID's side panel fills the main area
// beside the sidebar, hiding the chat column: the user expanded it, the
// panel is open and the window is wide.
func (a *App) wsPanelExpanded(wsID string) bool {
	if a.isNarrow() {
		return false
	}
	st := a.wsStateReactive(wsID)
	return !st.Closed && st.Expanded
}

// paneRoomWidth is the width of wsID's panel content for wrapped content such
// as the Goal's Markdown: the whole main area while expanded, else the side
// panel's width.
func (a *App) paneRoomWidth(wsID string, c *ui.Context) float32 {
	if c != nil && a.wsPanelExpanded(wsID) {
		w := c.Size().Get().Width
		if a.sidebarShown() {
			w -= a.sidebarWidth()
		}
		return max(a.kit.Px(paneMinWidth), w)
	}
	return a.paneWidth()
}

// paneWidth is the side panel's width: the one its edge is being dragged
// to, else the one saved. Reactive on prefs and drag state.
func (a *App) paneWidth() float32 {
	a.workstreams.ensure()
	a.prefsRev()
	w := a.workstreams.paneDragSig.Get()
	if w == 0 {
		w = float32(prefs.WorkstreamPane.Get(a.prefs))
	}
	return a.kit.Px(min(max(w, paneMinWidth), paneMaxWidth))
}

func (a *App) paneWidthNow() float32 {
	w := float32(0)
	if a.workstreams.paneDragSig != nil {
		w = a.workstreams.paneDragSig.Peek()
	}
	if w == 0 {
		w = float32(prefs.WorkstreamPane.Get(a.prefs))
	}
	return a.kit.Px(min(max(w, paneMinWidth), paneMaxWidth))
}

// paneEdge is the line between the page and the side panel, which resizes
// it as the sidebar's edge resizes the sidebar.
func (a *App) paneEdge() {
	k, t := a.kit, a.kit.T
	ws := &a.workstreams
	ws.ensure()
	grip := k.Px(6)
	px := func() float32 { return a.paneWidth() * 16 / k.Rem }
	heldSig := ui.NewSignal(false)
	var dragStartX, dragStartPx float32
	var edge ui.Element

	edge = ui.Box().Ref(&edge).
		Role(ui.RoleSplitter).Label(L("Resize panel")).Focusable().FocusRing(false).
		Range(paneMinWidth, paneMaxWidth, func() float64 { return math.Round(float64(px())) }).
		Step(16).
		OnPointer(func(ev ui.PointerEvent) {
			if ev.Button != 0 && (ev.Kind == ui.PointerPress || ev.Kind == ui.PointerMove) {
				return
			}
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Clicks == 2 {
					heldSig.Set(false)
					ws.paneDragSig.Set(0)
					a.prefs.Remove(prefs.WorkstreamPane.Key)
					a.syncPrefs()
					return
				}
				dragStartX = ev.Window.X
				dragStartPx = a.paneWidthNow() * 16 / k.Rem
				heldSig.Set(true)
			case ui.PointerMove:
				if heldSig.Peek() {
					// The panel is on the right: dragging left widens it.
					dx := (ev.Window.X - dragStartX) * 16 / k.Rem
					ws.paneDragSig.Set(dragStartPx - dx)
				}
			case ui.PointerRelease, ui.PointerCancel:
				if heldSig.Peek() {
					heldSig.Set(false)
					if w := ws.paneDragSig.Peek(); w != 0 {
						a.savePaneWidth(w)
						ws.paneDragSig.Set(0)
					}
				}
			}
		}).
		OnKey(func(ev ui.KeyEvent) bool {
			if ev.Mods != 0 {
				return false
			}
			cur := a.paneWidthNow() * 16 / k.Rem
			switch ev.Key {
			case ui.KeyLeft:
				a.savePaneWidth(cur + 16)
				return true
			case ui.KeyRight:
				a.savePaneWidth(cur - 16)
				return true
			}
			return false
		}).
		Style(
			s.Position(s.Absolute), s.Left(-grip/2), s.Top(0), s.Bottom(0), s.Width(grip),
			s.Cursor(s.CursorResizeEW),
		).
		Draw(func(p *ui.Painter, r ui.Rect) {
			if heldSig.Peek() || p.Hovered() || (edge.Valid() && ui.Untrack(edge.FocusVisible)) {
				p.Fill(ui.Rect{X: r.X + grip/2 - 0.5, Y: r.Y, W: 2, H: r.H}, t.Tint, 0)
			}
		})

	ui.Effect(func() {
		heldSig.Get()
		if edge.Valid() {
			edge.FocusVisible()
			edge.Repaint()
		}
	})
}

func (a *App) savePaneWidth(px float32) {
	px = min(max(px, paneMinWidth), paneMaxWidth)
	prefs.WorkstreamPane.Set(a.prefs, math.Round(float64(px)))
	a.syncPrefs()
}

package app

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/activity"
	"github.com/kkkk2323/droi/apps/native/pkg/icons"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

const workstreamsSectionKey = "droi:workstreams"

// workstreamsSection is the sidebar's Workstreams: one row for each, which is
// its orchestrator's Session, under a title that folds them and starts a
// new one. Their agents are in the page of the Workstream.
func (a *App) workstreamsSection() {
	a.workstreams.ensure()
	k := a.kit

	sorted := ui.NewMemoFunc(func() []sessions.Summary {
		return a.sortedByUse(a.liveOrchestrators(a.allListed()))
	}, nil)

	visible := ui.NewMemo(func() bool {
		a.prefsRev()
		if !prefs.ShowWorkstreams.Get(a.prefs) {
			return false
		}
		if (a.cfg.Gateway == nil || a.workstreams.olderSig.Get()) && len(sorted.Get()) == 0 {
			return false
		}
		return true
	})

	open := ui.NewMemo(func() bool {
		a.prefsRev()
		return !a.foldedWorkspaces().Has(a.prefs, workstreamsSectionKey)
	})

	ui.Show(visible, func() {
		ui.Column().Key("workstreams").Role(ui.RoleGroup).Label(L("Workstreams")).Style(s.MarginBottom(k.Px(8))).Children(func() {
			a.workstreamsHeader(open, sorted)
			ui.Show(open, func() {
				ui.Show(func() bool { return len(sorted.Get()) == 0 }, func() {
					a.sidebarRow("plus", L("New Workstream"), nil, nil, a.openNewWorkstream)
				}, func() {
					ui.Column().Style(s.Gap(1)).Children(func() {
						ui.For(sorted.Get, func(sum sessions.Summary) string { return sum.SessionID }, func(sum sessions.Summary) {
							a.workstreamRow(sum.SessionID, sum)
						})
					})
				})
			})
		})
	})
}

// liveOrchestrators is the orchestrators of the Workstreams not archived,
// filtered by the Host's loaded list when it has one and by local
// optimistically archiving Workstreams.
func (a *App) liveOrchestrators(listed []sessions.Summary) []sessions.Summary {
	ws := &a.workstreams
	var archiving map[string]bool
	if ws.archivingSig != nil {
		archiving = ws.archivingSig.Get()
	}
	hostKnown := false
	hostListLen := 0
	active := map[string]bool{}
	if ws.listSig != nil {
		if list := ws.listSig.Get(); list != nil && !ws.olderSig.Get() {
			hostKnown, hostListLen = true, len(list)
			for _, w := range list {
				if w.ArchivedAt == "" {
					active[w.ID] = true
				}
			}
		}
	}
	var leads []sessions.Summary
	for _, sum := range sessions.FoldContinued(sessions.WithoutAutomationRuns(sessions.Orchestrators(sessions.MainSessions(listed)))) {
		if sum.ArchivedAt != "" {
			continue
		}
		id, _, _ := sessions.Workstream(sum.Tags)
		if id != "" && archiving[id] {
			continue
		}
		// A Host with no Workstream records at all keeps the Session view an
		// older Client had; once the Host has listed any, or listed this one
		// before, a missing or archived one leaves the sidebar.
		if hostKnown && !active[id] && (hostListLen > 0 || ws.seenWorkstream(id)) {
			continue
		}
		leads = append(leads, sum)
	}
	return leads
}

// sortedByUse is list with the Session used last first.
func (a *App) sortedByUse(list []sessions.Summary) []sessions.Summary {
	times, _ := a.sessionTimes()
	out := append([]sessions.Summary(nil), list...)
	slices.SortStableFunc(out, func(x, y sessions.Summary) int {
		return cmp.Compare(sessions.UsedAt(y, times), sessions.UsedAt(x, times))
	})
	return out
}

// workstreamsHeader is the Workstreams' title row: the name, the Beta mark,
// and the button that starts one.
func (a *App) workstreamsHeader(open *ui.Memo[bool], list *ui.Memo[[]sessions.Summary]) {
	k, t := a.kit, a.kit.T
	ui.Row().Group().Style(
		s.Height(k.Px(28)), s.MarginTop(k.Px(4)), s.Radius(k.Px(10)), s.Align(s.Center),
		s.Hover(s.Background(t.SidebarAccent.Alpha(0.6))),
	).Children(func() {
		ui.ButtonBase().Label(L("Workstreams")).Expanded(open).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start),
			s.Grow(1), s.Height(s.Fill), s.PaddingX(k.Px(8)), s.Gap(k.Px(6)),
			s.Radius(k.Px(10)), s.Cursor(s.CursorPointer),
			s.TextColor(t.MutedForeground), s.GroupHover(s.TextColor(t.Foreground)),
		).OnClick(func() {
			a.foldedWorkspaces().Toggle(a.prefs, workstreamsSectionKey)
			a.syncPrefs()
		}).Children(func() {
			k.Text(L("Workstreams"), 11, 16.5).Style(s.FontWeight(s.Medium), s.SingleLine(true))
			ui.Row().Style(
				s.Height(k.Px(16)), s.PaddingX(k.Px(5)), s.Align(s.Center),
				s.Radius(k.Px(4)), theme.Border(t.SidebarBorder),
			).Children(func() {
				k.Text(L("Beta"), 10, 14).Style(s.FontWeight(s.Medium))
			})
			k.Icon("chevron-right", 12, s.Color{}).Style(
				s.Rotate(func() float32 {
					if open.Get() {
						return 90
					}
					return 0
				}),
				s.Opacity(0),
				s.GroupHover(s.Opacity(1)),
			)
			ui.Show(func() bool { return !open.Get() }, func() {
				a.busyMark(func() (activity.Busy, bool) {
					busy := maps.Clone(a.currentActivity())
					if busy == nil {
						busy = map[string]activity.Activity{}
					}
					a.liftOrchestrators(busy)
					return activity.CountBusy(list.Get(), busy, a.subagentsRunning())
				})
			})
		})

		ui.ButtonBase().Label(L("New Workstream")).Tooltip(L("New Workstream")).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
			s.Width(k.Px(24)), s.Height(k.Px(24)), s.Radius(k.Px(8)), s.MarginRight(k.Px(4)),
			s.Cursor(s.CursorPointer), s.TextColor(t.MutedForeground),
			s.Hover(s.Background(t.SidebarAccent), s.TextColor(t.Foreground)),
		).OnClick(a.openNewWorkstream).Children(func() {
			k.Icon("plus", 14, s.Color{})
		})
	})
}

// workstreamRow is a Workstream in the sidebar: its symbol, its name and when
// it was last used, and under them how many of its agents wait on the user
// or work.
func (a *App) workstreamRow(sessionID string, initial sessions.Summary) {
	k, t := a.kit, a.kit.T
	c := ui.Current()
	ws := &a.workstreams
	ws.ensure()

	sumMemo := ui.NewMemoFunc(func() sessions.Summary {
		if found := findSummary(a.allListed(), sessionID); found != nil {
			return *found
		}
		return initial
	}, nil)

	wsID := func() string {
		id, _, _ := sessions.Workstream(sumMemo.Get().Tags)
		return id
	}
	isRenaming := func() bool {
		id := wsID()
		return id != "" && ws.renamingSig.Get() == id
	}

	ui.Show(isRenaming, func() {
		a.workstreamRenameField(sessionID, sumMemo)
	}, func() {
		sel := func() bool {
			r := a.routeSig.Get()
			return r.Name == "session" && r.SessionID == sessionID
		}
		canEdit := func() bool {
			return !a.following() && a.cfg.Gateway != nil && !ws.olderSig.Get() && wsID() != ""
		}
		symFn := func() string { return sessions.WorkstreamSymbol(sumMemo.Get().Tags) }
		symOpen := ui.NewSignal(false)
		unreadFn := func() bool { return a.unreadSessions()[sessionID] }

		row := ui.Row().Key(sessionID).Style(
			s.Padding(k.Px(6), k.Px(8), k.Px(6), k.Px(4)), s.Gap(k.Px(4)),
			s.Align(s.Start), s.Radius(k.Px(6)),
			s.Hover(s.Background(t.SidebarAccent.Alpha(0.5))),
			s.When(sel, s.Background(t.SidebarAccent)),
		)
		row.Children(func() {
			var symBtn ui.Element
			symBtn = ui.ButtonBase().Ref(&symBtn).
				Label(func() string { return L("Change symbol for %s", sumMemo.Get().Title) }).
				Tooltip(L("Workstream symbol")).
				Expanded(symOpen).
				Disabled(func() bool { return !canEdit() }).
				Style(
					s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
					s.Width(k.Px(22)), s.Height(k.Px(22)), s.Radius(k.Px(6)), s.NoShrink(true),
					s.When(canEdit, s.Cursor(s.CursorPointer)),
					s.Hover(s.Background(t.SidebarAccent)),
					s.Disabled(s.Background(s.Transparent)),
					s.When(func() bool { return canEdit() && symOpen.Get() }, s.Background(t.SidebarAccent)),
				).
				OnClick(func() {
					if !canEdit() {
						return
					}
					symOpen.Set(!symOpen.Peek())
				}).
				Children(func() {
					icons.DynamicStroked(symFn, 1.6, k.Px(14), t.SidebarForeground).Role(ui.RoleImage).Label(L("Workstream"))
				})

			ui.PopoverBase(symBtn, symOpen, func(p ui.Element) {
				a.symbolGrid(p, symFn, func(picked string) {
					symOpen.Set(false)
					cur := sumMemo.Peek()
					id, _, _ := sessions.Workstream(cur.Tags)
					if picked != sessions.WorkstreamSymbol(cur.Tags) && id != "" {
						a.editWorkstream(id, nil, &picked)
					}
				})
			})

			ui.ButtonBase().
				Label(func() string { return sumMemo.Get().Title }).
				Tooltip(func() string { return sumMemo.Get().Title }).
				AccessSelected(sel).
				Style(
					s.Direction(s.Vertical), s.Align(s.Stretch), s.Justify(s.Start),
					s.Grow(1), s.MinWidth(0), s.Gap(k.Px(2)), s.Cursor(s.CursorPointer),
				).
				OnClick(func() {
					if id := wsID(); id != "" {
						a.openOrchestratorInSidebar(id, sessionID)
						return
					}
					a.Go(Route{Name: "session", SessionID: sessionID})
				}).
				Children(func() {
					ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center), s.MinHeight(k.Px(22))).Children(func() {
						kit.TextOf(k, func() string { return sumMemo.Get().Title }, k.Dense(12, 13), k.Dense(18, 19.5)).Style(
							s.TextColor(t.Foreground), s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0),
							s.FontWeight(func() s.Weight {
								if unreadFn() {
									return s.Medium
								}
								return s.Regular
							}),
						)
						ui.Show(unreadFn, func() {
							kit.Dot(k.Px(6), t.Info).Role(ui.RoleImage).Label(L("Unread"))
						})
						showShortcut := func() bool {
							n := a.sessionShortcutIndex(sessionID)
							return n > 0 && n <= 9 && c.Modifiers() == ui.Cmd
						}
						ui.Show(showShortcut, func() {
							kit.TextOf(k, func() string {
								n := a.sessionShortcutIndex(sessionID)
								if n <= 0 || n > 9 {
									return ""
								}
								return shortcut(sessionCommand(n))
							}, 11, k.Dense(15, 16.5)).Style(s.TextColor(t.Foreground), s.FontFeatures("tnum"), s.NoShrink(true))
						}, func() {
							kit.TextOf(k, func() string {
								times, _ := a.sessionTimes()
								return relativeTime(time.UnixMilli(sessions.UsedAt(sumMemo.Get(), times)), a.now())
							}, k.Dense(10, 11), k.Dense(15, 16.5)).Style(s.TextColor(t.SidebarMutedForeground), s.FontFeatures("tnum"), s.NoShrink(true))
						})
					})
					a.rowStatus(sessionID, 8)
				})
		})

		row.ContextMenu(func(m *ui.Menu) {
			cur := sumMemo.Peek()
			id, _, _ := sessions.Workstream(cur.Tags)
			editable := !a.following() && a.cfg.Gateway != nil && !ws.older && id != ""
			if editable {
				m.Item(L("Rename")).OnClick(func() {
					ws.renameSig.Set(cur.Title)
					ws.renamingSig.Set(id)
				})
			}
			m.Item(L("Workstream settings")).OnClick(func() {
				a.openWorkstreamSettings(id)
			})
			m.Item(L("Archive Workstream…")).OnClick(func() {
				a.openArchiveWorkstream(id)
			})
			m.Separator()
			m.Item(L("Copy session ID")).OnClick(func() {
				c.WriteClipboard(sessionID)
			})
		})
	})
}

// workstreamRenameField edits a Workstream's title in place: Enter saves, Escape cancels.
func (a *App) workstreamRenameField(sessionID string, sumMemo *ui.Memo[sessions.Summary]) {
	k, t := a.kit, a.kit.T
	ws := &a.workstreams
	done := func(save bool) {
		cur := sumMemo.Peek()
		id, _, _ := sessions.Workstream(cur.Tags)
		title := strings.TrimSpace(ws.renameSig.Peek())
		ws.renamingSig.Set("")
		if save && id != "" && title != "" && title != cur.Title {
			a.editWorkstream(id, &title, nil)
		}
	}
	ui.Row().Key(sessionID).Style(
		s.Radius(k.Px(8)), s.Background(t.SidebarAccent),
		s.Padding(k.Px(6), k.Px(8), k.Px(6), k.Px(8)),
	).Children(func() {
		ui.TextInputBase(ws.renameSig).
			OnSubmit(func() { done(true) }).
			Label(L("Workstream name")).
			AutoFocus().
			OnShortcut(0, ui.KeyEscape, func() { done(false) }).
			Style(
				s.Grow(1), s.MinWidth(0), s.Height(k.Px(30)), s.PaddingX(k.Px(6)),
				s.Radius(k.Px(6)), theme.Border(t.Border), s.Background(t.Background),
				s.FontSize(k.Px(13)), s.TextColor(t.Foreground),
			)
	})
}

// rowStatus is the line under a Workstream's name: how many of its agents
// wait on the user or work, else what the orchestrator itself does. It
// draws nothing when there is nothing to say.
func (a *App) rowStatus(sessionID string, indent float32) {
	k, t := a.kit, a.kit.T
	type statusInfo struct {
		kind  string // "", "warn", "spin"
		label string
	}
	ui.DynamicOn(func() statusInfo {
		lifted, waiting, isLifted := a.liftedStatus(sessionID)
		doing := a.currentActivity()[sessionID]
		switch {
		case isLifted && waiting:
			return statusInfo{kind: "warn", label: lifted}
		case isLifted:
			return statusInfo{kind: "spin", label: lifted}
		case doing == activity.NeedsInput:
			return statusInfo{kind: "warn", label: L("Needs input")}
		case doing == activity.Compacting:
			return statusInfo{kind: "spin", label: L("Compacting")}
		case doing == activity.Working:
			return statusInfo{kind: "spin", label: L("Working")}
		case a.jobsRunning(sessionID) > 0:
			return statusInfo{kind: "spin", label: countL(a.jobsRunning(sessionID), "%d background task running", "%d background tasks running")}
		default:
			return statusInfo{}
		}
	}, func(st statusInfo) {
		if st.kind == "" {
			return
		}
		color := t.Info
		if st.kind == "warn" {
			color = t.Attention
		}
		ui.Row().Role(ui.RoleStatus).Label(st.label).Style(
			s.Gap(k.Px(4)), s.MarginLeft(k.Px(indent-8)), s.Align(s.Center), s.Shrink(1), s.MinWidth(0),
		).Children(func() {
			if st.kind == "spin" {
				k.Spinner(12, color)
			} else {
				k.Icon("circle-alert", 12, color)
			}
			k.Text(st.label, 11, 16.5).Style(s.TextColor(color), s.SingleLine(true))
		})
	})
}

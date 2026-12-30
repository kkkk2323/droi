package app

import (
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/models"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
	"github.com/kkkk2323/droi/apps/native/pkg/sessionview"
	"github.com/kkkk2323/droi/apps/native/pkg/settingsview"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// workstreamNameMax is the longest name of a Workstream, in characters.
const workstreamNameMax = 120

// openNewWorkstream shows the New Workstream dialog, its fields blank but
// for the workspace of the Session used last.
func (a *App) openNewWorkstream() {
	ws := &a.workstreams
	ws.ensure()
	ws.form.ensure()
	ws.form.nameSig.Set("")
	ws.form.symbolSig.Set(sessions.DefaultWorkstreamSymbol)
	ws.form.symbolOpenSig.Set(false)
	ws.form.starterSig.Set(starterBlank)
	ws.form.errSig.Set(formErr{})
	ws.form.orchModelSig.Set(prefs.WorkstreamOrchestratorModel.Get(a.prefs))
	ws.form.orchEffortSig.Set(prefs.WorkstreamOrchestratorEffort.Get(a.prefs))
	ws.form.agentModelSig.Set(prefs.WorkstreamAgentModel.Get(a.prefs))
	ws.form.agentEffortSig.Set(prefs.WorkstreamAgentEffort.Get(a.prefs))
	ws.form.orchOpenSig.Set(false)
	ws.form.agentOpenSig.Set(false)
	workspace := ""
	if recent := a.recentWorkspaces(a.listedNow()); len(recent) > 0 {
		workspace = recent[0].Path
	}
	ws.form.workspaceSig.Set(workspace)
	ws.checks = nil
	ws.bumpChecksVer()
	a.clearWsNotice()
	ws.newOpenSig.Set(true)
}

// New Workstream templates: each sets the orchestrator off with a starter or
// a first goal. Research is the Host's autoresearch starter; the others send
// their goal as the orchestrator's first message, so an older Host runs them
// too.
const (
	templateCoreEngineering = "engineering"
	templateMigration       = "migration"
	templateBigProject      = "big-project"
	templateBugSecurity     = "bug-security"
)

// workstreamTemplate is one choice of the New Workstream dialog's Start with
// grid: its label, one-line summary, the icon it wears and the goal the
// orchestrator starts with.
type workstreamTemplate struct {
	ID      string
	Symbol  string
	Label   string
	Summary string
	Goal    string
}

// workstreamTemplates lists the New Workstream dialog's choices, words read
// in the language in force.
func workstreamTemplates() []workstreamTemplate {
	return []workstreamTemplate{
		{ID: starterBlank, Symbol: "circle", Label: L("Blank"), Summary: L("Start with just a name; you say what to do.")},
		{ID: gateway.WorkstreamStarterResearch, Symbol: "flask-conical", Label: L("Research"), Summary: L("Autoresearch against a measured metric.")},
		{ID: templateCoreEngineering, Symbol: "wrench", Label: L("Core Engineering"), Summary: L("Features, refactor and architecture."),
			Goal: L("Start this workstream as a Core Engineering effort: get oriented in the repository and its conventions, write the plan to plan.md in the shared folder, then delegate the first pieces of work to agents and keep me posted.")},
		{ID: templateMigration, Symbol: "git-branch", Label: L("Migration"), Summary: L("Upgrades, frameworks or data moves."),
			Goal: L("Start this workstream as a migration: inventory what has to move and its risks, write the migration plan to plan.md in the shared folder, then begin with the first safe step and keep me posted.")},
		{ID: templateBigProject, Symbol: "layers", Label: L("Big Project"), Summary: L("Break a large goal into parallel tracks."),
			Goal: L("Start this workstream as a big project: split the outcome into independent tracks, write the breakdown to plan.md in the shared folder, then delegate the first tracks to agents and keep me posted.")},
		{ID: templateBugSecurity, Symbol: "shield-check", Label: L("Bug & Security Fix"), Summary: L("Reproduce, fix and verify defects."),
			Goal: L("Start this workstream as a bug and security fix: reproduce the problem, find the root cause, write the fix plan to plan.md in the shared folder, then fix it and add regression coverage.")},
	}
}

// findWorkstreamTemplate returns the template with id, or the Blank one.
func findWorkstreamTemplate(id string) workstreamTemplate {
	templates := workstreamTemplates()
	for _, tpl := range templates {
		if tpl.ID == id {
			return tpl
		}
	}
	return templates[0]
}

// newWorkstreamForTemplate is what the Host is asked to start for the
// dialog's template: Research goes as the Host's starter, the other templates
// send their goal as the orchestrator's first message, and Blank sends
// neither.
func newWorkstreamForTemplate(name, workspace, symbol, template string) gateway.NewWorkstream {
	in := newWorkstreamOf(name, workspace, symbol, starterBlank)
	tpl := findWorkstreamTemplate(template)
	switch tpl.ID {
	case starterBlank:
	case gateway.WorkstreamStarterResearch:
		in.Starter = gateway.WorkstreamStarterResearch
	default:
		in.Goal = tpl.Goal
	}
	return in
}

// newWorkstreamDialog is the dialog that starts a Workstream: a symbol and a
// name, the folder its orchestrator works in, and the template it sets out
// with. Enter in the name starts it.
func (a *App) newWorkstreamDialog() {
	ws := &a.workstreams
	ws.ensure()
	ws.form.ensure()
	k, t := a.kit, a.kit.T
	c := ui.Current()
	f := &ws.form

	label := func(text string, required bool) {
		ui.Row().Style(s.Gap(k.Px(4))).Children(func() {
			k.Text(strings.ToUpper(text), 11, 16).Style(s.Font(k.Mono), s.TextColor(t.MutedForeground))
			if required {
				k.Text("*", 11, 16).Label(L("required")).Style(s.TextColor(t.DestructiveForeground))
			}
		})
	}

	ui.DialogBase(ws.newOpenSig, func(backdrop, panel ui.Element) {
		// Clamp name length reactively, including programmatic edits in tests.
		ui.Watch(f.nameSig.Get, func(v, _ string) {
			if utf8.RuneCountInString(v) > workstreamNameMax {
				f.nameSig.Set(string([]rune(v)[:workstreamNameMax]))
			}
		})

		// Debounced workspace validation whenever the directory changes while open.
		var checkCancel func()
		ui.OnCleanup(func() {
			if checkCancel != nil {
				checkCancel()
			}
		})
		ui.Watch(func() string {
			return strings.TrimSpace(f.workspaceSig.Get())
		}, func(dir, _ string) {
			if checkCancel != nil {
				checkCancel()
				checkCancel = nil
			}
			if dir == "" {
				return
			}
			if _, ok := ws.checks[dir]; ok {
				return
			}
			checkCancel = c.After(workspaceCheckDelay, func() {
				if !ws.newOpenSig.Peek() {
					return
				}
				if strings.TrimSpace(f.workspaceSig.Peek()) == dir {
					a.askWorkspace(dir)
				}
			})
		})

		dirMemo := ui.NewMemo(func() string { return strings.TrimSpace(f.workspaceSig.Get()) })
		checkMemo := ui.NewMemo(func() workspaceCheck {
			dir := dirMemo.Get()
			ws.checksVerSig.Get()
			if dir == "" {
				return workspaceCheck{}
			}
			return ws.checks[dir]
		})
		problem := func(field string) string {
			fe := f.errSig.Get()
			cur := f.nameSig.Get()
			if field == "workspace" {
				cur = f.workspaceSig.Get()
			}
			if fe.on == field && fe.msg != "" && cur == fe.forVal {
				return fe.msg
			}
			if field == "workspace" {
				return checkMemo.Get().problem
			}
			return ""
		}
		nameProblem := ui.NewMemo(func() string { return problem("name") })
		wsProblem := ui.NewMemo(func() string { return problem("workspace") })
		startDisabled := func() bool {
			return strings.TrimSpace(f.nameSig.Get()) == "" || ws.actingSig.Get() != ""
		}

		backdrop.Style(s.Background(t.Scrim))
		panel.Role(ui.RoleDialog).Label(L("New Workstream")).Style(
			s.Width(func() s.Length { return s.Px(min(k.Px(560), c.Size().Get().Width-k.Px(32))) }),
			s.Padding(k.Px(18)), theme.Surface(t.Popover, t.Border, k.Px(12)),
			s.TextColor(t.PopoverForeground),
			s.Shadow(s.BoxShadow{Y: k.Px(20), Blur: k.Px(25), Spread: -k.Px(5), Color: t.Shadow}),
		)

		ui.Column().Style(s.Width(s.Fill), s.Gap(k.Px(10))).Children(func() {
			ui.Row().Style(s.Align(s.Start)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Gap(k.Px(4))).Children(func() {
					k.Text(L("BETA"), 11, 16).Style(s.FontWeight(s.Medium), s.TextColor(t.AttentionForeground), s.Font(k.Mono))
					k.Text(L("New Workstream"), k.Dense(16, 18), 24).Role(ui.RoleHeading).Style(s.FontWeight(s.Medium))
				})
				k.IconButton("x", L("Close"), 28).OnClick(func() { ws.newOpenSig.Set(false) })
			})

			ui.ScrollView().Style(
				s.MaxHeight(func() s.Length { return s.Px(max(k.Px(120), c.Size().Get().Height-k.Px(140))) }),
				s.Shrink(1),
			).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(k.Px(10))).Children(func() {
					ui.Column().Style(s.Gap(k.Px(4))).Children(func() {
						label(L("Workstream name"), true)
						ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Center)).Children(func() {
							a.symbolPicker(f, nil)
							in := a.kit.Field(f.nameSig, L("Workstream name"), L("What should this workstream accomplish?"), false, false).
								MaxLength(workstreamNameMax).
								OnSubmit(a.startWorkstream)
							in.Ref(&ws.nameEl).AutoFocus().Style(
								s.When(func() bool { return nameProblem.Get() != "" }, s.BorderColor(t.Destructive.Alpha(0.6))),
							)
						})
						ui.Row().Style(s.Justify(s.End)).Children(func() {
							kit.TextOf(k, func() string {
								return L("%d/%d", utf8.RuneCountInString(f.nameSig.Get()), workstreamNameMax)
							}, 11, 16).Style(s.Font(k.Mono), s.TextColor(t.MutedForeground), s.FontFeatures("tnum"))
						})
						ui.Show(func() bool { return nameProblem.Get() != "" }, func() {
							kit.TextOf(k, nameProblem.Get, k.Dense(12, 13), k.Dense(18, 20)).Role(ui.RoleStatus).Style(s.TextColor(t.DestructiveForeground))
						})
					})

					ui.Column().Style(s.Gap(k.Px(4))).Children(func() {
						label(L("Working directory"), false)
						ui.Row().Style(s.Gap(k.Px(8))).Children(func() {
							in := a.kit.Field(f.workspaceSig, L("Workstream workspace"), "/Users/you/project", true, false)
							in.Ref(&ws.workspaceEl).Style(
								s.When(func() bool { return wsProblem.Get() != "" }, s.BorderColor(t.Destructive.Alpha(0.6))),
							)
							if !a.following() {
								a.kit.SmallButton(kit.Outline, L("Choose…"), "folder-open").
									Label(L("Choose a workspace")).
									Style(s.Height(k.Px(k.Dense(30, 36)))).
									OnClick(func() {
										go func() {
											if picked := a.pickFolder(L("Choose a workspace")); picked != "" {
												a.post(func() { f.workspaceSig.Set(picked) })
											}
										}()
									})
							}
						})
						ui.Show(func() bool { return wsProblem.Get() != "" }, func() {
							kit.TextOf(k, wsProblem.Get, k.Dense(12, 13), k.Dense(18, 20)).Role(ui.RoleStatus).Style(s.TextColor(t.DestructiveForeground))
						}, func() {
							ui.Show(func() bool { return dirMemo.Get() != "" }, func() {
								kit.TextOf(k, func() string {
									return L("The orchestrator starts in %s. Agents on this machine start there too.", dirMemo.Get())
								}, k.Dense(11, 12), k.Dense(16, 18)).Style(s.TextColor(t.MutedForeground))
							})
						})
						ui.Show(func() bool {
							ch := checkMemo.Get()
							return ch.done && !ch.unknown && ch.problem == "" && !ch.git
						}, func() {
							note := L("This folder is not a git repository, so agents share it instead of working in worktrees of their own.")
							ui.Row().Role(ui.RoleStatus).Label(note).Style(s.Gap(k.Px(6)), s.Align(s.Start)).Children(func() {
								k.Icon("info", 12, t.MutedForeground).Style(s.MarginTop(k.Px(3)))
								k.Text(note, k.Dense(11, 12), 18).Style(s.TextColor(t.MutedForeground), s.Grow(1), s.MinWidth(0))
							})
						})
						ui.Show(func() bool {
							ch := checkMemo.Get()
							return ch.git && ch.branch != ""
						}, func() {
							ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Center), s.MarginTop(k.Px(4))).Children(func() {
								k.Text(strings.ToUpper(L("Branch")), 11, 16).Style(s.Font(k.Mono), s.TextColor(t.MutedForeground))
								k.Icon("git-branch", 12, t.MutedForeground)
								kit.TextOf(k, func() string { return checkMemo.Get().branch }, k.Dense(12, 13), 18).Style(s.Font(k.Mono))
							})
						})
					})

					ui.Column().Style(s.Gap(k.Px(4))).Children(func() {
						label(L("Start with"), false)
						ui.Column().Role(ui.RoleRadioGroup).Label(L("Start with")).Style(s.Gap(k.Px(6))).Children(func() {
							templates := workstreamTemplates()
							for i := 0; i < len(templates); i += 3 {
								row := templates[i:min(i+3, len(templates))]
								ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Stretch)).Children(func() {
									for _, item := range row {
										tpl := item
										on := func() bool { return f.starterSig.Get() == tpl.ID }
										ui.ButtonBase().Key("template:"+tpl.ID).Role(ui.RoleRadio).Label(tpl.Label).
											Checked(on).
											Style(
												s.Direction(s.Vertical), s.Align(s.Start), s.Justify(s.Start),
												s.NoShrink(false), s.Grow(1), s.Basis(0), s.MinWidth(0), s.AlignSelf(s.Stretch),
												s.Padding(k.Px(6), k.Px(7)), s.Radius(k.Px(8)), s.Gap(k.Px(2)),
												s.Background(t.Popover), theme.Border(t.Border), s.Cursor(s.CursorPointer),
												s.Hover(s.Background(t.Muted.Alpha(0.6))),
												s.When(on, s.BorderColor(t.Tint), s.Background(t.Tint.Alpha(0.06))),
											).
											OnClick(func() { f.starterSig.Set(tpl.ID) }).
											Children(func() {
												ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(5)), s.Width(s.Fill)).Children(func() {
													k.Icon(tpl.Symbol, 13, t.Foreground)
													k.Text(tpl.Label, k.Dense(12, 13), 16).Style(s.FontWeight(s.Medium), s.TextColor(t.Foreground), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
													ui.Show(on, func() {
														k.Icon("circle-check", 13, t.Tint)
													})
												})
												if tpl.Summary != "" {
													k.Text(tpl.Summary, 10, 13.5).Style(s.TextColor(t.MutedForeground))
												}
											})
									}
								})
							}
						})
						ui.Show(func() bool { return f.starterSig.Get() == gateway.WorkstreamStarterResearch }, func() {
							k.Text(L("The orchestrator runs autoresearch: it agrees a metric and how to measure it with you, then has agents try changes against a baseline and keeps what the measurement proves."),
								k.Dense(11, 12), k.Dense(16, 18)).Style(s.TextColor(t.MutedForeground))
						})
					})

					ui.Column().Style(s.Gap(k.Px(4))).Children(func() {
						label(L("Models"), false)
						formChoices := func() []models.Choice { return a.workstreamModelChoices() }
						orchPair := func() (string, string) {
							m := f.orchModelSig.Get()
							if m == "" {
								if dv := a.sessionDefaults(); dv != nil {
									return dv.ModelID, dv.ReasoningEffort
								}
								return "", ""
							}
							return m, f.orchEffortSig.Get()
						}
						modelRow := func(title string, open *ui.Signal[bool], ps *pickerState, value, effort, fallback func() string, onModel, onEffort func(string)) {
							ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(8)), s.Width(s.Fill)).Children(func() {
								k.Text(title, k.Dense(12, 13), 18).Style(s.TextColor(t.MutedForeground), s.Grow(1), s.MinWidth(0))
								settingsview.ModelEffortField(k, a.prefs, title, fallback, nil, open, ps, formChoices, value, effort, onModel, onEffort)
							})
						}
						modelRow(L("Orchestrator model"), f.orchOpenSig, &f.orchPicker,
							func() string { return f.orchModelSig.Get() },
							func() string {
								m := f.orchModelSig.Get()
								if m == "" {
									return ""
								}
								if e := f.orchEffortSig.Get(); e != "" {
									return e
								}
								return models.DefaultReasoningEffortOf(formChoices(), m)
							},
							func() string { return L("Use session default") },
							func(next string) {
								if next == "" {
									f.orchModelSig.Set("")
									f.orchEffortSig.Set("")
									return
								}
								cs := formChoices()
								e := fitEffort(cs, next, f.orchEffortSig.Peek())
								if e == "" {
									e = models.DefaultReasoningEffortOf(cs, next)
								}
								f.orchModelSig.Set(next)
								f.orchEffortSig.Set(e)
							},
							func(next string) {
								if f.orchModelSig.Peek() == "" {
									return
								}
								f.orchEffortSig.Set(next)
							},
						)
						modelRow(L("Agent model"), f.agentOpenSig, &f.agentPicker,
							func() string { return f.agentModelSig.Get() },
							func() string {
								m := f.agentModelSig.Get()
								if m == "" {
									return ""
								}
								if e := f.agentEffortSig.Get(); e != "" {
									return e
								}
								_, oe := orchPair()
								cs := formChoices()
								if e := fitEffort(cs, m, oe); e != "" {
									return e
								}
								return models.DefaultReasoningEffortOf(cs, m)
							},
							func() string {
								m, e := orchPair()
								return inheritLabel(formChoices(), m, e)
							},
							func(next string) {
								if next == "" {
									f.agentModelSig.Set("")
									f.agentEffortSig.Set("")
									return
								}
								cs := formChoices()
								e := fitEffort(cs, next, f.agentEffortSig.Peek())
								if e == "" {
									e = models.DefaultReasoningEffortOf(cs, next)
								}
								f.agentModelSig.Set(next)
								f.agentEffortSig.Set(e)
							},
							func(next string) {
								if f.agentModelSig.Peek() == "" {
									return
								}
								f.agentEffortSig.Set(next)
							},
						)
					})

					a.workstreamNotice()
				})
			})

			ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Center)).Children(func() {
				ui.Row().Style(s.Grow(1), s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
					ui.Row().Style(
						s.Width(k.Px(20)), s.Height(k.Px(20)), s.Align(s.Center), s.Justify(s.Center),
						s.Radius(k.Px(4)), theme.Border(t.Border),
					).Children(func() {
						k.Icon("corner-down-left", 12, t.MutedForeground)
					})
					k.Text(L("to start"), 11, 16).Style(s.Font(k.Mono), s.TextColor(t.MutedForeground))
				})
				a.kit.SmallButton(kit.Outline, L("Cancel"), "").OnClick(func() { ws.newOpenSig.Set(false) })
				a.kit.SmallButton(kit.Primary, L("Start"), "").Label(L("Start")).Disabled(startDisabled).OnClick(a.startWorkstream)
			})
		})
	})
}

// symbolPicker is the button by the name that picks the Workstream's symbol
// from a grid of them.
func (a *App) symbolPicker(f *workstreamForm, onPick func(string)) {
	f.ensure()
	k, t := a.kit, a.kit.T
	size := k.Px(k.Dense(30, 36))
	var b ui.Element
	b = ui.ButtonBase().Ref(&b).
		Label(func() string { return L("Workstream symbol: %s", f.symbolSig.Get()) }).
		Tooltip(L("Workstream symbol")).
		Expanded(f.symbolOpenSig).
		Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
			s.Width(size), s.Height(size), s.Radius(k.Px(8)), theme.Border(t.Input),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(t.Muted)),
			s.When(f.symbolOpenSig, s.Background(t.Muted)),
		).
		OnClick(func() { f.symbolOpenSig.Set(!f.symbolOpenSig.Peek()) }).
		Children(func() {
			k.DynamicIcon(f.symbolSig.Get, 16, t.Foreground)
		})
	ui.PopoverBase(b, f.symbolOpenSig, func(p ui.Element) {
		a.symbolGrid(p, f.symbolSig.Get, func(sym string) {
			prev := f.symbolSig.Peek()
			f.symbolSig.Set(sym)
			f.symbolOpenSig.Set(false)
			if onPick != nil && sym != prev {
				onPick(sym)
			}
		})
	})
}

// symbolGrid draws the 6-column Workstream symbol popover grid.
func (a *App) symbolGrid(p ui.Element, current func() string, onPick func(string)) {
	k, t := a.kit, a.kit.T
	p.Role(ui.RoleDialog).Label(L("Workstream symbol")).Style(
		s.MarginTop(k.Px(6)), s.Padding(k.Px(8)), theme.Surface(t.Popover, t.Border, k.Px(8)),
		s.Shadow(s.BoxShadow{Y: k.Px(10), Blur: k.Px(15), Spread: -k.Px(3), Color: t.Shadow}),
	)
	ui.Column().Style(s.Gap(k.Px(2))).Children(func() {
		const perRow = 6
		for start := 0; start < len(sessions.WorkstreamSymbols); start += perRow {
			ui.Row().Style(s.Gap(k.Px(2))).Children(func() {
				for _, sym := range sessions.WorkstreamSymbols[start:min(start+perRow, len(sessions.WorkstreamSymbols))] {
					sym := sym
					on := func() bool { return sym == current() }
					ui.ButtonBase().Key(sym).
						Label(L("Workstream symbol: %s", sym)).
						Tooltip(sym).
						AccessSelected(on).
						Style(
							s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
							s.Width(k.Px(32)), s.Height(k.Px(32)), s.Radius(k.Px(6)),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(t.Muted)),
							s.When(on, s.Background(t.Accent)),
						).
						OnClick(func() { onPick(sym) }).
						Children(func() { k.Icon(sym, 16, t.Foreground) })
				}
			})
		}
	})
}

// startWorkstream starts the dialog's Workstream on the computer the window
// shows, then opens its orchestrator's Session; a field in error takes the
// focus.
func (a *App) startWorkstream() {
	ws := &a.workstreams
	ws.ensure()
	f := &ws.form
	f.ensure()
	rawName, rawWorkspace := f.nameSig.Peek(), f.workspaceSig.Peek()
	name, workspace := strings.TrimSpace(rawName), strings.TrimSpace(rawWorkspace)
	var fe formErr
	switch {
	case name == "":
		fe = formErr{msg: L("Enter a name."), on: "name", forVal: rawName}
		if ws.nameEl.Valid() {
			ws.nameEl.Focus()
		}
	case workspace == "":
		fe = formErr{msg: L("Choose a workspace."), on: "workspace", forVal: rawWorkspace}
		if ws.workspaceEl.Valid() {
			ws.workspaceEl.Focus()
		}
	}
	f.errSig.Set(fe)
	if fe.msg == "" && ws.checks[workspace].problem != "" {
		// The folder may have been made since: the Host decides, and the
		// dialog asks again.
		delete(ws.checks, workspace)
		ws.bumpChecksVer()
		a.askWorkspace(workspace)
	}
	gw := a.cfg.Gateway
	if fe.msg != "" || gw == nil {
		return
	}
	in := newWorkstreamForTemplate(name, workspace, f.symbolSig.Peek(), f.starterSig.Peek())
	in.Model = strings.TrimSpace(f.orchModelSig.Peek())
	in.ReasoningEffort = strings.TrimSpace(f.orchEffortSig.Peek())
	in.AgentModel = strings.TrimSpace(f.agentModelSig.Peek())
	in.AgentReasoningEffort = strings.TrimSpace(f.agentEffortSig.Peek())
	if in.Model == "" {
		in.ReasoningEffort = ""
	}
	if in.AgentModel == "" {
		in.AgentReasoningEffort = ""
	}
	var made gateway.WorkstreamCreated
	a.wsAct("start", func() (string, error) {
		var err error
		made, err = gw.CreateWorkstream(a.ctx, in)
		return "", err
	}, func(err error) string { return a.startFailed(err) }, func() {
		ws.newOpenSig.Set(false)
		if in.Starter != "" && made.Starter != in.Starter {
			a.briefStarterMissing(made.OrchestratorID)
		}
		ws.markOrchestrator(made.OrchestratorID)
		go a.refreshList()
		a.Go(Route{Name: "session", SessionID: made.OrchestratorID})
	})
}

// mergeWorkstreamChoices combines defaults models with session-loaded
// AvailableModels so every model's full ReasoningEfforts and
// DefaultReasoningEffort are visible in Workstream settings.
func mergeWorkstreamChoices(base, extra []models.Choice) []models.Choice {
	if len(base) == 0 {
		return extra
	}
	if len(extra) == 0 {
		return base
	}
	out := slices.Clone(base)
	byID := make(map[string]int, len(out))
	for i, c := range out {
		byID[c.ID] = i
	}
	for _, m := range extra {
		if idx, ok := byID[m.ID]; ok {
			if len(m.ReasoningEfforts) > 0 {
				out[idx].ReasoningEfforts = m.ReasoningEfforts
			}
			if m.DefaultReasoningEffort != "" {
				out[idx].DefaultReasoningEffort = m.DefaultReasoningEffort
			}
			if m.IsCustom {
				out[idx].IsCustom = true
			}
			if m.BehavesLike != "" {
				out[idx].BehavesLike = m.BehavesLike
			}
		} else {
			byID[m.ID] = len(out)
			out = append(out, m)
		}
	}
	return out
}

// inheritLabel is the agents' own model choice of "none", with what it comes
// to: the orchestrator's model and its reasoning effort when it has one.
func inheritLabel(choices []models.Choice, model, effort string) string {
	name := model
	for _, m := range choices {
		if m.ID == model {
			name = m.Label
			break
		}
	}
	if name == "" {
		return L("Inherit")
	}
	if effort != "" && effort != "none" {
		name += " · " + settingsview.EffortLabel(effort)
	}
	return L("Inherit (%s)", name)
}

// startFailed is what the dialog says when the Host would not start the
// Workstream. A Host from before a Workstream started from a name asks for a
// goal, which only an update helps.
func (a *App) startFailed(err error) string {
	var refused *gateway.StatusError
	if errors.As(err, &refused) && refused.Status == http.StatusBadRequest && strings.Contains(strings.ToLower(refused.Message), "goal") {
		if name := a.computerName(); name != "" {
			return L("%s runs an older Droi that cannot start a workstream from a name. Update Droi there.", name)
		}
		return L("This Droi is older than the window and cannot start a workstream from a name. Update Droi, then try again.")
	}
	return L("Could not start the workstream: %s", err)
}

// settingsForm is what the Workstream settings dialog's fields hold.
type settingsForm struct {
	nameSig      *ui.Signal[string]
	nameEl       ui.Element
	symbol       workstreamForm
	orchOpenSig  *ui.Signal[bool]
	orchPicker   pickerState
	agentOpenSig *ui.Signal[bool]
	agentPicker  pickerState
}

func (f *settingsForm) ensure() {
	if f.nameSig == nil {
		f.nameSig = ui.NewSignal("")
	}
	f.symbol.ensure()
	if f.orchOpenSig == nil {
		f.orchOpenSig = ui.NewSignal(false)
	}
	if f.agentOpenSig == nil {
		f.agentOpenSig = ui.NewSignal(false)
	}
}

// openWorkstreamSettings shows the settings dialog of Workstream id.
func (a *App) openWorkstreamSettings(id string) {
	ws := &a.workstreams
	ws.ensure()
	ws.settings.ensure()
	name := ""
	sym := sessions.DefaultWorkstreamSymbol
	if w := a.findWorkstream(id); w != nil {
		name = w.Title
		if w.Symbol != "" {
			sym = w.Symbol
		}
	}
	if orch := a.orchestratorSession(id); orch != "" {
		if sel := findSummary(a.listedNow(), orch); sel != nil {
			if sel.Title != "" {
				name = sel.Title
			}
			sym = sessions.WorkstreamSymbol(sel.Tags)
		}
	}
	ws.settings.nameSig.Set(name)
	ws.settings.symbol.symbolSig.Set(sym)
	ws.settings.symbol.symbolOpenSig.Set(false)
	ws.settings.orchOpenSig.Set(false)
	ws.settings.agentOpenSig.Set(false)
	ws.settingsForSig.Set(id)
	ws.settingsOpenSig.Set(true)
	if a.defaults != nil && a.defaults.Get() == nil {
		a.defaults.Reload()
	}
	a.loadScriptModels(true)
}

// settingsRow is a row of the settings dialog: its name and what it does at
// the left, its control at the right.
func (a *App) settingsRow(title, text string, control func()) {
	k, t := a.kit, a.kit.T
	ui.Row().Style(
		s.Width(s.Fill), s.Gap(k.Px(16)), s.Align(s.Center), s.Padding(k.Px(12), 0),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border.Alpha(0.6)),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(k.Px(2))).Children(func() {
			k.Text(title, k.Dense(13, 14), 20).Style(s.FontWeight(s.Medium))
			if text != "" {
				k.Text(text, k.Dense(11, 12), k.Dense(16, 18)).Style(s.TextColor(t.MutedForeground))
			}
		})
		ui.Row().Style(s.Width(k.Px(280)), s.NoShrink(true), s.Justify(s.End)).Children(control)
	})
}

// workstreamSettingsDialog is the dialog of a Workstream's name and models: the
// orchestrator's, which its Session takes from its next turn, and the
// agents', which the Host moves them to.
func (a *App) workstreamSettingsDialog() {
	ws := &a.workstreams
	ws.ensure()
	ws.settings.ensure()
	k, t := a.kit, a.kit.T
	c := ui.Current()
	f := &ws.settings

	// Persist any edited title when the dialog closes.
	ui.Watch(ws.settingsOpenSig.Get, func(open, prev bool) {
		if prev && !open {
			id := ws.settingsForSig.Peek()
			if id != "" {
				if a.findWorkstream(id) != nil {
					title := f.nameSig.Peek()
					a.editWorkstream(id, &title, nil)
				}
				ws.settingsForSig.Set("")
			}
		}
	})

	ui.DialogBase(ws.settingsOpenSig, func(backdrop, panel ui.Element) {
		type modelSnap struct {
			id          string
			w           *gateway.Workstream
			orch        string
			choices     []models.Choice
			orchModel   string
			orchEffort  string
			agentModel  string
			agentEffort string
		}
		snap := ui.NewMemoFunc(func() modelSnap {
			id := ws.settingsForSig.Get()
			w := a.workstreamReactive(id)
			ws.trackActivity()
			a.allListed()
			a.storeMetaRev()
			orch := a.orchestratorSession(id)
			var choices []models.Choice
			var defaultModel, defaultEffort string
			if dv := a.sessionDefaults(); dv != nil {
				choices, defaultModel, defaultEffort = dv.Models, dv.ModelID, dv.ReasoningEffort
			}
			orchModel, orchEffort := defaultModel, defaultEffort
			if os := a.sessionOf(orch); os != nil && a.loaded(orch) {
				set := os.Settings()
				if set.ModelID != "" {
					orchModel, orchEffort = set.ModelID, string(set.ReasoningEffort)
				}
				choices = mergeWorkstreamChoices(choices, models.ToChoices(os.AvailableModels()))
			}
			var agentModel, agentEffort string
			if w != nil {
				agentModel, agentEffort = w.AgentModel, w.AgentReasoningEffort
			}
			return modelSnap{
				id:          id,
				w:           w,
				orch:        orch,
				choices:     choices,
				orchModel:   orchModel,
				orchEffort:  orchEffort,
				agentModel:  agentModel,
				agentEffort: agentEffort,
			}
		}, nil)

		setOrch := func(p protocol.UpdateSessionSettingsParams) {
			p.SessionID = snap.Peek().orch
			go func() {
				cl, err := a.ctl.Client()
				if err == nil {
					_, err = cl.UpdateSessionSettings(a.ctx, p)
				}
				if err != nil {
					a.post(func() {
						a.setWsNotice(L("Could not save the orchestrator’s model: %s", err), true)
					})
				}
			}()
		}

		agentEffortShown := func() string {
			ms := snap.Get()
			if ms.agentModel == "" {
				return ""
			}
			if ms.agentEffort != "" {
				return ms.agentEffort
			}
			if e := fitEffort(ms.choices, ms.agentModel, ms.orchEffort); e != "" {
				return e
			}
			return models.DefaultReasoningEffortOf(ms.choices, ms.agentModel)
		}

		backdrop.Style(s.Background(t.Scrim))
		panel.Role(ui.RoleDialog).Label(L("Workstream settings")).Style(
			s.Width(func() s.Length { return s.Px(min(k.Px(640), c.Size().Get().Width-k.Px(32))) }),
			s.Padding(k.Px(24)), theme.Surface(t.Popover, t.Border, k.Px(12)),
			s.TextColor(t.PopoverForeground),
			s.Shadow(s.BoxShadow{Y: k.Px(20), Blur: k.Px(25), Spread: -k.Px(5), Color: t.Shadow}),
		)

		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Align(s.Center)).Children(func() {
				k.Text(L("Workstream settings"), k.Dense(16, 18), 24).Role(ui.RoleHeading).Style(s.FontWeight(s.Medium), s.Grow(1))
				k.IconButton("x", L("Close"), 28).OnClick(func() { ws.settingsOpenSig.Set(false) })
			})

			a.settingsRow(L("Name"), L("Shown in the sidebar and above the workstream."), func() {
				ui.Row().Style(s.Grow(1), s.Gap(k.Px(8)), s.Align(s.Center)).Children(func() {
					a.symbolPicker(&f.symbol, func(sym string) {
						id := ws.settingsForSig.Peek()
						a.editWorkstream(id, nil, &sym)
					})
					in := a.kit.Field(f.nameSig, L("Workstream name"), "", false, false).OnSubmit(func() {
						title := f.nameSig.Peek()
						a.editWorkstream(ws.settingsForSig.Peek(), &title, nil)
					})
					in.Ref(&f.nameEl)
				})
			})

			k.Text(L("Models"), k.Dense(12, 13), 18).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground), s.MarginTop(k.Px(14)))

			a.settingsRow(L("Orchestrator model"), L("Plans the workstream and coordinates its agents. Applies from its next turn."), func() {
				settingsview.ModelEffortField(
					a.kit, a.prefs, L("Orchestrator model"), nil,
					func() bool { return snap.Get().orch == "" },
					f.orchOpenSig, &f.orchPicker,
					func() []models.Choice { return snap.Get().choices },
					func() string { return snap.Get().orchModel },
					func() string { return snap.Get().orchEffort },
					func(next string) {
						ms := snap.Peek()
						p := protocol.UpdateSessionSettingsParams{ModelID: next}
						if sup := models.ReasoningEffortsOf(ms.choices, next); len(sup) > 0 && !slices.Contains(sup, ms.orchEffort) {
							if def := models.DefaultReasoningEffortOf(ms.choices, next); def != "" {
								p.ReasoningEffort = protocol.ReasoningEffort(def)
							}
						}
						setOrch(p)
					},
					func(next string) {
						setOrch(protocol.UpdateSessionSettingsParams{ReasoningEffort: protocol.ReasoningEffort(next)})
					},
				)
			})

			a.settingsRow(L("Agent model"), L("Model for all agents. Running agents switch at their next turn; Inherit applies only to new agents."), func() {
				settingsview.ModelEffortField(
					a.kit, a.prefs, L("Agent model"),
					func() string {
						ms := snap.Get()
						return inheritLabel(ms.choices, ms.orchModel, ms.orchEffort)
					},
					func() bool { return snap.Get().w == nil },
					f.agentOpenSig, &f.agentPicker,
					func() []models.Choice { return snap.Get().choices },
					func() string { return snap.Get().agentModel },
					agentEffortShown,
					func(next string) {
						ms := snap.Peek()
						nextEffort := ""
						if next != "" && ms.agentEffort != "" {
							nextEffort = fitEffort(ms.choices, next, ms.agentEffort)
						}
						a.saveAgentModel(ms.id, next, nextEffort)
					},
					func(next string) {
						ms := snap.Peek()
						a.saveAgentModel(ms.id, ms.agentModel, next)
					},
				)
			})

			a.scriptHint(
				func() string { return snap.Get().orchModel },
				func() string { return snap.Get().agentModel },
			)
			a.workstreamNotice()
		})
	})
}

// scriptHint tells that the model the agents will use runs only Direct tools,
// and offers to allow Script for it on this computer.
func (a *App) scriptHint(orchModel, agentModel func() string) {
	k, t := a.kit, a.kit.T
	modelMemo := ui.NewMemo(func() string {
		if m := agentModel(); m != "" {
			return m
		}
		return orchModel()
	})
	show := ui.NewMemo(func() bool {
		a.prefsRev()
		a.workstreams.scriptVerSig.Get()
		m := modelMemo.Get()
		return m != "" && a.scriptCapable(m) == scriptNo
	})
	ui.Show(show, func() {
		text := L("This model can only use Direct tools: it cannot run tools as scripts.")
		ui.Row().Role(ui.RoleStatus).Label(text).Style(
			s.Width(s.Fill), s.Gap(k.Px(8)), s.Align(s.Center),
			s.MarginTop(k.Px(10)), s.Padding(k.Px(8), k.Px(10)), s.Radius(k.Px(8)),
			s.Background(t.Attention.Alpha(0.08)),
		).Children(func() {
			k.Icon("info", 14, t.Attention)
			k.Text(text, k.Dense(11, 12), k.Dense(16, 18)).Style(s.TextColor(t.MutedForeground), s.Grow(1), s.MinWidth(0))
			if !a.following() {
				a.kit.SmallButton(kit.Outline, L("Allow Script"), "").OnClick(func() {
					m := modelMemo.Peek()
					if m == "" {
						return
					}
					list := prefs.ScriptModels.Get(a.prefs)
					if !slices.Contains(list, m) {
						prefs.ScriptModels.Set(a.prefs, append(list, m))
						a.syncPrefs()
					}
					a.loadScriptModels(true)
				})
			}
		})
	})
}

type renameAgentState struct {
	wsID     string
	agentID  string
	titleSig *ui.Signal[string]
	err      string
	saving   bool
}

type archiveAgentForceState struct {
	wsID      string
	agentID   string
	title     string
	reason    string
	archiving bool
}

type filePreviewKind uint8

const (
	filePreviewText filePreviewKind = iota
	filePreviewImage
	filePreviewBinary
)

type filePreviewState struct {
	wsID      string
	path      string
	localPath string
	kind      filePreviewKind
	content   string
	image     *ui.Bitmap
	zoomCtl   *sessionview.ZoomController
	err       string
	loading   bool
	gen       uint64
}

func (a *App) renameAgentDialog() {
	ws := &a.workstreams
	ws.ensure()
	k, t := a.kit, a.kit.T
	c := ui.Current()

	ui.Watch(ws.renameAgentOpenSig.Get, func(open, prev bool) {
		if prev && !open {
			ws.renameAgent = nil
		}
	})

	ui.DialogBase(ws.renameAgentOpenSig, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(t.Scrim))
		panel.Role(ui.RoleDialog).Label(L("Rename agent")).Style(
			s.Width(func() s.Length { return s.Px(min(k.Px(400), c.Size().Get().Width-k.Px(32))) }),
			s.Padding(k.Px(20)), theme.Surface(t.Popover, t.Border, k.Px(12)),
			s.TextColor(t.PopoverForeground),
			s.Shadow(s.BoxShadow{Y: k.Px(20), Blur: k.Px(25), Spread: -k.Px(5), Color: t.Shadow}),
		)
		ui.Column().Style(s.Width(s.Fill), s.Gap(k.Px(10))).Children(func() {
			k.Text(L("Rename agent"), k.Dense(14, 15), 22).Role(ui.RoleHeading).Style(s.FontWeight(s.Semibold))
			ui.DynamicOn(ws.renameAgentVerSig.Get, func(_ uint64) {
				st := ws.renameAgent
				if st == nil {
					return
				}
				a.kit.Field(st.titleSig, L("Agent name"), "", false, false).OnSubmit(func() {
					a.submitRenameAgent()
				}).AutoFocus()
				if st.err != "" {
					k.Text(st.err, k.Dense(12, 13), k.Dense(18, 20)).Role(ui.RoleStatus).Style(s.TextColor(t.DestructiveForeground))
				}
				ui.Row().Style(s.Gap(k.Px(8)), s.Justify(s.End), s.MarginTop(k.Px(4))).Children(func() {
					a.kit.SmallButton(kit.Outline, L("Cancel"), "").OnClick(func() { ws.renameAgentOpenSig.Set(false) })
					a.kit.SmallButton(kit.Primary, L("Save"), "").
						Disabled(func() bool { return strings.TrimSpace(st.titleSig.Get()) == "" || st.saving }).
						OnClick(func() { a.submitRenameAgent() })
				})
			})
		})
	})
}

func (a *App) archiveAgentForceDialog() {
	ws := &a.workstreams
	ws.ensure()
	k, t := a.kit, a.kit.T
	c := ui.Current()

	ui.Watch(ws.archiveForceOpenSig.Get, func(open, prev bool) {
		if prev && !open && ws.archiveForce != nil && !ws.archiveForce.archiving {
			ws.archiveForce = nil
		}
	})

	ui.DialogBase(ws.archiveForceOpenSig, func(backdrop, panel ui.Element) {
		labelFn := func() string {
			ws.archiveForceVerSig.Get()
			st := ws.archiveForce
			if st == nil {
				return ""
			}
			return L("Force archive “%s”?", trimOr(st.title, st.agentID))
		}
		backdrop.Style(s.Background(t.Scrim))
		panel.Role(ui.RoleAlertDialog).Label(labelFn).Style(
			s.Width(func() s.Length { return s.Px(min(k.Px(420), c.Size().Get().Width-k.Px(32))) }),
			s.Padding(k.Px(20)), theme.Surface(t.Popover, t.Border, k.Px(12)),
			s.TextColor(t.PopoverForeground),
			s.Shadow(s.BoxShadow{Y: k.Px(20), Blur: k.Px(25), Spread: -k.Px(5), Color: t.Shadow}),
		)
		ui.DynamicOn(ws.archiveForceVerSig.Get, func(_ uint64) {
			st := ws.archiveForce
			if st == nil {
				return
			}
			title := trimOr(st.title, st.agentID)
			ui.Column().Style(s.Width(s.Fill), s.Gap(k.Px(6))).Children(func() {
				k.Text(L("Force archive “%s”?", title), k.Dense(14, 15), 22).Role(ui.RoleHeading).Style(s.FontWeight(s.Semibold))
				k.Text(st.reason, k.Dense(12, 13), k.Dense(18, 20)).Style(s.TextColor(t.MutedForeground))
				ui.Row().Style(s.Gap(k.Px(8)), s.Justify(s.End), s.MarginTop(k.Px(14))).Children(func() {
					a.kit.SmallButton(kit.Outline, L("Cancel"), "").
						Disabled(func() bool { return st.archiving }).
						OnClick(func() { ws.archiveForceOpenSig.Set(false) })
					a.dangerButton(L("Force archive"), func() bool { return st.archiving }, func() {
						a.archiveAgent(st.wsID, st.agentID, title, true)
					})
				})
			})
		})
	})
}

func (a *App) remoteFilePreviewDialog() {
	ws := &a.workstreams
	ws.ensure()
	k, t := a.kit, a.kit.T
	c := ui.Current()

	ui.Watch(ws.filePreviewOpenSig.Get, func(open, prev bool) {
		if prev && !open {
			ws.filePreview = nil
		}
	})

	ui.DialogBase(ws.filePreviewOpenSig, func(backdrop, panel ui.Element) {
		pathFn := func() string {
			ws.filePreviewVerSig.Get()
			if st := ws.filePreview; st != nil {
				return st.path
			}
			return ""
		}
		backdrop.Style(s.Background(t.Scrim))
		panel.Role(ui.RoleDialog).Label(pathFn).Style(
			s.Width(func() s.Length { return s.Px(min(k.Px(640), c.Size().Get().Width-k.Px(32))) }),
			s.Height(func() s.Length { return s.Px(min(k.Px(520), c.Size().Get().Height-k.Px(48))) }),
			s.Padding(k.Px(16)), theme.Surface(t.Popover, t.Border, k.Px(12)),
			s.TextColor(t.PopoverForeground),
			s.Shadow(s.BoxShadow{Y: k.Px(20), Blur: k.Px(25), Spread: -k.Px(5), Color: t.Shadow}),
		)
		ui.DynamicOn(ws.filePreviewVerSig.Get, func(_ uint64) {
			st := ws.filePreview
			if st == nil {
				return
			}
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(k.Px(10))).Children(func() {
				ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(k.Px(8))).Children(func() {
					k.Icon("file-text", 14, t.MutedForeground)
					k.Text(st.path, k.Dense(13, 14), 20).Style(
						s.Font(k.Mono), s.FontWeight(s.Medium), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
					)
					k.IconButton("x", L("Close"), 26).OnClick(func() { ws.filePreviewOpenSig.Set(false) })
				})
				switch {
				case st.loading:
					k.Text(L("Loading file…"), k.Dense(12, 13), 18).Role(ui.RoleStatus).Style(s.TextColor(t.MutedForeground))
				case st.err != "":
					k.Text(st.err, k.Dense(12, 13), 18).Role(ui.RoleStatus).Style(s.TextColor(t.DestructiveForeground))
				case st.kind == filePreviewImage && st.image != nil:
					a.remoteFilePreviewImage(k, st)
				case st.kind == filePreviewBinary:
					a.remoteFilePreviewBinary(k, st)
				default:
					ui.ScrollView().Style(
						s.Grow(1), s.MinHeight(0), s.Padding(k.Px(10)),
						theme.Surface(t.Background, t.Border, k.Px(8)),
					).Children(func() {
						k.Text(st.content, k.Dense(11, 12), k.Dense(16, 18)).Selectable().Style(
							s.Font(k.Mono), s.TextColor(t.Foreground),
						)
					})
				}
			})
		})
	})
}

func (a *App) remoteFilePreviewImage(k *kit.Kit, st *filePreviewState) {
	t := k.T
	bm := st.image
	if bm == nil {
		return
	}
	if st.zoomCtl == nil {
		st.zoomCtl = sessionview.NewZoomController()
	}
	win := ui.Untrack(func() ui.Size { return ui.Current().Size().Get() })
	panelW := min(k.Px(640), win.Width-k.Px(32))
	panelH := min(k.Px(520), win.Height-k.Px(48))
	contentW := max(panelW-2*k.Px(16), k.Px(1))
	contentH := max(panelH-2*k.Px(16)-k.Px(26)-k.Px(10), k.Px(1))
	initW := max(contentW-k.Px(16), k.Px(1))
	initH := max(contentH-k.Px(54), k.Px(1))
	ui.Box().Style(
		s.Grow(1), s.MinHeight(0), theme.Surface(t.Background, t.Border, k.Px(8)), s.Overflow(s.Clip),
	).Children(func() {
		sessionview.ZoomableImage(sessionview.ZoomImageOptions{
			Kit:        k,
			Controller: st.zoomCtl,
			Bitmap:     bm,
			Label:      filepath.Base(st.path),
			InsetTop:   k.Px(8), InsetRight: k.Px(8), InsetBottom: k.Px(46), InsetLeft: k.Px(8),
			InitViewW: initW, InitViewH: initH,
			ToolbarBottom: k.Px(10),
		})
	})
}

func (a *App) remoteFilePreviewBinary(k *kit.Kit, st *filePreviewState) {
	t := k.T
	ui.Column().Style(
		s.Grow(1), s.MinHeight(0), s.Padding(k.Px(10)),
		theme.Surface(t.Background, t.Border, k.Px(8)),
		s.Align(s.Center), s.Justify(s.Center), s.Gap(k.Px(10)),
	).Children(func() {
		k.Text(L("This file can't be previewed"), k.Dense(12, 13), 18).Style(s.TextColor(t.MutedForeground))
		if st.localPath != "" && a.cfg.OpenPath != nil {
			p := st.localPath
			k.SmallButton(kit.Outline, L("Open with default app"), "arrow-up-right").OnClick(func() {
				go func() { _ = a.cfg.OpenPath(p) }()
			})
		}
	})
}

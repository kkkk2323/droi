package app

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
	droid "github.com/kkkk2323/droid-sdk-go"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/internal/loops"
	"github.com/kkkk2323/droi/apps/native/internal/slash"
	"github.com/kkkk2323/droi/apps/native/pkg/attachments"
	"github.com/kkkk2323/droi/apps/native/pkg/brand"
	"github.com/kkkk2323/droi/apps/native/pkg/defaults"
	"github.com/kkkk2323/droi/apps/native/pkg/drafts"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/models"
	"github.com/kkkk2323/droi/apps/native/pkg/pasted"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
	"github.com/kkkk2323/droi/apps/native/pkg/sessionview"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// newSessionState is the New session page's: the Workspace picked, the
// settings changed on the page, and the composer. Zero value is ready to use.
type newSessionState struct {
	// pickSig is "" until the user picks (the most recent Workspace is the
	// target, or None without one), "scratch" for None, or a path.
	pickSig     *ui.Signal[string]
	pickedSig   *ui.Signal[bool]
	menuOpenSig *ui.Signal[bool]
	// querySig, highlightSig and allRecentSig are the Workspace picker's while
	// it is open; highlightSig is -1 until the rows are known.
	querySig     *ui.Signal[string]
	highlightSig *ui.Signal[int]
	allRecentSig *ui.Signal[bool]

	modelIDSig  *ui.Signal[string]
	effortSig   *ui.Signal[string]
	autonomySig *ui.Signal[string]
	// interactionSig is "auto" or "spec" once toggled on the page.
	interactionSig *ui.Signal[string]
	toolModeSig    *ui.Signal[defaults.ToolMode]

	textSig   *ui.Signal[string]
	fieldSig  *ui.Signal[string]
	imagesSig *ui.Signal[[]attachments.Image]
	pastedSig *ui.Signal[[]pasted.Text]
	bitmaps   map[string]*ui.Bitmap
	errSig    *ui.Signal[string]
	menu      slashMenu

	modelOpenSig *ui.Signal[bool]
	picker       pickerState

	// worktree is the page's choice once worktreeSet; until then the
	// preference decides. lifecycle, base and profile are "" for the
	// preference, the current branch and the last setup profile.
	worktreeSet, worktree    bool
	lifecycle, base, profile string
	worktreeOpenSig          *ui.Signal[bool]
	worktreeRevSig           *ui.Signal[uint64]
	reposRevSig              *ui.Signal[uint64]

	defaultsOnce   sync.Once
	defaultsRevSig *ui.Signal[uint64]

	mu          sync.Mutex
	creating    bool
	creatingSig *ui.Signal[bool]
	visitGen    uint64
	draft       *draftSession
	draftRevSig *ui.Signal[uint64]
	// repos are the Workspaces' repositories, read again on each visit.
	repos map[string]*repoInfo
}

const scratchPick = "scratch"

func (np *newSessionState) init() {
	if np.pickSig == nil {
		np.pickSig = ui.NewSignal("")
	}
	if np.pickedSig == nil {
		np.pickedSig = ui.NewSignal(false)
	}
	if np.menuOpenSig == nil {
		np.menuOpenSig = ui.NewSignal(false)
	}
	if np.querySig == nil {
		np.querySig = ui.NewSignal("")
	}
	if np.highlightSig == nil {
		np.highlightSig = ui.NewSignal(-1)
	}
	if np.allRecentSig == nil {
		np.allRecentSig = ui.NewSignal(false)
	}
	if np.modelIDSig == nil {
		np.modelIDSig = ui.NewSignal("")
	}
	if np.effortSig == nil {
		np.effortSig = ui.NewSignal("")
	}
	if np.autonomySig == nil {
		np.autonomySig = ui.NewSignal("")
	}
	if np.interactionSig == nil {
		np.interactionSig = ui.NewSignal("")
	}
	if np.toolModeSig == nil {
		np.toolModeSig = ui.NewSignal(defaults.ToolMode(""))
	}
	if np.textSig == nil {
		np.textSig = ui.NewSignal("")
	}
	if np.fieldSig == nil {
		np.fieldSig = ui.NewSignal("")
	}
	if np.imagesSig == nil {
		np.imagesSig = ui.NewSignalFunc[[]attachments.Image](nil, nil)
	}
	if np.pastedSig == nil {
		np.pastedSig = ui.NewSignalFunc[[]pasted.Text](nil, nil)
	}
	if np.errSig == nil {
		np.errSig = ui.NewSignal("")
	}
	if np.modelOpenSig == nil {
		np.modelOpenSig = ui.NewSignal(false)
	}
	if np.worktreeOpenSig == nil {
		np.worktreeOpenSig = ui.NewSignal(false)
	}
	if np.worktreeRevSig == nil {
		np.worktreeRevSig = ui.NewSignal[uint64](0)
	}
	if np.reposRevSig == nil {
		np.reposRevSig = ui.NewSignal[uint64](0)
	}
	if np.defaultsRevSig == nil {
		np.defaultsRevSig = ui.NewSignal[uint64](0)
	}
	if np.creatingSig == nil {
		np.creatingSig = ui.NewSignal(false)
	}
	if np.draftRevSig == nil {
		np.draftRevSig = ui.NewSignal[uint64](0)
	}
}

// reset starts the page afresh: from a sidebar group, with its Workspace.
func (np *newSessionState) reset(r Route) {
	np.init()
	np.mu.Lock()
	np.creating = false
	np.visitGen++
	np.worktreeSet, np.worktree, np.lifecycle, np.base, np.profile = false, false, "", "", ""
	np.repos = nil
	np.mu.Unlock()

	np.creatingSig.Set(false)
	switch {
	case r.Scratch:
		np.pickSig.Set(scratchPick)
		np.pickedSig.Set(true)
	case r.Workspace != "":
		np.pickSig.Set(r.Workspace)
		np.pickedSig.Set(true)
	default:
		np.pickSig.Set("")
		np.pickedSig.Set(false)
	}
	np.menuOpenSig.Set(false)
	np.modelIDSig.Set("")
	np.effortSig.Set("")
	np.autonomySig.Set("")
	np.toolModeSig.Set("")
	np.errSig.Set("")
	np.modelOpenSig.Set(false)
	np.worktreeOpenSig.Set(false)
	np.worktreeRevSig.Update(func(n uint64) uint64 { return n + 1 })
	np.reposRevSig.Update(func(n uint64) uint64 { return n + 1 })
}

// sessionDefaults are the Daemon's defaults for a new Session, read again
// a minute after they were. Reactive: subscribes callers to defaults updates
// and Daemon connection changes.
func (a *App) sessionDefaults() *defaults.View {
	np := &a.newPage
	np.init()
	if a.defaults != nil {
		np.defaultsOnce.Do(func() {
			unsub := a.defaults.OnChange(func() {
				a.post(func() {
					np.init()
					np.defaultsRevSig.Update(func(n uint64) uint64 { return n + 1 })
				})
			})
			go func() {
				<-a.ctx.Done()
				unsub()
			}()
		})
	}
	_ = a.statusSig.Get()
	_ = np.defaultsRevSig.Get()
	if a.defaults == nil {
		return nil
	}
	return a.defaults.Get()
}

// newSessionPage groups the Workspace question and composer in one centred
// start surface. The first message rides along into the Session. Until the
// user picks, the most recent Workspace is the target, and with none at all,
// as on a new install, no project: listDone tells none from not read yet.
func (a *App) newSessionPage() {
	k, t := a.kit, a.kit.T
	np := &a.newPage
	np.init()
	sizeR := ui.Current().Size()

	recentMemo := ui.NewMemoFunc(func() []sessions.RecentWorkspace {
		return a.recentWorkspaces(a.allListed())
	}, nil)

	workspaceMemo := ui.NewMemo(func() string {
		if np.pickedSig.Get() {
			return np.pickSig.Get()
		}
		recent := recentMemo.Get()
		switch {
		case len(recent) > 0:
			return recent[0].Path
		case a.listDoneSig.Get():
			return scratchPick
		}
		return ""
	})

	repoMemo := ui.NewMemoFunc(func() *repoInfo {
		return a.repoOf(workspaceMemo.Get())
	}, nil)

	worktreeMemo := ui.NewMemo(func() worktreeChoice {
		return a.worktreeChoiceFor(repoMemo.Get())
	})

	choicesMemo := ui.NewMemoFunc(func() []models.Choice {
		if dv := a.sessionDefaults(); dv != nil {
			return dv.Models
		}
		return nil
	}, nil)

	modelIDMemo := ui.NewMemo(func() string {
		if id := np.modelIDSig.Get(); id != "" {
			return id
		}
		if dv := a.sessionDefaults(); dv != nil {
			return dv.ModelID
		}
		return ""
	})

	effortMemo := ui.NewMemo(func() string {
		if e := np.effortSig.Get(); e != "" {
			return e
		}
		if dv := a.sessionDefaults(); dv != nil {
			return dv.ReasoningEffort
		}
		return ""
	})

	autonomyMemo := ui.NewMemo(func() string {
		if l := np.autonomySig.Get(); l != "" {
			return l
		}
		if dv := a.sessionDefaults(); dv != nil {
			return dv.AutonomyLevel
		}
		return ""
	})

	type modePair struct {
		shown, requested defaults.ToolMode
	}
	toolModeMemo := ui.NewMemo(func() modePair {
		_ = a.prefsRev()
		shown, requested := defaults.NewSessionToolMode(np.toolModeSig.Get(), defaults.DefaultToolMode(a.prefs), "")
		return modePair{shown: shown, requested: requested}
	})

	ui.Column().Role(ui.RoleGroup).Label(L("New session")).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().DragWindow().Style(
			s.Height(k.Px(44)), s.NoShrink(true), s.PaddingX(k.Px(8)), s.Align(s.Center),
		).Children(func() {
			ui.Show(a.narrowSig, func() {
				a.openSessionsButton()
			})
			ui.Show(func() bool { return !a.narrowSig.Get() && !a.sidebarShown() }, func() {
				leading := float32(36)
				if a.cfg.InsetTop {
					leading = 104
				}
				ui.Box().Style(s.Width(leading), s.NoShrink(true))
			})
			k.Text(L("New session"), 12, 18).Style(s.TextColor(t.MutedForeground))
		})

		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			// Centre the start surface while it fits; overflow stays scrollable.
			ui.Column().Style(
				s.Width(s.Fill),
				s.MinHeight(func() s.Length { return s.Px(max(0, sizeR.Get().Height-k.Px(44))) }),
				s.Align(s.Center), s.Justify(s.Center),
				s.Gap(k.Px(24)), s.PaddingY(k.Px(24)),
			).Children(func() {
				ui.Column().Style(
					s.Width(s.Fill), s.Align(s.Center), s.Gap(k.Px(12)), s.PaddingX(k.Px(24)),
				).Children(func() {
					droiMark(k, 28)
					// The heading is the question's text alone: as the row, it would
					// hide the Workspace button in it from VoiceOver.
					ui.Row().Style(
						s.Width(s.Fill), s.Wrap(true), s.Justify(s.Center), s.GapX(k.Px(6)),
					).Children(func() {
						h := func(str string) ui.Element {
							return k.Text(str, 22, 30).Style(s.FontWeight(s.Medium), s.LetterSpacing(-k.Px(0.5)))
						}
						type headingKind uint8
						const (
							headingProject headingKind = iota
							headingScratch
							headingEmpty
						)
						ui.DynamicOn(func() headingKind {
							ws := workspaceMemo.Get()
							switch {
							case ws != "" && ws != scratchPick:
								return headingProject
							case ws == scratchPick:
								return headingScratch
							default:
								return headingEmpty
							}
						}, func(kind headingKind) {
							switch kind {
							case headingProject:
								h(L("What do you want to build in")).Role(ui.RoleHeading)
								ui.Row().Children(func() {
									a.workspaceMenu(recentMemo.Get, workspaceMemo.Get, func() string {
										return labelOf(recentMemo.Get(), workspaceMemo.Get())
									})
									h("?")
								})
							case headingScratch:
								h(L("What should we work on?")).Role(ui.RoleHeading)
							default:
								h(L("Where should Droid work?")).Role(ui.RoleHeading)
								ui.Show(func() bool {
									return len(a.allListed()) > 0 || a.statusSig.Get().Connected
								}, func() {
									a.workspaceMenu(
										recentMemo.Get,
										func() string { return "" },
										func() string { return L("Choose a workspace") },
									)
								})
							}
						})
					})
					ui.Show(func() bool { return np.errSig.Get() != "" }, func() {
						kit.TextOf(k, np.errSig, 14, 20).Role(ui.RoleStatus).Style(s.TextColor(t.DestructiveForeground))
					})
				})

				ui.Column().Style(
					s.Width(s.Fill),
					s.MaxWidth(k.Px(sessionview.ColumnWidth)),
					s.AlignSelf(s.Center),
					s.PaddingX(k.Px(32)),
					s.NoShrink(true),
				).Children(func() {
					a.newSessionComposer(
						workspaceMemo.Get,
						worktreeMemo.Get,
						choicesMemo.Get,
						modelIDMemo.Get,
						effortMemo.Get,
						autonomyMemo.Get,
						func() defaults.ToolMode { return toolModeMemo.Get().shown },
						func() defaults.ToolMode { return toolModeMemo.Get().requested },
					)
					ui.Row().Style(s.Height(k.Px(28)), s.Gap(k.Px(12)), s.PaddingX(k.Px(8))).Children(func() {
						type footerKind uint8
						const (
							footerNone footerKind = iota
							footerScratch
							footerWorkspace
						)
						ui.DynamicOn(func() footerKind {
							ws := workspaceMemo.Get()
							switch {
							case ws == scratchPick:
								return footerScratch
							case ws != "":
								return footerWorkspace
							default:
								return footerNone
							}
						}, func(kind footerKind) {
							switch kind {
							case footerScratch:
								tooltip := func() string {
									if a.following() {
										return L("Not in a project: the session gets a new folder on %s", a.computerName())
									}
									return L("Not in a project: the session gets a new folder in %s", a.scratchRoot())
								}
								tr := k.QuietTrigger(L("Work in a project"), np.menuOpenSig).
									Tooltip(tooltip).
									Style(s.Margin(0, 0, 0, -k.Px(8)))
								tr.Children(func() {
									k.Icon("folder", 14, t.MutedForeground)
									k.Text(L("Work in a project"), 12, 16).Style(s.TextColor(t.MutedForeground), s.SingleLine(true))
								})
								a.workspacePicker(tr, recentMemo.Get, func() string { return scratchPick })
							case footerWorkspace:
								ui.Show(func() bool {
									repo := repoMemo.Get()
									return repo != nil && repo.git
								}, func() {
									a.worktreeControl(repoMemo.Get, worktreeMemo.Get)
								})
								ui.Row().Tooltip(workspaceMemo.Get).Style(s.Gap(k.Px(6)), s.MinWidth(0)).Children(func() {
									k.Icon("folder", 14, t.MutedForeground)
									kit.TextOf(k, workspaceMemo, 12, 16).Style(s.TextColor(t.MutedForeground), s.SingleLine(true))
								})
							}
						})
					})
				})
			})
		})
	})
}

// newFolderIn says where the Scratch choice makes its folder.
func (a *App) newFolderIn() string {
	if a.following() {
		return L("A new folder of its own on %s", a.computerName())
	}
	return L("A new folder of its own in %s", a.scratchRoot())
}

// noScratchFolder is the reason a Scratch Workspace cannot be made.
func (a *App) noScratchFolder() string {
	if a.following() {
		return L("%s has no Scratch folder.", a.computerName())
	}
	return L("This computer has no Scratch folder.")
}

func (a *App) scratchRoot() string {
	if a.cfg.Host != nil {
		return a.cfg.Host.ScratchFolder()
	}
	return ""
}

func labelOf(recent []sessions.RecentWorkspace, path string) string {
	for _, w := range recent {
		if w.Path == path {
			return w.Label
		}
	}
	return sessions.WorkspaceLabel(path)
}

// workspaceMenu is the question's Workspace, underlined with dashes,
// opening the workspacePicker.
func (a *App) workspaceMenu(recent func() []sessions.RecentWorkspace, value, label func() string) {
	k, t := a.kit, a.kit.T
	np := &a.newPage
	tr := ui.ButtonBase().Label(L("Workspace")).Expanded(np.menuOpenSig).Style(
		s.Gap(k.Px(2)),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(t.MutedForeground.Alpha(0.5)),
		s.BorderStyle(s.Dashed),
		s.Cursor(s.CursorPointer),
		s.Hover(s.BorderColor(t.Foreground)),
		s.When(np.menuOpenSig, s.BorderColor(t.Foreground)),
	)
	tr.Children(func() {
		kit.TextOf(k, label, 22, 30).Style(s.FontWeight(s.Medium), s.LetterSpacing(-k.Px(0.5)))
		k.Icon("chevron-down", 14, t.Foreground).Style(s.Opacity(0.5))
	})
	a.workspacePicker(tr, recent, value)
}

// recentShown is how many recent Workspaces the picker lists until "Show
// N more" or a search.
const recentShown = 5

// workspacePicker is the panel a Workspace trigger opens: a search over
// the recent Workspaces, another folder, and no project at all (a Scratch
// folder). The arrows walk the rows and Enter picks one.
func (a *App) workspacePicker(tr ui.Element, recent func() []sessions.RecentWorkspace, value func() string) {
	k, t := a.kit, a.kit.T
	np := &a.newPage

	tr.OnClick(func() {
		open := !np.menuOpenSig.Peek()
		if open {
			rec := ui.Untrack(recent)
			val := ui.Untrack(value)
			allRec := slices.IndexFunc(rec, func(w sessions.RecentWorkspace) bool { return w.Path == val }) >= recentShown
			np.querySig.Set("")
			np.allRecentSig.Set(allRec)
			shown := rec
			if !allRec && len(shown) > recentShown {
				shown = shown[:recentShown]
			}
			hidden := len(rec) - len(shown)
			none := len(shown)
			if hidden > 0 {
				none++
			}
			if !a.following() {
				none++
			}
			hi := none
			if val == "" {
				hi = 0
			}
			for i, w := range shown {
				if w.Path == val {
					hi = i
				}
			}
			np.highlightSig.Set(hi)
		}
		np.menuOpenSig.Set(open)
	})

	ui.PopoverBase(tr, np.menuOpenSig, func(p ui.Element) {
		type pickerList struct {
			q      string
			shown  []sessions.RecentWorkspace
			hidden int
			more   int
			other  int
			none   int
		}
		listMemo := ui.NewMemoFunc(func() pickerList {
			q := strings.ToLower(strings.TrimSpace(np.querySig.Get()))
			var shown []sessions.RecentWorkspace
			for _, w := range recent() {
				if strings.Contains(strings.ToLower(w.Label), q) || strings.Contains(strings.ToLower(w.Path), q) {
					shown = append(shown, w)
				}
			}
			hidden := 0
			if q == "" && !np.allRecentSig.Get() && len(shown) > recentShown {
				shown, hidden = shown[:recentShown], len(shown)-recentShown
			}
			more, other := -1, len(shown)
			if hidden > 0 {
				more, other = len(shown), len(shown)+1
			}
			none := other + 1
			if a.following() {
				// The folder dialog browses this computer's disk.
				other = -2
				none = len(shown)
				if hidden > 0 {
					none++
				}
			}
			return pickerList{q: q, shown: shown, hidden: hidden, more: more, other: other, none: none}
		}, nil)

		activeMemo := ui.NewMemo(func() int {
			pl := listMemo.Get()
			hi := np.highlightSig.Get()
			if hi < 0 {
				return 0
			}
			return min(hi, pl.none)
		})
		activeKeyMemo := ui.NewMemo(func() string {
			pl := listMemo.Get()
			idx := activeMemo.Get()
			switch {
			case idx >= 0 && idx < len(pl.shown):
				return pl.shown[idx].Path
			case idx == pl.more:
				return "more"
			case idx == pl.other:
				return "other"
			default:
				return scratchPick
			}
		})
		activeSel := ui.NewSelector(activeKeyMemo)

		choose := func(v string) {
			np.menuOpenSig.Set(false)
			np.pickSig.Set(v)
			np.pickedSig.Set(true)
			np.errSig.Set("")
		}
		act := func(i int) {
			pl := listMemo.Peek()
			switch {
			case i >= 0 && i < len(pl.shown):
				choose(pl.shown[i].Path)
			case i == pl.more:
				np.allRecentSig.Set(true)
			case i == pl.other:
				np.menuOpenSig.Set(false)
				go func() {
					paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: L("Choose a workspace"), Directory: true})
					if err == nil && len(paths) > 0 {
						a.post(func() { choose(paths[0]) })
					}
				}()
			default:
				choose(scratchPick)
			}
		}

		row := func(index func() int, key, icon string, text func() string, detail, title string, radio bool, checked func() bool) {
			padY := k.Px(6)
			if detail != "" {
				padY = k.Px(4)
			}
			isActive := func() bool { return activeSel.Is(key) }
			fg := func() s.Color {
				if isActive() {
					return t.AccentForeground
				}
				return t.PopoverForeground
			}
			muted := func() s.Color {
				if isActive() {
					return t.AccentForeground.Alpha(0.7)
				}
				return t.MutedForeground
			}
			b := ui.ButtonBase().Key(key).Label(text).
				OnHover(func(in bool) {
					if in {
						idx := ui.Untrack(index)
						if np.highlightSig.Peek() != idx {
							np.highlightSig.Set(idx)
						}
					}
				}).
				OnClick(func() { act(ui.Untrack(index)) }).
				Style(
					s.Gap(k.Px(8)),
					s.Padding(padY, k.Px(8)),
					s.Radius(k.Px(6)),
					s.Justify(s.Start),
					s.Cursor(s.CursorPointer),
					s.When(isActive, s.Background(t.Accent)),
				)
			if title != "" {
				b.Tooltip(title)
			}
			if radio {
				b.Role(ui.RoleMenuItemRadio).Checked(checked)
			}
			b.Children(func() {
				k.Icon(icon, 14, t.MutedForeground)
				ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					kit.TextOf(k, text, 14, 20).Style(s.TextColor(fg), s.SingleLine(true))
					if detail != "" {
						k.Text(detail, 12, 16).Style(s.TextColor(muted), s.SingleLine(true))
					}
				})
				ui.Box().Style(
					s.Width(k.Px(16)), s.Height(k.Px(16)), s.NoShrink(true),
					s.Align(s.Center), s.Justify(s.Center), s.TextColor(fg),
				).Children(func() {
					ui.Show(checked, func() {
						k.Icon("check", 14, s.Color{})
					})
				})
			})
		}

		p.Label(L("Choose a project")).Style(
			s.Width(k.Px(288)),
			theme.Surface(t.Popover, t.Border, k.Px(12)),
			s.TextColor(t.PopoverForeground),
			s.Overflow(s.Clip),
			s.Shadow(s.BoxShadow{Y: k.Px(10), Blur: k.Px(15), Spread: -k.Px(3), Color: t.Shadow}),
		)

		ui.Row().Style(
			s.Gap(k.Px(8)), s.PaddingX(k.Px(12)), s.Align(s.Center),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border),
		).Children(func() {
			k.Icon("search", 14, t.MutedForeground)
			in := ui.TextInputBase(np.querySig).
				Placeholder(L("Search projects")).
				OnChange(func() { np.highlightSig.Set(0) }).
				OnSubmit(func() { act(activeMemo.Peek()) }).
				OnTextKey(func(tk ui.TextKey) bool {
					if tk.Mods != 0 {
						return false
					}
					switch tk.Key {
					case ui.KeyDown:
						pl := listMemo.Peek()
						np.highlightSig.Set(min(activeMemo.Peek()+1, pl.none))
						return true
					case ui.KeyUp:
						np.highlightSig.Set(max(activeMemo.Peek()-1, 0))
						return true
					}
					return false
				})
			el := in.Label(L("Search projects")).Style(
				s.Height(k.Px(40)), s.Grow(1), s.MinWidth(0),
				s.FontSize(k.Px(14)), s.TextColor(t.Foreground),
			)
			if !a.cfg.Phone {
				el.AutoFocus()
			}
		})

		ui.ScrollView().Style(s.MaxHeight(k.Px(264)), s.Shrink(1)).Children(func() {
			ui.Column().Role(ui.RoleList).Label(L("Projects")).Style(s.Padding(k.Px(4))).Children(func() {
				ui.Show(func() bool { return len(listMemo.Get().shown) == 0 }, func() {
					kit.TextOf(k, func() string {
						if listMemo.Get().q != "" {
							return L("No projects match.")
						}
						return L("No projects yet.")
					}, 13, 20).Style(s.TextColor(t.MutedForeground), s.Padding(k.Px(6), k.Px(8)))
				})
				ui.For(func() []sessions.RecentWorkspace { return listMemo.Get().shown }, func(w sessions.RecentWorkspace) string { return w.Path }, func(w sessions.RecentWorkspace) {
					ws := w
					idxFn := func() int {
						return slices.IndexFunc(listMemo.Get().shown, func(x sessions.RecentWorkspace) bool { return x.Path == ws.Path })
					}
					row(idxFn, ws.Path, "folder", func() string { return ws.Label }, a.shownPath(ws.Path), ws.Path, true, func() bool { return value() == ws.Path })
				})
				ui.Show(func() bool { return listMemo.Get().hidden > 0 }, func() {
					row(
						func() int { return listMemo.Get().more },
						"more", "chevron-down",
						func() string { return L("Show %d more", listMemo.Get().hidden) },
						"", "", false, func() bool { return false },
					)
				})
			})
		})

		ui.Column().Style(
			s.Padding(k.Px(4)), s.BorderWidth(1, 0, 0, 0), s.BorderColor(t.Border),
		).Children(func() {
			if !a.following() {
				row(
					func() int { return listMemo.Get().other },
					"other", "plus",
					func() string { return L("Other folder…") },
					"", L("Choose a folder on this computer"), false, func() bool { return false },
				)
			}
			row(
				func() int { return listMemo.Get().none },
				scratchPick, "x",
				func() string { return L("Don't work in a project") },
				"", a.newFolderIn(), true, func() bool { return value() == scratchPick },
			)
		})
	}, ui.Placement{Side: ui.SideBottom, Offset: k.Px(6)})
}

// newSessionComposer is the InputBar of the start page: Enter starts the
// Session, sending what was typed as its first message.
func (a *App) newSessionComposer(
	workspace func() string,
	worktree func() worktreeChoice,
	choices func() []models.Choice,
	modelID, effort, autonomy func() string,
	shownMode, requestedMode func() defaults.ToolMode,
) {
	k, t := a.kit, a.kit.T
	np := &a.newPage
	enabled := func() bool { return workspace() != "" && !np.creatingSig.Get() }
	interaction := func() string {
		if mode := np.interactionSig.Get(); mode != "" {
			return mode
		}
		if dv := a.sessionDefaults(); dv != nil {
			return dv.InteractionMode
		}
		return ""
	}

	draftTick := kit.Clock(15 * time.Second)
	fromDaemonMemo := ui.NewMemoFunc(func() []slash.Item {
		_ = draftTick.Get()
		return a.draftItems(workspace(), requestedMode())
	}, nil)

	type pickedTag struct {
		item   slash.Item
		prefix string
		rest   string
		ok     bool
	}
	allItemsMemo := ui.NewMemoFunc(func() []slash.Item {
		return slash.Merge(slash.Starters, fromDaemonMemo.Get())
	}, nil)
	shownMemo := ui.NewMemoFunc(func() []slash.Item {
		_, filtered, _ := np.menu.shown(np.textSig.Get(), slash.Starters, fromDaemonMemo.Get())
		return filtered
	}, nil)
	pickedMemo := ui.NewMemo(func() pickedTag {
		text := np.textSig.Get()
		item, rest, ok := slash.Picked(text, allItemsMemo.Get())
		prefix := ""
		if ok {
			prefix = text[:len(text)-len(rest)]
		}
		return pickedTag{item: item, prefix: prefix, rest: rest, ok: ok}
	})

	// Keep TextArea's fieldSig synchronized whenever full textSig or tag split changes.
	ui.Watch(func() string {
		pt := pickedMemo.Get()
		if pt.ok {
			return pt.rest
		}
		return np.textSig.Get()
	}, func(want, _ string) {
		if np.fieldSig.Peek() != want {
			np.fieldSig.Set(want)
		}
	})

	var textArea *ui.TextAreaElement
	accept := func(item slash.Item) {
		np.textSig.Set("/" + item.Name + " ")
	}
	start := func() {
		if !ui.Untrack(enabled) {
			return
		}
		full := pickedMemo.Peek().prefix + np.fieldSig.Peek()
		np.textSig.Set(full)
		imgs := slices.Clone(np.imagesSig.Peek())
		pts := np.pastedSig.Peek()
		text := pasted.Join(full, pts)
		// A `/loop` the new Session could not run would leave it empty.
		if m := loopCommand.FindStringSubmatch(strings.TrimSpace(text)); m != nil && len(imgs) == 0 {
			cmd, err := loops.ParseCommand(m[1])
			switch {
			case err != nil:
				np.errSig.Set(loopErr(err))
				return
			case cmd.Stop:
				np.errSig.Set(L("This session has no loops."))
				return
			}
		}
		ws := ui.Untrack(workspace)
		np.mu.Lock()
		if np.creating {
			np.mu.Unlock()
			return
		}
		np.creating = true
		visitGen := np.visitGen
		np.mu.Unlock()
		p := protocol.InitializeSessionParams{
			ModelID:           ui.Untrack(modelID),
			ReasoningEffort:   protocol.ReasoningEffort(ui.Untrack(effort)),
			InteractionMode:   protocol.DroidInteractionMode(ui.Untrack(interaction)),
			AutonomyLevel:     protocol.AutonomyLevel(ui.Untrack(autonomy)),
			ToolExecutionMode: protocol.ToolExecutionMode(ui.Untrack(requestedMode)),
		}
		ui.Untrack(worktree).apply(&p, text)
		np.creatingSig.Set(true)
		go a.startSession(visitGen, ws, p, text, imgs)
	}

	paste := func() bool {
		if paths := a.clipboardFiles(); len(paths) > 0 {
			text := np.textSig.Peek()
			imgs := slices.Clone(np.imagesSig.Peek())
			if err := attachFiles(&text, &imgs, paths, a.following()); err != nil {
				np.errSig.Set(err.Error())
			}
			np.textSig.Set(text)
			np.imagesSig.Set(imgs)
			return true
		}
		if a.cfg.ReadImage == nil {
			return false
		}
		data := a.cfg.ReadImage()
		if len(data) == 0 {
			return false
		}
		img, ok, err := attachments.FromBytes(data, "Pasted image.png", uuid.NewString())
		switch {
		case err != nil:
			np.errSig.Set(err.Error())
		case ok:
			np.imagesSig.Set(append(slices.Clone(np.imagesSig.Peek()), img))
		}
		return ok || err != nil
	}

	dragOverSig := ui.NewSignal(false)
	var card ui.Element

	ui.Column().Role(ui.RoleGroup).Label(L("Message composer")).Style(s.Gap(k.Px(6))).Children(func() {
		card = ui.Column().Ref(&card).
			OnDataDragOver(func(_ transfer.Offer, over bool) { dragOverSig.Set(over) }).
			OnDataDrop(dropOptions, func(drop transfer.Drop) {
				dragOverSig.Set(false)
				d := readDrop(drop.Data)
				text := np.textSig.Peek()
				imgs := slices.Clone(np.imagesSig.Peek())
				if err := attachFiles(&text, &imgs, d.files, a.following()); err != nil {
					np.errSig.Set(err.Error())
				}
				if d.image != nil {
					if img, ok, _ := attachments.FromBytes(d.image, "Dropped image.png", uuid.NewString()); ok {
						imgs = append(imgs, img)
					}
				}
				if pasted.Long(d.text) {
					np.pastedSig.Set(append(slices.Clone(np.pastedSig.Peek()), pasted.New(d.text)))
				} else {
					text = appendWords(text, d.text)
				}
				np.textSig.Set(text)
				np.imagesSig.Set(imgs)
			}).
			Style(
				s.Radius(k.Px(18)),
				theme.Border(t.Input),
				s.Background(t.Card),
				s.When(dragOverSig, s.BorderColor(t.Primary.Alpha(0.6)), s.Background(t.Primary.Alpha(0.05))),
			)

		card.Children(func() {
			ui.Show(func() bool { return len(np.imagesSig.Get())+len(np.pastedSig.Get()) > 0 }, func() {
				if np.bitmaps == nil {
					np.bitmaps = map[string]*ui.Bitmap{}
				}
				a.attachmentList(np.imagesSig, np.pastedSig, np.bitmaps, nil, func(text string) {
					np.textSig.Set(appendLines(np.textSig.Peek(), text))
					ui.Flush()
					if textArea != nil && textArea.Valid() {
						n := utf8.RuneCountInString(np.fieldSig.Peek())
						textArea.SetTextSelection(n, n)
						textArea.Focus()
					}
				})
			})

			// In a column the text area's Grow(1) would take its height, as
			// the composer's row gives it the width instead.
			ui.Row().Style(s.Align(s.Start)).Children(func() {
				ui.Show(func() bool { return pickedMemo.Get().ok }, func() {
					a.slashTag(func() slash.Item { return pickedMemo.Get().item }, func() {
						np.textSig.Set(pickedMemo.Peek().rest)
					})
				})
				placeholder := func() string {
					pt := pickedMemo.Get()
					if pt.ok && pt.item.ArgumentHint != "" {
						return l10n.T(pt.item.ArgumentHint)
					}
					return L("Do anything…")
				}
				textArea = k.TextArea(np.fieldSig, L("Message"), "", kit.AreaStyle{
					Pad:      [4]float32{16, 16, 8, 16},
					Size:     k.Dense(13, 14),
					Line:     k.Dense(22, 24),
					MinLines: 2,
					MaxLines: 8,
					Color:    t.Foreground,
				}).
					Placeholder(placeholder).
					OnChange(func() {
						pt := pickedMemo.Peek()
						np.textSig.Set(pt.prefix + np.fieldSig.Peek())
						np.menu.resetHighlight()
					}).
					OnPaste(func(text string) bool {
						if paste() {
							return true
						}
						if !pasted.Long(text) {
							return false
						}
						np.pastedSig.Set(append(slices.Clone(np.pastedSig.Peek()), pasted.New(text)))
						return true
					}).
					OnTextKey(func(key ui.TextKey) bool {
						pt := pickedMemo.Peek()
						full := pt.prefix + key.Text()
						if np.menu.key(key, full, shownMemo.Peek(), accept) {
							return true
						}
						if pt.ok && key.Key == ui.KeyBackspace && key.Text() == "" {
							np.textSig.Set(pt.rest)
							return true
						}
						if key.Key == ui.KeyEnter && key.Mods&ui.Shift == 0 {
							np.fieldSig.Set(key.Text())
							start()
							return true
						}
						return false
					})

				el := textArea.Disabled(func() bool { return !enabled() }).Style(
					s.PaddingLeft(func() float32 {
						if pickedMemo.Get().ok {
							return k.Px(8)
						}
						return k.Px(16)
					}),
				)
				if !a.cfg.Phone {
					el.AutoFocus()
				}
			})
			np.menu.view(a, card, shownMemo.Get, accept)

			ui.Row().Style(
				s.Gap(k.Px(4)),
				s.Padding(k.Px(4), k.Px(8), k.Px(8), k.Px(8)),
			).Children(func() {
				k.Button(kit.Ghost, 32, true, L("Add image")).
					Disabled(func() bool { return !enabled() }).
					OnClick(func() {
						np.mu.Lock()
						visitGen := np.visitGen
						np.mu.Unlock()
						go func() {
							paths, err := a.pickImages()
							if err != nil {
								return
							}
							a.post(func() {
								np.mu.Lock()
								sameVisit := np.visitGen == visitGen
								np.mu.Unlock()
								if !sameVisit {
									return
								}
								imgs := slices.Clone(np.imagesSig.Peek())
								for _, p := range paths {
									if img, ok, _ := attachments.ReadFile(p, p); ok {
										imgs = append(imgs, img)
									}
								}
								np.imagesSig.Set(imgs)
							})
						}()
					}).
					Style(s.Radius(k.Px(16))).
					Children(func() { k.Icon("plus", 16, t.MutedForeground) })

				ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Wrap(true), s.Gap(k.Px(2))).Children(func() {
					a.modelPicker(
						np.modelOpenSig, &np.picker, choices, modelID, effort,
						func(id string) {
							np.modelIDSig.Set(id)
							curEffort := ui.Untrack(effort)
							for _, m := range ui.Untrack(choices) {
								if m.ID == id && !contains(m.ReasoningEfforts, curEffort) {
									nextEffort := ""
									if len(m.ReasoningEfforts) > 0 {
										nextEffort = m.ReasoningEfforts[0]
									}
									np.effortSig.Set(nextEffort)
								}
							}
						},
						func(e string) { np.effortSig.Set(e) },
						&pickerToolMode{
							Value:    shownMode,
							OnChange: func(m defaults.ToolMode) { np.toolModeSig.Set(m) },
						},
					)

					specOn := func() bool { return interaction() == string(protocol.DroidInteractionModeSpec) }
					specToggle(k, specOn, func() {
						if ui.Untrack(specOn) {
							np.interactionSig.Set(string(protocol.DroidInteractionModeAuto))
						} else {
							np.interactionSig.Set(string(protocol.DroidInteractionModeSpec))
						}
					})

					opts := make([]kit.Option, len(autonomyLevels))
					for i, l := range autonomyLevels {
						opts[i] = kit.Option{Value: l, Label: l10n.T(models.AutonomyLabels[l])}
					}
					k.QuietSelectWith(L("Autonomy"), "shield-check", autonomy, func() []kit.Option { return opts }, func(next string) {
						np.autonomySig.Set(next)
					})
				})

				ui.Row().Style(s.PaddingLeft(k.Px(4)), s.NoShrink(true)).Children(func() {
					k.Button(kit.Primary, 32, true, L("Start session")).
						Disabled(func() bool { return !enabled() }).
						OnClick(start).
						Style(s.Radius(k.Px(16))).
						Children(func() {
							ui.Show(np.creatingSig, func() {
								k.Spinner(16, t.PrimaryForeground)
							}, func() {
								k.Icon("arrow-up", 16, t.PrimaryForeground)
							})
						})
				})
			})
		})
	})
}

// startSession validates the Workspace (or makes a Scratch one), asks the
// Daemon for a Session there and opens it, the first message waiting for
// it to load.
func (a *App) startSession(visitGen uint64, workspace string, p protocol.InitializeSessionParams, text string, images []attachments.Image) {
	np := &a.newPage
	fail := func(msg string) {
		np.mu.Lock()
		sameVisit := np.visitGen == visitGen
		if sameVisit {
			np.creating = false
		}
		np.mu.Unlock()
		a.post(func() {
			np.init()
			np.mu.Lock()
			ok := np.visitGen == visitGen
			np.mu.Unlock()
			if ok {
				np.creatingSig.Set(false)
				np.errSig.Set(msg)
			}
		})
	}
	cl, err := a.ctl.Client()
	if err != nil {
		fail(err.Error())
		return
	}
	id := a.takeDraft(workspace, p)
	if id == "" {
		var tags []protocol.SessionTag
		if workspace == scratchPick {
			var dir string
			err := gateway.ErrNotFound
			if a.cfg.Gateway != nil {
				dir, err = a.cfg.Gateway.CreateScratch(a.ctx)
			}
			if errors.Is(err, gateway.ErrNotFound) {
				fail(a.noScratchFolder())
				return
			}
			if err != nil {
				fail(err.Error())
				return
			}
			workspace = dir
			tags = []protocol.SessionTag{{Name: sessions.ScratchTag}}
		}
		if p.Cwd, err = a.validWorkspace(cl, workspace); err != nil {
			fail(err.Error())
			return
		}
		p.Tags = tags
		res, err := a.ctl.InitializeSession(a.ctx, p)
		if err != nil {
			fail(err.Error())
			return
		}
		id = res.SessionID
	}
	np.mu.Lock()
	stillHere := np.visitGen == visitGen
	np.mu.Unlock()
	if !stillHere {
		a.closeDraft(id, "")
		return
	}
	if strings.TrimSpace(text) != "" || len(images) > 0 {
		a.pending.Set(id, drafts.PendingPrompt{Text: text, Images: images})
	}
	go a.refreshList()
	// The page stays creating until it is left: a frame built between would
	// see no draft and open another.
	a.post(func() {
		np.init()
		np.mu.Lock()
		sameVisit := np.visitGen == visitGen
		if sameVisit {
			np.creating = false
		}
		np.mu.Unlock()
		if !sameVisit {
			return
		}
		np.creatingSig.Set(false)
		np.textSig.Set("")
		np.fieldSig.Set("")
		np.imagesSig.Set(nil)
		np.pastedSig.Set(nil)
		np.bitmaps = nil
		a.Go(Route{Name: "session", SessionID: id})
	})
}

// validWorkspace is the directory the Daemon resolves workspace to, or why
// it cannot work there.
func (a *App) validWorkspace(cl *droid.Client, workspace string) (string, error) {
	check, err := cl.ValidateWorkingDirectory(a.ctx, protocol.ValidateWorkingDirectoryParams{WorkingDirectory: workspace})
	if err != nil {
		return "", err
	}
	if !check.IsValid {
		msg := check.Error
		if msg == "" {
			msg = L("%s is not a usable directory.", workspace)
		}
		return "", errors.New(msg)
	}
	if check.ResolvedPath != "" {
		return check.ResolvedPath, nil
	}
	return workspace, nil
}

// droiMark is the app's mark, drawn as the web Client's DroiMark: the
// brand's, or Droi's.
func droiMark(k *kit.Kit, size float32) {
	if logo := droiLogo(); logo != nil {
		ui.Image(logo).Label(brand.Name()).Style(
			s.Width(k.Px(size)),
			s.Height(k.Px(size)),
			s.TextColor(k.T.Foreground),
		)
	}
}

var droiLogo = sync.OnceValue(func() *ui.SVG {
	svg := brand.Current().Mark
	if svg == nil {
		svg = []byte(droiMarkSVG)
	}
	img, _ := ui.ParseSVG(svg)
	return img
})

// droiMarkSVG is resources/icon.svg's "D" with its green dot, without the
// tile; the D takes the text color.
const droiMarkSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="302 292 440 440"><rect x="346" y="292" width="112" height="440" rx="36" fill="currentColor"/><path d="M478 328Q478 292 514 294.97A220 220 0 0 1 514 729.03Q478 732 478 696Z" fill="currentColor"/><circle cx="571" cy="512" r="54" fill="#34c77b"/></svg>`

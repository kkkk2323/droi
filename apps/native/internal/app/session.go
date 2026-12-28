package app

import (
	"context"
	"os"
	"runtime"
	"slices"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/pkg/host"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/pasted"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
	"github.com/kkkk2323/droi/apps/native/pkg/sessionview"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// sessionView is the state of one Session's page, kept while the window
// lives so that going back finds it where it was: the Session view, and the
// header, turn rail and composer the window draws with it.
type sessionView struct {
	*sessionview.View
	a  *App
	id string

	rail railState
	// attached are the composer's pictures, decoded.
	attached map[string]*ui.Bitmap

	metaRevSig       *ui.Signal[uint64]
	settingsRevSig   *ui.Signal[uint64]
	statsRevSig      *ui.Signal[uint64]
	todosRevSig      *ui.Signal[uint64]
	fallbackTodosSig *ui.Signal[[]session.TodoItem]
	todoFallback     todoFallbackState
	queuedRevSig     *ui.Signal[uint64]
	renamingSig      *ui.Signal[bool]
	renameSig        *ui.Signal[string]
	openInSig        *ui.Signal[bool]
	actionsOpenSig   *ui.Signal[bool]

	composer composerState
	tools    toolsState
	git      gitState

	subOpenSig     *ui.Signal[bool]
	trailOpenSig   *ui.Signal[bool]
	speedOpenSig   *ui.Signal[bool]
	creditsOpenSig *ui.Signal[bool]

	// turnCreditsSig holds the last completed turn observed while this view was
	// kept, not a sum or a difference of Session counters.
	turnCreditsSig *ui.Signal[observedTurnCredits]
	logged         loggedCredits
	loggedSig      *ui.Signal[loggedCredits]

	// focused is whether the composer took the focus once already (also set by
	// workstream_panel.go to suppress autofocus during arrow-key panel navigation).
	focused     bool
	focusReqSig *ui.Signal[uint64]

	// ws is the Workstream whose page shows this Session, nil on a page of
	// its own; chrome then draws the tab bar in the header's place.
	ws     *wsContext
	wsSig  *ui.Signal[*wsContext]
	chrome func()
}

func (a *App) view(id string) *sessionView {
	v := a.views[id]
	if v == nil {
		sel := findSummary(a.listedNow(), id)
		v = &sessionView{
			a:                a,
			id:               id,
			attached:         map[string]*ui.Bitmap{},
			metaRevSig:       ui.NewSignal[uint64](0),
			settingsRevSig:   ui.NewSignal[uint64](0),
			statsRevSig:      ui.NewSignal[uint64](0),
			todosRevSig:      ui.NewSignal[uint64](0),
			fallbackTodosSig: ui.NewSignalFunc[[]session.TodoItem](nil, nil),
			queuedRevSig:     ui.NewSignal[uint64](0),
			renamingSig:      ui.NewSignal(false),
			renameSig:        ui.NewSignal(""),
			openInSig:        ui.NewSignal(false),
			actionsOpenSig:   ui.NewSignal(false),
			subOpenSig:       ui.NewSignal(false),
			trailOpenSig:     ui.NewSignal(false),
			speedOpenSig:     ui.NewSignal(false),
			creditsOpenSig:   ui.NewSignal(false),
			turnCreditsSig:   ui.NewSignalFunc(observedTurnCredits{}, nil),
			loggedSig:        ui.NewSignalFunc(loggedCredits{}, nil),
			focusReqSig:      ui.NewSignal[uint64](0),
			wsSig:            ui.NewSignalFunc[*wsContext](nil, nil),
		}
		v.rail.init()
		v.View = sessionview.New(id, sessionview.Env{
			Controller:  a.ctl,
			Ctx:         a.ctx,
			Kit:         func() *kit.Kit { return a.kit },
			Update:      a.post,
			Now:         a.cfg.Now,
			OpenSession: func(target string) { a.Go(Route{Name: "session", SessionID: target}) },
			Agent:       a.agentInfo,
			Task: func(target string) (sessionview.TaskInfo, bool) {
				return a.workstreamTaskInfo(id, target)
			},
			WorkstreamRev: func() uint64 {
				return a.workstreamRev(id)
			},
			OpenAgents: func() {
				if v.ws != nil {
					a.showPanel(v.ws.id, panelAgents)
				}
			},
			OnLink: func(u string) bool {
				return a.handleWorkstreamLink(id, u)
			},
			CodeLink: func(code string) (string, bool) {
				if a.workstreamIDForSession(id) == "" {
					return "", false
				}
				return workstreamCodeLink(code)
			},
			LoadImage: func(u string) (ui.ImageSource, error) {
				return a.loadWorkstreamImage(id, u)
			},
			LoadImageFile: func(u string) ([]byte, string, error) {
				return a.loadWorkstreamImageFile(id, u)
			},
			Quote:          v.quote,
			ScrollShortcut: shortcut(CmdScrollToLatest),
			Overlay:        v.turnRail,
			Local:          func() bool { return !a.following() },
			Empty: func() bool {
				ws := v.wsSig.Peek()
				if ws == nil || ws.agentShown {
					return false
				}
				a.welcomeBlock(ws)
				return true
			},
			FoldActivity:  sel != nil && sessions.IsWorkstreamOrchestrator(sel.Tags),
			NewWebView:    a.cfg.NewWebView,
			Suspended:     a.cfg.Suspended,
			StartFileDrag: a.cfg.StartFileDrag,
		})
		d := a.drafts.Load(id)
		text, texts := pasted.Split(d.Text)
		v.composer.init(text, d.Images, pastedTexts(texts))
		a.views[id] = v
		// Notify activityMemo outside any active component owner so calling
		// a.view() during mount never triggers OwnedWrites.
		a.post(func() {
			a.viewsRevSig.Update(func(n uint64) uint64 { return n + 1 })
		})
	}
	return v
}

func (v *sessionView) bumpDirty(mask uint32) {
	inc := func(n uint64) uint64 { return n + 1 }
	if mask&sessionDirtyMeta != 0 {
		v.metaRevSig.Update(inc)
	}
	if mask&sessionDirtySettings != 0 {
		v.settingsRevSig.Update(inc)
	}
	if mask&sessionDirtyStats != 0 {
		v.statsRevSig.Update(inc)
	}
	if mask&sessionDirtyTodos != 0 {
		v.todosRevSig.Update(inc)
	}
	if mask&sessionDirtyQueued != 0 {
		v.queuedRevSig.Update(inc)
	}
}

func (v *sessionView) setTurnCredits(turn observedTurnCredits) {
	v.turnCreditsSig.Set(turn)
}

// setWorkstream configures whether this Session is rendered inside a Workstream
// page with custom tab-bar chrome, or standalone (ctx == nil).
func (v *sessionView) setWorkstream(ctx *wsContext, chrome func()) {
	v.ws = ctx
	v.chrome = chrome
	if ctx != nil {
		v.SetFoldActivity(!ctx.agentShown)
	}
	v.a.post(func() {
		v.wsSig.Set(ctx)
	})
}

// focusComposer requests imperative keyboard focus on this Session's composer.
func (v *sessionView) focusComposer() {
	v.focused = true
	v.focusReqSig.Update(func(n uint64) uint64 { return n + 1 })
}

func (v *sessionView) summary() *sessions.Summary {
	return findSummary(v.a.allListed(), v.id)
}

func (v *sessionView) title() string {
	_ = v.metaRevSig.Get()
	title := L("Untitled session")
	if sel := v.summary(); sel != nil && sel.Title != "" {
		title = sel.Title
	}
	if sess := v.Session(); sess != nil {
		if st := sess.Title(); st != "" {
			title = st
		}
	}
	return title
}

// workspace returns the Session's current working directory reactively.
func (v *sessionView) workspace() string {
	_ = v.metaRevSig.Get()
	ws := ""
	if sel := v.summary(); sel != nil {
		ws = sel.Cwd
	}
	if sess := v.Session(); sess != nil {
		if cwd := sess.Cwd(); cwd != "" {
			ws = cwd
		}
	}
	return ws
}

func (v *sessionView) loaded() bool {
	_ = v.metaRevSig.Get()
	sess := v.Session()
	return sess != nil && sess.LoadState() == session.Loaded
}

// subagentNav returns the Session's subagent trail, siblings, and called subagents reactively.
func (v *sessionView) subagentNav() subagentNav {
	listed := v.a.allListed()
	return v.a.subagentNavOf(listed, findSummary(listed, v.id), v.id)
}

// keptViews is how many Sessions keep their view, the open one included:
// a view holds its transcript, parsed Markdown and decoded pictures.
const keptViews = 3

// remember notes that Session id was opened, and drops the views of the
// Sessions opened longest ago, except one that is busy.
func (a *App) remember(id string) {
	a.recent = append(slices.DeleteFunc(a.recent, func(x string) bool { return x == id }), id)
	if len(a.recent) <= keptViews {
		return
	}
	keep := map[string]bool{}
	for _, x := range a.recent[len(a.recent)-keptViews:] {
		keep[x] = true
	}
	var recent []string
	changed := false
	for _, x := range a.recent {
		v := a.views[x]
		if !keep[x] && v != nil && !v.Busy() {
			delete(a.views, x)
			a.forget(x, keep)
			changed = true
			continue
		}
		recent = append(recent, x)
	}
	a.recent = recent
	if changed {
		a.viewsRevSig.Update(func(n uint64) uint64 { return n + 1 })
	}
}

// forget drops the messages of Session id, and of the subagents it called,
// from the Store when nothing there is working or waiting for an answer:
// the Store keeps every loaded Session's messages otherwise. Opening it
// again loads it again.
func (a *App) forget(id string, keep map[string]bool) {
	if a.ctl == nil {
		return
	}
	store := a.ctl.Store()
	idle := func(x string) bool {
		st := store.Session(x)
		return st != nil && st.WorkingState() == protocol.DroidWorkingStateIdle &&
			len(a.ctl.PendingPermissions(x))+len(a.ctl.PendingAskUsers(x)) == 0
	}
	ids := []string{id}
	for _, x := range store.SessionIDs() {
		if st := store.Session(x); st != nil {
			if caller, _ := st.CallingSession(); caller == id && !keep[x] {
				ids = append(ids, x)
			}
		}
	}
	for _, x := range ids {
		if idle(x) && (a.views[x] == nil || !a.views[x].Busy()) {
			a.ctl.Forget(x)
		}
	}
}

// build mounts the web Client's SessionView: the header (or Workstream chrome),
// the transcript and the composer.
func (v *sessionView) build() {
	v.Mount()
	a := v.a
	ui.Current().Post(func() { a.setShownSession(v.id) })

	navMemo := ui.NewMemoFunc(v.subagentNav, nil)

	ui.Column().Role(ui.RoleGroup).Label(v.title).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		if v.chrome != nil {
			v.chrome()
		} else {
			v.header(navMemo.Get)
		}
		v.Transcript(a.allListed)
		v.composerArea()
	})
	v.Zoom()
}

// header is the PageHeader: the title with its actions menu, and the
// open-in controls. It drags the window.
func (v *sessionView) header(nav func() subagentNav) {
	a := v.a
	k, t := a.kit, a.kit.T

	// The web Client's leading spacer, always there, so the header's gap
	// stands before the title too: room for the traffic lights and the
	// sidebar toggle while the sidebar is hidden.
	leading := ui.AnimateTo(func() float32 {
		if a.sidebarShown() {
			return 0
		}
		return a.trafficLightClearance() + 32
	}, ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut})

	ui.Row().DragWindow().Style(
		s.Height(k.Px(44)),
		s.NoShrink(true),
		s.PaddingX(func() float32 {
			if a.narrowSig.Get() {
				return k.Px(8)
			}
			return k.Px(12)
		}),
		s.Gap(k.Px(4)),
		s.Align(s.Center),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(t.Border),
	).Children(func() {
		ui.Show(a.narrowSig, func() {
			a.openSessionsButton()
		}, func() {
			ui.Box().Style(s.NoShrink(true), s.Width(func() s.Length { return s.Px(leading.Get()) }))
		})

		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(k.Px(4)), s.Align(s.Center)).Children(func() {
			ui.Show(v.renamingSig, func() {
				v.renameField()
			}, func() {
				ui.Show(func() bool { return len(nav().trail) > 0 }, func() {
					v.sessionTrail(nav, v.title)
				}, func() {
					ui.Row().Group().Style(s.MinWidth(0), s.Gap(k.Px(4)), s.Align(s.Center)).Children(func() {
						k.IconStroke("message-square", 1.5, 14, t.MutedForeground)
						kit.TextOf(k, v.title, k.Dense(12, 14), k.Dense(18, 20)).Role(ui.RoleHeading).Style(
							s.FontWeight(s.Medium),
							s.TextColor(t.Foreground),
							s.SingleLine(true),
							s.Shrink(1),
						)
						v.sessionActions()
					})
				})
			})
		})

		ui.Row().Style(s.Gap(k.Px(2)), s.NoShrink(true), s.Align(s.Center)).Children(func() {
			v.jobsMenu()
			v.subagentMenu(nav)
			v.gitButton(v.Session, v.loaded)
			v.openInButton(v.workspace)
		})
	})
}

// sessionActions is the menu by the header's title: rename, pin, copy and
// archive the Session, as its row's context menu in the sidebar does.
// Quiet until the title is hovered.
func (v *sessionView) sessionActions() {
	a := v.a
	k, t := a.kit, a.kit.T
	c := ui.Current()
	b := ui.ButtonBase().Role(ui.RoleMenuButton).Label(L("Session actions")).Tooltip(L("Session actions")).
		Expanded(v.actionsOpenSig).
		OnClick(func() { v.actionsOpenSig.Set(!v.actionsOpenSig.Peek()) }).
		BaseStyle(
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Width(k.Px(24)),
			s.Height(k.Px(24)),
			s.Radius(k.Px(8)),
			s.Cursor(s.CursorPointer),
			s.Opacity(0),
			s.GroupHover(s.Opacity(1)),
			s.Focused(s.Opacity(1)),
			s.Hover(s.Background(t.Muted)),
		).
		Style(s.When(v.actionsOpenSig, s.Opacity(1), s.Background(t.Muted)))
	b.Children(func() { k.Icon("ellipsis", 14, t.MutedForeground) })

	separator := func() {
		ui.Box().Style(s.Height(1), s.Background(t.Border), s.Margin(k.Px(4), -k.Px(4)))
	}
	k.MenuPopup(b, v.actionsOpenSig, false, L("Session actions"), func() {
		ui.Dynamic(func() {
			_ = a.prefsRevSig.Get()
			sel := v.summary()
			title := v.title()
			workspace := v.workspace()
			summary := sessions.Summary{SessionID: v.id, Title: title, Cwd: workspace}
			if sel != nil {
				summary = *sel
				summary.Title, summary.Cwd = title, workspace
			}
			k.MenuItem(v.actionsOpenSig, "pencil", L("Rename"), func() {
				v.renameSig.Set(title)
				v.renamingSig.Set(true)
			})
			pin, icon := L("Pin"), "pin"
			if prefs.PinnedSessions.Has(a.prefs, v.id) {
				pin, icon = L("Unpin"), "pin-off"
			}
			k.MenuItem(v.actionsOpenSig, icon, pin, func() {
				prefs.PinnedSessions.Toggle(a.prefs, v.id)
				a.syncPrefs()
			})
			separator()
			k.MenuItem(v.actionsOpenSig, "copy", L("Copy session ID"), func() {
				c.WriteClipboard(v.id)
			})
			k.MenuItem(v.actionsOpenSig, "file-text", L("Copy session details"), func() {
				a.copySessionDetails(summary)
			})
			if sel == nil {
				return
			}
			separator()
			archLbl, archIcon := L("Archive"), "archive"
			if sel.ArchivedAt != "" {
				archLbl, archIcon = L("Unarchive"), "archive-restore"
			}
			k.MenuItem(v.actionsOpenSig, archIcon, archLbl, func() {
				if sel.ArchivedAt == "" && sel.Worktree.Ephemeral() {
					a.askArchive(summary)
				} else {
					go a.toggleArchive(summary)
				}
			})
		})
	})
}

func (v *sessionView) renameField() {
	a := v.a
	k, t := a.kit, a.kit.T
	save := func() {
		v.renamingSig.Set(false)
		curTitle := ui.Untrack(v.title)
		if next := trimOr(v.renameSig.Peek(), ""); next != "" && next != curTitle {
			go a.renameSession(v.id, next)
		}
	}
	ui.TextInputBase(v.renameSig).
		OnSubmit(save).
		Label(L("Session title")).
		AutoFocus().
		OnKey(func(ev ui.KeyEvent) bool {
			if ev.Mods == 0 && ev.Key == ui.KeyEscape {
				v.renamingSig.Set(false)
				return true
			}
			return false
		}).
		Style(
			s.Grow(1),
			s.MaxWidth(k.Px(448)),
			s.Height(k.Px(28)),
			s.PaddingX(k.Px(8)),
			theme.Surface(t.Background, t.Border, k.Px(8)),
			s.FontSize(k.Px(14)),
			s.FontWeight(s.Medium),
			s.TextColor(t.Foreground),
		)
	k.IconButton("check", L("Save title"), 24).OnClick(save)
	k.IconButton("x", L("Cancel rename"), 24).OnClick(func() { v.renamingSig.Set(false) })
}

// openInApps is the installed apps that open a folder, read once.
var openInApps = sync.OnceValue(func() []host.OpenInApp {
	home, _ := os.UserHomeDir()
	return host.LocateOpenInApps(runtime.GOOS, home, func(p string) bool {
		_, err := os.Stat(p)
		return err == nil
	})
})

// appIcons are the apps' icons, read as they are first shown.
var appIcons sync.Map // app id -> *ui.Bitmap (nil when it has none)

func (a *App) loadAppIcon(app host.OpenInApp) *ui.Bitmap {
	if b, ok := appIcons.Load(app.ID); ok {
		bm, _ := b.(*ui.Bitmap)
		return bm
	}
	if a.cfg.FileIcon == nil {
		appIcons.Store(app.ID, (*ui.Bitmap)(nil))
		return nil
	}
	png, err := a.cfg.FileIcon(app.AppPath, 64)
	if err != nil {
		appIcons.Store(app.ID, (*ui.Bitmap)(nil))
		return nil
	}
	bm, err := ui.DecodeBitmap(png)
	if err != nil {
		appIcons.Store(app.ID, (*ui.Bitmap)(nil))
		return nil
	}
	appIcons.Store(app.ID, bm)
	return bm
}

// preferredApp is the remembered app while it is installed, else the file
// manager (Finder, File Explorer), else the first.
func preferredApp(apps []host.OpenInApp, remembered string) (host.OpenInApp, bool) {
	for _, id := range []string{remembered, "finder", "explorer"} {
		for _, app := range apps {
			if app.ID == id {
				return app, true
			}
		}
	}
	if len(apps) > 0 {
		return apps[0], true
	}
	return host.OpenInApp{}, false
}

// openInButton is Waku's split control: the icon opens the Workspace in
// the preferred app, the chevron lists every installed one.
func (v *sessionView) openInButton(workspace func() string) {
	a := v.a
	k, t := a.kit, a.kit.T
	if a.following() {
		return
	}
	appsFn := a.cfg.OpenInApps
	if appsFn == nil {
		appsFn = openInApps
	}
	list := appsFn()
	if len(list) == 0 {
		return
	}

	preferred := func() host.OpenInApp {
		_ = a.prefsRevSig.Get()
		p, _ := preferredApp(list, prefs.OpenInApp.Get(a.prefs))
		return p
	}
	open := func(app host.OpenInApp) {
		ws := ui.Untrack(workspace)
		prefs.OpenInApp.Set(a.prefs, app.ID)
		a.syncPrefs()
		go func() { _ = host.OpenIn(list, ws, app.ID) }()
	}
	appIconView := func(getApp func() host.OpenInApp) {
		bmAsync := ui.NewAsync(func() string { return getApp().ID }, func(_ context.Context, id string) (*ui.Bitmap, error) {
			for _, app := range list {
				if app.ID == id {
					return a.loadAppIcon(app), nil
				}
			}
			return nil, nil
		})
		ui.Show(func() bool { return bmAsync.Get() != nil }, func() {
			ui.Image(func() ui.ImageSource { return bmAsync.Get() }).Style(
				s.Width(k.Px(16)),
				s.Height(k.Px(16)),
				s.NoShrink(true),
			)
		}, func() {
			k.Icon("folder-open", 16, t.MutedForeground)
		})
	}

	ui.Show(func() bool { return workspace() != "" }, func() {
		ui.Row().Style(
			s.Height(k.Px(28)),
			s.Radius(k.Px(8)),
			theme.Border(t.Border),
			s.Align(s.Center),
		).Children(func() {
			mainLbl := func() string { return L("Open in %s", preferred().Label) }
			mainBtn := ui.ButtonBase().Label(mainLbl).Tooltip(mainLbl).
				OnClick(func() { open(ui.Untrack(preferred)) }).
				BaseStyle(
					s.Direction(s.Horizontal),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Height(s.Fill),
					s.PaddingX(k.Px(6)),
					s.Radius(k.Px(8), 0, 0, k.Px(8)),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(t.Accent)),
				)
			mainBtn.Children(func() { appIconView(preferred) })

			ui.Box().Style(s.Width(1), s.Height(s.Fill), s.Background(t.Border))

			more := ui.ButtonBase().Label(L("Open in another app")).Tooltip(L("Open in another app")).
				Expanded(v.openInSig).
				OnClick(func() { v.openInSig.Set(!v.openInSig.Peek()) }).
				BaseStyle(
					s.Direction(s.Horizontal),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Height(s.Fill),
					s.Width(k.Px(18)),
					s.Radius(0, k.Px(8), k.Px(8), 0),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(t.Accent)),
				).
				Style(s.When(v.openInSig, s.Background(t.Accent)))
			more.Children(func() { k.Icon("chevron-down", 12, t.MutedForeground) })

			k.MenuPopup(more, v.openInSig, true, L("Open in"), func() {
				for _, itemApp := range list {
					app := itemApp
					isCur := func() bool { return preferred().ID == app.ID }
					item := ui.ButtonBase().Key(app.ID).Role(ui.RoleMenuItemRadio).
						Checked(isCur).Label(app.Label).
						OnClick(func() {
							v.openInSig.Set(false)
							open(app)
						}).
						BaseStyle(
							s.Direction(s.Horizontal),
							s.Align(s.Center),
							s.Justify(s.Start),
							s.Gap(k.Px(8)),
							s.Padding(k.Px(6), k.Px(8)),
							s.Radius(k.Px(6)),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(t.Accent)),
						)
					item.Children(func() {
						appIconView(func() host.OpenInApp { return app })
						k.Text(app.Label, 14, 20).Style(s.TextColor(t.PopoverForeground), s.SingleLine(true), s.Grow(1))
						ui.Box().Style(s.Width(k.Px(16)), s.Height(k.Px(16)), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
							ui.Show(isCur, func() {
								k.Icon("check", 14, t.PopoverForeground)
							})
						})
					})
				}
			})
		})
	})
}

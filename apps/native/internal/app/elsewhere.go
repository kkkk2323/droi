package app

import (
	"slices"
	"unicode"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/host"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// The Daemon lists only the Sessions of the organization its account
// belongs to, so a switch to an account of another organization would
// empty the sidebar of the first one's. The Host keeps each organization's
// list (host.RecordSessions); the sidebar shows the other signed-in
// accounts' Sessions beside the live ones, muted and marked with their
// account. Opening one moves it to the account in use (host.TakeSession),
// as droid opens a Session only under its own organization; a switch to
// its account is offered when the move fails.

// elsewhereState is what the window knows of other accounts' Sessions.
type elsewhereState struct {
	// accounts are the shown Sessions of other accounts, by id.
	accounts map[string]host.AccountInfo
	extra    []sessions.Summary
	// unopened are the Sessions routed to while another account's: they
	// load once the Daemon lists them, after the switch.
	unopened map[string]unopenedSession
	// confirm is the Session whose switch was asked for and waits, while
	// other Sessions work, for "Switch anyway".
	confirm string
	// taking are the Sessions being moved to the account in use, until they
	// open; takeErr why a move failed.
	taking  map[string]bool
	takeErr map[string]string
}

// unopenedSession is a Session waiting for the switch to its account.
type unopenedSession struct {
	acc host.AccountInfo
	sum *sessions.Summary
}

// noteUnopened keeps Session id, shown as another account's, until the
// Daemon of that account lists it.
func (a *App) noteUnopened(id string, acc host.AccountInfo) {
	e := &a.elsewhere
	if e.unopened == nil {
		e.unopened = map[string]unopenedSession{}
	}
	u := unopenedSession{acc: acc}
	if sum := findSummary(e.extra, id); sum != nil {
		cp := *sum
		u.sum = &cp
	}
	e.unopened[id] = u
	a.notifyElsewhere()
}

// keepList gives the Host the whole list, once every page is read, to keep
// for the account's organization.
func (a *App) keepList(list []sessions.Summary) {
	h := a.cfg.Host
	if h == nil || a.following() {
		return
	}
	go func() {
		if acc := h.LoginState().Account; acc != nil && acc.OrgID != nil {
			if err := h.RecordSessions(*acc.OrgID, list); err == nil {
				a.post(a.notifyElsewhere)
			}
		}
	}()
}

// mergeElsewhere adds the other signed-in accounts' Sessions to listed,
// those the Daemon does not list itself. Called from a.allListedMemo.
func (a *App) mergeElsewhere(listed []sessions.Summary) []sessions.Summary {
	h := a.cfg.Host
	e := &a.elsewhere
	if h == nil || a.following() {
		e.accounts, e.extra = nil, nil
		return listed
	}
	a.hostRev()
	a.elsewhereRevSig.Get()
	live := make(map[string]bool, len(listed))
	for _, sum := range listed {
		live[sum.SessionID] = true
	}
	e.accounts, e.extra = map[string]host.AccountInfo{}, nil
	for _, sum := range h.SessionsElsewhere() {
		if live[sum.SessionID] || e.accounts[sum.SessionID].Login != nil {
			continue
		}
		e.accounts[sum.SessionID] = sum.Account
		e.extra = append(e.extra, sum.Summary)
	}
	if len(e.extra) == 0 {
		return listed
	}
	return append(slices.Clip(listed), e.extra...)
}

// syncElsewhereOpened opens any Session that was waiting for a switch or take
// once the active Daemon lists it. Called from App.View's WatchFunc apply.
func (a *App) syncElsewhereOpened(listed []sessions.Summary) {
	e := &a.elsewhere
	if len(e.unopened) == 0 {
		return
	}
	changed := false
	for id := range e.unopened {
		if _, stillElsewhere := e.accounts[id]; stillElsewhere {
			continue
		}
		if findSummary(listed, id) == nil {
			continue
		}
		delete(e.unopened, id)
		delete(e.taking, id)
		a.view(id).Open()
		a.remember(id)
		changed = true
	}
	if changed {
		a.notifyElsewhere()
	}
}

// elsewhereOf is the account a Session routed to belongs to, while the
// Daemon cannot open it, and the Session as last listed. Pure read-only.
func (a *App) elsewhereOf(id string, listed []sessions.Summary) (host.AccountInfo, *sessions.Summary, bool) {
	a.elsewhereRevSig.Get()
	e := &a.elsewhere
	if acc, ok := e.accounts[id]; ok {
		return acc, findSummary(listed, id), true
	}
	u, ok := e.unopened[id]
	if !ok {
		return host.AccountInfo{}, nil, false
	}
	if findSummary(listed, id) == nil {
		return u.acc, u.sum, true
	}
	return host.AccountInfo{}, nil, false
}

// openElsewhereSession starts moving Session id to the active account when it
// belongs to another account, reporting whether it is still elsewhere.
func (a *App) openElsewhereSession(id string) bool {
	listed := ui.Untrack(a.allListed)
	e := &a.elsewhere
	if acc, ok := e.accounts[id]; ok {
		a.takeSession(id, acc)
		return true
	}
	if _, ok := e.unopened[id]; ok && findSummary(listed, id) == nil {
		return true
	}
	return false
}

// elsewhereAccount returns the other account a listed Session belongs to.
func (a *App) elsewhereAccount(id string) (host.AccountInfo, bool) {
	acc, ok := a.elsewhere.accounts[id]
	return acc, ok
}

// accountInitial is the first letter of an account's name, as its mark shows.
func accountInitial(name string) string {
	r, _ := utf8.DecodeRuneInString(name)
	return string(unicode.ToUpper(r))
}

// elsewhereMark is a sidebar row's sign that its Session is another
// account's: that account's initial in a small disc.
func (a *App) elsewhereMark(acc host.AccountInfo) {
	k, t := a.kit, a.kit.T
	who := accountWho(acc)
	ui.Box().Role(ui.RoleImage).Label(L("Belongs to %s", who)).Tooltip(L("Belongs to %s", who)).Style(
		s.Width(k.Px(16)),
		s.Height(k.Px(16)),
		s.NoShrink(true),
		theme.Surface(t.Background, t.Border, k.Px(8)),
		s.Align(s.Center),
		s.Justify(s.Center),
	).Children(func() {
		k.Text(accountInitial(who), 9, 12).Style(s.FontWeight(s.Semibold), s.TextColor(t.MutedForeground))
	})
}

// takeSession moves Session id, another account's, to the account in use;
// it opens once the Daemon lists it. A move that failed is not tried again
// until Droi starts again.
func (a *App) takeSession(id string, acc host.AccountInfo) {
	e := &a.elsewhere
	a.noteUnopened(id, acc)
	if e.taking[id] || e.takeErr[id] != "" {
		return
	}
	if e.taking == nil {
		e.taking, e.takeErr = map[string]bool{}, map[string]string{}
	}
	e.taking[id] = true
	a.notifyElsewhere()
	h := a.cfg.Host
	go func() {
		err := h.TakeSession(id)
		if err == nil {
			a.reloadList()
			return
		}
		a.post(func() {
			delete(e.taking, id)
			e.takeErr[id] = err.Error()
			a.notifyElsewhere()
		})
	}()
}

// activeWho is who the account in use is signed in as.
func (a *App) activeWho() string {
	for _, acc := range a.cfg.Host.Accounts() {
		if acc.Active {
			return accountWho(acc)
		}
	}
	return ""
}

// askSwitchFor asks to switch to the account Session id belongs to: at
// once when no Session works, else after "Switch anyway".
func (a *App) askSwitchFor(id string) {
	a.elsewhere.confirm = id
	a.notifyElsewhere()
	a.Go(Route{Name: "session", SessionID: id})
}

// elsewhereView is the page of another account's Session: what it is,
// whose, and a way to switch to that account, after which it opens.
func (a *App) elsewhereView(id string) {
	k, t := a.kit, a.kit.T
	e := &a.elsewhere

	doSwitch := func(acc host.AccountInfo) {
		e.confirm = ""
		a.noteUnopened(id, acc)
		a.switchAccount(acc.ID)
	}

	// Auto-switch immediately when confirm was requested and nothing is working.
	type autoSwitchKey struct {
		goNow bool
		accID string
	}
	ui.Watch(func() autoSwitchKey {
		a.hostRev()
		a.elsewhereRevSig.Get()
		listed := a.allListed()
		working := len(a.currentActivity())
		acc, _, ok := a.elsewhereOf(id, listed)
		if !ok || a.cfg.Host == nil {
			return autoSwitchKey{}
		}
		switching := acc.ID == a.cfg.Host.ActiveAccount()
		if e.confirm == id && working == 0 && !switching {
			return autoSwitchKey{goNow: true, accID: acc.ID}
		}
		return autoSwitchKey{}
	}, func(k, _ autoSwitchKey) {
		if !k.goNow {
			return
		}
		listed := ui.Untrack(a.allListed)
		type foundAcc struct {
			acc host.AccountInfo
			ok  bool
		}
		res := ui.Untrack(func() foundAcc {
			acc, _, ok := a.elsewhereOf(id, listed)
			return foundAcc{acc: acc, ok: ok}
		})
		if res.ok && res.acc.ID == k.accID {
			doSwitch(res.acc)
		}
	})

	titleText := func() string {
		_, sel, _ := a.elsewhereOf(id, a.allListed())
		if sel != nil && sel.Title != "" {
			return sel.Title
		}
		return L("Untitled session")
	}

	ui.Column().Role(ui.RoleGroup).Label(titleText).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Box().DragWindow().Style(s.Height(44), s.NoShrink(true))
		ui.Column().Style(
			s.Grow(1),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Padding(0, k.Px(32), k.Px(64), k.Px(32)),
		).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.MaxWidth(k.Px(440)), s.Gap(k.Px(16))).Children(func() {
				ui.Dynamic(func() {
					a.hostRev()
					a.elsewhereRevSig.Get()
					listed := a.allListed()
					working := len(a.currentActivity())
					acc, sel, ok := a.elsewhereOf(id, listed)
					if !ok || a.cfg.Host == nil {
						return
					}
					who := accountWho(acc)
					title, workspace := L("Untitled session"), ""
					if sel != nil {
						title, workspace = sel.Title, sel.Cwd
					}
					switching := acc.ID == a.cfg.Host.ActiveAccount()

					ui.Column().Style(s.Gap(k.Px(2))).Children(func() {
						k.Text(title, 16, 24).Role(ui.RoleHeading).Style(s.FontWeight(s.Semibold))
						if workspace != "" {
							k.Text(workspace, 12, 16).Style(s.TextColor(t.MutedForeground), s.SingleLine(true))
						}
					})
					ui.Row().Style(
						s.Gap(k.Px(12)),
						s.Align(s.Start),
						s.Padding(k.Px(12), k.Px(16)),
						s.Radius(k.Px(14)),
						s.Background(t.Muted),
					).Children(func() {
						a.accountMark(accountInitial(who), "user-round")
						ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(k.Px(2))).Children(func() {
							k.Text(L("This session belongs to %s.", who), 13, 20).Style(s.FontWeight(s.Medium))
							k.Text(L("droid opens a session only under the account it belongs to. Switch to that account to continue it here."), 12, 18).Style(s.TextColor(t.MutedForeground))
						})
					})
					if e.taking[id] && !switching {
						ui.Row().Role(ui.RoleStatus).Style(s.Gap(k.Px(8)), s.Align(s.Center)).Children(func() {
							k.Spinner(14, t.MutedForeground)
							k.Text(L("Opening it under %s…", a.activeWho()), 13, 20).Style(s.TextColor(t.MutedForeground))
						})
						return
					}
					if err := e.takeErr[id]; err != "" && !switching {
						k.Text(L("Could not move it to %s: %s", a.activeWho(), err), 13, 20).Role(ui.RoleStatus).Style(s.TextColor(t.DestructiveForeground))
					}
					switch {
					case switching:
						ui.Row().Role(ui.RoleStatus).Style(s.Gap(k.Px(8)), s.Align(s.Center)).Children(func() {
							k.Spinner(14, t.MutedForeground)
							k.Text(L("Switching to %s…", who), 13, 20).Style(s.TextColor(t.MutedForeground))
						})
					case e.confirm == id:
						msg := L("%d sessions are working. Switching restarts the Daemon and stops them.", working)
						if working == 1 {
							msg = L("A session is working. Switching restarts the Daemon and stops it.")
						}
						k.Text(msg, 13, 20).Role(ui.RoleStatus).Style(s.TextColor(t.MutedForeground))
						ui.Row().Style(s.Gap(k.Px(8))).Children(func() {
							k.SmallButton(kit.Ghost, L("Cancel"), "").OnClick(func() {
								e.confirm = ""
								a.notifyElsewhere()
							})
							k.SmallButton(kit.Primary, L("Switch anyway"), "").OnClick(func() {
								doSwitch(acc)
							})
						})
					default:
						k.SmallButton(kit.Primary, L("Switch to %s", who), "").Style(s.AlignSelf(s.Start)).OnClick(func() {
							e.confirm = id
							a.notifyElsewhere()
						})
					}
				})
			})
		})
	})
}

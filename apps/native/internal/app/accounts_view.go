package app

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/dashkit"
	"github.com/kkkk2323/droi/apps/native/pkg/host"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// accountsState is the Accounts group's: the switch or removal waiting for
// an answer ("switch:<id>", "remove:<id>"), and the add flow's start.
type accountsState struct {
	confirm  *ui.Signal[string]
	starting *ui.Signal[bool]
	err      *ui.Signal[string]
	opened   string
	// details are the accounts whose usage shows each window in full.
	details *ui.Set[string]
}

func (st *accountsState) init() {
	if st.confirm == nil {
		st.confirm = ui.NewSignal("")
	}
	if st.starting == nil {
		st.starting = ui.NewSignal(false)
	}
	if st.err == nil {
		st.err = ui.NewSignal("")
	}
	if st.details == nil {
		st.details = ui.NewSet[string]()
	}
}

// accountMotion is how an account row and what opens under it come and go:
// rare, so they ease in rather than jump.
var accountMotion = s.Of(
	ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut},
		Size:      true,
	}),
	s.Enter(s.Collapse(true)),
	s.Exit(s.Collapse(true)),
)

func accountsListKey(accounts []host.AccountInfo) string {
	var b strings.Builder
	for _, acc := range accounts {
		b.WriteString(acc.ID)
		b.WriteByte('\x1f')
		if acc.Active {
			b.WriteByte('A')
		}
		if acc.Login != nil {
			b.WriteByte('L')
		}
		b.WriteByte('\x1e')
	}
	return b.String()
}

func signedInAccountIDs(accounts []host.AccountInfo) string {
	var b strings.Builder
	for _, acc := range accounts {
		if acc.Login != nil {
			b.WriteString(acc.ID)
			b.WriteByte('\x1e')
		}
	}
	return b.String()
}

func (a *App) accountsWithActiveLogin() ([]host.AccountInfo, host.LoginState, int) {
	h := a.cfg.Host
	login := h.LoginState()
	accounts := h.Accounts()
	signedIn := 0
	for _, acc := range accounts {
		if acc.Login != nil {
			signedIn++
		}
	}
	for i, acc := range accounts {
		if acc.Active && acc.Login == nil && login.Status == host.SignedIn {
			accounts[i].Login = login.Account
		}
	}
	return accounts, login, signedIn
}

// accountsGroup lists the Factory accounts the Daemon can run as (ADR
// 0017): the one in use, which signs in and out, the others to switch to
// or remove, and a way to add one.
func (a *App) accountsGroup() {
	h := a.cfg.Host
	a.accounts.init()
	a.signIn.init()
	c := ui.Current()

	// Open the browser once per device-flow code when adding an account.
	type addPendingURL struct{ code, url string }
	ui.Watch(func() addPendingURL {
		a.hostRev()
		adding := h.AddingAccount()
		if p := adding.Pending; adding.Status == host.Pending && p != nil {
			return addPendingURL{code: p.UserCode, url: p.VerificationURIComplete}
		}
		return addPendingURL{}
	}, func(p, _ addPendingURL) {
		if p.url != "" && p.code != "" && a.accounts.opened != p.code {
			a.accounts.opened = p.code
			c.OpenURL(p.url)
		}
	})

	// Trigger usage refresh on mount and whenever signed-in accounts change.
	ui.Watch(func() string {
		a.hostRev()
		return signedInAccountIDs(h.Accounts())
	}, func(_, _ string) {
		for _, acc := range h.Accounts() {
			if acc.Login != nil {
				h.RefreshUsage(acc.ID)
			}
		}
	})

	ui.DynamicOn(func() string {
		a.hostRev()
		accounts, _, _ := a.accountsWithActiveLogin()
		return accountsListKey(accounts)
	}, func(_ string) {
		accounts, _, _ := a.accountsWithActiveLogin()
		rows := make([]func(), 0, len(accounts)+1)
		for _, acc := range accounts {
			id := acc.ID
			rows = append(rows, func() { a.accountRow(id) })
		}
		rows = append(rows, a.addAccountRow)
		a.kit.SettingGroup(L("Accounts"), L("Signing out of the account shared with droid in the terminal signs droid out there too. All accounts share skills, droids, MCP servers, settings and sessions. Switching restarts the Daemon."), rows...)
	})
}

// accountWho is who an account is signed in as.
func accountWho(acc host.AccountInfo) string {
	l := acc.Login
	if l == nil {
		return L("Signed out")
	}
	if l.Email != nil {
		return *l.Email
	}
	return l.UserID
}

// accountName is what an account row says: who, then only what tells it
// apart from the others: that it shares its login with droid in the
// terminal, and its organization when another account has the same name.
func accountName(acc host.AccountInfo, accounts []host.AccountInfo) (name, detail string) {
	name = accountWho(acc)
	var parts []string
	if acc.ID == "" && len(accounts) > 1 {
		parts = append(parts, L("Shared with droid in the terminal"))
	}
	if l := acc.Login; l != nil && l.OrgID != nil {
		for _, o := range accounts {
			if o.ID != acc.ID && o.Login != nil && accountWho(o) == name {
				parts = append(parts, *l.OrgID)
				break
			}
		}
	}
	return name, strings.Join(parts, " · ")
}

type accountRowData struct {
	acc      host.AccountInfo
	accounts []host.AccountInfo
	login    host.LoginState
	usage    host.UsageState
	name     string
	detail   string
	pending  bool
	others   bool
	found    bool
}

func (a *App) readAccountRow(id string) accountRowData {
	a.hostRev()
	accounts, login, signedIn := a.accountsWithActiveLogin()
	for _, acc := range accounts {
		if acc.ID != id {
			continue
		}
		name, detail := accountName(acc, accounts)
		pending := acc.Active && login.Status == host.Pending && login.Pending != nil
		var usage host.UsageState
		if acc.Login != nil {
			usage = a.cfg.Host.AccountUsage(acc.ID)
		}
		return accountRowData{
			acc:      acc,
			accounts: accounts,
			login:    login,
			usage:    usage,
			name:     name,
			detail:   detail,
			pending:  pending,
			others:   signedIn > 1,
			found:    true,
		}
	}
	return accountRowData{}
}

func (a *App) accountRow(accID string) {
	h := a.cfg.Host
	k, t := a.kit, a.kit.T
	st := &a.accounts
	read := func() accountRowData { return a.readAccountRow(accID) }

	ui.Column().Key("account:"+accID).Role(ui.RoleGroup).Label(func() string { return read().name }).Style(
		accountMotion,
		s.Padding(k.Px(12), k.Px(16)),
	).Children(func() {
		ui.Row().Style(s.Gap(k.Px(12)), s.Align(s.Center)).Children(func() {
			ui.DynamicOn(func() string {
				d := read()
				if d.acc.Login != nil {
					return accountInitial(d.name)
				}
				return ""
			}, func(initial string) {
				a.accountMark(initial, "user-round")
			})
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
				ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center), s.MinWidth(0)).Children(func() {
					kit.TextOf(k, func() string { return read().name }, 14, 20).Role(ui.RoleHeading).Style(
						s.FontWeight(s.Medium),
						s.TextColor(func() s.Color {
							if read().acc.Login == nil {
								return t.MutedForeground
							}
							return t.Foreground
						}),
						s.SingleLine(true),
						s.Shrink(1),
						s.MinWidth(0),
					)
					ui.DynamicOn(func() string { return planName(read().usage.Subscription) }, func(plan string) {
						if plan != "" {
							a.planBadge(plan)
						}
					})
				})
				detailText := func() string {
					d := read()
					if d.pending {
						return L("Your browser opened Factory. Enter this code there if it asks for one.")
					}
					return d.detail
				}
				ui.Show(func() bool { return detailText() != "" }, func() {
					kit.TextOf(k, detailText, 12, 16).Style(s.TextColor(t.MutedForeground))
				})
				ui.Dynamic(func() {
					d := read()
					if d.acc.Login != nil && !d.pending {
						a.subscriptionLine(d.usage.Subscription)
					}
				})
			})
			ui.Row().Style(s.Gap(k.Px(8)), s.NoShrink(true), s.Align(s.Center)).Children(func() {
				ui.Show(func() bool { return read().acc.Active }, func() {
					a.activeAccountControls(read)
				}, func() {
					k.SmallButton(kit.Outline, L("Switch"), "").
						Label(func() string { return L("Switch to %s", read().name) }).
						OnClick(func() {
							if len(a.activityNow()) > 0 {
								st.confirm.Set("switch:" + accID)
							} else {
								a.switchAccount(accID)
							}
						})
					if accID != "" {
						k.IconButton("trash", L("Remove %s", ui.Untrack(func() string { return read().name })), 32).
							Label(func() string { return L("Remove %s", read().name) }).
							OnClick(func() { st.confirm.Set("remove:" + accID) })
					}
				})
			})
		})

		ui.DynamicOn(func() string {
			d := read()
			if d.pending && d.login.Pending != nil {
				return d.login.Pending.UserCode + "\x1f" + d.login.Pending.VerificationURIComplete
			}
			return ""
		}, func(key string) {
			if key == "" {
				return
			}
			if p := h.LoginState().Pending; p != nil {
				a.signInCode(p)
			}
		})

		errMsg := func() string {
			d := read()
			if !d.acc.Active {
				return ""
			}
			msg := a.signIn.err.Get()
			if msg == "" && d.login.Status == host.SignedOut {
				msg = d.login.Error
			}
			return msg
		}
		ui.Show(func() bool { return errMsg() != "" }, func() {
			a.accountError(errMsg)
		})

		ui.Show(func() bool { return st.confirm.Get() == "switch:"+accID }, func() {
			a.accountQuestion(func() string {
				working := len(a.currentActivity())
				if working == 1 {
					return L("A session is working. Switching restarts the Daemon and stops it.")
				}
				return L("%d sessions are working. Switching restarts the Daemon and stops them.", working)
			}, L("Switch anyway"), kit.Primary, func() { a.switchAccount(accID) })
		})
		ui.Show(func() bool { return st.confirm.Get() == "remove:"+accID }, func() {
			a.accountQuestion(
				func() string {
					return L("Droi deletes this account's login from this computer. Skills, settings and sessions stay.")
				},
				L("Remove"),
				kit.Destructive,
				func() {
					if err := h.RemoveAccount(accID); err != nil {
						a.setSettingsErr(err.Error())
					}
				},
			)
		})

		ui.Show(func() bool {
			d := read()
			return d.acc.Login != nil && !d.pending
		}, func() {
			// Under the whole row, lined up with its text, so the meters have
			// the card's width rather than what the buttons leave.
			ui.Column().Style(
				s.Gap(k.Px(10)),
				s.Margin(k.Px(10), 0, k.Px(2), k.Px(40)),
			).Children(func() {
				a.usageMeters(accID, read)
				ui.Show(func() bool {
					d := read()
					return d.acc.Active && d.others && nearLimit(d.usage)
				}, func() {
					k.Text(L("This account is close to its limit. Switch to one with room left."), 12, 16).Role(ui.RoleStatus).Style(s.TextColor(t.Attention))
				})
			})
		})
	})
}

// activeAccountControls are the account in use's: that it is in use, and
// signing it out, in, or back out of a sign-in under way.
func (a *App) activeAccountControls(read func() accountRowData) {
	h := a.cfg.Host
	k := a.kit
	k.StatusPillWith(
		func() bool { return read().login.Status == host.SignedIn },
		func() string { return L("In use") },
	)
	ui.DynamicOn(func() host.LoginStatus { return read().login.Status }, func(status host.LoginStatus) {
		switch status {
		case host.SignedIn:
			k.SmallButton(kit.Outline, L("Sign out"), "log-out").OnClick(func() {
				if err := h.SignOut(); err != nil {
					a.setSettingsErr(err.Error())
				}
			})
		case host.Pending:
			k.SmallButton(kit.Ghost, L("Cancel"), "").OnClick(func() {
				h.Auth.CancelSignIn()
			})
		default:
			ui.Show(a.signIn.starting, func() {
				k.SmallButton(kit.Primary, L("Opening Factory…"), "").Disabled(true)
			}, func() {
				k.SmallButton(kit.Primary, L("Sign in"), "").OnClick(a.startSignIn)
			})
		}
	})
}

// usageWindowView is a window of a pool with its name.
type usageWindowView struct {
	key, label string
	w          host.UsageWindow
}

// usageWindows are a pool's windows, shortest first.
func usageWindows(p host.UsagePool) []usageWindowView {
	return []usageWindowView{{"5h", L("5h"), p.FiveHour}, {"week", L("Week"), p.Weekly}, {"month", L("Month"), p.Monthly}}
}

// usagePoolView is a billing pool as the Account tab shows it.
type usagePoolView struct {
	key, name string
	pool      host.UsagePool
}

// windowName is what a window is called on its own: Core's carry the
// pool's name, Standard's are the account's usage as droid shows it.
func (p usagePoolView) windowName(w usageWindowView) string {
	if p.key == "core" {
		return p.name + " " + w.label
	}
	return w.label
}

// drawsOn reports that a pool is in use: one of its windows runs with some
// of it used.
func drawsOn(p host.UsagePool, now time.Time) bool {
	for _, w := range usageWindows(p) {
		if w.w.Active(now) && w.w.Percent > 0 {
			return true
		}
	}
	return false
}

// usageLeft is the share of a window left and when it resets. A window
// that is not running has all of it.
func usageLeft(w host.UsageWindow, now time.Time) (left int, reset string) {
	if !w.Active(now) {
		return 100, L("Not started")
	}
	return max(100-int(math.Ceil(w.Percent)), 0), resetText(w.Ends.Sub(now), now)
}

// usageColors are a window's bar or ring and its share's text: quiet until
// a fifth is left, then the attention color, red once none is.
func (a *App) usageColors(left int) (fill, text s.Color) {
	t := a.kit.T
	switch {
	case left <= 0:
		return t.Destructive, t.Destructive
	case left <= 20:
		return t.Attention, t.Attention
	}
	return t.Foreground.Alpha(0.55), t.Foreground
}

// usageMeters is an account's usage under its row: a ring per window of
// Standard, and of Core once it is in use, and on "Details" each window's
// share left and when it resets.
func (a *App) usageMeters(id string, read func() accountRowData) {
	k, t := a.kit, a.kit.T
	st := &a.accounts

	type metersKey struct {
		hasUsage bool
		hasCore  bool
	}
	ui.DynamicOn(func() metersKey {
		u := read().usage.Usage
		if u == nil {
			return metersKey{}
		}
		return metersKey{hasUsage: true, hasCore: drawsOn(u.Core, time.Now())}
	}, func(mk metersKey) {
		if !mk.hasUsage {
			kit.TextOf(k, func() string {
				if err := read().usage.Err; err != "" {
					return L("Usage unavailable: %s", err)
				}
				return L("Checking usage…")
			}, 12, 16).Role(ui.RoleStatus).Style(s.TextColor(t.MutedForeground))
			return
		}

		poolSpecs := []struct{ key, name string }{{"standard", L("Standard")}}
		if mk.hasCore {
			poolSpecs = append(poolSpecs, struct{ key, name string }{"core", L("Core")})
		}
		windowSpecs := []struct{ key, label string }{
			{"5h", L("5h")},
			{"week", L("Week")},
			{"month", L("Month")},
		}
		windowOf := func(poolKey, winKey string) host.UsageWindow {
			u := read().usage.Usage
			if u == nil {
				return host.UsageWindow{}
			}
			pool := u.Standard
			if poolKey == "core" {
				pool = u.Core
			}
			switch winKey {
			case "5h":
				return pool.FiveHour
			case "week":
				return pool.Weekly
			default:
				return pool.Monthly
			}
		}

		open := func() bool { return st.details.Has(id) }

		ui.Row().Style(s.Gap(k.Px(12)), s.Align(s.Start)).Children(func() {
			ui.Column().Role(ui.RoleGroup).Label(L("Usage")).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(k.Px(6))).Children(func() {
				for _, ps := range poolSpecs {
					p := usagePoolView{key: ps.key, name: ps.name}
					ui.Row().Key("rings:"+p.key).Style(
						s.Wrap(true),
						s.GapX(k.Px(12)),
						s.GapY(k.Px(4)),
						s.MinHeight(k.Px(24)),
						s.Align(s.Center),
					).Children(func() {
						if len(poolSpecs) > 1 {
							k.Text(p.name, 12, 16).Style(s.FontWeight(s.Medium), s.Width(k.Px(64)), s.NoShrink(true), s.SingleLine(true))
						}
						for _, ws := range windowSpecs {
							wKey, wLabel := ws.key, ws.label
							wName := p.windowName(usageWindowView{key: wKey, label: wLabel})
							a.usageRing(wKey, wLabel, wName, func() host.UsageWindow { return windowOf(p.key, wKey) })
						}
					})
				}
			})
			ui.ButtonBase().
				Label(func() string { return L("Usage details for %s", read().name) }).
				Expanded(open).
				Style(
					s.Direction(s.Horizontal),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Height(k.Px(24)),
					s.Gap(k.Px(4)),
					s.PaddingX(k.Px(6)),
					s.Radius(k.Px(6)),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					s.TextColor(t.MutedForeground),
					s.Hover(s.Background(t.Muted), s.TextColor(t.Foreground)),
				).
				OnClick(func() { st.details.Toggle(id) }).
				Children(func() {
					k.Text(L("Details"), 12, 16)
					k.Icon("chevron-down", 12, s.Color{}).Style(s.Rotate(func() float32 {
						if open() {
							return 180
						}
						return 0
					}))
				})
		})

		ui.Show(open, func() {
			ui.Column().Key("details").Style(accountMotion, s.Gap(k.Px(10))).Children(func() {
				for _, ps := range poolSpecs {
					p := usagePoolView{key: ps.key, name: ps.name}
					ui.Column().Key("details:" + p.key).Style(s.Gap(k.Px(10))).Children(func() {
						if len(poolSpecs) > 1 {
							k.Text(p.name, 11, 16).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground))
						}
						for _, ws := range windowSpecs {
							wKey, wLabel := ws.key, ws.label
							wName := p.windowName(usageWindowView{key: wKey, label: wLabel})
							a.usageMeter(wKey, wLabel, wName, func() host.UsageWindow { return windowOf(p.key, wKey) })
						}
					})
				}
			})
		})

		usedUpText := func() string {
			u := read().usage.Usage
			if u == nil {
				return ""
			}
			now := time.Now()
			if w, ok := u.Standard.Highest(now); ok && w.Percent >= 100 {
				return L("Standard usage is used up. It resets %s.", resetsIn(w.Ends.Sub(now)))
			}
			return ""
		}
		ui.Show(func() bool { return usedUpText() != "" }, func() {
			kit.TextOf(k, usedUpText, 12, 16).Role(ui.RoleStatus).Style(s.TextColor(t.Destructive))
		})
	})
}

// usageRing is a window in brief: a ring of what is left, its name and
// the share left; its tooltip says when it resets.
func (a *App) usageRing(key, label, name string, get func() host.UsageWindow) {
	k, t := a.kit, a.kit.T
	readLeft := func() (int, string) { return usageLeft(get(), time.Now()) }
	animLeft := ui.AnimateTo(func() float32 {
		left, _ := readLeft()
		return float32(left)
	}, ui.Animation{Duration: 240 * time.Millisecond, Ease: ui.EaseOut})

	ui.Row().Key(key).Role(ui.RoleMeter).
		Label(func() string { left, _ := readLeft(); return L("%s: %d%% left", name, left) }).
		Tooltip(func() string { _, reset := readLeft(); return reset }).
		Style(s.Gap(k.Px(6)), s.MinWidth(k.Px(108)), s.Align(s.Center)).
		Children(func() {
			var ring ui.Element
			var curRatio float64
			var curFill s.Color
			ring = ui.Box().Ref(&ring).Style(s.Width(k.Px(16)), s.Height(k.Px(16)), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
				sc := r.W / 16
				dashkit.DrawRing(p, r.X+8*sc, r.Y+8*sc, 6.5*sc, 2.5*sc, curRatio, t.Foreground.Alpha(0.1), curFill)
			})
			ui.Effect(func() {
				left, _ := readLeft()
				curFill, _ = a.usageColors(left)
				curRatio = float64(animLeft.Get()) / 100
				ring.Repaint()
			})
			k.Text(label, 12, 16).Style(s.TextColor(t.MutedForeground))
			kit.TextOf(k, func() string { left, _ := readLeft(); return strconv.Itoa(left) + "%" }, 12, 16).Style(
				s.FontWeight(s.Medium),
				s.TextColor(func() s.Color { left, _ := readLeft(); _, pct := a.usageColors(left); return pct }),
				s.FontFeatures("tnum"),
			)
		})
}

// usageMeter is one window in full, as Synara's usage popovers draw it: its
// name and the share left, when it resets at the end of the line, and a
// thin bar of what is left under them.
func (a *App) usageMeter(key, label, name string, get func() host.UsageWindow) {
	k, t := a.kit, a.kit.T
	readLeft := func() (int, string) { return usageLeft(get(), time.Now()) }
	animFill := ui.AnimateTo(func() float32 {
		left, _ := readLeft()
		return float32(left)
	}, ui.Animation{Duration: 240 * time.Millisecond, Ease: ui.EaseOut})

	ui.Column().Key(key).Role(ui.RoleGroup).
		Label(func() string { left, _ := readLeft(); return L("%s: %d%% left", name, left) }).
		Style(s.Gap(k.Px(4))).
		Children(func() {
			ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
				k.Text(label, 12, 16).Style(s.FontWeight(s.Medium), s.NoShrink(true))
				kit.TextOf(k, func() string { left, _ := readLeft(); return L("%d%% left", left) }, 12, 16).Style(
					s.TextColor(func() s.Color { left, _ := readLeft(); _, pct := a.usageColors(left); return pct }),
					s.FontFeatures("tnum"),
					s.Grow(1),
					s.MinWidth(0),
					s.SingleLine(true),
				)
				kit.TextOf(k, func() string { _, reset := readLeft(); return reset }, 12, 16).Style(
					s.TextColor(t.MutedForeground),
					s.FontFeatures("tnum"),
					s.NoShrink(true),
				)
			})
			ui.Box().Style(
				s.Width(s.Fill),
				s.Height(k.Px(4)),
				s.Radius(k.Px(2)),
				s.Background(t.Foreground.Alpha(0.08)),
				s.Overflow(s.Clip),
			).Children(func() {
				ui.Box().Style(
					s.Height(s.Fill),
					s.Radius(k.Px(2)),
					s.Background(func() s.Color { left, _ := readLeft(); col, _ := a.usageColors(left); return col }),
					s.Width(func() s.Length { return s.Percent(min(animFill.Get(), 100)) }),
				)
			})
		})
}

// resetText says when a window resets: hours and minutes within a day,
// else the days left and the date.
func resetText(d time.Duration, now time.Time) string {
	h, m := int(d.Hours()), int(d.Minutes())%60
	switch {
	case h >= 48:
		return L("Resets in %d days (%s)", h/24, now.Add(d).Format(L("Jan 2")))
	case h >= 24:
		return L("Resets in 1 day (%s)", now.Add(d).Format(L("Jan 2")))
	case h > 0:
		return L("Resets in %dh %dm", h, m)
	case m > 0:
		return L("Resets in %dm", m)
	}
	return L("Resets soon")
}

// planName is a plan's short name, "Pro" for "Factory Pro Plan".
func planName(sub *host.Subscription) string {
	if sub == nil {
		return ""
	}
	words := strings.Fields(sub.Plan)
	if n := len(words); n > 2 && words[0] == "Factory" && words[n-1] == "Plan" {
		return strings.Join(words[1:n-1], " ")
	}
	return strings.Join(words, " ")
}

// planBadge is the plan's name beside the account's.
func (a *App) planBadge(plan string) {
	k, t := a.kit, a.kit.T
	ui.Row().Style(
		s.Height(k.Px(18)),
		s.NoShrink(true),
		s.PaddingX(k.Px(6)),
		theme.Surface(t.Background, t.Border, k.Px(9)),
		s.Align(s.Center),
	).Children(func() {
		k.Text(plan, 11, 14).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground), s.SingleLine(true))
	})
}

// subscriptionLine is said only when the plan needs the user: it ends or
// its trial ends within a week, or it has ended.
func (a *App) subscriptionLine(sub *host.Subscription) {
	if sub == nil {
		return
	}
	k, t := a.kit, a.kit.T
	line, rest, level := subscriptionText(sub, time.Now())
	if line == "" {
		return
	}
	label := line
	if rest != "" {
		label += " · " + rest
	}
	ui.Row().Key("plan").Role(ui.RoleStatus).Label(label).Style(
		s.Wrap(true),
		s.GapX(k.Px(4)),
		s.Align(s.Center),
		s.MarginTop(k.Px(4)),
	).Children(func() {
		color := t.MutedForeground
		if level == planEnded {
			color = t.Destructive
		}
		k.Text(line, 12, 16).Style(s.TextColor(color))
		if rest != "" {
			k.Text("·", 12, 16).Style(s.TextColor(t.MutedForeground))
			k.Text(rest, 12, 16).Style(s.FontWeight(s.Medium), s.TextColor(t.Attention))
		}
	})
}

type planLevel int

const (
	planFine planLevel = iota
	planEnding
	planEnded
)

// subscriptionText is when the plan or its trial ends, with rest, how many
// days are left; "" while it renews by itself or ends more than a week on.
func subscriptionText(sub *host.Subscription, now time.Time) (line, rest string, level planLevel) {
	date := func(t time.Time) string { return t.Local().Format(L("Jan 2, 2006")) }
	left := func(end time.Time) (string, planLevel) {
		d := end.Sub(now)
		if d > 7*24*time.Hour {
			return "", planFine
		}
		if days := int(math.Ceil(d.Hours() / 24)); days > 1 {
			return L("%d days left", days), planEnding
		}
		return L("1 day left"), planEnding
	}
	switch {
	case sub.Status == "ended" || (!sub.Ends.IsZero() && !sub.Ends.After(now)):
		if sub.Ends.IsZero() {
			return L("Ended"), "", planEnded
		}
		return L("Ended %s", date(sub.Ends)), "", planEnded
	case !sub.Ends.IsZero():
		if rest, level = left(sub.Ends); level == planEnding {
			return L("Ends %s", date(sub.Ends)), rest, level
		}
	case !sub.TrialEnds.IsZero() && sub.TrialEnds.After(now):
		if rest, level = left(sub.TrialEnds); level == planEnding {
			return L("Trial ends %s", date(sub.TrialEnds)), rest, level
		}
	}
	return "", "", planFine
}

// resetsIn says when a window ends, as droid does: hours and minutes
// within a day, else the date.
func resetsIn(d time.Duration) string {
	if d >= 24*time.Hour {
		return L("on %s", time.Now().Add(d).Format(L("Jan 2")))
	}
	h, m := int(d.Hours()), int(d.Minutes())%60
	if h > 0 {
		return L("in %dh %dm", h, m)
	}
	return L("in %dm", m)
}

// nearLimit reports that the account's Standard usage is at 90% or more in
// a running window.
func nearLimit(st host.UsageState) bool {
	if st.Usage == nil {
		return false
	}
	w, ok := st.Usage.Standard.Highest(time.Now())
	return ok && w.Percent >= 90
}

// accountMark is a row's 28 px disc: the account's initial, else an icon.
func (a *App) accountMark(initial, icon string) {
	k, t := a.kit, a.kit.T
	ui.Box().Style(
		s.Width(k.Px(28)),
		s.Height(k.Px(28)),
		s.NoShrink(true),
		theme.Surface(t.Background, t.Border, k.Px(14)),
		s.Align(s.Center),
		s.Justify(s.Center),
	).Children(func() {
		if initial != "" {
			k.Text(initial, 12, 16).Style(s.FontWeight(s.Semibold), s.TextColor(t.Foreground))
		} else {
			k.Icon(icon, 14, t.MutedForeground)
		}
	})
}

// signInCode is the device flow's code under a row, lined up with its text.
func (a *App) signInCode(p *host.LoginPending) {
	k, t := a.kit, a.kit.T
	ui.Row().Key("code").Style(
		accountMotion,
		s.Wrap(true),
		s.Gap(k.Px(12)),
		s.Align(s.Center),
		s.Margin(k.Px(10), 0, 0, k.Px(40)),
	).Children(func() {
		k.Text(p.UserCode, 16, 24).Label(L("Sign-in code")).Style(
			s.Font(k.Mono),
			s.LetterSpacing(k.Px(3.2)),
			s.Padding(k.Px(4), k.Px(10)),
			theme.Surface(t.Background, t.Border, k.Px(8)),
		)
		ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
			loading.Pulse(loading.Options{Size: k.Px(14), Color: t.MutedForeground})
			k.Text(L("Waiting for the browser"), 12, 16).Style(s.TextColor(t.MutedForeground))
		})
		if p.VerificationURIComplete != "" {
			ui.Link(L("Open the sign-in page again"), p.VerificationURIComplete).Style(s.FontSize(k.Px(12)), s.Underline(true))
		}
	})
}

func (a *App) accountError(msg func() string) {
	k, t := a.kit, a.kit.T
	kit.TextOf(k, msg, 13, 20).Role(ui.RoleStatus).Style(
		s.TextColor(t.DestructiveForeground),
		s.Margin(k.Px(10), 0, 0, k.Px(40)),
	)
}

// accountQuestion asks under a row before a switch or removal goes ahead,
// lined up with the row's text.
func (a *App) accountQuestion(text func() string, action string, v kit.Variant, do func()) {
	k, t := a.kit, a.kit.T
	st := &a.accounts
	ui.Row().Key("question").Style(
		accountMotion,
		s.Wrap(true),
		s.GapX(k.Px(16)),
		s.GapY(k.Px(8)),
		s.Align(s.Center),
		s.Margin(k.Px(10), 0, 0, k.Px(40)),
	).Children(func() {
		kit.TextOf(k, text, 13, 20).Role(ui.RoleStatus).Style(
			s.TextColor(t.MutedForeground),
			s.Grow(1),
			s.Basis(0),
			s.MinWidth(k.Px(192)),
		)
		ui.Row().Style(s.Gap(k.Px(8)), s.NoShrink(true)).Children(func() {
			k.SmallButton(kit.Ghost, L("Cancel"), "").OnClick(func() {
				st.confirm.Set("")
			})
			k.SmallButton(v, action, "").OnClick(func() {
				st.confirm.Set("")
				do()
			})
		})
	})
}

func (a *App) switchAccount(id string) {
	if err := a.cfg.Host.SwitchAccount(id); err != nil {
		a.setSettingsErr(err.Error())
	}
}

// addAccountRow adds an account with the device flow, as signing in does,
// and keeps the code in the row while the browser is out.
func (a *App) addAccountRow() {
	h := a.cfg.Host
	k, t := a.kit, a.kit.T
	st := &a.accounts
	readAdding := func() host.LoginState {
		a.hostRev()
		return h.AddingAccount()
	}
	isPending := func() bool {
		adding := readAdding()
		return adding.Status == host.Pending && adding.Pending != nil
	}

	ui.Column().Key("account:add").Style(s.Padding(k.Px(12), k.Px(16))).Children(func() {
		ui.Row().Style(s.Gap(k.Px(12)), s.Align(s.Center)).Children(func() {
			a.accountMark("", "plus")
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
				kit.TextOf(k, func() string {
					if isPending() {
						return L("Finish signing in")
					}
					return L("Add an account")
				}, 14, 20).Role(ui.RoleHeading).Style(s.FontWeight(s.Medium))
				kit.TextOf(k, func() string {
					if isPending() {
						return L("Your browser opened Factory. Sign in there with the account to add.")
					}
					return L("Sign in with another Factory account in the browser.")
				}, 12, 16).Style(s.TextColor(t.MutedForeground))
			})
			ui.Show(isPending, func() {
				k.SmallButton(kit.Ghost, L("Cancel"), "").Label(L("Cancel adding")).OnClick(h.CancelAddAccount)
			}, func() {
				ui.Show(st.starting, func() {
					k.SmallButton(kit.Outline, L("Opening Factory…"), "").Disabled(true)
				}, func() {
					k.SmallButton(kit.Outline, L("Add account"), "").OnClick(a.startAddAccount)
				})
			})
		})
		ui.DynamicOn(func() string {
			adding := readAdding()
			if adding.Status == host.Pending && adding.Pending != nil {
				return adding.Pending.UserCode + "\x1f" + adding.Pending.VerificationURIComplete
			}
			return ""
		}, func(key string) {
			if key == "" {
				return
			}
			if p := h.AddingAccount().Pending; p != nil {
				a.signInCode(p)
			}
		})
		errMsg := func() string {
			if isPending() {
				return ""
			}
			if msg := st.err.Get(); msg != "" {
				return msg
			}
			return readAdding().Error
		}
		ui.Show(func() bool { return errMsg() != "" }, func() {
			a.accountError(errMsg)
		})
	})
}

func (a *App) startAddAccount() {
	st := &a.accounts
	st.init()
	st.starting.Set(true)
	st.err.Set("")
	go func() {
		_, err := a.cfg.Host.AddAccount(a.ctx)
		a.post(func() {
			st.starting.Set(false)
			if err != nil {
				st.err.Set(err.Error())
			}
		})
	}()
}

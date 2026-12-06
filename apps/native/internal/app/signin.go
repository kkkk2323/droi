package app

import (
	"strings"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/host"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// signInState is the sign-in page's: the device flow being started, why it
// could not be, the API key being typed, and the code whose page the browser
// was sent to.
type signInState struct {
	starting *ui.Signal[bool]
	err      *ui.Signal[string]
	apiKey   *ui.Signal[string]
	opened   string
}

func (st *signInState) init() {
	if st.starting == nil {
		st.starting = ui.NewSignal(false)
	}
	if st.err == nil {
		st.err = ui.NewSignal("")
	}
	if st.apiKey == nil {
		st.apiKey = ui.NewSignal("")
	}
}

// startSignIn starts the device flow off the UI thread; the page shows the
// code once the Host has one.
func (a *App) startSignIn() {
	st := &a.signIn
	st.init()
	st.starting.Set(true)
	st.err.Set("")
	go func() {
		_, err := a.cfg.Host.Auth.SignIn(a.ctx)
		a.post(func() {
			st.starting.Set(false)
			if err != nil {
				st.err.Set(err.Error())
			}
		})
	}()
}

// needsSignIn: the Host has nothing to authenticate with, so every
// daemon.authenticate would fail and nothing but signing in can work.
func (a *App) needsSignIn() bool { return a.needsSignInMemo.Get() }

// signInPage fills the window until Droi can authenticate: sign in with
// Factory, or use an API key. Settings stays reachable for what the Daemon
// needs before it can start (the droid path, the API base URL).
func (a *App) signInPage() {
	h := a.cfg.Host
	k, t := a.kit, a.kit.T
	a.signIn.init()
	c := ui.Current()

	// Send the browser to the device flow's page once per code;
	// L("Open the sign-in page again") reopens it.
	type pendingURL struct{ code, url string }
	ui.Watch(func() pendingURL {
		a.hostRevSig.Get()
		if h == nil {
			return pendingURL{}
		}
		login := h.LoginState()
		if login.Status == host.Pending && login.Pending != nil {
			return pendingURL{code: login.Pending.UserCode, url: login.Pending.VerificationURIComplete}
		}
		return pendingURL{}
	}, func(p, _ pendingURL) {
		if p.url != "" && p.code != "" && a.signIn.opened != p.code {
			a.signIn.opened = p.code
			c.OpenURL(p.url)
		}
	})

	ui.Column().Role(ui.RoleGroup).Label(L("Sign in")).Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(t.Background),
		s.TextColor(t.Foreground),
	).Children(func() {
		ui.Row().DragWindow().Style(s.Height(k.Px(44)), s.NoShrink(true))
		ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Overflow(s.ClipY)).Children(func() {
			if a.cfg.SignIn != nil {
				a.cfg.SignIn(a.extensionEnv())
				return
			}
			ui.Column().Style(
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.PaddingX(k.Px(24)),
			).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.MaxWidth(k.Px(340)), s.Gap(k.Px(24))).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(k.Px(8))).Children(func() {
						droiMark(k, 40)
						k.Text(L("Sign in to Droi"), 20, 28).Role(ui.RoleHeading).Style(
							s.FontWeight(s.Medium),
							s.LetterSpacing(-k.Px(0.3)),
							s.MarginTop(k.Px(12)),
						)
						k.Text(L("Droid runs on this computer with your Factory account. Sessions and settings stay here."), 14, 20).Style(
							s.TextColor(t.MutedForeground),
							s.TextAlign(s.Center),
						)
					})
					type pendingKey struct {
						pending bool
						code    string
						uri     string
					}
					ui.DynamicOn(func() pendingKey {
						a.hostRevSig.Get()
						login := h.LoginState()
						if login.Status == host.Pending && login.Pending != nil {
							return pendingKey{pending: true, code: login.Pending.UserCode, uri: login.Pending.VerificationURIComplete}
						}
						return pendingKey{}
					}, func(pk pendingKey) {
						if pk.pending {
							a.signInPending(pk.code, pk.uri)
						} else {
							a.signInChoices()
						}
					})
				})
			})
		})
		ui.Row().Style(
			s.NoShrink(true),
			s.Justify(s.Center),
			s.Padding(k.Px(8), k.Px(16), k.Px(16), k.Px(16)),
		).Children(func() {
			k.SmallButton(kit.Ghost, L("Settings"), "settings").OnClick(func() {
				a.Go(Route{Name: "settings", Tab: "advanced"})
			})
		})
	})
}

// signInChoices are the two ways in: the device flow first, an API key
// for automation and for accounts without a browser sign-in.
func (a *App) signInChoices() {
	h := a.cfg.Host
	k, t := a.kit, a.kit.T
	st := &a.signIn
	ui.Column().Style(s.Width(s.Fill), s.Gap(k.Px(8))).Children(func() {
		label := func() string {
			if st.starting.Get() {
				return L("Opening Factory…")
			}
			return L("Sign in with Factory")
		}
		a.wideButton(kit.Primary, label, st.starting.Get, func() {
			a.startSignIn()
		})
		errMsg := func() string {
			a.hostRevSig.Get()
			if msg := st.err.Get(); msg != "" {
				return msg
			}
			if h != nil {
				return h.LoginState().Error
			}
			return ""
		}
		ui.Show(func() bool { return errMsg() != "" }, func() {
			kit.TextOf(k, errMsg, 13, 18).Role(ui.RoleStatus).Style(
				s.TextColor(t.DestructiveForeground),
				s.TextAlign(s.Center),
			)
		})
	})
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(k.Px(12))).Children(func() {
		ui.Box().Style(s.Height(1), s.Grow(1), s.Background(t.Border))
		k.Text(L("or"), 12, 16).Style(s.TextColor(t.MutedForeground))
		ui.Box().Style(s.Height(1), s.Grow(1), s.Background(t.Border))
	})
	ui.Column().Style(s.Width(s.Fill), s.Gap(k.Px(8))).Children(func() {
		save := func() {
			key := strings.TrimSpace(st.apiKey.Peek())
			if key == "" {
				return
			}
			a.hostUpdate(true, func(hs *host.Settings) { hs.APIKey = host.OptString(key) })
			st.apiKey.Set("")
		}
		// In a row: the field grows along it, as in Settings.
		ui.Row().Style(s.Width(s.Fill)).Children(func() {
			k.Field(st.apiKey, L("Factory API key"), L("Factory API key (fk-…)"), false, true).OnSubmit(save)
		})
		a.wideButton(kit.Outline, func() string { return L("Continue with API key") }, func() bool {
			return strings.TrimSpace(st.apiKey.Get()) == ""
		}, save)
	})
	k.Text(L("Using the droid CLI? Sign in there with /login, and Droi uses the same login."), 12, 16).Style(
		s.TextColor(t.MutedForeground),
		s.TextAlign(s.Center),
	)
}

// signInPending is the device flow under way: the code the browser asks
// for, the page again, and a way back.
func (a *App) signInPending(code, uri string) {
	h := a.cfg.Host
	k, t := a.kit, a.kit.T
	ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(k.Px(12))).Children(func() {
		k.Text(L("Your browser opened Factory. Enter this code there if it asks for one."), 14, 20).Style(s.TextAlign(s.Center))
		k.Text(code, 20, 28).Label(L("Sign-in code")).Style(
			s.Font(k.Mono),
			s.LetterSpacing(k.Px(4)),
			s.Padding(k.Px(10), k.Px(20)),
			s.Radius(k.Px(10)),
			theme.Border(t.Border),
			s.Background(t.Card),
		)
		ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Center)).Children(func() {
			loading.Pulse(loading.Options{Size: k.Px(16), Color: t.MutedForeground})
			k.Text(L("Waiting for the browser"), 13, 18).Style(s.TextColor(t.MutedForeground))
		})
		if uri != "" {
			ui.Link(L("Open the sign-in page again"), uri).Style(s.FontSize(k.Px(13)), s.Underline(true))
		}
	})
	ui.Column().Style(s.Width(s.Fill), s.Gap(k.Px(8))).Children(func() {
		a.wideButton(kit.Ghost, func() string { return L("Cancel") }, nil, func() {
			h.Auth.CancelSignIn()
		})
	})
}

// wideButton is a full-width h-9 button of the sign-in page.
func (a *App) wideButton(v kit.Variant, label func() string, disabled func() bool, onClick func()) ui.Element {
	k, t := a.kit, a.kit.T
	b := k.Button(v, 36, false, "").Label(label).Style(s.Width(s.Fill))
	if disabled != nil {
		b.Disabled(disabled)
	}
	if onClick != nil {
		b.OnClick(onClick)
	}
	color := t.Foreground
	if v == kit.Primary {
		color = t.PrimaryForeground
	}
	b.Children(func() {
		kit.TextOf(k, label, 14, 20).Style(s.FontWeight(s.Medium), s.TextColor(color))
	})
	return b
}

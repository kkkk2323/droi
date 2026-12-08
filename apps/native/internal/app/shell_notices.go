package app

import (
	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/controller"

	"github.com/kkkk2323/droi/apps/native/internal/llmusage"
	"github.com/kkkk2323/droi/apps/native/pkg/host"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// startingUp is the Daemon coming up: never connected yet, and not given
// up on, as the web Client's isStartingUp.
func startingUp(status controller.Status, everConnected bool) bool {
	return !status.Connected && !everConnected
}

// startupProblem is why the window still waits for its first connection:
// a Daemon that does not start, or one the window cannot connect to. Empty
// while the Daemon is only coming up.
func startupProblem(daemon host.DaemonState, status controller.Status, droidVersion string) (title, detail string) {
	switch {
	case daemon.DroidMissing():
		return L("droid was not found"), L("Install the droid CLI, or set the path to droid in Settings.")
	case daemon.DroidTooOld():
		return L("droid is too old"), L("Droi needs droid %s or newer; this computer has %s.", host.MinDroid, droidVersion)
	case daemon.Reason != "":
		return L("The Daemon did not start"), L("Last attempt: %s.", clause(daemon.Reason))
	case status.Failure != nil && status.Failure.Reason == controller.ReasonAuthRejected:
		return L("The Daemon did not accept the login"), L("Sign out and sign in again in Settings, then restart the Daemon. (%s)", failureText(status.Failure))
	case status.Failure != nil:
		return L("Droi could not connect to the Daemon"), failureText(status.Failure)
	}
	return "", ""
}

// droidUpdatedCard is the corner card once droid updated itself while the
// Daemon kept running the earlier build. Closing it hides it until the next
// update.
func (a *App) droidUpdatedCard() {
	h := a.cfg.Host
	if h == nil {
		return
	}
	ui.Watch(func() bool {
		a.hostRevSig.Get()
		return h.DroidUpdated()
	}, func(updated, _ bool) {
		if !updated {
			a.droidUpdateDismissedSig.Set(false)
		}
	})
	k, t := a.kit, a.kit.T
	ui.Show(func() bool {
		a.hostRevSig.Get()
		return h.DroidUpdated() && !a.droidUpdateDismissedSig.Get()
	}, func() {
		a.cornerCard(L("droid update"), "refresh-cw", func() {
			k.Text(L("droid was updated"), 14, 20).Style(s.FontWeight(s.Medium))
			k.Text(L("Restart the Daemon to use the new version. Working Sessions are interrupted."), 12, 16).Style(
				s.TextColor(t.MutedForeground),
				s.MarginTop(k.Px(2)),
			)
			k.SmallButton(kit.Primary, L("Restart Daemon"), "").
				OnClick(func() { go h.RestartDaemon() }).
				Style(s.AlignSelf(s.Start), s.MarginTop(k.Px(8)))
		}, func() { a.droidUpdateDismissedSig.Set(true) })
	})
}

// droiDroidUpdateCard offers a newer Droi's droid while the Key Pool is
// on: droid cannot update that build itself. Closing it hides it until a
// newer version.
func (a *App) droiDroidUpdateCard() {
	h := a.cfg.Host
	if h == nil {
		return
	}
	k, t := a.kit, a.kit.T
	show := func() bool {
		a.hostRevSig.Get()
		p := h.DroiDroidState()
		return p.UpdateAvailable() && a.droiUpdateDismissedSig.Get() != p.Latest
	}
	ui.Show(show, func() {
		a.cornerCard(L("Droi's droid update"), "arrow-down-to-line", func() {
			kit.TextOf(k, func() string {
				a.hostRevSig.Get()
				return L("Droi's droid %s is available", h.DroiDroidState().Latest)
			}, 14, 20).Style(s.FontWeight(s.Medium))
			note := func(text func() string, color s.Color) {
				kit.TextOf(k, text, 12, 16).Style(s.TextColor(color), s.MarginTop(k.Px(2)))
			}
			ui.Show(func() bool {
				a.hostRevSig.Get()
				return h.DroiDroidState().Preparing
			}, func() {
				note(func() string {
					a.hostRevSig.Get()
					p := h.DroiDroidState()
					if p.Total > 0 {
						return L("Downloading droid: %s of %s", llmusage.FormatBytes(p.Done), llmusage.FormatBytes(p.Total))
					}
					return L("Preparing Droi's droid…")
				}, t.MutedForeground)
			}, func() {
				note(func() string {
					a.hostRevSig.Get()
					return L("You have %s. Updating restarts the Daemon, which interrupts running sessions.", h.DroiDroidState().Version)
				}, t.MutedForeground)
				ui.Show(func() bool {
					a.hostRevSig.Get()
					return h.DroiDroidState().Err != ""
				}, func() {
					note(func() string {
						a.hostRevSig.Get()
						return h.DroiDroidState().Err
					}, t.DestructiveForeground)
				})
				k.SmallButton(kit.Primary, L("Update"), "").
					Label(L("Update Droi's droid")).
					OnClick(func() { h.UpdateDroiDroid() }).
					Style(s.AlignSelf(s.Start), s.MarginTop(k.Px(8)))
			})
		}, func() {
			a.droiUpdateDismissedSig.Set(h.DroiDroidState().Latest)
		})
	})
}

// cornerCards stack the corner cards above the sidebar's footer, whose
// Settings button a card would cover.
func (a *App) cornerCards() {
	k := a.kit
	ui.Column().Style(
		s.Position(s.Absolute),
		s.Left(k.Px(16)),
		s.Bottom(k.Px(48)),
		s.Gap(k.Px(8)),
	).Children(func() {
		a.droidUpdatedCard()
		a.droiDroidUpdateCard()
		a.updateCard()
	})
}

// cornerCard is one card of the corner: an icon, its body and Dismiss.
func (a *App) cornerCard(label, icon string, body func(), dismiss func()) {
	k, t := a.kit, a.kit.T
	ui.Row().Role(ui.RoleStatus).Label(label).Style(
		s.Width(k.Px(288)),
		s.Align(s.Start),
		s.Gap(k.Px(10)),
		s.Padding(k.Px(12)),
		s.Radius(k.Px(8)),
		theme.Border(t.Border),
		s.Background(t.Popover),
		s.TextColor(t.PopoverForeground),
		s.Shadow(s.BoxShadow{X: 0, Y: k.Px(10), Blur: k.Px(15), Spread: -k.Px(3), Color: t.Shadow}),
	).Children(func() {
		k.Icon(icon, 16, t.MutedForeground).Style(s.MarginTop(k.Px(2)))
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(body)
		k.IconButton("x", L("Dismiss"), 24).OnClick(dismiss)
	})
}

// startingUpView is the quiet start: a breathing dot and one line where the
// content will appear, instead of a warning for a Daemon not up yet.
func (a *App) startingUpView() {
	k, t := a.kit, a.kit.T
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().DragWindow().Style(
			s.Height(k.Px(44)),
			s.NoShrink(true),
			s.PaddingX(k.Px(8)),
			s.Align(s.Center),
		).Children(func() {
			ui.Show(a.narrowSig, func() {
				a.openSessionsButton()
			})
		})
		type problemKey struct {
			title, detail string
			tooOld        bool
		}
		ui.DynamicOn(func() problemKey {
			a.hostRevSig.Get()
			status := a.statusSig.Get()
			h := a.cfg.Host
			if h == nil {
				return problemKey{}
			}
			st := h.Daemon.State()
			tooOld := st.DroidTooOld()
			version := ""
			if tooOld {
				version = h.DroidVersion()
			}
			title, detail := startupProblem(st, status, version)
			return problemKey{title: title, detail: detail, tooOld: tooOld}
		}, func(pk problemKey) {
			if pk.title != "" {
				a.startupProblemView(pk.title, pk.detail, pk.tooOld)
				return
			}
			ui.Row().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Row().Role(ui.RoleStatus).Label(L("Starting")).Style(s.Gap(k.Px(10)), s.Align(s.Center)).Children(func() {
					loading.Ring(loading.Options{Size: k.Px(16), Color: t.MutedForeground})
					k.Text(L("Starting the Daemon"), 14, 20).Style(s.TextColor(t.MutedForeground))
				})
			})
		})
	})
}

// startupProblemView says why Droid is not there yet, with what can fix it:
// updating droid when it is too old, else restarting the Daemon.
func (a *App) startupProblemView(title, detail string, droidTooOld bool) {
	h := a.cfg.Host
	k, t := a.kit, a.kit.T
	ui.Column().Style(
		s.Grow(1),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.PaddingX(k.Px(24)),
	).Children(func() {
		ui.Column().Role(ui.RoleStatus).Label(title).Style(
			s.Width(s.Fill),
			s.MaxWidth(k.Px(420)),
			s.Align(s.Center),
			s.Gap(k.Px(8)),
		).Children(func() {
			k.Icon("circle-alert", 20, t.Attention)
			k.Text(title, 14, 20).Style(s.FontWeight(s.Medium), s.TextAlign(s.Center))
			k.Text(detail, 13, 18).Style(s.TextColor(t.MutedForeground), s.TextAlign(s.Center))
			if droidTooOld {
				ui.Show(func() bool {
					a.hostRevSig.Get()
					return h.DroidUpdateState().Err != ""
				}, func() {
					kit.TextOf(k, func() string {
						a.hostRevSig.Get()
						return L("droid did not update: %s", h.DroidUpdateState().Err)
					}, 13, 18).Style(s.TextColor(t.Destructive), s.TextAlign(s.Center))
				})
			}
			ui.Row().Style(s.Gap(k.Px(8)), s.MarginTop(k.Px(8))).Children(func() {
				if droidTooOld {
					running := func() bool {
						a.hostRevSig.Get()
						return h.DroidUpdateState().Running
					}
					label := func() string {
						if running() {
							return L("Updating droid…")
						}
						return L("Update droid")
					}
					b := ui.ButtonBase().Label(label).Disabled(running).OnClick(func() {
						go h.UpdateDroid()
					}).BaseStyle(
						s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
						s.Height(k.Px(k.Dense(28, 32))), s.PaddingX(k.Px(11)), s.Radius(k.Px(5)), s.Gap(k.Px(6)),
						s.NoShrink(true), s.Cursor(s.CursorPointer),
						s.Background(t.Primary), s.TextColor(t.PrimaryForeground),
						s.Hover(s.Background(t.Primary.Alpha(0.9))),
					)
					b.Children(func() {
						k.Icon("arrow-down-to-line", 14, t.PrimaryForeground)
						kit.TextOf(k, label, k.Dense(12, 13), k.Dense(18, 20)).Style(s.FontWeight(s.Medium), s.TextColor(t.PrimaryForeground))
					})
				} else {
					k.SmallButton(kit.Outline, L("Restart Daemon"), "refresh-cw").OnClick(func() {
						go h.RestartDaemon()
					})
				}
				k.SmallButton(kit.Ghost, L("Settings"), "settings").OnClick(func() {
					a.Go(Route{Name: "settings", Tab: "advanced"})
				})
			})
		})
	})
}

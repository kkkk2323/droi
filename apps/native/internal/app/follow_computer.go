package app

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/computer"
	"github.com/kkkk2323/droi/apps/native/pkg/brand"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
)

// following reports whether the window shows another computer than this one.
// It is the one flag behind every difference between the two.
func (a *App) following() bool { return a.cfg.Computer != nil }

// computerID is the id of the computer the window follows, "" for this
// computer: the key a preference that belongs to one computer is kept under.
func (a *App) computerID() string {
	if a.cfg.Computer == nil {
		return ""
	}
	return a.cfg.Computer.ID
}

// The preferences that name Workspaces by path, as kept for the computer the
// window shows.
func (a *App) pinnedWorkspaces() prefs.List { return prefs.PinnedWorkspaces.On(a.computerID()) }
func (a *App) foldedWorkspaces() prefs.List { return prefs.FoldedWorkspaces.On(a.computerID()) }
func (a *App) manualWorkspaces() prefs.List { return prefs.ManualWorkspaces.On(a.computerID()) }

// computerName is how the followed computer is called.
func (a *App) computerName() string {
	if a.cfg.Computer == nil {
		return ""
	}
	return pairedName(*a.cfg.Computer)
}

// pairedName is how a Paired Computer is called: the name its Gateway
// reported, or its address.
func pairedName(p computer.Paired) string {
	if p.Name != "" {
		return p.Name
	}
	return p.Gateway
}

// followLink checks a pasted pairing link off the UI thread; one that
// reaches a Droi Gateway that accepts its token is remembered, and the
// window switches to that computer. Nothing is kept otherwise.
func (a *App) followLink(link string) {
	st := &a.settings
	st.init()
	st.computerChecking.Set(true)
	st.computerErr.Set("")
	thisID := ""
	if a.cfg.Host != nil {
		thisID = a.cfg.Host.Settings.Get().ComputerID
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
		defer cancel()
		p, err := computer.Verify(ctx, link, thisID)
		a.post(func() {
			if a.closed() {
				return
			}
			st.computerChecking.Set(false)
			if err != nil {
				st.computerErr.Set(computerError(err))
				return
			}
			st.computerLink.Set("")
			a.follow(p)
		})
	}()
}

// follow switches the window to a Paired Computer, remembered from then on.
func (a *App) follow(p computer.Paired) {
	computer.Follow(a.prefs, p)
	a.switchTo(&p)
}

// useThisComputer switches the window back to this computer; the others
// stay remembered.
func (a *App) useThisComputer() {
	computer.UseThisComputer(a.prefs)
	a.switchTo(nil)
}

// forgetComputer drops a remembered computer; forgetting the one the
// window follows switches back to this computer.
func (a *App) forgetComputer(id string) {
	computer.Forget(a.prefs, id)
	if id == a.computerID() {
		a.switchTo(nil)
	}
}

func rememberedComputersKey(list []computer.Paired) string {
	if len(list) == 0 {
		return ""
	}
	var b strings.Builder
	for _, p := range list {
		b.WriteString(p.ID)
		b.WriteByte('\x1f')
		b.WriteString(p.Name)
		b.WriteByte('\x1f')
		b.WriteString(p.Gateway)
		b.WriteByte('\x1e')
	}
	return b.String()
}

// sidebarHeader is the sidebar's top row, the app's mark. Once another
// computer is remembered the row also names the computer the window shows
// and switches between them; with none there is nothing to switch to.
func (a *App) sidebarHeader() {
	k, t := a.kit, a.kit.T
	mark := func() {
		droiMark(k, 16)
		k.Text(brand.ShortName(), 14, 20).Style(s.FontWeight(s.Semibold), s.LetterSpacing(-k.Px(0.3)))
	}

	ui.DynamicOn(func() string {
		a.prefsRev()
		return rememberedComputersKey(computer.Remembered(a.prefs))
	}, func(_ string) {
		remembered := computer.Remembered(a.prefs)
		if len(remembered) == 0 {
			ui.Row().Style(s.Height(k.Px(32)), s.Gap(k.Px(7)), s.PaddingX(k.Px(16)), s.NoShrink(true), s.Align(s.Center)).Children(mark)
			return
		}
		name := L("This computer")
		if a.following() {
			name = a.computerName()
		}
		ui.Row().Style(s.PaddingX(k.Px(8)), s.NoShrink(true)).Children(func() {
			b := ui.ButtonBase().Label(L("Computer: %s", name)).Tooltip(L("Switch computer")).Style(
				s.Direction(s.Horizontal),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Height(k.Px(32)),
				s.Grow(1),
				s.MinWidth(0),
				s.PaddingX(k.Px(8)),
				s.Gap(k.Px(7)),
				s.Radius(k.Px(8)),
				s.Cursor(s.CursorPointer),
				s.TextColor(t.MutedForeground),
				s.Hover(s.Background(t.SidebarAccent.Alpha(0.7)), s.TextColor(t.Foreground)),
			)
			b.Children(func() {
				mark()
				ui.Row().Style(s.Gap(k.Px(4)), s.Align(s.Center), s.MinWidth(0), s.Shrink(1), s.MarginLeft(k.Px(2))).Children(func() {
					k.Text(name, 13, 18).Style(s.SingleLine(true), s.Shrink(1))
					k.Icon("chevron-down", 12, s.Color{})
				})
			})
			b.Menu(func(m *ui.Menu) {
				m.Item(L("This computer")).Checked(!a.following()).OnClick(func() {
					if a.following() {
						a.useThisComputer()
					}
				})
				for _, p := range computer.Remembered(a.prefs) {
					paired := p
					current := paired.ID == a.computerID()
					m.Item(pairedName(paired)).Checked(current).OnClick(func() {
						if !current {
							a.follow(paired)
						}
					})
				}
				m.Separator()
				m.Item(L("Manage computers…")).OnClick(func() {
					a.Go(Route{Name: "settings", Tab: "computer"})
				})
			})
		})
	})
}

func (a *App) switchTo(p *computer.Paired) {
	if a.cfg.Switch != nil {
		a.cfg.Switch(p)
	}
}

func computerError(err error) string {
	switch {
	case errors.Is(err, gateway.ErrNotPairingLink):
		return L("That is not a pairing link. Paste the whole link from the other computer.")
	case errors.Is(err, gateway.ErrNoGatewayAddress):
		return L("The link has no address. Paste the whole link, not just the token.")
	case errors.Is(err, gateway.ErrNotGateway):
		return L("That address does not answer as a Droi Gateway.")
	case errors.Is(err, computer.ErrNoComputerID):
		return L("That Gateway does not say which computer it is. Update Droi on that computer.")
	case errors.Is(err, computer.ErrThisComputer):
		return L("That link points at this computer. Paste the link of the other computer.")
	case errors.Is(err, gateway.ErrTokenRejected):
		return L("That computer does not accept this Pairing Token. It may have been reset; copy the link again.")
	}
	return L("Could not reach that computer: %s", failureText(err))
}

// gatewayAddress is a Gateway's origin without its scheme, as a computer
// is told apart in the list.
func gatewayAddress(origin string) string {
	if _, rest, ok := strings.Cut(origin, "://"); ok {
		return rest
	}
	return origin
}

// failureText is err as the window shows it, without any token.
func failureText(err error) string { return gateway.RedactToken(err.Error()) }

func (a *App) computerTab() {
	k, t := a.kit, a.kit.T
	st := &a.settings
	st.init()

	// A row of the list: the current computer is marked, each other one
	// switched to with one click.
	row := func(name, desc string, current bool, use func(), switchLabel string, forget func()) func() {
		return func() {
			// AccessSelected tells assistive technology which is current; the pill shows it.
			ui.Column().Key(name).Role(ui.RoleListItem).Label(name).AccessSelected(current).Style(
				s.Background(s.Color{}),
				s.TextColor(t.Foreground),
			).Children(func() {
				k.SettingRow(name, desc, func() {
					if current {
						k.StatusPill(true, L("Current"))
					} else {
						k.SmallButton(kit.Outline, switchLabel, "").Label(switchLabel).OnClick(use)
					}
					if forget != nil {
						k.IconButton("trash", L("Forget %s", name), 32).OnClick(forget)
					}
				}, nil)
			})
		}
	}

	ui.DynamicOn(func() string {
		a.prefsRev()
		return rememberedComputersKey(computer.Remembered(a.prefs))
	}, func(_ string) {
		var rows []func()
		if !a.cfg.Phone {
			rows = append(rows, row(L("This computer"), L("Paired phones and Automations keep running here whichever computer Droi shows."), !a.following(), a.useThisComputer, L("Use this computer"), nil))
		}
		for _, p := range computer.Remembered(a.prefs) {
			paired := p
			name := pairedName(paired)
			rows = append(rows, row(name, gatewayAddress(paired.Gateway), paired.ID == a.computerID(), func() { a.follow(paired) }, L("Switch to %s", name), func() { a.forgetComputer(paired.ID) }))
		}
		k.SettingGroup(L("Computers"), "", rows...)
	})

	k.SettingGroup("", "", func() {
		follow := func() {
			link := strings.TrimSpace(st.computerLink.Peek())
			if link != "" && !st.computerChecking.Peek() {
				a.followLink(link)
			}
		}
		k.SettingRow(L("Another computer"), L("Paste the pairing link of the other computer, the one a phone scans. Droi checks it, remembers it and switches to it."), nil, func() {
			ui.Row().Style(s.Gap(k.Px(8))).Children(func() {
				k.Field(st.computerLink, L("Pairing link"), "http://ubuntu:"+strconv.Itoa(brand.Current().Port)+"/#pair=…", true, false).
					OnSubmit(follow)
				k.SmallButton(kit.Outline, L("Follow"), "").
					Label(L("Follow computer")).
					Disabled(func() bool {
						return strings.TrimSpace(st.computerLink.Get()) == "" || st.computerChecking.Get()
					}).
					OnClick(follow)
			})
			if a.cfg.ScanQR != nil {
				k.SmallButton(kit.Outline, L("Scan QR code"), "scan-qr-code").
					Disabled(st.computerChecking).
					Style(s.MarginTop(k.Px(8))).
					OnClick(func() {
						go func() {
							code, err := a.cfg.ScanQR()
							a.post(func() {
								switch {
								case err != nil:
									st.computerErr.Set(L("Could not scan: %s", err.Error()))
								case code != "":
									a.followLink(code)
								}
							})
						}()
					})
			}
			msg := func() string {
				switch {
				case st.computerChecking.Get():
					return L("Checking the link…")
				case st.computerErr.Get() != "":
					return st.computerErr.Get()
				}
				return ""
			}
			msgColor := func() s.Color {
				if st.computerChecking.Get() {
					return t.MutedForeground
				}
				return t.DestructiveForeground
			}
			ui.Show(func() bool { return msg() != "" }, func() {
				kit.TextOf(k, msg, 12, 16).Role(ui.RoleStatus).Style(
					s.TextColor(msgColor),
					s.MarginTop(k.Px(8)),
				)
			})
		})
	})
}

// followingStartView fills the window until the followed computer answers:
// a quiet line while it is tried, and once it fails the error with the way
// back to this computer.
func (a *App) followingStartView() {
	k, t := a.kit, a.kit.T
	name := a.computerName()
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().DragWindow().Style(
			s.Height(k.Px(44)),
			s.NoShrink(true),
			s.PaddingX(k.Px(8)),
			s.Align(s.Center),
		).Children(func() {
			ui.Show(func() bool { return a.isNarrow() && !a.cfg.Phone }, func() {
				a.openSessionsButton()
			})
		})
		ui.Show(func() bool { return a.statusSig.Get().Failure == nil }, func() {
			ui.Row().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Row().Role(ui.RoleStatus).Label(L("Connecting")).Style(s.Gap(k.Px(10)), s.Align(s.Center)).Children(func() {
					loading.Ripple(loading.Options{Size: k.Px(16), Color: t.MutedForeground})
					k.Text(L("Connecting to %s", name), 14, 20).Style(s.TextColor(t.MutedForeground))
				})
			})
		}, func() {
			title := L("Could not reach %s", name)
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.PaddingX(k.Px(24))).Children(func() {
				ui.Column().Role(ui.RoleStatus).Label(title).Style(
					s.Width(s.Fill),
					s.MaxWidth(k.Px(420)),
					s.Align(s.Center),
					s.Gap(k.Px(8)),
				).Children(func() {
					k.Icon("circle-alert", 20, t.Attention)
					k.Text(title, 14, 20).Style(s.FontWeight(s.Medium), s.TextAlign(s.Center))
					kit.TextOf(k, func() string {
						if err := a.statusSig.Get().Failure; err != nil {
							return failureText(err)
						}
						return ""
					}, 13, 18).Style(s.TextColor(t.MutedForeground), s.TextAlign(s.Center))
					k.Text(L("Droi keeps trying. If the Pairing Token of %s was reset, paste its new link.", name), 13, 18).Style(s.TextColor(t.MutedForeground), s.TextAlign(s.Center))
					ui.Row().Style(s.Wrap(true), s.Justify(s.Center), s.Gap(k.Px(8)), s.MarginTop(k.Px(8))).Children(func() {
						if a.cfg.Phone {
							// A phone has no computer of its own: its pairing page takes the new link.
							k.SmallButton(kit.Primary, L("Paste a new link"), "").OnClick(a.useThisComputer)
						} else {
							k.SmallButton(kit.Primary, L("Use this computer"), "laptop").OnClick(a.useThisComputer)
							k.SmallButton(kit.Outline, L("Paste a new link"), "").OnClick(func() {
								a.Go(Route{Name: "settings", Tab: "computer"})
							})
						}
						forget := L("Forget %s", name)
						k.SmallButton(kit.Ghost, L("Forget"), "trash").Label(forget).OnClick(func() {
							a.forgetComputer(a.computerID())
						})
					})
				})
			})
		})
	})
}

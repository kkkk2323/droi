package app

import (
	"net/url"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/relay"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/host"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// Remote is the Gateway that lets a paired phone reach the Daemon.
type Remote interface {
	SetRemoteAccess(on bool)
	Pairing(token string) gateway.PairingInfo
	// Revoke ends the paired phones' connections.
	Revoke(kind gateway.TokenKind)
	// ReconcileRelay connects to the Relay the settings name, or stops.
	ReconcileRelay()
	RelayState() gateway.RelayState
}

// remoteState is what Settings → Remote Access keeps across mounts.
type remoteState struct {
	copied        *ui.Signal[bool]
	commandCopied *ui.Signal[bool]
	qrFor         string
	qr            *ui.Bitmap

	// settingUp shows the steps that set up a Relay; domain and address
	// are what they were given.
	settingUp *ui.Signal[bool]
	domain    *ui.Signal[string]
	address   *ui.Signal[string]
}

func (r *remoteState) init() {
	if r.copied == nil {
		r.copied = ui.NewSignal(false)
	}
	if r.commandCopied == nil {
		r.commandCopied = ui.NewSignal(false)
	}
	if r.settingUp == nil {
		r.settingUp = ui.NewSignal(false)
	}
	if r.domain == nil {
		r.domain = ui.NewSignal("")
	}
	if r.address == nil {
		r.address = ui.NewSignal("")
	}
}

func (a *App) remoteTab() {
	a.remote.init()
	a.kit.SettingGroup("", "",
		a.remoteAccessRow,
		a.pairingRow,
	)
	a.kit.SettingGroup(L("Away from this network"), "",
		a.relayRow,
	)
}

// relayDocs is how to run a Relay behind Caddy or nginx, or by hand.
const relayDocs = "https://github.com/kkkk2323/droi/blob/main/apps/native/README.md#a-relay-reaching-a-computer-from-anywhere"

func (a *App) relayRow() {
	k := a.kit
	r := &a.remote
	intro := L("Lets a phone on another network reach this computer. A relay is a server of yours that this computer connects out to: no port to open on the router, no VPN on the phone.")

	type modeKey struct {
		settingUp bool
		hasRelay  bool
	}
	ui.DynamicOn(func() modeKey {
		a.hostRev()
		st := a.cfg.Host.Settings.Get()
		return modeKey{
			settingUp: r.settingUp.Get(),
			hasRelay:  st.RelayURL != nil,
		}
	}, func(mk modeKey) {
		if !mk.hasRelay || mk.settingUp {
			var control, below func()
			if mk.settingUp {
				below = a.relaySteps
			} else {
				control = func() {
					k.SmallButton(kit.Outline, L("Set up relay"), "").OnClick(func() {
						r.address.Set("")
						r.settingUp.Set(true)
					})
				}
			}
			k.SettingRow(L("Relay"), intro, control, below)
			return
		}
		readStatus := func() (string, string, bool) {
			a.hostRev()
			st := a.cfg.Host.Settings.Get()
			if st.RelayURL == nil {
				return "", "", false
			}
			return a.relayStatus(st)
		}
		k.SettingRowWith(func() {
			k.Text(L("Relay"), k.Dense(13, 14), k.Dense(18, 20)).Role(ui.RoleHeading).Style(s.FontWeight(s.Medium))
			kit.TextOf(k, func() string {
				desc, _, _ := readStatus()
				return desc
			}, k.Dense(12, 13), k.Dense(18, 20)).Style(s.TextColor(k.T.MutedForeground), s.MarginTop(k.Px(3)))
		}, "", func() {
			k.StatusPillWith(
				func() bool { _, _, ok := readStatus(); return ok },
				func() string { _, label, _ := readStatus(); return label },
			)
		}, func() {
			ui.Row().Style(s.Gap(k.Px(8))).Children(func() {
				k.SmallButton(kit.Outline, L("Change relay"), "").OnClick(func() {
					r.address.Set("")
					r.settingUp.Set(true)
				})
				k.SmallButton(kit.Outline, L("Remove relay"), "").OnClick(func() {
					a.hostUpdate(false, func(st *host.Settings) { st.RelayURL, st.RelayKey = nil, nil })
					if g := a.cfg.Remote; g != nil {
						go g.ReconcileRelay()
					}
				})
			})
		})
	})
}

// relaySteps walk the user through running droi-relay on a server and
// pasting the relay address it prints.
func (a *App) relaySteps() {
	k, t := a.kit, a.kit.T
	r := &a.remote
	c := ui.Current()
	var cancelCopy func()
	ui.OnCleanup(func() {
		if cancelCopy != nil {
			cancelCopy()
		}
	})

	step := func(n, title, text string, body func()) {
		ui.Row().Style(s.Gap(k.Px(10)), s.Align(s.Start)).Children(func() {
			ui.Box().Style(
				s.Width(k.Px(20)),
				s.Height(k.Px(20)),
				s.NoShrink(true),
				s.Radius(k.Px(10)),
				s.Background(t.Muted),
				s.Justify(s.Center),
				s.Align(s.Center),
			).Children(func() {
				k.Text(n, 12, 16).Style(s.FontWeight(s.Medium))
			})
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(k.Px(6))).Children(func() {
				k.Text(title, 13, 20).Role(ui.RoleHeading).Style(s.FontWeight(s.Medium))
				k.Text(text, 13, 20).Style(s.TextColor(t.MutedForeground))
				if body != nil {
					body()
				}
			})
		})
	}
	ui.Column().Style(s.Gap(k.Px(14))).Children(func() {
		step("1", L("Get a server and a domain name"), L("The server needs a public IP address, with TCP port 443 open in its firewall and in the cloud provider’s security group. Add an A record that points the domain name to the server. From mainland China, a server in Hong Kong is a good choice."), nil)
		step("2", L("Install the relay on the server"), L("Enter the domain name, then sign in to the server with SSH and run the command. It installs the relay, gets an HTTPS certificate, starts it at every boot and prints the relay address."), func() {
			k.Field(r.domain, L("Domain name"), "relay.example.com", true, false)
			ui.Box().Label(L("Install command")).Style(
				s.Padding(k.Px(8), k.Px(12)),
				theme.Surface(t.Background, t.Border, k.Px(10)),
			).Children(func() {
				kit.TextOf(k, func() string { return relay.InstallCommand(r.domain.Get()) }, 12, 20).Selectable().Style(s.Font(k.Mono))
			})
			ui.Row().Children(func() {
				ui.Show(r.commandCopied, func() {
					k.SmallButton(kit.Outline, L("Copied"), "check").OnClick(func() {
						c.WriteClipboard(relay.InstallCommand(r.domain.Peek()))
						r.commandCopied.Set(true)
						if cancelCopy != nil {
							cancelCopy()
						}
						cancelCopy = c.After(1500*time.Millisecond, func() { r.commandCopied.Set(false) })
					})
				}, func() {
					k.SmallButton(kit.Outline, L("Copy command"), "copy").OnClick(func() {
						c.WriteClipboard(relay.InstallCommand(r.domain.Peek()))
						r.commandCopied.Set(true)
						if cancelCopy != nil {
							cancelCopy()
						}
						cancelCopy = c.After(1500*time.Millisecond, func() { r.commandCopied.Set(false) })
					})
				})
			})
		})
		step("3", L("Paste the relay address"), L("Copy the whole address the server printed, with the #key=… at its end."), func() {
			k.Field(r.address, L("Relay address"), "https://relay.example.com/#key=…", true, false).
				OnSubmit(func() { a.connectRelay() })
			ui.Row().Style(s.Gap(k.Px(8))).Children(func() {
				k.SmallButton(kit.Primary, L("Connect relay"), "").Style(s.Height(k.Px(36))).OnClick(a.connectRelay)
				k.SmallButton(kit.Outline, L("Cancel"), "").Style(s.Height(k.Px(36))).OnClick(func() {
					r.settingUp.Set(false)
					r.address.Set("")
				})
			})
		})
		ui.ButtonBase().Role(ui.RoleLink).Label(L("Already run Caddy or nginx? See other ways to deploy")).Style(
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Gap(k.Px(4)),
			s.AlignSelf(s.Start),
			s.Cursor(s.CursorPointer),
		).OnClick(func() {
			c.OpenURL(relayDocs)
		}).Children(func() {
			k.Text(L("Already run Caddy or nginx? See other ways to deploy"), 13, 20).Style(s.TextColor(t.MutedForeground), s.Underline(true))
			k.Icon("external-link", 12, t.MutedForeground)
		})
	})
}

// connectRelay saves the pasted relay address and connects to it, turning
// Remote Access on, which the Relay needs.
func (a *App) connectRelay() {
	r := &a.remote
	st := a.cfg.Host.Settings.Get()
	address, key := host.RelayAddressOf(r.address.Peek())
	if address == nil {
		a.setSettingsErr(L("A relay address starts with https://. Copy the whole address the server printed."))
		return
	}
	a.setSettingsErr("")
	a.hostUpdate(false, func(s *host.Settings) {
		s.RelayURL, s.RelayKey, s.RemoteAccess = address, key, true
	})
	r.settingUp.Set(false)
	r.address.Set("")
	if g := a.cfg.Remote; g != nil {
		if st.RemoteAccess {
			go g.ReconcileRelay()
		} else {
			// Turning Remote Access on connects to the Relay too.
			go g.SetRemoteAccess(true)
		}
	}
}

// relayStatus is the Relay row's description, and its pill's label and
// colour, once a Relay is set.
func (a *App) relayStatus(st host.Settings) (desc, label string, ok bool) {
	name := *st.RelayURL
	if u, err := url.Parse(name); err == nil && u.Host != "" {
		name = u.Host
	}
	if !st.RemoteAccess {
		return L("Remote Access is off, so this computer does not connect to the relay. Turn on Remote Access above and it connects."), L("Paused"), false
	}
	if a.cfg.Remote == nil {
		return L("Connecting to %s…", name), L("Connecting"), false
	}
	rs := a.cfg.Remote.RelayState()
	at := rs.Next.Local().Format("15:04:05")
	switch rs.Status {
	case gateway.RelayConnected:
		return L("Connected to %s. Away from this network, paired phones reach this computer through it.", name), L("Connected"), true
	case gateway.RelayRetrying:
		if strings.Contains(rs.Err, "certificate has expired") {
			return L("Cannot reach %s: its HTTPS certificate has expired. The relay renews it while TCP port 443 stays open; check the port, then run sudo systemctl restart droi-relay on the server. Trying again at %s.", name, at), L("Not connected"), false
		}
		return L("Cannot reach %s (%s). Check that the relay runs on the server and that TCP port 443 is open. Trying again at %s.", name, rs.Err, at), L("Not connected"), false
	case gateway.RelayRefused:
		if rs.Code == relay.CloseBadKey || rs.Code == relay.CloseBadToken {
			return L("%s refused this computer: the key in the relay address is wrong or missing. On the server, run sudo droi-relay address, then click Change relay and paste the whole address.", name), L("Refused"), false
		}
		return L("%s refused this computer: %s. Trying again at %s.", name, rs.Err, at), L("Refused"), false
	}
	return L("Connecting to %s…", name), L("Connecting"), false
}

func (a *App) remoteAccessRow() {
	k, t := a.kit, a.kit.T
	on := func() bool {
		a.hostRev()
		return a.cfg.Host.Settings.Get().RemoteAccess
	}
	desc := func() string {
		if on() {
			return L("On: the Gateway also listens on this computer’s network addresses so a paired phone can connect.")
		}
		return L("Off: only this window can connect. Turn it on to pair a phone on the same network.")
	}
	k.SettingRowWith(func() {
		k.Text(L("Remote Access"), k.Dense(13, 14), k.Dense(18, 20)).Role(ui.RoleHeading).Style(s.FontWeight(s.Medium))
		kit.TextOf(k, desc, k.Dense(12, 13), k.Dense(18, 20)).Style(s.TextColor(t.MutedForeground), s.MarginTop(k.Px(3)))
	}, "", func() {
		k.ToggleWith(L("Remote Access"), on, nil, func() {
			next := !a.cfg.Host.Settings.Get().RemoteAccess
			a.hostUpdate(false, func(st *host.Settings) { st.RemoteAccess = next })
			if g := a.cfg.Remote; g != nil {
				go g.SetRemoteAccess(next)
			}
		})
	}, nil)
}

func (a *App) pairingRow() {
	k, t := a.kit, a.kit.T
	r := &a.remote
	c := ui.Current()
	var cancelCopy func()
	ui.OnCleanup(func() {
		if cancelCopy != nil {
			cancelCopy()
		}
	})

	type pairKey struct {
		remoteAccess bool
		hasRelay     bool
		link         string
	}
	ui.DynamicOn(func() pairKey {
		a.hostRev()
		st := a.cfg.Host.Settings.Get()
		link := ""
		if st.RemoteAccess && a.cfg.Remote != nil {
			link = a.cfg.Remote.Pairing(st.PairingToken).Link
		}
		return pairKey{
			remoteAccess: st.RemoteAccess,
			hasRelay:     st.RelayURL != nil,
			link:         link,
		}
	}, func(pk pairKey) {
		desc := L("Turn on Remote Access to pair a phone.")
		if pk.remoteAccess {
			desc = L("Scan the code or open the link on a phone connected to the same network. To keep Droi on an iPhone home screen, add the page to the home screen first, then paste the link once inside the app. Resetting revokes every paired phone.")
			if pk.hasRelay {
				desc = L("Scan the code with the Droi app on a phone. On the same network it connects directly, elsewhere through the relay. A phone paired before gets the relay the next time it connects to this computer. Resetting revokes every paired phone.")
			}
		}
		var below func()
		if pk.remoteAccess && a.cfg.Remote != nil {
			below = func() {
				if pk.link == "" {
					k.Text(L("No network address found. Connect this computer to a network and try again."), 14, 20).Style(s.TextColor(t.MutedForeground))
					return
				}
				if r.qrFor != pk.link {
					r.qrFor, r.qr = pk.link, pairingQR(pk.link, 10)
				}
				copyLink := func() {
					c.WriteClipboard(pk.link)
					r.copied.Set(true)
					if cancelCopy != nil {
						cancelCopy()
					}
					cancelCopy = c.After(1500*time.Millisecond, func() { r.copied.Set(false) })
				}
				ui.Row().Style(s.Wrap(true), s.Gap(k.Px(16)), s.Align(s.Start)).Children(func() {
					ui.Box().Role(ui.RoleImage).Label(L("Pairing QR code")).Style(
						s.Width(k.Px(176)),
						s.Height(k.Px(176)),
						s.NoShrink(true),
						s.Padding(k.Px(8)),
						theme.Surface(t.ScanBackground, t.Border, k.Px(10)),
					).Children(func() {
						if r.qr != nil {
							ui.Image(r.qr).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill))
						}
					})
					ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(k.Px(192)), s.Gap(k.Px(8))).Children(func() {
						ui.Box().Label(L("Pairing link")).Style(
							s.Padding(k.Px(8), k.Px(12)),
							theme.Surface(t.Background, t.Border, k.Px(10)),
						).Children(func() {
							k.Text(pk.link, 12, 20).Selectable().Style(s.Font(k.Mono))
						})
						ui.Row().Style(s.Gap(k.Px(8))).Children(func() {
							ui.Show(r.copied, func() {
								k.SmallButton(kit.Outline, L("Copied"), "check").OnClick(copyLink)
							}, func() {
								k.SmallButton(kit.Outline, L("Copy link"), "copy").OnClick(copyLink)
							})
							k.SmallButton(kit.Destructive, L("Reset pairing token"), "refresh-cw").OnClick(func() {
								if err := a.cfg.Host.Settings.ResetPairingToken(); err != nil {
									a.setSettingsErr(err.Error())
								} else {
									go a.cfg.Remote.Revoke(gateway.TokenPairing)
									a.cfg.Host.Changed()
								}
							})
						})
					})
				})
			}
		}
		k.SettingRow(L("Pair a phone"), desc, nil, below)
	})
}

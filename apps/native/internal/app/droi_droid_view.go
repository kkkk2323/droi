package app

import (
	"runtime"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/llmusage"
	"github.com/kkkk2323/droi/apps/native/pkg/host"
	"github.com/kkkk2323/droi/apps/native/pkg/keypool"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
)

// droiDroidGroup is Settings → Advanced's Droi's droid (ADR 0033): the droid
// the Daemon runs, and the Key Pool its LLM requests are sent with.
func (a *App) droiDroidGroup() {
	h := a.cfg.Host
	h.RefreshDroiDroid()

	type rowsKey struct {
		showPool    bool
		showMenuBar bool
	}
	ui.DynamicOn(func() rowsKey {
		a.hostRev()
		p := h.DroiDroidState()
		hasKeys := len(a.poolState().Keys) > 0
		return rowsKey{
			showPool:    p.Enabled || hasKeys,
			showMenuBar: p.Enabled && a.cfg.MenuBar != nil,
		}
	}, func(rk rowsKey) {
		rows := []func(){a.droiDroidRow}
		if rk.showPool {
			rows = append(rows, a.keyPoolRow)
		}
		if rk.showMenuBar {
			rows = append(rows, a.menuBarRow)
		}
		a.kit.SettingGroup(L("Key Pool"), "", rows...)
	})
}

func (a *App) droiDroidRow() {
	h := a.cfg.Host
	k, t := a.kit, a.kit.T
	read := func() host.DroiDroid {
		a.hostRev()
		return h.DroiDroidState()
	}
	label := L("Use the Key Pool")
	desc := func() string {
		p := read()
		switch {
		case p.Enabled && p.Version != "":
			return L("The Daemon runs Droi's droid %s. Turning this off restarts the Daemon and interrupts running sessions.", p.Version)
		case p.Supported && p.Latest != "":
			return L("Turning this on prepares Droi's droid %s (the first time, a download of about 300 MB) and restarts the Daemon, which interrupts running sessions.", p.Latest)
		case p.Supported:
			return L("Turning this on prepares Droi's droid (the first time, a download of about 300 MB) and restarts the Daemon, which interrupts running sessions.")
		default:
			return L("The Key Pool is not available on this computer yet. It works on macOS and 64-bit Windows for now.")
		}
	}

	k.SettingRowWith(func() {
		k.Text(label, k.Dense(13, 14), k.Dense(18, 20)).Role(ui.RoleHeading).Style(s.FontWeight(s.Medium))
		kit.TextOf(k, desc, k.Dense(12, 13), k.Dense(18, 20)).Style(s.TextColor(t.MutedForeground), s.MarginTop(k.Px(3)))
	}, "", func() {
		ui.Show(func() bool { return read().Preparing }, func() {
			k.Spinner(16, t.MutedForeground)
		}, func() {
			k.ToggleWith(label,
				func() bool { return read().Enabled },
				func() bool { return !read().Supported },
				func() {
					if h.DroiDroidState().Enabled {
						h.DisableDroiDroid()
					} else {
						h.EnableDroiDroid()
					}
				},
			)
		})
	}, func() {
		ui.Show(func() bool { return read().Preparing }, func() {
			a.droiDroidProgress(read)
		})
		ui.Show(func() bool { return read().Err != "" }, func() {
			kit.TextOf(k, func() string { return read().Err }, 12, 18).Role(ui.RoleStatus).Style(
				s.TextColor(t.DestructiveForeground),
				s.MarginTop(k.Px(8)),
			)
		})
		ui.Show(func() bool { return read().UpdateAvailable() }, func() {
			ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Center), s.MarginTop(k.Px(8))).Children(func() {
				kit.TextOf(k, func() string {
					p := read()
					return L("Droi's droid %s is available; you have %s. Updating restarts the Daemon.", p.Latest, p.Version)
				}, 12, 18).Style(s.TextColor(t.MutedForeground), s.Shrink(1), s.MinWidth(0))
				k.SmallButton(kit.Outline, L("Update"), "refresh-cw").
					Label(L("Update Droi's droid")).
					Disabled(func() bool { return read().Preparing }).
					OnClick(h.UpdateDroiDroid)
			})
		})
	})
}

// droiDroidAboutRow is About's row for Droi's droid while the Key Pool is
// on: Check for updates asks Factory for its newest droid at once, without
// waiting for the hourly check, and Update moves to the newer one.
func (a *App) droiDroidAboutRow() {
	h := a.cfg.Host
	k, t := a.kit, a.kit.T
	read := func() host.DroiDroid {
		a.hostRev()
		return h.DroiDroidState()
	}

	title := func() string {
		p := read()
		ver := p.Version
		if ver == "" {
			ver = p.Pinned
		}
		return L("Droi's droid %s", ver)
	}

	var control func()
	if h.DroiDroidState().Pinned == "" {
		control = func() {
			ui.Row().Style(s.Gap(k.Px(12)), s.Align(s.Center)).Children(func() {
				statusText := func() string {
					p := read()
					switch {
					case p.Preparing:
						return ""
					case p.Checking:
						return L("Checking…")
					case p.CheckErr != "":
						return p.CheckErr
					case p.UpdateAvailable():
						return L("%s is available", p.Latest)
					case p.Checked:
						return L("Up to date")
					}
					return ""
				}
				statusColor := func() s.Color {
					p := read()
					if !p.Preparing && !p.Checking && p.CheckErr != "" {
						return t.DestructiveForeground
					}
					return t.MutedForeground
				}
				ui.Show(func() bool { return statusText() != "" }, func() {
					kit.TextOf(k, statusText, 12, 16).Role(ui.RoleStatus).Style(
						s.TextColor(statusColor),
						s.MaxWidth(k.Px(260)),
						s.MaxLines(2),
					)
				})
				ui.Show(func() bool { return read().UpdateAvailable() }, func() {
					ui.DynamicOn(func() string { return read().Latest }, func(latest string) {
						k.SmallButton(kit.Primary, L("Update to %s", latest), "arrow-down-to-line").
							Label(L("Update Droi's droid")).
							Disabled(func() bool { return read().Preparing }).
							OnClick(h.UpdateDroiDroid)
					})
				}, func() {
					k.SmallButton(kit.Outline, L("Check for updates"), "").
						Label(L("Check for Droi's droid updates")).
						Disabled(func() bool { p := read(); return p.Checking || p.Preparing }).
						OnClick(h.CheckDroiDroid)
				})
			})
		}
	}

	k.SettingRowWith(func() {
		kit.TextOf(k, title, k.Dense(13, 14), k.Dense(18, 20)).Role(ui.RoleHeading).Style(s.FontWeight(s.Medium))
		ui.Show(func() bool { return read().UpdateAvailable() }, func() {
			k.Text(L("Updating restarts the Daemon, which interrupts running sessions."), k.Dense(12, 13), k.Dense(18, 20)).Style(
				s.TextColor(t.MutedForeground),
				s.MarginTop(k.Px(3)),
			)
		})
	}, "", control, func() {
		ui.Show(func() bool { return read().Preparing }, func() {
			a.droiDroidProgress(read)
		})
		ui.Show(func() bool { return read().Err != "" }, func() {
			kit.TextOf(k, func() string { return read().Err }, 12, 18).Role(ui.RoleStatus).Style(
				s.TextColor(t.DestructiveForeground),
				s.MarginTop(k.Px(8)),
			)
		})
	})
}

// droiDroidProgress is the download and check under way: a bar of the bytes
// fetched, or a line while the size is unknown.
func (a *App) droiDroidProgress(read func() host.DroiDroid) {
	k, t := a.kit, a.kit.T
	ui.Show(func() bool { return read().Total <= 0 }, func() {
		k.Text(L("Preparing Droi's droid…"), 12, 18).Role(ui.RoleStatus).Style(
			s.TextColor(t.MutedForeground),
			s.MarginTop(k.Px(8)),
		)
	}, func() {
		progressText := func() string {
			p := read()
			return L("Downloading droid: %s of %s", llmusage.FormatBytes(p.Done), llmusage.FormatBytes(p.Total))
		}
		share := ui.AnimateTo(func() float32 {
			p := read()
			if p.Total <= 0 {
				return 0
			}
			return min(float32(float64(p.Done)/float64(p.Total)*100), 100)
		}, ui.Animation{Duration: 240 * time.Millisecond, Ease: ui.EaseOut})

		ui.Column().Role(ui.RoleMeter).Label(progressText).Style(
			s.Gap(k.Px(6)),
			s.MarginTop(k.Px(8)),
		).Children(func() {
			kit.TextOf(k, progressText, 12, 18).Style(s.TextColor(t.MutedForeground))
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
					s.Background(t.Primary),
					s.Width(func() s.Length { return s.Percent(min(share.Get(), 100)) }),
				)
			})
		})
	})
}

// menuBarRow turns the Key Pool's menu bar item on and off.
func (a *App) menuBarRow() {
	label := L("Show usage in the menu bar")
	desc := L("The menu bar shows how much monthly quota the keys have left. Click it to see today's use, the Standard and Core pools, and each key.")
	if runtime.GOOS == "windows" {
		label = L("Show usage in the notification area")
		desc = L("The notification area of the taskbar shows the Key Pool's icon. Click it to see the monthly quota left, today's use, the Standard and Core pools, and each key.")
	}
	a.kit.SettingRow(label, desc, func() {
		a.kit.ToggleWith(label,
			func() bool { a.prefsRev(); return prefs.MenuBarUsage.Get(a.prefs) },
			nil,
			func() { prefs.MenuBarUsage.Set(a.prefs, !prefs.MenuBarUsage.Get(a.prefs)) },
		)
	}, nil)
}

// keyPoolRow is the Key Pool in Settings: how many keys it holds, which one
// droid is sending with, and the way to the Usage page, where keys are
// added and switched.
func (a *App) keyPoolRow() {
	k, t := a.kit, a.kit.T
	desc := func() string {
		if len(a.poolState().Keys) == 0 {
			return L("The Key Pool has no key yet. The Daemon starts once you add one on the Usage tab.")
		}
		return L("Add and switch keys, and see their quota, on the Usage tab.")
	}
	k.SettingRowWith(func() {
		k.Text(L("Keys"), k.Dense(13, 14), k.Dense(18, 20)).Role(ui.RoleHeading).Style(s.FontWeight(s.Medium))
		kit.TextOf(k, desc, k.Dense(12, 13), k.Dense(18, 20)).Style(s.TextColor(t.MutedForeground), s.MarginTop(k.Px(3)))
	}, "", func() {
		k.StatusPillWith(
			func() bool { return len(a.poolState().Keys) > 0 },
			func() string {
				n := len(a.poolState().Keys)
				return countL(n, l10n.N("%d key"), l10n.N("%d keys"))
			},
		)
		k.SmallButton(kit.Outline, L("Open Usage"), "").OnClick(func() {
			a.setRouteTab("usage")
		})
	}, func() {
		ui.Show(func() bool { return len(a.poolState().Keys) > 0 }, func() {
			kit.TextOf(k, func() string {
				st := a.poolState()
				current := L("No key in use yet")
				for _, key := range st.Keys {
					if key.Current {
						current = L("In use: %s", key.Masked)
					}
				}
				mode := L("Switches keys automatically")
				if st.Mode == keypool.Manual {
					mode = L("Keeps the key you chose")
				}
				return current + " · " + mode
			}, 12, 18).Style(s.TextColor(t.MutedForeground), s.MarginTop(k.Px(8)))
		})
	})
}

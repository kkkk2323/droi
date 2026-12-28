package app

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/alerts"
	"github.com/kkkk2323/droi/apps/native/pkg/brand"
	"github.com/kkkk2323/droi/apps/native/pkg/defaults"
	"github.com/kkkk2323/droi/apps/native/pkg/host"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/models"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droi/apps/native/pkg/settingsview"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// settingsTab is a section of Settings, listed under its group's name.
type settingsTab struct {
	id, label, icon string
	needsHost       bool
	group           string
}

var settingsTabs = []settingsTab{
	{"account", l10n.N("Account"), "user-round", true, l10n.N("Personal")},
	{"general", l10n.N("General"), "settings-2", false, l10n.N("Personal")},
	{"notifications", l10n.N("Notifications"), "bell", false, l10n.N("Personal")},
	{"defaults", l10n.N("Session defaults"), "sliders-horizontal", false, l10n.N("Sessions")},
	{"memory", l10n.N("Memory"), "brain", true, l10n.N("Sessions")},
	{"worktrees", l10n.N("Worktrees"), "git-fork", false, l10n.N("Sessions")},
	{"computer", l10n.N("Computer"), "laptop", false, l10n.N("Devices")},
	{"remote", l10n.N("Remote Access"), "smartphone", true, l10n.N("Devices")},
	{"git", l10n.N("Git services"), "git-branch", true, l10n.N("Devices")},
	{"usage", l10n.N("Usage"), "key-round", true, l10n.N("System")},
	{"advanced", l10n.N("Advanced"), "wrench", true, l10n.N("System")},
	{"about", l10n.N("About"), "info", false, l10n.N("System")},
}

// settingsState is Settings' own: the page to go back to, the shared
// sections' state, and what is being typed in its fields.
type settingsState struct {
	*settingsview.Settings
	back Route

	apiKey    *ui.Signal[string]
	baseURL   *ui.Signal[string]
	droidPath *ui.Signal[string]
	prompt    *ui.Signal[string]
	scratch   *ui.Signal[string]
	// magpieURL is what is typed in Settings → Advanced; Magpie's own default
	// shows while it is empty.
	magpieURL *ui.Signal[string]
	// computerLink is the pairing link being typed; the check of one runs
	// off the UI thread, and a refusal stays until the next try.
	computerLink     *ui.Signal[string]
	computerErr      *ui.Signal[string]
	computerChecking *ui.Signal[bool]
	err              *ui.Signal[string]
	worktrees        managedWorktrees
	// wsOrchPicker and wsAgentPicker are the Workstreams defaults' model
	// pickers, and their open signals, kept across mounts.
	wsOrchPicker  pickerState
	wsAgentPicker pickerState
	wsOrchOpen    *ui.Signal[bool]
	wsAgentOpen   *ui.Signal[bool]
	git           gitSettingsState
}

func (st *settingsState) init() {
	if st.apiKey == nil {
		st.apiKey = ui.NewSignal("")
	}
	if st.computerLink == nil {
		st.computerLink = ui.NewSignal("")
	}
	if st.computerErr == nil {
		st.computerErr = ui.NewSignal("")
	}
	if st.computerChecking == nil {
		st.computerChecking = ui.NewSignal(false)
	}
	if st.err == nil {
		st.err = ui.NewSignal("")
	}
	if st.wsOrchOpen == nil {
		st.wsOrchOpen = ui.NewSignal(false)
	}
	if st.wsAgentOpen == nil {
		st.wsAgentOpen = ui.NewSignal(false)
	}
}

// initHostFields creates the host-backed form signals once from Host settings
// without performing any .Set() writes inside a component body.
func (st *settingsState) initHostFields(h *host.Host) {
	if st.baseURL != nil {
		return
	}
	var baseURL, droidPath, prompt, scratch, magpieURL string
	if h != nil {
		hs := h.Settings.Get()
		baseURL, droidPath = derefOr(hs.FactoryAPIBaseURL), derefOr(hs.DroidPath)
		prompt, scratch = derefOr(hs.AppendSystemPrompt), derefOr(hs.ScratchFolder)
		magpieURL = derefOr(hs.MagpieBaseURL)
	}
	st.baseURL = ui.NewSignal(baseURL)
	st.droidPath = ui.NewSignal(droidPath)
	st.prompt = ui.NewSignal(prompt)
	st.scratch = ui.NewSignal(scratch)
	st.magpieURL = ui.NewSignal(magpieURL)
}

func (a *App) setSettingsBack(r Route) { a.settings.back = r }

func (a *App) setSettingsErr(msg string) {
	a.settings.init()
	a.settings.err.Set(msg)
}

func (a *App) visibleSettingsTabs() []settingsTab {
	var tabs []settingsTab
	for _, tab := range withExtensionTabs(a.droiSettingsTabs(), a.cfg.SettingsTabs) {
		if tab.id == "usage" && !a.settingHidden("usage") && !a.usageTabShown() {
			continue
		}
		if tab.id == "git" && (a.cfg.GitProviders == nil || a.following()) {
			continue
		}
		if a.cfg.Host != nil || !tab.needsHost {
			tabs = append(tabs, tab)
		}
	}
	return tabs
}

func settingsTabsKey(tabs []settingsTab) string {
	var b strings.Builder
	for _, tab := range tabs {
		b.WriteString(tab.id)
		b.WriteByte('\x1f')
	}
	return b.String()
}

// settingsPage is the SettingsPage: the sections down the left, the one
// shown on the right.
func (a *App) settingsPage() {
	k, t := a.kit, a.kit.T
	st := &a.settings
	st.init()
	st.initHostFields(a.cfg.Host)

	// Escape in the Usage tab's sheet closes the sheet, not Settings.
	ui.Shortcut(0, ui.KeyEscape, func() {
		if !a.usageAddOpen() {
			a.Go(st.back)
		}
	})

	currentTab := func() settingsTab {
		tabs := a.visibleSettingsTabs()
		cur := tabs[0]
		want := a.routeSig.Get().Tab
		for _, tab := range tabs {
			if tab.id == want {
				cur = tab
			}
		}
		return cur
	}

	nav := func(icon, label string, selected func() bool, narrow bool, onClick func()) ui.Element {
		h := float32(28)
		if narrow {
			h = 40
		}
		isBack := icon == "arrow-left"
		isSel := func() bool { return !narrow && selected() }
		baseColor := t.SidebarForeground
		hoverBg := t.SidebarAccent.Alpha(0.6)
		var stateStyles []s.Attr
		if isBack {
			baseColor = t.MutedForeground
			stateStyles = append(stateStyles, s.Hover(s.Background(hoverBg), s.TextColor(t.Foreground)))
		} else {
			stateStyles = append(stateStyles,
				s.Hover(s.Background(hoverBg)),
				s.When(isSel, s.Background(t.SidebarAccent), s.TextColor(t.SidebarAccentFg)),
			)
		}
		attrs := []s.Attr{
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Height(k.Px(h)),
			s.Gap(k.Px(8)),
			s.PaddingX(k.Px(8)),
			s.Radius(k.Px(5)),
			s.Cursor(s.CursorPointer),
			s.TextColor(baseColor),
		}
		attrs = append(attrs, stateStyles...)
		b := ui.ButtonBase().Label(label).AccessSelected(isSel).Style(attrs...).OnClick(onClick)
		b.Children(func() {
			k.Icon(icon, 14, s.Color{})
			size, lh := float32(12), float32(18)
			if narrow {
				size, lh = 15, 22
			}
			k.Text(label, size, lh).Style(s.SingleLine(true), s.Grow(1))
			if narrow && !isBack {
				k.Icon("chevron-right", 14, t.MutedForeground)
			}
		})
		return b
	}

	// sections lists Settings' sections, beside the one shown, or, on a
	// narrow window, as a page of their own.
	sections := func(narrow bool) {
		top := float32(44)
		if a.cfg.Phone {
			top = k.Px(8)
		}
		colAttrs := []s.Attr{
			s.Gap(k.Px(2)),
			s.Padding(top, k.Px(8), k.Px(12), k.Px(8)),
			s.BorderWidth(0, 1, 0, 0),
			s.BorderColor(t.Border),
		}
		if narrow {
			colAttrs = append(colAttrs, s.Grow(1))
		} else {
			colAttrs = append(colAttrs,
				s.Width(func() s.Length { return s.Px(a.sidebarWidth()) }),
				s.NoShrink(true),
			)
		}
		ui.Column().Role(ui.RoleGroup).Label(L("Settings sections")).DragWindow().Style(colAttrs...).Children(func() {
			nav("arrow-left", L("Back"), func() bool { return false }, narrow, func() {
				a.Go(st.back)
			}).Style(s.MarginBottom(k.Px(8)))

			ui.DynamicOn(func() string {
				return settingsTabsKey(a.visibleSettingsTabs())
			}, func(_ string) {
				tabs := ui.Untrack(a.visibleSettingsTabs)
				group := ""
				for _, tab := range tabs {
					tab := tab
					if tab.group != group {
						gTop := k.Px(12)
						if group == "" {
							gTop = 0
						}
						group = tab.group
						k.Text(l10n.T(group), 11, 16).Key("group:"+group).Style(
							s.FontWeight(s.Medium),
							s.TextColor(t.MutedForeground),
							s.SingleLine(true),
							s.Padding(gTop, k.Px(8), k.Px(4), k.Px(8)),
						)
					}
					nav(tab.icon, l10n.T(tab.label), func() bool { return currentTab().id == tab.id }, narrow, func() {
						a.setRouteTab(tab.id)
					}).Key(tab.id)
				}
			})

			if a.following() {
				k.Text(L("Account, Memory, Remote Access and Advanced are changed on %s.", a.computerName()), 12, 18).
					Role(ui.RoleStatus).
					Style(s.TextColor(t.MutedForeground), s.Padding(k.Px(8), k.Px(8), 0, k.Px(8)))
			}
		})
	}

	content := func(narrow bool) {
		type contentKey struct {
			id    string
			label string
			usage bool
		}
		ui.DynamicOn(func() contentKey {
			cur := currentTab()
			usage := cur.id == "usage" && !a.settingHidden("usage") && (!narrow || a.routeSig.Get().Tab != "")
			return contentKey{id: cur.id, label: cur.label, usage: usage}
		}, func(ck contentKey) {
			if ck.usage {
				a.usageTab()
				return
			}
			ui.ScrollView().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Background(t.Background)).Children(func() {
				padX := k.Px(32)
				if narrow {
					padX = k.Px(16)
					ui.Row().Style(s.Height(k.Px(44)), s.PaddingX(k.Px(8)), s.Align(s.Center)).Children(func() {
						k.IconButton("chevron-left", L("Back"), 32).OnClick(func() {
							a.setRouteTab("")
						})
					})
				} else {
					ui.Box().DragWindow().Style(s.Height(44))
				}
				ui.Column().Style(
					s.Width(s.Fill),
					s.MaxWidth(k.Px(760)),
					s.AlignSelf(s.Center),
					s.Gap(k.Px(28)),
					s.Padding(0, padX, k.Px(48), padX),
				).Children(func() {
					k.Text(l10n.T(ck.label), 20, 28).Role(ui.RoleHeading).Style(s.FontWeight(s.Semibold), s.LetterSpacing(-k.Px(0.3)))
					ui.Show(func() bool { return st.err.Get() != "" }, func() {
						kit.TextOf(k, st.err, 14, 20).Role(ui.RoleStatus).Style(s.TextColor(t.DestructiveForeground))
					})
					// A section of an app's own may have taken a hidden one's id.
					id := ck.id
					if a.settingHidden(id) {
						id = ""
					}
					switch id {
					case "account":
						a.accountTab()
					case "general":
						a.generalTab()
					case "computer":
						a.computerTab()
					case "defaults":
						a.defaultsTab()
					case "memory":
						a.memoryTab()
					case "worktrees":
						a.worktreesTab()
					case "git":
						a.gitTab()
					case "notifications":
						a.notificationsTab()
					case "remote":
						a.remoteTab()
					case "advanced":
						a.advancedTab()
					case "about":
						a.aboutTab()
					default:
						a.extensionTab(ck.id)
					}
				})
			})
		})
	}

	rootBg := func() s.Color {
		if a.isNarrow() && a.routeSig.Get().Tab != "" {
			return t.Background
		}
		return t.Sidebar
	}
	ui.Row().Role(ui.RoleGroup).Label(L("Settings")).Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Align(s.Stretch),
		s.Background(rootBg),
		s.TextColor(t.Foreground),
	).Children(func() {
		ui.Show(a.isNarrow, func() {
			ui.Show(func() bool { return a.routeSig.Get().Tab == "" }, func() {
				sections(true)
			}, func() {
				content(true)
			})
		}, func() {
			sections(false)
			content(false)
		})
	})
}

func derefOr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (a *App) generalTab() {
	a.settings.General(a.applyPrefs)
	a.kit.SettingGroup(L("Sidebar"), "", func() {
		a.kit.SettingRow(L("Show archived sessions"), L("List archived sessions in the sidebar alongside the active ones."), func() {
			a.kit.ToggleWith(L("Show archived sessions"),
				func() bool { a.prefsRev(); return prefs.ShowArchived.Get(a.prefs) },
				nil,
				func() {
					prefs.ShowArchived.Set(a.prefs, !prefs.ShowArchived.Get(a.prefs))
					go a.reloadList()
				},
			)
		}, nil)
	}, func() {
		a.kit.SettingRow(L("Show Workstreams"), L("Show the Workstreams group in the sidebar. When off, your Workstreams keep running."), func() {
			a.kit.ToggleWith(L("Show Workstreams"),
				func() bool { a.prefsRev(); return prefs.ShowWorkstreams.Get(a.prefs) },
				nil,
				func() {
					prefs.ShowWorkstreams.Set(a.prefs, !prefs.ShowWorkstreams.Get(a.prefs))
				},
			)
		}, nil)
	})
}

func (a *App) aboutTab() {
	version := a.cfg.Version
	h := a.cfg.Host
	if h != nil {
		h.RefreshDroiDroid()
	}

	type aboutKey struct {
		droiDroid bool
		hasNotes  bool
	}
	ui.DynamicOn(func() aboutKey {
		var k aboutKey
		if h != nil {
			a.hostRev()
			k.droiDroid = h.DroiDroidState().Enabled
		}
		if a.cfg.Updater != nil {
			a.updaterRev()
			k.hasNotes = showsNotes(a.cfg.Updater.State())
		}
		return k
	}, func(ak aboutKey) {
		rows := []func(){func() {
			var control, below func()
			if a.cfg.Updater != nil {
				control = a.updateControl
				if ak.hasNotes {
					below = func() {
						ui.Dynamic(func() {
							a.updaterRev()
							st := a.cfg.Updater.State()
							if showsNotes(st) {
								a.updateNotes(st)
							}
						})
					}
				}
			}
			a.kit.SettingRow(L("Droi %s", version), "", control, below)
		}}
		if ak.droiDroid {
			rows = append(rows, a.droiDroidAboutRow)
		}
		rows = append(rows,
			func() {
				if a.cfg.Updater == nil {
					return
				}
				a.kit.SettingRow(L("Install updates automatically"), L("When off, Droi asks before it updates: choose Update or Skip this version. When on, it downloads updates and restarts when no session is running and its window is in the background."), func() {
					a.kit.ToggleWith(L("Install updates automatically"),
						func() bool { a.prefsRev(); return autoUpdate(a.cfg) },
						nil,
						func() {
							next := !autoUpdate(a.cfg)
							prefs.AutoUpdate.Set(a.prefs, next)
							a.cfg.Updater.SetAutomatic(next)
						},
					)
				}, nil)
			},
			func() {
				a.kit.SettingRow(L("Data and privacy"), L("Sessions, settings, and your Factory API key stay on this computer; paired phones connect through the Gateway. Prompts and context are sent to Factory to run the models."), nil, nil)
			},
		)
		a.kit.SettingGroup("", "", rows...)
	})
}

// hostUpdate saves Shell settings and restarts the Daemon when they change
// how it runs.
func (a *App) hostUpdate(restart bool, fn func(*host.Settings)) {
	h := a.cfg.Host
	if err := h.Settings.Update(fn); err != nil {
		a.setSettingsErr(err.Error())
		return
	}
	h.Changed()
	if restart {
		go h.RestartDaemon()
	}
}

func (a *App) accountTab() {
	h := a.cfg.Host
	c := ui.Current()
	a.signIn.init()

	// Send the browser to the device flow's page once per code when signing in
	// from Account settings, matching signInPage.
	type pendingURL struct{ code, url string }
	ui.Watch(func() pendingURL {
		a.hostRev()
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

	a.accountsGroup()
	a.kit.SettingGroup("", "", a.apiKeyRow)
}

func (a *App) apiKeyRow() {
	h := a.cfg.Host
	k, t := a.kit, a.kit.T
	st := &a.settings
	fromEnv := a.cfg.Env != nil && a.cfg.Env("FACTORY_API_KEY") != ""

	hasKey := func() bool { a.hostRev(); return h.Settings.APIKey() != "" }
	signedIn := func() bool { a.hostRev(); return h.LoginState().Status == host.SignedIn }
	desc := L("Only used when neither Droi nor the droid CLI is signed in. Stored on this computer; phones never see it.")
	if fromEnv {
		desc = L("Supplied by FACTORY_API_KEY in the environment; the stored key is ignored.")
	}
	pill := func() string {
		switch {
		case hasKey():
			return L("Set")
		case signedIn():
			return L("Not needed")
		}
		return L("Missing")
	}
	save := func(key string) {
		a.hostUpdate(h.LoginState().Status != host.SignedIn, func(hs *host.Settings) { hs.APIKey = host.OptString(key) })
		st.apiKey.Set("")
	}

	k.SettingRow(L("Factory API key"), desc, func() {
		k.StatusPillWith(hasKey, pill)
	}, func() {
		ui.Row().Style(s.Gap(k.Px(8))).Children(func() {
			in := k.Field(st.apiKey, L("Factory API key"), "fk-…", false, true).
				Placeholder(func() string {
					if hasKey() {
						return L("•••••••••••• (key stored)")
					}
					return "fk-…"
				}).
				OnSubmit(func() {
					if key := st.apiKey.Peek(); strings.TrimSpace(key) != "" {
						save(key)
					}
				})
			in.Disabled(fromEnv)
			k.SmallButton(kit.Outline, L("Save"), "").
				Label(L("Save key")).
				Disabled(func() bool { return strings.TrimSpace(st.apiKey.Get()) == "" || fromEnv }).
				OnClick(func() { save(st.apiKey.Peek()) })
			ui.Show(func() bool { return hasKey() && !fromEnv }, func() {
				k.SmallButton(kit.Outline, L("Remove"), "").OnClick(func() { save("") })
			})
		})
		kit.TextOf(k, func() string {
			switch {
			case hasKey():
				return L("A key is set.")
			case signedIn():
				return L("No key set. None is needed while signed in.")
			}
			return L("No key set. The Daemon cannot authenticate without one.")
		}, 12, 16).Role(ui.RoleStatus).Label(L("API key status")).Style(
			s.TextColor(t.MutedForeground),
			s.MarginTop(k.Px(8)),
		)
	})
}

func daemonStatusText(st host.DaemonState) (ok bool, label, detail string) {
	switch st.Status {
	case host.DaemonRunning:
		return true, L("Running"), L("Listening on 127.0.0.1:%d (pid %d).", st.Port, st.PID)
	case host.DaemonStarting:
		if st.Attempt > 1 {
			return false, L("Starting"), L("Waiting for the Daemon to answer on port %d (attempt %d).", st.Port, st.Attempt)
		}
		return false, L("Starting"), L("Waiting for the Daemon to answer on port %d.", st.Port)
	case host.DaemonRestarting:
		return false, L("Not running"), L("Last attempt: %s. Starting again in %ds (attempt %d).", clause(st.Reason), int(st.Delay.Round(time.Second)/time.Second), st.Attempt)
	}
	return false, L("Stopped"), L("The Daemon is not running.")
}

// saveRow is a field and its Save button under a settings row.
func (a *App) saveRow(value *ui.Signal[string], label, placeholder, button string, mono bool, save func(string)) func() {
	k := a.kit
	return func() {
		ui.Row().Style(s.Gap(k.Px(8))).Children(func() {
			k.Field(value, label, placeholder, mono, false).
				OnSubmit(func() { save(value.Peek()) })
			k.SmallButton(kit.Outline, L("Save"), "").Label(button).OnClick(func() {
				save(value.Peek())
			})
		})
	}
}

func (a *App) advancedTab() {
	h := a.cfg.Host
	k, t := a.kit, a.kit.T
	st := &a.settings

	k.SettingGroup(L("Daemon"), "",
		func() {
			readStatus := func() (bool, string, string) {
				a.hostRev()
				return daemonStatusText(h.Daemon.State())
			}
			k.SettingRowWith(func() {
				k.Text(L("Status"), k.Dense(13, 14), k.Dense(18, 20)).Role(ui.RoleHeading).Style(s.FontWeight(s.Medium))
				kit.TextOf(k, func() string {
					_, _, detail := readStatus()
					return detail
				}, k.Dense(12, 13), k.Dense(18, 20)).Style(s.TextColor(t.MutedForeground), s.MarginTop(k.Px(3)))
			}, "", func() {
				k.StatusPillWith(
					func() bool { ok, _, _ := readStatus(); return ok },
					func() string { _, label, _ := readStatus(); return label },
				)
				k.SmallButton(kit.Outline, L("Restart Daemon"), "refresh-cw").OnClick(func() {
					go h.RestartDaemon()
				})
			}, func() {
				readLog := func() string {
					ok, _, _ := readStatus()
					if ok {
						return ""
					}
					return host.ReadDaemonLogTail(h.DaemonLogPath())
				}
				ui.Show(func() bool { return readLog() != "" }, func() {
					ui.ScrollView().Style(
						s.MaxHeight(k.Px(160)),
						theme.Surface(t.Background, t.Border, k.Px(10)),
					).Children(func() {
						kit.TextOf(k, readLog, 12, 20).Label(L("Daemon log")).Selectable().Style(
							s.Font(k.Mono),
							s.TextColor(t.MutedForeground),
							s.Padding(k.Px(8), k.Px(12)),
						)
					})
					k.SmallButton(kit.Ghost, L("Show log file"), "").Style(
						s.AlignSelf(s.Start),
						s.MarginTop(k.Px(8)),
					).OnClick(func() {
						if a.cfg.ShowInFolder != nil {
							a.cfg.ShowInFolder(h.DaemonLogPath())
						}
					})
				})
			})
		},
		func() {
			readFound := func() string { a.hostRev(); return h.DroidPath() }
			k.SettingRowWith(func() {
				k.Text(L("droid executable"), k.Dense(13, 14), k.Dense(18, 20)).Role(ui.RoleHeading).Style(s.FontWeight(s.Medium))
				kit.TextOf(k, func() string {
					if found := readFound(); found != "" {
						return L("Using %s", found)
					}
					return L("droid was not found on PATH or in ~/.local/bin. Enter its full path.")
				}, k.Dense(12, 13), k.Dense(18, 20)).Style(s.TextColor(t.MutedForeground), s.MarginTop(k.Px(3)))
			}, "", func() {
				k.StatusPillWith(
					func() bool { return readFound() != "" },
					func() string {
						if readFound() != "" {
							return L("Found")
						}
						return L("Not found")
					},
				)
			}, a.saveRow(st.droidPath, L("droid path override"), L("Leave empty to auto-detect"), L("Save path"), true, func(v string) {
				a.hostUpdate(true, func(hs *host.Settings) { hs.DroidPath = host.OptString(v) })
			}))
		},
	)

	a.droiDroidGroup()

	k.SettingGroup(L("Factory API"), "", func() {
		inherited := ""
		if a.cfg.Env != nil {
			inherited = a.cfg.Env("FACTORY_API_BASE_URL")
		}
		placeholder := "https://api.factory.ai"
		if inherited != "" {
			placeholder = inherited
		}
		ui.DynamicOn(func() bool {
			a.hostRev()
			hs := h.Settings.Get()
			return h.DroiDroidState().Enabled && hs.FactoryAPIBaseURL == nil && inherited == ""
		}, func(blockedByKeyPool bool) {
			if blockedByKeyPool {
				k.SettingRow(L("Factory API base URL"), L("Not used while the Key Pool is on: model requests carry the pool's keys straight to Factory. Turn the Key Pool off to set a URL."), nil, nil)
				return
			}
			k.SettingRowWith(func() {
				k.Text(L("Factory API base URL"), k.Dense(13, 14), k.Dense(18, 20)).Role(ui.RoleHeading).Style(s.FontWeight(s.Medium))
				kit.TextOf(k, func() string {
					a.hostRev()
					switch {
					case h.Settings.Get().FactoryAPIBaseURL != nil:
						return L("The Daemon sends its Factory API traffic to this URL (FACTORY_API_BASE_URL). Use it for a local proxy such as droid-proxy.")
					case inherited != "":
						return L("Inherited from the environment: %s. Set a value here to override it.", inherited)
					default:
						return L("Leave empty to talk to Factory directly. Set it to route the Daemon through a local proxy such as droid-proxy (for example http://127.0.0.1:37650).")
					}
				}, k.Dense(12, 13), k.Dense(18, 20)).Style(s.TextColor(t.MutedForeground), s.MarginTop(k.Px(3)))
			}, "", nil, a.saveRow(st.baseURL, L("Factory API base URL"), placeholder, L("Save URL"), true, func(v string) {
				a.hostUpdate(true, func(hs *host.Settings) { hs.FactoryAPIBaseURL = host.OptString(v) })
			}))
		})
	})

	a.magpieGroup()
}

// magpieGroup offers a Magpie gateway's models to this computer's Daemon. Droi
// writes them into the Runtime Overlay only: the droid CLI's settings.json and
// the CLI itself keep their own models.
func (a *App) magpieGroup() {
	h := a.cfg.Host
	k, t := a.kit, a.kit.T
	st := &a.settings

	ui.DynamicOn(func() bool {
		a.hostRev()
		return h.Settings.Get().MagpieEnabled
	}, func(magpieEnabled bool) {
		rows := []func(){
			func() {
				k.SettingRow(L("Offer Magpie's models"),
					L("Changing this restarts the Daemon. Sessions using a Magpie model fall back to another model; reselect their model after the restart."),
					func() {
						k.ToggleWith(L("Offer Magpie's models"),
							func() bool { a.hostRev(); return h.Settings.Get().MagpieEnabled },
							nil,
							func() {
								next := !h.Settings.Get().MagpieEnabled
								a.hostUpdate(false, func(hs *host.Settings) { hs.MagpieEnabled = next })
								go func() {
									if next {
										h.RefreshMagpie()
									}
									h.RestartDaemon()
								}()
							},
						)
					}, nil)
			},
			func() {
				k.SettingRow(L("Gateway"), L("Leave empty for %s, or set MAGPIE_BASE_URL.", host.DefaultMagpieBaseURL), nil,
					a.saveRow(st.magpieURL, L("Magpie base URL"), host.DefaultMagpieBaseURL, L("Save URL"), true, func(v string) {
						a.hostUpdate(false, func(hs *host.Settings) { hs.MagpieBaseURL = host.OptString(v) })
						go func() {
							h.RefreshMagpie()
							if h.Settings.Get().MagpieEnabled {
								h.RestartDaemon()
							}
						}()
					}))
			},
		}
		if magpieEnabled {
			rows = append(rows, func() {
				readCat := func() host.MagpieCatalog { a.hostRev(); return h.Magpie() }
				k.SettingRowWith(func() {
					k.Text(L("Models"), k.Dense(13, 14), k.Dense(18, 20)).Role(ui.RoleHeading).Style(s.FontWeight(s.Medium))
					kit.TextOf(k, func() string {
						if readCat().Err != "" {
							return L("Could not read the model list at %s. Make sure Magpie is running, then refresh.", h.MagpieBaseURL())
						}
						return L("Loaded when the Daemon starts. Refresh reloads the list and restarts the Daemon if it changed, which interrupts working Sessions.")
					}, k.Dense(12, 13), k.Dense(18, 20)).Style(s.TextColor(t.MutedForeground), s.MarginTop(k.Px(3)))
				}, "", func() {
					k.StatusPillWith(
						func() bool { return readCat().Running() },
						func() string {
							cat := readCat()
							switch {
							case cat.Running() && len(cat.Models) > 0:
								return L("%d models", len(cat.Models))
							case cat.Running():
								return L("Running, no models")
							}
							return L("Not reachable")
						},
					)
					k.SmallButton(kit.Outline, L("Refresh"), "refresh-cw").OnClick(func() {
						go func() {
							if h.RefreshMagpie() {
								h.RestartDaemon()
							}
						}()
					})
				}, nil)
			})
		}
		k.SettingGroup(L("Magpie"),
			L("Routes coding agents to models from multiple providers through one local endpoint. Its models appear in the model picker for new Sessions on this computer without changing your droid CLI or Factory App settings."),
			rows...)
	})
}

// newSessionsGroup is what this computer's Host adds to every new Session.
func (a *App) newSessionsGroup() {
	h := a.cfg.Host
	k, t := a.kit, a.kit.T
	st := &a.settings

	storedPrompt := func() string {
		a.hostRev()
		return derefOr(h.Settings.Get().AppendSystemPrompt)
	}
	k.SettingGroup(L("New Sessions in Droi"), L("Applies to new Sessions started from this computer or a paired phone, without affecting the droid CLI or the Factory App."),
		func() {
			k.SettingRow(L("System prompt addition"), L("Appended to Droid's system prompt in every new Session from this computer or a paired phone. Existing Sessions and subagents keep theirs."), nil, func() {
				ui.Row().Style(theme.Surface(t.Background, t.Border, k.Px(10))).Children(func() {
					k.TextArea(st.prompt, L("System prompt addition"), L("e.g. Reply in the language I write in. Prefer small, reviewable commits."),
						kit.AreaStyle{Pad: [4]float32{8, 12, 8, 12}, Size: 14, Line: 20, MinLines: 4, Color: t.Foreground})
				})
				ui.Row().Style(s.Gap(k.Px(8)), s.MarginTop(k.Px(8))).Children(func() {
					k.SmallButton(kit.Outline, L("Save"), "").
						Label(L("Save system prompt")).
						Disabled(func() bool { return strings.TrimSpace(st.prompt.Get()) == storedPrompt() }).
						OnClick(func() {
							a.hostUpdate(false, func(hs *host.Settings) { hs.AppendSystemPrompt = host.OptString(st.prompt.Peek()) })
						})
					ui.Show(func() bool { return storedPrompt() != "" }, func() {
						k.SmallButton(kit.Ghost, L("Clear"), "").OnClick(func() {
							st.prompt.Set("")
							a.hostUpdate(false, func(hs *host.Settings) { hs.AppendSystemPrompt = nil })
						})
					})
				})
			})
		},
		func() {
			k.SettingRowWith(func() {
				k.Text(L("Scratch folder"), k.Dense(13, 14), k.Dense(18, 20)).Role(ui.RoleHeading).Style(s.FontWeight(s.Medium))
				kit.TextOf(k, func() string {
					a.hostRev()
					return L("Sessions started outside a project get their own folder in %s, which moves to the Trash when archived. Changes apply to new Sessions only.", h.ScratchFolder())
				}, k.Dense(12, 13), k.Dense(18, 20)).Style(s.TextColor(t.MutedForeground), s.MarginTop(k.Px(3)))
			}, "", nil, a.saveRow(st.scratch, L("Scratch folder"), "~/."+brand.Current().ID+"/chats", L("Save folder"), true, func(v string) {
				a.hostUpdate(false, func(hs *host.Settings) { hs.ScratchFolder = host.OptString(v) })
			}))
		},
	)
}

// saveDefaults shows the patched defaults at once and has the Daemon save them.
func (a *App) saveDefaults(dv defaults.View, p defaults.Patch) { a.settings.SaveDefaults(dv, p) }

// pickFolder asks for a folder; "" when none was chosen. Off the main thread.
func (a *App) pickFolder(title string) string {
	if a.cfg.PickFolder != nil {
		return a.cfg.PickFolder(title)
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: title, Directory: true})
	if err != nil || len(paths) == 0 {
		return ""
	}
	return paths[0]
}

// defaultsTab is the Session defaults, with the notice that the Daemon
// runs an older droid than the one installed.
func (a *App) defaultsTab() {
	note := ""
	if a.following() {
		note = L("These are the settings of %s. Existing Sessions keep their settings.", a.computerName())
	}
	a.settings.SessionDefaults(note, func() {
		h := a.cfg.Host
		if h == nil {
			return
		}
		ui.Show(func() bool { a.hostRev(); return h.DroidUpdated() }, func() {
			a.kit.SettingGroup("", "", func() {
				a.kit.SettingRow(L("droid was updated"), L("The Daemon is still running the previous version, so newer models are not shown yet. Restart the Daemon to load them; working Sessions will be interrupted."), func() {
					a.kit.SmallButton(kit.Primary, L("Restart Daemon"), "refresh-cw").OnClick(func() {
						go h.RestartDaemon()
					})
				}, nil)
			})
		})
	})
	a.workstreamsDefaultsGroup()
	if a.cfg.Host != nil && !a.following() {
		a.newSessionsGroup()
	}
}

// workstreamModelChoices are the models the Workstream model defaults offer:
// the Session defaults' pickable models.
func (a *App) workstreamModelChoices() []models.Choice {
	dv := a.sessionDefaults()
	if dv == nil {
		return nil
	}
	return defaults.PickableModels(dv.Models, true)
}

// defaultWorkstreamOrch returns the model and effort a new Workstream's
// orchestrator starts with: the Workstreams setting when set, else the
// Session defaults.
func (a *App) defaultWorkstreamOrch() (string, string) {
	a.prefsRev()
	m := prefs.WorkstreamOrchestratorModel.Get(a.prefs)
	e := prefs.WorkstreamOrchestratorEffort.Get(a.prefs)
	if m == "" {
		if dv := a.sessionDefaults(); dv != nil {
			m, e = dv.ModelID, dv.ReasoningEffort
		}
	}
	return m, e
}

// workstreamsDefaultsGroup is Settings → Session defaults' Workstreams group:
// the models new Workstreams start with, kept on this device.
func (a *App) workstreamsDefaultsGroup() {
	k := a.kit
	choices := func() []models.Choice { return a.workstreamModelChoices() }
	orchValue := func() string {
		a.prefsRev()
		return prefs.WorkstreamOrchestratorModel.Get(a.prefs)
	}
	orchEffort := func() string {
		a.prefsRev()
		m := prefs.WorkstreamOrchestratorModel.Get(a.prefs)
		if m == "" {
			return ""
		}
		if e := prefs.WorkstreamOrchestratorEffort.Get(a.prefs); e != "" {
			return e
		}
		return models.DefaultReasoningEffortOf(choices(), m)
	}
	agentValue := func() string {
		a.prefsRev()
		return prefs.WorkstreamAgentModel.Get(a.prefs)
	}
	agentEffort := func() string {
		a.prefsRev()
		m := prefs.WorkstreamAgentModel.Get(a.prefs)
		if m == "" {
			return ""
		}
		if e := prefs.WorkstreamAgentEffort.Get(a.prefs); e != "" {
			return e
		}
		_, oe := a.defaultWorkstreamOrch()
		cs := choices()
		if e := fitEffort(cs, m, oe); e != "" {
			return e
		}
		return models.DefaultReasoningEffortOf(cs, m)
	}
	saveOrch := func(model, effort string) {
		prefs.WorkstreamOrchestratorModel.Set(a.prefs, model)
		prefs.WorkstreamOrchestratorEffort.Set(a.prefs, effort)
		a.syncPrefs()
	}
	saveAgent := func(model, effort string) {
		prefs.WorkstreamAgentModel.Set(a.prefs, model)
		prefs.WorkstreamAgentEffort.Set(a.prefs, effort)
		a.syncPrefs()
	}
	k.SettingGroup(L("Workstreams"), L("Kept on this device. A new Workstream starts with these models; you can change them for that Workstream when you start it."), func() {
		k.SettingRow(L("Default orchestrator model"), L("Plans the Workstream and coordinates its agents. Unset follows the Session default model."), func() {
			settingsview.ModelEffortField(k, a.prefs, L("Default orchestrator model"),
				func() string { return L("Use session default") },
				nil, a.settings.wsOrchOpen, &a.settings.wsOrchPicker,
				choices, orchValue, orchEffort,
				func(next string) {
					if next == "" {
						saveOrch("", "")
						return
					}
					cs := choices()
					e := fitEffort(cs, next, prefs.WorkstreamOrchestratorEffort.Get(a.prefs))
					if e == "" {
						e = models.DefaultReasoningEffortOf(cs, next)
					}
					saveOrch(next, e)
				},
				func(next string) {
					m := prefs.WorkstreamOrchestratorModel.Get(a.prefs)
					if m == "" {
						return
					}
					saveOrch(m, next)
				},
			)
		}, nil)
		k.SettingRow(L("Default agent model"), L("Agents start with this model. Unset inherits the orchestrator's model."), func() {
			settingsview.ModelEffortField(k, a.prefs, L("Default agent model"),
				func() string {
					m, e := a.defaultWorkstreamOrch()
					return inheritLabel(choices(), m, e)
				},
				nil, a.settings.wsAgentOpen, &a.settings.wsAgentPicker,
				choices, agentValue, agentEffort,
				func(next string) {
					if next == "" {
						saveAgent("", "")
						return
					}
					cs := choices()
					e := fitEffort(cs, next, prefs.WorkstreamAgentEffort.Get(a.prefs))
					if e == "" {
						e = models.DefaultReasoningEffortOf(cs, next)
					}
					saveAgent(next, e)
				},
				func(next string) {
					m := prefs.WorkstreamAgentModel.Get(a.prefs)
					if m == "" {
						return
					}
					saveAgent(m, next)
				},
			)
		}, nil)
	})
}

// customSoundRow is the chosen file under a Sound row set to Custom.
func (a *App) customSoundRow(custom func() string, pick func()) func() {
	return func() {
		k, t := a.kit, a.kit.T
		ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Center)).Children(func() {
			kit.TextOf(k, func() string { return L("Custom file: %s", filepath.Base(custom())) }, 13, 19.5).
				Tooltip(custom).
				Style(s.TextColor(t.MutedForeground), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			k.SmallButton(kit.Outline, L("Choose…"), "").OnClick(pick)
		})
	}
}

// alertPrefs are the sound and notification settings, as the web
// Client's AlertPreferences keep them under droi.alerts.
type alertPrefs struct {
	CompletionSound          string  `json:"completionSound"`
	AwaitingInputSound       string  `json:"awaitingInputSound"`
	CustomCompletionSound    *string `json:"customCompletionSound"`
	CustomAwaitingInputSound *string `json:"customAwaitingInputSound"`
	FocusMode                string  `json:"focusMode"`
	NotifyOnComplete         bool    `json:"notifyOnComplete"`
	NotifyOnWaitingForInput  bool    `json:"notifyOnWaitingForInput"`
}

var soundChoices = []string{"off", "bell", "fx-ok01", "fx-ack01", "custom"}

// soundFileExtensions are the audio files a custom sound may be.
var soundFileExtensions = []string{"wav", "mp3", "m4a", "aac", "ogg", "flac", "aif", "aiff"}

var soundLabels = map[string]string{"off": l10n.N("Off"), "bell": l10n.N("Bell"), "fx-ok01": l10n.N("Soft chime"), "fx-ack01": l10n.N("Acknowledge tone"), "custom": l10n.N("Custom…")}

func (a *App) alertPrefs() alertPrefs {
	p := alertPrefs{CompletionSound: "fx-ok01", AwaitingInputSound: "fx-ack01", FocusMode: "always", NotifyOnComplete: true, NotifyOnWaitingForInput: true}
	if raw := prefs.Alerts.Get(a.prefs); raw != "" {
		_ = json.Unmarshal([]byte(raw), &p)
	}
	return p
}

func (a *App) setAlertPrefs(p alertPrefs) {
	b, _ := json.Marshal(p)
	prefs.Alerts.Set(a.prefs, string(b))
}

func (a *App) notificationsTab() {
	k := a.kit
	readAlerts := func() alertPrefs {
		a.prefsRev()
		return a.alertPrefs()
	}

	soundRow := func(title, label, desc, def string, isCompletion bool) func() {
		pick := func() {
			go func() {
				paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: L("Choose a sound"), Filters: []mygo.FileFilter{{Name: L("Audio"), Extensions: soundFileExtensions}}})
				if err != nil || len(paths) == 0 {
					return
				}
				a.post(func() {
					p := a.alertPrefs()
					path := paths[0]
					if isCompletion {
						p.CompletionSound, p.CustomCompletionSound = "custom", &path
					} else {
						p.AwaitingInputSound, p.CustomAwaitingInputSound = "custom", &path
					}
					a.setAlertPrefs(p)
				})
			}()
		}
		getVal := func() string {
			p := readAlerts()
			if isCompletion {
				return p.CompletionSound
			}
			return p.AwaitingInputSound
		}
		getCustom := func() string {
			p := readAlerts()
			if isCompletion {
				return derefOr(p.CustomCompletionSound)
			}
			return derefOr(p.CustomAwaitingInputSound)
		}
		return func() {
			opts := make([]kit.Option, len(soundChoices))
			for i, choice := range soundChoices {
				l := l10n.T(soundLabels[choice])
				if choice == def {
					l = L("%s (default)", l)
				}
				opts[i] = kit.Option{Value: choice, Label: l}
			}
			ui.DynamicOn(func() bool {
				return getVal() == "custom" && getCustom() != ""
			}, func(hasCustom bool) {
				var below func()
				if hasCustom {
					below = a.customSoundRow(getCustom, pick)
				}
				k.SettingRow(L("Sound"), desc, func() {
					k.FieldSelectWith(label, getVal, func() []kit.Option { return opts }, nil, func(next string) {
						p := a.alertPrefs()
						custom := derefOr(p.CustomAwaitingInputSound)
						if isCompletion {
							custom = derefOr(p.CustomCompletionSound)
						}
						// "Custom…" needs a file first; without one the old choice stays.
						if next == "custom" && custom == "" {
							pick()
							return
						}
						if isCompletion {
							p.CompletionSound = next
						} else {
							p.AwaitingInputSound = next
						}
						a.setAlertPrefs(p)
					})
					k.SmallButton(kit.Outline, L("Test"), "").
						Label(L("Test %s", strings.ToLower(l10n.T(title)))).
						OnClick(func() {
							if a.cfg.PlaySound == nil {
								return
							}
							ev := alerts.AwaitingInput
							if isCompletion {
								ev = alerts.Completion
							}
							a.cfg.PlaySound(soundFor(a.alertPrefs(), ev))
						})
				}, below)
			})
		}
	}

	notifyRow := func(label, desc string, get func(alertPrefs) bool, set func(*alertPrefs, bool)) func() {
		return func() {
			k.SettingRow(L("Desktop notification"), desc, func() {
				k.ToggleWith(l10n.T(label),
					func() bool { return get(readAlerts()) },
					nil,
					func() {
						p := a.alertPrefs()
						set(&p, !get(p))
						a.setAlertPrefs(p)
					},
				)
			}, nil)
		}
	}

	k.SettingGroup(L("When Droid finishes"), "",
		soundRow(l10n.N("Completion sound"), l10n.N("Completion sound"), L("Plays when Droid finishes and the Session stops."), "fx-ok01", true),
		notifyRow(l10n.N("Notify when Droid finishes"), L("Notifies you when you are not viewing that Session."),
			func(p alertPrefs) bool { return p.NotifyOnComplete },
			func(p *alertPrefs, v bool) { p.NotifyOnComplete = v },
		),
	)
	k.SettingGroup(L("When Droid needs input"), "",
		soundRow(l10n.N("Needs-input sound"), l10n.N("Needs-input sound"), L("Plays when Droid stops to ask for permission or an answer."), "fx-ack01", false),
		notifyRow(l10n.N("Notify when Droid needs input"), L("Notifies you when a Session waits for permission or an answer."),
			func(p alertPrefs) bool { return p.NotifyOnWaitingForInput },
			func(p *alertPrefs, v bool) { p.NotifyOnWaitingForInput = v },
		),
	)
	k.SettingGroup(L("Sounds"), "", func() {
		opts := []kit.Option{
			{Value: "always", Label: L("Always")},
			{Value: "focused", Label: L("Only when Droi is focused")},
			{Value: "unfocused", Label: L("Only when Droi is in the background")},
		}
		k.SettingRow(L("When to play sounds"), "", func() {
			k.FieldSelectWith(l10n.N("When to play sounds"),
				func() string { return readAlerts().FocusMode },
				func() []kit.Option { return opts },
				nil,
				func(next string) {
					p := a.alertPrefs()
					p.FocusMode = next
					a.setAlertPrefs(p)
				},
			)
		}, nil)
	})
}

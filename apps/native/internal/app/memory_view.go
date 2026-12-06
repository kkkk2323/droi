package app

import (
	"os"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/memory"
	"github.com/kkkk2323/droi/apps/native/internal/memorywork"
	"github.com/kkkk2323/droi/apps/native/pkg/defaults"
	"github.com/kkkk2323/droi/apps/native/pkg/host"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/models"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// Memory is the Host's side of Memory that Settings → Memory reaches
// (ADR 0031).
type Memory interface {
	Status() (memorywork.Status, error)
	// UpdateNow summarizes the Sessions left for a few minutes and updates
	// the Memory Summary; it returns once done.
	UpdateNow() error
	ResetPrompts() error
	Folder() string
}

// memoryState is what Settings → Memory keeps across mounts.
type memoryState struct {
	statusSig  *ui.Signal[*memorywork.Status]
	errSig     *ui.Signal[string]
	loadingSig *ui.Signal[bool]
	// pending is the Memory switch's requested state while its question is up.
	pendingSig  *ui.Signal[*bool]
	updatingSig *ui.Signal[bool]
	resultSig   *ui.Signal[string]
	resetSig    *ui.Signal[bool]
}

func (m *memoryState) init() {
	if m.statusSig == nil {
		m.statusSig = ui.NewSignalFunc[*memorywork.Status](nil, nil)
	}
	if m.errSig == nil {
		m.errSig = ui.NewSignal("")
	}
	if m.loadingSig == nil {
		m.loadingSig = ui.NewSignal(false)
	}
	if m.pendingSig == nil {
		m.pendingSig = ui.NewSignalFunc[*bool](nil, nil)
	}
	if m.updatingSig == nil {
		m.updatingSig = ui.NewSignal(false)
	}
	if m.resultSig == nil {
		m.resultSig = ui.NewSignal("")
	}
	if m.resetSig == nil {
		m.resetSig = ui.NewSignal(false)
	}
}

// Memory Sessions run in the Host and nothing tells the window, so the
// status is read again now and then, and often while a pass works.
const (
	memoryRefresh     = time.Minute
	memoryBusyRefresh = 2 * time.Second
)

func (a *App) refreshMemory() {
	m := &a.memory
	m.init()
	if a.cfg.Memory == nil || m.loadingSig.Peek() {
		return
	}
	m.loadingSig.Set(true)
	go func() {
		st, err := a.cfg.Memory.Status()
		a.post(func() {
			m.loadingSig.Set(false)
			if err != nil {
				m.errSig.Set(err.Error())
				return
			}
			m.errSig.Set("")
			copySt := st
			m.statusSig.Set(&copySt)
		})
	}()
}

// localTime is an ISO time as the user reads it.
func localTime(iso string) string {
	t, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		return iso
	}
	return t.Local().Format("1/2/2006 15:04")
}

// formatKB is a size in bytes to a tenth of a kilobyte: "6.2 KB".
func formatKB(n int) string {
	return strings.TrimSuffix(strconv.FormatFloat(float64(n)/1000, 'f', 1, 64), ".0") + " KB"
}

// memoryTab is Settings → Memory: the switch, the models, Memory's status
// and its Memory Sessions.
func (a *App) memoryTab() {
	m := &a.memory
	m.init()
	if a.cfg.Memory != nil {
		c := ui.Current()
		c.Post(func() { a.refreshMemory() })
		ui.Effect(func() {
			st := m.statusSig.Get()
			_ = m.errSig.Get()
			every := memoryRefresh
			if st != nil && st.Working {
				every = memoryBusyRefresh
			}
			cancel := c.After(every, func() { a.refreshMemory() })
			ui.OnCleanup(cancel)
		})
	}
	a.kit.SettingGroup("", "",
		func() { a.memorySwitchRow() },
		func() {
			a.memoryModelRow(
				L("Session summary model"),
				L("Writes a summary of each Session once it has been left for a while. A fast, low-cost model is enough."),
				"model:memory",
				func(st host.Settings) string { return st.MemoryModelOrDefault() },
				func(st *host.Settings, next string) { st.MemoryModel = host.OptString(next) },
			)
		},
		func() {
			a.memoryModelRow(
				L("Memory Summary model"),
				L("Folds the Session summaries and your Memory Notes into the Memory Summary every new Session starts with."),
				"model:memory-summary",
				func(st host.Settings) string { return st.MemorySummaryModelOrDefault() },
				func(st *host.Settings, next string) { st.MemorySummaryModel = host.OptString(next) },
			)
		},
	)
	if a.cfg.Memory != nil {
		a.memorySection()
		a.memorySessionsSection()
	}
}

func (a *App) memorySwitchRow() {
	k, t := a.kit, a.kit.T
	m := &a.memory
	enabledFn := func() bool {
		_ = a.hostRev()
		return a.cfg.Host.Settings.Get().MemoryEnabled
	}
	ui.DynamicOn(enabledFn, func(on bool) {
		desc := L("Off: Droid starts every Session with no recollection of earlier ones. Turn it on to let it remember preferences, conventions and past work on this computer.")
		if on {
			desc = L("On: Droi summarizes each Session once it has been left for a while and keeps a short Memory Summary that every new Session starts with. Only Droi’s Daemon has it; the droid CLI is untouched.")
		}
		k.SettingRowWith(func() {
			ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Center)).Children(func() {
				k.Text(L("Memory"), 14, 20).Role(ui.RoleHeading).Style(s.FontWeight(s.Medium))
				ui.Box().Style(s.PaddingX(k.Px(6)), s.Radius(k.Px(999)), theme.Border(t.Border)).Children(func() {
					k.Text(L("Beta"), 11, 16).Style(s.TextColor(t.MutedForeground))
				})
			})
		}, desc, func() {
			// The switch keeps showing the setting until the restart is confirmed.
			k.ToggleWith(L("Memory"), enabledFn, nil, func() {
				if m.pendingSig.Peek() != nil {
					m.pendingSig.Set(nil)
					return
				}
				next := !on
				m.pendingSig.Set(&next)
			})
		}, func() {
			ui.Show(func() bool { return m.pendingSig.Get() != nil }, func() {
				ui.Dynamic(func() {
					p := m.pendingSig.Get()
					if p == nil {
						return
					}
					next := *p
					label := L("Turn Memory off")
					question := L("Turn Memory off? This restarts the Daemon and stops working Sessions.")
					if next {
						label = L("Turn Memory on")
						question = L("Turn Memory on? This restarts the Daemon and stops working Sessions.")
					}
					ui.Row().Role(ui.RoleGroup).Label(label).Style(s.Wrap(true), s.Align(s.Center), s.Gap(k.Px(8))).Children(func() {
						k.Text(question, 13, 20).Style(
							s.TextColor(t.MutedForeground), s.Grow(1), s.Basis(0), s.MinWidth(k.Px(192)),
						)
						k.SmallButton(kit.Primary, L("Restart Daemon"), "").OnClick(func() {
							m.pendingSig.Set(nil)
							a.hostUpdate(true, func(st *host.Settings) { st.MemoryEnabled = next })
							a.refreshMemory()
						})
						k.SmallButton(kit.Ghost, L("Cancel"), "").OnClick(func() {
							m.pendingSig.Set(nil)
						})
					})
				})
			})
		})
	})
}

// memoryModelRow picks the model of one kind of Memory Session; it is read
// at each one, so the Daemon needs no restart.
func (a *App) memoryModelRow(label, desc, flag string, get func(host.Settings) string, set func(*host.Settings, string)) {
	a.kit.SettingRow(label, desc, func() {
		choices := func() []models.Choice {
			if dv := a.sessionDefaults(); dv != nil {
				return defaults.PickableModels(dv.Models, false)
			}
			return defaults.PickableModels(nil, false)
		}
		value := func() string {
			_ = a.hostRev()
			return get(a.cfg.Host.Settings.Get())
		}
		a.modelField(label, nil, a.settings.Flag(flag), a.settings.Picker(), choices, value, func(next string) {
			a.hostUpdate(false, func(st *host.Settings) { set(st, next) })
		})
	}, nil)
}

func (a *App) memorySection() {
	k, t := a.kit, a.kit.T
	m := &a.memory
	ui.Dynamic(func() {
		st, err := m.statusSig.Get(), m.errSig.Get()
		var rows []func()
		switch {
		case err != "":
			rows = append(rows, func() {
				k.SettingRow(L("Memory did not load"), "", nil, func() {
					k.Text(err, 13, 20).Role(ui.RoleStatus).Style(s.TextColor(t.DestructiveForeground))
				})
			})
		case st == nil:
			rows = append(rows, func() { k.SettingRow(L("Loading Memory…"), "", nil, nil) })
		default:
			cur := st
			rows = append(rows, func() {
				desc := L("Not written yet. Droi writes it from Sessions once they have been left for a while; Update now takes the ones left for ten minutes.")
				if cur.SummaryBytes > 0 {
					desc = L("%s of %s · updated %s", formatKB(cur.SummaryBytes), formatKB(memory.SummaryMaxBytes), localTime(cur.SummaryUpdatedAt))
				}
				busyFn := func() bool { return m.updatingSig.Get() || cur.Working }
				k.SettingRow(L("Memory Summary"), desc, func() {
					ui.DynamicOn(busyFn, func(busy bool) {
						label := L("Update now")
						if busy {
							label = L("Updating…")
						}
						k.SmallButton(kit.Outline, label, "").Label(L("Update Memory now")).Disabled(busy).OnClick(a.updateMemory)
					})
				}, func() {
					ui.Show(func() bool { return cur.LastError != "" && !busyFn() }, func() {
						k.Text(L("The last update failed (%s): %s Droi tries again within the hour.", localTime(cur.LastErrorAt), cur.LastError), 13, 20).
							Role(ui.RoleStatus).Style(s.TextColor(t.Attention))
					})
					ui.Show(func() bool { return m.resultSig.Get() != "" }, func() {
						kit.TextOf(k, m.resultSig, 12, 16).Role(ui.RoleStatus).Style(s.TextColor(t.MutedForeground), s.MarginTop(k.Px(4)))
					})
				})
			}, func() {
				k.SettingRow(L("Sessions"), L("%s · %s waiting · %s",
					countL(cur.Summaries, l10n.N("%d Session summary"), l10n.N("%d Session summaries")),
					countL(cur.Waiting, l10n.N("%d Session"), l10n.N("%d Sessions")),
					countL(cur.Notes, l10n.N("%d Memory Note"), l10n.N("%d Memory Notes"))), nil, nil)
			})
		}
		rows = append(rows, func() {
			k.SettingRow(L("Files and prompts"), L("The Memory Summary, the Session summaries and your Memory Notes as Markdown files, and the prompts Droi writes them with."), func() {
				ui.Row().Style(s.Wrap(true), s.Gap(k.Px(8)), s.Align(s.Center)).Children(func() {
					k.SmallButton(kit.Outline, L("Open memory folder"), "folder-open").OnClick(func() {
						if a.cfg.OpenPath == nil {
							return
						}
						dir := a.cfg.Memory.Folder()
						go func() { _ = os.MkdirAll(dir, 0o755); _ = a.cfg.OpenPath(dir) }()
					})
					k.SmallButton(kit.Ghost, L("Reset prompts to default"), "rotate-ccw").OnClick(func() {
						if e := a.cfg.Memory.ResetPrompts(); e == nil {
							m.resetSig.Set(true)
						} else {
							a.setSettingsErr(e.Error())
						}
					})
				})
			}, func() {
				ui.Show(m.resetSig, func() {
					k.Text(L("The prompts are back to Droi’s."), 12, 16).Role(ui.RoleStatus).Style(s.TextColor(t.MutedForeground))
				})
			})
		})
		k.SettingGroup(L("Memory on this computer"), "", rows...)
	})
}

func (a *App) updateMemory() {
	m := &a.memory
	m.init()
	m.updatingSig.Set(true)
	m.resultSig.Set("")
	go func() {
		err := a.cfg.Memory.UpdateNow()
		a.post(func() {
			m.updatingSig.Set(false)
			if err != nil {
				m.resultSig.Set(err.Error())
			} else {
				m.resultSig.Set(L("Memory is up to date."))
			}
			a.refreshMemory()
		})
	}()
}

// shownMemorySessions is how many Memory Sessions Settings lists.
const shownMemorySessions = 12

// memorySessionsSection lists the latest Memory Sessions; each opens like
// any Session, though no session list shows it.
func (a *App) memorySessionsSection() {
	k, t := a.kit, a.kit.T
	m := &a.memory
	ui.Dynamic(func() {
		st := m.statusSig.Get()
		if st == nil {
			return
		}
		var rows []func()
		if len(st.Runs) == 0 {
			rows = append(rows, func() { k.SettingRow(L("No Memory Sessions yet"), "", nil, nil) })
		}
		for _, run := range st.Runs[:min(len(st.Runs), shownMemorySessions)] {
			r := run
			rows = append(rows, func() {
				desc := r.Model + " · " + localTime(r.StartedAt)
				ui.Column().Key("memory-session:" + r.SessionID + r.StartedAt).Role(ui.RoleListItem).Label(r.Title).Children(func() {
					k.SettingRow(r.Title, desc, func() {
						k.SmallButton(kit.Ghost, L("Open"), "").Label(L("Open %s", r.Title)).Disabled(r.SessionID == "").OnClick(func() {
							a.Go(Route{Name: "session", SessionID: r.SessionID})
						})
					}, func() {
						if r.Error != "" {
							k.Text(L("Failed: %s", r.Error), 13, 20).Style(s.TextColor(t.Attention), s.MarginTop(-k.Px(10)))
						}
					})
				})
			})
		}
		k.SettingGroup(L("Memory Sessions"), L("Droi’s own Sessions, which summarize your Sessions and update the Memory Summary. No session list shows them."), rows...)
	})
}

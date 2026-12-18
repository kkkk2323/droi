package app

import (
	"slices"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	droid "github.com/kkkk2323/droid-sdk-go"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/internal/mcp"
	"github.com/kkkk2323/droi/apps/native/internal/skills"
	"github.com/kkkk2323/droi/apps/native/pkg/brand"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// toolsState is the Skills and MCP servers dialog of one Session: what the
// Daemon listed and what the dialog is showing. Zero value is ready to use.
type toolsState struct {
	openSig *ui.Signal[bool]
	tabSig  *ui.Signal[string]
	// viewSig is the MCP tab's page: "" for the list, "catalogue" or "form".
	viewSig    *ui.Signal[string]
	fromSig    *ui.Signal[*protocol.MCPRegistryServer]
	formName   *ui.Signal[string]
	formType   *ui.Signal[string]
	formCmd    *ui.Signal[string]
	formArgs   *ui.Signal[string]
	formURL    *ui.Signal[string]
	formHdrs   *ui.Signal[string]
	problemSig *ui.Signal[string]
	querySig   *ui.Signal[string]
	removeSig  *ui.Signal[string] // the server whose removal waits for a second click

	revSig   *ui.Signal[uint64] // bumped when background fetch/action updates data
	staleSig *ui.Signal[uint64] // bumped by toolsStale() to trigger re-fetch

	// Guarded by mu: filled by goroutines.
	mu               sync.Mutex
	loadedAt         time.Time
	loaded           bool
	skills           []protocol.SkillInfo
	projectAvailable bool
	skillsErr        string
	servers          []protocol.MCPServerStatusInfo
	summary          protocol.MCPStatusSummary
	serversErr       string
	mcpTools         []protocol.MCPToolInfo
	registry         []protocol.MCPRegistryServer
	registryState    int // 0 not asked, 1 loading, 2 loaded, 3 failed
	busy             string
	actErr           string
}

func (ts *toolsState) init() {
	if ts.openSig == nil {
		ts.openSig = ui.NewSignal(false)
	}
	if ts.tabSig == nil {
		ts.tabSig = ui.NewSignal("skills")
	}
	if ts.viewSig == nil {
		ts.viewSig = ui.NewSignal("")
	}
	if ts.fromSig == nil {
		ts.fromSig = ui.NewSignalFunc[*protocol.MCPRegistryServer](nil, nil)
	}
	if ts.formName == nil {
		ts.formName = ui.NewSignal("")
	}
	if ts.formType == nil {
		ts.formType = ui.NewSignal(string(mcp.EmptyServerForm.Type))
	}
	if ts.formCmd == nil {
		ts.formCmd = ui.NewSignal("")
	}
	if ts.formArgs == nil {
		ts.formArgs = ui.NewSignal("")
	}
	if ts.formURL == nil {
		ts.formURL = ui.NewSignal("")
	}
	if ts.formHdrs == nil {
		ts.formHdrs = ui.NewSignal("")
	}
	if ts.problemSig == nil {
		ts.problemSig = ui.NewSignal("")
	}
	if ts.querySig == nil {
		ts.querySig = ui.NewSignal("")
	}
	if ts.removeSig == nil {
		ts.removeSig = ui.NewSignal("")
	}
	if ts.revSig == nil {
		ts.revSig = ui.NewSignal[uint64](0)
	}
	if ts.staleSig == nil {
		ts.staleSig = ui.NewSignal[uint64](0)
	}
}

func (ts *toolsState) setForm(f mcp.ServerForm) {
	ts.init()
	ts.formName.Set(f.Name)
	ts.formType.Set(string(f.Type))
	ts.formCmd.Set(f.Command)
	ts.formArgs.Set(f.Args)
	ts.formURL.Set(f.URL)
	ts.formHdrs.Set(f.Headers)
}

func (ts *toolsState) currentForm() mcp.ServerForm {
	ts.init()
	return mcp.ServerForm{
		Name:    ts.formName.Peek(),
		Type:    protocol.MCPServerType(ts.formType.Peek()),
		Command: ts.formCmd.Peek(),
		Args:    ts.formArgs.Peek(),
		URL:     ts.formURL.Peek(),
		Headers: ts.formHdrs.Peek(),
	}
}

func (ts *toolsState) bump() {
	ts.init()
	ts.revSig.Update(func(n uint64) uint64 { return n + 1 })
}

// toolsStale triggers a fresh list of skills and servers, as an MCP
// notification or a switch changed them. Main thread only.
func (v *sessionView) toolsStale() {
	ts := &v.tools
	ts.init()
	ts.mu.Lock()
	ts.loadedAt = time.Time{}
	ts.mu.Unlock()
	ts.staleSig.Update(func(n uint64) uint64 { return n + 1 })
}

// skillsShown are the skills without their bodies and resources, which the
// Daemon sends whole and the window never shows: tens of skills hold MBs.
func skillsShown(list []protocol.SkillInfo) []protocol.SkillInfo {
	out := make([]protocol.SkillInfo, len(list))
	for i, sk := range list {
		sk.Content, sk.Resources = "", nil
		out[i] = sk
	}
	return out
}

// skillsOf are the skills Session id's menus show, of what the Daemon
// listed: the Workstream skills only where an orchestrator works. The Daemon
// offers them to every Session, since the Runtime Overlay is one for all.
func (a *App) skillsOf(id string, list []protocol.SkillInfo) []protocol.SkillInfo {
	out := skillsShown(list)
	if _, role, _ := a.sessionWorkstream(id); role == sessions.WorkstreamOrchestrator {
		return out
	}
	if a.workstreams.isOrchestrator(id) {
		return out
	}
	return slices.DeleteFunc(out, func(sk protocol.SkillInfo) bool { return slices.Contains(sessions.WorkstreamSkills, sk.Name) })
}

// loadTools lists the Session's skills, servers and tools when the last
// list is older than 30 seconds: the droid CLI or the Factory App may have
// switched one meanwhile.
func (v *sessionView) loadTools() {
	ts := &v.tools
	ts.mu.Lock()
	if v.a.ctl == nil || time.Since(ts.loadedAt) < 30*time.Second {
		ts.mu.Unlock()
		return
	}
	ts.loadedAt = time.Now()
	ts.mu.Unlock()
	go func() {
		defer v.a.post(ts.bump)
		cl, err := v.a.ctl.Client()
		if err != nil {
			ts.mu.Lock()
			ts.skillsErr, ts.serversErr, ts.loaded = err.Error(), err.Error(), true
			ts.loadedAt = time.Time{}
			ts.mu.Unlock()
			return
		}
		sk, err1 := cl.ListSkills(v.a.ctx, protocol.ListSkillsParams{SessionID: v.id})
		sv, err2 := cl.ListMCPServers(v.a.ctx, protocol.ListMCPServersParams{SessionID: v.id})
		tl, err3 := cl.ListMCPTools(v.a.ctx, protocol.ListMCPToolsParams{SessionID: v.id})
		ts.mu.Lock()
		defer ts.mu.Unlock()
		ts.loaded = true
		ts.skillsErr, ts.serversErr = "", ""
		if err1 != nil {
			ts.skillsErr = err1.Error()
		} else {
			ts.skills = v.a.skillsOf(v.id, sk.Skills)
			ts.projectAvailable = sk.ProjectAvailable != nil && *sk.ProjectAvailable
		}
		if err2 != nil {
			ts.serversErr = err2.Error()
		} else {
			ts.servers, ts.summary = sv.Servers, sv.Summary
		}
		if err3 == nil {
			ts.mcpTools = tl.Tools
		}
	}()
}

// toolsAct runs one change through the Daemon for name (a skill or a
// server), then lists everything again. It reports whether it went through.
func (v *sessionView) toolsAct(name string, run func() error, done func(ok bool)) {
	ts := &v.tools
	ts.init()
	ts.mu.Lock()
	ts.busy, ts.actErr = name, ""
	ts.mu.Unlock()
	ts.bump()
	go func() {
		err := run()
		ts.mu.Lock()
		ts.busy = ""
		if err != nil {
			ts.actErr = err.Error()
		}
		ts.loadedAt = time.Time{}
		ts.mu.Unlock()
		v.a.post(func() {
			ts.bump()
			v.toolsStale()
			v.slashStale()
			if done != nil {
				done(err == nil)
			}
		})
	}()
}

var mcpDot = map[string]func(k *kit.Kit) s.Color{
	"connected":    func(k *kit.Kit) s.Color { return k.T.Success },
	"connecting":   func(k *kit.Kit) s.Color { return k.T.Attention },
	"failed":       func(k *kit.Kit) s.Color { return k.T.DestructiveForeground },
	"disconnected": func(k *kit.Kit) s.Color { return k.T.MutedForeground.Alpha(0.4) },
	"disabled":     func(k *kit.Kit) s.Color { return k.T.MutedForeground.Alpha(0.4) },
}

// toolsButton is the footer's count of skills and MCP servers, which opens
// their dialog; hovering lists the servers. They are read only while the
// Session is loaded: a read would load again one the Daemon cleaned up.
func (v *sessionView) toolsButton(loaded func() bool) {
	k, t := v.a.kit, v.a.kit.T
	ts := &v.tools
	ts.init()

	tick := kit.Clock(30 * time.Second)
	type loadTrigger struct {
		loaded bool
		stale  uint64
		tick   time.Time
	}
	ui.Watch(func() loadTrigger {
		return loadTrigger{
			loaded: loaded(),
			stale:  ts.staleSig.Get(),
			tick:   tick.Get(),
		}
	}, func(tr, _ loadTrigger) {
		if tr.loaded {
			v.loadTools()
		}
	})

	type toolsSummary struct {
		dot         s.Color
		tooltip     string
		skillsLabel string
		mcpLabel    string
	}
	summaryMemo := ui.NewMemo(func() toolsSummary {
		_ = ts.revSig.Get()
		ts.mu.Lock()
		skillList, servers := ts.skills, mcp.SortServers(ts.servers)
		ts.mu.Unlock()

		off := 0
		for _, sk := range skillList {
			if sk.Enabled != nil && !*sk.Enabled {
				off++
			}
		}
		has := map[string]bool{}
		for _, sv := range servers {
			has[string(sv.Status)] = true
		}
		dot := t.MutedForeground.Alpha(0.4)
		switch {
		case has["failed"]:
			dot = t.DestructiveForeground
		case has["connected"]:
			dot = t.Success
		case has["connecting"]:
			dot = t.Attention
		}
		var summary []string
		if len(skillList) == 0 {
			summary = append(summary, L("No skills"))
		} else if off > 0 {
			summary = append(summary, L("%d skills, %d disabled", len(skillList), off))
		} else {
			summary = append(summary, L("%d skills", len(skillList)))
		}
		if len(servers) == 0 {
			summary = append(summary, L("No MCP servers"))
		} else {
			lines := make([]string, len(servers))
			for i, sv := range servers {
				lines[i] = sv.Name + " · " + l10n.T(trimOr(mcp.StatusLabels[string(sv.Status)], string(sv.Status)))
			}
			summary = append(summary, strings.Join(lines, "\n"))
		}

		skillsLabel := L("Skills")
		if len(skillList) > 0 {
			skillsLabel += " "
			if off > 0 {
				skillsLabel += itoa(len(skillList)-off) + "/"
			}
			skillsLabel += itoa(len(skillList))
		}
		mcpLabel := "MCP"
		if len(servers) > 0 {
			mcpLabel += " " + itoa(len(servers))
		}
		return toolsSummary{
			dot:         dot,
			tooltip:     strings.Join(summary, "\n\n"),
			skillsLabel: skillsLabel,
			mcpLabel:    mcpLabel,
		}
	})

	b := ui.ButtonBase().
		Label(L("Skills and MCP servers")).
		Tooltip(func() string { return summaryMemo.Get().tooltip }).
		Expanded(ts.openSig).
		OnClick(func() {
			ts.openSig.Set(true)
			ts.viewSig.Set("")
			ts.removeSig.Set("")
			if ts.tabSig.Peek() == "" {
				ts.tabSig.Set("skills")
			}
			v.toolsStale()
		}).
		Style(
			s.Height(k.Px(28)), s.NoShrink(true),
			s.Gap(k.Px(6)), s.PaddingX(k.Px(8)), s.Radius(k.Px(6)),
			s.Cursor(s.CursorPointer),
			s.TextColor(t.Foreground.Alpha(0.75)),
			s.Hover(s.Background(t.Muted), s.TextColor(t.Foreground)),
			s.When(ts.openSig, s.Background(t.Muted), s.TextColor(t.Foreground)),
		)
	b.Children(func() {
		k.Icon("wrench", 14, s.Color{})
		ui.Show(func() bool { return v.a.composerCompact(v) }, func() {
			kit.Dot(k.Px(6), s.Transparent).Style(s.Background(func() s.Color { return summaryMemo.Get().dot }))
		}, func() {
			kit.TextOf(k, func() string { return summaryMemo.Get().skillsLabel }, 13, 19.5).Style(s.SingleLine(true))
			k.Text("·", 13, 19.5).Style(s.TextColor(t.Foreground.Alpha(0.3)))
			kit.Dot(k.Px(6), s.Transparent).Style(s.Background(func() s.Color { return summaryMemo.Get().dot }))
			kit.TextOf(k, func() string { return summaryMemo.Get().mcpLabel }, 13, 19.5).Style(s.SingleLine(true))
		})
	})
	v.toolsDialog()
}

func (v *sessionView) toolsDialog() {
	k, t := v.a.kit, v.a.kit.T
	ts := &v.tools
	sizeR := ui.Current().Size()

	k.Dialog(ts.openSig, L("Skills and MCP servers"), func(panel ui.Element) {
		panel.Style(
			s.Padding(0),
			s.Width(func() s.Length { return s.Px(min(k.Px(640), sizeR.Get().Width-k.Px(32))) }),
			s.Overflow(s.Clip),
			s.Shadow(s.BoxShadow{Y: k.Px(20), Blur: k.Px(25), Spread: -k.Px(5), Color: t.Shadow}),
		)
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			ui.Row().Style(
				s.Gap(k.Px(4)), s.Padding(k.Px(8), k.Px(12)),
				s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border),
			).Children(func() {
				ui.Row().Role(ui.RoleTabList).Label(L("Skills and MCP servers")).Style(s.Gap(k.Px(2))).Children(func() {
					for _, tab := range [][2]string{{"skills", L("Skills")}, {"mcp", L("MCP servers")}} {
						id, label := tab[0], tab[1]
						selected := func() bool { return ts.tabSig.Get() == id }
						ui.ButtonBase().Role(ui.RoleTab).Label(label).AccessSelected(selected).
							OnClick(func() { ts.tabSig.Set(id) }).
							Style(
								s.Height(k.Px(28)), s.PaddingX(k.Px(10)),
								s.Radius(k.Px(6)), s.Cursor(s.CursorPointer),
								s.TextColor(t.MutedForeground),
								s.Hover(s.Background(t.Accent), s.TextColor(t.Foreground)),
								s.When(selected, s.Background(t.Accent), s.TextColor(t.Foreground)),
							).
							Children(func() { k.Text(label, 13, 19.5) })
					}
				})
				ui.Box().Style(s.Grow(1))
				k.IconButton("x", L("Close"), 24).OnClick(func() { ts.openSig.Set(false) })
			})
			// The dialog takes the height of what it holds, so the panel
			// gets one of its own: the dialog's room under the 45px tab row.
			ui.ScrollView().Role(ui.RoleGroup).Label(L("Tab panel")).Style(
				s.MaxHeight(func() s.Length {
					maxH := min(k.Px(640), sizeR.Get().Height*0.85)
					return s.Px(max(0, maxH-k.Px(45)))
				}),
				s.Width(s.Fill),
			).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(k.Px(12))).Children(func() {
					ui.DynamicOn(ts.tabSig.Get, func(tab string) {
						if tab == "mcp" {
							v.mcpTab()
						} else {
							v.skillsTab()
						}
					})
				})
			})
		})
	})
}

func (v *sessionView) toolBadge(label string) {
	v.toolBadgeOf(func() string { return label })
}

func (v *sessionView) toolBadgeOf(label func() string) {
	k, t := v.a.kit, v.a.kit.T
	ui.Box().Style(s.Padding(k.Px(1), k.Px(6)), s.Radius(k.Px(6)), s.Background(t.Muted)).Children(func() {
		kit.TextOf(k, label, 11, 16.5).Style(s.TextColor(t.MutedForeground), s.SingleLine(true))
	})
}

func (v *sessionView) toolLoading(msg string) {
	k, t := v.a.kit, v.a.kit.T
	ui.Row().Style(s.Gap(k.Px(8)), s.Padding(k.Px(8))).Children(func() {
		k.Spinner(14, t.MutedForeground)
		k.Text(msg, 14, 20).Style(s.TextColor(t.MutedForeground))
	})
}

func (v *sessionView) toolFailure(msg func() string) {
	k, t := v.a.kit, v.a.kit.T
	kit.TextOf(k, msg, 14, 20).Role(ui.RoleStatus).Style(
		s.TextColor(t.DestructiveForeground),
		s.Padding(k.Px(6), k.Px(8)),
		s.Radius(k.Px(6)),
		s.Background(t.Destructive.Alpha(0.1)),
	)
}

func (v *sessionView) toolNote(msg string) {
	k, t := v.a.kit, v.a.kit.T
	k.Text(msg, 14, 20).Style(s.TextColor(t.MutedForeground), s.Padding(k.Px(8)))
}

type skillsSnap struct {
	loaded, project bool
	list            []protocol.SkillInfo
	errMsg          string
	busy, actErr    string
}

// skillsTab is the skills grouped by where they live, each with the switch
// the Daemon allows; personal skills have none.
func (v *sessionView) skillsTab() {
	a := v.a
	k, t := a.kit, a.kit.T
	ts := &v.tools
	snap := ui.NewMemoFunc(func() skillsSnap {
		_ = ts.revSig.Get()
		ts.mu.Lock()
		defer ts.mu.Unlock()
		return skillsSnap{
			loaded:  ts.loaded,
			project: ts.projectAvailable,
			list:    ts.skills,
			errMsg:  ts.skillsErr,
			busy:    ts.busy,
			actErr:  ts.actErr,
		}
	}, nil)

	type skillsState uint8
	const (
		skillsLoading skillsState = iota
		skillsError
		skillsEmpty
		skillsReady
	)
	ui.DynamicOn(func() skillsState {
		st := snap.Get()
		switch {
		case !st.loaded:
			return skillsLoading
		case st.errMsg != "":
			return skillsError
		case len(st.list) == 0:
			return skillsEmpty
		default:
			return skillsReady
		}
	}, func(state skillsState) {
		switch state {
		case skillsLoading:
			v.toolLoading(L("Loading skills…"))
		case skillsError:
			v.toolFailure(func() string { return snap.Get().errMsg })
		case skillsEmpty:
			v.toolNote(L("No skills are installed."))
		case skillsReady:
			groupsMemo := ui.NewMemoFunc(func() []skills.Group {
				return skills.GroupSkills(snap.Get().list)
			}, nil)
			ui.Column().Style(s.Gap(k.Px(16))).Children(func() {
				ui.Show(func() bool { return snap.Get().actErr != "" }, func() {
					v.toolFailure(func() string { return snap.Get().actErr })
				})
				ui.For(groupsMemo, func(g skills.Group) string { return g.Location }, func(g skills.Group) {
					loc := g.Location
					label := l10n.T(trimOr(skills.LocationLabels[loc], loc))
					ui.Column().Key("skills:" + loc).Role(ui.RoleGroup).Label(label).Children(func() {
						k.Text(label, 12, 16).Style(
							s.FontWeight(s.Medium), s.TextColor(t.MutedForeground),
							s.Padding(0, k.Px(8), k.Px(4), k.Px(8)),
						)
						groupSkills := func() []protocol.SkillInfo {
							for _, grp := range groupsMemo.Get() {
								if grp.Location == loc {
									return grp.Skills
								}
							}
							return nil
						}
						ui.Column().Role(ui.RoleList).Style(s.Gap(k.Px(2))).Children(func() {
							ui.For(groupSkills, func(sk protocol.SkillInfo) string {
								return string(sk.Location) + ":" + sk.Name
							}, func(sk protocol.SkillInfo) {
								v.skillRow(sk.Location, sk.Name, snap)
							})
						})
					})
				})
			})
		}
	})
}

func (v *sessionView) skillRow(loc protocol.SkillLocation, name string, snap *ui.Memo[skillsSnap]) {
	a := v.a
	k, t := a.kit, a.kit.T

	skillMemo := ui.NewMemoFunc(func() protocol.SkillInfo {
		for _, sk := range snap.Get().list {
			if sk.Location == loc && sk.Name == name {
				return sk
			}
		}
		return protocol.SkillInfo{Location: loc, Name: name}
	}, nil)

	off := func() bool {
		sk := skillMemo.Get()
		return sk.Enabled != nil && !*sk.Enabled
	}
	issues := func() string { return skills.FrontmatterIssues(skillMemo.Get()) }
	saving := func() bool { return snap.Get().busy == name }

	row := ui.Row().Key(string(loc)+":"+name).Role(ui.RoleListItem).Label(name).Style(
		s.Align(s.Start), s.Gap(k.Px(12)), s.Padding(k.Px(6), k.Px(8)), s.Radius(k.Px(10)),
		s.Opacity(func() float32 {
			if off() {
				return 0.7
			}
			return 1
		}),
	)
	row.Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Row().Style(s.Wrap(true), s.Gap(k.Px(6))).Children(func() {
				k.Text(name, 14, 20).Style(s.FontWeight(s.Medium))
				ui.Show(off, func() {
					v.toolBadgeOf(func() string { return l10n.T(skills.DisabledLabel(skillMemo.Get())) })
				})
				ui.Show(func() bool { return issues() != "" }, func() {
					v.toolBadge(L("Invalid frontmatter"))
				})
				ui.Show(func() bool {
					sk := skillMemo.Get()
					return sk.UserInvocable != nil && !*sk.UserInvocable
				}, func() {
					v.toolBadge(L("Model only"))
				})
				ui.Show(saving, func() {
					k.Spinner(12, t.MutedForeground)
				})
			})
			ui.Show(func() bool { return skillMemo.Get().Description != "" }, func() {
				kit.TextOf(k, func() string { return skillMemo.Get().Description }, 13, 20).Style(
					s.TextColor(t.MutedForeground), s.MaxLines(2), s.MarginTop(k.Px(2)),
				)
			})
			ui.Show(func() bool { return issues() != "" }, func() {
				kit.TextOf(k, issues, 12, 18).Style(
					s.TextColor(t.DestructiveForeground), s.MaxLines(3), s.MarginTop(k.Px(2)),
				)
			})
		})
		if string(loc) == "personal" {
			return
		}
		a.kit.ToggleWith(
			L("%s enabled", name),
			func() bool { return !off() },
			func() bool {
				_, can := skills.SkillSwitch(skillMemo.Get(), snap.Get().project)
				return !can || saving()
			},
			func() {
				sk := skillMemo.Peek()
				sw, can := skills.SkillSwitch(sk, snap.Peek().project)
				if !can {
					return
				}
				isOff := sk.Enabled != nil && !*sk.Enabled
				level := sw.Level
				v.toolsAct(name, func() error {
					cl, err := a.ctl.Client()
					if err != nil {
						return err
					}
					_, err = cl.SetSkillDisabled(a.ctx, protocol.SetSkillDisabledParams{
						SessionID:     v.id,
						SkillName:     name,
						Disabled:      !isOff,
						SettingsLevel: protocol.ConfigItemsParamsLevel(level),
					})
					return err
				}, nil)
			},
		)
	})
}

type mcpSnap struct {
	loaded        bool
	errMsg        string
	servers       []protocol.MCPServerStatusInfo
	summary       protocol.MCPStatusSummary
	mcpTools      []protocol.MCPToolInfo
	registry      []protocol.MCPRegistryServer
	registryState int
	busy, actErr  string
}

// mcpTab is the MCP servers with their switches, or the catalogue, or the
// form adding a server by hand.
func (v *sessionView) mcpTab() {
	ts := &v.tools
	k := v.a.kit
	snap := ui.NewMemoFunc(func() mcpSnap {
		_ = ts.revSig.Get()
		ts.mu.Lock()
		defer ts.mu.Unlock()
		return mcpSnap{
			loaded:        ts.loaded,
			errMsg:        ts.serversErr,
			servers:       mcp.SortServers(ts.servers),
			summary:       ts.summary,
			mcpTools:      ts.mcpTools,
			registry:      ts.registry,
			registryState: ts.registryState,
			busy:          ts.busy,
			actErr:        ts.actErr,
		}
	}, nil)

	taken := func() []string {
		servers := snap.Get().servers
		names := make([]string, len(servers))
		for i, sv := range servers {
			names[i] = sv.Name
		}
		return names
	}

	type mcpPage string
	ui.DynamicOn(func() mcpPage {
		st := snap.Get()
		if !st.loaded {
			return "loading"
		}
		if st.errMsg != "" {
			return "error"
		}
		switch ts.viewSig.Get() {
		case "catalogue":
			return "catalogue"
		case "form":
			return "form"
		default:
			return "list"
		}
	}, func(page mcpPage) {
		switch page {
		case "loading":
			v.toolLoading(L("Loading MCP servers…"))
		case "error":
			v.toolFailure(func() string { return snap.Get().errMsg })
		case "catalogue":
			v.mcpCatalogue(snap, taken)
		case "form":
			v.mcpForm(snap, taken)
		default:
			ui.Column().Style(s.Gap(k.Px(12))).Children(func() {
				ui.Show(func() bool { return snap.Get().summary.ConfigError != nil }, func() {
					v.toolFailure(func() string {
						if ce := snap.Get().summary.ConfigError; ce != nil {
							return ce.Path + ": " + ce.Message
						}
						return ""
					})
				})
				ui.Show(func() bool { return snap.Get().actErr != "" }, func() {
					v.toolFailure(func() string { return snap.Get().actErr })
				})
				ui.Show(func() bool { return len(snap.Get().servers) == 0 }, func() {
					v.toolNote(L("No MCP servers are configured."))
				}, func() {
					ui.Column().Role(ui.RoleList).Label(L("MCP servers")).Style(s.Gap(k.Px(2))).Children(func() {
						ui.For(func() []protocol.MCPServerStatusInfo { return snap.Get().servers }, func(sv protocol.MCPServerStatusInfo) string {
							return sv.Name
						}, func(sv protocol.MCPServerStatusInfo) {
							v.serverRow(sv.Name, snap)
						})
					})
				})
				ui.Row().Style(s.PaddingX(k.Px(8))).Children(func() {
					k.SmallButton(kit.Outline, L("Add server"), "plus").OnClick(func() {
						ts.viewSig.Set("catalogue")
						ts.querySig.Set("")
						v.loadRegistry()
					})
				})
			})
		}
	})
}

func (v *sessionView) loadRegistry() {
	ts := &v.tools
	ts.init()
	ts.mu.Lock()
	if ts.registryState == 1 || ts.registryState == 2 {
		ts.mu.Unlock()
		return
	}
	ts.registryState = 1
	ts.mu.Unlock()
	ts.bump()
	go func() {
		defer v.a.post(ts.bump)
		cl, err := v.a.ctl.Client()
		var res *protocol.ListMCPRegistryResult
		if err == nil {
			res, err = cl.ListMCPRegistry(v.a.ctx, protocol.ListMCPRegistryParams{SessionID: v.id})
		}
		ts.mu.Lock()
		defer ts.mu.Unlock()
		if err != nil {
			ts.registryState = 3
			return
		}
		ts.registry, ts.registryState = res.Servers, 2
	}()
}

type mcpClient = *droid.Client

// mcpCall runs one server change through the Daemon's client.
func (v *sessionView) mcpCall(name string, run func(cl mcpClient) error, done func(ok bool)) {
	v.toolsAct(name, func() error {
		cl, err := v.a.ctl.Client()
		if err != nil {
			return err
		}
		return run(cl)
	}, done)
}

func (v *sessionView) serverRow(name string, snap *ui.Memo[mcpSnap]) {
	a := v.a
	k, t := a.kit, a.kit.T
	ts := &v.tools

	srvMemo := ui.NewMemoFunc(func() protocol.MCPServerStatusInfo {
		for _, sv := range snap.Get().servers {
			if sv.Name == name {
				return sv
			}
		}
		return protocol.MCPServerStatusInfo{Name: name}
	}, nil)
	toolsMemo := ui.NewMemoFunc(func() []protocol.MCPToolInfo {
		var list []protocol.MCPToolInfo
		for _, tool := range snap.Get().mcpTools {
			if tool.ServerName == name {
				list = append(list, tool)
			}
		}
		return list
	}, nil)

	busy := func() bool { return snap.Get().busy == name }
	status := func() string { return string(srvMemo.Get().Status) }
	statusLabel := func() string {
		st := status()
		return l10n.T(trimOr(mcp.StatusLabels[st], st))
	}
	readOnly := func() bool { return mcp.IsReadOnly(srvMemo.Get()) }
	droi := func() bool { return mcp.IsDroiMemory(srvMemo.Get()) }
	on := func() bool { return status() != "disabled" }
	toolCount := func() int {
		sv := srvMemo.Get()
		if sv.ToolCount != nil {
			return int(*sv.ToolCount)
		}
		return len(toolsMemo.Get())
	}

	open := v.Flag("mcp-tools:"+name, false)

	ui.Column().Key("server:"+name).Role(ui.RoleListItem).Label(name).Style(
		s.Padding(k.Px(6), k.Px(8)), s.Radius(k.Px(10)),
	).Children(func() {
		ui.Row().Style(s.Align(s.Start), s.Gap(k.Px(12))).Children(func() {
			ui.DynamicOn(status, func(st string) {
				dot := t.MutedForeground.Alpha(0.4)
				if f := mcpDot[st]; f != nil {
					dot = f(k)
				}
				var d ui.Element
				if st == "connecting" {
					d = kit.PulseDot(k.Px(8), func(w float32) s.Color { return dot.Alpha(0.5 + 0.5*w) })
				} else {
					d = kit.Dot(k.Px(8), dot)
				}
				d.Role(ui.RoleImage).Label(statusLabel).Tooltip(statusLabel).Style(s.MarginTop(k.Px(7)))
			})

			ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Row().Style(s.Wrap(true), s.Gap(k.Px(6))).Children(func() {
					k.Text(name, 14, 20).Style(s.FontWeight(s.Medium))
					v.toolBadgeOf(func() string { return string(srvMemo.Get().ServerType) })
					ui.DynamicOn(func() string { return string(srvMemo.Get().Source) }, func(src string) {
						switch src {
						case "org":
							v.toolBadge(L("Organization"))
						case "project":
							v.toolBadge(L("Project"))
						}
					})
					ui.Show(droi, func() {
						v.toolBadge(brand.Name())
					})
				})

				kit.TextOf(k, func() string {
					sv := srvMemo.Get()
					line := statusLabel()
					if tc := toolCount(); tc > 0 && on() {
						line += " · " + toolCountLabel(tc)
					}
					if sv.Error != "" {
						line += " · " + sv.Error
					}
					return line
				}, 13, 20).Style(s.TextColor(t.MutedForeground), s.MarginTop(k.Px(2)))

				ui.Show(droi, func() {
					k.Text(L("Droi’s Memory. Turn it on or off on the computer in Settings → Memory."), 13, 20).Style(s.TextColor(t.MutedForeground))
				})
				ui.Show(func() bool { return srvMemo.Get().PendingAuthURL != "" }, func() {
					v.signInNotice(name, srvMemo)
				})

				small := func(variant kit.Variant, label string, onClick func()) {
					color := t.Foreground
					if variant == kit.Destructive {
						color = t.Destructive
					}
					k.Button(variant, 24, false, label).
						Disabled(busy).
						OnClick(onClick).
						Style(s.PaddingX(k.Px(8))).
						Children(func() {
							k.Text(label, 12, 16).Style(s.FontWeight(s.Medium), s.TextColor(color))
						})
				}

				ui.Row().Style(s.Wrap(true), s.Gap(k.Px(4)), s.MarginTop(k.Px(4))).Children(func() {
					ui.Show(func() bool { return on() && toolCount() > 0 }, func() {
						countText := func() string { return toolCountLabel(toolCount()) }
						k.Button(kit.Ghost, 24, false, "").
							Label(countText).
							Expanded(open).
							OnClick(func() { open.Set(!open.Peek()) }).
							Style(s.PaddingX(k.Px(8)), s.Gap(k.Px(4))).
							Children(func() {
								k.Icon("chevron-right", 12, t.MutedForeground).Style(s.Rotate(func() float32 {
									if open.Get() {
										return 90
									}
									return 0
								}))
								kit.TextOf(k, countText, 12, 16).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground))
							})
					})

					ui.Show(func() bool {
						sv := srvMemo.Get()
						return !readOnly() && on() && mcp.NeedsSignIn(sv) && sv.PendingAuthURL == ""
					}, func() {
						small(kit.Outline, L("Sign in"), func() {
							v.mcpCall(name, func(cl mcpClient) error {
								_, err := cl.AuthenticateMCPServer(a.ctx, protocol.AuthenticateMCPServerParams{SessionID: v.id, ServerName: name})
								return err
							}, nil)
						})
					})

					ui.Show(func() bool {
						sv := srvMemo.Get()
						return !readOnly() && sv.HasAuthTokens != nil && *sv.HasAuthTokens
					}, func() {
						small(kit.Ghost, L("Sign out"), func() {
							v.mcpCall(name, func(cl mcpClient) error {
								_, err := cl.ClearMCPAuth(a.ctx, protocol.ClearMCPAuthParams{SessionID: v.id, ServerName: name})
								return err
							}, nil)
						})
					})

					ui.Show(func() bool { return mcp.CanRemove(srvMemo.Get()) }, func() {
						ui.Show(func() bool { return ts.removeSig.Get() == name }, func() {
							small(kit.Destructive, L("Remove %s", name), func() {
								ts.removeSig.Set("")
								v.mcpCall(name, func(cl mcpClient) error {
									_, err := cl.RemoveMCPServer(a.ctx, protocol.RemoveMCPServerParams{SessionID: v.id, ServerName: name, SettingsLevel: "user"})
									return err
								}, nil)
							})
							small(kit.Ghost, L("Keep"), func() {
								ts.removeSig.Set("")
							})
						}, func() {
							small(kit.Ghost, L("Remove"), func() {
								ts.removeSig.Set(name)
							})
						})
					})
				})

				ui.Show(func() bool { return on() && toolCount() > 0 && open.Get() }, func() {
					v.toolList(name, toolsMemo, readOnly)
				})
			})

			ui.Show(func() bool { return !droi() }, func() {
				a.kit.ToggleWith(
					L("%s enabled", name),
					on,
					func() bool { return readOnly() || busy() },
					func() {
						if ui.Untrack(readOnly) {
							return
						}
						enabled := !ui.Untrack(on)
						v.mcpCall(name, func(cl mcpClient) error {
							_, err := cl.ToggleMCPServer(a.ctx, protocol.ToggleMCPServerParams{
								SessionID:     v.id,
								ServerName:    name,
								Enabled:       enabled,
								SettingsLevel: "user",
							})
							return err
						}, nil)
					},
				)
			})
		})
	})
}

func (v *sessionView) toolList(serverName string, toolsMemo *ui.Memo[[]protocol.MCPToolInfo], readOnly func() bool) {
	a := v.a
	k, t := a.kit, a.kit.T
	ui.Show(func() bool { return len(toolsMemo.Get()) == 0 }, func() {
		v.toolLoading(L("Loading tools…"))
	}, func() {
		ui.Column().Role(ui.RoleList).Label(L("%s tools", serverName)).Style(
			s.Gap(k.Px(2)), s.Padding(k.Px(4), 0, 0, k.Px(4)),
		).Children(func() {
			ui.For(toolsMemo, func(tool protocol.MCPToolInfo) string { return tool.Name }, func(tool protocol.MCPToolInfo) {
				toolName := tool.Name
				toolMemo := ui.NewMemoFunc(func() protocol.MCPToolInfo {
					for _, tl := range toolsMemo.Get() {
						if tl.Name == toolName {
							return tl
						}
					}
					return protocol.MCPToolInfo{ServerName: serverName, Name: toolName}
				}, nil)
				ui.Row().Key("tool:"+toolName).Style(s.Gap(k.Px(12)), s.PaddingY(k.Px(2))).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						k.Text(toolName, 12, 16).Style(s.Font(k.Mono))
						ui.Show(func() bool { return toolMemo.Get().Description != "" }, func() {
							kit.TextOf(k, func() string { return toolMemo.Get().Description }, 12, 16).Style(
								s.TextColor(t.MutedForeground), s.MaxLines(1),
							)
						})
					})
					a.kit.ToggleWith(
						L("%s enabled", toolName),
						func() bool { return toolMemo.Get().IsEnabled },
						readOnly,
						func() {
							if ui.Untrack(readOnly) {
								return
							}
							enabled := !toolMemo.Peek().IsEnabled
							v.mcpCall(serverName, func(cl mcpClient) error {
								_, err := cl.ToggleMCPTool(a.ctx, protocol.ToggleMCPToolParams{
									SessionID:  v.id,
									ServerName: serverName,
									ToolName:   toolName,
									Enabled:    enabled,
								})
								return err
							}, nil)
						},
					)
				})
			})
		})
	})
}

func (v *sessionView) signInNotice(name string, srvMemo *ui.Memo[protocol.MCPServerStatusInfo]) {
	a := v.a
	k, t := a.kit, a.kit.T
	c := ui.Current()
	ui.Row().Role(ui.RoleStatus).Label(L("Sign in to %s", name)).Style(
		s.Wrap(true), s.Gap(k.Px(8)), s.MarginTop(k.Px(4)),
		s.Padding(k.Px(6), k.Px(8)), s.Radius(k.Px(6)), s.Background(t.Attention.Alpha(0.1)),
	).Children(func() {
		kit.TextOf(k, func() string {
			return trimOr(srvMemo.Get().PendingAuthMessage, L("Sign in to continue"))
		}, 13, 20).Style(s.Grow(1), s.MinWidth(0))
		ui.ButtonBase().Role(ui.RoleLink).Label(L("Open sign-in page")).
			OnClick(func() {
				if url := srvMemo.Peek().PendingAuthURL; url != "" {
					c.OpenURL(url)
				}
			}).
			Style(s.Gap(k.Px(4)), s.Cursor(s.CursorPointer)).
			Children(func() {
				k.Text(L("Open sign-in page"), 13, 20).Style(s.FontWeight(s.Medium), s.Underline(true))
				k.Icon("external-link", 12, t.Foreground)
			})
		k.Button(kit.Ghost, 24, false, L("Cancel")).
			OnClick(func() {
				v.mcpCall(name, func(cl mcpClient) error {
					_, err := cl.CancelMCPAuth(a.ctx, protocol.CancelMCPAuthParams{SessionID: v.id, ServerName: name})
					return err
				}, nil)
			}).
			Style(s.PaddingX(k.Px(8))).
			Children(func() { k.Text(L("Cancel"), 12, 16).Style(s.FontWeight(s.Medium)) })
	})
}

func (v *sessionView) subHeader(title func() string, back func()) {
	k := v.a.kit
	ui.Row().Style(s.Gap(k.Px(4))).Children(func() {
		k.IconButton("chevron-left", L("Back"), 24).OnClick(back)
		kit.TextOf(k, title, 14, 20).Role(ui.RoleHeading).Style(s.FontWeight(s.Medium))
	})
}

func (v *sessionView) addServer(params protocol.AddMCPServerParams) {
	a := v.a
	params.SessionID = v.id
	v.mcpCall(params.Name, func(cl mcpClient) error {
		_, err := cl.AddMCPServer(a.ctx, params)
		return err
	}, func(ok bool) {
		if ok {
			v.tools.viewSig.Set("")
		}
	})
}

// mcpCatalogue is Factory's catalogue of servers not added yet, searchable.
func (v *sessionView) mcpCatalogue(snap *ui.Memo[mcpSnap], taken func() []string) {
	a := v.a
	k, t := a.kit, a.kit.T
	ts := &v.tools

	entriesMemo := ui.NewMemoFunc(func() []protocol.MCPRegistryServer {
		return mcp.FilterRegistry(snap.Get().registry, ts.querySig.Get(), taken())
	}, nil)

	ui.Column().Style(s.Gap(k.Px(8))).Children(func() {
		v.subHeader(func() string { return L("Add MCP server") }, func() { ts.viewSig.Set("") })
		ui.Row().Style(s.Position(s.Relative)).Children(func() {
			a.kit.Field(ts.querySig, L("Search the catalogue"), L("Search Factory's catalogue"), false, false).
				AutoFocus().Style(s.Padding(0, k.Px(12), 0, k.Px(32)))
			k.Icon("search", 14, t.MutedForeground).Style(s.Position(s.Absolute), s.Left(k.Px(10)), s.Top(k.Px(11)))
		})
		ui.Show(func() bool { return snap.Get().actErr != "" }, func() {
			v.toolFailure(func() string { return snap.Get().actErr })
		})

		type catState uint8
		const (
			catLoading catState = iota
			catFailed
			catEmpty
			catReady
		)
		ui.DynamicOn(func() catState {
			st := snap.Get().registryState
			switch {
			case st <= 1:
				return catLoading
			case st == 3:
				return catFailed
			case len(entriesMemo.Get()) == 0:
				return catEmpty
			default:
				return catReady
			}
		}, func(state catState) {
			switch state {
			case catLoading:
				v.toolLoading(L("Loading the catalogue…"))
			case catFailed:
				k.Text(L("The catalogue is not available."), 14, 20).Style(s.TextColor(t.MutedForeground), s.PaddingX(k.Px(8)))
			case catEmpty:
				kit.TextOf(k, func() string {
					if q := strings.TrimSpace(ts.querySig.Get()); q != "" {
						return L("Nothing in the catalogue matches “%s”.", q)
					}
					return L("Everything in the catalogue is added.")
				}, 14, 20).Style(s.TextColor(t.MutedForeground), s.PaddingX(k.Px(8)))
			case catReady:
				ui.Column().Role(ui.RoleList).Label(L("Catalogue")).Style(s.Gap(k.Px(2))).Children(func() {
					ui.For(entriesMemo, func(e protocol.MCPRegistryServer) string { return e.Name }, func(e protocol.MCPRegistryServer) {
						entry := e
						setup := mcp.NeedsSetup(entry)
						ui.Row().Key("reg:"+entry.Name).Role(ui.RoleListItem).Label(entry.Name).Style(
							s.Align(s.Start), s.Gap(k.Px(12)), s.Padding(k.Px(6), k.Px(8)), s.Radius(k.Px(10)),
							s.Hover(s.Background(t.Muted.Alpha(0.5))),
						).Children(func() {
							ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
								ui.Row().Style(s.Gap(k.Px(6))).Children(func() {
									k.Text(entry.Name, 14, 20).Style(s.FontWeight(s.Medium))
									v.toolBadge(string(entry.Type))
								})
								k.Text(entry.Description, 13, 20).Style(s.TextColor(t.MutedForeground), s.MaxLines(2))
								if entry.Note != "" {
									k.Text(entry.Note, 12, 16).Style(s.TextColor(t.MutedForeground.Alpha(0.8)), s.MarginTop(k.Px(2)))
								}
							})
							verb, label := L("Add"), L("Add %s", entry.Name)
							if setup {
								verb, label = L("Set up"), L("Set up %s", entry.Name)
							}
							k.Button(kit.Outline, 24, false, label).
								Disabled(func() bool { return snap.Get().busy != "" }).
								OnClick(func() {
									form := mcp.FormFromRegistry(entry)
									params, err := mcp.ParseServerForm(form)
									if setup || err != nil {
										eCopy := entry
										ts.fromSig.Set(&eCopy)
										ts.setForm(form)
										ts.problemSig.Set("")
										ts.viewSig.Set("form")
									} else {
										v.addServer(params)
									}
								}).
								Style(s.PaddingX(k.Px(8)), s.MarginTop(k.Px(2)), s.NoShrink(true)).
								Children(func() {
									ui.Show(func() bool { return snap.Get().busy == entry.Name }, func() {
										k.Spinner(12, t.Foreground)
									})
									k.Text(verb, 12, 16).Style(s.FontWeight(s.Medium))
								})
						})
					})
				})
			}
		})

		ui.Row().Style(
			s.Gap(k.Px(4)), s.Padding(k.Px(8), k.Px(8), 0, k.Px(8)),
			s.BorderWidth(1, 0, 0, 0), s.BorderColor(t.Border),
		).Children(func() {
			k.Text(L("Not in the catalogue?"), 13, 20).Style(s.TextColor(t.MutedForeground))
			k.Button(kit.Ghost, 24, false, L("Add a server by hand")).
				OnClick(func() {
					ts.fromSig.Set(nil)
					ts.setForm(mcp.EmptyServerForm)
					ts.problemSig.Set("")
					ts.viewSig.Set("form")
				}).
				Style(s.PaddingX(k.Px(8))).
				Children(func() { k.Text(L("Add a server by hand"), 12, 16).Style(s.FontWeight(s.Medium)) })
		})
	})
}

// toolCountLabel is "1 tool" or "3 tools".
func toolCountLabel(n int) string {
	if n == 1 {
		return L("%d tool", n)
	}
	return L("%d tools", n)
}

var serverTypes = []kit.Option{
	{Value: "stdio", Label: l10n.N("Command (stdio)")},
	{Value: "http", Label: "HTTP"},
	{Value: "sse", Label: "SSE"},
}

// mcpForm adds a server by hand, or sets up a catalogue entry.
func (v *sessionView) mcpForm(snap *ui.Memo[mcpSnap], taken func() []string) {
	a := v.a
	k, t := a.kit, a.kit.T
	ts := &v.tools

	title := func() string {
		if from := ts.fromSig.Get(); from != nil {
			return L("Set up %s", from.Name)
		}
		return L("Add a server by hand")
	}
	problem := func() string {
		if p := ts.problemSig.Get(); p != "" {
			return p
		}
		return snap.Get().actErr
	}

	ui.Column().Role(ui.RoleGroup).Label(L("Add MCP server")).Style(s.Gap(k.Px(8))).Children(func() {
		v.subHeader(title, func() { ts.viewSig.Set("catalogue") })
		ui.Show(func() bool {
			from := ts.fromSig.Get()
			return from != nil && from.Note != ""
		}, func() {
			kit.TextOf(k, func() string {
				if from := ts.fromSig.Get(); from != nil {
					return from.Note
				}
				return ""
			}, 13, 20).Style(
				s.Padding(k.Px(6), k.Px(10)), s.Radius(k.Px(6)), s.Background(t.Attention.Alpha(0.1)),
			)
		})

		ui.Row().Style(s.Wrap(true), s.Gap(k.Px(8))).Children(func() {
			a.kit.Field(ts.formName, L("Server name"), L("Name"), false, false)
			a.kit.FieldSelectWith(L("Server type"), ts.formType.Get, func() []kit.Option { return serverTypes }, nil, func(typ string) {
				ts.formType.Set(typ)
			})
		})

		ui.Show(func() bool { return protocol.MCPServerType(ts.formType.Get()) != protocol.MCPServerTypeStdio }, func() {
			a.kit.Field(ts.formURL, L("Server URL"), "https://…", false, false)
			ui.Row().Style(s.Radius(k.Px(10)), theme.Border(t.Border), s.Background(t.Background)).Children(func() {
				k.TextArea(ts.formHdrs, L("Headers"), L("Headers, one per line: Authorization: Bearer …"), kit.AreaStyle{
					Pad: [4]float32{8, 12, 8, 12}, Size: 12, Line: 16, Mono: true, MinLines: 2, Color: t.Foreground,
				})
			})
		}, func() {
			a.kit.Field(ts.formCmd, L("Command"), L("Command, e.g. npx"), true, false)
			a.kit.Field(ts.formArgs, L("Arguments"), L("Arguments, separated by spaces"), true, false)
		})

		ui.Show(func() bool { return problem() != "" }, func() {
			v.toolFailure(problem)
		})

		ui.Row().Style(s.Gap(k.Px(4)), s.Justify(s.End)).Children(func() {
			a.kit.SmallButton(kit.Ghost, L("Cancel"), "").OnClick(func() {
				ts.viewSig.Set("catalogue")
			})
			a.kit.SmallButton(kit.Primary, L("Add server"), "").
				Disabled(func() bool { return snap.Get().busy != "" }).
				OnClick(func() {
					params, err := mcp.ParseServerForm(ts.currentForm())
					switch {
					case err != nil:
						ts.problemSig.Set(err.Error())
					case contains(ui.Untrack(taken), params.Name):
						ts.problemSig.Set(L("There is already a server named \"%s\".", params.Name))
					default:
						ts.problemSig.Set("")
						v.addServer(params)
					}
				})
		})
	})
}

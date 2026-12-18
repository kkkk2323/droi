package app

import (
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/activity"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

type wsBannerState struct {
	waiting     []paneRow
	working     int
	showWorking bool
}

// workstreamBanners are what the orchestrator's page keeps over its
// composer: the agent that has waited longest on the user, and the count of
// agents at work while the panel that lists them is out of sight.
func (a *App) workstreamBanners(ctx *wsContext) {
	if ctx == nil {
		return
	}
	a.workstreams.ensure()

	state := ui.NewMemoFunc(func() wsBannerState {
		w := a.workstreamReactive(ctx.id)
		if w == nil {
			return wsBannerState{}
		}
		a.workstreams.trackActivity()
		a.storeMetaRev()
		listed := a.allListed()
		st := a.wsStateReactive(ctx.id)
		narrow := a.isNarrow()
		own := a.currentActivity()[ctx.orchID]

		var waiting []paneRow
		working := 0
		for _, r := range a.paneRows(ctx.id, w, listed) {
			switch r.group {
			case "waiting":
				waiting = append(waiting, r)
			case "working":
				if !r.starting {
					working++
				}
			}
		}
		slices.SortStableFunc(waiting, func(x, y paneRow) int {
			xs, ys := a.waitedSince(x.id), a.waitedSince(y.id)
			switch {
			case xs.IsZero() && ys.IsZero():
				return 0
			case xs.IsZero():
				return 1
			case ys.IsZero():
				return -1
			}
			return xs.Compare(ys)
		})
		showWorking := working > 0 && (own == "" || own == activity.NeedsInput) &&
			(st.Closed || st.panel() != panelAgents || narrow)
		return wsBannerState{waiting: waiting, working: working, showWorking: showWorking}
	}, nil)

	ui.Show(func() bool { return len(state.Get().waiting) > 0 }, func() {
		a.attentionCard(ctx.id, state)
	})
	ui.Show(func() bool { return state.Get().showWorking }, func() {
		a.workingRow(ctx.id, state)
	})
}

// waitedSince is when agent id started to wait on the user, the zero time
// when this window does not know.
func (a *App) waitedSince(id string) time.Time {
	if !a.loaded(id) {
		return time.Time{}
	}
	var since time.Time
	for _, p := range a.ctl.PendingPermissions(id) {
		if since.IsZero() || p.ReceivedAt.Before(since) {
			since = p.ReceivedAt
		}
	}
	for _, q := range a.ctl.PendingAskUsers(id) {
		if since.IsZero() || q.ReceivedAt.Before(since) {
			since = q.ReceivedAt
		}
	}
	return since
}

// attentionCard asks the user to look at the agent that has waited longest
// on them.
func (a *App) attentionCard(wsID string, state *ui.Memo[wsBannerState]) {
	k, t := a.kit, a.kit.T
	firstTitle := func() string {
		w := state.Get().waiting
		if len(w) == 0 {
			return ""
		}
		return w[0].title
	}
	firstReason := func() string {
		w := state.Get().waiting
		if len(w) == 0 || w[0].activity == "" {
			return L("Needs your attention")
		}
		return w[0].activity
	}
	ui.Row().Key("attention").Role(ui.RoleGroup).Label(L("Needs your attention")).Style(
		s.MarginBottom(k.Px(8)), s.Padding(k.Px(10), k.Px(12)), s.Gap(k.Px(10)),
		s.Align(s.Center), s.Radius(k.Px(12)), theme.Border(t.Attention.Alpha(0.35)),
		s.Background(t.Attention.Alpha(0.06)),
	).Children(func() {
		k.Icon("circle-alert", 16, t.Attention)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(k.Px(1))).Children(func() {
			ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Center)).Children(func() {
				kit.TextOf(k, firstTitle, k.Dense(12, 13), k.Dense(18, 19.5)).Style(
					s.FontWeight(s.Medium), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				)
				ui.Show(func() bool { return len(state.Get().waiting) > 1 }, func() {
					ui.Row().Style(
						s.NoShrink(true), s.PaddingX(k.Px(6)), s.Height(k.Px(18)),
						s.Align(s.Center), s.Radius(k.Px(9)), s.Background(t.Attention.Alpha(0.18)),
					).Children(func() {
						kit.TextOf(k, func() string { return L("%d waiting", len(state.Get().waiting)) }, 11, 16).Style(
							s.FontWeight(s.Medium), s.TextColor(t.AttentionForeground), s.FontFeatures("tnum"),
						)
					})
				})
			})
			kit.TextOf(k, firstReason, k.Dense(11, 12), k.Dense(16, 17)).Style(
				s.TextColor(t.MutedForeground), s.SingleLine(true),
			)
		})
		a.kit.SmallButton(kit.Outline, L("View Agent"), "").OnClick(func() {
			w := state.Peek().waiting
			if len(w) > 0 {
				a.openAgent(wsID, w[0].tab)
			}
		})
	})
}

// workingRow is the line at the right over the composer that counts the
// agents at work and opens the panel that lists them.
func (a *App) workingRow(wsID string, state *ui.Memo[wsBannerState]) {
	k, t := a.kit, a.kit.T
	label := func() string {
		n := state.Get().working
		if n > 1 {
			return L("%d agents working", n)
		}
		return L("1 agent working")
	}
	ui.Row().Key("working").Style(s.Justify(s.End), s.MarginBottom(k.Px(4))).Children(func() {
		ui.ButtonBase().Label(label).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
			s.Height(k.Px(26)), s.PaddingX(k.Px(8)), s.Gap(k.Px(6)), s.Radius(k.Px(8)),
			s.Cursor(s.CursorPointer), s.TextColor(t.MutedForeground),
			s.Hover(s.Background(t.Muted.Alpha(0.6)), s.TextColor(t.Foreground)),
		).OnClick(func() {
			a.showPanel(wsID, panelAgents)
		}).Children(func() {
			k.Spinner(12, t.Info)
			kit.TextOf(k, label, k.Dense(11, 12), k.Dense(16, 18))
			k.Icon("arrow-up-right", 12, s.Color{})
		})
	})
}

// composerCompactBelow is the width of the page, in DIPs, under which the
// composer's bar shows icons: the model, Spec, autonomy and the tools with
// the Orchestrator's mark and the send button do not fit one row in words.
const composerCompactBelow = 760

// composerCompact is whether the composer is on a phone, or on a
// Workstream's page that is narrower than composerCompactBelow: the window
// less the sidebar and its panel.
func (a *App) composerCompact(v *sessionView) bool {
	// A phone's screen is far narrower: the bar in words wraps to three rows.
	if a.cfg.Phone {
		return true
	}
	// Only a Workstream's page: its panel takes the room, and in a narrow
	// window the page is the whole window. Any other Session keeps its bar
	// as it was, which wraps when it must.
	ws := v.ws
	if v.wsSig != nil {
		ws = v.wsSig.Get()
	}
	if ws == nil {
		return false
	}
	a.postMu.Lock()
	c := a.mainCtx
	a.postMu.Unlock()
	if c == nil {
		return false
	}
	w := c.Size().Get().Width
	if !a.isNarrow() {
		if a.sidebarShown() {
			w -= a.sidebarWidth()
		}
		if st := a.wsStateReactive(ws.id); !st.Closed && !st.Expanded {
			w -= a.paneWidth()
		}
	}
	return w < a.kit.Px(composerCompactBelow)
}

// orchestratorChip marks the composer of the orchestrator's page.
func (a *App) orchestratorChip(tight func() bool) {
	k, t := a.kit, a.kit.T
	ui.Row().Role(ui.RoleImage).Label(L("Orchestrator")).Style(
		s.Height(k.Px(22)),
		s.PaddingX(func() float32 {
			if tight != nil && tight() {
				return k.Px(6)
			}
			return k.Px(8)
		}),
		s.MarginLeft(k.Px(2)), s.Align(s.Center), s.Radius(k.Px(6)), s.NoShrink(true),
		s.Background(t.Info.Alpha(0.12)),
	).Children(func() {
		k.Text(L("Orchestrator"), 12, 16).Style(
			s.FontSize(func() float32 {
				if tight != nil && tight() {
					return k.Px(11)
				}
				return k.Px(12)
			}),
			s.FontWeight(s.Medium), s.TextColor(t.InfoForeground), s.SingleLine(true),
		)
	})
}

// workspaceBranch is the current branch of the repository dir, "" for none
// or until the Daemon has said.
func (a *App) workspaceBranch(dir string) string {
	if dir == "" {
		return ""
	}
	ch, ok := a.workstreams.checks[dir]
	if !ok {
		return ""
	}
	return ch.branch
}

// welcomeBlock stands in for an empty orchestrator Session: what the
// Workstream is, where it works, and how agents and shared files fit.
func (a *App) welcomeBlock(ctx *wsContext) {
	if ctx == nil {
		return
	}
	a.workstreams.ensure()
	k, t := a.kit, a.kit.T

	dirMemo := ui.NewMemo(func() string {
		if w := a.workstreamReactive(ctx.id); w != nil && w.Workspace != "" {
			return w.Workspace
		}
		return a.orchestratorSummaryReactive(ctx.orchID, ctx.orch).Cwd
	})
	sharedMemo := ui.NewMemo(func() string {
		if w := a.workstreamReactive(ctx.id); w != nil {
			return w.SharedFolder
		}
		return ""
	})
	branchMemo := ui.NewMemo(func() string {
		dir := dirMemo.Get()
		a.workstreams.checksVerSig.Get()
		return a.workspaceBranch(dir)
	})

	ui.Watch(dirMemo.Get, func(dir, _ string) {
		if dir == "" {
			return
		}
		if _, ok := a.workstreams.checks[dir]; !ok {
			a.askWorkspace(dir)
		}
	})

	ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(
			s.Width(s.Fill), s.MaxWidth(k.Px(768)), s.AlignSelf(s.Center),
			s.Padding(k.Px(28), k.Px(24), k.Px(24), k.Px(24)), s.Gap(k.Px(14)),
		).Children(func() {
			ui.Column().Role(ui.RoleGroup).Label(L("Welcome to your workstream!")).Style(s.Gap(k.Px(6))).Children(func() {
				k.Text(L("Welcome to your workstream!"), k.Dense(14, 15), 22).Role(ui.RoleHeading).Style(s.FontWeight(s.Semibold))
				k.Text(L("Tell me what to work on first, or I’ll start planning from the workstream name."), k.Dense(13, 14), k.Dense(20, 21)).Style(s.TextColor(t.MutedForeground))
			})
			ui.Column().Role(ui.RoleGroup).Label(L("Details")).Children(func() {
				row := func(icon, label string, value func() string) {
					ui.Row().Style(
						s.Width(s.Fill), s.Height(k.Px(k.Dense(34, 38))), s.Gap(k.Px(10)), s.Align(s.Center),
						s.BorderWidth(1, 0, 0, 0), s.BorderColor(t.Border.Alpha(0.6)),
					).Children(func() {
						k.Icon(icon, 14, t.MutedForeground)
						k.Text(label, k.Dense(12, 13), 18).Style(s.TextColor(t.MutedForeground), s.Width(k.Px(150)), s.NoShrink(true))
						kit.TextOf(k, value, k.Dense(12, 13), 18).Style(s.Font(k.Mono), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
					})
				}
				row("folder", L("Working directory"), dirMemo.Get)
				ui.Show(func() bool { return branchMemo.Get() != "" }, func() {
					row("git-branch", L("Branch"), branchMemo.Get)
				})
			})
			k.Text(L("How this workstream works"), k.Dense(13, 14), 20).Role(ui.RoleHeading).Style(s.FontWeight(s.Medium))
			ui.Row().Style(s.Wrap(true), s.Gap(k.Px(12))).Children(func() {
				a.welcomeCard(ctx.id, "bot", L("Agents work on their own"), L("Each owns a piece of the work and reports back to me. Answer their questions here."), L("Agents"), panelAgents)
				ui.Show(func() bool { return sharedMemo.Get() != "" }, func() {
					a.welcomeCard(ctx.id, "file", L("Shared notes and plans"), L("What I and the agents write goes into the workstream’s shared folder."), L("Files"), panelFiles)
				})
			})
		})
	})
}

// welcomeCard is a card of the welcome block: what a part of the Workstream
// is, with a button that opens the panel tab that shows it.
func (a *App) welcomeCard(wsID, icon, title, text, label, panel string) {
	k, t := a.kit, a.kit.T
	ui.Column().Key("card:"+panel).Role(ui.RoleGroup).Label(title).Style(
		s.Grow(1), s.MinWidth(k.Px(220)), s.Padding(k.Px(16)), s.Gap(k.Px(8)),
		s.Radius(k.Px(12)), theme.Border(t.Border),
	).Children(func() {
		ui.Box().Style(
			s.Width(k.Px(32)), s.Height(k.Px(32)), s.Radius(k.Px(8)), s.Background(t.Muted),
			s.Align(s.Center), s.Justify(s.Center), s.MarginBottom(k.Px(2)),
		).Children(func() {
			k.Icon(icon, 16, t.MutedForeground)
		})
		k.Text(title, k.Dense(13, 14), 20).Style(s.FontWeight(s.Medium))
		k.Text(text, k.Dense(12, 13), k.Dense(18, 20)).Style(s.TextColor(t.MutedForeground))
		ui.Row().Style(s.MarginTop(k.Px(4))).Children(func() {
			k.Button(kit.Outline, k.Dense(28, 32), false, label).Style(s.Radius(k.Px(6))).OnClick(func() {
				a.showPanel(wsID, panel)
			}).Children(func() {
				k.Icon(icon, 14, t.Foreground)
				k.Text(label, k.Dense(12, 13), 18).Style(s.FontWeight(s.Medium))
				k.Icon("arrow-up-right", 12, t.MutedForeground)
			})
		})
	})
}

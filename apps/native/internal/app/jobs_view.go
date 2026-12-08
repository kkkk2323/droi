package app

import (
	"cmp"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

// jobsMenu is the header's count of the Session's background tasks still
// running; it opens to them, each to the last lines a command wrote while
// the Daemon runs here, or to a Script's last notification.
func (v *sessionView) jobsMenu() {
	k, t := v.a.kit, v.a.kit.T
	hasJobs := ui.NewMemo(func() bool { return len(v.BackgroundTasks()) > 0 })
	ui.Show(hasJobs, func() {
		open := ui.NewSignal(false)
		label := func() string {
			n := len(v.BackgroundTasks())
			return countL(n, l10n.N("%d background task running"), l10n.N("%d background tasks running"))
		}
		shortLabel := func() string {
			n := len(v.BackgroundTasks())
			return countL(n, l10n.N("%d background task"), l10n.N("%d background tasks"))
		}
		b := ui.ButtonBase().Role(ui.RoleMenuButton).Label(label).Expanded(open).OnClick(func() {
			open.Set(!open.Peek())
		}).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Height(k.Px(28)),
			s.Gap(k.Px(6)), s.PaddingX(k.Px(8)), s.Radius(k.Px(6)),
			s.NoShrink(true), s.Cursor(s.CursorPointer),
			s.TextColor(func() s.Color {
				if open.Get() {
					return t.Foreground
				}
				return t.MutedForeground
			}),
			s.When(open, s.Background(t.Accent)),
			s.Hover(s.Background(t.Accent), s.TextColor(t.Foreground)),
		)
		b.Children(func() {
			k.Spinner(14, t.Info)
			kit.TextOf(k, shortLabel, 12, 16).Style(s.SingleLine(true))
			k.Icon("chevron-down", 12, s.Color{})
		})
		ui.PopoverBase(b, open, func(p ui.Element) {
			p.Role(ui.RoleDialog).Label(L("Background tasks")).Style(
				s.Width(k.Px(440)), s.Padding(k.Px(4)),
				theme.Surface(t.Popover, t.Border, k.Px(8)),
				s.TextColor(t.PopoverForeground),
				s.Shadow(s.BoxShadow{Y: k.Px(10), Blur: k.Px(15), Spread: -k.Px(3), Color: t.Shadow}),
			)
			ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(k.Px(480)), s.Shrink(1)).Children(func() {
				v.jobList()
			})
		}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: k.Px(6)})
	})
}

// jobList is the popover's tasks, each with how long it has run.
func (v *sessionView) jobList() {
	k, t := v.a.kit, v.a.kit.T
	tick := kit.Clock(time.Second)
	row := func(r ui.Element, job func() transcript.Job, chevron func()) {
		r.Style(
			s.Direction(s.Horizontal), s.Align(s.Center),
			s.Height(k.Px(30)), s.Gap(k.Px(8)),
			s.Padding(0, k.Px(2), 0, k.Px(8)), s.Radius(k.Px(6)),
		).Children(func() {
			k.Spinner(12, t.Info)
			summary := func() string {
				j := job()
				if j.Script {
					return L("Script") + " · " + j.Summary
				}
				return j.Summary
			}
			kit.TextOf(k, summary, 12.5, 18.75).Tooltip(func() string {
				j := job()
				return cmp.Or(j.Command, summary())
			}).Style(
				s.TextColor(t.Foreground), s.SingleLine(true),
				s.Grow(1), s.Shrink(1), s.MinWidth(0),
			)
			kit.TextOf(k, func() string {
				tick.Get()
				return v.JobState(job())
			}, 11, 16.5).Style(
				s.TextColor(t.MutedForeground), s.FontFeatures("tnum"),
				s.SingleLine(true), s.NoShrink(true),
			)
			if chevron != nil {
				chevron()
			} else {
				ui.Box().Style(s.Width(k.Px(24)), s.Height(k.Px(24)), s.NoShrink(true))
			}
		})
	}
	// stop sits beside the row, not in it: the row may be the button that
	// opens the output.
	stop := func(job func() transcript.Job) {
		hasPID := ui.NewMemo(func() bool { return job().ProcessID != "" })
		ui.Show(hasPID, func() {
			stopping := ui.NewMemo(func() bool { return v.Stopping(job()) })
			ui.Show(stopping, func() {
				ui.Box().Style(
					s.Width(k.Px(24)), s.Height(k.Px(24)),
					s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				).Children(func() { k.Spinner(12, t.MutedForeground) })
			}, func() {
				k.IconButton("square", "", 24).
					Label(func() string { return L("Stop %s", job().Summary) }).
					Tooltip(L("Stop")).
					OnClick(func() { v.StopJob(ui.Untrack(job)) })
			})
		})
	}
	ui.Column().Role(ui.RoleList).Label(L("Background tasks")).Style(s.Width(s.Fill)).Children(func() {
		ui.For(v.BackgroundTasks, func(j transcript.Job) string { return j.ID }, func(initial transcript.Job) {
			id := initial.ID
			job := func() transcript.Job {
				for _, x := range v.BackgroundTasks() {
					if x.ID == id {
						return x
					}
				}
				return initial
			}
			showsOutput := ui.NewMemo(func() bool { return v.ShowsOutput(job()) })
			ui.Column().Key(id).Style(s.Width(s.Fill)).Children(func() {
				ui.Show(showsOutput, func() {
					open := v.Flag("job:"+id, false)
					var p *ui.CollapsibleParts
					ui.Row().Style(s.Width(s.Fill), s.Gap(k.Px(2)), s.Align(s.Center)).Children(func() {
						p = ui.CollapsibleBase(open)
						tr := p.Trigger.Label(func() string { return L("Output of %s", job().Summary) }).Style(
							s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Cursor(s.CursorPointer),
							s.Hover(s.Background(t.Accent)),
						)
						row(tr, job, func() {
							ui.Box().Style(
								s.Width(k.Px(24)), s.Height(k.Px(24)),
								s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
							).Children(func() {
								k.Icon("chevron-down", 12, t.MutedForeground).Style(
									s.Rotate(func() float32 {
										if open.Get() {
											return 180
										}
										return 0
									}),
									ui.Animate(&ui.Transition{
										Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut},
										Pose:      true,
									}),
								)
							})
						})
						stop(job)
					})
					p.Panel(func(_ ui.Element) {
						ui.Column().Style(
							s.Margin(k.Px(2), 0, k.Px(4), 0),
							theme.Surface(t.Card.Alpha(0.6), t.Border, k.Px(6)),
							s.Overflow(s.Clip),
						).Children(func() { v.JobOutput(ui.Untrack(job)) })
					})
				}, func() {
					ui.Row().Style(s.Width(s.Fill), s.Gap(k.Px(2)), s.Align(s.Center)).Children(func() {
						row(ui.Row().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0)), job, nil)
						stop(job)
					})
				})
			})
		})
	})
}

// jobsRunning counts a Session's background tasks still running, as
// far as a view this window keeps of it knows.
func (a *App) jobsRunning(id string) int {
	a.viewsRevSig.Get()
	if v := a.views[id]; v != nil {
		return len(v.BackgroundTasks())
	}
	return 0
}

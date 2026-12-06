package app

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// gitChanges is the Session's branch and what it has not committed, as the
// Daemon's get_git_diff reports the working tree against HEAD.
type gitChanges struct {
	branch               string
	files                []protocol.DaemonGetGitDiffFile
	additions, deletions int
}

// gitState reads gitChanges for a sessionView: again 5 seconds after the
// last read when asked, every 15 seconds for edits made outside Droi, after
// each tool result while a turn runs and once when it rests. Main thread only.
type gitState struct {
	changesSig *ui.Signal[*gitChanges]
	staleSig   *ui.Signal[uint64]

	readAt  time.Time
	reading bool
	stale   bool
	wasBusy bool
}

func (g *gitState) init() {
	if g.changesSig == nil {
		g.changesSig = ui.NewSignalFunc[*gitChanges](nil, nil)
	}
	if g.staleSig == nil {
		g.staleSig = ui.NewSignal[uint64](0)
	}
}

const (
	gitFresh   = 5 * time.Second
	gitRefresh = 15 * time.Second
)

// gitStale asks for a read once gitFresh has passed, as a tool result does.
// Main thread only.
func (v *sessionView) gitStale() {
	g := &v.git
	g.init()
	g.stale = true
	g.staleSig.Update(func(n uint64) uint64 { return n + 1 })
}

// readGit asks the Daemon; ok is false when the read itself failed, which
// keeps what was shown.
func (v *sessionView) readGit() (*gitChanges, bool) {
	cl, err := v.a.ctl.Client()
	if err != nil {
		return nil, false
	}
	stats := true
	res, err := cl.GetGitDiff(v.a.ctx, protocol.GetGitDiffParams{SessionID: v.id, StatsOnly: &stats})
	if err != nil {
		return nil, false
	}
	val, err := res.Value()
	if err != nil {
		return nil, false
	}
	ok, isOK := val.(*protocol.DaemonGetGitDiffSuccessResult)
	if !isOK {
		return nil, true
	}
	d := ok.Data
	g := &gitChanges{branch: d.Branch, files: d.UnstagedFiles}
	if d.IsDetachedHead != nil && *d.IsDetachedHead {
		g.branch = "detached HEAD"
	}
	if d.UnstagedTotalAdditions != nil {
		g.additions = int(*d.UnstagedTotalAdditions)
	}
	if d.UnstagedTotalDeletions != nil {
		g.deletions = int(*d.UnstagedTotalDeletions)
	}
	return g, true
}

var gitStatusLetters = map[string]string{
	"added": "A", "modified": "M", "deleted": "D", "renamed": "R", "copied": "C", "untracked": "A",
}

// gitButton is the GitChangesButton: the branch and the line counts at
// the header's right, opening the changed files. Absent outside a Git
// repository.
func (v *sessionView) gitButton(sess func() *session.Session, loaded func() bool) {
	a := v.a
	k, t := a.kit, a.kit.T
	g := &v.git
	g.init()

	c := ui.Current()
	alive := true
	var cancelTimer func()
	cancelPending := func() {
		if cancelTimer != nil {
			cancelTimer()
			cancelTimer = nil
		}
	}
	ui.OnCleanup(func() {
		alive = false
		cancelPending()
	})

	var kick func()
	kick = func() {
		if !alive || a.ctl == nil || !ui.Untrack(loaded) {
			return
		}
		cancelPending()
		if g.reading {
			return
		}
		since := time.Since(g.readAt)
		due := g.readAt.IsZero() || since >= gitRefresh || (g.stale && since >= gitFresh)
		if !due {
			wait := gitRefresh - since
			if g.stale && gitFresh-since < wait {
				wait = gitFresh - since
			}
			cancelTimer = c.After(max(wait, time.Second), kick)
			return
		}
		g.reading, g.stale = true, false
		go func() {
			next, ok := v.readGit()
			a.post(func() {
				g.reading, g.readAt = false, time.Now()
				if ok {
					g.changesSig.Set(next)
				}
				if alive {
					kick()
				}
			})
		}()
	}

	ui.Effect(func() {
		isLoaded := loaded()
		cur := sess()
		act := a.currentActivity()[v.id]
		_ = g.staleSig.Get()
		busy := act != "" || (cur != nil && cur.WorkingState() != protocol.DroidWorkingStateIdle)
		if g.wasBusy && !busy {
			g.stale = true
		}
		g.wasBusy = busy
		if !isLoaded || a.ctl == nil {
			return
		}
		kick()
	})

	hasGit := ui.NewMemo(func() bool { return g.changesSig.Get() != nil })
	ui.Show(hasGit, func() {
		open := ui.NewSignal(false)
		dirty := ui.NewMemo(func() bool {
			cur := g.changesSig.Get()
			return cur != nil && len(cur.files) > 0
		})
		label := func() string {
			cur := g.changesSig.Get()
			if cur == nil {
				return ""
			}
			if len(cur.files) == 0 {
				return L("Branch %s, no changes", cur.branch)
			}
			if len(cur.files) == 1 {
				return L("Branch %s, %d changed file", cur.branch, len(cur.files))
			}
			return L("Branch %s, %d changed files", cur.branch, len(cur.files))
		}
		additions := func() int {
			if cur := g.changesSig.Get(); cur != nil {
				return cur.additions
			}
			return 0
		}
		deletions := func() int {
			if cur := g.changesSig.Get(); cur != nil {
				return cur.deletions
			}
			return 0
		}
		b := ui.ButtonBase().Label(label).Expanded(open).OnClick(func() {
			open.Set(!open.Peek())
		}).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Height(k.Px(28)),
			s.Gap(k.Px(6)), s.PaddingX(k.Px(6)), s.Radius(k.Px(6)),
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
			k.Icon("git-branch", 14, s.Color{})
			kit.TextOf(k, func() string {
				if cur := g.changesSig.Get(); cur != nil {
					return cur.branch
				}
				return ""
			}, 12, 16).Style(s.SingleLine(true), s.MaxWidth(k.Px(160)))
			ui.Show(dirty, func() {
				v.lineCountsReactive(additions, deletions)
			})
		})
		sz := c.Size()
		ui.PopoverBase(b, open, func(p ui.Element) {
			p.Role(ui.RoleDialog).Label(L("Changed files")).Style(
				s.Width(func() s.Length { return s.Px(min(k.Px(416), sz.Get().Width-k.Px(16))) }),
				theme.Surface(t.Popover, t.Border, k.Px(12)),
				s.TextColor(t.PopoverForeground), s.Overflow(s.Clip),
				s.Shadow(s.BoxShadow{Y: k.Px(20), Blur: k.Px(25), Spread: -k.Px(5), Color: t.Shadow}),
			)
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				ui.Row().Style(
					s.Gap(k.Px(8)), s.Align(s.Center),
					s.Padding(k.Px(10), k.Px(12), k.Px(6), k.Px(12)),
				).Children(func() {
					kit.TextOf(k, func() string {
						cur := g.changesSig.Get()
						if cur == nil || len(cur.files) == 0 {
							return L("Working tree clean")
						}
						if len(cur.files) == 1 {
							return L("%d uncommitted file", len(cur.files))
						}
						return L("%d uncommitted files", len(cur.files))
					}, 12, 16).Role(ui.RoleHeading).Style(
						s.TextColor(t.MutedForeground), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
					)
					ui.Show(dirty, func() {
						v.lineCountsReactive(additions, deletions)
					})
				})
				ui.Show(dirty, func() {
					// The popover takes the height of what it holds, so the list
					// gets a height of its own: the rest of the popover's room
					// under the 32px title row.
					ui.ScrollView().Style(
						s.Width(s.Fill),
						s.MaxHeight(func() s.Length {
							return s.Px(min(k.Px(384), sz.Get().Height-k.Px(60)) - k.Px(34))
						}),
					).Children(func() {
						ui.Column().Role(ui.RoleList).Label(L("Changed files")).Style(
							s.Width(s.Fill), s.Padding(0, k.Px(6), k.Px(6), k.Px(6)),
						).Children(func() {
							type fileKey struct {
								path, status string
								add, del     int
							}
							ui.For(func() []protocol.DaemonGetGitDiffFile {
								if cur := g.changesSig.Get(); cur != nil {
									return cur.files
								}
								return nil
							}, func(f protocol.DaemonGetGitDiffFile) fileKey {
								return fileKey{f.Path, f.Status, int(f.Additions), int(f.Deletions)}
							}, func(f protocol.DaemonGetGitDiffFile) {
								v.gitFileRow(f)
							})
						})
					})
				})
			})
		}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: k.Px(6)})
	})
}

func (v *sessionView) gitFileRow(f protocol.DaemonGetGitDiffFile) {
	k, t := v.a.kit, v.a.kit.T
	dir, name := "", f.Path
	if i := strings.LastIndex(f.Path, "/"); i >= 0 {
		dir, name = f.Path[:i+1], f.Path[i+1:]
	}
	letter := gitStatusLetters[f.Status]
	if letter == "" && f.Status != "" {
		letter = strings.ToUpper(f.Status[:1])
	}
	ui.Row().Key(f.Path).Role(ui.RoleListItem).Label(f.Path).Tooltip(f.Status+": "+f.Path).Style(
		s.Height(k.Px(28)), s.Gap(k.Px(8)), s.PaddingX(k.Px(6)), s.Radius(k.Px(6)), s.Align(s.Center),
	).Children(func() {
		color := t.MutedForeground
		if f.Status == "deleted" {
			color = t.Removed
		}
		k.Text(letter, 12, 16).Label(f.Status).Style(
			s.Font(k.Mono), s.TextColor(color), s.Width(k.Px(12)), s.NoShrink(true),
		)
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(k.Px(6)), s.Align(s.End)).Children(func() {
			k.Text(name, 12, 16).Style(s.Font(k.Mono), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
			if dir != "" {
				k.Text(dir, 12, 16).Style(
					s.Font(k.Mono), s.TextColor(t.MutedForeground), s.SingleLine(true),
					s.Grow(1), s.Basis(0), s.MinWidth(0),
				)
			}
		})
		v.lineCounts(int(f.Additions), int(f.Deletions))
	})
}

// lineCounts is +12 −3 in the diff colours.
func (v *sessionView) lineCounts(additions, deletions int) {
	k, t := v.a.kit, v.a.kit.T
	ui.Row().Style(s.Gap(k.Px(4)), s.NoShrink(true)).Children(func() {
		k.Text("+"+itoa(additions), 12, 16).Style(s.Font(k.Mono), s.FontFeatures("tnum"), s.TextColor(t.Added))
		k.Text("−"+itoa(deletions), 12, 16).Style(s.Font(k.Mono), s.FontFeatures("tnum"), s.TextColor(t.Removed))
	})
}

// lineCountsReactive is lineCounts backed by reactive getters.
func (v *sessionView) lineCountsReactive(additions, deletions func() int) {
	k, t := v.a.kit, v.a.kit.T
	ui.Row().Style(s.Gap(k.Px(4)), s.NoShrink(true)).Children(func() {
		kit.TextOf(k, func() string { return "+" + itoa(additions()) }, 12, 16).Style(
			s.Font(k.Mono), s.FontFeatures("tnum"), s.TextColor(t.Added),
		)
		kit.TextOf(k, func() string { return "−" + itoa(deletions()) }, 12, 16).Style(
			s.Font(k.Mono), s.FontFeatures("tnum"), s.TextColor(t.Removed),
		)
	})
}

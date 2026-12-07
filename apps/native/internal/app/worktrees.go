package app

import (
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/defaults"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// The lifecycles a new worktree can have, as the Factory App words them.
var worktreeLifecycles = []struct{ value, label, description string }{
	{string(protocol.WorktreeLifecycleEphemeral), l10n.N("Ephemeral"), l10n.N("Single-session worktrees that are cleaned up automatically.")},
	{string(protocol.WorktreeLifecyclePersistent), l10n.N("Persistent"), l10n.N("Multi-session worktrees that can only be deleted manually.")},
}

func lifecycleLabel(value string) string {
	for _, l := range worktreeLifecycles {
		if l.value == value {
			return l10n.T(l.label)
		}
	}
	return L("Ephemeral")
}

// repoInfo is what the New session page knows of a Workspace's repository.
type repoInfo struct {
	loaded   bool
	git      bool
	current  string
	branches []string
	profiles []protocol.WorktreeSetupProfileSummary
	// lastProfile is the setup profile the Daemon says was used last.
	lastProfile string
}

// worktreeChoice is how a new Session is to be started: in a worktree of
// its repository or in the folder itself.
type worktreeChoice struct {
	On                         bool
	Lifecycle, Base, ProfileID string
}

// noProfile is the setup profile choice "none".
const noProfile = "none"

func (a *App) ensureWorktreeSignals() {
	np := &a.newPage
	if np.worktreeOpenSig == nil {
		np.worktreeOpenSig = ui.NewSignal(false)
	}
	if np.worktreeRevSig == nil {
		np.worktreeRevSig = ui.NewSignal(uint64(0))
	}
	if np.reposRevSig == nil {
		np.reposRevSig = ui.NewSignal(uint64(0))
	}
}

func (a *App) bumpWorktreeChoice() {
	a.ensureWorktreeSignals()
	a.newPage.worktreeRevSig.Update(func(v uint64) uint64 { return v + 1 })
}

// repoOf is the repository at path, read from the Daemon once per visit
// of the page; nil until it answers.
func (a *App) repoOf(path string) *repoInfo {
	a.ensureWorktreeSignals()
	np := &a.newPage
	_ = np.reposRevSig.Get()
	connected := a.statusSig.Get().Connected
	if path == "" || path == scratchPick || a.ctl == nil {
		return nil
	}
	np.mu.Lock()
	defer np.mu.Unlock()
	if np.repos == nil {
		np.repos = map[string]*repoInfo{}
	}
	if info, ok := np.repos[path]; ok {
		if !info.loaded {
			return nil
		}
		return info
	}
	if !connected {
		return nil
	}
	info := &repoInfo{}
	np.repos[path] = info
	go func() {
		cl, err := a.ctl.Client()
		if err != nil {
			np.mu.Lock()
			delete(np.repos, path)
			np.mu.Unlock()
			return
		}
		next := repoInfo{loaded: true}
		if res, err := cl.ListGitBranches(a.ctx, protocol.ListGitBranchesParams{Cwd: path}); err == nil && res.IsGitRepository {
			next.git, next.current, next.branches = true, res.CurrentBranch, res.Branches
			// An older Daemon has no setup profiles; the page then offers none.
			if p, err := cl.ListWorktreeSetupProfiles(a.ctx, protocol.ListWorktreeSetupProfilesParams{Cwd: path}); err == nil {
				next.profiles, next.lastProfile = p.Profiles, p.LastUsedProfileID
			}
		}
		np.mu.Lock()
		*info = next
		np.mu.Unlock()
		a.post(func() {
			a.ensureWorktreeSignals()
			np.reposRevSig.Update(func(v uint64) uint64 { return v + 1 })
		})
	}()
	return nil
}

// worktreeChoiceFor is what the page would start in the Workspace now.
func (a *App) worktreeChoiceFor(repo *repoInfo) worktreeChoice {
	a.ensureWorktreeSignals()
	np := &a.newPage
	_ = np.worktreeRevSig.Get()
	_ = a.prefsRev()
	if repo == nil || !repo.git {
		return worktreeChoice{}
	}
	ch := worktreeChoice{On: prefs.NewSessionWorktree.Get(a.prefs), Lifecycle: np.lifecycle, Base: np.base, ProfileID: np.profile}
	if np.worktreeSet {
		ch.On = np.worktree
	}
	if ch.Lifecycle == "" {
		ch.Lifecycle = prefs.WorktreeLifecycle.Get(a.prefs)
	}
	if ch.Base == "" {
		ch.Base = repo.current
	}
	if ch.ProfileID == "" {
		ch.ProfileID = repo.lastProfile
	}
	if ch.ProfileID == noProfile || !hasProfile(repo.profiles, ch.ProfileID) {
		ch.ProfileID = ""
	}
	return ch
}

func hasProfile(list []protocol.WorktreeSetupProfileSummary, id string) bool {
	for _, p := range list {
		if p.ID == id {
			return true
		}
	}
	return false
}

// apply puts the choice into the request for the Session; prompt is its
// first message, of which the Daemon names the branch.
func (ch worktreeChoice) apply(p *protocol.InitializeSessionParams, prompt string) {
	if !ch.On {
		return
	}
	yes := true
	p.Worktree = &yes
	p.WorktreeLifecycle = protocol.WorktreeLifecycle(ch.Lifecycle)
	if slug := strings.TrimSpace(prompt); slug != "" {
		if r := []rune(slug); len(r) > 200 {
			slug = string(r[:200])
		}
		p.WorktreePromptSlug = slug
	}
	if ch.Base != "" {
		p.WorktreeBaseBranch = ch.Base
		p.WorktreeBranchMode = protocol.WorktreeBranchModeCopy
	}
	p.WorktreeSetupProfileID = ch.ProfileID
}

// worktreeControl is the New session page's choice between working in the
// folder and in a new worktree, with the worktree's lifecycle, base branch
// and setup profile: the Factory App's worktree selector.
func (a *App) worktreeControl(repo func() *repoInfo, ch func() worktreeChoice) {
	a.ensureWorktreeSignals()
	k, t := a.kit, a.kit.T
	np := &a.newPage
	labelFn := func() string {
		if ch().On {
			return L("New worktree")
		}
		return L("Work locally")
	}
	iconFn := func() string {
		if ch().On {
			return "git-fork"
		}
		return "laptop"
	}
	tipFn := func() string {
		cur := ch()
		if !cur.On {
			return ""
		}
		return L("%s worktree from %s", lifecycleLabel(cur.Lifecycle), cur.Base)
	}
	tr := k.QuietTrigger(L("Worktree"), np.worktreeOpenSig).Role(ui.RoleComboBox).Tooltip(tipFn).
		OnClick(func() { np.worktreeOpenSig.Set(!np.worktreeOpenSig.Peek()) }).
		Style(
			s.Gap(k.Px(4)), s.MarginLeft(-k.Px(8)),
			s.TextColor(t.MutedForeground),
			s.Hover(s.Background(t.Muted), s.TextColor(t.Foreground)),
			s.When(np.worktreeOpenSig.Get, s.Background(t.Muted), s.TextColor(t.Foreground)),
		)
	tr.Children(func() {
		k.DynamicIcon(iconFn, 14, s.Color{})
		kit.TextOf(k, labelFn, 12, 16).Style(s.SingleLine(true))
		k.Icon("chevron-down", 12, s.Color{}).Style(s.Opacity(0.6))
	})
	pick := func(fn func()) {
		np.worktreeSet, np.worktree = true, true
		fn()
		a.bumpWorktreeChoice()
	}
	ui.PopoverBase(tr, np.worktreeOpenSig, func(p ui.Element) {
		p.Label(L("Worktree")).BaseStyle(
			s.Width(k.Px(304)), s.MarginTop(k.Px(6)),
			theme.Surface(t.Popover, t.Border, k.Px(12)),
			s.TextColor(t.PopoverForeground), s.Overflow(s.Clip),
			s.Shadow(s.BoxShadow{Y: k.Px(10), Blur: k.Px(15), Spread: -k.Px(3), Color: t.Shadow}),
		)
		ui.ScrollView().Style(s.MaxHeight(k.Px(420)), s.Shrink(1)).Children(func() {
			ui.Column().Style(s.Padding(k.Px(4))).Children(func() {
				ui.Column().Role(ui.RoleGroup).Label(L("Where to work")).Children(func() {
					a.choiceRow("local", "laptop", L("Work locally"), "", func() bool { return !ch().On }, func() {
						np.worktreeSet, np.worktree = true, false
						a.bumpWorktreeChoice()
					})
					a.choiceRow("worktree", "git-fork", L("New worktree"), "", func() bool { return ch().On }, func() {
						np.worktreeSet, np.worktree = true, true
						a.bumpWorktreeChoice()
					})
				})
				caption := func(text string) {
					ui.Box().Style(s.Height(1), s.Background(t.Border), s.Margin(k.Px(4), -k.Px(4)))
					k.Text(text, 11, 16.5).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground), s.Padding(k.Px(4), k.Px(8)))
				}
				caption(L("Lifecycle"))
				ui.Column().Role(ui.RoleGroup).Label(L("Lifecycle")).Children(func() {
					for _, lc := range worktreeLifecycles {
						l := lc
						a.choiceRow("lifecycle:"+l.value, "", l10n.T(l.label), l10n.T(l.description),
							func() bool { cur := ch(); return cur.On && cur.Lifecycle == l.value },
							func() {
								pick(func() {
									np.lifecycle = l.value
									prefs.WorktreeLifecycle.Set(a.prefs, l.value)
									a.syncPrefs()
								})
							})
					}
				})
				ui.Dynamic(func() {
					r := repo()
					if r == nil || len(r.branches) == 0 {
						return
					}
					caption(L("Base branch"))
					ui.ScrollView().Style(s.MaxHeight(k.Px(150))).Children(func() {
						ui.Column().Role(ui.RoleGroup).Label(L("Base branch")).Children(func() {
							for _, br := range r.branches {
								b := br
								note := ""
								if b == r.current {
									note = L("Current branch")
								}
								a.choiceRow("base:"+b, "git-branch", b, note,
									func() bool { cur := ch(); return cur.On && cur.Base == b },
									func() { pick(func() { np.base = b }) })
							}
						})
					})
				})
				ui.Dynamic(func() {
					r := repo()
					if r == nil || len(r.profiles) == 0 {
						return
					}
					caption(L("Setup profile"))
					ui.Column().Role(ui.RoleGroup).Label(L("Setup profile")).Children(func() {
						a.choiceRow("profile:none", "", L("Start without setup profile"), "",
							func() bool { cur := ch(); return cur.On && cur.ProfileID == "" },
							func() { pick(func() { np.profile = noProfile }) })
						for _, prof := range r.profiles {
							pr := prof
							note := ""
							if pr.Source == protocol.WorktreeSetupProfileSourceRepository {
								note = L("Shared by repository")
							}
							a.choiceRow("profile:"+pr.ID, "", pr.Name, note,
								func() bool { cur := ch(); return cur.On && cur.ProfileID == pr.ID },
								func() { pick(func() { np.profile = pr.ID }) })
						}
					})
				})
				ui.Box().Style(s.Height(1), s.Background(t.Border), s.Margin(k.Px(4), -k.Px(4)))
				defOn := func() bool {
					_ = a.prefsRev()
					return prefs.NewSessionWorktree.Get(a.prefs)
				}
				ui.Row().Tooltip(L("Whether new sessions start with worktrees enabled.")).Style(
					s.Gap(k.Px(8)), s.Padding(k.Px(6), k.Px(8)),
				).Children(func() {
					k.Text(L("Start new sessions in a worktree"), 13, 19.5).Style(s.Grow(1), s.MinWidth(0))
					k.ToggleWith(L("Start new sessions in a worktree"), defOn, nil, func() {
						prefs.NewSessionWorktree.Set(a.prefs, !prefs.NewSessionWorktree.Get(a.prefs))
						a.syncPrefs()
					})
				})
				k.Text(L("The branch is created in the new worktree when the session starts. Your current checkout stays on its branch."), 11.5, 17).Style(
					s.TextColor(t.MutedForeground), s.Padding(k.Px(2), k.Px(8), k.Px(6), k.Px(8)),
				)
			})
		})
	})
}

// choiceRow is a radio row of a popover: an icon, a label with a note under
// it, and a check when chosen.
func (a *App) choiceRow(key, icon, label, note string, checked func() bool, onClick func()) {
	k, t := a.kit, a.kit.T
	b := ui.ButtonBase().Key(key).Role(ui.RoleMenuItemRadio).Checked(checked).Label(label).OnClick(onClick).BaseStyle(
		s.Direction(s.Horizontal), s.Gap(k.Px(8)), s.Padding(k.Px(6), k.Px(8)),
		s.Radius(k.Px(6)), s.Justify(s.Start), s.Align(s.Start), s.Cursor(s.CursorPointer),
		s.TextColor(t.PopoverForeground),
		s.Hover(s.Background(t.Accent), s.TextColor(t.AccentForeground)),
		s.Focused(s.Background(t.Accent), s.TextColor(t.AccentForeground)),
	)
	if note != "" {
		b.Tooltip(note)
	}
	b.Children(func() {
		if icon != "" {
			k.Icon(icon, 14, t.MutedForeground).Style(s.MarginTop(k.Px(3)))
		}
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			k.Text(label, 13, 20).Style(s.SingleLine(true))
			if note != "" {
				k.Text(note, 11.5, 16).Style(s.TextColor(t.MutedForeground))
			}
		})
		ui.Box().Style(s.Width(k.Px(16)), s.Height(k.Px(20)), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Show(checked, func() {
				k.Icon("check", 14, s.Color{})
			})
		})
	})
}

// worktreeDialog asks before a worktree goes: archiving a Session in an
// ephemeral one, or deleting one from Settings. It shows what the
// worktree holds that would be lost, as the Factory App's does.
type worktreeDialog struct {
	openSig *ui.Signal[bool]
	revSig  *ui.Signal[uint64]
	gen     uint64
	// session is the Session to archive; nil when deleting the worktree.
	session      *sessions.Summary
	path, branch string
	// sessions is how many Sessions deleting the worktree archives.
	sessions int

	checked                   bool
	inspect                   *protocol.InspectWorktreeDeletionResult
	inspectErr                string
	deleteLocal, deleteRemote bool
	busy                      bool
	err                       string
}

func (d *worktreeDialog) init() {
	if d.openSig == nil {
		d.openSig = ui.NewSignal(false)
	}
	if d.revSig == nil {
		d.revSig = ui.NewSignal(uint64(0))
	}
}

func (d *worktreeDialog) bump() {
	d.init()
	d.revSig.Update(func(v uint64) uint64 { return v + 1 })
}

func (d *worktreeDialog) reset(sess *sessions.Summary, path, branch string, count int) uint64 {
	d.init()
	d.gen++
	d.session = sess
	d.path, d.branch, d.sessions = path, branch, count
	d.checked, d.inspect, d.inspectErr = false, nil, ""
	d.deleteLocal, d.deleteRemote = false, false
	d.busy, d.err = false, ""
	d.openSig.Set(true)
	d.bump()
	return d.gen
}

// askArchive opens the dialog for archiving a Session in an ephemeral worktree.
func (a *App) askArchive(sum sessions.Summary) {
	cp := sum
	gen := a.worktreeAsk.reset(&cp, sum.Worktree.Path, sum.Worktree.Branch, 0)
	a.inspectWorktree(sum.Worktree.Path, gen)
}

// askDeleteWorktree opens the dialog for deleting a managed worktree.
func (a *App) askDeleteWorktree(w protocol.DaemonManagedWorktree) {
	gen := a.worktreeAsk.reset(nil, w.Path, w.Branch, len(w.Sessions))
	a.inspectWorktree(w.Path, gen)
}

func (a *App) inspectWorktree(path string, gen uint64) {
	go func() {
		var res *protocol.InspectWorktreeDeletionResult
		cl, err := a.ctl.Client()
		if err == nil {
			res, err = cl.InspectWorktreeDeletion(a.ctx, protocol.InspectWorktreeDeletionParams{WorktreePath: path})
		}
		a.post(func() {
			d := &a.worktreeAsk
			if d.openSig == nil || !d.openSig.Peek() || d.gen != gen || d.path != path {
				return
			}
			d.checked = true
			if err != nil {
				d.inspectErr = err.Error()
			} else {
				d.inspect = res
			}
			d.bump()
		})
	}()
}

// unsaved is whether the worktree holds work only it has.
func (d *worktreeDialog) unsaved() bool {
	in := d.inspect
	return in != nil && (in.ChangedFiles+in.UntrackedFiles > 0 || (in.LocalOnlyCommits != nil && *in.LocalOnlyCommits > 0))
}

func (a *App) worktreeDialogView() {
	d := &a.worktreeAsk
	d.init()
	k, t := a.kit, a.kit.T
	sizeR := ui.Current().Size()

	// Escape and clicks outside close the dialog, unless deletion is running.
	ui.Watch(d.openSig.Get, func(open, prev bool) {
		if !open && prev && d.busy {
			d.openSig.Set(true)
		}
	})

	ui.DialogBase(d.openSig, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(t.Scrim))
		panel.Role(ui.RoleAlertDialog).Label(func() string {
			_ = d.revSig.Get()
			if d.session != nil {
				return L("Archive session?")
			}
			return L("Delete worktree?")
		}).BaseStyle(
			theme.Surface(t.Popover, t.Border, k.Px(12)),
			s.TextColor(t.PopoverForeground), s.Overflow(s.Clip),
			s.Shadow(s.BoxShadow{Y: k.Px(20), Blur: k.Px(25), Spread: -k.Px(5), Color: t.Shadow}),
		).Style(
			s.Width(func() s.Length { return s.Px(min(k.Px(440), sizeR.Get().Width-k.Px(32))) }),
		)
		ui.Dynamic(func() {
			_ = d.revSig.Get()
			archive := d.session != nil
			title, action := L("Delete worktree?"), L("Delete worktree")
			message := L("Deleting this worktree will also archive all associated sessions.")
			if d.sessions > 0 {
				message = L("Deleting this worktree will also archive %s.", plural(d.sessions, L("associated session"), L("associated sessions")))
			}
			if archive {
				title, action = L("Archive session?"), L("Archive")
				message = L("Archiving this session will delete its worktree.")
			}
			ui.Column().Style(s.Width(s.Fill), s.Gap(k.Px(12)), s.Padding(k.Px(16))).Children(func() {
				k.Text(title, 15, 22).Role(ui.RoleHeading).Style(s.FontWeight(s.Semibold))
				k.Text(message, 13, 20).Style(s.TextColor(t.MutedForeground))
				ui.Column().Style(s.Gap(k.Px(2)), s.Padding(k.Px(8), k.Px(10)), s.Radius(k.Px(8)), s.Background(t.Muted)).Children(func() {
					fact := func(name, value string) {
						ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Start)).Children(func() {
							k.Text(name, 12, 18).Style(s.TextColor(t.MutedForeground), s.Width(k.Px(52)), s.NoShrink(true))
							k.Text(value, 12, 18).Selectable().Style(s.Font(k.Mono), s.Grow(1), s.MinWidth(0))
						})
					}
					if d.branch != "" {
						fact(L("Branch:"), d.branch)
					}
					fact(L("Path:"), d.path)
				})
				warn := func(msg string) { k.Text(msg, 13, 20).Role(ui.RoleStatus).Style(s.TextColor(t.AttentionForeground)) }
				in := d.inspect
				switch {
				case !d.checked:
					k.Text(L("Checking current git status..."), 13, 20).Role(ui.RoleStatus).Style(s.TextColor(t.MutedForeground))
				case d.inspectErr != "":
					warn(L("Could not check this worktree for unsaved work. Anything it holds will be deleted with it."))
				case in != nil:
					var parts []string
					if in.ChangedFiles > 0 {
						parts = append(parts, plural(int(in.ChangedFiles), L("changed file"), L("changed files")))
					}
					if in.UntrackedFiles > 0 {
						parts = append(parts, plural(int(in.UntrackedFiles), L("untracked file"), L("untracked files")))
					}
					if in.LocalOnlyCommits != nil && *in.LocalOnlyCommits > 0 {
						parts = append(parts, plural(int(*in.LocalOnlyCommits), L("commit on no remote"), L("commits on no remote")))
					}
					if len(parts) > 0 {
						warn(L("Warning: this worktree has %s.", strings.Join(parts, ", ")))
						if archive && in.ChangedFiles+in.UntrackedFiles > 0 {
							k.Text(L("Droid keeps a worktree with uncommitted changes; delete it in Settings → Worktrees."), 12, 18).Style(s.TextColor(t.MutedForeground))
						}
					}
					if pr := in.PullRequest; pr != nil {
						label := L("PR %s", string(pr.State))
						if pr.Title != "" {
							label = L("PR %s: %s", string(pr.State), pr.Title)
						}
						k.Text(label, 13, 20).Style(s.TextColor(t.MutedForeground))
					}
					if in.RemoteRefsStale {
						k.Text(L("Origin could not be reached, so branch details may be out of date."), 12, 18).Style(s.TextColor(t.MutedForeground))
					}
				}
				if !archive && d.branch != "" {
					ui.Column().Style(s.Gap(k.Px(4))).Children(func() {
						a.checkRow(L("Delete local branch"), d.deleteLocal, func() {
							d.deleteLocal = !d.deleteLocal
							d.bump()
						})
						if in != nil && in.HasRemoteBranch {
							a.checkRow(L("Delete origin branch"), d.deleteRemote, func() {
								d.deleteRemote = !d.deleteRemote
								d.bump()
							})
							if d.deleteRemote && in.PullRequest != nil && in.PullRequest.State == protocol.DaemonWorktreeBranchPullRequestStateOpen {
								k.Text(L("Deleting the origin branch closes the open pull request."), 12, 18).Style(s.TextColor(t.AttentionForeground))
							}
						}
					})
				}
				if d.err != "" {
					k.Text(d.err, 13, 20).Role(ui.RoleStatus).Style(s.TextColor(t.DestructiveForeground))
				}
				ui.Row().Style(s.Gap(k.Px(8)), s.Justify(s.End)).Children(func() {
					k.SmallButton(kit.Outline, L("Cancel"), "").Disabled(d.busy).OnClick(func() {
						d.openSig.Set(false)
					})
					disabled := d.busy || !d.checked
					a.dangerButton(action, func() bool { return disabled }, func() {
						d.busy, d.err = true, ""
						d.bump()
						if archive {
							sum := *d.session
							go a.archiveConfirmed(sum)
						} else {
							go a.deleteWorktree(d.path, d.deleteLocal, d.deleteRemote, d.unsaved())
						}
					})
				})
			})
		})
	})
}

// dangerButton is the action that deletes: solid red with white text, so
// it stands out from Cancel beside it.
func (a *App) dangerButton(label string, disabled func() bool, onClick func()) ui.Element {
	k, t := a.kit, a.kit.T
	b := ui.ButtonBase().Label(label).BaseStyle(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Height(k.Px(32)), s.PaddingX(k.Px(12)), s.Radius(k.Px(8)), s.Cursor(s.CursorPointer),
		s.Background(t.Destructive),
		s.Hover(s.Background(t.Destructive.Alpha(0.88))),
		s.Disabled(s.Background(t.Destructive.Alpha(0.5))),
	)
	if disabled != nil {
		b.Disabled(disabled)
	}
	if onClick != nil {
		b.OnClick(onClick)
	}
	b.Children(func() {
		k.Text(label, 13, 20).Style(s.FontWeight(s.Medium), s.TextColor(t.OnFill))
	})
	return b
}

// checkRow is a checkbox with its label.
func (a *App) checkRow(label string, on bool, onClick func()) {
	k, t := a.kit, a.kit.T
	b := ui.ButtonBase().Role(ui.RoleCheckBox).Checked(on).Label(label).OnClick(onClick).BaseStyle(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(k.Px(8)), s.Justify(s.Start), s.Cursor(s.CursorPointer),
	)
	b.Children(func() {
		boxStyle := []s.Attr{
			s.Width(k.Px(16)), s.Height(k.Px(16)), s.Radius(k.Px(4)), theme.Border(t.Border),
			s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		}
		if on {
			boxStyle = append(boxStyle, s.Background(t.Primary), theme.Border(t.Primary))
		}
		ui.Box().Style(boxStyle...).Children(func() {
			if on {
				k.Icon("check", 12, t.PrimaryForeground)
			}
		})
		k.Text(label, 13, 20)
	})
}

func (a *App) archiveConfirmed(sum sessions.Summary) {
	gen := a.worktreeAsk.gen
	err := a.archive(sum)
	a.post(func() {
		d := &a.worktreeAsk
		if d.openSig == nil || !d.openSig.Peek() || d.gen != gen {
			return
		}
		d.busy = false
		if err != nil {
			d.err = err.Error()
			d.bump()
			return
		}
		d.openSig.Set(false)
		d.bump()
	})
}

// deleteWorktree has the Daemon delete a worktree it manages, forcing it
// when the user saw what it holds and confirmed.
func (a *App) deleteWorktree(path string, local, remote, force bool) {
	gen := a.worktreeAsk.gen
	var res *protocol.CleanupWorktreeResult
	cl, err := a.ctl.Client()
	if err == nil {
		res, err = cl.CleanupWorktree(a.ctx, protocol.CleanupWorktreeParams{WorktreePath: path, DeleteLocalBranch: &local, DeleteRemoteBranch: &remote, Force: &force})
	}
	msg := ""
	switch {
	case err != nil:
		msg = L("Failed to delete worktree: %s", err.Error())
	case res.PreservedReason == protocol.DaemonWorktreePreservedReasonUncommittedChanges:
		msg = L("Worktree was kept: it holds uncommitted changes. Commit or stash them, or remove it with git worktree remove --force.")
	case !res.WorktreeRemoved:
		msg = L("Worktree could not be removed. Remove it manually with git worktree remove.")
	}
	notice := ""
	if err == nil && res.WorktreeRemoved && len(res.Warnings) > 0 {
		notice = L("Worktree deleted with warnings: %s", strings.Join(res.Warnings, "; "))
	}
	go a.reloadList()
	a.post(func() {
		d := &a.worktreeAsk
		mw := &a.settings.worktrees
		mw.init()
		mw.readAt = time.Time{}
		mw.noticeSig.Set(notice)
		a.loadManagedWorktrees(true)
		if d.openSig != nil && d.openSig.Peek() && d.gen == gen {
			d.busy = false
			if msg != "" {
				d.err = msg
				d.bump()
				return
			}
			d.openSig.Set(false)
			d.bump()
		}
		if r := a.Route(); msg == "" && res != nil && r.Name == "session" {
			for _, id := range res.ArchivedSessionIDs {
				if id == r.SessionID {
					a.Go(Route{Name: "home"})
				}
			}
		}
	})
}

// managedWorktrees is Settings → Worktrees' list, read when the tab shows.
type managedWorktrees struct {
	readAt     time.Time
	loadingSig *ui.Signal[bool]
	listSig    *ui.Signal[[]protocol.DaemonManagedWorktree]
	errSig     *ui.Signal[string]
	noticeSig  *ui.Signal[string]
}

func (m *managedWorktrees) init() {
	if m.loadingSig == nil {
		m.loadingSig = ui.NewSignal(false)
	}
	if m.listSig == nil {
		m.listSig = ui.NewSignalFunc[[]protocol.DaemonManagedWorktree](nil, nil)
	}
	if m.errSig == nil {
		m.errSig = ui.NewSignal("")
	}
	if m.noticeSig == nil {
		m.noticeSig = ui.NewSignal("")
	}
}

func (a *App) loadManagedWorktrees(force bool) {
	m := &a.settings.worktrees
	m.init()
	if m.loadingSig.Peek() || (!force && !m.readAt.IsZero() && time.Since(m.readAt) < 30*time.Second) || a.ctl == nil {
		return
	}
	m.loadingSig.Set(true)
	m.readAt = time.Now()
	go func() {
		var res *protocol.ListManagedWorktreesResult
		cl, err := a.ctl.Client()
		if err == nil {
			res, err = cl.ListManagedWorktrees(a.ctx, protocol.ListManagedWorktreesParams{})
		}
		a.post(func() {
			m.loadingSig.Set(false)
			if err != nil {
				m.readAt = time.Time{}
				m.errSig.Set(l10n.N("Failed to load managed worktrees."))
				return
			}
			m.errSig.Set("")
			m.listSig.Set(res.Worktrees)
		})
	}()
}

// worktreesTab is Settings → Worktrees: where the Daemon puts worktrees,
// how many ephemeral ones it keeps, and the ones it manages.
func (a *App) worktreesTab() {
	k, t := a.kit, a.kit.T
	m := &a.settings.worktrees
	m.init()
	ui.Current().Post(func() { a.loadManagedWorktrees(false) })

	k.Text(L("Worktrees let a session work on its own checkout and branch, beside your own. Droid makes and cleans them up; these settings are shared with the droid CLI and the Factory App on this computer."), 13, 19.5).Style(
		s.TextColor(t.MutedForeground), s.MarginTop(-k.Px(16)),
	)

	ui.Show(func() bool { return a.sessionDefaults() != nil }, func() {
		const custom = "custom…"
		dirValue := func() string {
			if dv := a.sessionDefaults(); dv != nil {
				return dv.WorktreeDirectory
			}
			return ""
		}
		dirOptions := func() []kit.Option {
			dv := a.sessionDefaults()
			base := "~/.factory"
			if dv != nil && dv.UserFactoryDir != "" {
				base = dv.UserFactoryDir
			}
			defaultDir := strings.TrimSuffix(base, "/") + "/worktrees"
			opts := []kit.Option{{Value: "", Label: L("Default (%s)", defaultDir)}}
			if dv != nil && dv.WorktreeDirectory != "" {
				opts = append(opts, kit.Option{Value: dv.WorktreeDirectory, Label: L("Custom: %s", dv.WorktreeDirectory)})
			}
			if !a.following() {
				opts = append(opts, kit.Option{Value: custom, Label: L("Custom…")})
			}
			return opts
		}
		limitValue := func() string {
			limit := 0
			if dv := a.sessionDefaults(); dv != nil {
				limit = dv.WorktreeAutoDeleteLimit
			}
			if limit == 0 {
				limit = defaultWorktreeLimit
			}
			return strconv.Itoa(limit)
		}
		var limitOpts []kit.Option
		for _, n := range []int{5, 10, 15, 20, 30, 50, 100} {
			if n == defaultWorktreeLimit {
				limitOpts = append(limitOpts, kit.Option{Value: strconv.Itoa(n), Label: L("%d worktrees (default)", n)})
				continue
			}
			limitOpts = append(limitOpts, kit.Option{Value: strconv.Itoa(n), Label: L("%d worktrees", n)})
		}

		k.SettingGroup(L("Worktree settings"), "",
			func() {
				k.SettingRow(L("Worktree directory"), L("Choose a custom parent directory for local worktrees."), func() {
					k.FieldSelectWith(L("Worktree directory"), dirValue, dirOptions, nil, func(next string) {
						if next == custom {
							go func() {
								if dir := a.pickFolder(L("Choose a worktree directory")); dir != "" {
									a.post(func() {
										if dv := a.sessionDefaults(); dv != nil {
											a.saveDefaults(*dv, defaults.Patch{WorktreeDirectory: &dir})
										}
									})
								}
							}()
							return
						}
						if dv := a.sessionDefaults(); dv != nil {
							a.saveDefaults(*dv, defaults.Patch{WorktreeDirectory: &next})
						}
					})
				}, nil)
			},
			func() {
				k.SettingRow(L("Ephemeral worktrees limit"), L("Droid deletes old ephemeral worktrees to stay within this limit. It keeps one that is in use, holds uncommitted changes or unpublished commits, or has an open pull request, and never deletes the local branch."), func() {
					k.FieldSelectWith(L("Ephemeral worktrees limit"), limitValue, func() []kit.Option { return limitOpts }, nil, func(next string) {
						if dv := a.sessionDefaults(); dv != nil {
							n, _ := strconv.Atoi(next)
							a.saveDefaults(*dv, defaults.Patch{WorktreeAutoDeleteLimit: &n})
						}
					})
				}, nil)
			},
		)

		ui.Show(func() bool { return m.noticeSig.Get() != "" }, func() {
			kit.TextOf(k, m.noticeSig, 13, 20).Role(ui.RoleStatus).Style(s.TextColor(t.AttentionForeground))
		})

		ui.Dynamic(func() {
			list := m.listSig.Get()
			errMsg := m.errSig.Get()
			loading := m.loadingSig.Get()
			var ephemeral, persistent int
			for _, w := range list {
				if w.Lifecycle == protocol.WorktreeLifecyclePersistent {
					persistent++
				} else {
					ephemeral++
				}
			}
			footer := L("Factory-managed worktrees on this computer.")
			if len(list) > 0 {
				footer += L(" Ephemeral · %d, Persistent · %d.", ephemeral, persistent)
			}
			rows := []func(){}
			switch {
			case errMsg != "":
				rows = append(rows, func() { k.SettingRow(l10n.T(errMsg), "", nil, nil) })
			case list == nil && loading:
				rows = append(rows, func() { k.SettingRow(L("Loading worktrees…"), "", nil, nil) })
			case len(list) == 0:
				rows = append(rows, func() { k.SettingRow(L("No Factory-managed worktrees."), "", nil, nil) })
			}
			for _, item := range list {
				w := item
				rows = append(rows, func() {
					title := w.Branch
					if title == "" {
						title = sessions.WorkspaceLabel(w.Path)
					}
					desc := sessions.WorkspaceLabel(w.RepoRoot) + " · " + lifecycleLabel(string(w.Lifecycle)) + " · " + plural(len(w.Sessions), L("session"), L("sessions"))
					if w.IsClean != nil && !*w.IsClean {
						desc += L(" · uncommitted changes")
					}
					k.SettingRowWith(func() {
						ui.Row().Style(s.Gap(k.Px(6))).Children(func() {
							k.Icon("git-branch", 14, t.MutedForeground)
							k.Text(title, 14, 20).Role(ui.RoleHeading).Style(s.FontWeight(s.Medium), s.SingleLine(true), s.Shrink(1))
						})
					}, desc, func() {
						k.SmallButton(kit.Ghost, L("Delete"), "trash").Label(L("Delete worktree %s", title)).OnClick(func() {
							a.askDeleteWorktree(w)
						})
					}, func() {
						k.Text(w.Path, 12, 18).Selectable().Style(s.Font(k.Mono), s.TextColor(t.MutedForeground))
					})
				})
			}
			k.SettingGroup(L("Managed worktrees"), footer, rows...)
		})
	}, func() {
		k.Text(L("Loading worktree settings…"), 14, 20).Style(s.TextColor(t.MutedForeground))
	})
}

// defaultWorktreeLimit is the Daemon's worktreeAutoDeleteLimit when unset.
const defaultWorktreeLimit = 15

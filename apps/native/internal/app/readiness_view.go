package app

import (
	"cmp"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/internal/readiness"
	"github.com/kkkk2323/droi/apps/native/pkg/dashkit"
	"github.com/kkkk2323/droi/apps/native/pkg/drafts"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

const (
	readinessFilterAll = iota
	readinessFilterFailed
	readinessFilterPassed
	readinessFilterSkipped
)

type readinessCriterionModal struct {
	workspace string
	item      readiness.CriterionResult
}

// readinessState holds reactive state and local cache for the Agent Readiness page.
type readinessState struct {
	mu           sync.Mutex
	cache        *readiness.Cache
	seenMsgs     map[string]int
	scanGen      uint64
	lastOpenedWS string

	reposSig      *ui.Signal[[]readiness.RepoSnapshot]
	reposRevSig   *ui.Signal[uint64]
	loadingSig    *ui.Signal[bool]
	startingSig   *ui.Signal[string]
	errSig        *ui.Signal[string]
	filterSig     *ui.Signal[int]
	expanded      *ui.Set[readiness.Category]
	modalOpenSig  *ui.Signal[bool]
	modalDataSig  *ui.Signal[readinessCriterionModal]
	captureRevSig *ui.Signal[uint64]
}

func (rs *readinessState) init(cacheFile string) {
	rs.mu.Lock()
	if rs.cache == nil {
		rs.cache = readiness.OpenCache(cacheFile)
	}
	if rs.seenMsgs == nil {
		rs.seenMsgs = map[string]int{}
	}
	rs.mu.Unlock()

	if rs.reposSig == nil {
		rs.reposSig = ui.NewSignalFunc[[]readiness.RepoSnapshot](nil, nil)
	}
	if rs.reposRevSig == nil {
		rs.reposRevSig = ui.NewSignal[uint64](0)
	}
	if rs.loadingSig == nil {
		rs.loadingSig = ui.NewSignal(false)
	}
	if rs.startingSig == nil {
		rs.startingSig = ui.NewSignal("")
	}
	if rs.errSig == nil {
		rs.errSig = ui.NewSignal("")
	}
	if rs.filterSig == nil {
		rs.filterSig = ui.NewSignal(readinessFilterAll)
	}
	if rs.expanded == nil {
		rs.expanded = ui.NewSet[readiness.Category]()
	}
	if rs.modalOpenSig == nil {
		rs.modalOpenSig = ui.NewSignal(false)
	}
	if rs.modalDataSig == nil {
		rs.modalDataSig = ui.NewSignalFunc(readinessCriterionModal{}, nil)
	}
	if rs.captureRevSig == nil {
		rs.captureRevSig = ui.NewSignal[uint64](0)
	}
}

// maybeCaptureReadiness inspects a loaded Session's messages for a
// readiness_store tool call and records its report in the local cache.
func (a *App) maybeCaptureReadiness(sessionID string) {
	if a.ctl == nil || sessionID == "" {
		return
	}
	st := a.ctl.Store().Session(sessionID)
	if st == nil || st.WorkingState() != protocol.DroidWorkingStateIdle {
		return
	}
	msgs := st.Messages()
	rs := &a.readiness
	rs.mu.Lock()
	if rs.cache == nil {
		rs.cache = readiness.OpenCache(a.cfg.ReadinessFile)
	}
	if rs.seenMsgs == nil {
		rs.seenMsgs = map[string]int{}
	}
	prev := rs.seenMsgs[sessionID]
	if len(msgs) == 0 || prev == len(msgs) {
		rs.mu.Unlock()
		return
	}
	rs.seenMsgs[sessionID] = len(msgs)
	cache := rs.cache
	rs.mu.Unlock()

	if prev > 0 && prev < len(msgs) {
		msgs = msgs[prev:]
	}
	rep, ok := readiness.ExtractFromMessages(msgs, sessionID)
	if !ok || rep == nil {
		return
	}

	ws := ""
	if sum := findSummary(a.rawListed(), sessionID); sum != nil {
		if sum.RepoRoot != "" {
			ws = sum.RepoRoot
		} else if sum.Cwd != "" && !sessions.IsScratch(sum.Tags) {
			ws = sum.Cwd
		}
	}
	if ws == "" {
		return
	}
	if !a.following() {
		if root := readiness.FindRepoRoot(ws); root != "" {
			ws = root
		}
	}
	if cache.Record(ws, rep) {
		a.post(func() {
			rs.init(a.cfg.ReadinessFile)
			rs.captureRevSig.Update(func(n uint64) uint64 { return n + 1 })
			if a.routeSig.Peek().Name == "readiness" {
				a.refreshReadiness()
			}
		})
	}
}

type workspaceEntry struct {
	path  string
	label string
}

// collectReadinessWorkspaces gathers unique non-scratch workspaces known from
// Sessions, plus any explicitly requested route workspace.
func (a *App) collectReadinessWorkspaces(listed []sessions.Summary, extraWS string) []workspaceEntry {
	seen := map[string]bool{}
	var out []workspaceEntry
	add := func(raw, label string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		clean := filepath.Clean(raw)
		if seen[clean] {
			return
		}
		seen[clean] = true
		if label == "" {
			label = filepath.Base(clean)
		}
		out = append(out, workspaceEntry{path: clean, label: label})
	}

	if extraWS != "" {
		add(extraWS, "")
	}
	for _, w := range a.recentWorkspaces(listed) {
		add(w.Path, w.Label)
	}
	for _, s := range listed {
		if sessions.IsScratch(s.Tags) {
			continue
		}
		if s.RepoRoot != "" {
			add(s.RepoRoot, "")
		} else if s.Cwd != "" {
			add(s.Cwd, "")
		}
	}
	return out
}

// refreshReadiness scans local .factory/readiness-report.json files and the
// local cache for every known Workspace off the UI thread.
func (a *App) refreshReadiness() {
	rs := &a.readiness
	rs.init(a.cfg.ReadinessFile)
	r := a.routeSig.Peek()
	entries := a.collectReadinessWorkspaces(a.listedNow(), r.Workspace)
	readDisk := !a.following()

	rs.mu.Lock()
	rs.scanGen++
	gen := rs.scanGen
	cache := rs.cache
	rs.mu.Unlock()

	rs.loadingSig.Set(true)
	go func() {
		snaps := make([]readiness.RepoSnapshot, 0, len(entries))
		seenRoot := map[string]bool{}
		for _, e := range entries {
			snap := cache.LoadForWorkspace(e.path, e.label, readDisk)
			key := snap.RepoRoot
			if key == "" {
				key = snap.Workspace
			}
			if seenRoot[key] {
				continue
			}
			seenRoot[key] = true
			snaps = append(snaps, snap)
		}
		slices.SortStableFunc(snaps, func(x, y readiness.RepoSnapshot) int {
			if x.HasReport != y.HasReport {
				if x.HasReport {
					return -1
				}
				return 1
			}
			if x.HasReport && y.HasReport {
				if c := cmp.Compare(y.Score.OverallPercent, x.Score.OverallPercent); c != 0 {
					return c
				}
			}
			return cmp.Compare(strings.ToLower(x.Label), strings.ToLower(y.Label))
		})
		a.post(func() {
			rs.mu.Lock()
			stale := rs.scanGen != gen
			rs.mu.Unlock()
			if stale {
				return
			}
			rs.reposSig.Set(snaps)
			rs.reposRevSig.Update(func(n uint64) uint64 { return n + 1 })
			rs.loadingSig.Set(false)
			a.ensureReadinessExpanded(a.routeSig.Peek().Workspace, snaps)
		})
	}()
}

// ensureReadinessExpanded opens the first category with failing criteria (or
// the first category overall) when entering a repository detail view.
func (a *App) ensureReadinessExpanded(ws string, snaps []readiness.RepoSnapshot) {
	if ws == "" {
		return
	}
	rs := &a.readiness
	if rs.lastOpenedWS == ws {
		return
	}
	snap, ok := findReadinessSnapshot(snaps, ws)
	if !ok || !snap.HasReport {
		return
	}
	rs.lastOpenedWS = ws
	rs.expanded.Clear()
	for _, cat := range snap.Score.Categories {
		if cat.Failed > 0 {
			rs.expanded.Add(cat.ID)
			return
		}
	}
	if len(snap.Score.Categories) > 0 {
		rs.expanded.Add(snap.Score.Categories[0].ID)
	}
}

func findReadinessSnapshot(snaps []readiness.RepoSnapshot, ws string) (readiness.RepoSnapshot, bool) {
	clean := filepath.Clean(strings.TrimSpace(ws))
	for _, s := range snaps {
		if filepath.Clean(s.Workspace) == clean || (s.RepoRoot != "" && filepath.Clean(s.RepoRoot) == clean) {
			return s, true
		}
	}
	return readiness.RepoSnapshot{}, false
}

// startReadinessSession creates a new Session in workspace and sends prompt
// (such as "/readiness-report" or "/readiness-fix ...") as its first message.
func (a *App) startReadinessSession(workspace, prompt string) {
	rs := &a.readiness
	rs.init(a.cfg.ReadinessFile)
	if strings.TrimSpace(workspace) == "" || rs.startingSig.Peek() != "" {
		return
	}
	rs.errSig.Set("")
	rs.startingSig.Set(workspace)

	p := protocol.InitializeSessionParams{}
	if dv := a.sessionDefaults(); dv != nil {
		p.ModelID = dv.ModelID
		p.ReasoningEffort = protocol.ReasoningEffort(dv.ReasoningEffort)
		p.InteractionMode = protocol.DroidInteractionMode(dv.InteractionMode)
		p.AutonomyLevel = protocol.AutonomyLevel(dv.AutonomyLevel)
	}

	go func() {
		fail := func(msg string) {
			a.post(func() {
				rs.startingSig.Set("")
				rs.errSig.Set(msg)
			})
		}
		cl, err := a.ctl.Client()
		if err != nil {
			fail(err.Error())
			return
		}
		cwd, err := a.validWorkspace(cl, workspace)
		if err != nil {
			fail(err.Error())
			return
		}
		p.Cwd = cwd
		res, err := a.ctl.InitializeSession(a.ctx, p)
		if err != nil {
			fail(err.Error())
			return
		}
		a.pending.Set(res.SessionID, drafts.PendingPrompt{Text: prompt})
		go a.refreshList()
		a.post(func() {
			rs.startingSig.Set("")
			a.Go(Route{Name: "session", SessionID: res.SessionID})
		})
	}()
}

func readinessCriterionFixPrompt(c readiness.CriterionResult) string {
	return fmt.Sprintf("/readiness-fix Focus specifically on fixing the %q (%s) criterion.", c.Criterion.Name, c.Criterion.ID)
}

func readinessLevelTone(level int) dashkit.Tone {
	switch {
	case level >= 4:
		return dashkit.ToneGreen
	case level >= 3:
		return dashkit.ToneAccent
	case level >= 2:
		return dashkit.ToneWarning
	default:
		return dashkit.ToneDanger
	}
}

func readinessRateTone(pct float64) dashkit.Tone {
	switch {
	case pct >= 80:
		return dashkit.ToneGreen
	case pct >= 50:
		return dashkit.ToneAccent
	case pct >= 25:
		return dashkit.ToneWarning
	default:
		return dashkit.ToneDanger
	}
}

func readinessTierLabel(t readiness.Tier) string {
	switch t {
	case readiness.TierBasic:
		return L("BASIC")
	case readiness.TierIntermediate:
		return L("INTERMEDIATE")
	default:
		return L("ADVANCED")
	}
}

func readinessTierTone(t readiness.Tier) dashkit.Tone {
	switch t {
	case readiness.TierBasic:
		return dashkit.ToneSecondary
	case readiness.TierIntermediate:
		return dashkit.ToneAccent
	default:
		return dashkit.ToneWarning
	}
}

func (a *App) readinessPage() {
	k := a.kit
	u := dashkit.New(k)
	rs := &a.readiness
	rs.init(a.cfg.ReadinessFile)

	c := ui.Current()
	c.Post(func() { a.refreshReadiness() })

	// Refresh when listed sessions or captured reports change.
	ui.Watch(func() uint64 {
		_ = a.allListed()
		_ = a.routeSig.Get().Workspace
		return rs.captureRevSig.Get()
	}, func(_, _ uint64) {
		c.Post(func() { a.refreshReadiness() })
	})

	ui.Column().Role(ui.RoleGroup).Label(L("Agent Readiness")).Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Background(u.P.Bg),
	).Children(func() {
		ui.Row().DragWindow().Style(
			s.Height(k.Px(44)), s.NoShrink(true), s.PaddingX(k.Px(8)), s.Align(s.Center),
		).Children(func() {
			ui.Show(a.narrowSig, func() {
				a.openSessionsButton()
			})
		})

		ui.ScrollView().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill), s.MaxWidth(k.Px(920)), s.AlignSelf(s.Center),
				s.Gap(k.Px(16)), s.Padding(k.Px(4), k.Px(28), k.Px(48), k.Px(28)),
			).Children(func() {
				ui.Show(func() bool { return rs.errSig.Get() != "" }, func() {
					ui.Row().Role(ui.RoleAlert).Style(
						s.Padding(k.Px(10), k.Px(12)), s.Radius(k.Px(8)),
						s.Background(u.P.Danger.Alpha(0.1)), s.Align(s.Center), s.Gap(k.Px(8)),
					).Children(func() {
						k.Icon("circle-alert", 14, u.P.Danger)
						kit.TextOf(k, rs.errSig.Get, 12, 18).Style(s.TextColor(u.P.Danger), s.Grow(1))
						k.IconButton("x", L("Dismiss"), 24).OnClick(func() { rs.errSig.Set("") })
					})
				})

				ui.DynamicOn(func() string {
					return a.routeSig.Get().Workspace
				}, func(ws string) {
					if ws == "" {
						a.readinessOverview(u)
					} else {
						a.readinessDetail(u, ws)
					}
				})
			})
		})

		a.readinessCriterionDialog(u)
	})
}

func (a *App) readinessOverview(u dashkit.Look) {
	k := a.kit
	rs := &a.readiness

	// Page header.
	ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(10)), s.Wrap(true)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(k.Px(2))).Children(func() {
			k.Text(L("Agent Readiness"), 20, 26).Role(ui.RoleHeading).Style(
				s.FontWeight(s.Semibold), s.LetterSpacing(-0.3), s.TextColor(u.P.Text),
			)
			k.Text(L("Local repository readiness scores from .factory/readiness-report.json and Droid sessions."), 12, 18).Style(
				s.TextColor(u.P.Secondary),
			)
		})
		ui.Row().Style(s.Gap(k.Px(6)), s.NoShrink(true), s.Align(s.Center)).Children(func() {
			if !a.following() {
				u.PushButton(L("Analyze folder…"), L("Analyze folder…"), false, func() {
					go func() {
						paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: L("Choose a repository"), Directory: true})
						if err == nil && len(paths) > 0 {
							a.post(func() {
								a.startReadinessSession(paths[0], "/readiness-report")
							})
						}
					}()
				})
			}
			u.PushButton(L("Refresh"), L("Refresh readiness reports"), false, func() {
				a.refreshReadiness()
			}).Disabled(func() bool { return rs.loadingSig.Get() })
		})
	})

	ui.DynamicOn(rs.reposRevSig.Get, func(uint64) {
		repos := rs.reposSig.Peek()
		summary := readiness.Summarize(repos)

		// Summary metric strip matching Factory App overview cards.
		levelVal := "—"
		levelSub := ""
		levelTone := dashkit.ToneSecondary
		if summary.HasOrgLevel {
			info := readiness.LevelInfo(summary.OrgLevel)
			levelVal = fmt.Sprintf("Level %d", summary.OrgLevel)
			levelSub = l10n.T(info.Name)
			levelTone = readinessLevelTone(summary.OrgLevel)
		}
		avgVal := "—"
		avgTone := dashkit.ToneSecondary
		if summary.TrackedCount > 0 {
			avgVal = fmt.Sprintf("%d%%", int(math.Round(summary.AvgPassRate)))
			avgTone = readinessRateTone(summary.AvgPassRate)
		}
		updatedVal := L("Never")
		if summary.LastUpdated > 0 {
			updatedVal = relativeTime(time.UnixMilli(summary.LastUpdated), a.cfg.Now())
		}

		u.MetricStrip([]dashkit.MetricView{
			{
				Title: L("Overall Level"),
				Value: levelVal,
				Sub:   levelSub,
				Note:  L("Across tracked repos"),
				Tone:  levelTone,
			},
			{
				Title: L("Repositories Tracked"),
				Value: fmt.Sprintf("%d / %d", summary.TrackedCount, summary.TotalCount),
				Note:  L("Workspaces with reports"),
				Tone:  dashkit.TonePrimary,
			},
			{
				Title: L("Average Pass Rate"),
				Value: avgVal,
				Note:  L("Measured built-in criteria"),
				Tone:  avgTone,
			},
			{
				Title: L("Last Updated"),
				Value: updatedVal,
				Note:  L("Most recent local evaluation"),
				Tone:  dashkit.ToneSecondary,
			},
		})

		// Category breakdown card across tracked repositories.
		if summary.TrackedCount > 0 {
			u.SectionHead(L("CATEGORY BREAKDOWN"), L("Average pass rate across tracked repositories"), nil)
			u.Card().Children(func() {
				ui.Column().Style(s.Padding(k.Px(14), k.Px(16)), s.Gap(k.Px(10))).Children(func() {
					for _, cat := range readiness.Categories {
						has := summary.CategoryHasData[cat.ID]
						rate := summary.CategoryPassRates[cat.ID]
						tone := dashkit.ToneTrack
						pctText := "—"
						if has {
							tone = readinessRateTone(rate)
							pctText = fmt.Sprintf("%d%%", int(math.Round(rate)))
						}
						ui.Row().Key(string(cat.ID)).Style(s.Align(s.Center), s.Gap(k.Px(12))).Children(func() {
							u.Text(l10n.T(cat.Name), 12).Style(
								s.Width(k.Px(180)), s.NoShrink(true), s.SingleLine(true), s.TextColor(u.P.Text),
							)
							u.Meter(rate, tone, 6, -1)
							u.Text(pctText, 12).Style(
								s.Width(k.Px(42)), s.NoShrink(true), s.TextAlign(s.End),
								s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.TextColor(u.Tone(dashkit.PrimaryTone(tone))),
							)
						})
					}
				})
			})
		}

		// Repositories table card.
		u.SectionHead(L("REPOSITORIES"), fmt.Sprintf("%d", len(repos)), nil)
		if len(repos) == 0 {
			u.Card().Children(func() {
				ui.Column().Role(ui.RoleStatus).Style(
					s.Align(s.Center), s.Justify(s.Center), s.Gap(k.Px(8)), s.Padding(k.Px(32), k.Px(20)),
				).Children(func() {
					k.Icon("shield-check", 28, u.P.Faint)
					u.Text(L("No workspaces found yet"), 14).Style(s.FontWeight(s.Semibold), s.TextColor(u.P.Text))
					u.Text(L("Open a project in a Session or run /readiness-report in any repository to see its readiness score here."), 12).Style(
						s.TextColor(u.P.Secondary), s.TextAlign(s.Center), s.MaxWidth(k.Px(440)),
					)
				})
			})
			return
		}

		u.Card().Children(func() {
			for i, repo := range repos {
				if i > 0 {
					u.Hairline()
				}
				r := repo
				targetWS := r.RepoRoot
				if targetWS == "" {
					targetWS = r.Workspace
				}
				startingThis := func() bool { return rs.startingSig.Get() == targetWS }

				ui.Row().Key(targetWS).Style(
					s.Align(s.Center), s.Gap(k.Px(12)), s.Padding(k.Px(10), k.Px(14)),
				).Children(func() {
					// Level badge
					badgeLabel := "—"
					badgeTone := dashkit.ToneSecondary
					if r.HasReport {
						badgeLabel = fmt.Sprintf("L%d", r.Score.Level)
						badgeTone = readinessLevelTone(r.Score.Level)
					}
					ui.Box().Style(s.Width(k.Px(36)), s.NoShrink(true), s.Align(s.Center)).Children(func() {
						u.Badge(dashkit.Badge{Label: badgeLabel, Tone: badgeTone}, false)
					})

					// Repository name + path (clickable to open detail)
					ui.ButtonBase().Label(r.Label).OnClick(func() {
						a.Go(Route{Name: "readiness", Workspace: targetWS})
					}).Style(
						s.Direction(s.Vertical), s.Grow(1), s.MinWidth(0), s.Align(s.Start),
						s.Padding(k.Px(2), k.Px(4)), s.Radius(k.Px(6)),
						s.Cursor(s.CursorPointer), s.Hover(s.Background(u.P.Hover)),
					).Children(func() {
						u.Text(r.Label, 13).Style(s.FontWeight(s.Medium), s.TextColor(u.P.Text), s.SingleLine(true))
						u.Text(a.shownPath(targetWS), 11).Style(s.TextColor(u.P.Tertiary), s.SingleLine(true))
					})

					// Progress bar + score
					if r.HasReport {
						pct := r.Score.OverallPercent
						tone := readinessRateTone(pct)
						ui.Row().Style(s.Width(k.Px(150)), s.NoShrink(true), s.Align(s.Center), s.Gap(k.Px(8))).Children(func() {
							u.Meter(pct, tone, 5, -1)
							u.Text(fmt.Sprintf("%d%%", int(math.Round(pct))), 12).Style(
								s.Width(k.Px(36)), s.NoShrink(true), s.TextAlign(s.End),
								s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.TextColor(u.P.Text),
							)
						})
						updated := "—"
						if r.Report != nil && r.Report.CreatedAt > 0 {
							updated = relativeTime(time.UnixMilli(r.Report.CreatedAt), a.cfg.Now())
						}
						u.Text(updated, 11).Style(
							s.Width(k.Px(74)), s.NoShrink(true), s.TextAlign(s.End),
							s.TextColor(u.P.Tertiary), s.FontFeatures("tnum"), s.SingleLine(true),
						)
						u.PushButton(L("View"), L("View %s", r.Label), false, func() {
							a.Go(Route{Name: "readiness", Workspace: targetWS})
						})
						u.PushButton(L("Refresh"), L("Re-run readiness report for %s", r.Label), false, func() {
							a.startReadinessSession(targetWS, "/readiness-report")
						}).Disabled(startingThis)
					} else {
						u.Text(L("Not evaluated"), 11).Style(
							s.Width(k.Px(150)), s.NoShrink(true), s.TextColor(u.P.Tertiary), s.SingleLine(true),
						)
						u.PushButton(L("Analyze"), L("Analyze %s", r.Label), true, func() {
							a.startReadinessSession(targetWS, "/readiness-report")
						}).Disabled(startingThis)
					}
				})
			}
		})
	})
}

func (a *App) readinessDetail(u dashkit.Look, ws string) {
	k := a.kit
	rs := &a.readiness

	ui.DynamicOn(rs.reposRevSig.Get, func(uint64) {
		repos := rs.reposSig.Peek()
		snap, found := findReadinessSnapshot(repos, ws)
		label := filepath.Base(filepath.Clean(ws))
		targetWS := filepath.Clean(ws)
		if found {
			label = snap.Label
			if snap.RepoRoot != "" {
				targetWS = snap.RepoRoot
			} else if snap.Workspace != "" {
				targetWS = snap.Workspace
			}
		}
		startingThis := func() bool { return rs.startingSig.Get() == targetWS }

		// Top breadcrumb & actions row.
		ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(8)), s.Wrap(true)).Children(func() {
			k.Button(kit.Ghost, 28, false, L("Back to Agent Readiness")).OnClick(func() {
				a.Go(Route{Name: "readiness"})
			}).Children(func() {
				k.Icon("chevron-left", 14, u.P.Secondary)
				u.Text(L("Agent Readiness"), 12).Style(s.TextColor(u.P.Secondary), s.FontWeight(s.Medium))
			})
			ui.Spacer()
			u.PushButton(L("Reload"), L("Reload local report"), false, func() {
				a.refreshReadiness()
			}).Disabled(func() bool { return rs.loadingSig.Get() })
			u.PushButton(L("Run Report"), L("Run /readiness-report"), !snap.HasReport, func() {
				a.startReadinessSession(targetWS, "/readiness-report")
			}).Disabled(startingThis)
			if snap.HasReport && snap.Score.FailedCount > 0 {
				u.PushButton(L("Fix Gaps"), L("Run /readiness-fix"), true, func() {
					a.startReadinessSession(targetWS, "/readiness-fix")
				}).Disabled(startingThis)
			}
		})

		if !snap.HasReport || snap.Report == nil {
			u.Card().Children(func() {
				ui.Column().Role(ui.RoleStatus).Style(
					s.Align(s.Center), s.Justify(s.Center), s.Gap(k.Px(10)), s.Padding(k.Px(36), k.Px(24)),
				).Children(func() {
					k.Icon("shield-check", 30, u.P.Faint)
					u.Text(label, 16).Style(s.FontWeight(s.Semibold), s.TextColor(u.P.Text))
					u.Text(L("No local readiness report found for this repository yet. Run /readiness-report to evaluate all 84 criteria."), 12).Style(
						s.TextColor(u.P.Secondary), s.TextAlign(s.Center), s.MaxWidth(k.Px(460)),
					)
					u.Text(readiness.LocalReportPath(targetWS), 11).Style(
						s.Font(k.Mono), s.TextColor(u.P.Tertiary),
					)
					u.PushButton(L("Run /readiness-report"), L("Run /readiness-report"), true, func() {
						a.startReadinessSession(targetWS, "/readiness-report")
					}).Disabled(startingThis)
				})
			})
			return
		}

		sc := snap.Score
		rep := snap.Report
		lvlTone := readinessLevelTone(sc.Level)
		lvlColor := u.Tone(lvlTone)

		// Hero score card matching Factory App's repository detail header.
		u.Card().Children(func() {
			ui.Column().Style(s.Padding(k.Px(18), k.Px(20)), s.Gap(k.Px(16))).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(16)), s.Wrap(true)).Children(func() {
					// Level badge square
					ui.Column().Style(
						s.Width(k.Px(68)), s.Height(k.Px(68)), s.NoShrink(true),
						s.Radius(k.Px(12)), s.Background(lvlColor.Alpha(0.12)),
						theme.Border(lvlColor.Alpha(0.3)),
						s.Align(s.Center), s.Justify(s.Center), s.Gap(k.Px(1)),
					).Children(func() {
						u.Text(L("LEVEL"), 10).Style(s.FontWeight(s.Semibold), s.LetterSpacing(0.6), s.TextColor(lvlColor))
						u.Text(fmt.Sprintf("%d", sc.Level), 26).Style(
							s.FontWeight(s.Bold), s.FontFeatures("tnum"), s.TextColor(lvlColor),
						)
					})

					// Title + level name + description + metadata
					ui.Column().Style(s.Grow(1), s.MinWidth(k.Px(240)), s.Gap(k.Px(4))).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(8)), s.Wrap(true)).Children(func() {
							u.Text(label, 18).Role(ui.RoleHeading).Style(
								s.FontWeight(s.Semibold), s.LetterSpacing(-0.3), s.TextColor(u.P.Text),
							)
							u.Badge(dashkit.Badge{
								Label: fmt.Sprintf("Level %d · %s", sc.Level, l10n.T(sc.LevelName)),
								Tone:  lvlTone,
							}, false)
							if rep.Source == "local" {
								u.Badge(dashkit.Badge{Label: ".factory", Tone: dashkit.ToneSecondary}, true)
							} else if rep.Source == "cache" {
								u.Badge(dashkit.Badge{Label: L("Session cache"), Tone: dashkit.ToneSecondary}, true)
							}
						})
						u.Text(l10n.T(sc.LevelDescription), 12).Style(s.TextColor(u.P.Secondary))

						metaParts := []string{}
						if rep.Branch != "" {
							metaParts = append(metaParts, rep.Branch)
						}
						if rep.CommitHash != "" {
							short := rep.CommitHash
							if len(short) > 8 {
								short = short[:8]
							}
							metaParts = append(metaParts, short)
						}
						if rep.ModelUsed != nil && rep.ModelUsed.ID != "" {
							metaParts = append(metaParts, rep.ModelUsed.ID)
						}
						if rep.CreatedAt > 0 {
							metaParts = append(metaParts, L("Updated %s", relativeTime(time.UnixMilli(rep.CreatedAt), a.cfg.Now())))
						}
						if len(metaParts) > 0 {
							u.Text(strings.Join(metaParts, "  ·  "), 11).Style(
								s.Font(k.Mono), s.TextColor(u.P.Tertiary), s.SingleLine(true),
							)
						}
					})
				})

				// Overall progress bar with Level 1..5 markers.
				ui.Column().Style(s.Gap(k.Px(6))).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(8))).Children(func() {
						u.Text(L("%d%% of criteria passing", int(math.Round(sc.OverallPercent))), 13).Style(
							s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.TextColor(u.P.Text),
						)
						u.Text(L("%d passed · %d failed · %d skipped", sc.PassedCount, sc.FailedCount, sc.SkippedCount), 11).Style(
							s.FontFeatures("tnum"), s.TextColor(u.P.Secondary),
						)
						ui.Spacer()
						if sc.HasNextLevel && sc.ChecksForNextLevel > 0 {
							u.Text(L("%d more checks to Level %d", sc.ChecksForNextLevel, sc.NextLevel), 11).Style(
								s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.TextColor(u.P.Accent),
							)
						}
					})
					ui.Row().Style(s.Height(k.Px(14)), s.Align(s.Center), s.NoShrink(true)).Children(func() {
						u.Meter(sc.OverallPercent, lvlTone, 8, -1)
					})
					ui.Row().Style(s.Justify(s.SpaceBetween)).Children(func() {
						for lvl := 1; lvl <= 5; lvl++ {
							col := u.P.Tertiary
							weight := s.Regular
							if lvl <= sc.Level {
								col = u.P.Text
								weight = s.Medium
							}
							u.Text(fmt.Sprintf("L%d", lvl), 10).Style(
								s.FontWeight(weight), s.FontFeatures("tnum"), s.TextColor(col),
							)
						}
					})
				})
			})
		})

		// Pass rate by category + Level breakdown side-by-side (wraps cleanly on narrow screens).
		ui.Row().Style(s.Gap(k.Px(14)), s.Wrap(true), s.Align(s.Stretch)).Children(func() {
			// Pass Rate by Category
			ui.Column().Style(s.Grow(3), s.Basis(k.Px(380)), s.MinWidth(k.Px(260)), s.Gap(k.Px(6))).Children(func() {
				u.SectionHead(L("PASS RATE BY CATEGORY"), "", nil)
				u.Card().Style(s.Grow(1)).Children(func() {
					ui.Column().Style(s.Padding(k.Px(12), k.Px(14)), s.Gap(k.Px(8))).Children(func() {
						for _, cat := range sc.Categories {
							if cat.Custom {
								continue
							}
							catID := cat.ID
							tone := dashkit.ToneTrack
							pctStr := "—"
							if cat.HasRate {
								tone = readinessRateTone(cat.PassRate)
								pctStr = fmt.Sprintf("%d%%", int(math.Round(cat.PassRate)))
							}
							ui.ButtonBase().Key(string(catID)).Label(l10n.T(cat.Name)).OnClick(func() {
								rs.expanded.Add(catID)
							}).Style(
								s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(k.Px(10)),
								s.Padding(k.Px(3), k.Px(4)), s.Radius(k.Px(6)),
								s.Cursor(s.CursorPointer), s.Hover(s.Background(u.P.Hover)),
							).Children(func() {
								u.Text(l10n.T(cat.Name), 12).Style(
									s.Width(k.Px(156)), s.NoShrink(true), s.SingleLine(true), s.TextColor(u.P.Text),
								)
								u.Meter(cat.PassRate, tone, 5, -1)
								u.Text(pctStr, 11).Style(
									s.Width(k.Px(34)), s.NoShrink(true), s.TextAlign(s.End),
									s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.TextColor(u.Tone(dashkit.PrimaryTone(tone))),
								)
							})
						}
					})
				})
			})

			// Level breakdown & discovered apps / local history
			ui.Column().Style(s.Grow(2), s.Basis(k.Px(280)), s.MinWidth(k.Px(240)), s.Gap(k.Px(6))).Children(func() {
				u.SectionHead(L("LEVEL BREAKDOWN"), "", nil)
				u.Card().Style(s.Grow(1)).Children(func() {
					ui.Column().Style(s.Padding(k.Px(12), k.Px(14)), s.Gap(k.Px(9))).Children(func() {
						for _, lb := range sc.LevelBreakdowns {
							tone := dashkit.ToneTrack
							pctStr := "—"
							if lb.Count > 0 {
								tone = readinessRateTone(lb.Percent)
								pctStr = fmt.Sprintf("%d%%", int(math.Round(lb.Percent)))
							}
							ui.Row().Key(lb.Level).Style(s.Align(s.Center), s.Gap(k.Px(8))).Children(func() {
								u.Text(fmt.Sprintf("L%d %s", lb.Level, l10n.T(lb.Name)), 12).Style(
									s.Width(k.Px(114)), s.NoShrink(true), s.SingleLine(true), s.TextColor(u.P.Text),
								)
								u.Meter(lb.Percent, tone, 5, -1)
								u.Text(pctStr, 11).Style(
									s.Width(k.Px(34)), s.NoShrink(true), s.TextAlign(s.End),
									s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.TextColor(u.P.Secondary),
								)
							})
						}
						if len(rep.Apps) > 0 {
							u.Hairline()
							u.Caps(L("APPLICATIONS (%d)", len(rep.Apps)))
							appKeys := make([]string, 0, len(rep.Apps))
							for p := range rep.Apps {
								appKeys = append(appKeys, p)
							}
							slices.Sort(appKeys)
							for _, ap := range appKeys {
								info := rep.Apps[ap]
								ui.Column().Key(ap).Style(s.Gap(k.Px(1))).Children(func() {
									u.Text(ap, 11).Style(s.Font(k.Mono), s.FontWeight(s.Medium), s.TextColor(u.P.Text), s.SingleLine(true))
									if info.Description != "" {
										u.Text(info.Description, 11).Style(s.TextColor(u.P.Tertiary), s.SingleLine(true))
									}
								})
							}
						}
					})
				})
			})
		})

		// Criteria sections header + status filter.
		u.SectionHead(L("CRITERIA"), fmt.Sprintf("%d", sc.MeasuredCount), func() {
			u.Segmented(rs.filterSig, []string{
				L("All"),
				L("Failed (%d)", sc.FailedCount),
				L("Passed (%d)", sc.PassedCount),
				L("Skipped (%d)", sc.SkippedCount),
			}, L("Filter criteria"), "", false)
		})

		// Expandable category sections matching Factory App's criteria-sections.webp.
		ui.DynamicOn(func() int {
			return rs.filterSig.Get()
		}, func(filter int) {
			ui.Column().Style(s.Gap(k.Px(10))).Children(func() {
				for _, cat := range sc.Categories {
					c := cat
					items := filterCriteria(c.Items, filter)
					if filter != readinessFilterAll && len(items) == 0 {
						continue
					}
					a.readinessCategoryCard(u, targetWS, c, items, filter != readinessFilterAll)
				}
			})
		})
	})
}

func statusSortRank(st readiness.Status) int {
	switch st {
	case readiness.StatusFailed:
		return 0
	case readiness.StatusPassed:
		return 1
	case readiness.StatusSkipped:
		return 2
	default:
		return 3
	}
}

func filterCriteria(items []readiness.CriterionResult, filter int) []readiness.CriterionResult {
	var out []readiness.CriterionResult
	for _, it := range items {
		switch filter {
		case readinessFilterAll:
			out = append(out, it)
		case readinessFilterFailed:
			if it.Status == readiness.StatusFailed {
				out = append(out, it)
			}
		case readinessFilterPassed:
			if it.Status == readiness.StatusPassed {
				out = append(out, it)
			}
		case readinessFilterSkipped:
			if it.Status == readiness.StatusSkipped {
				out = append(out, it)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b readiness.CriterionResult) int {
		return cmp.Compare(statusSortRank(a.Status), statusSortRank(b.Status))
	})
	return out
}

func (a *App) readinessCategoryCard(u dashkit.Look, ws string, cat readiness.CategoryResult, items []readiness.CriterionResult, forceOpen bool) {
	k := a.kit
	rs := &a.readiness
	isOpen := func() bool {
		return forceOpen || rs.expanded.Has(cat.ID)
	}

	u.Card().Key(string(cat.ID)).Children(func() {
		// Collapsible section header
		ui.ButtonBase().Label(l10n.T(cat.Name)).Expanded(isOpen).OnClick(func() {
			if forceOpen {
				return
			}
			rs.expanded.Toggle(cat.ID)
		}).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(k.Px(8)),
			s.Padding(k.Px(12), k.Px(14)), s.Cursor(s.CursorPointer),
			s.Hover(s.Background(u.P.Hover)),
		).Children(func() {
			ui.Show(isOpen, func() {
				k.Icon("chevron-down", 14, u.P.Secondary)
			}, func() {
				k.Icon("chevron-right", 14, u.P.Secondary)
			})
			u.Text(l10n.T(cat.Name), 13).Style(s.FontWeight(s.Semibold), s.TextColor(u.P.Text))
			u.Text(fmt.Sprintf("%d/%d", cat.Passed, cat.Measured), 11).Style(
				s.FontFeatures("tnum"), s.TextColor(u.P.Tertiary),
			)
			ui.Spacer()
			if cat.Complete {
				u.Badge(dashkit.Badge{Label: L("COMPLETE"), Tone: dashkit.ToneGreen}, true)
			} else if cat.HasRate {
				u.Badge(dashkit.Badge{
					Label: fmt.Sprintf("%d%%", int(math.Round(cat.PassRate))),
					Tone:  readinessRateTone(cat.PassRate),
				}, true)
			} else {
				u.Badge(dashkit.Badge{Label: "N/A", Tone: dashkit.ToneSecondary}, true)
			}
		})

		ui.Show(isOpen, func() {
			u.Hairline()
			ui.Column().Style(s.Padding(k.Px(6), k.Px(8)), s.Gap(k.Px(4))).Children(func() {
				for _, item := range items {
					it := item
					a.readinessCriterionRow(u, ws, it)
				}
			})
		})
	})
}

func (a *App) readinessCriterionRow(u dashkit.Look, ws string, item readiness.CriterionResult) {
	k := a.kit
	rs := &a.readiness

	iconName := "circle-dashed"
	iconTone := dashkit.ToneTertiary
	scoreTone := dashkit.ToneSecondary
	switch item.Status {
	case readiness.StatusPassed:
		iconName = "circle-check"
		iconTone = dashkit.ToneGreen
		scoreTone = dashkit.ToneGreen
	case readiness.StatusFailed:
		iconName = "circle-x"
		iconTone = dashkit.ToneDanger
		scoreTone = dashkit.ToneDanger
	case readiness.StatusSkipped:
		iconName = "circle-slash"
		iconTone = dashkit.ToneTertiary
		scoreTone = dashkit.ToneTertiary
	}

	tier := readiness.TierOf(item.Criterion.Level)
	ui.ButtonBase().Key(item.Criterion.ID).Label(item.Criterion.Name).OnClick(func() {
		rs.modalDataSig.Set(readinessCriterionModal{workspace: ws, item: item})
		rs.modalOpenSig.Set(true)
	}).Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(k.Px(10)),
		s.Padding(k.Px(8), k.Px(10)), s.Radius(k.Px(8)),
		s.Cursor(s.CursorPointer), s.Hover(s.Background(u.P.Hover)),
	).Children(func() {
		k.Icon(iconName, 15, u.Tone(iconTone))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(k.Px(2))).Children(func() {
			u.Text(item.Criterion.Name, 13).Style(s.FontWeight(s.Medium), s.TextColor(u.P.Text), s.SingleLine(true))
			sub := item.Rationale
			if sub == "" {
				sub = item.Criterion.Description
			}
			if sub != "" {
				u.Text(sub, 11).Style(s.TextColor(u.P.Secondary), s.SingleLine(true))
			}
		})
		u.Badge(dashkit.Badge{Label: readinessTierLabel(tier), Tone: readinessTierTone(tier)}, true)
		u.Text(item.ScoreLabel(), 12).Style(
			s.Width(k.Px(40)), s.NoShrink(true), s.TextAlign(s.End),
			s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.TextColor(u.Tone(scoreTone)),
		)
	})
}

func (a *App) readinessCriterionDialog(u dashkit.Look) {
	k := a.kit
	rs := &a.readiness

	k.Dialog(rs.modalOpenSig, L("Criterion details"), func(panel ui.Element) {
		panel.Style(s.Width(k.Px(480)), s.MaxWidth(k.Px(520)), s.Gap(k.Px(14)))
		ui.DynamicOn(func() readinessCriterionModal {
			return rs.modalDataSig.Get()
		}, func(data readinessCriterionModal) {
			it := data.item
			if it.Criterion.ID == "" {
				return
			}
			tier := readiness.TierOf(it.Criterion.Level)
			scoreTone := dashkit.ToneSecondary
			statusLabel := L("Not measured")
			switch it.Status {
			case readiness.StatusPassed:
				scoreTone = dashkit.ToneGreen
				statusLabel = L("Passed")
			case readiness.StatusFailed:
				scoreTone = dashkit.ToneDanger
				statusLabel = L("Failed")
			case readiness.StatusSkipped:
				scoreTone = dashkit.ToneTertiary
				statusLabel = L("Skipped")
			}

			ui.Column().Style(s.Gap(k.Px(6))).Children(func() {
				u.Text(it.Criterion.Name, 16).Role(ui.RoleHeading).Style(
					s.FontWeight(s.Semibold), s.TextColor(u.P.Text),
				)
				ui.Row().Style(s.Gap(k.Px(6)), s.Wrap(true), s.Align(s.Center)).Children(func() {
					u.Badge(dashkit.Badge{Label: readinessTierLabel(tier), Tone: readinessTierTone(tier)}, true)
					u.Badge(dashkit.Badge{Label: fmt.Sprintf("%s · %s", statusLabel, it.ScoreLabel()), Tone: scoreTone}, true)
					u.Badge(dashkit.Badge{Label: fmt.Sprintf("Level %d", it.Criterion.Level), Tone: dashkit.ToneSecondary}, true)
					scopeLabel := L("Repository")
					if it.Criterion.Scope == readiness.ScopeApplication {
						scopeLabel = L("Application")
					}
					u.Badge(dashkit.Badge{Label: scopeLabel, Tone: dashkit.ToneSecondary}, true)
				})
			})

			if it.Criterion.Description != "" {
				u.Text(it.Criterion.Description, 13).Style(s.TextColor(u.P.Secondary))
			}

			ui.Column().Style(
				s.Padding(k.Px(10), k.Px(12)), s.Radius(k.Px(8)),
				s.Background(u.P.Bg), theme.Border(u.P.Line), s.Gap(k.Px(4)),
			).Children(func() {
				u.Caps(L("EVALUATION RATIONALE"))
				reason := it.Rationale
				if reason == "" {
					reason = L("No rationale recorded for this criterion.")
				}
				u.Text(reason, 12).Style(s.TextColor(u.P.Text))
			})

			ui.Row().Style(s.Justify(s.End), s.Gap(k.Px(8))).Children(func() {
				u.PushButton(L("Close"), L("Close"), false, func() {
					rs.modalOpenSig.Set(false)
				})
				if !it.Custom && (it.Status == readiness.StatusFailed || it.Status == readiness.StatusUnmeasured) && data.workspace != "" {
					u.PushButton(L("Fix with Droid"), L("Fix %s", it.Criterion.Name), true, func() {
						rs.modalOpenSig.Set(false)
						a.startReadinessSession(data.workspace, readinessCriterionFixPrompt(it))
					})
				}
			})
		})
	})
}

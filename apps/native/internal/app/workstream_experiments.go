package app

import (
	"cmp"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
)

// The Experiments of a task (ADR 0043), in the Tasks tab: the files the
// task links, which the Host reads. Agents write them with their own file
// tools, which tells the Host nothing, so the tab reads them again while it
// shows them.

const experimentLink = "experiment"

// The statuses the autoresearch skill writes.
const (
	experimentBaseline  = "baseline"
	experimentKept      = "kept"
	experimentRunning   = "running"
	experimentQueued    = "queued"
	experimentDiscarded = "discarded"
)

// experimentLinks counts the Experiments task links.
func experimentLinks(task gateway.WorkstreamTask) int {
	n := 0
	for _, l := range task.Links {
		if l.Type == experimentLink {
			n++
		}
	}
	return n
}

func experimentStatusTitle(status string) string {
	switch status {
	case experimentBaseline:
		return L("Baseline")
	case experimentKept:
		return L("Kept")
	case experimentRunning:
		return L("Running")
	case experimentQueued:
		return L("Queued")
	case experimentDiscarded:
		return L("Discarded")
	}
	return status
}

// experimentPlace orders the statuses as a reader looks for them: what the
// run is measured against, what it gained, what is under way, what is to
// come, and last what was tried and dropped. A status a newer skill writes
// goes before the dropped ones.
func experimentPlace(status string) int {
	switch status {
	case experimentBaseline:
		return 0
	case experimentKept:
		return 1
	case experimentRunning:
		return 2
	case experimentQueued:
		return 3
	case experimentDiscarded:
		return 5
	}
	return 4
}

// sortedExperiments is list in the order the tab shows it: by
// experimentPlace, the kept ones by rank, and by id within that.
func sortedExperiments(list []gateway.WorkstreamExperiment) []gateway.WorkstreamExperiment {
	out := slices.Clone(list)
	rank := func(e gateway.WorkstreamExperiment) int {
		if e.Rank == nil {
			return math.MaxInt
		}
		return *e.Rank
	}
	slices.SortStableFunc(out, func(a, b gateway.WorkstreamExperiment) int {
		return cmp.Or(
			cmp.Compare(experimentPlace(a.Status), experimentPlace(b.Status)),
			cmp.Compare(rank(a), rank(b)),
			cmp.Compare(a.ID, b.ID),
		)
	})
	return out
}

// metricNumber is v as the tab writes it: with the metric's decimals when it
// names them, else with up to two, and three significant digits for a value
// under a hundredth.
func metricNumber(v float64, decimals *int) string {
	if decimals != nil {
		return strconv.FormatFloat(v, 'f', min(*decimals, 6), 64)
	}
	if v != 0 && math.Abs(v) < 0.01 {
		return strconv.FormatFloat(v, 'g', 3, 64)
	}
	text := strconv.FormatFloat(v, 'f', 2, 64)
	if strings.Contains(text, ".") {
		text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}
	return text
}

// metricValue is v in m's unit: "$0.42" for usd, "97.5%" for percent, the
// unit after the number for any other; "" for no value.
func metricValue(m gateway.WorkstreamExperimentMetric, v *float64) string {
	if v == nil {
		return ""
	}
	n := metricNumber(*v, m.Decimals)
	switch strings.ToLower(m.Unit) {
	case "usd":
		if strings.HasPrefix(n, "-") {
			return "−$" + n[1:]
		}
		return "$" + n
	case "percent":
		return n + "%"
	case "":
		return n
	}
	return n + " " + m.Unit
}

// metricDelta is m's change against the baseline as the skill records it:
// percent, or percentage points for a metric in percent; "" for none.
func metricDelta(m gateway.WorkstreamExperimentMetric) string {
	if m.Delta == nil {
		return ""
	}
	n := metricNumber(math.Abs(*m.Delta), nil)
	sign := "+"
	switch {
	case *m.Delta < 0:
		sign = "−"
	case *m.Delta == 0:
		sign = ""
	}
	if strings.EqualFold(m.Unit, "percent") {
		return sign + n + " pp"
	}
	return sign + n + "%"
}

// How a metric's value stands against its baseline.
const (
	standingUnknown = iota
	standingBetter
	standingWorse
	// standingNoise is a change no larger than the measured noise, or none.
	standingNoise
)

// metricStanding judges m's value against its baseline by its direction; a
// metric without both, or with a direction other than min and max, cannot be
// judged.
func metricStanding(m gateway.WorkstreamExperimentMetric) int {
	var diff float64
	switch {
	case m.Value != nil && m.Baseline != nil:
		diff = *m.Value - *m.Baseline
		if m.Noise != nil && math.Abs(diff) <= *m.Noise {
			return standingNoise
		}
	case m.Delta != nil:
		diff = *m.Delta
	default:
		return standingUnknown
	}
	if diff == 0 {
		return standingNoise
	}
	switch m.Direction {
	case "min":
		diff = -diff
	case "max":
	default:
		return standingUnknown
	}
	if diff > 0 {
		return standingBetter
	}
	return standingWorse
}

// breaksLimit reports that m's value is past its limit: above it for a
// metric that should fall, below it for one that should rise.
func breaksLimit(m gateway.WorkstreamExperimentMetric) bool {
	if m.Value == nil || m.Limit == nil {
		return false
	}
	switch m.Direction {
	case "min":
		return *m.Value > *m.Limit
	case "max":
		return *m.Value < *m.Limit
	}
	return false
}

// keyMetrics are the metrics a row shows: the ones the skill marked key, or
// the first when it marked none.
func keyMetrics(e gateway.WorkstreamExperiment) []gateway.WorkstreamExperimentMetric {
	var out []gateway.WorkstreamExperimentMetric
	for _, m := range e.Metrics {
		if m.Key {
			out = append(out, m)
		}
	}
	if len(out) == 0 && len(e.Metrics) > 0 {
		out = e.Metrics[:1]
	}
	return out
}

// experimentsCache is what the window last read of one task's Experiments.
type experimentsCache struct {
	at      time.Time
	have    bool
	reading bool
	unavail bool
	err     string
	gen     uint64
	found   gateway.WorkstreamExperiments
}

func experimentsKey(wsID, taskID string) string { return wsID + "\x00" + taskID }

// loadExperiments reads the Experiments task taskID of wsID links, unless it
// did within the panel's poll interval.
func (a *App) loadExperiments(wsID, taskID string, force bool) {
	ws := &a.workstreams
	gw := a.cfg.Gateway
	if gw == nil || wsID == "" || taskID == "" {
		return
	}
	ws.ensure()
	key := experimentsKey(wsID, taskID)
	ec := ws.experiments[key]
	if ec == nil {
		ec = &experimentsCache{}
		ws.experiments[key] = ec
	}
	if ec.reading || (!force && ec.have && a.cfg.Now().Sub(ec.at) < panelPollInterval) {
		return
	}
	ec.reading = true
	ec.gen++
	gen := ec.gen
	ws.bumpExperimentsVer()
	go func() {
		found, err := gw.WorkstreamExperiments(a.ctx, wsID, taskID)
		a.post(func() {
			if ec.gen != gen {
				return
			}
			ec.reading, ec.have, ec.at = false, true, a.cfg.Now()
			switch {
			case errors.Is(err, gateway.ErrNotFound):
				ec.unavail, ec.err, ec.found = true, "", gateway.WorkstreamExperiments{}
			case err != nil:
				ec.unavail, ec.err = false, L("Could not load experiments: %s", err)
			default:
				ec.unavail, ec.err, ec.found = false, "", found
			}
			ws.bumpExperimentsVer()
		})
	}()
}

// experimentsOf is the window's last read of a task's Experiments, tracked.
func (a *App) experimentsOf(wsID, taskID string) experimentsCache {
	ws := &a.workstreams
	ws.ensure()
	ws.experimentsVerSig.Get()
	if ec := ws.experiments[experimentsKey(wsID, taskID)]; ec != nil {
		return *ec
	}
	return experimentsCache{}
}

// experimentsShown reports that task's Experiments are open in the tab: as
// the user left them, else open while the run goes on.
func (a *App) experimentsShown(wsID string, task gateway.WorkstreamTask) bool {
	ws := &a.workstreams
	ws.ensure()
	ws.experimentsVerSig.Get()
	if open, set := ws.experimentsOpen[experimentsKey(wsID, task.ID)]; set {
		return open
	}
	return task.Status == "in_progress" || task.Status == "in_review"
}

// pollExperiments reads again the Experiments the Tasks tab shows.
func (a *App) pollExperiments(wsID string) {
	for _, task := range a.workstreams.tasks.list {
		if experimentLinks(task) > 0 && ui.Untrack(func() bool { return a.experimentsShown(wsID, task) }) {
			a.loadExperiments(wsID, task.ID, false)
		}
	}
}

// experimentsSection is a task's Experiments inside its card: a line that
// counts them and opens them, then one row for each.
func (a *App) experimentsSection(wsID string, task gateway.WorkstreamTask) {
	k, t := a.kit, a.kit.T
	ws := &a.workstreams
	ws.ensure()
	key := experimentsKey(wsID, task.ID)
	links := experimentLinks(task)
	shown := func() bool { return a.experimentsShown(wsID, task) }
	read := func() experimentsCache { return a.experimentsOf(wsID, task.ID) }

	ui.Watch(shown, func(open, _ bool) {
		if open {
			a.loadExperiments(wsID, task.ID, false)
		}
	})

	count := L("%d experiments", links)
	if links == 1 {
		count = L("1 experiment")
	}
	ui.Column().Key("experiments:"+task.ID).Style(
		s.Gap(k.Px(4)), s.MarginTop(k.Px(5)), s.PaddingTop(k.Px(5)),
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(t.Border.Alpha(0.45)),
	).Children(func() {
		ui.ButtonBase().Label(L("Experiments of %s", task.ID)).Expanded(shown).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start), s.Gap(k.Px(5)), s.Height(k.Px(20)),
			s.PaddingX(k.Px(4)), s.MarginLeft(-k.Px(4)), s.Radius(k.Px(4)),
			s.Cursor(s.CursorPointer), s.Hover(s.Background(t.Muted)),
		).OnClick(func() {
			ws.experimentsOpen[key] = !ui.Untrack(shown)
			ws.bumpExperimentsVer()
		}).Children(func() {
			k.DynamicIcon(func() string {
				if shown() {
					return "chevron-down"
				}
				return "chevron-right"
			}, 12, t.MutedForeground)
			k.Icon("flask-conical", 12, t.MutedForeground)
			k.Text(count, k.Dense(11, 12), 16).Style(s.TextColor(t.MutedForeground), s.FontWeight(s.Medium))
			kit.TextOf(k, func() string {
				kept := 0
				for _, e := range read().found.Experiments {
					if e.Status == experimentKept {
						kept++
					}
				}
				if kept == 0 {
					return ""
				}
				return L("%d kept", kept)
			}, k.Dense(11, 12), 16).Style(s.TextColor(t.Success))
		})

		ui.Show(shown, func() {
			ui.Dynamic(func() {
				ec := read()
				note := func(text string) {
					k.Text(text, k.Dense(11, 12), k.Dense(16, 18)).Role(ui.RoleStatus).Style(s.TextColor(t.MutedForeground), s.PaddingX(k.Px(2)))
				}
				switch {
				case !ec.have:
					note(L("Loading experiments…"))
					return
				case ec.unavail:
					note(L("The computer this workstream runs on has an older Droi that cannot read experiments. Update Droi there to see them."))
					return
				case ec.err != "" && len(ec.found.Experiments) == 0:
					note(ec.err)
					return
				}
				all := ec.found.Experiments
				hideDiscarded := ws.experimentsHideDiscarded[key]
				if len(all) > 0 {
					a.experimentsSummary(key, all, hideDiscarded)
				}
				visible := all
				if hideDiscarded {
					visible = nil
					for _, e := range all {
						if e.Status != experimentDiscarded {
							visible = append(visible, e)
						}
					}
				}
				ui.Column().Role(ui.RoleList).Label(L("Experiments of %s", task.ID)).Style(s.Gap(k.Px(1))).Children(func() {
					for _, e := range sortedExperiments(visible) {
						a.experimentRow(wsID, e)
					}
				})
				if n := len(ec.found.Unreadable); n > 0 {
					var why []string
					for _, u := range ec.found.Unreadable {
						why = append(why, u.Path+": "+u.Reason)
					}
					text := L("%d linked files are not experiments", n)
					if n == 1 {
						text = L("1 linked file is not an experiment")
					}
					ui.Row().Role(ui.RoleStatus).Label(text).Tooltip(strings.Join(why, "\n")).Style(s.Gap(k.Px(5)), s.Align(s.Center), s.PaddingX(k.Px(2))).Children(func() {
						k.Icon("triangle-alert", 11, t.AttentionForeground)
						k.Text(text, k.Dense(11, 12), 16).Style(s.TextColor(t.AttentionForeground))
					})
				}
			})
		})
	})
}

// experimentsSummary is the headline of a task's Experiments: the best of the
// run or that nothing beats the baseline, the Hide discarded switch when
// there is one, and the total spent when the files record any cost.
func (a *App) experimentsSummary(key string, all []gateway.WorkstreamExperiment, hidden bool) {
	k, t := a.kit, a.kit.T
	ws := &a.workstreams
	ws.ensure()

	var best *gateway.WorkstreamExperiment
	attempts, discarded := 0, 0
	var spent float64
	haveSpent := false
	for i := range all {
		e := &all[i]
		if e.Status != experimentBaseline {
			attempts++
		}
		if e.Status == experimentDiscarded {
			discarded++
		}
		if e.CostUSD != nil {
			spent += *e.CostUSD
			haveSpent = true
		}
		if e.Status == experimentKept {
			if best == nil || (e.Rank != nil && (best.Rank == nil || *e.Rank < *best.Rank)) {
				best = e
			}
		}
	}

	ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(8)), s.Wrap(true), s.PaddingX(k.Px(2))).Children(func() {
		headline := L("Nothing beats the baseline")
		if best != nil {
			headline = L("Best of %d", max(attempts, 1))
		}
		head := k.Text(headline, k.Dense(11, 12), k.Dense(16, 18)).Style(
			s.FontWeight(s.Medium), s.TextColor(t.Foreground),
		)
		if best != nil {
			head.Tooltip(cmp.Or(best.Title, best.ID))
		}
		if discarded > 0 {
			ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(4))).Children(func() {
				k.Text(L("Hide discarded"), k.Dense(11, 12), k.Dense(16, 18)).Style(s.TextColor(t.MutedForeground))
				a.experimentsHideSwitch(func() bool { return hidden }, func() {
					ws.experimentsHideDiscarded[key] = !ws.experimentsHideDiscarded[key]
					ws.bumpExperimentsVer()
				})
			})
		}
		if haveSpent {
			cost := metricValue(gateway.WorkstreamExperimentMetric{Unit: "usd"}, &spent)
			k.Text(L("Spent %s", cost), k.Dense(11, 12), k.Dense(16, 18)).Style(
				s.FontFeatures("tnum"), s.TextColor(t.MutedForeground),
			)
		}
	})
}

// experimentsHideSwitch is the compact Hide discarded switch: the knob moves
// without an animation, so it sits still with reduced motion too.
func (a *App) experimentsHideSwitch(on func() bool, onToggle func()) {
	k, t := a.kit, a.kit.T
	b := ui.ButtonBase().Role(ui.RoleSwitch).Label(L("Hide discarded")).Checked(on).BaseStyle(
		s.Width(k.Px(26)), s.Height(k.Px(14)), s.Radius(k.Px(7)),
		s.BorderWidth(1), s.BorderColor(t.Border), s.Background(t.Input),
		s.Checked(s.Background(t.Tint), s.BorderColor(t.Tint)),
		s.Cursor(s.CursorPointer),
	).OnClick(onToggle)
	b.Children(func() {
		ui.Box().Style(
			s.Width(k.Px(10)), s.Height(k.Px(10)), s.Radius(k.Px(5)), s.Background(t.OnFill),
			s.Position(s.Absolute), s.Top(k.Px(1)),
			s.Left(func() float32 {
				if on() {
					return k.Px(13)
				}
				return k.Px(1)
			}),
		)
	})
}

// experimentRow is one Experiment: its id, title and status, then its key
// metrics with their change against the baseline. A click opens its file.
func (a *App) experimentRow(wsID string, e gateway.WorkstreamExperiment) {
	k, t := a.kit, a.kit.T
	status := experimentStatusTitle(e.Status)
	statusColor := t.MutedForeground
	switch e.Status {
	case experimentKept:
		statusColor = t.Success
	case experimentRunning:
		statusColor = t.Info
	}
	if e.Status == experimentKept && e.Rank != nil {
		status += " #" + strconv.Itoa(*e.Rank)
	}
	dim := e.Status == experimentDiscarded || e.Status == experimentQueued
	path := e.Path
	ui.ButtonBase().Key("experiment:"+e.Path).Role(ui.RoleListItem).
		Label(L("Experiment %s, %s", e.ID, status)).Tooltip(cmp.Or(e.Hypothesis, e.Change, e.Notes)).
		Style(
			s.Direction(s.Vertical), s.Align(s.Stretch), s.Gap(k.Px(1)),
			s.Padding(k.Px(4), k.Px(6)), s.MarginX(-k.Px(4)), s.Radius(k.Px(6)),
			s.Cursor(s.CursorPointer), s.Hover(s.Background(t.Muted)),
			s.When(func() bool { return dim }, s.Opacity(0.72)),
		).
		OnClick(func() { a.openRemoteFilePreview(wsID, path) }).
		Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(6)), s.MinWidth(0)).Children(func() {
				k.Text(e.ID, 10, 14).Style(s.Font(k.Mono), s.FontWeight(s.Medium), s.TextColor(t.MutedForeground), s.NoShrink(true))
				k.Text(cmp.Or(e.Title, e.ID), k.Dense(11, 12), k.Dense(16, 18)).Style(s.TextColor(t.Foreground), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				k.Text(status, 10, 14).Style(s.FontWeight(s.Medium), s.TextColor(statusColor), s.NoShrink(true))
			})
			metrics := keyMetrics(e)
			if len(metrics) == 0 && e.CostUSD == nil {
				return
			}
			ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(10)), s.Wrap(true)).Children(func() {
				for _, m := range metrics {
					value := metricValue(m, m.Value)
					if value == "" {
						value = "—"
					}
					valueColor := t.Foreground
					tip := m.Label
					if breaksLimit(m) {
						valueColor = t.DestructiveForeground
						tip = L("%s is past its limit of %s", m.Label, metricValue(m, m.Limit))
					}
					ui.Row().Key("metric:"+m.Name).Tooltip(tip).Style(s.Align(s.Center), s.Gap(k.Px(4))).Children(func() {
						k.Text(m.Label, 10, 14).Style(s.TextColor(t.MutedForeground))
						k.Text(value, 10, 14).Style(s.Font(k.Mono), s.FontFeatures("tnum"), s.TextColor(valueColor))
						if delta := metricDelta(m); delta != "" && e.Status != experimentBaseline {
							deltaColor := t.MutedForeground
							switch metricStanding(m) {
							case standingBetter:
								deltaColor = t.Success
							case standingWorse:
								deltaColor = t.DestructiveForeground
							}
							k.Text(delta, 10, 14).Style(s.Font(k.Mono), s.FontFeatures("tnum"), s.TextColor(deltaColor))
						}
					})
				}
				if e.CostUSD != nil {
					cost := metricValue(gateway.WorkstreamExperimentMetric{Unit: "usd"}, e.CostUSD)
					k.Text(cost, 10, 14).Tooltip(L("What this experiment cost to run")).Style(s.Font(k.Mono), s.FontFeatures("tnum"), s.TextColor(t.MutedForeground))
				}
			})
		})
}

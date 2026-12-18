package app

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	pathpkg "path"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

type ledgersCache struct {
	wsID    string
	at      time.Time
	have    bool
	reading bool
	unavail bool
	err     string
	gen     uint64
	found   gateway.WorkstreamLedgers
	// sel is the ID of the ledger the panel shows when there is more than
	// one; "" shows the first. Lazily made, kept across polls.
	sel *ui.Signal[string]
	// historyOpen holds, by ledger ID, whether the user asked for the whole
	// timeline rather than the newest few entries.
	historyOpen map[string]*ui.Signal[bool]
	// docs is the Shared Folder listing the Workstream documents block
	// offers, beside the documents a ledger pins itself.
	docs ledgerDocsCache
}

func (lc *ledgersCache) selection() *ui.Signal[string] {
	if lc.sel == nil {
		lc.sel = ui.NewSignal("")
	}
	return lc.sel
}

func (lc *ledgersCache) historySignal(id string) *ui.Signal[bool] {
	if lc.historyOpen == nil {
		lc.historyOpen = map[string]*ui.Signal[bool]{}
	}
	sig, ok := lc.historyOpen[id]
	if !ok {
		sig = ui.NewSignal(false)
		lc.historyOpen[id] = sig
	}
	return sig
}

type ledgerDocsCache struct {
	wsID    string
	at      time.Time
	have    bool
	reading bool
	gen     uint64
	files   []gateway.SharedFileEntry
}

func (a *App) loadLedgers(wsID string, force bool) {
	ws := &a.workstreams
	gw := a.cfg.Gateway
	if gw == nil || wsID == "" {
		return
	}
	ws.ensure()
	lc := &ws.ledgers
	switching := lc.wsID != wsID
	stale := force || !lc.have || switching || a.cfg.Now().Sub(lc.at) >= panelPollInterval
	if !stale || (lc.reading && !switching) {
		return
	}
	if switching {
		lc.have, lc.unavail, lc.err, lc.found = false, false, "", gateway.WorkstreamLedgers{}
		if lc.sel != nil {
			lc.sel.Set("")
		}
		lc.historyOpen = nil
	}
	lc.reading = true
	lc.wsID = wsID
	lc.gen++
	gen := lc.gen
	if force || switching {
		ws.ledgersVerSig.Set(ws.ledgersVerSig.Peek() + 1)
	}

	go func() {
		found, err := gw.WorkstreamLedgers(a.ctx, wsID)
		a.post(func() {
			if lc.gen != gen || lc.wsID != wsID {
				return
			}
			lc.reading, lc.have, lc.at = false, true, a.cfg.Now()
			switch {
			case errors.Is(err, gateway.ErrNotFound):
				lc.unavail, lc.err, lc.found = true, "", gateway.WorkstreamLedgers{}
			case err != nil:
				lc.unavail, lc.err = false, L("Could not load ledgers: %s", err)
			default:
				lc.unavail, lc.err, lc.found = false, "", found
			}
			ws.ledgersVerSig.Set(ws.ledgersVerSig.Peek() + 1)
		})
	}()
}

// loadLedgerDocs lists the Shared Folder for the Workstream documents block of
// the ledger panel, so plain plan.md and promise.md files show there too.
func (a *App) loadLedgerDocs(wsID string, force bool) {
	ws := &a.workstreams
	gw := a.cfg.Gateway
	if gw == nil || wsID == "" {
		return
	}
	ws.ensure()
	dc := &ws.ledgers.docs
	stale := force || !dc.have || dc.wsID != wsID || a.cfg.Now().Sub(dc.at) >= panelPollInterval
	if !stale || dc.reading {
		return
	}
	dc.reading = true
	dc.gen++
	gen := dc.gen
	dc.wsID = wsID
	go func() {
		files, err := gw.WorkstreamFiles(a.ctx, wsID, "")
		a.post(func() {
			if dc.gen != gen || dc.wsID != wsID {
				return
			}
			dc.reading, dc.have, dc.at = false, true, a.cfg.Now()
			if err != nil {
				dc.files = nil
			} else {
				dc.files = files
			}
			ws.ledgersVerSig.Set(ws.ledgersVerSig.Peek() + 1)
		})
	}()
}

func ledgerStateTitle(state string) string {
	switch state {
	case "done":
		return L("Done")
	case "dropped":
		return L("Dropped")
	default:
		return L("Open")
	}
}

// ledgerFraction reads a ledger's progress estimate as a 0..1 fraction: Droi
// wrote 0..1, while the official schema and older ledgers may carry 0..100.
// A value over 1 is a percentage; anything else is clamped to 0..1.
func ledgerFraction(estimate float64) float64 {
	v := estimate
	if v > 1 {
		v = v / 100
	}
	return max(0.0, min(1.0, v))
}

func ledgerPercentText(estimate *float64) string {
	if estimate == nil {
		return ""
	}
	pct := int(math.Round(ledgerFraction(*estimate) * 100))
	return strconv.Itoa(pct) + "%"
}

// ledgerWhen says how long before now t is: just now, 5m ago, 2h ago, then
// the date.
func ledgerWhen(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := now.Sub(t)
	if d < time.Minute {
		return L("just now")
	}
	if d < 30*24*time.Hour {
		return L("%s ago", relativeTime(t, now))
	}
	return t.Format(L("Jan 2"))
}

func ledgerRecordedAt(raw string) time.Time {
	if raw == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t
	}
	return time.Time{}
}

const (
	ledgerDayToday = iota
	ledgerDayYesterday
	ledgerDayEarlier
)

func ledgerDayOf(t, now time.Time) int {
	if t.IsZero() {
		return ledgerDayEarlier
	}
	local := now.Location()
	ty, tm, td := t.In(local).Date()
	ny, nm, nd := now.Date()
	today := time.Date(ny, nm, nd, 0, 0, 0, 0, local)
	day := time.Date(ty, tm, td, 0, 0, 0, 0, local)
	days := int(math.Round(today.Sub(day).Hours() / 24))
	switch {
	case days <= 0:
		return ledgerDayToday
	case days == 1:
		return ledgerDayYesterday
	default:
		return ledgerDayEarlier
	}
}

func ledgerDayTitle(day int) string {
	switch day {
	case ledgerDayToday:
		return L("Today")
	case ledgerDayYesterday:
		return L("Yesterday")
	default:
		return L("Earlier")
	}
}

type ledgerEffortGroup uint8

const (
	ledgerEffortWorking ledgerEffortGroup = iota
	ledgerEffortIdle
	ledgerEffortDone
	ledgerEffortDropped
)

func ledgerEffortGroups() []ledgerEffortGroup {
	return []ledgerEffortGroup{ledgerEffortWorking, ledgerEffortIdle, ledgerEffortDone, ledgerEffortDropped}
}

func (g ledgerEffortGroup) title() string {
	switch g {
	case ledgerEffortWorking:
		return L("Working")
	case ledgerEffortIdle:
		return L("Idle")
	case ledgerEffortDone:
		return L("Done")
	case ledgerEffortDropped:
		return L("Dropped")
	}
	return ""
}

func (g ledgerEffortGroup) color(t *theme.Tokens) s.Color {
	switch g {
	case ledgerEffortWorking:
		return t.Info
	case ledgerEffortDone:
		return t.Success
	default:
		return t.MutedForeground
	}
}

// ledgerEffortRow is one line of the grouped efforts list: a group heading or
// an effort card.
type ledgerEffortRow struct {
	group  ledgerEffortGroup
	header bool
	count  int
	eff    gateway.WorkstreamLedgerEffort
}

// ledgerEffortGroupOf maps an effort to how it stands from what it links: its
// tasks' status and its agents' state. The ledger schema carries no state of
// its own for an effort.
func (a *App) ledgerEffortGroupOf(wsID string, eff gateway.WorkstreamLedgerEffort, taskStatus map[string]string) ledgerEffortGroup {
	if w := a.findWorkstream(wsID); w != nil {
		for _, link := range eff.Agents {
			for _, ag := range w.Agents {
				if ag.SessionID != link.SessionID && a.resolve(ag.SessionID) != a.resolve(link.SessionID) {
					continue
				}
				switch state, _ := a.agentStatus(ag); state {
				case "working", "waiting":
					return ledgerEffortWorking
				}
				break
			}
		}
	}
	var open, done, canceled, todo int
	for _, tid := range eff.TaskIDs {
		st, ok := taskStatus[tid]
		if !ok {
			continue
		}
		switch st {
		case "in_progress", "in_review":
			open++
		case "done":
			done++
		case "canceled":
			canceled++
		default:
			todo++
		}
	}
	switch {
	case open > 0:
		return ledgerEffortWorking
	case done > 0 && canceled == 0 && todo == 0:
		return ledgerEffortDone
	case canceled > 0 && done == 0 && todo == 0:
		return ledgerEffortDropped
	default:
		return ledgerEffortIdle
	}
}

func ledgerEffortRows(wsID string, a *App, efforts []gateway.WorkstreamLedgerEffort, tasks []gateway.WorkstreamTask) []ledgerEffortRow {
	status := make(map[string]string, len(tasks))
	for _, tk := range tasks {
		status[tk.ID] = tk.Status
	}
	byGroup := map[ledgerEffortGroup][]gateway.WorkstreamLedgerEffort{}
	for _, eff := range efforts {
		g := a.ledgerEffortGroupOf(wsID, eff, status)
		byGroup[g] = append(byGroup[g], eff)
	}
	var rows []ledgerEffortRow
	for _, g := range ledgerEffortGroups() {
		group := byGroup[g]
		if len(group) == 0 {
			continue
		}
		rows = append(rows, ledgerEffortRow{group: g, header: true, count: len(group)})
		for _, eff := range group {
			rows = append(rows, ledgerEffortRow{group: g, eff: eff})
		}
	}
	return rows
}

type ledgerHistoryRow struct {
	day    int
	header bool
	count  int
	entry  gateway.WorkstreamLedgerHistory
}

// ledgerHistoryRows lists the history newest first in Today, Yesterday and
// Earlier groups, capped until the user shows the whole timeline.
func ledgerHistoryRows(history []gateway.WorkstreamLedgerHistory, now time.Time, expanded bool) []ledgerHistoryRow {
	const collapsed = 6
	if len(history) == 0 {
		return nil
	}
	limit := len(history)
	if !expanded && limit > collapsed {
		limit = collapsed
	}
	grouped := map[int][]gateway.WorkstreamLedgerHistory{}
	for i := len(history) - 1; i >= len(history)-limit; i-- {
		h := history[i]
		day := ledgerDayOf(ledgerRecordedAt(h.RecordedAt), now)
		grouped[day] = append(grouped[day], h)
	}
	var rows []ledgerHistoryRow
	for _, day := range []int{ledgerDayToday, ledgerDayYesterday, ledgerDayEarlier} {
		entries := grouped[day]
		if len(entries) == 0 {
			continue
		}
		rows = append(rows, ledgerHistoryRow{day: day, header: true, count: len(entries)})
		for _, entry := range entries {
			rows = append(rows, ledgerHistoryRow{day: day, entry: entry})
		}
	}
	return rows
}

// ledgerTaskSummaryText is the one-line summary of the Workstream's tasks for
// the ledger panel: "2 tasks finished · 1 task left open".
func ledgerTaskSummaryText(tasks []gateway.WorkstreamTask) string {
	var done, open int
	for _, tk := range tasks {
		switch tk.Status {
		case "done":
			done++
		case "canceled":
		default:
			open++
		}
	}
	var parts []string
	switch {
	case done == 1:
		parts = append(parts, L("1 task finished"))
	case done > 1:
		parts = append(parts, L("%d tasks finished", done))
	}
	switch {
	case open == 1:
		parts = append(parts, L("1 task left open"))
	case open > 1:
		parts = append(parts, L("%d tasks left open", open))
	}
	return strings.Join(parts, " · ")
}

type ledgerDocChip struct {
	Path  string
	Label string
}

// ledgerDocLabel is the name of a Shared Folder document chip: plan.md and
// promise.md as they are, nested promise files without the promises prefix.
func ledgerDocLabel(rel string) string {
	clean := strings.TrimPrefix(rel, "./")
	if rest, ok := strings.CutPrefix(clean, "promises/"); ok && rest != "" {
		return rest
	}
	return clean
}

// ledgerDocuments are the documents of the Workstream documents block: what
// the ledger pins, then plan.md and promise.md in the shared folder, then the
// nested promise documents.
func (a *App) ledgerDocuments(wsID string, l gateway.WorkstreamLedger) []ledgerDocChip {
	var out []ledgerDocChip
	seen := map[string]bool{}
	add := func(rel, label string) {
		rel = strings.TrimSpace(strings.TrimPrefix(rel, "./"))
		if rel == "" || seen[rel] {
			return
		}
		seen[rel] = true
		label = strings.TrimSpace(label)
		if label == "" {
			label = ledgerDocLabel(rel)
		}
		out = append(out, ledgerDocChip{Path: rel, Label: label})
	}
	for _, doc := range l.Documents {
		add(doc.Path, doc.Label)
	}
	ws := &a.workstreams
	if ws.ledgers.docs.wsID == wsID {
		var root, nested []string
		for _, entry := range ws.ledgers.docs.files {
			if entry.IsDir {
				continue
			}
			rel := strings.TrimPrefix(entry.Path, "./")
			base := pathpkg.Base(rel)
			switch {
			case rel == "plan.md" || rel == "PLAN.md" || rel == "promise.md":
				root = append(root, rel)
			case strings.HasPrefix(rel, "promises/") && (base == "plan.md" || base == "promise.md"):
				nested = append(nested, rel)
			}
		}
		for _, rel := range root {
			add(rel, rel)
		}
		for i, rel := range nested {
			if i >= 4 {
				break
			}
			add(rel, "")
		}
	}
	return out
}

func (a *App) ledgerPanel(wsID string) {
	ws := &a.workstreams
	ws.ensure()
	k, t := a.kit, a.kit.T
	c := ui.Current()

	var cancel func()
	alive := true
	ui.OnCleanup(func() {
		alive = false
		if cancel != nil {
			cancel()
			cancel = nil
		}
	})
	var schedule func()
	schedule = func() {
		if !alive || wsID == "" || a.cfg.Gateway == nil {
			return
		}
		cancel = c.After(panelPollInterval, func() {
			if !alive {
				return
			}
			a.loadLedgers(wsID, false)
			a.loadLedgerDocs(wsID, false)
			a.loadTasks(wsID, false)
			schedule()
		})
	}
	ui.Watch(func() bool {
		return a.workstreamReactive(wsID) != nil && a.cfg.Gateway != nil
	}, func(ready, _ bool) {
		if cancel != nil {
			cancel()
			cancel = nil
		}
		if !ready {
			return
		}
		a.loadLedgers(wsID, false)
		a.loadLedgerDocs(wsID, false)
		a.loadTasks(wsID, false)
		schedule()
	})

	empty := func(title, body string) {
		ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(k.Px(4)), s.PaddingX(k.Px(24))).Children(func() {
			k.Text(title, k.Dense(12, 13), k.Dense(18, 20)).Role(ui.RoleStatus).Style(s.FontWeight(s.Medium))
			if body != "" {
				k.Text(body, k.Dense(11, 12), k.Dense(16, 18)).Style(s.TextColor(t.MutedForeground), s.TextAlign(s.Center))
			}
		})
	}

	ui.DynamicOn(ws.ledgersVerSig.Get, func(_ uint64) {
		lc := &ws.ledgers
		if lc.wsID != wsID || !lc.have {
			empty(L("Loading ledgers…"), "")
			return
		}
		if lc.unavail {
			empty(L("The computer this workstream runs on has an older Droi that cannot read ledgers. Update Droi there to see them."), "")
			return
		}
		if lc.err != "" && len(lc.found.Ledgers) == 0 {
			empty(lc.err, "")
			return
		}

		ui.Row().Style(
			s.NoShrink(true), s.Height(k.Px(34)), s.PaddingX(k.Px(12)), s.Gap(k.Px(6)),
			s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border.Alpha(0.6)),
		).Children(func() {
			n := len(lc.found.Ledgers)
			count := L("%d ledgers", n)
			if n == 1 {
				count = L("1 ledger")
			}
			k.Text(count, k.Dense(11, 12), 16).Style(s.TextColor(t.MutedForeground), s.Grow(1))
			k.IconButton("refresh-cw", L("Refresh ledgers"), 26).
				Disabled(func() bool { return ws.ledgers.reading }).
				OnClick(func() { a.loadLedgers(wsID, true) })
		})

		if len(lc.found.Ledgers) == 0 && len(lc.found.Unreadable) == 0 {
			empty(L("No ledgers yet"), L("Run /ledger in the orchestrator to agree a promise and track progress here."))
			return
		}

		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(k.Px(8), k.Px(8), k.Px(12), k.Px(8))).Children(func() {
			ui.Column().Role(ui.RoleList).Label(L("Ledgers")).Style(s.Gap(k.Px(8))).Children(func() {
				if len(lc.found.Ledgers) > 1 {
					a.ledgerSwitcher(lc)
				}
				selSig := lc.selection()
				ui.DynamicOn(selSig.Get, func(picked string) {
					l, ok := ledgerByID(lc.found.Ledgers, picked)
					if !ok {
						return
					}
					a.ledgerCard(wsID, l)
					a.ledgerDocumentsBlock(wsID, l)
					a.ledgerTaskSummaryBlock(wsID, l)
				})
				if n := len(lc.found.Unreadable); n > 0 {
					var why []string
					for _, u := range lc.found.Unreadable {
						why = append(why, u.Path+": "+u.Reason)
					}
					msg := L("%d ledger files could not be read", n)
					if n == 1 {
						msg = L("1 ledger file could not be read")
					}
					ui.Row().Role(ui.RoleStatus).Label(msg).Tooltip(strings.Join(why, "\n")).Style(s.Gap(k.Px(5)), s.Align(s.Center), s.PaddingX(k.Px(4))).Children(func() {
						k.Icon("triangle-alert", 12, t.AttentionForeground)
						k.Text(msg, k.Dense(11, 12), 16).Style(s.TextColor(t.AttentionForeground))
					})
				}
			})
		})
	})
}

// ledgerByID picks the ledger the switcher names, or the first when the ID is
// unknown or empty.
func ledgerByID(ledgers []gateway.WorkstreamLedger, id string) (gateway.WorkstreamLedger, bool) {
	if len(ledgers) == 0 {
		return gateway.WorkstreamLedger{}, false
	}
	for _, l := range ledgers {
		if l.ID == id {
			return l, true
		}
	}
	return ledgers[0], true
}

// ledgerSwitcher lists the Workstream's ledgers when there are several, one
// choice each, in the groove of kit's segmented control.
func (a *App) ledgerSwitcher(lc *ledgersCache) {
	k, t := a.kit, a.kit.T
	selSig := lc.selection()
	chipStyle := s.Of(
		s.Direction(s.Horizontal), s.Align(s.Center), s.NoShrink(true),
		s.Height(k.Px(k.Dense(28, 30))), s.PaddingX(k.Px(9)), s.Radius(k.Px(6)),
		s.Background(s.Transparent), s.TextColor(t.MutedForeground), s.FontWeight(s.Regular),
		s.Cursor(s.CursorPointer),
		s.Hover(s.TextColor(t.Foreground)),
		s.Checked(k.RaisedStyle(), s.TextColor(t.Foreground), s.FontWeight(s.Medium)),
	)
	ui.Column().Style(s.Gap(k.Px(4))).Children(func() {
		k.Text(L("All ledgers"), 10, 14).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground))
		ui.Row().Role(ui.RoleRadioGroup).Label(L("All ledgers")).Style(
			s.Wrap(true), s.Align(s.Center), s.Gap(k.Px(2)), s.Padding(k.Px(2)), s.Radius(k.Px(8)), s.Background(t.SegmentTrack),
		).Children(func() {
			for _, item := range lc.found.Ledgers {
				l := item
				name := cmp.Or(l.Title, l.ID)
				ui.ButtonBase().Key("ledger-choice:" + l.ID).Role(ui.RoleRadio).Label(name).
					Checked(func() bool {
						cur := selSig.Get()
						for _, x := range lc.found.Ledgers {
							if x.ID == cur {
								return x.ID == l.ID
							}
						}
						return l.ID == lc.found.Ledgers[0].ID
					}).
					Style(chipStyle).
					OnClick(func() { selSig.Set(l.ID) }).
					Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(6)), s.MinWidth(0)).Children(func() {
							ui.Box().Style(
								s.Width(k.Px(6)), s.Height(k.Px(6)), s.Radius(k.Px(3)),
								s.Background(ledgerStateColor(t, l.State)), s.NoShrink(true),
							).Children(func() {})
							k.Text(name, 11, 15).Style(s.SingleLine(true), s.MinWidth(0), s.Shrink(1))
						})
					})
			}
		})
	})
}

func ledgerStateColor(t *theme.Tokens, state string) s.Color {
	switch state {
	case "done":
		return t.Success
	case "dropped":
		return t.MutedForeground
	default:
		return t.Info
	}
}

func (a *App) ledgerCard(wsID string, l gateway.WorkstreamLedger) {
	k, t := a.kit, a.kit.T
	title := cmp.Or(l.Title, l.ID)
	stTitle := ledgerStateTitle(l.State)
	stColor := ledgerStateColor(t, l.State)
	pctText := ledgerPercentText(l.ProgressEstimate)

	ui.Column().Key("ledger:"+l.Path).Role(ui.RoleListItem).Label(fmt.Sprintf("%s, %s", title, stTitle)).Style(
		s.Padding(k.Px(8), k.Px(10)), s.Gap(k.Px(6)),
		s.Radius(k.Px(8)), theme.Border(t.Border.Alpha(0.6)),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(6)), s.MinWidth(0)).Children(func() {
			k.Text(title, k.Dense(12, 13), k.Dense(18, 19.5)).Style(s.FontWeight(s.Semibold), s.TextColor(t.Foreground), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			if l.Promised {
				ui.Box().Style(s.Height(k.Px(16)), s.PaddingX(k.Px(5)), s.Align(s.Center), s.Radius(k.Px(4)), s.Background(t.Muted)).Children(func() {
					k.Text(L("Promised"), 10, 14).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground))
				})
			}
			k.Text(stTitle, 10, 14).Style(s.FontWeight(s.Medium), s.TextColor(stColor), s.NoShrink(true))
		})

		if l.ModifiedAtMs > 0 {
			kit.TextOf(k, func() string {
				return L("Updated %s", ledgerWhen(time.UnixMilli(l.ModifiedAtMs), a.now()))
			}, 10, 14).Style(s.TextColor(t.MutedForeground))
		}

		if l.ProgressEstimate != nil {
			frac := float32(ledgerFraction(*l.ProgressEstimate))
			ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(8))).Children(func() {
				ui.Box().Style(s.Grow(1), s.Height(k.Px(5)), s.Radius(k.Px(3)), s.Background(t.Muted)).Children(func() {
					ui.Box().Style(s.Width(s.Percent(frac*100)), s.Height(s.Fill), s.Radius(k.Px(3)), s.Background(stColor))
				})
				k.Text(pctText, 10, 14).Style(s.Font(k.Mono), s.FontFeatures("tnum"), s.TextColor(t.MutedForeground), s.NoShrink(true))
			})
		}

		if l.Status != "" {
			k.Text(l.Status, k.Dense(11, 12), k.Dense(16, 18)).Style(s.FontWeight(s.Medium), s.TextColor(t.Foreground))
		}
		if l.Summary != "" {
			k.Text(l.Summary, k.Dense(11, 12), k.Dense(16, 18)).Style(s.TextColor(t.MutedForeground))
		}
		if l.RemainingWork != "" {
			k.Text(L("Remaining: %s", l.RemainingWork), k.Dense(11, 12), k.Dense(16, 18)).Style(s.TextColor(t.MutedForeground))
		}

		if len(l.Efforts) > 0 {
			a.ledgerEffortsBlock(wsID, l)
		}
		if len(l.History) > 0 {
			a.ledgerHistoryBlock(l)
		}
	})
}

// ledgerEffortsBlock draws the ledger's efforts grouped by Working, Idle, Done
// and Dropped, each group named with its count and a state dot. The groups
// follow the Workstream's tasks and agents, which the ledger links.
func (a *App) ledgerEffortsBlock(wsID string, l gateway.WorkstreamLedger) {
	k, t := a.kit, a.kit.T
	ws := &a.workstreams
	rowsFn := func() []ledgerEffortRow {
		snap := ws.tasksSig.Get()
		return ledgerEffortRows(wsID, a, l.Efforts, snap.list)
	}
	ui.Column().Style(s.Gap(k.Px(3)), s.MarginTop(k.Px(2))).Children(func() {
		k.Text(L("Current efforts"), 10, 14).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground))
		ui.Column().Style(s.Gap(k.Px(3))).Children(func() {
			ui.For(rowsFn, func(r ledgerEffortRow) string {
				if r.header {
					return "h:" + strconv.Itoa(int(r.group))
				}
				return "e:" + r.eff.ID
			}, func(r ledgerEffortRow) {
				if r.header {
					ui.Row().Key("effort-head:"+strconv.Itoa(int(r.group))).Style(s.Align(s.Center), s.Gap(k.Px(5)), s.MarginTop(k.Px(2))).Children(func() {
						ui.Box().Style(s.Width(k.Px(6)), s.Height(k.Px(6)), s.Radius(k.Px(3)), s.Background(r.group.color(t))).Children(func() {})
						k.Text(r.group.title(), 10, 14).Style(s.FontWeight(s.Medium), s.TextColor(t.Foreground))
						k.Text(strconv.Itoa(r.count), 10, 14).Style(s.Font(k.Mono), s.FontFeatures("tnum"), s.TextColor(t.MutedForeground))
					})
					return
				}
				eff := r.eff
				ui.Column().Key("effort:"+eff.ID).Style(s.Padding(k.Px(4), k.Px(6)), s.Radius(k.Px(6)), s.Background(t.Muted.Alpha(0.5)), s.Gap(k.Px(2))).Children(func() {
					k.Text(eff.Title, k.Dense(11, 12), 16).Style(s.FontWeight(s.Medium), s.TextColor(t.Foreground))
					if eff.Description != "" {
						k.Text(eff.Description, 10, 14).Style(s.TextColor(t.MutedForeground))
					}
					if len(eff.Agents) > 0 {
						ui.Row().Style(s.Wrap(true), s.Gap(k.Px(4))).Children(func() {
							for _, ag := range eff.Agents {
								sid := ag.SessionID
								lbl := cmp.Or(ag.Assignment, sid)
								ui.ButtonBase().Label(L("Open agent %s", lbl)).Style(
									s.Height(k.Px(18)), s.PaddingX(k.Px(5)), s.Align(s.Center), s.Radius(k.Px(4)),
									s.Background(t.Info.Alpha(0.1)), s.Cursor(s.CursorPointer), s.Hover(s.Background(t.Info.Alpha(0.18))),
								).OnClick(func() { a.openAgent(wsID, sid) }).Children(func() {
									k.Text(lbl, 10, 14).Style(s.FontWeight(s.Medium), s.TextColor(t.Info))
								})
							}
						})
					}
				})
			})
		})
	})
}

// ledgerHistoryBlock draws the ledger's history as a Today / Yesterday /
// Earlier timeline with relative times, newest first. More than six entries
// start collapsed behind a Show more toggle.
func (a *App) ledgerHistoryBlock(l gateway.WorkstreamLedger) {
	k, t := a.kit, a.kit.T
	ws := &a.workstreams
	moreSig := ws.ledgers.historySignal(l.ID)
	rowsFn := func() []ledgerHistoryRow {
		return ledgerHistoryRows(l.History, a.now(), moreSig.Get())
	}
	ui.Column().Style(s.Gap(k.Px(2)), s.MarginTop(k.Px(2))).Children(func() {
		k.Text(L("History"), 10, 14).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground))
		ui.Column().Style(s.Gap(k.Px(2))).Children(func() {
			ui.For(rowsFn, func(r ledgerHistoryRow) string {
				if r.header {
					return "h:" + strconv.Itoa(r.day)
				}
				return "e:" + r.entry.ID
			}, func(r ledgerHistoryRow) {
				if r.header {
					ui.Row().Key("hist-head:"+strconv.Itoa(r.day)).Style(s.Align(s.Center), s.Gap(k.Px(4)), s.MarginTop(k.Px(3))).Children(func() {
						k.Text(ledgerDayTitle(r.day), 9, 13).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground))
						k.Text(strconv.Itoa(r.count), 9, 13).Style(s.Font(k.Mono), s.FontFeatures("tnum"), s.TextColor(t.MutedForeground), s.Opacity(0.7))
					})
					return
				}
				h := r.entry
				ui.Row().Key("hist:"+h.ID).Style(s.Align(s.Center), s.Gap(k.Px(6)), s.MinWidth(0)).Children(func() {
					dot := t.MutedForeground
					if h.Kind == "decision" {
						dot = t.Info
					}
					ui.Box().Style(s.Width(k.Px(5)), s.Height(k.Px(5)), s.Radius(k.Px(3)), s.Background(dot), s.NoShrink(true)).Children(func() {})
					if h.Kind == "decision" {
						ui.Box().Style(s.Height(k.Px(15)), s.PaddingX(k.Px(4)), s.Align(s.Center), s.Radius(k.Px(3)), s.Background(t.Info.Alpha(0.12))).Children(func() {
							k.Text(L("Decision"), 9, 13).Style(s.FontWeight(s.Medium), s.TextColor(t.Info))
						})
					}
					k.Text(h.Title, 11, 15).Style(s.TextColor(t.Foreground), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
					if at := ledgerRecordedAt(h.RecordedAt); !at.IsZero() {
						kit.TextOf(k, func() string { return ledgerWhen(at, a.now()) }, 9, 13).Style(
							s.Font(k.Mono), s.FontFeatures("tnum"), s.TextColor(t.MutedForeground), s.NoShrink(true),
						)
					}
				})
			})
		})
		if len(l.History) > 6 {
			ui.Show(func() bool { return len(l.History) > 6 }, func() {
				ui.ButtonBase().Label(func() string {
					if moreSig.Get() {
						return L("Show less")
					}
					return L("Show more")
				}).Style(
					s.Height(k.Px(20)), s.PaddingX(k.Px(4)), s.Align(s.Center), s.Radius(k.Px(4)), s.AlignSelf(s.Start),
					s.Background(s.Transparent), s.Cursor(s.CursorPointer), s.Hover(s.Background(t.Muted)),
				).OnClick(func() { moreSig.Set(!moreSig.Peek()) }).Children(func() {
					kit.TextOf(k, func() string {
						if moreSig.Get() {
							return L("Show less")
						}
						return L("Show more")
					}, 10, 14).Style(s.FontWeight(s.Medium), s.TextColor(t.Info))
				})
			})
		}
	})
}

// ledgerDocumentsBlock is the Workstream documents block: the ledger's own
// documents beside plan.md and promise.md from the Shared Folder, one chip
// each that opens the file preview.
func (a *App) ledgerDocumentsBlock(wsID string, l gateway.WorkstreamLedger) {
	k, t := a.kit, a.kit.T
	ui.Show(func() bool { return len(a.ledgerDocuments(wsID, l)) > 0 }, func() {
		ui.Column().Style(s.Gap(k.Px(4)), s.Padding(k.Px(6), k.Px(10)), s.Radius(k.Px(8)), theme.Border(t.Border.Alpha(0.6))).Children(func() {
			k.Text(L("Workstream documents"), 10, 14).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground))
			ui.Row().Style(s.Wrap(true), s.Gap(k.Px(6))).Children(func() {
				for _, doc := range a.ledgerDocuments(wsID, l) {
					chip := doc
					ui.ButtonBase().Label(L("Open document %s", chip.Label)).Style(
						s.Height(k.Px(20)), s.PaddingX(k.Px(6)), s.Align(s.Center), s.Radius(k.Px(4)),
						theme.Border(t.Border), s.Cursor(s.CursorPointer), s.Hover(s.Background(t.Muted)),
					).OnClick(func() { a.openRemoteFilePreview(wsID, chip.Path) }).Children(func() {
						k.Text(chip.Label, 10, 14).Style(s.Font(k.Mono), s.TextColor(t.Foreground))
					})
				}
			})
		})
	})
}

// ledgerTaskSummaryBlock is the Workstream's task summary in the ledger panel,
// hidden until the tasks are loaded.
func (a *App) ledgerTaskSummaryBlock(wsID string, _ gateway.WorkstreamLedger) {
	k, t := a.kit, a.kit.T
	ws := &a.workstreams
	ui.Show(func() bool {
		snap := ws.tasksSig.Get()
		return snap.wsID == wsID && ledgerTaskSummaryText(snap.list) != ""
	}, func() {
		ui.Column().Style(s.Gap(k.Px(2)), s.Padding(k.Px(6), k.Px(10)), s.Radius(k.Px(8)), theme.Border(t.Border.Alpha(0.6))).Children(func() {
			k.Text(L("Tasks"), 10, 14).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground))
			kit.TextOf(k, func() string {
				snap := ws.tasksSig.Get()
				if snap.wsID != wsID {
					return ""
				}
				return ledgerTaskSummaryText(snap.list)
			}, k.Dense(11, 12), k.Dense(16, 18)).Style(s.TextColor(t.Foreground))
		})
	})
}

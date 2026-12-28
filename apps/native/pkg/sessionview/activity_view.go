package sessionview

import (
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/controller"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

const (
	activityPage = 50
	activityMore = 100
	// thinkingChipsDefault is how many resource chips a step shows before
	// folding the rest into +N more; each page then adds thinkingChipsPage.
	thinkingChipsDefault = 3
	thinkingChipsPage    = 50
	// thinkingStepsDefault is how many timeline steps a turn mounts at first;
	// each "Show more" adds thinkingStepsPage. Failed, waiting and running
	// steps always show, however long the turn is.
	thinkingStepsDefault = 50
	thinkingStepsPage    = 50
)

func (v *View) nowTime() time.Time {
	if v.env.Now != nil {
		return v.env.Now()
	}
	return time.Now()
}

// activityNowSignal is the clock a running Thinking State reads; it ticks once
// a second while the row is mounted and running, and stops when the turn ends,
// the row unmounts, the window is suspended or motion is reduced.
func (v *View) activityNowSignal(slot *rowSlot) *ui.Signal[time.Time] {
	nowSig := ui.NewSignal(v.nowTime())
	reduce := ui.Untrack(func() bool { return ui.Current().Preferences().ReduceMotion })
	var timer *time.Timer
	stopped := false
	gen := 0
	isRunning := func() bool {
		g := slot.data.Peek().activity
		return g != nil && (g.running || g.waiting)
	}
	var tick func(int)
	stopTimer := func() {
		gen++
		if timer != nil {
			timer.Stop()
			timer = nil
		}
	}
	var start func()
	tick = func(g int) {
		v.postUI(func() {
			if stopped || g != gen {
				return
			}
			timer = nil
			nowSig.Set(v.nowTime())
			if reduce {
				return
			}
			if v.env.Suspended != nil && v.env.Suspended.Peek() {
				return
			}
			if g != gen {
				return
			}
			timer = time.AfterFunc(time.Second, func() { tick(g) })
		})
	}
	start = func() {
		if stopped || reduce || timer != nil {
			return
		}
		if v.env.Suspended != nil && v.env.Suspended.Peek() {
			return
		}
		g := gen
		timer = time.AfterFunc(time.Second, func() { tick(g) })
	}
	ui.Watch(func() bool {
		g := slot.data.Get().activity
		return g != nil && (g.running || g.waiting)
	}, func(running bool, _ bool) {
		if running {
			start()
		} else {
			stopTimer()
			nowSig.Set(v.nowTime())
		}
	})
	if v.env.Suspended != nil {
		ui.Watch(v.env.Suspended.Get, func(suspended, prev bool) {
			if suspended == prev {
				return
			}
			if suspended {
				stopTimer()
			} else if isRunning() {
				start()
			}
		})
	}
	if isRunning() {
		start()
	}
	ui.OnCleanup(func() {
		stopped = true
		stopTimer()
	})
	return nowSig
}

func (v *View) activityPage(key string) *ui.Signal[int] {
	if v.activityPages == nil {
		v.activityPages = map[string]*ui.Signal[int]{}
	}
	sig := v.activityPages[key]
	if sig == nil {
		sig = ui.NewSignal(0)
		v.activityPages[key] = sig
	}
	return sig
}

// promptsWaiting reports whether the Daemon waits on the user for a permission
// or an answer.
func (v *View) promptsWaiting() bool {
	var perms []controller.Permission
	var asks []controller.AskUser
	if v.permsSig != nil {
		perms = v.permsSig.Peek()
	}
	if v.asksSig != nil {
		asks = v.asksSig.Peek()
	}
	return WaitsOnUser(perms, asks)
}

// thinkingDefaultOpen is a segment's automatic open state: running or waiting
// for the user opens it; finished segments, failed ones included, stay closed
// until the user opens them.
func thinkingDefaultOpen(g *activityGroup) bool {
	return g != nil && (g.running || g.waiting)
}

func (v *View) thinkingOpenFor(g *activityGroup) *ui.Signal[bool] {
	if v.thinkingOpen == nil {
		v.thinkingOpen = map[string]*ui.Signal[bool]{}
	}
	sig := v.thinkingOpen[g.key]
	if sig == nil {
		sig = ui.NewSignal(thinkingDefaultOpen(g))
		v.thinkingOpen[g.key] = sig
	}
	return sig
}

// syncThinkingOpen applies each turn's automatic open state unless the user
// has chosen it themselves, so streaming and completion never override a
// manual click.
func (v *View) syncThinkingOpen() {
	v.syncThinkingOpenRows(0, true)
}

// syncThinkingOpenFrom does the same for rows at and after from, where an
// incremental row cut may have changed a group. A matching row count keeps the
// full sync's pruning out of the common streaming and live-update path.
func (v *View) syncThinkingOpenFrom(from int) {
	v.syncThinkingOpenRows(from, false)
}

// syncThinkingOpenFor picks the Thinking State sync for the rows just cut. A
// tail-text update leaves every activity group's key and steps unchanged; any
// other cut may add, remove or change summary rows, so it runs the full sync
// that prunes removed group and step keys.
func (v *View) syncThinkingOpenFor(rows []transcriptRow, rowDirtyFrom, oldRows int, tailText bool) {
	if tailText && len(rows) == oldRows {
		v.syncThinkingOpenFrom(rowDirtyFrom)
		return
	}
	v.syncThinkingOpen()
}

func (v *View) syncThinkingOpenRows(from int, prune bool) {
	if v.thinkingOpen == nil {
		v.thinkingOpen = map[string]*ui.Signal[bool]{}
	}
	if v.thinkingUser == nil {
		v.thinkingUser = map[string]int8{}
	}
	if v.stepOpen == nil {
		v.stepOpen = map[string]*ui.Signal[bool]{}
	}
	if v.stepUser == nil {
		v.stepUser = map[string]int8{}
	}
	if from < 0 {
		from = 0
	}
	waiting := v.promptsWaiting()
	rows := v.rowCache.rows
	liveGroups := 0
	first := 0
	if !prune {
		first = from
	}
	for i := first; i < len(rows); i++ {
		r := &rows[i]
		if r.kind != rowActivitySummary || r.activity == nil {
			continue
		}
		g := r.activity
		liveGroups++
		sig := v.thinkingOpen[g.key]
		if sig == nil {
			sig = ui.NewSignal(thinkingDefaultOpen(g))
			v.thinkingOpen[g.key] = sig
		}
		if _, chosen := v.thinkingUser[g.key]; chosen {
			continue
		}
		want := g.running || (g.atTail && (g.waiting || waiting))
		if sig.Peek() != want {
			sig.Set(want)
		}
	}
	if prune && liveGroups != len(v.thinkingOpen) {
		live := v.thinkingLive
		if live == nil {
			live = make(map[string]struct{}, len(v.thinkingOpen))
			v.thinkingLive = live
		} else {
			clear(live)
		}
		for i := range rows {
			r := &rows[i]
			if r.kind == rowActivitySummary && r.activity != nil {
				live[r.activity.key] = struct{}{}
			}
		}
		for key := range v.thinkingOpen {
			if _, ok := live[key]; !ok {
				delete(v.thinkingOpen, key)
				delete(v.thinkingUser, key)
			}
		}
	}
	if len(v.stepOpen) != 0 || len(v.stepUser) != 0 {
		liveSteps := 0
		for i := first; i < len(rows); i++ {
			r := &rows[i]
			if r.kind != rowActivitySummary || r.activity == nil {
				continue
			}
			for j := range r.activity.steps {
				st := &r.activity.steps[j]
				sig := v.stepOpen[st.id]
				if sig == nil {
					continue
				}
				liveSteps++
				if _, chosen := v.stepUser[st.id]; chosen {
					continue
				}
				want := v.stepAutoOpen(st)
				if sig.Peek() != want {
					sig.Set(want)
				}
			}
		}
		if prune && liveSteps != len(v.stepOpen) {
			live := v.stepLive
			if live == nil {
				live = make(map[string]struct{}, len(v.stepOpen))
				v.stepLive = live
			} else {
				clear(live)
			}
			for i := range rows {
				r := &rows[i]
				if r.kind != rowActivitySummary || r.activity == nil {
					continue
				}
				for j := range r.activity.steps {
					live[r.activity.steps[j].id] = struct{}{}
				}
			}
			for id := range v.stepOpen {
				if _, ok := live[id]; !ok {
					delete(v.stepOpen, id)
					delete(v.stepUser, id)
				}
			}
		}
	}
	if prune {
		v.pruneActivityCaches(rows)
		v.pruneArtifactFlags(rows)
	}
}

// pruneActivityCaches drops per-step substep caches, pagination signals and
// substep open flags whose steps or groups left the transcript.
func (v *View) pruneActivityCaches(rows []transcriptRow) {
	substepFlags := false
	for key := range v.flags {
		if strings.HasPrefix(key, "substep:") {
			substepFlags = true
			break
		}
	}
	if len(v.substepCaches) == 0 && len(v.activityPages) == 0 && !substepFlags {
		return
	}
	liveGroups := make(map[string]struct{})
	liveSteps := make(map[string]struct{})
	var liveSubsteps map[string]struct{}
	if substepFlags {
		liveSubsteps = make(map[string]struct{})
	}
	for i := range rows {
		r := &rows[i]
		if r.kind != rowActivitySummary || r.activity == nil {
			continue
		}
		liveGroups[r.activity.key] = struct{}{}
		for j := range r.activity.steps {
			st := &r.activity.steps[j]
			liveSteps[st.id] = struct{}{}
			if liveSubsteps != nil && st.kind == stepScript && st.call != nil {
				for _, call := range st.call.Nested {
					if call != nil {
						liveSubsteps[st.id+":"+call.Use.ID] = struct{}{}
					}
				}
			}
		}
	}
	for id := range v.substepCaches {
		if _, ok := liveSteps[id]; !ok {
			delete(v.substepCaches, id)
		}
	}
	for key := range v.activityPages {
		if !activityPageLive(key, liveGroups, liveSteps) {
			delete(v.activityPages, key)
		}
	}
	if substepFlags {
		for key := range v.flags {
			if rest, ok := strings.CutPrefix(key, "substep:"); ok {
				if _, live := liveSubsteps[rest]; !live {
					delete(v.flags, key)
				}
			}
		}
	}
}

func clearSubstepFlags(flags map[string]*ui.Signal[bool]) {
	for key := range flags {
		if strings.HasPrefix(key, "substep:") {
			delete(flags, key)
		}
	}
}

func activityPageLive(key string, liveGroups, liveSteps map[string]struct{}) bool {
	if id, ok := strings.CutPrefix(key, "steps:"); ok {
		_, live := liveGroups[id]
		return live
	}
	for _, prefix := range []string{"chips:", "nested:", "substeps:"} {
		if id, ok := strings.CutPrefix(key, prefix); ok {
			_, live := liveSteps[id]
			return live
		}
	}
	return true
}

// activitySummaryRow draws one turn's Unified Thinking State: a quiet header
// with the 3×3 mark and one-line summary, the always-visible artifact strip,
// and the flat single-level timeline while open.
func (v *View) activitySummaryRow(slot *rowSlot) {
	k, t := v.look()
	init := slot.data.Peek()
	g := init.activity
	if g == nil {
		return
	}
	open := v.thinkingOpenFor(g)
	nowSig := v.activityNowSignal(slot)
	p := ui.CollapsibleBase(open)
	p.Trigger.Label(func() string { return v.activityAccessibleLabel(slot.data.Get().activity, nowSig.Peek()) })
	p.Trigger.OnChange(func() {
		if cur := slot.data.Get().activity; cur != nil {
			if v.thinkingUser == nil {
				v.thinkingUser = map[string]int8{}
			}
			if open.Peek() {
				v.thinkingUser[cur.key] = 1
			} else {
				v.thinkingUser[cur.key] = -1
			}
		}
		v.hold()
	})
	p.Trigger.Group()
	p.Trigger.Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Width(s.Fill),
		s.Height(k.Dense(26, 28)), s.Padding(0, k.Px(8)), s.MarginLeft(-k.Px(8)),
		s.Gap(k.Px(10)), s.Radius(k.Px(8)), s.Cursor(s.CursorPointer),
	)
	p.Trigger.Children(func() { v.thinkingHeader(k, t, slot, nowSig, open) })
	ui.DynamicOn(func() *activityGroup { return slot.data.Get().activity }, func(g *activityGroup) {
		if g == nil || len(g.artifacts) == 0 {
			return
		}
		v.thinkingArtifacts(k, g)
	})
	p.Panel(func(panel ui.Element) {
		panel.Style(s.Padding(0), s.MarginTop(k.Px(4)))
		ui.DynamicOn(func() string { return activityTimelineKey(slot.data.Get().activity) }, func(_ string) {
			v.thinkingTimeline(slot, nowSig)
		})
	})
}

func (v *View) activityAccessibleLabel(g *activityGroup, now time.Time) string {
	if g == nil {
		return l10n.L("Completed")
	}
	if g.waiting {
		return l10n.L("Waiting for you")
	}
	if g.running {
		main, mono := activityCurrentText(g.current)
		if main == "" {
			main = l10n.L("Thinking")
		}
		label := main
		if mono != "" {
			label += " " + mono
		}
		if ps := activityPlainSummary(g); ps != "" {
			label += ", " + ps
		}
		return label
	}
	if label := activityCompletedLabel(g); label != "" {
		return label
	}
	return l10n.L("Completed")
}

func (v *View) thinkingHeader(k *kit.Kit, t *theme.Tokens, slot *rowSlot, nowSig *ui.Signal[time.Time], open *ui.Signal[bool]) {
	v.thinkingMark(k, t, slot)
	waiting := func() bool {
		g := slot.data.Get().activity
		return g != nil && g.waiting
	}
	running := func() bool {
		g := slot.data.Get().activity
		return g != nil && g.running
	}
	ui.Show(waiting, func() {
		v.thinkingWaitingHeader(k, t, slot, nowSig)
	}, func() {
		ui.Show(running, func() {
			v.thinkingRunningHeader(k, t, slot, nowSig)
		}, func() {
			v.thinkingCompletedHeader(k, t, slot)
		})
	})
	v.thinkingChevron(k, t, open)
	ui.Box().Style(s.Grow(1))
}

func (v *View) thinkingCompletedHeader(k *kit.Kit, t *theme.Tokens, slot *rowSlot) {
	ui.Spans(func() []ui.Span {
		g := slot.data.Get().activity
		if g == nil {
			return nil
		}
		return activityCompletedSpans(k, t, g)
	}).Style(
		s.FontSize(k.Px(13)), s.FixedLineHeight(k.Px(20)), s.FontWeight(s.Medium),
		s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
	)
}

func activityCompletedSpans(k *kit.Kit, t *theme.Tokens, g *activityGroup) []ui.Span {
	title := s.Of(s.FontWeight(s.Medium), s.TextColor(t.Foreground.Alpha(0.88)), s.GroupHover(s.TextColor(t.MutedForeground)))
	sep := s.Of(s.FontWeight(s.Regular), s.TextColor(t.MutedForeground.Alpha(0.55)))
	timeAlpha := float32(0.45)
	if t.Dark {
		timeAlpha = 0.5
	}
	timeStyle := s.Of(s.FontWeight(s.Regular), s.TextColor(t.MutedForeground.Alpha(timeAlpha)), s.FontFeatures("tnum"))
	failStyle := s.Of(s.FontWeight(s.Medium), s.TextColor(t.DestructiveForeground))
	var spans []ui.Span
	addSep := func() {
		if len(spans) > 0 {
			spans = append(spans, ui.Span{Text: " · ", Style: sep})
		}
	}
	for _, part := range activityCompletedParts(g) {
		addSep()
		switch part.kind {
		case partTime:
			spans = append(spans, ui.Span{Text: part.text, Style: timeStyle})
		case partFailed:
			spans = append(spans, ui.Span{Text: part.text, Style: failStyle})
		default:
			spans = append(spans, ui.Span{Text: part.text, Style: title})
		}
	}
	return spans
}

func (v *View) thinkingRunningHeader(k *kit.Kit, t *theme.Tokens, slot *rowSlot, nowSig *ui.Signal[time.Time]) {
	mainFn := func() string {
		g := slot.data.Get().activity
		if g == nil {
			return ""
		}
		main, _ := activityCurrentText(g.current)
		if main == "" {
			return l10n.L("Thinking")
		}
		return main
	}
	monoFn := func() string {
		g := slot.data.Get().activity
		if g == nil {
			return ""
		}
		_, mono := activityCurrentText(g.current)
		return mono
	}
	// A 1.6 s breathing opacity stands in for the reference's text shimmer,
	// resting at full opacity under Reduce Motion.
	wave := ui.Loop(1600*time.Millisecond, ui.Bounce(ui.EaseInOut))
	ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(8)), s.Shrink(1), s.MinWidth(0)).Children(func() {
		kit.TextOf(k, mainFn, 13, 20).Style(
			s.FontWeight(s.Medium), s.TextColor(t.Foreground.Alpha(0.88)),
			s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
			ui.LiveOpacity(func() float32 { return 0.55 + 0.45*wave.Get() }),
		)
		ui.Show(func() bool { return monoFn() != "" }, func() {
			kit.TextOf(k, monoFn, 12, 20).Style(
				s.Font(k.Mono), s.TextColor(t.MutedForeground),
				s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
			)
		})
	})
	kit.TextOf(k, func() string {
		g := slot.data.Get().activity
		if g == nil {
			return ""
		}
		elapsed := activityElapsedMs(g, nowSig.Get())
		if elapsed < 0 {
			elapsed = 0
		}
		return transcript.FormatDuration(elapsed)
	}, 13, 20).AccessHidden(true).Style(
		s.TextColor(t.MutedForeground.Alpha(0.45)), s.FontFeatures("tnum"), s.NoShrink(true),
	)
}

func (v *View) thinkingWaitingHeader(k *kit.Kit, t *theme.Tokens, slot *rowSlot, nowSig *ui.Signal[time.Time]) {
	kit.TextOf(k, func() string { return l10n.L("Waiting for you") }, 13, 20).Style(
		s.FontWeight(s.Medium), s.TextColor(t.AttentionForeground),
		s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
	)
	kit.TextOf(k, func() string {
		g := slot.data.Get().activity
		if g == nil {
			return ""
		}
		elapsed := activityElapsedMs(g, nowSig.Get())
		if elapsed < 0 {
			elapsed = 0
		}
		return transcript.FormatDuration(elapsed)
	}, 13, 20).AccessHidden(true).Style(
		s.TextColor(t.MutedForeground.Alpha(0.45)), s.FontFeatures("tnum"), s.NoShrink(true),
	)
}

// thinkingChevron is hidden until hover, focus or open, with no background
// fill; it turns from right to down as the body opens.
func (v *View) thinkingChevron(k *kit.Kit, t *theme.Tokens, open *ui.Signal[bool]) ui.Element {
	return k.Icon("chevron-right", 16, t.MutedForeground.Alpha(0.75)).Style(
		s.NoShrink(true), s.MarginLeft(-k.Px(4)),
		s.Rotate(func() float32 {
			if open.Get() {
				return 90
			}
			return 0
		}),
		s.Opacity(func() float32 {
			if open.Get() {
				return 0.6
			}
			return 0
		}),
		s.GroupHover(s.Opacity(0.6)),
		s.GroupFocusWithin(s.Opacity(0.6)),
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: 260 * time.Millisecond, Ease: ui.CubicBezier(0.22, 1, 0.36, 1)},
			Pose:      true,
		}),
	)
}

// thinkingMark paints the 3×3 pixel mark: the turn's identity and live state.
// While the turn runs, a diagonal ripple rides the window's frame loop through
// live opacities, so it repaints every frame without a binding and stops when
// the turn leaves running; it rests as a still, full grid otherwise and under
// Reduce Motion.
func (v *View) thinkingMark(k *kit.Kit, t *theme.Tokens, slot *rowSlot) ui.Element {
	cell := k.Px(3)
	gap := k.Px(1.5)
	radius := k.Px(0.75)
	color := func() s.Color {
		g := slot.data.Get().activity
		if g == nil {
			return t.Tint
		}
		switch {
		case g.waiting:
			return t.Attention
		case g.failed > 0 && !g.running:
			return t.DestructiveForeground
		}
		return t.Tint
	}
	grid := func(opacity func(row, col int) s.Attr) {
		ui.Column().Style(s.Gap(gap)).Children(func() {
			for row := range 3 {
				ui.Row().Style(s.Gap(gap)).Children(func() {
					for col := range 3 {
						attrs := []s.Attr{
							s.Width(cell), s.Height(cell), s.Radius(radius), s.Background(color),
						}
						if opacity != nil {
							attrs = append(attrs, opacity(row, col))
						}
						ui.Box().Style(attrs...)
					}
				})
			}
		})
	}
	box := ui.Box().Style(
		s.Width(k.Px(16)), s.Height(k.Px(16)), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center), s.PaddingTop(k.Px(1)),
	)
	box.Children(func() {
		running := func() bool {
			g := slot.data.Get().activity
			return g != nil && g.running && !ui.Current().Preferences().ReduceMotion
		}
		ui.Show(running, func() {
			wave := ui.Loop(1200*time.Millisecond, ui.Linear)
			grid(func(row, col int) s.Attr {
				phase := float64((row+col)*120) / 1200
				return ui.LiveOpacity(func() float32 { return markAlpha(wave.Get(), phase) })
			})
		}, func() {
			grid(nil)
		})
	})
	return box
}

// markAlpha is the ripple's opacity at wave progress w for a cell phase
// behind it: a triangle wave between 0.15 and 1.0, one diagonal wavefront.
func markAlpha(w float32, phase float64) float32 {
	p := float64(w) - phase
	p -= math.Floor(p)
	tri := 1 - math.Abs(2*p-1)
	return float32(1 - 0.85*tri)
}

func thinkingStepHighSignal(st *thinkingStep) bool {
	return st.status == stepFailedStatus || st.status == stepWaitingStatus || st.status == stepRunningStatus || st.hasNestedFailure
}

// visibleSteps picks the steps a page shows: the first limit in order, plus
// every failed, waiting or running step after it.
func visibleSteps(steps []thinkingStep, limit int) []int {
	out := make([]int, 0, limit)
	for i := range steps {
		if i < limit || thinkingStepHighSignal(&steps[i]) {
			out = append(out, i)
		}
	}
	return out
}

func (v *View) thinkingTimeline(slot *rowSlot, nowSig *ui.Signal[time.Time]) {
	g := slot.data.Peek().activity
	if g == nil {
		return
	}
	k, _ := v.look()
	now := func() time.Time { return nowSig.Get() }
	pageSig := v.activityPage("steps:" + g.key)
	ui.Column().Role(ui.RoleGroup).Label(l10n.L("Steps")).Style(
		s.PaddingTop(k.Px(8)), s.PaddingBottom(k.Px(2)),
	).Children(func() {
		ui.DynamicOn(func() int { return pageSig.Get() }, func(page int) {
			g := slot.data.Peek().activity
			if g == nil {
				return
			}
			visible := visibleSteps(g.steps, thinkingStepsDefault+page*thinkingStepsPage)
			for j, idx := range visible {
				step := g.steps[idx]
				v.thinkingStepRow(slot, g, step, j == 0, j == len(visible)-1, now)
			}
			if hidden := len(g.steps) - len(visible); hidden > 0 {
				v.thinkingStepsMoreButton(pageSig, hidden)
			}
		})
	})
}

// activityTimelineKey fingerprints the structure a mounted timeline draws
// statically: its steps, their status and labels. Live counting or chips
// changes leave it alone, so only those step rows update reactively.
func activityTimelineKey(g *activityGroup) string {
	if g == nil {
		return ""
	}
	var b strings.Builder
	b.Grow(64 + len(g.steps)*32)
	b.WriteString(g.key)
	if g.running {
		b.WriteByte('r')
	}
	if g.waiting {
		b.WriteByte('w')
	}
	if g.failed > 0 {
		b.WriteByte('f')
	}
	if !g.running {
		b.WriteString(strconv.FormatFloat(g.startedAt, 'g', -1, 64))
		b.WriteByte('/')
		b.WriteString(strconv.FormatFloat(g.endedAt, 'g', -1, 64))
		b.WriteByte('/')
		b.WriteString(strconv.FormatFloat(g.activeMs, 'g', -1, 64))
		b.WriteByte('/')
		b.WriteString(strconv.FormatFloat(g.thinkingMs, 'g', -1, 64))
		b.WriteByte('/')
		b.WriteString(strconv.Itoa(g.failed))
	}
	for i := range g.steps {
		st := &g.steps[i]
		b.WriteByte('|')
		b.WriteString(st.id)
		b.WriteByte(',')
		b.WriteString(strconv.Itoa(int(st.kind)))
		b.WriteByte(',')
		b.WriteString(strconv.Itoa(int(st.status)))
		b.WriteByte(',')
		if st.hasNestedFailure {
			b.WriteByte('!')
		}
		b.WriteString(strconv.Itoa(int(st.cat)))
		b.WriteByte(',')
		if st.call != nil {
			b.WriteString(st.call.Use.ID)
			b.WriteByte(':')
			b.WriteString(st.call.Use.Name)
		}
		if st.kind == stepWake {
			b.WriteString(";wake:")
			b.WriteString(strconv.FormatUint(wakeBlockSignature(stepWakeBlock(st)), 16))
		}
		if st.background {
			b.WriteString(";bg:")
			b.WriteString(st.jobID)
			b.WriteByte(':')
			b.WriteString(strconv.FormatBool(st.hasJob))
			b.WriteString(strconv.FormatBool(st.jobPending))
			if st.hasJob {
				b.WriteString(strconv.FormatBool(st.job.Done))
				b.WriteString(strconv.FormatBool(st.job.Failed()))
				b.WriteString(strconv.FormatBool(st.job.Terminated()))
				b.WriteString(st.job.Summary)
			}
		}
		if st.kind != stepScript && st.kind != stepWake {
			c := st.counts
			b.WriteByte(';')
			b.WriteString(strconv.Itoa(c.reads))
			b.WriteByte(',')
			b.WriteString(strconv.Itoa(c.edits))
			b.WriteByte(',')
			b.WriteString(strconv.Itoa(c.creates))
			b.WriteByte(',')
			b.WriteString(strconv.Itoa(c.updatedTasks))
			b.WriteByte(',')
			b.WriteString(strconv.Itoa(c.createdTasks))
			b.WriteByte(',')
			b.WriteString(strconv.Itoa(c.deletedTasks))
			b.WriteByte(',')
			b.WriteString(strconv.Itoa(c.messagedAgents))
			b.WriteByte(',')
			b.WriteString(strconv.Itoa(c.spawnedAgents))
			b.WriteByte(',')
			b.WriteString(strconv.Itoa(c.wroteSharedFiles))
			b.WriteByte(',')
			b.WriteString(strconv.Itoa(c.searches))
			b.WriteByte(',')
			b.WriteString(strconv.Itoa(c.lookups))
			b.WriteByte(',')
			b.WriteString(strconv.Itoa(c.commands))
			b.WriteByte(',')
			b.WriteString(strconv.Itoa(c.other))
			b.WriteByte(',')
			b.WriteString(strconv.Itoa(c.reports))
			b.WriteByte(',')
			b.WriteString(strconv.Itoa(c.metadata))
			b.WriteByte(',')
			b.WriteString(strconv.Itoa(len(st.items)))
		}
	}
	return b.String()
}

// activityStepAt reads one step from the row's latest activity group so
// reactive text in a mounted step row follows group updates.
func activityStepAt(slot *rowSlot, id string, fallback *thinkingStep) *thinkingStep {
	if g := slot.data.Get().activity; g != nil {
		if st := g.stepByID(id); st != nil {
			return st
		}
	}
	return fallback
}

func (v *View) thinkingStepsMoreButton(pageSig *ui.Signal[int], hidden int) {
	k, t := v.look()
	label := func() string {
		return countL(hidden, l10n.N("Show %d more step"), l10n.N("Show %d more steps"))
	}
	ui.Row().Style(s.PaddingLeft(k.Px(26)), s.PaddingBottom(k.Px(10))).Children(func() {
		b := ui.ButtonBase().Label(label).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Height(k.Px(24)), s.Gap(k.Px(4)),
			s.PaddingX(k.Px(6)), s.MarginLeft(-k.Px(6)), s.Radius(k.Px(8)),
			s.Cursor(s.CursorPointer), s.TextColor(t.MutedForeground),
			s.Hover(s.TextColor(t.Foreground), s.Background(t.Muted.Alpha(0.6))),
		).OnClick(func() {
			pageSig.Set(pageSig.Peek() + 1)
			v.hold()
		})
		b.Children(func() {
			k.Icon("chevron-down", 12, t.MutedForeground)
			kit.TextOf(k, label, 11.5, 16.5)
		})
	})
}

func (v *View) thinkingStepRow(slot *rowSlot, g *activityGroup, step thinkingStep, first, last bool, now func() time.Time) {
	k, t := v.look()
	open := v.stepOpenFor(&step)
	custom, hasCustom := v.stepCustom(&step)
	staticWake := step.kind == stepWake && !wakeHasDetail(stepWakeBlock(&step))
	content := func() {
		if step.background {
			v.backgroundStepContent(slot, &step, open)
			return
		}
		if hasCustom && custom.Icon != "" {
			iconColor := t.MutedForeground
			switch step.status {
			case stepFailedStatus:
				iconColor = t.DestructiveForeground
			case stepWaitingStatus:
				iconColor = t.AttentionForeground
			}
			k.Icon(custom.Icon, 13, iconColor)
		}
		labelStyle := s.Of(
			s.FontSize(k.Px(13)), s.FixedLineHeight(k.Px(20)), s.SingleLine(true),
			s.Shrink(1), s.MinWidth(0),
			s.TextColor(t.MutedForeground), s.GroupHover(s.TextColor(t.Foreground)),
		)
		if step.kind != stepWake {
			labelStyle = s.Of(labelStyle, s.Grow(1))
		}
		switch step.status {
		case stepFailedStatus:
			labelStyle = s.Of(labelStyle, s.FontWeight(s.Medium), s.TextColor(t.DestructiveForeground))
		case stepWaitingStatus:
			labelStyle = s.Of(labelStyle, s.FontWeight(s.Medium), s.TextColor(t.AttentionForeground))
		}
		kit.TextOf(k, func() string { return v.stepLabel(activityStepAt(slot, step.id, &step)) }, 13, 20).Style(labelStyle)
		if step.kind == stepWake {
			detail := func() string {
				_, d := transcript.WakeLabel(stepWakeBlock(activityStepAt(slot, step.id, &step)))
				return d
			}
			ui.Show(func() bool { return detail() != "" }, func() {
				kit.TextOf(k, func() string { return "· " + detail() }, 11.5, 20).Style(
					s.Font(k.Mono), s.TextColor(t.MutedForeground.Alpha(0.8)),
					s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				)
			})
			ui.Box().Style(s.Grow(1))
		}
		if step.kind == stepWorkstream && step.call != nil && step.status != stepFailedStatus {
			if kind, _ := step.call.Input["kind"].(string); kind != "" {
				if badge, color := v.reportKind(kind); badge != "" {
					ui.Row().Style(
						s.Height(k.Px(16)), s.PaddingX(k.Px(5)), s.Align(s.Center), s.NoShrink(true),
						theme.Border(t.Border), s.Radius(k.Px(4)),
					).Children(func() {
						k.Text(badge, 10, 14).Style(s.FontWeight(s.Medium), s.TextColor(color()))
					})
				}
			}
		}
		dur := func() float64 {
			return activityStepDurationMs(activityStepAt(slot, step.id, &step), now())
		}
		trailing := func() {
			if step.kind == stepScript {
				k.Icon("code", 12, t.MutedForeground.Alpha(0.5)).AccessHidden(true).Style(
					s.NoShrink(true),
					s.Opacity(func() float32 { return 0 }),
					s.GroupHover(s.Opacity(1)),
					s.GroupFocusWithin(s.Opacity(1)),
				)
			}
			ui.Show(func() bool { return dur() > 0 }, func() {
				kit.TextOf(k, func() string { return transcript.FormatDuration(dur()) }, 11.5, 20).AccessHidden(true).Style(
					s.TextColor(t.MutedForeground.Alpha(scriptTimeAlpha(t))), s.FontFeatures("tnum"), s.NoShrink(true),
				)
			})
		}
		if step.kind == stepScript {
			ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(8)), s.NoShrink(true)).Children(trailing)
		} else {
			trailing()
		}
	}
	ui.Row().Style(s.Align(s.Start), s.Gap(k.Px(10))).Children(func() {
		v.thinkingGutter(k, t, step, first, last)
		ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.PaddingBottom(k.Px(12))).Children(func() {
			if staticWake {
				ui.Row().Style(
					s.Direction(s.Horizontal), s.Align(s.Center), s.Width(s.Fill),
					s.Height(k.Px(20)), s.Gap(k.Px(10)),
				).Children(content)
				return
			}
			p := ui.CollapsibleBase(open)
			p.Trigger.Group().Label(func() string {
				return v.stepTriggerLabel(activityStepAt(slot, step.id, &step))
			}).OnChange(func() {
				if v.stepUser == nil {
					v.stepUser = map[string]int8{}
				}
				if open.Peek() {
					v.stepUser[step.id] = 1
				} else {
					v.stepUser[step.id] = -1
				}
				v.hold()
			}).Style(
				s.Direction(s.Horizontal), s.Align(s.Center), s.Width(s.Fill),
				s.Height(k.Px(20)), s.Gap(k.Px(10)), s.Cursor(s.CursorPointer),
			)
			p.Trigger.Children(content)
			v.thinkingChips(slot, &step)
			if step.kind == stepScript {
				v.thinkingScriptSubsteps(slot, &step, now)
			}
			p.Panel(func(panel ui.Element) {
				panel.Style(s.PaddingTop(k.Px(6)), s.PaddingBottom(k.Px(2)))
				ui.DynamicOn(func() *activityGroup { return slot.data.Get().activity }, func(cur *activityGroup) {
					if cur == nil {
						return
					}
					st := cur.stepByID(step.id)
					if st == nil {
						return
					}
					v.thinkingStepDetail(cur, *st)
				})
			})
		})
	})
}

// backgroundStepFallbackMark is the mark a background step shows when its job
// record is not in jobsSig yet: 0 running, 1 failed, 2 succeeded. A start
// result waiting for its job record stays running, not succeeded.
func backgroundStepFallbackMark(call *transcript.ToolCall, pending bool) int {
	switch {
	case pending || (call != nil && call.Result == nil):
		return 0
	case call != nil && transcript.StateOf(call) == transcript.CallFailed:
		return 1
	default:
		return 2
	}
}

// backgroundStepContent draws a background Execute step: the tool name and
// command summary, with the job's live state and duration at the end.
func (v *View) backgroundStepContent(slot *rowSlot, step *thinkingStep, open *ui.Signal[bool]) {
	k, t := v.look()
	call := step.call
	icon := "terminal"
	if call != nil {
		if ic := toolIcons[call.Use.Name]; ic != "" {
			icon = ic
		}
	}
	iconColor := t.MutedForeground
	labelStyle := s.Of(
		s.FontSize(k.Px(12.5)), s.FixedLineHeight(k.Px(18.75)), s.FontWeight(s.Medium),
		s.TextColor(t.MutedForeground), s.NoShrink(true), s.GroupHover(s.TextColor(t.Foreground)),
	)
	if step.status == stepFailedStatus {
		iconColor = t.DestructiveForeground
		labelStyle = s.Of(labelStyle, s.TextColor(t.DestructiveForeground))
	} else if step.status == stepRunningStatus {
		iconColor = t.Tint
	}
	k.Icon(icon, 13, iconColor)
	k.Text(backgroundStepName(step), 12.5, 18.75).Style(labelStyle)
	if summary := backgroundStepSummary(step); summary != "" {
		k.Text(summary, 11.5, 17.25).Style(
			s.Font(k.Mono), s.TextColor(t.MutedForeground),
			s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0),
		)
	} else {
		ui.Box().Style(s.Grow(1))
	}
	id := step.jobID
	if id == "" && call != nil {
		id = call.Use.ID
	}
	showJob := ui.NewMemo(func() bool {
		_, ok := v.job(id)
		return ok || step.hasJob
	})
	ui.Show(showJob, func() {
		v.jobMark(func() transcript.Job {
			if j, ok := v.job(id); ok {
				return j
			}
			return step.job
		})
	}, func() {
		switch backgroundStepFallbackMark(call, step.jobPending) {
		case 0:
			k.Spinner(14, t.MutedForeground).Role(ui.RoleStatus).Label(l10n.L("Running"))
		case 1:
			k.Icon("circle-x", 14, t.DestructiveForeground).Label(l10n.L("Failed"))
		default:
			k.Icon("check", 14, t.Success).Label(l10n.L("Succeeded"))
		}
	})
	v.quietChevron(open, 14)
}

// stepCustom returns the ToolView entry for a step's tool, if the app
// customised it: the step's own call, or its first call for a grouped step.
func (v *View) stepCustom(step *thinkingStep) (ToolView, bool) {
	if step == nil {
		return ToolView{}, false
	}
	call := step.call
	if call == nil {
		for i := range step.items {
			if step.items[i].call != nil {
				call = step.items[i].call
				break
			}
		}
	}
	if call == nil {
		return ToolView{}, false
	}
	return toolViewOf(call.Use.Name)
}

// stepIcon is the icon a step's trigger draws: the custom ToolView icon when
// the app gave one, else empty.
func (v *View) stepIcon(step *thinkingStep) string {
	if custom, ok := v.stepCustom(step); ok {
		return custom.Icon
	}
	return ""
}

// stepAutoOpen is a step's automatic open state: a tool the app asked to open
// opens itself. A failed step keeps its red marker and label but stays closed
// until the user opens it.
func (v *View) stepAutoOpen(step *thinkingStep) bool {
	if step == nil {
		return false
	}
	if custom, ok := v.stepCustom(step); ok {
		return custom.Open
	}
	return false
}

func (v *View) stepOpenFor(step *thinkingStep) *ui.Signal[bool] {
	if v.stepOpen == nil {
		v.stepOpen = map[string]*ui.Signal[bool]{}
	}
	sig := v.stepOpen[step.id]
	if sig == nil {
		sig = ui.NewSignal(v.stepAutoOpen(step))
		v.stepOpen[step.id] = sig
	}
	return sig
}

// stepTriggerLabel is a step's accessible name; a wake with work also names
// what it was about.
func (v *View) stepTriggerLabel(step *thinkingStep) string {
	if step != nil && step.background {
		return backgroundStepLabel(step)
	}
	label := v.stepLabel(step)
	if step != nil && step.kind == stepWake {
		if _, detail := transcript.WakeLabel(stepWakeBlock(step)); detail != "" {
			return label + ": " + detail
		}
	}
	return label
}

// stepLabel names a step, using the app's agent title for Workstream calls.
func (v *View) stepLabel(step *thinkingStep) string {
	if step != nil && step.kind == stepWorkstream && step.call != nil {
		if tool, ok := transcript.WorkstreamTool(step.call); ok {
			if tool == transcript.ToolRenameAgent {
				// A rename names the new title; the app's list may still hold
				// the old one.
				_, title := transcript.AgentOf(step.call)
				return transcript.WorkstreamLine(step.call, tool, title)
			}
			_, title, info := v.agentOf(step.call)
			if info.Title != "" {
				title = info.Title
			}
			return transcript.WorkstreamLine(step.call, tool, title)
		}
	}
	return activityStepLabel(step)
}

// thinkingGutter draws the 1px vertical rail and the step's node: a soft dot
// when done, a pulsing tint square while running, a red circle-x when failed,
// an amber clock when waiting.
func (v *View) thinkingGutter(k *kit.Kit, t *theme.Tokens, step thinkingStep, first, last bool) ui.Element {
	var line, mark ui.Path
	status := step.status
	return ui.Box().Style(s.Width(k.Px(16)), s.AlignSelf(s.Stretch), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
		cx := r.X + r.W/2
		cy := r.Y + k.Px(10)
		gap := k.Px(5.5)
		wire := k.Px(1)
		if wire < 1 {
			wire = 1
		}
		if !first && cy-gap > r.Y {
			line.Reset().MoveTo(cx, r.Y).LineTo(cx, cy-gap)
			p.StrokePath(&line, wire, t.Border.Alpha(0.7))
		}
		if !last && r.Y+r.H > cy+gap {
			line.Reset().MoveTo(cx, cy+gap).LineTo(cx, r.Y+r.H)
			p.StrokePath(&line, wire, t.Border.Alpha(0.7))
		}
		switch status {
		case stepRunningStatus:
			if p.ReduceMotion() {
				p.Fill(ui.Rect{X: cx - k.Px(3), Y: cy - k.Px(3), W: k.Px(6), H: k.Px(6)}, t.Tint, k.Px(1.5))
				return
			}
			paceRailGrid(p, 30)
			w := float32(p.Now().UnixNano()%int64(time.Second)) / float32(time.Second)
			pulse := 0.5 + 0.5*float32(math.Cos(2*math.Pi*float64(w)))
			size := k.Px(6) * (0.7 + 0.3*pulse)
			p.Fill(ui.Rect{X: cx - k.Px(4.5), Y: cy - k.Px(4.5), W: k.Px(9), H: k.Px(9)}, t.Tint.Alpha(0.16), k.Px(3))
			p.Fill(ui.Rect{X: cx - size/2, Y: cy - size/2, W: size, H: size}, t.Tint.Alpha(0.45+0.55*pulse), k.Px(1.5))
		case stepFailedStatus:
			mark.Reset().Circle(cx, cy, k.Px(5.5))
			p.StrokePath(&mark, k.Px(1.5), t.DestructiveForeground)
			mark.Reset().MoveTo(cx-k.Px(2.2), cy-k.Px(2.2)).LineTo(cx+k.Px(2.2), cy+k.Px(2.2))
			p.StrokePath(&mark, k.Px(1.5), t.DestructiveForeground)
			mark.Reset().MoveTo(cx+k.Px(2.2), cy-k.Px(2.2)).LineTo(cx-k.Px(2.2), cy+k.Px(2.2))
			p.StrokePath(&mark, k.Px(1.5), t.DestructiveForeground)
		case stepWaitingStatus:
			mark.Reset().Circle(cx, cy, k.Px(5.5))
			p.StrokePath(&mark, k.Px(1.5), t.AttentionForeground)
			mark.Reset().MoveTo(cx, cy-k.Px(3)).LineTo(cx, cy).LineTo(cx+k.Px(2), cy+k.Px(1.5))
			p.StrokePath(&mark, k.Px(1.5), t.AttentionForeground)
		default:
			p.Fill(ui.Rect{X: cx - k.Px(2.5), Y: cy - k.Px(2.5), W: k.Px(5), H: k.Px(5)}, t.MutedForeground.Alpha(0.5), k.Px(2.5))
		}
	})
}

type chipKind uint8

const (
	chipFile chipKind = iota
	chipTask
	chipAgent
	chipWeb
	chipQuery
	chipListAgents
)

type thinkingChip struct {
	kind    chipKind
	id      string
	label   string
	badge   string
	icon    string
	open    string
	tooltip string
}

// activityCleanPath normalizes a file path for a chip's identity: forward
// slashes and no . or .. segments, so the same file is one chip.
func activityCleanPath(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	if p == "" {
		return ""
	}
	if cleaned := path.Clean(p); cleaned != "" {
		return cleaned
	}
	return p
}

// pathTail is the last depth segments of a slash-separated path.
func pathTail(p string, depth int) string {
	segs := strings.Split(strings.Trim(p, "/"), "/")
	if len(segs) <= depth {
		return strings.Join(segs, "/")
	}
	return strings.Join(segs[len(segs)-depth:], "/")
}

func fileChip(p string) thinkingChip {
	p = activityCleanPath(p)
	label := activityShortPath(p)
	badge := "{ }"
	if i := strings.LastIndexByte(label, '.'); i >= 0 && i+1 < len(label) {
		ext := strings.ToLower(label[i+1:])
		if len(ext) > 3 {
			ext = ext[:3]
		}
		badge = ext
	}
	return thinkingChip{kind: chipFile, id: p, label: label, badge: badge, open: p, tooltip: p}
}

// chipKey identifies a chip by its target: two files with the same name in
// different folders, or two pages on one host, are different chips. Only a
// search term without a target dedupes by its label.
type chipKey struct {
	kind   chipKind
	target string
	label  string
}

func keyOfChip(c thinkingChip) chipKey {
	k := chipKey{kind: c.kind}
	switch c.kind {
	case chipFile, chipWeb, chipQuery:
		k.target = c.open
	case chipTask, chipAgent:
		k.target = c.id
	}
	if k.target == "" {
		k.label = c.label
	}
	return k
}

// addCallChip turns one call into its resource chip, if it has one; it returns
// false when the page limit is reached so callers stop scanning.
func addCallChip(call *transcript.ToolCall, add func(thinkingChip) bool) bool {
	if call == nil || transcript.IsMetadataTool(call.Use.Name) {
		return true
	}
	if kind := workstreamKindOf(call); kind != wsNone {
		switch kind {
		case wsUpdateTask, wsCreateTask, wsDeleteTask:
			id := activityTaskKey(call)
			return add(thinkingChip{kind: chipTask, id: id, label: id, badge: "#", tooltip: id})
		case wsWriteSharedFile:
			if p := activityStringInput(call, "path"); p != "" {
				return add(fileChip(p))
			}
			return true
		case wsSendMessage, wsSpawnAgent:
			id, title := transcript.AgentOf(call)
			if id == "" {
				id = activityStringInput(call, "agent_id")
			}
			label := title
			if label == "" {
				label = id
				if len(label) > 8 {
					label = label[:8]
				}
			}
			if label == "" {
				return true
			}
			return add(thinkingChip{kind: chipAgent, id: id, label: label, icon: "bot", tooltip: label})
		}
		return true
	}
	if transcript.IsReadOnlyWorkstreamTool(call.Use.Name) {
		_, name := transcript.ToolName(call.Use.Name)
		switch name {
		case transcript.ToolListAgents:
			return add(thinkingChip{kind: chipListAgents, id: call.Use.ID, label: name, icon: "users", tooltip: l10n.L("Listed available agents")})
		case transcript.ToolReadTask:
			if id := activityStringInput(call, "task_id"); id != "" {
				return add(thinkingChip{kind: chipTask, id: id, label: id, badge: "#", tooltip: id})
			}
			return add(thinkingChip{kind: chipQuery, id: call.Use.ID, label: l10n.L("Reading task"), icon: "search", tooltip: l10n.L("Reading task")})
		case transcript.ToolListTasks:
			return add(thinkingChip{kind: chipQuery, id: call.Use.ID, label: l10n.L("Tasks"), icon: "search", tooltip: l10n.L("Listing tasks")})
		}
		label := transcript.Summary(call)
		if label == "" {
			label = name
		}
		return add(thinkingChip{kind: chipQuery, id: call.Use.ID, label: label, icon: "search", tooltip: label})
	}
	switch activityCallCategory(call) {
	case catRead, catEdit, catCreate:
		p := activityCallPath(call)
		if p == "" || p == call.Use.ID {
			return true
		}
		return add(fileChip(p))
	case catSearch:
		if u := strings.TrimSpace(firstActivityInput(call, "url", "uri")); u != "" {
			return add(thinkingChip{kind: chipWeb, id: u, label: activityURLHost(u), icon: "globe", open: u, tooltip: u})
		}
		label := firstActivityInput(call, "path", "pattern", "query", "q")
		if label == "" {
			_, name := transcript.ToolName(call.Use.Name)
			label = name
		} else {
			label = activityShortPath(label)
		}
		return add(thinkingChip{kind: chipQuery, id: call.Use.ID, label: label, icon: "search", tooltip: label})
	case catOther:
		if p := firstActivityInput(call, "path", "file_path"); p != "" {
			return add(fileChip(p))
		}
		if q := firstActivityInput(call, "query", "url", "pattern"); q != "" {
			if strings.HasPrefix(q, "http://") || strings.HasPrefix(q, "https://") {
				return add(thinkingChip{kind: chipWeb, id: q, label: activityURLHost(q), icon: "globe", open: q, tooltip: q})
			}
			return add(thinkingChip{kind: chipQuery, id: call.Use.ID, label: q, icon: "search", tooltip: q})
		}
		_, name := transcript.ToolName(call.Use.Name)
		return add(thinkingChip{kind: chipQuery, id: call.Use.ID, label: name, icon: "wrench", tooltip: name})
	}
	return true
}

// stepChips derives a step's unique resource chips and mounts at most limit
// of them, so a Script with hundreds of nested reads never mounts more than
// the page shown. The total is the number of unique chips the step has in
// all, so "+N more" matches what expanding reveals.
func (v *View) stepChips(g *activityGroup, step *thinkingStep, limit int) ([]thinkingChip, int) {
	if step == nil || limit <= 0 {
		return nil, 0
	}
	var out []thinkingChip
	seen := map[chipKey]struct{}{}
	add := func(chip thinkingChip) bool {
		key := keyOfChip(chip)
		if _, ok := seen[key]; ok {
			return true
		}
		seen[key] = struct{}{}
		if len(out) < limit {
			out = append(out, chip)
		}
		return true
	}
	switch step.kind {
	case stepWorkstream, stepMetadata:
		for i := range step.items {
			addCallChip(step.items[i].call, add)
		}
	case stepTool:
		for i := range step.items {
			addCallChip(step.items[i].call, add)
		}
	case stepScript:
		if step.call == nil {
			return nil, 0
		}
		for _, nested := range step.call.Nested {
			addCallChip(nested, add)
		}
	default:
		return nil, 0
	}
	if hasDuplicateFileLabels(out) {
		disambiguateFileChips(step, out)
	}
	return out, len(seen)
}

func hasDuplicateFileLabels(chips []thinkingChip) bool {
	if len(chips) < 2 {
		return false
	}
	seen := map[string]struct{}{}
	for i := range chips {
		if chips[i].kind != chipFile {
			continue
		}
		if _, ok := seen[chips[i].label]; ok {
			return true
		}
		seen[chips[i].label] = struct{}{}
	}
	return false
}

// disambiguateFileChips expands the labels of visible file chips whose base
// name repeats in the step, so /repo/a/index.ts and /repo/b/index.ts read
// a/index.ts and b/index.ts. It runs only when a visible label collides.
func disambiguateFileChips(step *thinkingStep, chips []thinkingChip) {
	need := map[string]bool{}
	counts := map[string]int{}
	for i := range chips {
		if chips[i].kind == chipFile {
			counts[chips[i].label]++
		}
	}
	for label, n := range counts {
		if n > 1 {
			need[label] = true
		}
	}
	paths := map[string][]string{}
	seen := map[chipKey]struct{}{}
	collect := func(chip thinkingChip) bool {
		if chip.kind != chipFile || !need[chip.label] {
			return true
		}
		key := keyOfChip(chip)
		if _, ok := seen[key]; ok {
			return true
		}
		seen[key] = struct{}{}
		paths[chip.label] = append(paths[chip.label], chip.open)
		return true
	}
	switch step.kind {
	case stepWorkstream, stepMetadata:
		for i := range step.items {
			addCallChip(step.items[i].call, collect)
		}
	case stepTool:
		for i := range step.items {
			addCallChip(step.items[i].call, collect)
		}
	case stepScript:
		if step.call != nil {
			for _, nested := range step.call.Nested {
				addCallChip(nested, collect)
			}
		}
	}
	for i := range chips {
		if chips[i].kind != chipFile || !need[chips[i].label] {
			continue
		}
		list := paths[chips[i].label]
		for depth := 2; depth <= 32; depth++ {
			lab := pathTail(chips[i].open, depth)
			unique := true
			for _, p := range list {
				if p != chips[i].open && pathTail(p, depth) == lab {
					unique = false
					break
				}
			}
			if unique {
				chips[i].label = lab
				break
			}
		}
	}
}

// scriptChipCache holds the unique chips of a Script step in call order so
// live nested calls add only the new calls instead of rescanning the run.
type scriptChipCache struct {
	owner   string
	calls   []*transcript.ToolCall
	unique  []thinkingChip
	seen    map[chipKey]struct{}
	version uint64
}

// callChipsOf is the chips one call adds, for comparing a replaced nested
// call before and after its result arrives.
func callChipsOf(call *transcript.ToolCall) []thinkingChip {
	var out []thinkingChip
	addCallChip(call, func(chip thinkingChip) bool {
		out = append(out, chip)
		return true
	})
	return out
}

// cachedScriptChips syncs a Script step's cached chips with its Nested calls.
func (v *View) cachedScriptChips(step *thinkingStep) ([]thinkingChip, uint64) {
	if step == nil || step.kind != stepScript || step.call == nil {
		return nil, 0
	}
	if v.chipCaches == nil {
		v.chipCaches = map[string]*scriptChipCache{}
	}
	c := v.chipCaches[step.id]
	if c == nil {
		c = &scriptChipCache{seen: map[chipKey]struct{}{}}
		v.chipCaches[step.id] = c
	}
	nested := step.call.Nested
	valid := step.call.Use.ID == c.owner && len(nested) >= len(c.calls)
	rebuild := false
	if valid {
		for i := range c.calls {
			if c.calls[i] == nested[i] {
				continue
			}
			// A result patched onto a nested call keeps its Use identity but
			// can change a result-derived chip, such as an agent's title.
			if c.calls[i] == nil || nested[i] == nil ||
				c.calls[i].Use.ID != nested[i].Use.ID || c.calls[i].Use.Name != nested[i].Use.Name {
				valid = false
				break
			}
			if !slices.Equal(callChipsOf(c.calls[i]), callChipsOf(nested[i])) {
				rebuild = true
				break
			}
			c.calls[i] = nested[i]
		}
	}
	if !valid || rebuild {
		c.owner = step.call.Use.ID
		c.calls = c.calls[:0]
		c.unique = c.unique[:0]
		clear(c.seen)
		c.version++
	}
	if len(c.calls) < len(nested) {
		add := func(chip thinkingChip) bool {
			key := keyOfChip(chip)
			if _, ok := c.seen[key]; ok {
				return true
			}
			c.seen[key] = struct{}{}
			c.unique = append(c.unique, chip)
			c.version++
			return true
		}
		for i := len(c.calls); i < len(nested); i++ {
			addCallChip(nested[i], add)
		}
		c.calls = append(c.calls, nested[len(c.calls):]...)
	}
	return c.unique, c.version
}

// renderedStepChips returns a step's chips for limit and the version that
// changes whenever the Script cache's visible chip set changes.
func (v *View) renderedStepChips(step *thinkingStep, limit int) ([]thinkingChip, int, uint64) {
	if step == nil {
		return nil, 0, 0
	}
	if step.kind == stepScript {
		unique, version := v.cachedScriptChips(step)
		if len(unique) == 0 || limit <= 0 {
			return nil, len(unique), version
		}
		n := min(limit, len(unique))
		out := append([]thinkingChip(nil), unique[:n]...)
		if hasDuplicateFileLabels(out) {
			disambiguateFileChips(step, out)
		}
		return out, len(unique), version
	}
	chips, total := v.stepChips(nil, step, limit)
	return chips, total, 0
}

type chipsViewKey struct {
	id      string
	page    int
	version uint64
}

func (v *View) thinkingChips(slot *rowSlot, step *thinkingStep) {
	if step == nil {
		return
	}
	if step.kind != stepTool && step.kind != stepScript && step.kind != stepWorkstream && step.kind != stepMetadata {
		return
	}
	if step.kind == stepScript && step.call == nil {
		return
	}
	id := step.id
	pageSig := v.activityPage("chips:" + id)
	k, _ := v.look()
	ui.DynamicOn(func() chipsViewKey {
		cur := activityStepAt(slot, id, step)
		_, _, version := v.renderedStepChips(cur, 0)
		return chipsViewKey{id: id, page: pageSig.Get(), version: version}
	}, func(key chipsViewKey) {
		cur := slot.data.Peek().activity.stepByID(id)
		if cur == nil {
			cur = step
		}
		limit := thinkingChipsDefault + key.page*thinkingChipsPage
		chips, total, _ := v.renderedStepChips(cur, limit)
		if len(chips) == 0 {
			return
		}
		remaining := total - len(chips)
		ui.Row().Style(
			s.Wrap(true), s.Gap(k.Px(6)), s.MarginTop(k.Px(8)), s.Padding(1, 0, 2, 0), s.Align(s.Center),
		).Children(func() {
			for _, chip := range chips {
				v.thinkingChip(chip)
			}
			if key.page > 0 || remaining > 0 {
				label := l10n.L("+%d more", remaining)
				if remaining <= 0 {
					label = l10n.L("Show less")
				}
				v.thinkingChipsMore(pageSig, key.page, label)
			}
		})
	})
}

func (v *View) thinkingChip(chip thinkingChip) {
	k, t := v.look()
	label := chip.label
	tooltip := chip.tooltip
	if chip.kind == chipTask && v.env.Task != nil {
		if info, ok := v.env.Task(chip.id); ok && info.Title != "" {
			tooltip = chip.id + " · " + info.Title
		}
	}
	if chip.kind == chipAgent && v.env.Agent != nil {
		if info, ok := v.env.Agent(chip.id); ok && info.Title != "" {
			tooltip = info.Title
		}
	}
	b := ui.ButtonBase().Label(label).Tooltip(tooltip).Style(
		s.Direction(s.Horizontal), s.Align(s.Center),
		s.Height(k.Dense(24, 26)), s.Padding(0, k.Px(8), 0, k.Px(6)), s.Gap(k.Px(6)),
		s.Radius(k.Px(6)), s.NoShrink(true), s.Cursor(s.CursorPointer),
		s.Background(t.Card), s.BorderWidth(1), s.BorderColor(t.Border),
		s.TextColor(t.Foreground.Alpha(0.88)),
		s.Hover(s.Background(t.Muted)),
	).OnClick(func() { v.openChip(chip) })
	b.Children(func() {
		ui.Box().Style(
			s.Width(k.Px(14)), s.Height(k.Px(14)), s.Radius(k.Px(4)), s.NoShrink(true),
			s.Background(t.Muted), s.Align(s.Center), s.Justify(s.Center),
		).Children(func() {
			if chip.icon != "" {
				k.Icon(chip.icon, 10, t.MutedForeground)
			} else {
				k.Text(chip.badge, 8, 12).Style(s.Font(k.Mono), s.FontWeight(s.Medium), s.TextColor(t.MutedForeground))
			}
		})
		k.Text(label, 12, 16).Style(s.SingleLine(true), s.MaxWidth(k.Px(200)))
	})
}

func (v *View) thinkingChipsMore(pageSig *ui.Signal[int], page int, label string) {
	k, t := v.look()
	expanded := func() bool { return page > 0 }
	b := ui.ButtonBase().Label(func() string { return label }).Expanded(expanded).Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		s.Height(k.Dense(24, 26)), s.Padding(0, k.Px(8)),
		s.Radius(k.Px(6)), s.NoShrink(true), s.Cursor(s.CursorPointer),
		s.BorderWidth(1), s.BorderColor(t.Border.Alpha(0.5)),
		s.TextColor(t.MutedForeground),
		s.Hover(s.Background(t.Muted), s.TextColor(t.Foreground)),
	).OnClick(func() {
		if page > 0 {
			pageSig.Set(0)
		} else {
			pageSig.Set(page + 1)
		}
		v.hold()
	})
	b.Children(func() {
		k.Text(label, 12, 16).Style(s.FontWeight(s.Medium))
	})
}

func (v *View) openChip(chip thinkingChip) {
	switch chip.kind {
	case chipTask:
		if chip.id != "" {
			v.openChipLink("task://" + chip.id)
		}
	case chipAgent:
		if chip.id != "" && !v.openChipLink("agent://"+chip.id) && v.env.OpenSession != nil {
			v.env.OpenSession(chip.id)
		}
	case chipListAgents:
		if v.env.OpenAgents != nil {
			v.env.OpenAgents()
		}
	case chipFile, chipWeb, chipQuery:
		if chip.open != "" {
			v.openChipLink(chip.open)
		}
	}
}

func (v *View) openChipLink(u string) bool {
	if v.md.OnLink != nil {
		return v.md.OnLink(u)
	}
	return v.env.OnLink != nil && v.env.OnLink(u)
}

func stepBlockText(step *thinkingStep) string {
	if step == nil {
		return ""
	}
	return activityBlockText(step.e, step.block)
}

func activityBlockText(e *transcript.Entry, block int) string {
	if e == nil || block < 0 || block >= len(e.Blocks) {
		return ""
	}
	return e.Blocks[block].Text
}

func (v *View) thinkingStepDetail(g *activityGroup, step thinkingStep) {
	k, t := v.look()
	// A light left hairline rather than a heavy filled card: thinking reads
	// as part of the timeline, and tool details keep their own surfaces.
	ui.Column().Style(
		s.Padding(k.Px(2), 0, k.Px(4), k.Px(10)), s.Gap(k.Px(6)),
		s.BorderWidth(0, 0, 0, 1), s.BorderColor(t.Border.Alpha(0.55)),
	).Children(func() {
		switch step.kind {
		case stepThinking:
			ui.Column().Selectable().Children(func() {
				if len(step.items) <= 1 {
					markdownText(func() string { return stepBlockText(&step) }, func() bool { return true }, v.md.Options(k, mdThinking), false)
					return
				}
				for i := range step.items {
					if i > 0 {
						ui.Box().Style(s.Height(k.Px(8)))
					}
					it := step.items[i]
					markdownText(func() string { return activityBlockText(it.e, it.block) }, func() bool { return true }, v.md.Options(k, mdThinking), false)
				}
			})
		case stepTool, stepAsk, stepMetadata:
			for i := range step.items {
				if step.background {
					v.backgroundStepDetail(step.items[i].call)
					continue
				}
				v.thinkingCallDetail(step.items[i].call)
			}
			if step.error != "" && len(step.items) == 0 {
				k.Text(step.error, 11.5, 18).Selectable().Style(s.Font(k.Mono), s.TextColor(t.DestructiveForeground))
			}
		case stepWorkstream:
			v.thinkingWorkstreamDetail(step.call)
			if step.error != "" {
				k.Text(step.error, 11.5, 18).Selectable().Style(s.Font(k.Mono), s.TextColor(t.DestructiveForeground))
			}
		case stepScript:
			if step.call != nil {
				v.scriptDetail(step.call, v.scriptRun(step.call))
				v.thinkingNestedCalls(step)
			}
		case stepWait:
			if step.call != nil {
				v.scriptDetail(step.call, v.scriptRun(step.call))
				v.thinkingNestedCalls(step)
			}
		case stepWake:
			v.wakeDetail(stepWakeBlock(&step))
		}
	})
}

// backgroundStepDetail shows a background Execute's command, its job state
// and its output preview; it follows a late job state reactively.
func (v *View) backgroundStepDetail(call *transcript.ToolCall) {
	if call == nil {
		return
	}
	k, t := v.look()
	res := v.result(call)
	job := ui.NewMemo(func() transcript.Job {
		j, _ := v.job(call.Use.ID)
		return j
	})
	mono := func(text string, color s.Color) ui.Element {
		return k.Text(text, 11.5, 20).Selectable().Style(s.Font(k.Mono), s.TextColor(color))
	}
	ui.Column().Style(
		s.Margin(k.Px(2), 0, k.Px(4), 0),
		theme.Surface(t.Card.Alpha(0.6), t.Border, k.Px(10)), s.Overflow(s.Clip),
	).Children(func() {
		input := transcript.InputText(call)
		ui.ScrollView().Style(s.MaxHeight(k.Px(384))).Children(func() {
			ui.Column().Style(s.Padding(k.Px(10))).Children(func() {
				if input != "" {
					mono(input, t.Foreground)
				}
				ui.Show(func() bool { return job.Get().ID != "" }, func() {
					kit.TextOf(k, func() string { return v.JobState(job.Get()) }, 11.5, 20).Selectable().Style(
						s.Font(k.Mono), s.TextColor(t.Foreground),
					)
				}, func() {
					switch {
					case v.backgroundStartPending(call):
						mono(l10n.L("Running"), t.MutedForeground)
					case res.Status != nil:
						color, icon, msg := t.Success, "check", l10n.L("Succeeded")
						if !res.Status.Success {
							color, icon, msg = t.DestructiveForeground, "circle-x", l10n.L("Failed")
						}
						if res.Status.Message != "" {
							msg = res.Status.Message
						}
						ui.Row().Style(s.Gap(k.Px(6)), s.MarginTop(k.Px(4)), s.Align(s.Center)).Children(func() {
							k.Icon(icon, 14, color)
							mono(msg, color)
						})
					case res.Text != "":
						color := t.MutedForeground
						if res.IsError {
							color = t.DestructiveForeground
						}
						mono(transcript.TruncateLines(res.Text, resultPreviewLines), color)
					case res.Pending:
						mono(l10n.L("Running"), t.MutedForeground)
					}
				})
			})
		})
		ui.Show(func() bool {
			j := job.Get()
			return j.ID != "" && v.ShowsOutput(j)
		}, func() {
			ui.Box().Style(theme.Hairline(t.Border))
			v.JobOutput(ui.Untrack(func() transcript.Job { return job.Get() }))
		})
	})
}

func (v *View) thinkingCallDetail(call *transcript.ToolCall) {
	if call == nil {
		return
	}
	if custom, ok := toolViewOf(call.Use.Name); ok && custom.Detail != nil {
		v.customToolDetail(custom, call, v.result(call))
		return
	}
	k, t := v.look()
	server, name := transcript.ToolName(call.Use.Name)
	res := v.result(call)
	title := name
	if server != "" {
		title = server + " · " + name
	}
	summary := transcript.Summary(call)
	ui.Column().Style(s.Gap(k.Px(4)), s.MarginBottom(k.Px(4))).Children(func() {
		ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
			k.Text(title, 11.5, 17).Style(s.FontWeight(s.Medium), s.TextColor(t.Foreground.Alpha(0.85)), s.NoShrink(true))
			if summary != "" {
				k.Text(summary, 11, 17).Style(
					s.Font(k.Mono), s.TextColor(t.MutedForeground),
					s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				)
			}
			if res.IsError {
				k.Icon("circle-x", 12, t.DestructiveForeground)
			}
		})
		mono := func(text string, color s.Color) ui.Element {
			return k.Text(text, 11.5, 18).Selectable().Style(s.Font(k.Mono), s.TextColor(color))
		}
		input := transcript.InputText(call)
		if res.Diff != nil {
			mono(input, t.Foreground)
			v.diffView(res.Diff)
			return
		}
		if input != "" {
			mono(transcript.TruncateLines(input, resultPreviewLines), t.MutedForeground)
		}
		switch {
		case res.Status != nil:
			msg := res.Status.Message
			if msg == "" {
				if res.Status.Success {
					msg = l10n.L("Succeeded")
				} else {
					msg = l10n.L("Failed")
				}
			}
			color := t.Success
			if !res.Status.Success {
				color = t.DestructiveForeground
			}
			mono(msg, color)
		case res.Text != "":
			color := t.MutedForeground
			if res.IsError {
				color = t.DestructiveForeground
			}
			mono(transcript.TruncateLines(res.Text, resultPreviewLines), color)
		}
		for i, img := range res.Images {
			v.picture(call.Use.ID+":"+strconv.Itoa(i), img, 240, l10n.L("Picture from %s", call.Use.Name), callImageName(call))
		}
	})
}

func (v *View) thinkingWorkstreamDetail(call *transcript.ToolCall) {
	if call == nil {
		return
	}
	k, t := v.look()
	body := ""
	for _, key := range []string{"message", "prompt", "content"} {
		if s := activityStringInput(call, key); s != "" {
			body = s
			break
		}
	}
	if body != "" {
		ui.Column().Selectable().Children(func() { v.reply(body, mdReply) })
	}
	if text := transcript.ResultText(call.Result); text != "" {
		color := t.MutedForeground
		if callIsError(call) {
			color = t.DestructiveForeground
		}
		k.Text(transcript.TruncateLines(text, resultPreviewLines), 11.5, 18).Selectable().Style(s.Font(k.Mono), s.TextColor(color))
	}
}

// thinkingNestedCalls lists a Script's nested calls inside its single-level
// detail, section by section, paging 50 at a time so a 993-call run never
// mounts its whole list.
func (v *View) thinkingNestedCalls(step thinkingStep) {
	call := step.call
	if call == nil || len(call.Nested) == 0 {
		return
	}
	k, t := v.look()
	pageSig := v.activityPage("nested:" + step.id)
	ui.Column().Style(s.MarginTop(k.Px(4)), s.Gap(k.Px(2))).Children(func() {
		ui.DynamicOn(func() int { return pageSig.Get() }, func(page int) {
			limit := activityPage + page*activityMore
			if limit > len(call.Nested) {
				limit = len(call.Nested)
			}
			shown := 0
			full := false
			renderCall := func(c *transcript.ToolCall) {
				if shown >= limit {
					full = true
					return
				}
				shown++
				if tool, ok := transcript.WorkstreamTool(c); ok {
					v.workstreamRow(c, tool)
					return
				}
				v.renderToolRowWith(c, toolRowOptions{nestedInScript: true})
			}
			sections, unknown := transcript.MapScriptSections(call, v.scriptSections(call))
			for _, sec := range sections {
				if len(sec.Calls) == 0 {
					continue
				}
				label := sec.Comment
				if label == "" {
					label = sectionFallbackLabel(sec)
				}
				k.Text(label, 11, 16).Style(s.Font(k.Mono), s.TextColor(t.MutedForeground), s.SingleLine(true))
				for _, c := range sec.Calls {
					renderCall(c)
					if full {
						break
					}
				}
				if full {
					break
				}
			}
			if !full {
				for _, c := range unknown {
					renderCall(c)
					if full {
						break
					}
				}
			}
			if limit < len(call.Nested) {
				v.activityMoreButton(pageSig, len(call.Nested)-limit, activityAllReads(call.Nested))
			}
		})
	})
}

func sectionFallbackLabel(sec transcript.ScriptCallSection) string {
	tools := sec.Tools
	if len(tools) == 0 {
		seen := map[string]bool{}
		for _, c := range sec.Calls {
			name := c.Use.Name
			if !seen[name] {
				seen[name] = true
				tools = append(tools, name)
			}
		}
	}
	if len(tools) == 0 {
		return l10n.L("Script")
	}
	return strings.Join(tools, " · ")
}

func activityPathSet(calls []*transcript.ToolCall) map[string]struct{} {
	set := map[string]struct{}{}
	for _, c := range calls {
		if c.Use.Name == "Read" {
			set[activityCallPath(c)] = struct{}{}
		}
	}
	return set
}

func activityAllReads(calls []*transcript.ToolCall) bool {
	if len(calls) == 0 {
		return false
	}
	for _, c := range calls {
		if c.Use.Name != "Read" {
			return false
		}
	}
	return true
}

func (v *View) activityMoreButton(pageSig *ui.Signal[int], remaining int, files bool) {
	k, t := v.look()
	labelFn := func() string {
		if files {
			return countL(remaining, l10n.N("Show the other %d file"), l10n.N("Show the other %d files"))
		}
		return countL(remaining, l10n.N("Show the other %d item"), l10n.N("Show the other %d items"))
	}
	b := ui.ButtonBase().Label(labelFn).Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.AlignSelf(s.Start),
		s.Height(k.Px(24)), s.Gap(k.Px(6)), s.PaddingX(k.Px(6)), s.MarginLeft(-k.Px(6)),
		s.Radius(k.Px(8)), s.Cursor(s.CursorPointer),
		s.TextColor(t.MutedForeground),
		s.Hover(s.TextColor(t.Foreground), s.Background(t.Muted.Alpha(0.6))),
	).OnClick(func() {
		pageSig.Set(pageSig.Peek() + 1)
		v.hold()
	})
	b.Children(func() {
		k.Icon("chevron-down", 12, t.MutedForeground)
		kit.TextOf(k, labelFn, 11.5, 16.5)
	})
}

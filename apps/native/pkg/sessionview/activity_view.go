package sessionview

import (
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

const (
	activityPage = 50
	activityMore = 100
)

func (v *View) nowTime() time.Time {
	if v.env.Now != nil {
		return v.env.Now()
	}
	return time.Now()
}

// activityNowSignal is the clock a running Activity Summary reads; it ticks
// once a second while the row is mounted and running, and stops when the
// group ends, the row unmounts, the window is suspended or motion is reduced.
func (v *View) activityNowSignal(slot *rowSlot) *ui.Signal[time.Time] {
	nowSig := ui.NewSignal(v.nowTime())
	reduce := ui.Untrack(func() bool { return ui.Current().Preferences().ReduceMotion })
	var timer *time.Timer
	stopped := false
	gen := 0
	isRunning := func() bool {
		g := slot.data.Peek().activity
		return g != nil && g.running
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
		return g != nil && g.running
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

// activitySummaryRow draws one Activity Summary: a quiet single-line completed
// summary, a two-line live summary while it runs, and the expanded tree.
func (v *View) activitySummaryRow(slot *rowSlot) {
	k, t := v.look()
	init := slot.data.Peek()
	g := init.activity
	if g == nil {
		return
	}
	open := v.flag(g.key, false)
	nowSig := v.activityNowSignal(slot)
	running := func() bool {
		a := slot.data.Get().activity
		return a != nil && a.running
	}
	p := ui.CollapsibleBase(open)
	p.Trigger.Label(func() string { return v.activityAccessibleLabel(slot.data.Get().activity, nowSig.Peek()) })
	p.Trigger.OnChange(func() { v.hold() })
	p.Trigger.Group()
	p.Trigger.Style(
		s.Direction(s.Vertical), s.Align(s.Start), s.Width(s.Fill),
		s.Padding(k.Px(0), k.Px(6)), s.MarginLeft(-k.Px(6)), s.Radius(k.Px(8)),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(t.Muted.Alpha(0.6))),
	)
	p.Trigger.Children(func() {
		ui.Show(running, func() {
			v.activityRunningHeader(k, t, slot, nowSig, open)
		}, func() {
			v.activityCompletedHeader(k, t, slot, open)
		})
	})
	p.Panel(func(panel ui.Element) {
		panel.Style(
			s.MarginLeft(k.Px(7)), s.MarginTop(k.Px(4)),
			s.BorderWidth(0, 0, 0, 1), s.BorderColor(t.Border), s.BorderStyle(s.Dashed),
			s.PaddingLeft(k.Px(12)), s.PaddingBottom(k.Px(4)),
		)
		ui.DynamicOn(func() *activityGroup { return slot.data.Get().activity }, func(g *activityGroup) {
			if g == nil {
				return
			}
			v.activityExpanded(g)
		})
	})
}

func (v *View) activityAccessibleLabel(g *activityGroup, now time.Time) string {
	if g == nil {
		return l10n.L("Script")
	}
	if g.running {
		main, mono := activityCurrentText(g.current)
		if main == "" {
			main = l10n.L("Script")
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
	return l10n.L("Script")
}

func (v *View) activityCompletedHeader(k *kit.Kit, t *theme.Tokens, slot *rowSlot, open *ui.Signal[bool]) {
	ui.Row().Style(s.Height(k.Px(24)), s.Align(s.Center), s.Gap(k.Px(6))).Children(func() {
		ui.Spans(func() []ui.Span {
			g := slot.data.Get().activity
			if g == nil {
				return nil
			}
			return activityCompletedSpans(k, t, g)
		}).Style(
			s.FontSize(k.Px(12.5)), s.FixedLineHeight(k.Px(18.75)),
			s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
		)
		v.chevron(open, 12, t.MutedForeground)
	})
}

func activityCompletedSpans(k *kit.Kit, t *theme.Tokens, g *activityGroup) []ui.Span {
	summary := s.Of(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground), s.GroupHover(s.TextColor(t.Foreground)))
	sep := s.Of(s.TextColor(t.MutedForeground.Alpha(0.55)))
	timeStyle := s.Of(s.FontSize(k.Px(11.5)), s.FontFeatures("tnum"), s.TextColor(t.MutedForeground), s.GroupHover(s.TextColor(t.Foreground)))
	failStyle := s.Of(s.FontWeight(s.Medium), s.TextColor(t.DestructiveForeground))
	phrases := activityPhrases(g)
	if len(phrases) == 0 && g.failed == 0 {
		phrases = []string{l10n.L("Script")}
	}
	var spans []ui.Span
	addSep := func() {
		if len(spans) > 0 {
			spans = append(spans, ui.Span{Text: " · ", Style: sep})
		}
	}
	for _, p := range phrases {
		addSep()
		spans = append(spans, ui.Span{Text: p, Style: summary})
	}
	if len(phrases) > 0 && !activityOnlyThinking(g) {
		if d := activityDurationMs(g); d >= 1000 {
			addSep()
			spans = append(spans, ui.Span{Text: l10n.L("Took %s", transcript.FormatDuration(d)), Style: timeStyle})
		}
	}
	if f := activityFailedText(g.failed); f != "" {
		addSep()
		spans = append(spans, ui.Span{Text: f, Style: failStyle})
	}
	return spans
}

func (v *View) activityRunningHeader(k *kit.Kit, t *theme.Tokens, slot *rowSlot, nowSig *ui.Signal[time.Time], open *ui.Signal[bool]) {
	ui.Column().Style(s.Width(s.Fill), s.PaddingY(k.Px(2)), s.Gap(k.Px(2))).Children(func() {
		ui.Row().Style(s.Height(k.Px(22)), s.Align(s.Center), s.Gap(k.Px(7))).Children(func() {
			currentText := func() (string, string) {
				g := slot.data.Get().activity
				if g == nil {
					return "", ""
				}
				return activityCurrentText(g.current)
			}
			sp := k.Spinner(12, t.MutedForeground)
			sp.Role(ui.RoleStatus).Label(func() string {
				main, _ := currentText()
				return main
			})
			kit.TextOf(k, func() string {
				main, _ := currentText()
				return main
			}, 12.5, 18.75).Style(s.FontWeight(s.Medium), s.TextColor(t.Foreground.Alpha(0.86)), s.NoShrink(true))
			ui.Show(func() bool {
				_, mono := currentText()
				return mono != ""
			}, func() {
				kit.TextOf(k, func() string {
					_, mono := currentText()
					return mono
				}, 11.5, 16.5).Style(
					s.Font(k.Mono), s.TextColor(t.MutedForeground),
					s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				)
			})
			ui.Box().Style(s.Grow(1))
			kit.TextOf(k, func() string {
				g := slot.data.Get().activity
				if g == nil {
					return ""
				}
				elapsed := float64(nowSig.Get().UnixMilli()) - g.startedAt
				if elapsed < 0 {
					elapsed = 0
				}
				return transcript.FormatDuration(elapsed)
			}, 11.5, 16.5).AccessHidden(true).Style(
				s.TextColor(t.MutedForeground), s.FontFeatures("tnum"), s.NoShrink(true),
			)
			v.chevron(open, 12, t.MutedForeground)
		})
		ui.Show(func() bool {
			g := slot.data.Get().activity
			return g != nil && activityPlainSummary(g) != ""
		}, func() {
			ui.Box().Style(s.Width(s.Fill), s.PaddingLeft(k.Px(19))).Children(func() {
				ui.Spans(func() []ui.Span {
					g := slot.data.Get().activity
					if g == nil {
						return nil
					}
					return activityRunningSummarySpans(k, t, g)
				}).Style(
					s.FontSize(k.Px(11.5)), s.FixedLineHeight(k.Px(16.5)),
					s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				)
			})
		})
	})
}

func activityRunningSummarySpans(k *kit.Kit, t *theme.Tokens, g *activityGroup) []ui.Span {
	strong := s.Of(s.FontWeight(s.Medium), s.TextColor(t.Foreground.Alpha(0.72)))
	sep := s.Of(s.TextColor(t.MutedForeground.Alpha(0.55)))
	failStyle := s.Of(s.FontWeight(s.Medium), s.TextColor(t.DestructiveForeground))
	phrases := activityPhrases(g)
	var spans []ui.Span
	addSep := func() {
		if len(spans) > 0 {
			spans = append(spans, ui.Span{Text: " · ", Style: sep})
		}
	}
	for _, p := range phrases {
		addSep()
		spans = append(spans, ui.Span{Text: p, Style: strong})
	}
	if f := activityFailedText(g.failed); f != "" {
		addSep()
		spans = append(spans, ui.Span{Text: f, Style: failStyle})
	}
	return spans
}

func filterFailedCalls(calls []*transcript.ToolCall) []*transcript.ToolCall {
	out := make([]*transcript.ToolCall, 0, len(calls))
	for _, c := range calls {
		if !callIsFailedResult(c) {
			out = append(out, c)
		}
	}
	return out
}

func isSearchToolName(name string) bool {
	return transcript.IsSearchTool(name)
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

func activitySectionCallsLabel(calls []*transcript.ToolCall) string {
	if len(calls) == 0 {
		return ""
	}
	allRead, allSearch, allLookup := true, true, true
	for _, c := range calls {
		if c.Use.Name != "Read" {
			allRead = false
		}
		if !isSearchToolName(c.Use.Name) {
			allSearch = false
		}
		if !transcript.IsReadOnlyWorkstreamTool(c.Use.Name) {
			allLookup = false
		}
	}
	switch {
	case allRead:
		return countL(len(activityPathSet(calls)), l10n.N("%d file"), l10n.N("%d files"))
	case allSearch:
		return countL(len(calls), l10n.N("Searched %d time"), l10n.N("Searched %d times"))
	case allLookup:
		return countL(len(calls), l10n.N("Looked up %d time"), l10n.N("Looked up %d times"))
	}
	return countCallsLabel(len(calls))
}

func countCallsLabel(n int) string {
	if n == 1 {
		return l10n.L("1 call")
	}
	return l10n.L("%d calls", n)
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

func (v *View) activityExpanded(g *activityGroup) {
	k, _ := v.look()
	ui.Column().Style(s.Gap(k.Px(2))).Children(func() {
		for _, it := range g.items {
			switch it.kind {
			case actScript:
				v.activityScriptBlock(g, it)
			case actWait:
				v.activityWaitBlock(it)
			}
		}
		v.activityNonScriptSections(g)
	})
}

func activityWaitHasDetail(run transcript.ScriptRun) bool {
	return strings.TrimSpace(run.Output) != "" || strings.TrimSpace(run.Value) != "" ||
		strings.TrimSpace(run.Error) != "" || len(run.Images) > 0 ||
		strings.TrimSpace(run.Stats) != "" || strings.TrimSpace(run.LogPath) != ""
}

func (v *View) activityWaitBlock(item activityItem) {
	k, t := v.look()
	call := item.call
	run := v.scriptRun(call)
	summary := transcript.Summary(call)
	if summary == "" {
		summary = transcript.ScriptSummary(call)
	}
	hasDetail := activityWaitHasDetail(run)
	open := v.flag("wait:"+call.Use.ID, false)
	ui.Column().Style(s.Gap(k.Px(2))).Children(func() {
		p := v.rowTrigger(open, call.Use.Name+": "+summary)
		p.Trigger.Children(func() {
			k.Icon("clock", 14, t.MutedForeground)
			k.Text(call.Use.Name, 12.5, 18.75).Style(s.FontWeight(s.Medium), s.TextColor(t.Foreground), s.NoShrink(true))
			k.Text(summary, 11.5, 17.25).Style(
				s.Font(k.Mono), s.TextColor(t.MutedForeground),
				s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0),
			)
			switch {
			case call.Result == nil || item.running:
				k.Spinner(13, t.MutedForeground).Role(ui.RoleStatus).Label(l10n.L("Running"))
			case callIsFailedResult(call) || run.Status == "failed" || run.Status == "cancelled" || run.Status == "stalled":
				k.Icon("circle-x", 13, t.DestructiveForeground).Label(l10n.L("Failed"))
			default:
				k.Icon("check", 13, t.Success).Label(l10n.L("Succeeded"))
			}
			if hasDetail {
				v.quietChevron(open, 12)
			}
		})
		if hasDetail {
			p.Panel(func(ui.Element) { v.scriptDetail(call, run) })
		}
	})
}

func (v *View) activityScriptBlock(g *activityGroup, item activityItem) {
	k, t := v.look()
	call := item.call
	run := v.scriptRun(call)
	summary := v.scriptSummary(call)
	open := v.flag("script:"+call.Use.ID, false)
	ui.Column().Style(s.Gap(k.Px(2))).Children(func() {
		p := v.rowTrigger(open, call.Use.Name+": "+summary)
		p.Trigger.Children(func() {
			k.Icon("braces", 14, t.MutedForeground)
			k.Text(l10n.L("Script"), 12.5, 18.75).Style(s.FontWeight(s.Medium), s.TextColor(t.Foreground), s.NoShrink(true))
			k.Text(summary, 11.5, 17.25).Style(
				s.Font(k.Mono), s.TextColor(t.MutedForeground),
				s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0),
			)
			if d := activityDurationMs(g); d >= 1000 {
				k.Text(transcript.FormatDuration(d), 11.5, 16.5).Style(
					s.TextColor(t.MutedForeground), s.FontFeatures("tnum"), s.NoShrink(true),
				)
			}
			switch {
			case call.Result == nil || item.running:
				k.Spinner(13, t.MutedForeground).Role(ui.RoleStatus).Label(l10n.L("Running"))
			case callIsFailedResult(call) || run.Status == "failed" || run.Status == "cancelled" || run.Status == "stalled":
				k.Icon("circle-x", 13, t.DestructiveForeground).Label(l10n.L("Failed"))
			default:
				k.Icon("check", 13, t.Success).Label(l10n.L("Succeeded"))
			}
			v.quietChevron(open, 12)
		})
		p.Panel(func(ui.Element) { v.scriptDetail(call, run) })
		var failed []*transcript.ToolCall
		for _, inner := range call.Nested {
			if callIsFailedResult(inner) {
				failed = append(failed, inner)
			}
		}
		sections, unknown := transcript.MapScriptSections(call, v.scriptSections(call))
		var views []transcript.ScriptCallSection
		for _, sec := range sections {
			if calls := filterFailedCalls(sec.Calls); len(calls) > 0 {
				sec.Calls = calls
				views = append(views, sec)
			}
		}
		if calls := filterFailedCalls(unknown); len(calls) > 0 {
			views = append(views, transcript.ScriptCallSection{Calls: calls})
		}
		if len(failed) == 0 && len(views) == 0 {
			return
		}
		ui.Column().Style(
			s.MarginLeft(k.Px(7)), s.BorderWidth(0, 0, 0, 1), s.BorderColor(t.Border),
			s.BorderStyle(s.Dashed), s.PaddingLeft(k.Px(12)), s.Gap(k.Px(2)),
		).Children(func() {
			for _, fc := range failed {
				v.renderToolRowWith(fc, toolRowOptions{})
			}
			for idx, sec := range views {
				v.activityScriptSection(g, item.key, idx, sec)
			}
		})
	})
}

func (v *View) activityScriptSection(g *activityGroup, itemKey string, idx int, sec transcript.ScriptCallSection) {
	k, t := v.look()
	key := g.key + ":" + itemKey + ":" + strconv.Itoa(idx)
	defaultOpen := len(sec.Calls) <= 8
	open := v.flag("actsec:"+key, defaultOpen)
	label := sec.Comment
	if label == "" {
		label = sectionFallbackLabel(sec)
	}
	countText := activitySectionCallsLabel(sec.Calls)
	ui.Column().Children(func() {
		p := ui.CollapsibleBase(open)
		p.Trigger.Label(label+" "+countText).OnChange(func() { v.hold() }).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Width(s.Fill),
			s.Height(k.Px(24)), s.Gap(k.Px(6)), s.PaddingX(k.Px(6)), s.MarginLeft(-k.Px(6)),
			s.Radius(k.Px(8)), s.Cursor(s.CursorPointer),
			s.Hover(s.Background(t.Muted.Alpha(0.6))),
		)
		p.Trigger.Children(func() {
			v.chevron(open, 12, t.MutedForeground)
			k.Text(label, 11.5, 16.5).Style(
				s.Font(k.Mono), s.FontWeight(s.Medium), s.TextColor(t.Foreground.Alpha(0.86)),
				s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0),
			)
			if countText != "" {
				k.Text(countText, 11.5, 16.5).Style(
					s.TextColor(t.MutedForeground), s.FontFeatures("tnum"), s.NoShrink(true),
				)
			}
		})
		p.Panel(func(ui.Element) {
			pageSig := v.activityPage("actpage:" + key)
			ui.DynamicOn(func() int {
				n := activityPage + pageSig.Get()*activityMore
				if n > len(sec.Calls) {
					n = len(sec.Calls)
				}
				return n
			}, func(n int) {
				for _, c := range sec.Calls[:n] {
					v.renderToolRowWith(c, toolRowOptions{})
				}
				if n < len(sec.Calls) {
					v.activityMoreButton(pageSig, len(sec.Calls)-n, activityAllReads(sec.Calls))
				}
			})
		})
	})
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

func (v *View) activityNonScriptSections(g *activityGroup) {
	var thoughts []activityItem
	var edits, creates, commands, reads, searches, lookups, others []*transcript.ToolCall
	for _, it := range g.items {
		switch it.kind {
		case actThinking:
			thoughts = append(thoughts, it)
		case actTool:
			name := it.call.Use.Name
			switch {
			case transcript.IsEditTool(name):
				edits = append(edits, it.call)
			case transcript.IsCreateTool(name):
				creates = append(creates, it.call)
			case transcript.IsCommandTool(name):
				commands = append(commands, it.call)
			case name == "Read":
				reads = append(reads, it.call)
			case transcript.IsReadOnlyWorkstreamTool(name):
				lookups = append(lookups, it.call)
			case isSearchToolName(name):
				searches = append(searches, it.call)
			default:
				others = append(others, it.call)
			}
		}
	}
	if len(thoughts) > 0 {
		v.activityThoughtSection(g, thoughts)
	}
	if len(edits) > 0 {
		label := countL(len(activityUniquePaths(edits)), l10n.N("Edited file · %d"), l10n.N("Edited files · %d"))
		v.activityCallSection(g, "edits", label, edits, len(edits) <= 8)
	}
	if len(creates) > 0 {
		label := countL(len(activityUniquePaths(creates)), l10n.N("Created file · %d"), l10n.N("Created files · %d"))
		v.activityCallSection(g, "creates", label, creates, len(creates) <= 8)
	}
	if len(commands) > 0 {
		label := countL(len(commands), l10n.N("Command · %d"), l10n.N("Commands · %d"))
		v.activityCallSection(g, "commands", label, commands, len(commands) <= 8)
	}
	if len(reads) > 0 {
		label := countL(len(activityPathSet(reads)), l10n.N("Read file · %d"), l10n.N("Read files · %d"))
		v.activityCallSection(g, "reads", label, reads, len(reads) <= 8)
	}
	if len(searches) > 0 {
		label := countL(len(searches), l10n.N("Search · %d"), l10n.N("Searches · %d"))
		v.activityCallSection(g, "searches", label, searches, len(searches) <= 8)
	}
	if len(lookups) > 0 {
		label := countL(len(lookups), l10n.N("Lookup · %d"), l10n.N("Lookups · %d"))
		v.activityCallSection(g, "lookups", label, lookups, len(lookups) <= 8)
	}
	if len(others) > 0 {
		label := countL(len(others), l10n.N("Tool · %d"), l10n.N("Tools · %d"))
		v.activityCallSection(g, "others", label, others, len(others) <= 8)
	}
}

func (v *View) activityCallSection(g *activityGroup, key, label string, calls []*transcript.ToolCall, defaultOpen bool) {
	k, t := v.look()
	open := v.flag("actsec:"+g.key+":"+key, defaultOpen)
	ui.Column().Children(func() {
		p := ui.CollapsibleBase(open)
		p.Trigger.Label(label).OnChange(func() { v.hold() }).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Width(s.Fill),
			s.Height(k.Px(24)), s.Gap(k.Px(6)), s.PaddingX(k.Px(6)), s.MarginLeft(-k.Px(6)),
			s.Radius(k.Px(8)), s.Cursor(s.CursorPointer),
			s.Hover(s.Background(t.Muted.Alpha(0.6))),
		)
		p.Trigger.Children(func() {
			v.chevron(open, 12, t.MutedForeground)
			k.Text(label, 11.5, 16.5).Style(
				s.Font(k.Mono), s.FontWeight(s.Medium), s.TextColor(t.Foreground.Alpha(0.86)),
				s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0),
			)
		})
		p.Panel(func(ui.Element) {
			pageSig := v.activityPage("actpage:" + g.key + ":" + key)
			ui.DynamicOn(func() int {
				n := activityPage + pageSig.Get()*activityMore
				if n > len(calls) {
					n = len(calls)
				}
				return n
			}, func(n int) {
				for _, c := range calls[:n] {
					v.renderToolRowWith(c, toolRowOptions{})
				}
				if n < len(calls) {
					v.activityMoreButton(pageSig, len(calls)-n, activityAllReads(calls))
				}
			})
		})
	})
}

func (v *View) activityThoughtSection(g *activityGroup, items []activityItem) {
	k, t := v.look()
	open := v.flag("actsec:"+g.key+":think", false)
	label := countL(len(items), l10n.N("Thought · %d"), l10n.N("Thoughts · %d"))
	if d := activityThinkingDuration(g); d >= 1000 {
		label = countL(len(items), l10n.N("Thought · %d · %s"), l10n.N("Thoughts · %d · %s"), transcript.FormatDuration(d))
	}
	ui.Column().Children(func() {
		p := ui.CollapsibleBase(open)
		p.Trigger.Label(label).OnChange(func() { v.hold() }).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Width(s.Fill),
			s.Height(k.Px(24)), s.Gap(k.Px(6)), s.PaddingX(k.Px(6)), s.MarginLeft(-k.Px(6)),
			s.Radius(k.Px(8)), s.Cursor(s.CursorPointer),
			s.Hover(s.Background(t.Muted.Alpha(0.6))),
		)
		p.Trigger.Children(func() {
			v.chevron(open, 12, t.MutedForeground)
			k.Text(label, 11.5, 16.5).Style(
				s.Font(k.Mono), s.FontWeight(s.Medium), s.TextColor(t.Foreground.Alpha(0.86)),
				s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0),
			)
		})
		p.Panel(func(ui.Element) {
			for _, it := range items {
				v.activityThinkingRow(g, it)
			}
		})
	})
}

func (v *View) activityThinkingRow(g *activityGroup, it activityItem) {
	k, t := v.look()
	if it.e == nil || it.block < 0 || it.block >= len(it.e.Blocks) {
		return
	}
	block := it.e.Blocks[it.block]
	open := v.flag("actthink:"+g.key+":"+block.ID, false)
	label := l10n.L("Reasoning")
	if block.DurationMs != nil && *block.DurationMs > 0 {
		label = l10n.L("Reasoned for %s", transcript.FormatDuration(*block.DurationMs))
	}
	ui.Column().Children(func() {
		p := v.disclosure(open, func() string { return label }, 12.5, 18.75, 0)
		p.Trigger.Style(s.Padding(k.Px(2), k.Px(6)))
		p.Panel(func(ui.Element) {
			ui.Column().Selectable().Style(
				s.MarginTop(k.Px(6)), s.BorderWidth(0, 0, 0, 2), s.BorderColor(t.Border),
				s.PaddingLeft(k.Px(16)),
			).Children(func() {
				markdownText(func() string { return block.Text }, func() bool { return true }, v.md.Options(k, mdThinking), false)
			})
		})
	})
}

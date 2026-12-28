package sessionview

import (
	"encoding/json"
	"math"
	"regexp"
	"slices"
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
	// scriptSubstepsDefault is how many command substeps show before folding
	// the rest; running and failed substeps always show.
	scriptSubstepsDefault = 3
	// scriptSubstepOutputMaxH caps an expanded command's output card.
	scriptSubstepOutputMaxH = 180
)

// scriptSubstepCache keeps the command and failed nested calls of one Script
// step in nested order, updating only calls whose pointer changed so a long
// run of reads stays cheap while commands stream in.
type scriptSubstepCache struct {
	owner   string
	calls   []*transcript.ToolCall
	indices []int
	jobs    []transcript.Job
	version uint64
}

func scriptSubstepRelevant(call *transcript.ToolCall) bool {
	if call == nil {
		return false
	}
	if activityCallCategory(call) == catCommand {
		return true
	}
	return transcript.StateOf(call) == transcript.CallFailed
}

func scriptSubstepHighSignal(call *transcript.ToolCall) bool {
	switch transcript.StateOf(call) {
	case transcript.CallRunning, transcript.CallFailed:
		return true
	}
	return false
}

func insertSubstepIndex(indices []int, at int) []int {
	i := len(indices)
	for i > 0 && indices[i-1] > at {
		i--
	}
	indices = append(indices, 0)
	copy(indices[i+1:], indices[i:])
	indices[i] = at
	return indices
}

func removeSubstepIndex(indices []int, at int) []int {
	for i, idx := range indices {
		if idx == at {
			return append(indices[:i], indices[i+1:]...)
		}
	}
	return indices
}

// scriptSubstepsFor returns the Script step's command and failed nested calls
// in order, plus a version that changes whenever one of them changes.
func (v *View) scriptSubstepsFor(step *thinkingStep) ([]*transcript.ToolCall, uint64) {
	if step == nil || step.kind != stepScript || step.call == nil {
		return nil, 0
	}
	if v.substepCaches == nil {
		v.substepCaches = map[string]*scriptSubstepCache{}
	}
	c := v.substepCaches[step.id]
	if c == nil {
		c = &scriptSubstepCache{}
		v.substepCaches[step.id] = c
	}
	nested := step.call.Nested
	jobs := v.jobsSnapshot()
	if !sameJobs(c.jobs, jobs) {
		c.jobs = slices.Clone(jobs)
		c.version++
	}
	if c.owner != step.call.Use.ID || len(nested) < len(c.calls) {
		c.owner = step.call.Use.ID
		c.calls = append(c.calls[:0], nested...)
		c.indices = c.indices[:0]
		for i, call := range c.calls {
			if scriptSubstepRelevant(call) {
				c.indices = append(c.indices, i)
			}
		}
		c.version++
	} else {
		changed := false
		for i := 0; i < len(c.calls); i++ {
			if c.calls[i] == nested[i] {
				continue
			}
			old, next := c.calls[i], nested[i]
			oldRel, nextRel := scriptSubstepRelevant(old), scriptSubstepRelevant(next)
			c.calls[i] = next
			switch {
			case oldRel && nextRel:
				changed = true
			case !oldRel && nextRel:
				c.indices = insertSubstepIndex(c.indices, i)
				changed = true
			case oldRel && !nextRel:
				c.indices = removeSubstepIndex(c.indices, i)
				changed = true
			}
		}
		if len(c.calls) < len(nested) {
			for i := len(c.calls); i < len(nested); i++ {
				call := nested[i]
				c.calls = append(c.calls, call)
				if scriptSubstepRelevant(call) {
					c.indices = append(c.indices, i)
					changed = true
				}
			}
		}
		if changed {
			c.version++
		}
	}
	if len(c.indices) == 0 {
		return nil, c.version
	}
	out := make([]*transcript.ToolCall, len(c.indices))
	for j, idx := range c.indices {
		out[j] = c.calls[idx]
	}
	return out, c.version
}

// visibleScriptSubsteps picks the rows shown for a page: the first three plus
// every running or failed call, or every call once the user expanded the list.
func visibleScriptSubsteps(calls []*transcript.ToolCall, page int) ([]*transcript.ToolCall, int) {
	if page > 0 {
		return calls, 0
	}
	shown := make([]*transcript.ToolCall, 0, min(len(calls), scriptSubstepsDefault))
	for i, call := range calls {
		if i < scriptSubstepsDefault || scriptSubstepHighSignal(call) {
			shown = append(shown, call)
		}
	}
	return shown, len(calls) - len(shown)
}

// scriptSubstepBackgroundHighSignal reports whether a nested background
// Execute is still running or failed, so paging never hides it.
func (v *View) scriptSubstepBackgroundHighSignal(call *transcript.ToolCall) bool {
	return v.scriptSubstepBackgroundHighSignalWithJobs(call, v.jobMapSnapshot())
}

func (v *View) scriptSubstepBackgroundHighSignalWithJobs(call *transcript.ToolCall, jobs map[string]transcript.Job) bool {
	if !v.isBackgroundExecute(call) {
		return false
	}
	if j, ok := jobs[call.Use.ID]; ok {
		return !j.Done || j.Failed()
	}
	return transcript.StateOf(call) == transcript.CallRunning || v.backgroundStartPending(call)
}

func (v *View) scriptSubstepsPage(calls []*transcript.ToolCall, page int) ([]*transcript.ToolCall, int) {
	if page > 0 {
		return calls, 0
	}
	jobs := v.jobMapSnapshot()
	shown := make([]*transcript.ToolCall, 0, min(len(calls), scriptSubstepsDefault))
	for i, call := range calls {
		if i < scriptSubstepsDefault || scriptSubstepHighSignal(call) || v.scriptSubstepBackgroundHighSignalWithJobs(call, jobs) {
			shown = append(shown, call)
		}
	}
	return shown, len(calls) - len(shown)
}

func scriptTimeAlpha(t *theme.Tokens) float32 {
	if t != nil && t.Dark {
		return 0.8
	}
	return 0.65
}

func scriptSecondaryAlpha(t *theme.Tokens, light, dark float32) float32 {
	if t != nil && t.Dark {
		return dark
	}
	return light
}

func scriptMoreCommandsLabel(hidden int) string {
	if l10n.Code() == l10n.Chinese {
		return l10n.L("+%d commands", hidden)
	}
	return l10n.L("+%d more", hidden)
}

var scriptBracketExit = regexp.MustCompile(`\[Process exited with code (-?\d+)\]`)
var scriptPlainExit = regexp.MustCompile(`\bProcess exited with code (-?\d+)\b`)

var scriptExitLine = regexp.MustCompile(`(?m)^\s*\[Process exited with code -?\d+\]\s*$`)

var scriptFallbackExitPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?m)^[ \t]*exit status (-?\d+)[ \t]*[.)]?[ \t]*$`),
	regexp.MustCompile(`(?m)^[ \t]*exit code (-?\d+)[ \t]*[.)]?[ \t]*$`),
	regexp.MustCompile(`(?m)^[ \t]*exited with code (-?\d+)[ \t]*[.)]?[ \t]*$`),
	regexp.MustCompile(`(?m)\(exit status (-?\d+)\)`),
	regexp.MustCompile(`(?m)\(exit code (-?\d+)\)`),
}

// fallbackScriptExitCode picks the rightmost fallback match across all
// patterns, so an earlier zero does not hide a later non-zero exit code and
// a trailing zero still wins over an earlier non-zero one.
func fallbackScriptExitCode(text string) (int, bool) {
	bestPos, bestCode := -1, 0
	found := false
	for _, re := range scriptFallbackExitPatterns {
		for _, loc := range re.FindAllStringSubmatchIndex(text, -1) {
			if len(loc) < 4 {
				continue
			}
			code, err := strconv.Atoi(text[loc[2]:loc[3]])
			if err != nil {
				continue
			}
			if loc[0] >= bestPos {
				bestPos = loc[0]
				bestCode = code
				found = true
			}
		}
	}
	if !found {
		return 0, false
	}
	return bestCode, bestCode != 0
}

func lastScriptExitCode(re *regexp.Regexp, text string) (int, bool) {
	matches := re.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return 0, false
	}
	m := matches[len(matches)-1]
	code, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, false
	}
	return code, true
}

func scriptJSONExitCode(text string) (int, bool) {
	text = strings.TrimSpace(text)
	if text == "" || text[0] != '{' {
		return 0, false
	}
	var obj struct {
		ExitCode      *int `json:"exitCode"`
		ExitCodeSnake *int `json:"exit_code"`
	}
	if json.Unmarshal([]byte(text), &obj) != nil {
		return 0, false
	}
	if obj.ExitCode != nil {
		return *obj.ExitCode, true
	}
	if obj.ExitCodeSnake != nil {
		return *obj.ExitCodeSnake, true
	}
	return 0, false
}

// scriptSubstepExitCode reads a command's non-zero exit code. Explicit
// process exit markers win (the last one, including a trailing zero); failed
// calls then try a structured JSON object and only finally line-anchored
// fallbacks, so log text cannot masquerade as the command's status.
func scriptSubstepExitCode(call *transcript.ToolCall) (int, bool) {
	if call == nil || call.Result == nil {
		return 0, false
	}
	text := strings.ReplaceAll(transcript.ResultText(call.Result), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if code, ok := lastScriptExitCode(scriptBracketExit, text); ok {
		return code, code != 0
	}
	if code, ok := lastScriptExitCode(scriptPlainExit, text); ok {
		return code, code != 0
	}
	if !callIsError(call) {
		return 0, false
	}
	raw := strings.TrimSpace(string(call.Result.Content))
	for _, candidate := range []string{text, raw} {
		if code, ok := scriptJSONExitCode(candidate); ok {
			return code, code != 0
		}
	}
	return fallbackScriptExitCode(text)
}

func scriptSubstepOutput(call *transcript.ToolCall) string {
	if call == nil || call.Result == nil {
		return ""
	}
	text := transcript.ResultText(call.Result)
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if scriptExitLine.MatchString(line) {
			continue
		}
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

type scriptSubstepLabel struct {
	main       string
	mono       string
	mainMono   bool
	accessible string
}

func scriptSubstepBrief(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	line, _, _ := strings.Cut(text, "\n")
	line = strings.TrimSpace(line)
	if r := []rune(line); len(r) > 80 {
		line = string(r[:77]) + "…"
	}
	return line
}

func scriptSubstepAction(call *transcript.ToolCall) string {
	if call == nil {
		return l10n.L("Ran a tool")
	}
	if main, _ := activityCurrentText(currentOfTool(call)); main != "" {
		return main
	}
	if s := transcript.Summary(call); s != "" {
		return s
	}
	if _, name := transcript.ToolName(call.Use.Name); name != "" {
		return name
	}
	return l10n.L("Ran a tool")
}

func scriptSubstepTextOf(call *transcript.ToolCall) scriptSubstepLabel {
	if call == nil {
		return scriptSubstepLabel{}
	}
	if activityCallCategory(call) == catCommand {
		summary := activityStringInput(call, "summary")
		command := activityStringInput(call, "command")
		switch {
		case command == "" && summary == "":
			if s := transcript.Summary(call); s != "" {
				return scriptSubstepLabel{main: s, mainMono: true, accessible: s}
			}
			text := l10n.L("Running a command")
			switch transcript.StateOf(call) {
			case transcript.CallDone:
				text = l10n.L("Ran a command")
			case transcript.CallFailed:
				text = l10n.L("Command failed")
			}
			return scriptSubstepLabel{main: text, accessible: text}
		case summary == "" || summary == command:
			return scriptSubstepLabel{main: command, mainMono: true, accessible: command}
		default:
			return scriptSubstepLabel{main: summary, mono: command, accessible: summary + " " + command}
		}
	}
	main := scriptSubstepAction(call)
	detail := scriptSubstepBrief(activityCallError(call))
	if detail == "" {
		detail = scriptSubstepBrief(transcript.Summary(call))
	}
	accessible := main
	if detail != "" {
		accessible += " " + detail
	}
	return scriptSubstepLabel{main: main, mono: detail, accessible: accessible}
}

func scriptSubstepDurationMs(call *transcript.ToolCall, now time.Time) float64 {
	if call == nil {
		return 0
	}
	if transcript.StateOf(call) == transcript.CallRunning {
		if call.StartedAt > 0 {
			if d := float64(now.UnixMilli()) - call.StartedAt; d > 0 {
				return d
			}
		}
		return 0
	}
	if call.EndedAt > call.StartedAt && call.StartedAt > 0 {
		return call.EndedAt - call.StartedAt
	}
	return 0
}

func activityStepPeek(slot *rowSlot, id string, fallback *thinkingStep) *thinkingStep {
	if g := slot.data.Peek().activity; g != nil {
		if st := g.stepByID(id); st != nil {
			return st
		}
	}
	return fallback
}

// thinkingScriptSubsteps renders a Script step's command and failed nested
// calls as second-level indented rows below its chips.
func (v *View) thinkingScriptSubsteps(slot *rowSlot, step *thinkingStep, now func() time.Time) {
	if step == nil || step.kind != stepScript || step.call == nil {
		return
	}
	k, t := v.look()
	id := step.id
	pageSig := v.activityPage("substeps:" + id)
	type substepsKey struct {
		version uint64
		page    int
	}
	ui.DynamicOn(func() substepsKey {
		if v.jobsSig != nil {
			_ = v.jobsSig.Get()
		}
		cur := activityStepAt(slot, id, step)
		_, version := v.scriptSubstepsFor(cur)
		return substepsKey{version: version, page: pageSig.Get()}
	}, func(key substepsKey) {
		cur := activityStepPeek(slot, id, step)
		calls, _ := v.scriptSubstepsFor(cur)
		if len(calls) == 0 {
			return
		}
		visible, hidden := v.scriptSubstepsPage(calls, key.page)
		ui.Column().Style(
			s.Width(s.Fill), s.MarginTop(k.Px(6)),
			s.PaddingLeft(k.Px(12)), s.PaddingTop(k.Px(2)), s.PaddingBottom(k.Px(2)),
			s.BorderWidth(0, 0, 0, 1), s.BorderColor(t.Border.Alpha(0.45)),
			s.Gap(k.Px(2)),
		).Children(func() {
			for _, call := range visible {
				v.thinkingScriptSubstep(cur, call, now)
			}
			if hidden > 0 || key.page > 0 {
				v.scriptSubstepsMore(pageSig, key.page, hidden)
			}
		})
	})
}

func (v *View) scriptSubstepsMore(pageSig *ui.Signal[int], page, hidden int) {
	k, t := v.look()
	label := l10n.L("Show less")
	if page == 0 {
		label = scriptMoreCommandsLabel(hidden)
	}
	ui.Row().Style(s.PaddingLeft(k.Px(16)), s.PaddingY(k.Px(1))).Children(func() {
		b := ui.ButtonBase().Label(label).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Height(k.Px(24)), s.Gap(k.Px(4)),
			s.PaddingX(k.Px(6)), s.MarginLeft(-k.Px(6)), s.Radius(k.Px(8)),
			s.Cursor(s.CursorPointer), s.TextColor(t.MutedForeground),
			s.Hover(s.TextColor(t.Foreground), s.Background(t.Muted.Alpha(0.6))),
		).OnClick(func() {
			if pageSig.Peek() > 0 {
				pageSig.Set(0)
			} else {
				pageSig.Set(pageSig.Peek() + 1)
			}
			v.hold()
		})
		b.Children(func() {
			icon := k.Icon("chevron-down", 12, t.MutedForeground)
			if page > 0 {
				icon.Style(s.Rotate(180))
			}
			k.Text(label, 11.5, 16.5)
		})
	})
}

func scriptSubstepChevron(k *kit.Kit, t *theme.Tokens, open *ui.Signal[bool]) ui.Element {
	return k.Icon("chevron-right", 12, t.MutedForeground.Alpha(0.75)).Label("substep chevron").AccessHidden(true).Style(
		s.NoShrink(true),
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
			Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.CubicBezier(0.22, 1, 0.36, 1)},
			Pose:      true,
		}),
	)
}

func (v *View) scriptSubstepMark(k *kit.Kit, t *theme.Tokens, failed, running, terminated bool) ui.Element {
	box := ui.Box().Style(
		s.Width(k.Px(8)), s.Height(k.Px(18)), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center),
	)
	switch {
	case terminated:
		box.Children(func() {
			k.Icon("circle-slash", 12, t.MutedForeground).AccessHidden(true)
		})
	case failed:
		box.Children(func() {
			k.Icon("circle-x", 12, t.DestructiveForeground).AccessHidden(true)
		})
	case running:
		var dot ui.Path
		box.Draw(func(p *ui.Painter, r ui.Rect) {
			cx, cy := r.X+r.W/2, r.Y+r.H/2
			if p.ReduceMotion() {
				dot.Reset().Circle(cx, cy, k.Px(2))
				p.FillPath(&dot, t.Tint)
				return
			}
			paceRailGrid(p, 30)
			w := float32(p.Now().UnixNano()%int64(time.Second)) / float32(time.Second)
			pulse := 0.5 + 0.5*float32(math.Cos(2*math.Pi*float64(w)))
			p.Fill(ui.Rect{X: cx - k.Px(4), Y: cy - k.Px(4), W: k.Px(8), H: k.Px(8)}, t.Tint.Alpha(0.16), k.Px(4))
			size := k.Px(4) * (0.7 + 0.3*pulse)
			p.Fill(ui.Rect{X: cx - size/2, Y: cy - size/2, W: size, H: size}, t.Tint.Alpha(0.45+0.55*pulse), k.Px(2))
		})
	default:
		box.Children(func() { kit.Dot(k.Px(4), t.MutedForeground.Alpha(0.45)) })
	}
	return box
}

func (v *View) scriptSubstepExitPill(k *kit.Kit, t *theme.Tokens, code int) {
	ui.Row().Style(
		s.Height(k.Px(16)), s.PaddingX(k.Px(5)), s.Align(s.Center), s.NoShrink(true),
		s.Radius(k.Px(4)), s.Background(t.Destructive.Alpha(0.10)),
		s.BorderWidth(1), s.BorderColor(t.Destructive.Alpha(0.25)),
	).Children(func() {
		k.Text("exit "+strconv.Itoa(code), 10, 14).Style(
			s.Font(k.Mono), s.FontWeight(s.Medium), s.TextColor(t.DestructiveForeground),
		)
	})
}

func (v *View) scriptSubstepState(call *transcript.ToolCall) (failed, running, terminated bool) {
	state := transcript.StateOf(call)
	failed = state == transcript.CallFailed
	running = state == transcript.CallRunning
	if v.isBackgroundExecute(call) {
		if j, ok := v.job(call.Use.ID); ok {
			failed = j.Failed()
			running = !j.Done
			terminated = j.Done && j.Terminated()
		} else if v.backgroundStartPending(call) {
			running = true
		}
	}
	return failed, running, terminated
}

func (v *View) thinkingScriptSubstep(step *thinkingStep, call *transcript.ToolCall, now func() time.Time) {
	k, t := v.look()
	background := v.isBackgroundExecute(call)
	failed, running, terminated := v.scriptSubstepState(call)
	text := scriptSubstepTextOf(call)
	open := v.flag("substep:"+step.id+":"+call.Use.ID, false)
	p := ui.CollapsibleBase(open)
	if background {
		p.Trigger.Label(func() string {
			j, ok := v.job(call.Use.ID)
			if ok {
				return text.accessible + ", " + v.JobState(j)
			}
			return text.accessible
		})
	} else {
		p.Trigger.Label(text.accessible)
	}
	p.Trigger.Group().OnChange(func() { v.hold() })
	p.Trigger.Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Width(s.Fill),
		s.Height(k.Px(24)), s.Gap(k.Px(8)), s.Cursor(s.CursorPointer),
	)
	p.Trigger.Children(func() {
		v.scriptSubstepMark(k, t, failed, running, terminated)
		ui.Row().Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(k.Px(8)),
		).Children(func() {
			mainColor := t.Foreground.Alpha(0.84)
			weight := s.FontWeight(s.Regular)
			switch {
			case failed:
				mainColor = t.DestructiveForeground
				weight = s.FontWeight(s.Medium)
			case terminated:
				mainColor = t.MutedForeground
			}
			hasMono := text.mono != ""
			ui.Row().Style(
				s.Direction(s.Horizontal), s.Align(s.Center),
				s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(k.Px(8)),
				s.Overflow(s.Clip),
			).Children(func() {
				if text.mainMono {
					k.Text(text.main, 11.5, 18).Tooltip(text.main).Style(
						s.Font(k.Mono), s.TextColor(mainColor), weight,
						s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
					)
				} else if hasMono {
					// Keep a summary whole while the command preview gives way;
					// its cap is relative to this text column, so the trailing
					// exit pill, chevron and duration always keep their room.
					k.Text(text.main, 12, 18).Tooltip(text.main).Style(
						s.TextColor(mainColor), weight,
						s.SingleLine(true), s.Shrink(1), s.MinWidth(0), s.MaxWidth(s.Percent(65)),
					)
				} else {
					k.Text(text.main, 12, 18).Tooltip(text.main).Style(
						s.TextColor(mainColor), weight,
						s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
					)
				}
				if hasMono {
					monoColor := t.MutedForeground.Alpha(scriptSecondaryAlpha(t, 0.75, 0.82))
					if failed && activityCallCategory(call) != catCommand {
						monoColor = t.DestructiveForeground.Alpha(0.85)
					}
					k.Text(text.mono, 11.5, 18).Tooltip(text.mono).Style(
						s.Font(k.Mono), s.TextColor(monoColor),
						s.SingleLine(true), s.Grow(1), s.Shrink(1000), s.MinWidth(0),
					)
				}
			})
			if background {
				showJob := ui.NewMemo(func() bool {
					_, ok := v.job(call.Use.ID)
					return ok
				})
				ui.Show(showJob, func() {
					v.jobMark(func() transcript.Job {
						j, _ := v.job(call.Use.ID)
						return j
					})
				}, func() {
					if running {
						k.Spinner(12, t.MutedForeground).Role(ui.RoleStatus).Label(l10n.L("Running"))
					} else if failed {
						k.Icon("circle-x", 12, t.DestructiveForeground).Label(l10n.L("Failed"))
					}
				})
				scriptSubstepChevron(k, t, open)
				return
			}
			if code, ok := scriptSubstepExitCode(call); ok {
				v.scriptSubstepExitPill(k, t, code)
			}
			scriptSubstepChevron(k, t, open)
			dur := func() float64 { return scriptSubstepDurationMs(call, now()) }
			ui.Show(func() bool { return dur() > 0 }, func() {
				kit.TextOf(k, func() string { return transcript.FormatDuration(dur()) }, 11.5, 18).AccessHidden(true).Style(
					s.TextColor(t.MutedForeground.Alpha(scriptTimeAlpha(t))),
					s.FontFeatures("tnum"), s.NoShrink(true),
				)
			})
		})
	})
	p.Panel(func(panel ui.Element) {
		panel.Style(s.PaddingLeft(k.Px(16)), s.PaddingTop(k.Px(4)), s.PaddingBottom(k.Px(4)))
		v.scriptSubstepDetail(call)
	})
}

func (v *View) scriptSubstepDetail(call *transcript.ToolCall) {
	k, t := v.look()
	res := v.result(call)
	command := activityStringInput(call, "command")
	output := scriptSubstepOutput(call)
	background := v.isBackgroundExecute(call)
	job := ui.NewMemo(func() transcript.Job {
		j, _ := v.job(call.Use.ID)
		return j
	})
	ui.Column().Style(
		s.Width(s.Fill), s.Padding(k.Px(6), k.Px(8)),
		s.Background(t.CodeBg), s.BorderWidth(1), s.BorderColor(t.Border.Alpha(0.55)),
		s.Radius(k.Px(6)), s.Gap(k.Px(4)),
	).Children(func() {
		if command != "" {
			k.Text("$ "+command, 11.5, 18).Selectable().Style(
				s.Font(k.Mono), s.TextColor(t.Foreground.Alpha(0.86)),
			)
		} else if input := strings.TrimSpace(transcript.InputText(call)); input != "" && input != "{}" {
			k.Text(input, 11.5, 18).Selectable().Style(
				s.Font(k.Mono), s.TextColor(t.Foreground.Alpha(0.86)),
			)
		}
		if background {
			ui.Show(func() bool { return job.Get().ID != "" }, func() {
				kit.TextOf(k, func() string { return v.JobState(job.Get()) }, 11, 16).Selectable().Style(
					s.Font(k.Mono), s.TextColor(t.MutedForeground.Alpha(scriptSecondaryAlpha(t, 0.85, 0.9))),
				)
				ui.Show(func() bool {
					j := job.Get()
					return v.ShowsOutput(j)
				}, func() {
					v.JobOutput(ui.Untrack(func() transcript.Job { return job.Get() }))
				})
			}, func() {
				if res.Pending || v.backgroundStartPending(call) {
					k.Text(l10n.L("Running"), 11, 16).Style(
						s.Font(k.Mono), s.TextColor(t.MutedForeground.Alpha(scriptSecondaryAlpha(t, 0.85, 0.9))),
					)
					return
				}
				if output != "" {
					k.Text(transcript.TruncateLines(output, resultPreviewLines), 11, 16).Selectable().Style(
						s.Font(k.Mono), s.TextColor(t.MutedForeground.Alpha(scriptSecondaryAlpha(t, 0.85, 0.9))), s.FontFeatures("liga=0"),
					)
				}
			})
			return
		}
		if res.Pending {
			k.Text(l10n.L("Running"), 11, 16).Style(
				s.Font(k.Mono), s.TextColor(t.MutedForeground.Alpha(scriptSecondaryAlpha(t, 0.85, 0.9))),
			)
			return
		}
		if output != "" {
			color := t.MutedForeground.Alpha(scriptSecondaryAlpha(t, 0.85, 0.9))
			if res.IsError {
				color = t.DestructiveForeground
			}
			ui.ScrollView().Style(s.MaxHeight(k.Px(scriptSubstepOutputMaxH)), s.Width(s.Fill)).Children(func() {
				k.Text(transcript.TruncateLines(output, resultPreviewLines), 11, 16).Selectable().Style(
					s.Font(k.Mono), s.TextColor(color), s.FontFeatures("liga=0"),
				)
			})
			return
		}
		if res.IsError {
			k.Text(l10n.L("Failed"), 11, 16).Style(s.Font(k.Mono), s.TextColor(t.DestructiveForeground))
			return
		}
		k.Text(l10n.L("No output yet"), 11, 16).Style(
			s.Font(k.Mono), s.TextColor(t.MutedForeground.Alpha(scriptSecondaryAlpha(t, 0.85, 0.9))),
		)
	})
}

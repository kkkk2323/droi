package sessionview

import (
	"net/url"
	"strings"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

// activityItemKind is what one low-noise item of an Activity Summary is.
type activityItemKind uint8

const (
	actThinking activityItemKind = iota
	actTool
	actScript
	actWait
)

// activityItem is one low-noise action folded into a summary: a thinking
// block, an exploration tool call, a pure exploration Script, or a
// transparent WaitForScript poll.
type activityItem struct {
	kind  activityItemKind
	e     *transcript.Entry
	block int
	call  *transcript.ToolCall
	at    float64
	key   string
}

type activityCurrentKind uint8

const (
	curNone activityCurrentKind = iota
	curThinking
	curTool
	curScript
)

// activityCurrent is what a running summary shows on its first line.
type activityCurrent struct {
	kind    activityCurrentKind
	tool    string
	arg     string
	comment string
	summary string
}

type activityCounts struct {
	reads, searches, edits, creates, commands, other int
}

// activityGroup is the data behind one Activity Summary row: its folded
// items, completed semantic counts, timing, failure count and running action.
type activityGroup struct {
	key        string
	items      []activityItem
	startedAt  float64
	endedAt    float64
	running    bool
	counts     activityCounts
	failed     int
	thoughts   int
	thinkingMs float64
	current    activityCurrent
}

func sameActivityGroup(a, b *activityGroup) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if a.key != b.key || a.startedAt != b.startedAt || a.endedAt != b.endedAt || a.running != b.running ||
		a.counts != b.counts || a.failed != b.failed || a.thoughts != b.thoughts || a.thinkingMs != b.thinkingMs ||
		a.current != b.current || len(a.items) != len(b.items) {
		return false
	}
	for i := range a.items {
		x, y := a.items[i], b.items[i]
		if x.kind != y.kind || x.e != y.e || x.block != y.block || x.call != y.call || x.at != y.at || x.key != y.key {
			return false
		}
	}
	return true
}

// activityClass is how a tool call is shown in the transcript.
type activityClass uint8

const (
	actClassLow       activityClass = iota // low-noise exploration tool
	actClassFailedLow                      // failed exploration tool: standalone row, counted as failed
	actClassScript                         // pure exploration Script: part of the summary
	actClassWait                           // pure WaitForScript poll: transparent inside a summary
	actClassHigh                           // standalone row
)

func callIsError(call *transcript.ToolCall) bool {
	return call != nil && call.Result != nil && call.Result.IsError != nil && *call.Result.IsError
}

func (v *View) classifyActivityCall(call *transcript.ToolCall) activityClass {
	if call == nil {
		return actClassHigh
	}
	name := call.Use.Name
	if name == transcript.WaitForScriptTool {
		run := v.scriptRun(call)
		failed := run.Status == "failed" || run.Status == "cancelled" || run.Status == "stalled" || callIsError(call)
		hasOutput := strings.TrimSpace(run.Output) != "" || strings.TrimSpace(run.Value) != "" || strings.TrimSpace(run.Error) != ""
		if failed || hasOutput {
			return actClassHigh
		}
		return actClassWait
	}
	if name == transcript.ScriptTool || call.Lifecycle {
		run := v.scriptRun(call)
		failed := run.Status == "failed" || run.Status == "cancelled" || run.Status == "stalled" || callIsError(call)
		hasOutput := strings.TrimSpace(run.Output) != "" || strings.TrimSpace(run.Value) != "" || strings.TrimSpace(run.Error) != ""
		pure := true
		for _, inner := range call.Nested {
			if !transcript.IsExplorationTool(inner.Use.Name) {
				pure = false
				break
			}
		}
		if failed || hasOutput || !pure {
			return actClassHigh
		}
		return actClassScript
	}
	if !transcript.IsExplorationTool(name) {
		return actClassHigh
	}
	if callIsError(call) {
		return actClassFailedLow
	}
	return actClassLow
}

func activityStringInput(call *transcript.ToolCall, key string) string {
	if call == nil {
		return ""
	}
	s, _ := call.Input[key].(string)
	return strings.TrimSpace(s)
}

func activityCallPath(call *transcript.ToolCall) string {
	if p := activityStringInput(call, "file_path"); p != "" {
		return p
	}
	if p := activityStringInput(call, "path"); p != "" {
		return p
	}
	if call != nil {
		return call.Use.ID
	}
	return ""
}

func activityShortPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if i := strings.LastIndexAny(p, "/\\"); i >= 0 && i+1 < len(p) {
		return p[i+1:]
	}
	return p
}

func activityQuote(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 60 {
		s = string(r[:57]) + "…"
	}
	return "\"" + s + "\""
}

func activityURLHost(raw string) string {
	if u, err := url.Parse(strings.TrimSpace(raw)); err == nil && u.Host != "" {
		return u.Host
	}
	return strings.TrimSpace(raw)
}

func countActivityTool(call *transcript.ToolCall, reads, edits, creates map[string]struct{}, counts *activityCounts) {
	name := call.Use.Name
	switch {
	case name == "Read":
		reads[activityCallPath(call)] = struct{}{}
		counts.reads = len(reads)
	case name == "Grep" || name == "Glob" || name == "LS" || name == "WebSearch" || name == "FetchUrl" || name == "WebFetch":
		counts.searches++
	case transcript.IsEditTool(name):
		edits[activityCallPath(call)] = struct{}{}
		counts.edits = len(edits)
	case transcript.IsCreateTool(name):
		creates[activityCallPath(call)] = struct{}{}
		counts.creates = len(creates)
	case transcript.IsCommandTool(name):
		counts.commands++
	default:
		counts.other++
	}
}

func currentOfTool(call *transcript.ToolCall) activityCurrent {
	name := call.Use.Name
	c := activityCurrent{kind: curTool, tool: name}
	switch name {
	case "Read":
		c.arg = activityShortPath(activityStringInput(call, "file_path"))
	case "Grep":
		c.arg = activityQuote(activityStringInput(call, "pattern"))
	case "Glob", "LS":
		c.arg = activityStringInput(call, "path")
		if c.arg == "" {
			c.arg = "."
		}
	case "WebFetch", "FetchUrl":
		c.arg = activityURLHost(activityStringInput(call, "url"))
	case "WebSearch":
		c.arg = activityQuote(activityStringInput(call, "query"))
	}
	return c
}

func (v *View) currentOfScript(call *transcript.ToolCall) activityCurrent {
	c := activityCurrent{kind: curScript}
	sections, unknown := transcript.MapScriptSections(call, v.scriptSections(call))
	_ = unknown
	if n := len(call.Nested); n > 0 {
		last := call.Nested[n-1]
		for _, sec := range sections {
			for _, x := range sec.Calls {
				if x == last {
					c.comment = sec.Comment
				}
			}
		}
	} else if len(sections) > 0 {
		c.comment = sections[0].Comment
	}
	if c.comment == "" {
		c.summary = transcript.ScriptSummary(call)
	}
	return c
}

func activityCurrentText(c activityCurrent) (main, mono string) {
	switch c.kind {
	case curThinking:
		return l10n.L("Thinking…"), ""
	case curScript:
		main = l10n.L("Running Script")
		if c.comment != "" {
			mono = c.comment
		} else if c.summary != "" {
			mono = "· " + c.summary
		}
		return main, mono
	case curTool:
		switch c.tool {
		case "Read":
			return l10n.L("Reading %s", c.arg), ""
		case "Grep":
			return l10n.L("Searching for %s", c.arg), ""
		case "Glob", "LS":
			return l10n.L("Listing %s", c.arg), ""
		case "WebFetch", "FetchUrl":
			return l10n.L("Reading webpage %s", c.arg), ""
		case "WebSearch":
			return l10n.L("Searching the web for %s", c.arg), ""
		}
		return l10n.L("Reading %s", c.tool), ""
	}
	return "", ""
}

// buildActivityGroup computes the summary data of a folded run of items.
func (v *View) buildActivityGroup(key string, items []activityItem, streamingID string, failedExtra int, turnStartedAt float64) *activityGroup {
	g := &activityGroup{key: key, items: items, failed: failedExtra}
	if len(items) == 0 {
		return g
	}
	g.startedAt = turnStartedAt
	if g.startedAt <= 0 {
		g.startedAt = items[0].at
	}
	reads, edits, creates := map[string]struct{}{}, map[string]struct{}{}, map[string]struct{}{}
	running := false
	for i := range items {
		it := &items[i]
		if it.e != nil && it.e.CreatedAt > g.endedAt {
			g.endedAt = it.e.CreatedAt
		}
		switch it.kind {
		case actThinking:
			g.thoughts++
			if it.e != nil && it.block >= 0 && it.block < len(it.e.Blocks) {
				b := it.e.Blocks[it.block]
				if b.DurationMs != nil && *b.DurationMs > 0 {
					g.thinkingMs += *b.DurationMs
				}
				if b.Streaming && it.e.ID == streamingID && it.block == len(it.e.Blocks)-1 {
					running = true
				}
			}
		case actTool:
			switch transcript.StateOf(it.call) {
			case transcript.CallRunning:
				running = true
			case transcript.CallFailed:
				g.failed++
			default:
				countActivityTool(it.call, reads, edits, creates, &g.counts)
			}
		case actScript:
			run := v.scriptRun(it.call)
			if it.call.Result == nil || run.Status == "running" {
				running = true
			}
			for _, inner := range it.call.Nested {
				switch transcript.StateOf(inner) {
				case transcript.CallRunning:
					running = true
				case transcript.CallFailed:
					g.failed++
				default:
					countActivityTool(inner, reads, edits, creates, &g.counts)
				}
			}
		}
	}
	g.counts.reads = len(reads)
	g.counts.edits = len(edits)
	g.counts.creates = len(creates)
	g.running = running
	if running {
		found := false
		for i := len(items) - 1; i >= 0 && !found; i-- {
			it := &items[i]
			switch it.kind {
			case actTool:
				if transcript.StateOf(it.call) == transcript.CallRunning {
					g.current = currentOfTool(it.call)
					found = true
				}
			case actScript:
				run := v.scriptRun(it.call)
				if it.call.Result == nil || run.Status == "running" {
					g.current = v.currentOfScript(it.call)
					found = true
				}
			}
		}
		if !found {
			for i := len(items) - 1; i >= 0; i-- {
				if items[i].kind == actThinking {
					g.current = activityCurrent{kind: curThinking}
					break
				}
			}
		}
	}
	return g
}

func activityThinkingDuration(g *activityGroup) float64 {
	if g.thinkingMs > 0 {
		return g.thinkingMs
	}
	if g.endedAt > g.startedAt {
		return g.endedAt - g.startedAt
	}
	return 0
}

func activityDurationMs(g *activityGroup) float64 {
	if g.endedAt > g.startedAt {
		return g.endedAt - g.startedAt
	}
	return 0
}

// activityPhrases is the completed summary's semantic phrases, up to three,
// in priority order: changes, commands, reads, searches, others. Thinking
// alone reads as how long it thought.
func activityPhrases(g *activityGroup) []string {
	var out []string
	add := func(s string) {
		if len(out) < 3 {
			out = append(out, s)
		}
	}
	c := g.counts
	if c.edits > 0 {
		add(countL(c.edits, l10n.N("Changed %d file"), l10n.N("Changed %d files")))
	}
	if c.creates > 0 {
		add(countL(c.creates, l10n.N("Created %d file"), l10n.N("Created %d files")))
	}
	if c.commands > 0 {
		add(countL(c.commands, l10n.N("Ran %d command"), l10n.N("Ran %d commands")))
	}
	if c.reads > 0 {
		add(countL(c.reads, l10n.N("Read %d file"), l10n.N("Read %d files")))
	}
	if c.searches > 0 {
		add(countL(c.searches, l10n.N("Searched %d time"), l10n.N("Searched %d times")))
	}
	if c.other > 0 {
		add(countL(c.other, l10n.N("Other %d action"), l10n.N("Other %d actions")))
	}
	if len(out) == 0 && g.thoughts > 0 {
		out = append(out, l10n.L("Thought for %s", transcript.FormatDuration(activityThinkingDuration(g))))
	}
	return out
}

func activityFailedText(n int) string {
	if n <= 0 {
		return ""
	}
	return l10n.L("%d failed", n)
}

func joinSpansText(parts []string) string {
	return strings.Join(parts, " · ")
}

// activityPlainSummary is the summary without timing, for a running row's
// second line and for accessible labels.
func activityPlainSummary(g *activityGroup) string {
	parts := activityPhrases(g)
	if f := activityFailedText(g.failed); f != "" {
		parts = append(parts, f)
	}
	return joinSpansText(parts)
}

// activityCompletedLabel is the completed summary as text: phrases, time
// when at least a second passed, and the failure suffix.
func activityCompletedLabel(g *activityGroup) string {
	parts := activityPhrases(g)
	if len(parts) > 0 {
		if d := activityDurationMs(g); d >= 1000 {
			parts = append(parts, l10n.L("Took %s", transcript.FormatDuration(d)))
		}
	}
	if f := activityFailedText(g.failed); f != "" {
		parts = append(parts, f)
	}
	return joinSpansText(parts)
}

// scriptSections reads a Script's commented sections once per call id.
func (v *View) scriptSections(call *transcript.ToolCall) []transcript.ScriptSection {
	if call == nil || call.Use.Name != transcript.ScriptTool {
		return nil
	}
	if v.scriptSectionsCache == nil {
		v.scriptSectionsCache = map[string][]transcript.ScriptSection{}
	}
	if s, ok := v.scriptSectionsCache[call.Use.ID]; ok {
		return s
	}
	s := transcript.ScriptSections(call)
	v.scriptSectionsCache[call.Use.ID] = s
	return s
}

// hasRunningActivity reports whether any Activity Summary row is running
// with a current action, so the bottom activity row need not repeat it.
func hasRunningActivity(rows []transcriptRow) bool {
	for _, r := range rows {
		if r.kind == rowActivitySummary && r.activity != nil && r.activity.running && r.activity.current.kind != curNone {
			return true
		}
	}
	return false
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

func callIsFailedResult(call *transcript.ToolCall) bool {
	return call != nil && call.Result != nil && call.Result.IsError != nil && *call.Result.IsError
}

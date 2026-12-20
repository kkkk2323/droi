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
	actMetadata
)

// activityItem is one action folded into a summary: a thinking block, a
// regular tool call, a Script run, a WaitForScript poll, or a quiet metadata
// call (ToolSearch/TodoWrite) that adds no count.
type activityItem struct {
	kind      activityItemKind
	e         *transcript.Entry
	block     int
	call      *transcript.ToolCall
	startedAt float64
	endedAt   float64
	running   bool
	key       string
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
	reads, searches, lookups, edits, creates, commands, other int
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
		if x.kind != y.kind || x.e != y.e || x.block != y.block || x.call != y.call ||
			x.startedAt != y.startedAt || x.endedAt != y.endedAt || x.running != y.running || x.key != y.key {
			return false
		}
	}
	return true
}

// activityClass is how a tool call is shown in the transcript.
type activityClass uint8

const (
	actClassLow       activityClass = iota // foldable tool call
	actClassFailedLow                      // failed tool call: standalone row, counted as failed
	actClassScript                         // foldable Script run: part of the summary
	actClassWait                           // successful WaitForScript poll: part of an adjacent summary
	actClassHigh                           // standalone row
)

func callIsError(call *transcript.ToolCall) bool {
	return call != nil && call.Result != nil && call.Result.IsError != nil && *call.Result.IsError
}

// scriptRunNeedsStandalone reports whether a Script run must keep its own
// row: an error, or pictures the model or user must see. Ordinary text() and
// returned output stay readable in the Script detail and do not stop folding.
func scriptRunNeedsStandalone(run transcript.ScriptRun) bool {
	return strings.TrimSpace(run.Error) != "" || len(run.Images) > 0
}

func scriptRunHasText(run transcript.ScriptRun) bool {
	return strings.TrimSpace(run.Output) != "" || strings.TrimSpace(run.Value) != ""
}

// activityToolIsSpecial reports whether a tool call has its own card or
// custom view and must stay a standalone row.
func activityToolIsSpecial(name string) bool {
	switch name {
	case transcript.AskUserTool, transcript.SpecTool, transcript.TaskTool:
		return true
	}
	_, custom := toolViewOf(name)
	return custom
}

// activityWorkstreamWrite reports whether call is a state-changing or
// coordinating Workstream tool, which keeps its own clean row.
func activityWorkstreamWrite(call *transcript.ToolCall) bool {
	if _, ws := transcript.WorkstreamTool(call); !ws {
		return false
	}
	return !transcript.IsReadOnlyWorkstreamTool(call.Use.Name)
}

// activityNestedHighSignal reports whether a nested call inside a Script must
// keep the Script standalone: a special card, a Workstream write, an image,
// or a failed run.
func activityNestedHighSignal(call *transcript.ToolCall) bool {
	if call == nil {
		return false
	}
	if activityToolIsSpecial(call.Use.Name) || activityWorkstreamWrite(call) {
		return true
	}
	if len(transcript.ResultImages(call.Result)) > 0 {
		return true
	}
	if call.Use.Name == transcript.ScriptTool || call.Use.Name == transcript.WaitForScriptTool || call.Lifecycle {
		run := transcript.ReadScriptRun(call)
		if strings.TrimSpace(run.Error) != "" || len(run.Images) > 0 ||
			run.Status == "failed" || run.Status == "cancelled" || run.Status == "stalled" {
			return true
		}
	}
	return false
}

func (v *View) classifyActivityCall(call *transcript.ToolCall) activityClass {
	if call == nil {
		return actClassHigh
	}
	name := call.Use.Name
	if name == transcript.WaitForScriptTool {
		run := v.scriptRun(call)
		failed := run.Status == "failed" || run.Status == "cancelled" || run.Status == "stalled" || callIsError(call)
		if failed || scriptRunNeedsStandalone(run) {
			return actClassHigh
		}
		return actClassWait
	}
	if name == transcript.ScriptTool || call.Lifecycle {
		run := v.scriptRun(call)
		failed := run.Status == "failed" || run.Status == "cancelled" || run.Status == "stalled" || callIsError(call)
		st := v.scriptActivity(call)
		if failed || scriptRunNeedsStandalone(run) || st.failed > 0 || st.highSignal > 0 || st.realCalls == 0 {
			return actClassHigh
		}
		return actClassScript
	}
	if activityToolIsSpecial(name) || activityWorkstreamWrite(call) {
		return actClassHigh
	}
	if len(transcript.ResultImages(call.Result)) > 0 {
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
	case transcript.IsReadOnlyWorkstreamTool(name):
		counts.lookups++
	case transcript.IsSearchTool(name):
		counts.searches++
	case transcript.IsEditTool(name):
		edits[activityCallPath(call)] = struct{}{}
		counts.edits = len(edits)
	case transcript.IsCreateTool(name):
		creates[activityCallPath(call)] = struct{}{}
		counts.creates = len(creates)
	case transcript.IsCommandTool(name):
		counts.commands++
	case transcript.IsMetadataTool(name):
		// Quiet metadata calls add no count to the summary.
	default:
		counts.other++
	}
}

func runningNestedCall(call *transcript.ToolCall) *transcript.ToolCall {
	for i := len(call.Nested) - 1; i >= 0; i-- {
		if transcript.StateOf(call.Nested[i]) == transcript.CallRunning {
			return call.Nested[i]
		}
	}
	return nil
}

func firstActivityInput(call *transcript.ToolCall, keys ...string) string {
	for _, key := range keys {
		if v := activityStringInput(call, key); v != "" {
			return v
		}
	}
	return ""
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
	default:
		switch {
		case transcript.IsReadOnlyWorkstreamTool(name):
			_, c.tool = transcript.ToolName(name)
		case transcript.IsCommandTool(name):
			c.arg = firstActivityInput(call, "summary", "command")
		case transcript.IsEditTool(name):
			c.arg = activityShortPath(activityCallPath(call))
		case transcript.IsCreateTool(name):
			c.arg = activityShortPath(activityCallPath(call))
		case transcript.IsReadOnlyWebTool(name):
			if q := firstActivityInput(call, "query", "q", "search_query"); q != "" {
				c.tool, c.arg = "WebSearch", activityQuote(q)
			} else if u := firstActivityInput(call, "url", "uri"); u != "" {
				c.tool, c.arg = "WebFetch", activityURLHost(u)
			}
		default:
			_, c.tool = transcript.ToolName(name)
		}
	}
	return c
}

func (v *View) currentOfScript(call *transcript.ToolCall) activityCurrent {
	c := activityCurrent{kind: curScript}
	c.comment = transcript.ScriptSectionComment(call, v.scriptSections(call))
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
		case transcript.ToolListAgents:
			return l10n.L("Listing available agents"), ""
		case transcript.ToolListTasks:
			return l10n.L("Listing tasks"), ""
		case transcript.ToolReadTask:
			return l10n.L("Reading task"), ""
		case "Execute":
			if c.arg != "" {
				return l10n.L("Running %s", c.arg), ""
			}
			return l10n.L("Running a command"), ""
		case "Edit", "Write", "Delete", "ApplyPatch":
			if c.arg != "" {
				return l10n.L("Editing %s", c.arg), ""
			}
			return l10n.L("Editing a file"), ""
		case "Create":
			if c.arg != "" {
				return l10n.L("Creating %s", c.arg), ""
			}
			return l10n.L("Creating a file"), ""
		}
		return l10n.L("Running %s", c.tool), ""
	}
	return "", ""
}

type scriptNestedKind uint8

const (
	scriptNestedCounted scriptNestedKind = iota
	scriptNestedRunning
	scriptNestedFailed
)

// scriptActivityState caches a Script's nested call counts between streamed
// calls, updating only the calls whose pointers changed instead of rescanning
// and rebuilding every path set on each frame.
type scriptActivityState struct {
	calls      []*transcript.ToolCall
	kinds      []scriptNestedKind
	reads      map[string]int
	edits      map[string]int
	creates    map[string]int
	counts     activityCounts
	failed     int
	running    int
	realCalls  int
	highSignal int
}

func (v *View) scriptActivity(call *transcript.ToolCall) *scriptActivityState {
	if v.scriptActivityCache == nil {
		v.scriptActivityCache = map[string]*scriptActivityState{}
	}
	st := v.scriptActivityCache[call.Use.ID]
	if st == nil {
		st = &scriptActivityState{
			reads:   map[string]int{},
			edits:   map[string]int{},
			creates: map[string]int{},
		}
		v.scriptActivityCache[call.Use.ID] = st
	}
	st.sync(call.Nested)
	return st
}

func (s *scriptActivityState) sync(nested []*transcript.ToolCall) {
	n := len(s.calls)
	if len(nested) < n {
		for i := len(nested); i < n; i++ {
			s.remove(i)
		}
		s.calls = s.calls[:len(nested)]
		s.kinds = s.kinds[:len(nested)]
		n = len(nested)
	}
	for i := 0; i < n; i++ {
		if s.calls[i] == nested[i] {
			continue
		}
		s.remove(i)
		s.calls[i] = nested[i]
		s.kinds[i] = s.add(nested[i])
	}
	for i := n; i < len(nested); i++ {
		s.calls = append(s.calls, nested[i])
		s.kinds = append(s.kinds, s.add(nested[i]))
	}
}

func (s *scriptActivityState) add(call *transcript.ToolCall) scriptNestedKind {
	if !transcript.IsMetadataTool(call.Use.Name) {
		s.realCalls++
		if activityNestedHighSignal(call) {
			s.highSignal++
		}
	}
	switch transcript.StateOf(call) {
	case transcript.CallRunning:
		s.running++
		return scriptNestedRunning
	case transcript.CallFailed:
		s.failed++
		return scriptNestedFailed
	}
	switch name := call.Use.Name; {
	case name == "Read":
		s.reads[activityCallPath(call)]++
		s.counts.reads = len(s.reads)
	case transcript.IsReadOnlyWorkstreamTool(name):
		s.counts.lookups++
	case transcript.IsSearchTool(name):
		s.counts.searches++
	case transcript.IsEditTool(name):
		s.edits[activityCallPath(call)]++
		s.counts.edits = len(s.edits)
	case transcript.IsCreateTool(name):
		s.creates[activityCallPath(call)]++
		s.counts.creates = len(s.creates)
	case transcript.IsCommandTool(name):
		s.counts.commands++
	case transcript.IsMetadataTool(name):
		// Quiet metadata calls add no count to the summary.
	default:
		s.counts.other++
	}
	return scriptNestedCounted
}

func (s *scriptActivityState) remove(i int) {
	call, kind := s.calls[i], s.kinds[i]
	if !transcript.IsMetadataTool(call.Use.Name) {
		s.realCalls--
		if activityNestedHighSignal(call) {
			s.highSignal--
		}
	}
	switch kind {
	case scriptNestedRunning:
		s.running--
	case scriptNestedFailed:
		s.failed--
	default:
		switch name := call.Use.Name; {
		case name == "Read":
			s.drop(s.reads, activityCallPath(call))
			s.counts.reads = len(s.reads)
		case transcript.IsReadOnlyWorkstreamTool(name):
			s.counts.lookups--
		case transcript.IsSearchTool(name):
			s.counts.searches--
		case transcript.IsEditTool(name):
			s.drop(s.edits, activityCallPath(call))
			s.counts.edits = len(s.edits)
		case transcript.IsCreateTool(name):
			s.drop(s.creates, activityCallPath(call))
			s.counts.creates = len(s.creates)
		case transcript.IsCommandTool(name):
			s.counts.commands--
		case transcript.IsMetadataTool(name):
		default:
			s.counts.other--
		}
	}
}

func (s *scriptActivityState) drop(paths map[string]int, path string) {
	if paths[path] <= 1 {
		delete(paths, path)
		return
	}
	paths[path]--
}

type activityRunState struct {
	active   bool
	atTail   bool
	doneRuns map[string]bool
}

func (s activityRunState) liveTail() bool { return s.active && s.atTail }

func activityThinkingMs(it *activityItem) float64 {
	if it != nil && it.e != nil && it.block >= 0 && it.block < len(it.e.Blocks) {
		if d := it.e.Blocks[it.block].DurationMs; d != nil && *d > 0 {
			return *d
		}
	}
	return 0
}

func activityItemSpan(it *activityItem) (start, end float64) {
	if it == nil {
		return 0, 0
	}
	start, end = it.startedAt, it.endedAt
	var entryAt, blockAt float64
	if it.e != nil {
		entryAt = it.e.CreatedAt
		if it.block >= 0 && it.block < len(it.e.Blocks) {
			blockAt = it.e.Blocks[it.block].CreatedAt
		}
	}
	if it.kind == actThinking {
		if start <= 0 {
			start = blockAt
			if start <= 0 {
				start = entryAt
			}
		}
		if end <= 0 {
			if d := activityThinkingMs(it); d > 0 {
				end = start + d
			}
		}
		if end <= 0 {
			end = start
		}
		if start <= 0 {
			start = end
		}
		return start, end
	}
	if it.call != nil {
		if start <= 0 {
			start = it.call.StartedAt
		}
		if end <= 0 {
			end = it.call.EndedAt
		}
	}
	if start <= 0 {
		start = blockAt
		if start <= 0 {
			start = entryAt
		}
	}
	if end <= 0 {
		end = blockAt
		if end <= 0 {
			end = entryAt
		}
	}
	if start <= 0 {
		start = end
	}
	if end < start {
		end = start
	}
	return start, end
}

func activityRunID(call *transcript.ToolCall) string {
	if call == nil {
		return ""
	}
	return transcript.ScriptRunOf(call.Use, call.Input)
}

func activityWaitTerminal(call *transcript.ToolCall, run transcript.ScriptRun) bool {
	if call == nil || call.Result == nil {
		return false
	}
	if callIsError(call) {
		return true
	}
	return run.Status != "running" && run.Status != "stalled"
}

// buildActivityGroup computes the summary data of a folded run of items.
func (v *View) buildActivityGroup(key string, items []activityItem, streamingID string, failedExtra int, turnStartedAt float64, state activityRunState) *activityGroup {
	g := &activityGroup{key: key, items: items, failed: failedExtra}
	if len(items) == 0 {
		return g
	}
	var minStart, maxEnd float64
	singleScript := len(items) == 1 && items[0].kind == actScript
	var reads, edits, creates map[string]struct{}
	if !singleScript {
		reads, edits, creates = map[string]struct{}{}, map[string]struct{}{}, map[string]struct{}{}
	}
	running := false
	liveTail := state.liveTail()
	for i := range items {
		it := &items[i]
		it.running = false
		start, end := activityItemSpan(it)
		if start > 0 && (minStart == 0 || start < minStart) {
			minStart = start
		}
		if end > maxEnd {
			maxEnd = end
		}
		switch it.kind {
		case actThinking:
			g.thoughts++
			if it.e != nil && it.block >= 0 && it.block < len(it.e.Blocks) {
				b := it.e.Blocks[it.block]
				if b.DurationMs != nil && *b.DurationMs > 0 {
					g.thinkingMs += *b.DurationMs
				}
				if liveTail && b.Streaming && it.e.ID == streamingID && it.block == len(it.e.Blocks)-1 {
					it.running = true
					running = true
				}
			}
		case actTool:
			switch transcript.StateOf(it.call) {
			case transcript.CallRunning:
				if liveTail {
					it.running = true
					running = true
				}
			case transcript.CallFailed:
				g.failed++
			default:
				countActivityTool(it.call, reads, edits, creates, &g.counts)
			}
		case actScript:
			run := v.scriptRun(it.call)
			st := v.scriptActivity(it.call)
			runID := activityRunID(it.call)
			scriptRunning := false
			if liveTail && !state.doneRuns[runID] {
				if it.call.Result == nil || run.Status == "running" {
					scriptRunning = true
				}
			}
			it.running = scriptRunning || (liveTail && !state.doneRuns[runID] && st.running > 0)
			if it.running {
				running = true
			}
			g.failed += st.failed
			if singleScript {
				g.counts = st.counts
			} else {
				for p := range st.reads {
					reads[p] = struct{}{}
				}
				for p := range st.edits {
					edits[p] = struct{}{}
				}
				for p := range st.creates {
					creates[p] = struct{}{}
				}
				g.counts.searches += st.counts.searches
				g.counts.lookups += st.counts.lookups
				g.counts.commands += st.counts.commands
				g.counts.other += st.counts.other
			}
		case actWait:
			it.running = liveTail && it.call.Result == nil && !state.doneRuns[activityRunID(it.call)]
			if it.running {
				running = true
			}
		}
	}
	if minStart > 0 {
		g.startedAt = minStart
	} else {
		g.startedAt = turnStartedAt
	}
	g.endedAt = maxEnd
	if !singleScript {
		g.counts.reads = len(reads)
		g.counts.edits = len(edits)
		g.counts.creates = len(creates)
	}
	g.running = running
	if running {
		found := false
		for i := len(items) - 1; i >= 0 && !found; i-- {
			it := &items[i]
			if !it.running {
				continue
			}
			switch it.kind {
			case actTool:
				g.current = currentOfTool(it.call)
				found = true
			case actScript:
				run := v.scriptRun(it.call)
				runID := activityRunID(it.call)
				if !state.doneRuns[runID] && (it.call.Result == nil || run.Status == "running") {
					g.current = v.currentOfScript(it.call)
					found = true
				} else if inner := runningNestedCall(it.call); inner != nil {
					g.current = currentOfTool(inner)
					found = true
				} else {
					g.current = v.currentOfScript(it.call)
					found = true
				}
			case actWait:
				g.current = currentOfTool(it.call)
				found = true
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
	var wall float64
	if g.endedAt > g.startedAt {
		wall = g.endedAt - g.startedAt
	}
	if g.thinkingMs > wall {
		return g.thinkingMs
	}
	return wall
}

// activityPhrases is the completed summary's semantic phrases, up to three,
// in priority order: edits, creates, commands, reads, searches, lookups,
// other tools. Thinking alone reads as how long it thought.
func activityPhrases(g *activityGroup) []string {
	var out []string
	add := func(s string) {
		if len(out) < 3 {
			out = append(out, s)
		}
	}
	c := g.counts
	if c.edits > 0 {
		add(countL(c.edits, l10n.N("Edited %d file"), l10n.N("Edited %d files")))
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
	if c.lookups > 0 {
		add(countL(c.lookups, l10n.N("Looked up %d time"), l10n.N("Looked up %d times")))
	}
	if c.other > 0 {
		add(countL(c.other, l10n.N("Ran %d tool"), l10n.N("Ran %d tools")))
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

// activityOnlyThinking reports whether a group's only phrase is how long it
// thought; that phrase already carries the duration, so Took is not added.
func activityOnlyThinking(g *activityGroup) bool {
	c := g.counts
	return c.edits == 0 && c.creates == 0 && c.commands == 0 && c.reads == 0 && c.searches == 0 && c.lookups == 0 && c.other == 0 && g.thoughts > 0
}

// activityCompletedLabel is the completed summary as text: phrases, time
// when at least a second passed, and the failure suffix.
func activityCompletedLabel(g *activityGroup) string {
	parts := activityPhrases(g)
	if len(parts) == 0 && g.failed == 0 {
		parts = append(parts, l10n.L("Script"))
	}
	if len(parts) > 0 && !activityOnlyThinking(g) {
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

func activityUniquePaths(calls []*transcript.ToolCall) map[string]struct{} {
	set := map[string]struct{}{}
	for _, c := range calls {
		set[activityCallPath(c)] = struct{}{}
	}
	return set
}

func callIsFailedResult(call *transcript.ToolCall) bool {
	return call != nil && call.Result != nil && call.Result.IsError != nil && *call.Result.IsError
}

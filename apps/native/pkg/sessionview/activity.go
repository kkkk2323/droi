package sessionview

import (
	"bytes"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

// resultImages is transcript.ResultImages without unmarshaling results that
// cannot hold an image: only a JSON array of parts can, and only when it has
// an "image" string (an escaped word falls through to the full reader).
func resultImages(r *protocol.ToolResult) []transcript.Image {
	if r == nil || len(r.Content) == 0 {
		return nil
	}
	c := bytes.TrimSpace(r.Content)
	if len(c) == 0 || c[0] != '[' {
		return nil
	}
	if !bytes.Contains(c, []byte(`"image"`)) && !bytes.Contains(c, []byte(`\u`)) {
		return nil
	}
	return transcript.ResultImages(r)
}

// activityItemKind is what one process item of a turn is.
type activityItemKind uint8

const (
	actThinking activityItemKind = iota
	actTool
	actScript
	actWait
	actWorkstream
	actAsk
	actMetadata
	actWake
)

// activityItem is one process item folded into a turn's Thinking State: a
// thinking block, a tool call, a Script run, a Script wait poll, a Workstream
// action, a human-interaction call, a quiet metadata call (ToolSearch/TodoWrite),
// or a background wake.
type activityItem struct {
	kind       activityItemKind
	e          *transcript.Entry
	block      int
	call       *transcript.ToolCall
	startedAt  float64
	endedAt    float64
	running    bool
	failed     bool
	background bool
	key        string
	wakeSig    uint64
}

type activityCurrentKind uint8

const (
	curNone activityCurrentKind = iota
	curThinking
	curTool
	curScript
)

// activityCurrent is what a running Thinking State header says now.
type activityCurrent struct {
	kind    activityCurrentKind
	tool    string
	arg     string
	comment string
	call    *transcript.ToolCall
}

// activityCounts are the completed actions a turn's summary phrases count.
type activityCounts struct {
	reads, searches, lookups, edits, creates, commands, other int
	updatedTasks, createdTasks, deletedTasks                  int
	messagedAgents, spawnedAgents, wroteSharedFiles           int
	reports, metadata                                         int
}

func (c activityCounts) empty() bool { return c == activityCounts{} }

// toolCategory groups contiguous tool calls of a kind into one timeline step.
type toolCategory uint8

const (
	catRead toolCategory = iota
	catSearch
	catEdit
	catCreate
	catCommand
	catLookup
	catOther
)

// workstreamKind is what a state-changing or coordinating Workstream call did.
type workstreamKind uint8

const (
	wsNone workstreamKind = iota
	wsUpdateTask
	wsCreateTask
	wsDeleteTask
	wsSendMessage
	wsSpawnAgent
	wsWriteSharedFile
	wsReport
	wsOther
)

// thinkingStepKind is one step of a turn's flat timeline.
type thinkingStepKind uint8

const (
	stepThinking thinkingStepKind = iota
	stepTool
	stepScript
	stepWait
	stepWorkstream
	stepAsk
	stepMetadata
	stepWake
)

// stepStatus is how far a step went.
type stepStatus uint8

const (
	stepDoneStatus stepStatus = iota
	stepRunningStatus
	stepFailedStatus
	stepWaitingStatus
)

// thinkingStep is one row of the expanded timeline: one thinking block, one
// commentary line, a run of same-kind tool calls, a Script, a Script wait,
// a Workstream action, a human-interaction call, a metadata call, or a
// background wake.
type thinkingStep struct {
	id               string
	kind             thinkingStepKind
	status           stepStatus
	startedAt        float64
	endedAt          float64
	durationMs       float64
	cat              toolCategory
	counts           activityCounts
	e                *transcript.Entry
	block            int
	call             *transcript.ToolCall
	items            []activityItem
	error            string
	wakeSig          uint64
	hasNestedFailure bool
	// background marks a background Execute step; jobID and job are its
	// background job while the turn keeps going without waiting on it.
	background bool
	jobID      string
	job        transcript.Job
	hasJob     bool
	jobPending bool
}

// thinkingArtifact is a picture a turn's tools or Scripts produced.
type thinkingArtifact struct {
	id     string
	img    transcript.Image
	source string
	name   string
}

// activityGroup is the data behind one turn's Thinking State: its flat steps,
// completed semantic counts, timing, failure and waiting state, running action
// and image artifacts.
type activityGroup struct {
	key       string
	items     []activityItem
	steps     []thinkingStep
	startedAt float64
	endedAt   float64
	// activeMs is the completed active wall time across non-wake spans;
	// live adds the current span from liveStart to the current clock.
	activeMs    float64
	activeKnown bool
	live        bool
	liveStart   float64
	running     bool
	waiting     bool
	atTail      bool
	counts      activityCounts
	failed      int
	thoughts    int
	thinkingMs  float64
	current     activityCurrent
	artifacts   []thinkingArtifact
}

func (g *activityGroup) stepByID(id string) *thinkingStep {
	if g == nil {
		return nil
	}
	for i := range g.steps {
		if g.steps[i].id == id {
			return &g.steps[i]
		}
	}
	return nil
}

func sameActivityItem(x, y activityItem) bool {
	if x.kind != y.kind || x.e != y.e || x.block != y.block || x.call != y.call ||
		x.startedAt != y.startedAt || x.endedAt != y.endedAt || x.running != y.running ||
		x.failed != y.failed || x.background != y.background || x.key != y.key || x.wakeSig != y.wakeSig {
		return false
	}
	if x.kind == actWake {
		return sameWakeBlockData(activityWakeBlock(x.e, x.block), activityWakeBlock(y.e, y.block))
	}
	return true
}

func sameActivityStep(x, y thinkingStep) bool {
	if x.id != y.id || x.kind != y.kind || x.status != y.status || x.startedAt != y.startedAt ||
		x.endedAt != y.endedAt || x.durationMs != y.durationMs || x.cat != y.cat || x.counts != y.counts ||
		x.e != y.e || x.block != y.block || x.call != y.call || x.error != y.error ||
		x.wakeSig != y.wakeSig || x.hasNestedFailure != y.hasNestedFailure || len(x.items) != len(y.items) ||
		x.background != y.background || x.jobID != y.jobID || x.hasJob != y.hasJob ||
		x.jobPending != y.jobPending || (x.hasJob && !sameJob(x.job, y.job)) {
		return false
	}
	if x.kind == stepWake && !sameWakeBlockData(stepWakeBlock(&x), stepWakeBlock(&y)) {
		return false
	}
	for i := range x.items {
		if !sameActivityItem(x.items[i], y.items[i]) {
			return false
		}
	}
	return true
}

// replaceActivityEntry points a folded group at a streaming entry's new
// pointer without rebuilding the group.
func replaceActivityEntry(g *activityGroup, old, cur *transcript.Entry) {
	if g == nil || old == nil || cur == nil {
		return
	}
	for i := range g.items {
		if g.items[i].e == old {
			g.items[i].e = cur
		}
	}
	for i := range g.steps {
		if g.steps[i].e == old {
			g.steps[i].e = cur
		}
		for j := range g.steps[i].items {
			if g.steps[i].items[j].e == old {
				g.steps[i].items[j].e = cur
			}
		}
	}
}

func sameActivityGroup(a, b *activityGroup) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if a.key != b.key || a.startedAt != b.startedAt || a.endedAt != b.endedAt ||
		a.activeMs != b.activeMs || a.activeKnown != b.activeKnown || a.live != b.live || a.liveStart != b.liveStart ||
		a.running != b.running || a.waiting != b.waiting || a.atTail != b.atTail ||
		a.counts != b.counts || a.failed != b.failed || a.thoughts != b.thoughts || a.thinkingMs != b.thinkingMs ||
		a.current != b.current || len(a.items) != len(b.items) || len(a.steps) != len(b.steps) || len(a.artifacts) != len(b.artifacts) {
		return false
	}
	for i := range a.items {
		if !sameActivityItem(a.items[i], b.items[i]) {
			return false
		}
	}
	for i := range a.steps {
		if !sameActivityStep(a.steps[i], b.steps[i]) {
			return false
		}
	}
	for i := range a.artifacts {
		if a.artifacts[i] != b.artifacts[i] {
			return false
		}
	}
	return true
}

func callIsError(call *transcript.ToolCall) bool {
	return call != nil && call.Result != nil && call.Result.IsError != nil && *call.Result.IsError
}

// activityToolIsAsk reports whether a tool call is one of the human-
// interaction calls that ask for a person's answer or approval.
func activityToolIsAsk(name string) bool {
	switch name {
	case transcript.AskUserTool, transcript.SpecTool, transcript.TaskTool:
		return true
	}
	return false
}

// workstreamKindOf is what a Workstream call did, wsNone for read-only
// queries and non-Workstream calls.
func workstreamKindOf(call *transcript.ToolCall) workstreamKind {
	tool, ok := transcript.WorkstreamTool(call)
	if !ok {
		return wsNone
	}
	switch tool {
	case transcript.ToolUpdateTask:
		return wsUpdateTask
	case transcript.ToolCreateTask:
		return wsCreateTask
	case transcript.ToolDeleteTask:
		return wsDeleteTask
	case transcript.ToolSendMessage:
		return wsSendMessage
	case transcript.ToolSpawnAgent:
		return wsSpawnAgent
	case transcript.ToolWriteSharedFile:
		return wsWriteSharedFile
	case transcript.ToolReport:
		return wsReport
	case transcript.ToolListAgents, transcript.ToolListTasks, transcript.ToolReadTask:
		return wsNone
	}
	return wsOther
}

// isBackgroundExecuteCall reports whether call is an Execute that runs in the
// background: it asks to with fireAndForget, or its answer says it started a
// background process. Other tools never parse their result as a start.
func isBackgroundExecuteCall(call *transcript.ToolCall) bool {
	if call == nil || !transcript.IsCommandTool(call.Use.Name) {
		return false
	}
	if b, _ := call.Input["fireAndForget"].(bool); b {
		return true
	}
	return transcript.StartedBackground(call)
}

func (v *View) isBackgroundExecute(call *transcript.ToolCall) bool {
	if call == nil || !transcript.IsCommandTool(call.Use.Name) {
		return false
	}
	if b, _ := call.Input["fireAndForget"].(bool); b {
		return true
	}
	return v.startedBackground(call)
}

// backgroundStartPending reports whether a background Execute's start result
// arrived before its job entered jobsSig. Once the job list has been read, a
// missing record is treated as absent so reopened history cannot stay running
// forever.
func (v *View) backgroundStartPending(call *transcript.ToolCall) bool {
	if call == nil || call.Result == nil || !transcript.IsCommandTool(call.Use.Name) {
		return false
	}
	if transcript.StateOf(call) == transcript.CallFailed {
		return false
	}
	if !v.startedBackground(call) {
		return false
	}
	return v.jobs.byID == nil
}

// failedBackgroundJobs are the failed jobs in the current jobs signal, nil
// when none failed so row cuts skip all background scanning.
func (v *View) failedBackgroundJobs() map[string]transcript.Job {
	jobs := v.jobsSnapshot()
	if len(jobs) == 0 {
		return nil
	}
	var out map[string]transcript.Job
	for _, j := range jobs {
		if j.Failed() {
			if out == nil {
				out = map[string]transcript.Job{}
			}
			out[j.ID] = j
		}
	}
	return out
}

// collectFailedBackgroundIDs adds the background commands whose failure is
// already visible in rows (or calls nested in Scripts) to into.
func (v *View) collectFailedBackgroundIDs(rows []transcriptRow, failedJobs map[string]transcript.Job, into map[string]bool) {
	if len(failedJobs) == 0 || into == nil {
		return
	}
	var visit func(c *transcript.ToolCall)
	visit = func(c *transcript.ToolCall) {
		if c == nil {
			return
		}
		if _, ok := failedJobs[c.Use.ID]; ok && transcript.IsCommandTool(c.Use.Name) && v.isBackgroundExecute(c) {
			into[c.Use.ID] = true
		}
		for _, nested := range c.Nested {
			visit(nested)
		}
	}
	for i := range rows {
		r := &rows[i]
		switch r.kind {
		case rowCall:
			visit(r.call)
		case rowActivitySummary:
			if r.activity == nil {
				continue
			}
			for j := range r.activity.steps {
				st := &r.activity.steps[j]
				if st.background && st.hasJob && st.job.Failed() {
					into[st.job.ID] = true
				}
				for k := range st.items {
					visit(st.items[k].call)
				}
				visit(st.call)
			}
		}
	}
}

// activityKnownScriptRuns collects the Script run ids this session's rows
// carry, including scripts already folded into earlier Thinking States.
func activityKnownScriptRuns(rows []transcriptRow) map[string]bool {
	known := map[string]bool{}
	add := func(call *transcript.ToolCall) {
		if call != nil && call.Use.Name == transcript.ScriptTool {
			known[call.Use.ID] = true
		}
	}
	for i := range rows {
		r := &rows[i]
		switch r.kind {
		case rowCall:
			add(r.call)
		case rowActivitySummary:
			if r.activity == nil {
				continue
			}
			for j := range r.activity.steps {
				if st := &r.activity.steps[j]; st.kind == stepScript {
					add(st.call)
				}
			}
		}
	}
	return known
}

// activityScriptWaitTarget resolves a wait call's Script target. WaitForScript
// is always a Script wait. WaitFor is one only when its target is a known
// Script run (or one nested call of it), builder-bound Lifecycle, it has
// nested calls, or its result carries a valid Script run envelope. Task ids
// and PIDs stay unbound and render as ordinary tool rows.
func activityScriptWaitTarget(call *transcript.ToolCall, known map[string]bool) (runID string, nested bool, ok bool) {
	if call == nil {
		return "", false, false
	}
	switch call.Use.Name {
	case transcript.WaitForScriptTool:
		return transcript.ScriptRunOf(call.Use, call.Input), false, true
	case transcript.WaitForTool:
		if run, nested := transcript.ScriptWatchOf(call.Use, call.Input, func(id string) bool { return known[id] }); run != "" {
			return run, nested, true
		}
		if call.Lifecycle {
			return transcript.ScriptRunOf(call.Use, call.Input), call.WaitNested, true
		}
		if len(call.Nested) > 0 || transcript.HasScriptEnvelope(call) {
			return transcript.ScriptRunOf(call.Use, call.Input), call.WaitNested, true
		}
	}
	return "", false, false
}

func activityWaitScriptCall(call *transcript.ToolCall, known map[string]bool) bool {
	_, _, ok := activityScriptWaitTarget(call, known)
	return ok
}

// activityItemKindOf is what kind of process item a tool call becomes.
func activityItemKindOf(call *transcript.ToolCall, knownRuns ...map[string]bool) activityItemKind {
	if call == nil {
		return actTool
	}
	var known map[string]bool
	if len(knownRuns) > 0 {
		known = knownRuns[0]
	}
	name := call.Use.Name
	switch {
	case name == transcript.WaitForScriptTool:
		return actWait
	case name == transcript.WaitForTool:
		if activityWaitScriptCall(call, known) {
			return actWait
		}
		return actTool
	case name == transcript.ScriptTool || call.Lifecycle:
		return actScript
	case activityToolIsAsk(name):
		return actAsk
	case workstreamKindOf(call) != wsNone:
		return actWorkstream
	case transcript.IsMetadataTool(name):
		return actMetadata
	}
	return actTool
}

// activityCallCategory groups a tool call for the timeline step it joins.
func activityCallCategory(call *transcript.ToolCall) toolCategory {
	if call == nil {
		return catOther
	}
	name := call.Use.Name
	switch {
	case name == "Read":
		return catRead
	case transcript.IsReadOnlyWorkstreamTool(name):
		return catLookup
	case transcript.IsSearchTool(name):
		return catSearch
	case transcript.IsEditTool(name):
		return catEdit
	case transcript.IsCreateTool(name):
		return catCreate
	case transcript.IsCommandTool(name):
		return catCommand
	}
	return catOther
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

func activityTaskKey(call *transcript.ToolCall) string {
	if id := activityStringInput(call, "task_id"); id != "" {
		return id
	}
	if title := activityStringInput(call, "title"); title != "" {
		return title
	}
	if call != nil {
		return call.Use.ID
	}
	return ""
}

func activityAgentKey(call *transcript.ToolCall) string {
	if id := activityStringInput(call, "agent_id"); id != "" {
		return id
	}
	if title := activityStringInput(call, "title"); title != "" {
		return title
	}
	id, title := transcript.AgentOf(call)
	if id != "" {
		return id
	}
	if title != "" {
		return title
	}
	if call != nil {
		return call.Use.ID
	}
	return ""
}

// activitySets dedupes resource counts across a group or a step.
type activitySets struct {
	reads, edits, creates                           map[string]struct{}
	updatedTasks, createdTasks, deletedTasks        map[string]struct{}
	messagedAgents, spawnedAgents, wroteSharedFiles map[string]struct{}
}

func newActivitySets() *activitySets {
	return &activitySets{}
}

func addPath(m *map[string]struct{}, path string) {
	if *m == nil {
		*m = map[string]struct{}{}
	}
	(*m)[path] = struct{}{}
}

func mergeCounts(dst *map[string]struct{}, src map[string]int) {
	if len(src) == 0 {
		return
	}
	if *dst == nil {
		*dst = make(map[string]struct{}, len(src))
	}
	for p := range src {
		(*dst)[p] = struct{}{}
	}
}

func (s *activitySets) add(cat toolCategory, call *transcript.ToolCall) {
	switch cat {
	case catRead:
		addPath(&s.reads, activityCallPath(call))
	case catEdit:
		addPath(&s.edits, activityCallPath(call))
	case catCreate:
		addPath(&s.creates, activityCallPath(call))
	}
}

func (s *activitySets) addWorkstream(kind workstreamKind, call *transcript.ToolCall) {
	switch kind {
	case wsUpdateTask:
		addPath(&s.updatedTasks, activityTaskKey(call))
	case wsCreateTask:
		addPath(&s.createdTasks, activityTaskKey(call))
	case wsDeleteTask:
		addPath(&s.deletedTasks, activityTaskKey(call))
	case wsSendMessage:
		addPath(&s.messagedAgents, activityAgentKey(call))
	case wsSpawnAgent:
		addPath(&s.spawnedAgents, activityAgentKey(call))
	case wsWriteSharedFile:
		addPath(&s.wroteSharedFiles, activityStringInput(call, "path"))
	}
}

func (s *activitySets) apply(c *activityCounts) {
	c.reads = len(s.reads)
	c.edits = len(s.edits)
	c.creates = len(s.creates)
	c.updatedTasks = len(s.updatedTasks)
	c.createdTasks = len(s.createdTasks)
	c.deletedTasks = len(s.deletedTasks)
	c.messagedAgents = len(s.messagedAgents)
	c.spawnedAgents = len(s.spawnedAgents)
	c.wroteSharedFiles = len(s.wroteSharedFiles)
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
	if call == nil {
		return activityCurrent{}
	}
	if _, ws := transcript.WorkstreamTool(call); ws && !transcript.IsReadOnlyWorkstreamTool(call.Use.Name) {
		_, name := transcript.AgentOf(call)
		return activityCurrent{kind: curTool, call: call, arg: name}
	}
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
	return activityCurrent{kind: curScript, call: call, comment: transcript.ScriptSectionComment(call, v.scriptSections(call))}
}

func activityCurrentText(c activityCurrent) (main, mono string) {
	switch c.kind {
	case curThinking:
		return l10n.L("Thinking"), ""
	case curScript:
		main = l10n.L("Running script")
		mono = c.comment
		return main, mono
	case curTool:
		if c.call != nil {
			if tool, ok := transcript.WorkstreamTool(c.call); ok {
				return transcript.WorkstreamLine(c.call, tool, c.arg), ""
			}
		}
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
	calls                                           []*transcript.ToolCall
	kinds                                           []scriptNestedKind
	jobs                                            []transcript.Job
	reads, edits, creates                           map[string]int
	updatedTasks, createdTasks, deletedTasks        map[string]int
	messagedAgents, spawnedAgents, wroteSharedFiles map[string]int
	counts                                          activityCounts
	failed, running, realCalls, metadata, images    int
	artifacts                                       []thinkingArtifact
	artifactsDirty                                  bool
}

func (v *View) scriptActivity(call *transcript.ToolCall) *scriptActivityState {
	if v.scriptActivityCache == nil {
		v.scriptActivityCache = map[string]*scriptActivityState{}
	}
	st := v.scriptActivityCache[call.Use.ID]
	if st == nil {
		st = &scriptActivityState{}
		v.scriptActivityCache[call.Use.ID] = st
	}
	jobs := v.jobsSnapshot()
	if !sameJobs(st.jobs, jobs) {
		*st = scriptActivityState{jobs: slices.Clone(jobs)}
	}
	st.sync(call.Nested, jobs)
	return st
}

func (s *scriptActivityState) sync(nested []*transcript.ToolCall, jobs []transcript.Job) {
	var jobByID map[string]transcript.Job
	if len(jobs) > 0 {
		jobByID = make(map[string]transcript.Job, len(jobs))
		for _, j := range jobs {
			jobByID[j.ID] = j
		}
	}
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
		s.kinds[i] = s.add(nested[i], jobByID)
	}
	for i := n; i < len(nested); i++ {
		s.calls = append(s.calls, nested[i])
		s.kinds = append(s.kinds, s.add(nested[i], jobByID))
	}
}

func (s *scriptActivityState) add(call *transcript.ToolCall, jobByID map[string]transcript.Job) scriptNestedKind {
	if n := len(resultImages(call.Result)); n > 0 {
		s.images += n
		s.artifactsDirty = true
	}
	if transcript.IsMetadataTool(call.Use.Name) {
		s.metadata++
	} else {
		s.realCalls++
	}
	if isBackgroundExecuteCall(call) {
		j, hasJob := jobByID[call.Use.ID]
		if hasJob && j.Done && j.Failed() || !hasJob && transcript.StateOf(call) == transcript.CallFailed {
			s.failed++
			s.addCount(call)
			return scriptNestedFailed
		}
		if !hasJob && transcript.StateOf(call) == transcript.CallRunning {
			s.running++
			return scriptNestedRunning
		}
		// A background command's process life is not the Script's own running
		// time; its substep mark shows the job state instead.
		s.addCount(call)
		return scriptNestedCounted
	}
	switch transcript.StateOf(call) {
	case transcript.CallRunning:
		s.running++
		return scriptNestedRunning
	case transcript.CallFailed:
		s.failed++
		// A failed command is still an attempted command, while failed file
		// and Workstream calls must not read as successful actions.
		if transcript.IsCommandTool(call.Use.Name) {
			s.addCount(call)
		}
		return scriptNestedFailed
	}
	s.addCount(call)
	return scriptNestedCounted
}

func (s *scriptActivityState) addCount(call *transcript.ToolCall) {
	name := call.Use.Name
	switch {
	case name == "Read":
		incCount(&s.reads, activityCallPath(call))
		s.counts.reads = len(s.reads)
	case transcript.IsReadOnlyWorkstreamTool(name):
		s.counts.lookups++
	case transcript.IsSearchTool(name):
		s.counts.searches++
	case transcript.IsEditTool(name):
		incCount(&s.edits, activityCallPath(call))
		s.counts.edits = len(s.edits)
	case transcript.IsCreateTool(name):
		incCount(&s.creates, activityCallPath(call))
		s.counts.creates = len(s.creates)
	case transcript.IsCommandTool(name):
		s.counts.commands++
	case transcript.IsMetadataTool(name):
	default:
		switch workstreamKindOf(call) {
		case wsUpdateTask:
			incCount(&s.updatedTasks, activityTaskKey(call))
			s.counts.updatedTasks = len(s.updatedTasks)
		case wsCreateTask:
			incCount(&s.createdTasks, activityTaskKey(call))
			s.counts.createdTasks = len(s.createdTasks)
		case wsDeleteTask:
			incCount(&s.deletedTasks, activityTaskKey(call))
			s.counts.deletedTasks = len(s.deletedTasks)
		case wsSendMessage:
			incCount(&s.messagedAgents, activityAgentKey(call))
			s.counts.messagedAgents = len(s.messagedAgents)
		case wsSpawnAgent:
			incCount(&s.spawnedAgents, activityAgentKey(call))
			s.counts.spawnedAgents = len(s.spawnedAgents)
		case wsWriteSharedFile:
			incCount(&s.wroteSharedFiles, activityStringInput(call, "path"))
			s.counts.wroteSharedFiles = len(s.wroteSharedFiles)
		case wsReport:
			s.counts.reports++
		default:
			s.counts.other++
		}
	}
}

func (s *scriptActivityState) remove(i int) {
	call, kind := s.calls[i], s.kinds[i]
	if n := len(resultImages(call.Result)); n > 0 {
		s.images -= n
		s.artifactsDirty = true
	}
	if transcript.IsMetadataTool(call.Use.Name) {
		s.metadata--
	} else {
		s.realCalls--
	}
	switch kind {
	case scriptNestedRunning:
		s.running--
	case scriptNestedFailed:
		s.failed--
		if transcript.IsCommandTool(call.Use.Name) {
			s.removeCount(call)
		}
	default:
		s.removeCount(call)
	}
}

func (s *scriptActivityState) removeCount(call *transcript.ToolCall) {
	name := call.Use.Name
	switch {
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
		switch workstreamKindOf(call) {
		case wsUpdateTask:
			s.drop(s.updatedTasks, activityTaskKey(call))
			s.counts.updatedTasks = len(s.updatedTasks)
		case wsCreateTask:
			s.drop(s.createdTasks, activityTaskKey(call))
			s.counts.createdTasks = len(s.createdTasks)
		case wsDeleteTask:
			s.drop(s.deletedTasks, activityTaskKey(call))
			s.counts.deletedTasks = len(s.deletedTasks)
		case wsSendMessage:
			s.drop(s.messagedAgents, activityAgentKey(call))
			s.counts.messagedAgents = len(s.messagedAgents)
		case wsSpawnAgent:
			s.drop(s.spawnedAgents, activityAgentKey(call))
			s.counts.spawnedAgents = len(s.spawnedAgents)
		case wsWriteSharedFile:
			s.drop(s.wroteSharedFiles, activityStringInput(call, "path"))
			s.counts.wroteSharedFiles = len(s.wroteSharedFiles)
		case wsReport:
			s.counts.reports--
		default:
			s.counts.other--
		}
	}
}

func incCount(m *map[string]int, path string) {
	if *m == nil {
		*m = map[string]int{}
	}
	(*m)[path]++
}

func (s *scriptActivityState) drop(paths map[string]int, path string) {
	if paths[path] <= 1 {
		delete(paths, path)
		return
	}
	paths[path]--
}

func (s *scriptActivityState) mergeInto(sets *activitySets, c *activityCounts) {
	mergeCounts(&sets.reads, s.reads)
	mergeCounts(&sets.edits, s.edits)
	mergeCounts(&sets.creates, s.creates)
	mergeCounts(&sets.updatedTasks, s.updatedTasks)
	mergeCounts(&sets.createdTasks, s.createdTasks)
	mergeCounts(&sets.deletedTasks, s.deletedTasks)
	mergeCounts(&sets.messagedAgents, s.messagedAgents)
	mergeCounts(&sets.spawnedAgents, s.spawnedAgents)
	mergeCounts(&sets.wroteSharedFiles, s.wroteSharedFiles)
	c.searches += s.counts.searches
	c.lookups += s.counts.lookups
	c.commands += s.counts.commands
	c.other += s.counts.other
	c.reports += s.counts.reports
	c.metadata += s.counts.metadata
}

func scriptNestedArtifacts(st *scriptActivityState) []thinkingArtifact {
	if st.images == 0 {
		return nil
	}
	if st.artifactsDirty {
		st.artifacts = st.artifacts[:0]
		for _, c := range st.calls {
			st.artifacts = append(st.artifacts, callArtifacts(c)...)
		}
		st.artifactsDirty = false
	}
	return st.artifacts
}

func callArtifacts(call *transcript.ToolCall) []thinkingArtifact {
	if call == nil {
		return nil
	}
	imgs := resultImages(call.Result)
	if len(imgs) == 0 {
		return nil
	}
	out := make([]thinkingArtifact, 0, len(imgs))
	name := callImageName(call)
	for i, img := range imgs {
		out = append(out, thinkingArtifact{id: call.Use.ID + ":" + strconv.Itoa(i), img: img, source: call.Use.Name, name: name})
	}
	return out
}

func scriptRunArtifacts(call *transcript.ToolCall, run transcript.ScriptRun) []thinkingArtifact {
	if call == nil || len(run.Images) == 0 {
		return nil
	}
	out := make([]thinkingArtifact, 0, len(run.Images))
	for i, img := range run.Images {
		out = append(out, thinkingArtifact{id: call.Use.ID + ":run:" + strconv.Itoa(i), img: img, source: "Script"})
	}
	return out
}

type activityRunState struct {
	active  bool
	atTail  bool
	waiting bool
	// replyOutside: the turn's final reply already sits outside the Thinking
	// State (or streams there), so its process has finished.
	replyOutside bool
	doneRuns     map[string]bool
	// bgFailed are the background commands whose failure this turn's
	// background steps already count, so their Wake steps do not count again.
	bgFailed map[string]bool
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
	if it.kind == actWake {
		return entryAt, entryAt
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

func activityWaitHasDetail(run transcript.ScriptRun) bool {
	return strings.TrimSpace(run.Output) != "" || strings.TrimSpace(run.Value) != "" ||
		strings.TrimSpace(run.Error) != "" || len(run.Images) > 0 ||
		strings.TrimSpace(run.Stats) != "" || strings.TrimSpace(run.LogPath) != ""
}

func activityCallError(call *transcript.ToolCall) string {
	if call == nil || call.Result == nil {
		return ""
	}
	return strings.TrimSpace(transcript.ResultText(call.Result))
}

func activityRunError(run transcript.ScriptRun, call *transcript.ToolCall) string {
	if e := strings.TrimSpace(run.Error); e != "" {
		return e
	}
	return activityCallError(call)
}

type toolStepAcc struct {
	step thinkingStep
	sets *activitySets
}

// buildActivityGroup computes one turn's Thinking State data: its flat
// timeline steps, summary counts, timing, failure and waiting state, running
// action and image artifacts.
func (v *View) buildActivityGroup(key string, items []activityItem, streamingID string, failedExtra int, turnStartedAt float64, state activityRunState) *activityGroup {
	g := &activityGroup{key: key, items: items, failed: failedExtra, atTail: state.atTail}
	if len(items) == 0 {
		return g
	}
	liveTail := state.liveTail()
	singleScript := len(items) == 1 && items[0].kind == actScript
	var sets *activitySets
	if !singleScript {
		sets = newActivitySets()
	}
	running := false
	askPending := false
	var jobsByID map[string]transcript.Job
	jobsLoaded := false

	var acc *toolStepAcc
	flushAcc := func() {
		if acc == nil {
			return
		}
		acc.sets.apply(&acc.step.counts)
		g.steps = append(g.steps, acc.step)
		acc = nil
	}

	for i := range items {
		it := &items[i]
		it.running, it.failed = false, false
		start, end := activityItemSpan(it)
		switch it.kind {
		case actWake:
			flushAcc()
			block := activityWakeBlock(it.e, it.block)
			it.wakeSig = wakeBlockSignature(block)
			wakeFailed := transcript.WakeFailed(block)
			it.failed = wakeFailed
			if n := activityWakeFailureCount(block, state.bgFailed); n > 0 {
				g.failed += n
			}
			st := thinkingStep{
				id: it.key, kind: stepWake, e: it.e, block: it.block,
				items: []activityItem{*it}, startedAt: start, endedAt: end, wakeSig: it.wakeSig,
			}
			if wakeFailed {
				st.status = stepFailedStatus
			}
			g.steps = append(g.steps, st)
		case actThinking:
			flushAcc()
			g.thoughts++
			var block transcript.Block
			if it.e != nil && it.block >= 0 && it.block < len(it.e.Blocks) {
				block = it.e.Blocks[it.block]
			}
			if block.DurationMs != nil && *block.DurationMs > 0 {
				g.thinkingMs += *block.DurationMs
			}
			isRunning := liveTail && block.Streaming && it.e != nil && it.e.ID == streamingID && it.block == len(it.e.Blocks)-1
			it.running = isRunning
			dur := activityThinkingMs(it)
			if dur <= 0 && end > start {
				dur = end - start
			}
			if n := len(g.steps); n > 0 && g.steps[n-1].kind == stepThinking {
				// Consecutive thinking blocks are one thought: one step, the
				// summed duration, and every block in its detail.
				prev := &g.steps[n-1]
				prev.items = append(prev.items, *it)
				prev.durationMs += dur
				if start > 0 && (prev.startedAt == 0 || start < prev.startedAt) {
					prev.startedAt = start
				}
				if end > prev.endedAt {
					prev.endedAt = end
				}
				if isRunning {
					prev.status = stepRunningStatus
					running = true
				}
				continue
			}
			st := thinkingStep{id: it.key, kind: stepThinking, e: it.e, block: it.block, items: []activityItem{*it}, startedAt: start, endedAt: end, durationMs: dur}
			if isRunning {
				st.status = stepRunningStatus
				running = true
			}
			g.steps = append(g.steps, st)
		case actScript:
			flushAcc()
			run := v.scriptRun(it.call)
			stt := v.scriptActivity(it.call)
			runID := activityRunID(it.call)
			scriptRunning := liveTail && !state.doneRuns[runID] && (it.call.Result == nil || run.Status == "running")
			if !scriptRunning && liveTail && !state.doneRuns[runID] && stt.running > 0 {
				scriptRunning = true
			}
			it.running = scriptRunning
			scriptRunFailed := !scriptRunning && (callIsError(it.call) || run.Status == "failed" || run.Status == "cancelled" || run.Status == "stalled")
			nestedFailed := !scriptRunning && stt.failed > 0
			if scriptRunFailed || nestedFailed {
				it.failed = true
				g.failed += max(1, stt.failed)
			}
			st := thinkingStep{id: it.key, kind: stepScript, call: it.call, startedAt: start, endedAt: end, counts: stt.counts, hasNestedFailure: nestedFailed}
			switch {
			case scriptRunFailed:
				st.status = stepFailedStatus
				st.error = activityRunError(run, it.call)
			case scriptRunning:
				st.status = stepRunningStatus
				running = true
			}
			g.steps = append(g.steps, st)
			if singleScript {
				g.counts = stt.counts
			} else {
				stt.mergeInto(sets, &g.counts)
			}
			g.artifacts = append(g.artifacts, scriptRunArtifacts(it.call, run)...)
			g.artifacts = append(g.artifacts, scriptNestedArtifacts(stt)...)
		case actWait:
			flushAcc()
			run := v.scriptRun(it.call)
			waitRunning := liveTail && it.call.Result == nil && !state.doneRuns[activityRunID(it.call)]
			it.running = waitRunning
			waitFailed := callIsError(it.call) || run.Status == "failed" || run.Status == "cancelled" || run.Status == "stalled"
			if waitFailed {
				it.failed = true
				g.failed++
			}
			st := thinkingStep{id: it.key, kind: stepWait, call: it.call, startedAt: start, endedAt: end}
			switch {
			case waitFailed:
				st.status = stepFailedStatus
				st.error = activityRunError(run, it.call)
			case waitRunning:
				st.status = stepRunningStatus
				running = true
			}
			g.steps = append(g.steps, st)
			g.artifacts = append(g.artifacts, scriptRunArtifacts(it.call, run)...)
		case actWorkstream:
			flushAcc()
			kind := workstreamKindOf(it.call)
			callState := transcript.StateOf(it.call)
			it.running = liveTail && callState == transcript.CallRunning
			it.failed = callState == transcript.CallFailed
			if it.running {
				running = true
			}
			st := thinkingStep{id: it.key, kind: stepWorkstream, call: it.call, items: []activityItem{*it}, startedAt: start, endedAt: end}
			switch {
			case it.failed:
				g.failed++
				st.status = stepFailedStatus
				st.error = activityCallError(it.call)
			case it.running:
				st.status = stepRunningStatus
			default:
				sets.addWorkstream(kind, it.call)
				if kind == wsReport {
					g.counts.reports++
				}
				if kind == wsOther {
					g.counts.other++
				}
			}
			g.steps = append(g.steps, st)
		case actAsk:
			flushAcc()
			callState := transcript.StateOf(it.call)
			// Only a blocking AskUser waits on the user; a queued question
			// returns at once and the agent keeps working.
			pending := it.call.Result == nil
			if pending && state.atTail {
				askPending = true
			}
			it.running = pending && liveTail
			it.failed = callState == transcript.CallFailed
			if it.running {
				running = true
			}
			st := thinkingStep{id: it.key, kind: stepAsk, call: it.call, items: []activityItem{*it}, startedAt: start, endedAt: end}
			switch {
			case it.failed:
				g.failed++
				st.status = stepFailedStatus
				st.error = activityCallError(it.call)
			case pending:
				st.status = stepWaitingStatus
			}
			g.steps = append(g.steps, st)
			g.artifacts = append(g.artifacts, callArtifacts(it.call)...)
		case actMetadata:
			flushAcc()
			callState := transcript.StateOf(it.call)
			it.running = liveTail && callState == transcript.CallRunning
			it.failed = callState == transcript.CallFailed
			if it.running {
				running = true
			}
			if it.failed {
				g.failed++
			} else if !it.running {
				g.counts.metadata++
			}
			st := thinkingStep{id: it.key, kind: stepMetadata, call: it.call, items: []activityItem{*it}, startedAt: start, endedAt: end}
			switch {
			case it.failed:
				st.status = stepFailedStatus
				st.error = activityCallError(it.call)
			case it.running:
				st.status = stepRunningStatus
			}
			g.steps = append(g.steps, st)
		case actTool:
			if v.isBackgroundExecute(it.call) {
				flushAcc()
				it.background = true
				callState := transcript.StateOf(it.call)
				if !jobsLoaded {
					jobsByID = v.jobMapSnapshot()
					jobsLoaded = true
				}
				j, hasJob := jobsByID[it.call.Use.ID]
				callRunning := liveTail && callState == transcript.CallRunning
				jobRunning := hasJob && !j.Done
				jobFailed := hasJob && j.Done && j.Failed()
				pending := !hasJob && v.backgroundStartPending(it.call)
				it.running = callRunning
				it.failed = callState == transcript.CallFailed || jobFailed
				if callRunning {
					running = true
				}
				st := thinkingStep{
					id: it.key, kind: stepTool, cat: catCommand, call: it.call,
					items: []activityItem{*it}, startedAt: start, endedAt: end,
					background: true, jobID: it.call.Use.ID, job: j, hasJob: hasJob,
					jobPending: pending,
					counts:     activityCounts{commands: 1},
				}
				g.counts.commands++
				switch {
				case callState == transcript.CallFailed:
					g.failed++
					st.status = stepFailedStatus
					st.error = activityCallError(it.call)
				case jobFailed:
					g.failed++
					st.status = stepFailedStatus
				case callRunning || jobRunning || pending:
					// A running background job keeps its own live mark, but
					// not the turn's active time: the turn no longer waits on it.
					st.status = stepRunningStatus
				}
				g.steps = append(g.steps, st)
				g.artifacts = append(g.artifacts, callArtifacts(it.call)...)
				continue
			}
			cat := activityCallCategory(it.call)
			callState := transcript.StateOf(it.call)
			failed := callState == transcript.CallFailed
			toolRunning := liveTail && callState == transcript.CallRunning
			_, customTool := toolViewOf(it.call.Use.Name)
			it.running, it.failed = toolRunning, failed
			if failed {
				flushAcc()
				g.failed++
				g.steps = append(g.steps, thinkingStep{
					id: it.key, kind: stepTool, cat: cat, status: stepFailedStatus, call: it.call,
					items: []activityItem{*it}, startedAt: start, endedAt: end, error: activityCallError(it.call),
				})
				g.artifacts = append(g.artifacts, callArtifacts(it.call)...)
				continue
			}
			if customTool {
				// A registered ToolView owns its step so its Open and Icon
				// always apply, never folded into a plain tool group.
				flushAcc()
				st := thinkingStep{id: it.key, kind: stepTool, cat: cat, call: it.call, items: []activityItem{*it}, startedAt: start, endedAt: end}
				if toolRunning {
					st.status = stepRunningStatus
					running = true
				} else {
					stepSets := newActivitySets()
					stepSets.add(cat, it.call)
					stepSets.apply(&st.counts)
					sets.add(cat, it.call)
					switch cat {
					case catSearch:
						st.counts.searches++
						g.counts.searches++
					case catCommand:
						st.counts.commands++
						g.counts.commands++
					case catLookup:
						st.counts.lookups++
						g.counts.lookups++
					case catOther:
						st.counts.other++
						g.counts.other++
					}
				}
				g.steps = append(g.steps, st)
				g.artifacts = append(g.artifacts, callArtifacts(it.call)...)
				continue
			}
			if acc == nil || acc.step.cat != cat {
				flushAcc()
				acc = &toolStepAcc{step: thinkingStep{id: it.key, kind: stepTool, cat: cat, startedAt: start, endedAt: end}, sets: newActivitySets()}
			}
			acc.step.items = append(acc.step.items, *it)
			acc.step.endedAt = end
			if start > 0 && (acc.step.startedAt == 0 || start < acc.step.startedAt) {
				acc.step.startedAt = start
			}
			if toolRunning {
				it.running = true
				acc.step.status = stepRunningStatus
				acc.step.call = it.call
				running = true
				continue
			}
			acc.sets.add(cat, it.call)
			sets.add(cat, it.call)
			switch cat {
			case catSearch:
				acc.step.counts.searches++
				g.counts.searches++
			case catCommand:
				acc.step.counts.commands++
				g.counts.commands++
			case catLookup:
				acc.step.counts.lookups++
				g.counts.lookups++
			case catOther:
				acc.step.counts.other++
				g.counts.other++
			}
			g.artifacts = append(g.artifacts, callArtifacts(it.call)...)
		}
	}
	flushAcc()
	if !singleScript {
		sets.apply(&g.counts)
	}
	// A live turn at the tail runs even between steps, while the model thinks
	// or waits to start the next call: the mark keeps moving and the header
	// keeps its live time instead of flickering to completed. Once the final
	// reply sits outside, the process is done while that reply streams.
	g.running = running || (liveTail && !state.waiting && !askPending && !state.replyOutside)
	g.waiting = state.atTail && (state.waiting || askPending)

	// A Wake is a boundary between active spans, not activity itself: time
	// spent waiting for a background Script or command to wake the Session
	// must not stretch this Thinking State's duration.
	type activeSpan struct {
		minStart, maxEnd float64
		running          bool
	}
	var spans []activeSpan
	var curSpan *activeSpan
	trailingWake := false
	for i := range items {
		it := &items[i]
		if it.kind == actWake {
			if curSpan != nil {
				spans = append(spans, *curSpan)
				curSpan = nil
			}
			trailingWake = true
			continue
		}
		trailingWake = false
		start, end := activityItemSpan(it)
		if start <= 0 && end <= 0 {
			continue
		}
		if start <= 0 {
			start = end
		}
		if end <= 0 {
			end = start
		}
		if curSpan == nil {
			curSpan = &activeSpan{minStart: start, maxEnd: end, running: it.running}
			continue
		}
		if start > 0 && (curSpan.minStart == 0 || start < curSpan.minStart) {
			curSpan.minStart = start
		}
		if end > curSpan.maxEnd {
			curSpan.maxEnd = end
		}
		curSpan.running = curSpan.running || it.running
	}
	if curSpan != nil {
		spans = append(spans, *curSpan)
	}
	var minStart, maxEnd float64
	for _, span := range spans {
		if span.minStart > 0 && (minStart == 0 || span.minStart < minStart) {
			minStart = span.minStart
		}
		if span.maxEnd > maxEnd {
			maxEnd = span.maxEnd
		}
	}
	var activeMs float64
	if len(spans) > 0 {
		last := len(spans) - 1
		live := !trailingWake && (spans[last].running || g.running || g.waiting)
		for i := range spans {
			if live && i == last {
				g.live = true
				g.liveStart = spans[i].minStart
				continue
			}
			if spans[i].maxEnd > spans[i].minStart {
				activeMs += spans[i].maxEnd - spans[i].minStart
			}
		}
	}
	g.activeMs = activeMs
	g.activeKnown = true
	if minStart > 0 {
		g.startedAt = minStart
	} else {
		g.startedAt = turnStartedAt
	}
	if maxEnd > 0 {
		g.endedAt = maxEnd
	} else {
		g.endedAt = g.startedAt
	}
	if running {
		found := false
		for i := len(items) - 1; i >= 0 && !found; i-- {
			it := &items[i]
			if !it.running {
				continue
			}
			switch it.kind {
			case actTool, actWorkstream:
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
	return activityDurationMs(g)
}

func activityDurationMs(g *activityGroup) float64 {
	var wall float64
	switch {
	case g.activeKnown:
		wall = g.activeMs
		if g.live && g.endedAt > g.liveStart {
			wall += g.endedAt - g.liveStart
		}
	case g.endedAt > g.startedAt:
		wall = g.endedAt - g.startedAt
	}
	if g.thinkingMs > wall {
		return g.thinkingMs
	}
	return wall
}

// activityElapsedMs is the active time a running or waiting Thinking State
// shows: completed spans plus the live span up to now.
func activityElapsedMs(g *activityGroup, now time.Time) float64 {
	if g == nil {
		return 0
	}
	if g.live {
		elapsed := g.activeMs
		if g.liveStart > 0 {
			if d := float64(now.UnixMilli()) - g.liveStart; d > 0 {
				elapsed += d
			}
		}
		return elapsed
	}
	if g.activeKnown {
		return g.activeMs
	}
	if g.endedAt > g.startedAt {
		return g.endedAt - g.startedAt
	}
	return 0
}

// activityPhrases is the completed summary's semantic phrases, up to three,
// in priority order: edits, creates, Workstream actions, commands, reads,
// searches, lookups, other tools. Thinking alone reads as how long it thought.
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
	if c.updatedTasks > 0 {
		add(countL(c.updatedTasks, l10n.N("Updated %d task"), l10n.N("Updated %d tasks")))
	}
	if c.createdTasks > 0 {
		add(countL(c.createdTasks, l10n.N("Created %d task"), l10n.N("Created %d tasks")))
	}
	if c.deletedTasks > 0 {
		add(countL(c.deletedTasks, l10n.N("Deleted %d task"), l10n.N("Deleted %d tasks")))
	}
	if c.messagedAgents > 0 {
		add(countL(c.messagedAgents, l10n.N("Messaged %d agent"), l10n.N("Messaged %d agents")))
	}
	if c.spawnedAgents > 0 {
		add(countL(c.spawnedAgents, l10n.N("Spawned %d agent"), l10n.N("Spawned %d agents")))
	}
	if c.wroteSharedFiles > 0 {
		add(countL(c.wroteSharedFiles, l10n.N("Wrote %d shared file"), l10n.N("Wrote %d shared files")))
	}
	if c.reports > 0 {
		add(countL(c.reports, l10n.N("Sent %d report"), l10n.N("Sent %d reports")))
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
	if len(out) == 0 && g.failed == 0 && g.thoughts > 0 {
		out = append(out, l10n.L("Thought for %s", transcript.FormatDuration(activityThinkingDuration(g))))
	}
	return out
}

// scriptParentPhrases names a Script step's actions in natural language, in
// priority order: files, commands, Workstream actions, reads, searches and
// other tools. It keeps the two most important phrases for the parent row.
func scriptParentPhrases(c activityCounts) []string {
	out := make([]string, 0, 2)
	add := func(text string) {
		if len(out) < 2 {
			out = append(out, text)
		}
	}
	switch {
	case c.edits > 0 && c.creates > 0:
		add(countL(c.edits+c.creates, l10n.N("Changed %d file"), l10n.N("Changed %d files")))
	case c.edits > 0:
		add(countL(c.edits, l10n.N("Edited %d file"), l10n.N("Edited %d files")))
	case c.creates > 0:
		add(countL(c.creates, l10n.N("Created %d file"), l10n.N("Created %d files")))
	}
	if c.commands > 0 {
		add(countL(c.commands, l10n.N("Ran %d command"), l10n.N("Ran %d commands")))
	}
	if c.updatedTasks > 0 {
		add(countL(c.updatedTasks, l10n.N("Updated %d task"), l10n.N("Updated %d tasks")))
	}
	if c.createdTasks > 0 {
		add(countL(c.createdTasks, l10n.N("Created %d task"), l10n.N("Created %d tasks")))
	}
	if c.deletedTasks > 0 {
		add(countL(c.deletedTasks, l10n.N("Deleted %d task"), l10n.N("Deleted %d tasks")))
	}
	if c.messagedAgents > 0 {
		add(countL(c.messagedAgents, l10n.N("Messaged %d agent"), l10n.N("Messaged %d agents")))
	}
	if c.spawnedAgents > 0 {
		add(countL(c.spawnedAgents, l10n.N("Spawned %d agent"), l10n.N("Spawned %d agents")))
	}
	if c.wroteSharedFiles > 0 {
		add(countL(c.wroteSharedFiles, l10n.N("Wrote %d shared file"), l10n.N("Wrote %d shared files")))
	}
	if c.reports > 0 {
		add(countL(c.reports, l10n.N("Sent %d report"), l10n.N("Sent %d reports")))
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
	return out
}

// scriptParentLabel joins a Script step's semantic phrases as one sentence:
// the second phrase starts lowercase in English and the locale's comma
// separates them.
func scriptParentLabel(c activityCounts) string {
	phrases := scriptParentPhrases(c)
	switch len(phrases) {
	case 0:
		return ""
	case 1:
		return phrases[0]
	}
	return l10n.L("%s, %s", phrases[0], lowerPhraseStart(phrases[1]))
}

func lowerPhraseStart(text string) string {
	if text == "" {
		return text
	}
	r := []rune(text)
	if r[0] >= 'A' && r[0] <= 'Z' {
		r[0] += 'a' - 'A'
	}
	return string(r)
}

// activityFailedFallback names the first failed step of a turn whose only
// actions failed, so the summary says what failed beside the count.
func activityFailedFallback(g *activityGroup) string {
	for i := range g.steps {
		if g.steps[i].status == stepFailedStatus || g.steps[i].hasNestedFailure {
			return activityStepLabel(&g.steps[i])
		}
	}
	return l10n.L("Failed")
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

type activityPartKind uint8

const (
	partPhrase activityPartKind = iota
	partTime
	partImages
	partFailed
)

type activityPart struct {
	text string
	kind activityPartKind
}

// activityCompletedParts is the completed summary's text pieces: phrases,
// image count, wall-clock duration and failure count.
func activityCompletedParts(g *activityGroup) []activityPart {
	var parts []activityPart
	for _, p := range activityPhrases(g) {
		parts = append(parts, activityPart{text: p, kind: partPhrase})
	}
	if n := len(g.artifacts); n > 0 {
		parts = append(parts, activityPart{text: countL(n, l10n.N("%d image"), l10n.N("%d images")), kind: partImages})
	}
	if len(parts) == 0 {
		text := activityFallbackPhrase(g)
		if g.failed > 0 {
			text = activityFailedFallback(g)
		}
		parts = append(parts, activityPart{text: text, kind: partPhrase})
	}
	if len(parts) > 0 && !activityOnlyThinking(g) {
		if d := activityDurationMs(g); d >= 1000 {
			parts = append(parts, activityPart{text: transcript.FormatDuration(d), kind: partTime})
		}
	}
	if f := activityFailedText(g.failed); f != "" {
		parts = append(parts, activityPart{text: f, kind: partFailed})
	}
	return parts
}

// activityFallbackPhrase names a turn whose actions add no summary count.
func activityFallbackPhrase(g *activityGroup) string {
	var wake *thinkingStep
	for i := range g.steps {
		step := &g.steps[i]
		if step.kind == stepWake {
			if wake == nil {
				wake = step
			}
			continue
		}
		switch step.kind {
		case stepMetadata:
			return activityMetadataLabel(step.call)
		case stepScript:
			return l10n.L("Ran script")
		case stepWait:
			return l10n.L("Waited for Script")
		case stepAsk:
			return activityAskDoneLabel(step.call)
		}
	}
	if wake != nil {
		return activityWakeStepLabel(wake)
	}
	return l10n.L("Completed")
}

// activityPlainSummary is the summary without timing, for accessible labels.
func activityPlainSummary(g *activityGroup) string {
	parts := activityPhrases(g)
	if f := activityFailedText(g.failed); f != "" {
		parts = append(parts, f)
	}
	return joinSpansText(parts)
}

// activityOnlyThinking reports whether a turn's only phrase is how long it
// thought; that phrase already carries the duration, so Took is not added.
// Quiet wake milestones do not change that.
func activityOnlyThinking(g *activityGroup) bool {
	if !g.counts.empty() || g.thoughts == 0 || len(g.artifacts) > 0 || g.failed > 0 {
		return false
	}
	for i := range g.steps {
		if g.steps[i].kind != stepThinking && g.steps[i].kind != stepWake {
			return false
		}
	}
	return true
}

// activityCompletedLabel is the completed summary as text.
func activityCompletedLabel(g *activityGroup) string {
	parts := activityCompletedParts(g)
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = p.text
	}
	return joinSpansText(out)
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

// hasRunningActivity reports whether any Thinking State row is running, so
// the bottom activity row need not repeat it while the model is between steps
// with no current action.
func hasRunningActivity(rows []transcriptRow) bool {
	for _, r := range rows {
		if r.kind == rowActivitySummary && r.activity != nil && r.activity.running {
			return true
		}
	}
	return false
}

// activityMetadataLabel names a metadata call's step.
func activityMetadataLabel(call *transcript.ToolCall) string {
	if call == nil {
		return l10n.L("Completed")
	}
	switch call.Use.Name {
	case "TodoWrite":
		return l10n.L("Updated todos")
	case "ToolSearch":
		return l10n.L("Searched tools")
	}
	return l10n.L("Ran %s", call.Use.Name)
}

// activityWorkstreamName is the agent a Workstream call is about, for its row.
func activityWorkstreamName(call *transcript.ToolCall) string {
	_, title := transcript.AgentOf(call)
	return title
}

// activityWorkstreamLabel is a Workstream call's action line.
func activityWorkstreamLabel(call *transcript.ToolCall) string {
	if call == nil {
		return l10n.L("Completed")
	}
	tool, ok := transcript.WorkstreamTool(call)
	if !ok {
		return l10n.L("Completed")
	}
	return transcript.WorkstreamLine(call, tool, activityWorkstreamName(call))
}

// activityWorkstreamRunningLabel is a Workstream call's line while it runs.
func activityWorkstreamRunningLabel(call *transcript.ToolCall, title string) string {
	switch workstreamKindOf(call) {
	case wsUpdateTask:
		return l10n.L("Updating task")
	case wsCreateTask:
		return l10n.L("Creating task")
	case wsDeleteTask:
		return l10n.L("Deleting task")
	case wsSendMessage:
		if title != "" {
			return l10n.L("Messaging %s", title)
		}
		return l10n.L("Messaging agent")
	case wsSpawnAgent:
		if title != "" {
			return l10n.L("Spawning %s", title)
		}
		return l10n.L("Spawning agent")
	case wsWriteSharedFile:
		return l10n.L("Writing shared file")
	case wsReport:
		return l10n.L("Sending report")
	}
	return activityWorkstreamLabel(call)
}

// activityAskDoneLabel names a finished human-interaction call.
func activityAskDoneLabel(call *transcript.ToolCall) string {
	if call == nil {
		return l10n.L("Completed")
	}
	switch call.Use.Name {
	case transcript.AskUserTool:
		switch call.Queued {
		case transcript.QueuedAnswered:
			return l10n.L("Answered your question")
		case transcript.QueuedDismissed:
			return l10n.L("Dismissed your question")
		case transcript.QueuedWithdrawn:
			return l10n.L("Question withdrawn")
		case transcript.QueuedSuperseded:
			return l10n.L("Question superseded")
		}
		return l10n.L("Asked you a question")
	case transcript.TaskTool:
		if s := transcript.Summary(call); s != "" {
			return s
		}
		return l10n.L("Task")
	case transcript.SpecTool:
		return l10n.L("Shared a plan")
	}
	_, name := transcript.ToolName(call.Use.Name)
	if s := transcript.Summary(call); s != "" {
		return name + " · " + s
	}
	return name
}

// activityStepDurationMs is a step's real wall-clock duration, live for a
// running step.
func activityStepDurationMs(step *thinkingStep, now time.Time) float64 {
	if step == nil {
		return 0
	}
	if step.kind == stepThinking {
		if step.durationMs > 0 {
			return step.durationMs
		}
	}
	if step.status == stepRunningStatus && step.startedAt > 0 {
		d := float64(now.UnixMilli()) - step.startedAt
		if d > 0 {
			return d
		}
		return 0
	}
	if step.endedAt > step.startedAt && step.startedAt > 0 {
		return step.endedAt - step.startedAt
	}
	return step.durationMs
}

func backgroundStepName(step *thinkingStep) string {
	if step != nil && step.call != nil {
		if _, name := transcript.ToolName(step.call.Use.Name); name != "" {
			return name
		}
	}
	return "Execute"
}

func backgroundStepSummary(step *thinkingStep) string {
	if step == nil {
		return ""
	}
	if step.hasJob && step.job.Summary != "" {
		return step.job.Summary
	}
	if step.call != nil {
		return transcript.Summary(step.call)
	}
	return ""
}

func backgroundStepLabel(step *thinkingStep) string {
	name := backgroundStepName(step)
	if summary := backgroundStepSummary(step); summary != "" {
		return name + ": " + summary
	}
	return name
}

// activityWakeFailureCount counts each failed CommandEnded notice in a Wake
// that no visible background step already counted; 143 is not a failure.
func activityWakeFailureCount(block transcript.Block, bgFailed map[string]bool) int {
	if len(block.Notices) == 0 {
		return 0
	}
	n := 0
	seen := map[string]bool{}
	for _, notice := range block.Notices {
		if notice.Kind != transcript.CommandEnded {
			continue
		}
		if notice.Run != "" {
			if seen[notice.Run] {
				continue
			}
			seen[notice.Run] = true
		}
		if notice.ExitCode != nil && *notice.ExitCode != 0 && *notice.ExitCode != 143 && !bgFailed[notice.Run] {
			n++
		}
	}
	last := block.Notices[len(block.Notices)-1]
	if last.Kind != transcript.CommandEnded && transcript.WakeFailed(block) {
		n++
	}
	return n
}

// activityStepLabel is a step's text: present tense while it runs, past tense
// when done, or what failed.
func activityStepLabel(step *thinkingStep) string {
	if step == nil {
		return ""
	}
	if step.background {
		switch {
		case step.status == stepFailedStatus:
			return activityStepFailedLabel(step)
		case step.hasJob && step.job.Done && step.job.Terminated():
			return l10n.L("Terminated")
		default:
			return backgroundStepLabel(step)
		}
	}
	switch step.status {
	case stepRunningStatus:
		return activityStepRunningLabel(step)
	case stepFailedStatus:
		return activityStepFailedLabel(step)
	case stepWaitingStatus:
		return activityStepWaitingLabel(step)
	}
	return activityStepDoneLabel(step)
}

func activityStepWaitingLabel(step *thinkingStep) string {
	if step.kind == stepAsk {
		return l10n.L("Needs your answer")
	}
	return l10n.L("Waiting for you")
}

func activityWakeStepLabel(step *thinkingStep) string {
	if step == nil {
		return ""
	}
	label, _ := transcript.WakeLabel(stepWakeBlock(step))
	return label
}

func activityStepRunningLabel(step *thinkingStep) string {
	switch step.kind {
	case stepThinking:
		return l10n.L("Thinking")
	case stepWake:
		return activityWakeStepLabel(step)
	case stepScript:
		return l10n.L("Running script")
	case stepWait:
		return l10n.L("Waiting for Script")
	case stepWorkstream:
		return activityWorkstreamRunningLabel(step.call, activityWorkstreamName(step.call))
	case stepAsk:
		return l10n.L("Needs your answer")
	case stepMetadata:
		return activityMetadataLabel(step.call)
	case stepTool:
		call := step.call
		if call == nil {
			for i := len(step.items) - 1; i >= 0; i-- {
				if step.items[i].running {
					call = step.items[i].call
					break
				}
			}
		}
		if call == nil && len(step.items) > 0 {
			call = step.items[len(step.items)-1].call
		}
		if call == nil {
			return l10n.L("Running a tool")
		}
		main, _ := activityCurrentText(currentOfTool(call))
		if main == "" {
			return l10n.L("Running a tool")
		}
		return main
	}
	return l10n.L("Running a tool")
}

func activityStepFailedLabel(step *thinkingStep) string {
	switch step.kind {
	case stepWake:
		return activityWakeStepLabel(step)
	case stepScript:
		if label := scriptParentLabel(step.counts); label != "" {
			return label
		}
		return l10n.L("Failed to run script")
	case stepWait:
		if step.call != nil && strings.TrimSpace(step.call.Use.Name) != "" {
			return l10n.L("Failed to run %s", step.call.Use.Name)
		}
		return l10n.L("Failed to run %s", transcript.WaitForScriptTool)
	case stepWorkstream:
		return activityWorkstreamLabel(step.call)
	case stepAsk:
		if step.call != nil {
			_, name := transcript.ToolName(step.call.Use.Name)
			return l10n.L("Failed to run %s", name)
		}
		return l10n.L("Failed to run %s", transcript.AskUserTool)
	case stepMetadata:
		if step.call != nil {
			_, name := transcript.ToolName(step.call.Use.Name)
			return l10n.L("Failed to run %s", name)
		}
	case stepTool:
		if step.call != nil {
			_, name := transcript.ToolName(step.call.Use.Name)
			return l10n.L("Failed to run %s", name)
		}
		if len(step.items) > 0 && step.items[0].call != nil {
			_, name := transcript.ToolName(step.items[0].call.Use.Name)
			return l10n.L("Failed to run %s", name)
		}
		return l10n.L("Failed to run %s", countL(len(step.items), l10n.N("%d tool"), l10n.N("%d tools")))
	}
	return l10n.L("Failed")
}

func activityStepDoneLabel(step *thinkingStep) string {
	switch step.kind {
	case stepThinking:
		return l10n.L("Thought")
	case stepWake:
		return activityWakeStepLabel(step)
	case stepScript:
		if label := scriptParentLabel(step.counts); label != "" {
			return label
		}
		if step.hasNestedFailure {
			return l10n.L("Failed to run script")
		}
		return l10n.L("Ran script")
	case stepWait:
		return l10n.L("Waited for Script")
	case stepWorkstream:
		return activityWorkstreamLabel(step.call)
	case stepAsk:
		return activityAskDoneLabel(step.call)
	case stepMetadata:
		return activityMetadataLabel(step.call)
	case stepTool:
		c := step.counts
		switch step.cat {
		case catRead:
			return countL(c.reads, l10n.N("Read %d file"), l10n.N("Read %d files"))
		case catSearch:
			return countL(c.searches, l10n.N("Searched %d time"), l10n.N("Searched %d times"))
		case catEdit:
			return countL(c.edits, l10n.N("Edited %d file"), l10n.N("Edited %d files"))
		case catCreate:
			return countL(c.creates, l10n.N("Created %d file"), l10n.N("Created %d files"))
		case catCommand:
			return countL(c.commands, l10n.N("Ran %d command"), l10n.N("Ran %d commands"))
		case catLookup:
			return countL(c.lookups, l10n.N("Looked up %d time"), l10n.N("Looked up %d times"))
		}
		return countL(c.other, l10n.N("Ran %d tool"), l10n.N("Ran %d tools"))
	}
	return l10n.L("Completed")
}

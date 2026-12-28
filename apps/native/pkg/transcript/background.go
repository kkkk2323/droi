package transcript

import (
	"bytes"
	"cmp"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"unsafe"

	"github.com/kkkk2323/droid-sdk-go/protocol"
)

// Job is work a tool call left running once it answered: a command an
// Execute runs in the background, or a Script still going after its first
// answer. The Daemon tells it in its words to the model, not in the
// protocol, so Jobs reads those words; a Session that says none has none.
type Job struct {
	// ID is the tool use that started it (a Script's is its run).
	ID     string
	Script bool
	// Background: a Script that asked to start in the background
	// (startInBackground), which no turn waits on.
	Background bool
	// Summary is what the call said it does; for a Script, the tools it calls.
	Summary    string
	Command    string
	PID        int
	OutputFile string
	StartedAt  float64
	Done       bool
	// EndedAt is 0 when the end is known only from the process being gone.
	EndedAt float64
	// ExitCode is a command's, once known: the Daemon tells the end live
	// but its details only in the record a load brings.
	ExitCode *int
	// Status is a Script's end as its run reported it: completed, failed,
	// cancelled; "" while unknown.
	Status string
	// ProcessID is the Daemon's id of the command's process while it lists
	// it among the Session's background processes (droid 1.0), which
	// daemon.kill_background_process stops; "" otherwise.
	ProcessID string
}

// ProcessJob is a running background process as the Daemon lists it.
func ProcessJob(p protocol.SessionBackgroundProcess) Job {
	return Job{ID: cmp.Or(p.ToolUseID, p.ID), ProcessID: p.ID, Summary: firstLine(p.Command, 120), Command: p.Command,
		PID: int(p.Pid), OutputFile: p.OutputFile, StartedAt: p.StartedAtMs}
}

// Terminated is whether the command ended by SIGTERM (exit code 143), which
// reads as a neutral stop rather than a failure.
func (j Job) Terminated() bool {
	return j.ExitCode != nil && *j.ExitCode == 143
}

// Failed is whether the job ended badly, as far as is known.
func (j Job) Failed() bool {
	if j.Terminated() {
		return false
	}
	return j.ExitCode != nil && *j.ExitCode != 0 || j.Status == "failed" || j.Status == "cancelled"
}

// RunningJobs counts the jobs not done.
func RunningJobs(jobs []Job) int {
	n := 0
	for _, j := range jobs {
		if !j.Done {
			n++
		}
	}
	return n
}

const (
	executeCompletion = "execute-completion:"
	scriptCompletion  = "script-completion:"
	backgroundStarted = "Background process started"
)

var (
	startedPID   = regexp.MustCompile(`^Background process started \(PID: (\d+)\)`)
	exitCode     = regexp.MustCompile(`(?m)^exit_status: code (-?\d+)`)
	terminalLine = regexp.MustCompile(`reached its terminal state with result (\{.*?\})\.`)
)

// Jobs are the jobs messages started, in the order they started. messages
// are a Session's stored ones, unfiltered: the records of a job's end are
// for the model only.
func Jobs(messages []protocol.FactoryDroidMessage) []Job {
	var r JobReader
	return r.Read(messages)
}

// JobReader reads a Session's jobs incrementally as its messages change,
// verifying unchanged prefixes without allocation and processing only the
// changed or appended suffix.
type JobReader struct {
	seen       map[string]*jobMessage
	maybeEvict []string
	stamps     []jobStamp
	last       []*jobMessage
	// undos holds one record per message that changed job state, in message
	// order. Most messages carry no job, so an entry here is only made when
	// there is state to roll back.
	undos []jobUndoRec
	// preallocated marks the one-time buffer sizing from the first large read.
	preallocated bool

	uses  map[string]*jobStep
	byID  map[string]*Job
	order []string
	ends  map[string]jobEndRec
}

type jobUndoRec struct {
	msgIdx int32
	u      jobMsgUndo
}

// jobStamp fingerprints one message for JobReader. The first two blocks are
// compared inline; messages with more blocks keep their block refs on the
// jobMessage for the slow check.
type jobStamp struct {
	id        string
	createdAt float64
	data0     *byte
	data1     *byte
	type0     *byte
	type1     *byte
	len0      int32
	len1      int32
	typeLen0  int32
	typeLen1  int32
	nBlocks   int32
}

func makeJobStamp(m *protocol.FactoryDroidMessage) jobStamp {
	st := jobStamp{
		id:        m.ID,
		createdAt: m.CreatedAt,
		nBlocks:   int32(len(m.Content)),
	}
	if len(m.Content) >= 1 {
		b := &m.Content[0]
		st.data0 = unsafe.SliceData(b.Raw)
		st.len0 = int32(len(b.Raw))
		st.type0 = unsafe.StringData(b.Type)
		st.typeLen0 = int32(len(b.Type))
	}
	if len(m.Content) >= 2 {
		b := &m.Content[1]
		st.data1 = unsafe.SliceData(b.Raw)
		st.len1 = int32(len(b.Raw))
		st.type1 = unsafe.StringData(b.Type)
		st.typeLen1 = int32(len(b.Type))
	}
	return st
}

func jobStampMatchesFast(st *jobStamp, m *protocol.FactoryDroidMessage) bool {
	if !sameStrFast(m.ID, st.id) || m.CreatedAt != st.createdAt || int32(len(m.Content)) != st.nBlocks {
		return false
	}
	switch st.nBlocks {
	case 0:
		return true
	case 1:
		b0 := &m.Content[0]
		return unsafe.SliceData(b0.Raw) == st.data0 && int32(len(b0.Raw)) == st.len0 &&
			unsafe.StringData(b0.Type) == st.type0 && int32(len(b0.Type)) == st.typeLen0
	case 2:
		b0, b1 := &m.Content[0], &m.Content[1]
		return unsafe.SliceData(b0.Raw) == st.data0 && int32(len(b0.Raw)) == st.len0 &&
			unsafe.StringData(b0.Type) == st.type0 && int32(len(b0.Type)) == st.typeLen0 &&
			unsafe.SliceData(b1.Raw) == st.data1 && int32(len(b1.Raw)) == st.len1 &&
			unsafe.StringData(b1.Type) == st.type1 && int32(len(b1.Type)) == st.typeLen1
	default:
		return false
	}
}

// jobStampMatchesSlow covers messages with more than two blocks, whose block
// refs live on the jobMessage rather than in the stamp.
func (jr *JobReader) jobStampMatchesSlow(idx int, st *jobStamp, m *protocol.FactoryDroidMessage) bool {
	if m.ID != st.id || m.CreatedAt != st.createdAt || int32(len(m.Content)) != st.nBlocks || st.nBlocks <= 2 {
		return false
	}
	jm := jr.last[idx]
	return jm != nil && sameBlocks(jm.blocks, m.Content)
}

type jobEndRec struct {
	at         float64
	fromRecord bool
	script     bool
	exitCode   *int
	status     string
}

type jobUseUndo struct {
	id      string
	hadPrev bool
	prev    *jobStep
}

type jobEndUndo struct {
	id      string
	hadPrev bool
	prev    jobEndRec
}

type jobMsgUndo struct {
	ownsSeen  bool
	prevOrder int
	addedJobs []string
	useUndos  []jobUseUndo
	endUndos  []jobEndUndo
}

// jobMessage is what one message says about jobs, kept while its blocks
// stay the same.
type jobMessage struct {
	id        string
	createdAt float64
	refCount  int
	blocks    []rawRef
	// end is set for the record of a job's end: the job's id and how it ended.
	end *jobEnd
	// steps are its tool calls and the answers that start or end a job, in order.
	steps []jobStep
}

type jobEnd struct {
	id string
	// script: a Script's run ended, with status; else a command, with exitCode.
	script   bool
	exitCode *int
	status   string
}

// jobStep is a tool call or an answer about a job (started or run set).
// A tool call keeps its block JSON and only decodes the input when a job
// actually needs it: most calls in a long Session are neither Script nor
// background commands.
type jobStep struct {
	isUse     bool
	raw       json.RawMessage
	useID     string
	useName   string
	use       *protocol.ToolUse
	tools     *string
	asksBg    *bool
	toolUseID string
	started   *Job
	run       string
	status    string
}

func (s *jobStep) toolUse() *protocol.ToolUse {
	if s.use == nil && len(s.raw) > 0 {
		b := protocol.ContentBlock{Type: protocol.ContentBlockTypeToolUse, Raw: s.raw}
		if use, ok := decode[protocol.ToolUse](b); ok {
			use = sharedUse(b, use)
			s.use = &use
		}
	}
	return s.use
}

// asksBackground is whether the Script call s asked to start in the
// background.
func (s *jobStep) asksBackground() bool {
	if s.asksBg == nil {
		script := ""
		if use := s.toolUse(); use != nil {
			script, _ = decodeInput(use.Input)["script"].(string)
		}
		b := StartsInBackground(script)
		s.asksBg = &b
	}
	return *s.asksBg
}

var scriptDirective = regexp.MustCompile(`(?m)^\s*//\s*@script:\s*(\{.*\})\s*$`)

// StartsInBackground is whether a Script's program asks, in its
// `// @script:` directive, to start in the background: the call answers at
// once and the run goes on after the turn.
func StartsInBackground(script string) bool {
	m := scriptDirective.FindStringSubmatch(script)
	if m == nil {
		return false
	}
	var d struct {
		StartInBackground bool `json:"startInBackground"`
	}
	return json.Unmarshal([]byte(m[1]), &d) == nil && d.StartInBackground
}

// scriptTools is what the Script call s calls.
func (s *jobStep) scriptTools() string {
	if s.tools == nil {
		t := ""
		if use := s.toolUse(); use != nil {
			t = scriptTools(*use)
		}
		s.tools = &t
	}
	return *s.tools
}

// rawRef is a block as the Store holds it: the same bytes in the same place.
type rawRef struct {
	typ  string
	data *byte
	n    int
}

func refOf(b protocol.ContentBlock) rawRef {
	return rawRef{typ: b.Type, data: unsafe.SliceData(b.Raw), n: len(b.Raw)}
}

// sameBlocks reports whether content is what refs were made from. The Store
// replaces a block it changes, so the same bytes in the same place are the
// same block.
func sameBlocks(refs []rawRef, content []protocol.ContentBlock) bool {
	if len(refs) != len(content) {
		return false
	}
	for i, b := range content {
		if refs[i] != refOf(b) {
			return false
		}
	}
	return true
}

// blockRefsOf is the blocks of m.Content as rawRefs, for messages that keep
// a jobMessage.
func blockRefsOf(content []protocol.ContentBlock) []rawRef {
	refs := make([]rawRef, len(content))
	for i, b := range content {
		refs[i] = refOf(b)
	}
	return refs
}

// toolUseMeta reads a tool_use block's id and name without decoding its
// input, which for a Script call holds the whole program.
func toolUseMeta(raw []byte) (id, name string, ok bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return "", "", false
	}
	var meta struct {
		Type  string          `json:"type"`
		ID    string          `json:"id"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	}
	if json.Unmarshal(trimmed, &meta) != nil {
		return "", "", false
	}
	if in := bytes.TrimSpace(meta.Input); len(in) > 0 && in[0] != '{' && !bytes.Equal(in, []byte("null")) {
		return "", "", false
	}
	return meta.ID, meta.Name, true
}

// readJobMessage reads what m says about jobs. Messages with nothing to say
// and at most two blocks return nil: their stamp already holds everything
// the prefix check needs, so no per-message allocation is made.
func readJobMessage(m *protocol.FactoryDroidMessage) *jobMessage {
	switch {
	case strings.HasPrefix(m.ID, executeCompletion):
		end := &jobEnd{id: strings.TrimPrefix(m.ID, executeCompletion)}
		if c := exitCode.FindStringSubmatch(messageText(*m)); c != nil {
			n, _ := strconv.Atoi(c[1])
			end.exitCode = &n
		}
		return &jobMessage{id: m.ID, createdAt: m.CreatedAt, blocks: blockRefsOf(m.Content), end: end}
	case strings.HasPrefix(m.ID, scriptCompletion):
		// script-completion:<session>:<run>:<tool use>
		runID := idPart(m.ID[len(scriptCompletion):], 1)
		if runID == "" {
			runID = m.ID[strings.LastIndexByte(m.ID, ':')+1:]
		}
		end := &jobEnd{id: runID, script: true, status: terminalStatus(messageText(*m))}
		return &jobMessage{id: m.ID, createdAt: m.CreatedAt, blocks: blockRefsOf(m.Content), end: end}
	}
	var steps []jobStep
	for _, b := range m.Content {
		switch b.Type {
		case protocol.ContentBlockTypeToolUse:
			if !bytes.Contains(b.Raw, []byte(`"command"`)) &&
				!bytes.Contains(b.Raw, []byte(`"summary"`)) &&
				!bytes.Contains(b.Raw, []byte(ScriptTool)) &&
				!bytes.Contains(b.Raw, []byte(WaitForScriptTool)) &&
				!bytes.Contains(b.Raw, []byte(WaitForTool)) {
				continue
			}
			if id, name, ok := toolUseMeta(b.Raw); ok {
				steps = append(steps, jobStep{isUse: true, raw: b.Raw, useID: id, useName: name})
			}
		case protocol.ContentBlockTypeToolResult:
			hasToolCall := bytes.Contains(b.Raw, toolCallIDBytes)
			hasStarted := false
			if !hasToolCall {
				hasStarted = bytes.Contains(b.Raw, backgroundStartedBytes)
				if !hasStarted {
					continue
				}
			}
			r, ok := decodeToolResult(b.Raw)
			if !ok {
				continue
			}
			if len(b.Raw) >= 64*1024 && resultLead(r.Content) == '[' && !fastResultMayHaveMarker(r.Content) {
				continue
			}
			texts := resultTextParts(&r)
			text := strings.Join(texts, "\n")
			if j := startedJobFromText(&r, strings.TrimSpace(text), protocol.ToolUse{}, m.CreatedAt); j != nil &&
				(hasStarted || bytes.Contains(b.Raw, backgroundStartedBytes)) {
				steps = append(steps, jobStep{toolUseID: r.ToolUseID, started: j})
				continue
			}
			if run, status := runAnswerFromTexts(texts); run != "" {
				steps = append(steps, jobStep{toolUseID: r.ToolUseID, run: run, status: status})
			}
		}
	}
	if len(steps) == 0 && len(m.Content) <= 2 {
		return nil
	}
	return &jobMessage{id: m.ID, createdAt: m.CreatedAt, blocks: blockRefsOf(m.Content), steps: steps}
}

func (jr *JobReader) ensureInit() {
	if jr.seen != nil {
		return
	}
	jr.seen = map[string]*jobMessage{}
	jr.uses = map[string]*jobStep{}
	jr.byID = map[string]*Job{}
	jr.ends = map[string]jobEndRec{}
}

func (jr *JobReader) popJobMessage() {
	last := len(jr.last) - 1
	jm := jr.last[last]

	if n := len(jr.undos); n > 0 && int(jr.undos[n-1].msgIdx) == last {
		u := jr.undos[n-1].u
		jr.undos[n-1] = jobUndoRec{}
		jr.undos = jr.undos[:n-1]

		for k := len(u.endUndos) - 1; k >= 0; k-- {
			eu := u.endUndos[k]
			if eu.hadPrev {
				jr.ends[eu.id] = eu.prev
			} else {
				delete(jr.ends, eu.id)
			}
		}
		for _, id := range u.addedJobs {
			delete(jr.byID, id)
		}
		if u.prevOrder < len(jr.order) {
			clear(jr.order[u.prevOrder:])
			jr.order = jr.order[:u.prevOrder]
		}
		for k := len(u.useUndos) - 1; k >= 0; k-- {
			uu := u.useUndos[k]
			if uu.hadPrev {
				jr.uses[uu.id] = uu.prev
			} else {
				delete(jr.uses, uu.id)
			}
		}
		if u.ownsSeen && jm != nil && jm.id != "" {
			if s := jr.seen[jm.id]; s != nil {
				s.refCount--
				if s.refCount <= 0 {
					s.refCount = 0
					jr.maybeEvict = append(jr.maybeEvict, jm.id)
				}
			}
		}
	}

	jr.stamps[last] = jobStamp{}
	jr.last[last] = nil
	jr.stamps = jr.stamps[:last]
	jr.last = jr.last[:last]
}

// Read is Jobs(messages), verifying unchanged prefixes without allocation and
// processing only the messages that changed or were appended since the last Read.
func (jr *JobReader) Read(messages []protocol.FactoryDroidMessage) []Job {
	return jr.ReadFrom(messages, 0)
}

// ReadFrom is Read when the caller has already verified that messages[:knownPrefix]
// is unchanged since the previous ReadFrom/Read call on the same snapshot.
func (jr *JobReader) ReadFrom(messages []protocol.FactoryDroidMessage, knownPrefix int) []Job {
	if len(messages) == 0 {
		clear(jr.seen)
		clear(jr.maybeEvict)
		jr.maybeEvict = jr.maybeEvict[:0]
		clear(jr.stamps)
		jr.stamps = jr.stamps[:0]
		clear(jr.last)
		jr.last = jr.last[:0]
		clear(jr.undos)
		jr.undos = jr.undos[:0]
		clear(jr.uses)
		clear(jr.byID)
		clear(jr.order)
		jr.order = jr.order[:0]
		clear(jr.ends)
		return []Job{}
	}
	jr.ensureInit()
	if !jr.preallocated && len(messages) > 16 {
		jr.preallocated = true
		if len(jr.seen) == 0 {
			jr.seen = make(map[string]*jobMessage, len(messages)/4)
		}
		if jr.undos == nil {
			jr.undos = make([]jobUndoRec, 0, len(messages)/4)
		}
	}
	headroom := max(64, len(messages)/16)
	if cap(jr.stamps) < len(messages) {
		grown := make([]jobStamp, len(jr.stamps), max(len(messages)+headroom, cap(jr.stamps)*2))
		copy(grown, jr.stamps)
		jr.stamps = grown
	}
	if cap(jr.last) < len(messages) {
		grown := make([]*jobMessage, len(jr.last), max(len(messages)+headroom, cap(jr.last)*2))
		copy(grown, jr.last)
		jr.last = grown
	}

	// Find unchanged prefix without copying FactoryDroidMessage values.
	n := min(len(messages), len(jr.stamps))
	p := 0
	if knownPrefix > 0 && knownPrefix <= n {
		p = knownPrefix
	}
	for p < n {
		m := &messages[p]
		st := &jr.stamps[p]
		if !jobStampMatchesFast(st, m) && !jr.jobStampMatchesSlow(p, st, m) {
			break
		}
		p++
	}

	// Roll back changed/truncated suffix.
	for len(jr.last) > p {
		jr.popJobMessage()
	}

	// Process only dirty/appended suffix messages[p:].
	for i := p; i < len(messages); i++ {
		m := &messages[i]
		var jm *jobMessage
		ownsSeen := false
		if m.ID != "" {
			if s := jr.seen[m.ID]; s != nil && s.refCount == 0 && s.createdAt == m.CreatedAt && sameBlocks(s.blocks, m.Content) {
				jm = s
				s.refCount = 1
				ownsSeen = true
			} else if s == nil || s.refCount == 0 {
				jm = readJobMessage(m)
				if jm != nil && (jm.end != nil || len(jm.steps) > 0) {
					jm.refCount = 1
					jr.seen[m.ID] = jm
					ownsSeen = true
				}
			} else {
				// Duplicate m.ID in this message list: read anew without touching seen.
				jm = readJobMessage(m)
			}
		} else {
			jm = readJobMessage(m)
		}

		if jm != nil && (jm.end != nil || len(jm.steps) > 0) {
			u := jobMsgUndo{ownsSeen: ownsSeen, prevOrder: len(jr.order)}
			at := m.CreatedAt
			if e := jm.end; e != nil {
				prevEnd, hadPrev := jr.ends[e.id]
				u.endUndos = append(u.endUndos, jobEndUndo{id: e.id, hadPrev: hadPrev, prev: prevEnd})
				jr.ends[e.id] = jobEndRec{
					at:         at,
					fromRecord: true,
					script:     e.script,
					exitCode:   e.exitCode,
					status:     e.status,
				}
			} else {
				for k := range jm.steps {
					s := &jm.steps[k]
					switch {
					case s.isUse:
						prevUse, hadPrev := jr.uses[s.useID]
						u.useUndos = append(u.useUndos, jobUseUndo{id: s.useID, hadPrev: hadPrev, prev: prevUse})
						jr.uses[s.useID] = s
					case s.started != nil:
						if jr.byID[s.started.ID] == nil {
							j := *s.started
							if use := jr.uses[s.toolUseID]; use != nil {
								if tu := use.toolUse(); tu != nil {
									j.withUse(*tu)
								}
							}
							jr.byID[j.ID] = &j
							jr.order = append(jr.order, j.ID)
							u.addedJobs = append(u.addedJobs, j.ID)
						}
					default:
						use := jr.uses[s.toolUseID]
						name := ""
						if use != nil {
							name = use.useName
						}
						switch {
						case s.status == "running" && name == ScriptTool && jr.byID[s.run] == nil:
							jr.byID[s.run] = &Job{
								ID:         s.run,
								Script:     true,
								Background: use.asksBackground(),
								Summary:    use.scriptTools(),
								StartedAt:  at,
							}
							jr.order = append(jr.order, s.run)
							u.addedJobs = append(u.addedJobs, s.run)
						case s.status != "running" && s.status != "stalled" && IsWaitTool(name):
							prevEnd, hadPrev := jr.ends[s.run]
							u.endUndos = append(u.endUndos, jobEndUndo{id: s.run, hadPrev: hadPrev, prev: prevEnd})
							jr.ends[s.run] = jobEndRec{at: at, status: s.status}
						}
					}
				}
			}
			jr.undos = append(jr.undos, jobUndoRec{msgIdx: int32(i), u: u})
		}

		jr.stamps = append(jr.stamps, makeJobStamp(m))
		jr.last = append(jr.last, jm)
	}

	// Evict any dropped IDs from jr.seen.
	for _, id := range jr.maybeEvict {
		if s := jr.seen[id]; s != nil && s.refCount == 0 {
			delete(jr.seen, id)
		}
	}
	clear(jr.maybeEvict)
	jr.maybeEvict = jr.maybeEvict[:0]

	if len(jr.order) == 0 {
		return []Job{}
	}
	out := make([]Job, 0, len(jr.order))
	for _, id := range jr.order {
		j := *jr.byID[id]
		if end, ok := jr.ends[id]; ok {
			if end.fromRecord {
				j.Done, j.EndedAt = true, end.at
				if end.exitCode != nil {
					j.ExitCode = end.exitCode
				}
				if end.script && end.status != "" {
					j.Status = end.status
				}
			} else {
				j.Done, j.EndedAt, j.Status = true, end.at, end.status
			}
		}
		out = append(out, j)
	}
	return out
}

// StartedBackground reports that a call's answer says it started a command
// in the background, which runs on after the turn that started it.
func StartedBackground(c *ToolCall) bool {
	if c == nil || c.Result == nil || c.Result.IsError != nil && *c.Result.IsError {
		return false
	}
	return startedPID.MatchString(strings.TrimSpace(ResultText(c.Result)))
}

// startedJob is the job an Execute's answer says it started in the
// background: `Background process started (PID: 97178)`, then the command
// and the file its output goes to, a line each.
func startedJob(r *protocol.ToolResult, use protocol.ToolUse, at float64) *Job {
	return startedJobFromText(r, strings.TrimSpace(ResultText(r)), use, at)
}

func startedJobFromText(r *protocol.ToolResult, text string, use protocol.ToolUse, at float64) *Job {
	m := startedPID.FindStringSubmatch(text)
	if m == nil {
		return nil
	}
	j := &Job{ID: r.ToolUseID, StartedAt: at}
	j.PID, _ = strconv.Atoi(m[1])
	for _, line := range strings.Split(text, "\n") {
		if v, ok := strings.CutPrefix(line, "Command: "); ok && j.Command == "" {
			j.Command = v
		} else if v, ok := strings.CutPrefix(line, "Output: "); ok && j.OutputFile == "" {
			j.OutputFile = v
		}
	}
	j.withUse(use)
	return j
}

// withUse takes the job's summary and command from the call that started it.
func (j *Job) withUse(use protocol.ToolUse) {
	input := decodeInput(use.Input)
	if s, _ := input["summary"].(string); strings.TrimSpace(s) != "" {
		j.Summary = firstLine(s, 120)
	} else {
		j.Summary = firstLine(j.Command, 120)
	}
	if c, _ := input["command"].(string); c != "" {
		j.Command = c
	}
}

// runAnswer is the run a Script or wait answer is about and the status it
// gave, from its closing JSON.
func runAnswer(r *protocol.ToolResult) (run, status string) {
	return runAnswerFromTexts(textParts(r))
}

func runAnswerFromTexts(parts []string) (run, status string) {
	if len(parts) == 0 {
		return "", ""
	}
	return runStatus(parts[len(parts)-1])
}

func runStatus(text string) (run, status string) {
	t := strings.TrimSpace(text)
	if !strings.HasPrefix(t, "{") {
		return "", ""
	}
	var e struct {
		ToolCallID string `json:"toolCallId"`
		Status     string `json:"status"`
	}
	if json.Unmarshal([]byte(t), &e) != nil || !scriptStatuses[e.Status] {
		return "", ""
	}
	return e.ToolCallID, e.Status
}

func terminalStatus(text string) string {
	m := terminalLine.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	_, status := runStatus(m[1])
	return status
}

func scriptTools(use protocol.ToolUse) string {
	script, _ := decodeInput(use.Input)["script"].(string)
	return strings.Join(ScriptToolNames(script), " · ")
}

func messageText(m protocol.FactoryDroidMessage) string {
	var texts []string
	for _, b := range m.Content {
		if b.Type == protocol.ContentBlockTypeText {
			if t, ok := decode[protocol.TextBlock](b); ok {
				texts = append(texts, t.Text)
			}
		}
	}
	return strings.Join(texts, "\n")
}

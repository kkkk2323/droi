package transcript

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"runtime"
	"slices"
	"testing"
	"weak"

	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"
)

// referenceBuild is Build as it was before Builder kept anything between
// builds: every block decoded and every entry made anew.
func referenceBuild(messages []protocol.FactoryDroidMessage) []*Entry {
	decoded := func(m protocol.FactoryDroidMessage) []*decodedBlock {
		out := make([]*decodedBlock, len(m.Content))
		for i, b := range m.Content {
			out[i] = decodeBlock(b, fmt.Sprintf("%s:%d", m.ID, i))
		}
		return out
	}
	results := map[string]*protocol.ToolResult{}
	resultAt := map[string]int{}
	resultTime := map[string]float64{}
	for i, m := range messages {
		if m.Role != protocol.MessageRoleTool {
			continue
		}
		for _, d := range decoded(m) {
			if d.typ == protocol.ContentBlockTypeToolResult && d.ok {
				results[d.result.ToolUseID] = d.result
				resultAt[d.result.ToolUseID] = i
				resultTime[d.result.ToolUseID] = m.CreatedAt
			}
		}
	}
	records, resolved := queuedRecords(messages)
	watching := map[string]*ToolCall{}
	scriptRuns := map[string]bool{}
	knownScriptRun := func(id string) bool { return scriptRuns[id] }
	var entries []*Entry
	spoke := false
	for i, m := range messages {
		if isReceipt(m) {
			continue
		}
		if recs := records[m.ID]; recs != nil {
			if n := len(entries); n > 0 && isRecordEntry(entries[n-1]) {
				prev := entries[n-1]
				prev.Blocks[0].Records = append(prev.Blocks[0].Records, recs...)
				prev.CreatedAt = m.CreatedAt
				continue
			}
			entries = append(entries, &Entry{ID: m.ID, User: true, CreatedAt: m.CreatedAt,
				Blocks: []Block{{Kind: QueuedAnswers, ID: m.ID + ":0", Records: recs}}})
			continue
		}
		role := m.Role
		notice := m.Visibility == protocol.MessageVisibilityUserOnly && (role == protocol.MessageRoleSystem || role == protocol.MessageRoleUser)
		if notice {
			role = protocol.MessageRoleAssistant
		}
		if role != protocol.MessageRoleUser && role != protocol.MessageRoleAssistant {
			continue
		}
		if m.IsUserVisible != nil && !*m.IsUserVisible {
			continue
		}
		var blocks []Block
		var bg, owners []*ToolCall
		for _, d := range decoded(m) {
			if !d.ok {
				continue
			}
			switch d.typ {
			case protocol.ContentBlockTypeText:
				blocks = append(blocks, Block{Kind: Text, ID: d.id, Text: d.text, Streaming: d.streaming, Notice: notice, CreatedAt: m.CreatedAt})
			case protocol.ContentBlockTypeImage:
				blocks = append(blocks, Block{Kind: Picture, ID: d.id, Image: d.image, CreatedAt: m.CreatedAt})
			case protocol.ContentBlockTypeThinking:
				blocks = append(blocks, Block{Kind: Thinking, ID: d.id, Text: d.text, DurationMs: d.durationMs, Streaming: d.streaming, CreatedAt: m.CreatedAt})
			case protocol.ContentBlockTypeToolUse:
				use := d.use
				call := &ToolCall{Use: use, Input: d.input, RawInput: d.rawInput, Keys: d.keys, Result: results[use.ID], StartedAt: m.CreatedAt}
				if call.Result != nil {
					call.EndedAt = resultTime[use.ID]
				}
				call.Queued = queuedStateOf(call, resolved)
				if use.ScriptExecution == nil && use.Name == ScriptTool {
					scriptRuns[use.ID] = true
				}
				if use.ScriptExecution != nil {
					if owner := watching[use.ScriptExecution.OuterToolUseID]; owner != nil {
						if at, ok := resultAt[owner.Use.ID]; spoke && ok && at < i {
							bg, owners = append(bg, call), append(owners, owner)
							continue
						}
						owner.Nested = append(owner.Nested, call)
						if call.EndedAt > owner.EndedAt {
							owner.EndedAt = call.EndedAt
						}
						continue
					}
				}
				if run, nested := ScriptWatchOf(use, call.Input, knownScriptRun); run != "" {
					call.Lifecycle = true
					call.WaitNested = nested
					watching[run] = call
				}
				if use.Name == TaskTool {
					blocks = append(blocks, Block{Kind: Subagent, ID: d.id, Call: call, CreatedAt: m.CreatedAt})
					continue
				}
				if use.Name == SpecTool {
					blocks = append(blocks, Block{Kind: Spec, ID: d.id, Call: call, CreatedAt: m.CreatedAt})
					continue
				}
				if n := len(blocks); n > 0 && blocks[n-1].Kind == Tools {
					blocks[n-1].Calls = append(blocks[n-1].Calls, call)
				} else {
					blocks = append(blocks, Block{Kind: Tools, ID: d.id, Calls: []*ToolCall{call}, CreatedAt: m.CreatedAt})
				}
			}
		}
		if len(bg) > 0 {
			if len(blocks) == 0 {
				if n := len(entries); n > 0 && IsWake(entries[n-1]) {
					entries[n-1].Blocks[0].Calls = append(entries[n-1].Blocks[0].Calls, bg...)
					entries[n-1].CreatedAt = m.CreatedAt
				} else {
					id := "wake:" + bg[0].Use.ID
					entries = append(entries, &Entry{ID: id, User: true, CreatedAt: m.CreatedAt, Blocks: []Block{{Kind: Wake, ID: id, Calls: bg}}})
				}
				continue
			}
			for k, c := range bg {
				owners[k].Nested = append(owners[k].Nested, c)
				if c.EndedAt > owners[k].EndedAt {
					owners[k].EndedAt = c.EndedAt
				}
			}
		}
		if len(blocks) == 0 {
			continue
		}
		isError := m.IsError != nil && *m.IsError
		user := role == protocol.MessageRoleUser
		spoke = user || blocks[len(blocks)-1].Kind == Text
		if n := len(entries); !user && n > 0 && !entries[n-1].User {
			prev := entries[n-1]
			for _, b := range blocks {
				if k := len(prev.Blocks); b.Kind == Tools && k > 0 && prev.Blocks[k-1].Kind == Tools {
					prev.Blocks[k-1].Calls = append(prev.Blocks[k-1].Calls, b.Calls...)
				} else {
					prev.Blocks = append(prev.Blocks, b)
				}
			}
			if !notice {
				prev.CreatedAt = m.CreatedAt
			}
			prev.IsError = prev.IsError || isError
			continue
		}
		entries = append(entries, &Entry{ID: m.ID, User: user, Blocks: blocks, CreatedAt: m.CreatedAt, IsError: isError})
	}
	return entries
}

// randomSession makes and changes a Session's messages as a working agent,
// the Daemon and the user do.
type randomSession struct {
	r       *rand.Rand
	all     []protocol.FactoryDroidMessage
	lo      int
	n       int
	uses    []string
	scripts []string
	asks    []string
}

func (s *randomSession) message(role string, content []map[string]any, edit ...func(*protocol.FactoryDroidMessage)) protocol.FactoryDroidMessage {
	s.n++
	m := protocol.FactoryDroidMessage{ID: fmt.Sprintf("m%d", s.n), Role: protocol.MessageRole(role), CreatedAt: float64(s.n), UpdatedAt: float64(s.n)}
	raw, _ := json.Marshal(content)
	if err := json.Unmarshal(raw, &m.Content); err != nil {
		panic(err)
	}
	for _, f := range edit {
		f(&m)
	}
	return m
}

func (s *randomSession) pick(ids []string) string {
	if len(ids) == 0 {
		return "none"
	}
	return ids[s.r.IntN(len(ids))]
}

func (s *randomSession) toolUse() map[string]any {
	s.n++
	id := fmt.Sprintf("u%d", s.n)
	use := map[string]any{"type": "tool_use", "id": id}
	switch s.r.IntN(9) {
	case 0:
		use["name"], use["input"] = AskUserTool, map[string]any{"blocking": false, "context": "pick one"}
		s.asks = append(s.asks, id)
	case 1:
		use["name"], use["input"] = TaskTool, map[string]any{"subagent_type": "worker"}
	case 2:
		use["name"], use["input"] = SpecTool, map[string]any{"plan": "the plan"}
	case 3:
		use["name"], use["input"] = ScriptTool, map[string]any{"script": "x"}
		s.scripts = append(s.scripts, id)
	case 4:
		use["name"], use["input"] = WaitForScriptTool, map[string]any{"toolCallId": s.pick(s.scripts)}
	case 5:
		run := s.pick(s.scripts)
		use["name"], use["input"] = "Read", map[string]any{"file_path": "/n"}
		use["scriptExecution"] = map[string]any{"runId": run, "outerToolUseId": run}
	default:
		use["name"], use["input"] = "Read", map[string]any{"file_path": fmt.Sprintf("/f%d", s.r.IntN(3))}
	}
	s.uses = append(s.uses, id)
	return use
}

func (s *randomSession) random() protocol.FactoryDroidMessage {
	text := func(t string) map[string]any { return map[string]any{"type": "text", "text": t} }
	switch s.r.IntN(14) {
	case 0, 1:
		return s.message("user", []map[string]any{text(fmt.Sprintf("prompt %d", s.r.IntN(4)))})
	case 2:
		return s.message("user", []map[string]any{text("look"), {"type": "image", "source": map[string]any{"type": "base64", "mediaType": "image/png", "data": "AAAA"}}})
	case 3:
		t := text(fmt.Sprintf("reply %d", s.r.IntN(4)))
		if s.r.IntN(2) == 0 {
			t["isStreaming"] = true
		}
		return s.message("assistant", []map[string]any{t})
	case 4, 5, 6:
		var content []map[string]any
		if s.r.IntN(2) == 0 {
			content = append(content, map[string]any{"type": "thinking", "thinking": "hm", "signature": "", "durationMs": s.r.IntN(3)})
		}
		for range 1 + s.r.IntN(3) {
			content = append(content, s.toolUse())
		}
		return s.message("assistant", content)
	case 7, 8:
		return s.message("tool", []map[string]any{{"type": "tool_result", "toolUseId": s.pick(s.uses), "content": fmt.Sprintf("out %d", s.r.IntN(3))}})
	case 9:
		call := s.pick(s.asks)
		heads := []string{"Answered", "Dismissed", "Withdrawn", "Superseded"}
		head := heads[s.r.IntN(len(heads))]
		rec := head + " queued questions (AskUser call " + call + "):"
		switch head {
		case "Answered":
			rec += "\nQ: \"Which?\"\nA: \"this\""
		case "Dismissed", "Withdrawn":
			rec += "\nQ: \"Which?\""
		}
		id := "ask-user-answer:" + call
		if s.r.IntN(2) == 0 {
			id = "ask-user-receipt:" + call
		}
		return s.message("user", []map[string]any{text(rec)}, func(m *protocol.FactoryDroidMessage) { m.ID = id })
	case 10:
		return s.message("system", []map[string]any{text("usage limit")}, func(m *protocol.FactoryDroidMessage) { m.Visibility = protocol.MessageVisibilityUserOnly })
	case 11:
		no := false
		return s.message("user", []map[string]any{text("hidden")}, func(m *protocol.FactoryDroidMessage) { m.IsUserVisible = &no })
	case 12:
		yes := true
		return s.message("assistant", []map[string]any{text("failed")}, func(m *protocol.FactoryDroidMessage) { m.IsError = &yes })
	default:
		return s.message("user", nil)
	}
}

// step changes the messages once and returns those loaded.
func (s *randomSession) step() []protocol.FactoryDroidMessage {
	switch k := s.r.IntN(20); {
	case k < 8 || len(s.all) == 0:
		s.all = append(s.all, s.random())
	case k < 11:
		// The last message streams on, or is the same again.
		last := &s.all[len(s.all)-1]
		if s.r.IntN(3) > 0 {
			fresh := s.random()
			fresh.ID = last.ID
			*last = fresh
		}
	case k < 13:
		// An older page comes, or the older messages are let go of.
		if s.lo > 0 && s.r.IntN(2) == 0 {
			s.lo = max(0, s.lo-1-s.r.IntN(6))
		} else {
			s.lo = min(len(s.all), s.lo+1+s.r.IntN(4))
		}
	case k < 15:
		i := s.lo + s.r.IntN(max(1, len(s.all)-s.lo))
		if i < len(s.all) {
			fresh := s.random()
			fresh.ID = s.all[i].ID
			s.all[i] = fresh
		}
	case k < 16:
		if i := s.lo + s.r.IntN(max(1, len(s.all)-s.lo)); i < len(s.all) {
			s.all = slices.Delete(s.all, i, i+1)
		}
	case k < 17:
		// A message whose id another has.
		m := s.random()
		m.ID = s.all[s.r.IntN(len(s.all))].ID
		s.all = append(s.all, m)
	default:
		// Nothing changed.
	}
	s.lo = min(s.lo, len(s.all))
	return slices.Clone(s.all[s.lo:])
}

// A Builder, build after build as a Session changes, makes what Build made
// before it kept anything; keeps each entry that came out the same; and
// leaves what it returned before as it was.
func TestABuilderMatchesAFreshBuildAsASessionChanges(t *testing.T) {
	t.Parallel()
	wakes := 0
	defer func() {
		if !t.Failed() && wakes == 0 {
			t.Error("no build had a background Script's calls in a wake")
		}
	}()
	for seed := range uint64(40) {
		s := &randomSession{r: rand.New(rand.NewPCG(seed, 7))}
		var b Builder
		var prevGot, prevWant []*Entry
		for step := range 300 {
			msgs := s.step()
			got, want := b.Build(msgs), referenceBuild(msgs)
			for _, e := range got {
				if IsWake(e) {
					wakes++
				}
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("seed %d step %d: got %#v\nwant %#v", seed, step, got, want)
			}
			if !reflect.DeepEqual(prevGot, prevWant) {
				t.Fatalf("seed %d step %d: the build before changed", seed, step)
			}
			ids := map[string]int{}
			for _, e := range prevGot {
				ids[e.ID]++
			}
			for i, e := range got {
				for _, old := range prevGot {
					if old.ID == e.ID && ids[e.ID] == 1 && old != e && reflect.DeepEqual(old, e) {
						t.Fatalf("seed %d step %d: entry %d (%s) came out the same but is new", seed, step, i, e.ID)
					}
				}
			}
			prevGot, prevWant = got, referenceBuild(msgs)
		}
	}
}

// Building again when the agent adds a tool call to a long Session makes
// only the entry that changed.
func TestABuilderMakesOnlyTheEntryThatChanged(t *testing.T) {
	s := &randomSession{r: rand.New(rand.NewPCG(1, 2))}
	for len(s.all) < 4000 {
		s.all = append(s.all, s.random())
	}
	var b Builder
	b.Build(s.all)
	allocated := func(fn func()) uint64 {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		fn()
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}
	first := allocated(func() { referenceBuild(s.all) })
	use := s.toolUse()
	s.all = append(s.all, s.message("assistant", []map[string]any{use}))
	again := allocated(func() { b.Build(s.all) })
	t.Logf("a fresh build allocates %d KB, building again %d KB", first>>10, again>>10)
	if again*8 > first {
		t.Fatalf("building again allocated %d KB, a fresh build %d KB", again>>10, first>>10)
	}
}

func firstEntryDiff(prev, next []*Entry) (dirtyFrom int, changed bool) {
	n := min(len(prev), len(next))
	for i := range n {
		if prev[i] != next[i] {
			return i, true
		}
	}
	if len(prev) != len(next) {
		return n, true
	}
	return len(next), false
}

// TestIncrementalWithNoticesAndReadersEquivalence exercises Builder (via
// BuildWithNoticesDelta), NoticeReader, and JobReader together across
// randomized append, streaming-chunk, tool-result, background-script,
// AskUser-queued, notice, edit, prepend, trim, and reset sequences, asserting
// byte-for-byte equivalence against fresh full builds plus exact DirtyFrom and
// immutability of prior outputs.
func TestIncrementalWithNoticesAndReadersEquivalence(t *testing.T) {
	t.Parallel()
	noticeHits := 0
	jobHits := 0
	defer func() {
		if !t.Failed() {
			if noticeHits == 0 {
				t.Error("no randomized build exercised notices")
			}
			if jobHits == 0 {
				t.Error("no randomized build exercised background jobs")
			}
		}
	}()

	for seed := range uint64(30) {
		r := rand.New(rand.NewPCG(seed+100, 99))
		var raw []protocol.FactoryDroidMessage
		lo := 0
		seq := 0
		var uses, scripts, execs, asks []string

		pick := func(ids []string) string {
			if len(ids) == 0 {
				return "none"
			}
			return ids[r.IntN(len(ids))]
		}
		mkMsg := func(id string, role protocol.MessageRole, content []map[string]any, edit ...func(*protocol.FactoryDroidMessage)) protocol.FactoryDroidMessage {
			seq++
			if id == "" {
				id = fmt.Sprintf("m%d", seq)
			}
			m := protocol.FactoryDroidMessage{ID: id, Role: role, CreatedAt: float64(seq * 10), UpdatedAt: float64(seq * 10)}
			b, _ := json.Marshal(content)
			if err := json.Unmarshal(b, &m.Content); err != nil {
				panic(err)
			}
			for _, fn := range edit {
				fn(&m)
			}
			return m
		}
		randRaw := func() protocol.FactoryDroidMessage {
			text := func(s string) map[string]any { return map[string]any{"type": "text", "text": s} }
			switch r.IntN(18) {
			case 0, 1:
				return mkMsg("", protocol.MessageRoleUser, []map[string]any{text(fmt.Sprintf("prompt %d", r.IntN(5)))})
			case 2:
				tBlk := text(fmt.Sprintf("<thinking>step %d</thinking>\nreply %d", r.IntN(3), r.IntN(5)))
				if r.IntN(2) == 0 {
					tBlk["isStreaming"] = true
				}
				return mkMsg("", protocol.MessageRoleAssistant, []map[string]any{tBlk})
			case 3, 4:
				seq++
				uid := fmt.Sprintf("u%d", seq)
				uses = append(uses, uid)
				return mkMsg("", protocol.MessageRoleAssistant, []map[string]any{
					{"type": "thinking", "thinking": "plan", "signature": "s"},
					{"type": "tool_use", "id": uid, "name": "Read", "input": map[string]any{"file_path": fmt.Sprintf("/f%d.go", r.IntN(4))}},
				})
			case 5:
				seq++
				sid := fmt.Sprintf("sc%d", seq)
				scripts = append(scripts, sid)
				uses = append(uses, sid)
				return mkMsg("", protocol.MessageRoleAssistant, []map[string]any{
					{"type": "tool_use", "id": sid, "name": ScriptTool, "input": map[string]any{
						"script": "// @script: {\"startInBackground\": true}\nawait tools.Read({}); notify('hi')",
					}},
				})
			case 6:
				seq++
				eid := fmt.Sprintf("ex%d", seq)
				execs = append(execs, eid)
				uses = append(uses, eid)
				return mkMsg("", protocol.MessageRoleAssistant, []map[string]any{
					{"type": "tool_use", "id": eid, "name": "Execute", "input": map[string]any{
						"summary": "Build app", "command": "make all", "fireAndForget": true,
					}},
				})
			case 7:
				seq++
				wid := fmt.Sprintf("w%d", seq)
				uses = append(uses, wid)
				return mkMsg("", protocol.MessageRoleAssistant, []map[string]any{
					{"type": "tool_use", "id": wid, "name": WaitForScriptTool, "input": map[string]any{"toolCallId": pick(scripts)}},
				})
			case 8:
				seq++
				nid := fmt.Sprintf("n%d", seq)
				run := pick(scripts)
				uses = append(uses, nid)
				return mkMsg("repl-tool-call:"+nid, protocol.MessageRoleAssistant, []map[string]any{
					{"type": "tool_use", "id": nid, "name": "Read", "input": map[string]any{"file_path": "/bg"}, "scriptExecution": map[string]any{"runId": run, "outerToolUseId": run}},
				}, func(m *protocol.FactoryDroidMessage) { m.Visibility = protocol.MessageVisibilityUserOnly })
			case 9:
				seq++
				aid := fmt.Sprintf("ask%d", seq)
				asks = append(asks, aid)
				uses = append(uses, aid)
				return mkMsg("", protocol.MessageRoleAssistant, []map[string]any{
					{"type": "tool_use", "id": aid, "name": AskUserTool, "input": map[string]any{"blocking": false, "context": "choose"}},
				})
			case 10, 11:
				target := pick(uses)
				var content any = fmt.Sprintf("ok %d", r.IntN(3))
				if slices.Contains(scripts, target) && r.IntN(2) == 0 {
					content = []map[string]any{
						{"type": "text", "text": "[Script running]"},
						{"type": "text", "text": fmt.Sprintf(`{"toolCallId":%q,"status":"running"}`, target)},
					}
				} else if slices.Contains(execs, target) && r.IntN(2) == 0 {
					content = "Background process started (PID: 42)\nCommand: make all\nOutput: /tmp/bg.out\nStatus: Running"
				} else if slices.Contains(asks, target) && r.IntN(2) == 0 && len(asks) > 1 {
					content = fmt.Sprintf("Not queued again: these questions are already pending as AskUser call %s. The user's answers will arrive later as a user message naming this AskUser call; keep working.", pick(asks))
				}
				return mkMsg("", protocol.MessageRoleUser, []map[string]any{
					{"type": "tool_result", "toolUseId": target, "content": content},
				})
			case 12:
				call := pick(asks)
				heads := []string{"Answered", "Dismissed", "Withdrawn", "Superseded"}
				head := heads[r.IntN(len(heads))]
				rec := head + " queued questions (AskUser call " + call + "):"
				switch head {
				case "Answered":
					rec += "\nQ: \"Why?\"\nA: \"yes\""
				case "Dismissed", "Withdrawn":
					rec += "\nQ: \"Why?\""
				}
				prefix := askUserAnswerPrefix
				if r.IntN(2) == 0 {
					prefix = askUserReceiptPrefix
				}
				return mkMsg(prefix+call, protocol.MessageRoleUser, []map[string]any{text(rec)})
			case 13:
				run := pick(scripts)
				seq++
				return mkMsg(fmt.Sprintf("script:notify:s:%s:u%d", run, seq), protocol.MessageRoleUser, []map[string]any{
					text(fmt.Sprintf("Script notification:\nupdate %d", seq)),
				}, func(m *protocol.FactoryDroidMessage) { m.Visibility = protocol.MessageVisibilityLLMOnly })
			case 14:
				run := pick(scripts)
				status := "completed"
				if r.IntN(2) == 0 {
					status = "failed"
				}
				return mkMsg(fmt.Sprintf("script-completion:s:%s:%s", run, run), protocol.MessageRoleUser, []map[string]any{
					text(fmt.Sprintf(`Script %s reached its terminal state with result {"toolCallId":%q,"status":%q,"result":null}.`, run, run, status)),
				}, func(m *protocol.FactoryDroidMessage) { m.Visibility = protocol.MessageVisibilityLLMOnly })
			case 15:
				cmd := pick(execs)
				return mkMsg("execute-completion:"+cmd, protocol.MessageRoleUser, []map[string]any{
					text("Background Execute command finished.\nsummary: Build app\nexit_status: code 0\noutput: done"),
				}, func(m *protocol.FactoryDroidMessage) { m.Visibility = protocol.MessageVisibilityLLMOnly })
			case 16:
				return mkMsg("", protocol.MessageRoleSystem, []map[string]any{text("usage notice")}, func(m *protocol.FactoryDroidMessage) {
					m.Visibility = protocol.MessageVisibilityUserOnly
				})
			default:
				return mkMsg("", protocol.MessageRoleAssistant, []map[string]any{text(fmt.Sprintf("chunk %d", r.IntN(5)))})
			}
		}

		var bl Builder
		var nr NoticeReader
		var jr JobReader
		var prevGot, prevWant []*Entry

		for step := range 250 {
			switch k := r.IntN(22); {
			case k < 10 || len(raw) == 0:
				raw = append(raw, randRaw())
			case k < 14:
				// Stream update on the last message under the same ID.
				last := &raw[len(raw)-1]
				fresh := randRaw()
				fresh.ID = last.ID
				*last = fresh
			case k < 16:
				// Page older messages in or trim from front.
				if lo > 0 && r.IntN(2) == 0 {
					lo = max(0, lo-1-r.IntN(6))
				} else {
					lo = min(len(raw), lo+1+r.IntN(4))
				}
			case k < 18:
				// Mutate a message in place (including notices or earlier messages).
				if lo < len(raw) {
					idx := lo + r.IntN(len(raw)-lo)
					fresh := randRaw()
					fresh.ID = raw[idx].ID
					raw[idx] = fresh
				}
			case k < 19:
				if lo < len(raw) {
					idx := lo + r.IntN(len(raw)-lo)
					raw = slices.Delete(raw, idx, idx+1)
				}
			case k < 20:
				// Empty and reload / reset.
				if r.IntN(2) == 0 {
					bl.Reset()
					prevGot, prevWant = nil, nil
				}
			default:
				// No-op step (verify unchanged fast path).
			}
			lo = min(lo, len(raw))
			window := slices.Clone(raw[lo:])
			display := session.FilterMessagesForUI(window)

			gotNotices := slices.Clone(nr.Read(window))
			var freshNR NoticeReader
			wantNotices := freshNR.Read(window)
			if !reflect.DeepEqual(gotNotices, wantNotices) {
				t.Fatalf("seed %d step %d: NoticeReader mismatch\ngot:  %#v\nwant: %#v", seed, step, gotNotices, wantNotices)
			}
			if len(gotNotices) > 0 {
				noticeHits++
			}

			gotJobs := jr.Read(window)
			wantJobs := Jobs(window)
			if !reflect.DeepEqual(gotJobs, wantJobs) {
				t.Fatalf("seed %d step %d: JobReader mismatch\ngot:  %#v\nwant: %#v", seed, step, gotJobs, wantJobs)
			}
			if len(gotJobs) > 0 {
				jobHits++
			}

			delta := bl.BuildWithNoticesDelta(display, gotNotices)
			var freshBl Builder
			want := freshBl.BuildWithNotices(display, wantNotices)

			if !reflect.DeepEqual(delta.Entries, want) {
				t.Fatalf("seed %d step %d: BuildWithNoticesDelta mismatch (got %d entries, want %d)", seed, step, len(delta.Entries), len(want))
			}
			if !reflect.DeepEqual(prevGot, prevWant) {
				t.Fatalf("seed %d step %d: previous BuildWithNoticesDelta slice was mutated", seed, step)
			}
			wantDirtyFrom, wantChanged := firstEntryDiff(prevGot, delta.Entries)
			if delta.Changed != wantChanged || delta.DirtyFrom != wantDirtyFrom {
				t.Fatalf("seed %d step %d: BuildDelta{DirtyFrom:%d, Changed:%v}, want {%d, %v}", seed, step, delta.DirtyFrom, delta.Changed, wantDirtyFrom, wantChanged)
			}
			prevGot, prevWant = delta.Entries, freshBl.BuildWithNotices(display, wantNotices)
		}
	}
}

func TestBuildDeltaTargetedScenarios(t *testing.T) {
	t.Parallel()
	mk := func(id string, role protocol.MessageRole, raw string, ts float64) protocol.FactoryDroidMessage {
		var blocks []protocol.ContentBlock
		if err := json.Unmarshal([]byte(raw), &blocks); err != nil {
			t.Fatal(err)
		}
		return protocol.FactoryDroidMessage{ID: id, Role: role, Content: blocks, CreatedAt: ts, UpdatedAt: ts}
	}

	var bl Builder
	var msgs []protocol.FactoryDroidMessage
	// Build > 8 messages so batch mode + undoFloor is also exercised.
	for i := range 20 {
		msgs = append(msgs,
			mk(fmt.Sprintf("u%d", i), protocol.MessageRoleUser, fmt.Sprintf(`[{"type":"text","text":"ask %d"}]`, i), float64(i*10)),
			mk(fmt.Sprintf("a%d", i), protocol.MessageRoleAssistant, fmt.Sprintf(`[{"type":"tool_use","id":"call_%d","name":"Read","input":{"file_path":"/f%d"}}]`, i, i), float64(i*10+1)),
		)
	}
	d0 := bl.BuildDelta(msgs)
	eq(t, d0.Changed, true)
	eq(t, d0.DirtyFrom, 0)
	eq(t, len(d0.Entries), 40)

	// No-op rebuild returns identical slice header & Changed=false.
	d1 := bl.BuildDelta(msgs)
	eq(t, d1.Changed, false)
	eq(t, d1.DirtyFrom, 40)
	if &d1.Entries[0] != &d0.Entries[0] {
		t.Fatal("unchanged BuildDelta returned a different slice")
	}

	// Pure append of a new user turn: DirtyFrom == 40, prior slice untouched.
	prevLast := d1.Entries[39]
	msgs = append(msgs, mk("u_new", protocol.MessageRoleUser, `[{"type":"text","text":"next"}]`, 500))
	d2 := bl.BuildDelta(msgs)
	eq(t, d2.Changed, true)
	eq(t, d2.DirtyFrom, 40)
	eq(t, len(d2.Entries), 41)
	if d1.Entries[39] != prevLast || d2.Entries[39] != prevLast {
		t.Fatal("pure append modified prior entry")
	}

	// Tool result arriving for an OLD tool call (entry index 1, call_0):
	// ONLY entry 1 changes; entries 0 and 2..40 keep exact pointers.
	msgs = append(msgs, mk("tr_old", protocol.MessageRoleTool, `[{"type":"tool_result","toolUseId":"call_0","content":"old result"}]`, 501))
	d3 := bl.BuildDelta(msgs)
	eq(t, d3.Changed, true)
	eq(t, d3.DirtyFrom, 1)
	if d3.Entries[0] != d2.Entries[0] || d3.Entries[1] == d2.Entries[1] {
		t.Fatal("expected only entry 1 to change on old tool_result")
	}
	for i := 2; i < len(d3.Entries); i++ {
		if d3.Entries[i] != d2.Entries[i] {
			t.Fatalf("entry %d changed unexpectedly when patching call_0", i)
		}
	}
	if d2.Entries[1].Blocks[0].Calls[0].Result != nil {
		t.Fatal("patching call_0 mutated previous build's ToolCall")
	}

	// Streaming update on appended assistant message.
	msgs = append(msgs, mk("stream1", protocol.MessageRoleAssistant, `[{"type":"text","text":"hel","isStreaming":true}]`, 502))
	d4 := bl.BuildDelta(msgs)
	eq(t, d4.DirtyFrom, 41)
	msgs[len(msgs)-1] = mk("stream1", protocol.MessageRoleAssistant, `[{"type":"text","text":"hello world","isStreaming":true}]`, 502)
	d5 := bl.BuildDelta(msgs)
	eq(t, d5.Changed, true)
	eq(t, d5.DirtyFrom, 41)
	eq(t, d4.Entries[41].Blocks[0].Text, "hel")
	eq(t, d5.Entries[41].Blocks[0].Text, "hello world")

	// Ephemeral tail notice transitions cleanly to committed notice when a new message arrives.
	tailNotice := []Notice{{ID: "n1", Kind: ScriptNotified, Run: "r1", Text: "ping", CreatedAt: 600, after: "stream1"}}
	d6 := bl.BuildWithNoticesDelta(msgs, tailNotice)
	eq(t, d6.Changed, true)
	eq(t, d6.DirtyFrom, 42)
	eq(t, d6.Entries[42].ID, "wake:n1")

	msgs = append(msgs, mk("a_after", protocol.MessageRoleAssistant, `[{"type":"text","text":"saw ping"}]`, 601))
	d7 := bl.BuildWithNoticesDelta(msgs, tailNotice)
	eq(t, d7.Changed, true)
	eq(t, d7.DirtyFrom, 43)
	if d7.Entries[42] != d6.Entries[42] {
		t.Fatal("wake entry did not preserve pointer across ephemeral->committed transition")
	}

	// Orphan notice anchors properly once its target message arrives.
	orphan := append(slices.Clone(tailNotice), Notice{ID: "n2", Kind: ScriptNotified, Run: "r2", Text: "later", CreatedAt: 700, after: "future_id"})
	d8 := bl.BuildWithNoticesDelta(msgs, orphan)
	eq(t, d8.Entries[len(d8.Entries)-1].ID, "wake:n2")
	msgs = append(msgs, mk("future_id", protocol.MessageRoleUser, `[{"type":"text","text":"arrived"}]`, 650))
	d9 := bl.BuildWithNoticesDelta(msgs, orphan)
	var fresh Builder
	want9 := fresh.BuildWithNotices(msgs, orphan)
	if !reflect.DeepEqual(d9.Entries, want9) {
		t.Fatalf("orphan re-anchor mismatch:\ngot:  %#v\nwant: %#v", d9.Entries, want9)
	}
}

func TestBuilderResetAndEmptyReleaseMemory(t *testing.T) {
	t.Parallel()
	var bl Builder
	msgs := makeWorkingTranscript(200)
	entries := bl.Build(msgs)
	first := weak.Make(entries[0])
	entries = nil

	// Emptying via Build(nil) must release cached Entry references.
	empty := bl.BuildDelta(nil)
	eq(t, empty.Changed, true)
	eq(t, len(empty.Entries), 0)
	runtime.GC()
	if first.Value() != nil {
		t.Fatal("Builder still retained Entry after Build(nil)")
	}

	// Reset() must also release cached Entry references.
	entries = bl.Build(msgs)
	first = weak.Make(entries[0])
	entries = nil
	bl.Reset()
	runtime.GC()
	if first.Value() != nil {
		t.Fatal("Builder still retained Entry after Reset()")
	}
}

func TestBuilderTailUndoCompactionAndTipCapImmutability(t *testing.T) {
	t.Parallel()
	mk := func(id string, role protocol.MessageRole, raw string, at float64) protocol.FactoryDroidMessage {
		var blocks []protocol.ContentBlock
		if err := json.Unmarshal([]byte(raw), &blocks); err != nil {
			t.Fatal(err)
		}
		return protocol.FactoryDroidMessage{ID: id, Role: role, Content: blocks, CreatedAt: at}
	}

	var bl Builder
	msgs := []protocol.FactoryDroidMessage{
		mk("u0", protocol.MessageRoleUser, `[{"type":"text","text":"work"}]`, 1),
	}
	bl.BuildDelta(msgs)

	// Push 300 live tool-use messages into the same assistant entry so both
	// tipCallsCapEntry reuse and tailUndos window compaction (>256) trigger.
	var snapBefore []*Entry
	var snapCallID string
	for i := range 300 {
		useID := fmt.Sprintf("call_%03d", i)
		msgs = append(msgs, mk(fmt.Sprintf("a_%03d", i), protocol.MessageRoleAssistant,
			fmt.Sprintf(`[{"type":"tool_use","id":%q,"name":"Read","input":{"file_path":"/repo/f%d.go"}}]`, useID, i), float64(10+i)))
		d := bl.BuildDelta(msgs)
		if i == 298 {
			snapBefore = d.Entries
			lastCalls := snapBefore[1].Blocks[0].Calls
			snapCallID = lastCalls[len(lastCalls)-1].Use.ID
		}
	}
	if len(bl.tailUndos) >= 256 {
		t.Fatalf("tailUndos did not compact: len=%d", len(bl.tailUndos))
	}

	// Roll back the last message and replace with a different tool call: the
	// snapshot captured before rollback must stay immutable.
	msgs[len(msgs)-1] = mk("a_alt", protocol.MessageRoleAssistant,
		`[{"type":"tool_use","id":"call_alt","name":"Read","input":{"file_path":"/repo/alt.go"}}]`, 999)
	dAlt := bl.BuildDelta(msgs)
	if got := snapBefore[1].Blocks[0].Calls[len(snapBefore[1].Blocks[0].Calls)-1].Use.ID; got != snapCallID {
		t.Fatalf("snapshot mutated after rollback: got %q, want %q", got, snapCallID)
	}
	var fresh Builder
	if want := fresh.Build(msgs); !reflect.DeepEqual(dAlt.Entries, want) {
		t.Fatalf("tail rollback mismatch vs fresh Build")
	}

	// Edit a message before undoFloor to exercise batch fallback after compaction.
	msgs[5] = mk("a_005_edit", protocol.MessageRoleAssistant,
		`[{"type":"tool_use","id":"call_005_edit","name":"Read","input":{"file_path":"/repo/edited.go"}}]`, 15)
	dEdit := bl.BuildDelta(msgs)
	fresh.Reset()
	if want := fresh.Build(msgs); !reflect.DeepEqual(dEdit.Entries, want) {
		t.Fatalf("pre-undoFloor edit mismatch vs fresh Build")
	}
}

func TestNoticeReaderPrefixAndJobReaderReadFrom(t *testing.T) {
	t.Parallel()
	mk := func(id string, role protocol.MessageRole, raw string, at float64) protocol.FactoryDroidMessage {
		var blocks []protocol.ContentBlock
		if err := json.Unmarshal([]byte(raw), &blocks); err != nil {
			t.Fatal(err)
		}
		return protocol.FactoryDroidMessage{ID: id, Role: role, Content: blocks, CreatedAt: at}
	}

	var nr NoticeReader
	var jr JobReader
	msgs := []protocol.FactoryDroidMessage{
		mk("u1", protocol.MessageRoleUser, `[{"type":"text","text":"run server"}]`, 1),
		mk("a1", protocol.MessageRoleAssistant, `[{"type":"tool_use","id":"read1","name":"Read","input":{"file_path":"/a.go"}}]`, 2),
		mk("t1", protocol.MessageRoleTool, `[{"type":"tool_result","toolUseId":"read1","content":"ok"}]`, 3),
		mk("a2", protocol.MessageRoleAssistant, `[{"type":"tool_use","id":"exec1","name":"Execute","input":{"command":"npm run dev","summary":"Run dev server"}}]`, 4),
		mk("t2", protocol.MessageRoleTool, `[{"type":"tool_result","toolUseId":"exec1","content":"Background process started (PID: 4242)\nCommand: npm run dev\nOutput: /tmp/dev.log"}]`, 5),
	}

	_, p0 := nr.ReadPrefix(msgs)
	got0 := jr.ReadFrom(msgs, p0)
	if want := Jobs(msgs); !reflect.DeepEqual(got0, want) {
		t.Fatalf("initial ReadFrom mismatch:\ngot:  %#v\nwant: %#v", got0, want)
	}

	// Append non-job Read tool call: ReadPrefix verifies unchanged prefix == 5.
	msgs = append(msgs,
		mk("a3", protocol.MessageRoleAssistant, `[{"type":"tool_use","id":"read2","name":"Read","input":{"file_path":"/b.go"}}]`, 6),
		mk("t3", protocol.MessageRoleTool, `[{"type":"tool_result","toolUseId":"read2","content":"ok"}]`, 7),
	)
	_, p1 := nr.ReadPrefix(msgs)
	eq(t, p1, 5)
	got1 := jr.ReadFrom(msgs, p1)
	if want := Jobs(msgs); !reflect.DeepEqual(got1, want) {
		t.Fatalf("append ReadFrom mismatch:\ngot:  %#v\nwant: %#v", got1, want)
	}

	// Append execute completion notice.
	msgs = append(msgs, mk("execute-completion:exec1", protocol.MessageRoleUser, `[{"type":"text","text":"exit_status: code 0"}]`, 8))
	_, p2 := nr.ReadPrefix(msgs)
	eq(t, p2, 7)
	got2 := jr.ReadFrom(msgs, p2)
	if want := Jobs(msgs); !reflect.DeepEqual(got2, want) {
		t.Fatalf("completion ReadFrom mismatch:\ngot:  %#v\nwant: %#v", got2, want)
	}
	if len(got2) != 1 || !got2[0].Done || got2[0].ExitCode == nil || *got2[0].ExitCode != 0 {
		t.Fatalf("unexpected completed job: %#v", got2)
	}
}

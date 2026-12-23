// Package transcript turns a Session's flat message list into what the
// transcript renders: user turns, assistant turns whose tool calls carry
// their results, and nothing for bare tool-result messages, which only exist
// to complete a tool call.
package transcript

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"
)

// The tool that starts a subagent, the one that runs a program calling other
// tools, the tools that wait on or manage such a run, and the one that ends
// Spec mode with a plan for the user to approve.
const (
	TaskTool          = "Task"
	ScriptTool        = "Script"
	WaitForScriptTool = "WaitForScript"
	WaitForTool       = "WaitFor"
	SpecTool          = "ExitSpecMode"
)

// Image is a base64 picture as the Daemon sent it.
type Image struct {
	MediaType string
	Data      string
}

// ToolCall is a tool use and, once it came, its result.
type ToolCall struct {
	Use   protocol.ToolUse
	Input map[string]any
	// The input as the Daemon sent it, and its keys in that order: a row's
	// summary takes the first few.
	RawInput json.RawMessage
	Keys     []string
	Result   *protocol.ToolResult
	// StartedAt is the tool use message's time; EndedAt is the result message's
	// time (or the latest nested call's end for a Script run).
	StartedAt float64
	EndedAt   float64
	// Set on a Script or script-wait call (Lifecycle): the calls its run made
	// while this call was the latest one watching it.
	Nested    []*ToolCall
	Lifecycle bool
	// WaitNested marks a WaitFor whose target is one nested call
	// (<runId>_<n>) of the Script run it watches, not the whole run.
	WaitNested bool
	// Queued is where an AskUser call that queued its questions stands.
	Queued QueuedState
}

type BlockKind uint8

const (
	Text BlockKind = iota
	Picture
	Thinking
	// A run of tool calls with nothing said in between; rendered as one cluster.
	Tools
	// A Task call: work handed to a subagent, shown on its own.
	Subagent
	// An ExitSpecMode call: the plan Spec mode made, shown on its own.
	Spec
	// The records of queued AskUser sets the user answered or dismissed,
	// in a user entry: one block for records that follow each other.
	QueuedAnswers
	// What woke the Session while no one spoke to it, in a user entry of
	// its own (IsWake): the Notices, and the calls a background Script made
	// once the turn that started it was over.
	Wake
)

type Block struct {
	Kind       BlockKind
	ID         string
	Text       string
	Image      Image
	DurationMs *float64
	Streaming  bool
	// Notice marks a text block a user-only system or user notice wrote, such
	// as a model change or a compaction record; it is not the reply of a turn.
	Notice    bool
	CreatedAt float64
	Calls     []*ToolCall
	Call      *ToolCall
	Records   []QueuedRecord
	Notices   []Notice
}

type Entry struct {
	ID        string
	User      bool
	Blocks    []Block
	CreatedAt float64
	IsError   bool
}

// IsWaitTool reports whether name is one of the tools that waits on or
// manages a Script run: WaitForScript or droid 1.40's unified WaitFor.
func IsWaitTool(name string) bool {
	return name == WaitForScriptTool || name == WaitForTool
}

// ScriptRunOf is the run a Script, WaitForScript or WaitFor call names: the
// Script's own tool use id or the raw target id. WaitFor's target can also be
// a nested call id (<runId>_<n>), a Task id or a PID; use ScriptWatchOf to
// resolve which of those is a known Script run.
func ScriptRunOf(use protocol.ToolUse, input map[string]any) string {
	if use.ScriptExecution != nil {
		return ""
	}
	switch use.Name {
	case ScriptTool:
		return use.ID
	case WaitForScriptTool:
		if w, ok := inputString(input, "toolCallId", "id"); ok {
			return w
		}
	case WaitForTool:
		if w, ok := inputString(input, "id", "toolCallId"); ok {
			return w
		}
	}
	return ""
}

// ScriptWatchOf resolves the Script run a Script or wait call watches against
// the known Script run ids. WaitForScript always names its run directly. A
// WaitFor binds only when its target is a known run or strips a trailing
// _<digits> suffix to one known run (a nested call <runId>_<n>); a Task or PID
// id that merely ends in _<digits> stays unbound. nested reports the target
// was a nested call id.
func ScriptWatchOf(use protocol.ToolUse, input map[string]any, known func(string) bool) (run string, nested bool) {
	if use.ScriptExecution != nil {
		return "", false
	}
	switch use.Name {
	case ScriptTool:
		return use.ID, false
	case WaitForScriptTool:
		if w, ok := inputString(input, "toolCallId", "id"); ok {
			return w, false
		}
		return "", false
	case WaitForTool:
		id, ok := inputString(input, "id", "toolCallId")
		if !ok || known == nil {
			return "", false
		}
		if known(id) {
			return id, false
		}
		if prefix, ok := nestedRunPrefix(id); ok && known(prefix) {
			return prefix, true
		}
	}
	return "", false
}

func inputString(input map[string]any, keys ...string) (string, bool) {
	for _, k := range keys {
		if v, ok := input[k].(string); ok {
			if v = strings.TrimSpace(v); v != "" {
				return v, true
			}
		}
	}
	return "", false
}

// nestedRunPrefix strips a trailing underscore and digits from id.
func nestedRunPrefix(id string) (string, bool) {
	i := strings.LastIndexByte(id, '_')
	if i <= 0 || i == len(id)-1 {
		return "", false
	}
	for j := i + 1; j < len(id); j++ {
		if id[j] < '0' || id[j] > '9' {
			return "", false
		}
	}
	return id[:i], true
}

func decodeInput(raw map[string]json.RawMessage) map[string]any {
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		var x any
		if json.Unmarshal(v, &x) == nil {
			out[k] = x
		}
	}
	return out
}

func newCall(b protocol.ContentBlock, use protocol.ToolUse, result *protocol.ToolResult) *ToolCall {
	input, rawInput, keys := callInput(b, use)
	return &ToolCall{Use: use, Input: input, RawInput: rawInput, Keys: keys, Result: result}
}

// callInput is a tool use's input decoded, as the Daemon sent it, and its
// keys in that order.
func callInput(b protocol.ContentBlock, use protocol.ToolUse) (map[string]any, json.RawMessage, []string) {
	var raw struct {
		Input json.RawMessage `json:"input"`
	}
	_ = json.Unmarshal(b.Raw, &raw)
	if len(raw.Input) == 0 || raw.Input[0] != '{' {
		raw.Input = json.RawMessage("{}")
	}
	return decodeInput(use.Input), within(b.Raw, raw.Input), orderedKeys(raw.Input)
}

// within is sub, which decoding copied out of raw, as those same bytes of
// raw: a long Session's tool inputs and results were otherwise held twice
// or more, once as the Store's JSON and again as each decoded copy.
func within(raw, sub []byte) []byte {
	if len(sub) == 0 {
		return sub
	}
	if i := bytes.Index(raw, sub); i >= 0 {
		return raw[i : i+len(sub) : i+len(sub)]
	}
	return sub
}

// sharedUse is use, decoded from b, with its input's values in b's bytes.
func sharedUse(b protocol.ContentBlock, use protocol.ToolUse) protocol.ToolUse {
	for k, v := range use.Input {
		use.Input[k] = within(b.Raw, v)
	}
	return use
}

func decode[T any](b protocol.ContentBlock) (T, bool) {
	var v T
	return v, json.Unmarshal(b.Raw, &v) == nil
}

const thinkingOpen = "<thinking>"

var thinkingCloses = [...]string{"</thinking>", "</think>"}

// leakedThinking splits a reply into the reasoning a model wrote into it as
// <thinking>…</thinking> instead of a thinking block, and the rest. Several
// models do this now and then, most after droid turned their past reasoning
// into tagged text on a provider switch. Only the start of the reply counts:
// a tag further on is something the reply says. A tag not yet closed is
// reasoning while the reply streams; once it ended unclosed, where the
// reasoning stops cannot be told, so it stays in the reply.
func leakedThinking(text string, streaming bool) (thinking, reply string) {
	s := strings.TrimLeft(text, " \t\r\n")
	if !strings.HasPrefix(s, thinkingOpen) {
		if streaming && s != "" && strings.HasPrefix(thinkingOpen, s) {
			return "", ""
		}
		return "", text
	}
	var parts []string
	open := false
	for strings.HasPrefix(s, thinkingOpen) {
		body := s[len(thinkingOpen):]
		end, n := -1, 0
		for _, c := range thinkingCloses {
			if i := strings.Index(body, c); i >= 0 && (end < 0 || i < end) {
				end, n = i, len(c)
			}
		}
		if end < 0 {
			if !streaming {
				break
			}
			end, n, open = len(body), 0, true
		}
		// Some models say the same reasoning several times over.
		if p := strings.TrimSpace(body[:end]); p != "" && !slices.Contains(parts, p) {
			parts = append(parts, p)
		}
		s = strings.TrimLeft(body[end+n:], " \t\r\n")
	}
	if parts == nil {
		if open {
			return "", ""
		}
		return "", text
	}
	return strings.Join(parts, "\n\n"), s
}

// Build makes the transcript of the messages a Session shows.
func Build(messages []protocol.FactoryDroidMessage) []*Entry {
	var b Builder
	return b.Build(messages)
}

// LatestTool is the last tool call among messages and how many tool calls
// the assistant made, as a subagent's progress reads them. Only the last
// call is decoded.
func LatestTool(messages []protocol.FactoryDroidMessage) (*ToolCall, int) {
	var last protocol.ContentBlock
	var lastAt float64
	n := 0
	for _, m := range messages {
		if m.Role != protocol.MessageRoleAssistant {
			continue
		}
		for _, b := range m.Content {
			if b.Type == protocol.ContentBlockTypeToolUse {
				n++
				last = b
				lastAt = m.CreatedAt
			}
		}
	}
	if n == 0 {
		return nil, 0
	}
	use, ok := decode[protocol.ToolUse](last)
	if !ok {
		return nil, n
	}
	c := newCall(last, use, nil)
	c.StartedAt = lastAt
	return c, n
}

// seenMessage is a message's blocks as the last Build decoded them.
type seenMessage struct {
	gen      uint64
	refCount int
	ownerIdx int
	blocks   []*decodedBlock
}

// decodedBlock is what Build reads from one content block, kept while the
// block's JSON stays the same. Builds share its values, which no one changes.
type decodedBlock struct {
	typ, id   string
	raw       json.RawMessage
	ok        bool
	text      string
	streaming bool
	// leaked and reply are a text block's text split by leakedThinking.
	leaked, reply string
	durationMs    *float64
	image         Image
	use           protocol.ToolUse
	input         map[string]any
	rawInput      json.RawMessage
	keys          []string
	result        *protocol.ToolResult
	// call is the call the last Build made of this tool use.
	call *ToolCall
	// runTools caches scriptTools(use) for Script starters.
	runTools     string
	runToolsDone bool
}

func decodeBlock(b protocol.ContentBlock, id string) *decodedBlock {
	d := &decodedBlock{typ: b.Type, id: id, raw: b.Raw}
	switch b.Type {
	case protocol.ContentBlockTypeText:
		t, _ := decode[protocol.TextBlock](b)
		d.text, d.ok = t.Text, t.Text != ""
		d.streaming = d.ok && session.IsStreaming(b)
		d.leaked, d.reply = leakedThinking(d.text, d.streaming)
	case protocol.ContentBlockTypeImage:
		im, _ := decode[protocol.ImageBlock](b)
		d.image, d.ok = Image{string(im.Source.MediaType), im.Source.Data}, im.Source.Type == "base64"
	case protocol.ContentBlockTypeThinking:
		t, _ := decode[protocol.ThinkingBlock](b)
		d.text, d.durationMs, d.ok = t.Thinking, t.DurationMs, t.Thinking != ""
		d.streaming = d.ok && session.IsStreaming(b)
	case protocol.ContentBlockTypeToolUse:
		d.use, d.ok = decode[protocol.ToolUse](b)
		if d.ok {
			d.use = sharedUse(b, d.use)
			d.input, d.rawInput, d.keys = callInput(b, d.use)
		}
	case protocol.ContentBlockTypeToolResult:
		var r protocol.ToolResult
		r, d.ok = decodeToolResult(b.Raw)
		d.result = &r
	}
	return d
}

func isRecordEntry(e *Entry) bool {
	return e.User && len(e.Blocks) == 1 && e.Blocks[0].Kind == QueuedAnswers
}

// ReuseUnchanged keeps the previous build's entries wherever nothing
// changed, so rows can skip rendering; while a turn streams only its last
// entry is new. It reports whether anything changed.
func ReuseUnchanged(previous, next []*Entry) ([]*Entry, bool) {
	if len(previous) == 0 {
		return next, len(next) > 0
	}
	if len(previous) == len(next) {
		same := true
		for i := range previous {
			if previous[i] != next[i] {
				same = false
				break
			}
		}
		if same {
			return previous, false
		}
	}
	var byID map[string]*Entry
	find := func(i int, id string) *Entry {
		// Mostly the entries stand where they stood.
		if i < len(previous) && previous[i].ID == id {
			return previous[i]
		}
		if byID == nil {
			byID = make(map[string]*Entry, len(previous))
			for _, e := range previous {
				byID[e.ID] = e
			}
		}
		return byID[id]
	}
	changed := len(previous) != len(next)
	out := make([]*Entry, len(next))
	for i, e := range next {
		if old := find(i, e.ID); old != nil && sameEntry(old, e) {
			if i >= len(previous) || previous[i] != old {
				changed = true
			}
			out[i] = old
			continue
		}
		changed = true
		out[i] = e
	}
	if !changed {
		return previous, false
	}
	return out, true
}

// sameEntry is reflect.DeepEqual(a, b), without walking calls that are
// the same pointer.
func sameEntry(a, b *Entry) bool {
	if a == b {
		return true
	}
	if a.ID != b.ID || a.User != b.User || a.CreatedAt != b.CreatedAt || a.IsError != b.IsError || len(a.Blocks) != len(b.Blocks) {
		return false
	}
	for i := range a.Blocks {
		if !sameBlock(&a.Blocks[i], &b.Blocks[i]) {
			return false
		}
	}
	return true
}

func sameBlock(a, b *Block) bool {
	if a.Kind != b.Kind || a.ID != b.ID || a.Text != b.Text || a.Image != b.Image || a.Streaming != b.Streaming || a.Notice != b.Notice || a.CreatedAt != b.CreatedAt ||
		(a.DurationMs == nil) != (b.DurationMs == nil) || a.DurationMs != nil && *a.DurationMs != *b.DurationMs ||
		!sameCall(a.Call, b.Call) || len(a.Calls) != len(b.Calls) || (a.Calls == nil) != (b.Calls == nil) ||
		(a.Notices == nil) != (b.Notices == nil) || (len(a.Notices) > 0 || len(b.Notices) > 0) && !reflect.DeepEqual(a.Notices, b.Notices) {
		return false
	}
	for i := range a.Calls {
		if !sameCall(a.Calls[i], b.Calls[i]) {
			return false
		}
	}
	if len(a.Records) == 0 && len(b.Records) == 0 {
		return (a.Records == nil) == (b.Records == nil)
	}
	return reflect.DeepEqual(a.Records, b.Records)
}

func sameCall(a, b *ToolCall) bool { return a == b || a != nil && b != nil && reflect.DeepEqual(a, b) }

type resultSource struct {
	Type      string    `json:"type"`
	MediaType string    `json:"mediaType"`
	Data      rawString `json:"data"`
}

type resultPart struct {
	Type   string        `json:"type"`
	Text   string        `json:"text"`
	Source *resultSource `json:"source"`
}

// skipJSONString validates a JSON string (or null) without keeping its
// contents, so a reader that does not need a picture's base64 data does not
// copy or decode it.
type skipJSONString struct{}

var errSkipJSONString = errors.New("transcript: not a JSON string")

func (*skipJSONString) UnmarshalJSON(b []byte) error {
	t := bytes.TrimSpace(b)
	if bytes.Equal(t, []byte("null")) || len(t) >= 2 && t[0] == '"' && t[len(t)-1] == '"' {
		return nil
	}
	return errSkipJSONString
}

type resultTextPart struct {
	Type   string `json:"type"`
	Text   string `json:"text"`
	Source *struct {
		Type      skipJSONString `json:"type"`
		MediaType skipJSONString `json:"mediaType"`
		Data      skipJSONString `json:"data"`
	} `json:"source"`
}

type resultImagePart struct {
	Type   string         `json:"type"`
	Text   skipJSONString `json:"text"`
	Source *resultSource  `json:"source"`
}

// resultLead is the first non-whitespace byte of content, or 0 when there is
// none. Only a JSON string or array can carry text or pictures: null and
// invalid values read as empty.
func resultLead(content []byte) byte {
	for _, c := range content {
		switch c {
		case ' ', '\t', '\n', '\r':
		default:
			return c
		}
	}
	return 0
}

// resultTextParts is textParts without decoding picture data.
func resultTextParts(r *protocol.ToolResult) []string {
	if r == nil || len(r.Content) == 0 {
		return nil
	}
	if fr, ok := fastResultParse(r.Content, true, false); ok {
		return fr.texts
	}
	return resultTextPartsSlow(r)
}

func resultTextPartsSlow(r *protocol.ToolResult) []string {
	switch resultLead(r.Content) {
	case '"':
		var s string
		if json.Unmarshal(r.Content, &s) != nil || s == "" {
			return nil
		}
		return []string{s}
	case '[':
		var parts []resultTextPart
		if json.Unmarshal(r.Content, &parts) != nil {
			return nil
		}
		var out []string
		for _, p := range parts {
			if p.Type == "text" {
				out = append(out, p.Text)
			}
		}
		return out
	}
	return nil
}

// parseResult reads a result's text parts and pictures in one pass.
func parseResult(r *protocol.ToolResult) (texts []string, images []Image) {
	if r == nil || len(r.Content) == 0 {
		return nil, nil
	}
	if fr, ok := fastResultParse(r.Content, true, true); ok {
		return fr.texts, fr.images
	}
	return parseResultSlow(r)
}

func parseResultSlow(r *protocol.ToolResult) (texts []string, images []Image) {
	switch resultLead(r.Content) {
	case '"':
		var s string
		if json.Unmarshal(r.Content, &s) == nil && s != "" {
			texts = []string{s}
		}
	case '[':
		var parts []resultPart
		if json.Unmarshal(r.Content, &parts) != nil {
			return nil, nil
		}
		for _, p := range parts {
			if p.Type == "text" {
				texts = append(texts, p.Text)
			}
			if p.Type == "image" && p.Source != nil && p.Source.Type == "base64" {
				images = append(images, Image{p.Source.MediaType, p.Source.Data.value(r.Content)})
			}
		}
	}
	return texts, images
}

// ResultText is a tool result's text, its text parts joined by newlines.
func ResultText(r *protocol.ToolResult) string {
	if r == nil || len(r.Content) == 0 {
		return ""
	}
	if fr, ok := fastResultParse(r.Content, true, false); ok {
		return strings.Join(fr.texts, "\n")
	}
	return resultTextSlow(r)
}

func resultTextSlow(r *protocol.ToolResult) string {
	switch resultLead(r.Content) {
	case '"':
		var s string
		if json.Unmarshal(r.Content, &s) == nil {
			return s
		}
	case '[':
		var parts []resultTextPart
		if json.Unmarshal(r.Content, &parts) != nil {
			return ""
		}
		var texts []string
		for _, p := range parts {
			if p.Type == "text" {
				texts = append(texts, p.Text)
			}
		}
		return strings.Join(texts, "\n")
	}
	return ""
}

// ResultImages are the pictures a tool handed back (a Read of an image file,
// a screenshot).
func ResultImages(r *protocol.ToolResult) []Image {
	if r == nil || len(r.Content) == 0 || resultLead(r.Content) != '[' {
		return nil
	}
	if fr, ok := fastResultParse(r.Content, false, true); ok {
		return fr.images
	}
	return resultImagesSlow(r)
}

func resultImagesSlow(r *protocol.ToolResult) []Image {
	var parts []resultImagePart
	if json.Unmarshal(r.Content, &parts) != nil {
		return nil
	}
	var out []Image
	for _, p := range parts {
		if p.Type == "image" && p.Source != nil && p.Source.Type == "base64" {
			out = append(out, Image{p.Source.MediaType, p.Source.Data.value(r.Content)})
		}
	}
	return out
}

// FormatTimestamp is a turn's time, with the day in front when it was not
// today, as Intl formats it for en-US (hour and minute two digits). The two
// layouts are catalog keys, so a language can give its own order and clock.
func FormatTimestamp(ms float64, now time.Time) string {
	t := time.UnixMilli(int64(ms)).In(now.Location())
	clock := t.Format(l10n.L("03:04 PM"))
	if y, m, d := t.Date(); y == now.Year() && m == now.Month() && d == now.Day() {
		return clock
	}
	return t.Format(l10n.L("Jan 2")) + " " + clock
}

// TurnEnd is when a turn ended, and when the user's message that started it
// was sent (HasStart false when unknown).
type TurnEnd struct {
	EndedAt   float64
	StartedAt float64
	HasStart  bool
}

// TurnEnds are the assistant entries that close a turn, by id. A turn closes
// with a reply: an assistant entry whose last block is text, followed by a
// user message. One that stops on tool calls and is followed by a user
// message was steered mid-turn, not closed. The last entry closes once the
// Daemon rests, however it ends.
func TurnEnds(entries []*Entry, running bool) map[string]TurnEnd {
	ends := map[string]TurnEnd{}
	var start float64
	hasStart := false
	for i, e := range entries {
		if e.User {
			if !hasStart {
				start, hasStart = e.CreatedAt, true
			}
			continue
		}
		replied := len(e.Blocks) > 0 && e.Blocks[len(e.Blocks)-1].Kind == Text
		closes := !running
		if i+1 < len(entries) {
			closes = entries[i+1].User && replied
		}
		if !closes {
			continue
		}
		ends[e.ID] = TurnEnd{EndedAt: e.CreatedAt, StartedAt: start, HasStart: hasStart}
		hasStart = false
	}
	return ends
}

// FormatTurnEnd is `11:13 PM`, or `11:13 PM · 4m 12s` when the turn's start is known.
func FormatTurnEnd(end TurnEnd, now time.Time) string {
	t := FormatTimestamp(end.EndedAt, now)
	if !end.HasStart {
		return t
	}
	if took := end.EndedAt - end.StartedAt; took >= 1000 {
		return t + " · " + FormatDuration(took)
	}
	return t
}

// ReplyText is what the assistant wrote in a turn's entries, for Copy: the
// text blocks a blank line apart, without thinking, tool calls or the
// user's messages.
func ReplyText(entries []*Entry) string {
	var parts []string
	for _, e := range entries {
		if e.User {
			continue
		}
		for _, b := range e.Blocks {
			if s := strings.TrimSpace(b.Text); b.Kind == Text && !b.Notice && s != "" {
				parts = append(parts, s)
			}
		}
	}
	return strings.Join(parts, "\n\n")
}

// FormatDuration is `640 ms`, `12s`, `4m 12s`, `1h 03m`.
func FormatDuration(ms float64) string {
	if ms < 1000 {
		return l10n.L("%d ms", int(ms+0.5))
	}
	s := int(ms/1000 + 0.5)
	if s < 60 {
		return l10n.L("%ds", s)
	}
	m := s / 60
	if m < 60 {
		return l10n.L("%dm %ds", m, s%60)
	}
	return l10n.L("%dh %02dm", m/60, m%60)
}

var workingLabels = map[string]string{
	"idle":                          "",
	"thinking":                      l10n.N("Thinking"),
	"streaming_assistant_message":   l10n.N("Responding"),
	"waiting_for_tool_confirmation": l10n.N("Waiting for your approval"),
	"executing_tool":                l10n.N("Running a tool"),
	"compacting_conversation":       l10n.N("Compacting"),
}

// RetryLabel is what the activity row says while droid retries the model
// request, after an overload, a rate limit or a dropped connection: the same
// words as Factory's own clients.
func RetryLabel(attempt int) string {
	return l10n.L("Retrying the model request (attempt %d)…", attempt)
}

// WorkingLabel is what the activity row under the transcript says for a working state.
func WorkingLabel(state string) string {
	if l, ok := workingLabels[state]; ok {
		return l10n.T(l)
	}
	return state
}

package transcript

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droid-sdk-go/protocol"
)

// DiffLine is one line of an edit; Old/New are 0 where the line has no number.
type DiffLine struct {
	Type    string // unchanged, added, removed, header
	Content string
	Old     int
	New     int
}

type Diff struct {
	Lines          []DiffLine
	Added, Removed int
}

// ParseDiff reads the Daemon's Edit / Create results, JSON with `diffLines`;
// anything else is shown as it came.
func ParseDiff(text string) *Diff {
	if !strings.HasPrefix(text, "{") || !strings.Contains(text, `"diffLines"`) {
		return nil
	}
	var parsed struct {
		DiffLines []json.RawMessage `json:"diffLines"`
	}
	if json.Unmarshal([]byte(text), &parsed) != nil || parsed.DiffLines == nil {
		return nil
	}
	d := &Diff{Lines: []DiffLine{}}
	for _, raw := range parsed.DiffLines {
		var e struct {
			Type       string `json:"type"`
			Content    any    `json:"content"`
			LineNumber struct {
				Old any `json:"old"`
				New any `json:"new"`
			} `json:"lineNumber"`
		}
		if json.Unmarshal(raw, &e) != nil {
			continue
		}
		if e.Type != "unchanged" && e.Type != "added" && e.Type != "removed" {
			continue
		}
		l := DiffLine{Type: e.Type}
		l.Content, _ = e.Content.(string)
		if n, ok := e.LineNumber.Old.(float64); ok {
			l.Old = int(n)
		}
		if n, ok := e.LineNumber.New.(float64); ok {
			l.New = int(n)
		}
		d.add(l)
	}
	return d
}

func (d *Diff) add(l DiffLine) {
	d.Lines = append(d.Lines, l)
	switch l.Type {
	case "added":
		d.Added++
	case "removed":
		d.Removed++
	}
}

type Status struct {
	Success bool
	// The Daemon's own words when it gave any (`message` or `error`).
	Message string
}

// ParseStatus reads a small JSON answer such as
// `{"success":true,"file_path":"..."}` as a status line. Anything with more
// to say is shown as it came.
func ParseStatus(text string) *Status {
	if !strings.HasPrefix(text, "{") || !strings.Contains(text, `"success"`) {
		return nil
	}
	var obj map[string]any
	if json.Unmarshal([]byte(text), &obj) != nil {
		return nil
	}
	ok, isBool := obj["success"].(bool)
	if !isBool {
		return nil
	}
	for k := range obj {
		switch k {
		case "success", "file_path", "path", "message", "error":
		default:
			return nil
		}
	}
	s := &Status{Success: ok}
	for _, k := range []string{"message", "error"} {
		if v, _ := obj[k].(string); strings.TrimSpace(v) != "" {
			s.Message = v
			break
		}
	}
	return s
}

// CreatedFileDiff shows the file a Create wrote, from the call's own input,
// as all-added lines: Create answers with a bare status.
func CreatedFileDiff(c *ToolCall) *Diff {
	content, ok := c.Input["content"].(string)
	if c.Use.Name != "Create" || !ok {
		return nil
	}
	content = strings.TrimSuffix(content, "\n")
	d := &Diff{}
	for i, line := range strings.Split(content, "\n") {
		d.add(DiffLine{Type: "added", Content: line, New: i + 1})
	}
	return d
}

// ToolName splits an MCP tool name into its server and tool. It strips a
// leading `mcp___` or `mcp__` prefix, then prefers the Daemon's
// `<server>___<tool>` form and falls back to `<server>__<tool>`. Names with
// leading or trailing double underscores are not split; Server is empty for
// the Daemon's own tools.
func ToolName(name string) (server, tool string) {
	rest := name
	if r, ok := strings.CutPrefix(rest, "mcp___"); ok {
		rest = r
	} else if r, ok := strings.CutPrefix(rest, "mcp__"); ok {
		rest = r
	}
	if strings.HasPrefix(rest, "__") || strings.HasSuffix(rest, "__") {
		return "", name
	}
	if at := strings.Index(rest, "___"); at > 0 && at+3 < len(rest) {
		return rest[:at], rest[at+3:]
	}
	if at := strings.Index(rest, "__"); at > 0 && at+2 < len(rest) {
		return rest[:at], rest[at+2:]
	}
	return "", name
}

// SummaryPart is a bare value for a well-known input, else `key: value`.
type SummaryPart struct {
	Key   string
	Value string
}

var headlineKeys = []string{"summary", "command", "file_path", "path", "pattern", "url", "query", "skill"}

// SummaryParts is what the row says after the tool's name. A headline input
// stands alone; any other tool shows its first few short inputs as
// `key: value` pairs.
func SummaryParts(c *ToolCall) []SummaryPart {
	if c.Queued != NotQueued {
		return queuedParts(c)
	}
	if IsWaitTool(c.Use.Name) {
		parts := []SummaryPart{}
		if id, ok := inputString(c.Input, "id", "toolCallId", "task_id"); ok {
			parts = append(parts, SummaryPart{"id", firstLine(id, 60)})
		}
		action, _ := c.Input["action"].(string)
		if action == "" {
			if k, _ := c.Input["kill"].(bool); k {
				action = "kill"
			}
		}
		if action = strings.TrimSpace(action); action != "" {
			parts = append(parts, SummaryPart{"action", firstLine(action, 40)})
		}
		if len(parts) > 0 {
			return parts
		}
	}
	if isApplyPatch(c) {
		if parts := applyPatchSummaryParts(c); len(parts) > 0 {
			return parts
		}
	}
	for _, k := range headlineKeys {
		if v, ok := c.Input[k].(string); ok && strings.TrimSpace(v) != "" {
			return []SummaryPart{{Value: firstLine(v, 120)}}
		}
	}
	parts := []SummaryPart{}
	for _, k := range c.Keys {
		if len(parts) == 3 {
			break
		}
		switch v := c.Input[k].(type) {
		case string:
			if strings.TrimSpace(v) != "" {
				parts = append(parts, SummaryPart{k, firstLine(v, 60)})
			}
		case float64:
			parts = append(parts, SummaryPart{k, jsNumber(v)})
		case bool:
			parts = append(parts, SummaryPart{k, fmt.Sprint(v)})
		}
	}
	return parts
}

func Summary(c *ToolCall) string {
	var out []string
	for _, p := range SummaryParts(c) {
		if p.Key != "" {
			out = append(out, p.Key+": "+p.Value)
		} else {
			out = append(out, p.Value)
		}
	}
	return strings.Join(out, " · ")
}

func jsNumber(f float64) string {
	b, _ := json.Marshal(f)
	return string(b)
}

func firstLine(text string, max int) string {
	line, _, _ := strings.Cut(text, "\n")
	if r := []rune(line); len(r) > max {
		return string(r[:max-3]) + "…"
	}
	return line
}

func TruncateLines(text string, max int) string {
	lines := strings.Split(text, "\n")
	if len(lines) <= max {
		return text
	}
	return strings.Join(lines[:max], "\n") + "\n" + l10n.L("… %d more lines", len(lines)-max)
}

// InputText is the call's input as the row's detail shows it: the command,
// the path, or the raw input.
func InputText(c *ToolCall) string {
	if isApplyPatch(c) {
		if paths := applyPatchInputText(c); paths != "" {
			return paths
		}
	}
	if cmd, _ := c.Input["command"].(string); cmd != "" {
		return "$ " + cmd
	}
	if p, ok := c.Input["file_path"].(string); ok {
		return p
	}
	if p, ok := c.Input["path"].(string); ok {
		return p
	}
	var b bytes.Buffer
	if json.Indent(&b, c.RawInput, "", "  ") != nil {
		return "{}"
	}
	return b.String()
}

// PermissionDetail is what a permission Prompt shows of the tool it asks
// about: the Daemon's details (the full command, the file) first, else the
// tool's input.
func PermissionDetail(details, input json.RawMessage) string {
	var d, in map[string]any
	_ = json.Unmarshal(details, &d)
	_ = json.Unmarshal(input, &in)
	if s, ok := d["fullCommand"].(string); ok {
		return "$ " + s
	}
	if s, ok := d["filePath"].(string); ok {
		return s
	}
	if s, ok := in["command"].(string); ok {
		return "$ " + s
	}
	if raw, ok := in["input"].(string); ok && strings.HasPrefix(strings.TrimSpace(raw), "*** Begin Patch") {
		if files := parseApplyPatchFiles(raw); len(files) > 0 {
			labels := make([]string, 0, len(files))
			for _, f := range files {
				labels = append(labels, formatPatchFileLabel(f))
			}
			return strings.Join(labels, ", ")
		}
	}
	var b bytes.Buffer
	if json.Compact(&b, input) != nil {
		return "{}"
	}
	return b.String()
}

type ScriptPermissionCall struct {
	// Where the call sits in the program, 1-based.
	Line   int
	Tool   string
	Detail string
	// The Daemon's impact level for this one call, when it gave one.
	Impact string
}

type ScriptPermission struct {
	Impact string
	Calls  []ScriptPermissionCall
}

// ParseScriptPermission reads the calls a Script asks for at once, each with
// the details its direct call would have asked with.
func ParseScriptPermission(details json.RawMessage) *ScriptPermission {
	var d struct {
		Type        string `json:"type"`
		ImpactLevel any    `json:"impactLevel"`
		Calls       []struct {
			ToolName     any             `json:"toolName"`
			Line         any             `json:"line"`
			ToolInput    json.RawMessage `json:"toolInput"`
			Confirmation json.RawMessage `json:"confirmation"`
		} `json:"calls"`
	}
	if json.Unmarshal(details, &d) != nil || d.Type != "script" || d.Calls == nil {
		return nil
	}
	p := &ScriptPermission{Calls: []ScriptPermissionCall{}}
	p.Impact, _ = d.ImpactLevel.(string)
	for _, c := range d.Calls {
		var conf struct {
			ImpactLevel any `json:"impactLevel"`
		}
		_ = json.Unmarshal(c.Confirmation, &conf)
		input := c.ToolInput
		if len(input) == 0 {
			input = json.RawMessage("{}")
		}
		call := ScriptPermissionCall{Detail: PermissionDetail(c.Confirmation, input)}
		if n, ok := c.Line.(float64); ok {
			call.Line = int(n)
		}
		name, _ := c.ToolName.(string)
		_, call.Tool = ToolName(name)
		call.Impact, _ = conf.ImpactLevel.(string)
		p.Calls = append(p.Calls, call)
	}
	return p
}

// ClusterLabel is what a tool cluster's header says: the one tool's name or
// how many ran, with a Script counted as the calls it made. Pending while any
// call, or any call a Script made, is still to answer.
func ClusterLabel(calls []*ToolCall) (label string, pending bool) {
	leaves := LeafCalls(calls)
	for _, c := range append(append([]*ToolCall{}, calls...), leaves...) {
		if c.Result == nil {
			pending = true
		}
	}
	var name string
	switch {
	case len(leaves) == 1:
		_, name = ToolName(leaves[0].Use.Name)
	case len(leaves) == 0 && len(calls) > 0:
		_, name = ToolName(calls[0].Use.Name)
	case len(leaves) == 0:
		return l10n.L("Running a tool"), true
	default:
		if pending {
			return l10n.L("Running %d tools", len(leaves)), true
		}
		return l10n.L("Used %d tools", len(leaves)), false
	}
	if pending {
		return l10n.L("Running %s", name), true
	}
	return l10n.L("Used %s", name), false
}

// ToolResultView is the result's text and how it reads, for the row and its detail.
type ToolResultView struct {
	Text    string
	Images  []Image
	Pending bool
	IsError bool
	Diff    *Diff
	Status  *Status
}

func ReadResult(c *ToolCall) ToolResultView {
	texts, images := parseResult(c.Result)
	v := ToolResultView{
		Text:    strings.Join(texts, "\n"),
		Images:  images,
		Pending: c.Result == nil,
		IsError: c.Result != nil && c.Result.IsError != nil && *c.Result.IsError,
	}
	v.Diff = ParseDiff(v.Text)
	if v.Diff == nil {
		v.Diff = ParseApplyPatchResult(v.Text)
	}
	if v.Diff == nil && !v.IsError {
		v.Diff = CreatedFileDiff(c)
	}
	if v.Diff == nil && !v.IsError {
		v.Diff = ApplyPatchInputDiff(c)
	}
	if v.Diff == nil {
		v.Status = ParseStatus(v.Text)
	}
	return v
}

// LeafCalls are the calls of a run of tool calls, with a Script counted as
// the calls it made.
func LeafCalls(calls []*ToolCall) []*ToolCall {
	out := []*ToolCall{}
	for _, c := range calls {
		if c.Lifecycle {
			out = append(out, c.Nested...)
		} else {
			out = append(out, c)
		}
	}
	return out
}

// ScriptRun is what a Script run shows. The Script's own result is what the
// model read: the program's text() output, a closing line with the run's
// figures, and a status as JSON.
type ScriptRun struct {
	Output string
	Images []Image
	// Empty while the call has no result, or when the result is not a run's.
	Status string
	Error  string
	// The closing line's figures: `3 calls · 86 B in sandbox · 33 B emitted (38%)`.
	Stats   string
	LogPath string
	Value   string
}

var (
	closingLine    = regexp.MustCompile(`^\[Script (?:completed|failed)[^\n]*\]$`)
	scriptStatuses = map[string]bool{"completed": true, "failed": true, "running": true, "stalled": true, "cancelled": true}
)

func ReadScriptRun(c *ToolCall) ScriptRun {
	parts, images := parseResult(c.Result)
	run := ScriptRun{Images: images}
	if len(parts) == 0 {
		return run
	}
	env := parseEnvelope(parts[len(parts)-1])
	if env == nil {
		// Not a run's answer: the Daemon refused the call before it started.
		if c.Result.IsError != nil && *c.Result.IsError {
			run.Status, run.Error = "failed", strings.Join(parts, "\n")
		} else {
			run.Output = strings.Join(parts, "\n")
		}
		return run
	}
	parts = parts[:len(parts)-1]
	run.Status = env.Status
	run.Error, _ = env.Error.(string)
	if env.Result != nil {
		if s, ok := env.Result.(string); ok {
			run.Value = s
		} else {
			b, _ := json.MarshalIndent(env.Result, "", "  ")
			run.Value = string(b)
		}
	} else if p, ok := env.ResultPath.(string); ok {
		run.Value = l10n.L("Saved to %s", p)
	}
	for i, p := range parts {
		if t := strings.TrimSpace(p); closingLine.MatchString(t) {
			run.Stats, run.LogPath = readClosingLine(t)
			parts = append(parts[:i:i], parts[i+1:]...)
			break
		}
	}
	run.Output = strings.Join(parts, "\n")
	return run
}

// HasScriptEnvelope reports whether the call's result ends with a valid Script
// run status envelope, not merely an ordinary error or text result.
func HasScriptEnvelope(c *ToolCall) bool {
	if c == nil || c.Result == nil {
		return false
	}
	parts := resultTextParts(c.Result)
	if len(parts) == 0 {
		return false
	}
	return parseEnvelope(parts[len(parts)-1]) != nil
}

type envelope struct {
	Status     string `json:"status"`
	Error      any    `json:"error"`
	Result     any    `json:"result"`
	ResultPath any    `json:"resultPath"`
}

func parseEnvelope(text string) *envelope {
	t := strings.TrimSpace(text)
	if !strings.HasPrefix(t, "{") || !strings.Contains(t, `"toolCallId"`) {
		return nil
	}
	var e envelope
	if json.Unmarshal([]byte(t), &e) != nil || !scriptStatuses[e.Status] {
		return nil
	}
	return &e
}

// `[Script completed · 3 calls · 86 B in sandbox · retained: r1 … · log: /path]`
func readClosingLine(line string) (stats, logPath string) {
	fields := strings.Split(line[1:len(line)-1], " · ")[1:]
	var kept []string
	for _, f := range fields {
		switch {
		case strings.HasPrefix(f, "log: "):
			logPath = f[5:]
		case strings.HasPrefix(f, "retained: "):
			// The handles name results for the model to look up again; they mean nothing on screen.
		default:
			kept = append(kept, f)
		}
	}
	return strings.Join(kept, " · "), logPath
}

func textParts(r *protocol.ToolResult) []string {
	return resultTextParts(r)
}

type ScriptInput struct{ Name, Text string }

// ScriptSource is the program a Script runs and the long literals it reads
// as `inputs.<name>`.
func ScriptSource(c *ToolCall) (script string, inputs []ScriptInput, ok bool) {
	if c.Use.Name != ScriptTool {
		return "", nil, false
	}
	script, ok = c.Input["script"].(string)
	if !ok {
		return "", nil, false
	}
	inputs = []ScriptInput{}
	if raw, has := c.Use.Input["inputs"]; has {
		for _, k := range orderedKeys(raw) {
			if s, isStr := c.Input["inputs"].(map[string]any)[k].(string); isStr {
				inputs = append(inputs, ScriptInput{k, s})
			}
		}
	}
	return script, inputs, true
}

var toolCallPattern = regexp.MustCompile(`\btools((?:\.[A-Za-z_$][\w$]*)+)\s*\(`)

// ScriptToolNames are the tools a program calls, in the order they first
// appear; a multi-segment MCP path (`tools.memory.memory_search`) by its
// last segment, its own tool name.
func ScriptToolNames(script string) []string {
	names := []string{}
	seen := map[string]bool{}
	for _, m := range toolCallPattern.FindAllStringSubmatch(script, -1) {
		name := scriptToolShortName(m[1])
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	return names
}

// scriptToolPathName turns a captured tools path such as
// `.exa.web_search_exa` or `.mcp.exa.web_search_exa` into the normalized
// nested call name `exa__web_search_exa` / `mcp__exa__web_search_exa`.
func scriptToolPathName(path string) string {
	return strings.Join(strings.Split(strings.TrimPrefix(path, "."), "."), "__")
}

// scriptToolShortName is the last segment of a captured tools path.
func scriptToolShortName(path string) string {
	segments := strings.Split(strings.TrimPrefix(path, "."), ".")
	return segments[len(segments)-1]
}

// ScriptSummary is what a Script or wait row says after its name.
func ScriptSummary(c *ToolCall) string {
	if IsWaitTool(c.Use.Name) {
		// droid 0.245 took kill: true and timeoutMs to action; older
		// transcripts still hold kill.
		action, _ := c.Input["action"].(string)
		if k, _ := c.Input["kill"].(bool); k || action == "kill" {
			return l10n.L("stopped")
		}
		if action == "status" {
			return l10n.L("checked")
		}
		return l10n.L("continued")
	}
	script, _, ok := ScriptSource(c)
	if !ok {
		return ""
	}
	return strings.Join(ScriptToolNames(script), " · ")
}

// orderedKeys are an object's keys in the order the JSON has them.
func orderedKeys(raw json.RawMessage) []string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	var keys []string
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return keys
		}
		keys = append(keys, t.(string))
		var skip json.RawMessage
		if dec.Decode(&skip) != nil {
			return keys
		}
	}
	return keys
}

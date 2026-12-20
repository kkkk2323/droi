package transcript

import "strings"

// readOnlyWorkstreamTools are the Workstream server's query tools that only
// read state and may fold into an Activity Summary.
var readOnlyWorkstreamTools = map[string]bool{
	ToolListAgents: true,
	ToolListTasks:  true,
	ToolReadTask:   true,
}

// IsReadOnlyWorkstreamTool reports whether name is one of the Workstream
// server's read-only query tools (list_agents, list_tasks, read_task).
func IsReadOnlyWorkstreamTool(name string) bool {
	server, tool := ToolName(name)
	return isWorkstreamServer(server) && readOnlyWorkstreamTools[tool]
}

// IsExplorationTool reports whether name is a low-noise read-only tool whose
// calls may be folded into an Activity Summary: reading files, searching,
// listing directories, reading the web, read-only search or web-fetch MCP
// tools, and the Workstream server's read-only queries. Unknown and write MCP
// tools are never exploration tools, so they stay on rows of their own.
func IsExplorationTool(name string) bool {
	switch name {
	case "Read", "Grep", "Glob", "LS", "WebSearch", "FetchUrl", "WebFetch":
		return true
	}
	return IsReadOnlyWebTool(name) || IsReadOnlyWorkstreamTool(name)
}

// IsMetadataTool reports whether name is a quiet metadata call that may sit
// inside an exploration Script without making it standalone and without
// adding a count to the Activity Summary.
func IsMetadataTool(name string) bool {
	switch name {
	case "ToolSearch", "TodoWrite":
		return true
	}
	return false
}

// IsLowNoiseTool reports whether name may fold into an Activity Summary:
// read-only exploration plus quiet metadata calls.
func IsLowNoiseTool(name string) bool {
	return IsExplorationTool(name) || IsMetadataTool(name)
}

// IsSearchTool reports whether name is a search or web-read call counted as a
// search in an Activity Summary.
func IsSearchTool(name string) bool {
	switch name {
	case "Grep", "Glob", "LS", "WebSearch", "FetchUrl", "WebFetch":
		return true
	}
	return IsReadOnlyWebTool(name)
}

// readOnlyWebTools are the exact tool names accepted as read-only web
// search, fetch and reader tools. Unknown suffixes or extra verbs are never
// accepted, so mutating or exporting tools cannot be folded by mistake.
var readOnlyWebTools = map[string]bool{
	"web_search":              true,
	"web_search_exa":          true,
	"web_search_advanced_exa": true,
	"web_fetch":               true,
	"web_fetch_exa":           true,
	"web_reader":              true,
	"metaso_web_search":       true,
	"metaso_web_reader":       true,
	"fetch_url":               true,
}

// IsReadOnlyWebTool reports whether name is a known read-only web search,
// fetch or reader MCP tool. A server prefix (server__tool, server___tool or
// mcp__server__tool) is stripped before matching the exact tool name.
func IsReadOnlyWebTool(name string) bool {
	normalized := strings.ReplaceAll(strings.ReplaceAll(strings.ToLower(name), "___", "__"), "-", "_")
	parts := strings.Split(normalized, "__")
	for i := range parts {
		if readOnlyWebTools[strings.Join(parts[i:], "__")] {
			return true
		}
	}
	return false
}

// IsEditTool reports whether name changes an existing file or removes one.
func IsEditTool(name string) bool {
	switch name {
	case "Edit", "Write", "Delete", "ApplyPatch":
		return true
	}
	return false
}

// IsCreateTool reports whether name creates a file.
func IsCreateTool(name string) bool { return name == "Create" }

// IsCommandTool reports whether name runs a shell command.
func IsCommandTool(name string) bool { return name == "Execute" }

// ScriptSection is one commented phase of a Script program: its comment,
// kept as written with its // or /* */ marks, and the tool calls the program
// makes in it in source order (a tool may appear more than once).
type ScriptSection struct {
	Comment string
	Tools   []string
	// ToolPaths aligns with Tools when any call uses a multi-segment path:
	// its normalized nested call name (`exa__web_search_exa`,
	// `mcp__exa__web_search_exa`).
	ToolPaths []string
	// Repeat reports that a call in this section sits inside a loop.
	Repeat bool
}

// ScriptCallSection is a ScriptSection with the nested calls mapped to it.
type ScriptCallSection struct {
	Comment string
	// Tools are the section's tool names, unique, in source order.
	Tools []string
	Calls []*ToolCall
}

// ScriptSections reads the commented phases of a Script program: a comment
// (line comments or a block comment, consecutive comments joined into one
// line) opens a section, and the tools.<Name>( calls after it belong to that
// section, including multi-segment paths such as tools.exa.web_search_exa(
// and tools.mcp.exa.web_search_exa(. Calls before any comment belong to a
// section with no comment. Nothing is executed and no assumption is made
// about loops or branches.
func ScriptSections(call *ToolCall) []ScriptSection {
	script, _, ok := ScriptSource(call)
	if !ok {
		return nil
	}
	var sections []ScriptSection
	var pending []string
	depth := 0
	var loopDepths []int
	openSection := func() *ScriptSection {
		if len(pending) > 0 {
			sections = append(sections, ScriptSection{Comment: joinScriptComments(pending)})
			pending = nil
		}
		if len(sections) == 0 {
			sections = append(sections, ScriptSection{})
		}
		return &sections[len(sections)-1]
	}
	addCall := func(sec *ScriptSection, path string) {
		short, full := scriptToolShortName(path), scriptToolPathName(path)
		sec.Tools = append(sec.Tools, short)
		if sec.ToolPaths != nil {
			sec.ToolPaths = append(sec.ToolPaths, full)
		} else if strings.Contains(full, "__") {
			sec.ToolPaths = make([]string, len(sec.Tools)-1, len(sec.Tools))
			copy(sec.ToolPaths, sec.Tools[:len(sec.Tools)-1])
			sec.ToolPaths = append(sec.ToolPaths, full)
		}
	}
	addCalls := func(line string, repeat bool) {
		matches := toolCallPattern.FindAllStringSubmatch(line, -1)
		if len(matches) == 0 {
			return
		}
		sec := openSection()
		if repeat {
			sec.Repeat = true
		}
		for _, m := range matches {
			addCall(sec, m[1])
		}
	}
	lineStartsLoop := func(line string) bool {
		return strings.Contains(line, "for (") || strings.Contains(line, "for(") ||
			strings.Contains(line, "while (") || strings.Contains(line, "while(") ||
			strings.Contains(line, ".forEach(") || strings.Contains(line, ".map(") ||
			strings.Contains(line, "do {")
	}
	lex := scriptLexState{}
	for _, raw := range strings.Split(script, "\n") {
		line := strings.TrimSpace(raw)
		code := scanScriptLine(line, &lex, &pending)
		if strings.TrimSpace(code) == "" {
			continue
		}
		loopLine := lineStartsLoop(code)
		addCalls(code, len(loopDepths) > 0 || loopLine)
		opens := strings.Count(code, "{")
		closes := strings.Count(code, "}")
		depth += opens - closes
		if opens > closes && loopLine {
			loopDepths = append(loopDepths, depth)
		}
		for len(loopDepths) > 0 && depth < loopDepths[len(loopDepths)-1] {
			loopDepths = loopDepths[:len(loopDepths)-1]
		}
	}
	return sections
}

type scriptPrevToken uint8

const (
	scriptExpectExpr scriptPrevToken = iota
	scriptOperand
)

type scriptTemplateFrame struct {
	inExpr     bool
	braceDepth int
}

type scriptLexState struct {
	quote        byte
	inBlock      bool
	block        []string
	prev         scriptPrevToken
	templates    []scriptTemplateFrame
	parens       []bool
	controlParen bool
	afterDot     bool
}

func (st *scriptLexState) inTemplateText() bool {
	return len(st.templates) > 0 && !st.templates[len(st.templates)-1].inExpr
}

func (st *scriptLexState) clearControlParen() {
	st.controlParen = false
}

func scriptPrefixKeyword(id string) bool {
	switch id {
	case "return", "else", "case", "throw", "do", "in", "of", "typeof", "void",
		"delete", "await", "yield", "new", "instanceof":
		return true
	}
	return false
}

func scriptControlKeyword(id string) bool {
	switch id {
	case "if", "while", "for", "with":
		return true
	}
	return false
}

func isScriptIdentStart(c byte) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func isScriptIdentPart(c byte) bool {
	return isScriptIdentStart(c) || c >= '0' && c <= '9'
}

func isScriptNumberPart(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '.'
}

// scanScriptLine removes comments and masks string, template and regex
// literal contents with spaces, so comment markers inside them are ignored
// and fake tool calls inside strings are not extracted. It tracks the
// previous token to tell division from a regex literal, and keeps template
// interpolation expressions unmasked so real calls inside them are found.
// Single and double quotes end at the newline; template literals keep their
// state across lines.
func scanScriptLine(line string, st *scriptLexState, pending *[]string) string {
	var out strings.Builder
	i := 0
	if st.inBlock {
		if end := strings.Index(line, "*/"); end >= 0 {
			if text := strings.TrimSpace(line[:end]); text != "" {
				st.block = append(st.block, text)
			}
			if len(st.block) > 0 {
				*pending = append(*pending, "/* "+collapseSpace(strings.Join(st.block, " "))+" */")
			}
			st.inBlock, st.block = false, nil
			i = end + 2
		} else {
			if text := strings.TrimSpace(line); text != "" {
				st.block = append(st.block, text)
			}
			return ""
		}
	}
	st.prev = scriptExpectExpr
	for i < len(line) {
		c := line[i]
		if st.inTemplateText() {
			switch {
			case c == '\\':
				out.WriteString("  ")
				i += 2
			case c == '`':
				st.templates = st.templates[:len(st.templates)-1]
				out.WriteByte(' ')
				i++
				st.prev = scriptOperand
				st.afterDot = false
			case c == '$' && i+1 < len(line) && line[i+1] == '{':
				frame := &st.templates[len(st.templates)-1]
				frame.inExpr = true
				frame.braceDepth = 0
				out.WriteString("  ")
				i += 2
				st.prev = scriptExpectExpr
				st.afterDot = false
			default:
				out.WriteByte(' ')
				i++
			}
			continue
		}
		if st.quote != 0 {
			if c == '\\' {
				out.WriteString("  ")
				i += 2
				continue
			}
			if c == st.quote {
				st.quote = 0
				st.prev = scriptOperand
			}
			out.WriteByte(' ')
			i++
			continue
		}
		switch {
		case c == ' ' || c == '\t' || c == '\r':
			out.WriteByte(c)
			i++
		case c == '\'' || c == '"':
			st.quote = c
			st.clearControlParen()
			st.afterDot = false
			out.WriteByte(' ')
			i++
		case c == '`':
			st.templates = append(st.templates, scriptTemplateFrame{})
			st.clearControlParen()
			st.afterDot = false
			out.WriteByte(' ')
			i++
		case c == '/' && i+1 < len(line) && line[i+1] == '/':
			*pending = append(*pending, collapseSpace(strings.TrimSpace(line[i:])))
			i = len(line)
		case c == '/' && i+1 < len(line) && line[i+1] == '*':
			rest := line[i+2:]
			if end := strings.Index(rest, "*/"); end >= 0 {
				if text := strings.TrimSpace(rest[:end]); text != "" {
					*pending = append(*pending, "/* "+collapseSpace(text)+" */")
				}
				i += 2 + end + 2
			} else {
				st.inBlock = true
				if text := strings.TrimSpace(rest); text != "" {
					st.block = append(st.block, text)
				}
				i = len(line)
			}
		case c == '/':
			st.clearControlParen()
			st.afterDot = false
			if st.prev == scriptExpectExpr {
				if end, ok := scanRegexLiteral(line, i); ok {
					for k := i; k < end; k++ {
						out.WriteByte(' ')
					}
					i = end
					st.prev = scriptOperand
					continue
				}
			}
			out.WriteByte(c)
			i++
			st.prev = scriptExpectExpr
		case isScriptIdentStart(c):
			j := i + 1
			for j < len(line) && isScriptIdentPart(line[j]) {
				j++
			}
			id := line[i:j]
			out.WriteString(id)
			i = j
			isProperty := st.afterDot
			st.afterDot = false
			if isProperty {
				st.clearControlParen()
				st.prev = scriptOperand
				continue
			}
			if scriptControlKeyword(id) {
				st.controlParen = true
				st.prev = scriptExpectExpr
				continue
			}
			if !(st.controlParen && id == "await") {
				st.clearControlParen()
			}
			if scriptPrefixKeyword(id) {
				st.prev = scriptExpectExpr
			} else {
				st.prev = scriptOperand
			}
		case c >= '0' && c <= '9':
			j := i + 1
			for j < len(line) && isScriptNumberPart(line[j]) {
				j++
			}
			out.WriteString(line[i:j])
			i = j
			st.clearControlParen()
			st.afterDot = false
			st.prev = scriptOperand
		case c == '(':
			isControl := st.controlParen
			st.controlParen = false
			st.afterDot = false
			st.parens = append(st.parens, isControl)
			out.WriteByte(c)
			i++
			st.prev = scriptExpectExpr
		case c == ')':
			isControl := false
			if n := len(st.parens); n > 0 {
				isControl = st.parens[n-1]
				st.parens = st.parens[:n-1]
			}
			out.WriteByte(c)
			i++
			st.clearControlParen()
			st.afterDot = false
			if isControl {
				st.prev = scriptExpectExpr
			} else {
				st.prev = scriptOperand
			}
		case c == '[':
			out.WriteByte(c)
			i++
			st.clearControlParen()
			st.afterDot = false
			st.prev = scriptExpectExpr
		case c == ']':
			out.WriteByte(c)
			i++
			st.clearControlParen()
			st.afterDot = false
			st.prev = scriptOperand
		case c == '{':
			if len(st.templates) > 0 && st.templates[len(st.templates)-1].inExpr {
				st.templates[len(st.templates)-1].braceDepth++
			}
			out.WriteByte(c)
			i++
			st.clearControlParen()
			st.afterDot = false
			st.prev = scriptExpectExpr
		case c == '}':
			if len(st.templates) > 0 && st.templates[len(st.templates)-1].inExpr {
				frame := &st.templates[len(st.templates)-1]
				if frame.braceDepth > 0 {
					frame.braceDepth--
					out.WriteByte(c)
					i++
					st.prev = scriptOperand
				} else {
					frame.inExpr = false
					out.WriteByte(' ')
					i++
				}
			} else {
				out.WriteByte(c)
				i++
				st.prev = scriptOperand
			}
			st.clearControlParen()
			st.afterDot = false
		case (c == '+' || c == '-') && i+1 < len(line) && line[i+1] == c:
			out.WriteString(line[i : i+2])
			i += 2
			st.clearControlParen()
			st.afterDot = false
			if st.prev != scriptOperand {
				st.prev = scriptExpectExpr
			}
		default:
			out.WriteByte(c)
			i++
			st.clearControlParen()
			st.afterDot = c == '.'
			st.prev = scriptExpectExpr
		}
	}
	if st.quote == '\'' || st.quote == '"' {
		st.quote = 0
	}
	return out.String()
}

func scanRegexLiteral(line string, start int) (end int, ok bool) {
	inClass := false
	for i := start + 1; i < len(line); i++ {
		c := line[i]
		if c == '\\' {
			i++
			continue
		}
		if c == '[' {
			inClass = true
			continue
		}
		if c == ']' {
			inClass = false
			continue
		}
		if c == '/' && !inClass {
			end = i + 1
			for end < len(line) {
				f := line[end]
				if f >= 'a' && f <= 'z' || f >= 'A' && f <= 'Z' {
					end++
					continue
				}
				break
			}
			return end, true
		}
	}
	return 0, false
}

func collapseSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// joinScriptComments merges consecutive comments into one line, keeping the
// // prefix of the first and joining what follows without repeating it.
func joinScriptComments(comments []string) string {
	first := comments[0]
	if !strings.HasPrefix(first, "//") {
		return strings.Join(comments, " ")
	}
	var b strings.Builder
	b.WriteString(first)
	for _, c := range comments[1:] {
		if rest, ok := strings.CutPrefix(c, "//"); ok {
			if rest = strings.TrimSpace(rest); rest != "" {
				b.WriteString(" ")
				b.WriteString(rest)
			}
		} else {
			b.WriteString(" ")
			b.WriteString(c)
		}
	}
	return b.String()
}

func uniqueToolNames(tools []string) []string {
	out := make([]string, 0, len(tools))
	seen := map[string]bool{}
	for _, t := range tools {
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

func normalizeScriptCallName(name string) string {
	name = strings.ReplaceAll(name, "___", "__")
	name = strings.ReplaceAll(name, "-", "_")
	return strings.TrimPrefix(name, "mcp__")
}

func sectionToolAt(s ScriptSection, i int) (tool, path string) {
	tool = s.Tools[i]
	if i < len(s.ToolPaths) {
		path = s.ToolPaths[i]
	} else {
		path = tool
	}
	return tool, path
}

func toolMatchesName(sectionTool, sectionPath, callName string) bool {
	if sectionTool == callName {
		return true
	}
	if normalizeScriptCallName(sectionPath) == normalizeScriptCallName(callName) {
		return true
	}
	// A multi-segment path names one server's tool; never fall back to its
	// bare short name, or another server's same-named tool would match.
	if sectionPath != sectionTool {
		return false
	}
	_, tool := ToolName(callName)
	return tool == sectionTool
}

func sectionHasTool(s ScriptSection, callName string) bool {
	for i := range s.Tools {
		tool, path := sectionToolAt(s, i)
		if toolMatchesName(tool, path, callName) {
			return true
		}
	}
	return false
}

func sectionNextMatches(s ScriptSection, next int, callName string) bool {
	if next >= len(s.Tools) {
		return false
	}
	tool, path := sectionToolAt(s, next)
	return toolMatchesName(tool, path, callName)
}

// walkScriptCalls maps a Script's nested calls, in arrival order, onto the
// sections of sections, calling each for every mapped call. It prefers the
// next section whose next expected call matches, stays in the current section
// for loops that repeat a tool, and falls back to any section containing the
// tool. Calls it cannot map are returned in unknown, for the caller to show
// under the tool's own name.
func walkScriptCalls(call *ToolCall, sections []ScriptSection, each func(section int, nested *ToolCall)) (unknown []*ToolCall) {
	next := make([]int, len(sections))
	var remaining map[string]int
	for _, s := range sections {
		if s.Repeat {
			remaining = make(map[string]int, min(len(sections)+1, 8))
			for _, nested := range call.Nested {
				remaining[nested.Use.Name]++
			}
			break
		}
	}
	laterExpects := func(after int, name string) int {
		n := 0
		for j := after + 1; j < len(sections); j++ {
			for i := range sections[j].Tools {
				tool, path := sectionToolAt(sections[j], i)
				if toolMatchesName(tool, path, name) {
					n++
				}
			}
		}
		return n
	}
	cur := -1
	for _, nested := range call.Nested {
		name := nested.Use.Name
		picked := -1
		if cur >= 0 && sectionNextMatches(sections[cur], next[cur], name) {
			picked = cur
		}
		if picked < 0 && cur >= 0 && sections[cur].Repeat && next[cur] >= len(sections[cur].Tools) && sectionHasTool(sections[cur], name) {
			// A loop repeats the same tool; stay in it unless the remaining
			// calls are only what later sections still expect for this tool.
			if need := laterExpects(cur, name); need == 0 || remaining[name] > need {
				picked = cur
			}
		}
		if picked < 0 {
			for j := cur + 1; j < len(sections); j++ {
				if sectionNextMatches(sections[j], next[j], name) {
					picked = j
					break
				}
			}
		}
		if picked < 0 {
			for j := cur + 1; j < len(sections); j++ {
				if sectionHasTool(sections[j], name) {
					picked = j
					break
				}
			}
		}
		if picked < 0 && cur >= 0 && sectionHasTool(sections[cur], name) {
			picked = cur
		}
		if picked < 0 {
			for j := 0; j <= cur && j < len(sections); j++ {
				if sectionHasTool(sections[j], name) {
					picked = j
					break
				}
			}
		}
		if picked < 0 {
			unknown = append(unknown, nested)
			if remaining != nil {
				remaining[name]--
			}
			continue
		}
		if each != nil {
			each(picked, nested)
		}
		if next[picked] < len(sections[picked].Tools) {
			next[picked]++
		}
		cur = picked
		if remaining != nil {
			remaining[name]--
		}
	}
	return unknown
}

// MapScriptSections maps a Script's nested calls, in arrival order, onto the
// sections of sections.
func MapScriptSections(call *ToolCall, sections []ScriptSection) (mapped []ScriptCallSection, unknown []*ToolCall) {
	views := make([]ScriptCallSection, len(sections))
	for i, s := range sections {
		views[i].Comment = s.Comment
		views[i].Tools = uniqueToolNames(s.Tools)
	}
	unknown = walkScriptCalls(call, sections, func(section int, nested *ToolCall) {
		views[section].Calls = append(views[section].Calls, nested)
	})
	out := make([]ScriptCallSection, 0, len(views))
	for _, v := range views {
		if len(v.Calls) > 0 {
			out = append(out, v)
		}
	}
	return out, unknown
}

// ScriptSectionComment returns the comment of the section the Script's latest
// nested call maps to, without building the mapped call lists.
func ScriptSectionComment(call *ToolCall, sections []ScriptSection) string {
	if len(sections) == 0 {
		return ""
	}
	if len(call.Nested) == 0 {
		return sections[0].Comment
	}
	last := call.Nested[len(call.Nested)-1]
	comment := ""
	walkScriptCalls(call, sections, func(section int, nested *ToolCall) {
		if nested == last {
			comment = sections[section].Comment
		}
	})
	return comment
}

// MapScriptCalls is MapScriptSections with the sections read from call.
func MapScriptCalls(call *ToolCall) (mapped []ScriptCallSection, unknown []*ToolCall) {
	return MapScriptSections(call, ScriptSections(call))
}

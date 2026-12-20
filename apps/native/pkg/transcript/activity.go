package transcript

import "strings"

// IsExplorationTool reports whether name is a low-noise read-only tool whose
// calls may be folded into an Activity Summary: reading files, searching,
// listing directories, reading the web, and read-only search or web-fetch MCP
// tools. Unknown and write MCP tools are never exploration tools, so they
// stay on rows of their own.
func IsExplorationTool(name string) bool {
	switch name {
	case "Read", "Grep", "Glob", "LS", "WebSearch", "FetchUrl", "WebFetch":
		return true
	}
	return IsReadOnlyWebTool(name)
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

// IsReadOnlyWebTool reports whether name is a read-only web search, fetch or
// reader MCP tool, matched by its web/search/fetch/reader words and never by
// names that also carry a write, send, execute or other mutating verb.
func IsReadOnlyWebTool(name string) bool {
	tokens := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return r == '_' || r == '-' || r == '.' || r == '/' || r == ' '
	})
	web, action := false, false
	for _, token := range tokens {
		switch token {
		case "write", "send", "execute", "exec", "delete", "remove", "create", "update", "insert", "put", "post",
			"patch", "edit", "append", "upload", "submit", "save", "publish", "comment", "reply", "message",
			"add", "set", "modify", "install", "shell", "command", "run", "kill", "stop", "start", "launch":
			return false
		case "web":
			web = true
		case "search", "fetch", "reader":
			action = true
		}
	}
	return web && action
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
	var block []string
	inBlock := false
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
	var quote byte
	for _, raw := range strings.Split(script, "\n") {
		line := strings.TrimSpace(raw)
		if inBlock {
			if end := strings.Index(line, "*/"); end >= 0 {
				if text := strings.TrimSpace(line[:end]); text != "" {
					block = append(block, text)
				}
				inBlock = false
				if len(block) > 0 {
					pending = append(pending, "/* "+collapseSpace(strings.Join(block, " "))+" */")
				}
				block = nil
				line = strings.TrimSpace(line[end+2:])
				quote = 0
			} else {
				if line != "" {
					block = append(block, line)
				}
				continue
			}
		}
		for {
			start, lineComment := findScriptComment(line, &quote)
			if start < 0 {
				break
			}
			before := strings.TrimSpace(line[:start])
			if before != "" {
				addCalls(before, len(loopDepths) > 0 || lineStartsLoop(before))
			}
			if lineComment {
				pending = append(pending, collapseSpace(strings.TrimSpace(line[start:])))
				line = ""
				break
			}
			rest := line[start+2:]
			if end := strings.Index(rest, "*/"); end >= 0 {
				if text := strings.TrimSpace(rest[:end]); text != "" {
					pending = append(pending, "/* "+collapseSpace(text)+" */")
				}
				line = strings.TrimSpace(rest[end+2:])
				quote = 0
				continue
			}
			if text := strings.TrimSpace(rest); text != "" {
				block = append(block, text)
			}
			inBlock = true
			line = ""
			break
		}
		if line != "" {
			loopLine := lineStartsLoop(line)
			addCalls(line, len(loopDepths) > 0 || loopLine)
			opens := strings.Count(line, "{")
			closes := strings.Count(line, "}")
			depth += opens - closes
			if opens > closes && loopLine {
				loopDepths = append(loopDepths, depth)
			}
			for len(loopDepths) > 0 && depth < loopDepths[len(loopDepths)-1] {
				loopDepths = loopDepths[:len(loopDepths)-1]
			}
		}
	}
	return sections
}

// findScriptComment finds the next // or /* outside a quoted string in line,
// keeping quote state across lines for template literals. It reports -1 when
// the line has no comment start.
func findScriptComment(line string, quote *byte) (start int, lineComment bool) {
	for i := 0; i < len(line); i++ {
		c := line[i]
		if *quote != 0 {
			if c == '\\' {
				i++
				continue
			}
			if c == *quote {
				*quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"', '`':
			*quote = c
		case '/':
			if i+1 < len(line) {
				switch line[i+1] {
				case '/':
					return i, true
				case '*':
					return i, false
				}
			}
		}
	}
	return -1, false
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
	return strings.ReplaceAll(name, "___", "__")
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

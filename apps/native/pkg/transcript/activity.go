package transcript

import "strings"

// IsExplorationTool reports whether name is a low-noise read-only tool whose
// calls may be folded into an Activity Summary: reading files, searching,
// listing directories and reading the web. Unknown and MCP tools are never
// exploration tools, so they stay on rows of their own.
func IsExplorationTool(name string) bool {
	switch name {
	case "Read", "Grep", "Glob", "LS", "WebSearch", "FetchUrl", "WebFetch":
		return true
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
// section. Calls before any comment belong to a section with no comment.
// Nothing is executed and no assumption is made about loops or branches.
func ScriptSections(call *ToolCall) []ScriptSection {
	script, _, ok := ScriptSource(call)
	if !ok {
		return nil
	}
	var sections []ScriptSection
	var pending []string
	var block []string
	inBlock := false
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
	addCalls := func(line string) {
		matches := toolCallPattern.FindAllStringSubmatch(line, -1)
		if len(matches) == 0 {
			return
		}
		sec := openSection()
		for _, m := range matches {
			name := m[1]
			if m[2] != "" {
				name = m[2]
			}
			sec.Tools = append(sec.Tools, name)
		}
	}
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
			} else {
				if line != "" {
					block = append(block, line)
				}
				continue
			}
		}
		for {
			if strings.HasPrefix(line, "//") {
				pending = append(pending, collapseSpace(line))
				line = ""
				break
			}
			start := strings.Index(line, "/*")
			if start < 0 {
				break
			}
			before := strings.TrimSpace(line[:start])
			if before != "" {
				addCalls(before)
			}
			rest := line[start+2:]
			if end := strings.Index(rest, "*/"); end >= 0 {
				if text := strings.TrimSpace(rest[:end]); text != "" {
					pending = append(pending, "/* "+collapseSpace(text)+" */")
				}
				line = strings.TrimSpace(rest[end+2:])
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
			addCalls(line)
		}
	}
	return sections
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

func toolMatchesName(sectionTool, callName string) bool {
	if sectionTool == callName {
		return true
	}
	_, tool := ToolName(callName)
	return tool == sectionTool
}

func sectionHasTool(tools []string, callName string) bool {
	for _, t := range tools {
		if toolMatchesName(t, callName) {
			return true
		}
	}
	return false
}

// MapScriptCalls maps a Script's nested calls, in arrival order, onto the
// sections of sections. It prefers the next section whose next expected call
// matches, stays in the current section for loops that repeat a tool, and
// falls back to any section containing the tool. Calls it cannot map are
// returned in unknown, for the caller to show under the tool's own name.
func MapScriptSections(call *ToolCall, sections []ScriptSection) (mapped []ScriptCallSection, unknown []*ToolCall) {
	views := make([]ScriptCallSection, len(sections))
	next := make([]int, len(sections))
	for i, s := range sections {
		views[i].Comment = s.Comment
		views[i].Tools = uniqueToolNames(s.Tools)
	}
	cur := -1
	for _, nested := range call.Nested {
		name := nested.Use.Name
		picked := -1
		if cur >= 0 && next[cur] < len(sections[cur].Tools) && toolMatchesName(sections[cur].Tools[next[cur]], name) {
			picked = cur
		}
		if picked < 0 {
			for j := cur + 1; j < len(sections); j++ {
				if next[j] < len(sections[j].Tools) && toolMatchesName(sections[j].Tools[next[j]], name) {
					picked = j
					break
				}
			}
		}
		if picked < 0 {
			for j := cur + 1; j < len(sections); j++ {
				if sectionHasTool(sections[j].Tools, name) {
					picked = j
					break
				}
			}
		}
		if picked < 0 && cur >= 0 && sectionHasTool(sections[cur].Tools, name) {
			picked = cur
		}
		if picked < 0 {
			for j := 0; j <= cur && j < len(sections); j++ {
				if sectionHasTool(sections[j].Tools, name) {
					picked = j
					break
				}
			}
		}
		if picked < 0 {
			unknown = append(unknown, nested)
			continue
		}
		views[picked].Calls = append(views[picked].Calls, nested)
		if next[picked] < len(sections[picked].Tools) {
			next[picked]++
		}
		cur = picked
	}
	out := make([]ScriptCallSection, 0, len(views))
	for _, v := range views {
		if len(v.Calls) > 0 {
			out = append(out, v)
		}
	}
	return out, unknown
}

// MapScriptCalls is MapScriptSections with the sections read from call.
func MapScriptCalls(call *ToolCall) (mapped []ScriptCallSection, unknown []*ToolCall) {
	return MapScriptSections(call, ScriptSections(call))
}

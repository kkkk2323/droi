package transcript

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const (
	patchUpdatePrefix = "*** Update File: "
	patchAddPrefix    = "*** Add File: "
	patchDeletePrefix = "*** Delete File: "
	patchMovePrefix   = "*** Move to: "
)

var unifiedHunkRe = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@`)

type patchFileEntry struct {
	Op     string // "update", "add", "delete"
	Path   string
	MoveTo string
	Lines  []DiffLine
}

// isApplyPatch reports whether call is an ApplyPatch tool call (or carries a
// `*** Begin Patch` payload in `input`).
func isApplyPatch(c *ToolCall) bool {
	if c == nil {
		return false
	}
	server, name := ToolName(c.Use.Name)
	if server == "" && name == "ApplyPatch" {
		return true
	}
	raw, _ := c.Input["input"].(string)
	return strings.HasPrefix(strings.TrimSpace(raw), "*** Begin Patch")
}

func applyPatchInput(c *ToolCall) string {
	if c == nil {
		return ""
	}
	if s, ok := c.Input["input"].(string); ok {
		return s
	}
	if s, ok := c.Input["patch"].(string); ok {
		return s
	}
	return ""
}

// parseApplyPatchFiles extracts file entries and hunk lines from a
// `*** Begin Patch` payload.
func parseApplyPatchFiles(patch string) []patchFileEntry {
	var files []patchFileEntry
	var cur *patchFileEntry
	inBody := false
	addLineNo := 0

	flush := func() {
		if cur != nil {
			files = append(files, *cur)
			cur = nil
		}
	}

	for _, rawLine := range strings.Split(strings.ReplaceAll(patch, "\r\n", "\n"), "\n") {
		switch {
		case rawLine == "*** Begin Patch":
			continue
		case rawLine == "*** End Patch":
			flush()
			return files
		case strings.HasPrefix(rawLine, patchUpdatePrefix):
			flush()
			cur = &patchFileEntry{Op: "update", Path: strings.TrimSpace(strings.TrimPrefix(rawLine, patchUpdatePrefix))}
			inBody = false
		case strings.HasPrefix(rawLine, patchAddPrefix):
			flush()
			cur = &patchFileEntry{Op: "add", Path: strings.TrimSpace(strings.TrimPrefix(rawLine, patchAddPrefix))}
			inBody = true
			addLineNo = 0
		case strings.HasPrefix(rawLine, patchDeletePrefix):
			flush()
			cur = &patchFileEntry{Op: "delete", Path: strings.TrimSpace(strings.TrimPrefix(rawLine, patchDeletePrefix))}
			inBody = false
		case strings.HasPrefix(rawLine, patchMovePrefix) && cur != nil:
			cur.MoveTo = strings.TrimSpace(strings.TrimPrefix(rawLine, patchMovePrefix))
		case strings.HasPrefix(rawLine, "@@") && cur != nil:
			inBody = true
		case rawLine == "*** End of File":
			continue
		case cur != nil && inBody:
			if len(rawLine) == 0 {
				continue
			}
			switch rawLine[0] {
			case '+':
				line := DiffLine{Type: "added", Content: rawLine[1:]}
				if cur.Op == "add" {
					addLineNo++
					line.New = addLineNo
				}
				cur.Lines = append(cur.Lines, line)
			case '-':
				cur.Lines = append(cur.Lines, DiffLine{Type: "removed", Content: rawLine[1:]})
			case ' ':
				cur.Lines = append(cur.Lines, DiffLine{Type: "unchanged", Content: rawLine[1:]})
			}
		}
	}
	flush()
	return files
}

func formatPatchFileLabel(f patchFileEntry) string {
	if f.MoveTo != "" && f.MoveTo != f.Path {
		return f.Path + " → " + f.MoveTo
	}
	return f.Path
}

// applyPatchSummaryParts returns clean file-path summary parts for an
// ApplyPatch call, matching Edit's single-line file display instead of
// leaking `input: *** Begin Patch`.
func applyPatchSummaryParts(c *ToolCall) []SummaryPart {
	files := parseApplyPatchFiles(applyPatchInput(c))
	if len(files) == 0 {
		return nil
	}
	if len(files) == 1 {
		return []SummaryPart{{Value: firstLine(formatPatchFileLabel(files[0]), 120)}}
	}
	first := firstLine(formatPatchFileLabel(files[0]), 80)
	return []SummaryPart{{Value: fmt.Sprintf("%s (+%d)", first, len(files)-1)}}
}

// applyPatchInputText returns the affected file paths of an ApplyPatch call,
// one per line, for the expanded detail header.
func applyPatchInputText(c *ToolCall) string {
	files := parseApplyPatchFiles(applyPatchInput(c))
	if len(files) == 0 {
		return ""
	}
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, formatPatchFileLabel(f))
	}
	return strings.Join(paths, "\n")
}

// parseUnifiedDiffLines converts a standard unified diff string (with @@
// line-number headers, as emitted by ApplyPatch's persisted result) into
// numbered DiffLines.
func parseUnifiedDiffLines(unified string) []DiffLine {
	var lines []DiffLine
	oldNo, newNo := 0, 0
	inHunk := false
	for _, rawLine := range strings.Split(strings.ReplaceAll(unified, "\r\n", "\n"), "\n") {
		if m := unifiedHunkRe.FindStringSubmatch(rawLine); m != nil {
			oldNo, _ = strconv.Atoi(m[1])
			newNo, _ = strconv.Atoi(m[2])
			inHunk = true
			continue
		}
		if !inHunk {
			continue
		}
		if strings.HasPrefix(rawLine, `\ No newline`) {
			continue
		}
		if len(rawLine) == 0 {
			continue
		}
		switch rawLine[0] {
		case '+':
			lines = append(lines, DiffLine{Type: "added", Content: rawLine[1:], New: newNo})
			newNo++
		case '-':
			lines = append(lines, DiffLine{Type: "removed", Content: rawLine[1:], Old: oldNo})
			oldNo++
		case ' ':
			lines = append(lines, DiffLine{Type: "unchanged", Content: rawLine[1:], Old: oldNo, New: newNo})
			oldNo++
			newNo++
		}
	}
	return lines
}

// ParseApplyPatchResult reads the Daemon's ApplyPatch JSON result (containing
// `files[]` or top-level `diff` / `content`) into a numbered Diff.
func ParseApplyPatchResult(text string) *Diff {
	if !strings.HasPrefix(text, "{") {
		return nil
	}
	if !strings.Contains(text, `"diff"`) && !strings.Contains(text, `"files"`) && !strings.Contains(text, `"display_operation"`) {
		return nil
	}
	type fileChange struct {
		FilePath         string `json:"file_path"`
		DisplayOperation string `json:"display_operation"`
		Diff             string `json:"diff"`
		Content          string `json:"content"`
	}
	var parsed struct {
		FilePath         string       `json:"file_path"`
		DisplayOperation string       `json:"display_operation"`
		Diff             string       `json:"diff"`
		Content          string       `json:"content"`
		Files            []fileChange `json:"files"`
	}
	if json.Unmarshal([]byte(text), &parsed) != nil {
		return nil
	}
	entries := parsed.Files
	if len(entries) == 0 && (parsed.Diff != "" || (parsed.DisplayOperation == "create" && parsed.Content != "")) {
		entries = []fileChange{{
			FilePath:         parsed.FilePath,
			DisplayOperation: parsed.DisplayOperation,
			Diff:             parsed.Diff,
			Content:          parsed.Content,
		}}
	}
	if len(entries) == 0 {
		return nil
	}
	d := &Diff{Lines: []DiffLine{}}
	multi := len(entries) > 1
	for _, f := range entries {
		var fileLines []DiffLine
		switch {
		case f.Diff != "":
			fileLines = parseUnifiedDiffLines(f.Diff)
		case f.DisplayOperation == "create" && f.Content != "":
			content := strings.TrimSuffix(strings.ReplaceAll(f.Content, "\r\n", "\n"), "\n")
			for i, line := range strings.Split(content, "\n") {
				fileLines = append(fileLines, DiffLine{Type: "added", Content: line, New: i + 1})
			}
		}
		if len(fileLines) == 0 {
			continue
		}
		if multi && f.FilePath != "" {
			d.Lines = append(d.Lines, DiffLine{Type: "header", Content: f.FilePath})
		}
		for _, l := range fileLines {
			d.add(l)
		}
	}
	if len(d.Lines) == 0 {
		return nil
	}
	return d
}

// ApplyPatchInputDiff builds a Diff directly from an ApplyPatch call's
// `*** Begin Patch` input when no numbered result diff is available yet.
func ApplyPatchInputDiff(c *ToolCall) *Diff {
	if !isApplyPatch(c) {
		return nil
	}
	files := parseApplyPatchFiles(applyPatchInput(c))
	if len(files) == 0 {
		return nil
	}
	d := &Diff{Lines: []DiffLine{}}
	multi := len(files) > 1
	for _, f := range files {
		if len(f.Lines) == 0 {
			continue
		}
		if multi && f.Path != "" {
			d.Lines = append(d.Lines, DiffLine{Type: "header", Content: formatPatchFileLabel(f)})
		}
		for _, l := range f.Lines {
			d.add(l)
		}
	}
	if len(d.Lines) == 0 {
		return nil
	}
	return d
}

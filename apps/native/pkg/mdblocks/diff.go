package mdblocks

import (
	"strconv"
	"strings"
)

// DiffHunk is one hunk of a unified diff.
type DiffHunk struct {
	OldStart, OldLines int
	NewStart, NewLines int
	Section            string
	Lines              []string
}

// DiffFile is one file of a unified diff.
type DiffFile struct {
	Index   int
	OldName string
	NewName string
	OldMode string
	NewMode string
	Binary  bool
	Hunks   []DiffHunk
	Added   int
	Deleted int
	Key     string
	// FallbackName is the meta file= hint when the patch names no file.
	FallbackName string
}

// DisplayName is the file's name for its header: "old → new" for a rename.
func (f DiffFile) DisplayName() string {
	switch {
	case f.OldName != "" && f.NewName != "" && f.OldName != f.NewName:
		return f.OldName + " → " + f.NewName
	case f.NewName != "":
		return f.NewName
	case f.OldName != "":
		return f.OldName
	default:
		return f.FallbackName
	}
}

// DiffData is a diff block's parsed content.
type DiffData struct {
	Title      string
	Files      []DiffFile
	Added      int
	Deleted    int
	Recognized bool
	Key        string
}

// ParseDiff reads a unified diff, tolerating a stream that stops mid-hunk
// or mid-header. Non-diff text is left Recognized false so the caller can
// fall back to a code block.
func ParseDiff(info, code string) DiffData {
	meta := ParseMeta(info)
	d := DiffData{Title: MetaString(meta, "title", "")}
	fallback := MetaString(meta, "file", "")
	if strings.TrimSpace(code) == "" {
		d.Key = diffKey(d)
		return d
	}
	lines := strings.Split(strings.ReplaceAll(code, "\r\n", "\n"), "\n")
	var files []DiffFile
	var cur *DiffFile
	startFile := func() *DiffFile {
		files = append(files, DiffFile{Index: len(files), FallbackName: fallback})
		return &files[len(files)-1]
	}
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSuffix(lines[i], "\r")
		switch {
		case strings.HasPrefix(line, "diff --git "):
			cur = startFile()
			if a, b, ok := gitNames(line[len("diff --git "):]); ok {
				cur.OldName, cur.NewName = a, b
			}
		case cur != nil && strings.HasPrefix(line, "new file mode "):
			cur.OldName, cur.NewMode = "", strings.TrimPrefix(line, "new file mode ")
		case cur != nil && strings.HasPrefix(line, "deleted file mode "):
			cur.NewName, cur.OldMode = "", strings.TrimPrefix(line, "deleted file mode ")
		case cur != nil && strings.HasPrefix(line, "old mode "):
			cur.OldMode = strings.TrimPrefix(line, "old mode ")
		case cur != nil && strings.HasPrefix(line, "new mode "):
			cur.NewMode = strings.TrimPrefix(line, "new mode ")
		case cur != nil && strings.HasPrefix(line, "rename from "):
			cur.OldName = unquoteName(strings.TrimPrefix(line, "rename from "))
		case cur != nil && strings.HasPrefix(line, "rename to "):
			cur.NewName = unquoteName(strings.TrimPrefix(line, "rename to "))
		case cur != nil && strings.HasPrefix(line, "copy from "):
			cur.OldName = unquoteName(strings.TrimPrefix(line, "copy from "))
		case cur != nil && strings.HasPrefix(line, "copy to "):
			cur.NewName = unquoteName(strings.TrimPrefix(line, "copy to "))
		case cur != nil && (strings.HasPrefix(line, "Binary files ") || line == "GIT binary patch"):
			cur.Binary = true
		case strings.HasPrefix(line, "--- ") && i+1 < len(lines) && strings.HasPrefix(strings.TrimSuffix(lines[i+1], "\r"), "+++ "):
			if cur == nil || len(cur.Hunks) > 0 {
				cur = startFile()
			}
			old := patchName(line[4:], "a/")
			nw := patchName(strings.TrimSuffix(lines[i+1], "\r")[4:], "b/")
			if old != "" || cur.OldName == "" {
				cur.OldName = old
			}
			if nw != "" || cur.NewName == "" {
				cur.NewName = nw
			}
			i++
		case strings.HasPrefix(line, "@@ "):
			if cur == nil {
				cur = startFile()
			}
			h, ok := parseHunkHeader(line)
			if !ok {
				continue
			}
			for i+1 < len(lines) {
				next := strings.TrimSuffix(lines[i+1], "\r")
				if diffBoundary(lines, i+1) {
					break
				}
				if next == "" {
					h.Lines = append(h.Lines, " ")
					i++
					continue
				}
				switch next[0] {
				case ' ', '+', '-', '\\':
					h.Lines = append(h.Lines, next)
					i++
				default:
					goto hunkDone
				}
			}
		hunkDone:
			cur.Hunks = append(cur.Hunks, h)
		}
	}
	if len(files) == 0 {
		if f, ok := simpleDiff(lines, fallback); ok {
			files = append(files, f)
		}
	}
	if len(files) == 0 {
		d.Key = diffKey(d)
		return d
	}
	for i := range files {
		files[i].Index = i
		files[i].FallbackName = fallback
		files[i].Added, files[i].Deleted = countFile(files[i])
		d.Added += files[i].Added
		d.Deleted += files[i].Deleted
		files[i].Key = fileKey(files[i])
	}
	d.Files = files
	d.Recognized = true
	d.Key = diffKey(d)
	return d
}

func diffBoundary(lines []string, i int) bool {
	line := strings.TrimSuffix(lines[i], "\r")
	if strings.HasPrefix(line, "diff --git ") || strings.HasPrefix(line, "@@ ") {
		return true
	}
	if strings.HasPrefix(line, "--- ") && i+1 < len(lines) && strings.HasPrefix(strings.TrimSuffix(lines[i+1], "\r"), "+++ ") {
		return true
	}
	return false
}

func parseHunkHeader(line string) (DiffHunk, bool) {
	var h DiffHunk
	if !strings.HasPrefix(line, "@@ -") {
		return h, false
	}
	end := strings.Index(line[3:], " @@")
	if end < 0 {
		return h, false
	}
	fields := strings.Fields(line[3 : 3+end])
	if len(fields) != 2 || !strings.HasPrefix(fields[0], "-") || !strings.HasPrefix(fields[1], "+") {
		return h, false
	}
	var ok1, ok2 bool
	h.OldStart, h.OldLines, ok1 = hunkRange(fields[0][1:])
	h.NewStart, h.NewLines, ok2 = hunkRange(fields[1][1:])
	if !ok1 || !ok2 {
		return h, false
	}
	h.Section = strings.TrimSpace(line[3+end+3:])
	return h, true
}

func hunkRange(s string) (start, count int, ok bool) {
	parts := strings.SplitN(s, ",", 2)
	v, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, false
	}
	if len(parts) == 1 {
		return v, 1, true
	}
	n, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, false
	}
	return v, n, true
}

func simpleDiff(lines []string, fallback string) (DiffFile, bool) {
	var hunkLines []string
	plus, minus := 0, 0
	for _, raw := range lines {
		line := strings.TrimSuffix(raw, "\r")
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---") {
			continue
		}
		switch line[0] {
		case '+':
			plus++
			hunkLines = append(hunkLines, line)
		case '-':
			minus++
			hunkLines = append(hunkLines, line)
		default:
			if len(hunkLines) > 0 {
				hunkLines = append(hunkLines, " "+line)
			}
		}
	}
	if plus == 0 || (minus == 0 && plus < 2) {
		return DiffFile{}, false
	}
	oldStart, newStart := 1, 1
	oldLines, newLines := 0, 0
	for _, l := range hunkLines {
		switch l[0] {
		case '+':
			newLines++
		case '-':
			oldLines++
		default:
			oldLines++
			newLines++
		}
	}
	f := DiffFile{
		FallbackName: fallback,
		Hunks: []DiffHunk{{
			OldStart: oldStart, OldLines: oldLines,
			NewStart: newStart, NewLines: newLines,
			Lines: hunkLines,
		}},
	}
	return f, true
}

func countFile(f DiffFile) (added, deleted int) {
	for _, h := range f.Hunks {
		for _, l := range h.Lines {
			if l == "" {
				continue
			}
			switch l[0] {
			case '+':
				added++
			case '-':
				deleted++
			}
		}
	}
	return added, deleted
}

func patchName(s, prefix string) string {
	if i := strings.IndexByte(s, '\t'); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(s)
	if s == "/dev/null" {
		return ""
	}
	if uq, err := strconv.Unquote(s); err == nil {
		s = uq
	}
	return strings.TrimPrefix(s, prefix)
}

func unquoteName(s string) string {
	if strings.HasPrefix(s, "\"") {
		if u, err := strconv.Unquote(s); err == nil {
			return u
		}
	}
	return s
}

func gitNames(s string) (string, string, bool) {
	if strings.HasPrefix(s, "\"") {
		q, err := strconv.QuotedPrefix(s)
		if err != nil {
			return "", "", false
		}
		a := unquoteName(q)
		b := unquoteName(strings.TrimPrefix(s[len(q):], " "))
		return strings.TrimPrefix(a, "a/"), strings.TrimPrefix(b, "b/"), true
	}
	if i := strings.Index(s, " \"b/"); i >= 0 {
		return strings.TrimPrefix(s[:i], "a/"), strings.TrimPrefix(unquoteName(s[i+1:]), "b/"), true
	}
	if n := len(s); n%2 == 1 {
		a, b := s[:n/2], s[n/2+1:]
		if strings.TrimPrefix(a, "a/") == strings.TrimPrefix(b, "b/") {
			return strings.TrimPrefix(a, "a/"), strings.TrimPrefix(b, "b/"), true
		}
	}
	if i := strings.Index(s, " b/"); i >= 0 {
		return strings.TrimPrefix(s[:i], "a/"), s[i+3:], true
	}
	return "", "", false
}

func fileKey(f DiffFile) string {
	var b strings.Builder
	b.WriteString(f.OldName)
	b.WriteByte(0x1e)
	b.WriteString(f.NewName)
	b.WriteByte(0x1e)
	b.WriteString(f.OldMode)
	b.WriteByte(0x1e)
	b.WriteString(f.NewMode)
	if f.Binary {
		b.WriteString("|bin")
	}
	for _, h := range f.Hunks {
		b.WriteString("|h")
		b.WriteString(strconv.Itoa(h.OldStart))
		b.WriteByte(',')
		b.WriteString(strconv.Itoa(h.OldLines))
		b.WriteByte(',')
		b.WriteString(strconv.Itoa(h.NewStart))
		b.WriteByte(',')
		b.WriteString(strconv.Itoa(h.NewLines))
		b.WriteByte(0x1e)
		b.WriteString(h.Section)
		for _, l := range h.Lines {
			b.WriteByte(0x1f)
			b.WriteString(l)
		}
	}
	return b.String()
}

func diffKey(d DiffData) string {
	var b strings.Builder
	b.WriteString(d.Title)
	b.WriteByte(0x1e)
	for _, f := range d.Files {
		b.WriteString(f.Key)
		b.WriteByte(0x1d)
	}
	return b.String()
}

// EqualDiff compares two parsed diffs by their drawn content.
func EqualDiff(a, b DiffData) bool { return a.Key == b.Key }

// LooksLikeDiff reports whether text has unified diff structure: file or
// hunk headers, or a mix of added and removed lines.
func LooksLikeDiff(text string) bool {
	lines := strings.Split(text, "\n")
	plus, minus := 0, 0
	for i, raw := range lines {
		line := strings.TrimSuffix(raw, "\r")
		switch {
		case strings.HasPrefix(line, "diff --git "), strings.HasPrefix(line, "@@ "):
			return true
		case strings.HasPrefix(line, "--- ") && i+1 < len(lines) && strings.HasPrefix(strings.TrimSuffix(lines[i+1], "\r"), "+++ "):
			return true
		case strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---"):
		case strings.HasPrefix(line, "+"):
			plus++
		case strings.HasPrefix(line, "-"):
			minus++
		}
	}
	return plus > 0 && (minus > 0 || plus >= 2)
}

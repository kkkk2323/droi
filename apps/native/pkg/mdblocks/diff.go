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
	normalized := strings.ReplaceAll(code, "\r\n", "\n")
	// A fenced block's Code() ends every line with a newline; the empty
	// string after the last newline is not a context line of the diff.
	normalized = strings.TrimSuffix(normalized, "\n")
	lines := strings.Split(normalized, "\n")
	var files []DiffFile
	var fileStarts []int
	var cur *DiffFile
	curHeaderPair := false
	startFile := func(at int) *DiffFile {
		files = append(files, DiffFile{Index: len(files), FallbackName: fallback})
		fileStarts = append(fileStarts, at)
		curHeaderPair = false
		return &files[len(files)-1]
	}
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSuffix(lines[i], "\r")
		switch {
		case strings.HasPrefix(line, "diff --git "):
			cur = startFile(i)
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
			if cur == nil || len(cur.Hunks) > 0 || curHeaderPair || cur.Binary {
				cur = startFile(i)
			}
			curHeaderPair = true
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
				cur = startFile(i)
			}
			h, ok := parseHunkHeader(line)
			if !ok {
				continue
			}
			oldLeft, newLeft := h.OldLines, h.NewLines
		hunkLoop:
			for i+1 < len(lines) {
				next := strings.TrimSuffix(lines[i+1], "\r")
				if strings.HasPrefix(next, "\\") {
					h.Lines = append(h.Lines, next)
					i++
					continue
				}
				if oldLeft <= 0 && newLeft <= 0 {
					break
				}
				// These headers are unambiguous inside a hunk; --- and +++
				// can be deleted/added line content and are consumed by count.
				if strings.HasPrefix(next, "diff --git ") || strings.HasPrefix(next, "@@ ") {
					break
				}
				// A hand-written hunk whose counts overrun can end at another
				// file's ---/+++ pair. Treat a well-formed patch header pair as
				// a new file only when the current hunk's counts cannot be met.
				if strings.HasPrefix(next, "--- ") && i+2 < len(lines) &&
					looksLikePatchHeaderPair(next, strings.TrimSuffix(lines[i+2], "\r")) &&
					!hunkFitsCounts(lines, i+1, oldLeft, newLeft) {
					break
				}
				if next == "" {
					if oldLeft > 0 && newLeft > 0 {
						h.Lines = append(h.Lines, " ")
						oldLeft--
						newLeft--
						i++
						continue
					}
					break
				}
				switch next[0] {
				case '+':
					if newLeft <= 0 {
						break hunkLoop
					}
					h.Lines = append(h.Lines, next)
					newLeft--
					i++
				case '-':
					if oldLeft <= 0 {
						break hunkLoop
					}
					h.Lines = append(h.Lines, next)
					oldLeft--
					i++
				case ' ':
					if oldLeft <= 0 || newLeft <= 0 {
						break hunkLoop
					}
					h.Lines = append(h.Lines, next)
					oldLeft--
					newLeft--
					i++
				default:
					break hunkLoop
				}
			}
			cur.Hunks = append(cur.Hunks, h)
		}
	}
	if len(files) == 0 {
		if f, ok := simpleDiff(lines, fallback); ok {
			files = append(files, f)
		}
	} else {
		// File headers with simple +/- lines and no @@ hunks are a valid
		// simplified diff; parse each file's own section so multiple files
		// keep their own lines and stats.
		for i := range files {
			if len(files[i].Hunks) > 0 || files[i].Binary {
				continue
			}
			start := fileStarts[i]
			end := len(lines)
			if i+1 < len(fileStarts) {
				end = fileStarts[i+1]
			}
			if start < 0 || start > end || end > len(lines) {
				start, end = 0, len(lines)
			}
			if h, ok := simpleHunk(lines[start:end], true); ok {
				files[i].Hunks = append(files[i].Hunks, h)
			}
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
	h, ok := simpleHunk(lines, false)
	if !ok {
		return DiffFile{}, false
	}
	return DiffFile{FallbackName: fallback, Hunks: []DiffHunk{h}}, true
}

func simpleHunk(lines []string, explicitFile bool) (DiffHunk, bool) {
	var hunkLines []string
	plus, minus := 0, 0
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSuffix(lines[i], "\r")
		if strings.HasPrefix(line, "--- ") && i+1 < len(lines) && strings.HasPrefix(strings.TrimSuffix(lines[i+1], "\r"), "+++ ") {
			i++
			continue
		}
		if isDiffMetadataLine(line) || strings.HasPrefix(line, "\\") {
			continue
		}
		if line == "" {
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
	if plus == 0 && minus == 0 {
		return DiffHunk{}, false
	}
	// A single +/- line is unambiguous once the diff names its file; keep
	// the stricter rule for headerless text so prose is not drawn as a diff.
	if !explicitFile && (plus == 0 || (minus == 0 && plus < 2)) {
		return DiffHunk{}, false
	}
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
	return DiffHunk{
		OldStart: 1, OldLines: oldLines,
		NewStart: 1, NewLines: newLines,
		Lines: hunkLines,
	}, true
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
	s = rawPatchName(s)
	if s == "/dev/null" {
		return ""
	}
	return strings.TrimPrefix(s, prefix)
}

func rawPatchName(s string) string {
	if i := strings.IndexByte(s, '\t'); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(s)
	if uq, err := strconv.Unquote(s); err == nil {
		s = uq
	}
	return s
}

func looksLikePatchHeaderPair(oldLine, newLine string) bool {
	if !strings.HasPrefix(oldLine, "--- ") || !strings.HasPrefix(newLine, "+++ ") {
		return false
	}
	oldRaw := rawPatchName(oldLine[4:])
	newRaw := rawPatchName(newLine[4:])
	oldOK := oldRaw == "/dev/null" || strings.HasPrefix(oldRaw, "a/")
	newOK := newRaw == "/dev/null" || strings.HasPrefix(newRaw, "b/")
	return oldOK && newOK
}

// hunkFitsCounts reports whether the lines starting at start can satisfy a
// hunk's remaining old/new counts before the next unambiguous boundary.
func hunkFitsCounts(lines []string, start, oldLeft, newLeft int) bool {
	for k := start; k < len(lines); k++ {
		if oldLeft <= 0 && newLeft <= 0 {
			return true
		}
		line := strings.TrimSuffix(lines[k], "\r")
		if strings.HasPrefix(line, "\\") {
			continue
		}
		if strings.HasPrefix(line, "diff --git ") || strings.HasPrefix(line, "@@ ") {
			return false
		}
		if line == "" {
			if oldLeft > 0 && newLeft > 0 {
				oldLeft--
				newLeft--
				continue
			}
			return false
		}
		switch line[0] {
		case '+':
			if newLeft <= 0 {
				return false
			}
			newLeft--
		case '-':
			if oldLeft <= 0 {
				return false
			}
			oldLeft--
		case ' ':
			if oldLeft <= 0 || newLeft <= 0 {
				return false
			}
			oldLeft--
			newLeft--
		default:
			return false
		}
	}
	return oldLeft <= 0 && newLeft <= 0
}

func isDiffMetadataLine(line string) bool {
	for _, prefix := range []string{
		"diff --git ", "index ", "new file mode ", "deleted file mode ",
		"old mode ", "new mode ", "rename from ", "rename to ",
		"copy from ", "copy to ", "similarity index ", "dissimilarity index ",
		"Binary files ", "GIT binary patch",
	} {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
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

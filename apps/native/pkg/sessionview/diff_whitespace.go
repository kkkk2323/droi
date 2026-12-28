package sessionview

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui/editor"
)

// diffIgnoreWhitespacePatch turns removed and added lines that differ only
// in ASCII whitespace into unchanged context lines. A partial patch is
// drawn with editor.DiffState.SetPatch, which uses the patch's own changes
// instead of comparing texts, so the filtering happens here and keeps each
// hunk's line numbers and original header counts.
func diffIgnoreWhitespacePatch(p editor.FilePatch) (editor.FilePatch, bool) {
	out := p
	out.Hunks = make([]editor.PatchHunk, len(p.Hunks))
	changes := false
	for i, h := range p.Hunks {
		nh := h
		nh.Lines = ignoreWhitespaceHunk(h.Lines)
		out.Hunks[i] = nh
		if !changes {
			for _, l := range nh.Lines {
				if len(l) > 0 && (l[0] == '-' || l[0] == '+') {
					changes = true
					break
				}
			}
		}
	}
	return out, changes
}

type whitespaceLine struct {
	kind    byte
	text    string
	markers []string
}

func ignoreWhitespaceHunk(lines []string) []string {
	entries := make([]whitespaceLine, 0, len(lines))
	for _, raw := range lines {
		if raw == "" {
			continue
		}
		if raw[0] == '\\' {
			marker := strings.TrimSuffix(raw, "\r")
			if n := len(entries); n > 0 {
				entries[n-1].markers = append(entries[n-1].markers, marker)
			} else {
				entries = append(entries, whitespaceLine{kind: '\\', text: marker})
			}
			continue
		}
		entries = append(entries, whitespaceLine{
			kind: raw[0],
			text: strings.TrimSuffix(raw[1:], "\r"),
		})
	}
	out := make([]whitespaceLine, 0, len(entries))
	for i := 0; i < len(entries); {
		if entries[i].kind != '-' && entries[i].kind != '+' {
			out = append(out, entries[i])
			i++
			continue
		}
		j := i
		for j < len(entries) && (entries[j].kind == '-' || entries[j].kind == '+') {
			j++
		}
		out = append(out, filterWhitespaceBlock(entries[i:j])...)
		i = j
	}
	rendered := make([]string, 0, len(out))
	for _, e := range out {
		if e.kind == '\\' {
			rendered = append(rendered, e.text)
		} else {
			rendered = append(rendered, string(e.kind)+e.text)
		}
		rendered = append(rendered, e.markers...)
	}
	return rendered
}

func filterWhitespaceBlock(block []whitespaceLine) []whitespaceLine {
	var old, nw []whitespaceLine
	for _, e := range block {
		if e.kind == '-' {
			old = append(old, e)
		} else {
			nw = append(nw, e)
		}
	}
	if len(old) == 0 || len(nw) == 0 {
		return block
	}
	equal := func(a, b whitespaceLine) bool {
		return withoutLineWhitespace(a.text) == withoutLineWhitespace(b.text) &&
			slices.Equal(a.markers, b.markers)
	}
	type pair struct{ old, new int }
	var matches []pair
	if int64(len(old))*int64(len(nw)) <= 4_000_000 {
		dp := make([]int32, (len(old)+1)*(len(nw)+1))
		stride := len(nw) + 1
		for i := len(old) - 1; i >= 0; i-- {
			for j := len(nw) - 1; j >= 0; j-- {
				if equal(old[i], nw[j]) {
					dp[i*stride+j] = dp[(i+1)*stride+j+1] + 1
				} else {
					dp[i*stride+j] = max(dp[(i+1)*stride+j], dp[i*stride+j+1])
				}
			}
		}
		for i, j := 0, 0; i < len(old) && j < len(nw); {
			switch {
			case equal(old[i], nw[j]):
				matches = append(matches, pair{i, j})
				i++
				j++
			case dp[(i+1)*stride+j] >= dp[i*stride+j+1]:
				i++
			default:
				j++
			}
		}
	} else {
		// Very large change blocks: a greedy order-preserving matching keeps
		// memory bounded while still hiding whitespace-only line pairs.
		byKey := make(map[string][]int, len(nw))
		for j, e := range nw {
			key := whitespaceLineKey(e)
			byKey[key] = append(byKey[key], j)
		}
		last := -1
		for i, e := range old {
			positions := byKey[whitespaceLineKey(e)]
			k := 0
			for k < len(positions) && positions[k] <= last {
				k++
			}
			if k == len(positions) {
				continue
			}
			j := positions[k]
			byKey[whitespaceLineKey(e)] = positions[k+1:]
			matches = append(matches, pair{i, j})
			last = j
		}
	}
	if len(matches) == 0 {
		return block
	}
	out := make([]whitespaceLine, 0, len(block))
	oi, nj := 0, 0
	for _, m := range matches {
		for oi < m.old {
			out = append(out, old[oi])
			oi++
		}
		for nj < m.new {
			out = append(out, nw[nj])
			nj++
		}
		context := nw[m.new]
		context.kind = ' '
		out = append(out, context)
		oi++
		nj++
	}
	for oi < len(old) {
		out = append(out, old[oi])
		oi++
	}
	for nj < len(nw) {
		out = append(out, nw[nj])
		nj++
	}
	return out
}

func whitespaceLineKey(e whitespaceLine) string {
	key := withoutLineWhitespace(e.text)
	if len(e.markers) == 0 {
		return key
	}
	return key + "\x00" + strings.Join(e.markers, "\x00")
}

// withoutLineWhitespace removes ASCII whitespace as MyGo's IgnoreWhitespace
// comparison does, so both paths agree on which lines are whitespace-only.
func withoutLineWhitespace(line string) string {
	const ws = " \t\r\v\f"
	line = strings.Trim(line, ws)
	var b strings.Builder
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case ' ', '\t', '\r', '\v', '\f':
		default:
			b.WriteByte(line[i])
		}
	}
	return b.String()
}

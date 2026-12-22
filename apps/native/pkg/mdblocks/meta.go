// Package mdblocks parses the native UI blocks in a reply's Markdown:
// plot, diff, metrics/cards and :::tabs. Parsing is tolerant of a reply
// still streaming: incomplete JSON, CSV rows and hunks yield the data that
// is already complete, never an error.
package mdblocks

import (
	"math"
	"strconv"
	"strings"
)

// ParseMeta reads the key=value pairs of a fence's info string after its
// language. Values may be double- or single-quoted with backslash escapes,
// unquoted, or absent for a bare flag. An unclosed quote takes the rest of
// the info string, so a streaming fence still carries its title.
func ParseMeta(info string) map[string]string {
	out := map[string]string{}
	s := strings.TrimSpace(info)
	if s == "" {
		return out
	}
	// Drop the language, the first word.
	if i := strings.IndexAny(s, " 	"); i >= 0 {
		s = strings.TrimSpace(s[i:])
	} else {
		return out
	}
	for i := 0; i < len(s); {
		for i < len(s) && (s[i] == ' ' || s[i] == '	') {
			i++
		}
		if i >= len(s) {
			break
		}
		start := i
		for i < len(s) && s[i] != '=' && s[i] != ' ' && s[i] != '	' {
			i++
		}
		key := strings.ToLower(strings.TrimSpace(s[start:i]))
		if key == "" {
			i++
			continue
		}
		for i < len(s) && (s[i] == ' ' || s[i] == '	') {
			i++
		}
		if i >= len(s) || s[i] != '=' {
			out[key] = "true"
			continue
		}
		i++
		for i < len(s) && (s[i] == ' ' || s[i] == '	') {
			i++
		}
		if i >= len(s) {
			out[key] = ""
			break
		}
		if s[i] == '"' || s[i] == '\'' {
			quote := s[i]
			i++
			var b strings.Builder
			for i < len(s) && s[i] != quote {
				if s[i] == '\\' && i+1 < len(s) {
					i++
					switch s[i] {
					case 'n':
						b.WriteByte('\n')
					case 't':
						b.WriteByte('\t')
					case 'r':
						b.WriteByte('\r')
					default:
						b.WriteByte(s[i])
					}
					i++
					continue
				}
				b.WriteByte(s[i])
				i++
			}
			if i < len(s) && s[i] == quote {
				i++
			}
			out[key] = b.String()
			continue
		}
		start = i
		for i < len(s) && s[i] != ' ' && s[i] != '	' {
			i++
		}
		out[key] = s[start:i]
	}
	return out
}

// MetaString returns meta[key], or def when absent or empty.
func MetaString(meta map[string]string, key, def string) string {
	if v := meta[strings.ToLower(key)]; v != "" {
		return v
	}
	return def
}

// MetaFloat returns meta[key] as a number, or def when absent or not a number.
func MetaFloat(meta map[string]string, key string, def float32) float32 {
	v, ok := meta[strings.ToLower(key)]
	if !ok || v == "" {
		return def
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return def
	}
	return float32(f)
}

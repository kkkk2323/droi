package mdblocks

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// parseNumber reads a JSON value or text as a finite number.
func parseNumber(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return x, true
	case int:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, false
		}
		s = strings.ReplaceAll(s, ",", "")
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	}
	return 0, false
}

func numberOrNaN(v any) float64 {
	if f, ok := parseNumber(v); ok {
		return f
	}
	return math.NaN()
}

// cellText formats a JSON value as a short text for labels and values.
func cellText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		return formatNumber(x)
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return formatNumber(f)
		}
		return x.String()
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return fmt.Sprint(x)
		}
		return string(b)
	}
}

func formatNumber(f float64) string {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return ""
	}
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		return strconv.FormatFloat(f, 'f', 0, 64)
	}
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if len(s) > 14 {
		s = strconv.FormatFloat(f, 'g', 6, 64)
	}
	return s
}

// decodeObject decodes one JSON object from s.
func decodeObject(s string) (map[string]any, bool) {
	var m map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(s)), &m); err != nil || m == nil {
		return nil, false
	}
	return m, true
}

// splitTopLevelObjects returns each top-level {...} object after the first
// '[' of s, including a trailing incomplete object (unclosed), so that a
// stream's last item can be salvaged field by field.
func splitTopLevelObjects(s string) []string {
	i := strings.IndexByte(s, '[')
	if i < 0 {
		return nil
	}
	var out []string
	depth := 0
	inStr, esc := false, false
	start := -1
	for j := i + 1; j < len(s); j++ {
		c := s[j]
		if inStr {
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == ']' && depth == 0 {
			if start >= 0 {
				out = append(out, s[start:j])
			}
			break
		}
		switch c {
		case '"':
			inStr = true
		case '{':
			if depth == 0 {
				start = j
			}
			depth++
		case '}':
			if depth > 0 {
				depth--
				if depth == 0 && start >= 0 {
					out = append(out, s[start:j+1])
					start = -1
				}
			}
		}
	}
	if start >= 0 {
		out = append(out, s[start:])
	}
	return out
}

// splitTopLevelValues returns each complete JSON value of the top-level
// array after the first '[' of s, stopping at the first incomplete one.
func splitTopLevelValues(s string) []string {
	i := strings.IndexByte(s, '[')
	if i < 0 {
		return nil
	}
	var out []string
	depth := 0
	inStr, esc := false, false
	start := -1
	for j := i + 1; j < len(s); j++ {
		c := s[j]
		if inStr {
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
				if depth == 0 && start >= 0 {
					out = append(out, s[start:j+1])
					start = -1
				}
			}
			continue
		}
		if c == ']' && depth == 0 {
			if start >= 0 {
				out = append(out, s[start:j])
			}
			break
		}
		if start < 0 {
			if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ',' {
				continue
			}
			start = j
		}
		switch c {
		case '"':
			inStr = true
		case '{', '[':
			depth++
		case '}', ']':
			if depth == 0 {
				out = append(out, s[start:j])
				start = -1
			} else {
				depth--
				if depth == 0 {
					out = append(out, s[start:j+1])
					start = -1
				}
			}
		case ',':
			if depth == 0 && start >= 0 {
				out = append(out, s[start:j])
				start = -1
			}
		}
	}
	if start >= 0 && !inStr {
		out = append(out, s[start:])
	}
	return out
}

// fieldOffset finds "key" and returns the index just after the following ':'.
func fieldOffset(s, key string) int {
	needle := "\"" + key + "\""
	for from := 0; from < len(s); {
		i := strings.Index(s[from:], needle)
		if i < 0 {
			return -1
		}
		at := from + i + len(needle)
		for at < len(s) && (s[at] == ' ' || s[at] == '\t' || s[at] == '\n' || s[at] == '\r') {
			at++
		}
		if at < len(s) && s[at] == ':' {
			at++
			for at < len(s) && (s[at] == ' ' || s[at] == '\t' || s[at] == '\n' || s[at] == '\r') {
				at++
			}
			return at
		}
		from = at
	}
	return -1
}

// extractString reads a JSON string field from possibly incomplete JSON.
func extractString(s, key string) string {
	at := fieldOffset(s, key)
	if at < 0 || at >= len(s) || s[at] != '"' {
		return ""
	}
	var out string
	if err := json.Unmarshal([]byte(readJSONString(s[at:])), &out); err == nil {
		return out
	}
	return ""
}

// readJSONString returns the quoted literal at the start of s, closing it
// if the stream stopped inside the string.
func readJSONString(s string) string {
	if len(s) == 0 || s[0] != '"' {
		return s
	}
	for i := 1; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] == '"' {
			return s[:i+1]
		}
	}
	return s + "\""
}

func extractNumber(s, key string) (float64, bool) {
	at := fieldOffset(s, key)
	if at < 0 || at >= len(s) {
		return 0, false
	}
	end := at
	for end < len(s) && (s[end] == '-' || s[end] == '+' || s[end] == '.' || s[end] == 'e' || s[end] == 'E' || s[end] >= '0' && s[end] <= '9') {
		end++
	}
	f, err := strconv.ParseFloat(s[at:end], 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

// extractArray returns the complete elements of a top-level array field.
func extractArray(s, key string) []any {
	at := fieldOffset(s, key)
	if at < 0 || at >= len(s) || s[at] != '[' {
		return nil
	}
	var out []any
	for _, raw := range splitTopLevelValues(s[at:]) {
		var v any
		if err := json.Unmarshal([]byte(raw), &v); err == nil {
			out = append(out, v)
		}
	}
	return out
}

// extractObjects returns the objects of an array field, keeping the last
// object even when the stream has not closed it.
func extractObjects(s, key string) []string {
	at := fieldOffset(s, key)
	if at < 0 || at >= len(s) || s[at] != '[' {
		return nil
	}
	return splitTopLevelObjects(s[at:])
}

func jsonStrings(values []any) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = cellText(v)
	}
	return out
}

func jsonNumbers(values []any) []float64 {
	out := make([]float64, len(values))
	for i, v := range values {
		out[i] = numberOrNaN(v)
	}
	return out
}

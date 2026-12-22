// Package jsonrender is the rich output in an assistant's reply: a
// `<json-render>` tag holding one line of JSON that describes a small tree of
// display components (a table, a status line, a bar chart), or a
// `<droid-visualization>` tag holding an HTML/JS fragment. The Clients split
// the reply around these tags and draw each region with their own components
// or sandboxed web views. A tag inside a code fence or inline code span is
// text about the format, not output (a port of json-render.ts). Props are
// decoded generic JSON, so a map's keys come in no particular order.
package jsonrender

import (
	"bytes"
	"encoding/json"
	"html"
	"math"
	"regexp"
	"strconv"
	"strings"
)

type Element struct {
	Type     string
	Props    map[string]any
	Children []string
}

type Spec struct {
	Root     string
	Elements map[string]Element
}

type SegmentKind uint8

const (
	Markdown SegmentKind = iota
	Render
	// Pending is a <json-render> tag still open: the reply is streaming, or it
	// ended without closing it.
	Pending
	// Visualization is a complete <droid-visualization> HTML fragment.
	Visualization
	// VisualizationPending is a <droid-visualization> tag still streaming
	// without its closing tag yet.
	VisualizationPending
	// Tabs is a :::tabs container of :::tab[Label] sections.
	Tabs
)

// Tab is one section of a :::tabs container.
type Tab struct {
	Label   string
	Content string
}

// TabsSpec is a :::tabs container; Open is true while its closing ::: has
// not arrived yet.
type TabsSpec struct {
	Tabs []Tab
	Open bool
}

// Segment is a piece of a reply: Text for Markdown, Spec for Render,
// HTML/Title for Visualization, Raw for Pending/VisualizationPending.
type Segment struct {
	Kind  SegmentKind
	Text  string
	Spec  *Spec
	Raw   string
	HTML  string
	Title string
	Tabs  *TabsSpec
}

const (
	openTagText     = "<json-render>"
	closeTagText    = "</json-render>"
	visOpenTagText  = "<droid-visualization>"
	visCloseTagText = "</droid-visualization>"
)

// fenceState is an open CommonMark code fence: its character, its length
// and the info string that followed it.
type fenceState struct {
	char   byte
	length int
	info   string
}

// fenceIndent trims up to three leading spaces, as CommonMark's fences
// allow; four spaces are an indented code block instead.
func fenceIndent(line string) (string, bool) {
	spaces := 0
	for spaces < len(line) && line[spaces] == ' ' {
		spaces++
	}
	if spaces > 3 {
		return "", false
	}
	return line[spaces:], true
}

// parseFenceOpen reads an opening fence: at least three backticks or tildes,
// with an info string (no backtick in a backtick fence's info string).
func parseFenceOpen(line string) (fenceState, bool) {
	s, ok := fenceIndent(line)
	if !ok || len(s) < 3 || s[0] != '`' && s[0] != '~' {
		return fenceState{}, false
	}
	ch := s[0]
	n := 0
	for n < len(s) && s[n] == ch {
		n++
	}
	if n < 3 {
		return fenceState{}, false
	}
	info := s[n:]
	if ch == '`' && strings.ContainsRune(info, '`') {
		return fenceState{}, false
	}
	return fenceState{char: ch, length: n, info: strings.TrimSpace(info)}, true
}

// closesFence reports whether line closes f: the same character, at least
// as long as the opening fence, and nothing but optional whitespace after it.
func closesFence(line string, f fenceState) bool {
	s, ok := fenceIndent(line)
	if !ok || len(s) < f.length || s[0] != f.char {
		return false
	}
	n := 0
	for n < len(s) && s[n] == f.char {
		n++
	}
	if n < f.length {
		return false
	}
	return strings.TrimSpace(s[n:]) == ""
}

func fenceLanguage(info string) string {
	s := strings.TrimSpace(info)
	if i := strings.IndexAny(s, " \t\r\n"); i >= 0 {
		s = s[:i]
	}
	return strings.ToLower(s)
}

// HasRenderTag reports whether text may contain a <json-render> or
// <droid-visualization> tag.
func HasRenderTag(text string) bool {
	return strings.Contains(text, openTagText) || strings.Contains(text, visOpenTagText)
}

// HasVisualizationTag reports whether text contains a <droid-visualization>
// open tag.
func HasVisualizationTag(text string) bool {
	return strings.Contains(text, visOpenTagText)
}

// HasTabs reports whether text may contain a :::tabs container.
func HasTabs(text string) bool { return strings.Contains(text, ":::tabs") }

// HasUIBlocks reports whether text may contain any native Markdown UI block:
// the render tags, a :::tabs container, or a plot/diff/metrics/cards fence
// outside code fences.
func HasUIBlocks(text string) bool {
	var f fenceState
	inFence := false
	for pos := 0; ; {
		line, next, ok := lineAt(text, pos)
		if !ok {
			break
		}
		pos = next
		if inFence {
			if closesFence(line, f) {
				inFence = false
			}
			continue
		}
		if st, ok := parseFenceOpen(line); ok {
			switch fenceLanguage(st.info) {
			case "plot", "diff", "metrics", "cards":
				return true
			}
			f, inFence = st, true
			continue
		}
		if HasRenderTag(line) {
			return true
		}
		if t, ok := tabsLine(line); ok && isTabsStart(t) {
			return true
		}
	}
	return false
}

// lineAt returns the line starting at pos and the offset of the next line,
// or ok false when pos is past the end. It allocates nothing.
func lineAt(text string, pos int) (line string, next int, ok bool) {
	if pos > len(text) {
		return "", pos, false
	}
	if i := strings.IndexByte(text[pos:], '\n'); i >= 0 {
		return text[pos : pos+i], pos + i + 1, true
	}
	return text[pos:], len(text) + 1, true
}

// NeedsSplit reports whether SplitReply must split text around tags or tabs
// outside code fences. Fenced plot/diff/metrics/cards blocks stay inside
// their Markdown segment and are drawn by the Markdown code hook.
func NeedsSplit(text string) bool {
	if !HasRenderTag(text) && !HasTabs(text) {
		return false
	}
	var f fenceState
	inFence := false
	for pos := 0; ; {
		line, next, ok := lineAt(text, pos)
		if !ok {
			break
		}
		pos = next
		if inFence {
			if closesFence(line, f) {
				inFence = false
			}
			continue
		}
		if st, ok := parseFenceOpen(line); ok {
			f, inFence = st, true
			continue
		}
		if HasRenderTag(line) {
			return true
		}
		if t, ok := tabsLine(line); ok && isTabsStart(t) {
			return true
		}
	}
	return false
}

// EqualTabs compares two tabs specs by their drawn content.
func EqualTabs(a, b *TabsSpec) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Open != b.Open || len(a.Tabs) != len(b.Tabs) {
		return false
	}
	for i := range a.Tabs {
		if a.Tabs[i] != b.Tabs[i] {
			return false
		}
	}
	return true
}

type captureKind uint8

const (
	captureNone captureKind = iota
	captureRender
	captureVis
)

func looksLikeVisualizationBody(inner string) bool {
	trimmed := strings.TrimSpace(inner)
	return trimmed == "" || strings.HasPrefix(trimmed, "<")
}

// SplitReply splits a reply around its <json-render>, <droid-visualization>
// tags and :::tabs containers.
func SplitReply(text string) []Segment {
	if !NeedsSplit(text) {
		return []Segment{{Kind: Markdown, Text: text}}
	}
	var segments []Segment
	var markdown []string
	capturing := ""
	capKind := captureNone
	var fence fenceState
	inFence := false
	inTabs := false
	tabsDepth := 0
	var tabsSpec *TabsSpec
	var curLabel string
	var curLines []string
	hasCur := false
	finishTab := func() {
		if hasCur && tabsSpec != nil {
			tabsSpec.Tabs = append(tabsSpec.Tabs, Tab{Label: curLabel, Content: strings.Join(curLines, "\n")})
		}
		curLines = nil
		hasCur = false
	}
	appendTabLine := func(line string) {
		if hasCur {
			curLines = append(curLines, line)
		}
	}
	closeTabs := func(open bool) {
		finishTab()
		if tabsSpec != nil {
			tabsSpec.Open = open
			segments = append(segments, Segment{Kind: Tabs, Tabs: tabsSpec})
		}
		inTabs, tabsSpec, tabsDepth = false, nil, 0
	}

	flush := func() {
		joined := strings.Join(markdown, "\n")
		if strings.TrimSpace(joined) != "" {
			segments = append(segments, Segment{Kind: Markdown, Text: joined})
		}
		markdown = nil
	}
	closeRender := func(raw string) {
		flush()
		if spec := ParseSpec(raw); spec != nil {
			segments = append(segments, Segment{Kind: Render, Spec: spec})
		} else {
			// What cannot be drawn is still shown, as the JSON it is.
			segments = append(segments, Segment{Kind: Markdown, Text: "```json\n" + strings.TrimSpace(raw) + "\n```"})
		}
	}
	closeVis := func(raw string) {
		flush()
		trimmed := strings.TrimSpace(raw)
		segments = append(segments, Segment{
			Kind:  Visualization,
			HTML:  trimmed,
			Title: ReadVisualizationTitle(trimmed),
		})
	}

	lines := strings.Split(text, "\n")
	for lineIdx, whole := range lines {
		line := whole
		if capKind != captureNone {
			closeMarker := closeTagText
			if capKind == captureVis {
				closeMarker = visCloseTagText
			}
			end := strings.Index(line, closeMarker)
			if end < 0 {
				capturing += "\n" + line
				continue
			}
			full := capturing + "\n" + line[:end]
			if capKind == captureVis {
				closeVis(full)
			} else {
				closeRender(full)
			}
			capturing, capKind = "", captureNone
			line = line[end+len(closeMarker):]
			if strings.TrimSpace(line) == "" {
				continue
			}
		}
		if inTabs {
			if inFence {
				if closesFence(line, fence) {
					inFence = false
				}
				appendTabLine(line)
				continue
			}
			if st, ok := parseFenceOpen(line); ok {
				fence, inFence = st, true
				appendTabLine(line)
				continue
			}
			if t, ok := tabsLine(line); ok {
				switch {
				case isTabsStart(t):
					tabsDepth++
					appendTabLine(line)
					continue
				case t == ":::":
					if tabsDepth > 1 {
						tabsDepth--
						appendTabLine(line)
						continue
					}
					closeTabs(false)
					continue
				}
				if tabsDepth == 1 {
					if label, ok := parseTabLine(t); ok {
						finishTab()
						curLabel, hasCur = label, true
						continue
					}
				}
			}
			appendTabLine(line)
			continue
		}
		if inFence {
			if closesFence(line, fence) {
				inFence = false
			}
			markdown = append(markdown, line)
			continue
		}
		if st, ok := parseFenceOpen(line); ok {
			fence, inFence = st, true
			markdown = append(markdown, line)
			continue
		}
		if t, ok := tabsLine(line); ok && isTabsStart(t) {
			flush()
			inTabs, tabsDepth = true, 1
			tabsSpec = &TabsSpec{}
			hasCur = false
			curLines = nil
			fence, inFence = fenceState{}, false
			continue
		}
		for {
			start, kind := nextOpenTag(line)
			if start < 0 {
				if strings.TrimSpace(line) != "" || line == whole {
					markdown = append(markdown, line)
				}
				break
			}
			if kind == captureVis {
				after := line[start+len(visOpenTagText):]
				// Peek ahead across subsequent lines to verify the body looks
				// like an HTML fragment (empty or starting with '<') so prose
				// mentioning <droid-visualization> stays literal text.
				preview := after
				if strings.TrimSpace(preview) == "" && lineIdx+1 < len(lines) {
					preview = strings.Join(lines[lineIdx+1:], "\n")
				}
				if end := strings.Index(preview, visCloseTagText); end >= 0 {
					preview = preview[:end]
				}
				if !looksLikeVisualizationBody(preview) {
					// Keep the literal tag and advance past it on this line.
					markdown = append(markdown, line[:start+len(visOpenTagText)])
					line = after
					if line == "" {
						break
					}
					continue
				}
				if before := line[:start]; strings.TrimSpace(before) != "" {
					markdown = append(markdown, before)
				}
				if end := strings.Index(after, visCloseTagText); end >= 0 {
					closeVis(after[:end])
					line = after[end+len(visCloseTagText):]
					if strings.TrimSpace(line) == "" {
						break
					}
					continue
				}
				capturing, capKind = after, captureVis
				break
			}

			if before := line[:start]; strings.TrimSpace(before) != "" {
				markdown = append(markdown, before)
			}
			after := line[start+len(openTagText):]
			end := strings.Index(after, closeTagText)
			if end < 0 {
				capturing, capKind = after, captureRender
				break
			}
			closeRender(after[:end])
			line = after[end+len(closeTagText):]
			if strings.TrimSpace(line) == "" {
				break
			}
		}
	}
	switch capKind {
	case captureRender:
		flush()
		segments = append(segments, Segment{Kind: Pending, Raw: capturing})
	case captureVis:
		flush()
		segments = append(segments, Segment{
			Kind:  VisualizationPending,
			Raw:   capturing,
			Title: ReadVisualizationTitle(capturing),
		})
	}
	if inTabs {
		closeTabs(true)
	}
	flush()
	return segments
}

// tabsLine returns line trimmed of up to three leading spaces, for the
// ::: container syntax that Markdown's indented code blocks leave alone.
func tabsLine(line string) (string, bool) {
	spaces := 0
	for spaces < len(line) && line[spaces] == ' ' {
		spaces++
	}
	if spaces > 3 {
		return "", false
	}
	t := strings.TrimSpace(line[spaces:])
	if !strings.HasPrefix(t, ":::") {
		return "", false
	}
	return t, true
}

func isTabsStart(t string) bool {
	return t == ":::tabs" || strings.HasPrefix(t, ":::tabs ")
}

// parseTabLine reads :::tab[Label], tolerating a label still streaming
// without its closing bracket.
func parseTabLine(t string) (string, bool) {
	const prefix = ":::tab["
	if !strings.HasPrefix(t, prefix) {
		return "", false
	}
	rest := t[len(prefix):]
	if i := strings.IndexByte(rest, ']'); i >= 0 {
		rest = rest[:i]
	}
	return strings.TrimSpace(rest), true
}

// nextOpenTag returns the index and kind of the line's first render or
// visualization open tag outside inline code spans.
func nextOpenTag(line string) (int, captureKind) {
	spans := codeSpans(line)
	best := -1
	bestKind := captureNone
	find := func(tag string, kind captureKind) {
		for from := 0; from <= len(line); {
			i := strings.Index(line[from:], tag)
			if i < 0 {
				return
			}
			at := from + i
			inside := false
			for _, s := range spans {
				if at > s[0] && at < s[1] {
					inside = true
					break
				}
			}
			if !inside {
				if best < 0 || at < best {
					best = at
					bestKind = kind
				}
				return
			}
			from = at + 1
		}
	}
	find(openTagText, captureRender)
	find(visOpenTagText, captureVis)
	return best, bestKind
}

var (
	backticks  = regexp.MustCompile("`+")
	visTitleRe = regexp.MustCompile(`(?is)<([a-z][a-z0-9]*)\b[^>]*\bclass\s*=\s*["'][^"']*\bvis-title\b[^"']*["'][^>]*>([\s\S]*?)</([a-z][a-z0-9]*)\s*>`)
	htmlTagRe  = regexp.MustCompile(`<[^<>]*>`)
	visSpaceRe = regexp.MustCompile(`\s+`)
)

// ReadVisualizationTitle returns the plain text of a visualization fragment's
// first closed element carrying the `vis-title` class, or "" if none is found.
func ReadVisualizationTitle(fragment string) string {
	for _, m := range visTitleRe.FindAllStringSubmatch(fragment, -1) {
		if !strings.EqualFold(m[1], m[3]) {
			continue
		}
		plain := html.UnescapeString(htmlTagRe.ReplaceAllString(m[2], ""))
		plain = strings.TrimSpace(visSpaceRe.ReplaceAllString(plain, " "))
		if plain != "" {
			return plain
		}
	}
	return ""
}

// StripVisualizationTags removes every <droid-visualization> region from text,
// keeping the surrounding Markdown prose rejoined as separate paragraphs.
func StripVisualizationTags(text string) string {
	if !HasVisualizationTag(text) {
		return text
	}
	var parts []string
	for _, seg := range SplitReply(text) {
		switch seg.Kind {
		case Markdown:
			if trimmed := strings.TrimSpace(seg.Text); trimmed != "" {
				parts = append(parts, trimmed)
			}
		case Render:
			if raw, err := json.Marshal(seg.Spec); err == nil {
				parts = append(parts, openTagText+string(raw)+closeTagText)
			}
		case Pending:
			parts = append(parts, openTagText+seg.Raw)
		case Tabs:
			if seg.Tabs != nil {
				parts = append(parts, stripTabsMarkdown(*seg.Tabs))
			}
		}
	}
	return strings.Join(parts, "\n\n")
}

// stripTabsMarkdown rebuilds a :::tabs container with its tab bodies kept,
// stripping any visualization tags inside each tab recursively.
func stripTabsMarkdown(spec TabsSpec) string {
	var b strings.Builder
	b.WriteString(":::tabs")
	for _, tab := range spec.Tabs {
		b.WriteString("\n:::tab[" + tab.Label + "]")
		if content := StripVisualizationTags(tab.Content); content != "" {
			b.WriteString("\n" + content)
		}
	}
	if !spec.Open {
		b.WriteString("\n:::")
	}
	return b.String()
}

// codeSpans are the line's code spans: a backtick run up to the next run of
// the same length.
func codeSpans(line string) [][2]int {
	var spans [][2]int
	open, openLength := -1, 0
	for _, run := range backticks.FindAllStringIndex(line, -1) {
		length := run[1] - run[0]
		if open < 0 {
			open, openLength = run[0], length
		} else if length == openLength {
			spans = append(spans, [2]int{open, run[0]})
			open = -1
		}
	}
	return spans
}

// ParseSpec reads a tag's JSON; nil when it cannot be drawn.
func ParseSpec(raw string) *Spec {
	var parsed any
	if json.Unmarshal([]byte(strings.TrimSpace(raw)), &parsed) != nil {
		return nil
	}
	obj, ok := parsed.(map[string]any)
	if !ok {
		return nil
	}
	root, rootOK := obj["root"].(string)
	elements, elementsOK := obj["elements"].(map[string]any)
	if !rootOK || !elementsOK {
		return nil
	}
	normalized := map[string]Element{}
	for id, v := range elements {
		value, ok := v.(map[string]any)
		if !ok {
			continue
		}
		typ, ok := value["type"].(string)
		if !ok {
			continue
		}
		props, ok := value["props"].(map[string]any)
		if !ok {
			props = map[string]any{}
		}
		children := []string{}
		if list, ok := value["children"].([]any); ok {
			for _, c := range list {
				if s, ok := c.(string); ok {
					children = append(children, s)
				}
			}
		}
		normalized[id] = Element{Type: typ, Props: props, Children: children}
	}
	if _, ok := normalized[root]; !ok {
		return nil
	}
	return &Spec{Root: root, Elements: normalized}
}

// ChildrenOf are the elements under id that exist, each drawn once: a spec
// that lists an element twice, or loops back to an ancestor, still draws a
// finite tree.
func ChildrenOf(spec *Spec, id string, seen map[string]bool) []string {
	element, ok := spec.Elements[id]
	if !ok {
		return nil
	}
	var out []string
	for _, child := range element.Children {
		if _, exists := spec.Elements[child]; exists && !seen[child] {
			out = append(out, child)
		}
	}
	return out
}

// The prop readers: the model writes the props, so each takes what it can and
// falls back instead of failing.

func formatNumber(n float64) string { return strconv.FormatFloat(n, 'f', -1, 64) }

func Str(props map[string]any, key string) string {
	switch v := props[key].(type) {
	case string:
		return v
	case float64:
		return formatNumber(v)
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}

func Num(props map[string]any, key string) (float64, bool) {
	switch v := props[key].(type) {
	case float64:
		if !math.IsInf(v, 0) && !math.IsNaN(v) {
			return v, true
		}
	case string:
		if n, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && !math.IsInf(n, 0) && !math.IsNaN(n) {
			return n, true
		}
	}
	return 0, false
}

func Records(props map[string]any, key string) []map[string]any {
	var out []map[string]any
	list, _ := props[key].([]any)
	for _, v := range list {
		if m, ok := v.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func Strings(props map[string]any, key string) []string {
	var out []string
	list, _ := props[key].([]any)
	for _, v := range list {
		switch v := v.(type) {
		case string:
			out = append(out, v)
		case float64:
			out = append(out, formatNumber(v))
		}
	}
	return out
}

func Numbers(props map[string]any, key string) []float64 {
	var out []float64
	list, _ := props[key].([]any)
	for _, v := range list {
		if n, ok := v.(float64); ok && !math.IsInf(n, 0) && !math.IsNaN(n) {
			out = append(out, n)
		}
	}
	return out
}

// Cell is a table cell's text: strings and numbers as they are, anything else
// as JSON.
func Cell(value any) string {
	if value == nil {
		return ""
	}
	switch v := value.(type) {
	case string:
		return v
	case float64:
		return formatNumber(v)
	case bool:
		return strconv.FormatBool(v)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(value) != nil {
		return ""
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

// Tone is the meaning behind a colour or status name, so each Client draws it
// with its own tokens. Colour carries status only; anything else reads as plain.
type Tone string

const (
	ToneDefault Tone = "default"
	ToneMuted   Tone = "muted"
	ToneSuccess Tone = "success"
	ToneWarning Tone = "warning"
	ToneError   Tone = "error"
	ToneInfo    Tone = "info"
)

var tones = map[string]Tone{
	"success":   ToneSuccess,
	"ok":        ToneSuccess,
	"done":      ToneSuccess,
	"completed": ToneSuccess,
	"green":     ToneSuccess,
	"warning":   ToneWarning,
	"warn":      ToneWarning,
	"pending":   ToneWarning,
	"yellow":    ToneWarning,
	"error":     ToneError,
	"danger":    ToneError,
	"failed":    ToneError,
	"red":       ToneError,
	"info":      ToneInfo,
	"tip":       ToneInfo,
	"note":      ToneInfo,
	"blue":      ToneInfo,
	"cyan":      ToneInfo,
	"gray":      ToneMuted,
	"grey":      ToneMuted,
	"dim":       ToneMuted,
	"muted":     ToneMuted,
	"secondary": ToneMuted,
}

func ToneOf(name string) Tone {
	if t, ok := tones[strings.ToLower(strings.TrimSpace(name))]; ok {
		return t
	}
	return ToneDefault
}

// Fraction is value/max clamped to 0..1, or 0 when max is not positive.
func Fraction(value, max float64) float64 {
	if !(max > 0) {
		return 0
	}
	f := value / max
	if f < 0 {
		return 0
	}
	if f > 1 {
		return 1
	}
	return f
}

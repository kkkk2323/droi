package transcript

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"unsafe"

	"github.com/kkkk2323/droid-sdk-go/protocol"
)

var (
	backgroundStartedBytes = []byte(backgroundStarted)
	toolCallIDBytes        = []byte("toolCallId")
	rawUnicodeBytes        = []byte(`\u`)
)

// inBytes reports whether sub points inside src.
func inBytes(src, sub []byte) bool {
	if len(sub) == 0 {
		return true
	}
	if len(sub) > len(src) || len(src) == 0 {
		return false
	}
	s := uintptr(unsafe.Pointer(unsafe.SliceData(src)))
	p := uintptr(unsafe.Pointer(unsafe.SliceData(sub)))
	if p < s {
		return false
	}
	return p-s <= uintptr(len(src)-len(sub))
}

const (
	asciiHighBits = 0x8080808080808080
	asciiOnes     = 0x0101010101010101
	asciiSpaces   = 0x2020202020202020
	asciiQuotes   = 0x2222222222222222
	asciiSlashes  = 0x5c5c5c5c5c5c5c5c
)

func hasZeroByte(w uint64) bool {
	return (w-asciiOnes)&^w&asciiHighBits != 0
}

func hasLessSpace(w uint64) bool {
	return (w-asciiSpaces)&^w&asciiHighBits != 0
}

// plainASCII reports whether every byte is printable ASCII (0x20..0x7e).
func plainASCII(b []byte) bool {
	i := 0
	for ; i+8 <= len(b); i += 8 {
		w := binary.LittleEndian.Uint64(b[i:])
		if w&asciiHighBits != 0 || hasLessSpace(w) {
			return false
		}
	}
	for ; i < len(b); i++ {
		if b[i] < 0x20 || b[i] >= 0x80 {
			return false
		}
	}
	return true
}

// Content blocks are immutable after protocol decoding: ContentBlock.UnmarshalJSON
// copies each block into Raw once, and the Store replaces or drops whole
// messages without editing Raw. The strings below may therefore share Raw;
// callers must not modify a ToolResult's Content bytes while its Images live.
//
// stringFromSpan returns the string for inner, pointing at the source bytes
// when the source is not much larger than the string itself. A small picture
// in a large content block is copied so it does not keep the whole block alive.
func stringFromSpan(src, inner []byte) string {
	if len(inner) == 0 {
		return ""
	}
	if len(src) >= len(inner) && len(src) <= len(inner)+len(inner)/4+4096 && inBytes(src, inner) {
		return unsafe.String(unsafe.SliceData(inner), len(inner))
	}
	return string(inner)
}

// rawString decodes a JSON string, keeping a slice into the input for plain
// ASCII strings and copying only when the string is escaped, non-ASCII, or
// must not keep a larger block alive.
type rawString struct {
	raw     []byte
	decoded string
	mode    uint8 // 1 raw, 2 decoded
}

func (r *rawString) UnmarshalJSON(b []byte) error {
	if len(b) >= 2 && b[0] == '"' && b[len(b)-1] == '"' {
		inner := b[1 : len(b)-1]
		if bytes.IndexByte(inner, '\\') < 0 && plainASCII(inner) {
			r.raw = b
			r.mode = 1
			return nil
		}
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	r.decoded = s
	r.mode = 2
	return nil
}

func (r *rawString) value(src []byte) string {
	if r == nil {
		return ""
	}
	if r.mode == 1 {
		return stringFromSpan(src, r.raw[1:len(r.raw)-1])
	}
	return r.decoded
}

func skipJSONWS(b []byte, i int) int {
	for i < len(b) {
		switch b[i] {
		case ' ', '\t', '\n', '\r':
			i++
		default:
			return i
		}
	}
	return i
}

// plainStringAt reads a JSON string with no escapes and printable ASCII
// content. Anything else makes the fast path fall back to encoding/json.
func plainStringAt(b []byte, pos int) (inner []byte, next int, ok bool) {
	if pos >= len(b) || b[pos] != '"' {
		return nil, 0, false
	}
	i := pos + 1
	for i+8 <= len(b) {
		w := binary.LittleEndian.Uint64(b[i:])
		if w&asciiHighBits != 0 || hasLessSpace(w) || hasZeroByte(w^asciiQuotes) || hasZeroByte(w^asciiSlashes) {
			break
		}
		i += 8
	}
	for ; i < len(b); i++ {
		c := b[i]
		if c == '"' {
			return b[pos+1 : i], i + 1, true
		}
		if c == '\\' || c < 0x20 || c >= 0x80 {
			return nil, 0, false
		}
	}
	return nil, 0, false
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// jsonStringSpan validates a JSON string and returns its raw bytes (quotes
// included) and the position after it, without decoding the value.
func jsonStringSpan(b []byte, pos int) (raw []byte, next int, ok bool) {
	if pos >= len(b) || b[pos] != '"' {
		return nil, 0, false
	}
	j := pos + 1
	for j < len(b) {
		for j+8 <= len(b) {
			w := binary.LittleEndian.Uint64(b[j:])
			if hasLessSpace(w) || hasZeroByte(w^asciiQuotes) || hasZeroByte(w^asciiSlashes) {
				break
			}
			j += 8
		}
		if j >= len(b) {
			return nil, 0, false
		}
		c := b[j]
		switch {
		case c == '"':
			return b[pos : j+1], j + 1, true
		case c == '\\':
			if j+1 >= len(b) {
				return nil, 0, false
			}
			switch b[j+1] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				j += 2
			case 'u':
				if j+5 >= len(b) {
					return nil, 0, false
				}
				for k := 2; k < 6; k++ {
					if !isHex(b[j+k]) {
						return nil, 0, false
					}
				}
				j += 6
			default:
				return nil, 0, false
			}
		case c < 0x20:
			return nil, 0, false
		default:
			j++
		}
	}
	return nil, 0, false
}

// scanJSONString reads any valid JSON string and returns its decoded value,
// its raw bytes (quotes included), and the position after it.
func scanJSONString(b []byte, pos int) (s string, raw []byte, next int, ok bool) {
	raw, next, ok = jsonStringSpan(b, pos)
	if !ok {
		return "", nil, 0, false
	}
	if json.Unmarshal(raw, &s) != nil {
		return "", nil, 0, false
	}
	return s, raw, next, true
}

func consumeLiteral(b []byte, pos int, lit string) (int, bool) {
	if pos+len(lit) <= len(b) && string(b[pos:pos+len(lit)]) == lit {
		return pos + len(lit), true
	}
	return 0, false
}

// foldEqual reports whether b equals s (lowercase ASCII) ignoring ASCII case.
func foldEqual(b []byte, s string) bool {
	if len(b) != len(s) {
		return false
	}
	for i := 0; i < len(b); i++ {
		c := b[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != s[i] {
			return false
		}
	}
	return true
}

// skipScalarValue validates and skips a string, true, false or null without
// copying it. Numbers, objects and arrays make the fast path fall back.
func skipScalarValue(b []byte, pos int) (int, bool) {
	if pos >= len(b) {
		return 0, false
	}
	switch b[pos] {
	case '"':
		_, next, ok := jsonStringSpan(b, pos)
		return next, ok
	case 't':
		return consumeLiteral(b, pos, "true")
	case 'f':
		return consumeLiteral(b, pos, "false")
	case 'n':
		return consumeLiteral(b, pos, "null")
	}
	return 0, false
}

type fastSource struct {
	typ       string
	mediaType string
	rawData   []byte
}

type fastPart struct {
	hasText   bool
	text      string
	hasImage  bool
	mediaType string
	data      string
	marker    bool
}

type fastResult struct {
	texts  []string
	images []Image
	marker bool
}

func fastResultParse(content []byte, wantText, wantImages bool) (fastResult, bool) {
	return fastResultParseMode(content, wantText, wantImages, false)
}

// fastResultMayHaveMarker reports whether a content array has a text span
// that can hold a job marker, or whether the scan cannot tell. A false
// result means the array is valid and no text part holds either literal
// marker, a unicode escape, or a possible run answer prefix.
func fastResultMayHaveMarker(content []byte) bool {
	fr, ok := fastResultParseMode(content, false, false, true)
	return !ok || fr.marker
}

func fastResultParseMode(content []byte, wantText, wantImages, scanMarkers bool) (fastResult, bool) {
	pos := skipJSONWS(content, 0)
	if pos >= len(content) || content[pos] != '[' {
		return fastResult{}, false
	}
	fr, end, ok := fastResultArray(content, pos, wantText, wantImages, scanMarkers)
	if !ok {
		return fastResult{}, false
	}
	if skipJSONWS(content, end) != len(content) {
		return fastResult{}, false
	}
	return fr, true
}

func fastResultArray(b []byte, pos int, wantText, wantImages, scanMarkers bool) (fastResult, int, bool) {
	var fr fastResult
	pos = skipJSONWS(b, pos+1)
	if pos < len(b) && b[pos] == ']' {
		return fr, pos + 1, true
	}
	for {
		pos = skipJSONWS(b, pos)
		if pos >= len(b) || b[pos] != '{' {
			return fastResult{}, 0, false
		}
		part, next, ok := fastResultPart(b, pos, wantText, wantImages, scanMarkers)
		if !ok {
			return fastResult{}, 0, false
		}
		if part.hasText && wantText {
			fr.texts = append(fr.texts, part.text)
		}
		if part.hasImage && wantImages {
			fr.images = append(fr.images, Image{part.mediaType, part.data})
		}
		if part.marker {
			fr.marker = true
			// Once a marker is possible the caller only falls through to the
			// full reader, so the rest of the array need not be validated.
			if scanMarkers {
				return fr, len(b), true
			}
		}
		pos = skipJSONWS(b, next)
		if pos >= len(b) {
			return fastResult{}, 0, false
		}
		switch b[pos] {
		case ',':
			pos++
		case ']':
			return fr, pos + 1, true
		default:
			return fastResult{}, 0, false
		}
	}
}

func fastResultPart(b []byte, pos int, wantText, wantImages, scanMarkers bool) (fastPart, int, bool) {
	var part fastPart
	var typ, text string
	var source *fastSource
	var seenType, seenText, seenSource bool
	pos = skipJSONWS(b, pos+1)
	if pos < len(b) && b[pos] == '}' {
		return part, pos + 1, true
	}
	for {
		pos = skipJSONWS(b, pos)
		key, next, ok := plainStringAt(b, pos)
		if !ok {
			return fastPart{}, 0, false
		}
		pos = skipJSONWS(b, next)
		if pos >= len(b) || b[pos] != ':' {
			return fastPart{}, 0, false
		}
		pos = skipJSONWS(b, pos+1)
		switch {
		case bytes.Equal(key, []byte("type")):
			if seenType {
				return fastPart{}, 0, false
			}
			seenType = true
			typ, pos, ok = fastStringOrNull(b, pos)
		case bytes.Equal(key, []byte("text")):
			if seenText {
				return fastPart{}, 0, false
			}
			seenText = true
			if scanMarkers {
				var raw []byte
				raw, pos, ok = fastTextMarkerSpan(b, pos)
				if ok && len(raw) > 0 && (bytes.Contains(raw, backgroundStartedBytes) ||
					bytes.Contains(raw, toolCallIDBytes) || bytes.Contains(raw, rawUnicodeBytes) ||
					textMayHoldRun(raw)) {
					part.marker = true
				}
			} else {
				text, pos, ok = fastTextOrNull(b, pos, wantText)
			}
		case bytes.Equal(key, []byte("source")):
			if seenSource {
				return fastPart{}, 0, false
			}
			seenSource = true
			source, pos, ok = fastSourceAt(b, pos)
		default:
			if foldEqual(key, "type") || foldEqual(key, "text") || foldEqual(key, "source") {
				return fastPart{}, 0, false
			}
			pos, ok = skipScalarValue(b, pos)
		}
		if !ok {
			return fastPart{}, 0, false
		}
		pos = skipJSONWS(b, pos)
		if pos >= len(b) {
			return fastPart{}, 0, false
		}
		switch b[pos] {
		case ',':
			pos++
		case '}':
			pos++
			if typ == "text" {
				part.hasText = true
				part.text = text
			}
			if typ == "image" && source != nil && source.typ == "base64" {
				part.hasImage = true
				part.mediaType = source.mediaType
				if wantImages {
					part.data = stringFromSpan(b, source.rawData)
				}
			}
			return part, pos, true
		default:
			return fastPart{}, 0, false
		}
	}
}

func fastStringOrNull(b []byte, pos int) (string, int, bool) {
	if pos >= len(b) {
		return "", 0, false
	}
	if b[pos] == '"' {
		s, _, next, ok := scanJSONString(b, pos)
		return s, next, ok
	}
	if next, ok := consumeLiteral(b, pos, "null"); ok {
		return "", next, true
	}
	return "", 0, false
}

// textMayHoldRun reports whether a JSON string's decoded text can start with
// "{" after trimming space. runStatus only accepts such a text, so a leading
// brace, escape, whitespace or non-ASCII byte counts as a possible run answer.
func textMayHoldRun(raw []byte) bool {
	if len(raw) < 3 || raw[0] != '"' {
		return false
	}
	c := raw[1]
	return c == '{' || c == '\\' || c <= ' ' || c >= 0x80
}

// fastTextMarkerSpan reads a text field's raw JSON string span for marker
// scanning, without decoding it.
func fastTextMarkerSpan(b []byte, pos int) ([]byte, int, bool) {
	if pos >= len(b) {
		return nil, 0, false
	}
	if b[pos] == '"' {
		raw, next, ok := jsonStringSpan(b, pos)
		return raw, next, ok
	}
	if next, ok := consumeLiteral(b, pos, "null"); ok {
		return nil, next, true
	}
	return nil, 0, false
}

func fastTextOrNull(b []byte, pos int, want bool) (string, int, bool) {
	if pos >= len(b) {
		return "", 0, false
	}
	if b[pos] == '"' {
		if !want {
			_, next, ok := jsonStringSpan(b, pos)
			return "", next, ok
		}
		s, _, next, ok := scanJSONString(b, pos)
		return s, next, ok
	}
	if next, ok := consumeLiteral(b, pos, "null"); ok {
		return "", next, true
	}
	return "", 0, false
}

func fastSourceAt(b []byte, pos int) (*fastSource, int, bool) {
	if pos >= len(b) {
		return nil, 0, false
	}
	if next, ok := consumeLiteral(b, pos, "null"); ok {
		return nil, next, true
	}
	if b[pos] != '{' {
		return nil, 0, false
	}
	pos = skipJSONWS(b, pos+1)
	if pos < len(b) && b[pos] == '}' {
		return &fastSource{}, pos + 1, true
	}
	s := &fastSource{}
	var seenType, seenMedia, seenData bool
	for {
		pos = skipJSONWS(b, pos)
		key, next, ok := plainStringAt(b, pos)
		if !ok {
			return nil, 0, false
		}
		pos = skipJSONWS(b, next)
		if pos >= len(b) || b[pos] != ':' {
			return nil, 0, false
		}
		pos = skipJSONWS(b, pos+1)
		switch {
		case bytes.Equal(key, []byte("type")):
			if seenType {
				return nil, 0, false
			}
			seenType = true
			s.typ, pos, ok = fastStringOrNull(b, pos)
		case bytes.Equal(key, []byte("mediaType")):
			if seenMedia {
				return nil, 0, false
			}
			seenMedia = true
			s.mediaType, pos, ok = fastStringOrNull(b, pos)
		case bytes.Equal(key, []byte("data")):
			if seenData {
				return nil, 0, false
			}
			seenData = true
			if pos < len(b) && b[pos] == '"' {
				s.rawData, pos, ok = plainStringAt(b, pos)
			} else if next, nullOK := consumeLiteral(b, pos, "null"); nullOK {
				s.rawData, pos, ok = nil, next, true
			} else {
				ok = false
			}
		default:
			if foldEqual(key, "type") || foldEqual(key, "mediatype") || foldEqual(key, "data") {
				return nil, 0, false
			}
			pos, ok = skipScalarValue(b, pos)
		}
		if !ok {
			return nil, 0, false
		}
		pos = skipJSONWS(b, pos)
		if pos >= len(b) {
			return nil, 0, false
		}
		switch b[pos] {
		case ',':
			pos++
		case '}':
			return s, pos + 1, true
		default:
			return nil, 0, false
		}
	}
}

// rawContent receives the raw JSON value of a field without copying it when
// encoding/json hands it a slice of the source bytes.
type rawContent struct {
	b []byte
}

func (r *rawContent) UnmarshalJSON(b []byte) error {
	r.b = b
	return nil
}

type toolResultFields struct {
	ID           string                  `json:"id,omitempty"`
	Type         string                  `json:"type"`
	ToolUseID    string                  `json:"toolUseId"`
	Content      rawContent              `json:"content,omitempty"`
	Elided       *protocol.Elided        `json:"elided,omitempty"`
	IsError      *bool                   `json:"isError,omitempty"`
	ModelContent string                  `json:"modelContent,omitempty"`
	RespondedBy  *protocol.MessageAuthor `json:"respondedBy,omitempty"`
}

// decodeToolResult reads a tool_result block, keeping Content as a slice of
// raw so a large picture result is not copied.
func decodeToolResult(raw []byte) (protocol.ToolResult, bool) {
	if r, ok := decodeToolResultFast(raw); ok {
		return r, true
	}
	return decodeToolResultSlow(raw)
}

// decodeToolResultFast finds a single exact "content" field with a string or
// array value, replaces its value with null in a small copy of the block, and
// lets encoding/json read every other field. Anything else falls back.
func decodeToolResultFast(raw []byte) (protocol.ToolResult, bool) {
	pos := skipJSONWS(raw, 0)
	if pos >= len(raw) || raw[pos] != '{' {
		return protocol.ToolResult{}, false
	}
	pos = skipJSONWS(raw, pos+1)
	if pos < len(raw) && raw[pos] == '}' {
		return protocol.ToolResult{}, false
	}
	contentStart, contentEnd := 0, 0
	seenContent := false
	for {
		pos = skipJSONWS(raw, pos)
		key, next, ok := plainStringAt(raw, pos)
		if !ok {
			return protocol.ToolResult{}, false
		}
		pos = skipJSONWS(raw, next)
		if pos >= len(raw) || raw[pos] != ':' {
			return protocol.ToolResult{}, false
		}
		pos = skipJSONWS(raw, pos+1)
		if bytes.Equal(key, []byte("content")) {
			if seenContent || pos >= len(raw) {
				return protocol.ToolResult{}, false
			}
			seenContent = true
			contentStart = pos
			if raw[pos] == '"' {
				_, next, ok := jsonStringSpan(raw, pos)
				if !ok {
					return protocol.ToolResult{}, false
				}
				pos = next
			} else if raw[pos] == '[' {
				_, end, ok := fastResultArray(raw, pos, false, false, false)
				if !ok {
					return protocol.ToolResult{}, false
				}
				pos = end
			} else {
				return protocol.ToolResult{}, false
			}
			contentEnd = pos
		} else {
			if foldEqual(key, "content") {
				return protocol.ToolResult{}, false
			}
			pos, ok = skipScalarValue(raw, pos)
			if !ok {
				return protocol.ToolResult{}, false
			}
		}
		pos = skipJSONWS(raw, pos)
		if pos >= len(raw) {
			return protocol.ToolResult{}, false
		}
		switch raw[pos] {
		case ',':
			pos++
		case '}':
			pos++
			if !seenContent || skipJSONWS(raw, pos) != len(raw) {
				return protocol.ToolResult{}, false
			}
			buf := make([]byte, 0, len(raw)-(contentEnd-contentStart)+4)
			buf = append(buf, raw[:contentStart]...)
			buf = append(buf, "null"...)
			buf = append(buf, raw[contentEnd:]...)
			var f toolResultFields
			if json.Unmarshal(buf, &f) != nil {
				return protocol.ToolResult{}, false
			}
			return protocol.ToolResult{
				ID:           f.ID,
				Type:         f.Type,
				ToolUseID:    f.ToolUseID,
				Content:      json.RawMessage(raw[contentStart:contentEnd:contentEnd]),
				Elided:       f.Elided,
				IsError:      f.IsError,
				ModelContent: f.ModelContent,
				RespondedBy:  f.RespondedBy,
			}, true
		default:
			return protocol.ToolResult{}, false
		}
	}
}

func decodeToolResultSlow(raw []byte) (protocol.ToolResult, bool) {
	var f toolResultFields
	if json.Unmarshal(raw, &f) != nil {
		return protocol.ToolResult{}, false
	}
	content := f.Content.b
	if content != nil && !inBytes(raw, content) {
		content = append([]byte(nil), content...)
	}
	if content != nil {
		content = content[:len(content):len(content)]
	}
	return protocol.ToolResult{
		ID:           f.ID,
		Type:         f.Type,
		ToolUseID:    f.ToolUseID,
		Content:      json.RawMessage(content),
		Elided:       f.Elided,
		IsError:      f.IsError,
		ModelContent: f.ModelContent,
		RespondedBy:  f.RespondedBy,
	}, true
}

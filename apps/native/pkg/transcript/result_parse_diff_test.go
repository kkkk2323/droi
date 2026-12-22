package transcript

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
)

// Reference copies of the previous result readers, kept here so the new
// implementation can be checked against the exact old behaviour.

type refResultPart struct {
	Type   string `json:"type"`
	Text   string `json:"text"`
	Source *struct {
		Type      string `json:"type"`
		MediaType string `json:"mediaType"`
		Data      string `json:"data"`
	} `json:"source"`
}

func refResultParts(r *protocol.ToolResult) (string, []refResultPart, bool) {
	if r == nil || len(r.Content) == 0 {
		return "", nil, false
	}
	var s string
	if json.Unmarshal(r.Content, &s) == nil {
		return s, nil, true
	}
	var parts []refResultPart
	if json.Unmarshal(r.Content, &parts) == nil {
		return "", parts, false
	}
	return "", nil, false
}

func refResultText(r *protocol.ToolResult) string {
	s, parts, isString := refResultParts(r)
	if isString {
		return s
	}
	var texts []string
	for _, p := range parts {
		if p.Type == "text" {
			texts = append(texts, p.Text)
		}
	}
	return strings.Join(texts, "\n")
}

func refResultImages(r *protocol.ToolResult) []Image {
	_, parts, _ := refResultParts(r)
	var out []Image
	for _, p := range parts {
		if p.Type == "image" && p.Source != nil && p.Source.Type == "base64" {
			out = append(out, Image{p.Source.MediaType, p.Source.Data})
		}
	}
	return out
}

func refTextParts(r *protocol.ToolResult) []string {
	s, parts, isString := refResultParts(r)
	if isString {
		if s == "" {
			return nil
		}
		return []string{s}
	}
	var out []string
	for _, p := range parts {
		if p.Type == "text" {
			out = append(out, p.Text)
		}
	}
	return out
}

func refRunAnswer(r *protocol.ToolResult) (run, status string) {
	parts := refTextParts(r)
	if len(parts) == 0 {
		return "", ""
	}
	return runStatus(parts[len(parts)-1])
}

func refReadScriptRun(c *ToolCall) ScriptRun {
	run := ScriptRun{Images: refResultImages(c.Result)}
	parts := refTextParts(c.Result)
	if len(parts) == 0 {
		return run
	}
	env := parseEnvelope(parts[len(parts)-1])
	if env == nil {
		if c.Result.IsError != nil && *c.Result.IsError {
			run.Status, run.Error = "failed", strings.Join(parts, "\n")
		} else {
			run.Output = strings.Join(parts, "\n")
		}
		return run
	}
	parts = parts[:len(parts)-1]
	run.Status = env.Status
	run.Error, _ = env.Error.(string)
	if env.Result != nil {
		if s, ok := env.Result.(string); ok {
			run.Value = s
		} else {
			b, _ := json.MarshalIndent(env.Result, "", "  ")
			run.Value = string(b)
		}
	} else if p, ok := env.ResultPath.(string); ok {
		run.Value = l10n.L("Saved to %s", p)
	}
	for i, p := range parts {
		if t := strings.TrimSpace(p); closingLine.MatchString(t) {
			run.Stats, run.LogPath = readClosingLine(t)
			parts = append(parts[:i:i], parts[i+1:]...)
			break
		}
	}
	run.Output = strings.Join(parts, "\n")
	return run
}

func resultDiffCases() []struct {
	name    string
	content []byte
	isError bool
} {
	str := func(s string) []byte { return []byte(s) }
	return []struct {
		name    string
		content []byte
		isError bool
	}{
		{"nil", nil, false},
		{"empty", str(""), false},
		{"spaces", str("  \n\t "), false},
		{"null", str("null"), false},
		{"null-spaces", str("  null \n"), false},
		{"null-trailing", str("null null"), false},
		{"plain-string", str(`"hello"`), false},
		{"empty-string", str(`""`), false},
		{"string-spaces", str(" \t\n\r\"hello\" \n"), false},
		{"string-escapes", str(`"a\nb\"c\\d\u00e9\ud83d\ude00"`), false},
		{"string-invalid-escape", str(`"bad\q"`), false},
		{"string-unterminated", str(`"abc`), false},
		{"string-trailing", str(`"a" x`), false},
		{"empty-array", str(`[]`), false},
		{"empty-array-spaces", str(" \n [ ] \t"), false},
		{"array-null-item", str(`[null]`), false},
		{"mixed-parts", str(`[{"type":"text","text":"one"},{"type":"image","source":{"type":"base64","mediaType":"image/png","data":"AAAA"}},{"type":"text","text":"two"},{"type":"image","source":{"type":"url","url":"https://example.com/a.png"}}]`), false},
		{"url-picture", str(`[{"type":"image","source":{"type":"url","url":"https://example.com/a.png"}}]`), false},
		{"missing-source", str(`[{"type":"image"}]`), false},
		{"null-source", str(`[{"type":"image","source":null},{"type":"text","text":"x"}]`), false},
		{"source-number", str(`[{"type":"text","text":"x","source":5}]`), false},
		{"source-array", str(`[{"type":"text","text":"x","source":[]}]`), false},
		{"source-string", str(`[{"type":"text","text":"x","source":"s"}]`), false},
		{"source-data-number", str(`[{"type":"image","source":{"type":"base64","data":5}}]`), false},
		{"source-data-null", str(`[{"type":"image","source":{"type":"base64","mediaType":"image/png","data":null}}]`), false},
		{"source-type-number", str(`[{"type":"image","source":{"type":5,"data":"AA=="}}]`), false},
		{"source-null-fields", str(`[{"type":"image","source":{"type":null,"mediaType":null,"data":null}}]`), false},
		{"source-unknown-fields", str(`[{"type":"image","source":{"type":"base64","mediaType":"image/png","data":"QQ==","extra":[1,2,{"a":true}]}}]`), false},
		{"unknown-fields", str(`[{"type":"text","text":"hi","extra":{"a":[1,2]},"more":"x"}]`), false},
		{"part-extra-scalar-keys", str(`[{"type":"text","text":"hi","tool_use_id":"p1","flag":true,"off":false,"none":null}]`), false},
		{"source-extra-scalar-keys", str(`[{"type":"image","source":{"type":"base64","mediaType":"image/png","data":"QQ==","tool_use_id":"s1","flag":true,"none":null}}]`), false},
		{"part-only-snake-case", str(`[{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"QQ=="},"tool_use_id":"p1"}]`), false},
		{"source-case-folded-mediatype", str(`[{"type":"image","source":{"type":"base64","MEDIATYPE":"image/jpeg","data":"QQ=="}}]`), false},
		{"part-case-folded-text", str(`[{"type":"text","Text":"hi"}]`), false},
		{"part-unknown-object", str(`[{"type":"text","text":"hi","extra":{"a":[1,2]}}]`), false},
		{"source-unknown-object", str(`[{"type":"image","source":{"type":"base64","mediaType":"image/png","data":"QQ==","extra":{"x":true}}}]`), false},
		{"part-escaped-key", str(`[{"\u0074ype":"text","te\u0078t":"hi"}]`), false},
		{"part-non-ascii-key", str(`[{"type":"text","text":"hi","téxt":"x"}]`), false},
		{"duplicate-keys", str(`[{"type":"text","text":"a","text":"b"}]`), false},
		{"duplicate-wrong-then-right", str(`[{"type":"text","text":5,"text":"b"}]`), false},
		{"duplicate-right-then-wrong", str(`[{"type":"text","text":"b","text":5}]`), false},
		{"duplicate-source", str(`[{"type":"image","source":{"type":"base64","data":"AA=="},"source":{"type":"base64","data":"BB=="}}]`), false},
		{"duplicate-source-wrong", str(`[{"type":"image","source":{"type":"base64","data":"AA=="},"source":5}]`), false},
		{"case-keys", str(`[{"TYPE":"text","Text":"hi","SOURCE":{"TYPE":"base64","MEDIATYPE":"image/jpeg","DATA":"QQ=="}}]`), false},
		{"case-keys-mixed", str(`[{"Type":"image","source":{"Type":"base64","MediaType":"image/png","Data":"AA=="}},{"type":"TEXT","TEXT":"done"}]`), false},
		{"unicode-keys-values", str(`[{"\u0074ype":"text","te\u0078t":"h\u0069"},{"type":"image","source":{"type":"base64","mediaType":"image/png","data":"\u0041\u0041=="}}]`), false},
		{"invalid-utf8", []byte("{\"type\":\"text\",\"text\":\"a\xffb\"}"), false},
		{"invalid-utf8-array", []byte("[{\"type\":\"text\",\"text\":\"a\xffb\"}]"), false},
		{"invalid-utf8-data-array", []byte("[{\"type\":\"image\",\"source\":{\"type\":\"base64\",\"data\":\"a\xffb\"}}]"), false},
		{"control-data-array", []byte("[{\"type\":\"image\",\"source\":{\"type\":\"base64\",\"data\":\"a\x01b\"}}]"), false},
		{"top-number", str(`123`), false},
		{"top-number-exp", str(`-1.5e2`), false},
		{"top-object", str(`{"type":"text","text":"x"}`), false},
		{"top-true", str(`true`), false},
		{"top-false", str(`false`), false},
		{"array-number-item", str(`[1]`), false},
		{"array-object-item-missing-type", str(`[{}]`), false},
		{"array-nested-array", str(`[[1]]`), false},
		{"array-string-item", str(`["x"]`), false},
		{"truncated-array", str(`[`), false},
		{"truncated-object", str(`[{"type":"text","text":"x"`), false},
		{"truncated-top-object", str(`{"type":"text","text":"x"`), false},
		{"truncated-string", str(`"unterminated`), false},
		{"array-trailing", str(`[{"type":"text","text":"a"}] trailing`), false},
		{"array-two-values", str(`[] {}`), false},
		{"bad-escape-text", str(`[{"type":"text","text":"bad\q"}]`), false},
		{"bad-escape-data", str(`[{"type":"image","source":{"type":"base64","data":"bad\q"}}]`), false},
		{"wrong-type-text-number", str(`[{"type":"text","text":7}]`), false},
		{"wrong-type-type-number", str(`[{"type":7,"text":"x"}]`), false},
		{"text-null", str(`[{"type":"text","text":null}]`), false},
		{"empty-text-part", str(`[{"type":"text","text":""}]`), false},
		// ScriptRun cases.
		{"run-env-string", str(`"{\"toolCallId\":\"run-1\",\"status\":\"running\"}"`), false},
		{"run-parts-completed", str(`[{"type":"text","text":"out"},{"type":"text","text":"[Script completed · 2 calls · 86 B in sandbox · retained: r1 · log: /tmp/l.log]"},{"type":"text","text":"{\"toolCallId\":\"run-1\",\"status\":\"completed\",\"result\":{\"files\":2}}"},{"type":"image","source":{"type":"base64","mediaType":"image/png","data":"AAAA"}}]`), false},
		{"run-parts-failed", str(`[{"type":"text","text":"[Script failed at 2:5 · 1 call completed · 0 B emitted · log: /l]"},{"type":"text","text":"{\"toolCallId\":\"run-1\",\"status\":\"failed\",\"error\":\"ReferenceError: x is not defined\"}"}]`), false},
		{"run-parts-result-string", str(`[{"type":"text","text":"{\"toolCallId\":\"run-1\",\"status\":\"completed\",\"result\":\"done\"}"}]`), false},
		{"run-parts-result-path", str(`[{"type":"text","text":"{\"toolCallId\":\"run-1\",\"status\":\"completed\",\"resultPath\":\"/tmp/out.json\"}"}]`), false},
		{"run-parts-error-flag", str(`[{"type":"text","text":"Script is not available"}]`), true},
		{"run-parts-empty-text", str(`[{"type":"text","text":""}]`), false},
		{"run-parts-env-bad-status", str(`[{"type":"text","text":"{\"toolCallId\":\"run-1\",\"status\":\"weird\"}"}]`), false},
		{"run-parts-broken-env", str(`[{"type":"text","text":"{\"toolCallId\":\"run-1\"}"}]`), false},
		{"run-parts-envelope-first", str(`[{"type":"text","text":"{\"toolCallId\":\"run-1\",\"status\":\"running\"}"},{"type":"text","text":"tail"}]`), false},
	}
}

func TestResultReadersMatchReference(t *testing.T) {
	t.Parallel()
	for _, tc := range resultDiffCases() {
		r := &protocol.ToolResult{Content: json.RawMessage(tc.content)}
		if tc.isError {
			yes := true
			r.IsError = &yes
		}
		c := &ToolCall{Result: r}

		if got, want := ResultText(r), refResultText(r); got != want {
			t.Errorf("%s: ResultText = %q, want %q", tc.name, got, want)
		}
		if got, want := ResultImages(r), refResultImages(r); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: ResultImages = %#v, want %#v", tc.name, got, want)
		}
		if got, want := textParts(r), refTextParts(r); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: textParts = %#v, want %#v", tc.name, got, want)
		}
		texts, images := parseResult(r)
		if got, want := strings.Join(texts, "\n"), refResultText(r); got != want {
			t.Errorf("%s: parseResult text = %q, want %q", tc.name, got, want)
		}
		if got, want := images, refResultImages(r); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: parseResult images = %#v, want %#v", tc.name, got, want)
		}
		gotR, gotS := runAnswer(r)
		wantR, wantS := refRunAnswer(r)
		if gotR != wantR || gotS != wantS {
			t.Errorf("%s: runAnswer = %q,%q, want %q,%q", tc.name, gotR, gotS, wantR, wantS)
		}
		if got, want := ReadScriptRun(c), refReadScriptRun(c); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: ReadScriptRun = %#v, want %#v", tc.name, got, want)
		}
	}
	// nil result
	if got, want := ResultText(nil), refResultText(nil); got != want {
		t.Errorf("nil ResultText = %q, want %q", got, want)
	}
	if got, want := ResultImages(nil), refResultImages(nil); !reflect.DeepEqual(got, want) {
		t.Errorf("nil ResultImages = %#v, want %#v", got, want)
	}
	if got, want := textParts(nil), refTextParts(nil); !reflect.DeepEqual(got, want) {
		t.Errorf("nil textParts = %#v, want %#v", got, want)
	}
	if gotR, gotS := runAnswer(nil); gotR != "" || gotS != "" {
		t.Errorf("nil runAnswer = %q,%q, want empty", gotR, gotS)
	}
	if got, want := ReadScriptRun(&ToolCall{}), refReadScriptRun(&ToolCall{}); !reflect.DeepEqual(got, want) {
		t.Errorf("nil ReadScriptRun = %#v, want %#v", got, want)
	}
}

func FuzzResultReadersMatchReference(f *testing.F) {
	for _, tc := range resultDiffCases() {
		f.Add(tc.content, tc.isError)
	}
	f.Fuzz(func(t *testing.T, content []byte, isError bool) {
		r := &protocol.ToolResult{Content: json.RawMessage(content)}
		if isError {
			yes := true
			r.IsError = &yes
		}
		c := &ToolCall{Result: r}
		if got, want := ResultText(r), refResultText(r); got != want {
			t.Fatalf("ResultText(%q) = %q, want %q", content, got, want)
		}
		if got, want := ResultImages(r), refResultImages(r); !reflect.DeepEqual(got, want) {
			t.Fatalf("ResultImages(%q) = %#v, want %#v", content, got, want)
		}
		if got, want := textParts(r), refTextParts(r); !reflect.DeepEqual(got, want) {
			t.Fatalf("textParts(%q) = %#v, want %#v", content, got, want)
		}
		gotR, gotS := runAnswer(r)
		wantR, wantS := refRunAnswer(r)
		if gotR != wantR || gotS != wantS {
			t.Fatalf("runAnswer(%q) = %q,%q want %q,%q", content, gotR, gotS, wantR, wantS)
		}
		if got, want := ReadScriptRun(c), refReadScriptRun(c); !reflect.DeepEqual(got, want) {
			t.Fatalf("ReadScriptRun(%q) = %#v, want %#v", content, got, want)
		}
	})
}

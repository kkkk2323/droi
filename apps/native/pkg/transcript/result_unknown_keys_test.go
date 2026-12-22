package transcript

import (
	"encoding/json"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"github.com/kkkk2323/droid-sdk-go/protocol"
)

func stringInBytes(src []byte, s string) bool {
	if len(s) == 0 {
		return true
	}
	if len(s) > len(src) {
		return false
	}
	sp := uintptr(unsafe.Pointer(unsafe.StringData(s)))
	bp := uintptr(unsafe.Pointer(unsafe.SliceData(src)))
	return sp >= bp && sp-bp <= uintptr(len(src)-len(s))
}

func TestResultUnknownKeysExpectedValues(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		content    string
		wantText   string
		wantImages []Image
		wantFastOK bool
	}{
		{"part-extra-scalar-keys", `[{"type":"text","text":"hi","tool_use_id":"p1","flag":true,"off":false,"none":null}]`, "hi", nil, true},
		{"source-extra-scalar-keys", `[{"type":"image","source":{"type":"base64","mediaType":"image/png","data":"QQ==","tool_use_id":"s1","flag":true,"none":null}}]`, "", []Image{{MediaType: "image/png", Data: "QQ=="}}, true},
		{"part-only-snake-case", `[{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"QQ=="},"tool_use_id":"p1"}]`, "", []Image{{MediaType: "", Data: "QQ=="}}, true},
		{"source-case-folded-mediatype", `[{"type":"image","source":{"type":"base64","MEDIATYPE":"image/jpeg","data":"QQ=="}}]`, "", []Image{{MediaType: "image/jpeg", Data: "QQ=="}}, false},
		{"part-case-folded-text", `[{"type":"text","Text":"hi"}]`, "hi", nil, false},
		{"part-unknown-object", `[{"type":"text","text":"hi","extra":{"a":[1,2]}}]`, "hi", nil, false},
		{"source-unknown-object", `[{"type":"image","source":{"type":"base64","mediaType":"image/png","data":"QQ==","extra":{"x":true}}}]`, "", []Image{{MediaType: "image/png", Data: "QQ=="}}, false},
		{"part-escaped-key", `[{"\u0074ype":"text","te\u0078t":"hi"}]`, "hi", nil, false},
		{"part-non-ascii-key", `[{"type":"text","text":"hi","téxt":"x"}]`, "hi", nil, false},
	}
	for _, tc := range cases {
		r := &protocol.ToolResult{Content: json.RawMessage(tc.content)}
		_, fastOK := fastResultParse(r.Content, true, true)
		if fastOK != tc.wantFastOK {
			t.Errorf("%s: fastResultParse ok = %v, want %v", tc.name, fastOK, tc.wantFastOK)
		}
		if got := ResultText(r); got != tc.wantText {
			t.Errorf("%s: ResultText = %q, want %q", tc.name, got, tc.wantText)
		}
		if got := ResultImages(r); !reflect.DeepEqual(got, tc.wantImages) {
			t.Errorf("%s: ResultImages = %#v, want %#v", tc.name, got, tc.wantImages)
		}
		if got, want := ResultText(r), refResultText(r); got != want {
			t.Errorf("%s: ResultText = %q, reference %q", tc.name, got, want)
		}
		if got, want := ResultImages(r), refResultImages(r); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: ResultImages = %#v, reference %#v", tc.name, got, want)
		}
		if got, want := textParts(r), refTextParts(r); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: textParts = %#v, reference %#v", tc.name, got, want)
		}
	}
}

func TestToolResultUnknownKeysExpectedValues(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name           string
		raw            string
		wantToolUseID  string
		wantIsError    bool
		wantModel      string
		wantContentSub string
	}{
		{"extra-tool-use-id", `{"type":"tool_result","toolUseId":"run-1","tool_use_id":"legacy-1","content":[{"type":"text","text":"hi"}]}`, "run-1", false, "", `"hi"`},
		{"only-snake-case-keys", `{"type":"tool_result","tool_use_id":"legacy-1","is_error":true,"model_content":"m","content":[{"type":"text","text":"hi"},{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"QQ=="}}]}`, "", false, "", `"media_type":"image/jpeg"`},
		{"case-folded-tooluseid", `{"type":"tool_result","ToolUseID":"run-1","content":[{"type":"text","text":"hi"}]}`, "run-1", false, "", `"hi"`},
		{"unknown-object-key", `{"type":"tool_result","toolUseId":"run-1","extra":{"a":[1,2]},"content":[{"type":"text","text":"hi"}]}`, "run-1", false, "", `"hi"`},
	}
	for _, tc := range cases {
		raw := []byte(tc.raw)
		r, ok := decodeToolResult(raw)
		if !ok {
			t.Fatalf("%s: decodeToolResult failed", tc.name)
		}
		if r.ToolUseID != tc.wantToolUseID {
			t.Errorf("%s: ToolUseID = %q, want %q", tc.name, r.ToolUseID, tc.wantToolUseID)
		}
		if (r.IsError != nil) != tc.wantIsError || r.IsError != nil && !*r.IsError {
			t.Errorf("%s: IsError = %v, want %v", tc.name, r.IsError, tc.wantIsError)
		}
		if r.ModelContent != tc.wantModel {
			t.Errorf("%s: ModelContent = %q, want %q", tc.name, r.ModelContent, tc.wantModel)
		}
		if !strings.Contains(string(r.Content), tc.wantContentSub) {
			t.Errorf("%s: Content = %s, want substring %s", tc.name, r.Content, tc.wantContentSub)
		}
		if !inBytes(raw, r.Content) {
			t.Errorf("%s: Content was copied instead of aliasing raw", tc.name)
		}
	}
}

func TestLargePictureWithExtraStringKeyDoesNotCopyBase64(t *testing.T) {
	data := strings.Repeat("A", 1<<20)
	cases := []struct {
		name          string
		raw           string
		wantToolUseID string
	}{
		{"part", `{"type":"tool_result","toolUseId":"u1","content":[{"type":"image","tool_use_id":"p1","source":{"type":"base64","mediaType":"image/jpeg","data":"` + data + `"}}]}`, "u1"},
		{"source", `{"type":"tool_result","toolUseId":"u1","content":[{"type":"image","source":{"type":"base64","mediaType":"image/jpeg","data":"` + data + `","tool_use_id":"s1"}}]}`, "u1"},
		{"snake-top", `{"type":"tool_result","tool_use_id":"u1","is_error":false,"model_content":"m","content":[{"type":"image","source":{"type":"base64","mediaType":"image/jpeg","data":"` + data + `"}}]}`, ""},
	}
	for _, tc := range cases {
		raw := []byte(tc.raw)
		r, ok := decodeToolResult(raw)
		if !ok {
			t.Fatalf("%s: decodeToolResult failed", tc.name)
		}
		if r.ToolUseID != tc.wantToolUseID {
			t.Fatalf("%s: ToolUseID = %q, want %q", tc.name, r.ToolUseID, tc.wantToolUseID)
		}
		if !inBytes(raw, r.Content) {
			t.Fatalf("%s: decodeToolResult copied Content instead of aliasing raw", tc.name)
		}
		images := ResultImages(&r)
		if len(images) != 1 {
			t.Fatalf("%s: ResultImages = %d images, want 1", tc.name, len(images))
		}
		if images[0].Data != data || images[0].MediaType != "image/jpeg" {
			t.Fatalf("%s: ResultImages mediaType %q, data length %d", tc.name, images[0].MediaType, len(images[0].Data))
		}
		if !stringInBytes(raw, images[0].Data) {
			t.Fatalf("%s: ResultImages copied the base64 data", tc.name)
		}
		if _, fastOK := fastResultParse(r.Content, false, true); !fastOK {
			t.Fatalf("%s: fastResultParse fell back with an extra string key", tc.name)
		}

		runtime.GC()
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		const runs = 20
		var sink []Image
		for i := 0; i < runs; i++ {
			r, ok := decodeToolResult(raw)
			if !ok {
				t.Fatalf("%s: decodeToolResult failed in loop", tc.name)
			}
			sink = ResultImages(&r)
		}
		runtime.ReadMemStats(&m1)
		perRun := (m1.TotalAlloc - m0.TotalAlloc) / runs
		if len(sink) != 1 || len(sink[0].Data) != len(data) {
			t.Fatalf("%s: unexpected sink result", tc.name)
		}
		t.Logf("%s: base64=%d bytes allocated=%d bytes/run over %d runs", tc.name, len(data), perRun, runs)
		if perRun > 64*1024 {
			t.Fatalf("%s: allocated %d bytes per run, want no copy of %d byte base64", tc.name, perRun, len(data))
		}
	}
}

type toolResultShapeCase struct {
	name              string
	raw               string
	wantOK            bool
	wantToolUseID     string
	wantIsErrorSet    bool
	wantIsError       bool
	wantModelContent  string
	wantContentSub    string
	wantContentEmpty  bool
	wantElidedSet     bool
	wantElidedBytes   int64
	wantRespondedSet  bool
	wantRespondedUser string
}

func toolResultShapeCases() []toolResultShapeCase {
	content := `[{"type":"text","text":"hi"}]`
	return []toolResultShapeCase{
		{"top-snake-extra-before-after", `{"type":"tool_result","tool_use_id":"legacy-1","extra":"before","toolUseId":"run-1","is_error":true,"model_content":"m","content":` + content + `,"isError":false,"extraAfter":true}`, true, "run-1", true, false, "", `"hi"`, false, false, 0, false, ""},
		{"extra-before-content", `{"type":"tool_result","toolUseId":"run-1","extra":"x","content":` + content + `}`, true, "run-1", false, false, "", `"hi"`, false, false, 0, false, ""},
		{"extra-after-content", `{"type":"tool_result","toolUseId":"run-1","content":` + content + `,"extra":true}`, true, "run-1", false, false, "", `"hi"`, false, false, 0, false, ""},
		{"content-twice", `{"type":"tool_result","toolUseId":"run-1","content":[{"type":"text","text":"a"}],"content":` + content + `}`, true, "run-1", false, false, "", `"hi"`, false, false, 0, false, ""},
		{"content-case-folded", `{"type":"tool_result","ToolUseID":"run-1","Content":` + content + `}`, true, "run-1", false, false, "", `"hi"`, false, false, 0, false, ""},
		{"content-case-upper", `{"type":"tool_result","toolUseId":"run-1","CONTENT":` + content + `}`, true, "run-1", false, false, "", `"hi"`, false, false, 0, false, ""},
		{"content-escaped-key", `{"type":"tool_result","toolUseId":"run-1","con\u0074ent":` + content + `}`, true, "run-1", false, false, "", `"hi"`, false, false, 0, false, ""},
		{"elided-before-content", `{"type":"tool_result","elided":{"bytes":12},"toolUseId":"run-1","content":` + content + `}`, true, "run-1", false, false, "", `"hi"`, false, true, 12, false, ""},
		{"elided-after-content", `{"type":"tool_result","toolUseId":"run-1","content":` + content + `,"elided":{"bytes":34,"lines":2}}`, true, "run-1", false, false, "", `"hi"`, false, true, 34, false, ""},
		{"responded-before-content", `{"type":"tool_result","respondedBy":{"userId":"u1","name":"Ada"},"toolUseId":"run-1","content":` + content + `}`, true, "run-1", false, false, "", `"hi"`, false, false, 0, true, "u1"},
		{"responded-after-content", `{"type":"tool_result","toolUseId":"run-1","content":` + content + `,"respondedBy":{"userId":"u1","name":"Ada"}}`, true, "run-1", false, false, "", `"hi"`, false, false, 0, true, "u1"},
		{"trailing-garbage", `{"type":"tool_result","toolUseId":"run-1","content":` + content + `} x`, false, "", false, false, "", "", true, false, 0, false, ""},
		{"truncated-block", `{"type":"tool_result","toolUseId":"run-1","content":` + content, false, "", false, false, "", "", true, false, 0, false, ""},
		{"content-missing", `{"type":"tool_result","toolUseId":"run-1"}`, true, "run-1", false, false, "", "", true, false, 0, false, ""},
		{"escaped-key-before-content", `{"type":"tool_result","toolUse\u0049d":"run-1","content":` + content + `}`, true, "run-1", false, false, "", `"hi"`, false, false, 0, false, ""},
		{"object-key-before-content", `{"type":"tool_result","toolUseId":"run-1","extra":{"a":1},"content":` + content + `}`, true, "run-1", false, false, "", `"hi"`, false, false, 0, false, ""},
	}
}

func TestDecodeBlockTopLevelShapesExpectedValues(t *testing.T) {
	t.Parallel()
	for _, tc := range toolResultShapeCases() {
		raw := []byte(tc.raw)
		got, ok := decodeToolResult(raw)
		if ok != tc.wantOK {
			t.Errorf("%s: ok = %v, want %v", tc.name, ok, tc.wantOK)
			continue
		}
		want, wantOK := refDecodeToolResultBlock(protocol.ContentBlock{Type: protocol.ContentBlockTypeToolResult, Raw: raw})
		if wantOK != ok || ok && !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %#v, reference %#v (ok %v/%v)", tc.name, got, want, ok, wantOK)
			continue
		}
		if !ok {
			continue
		}
		if got.ToolUseID != tc.wantToolUseID {
			t.Errorf("%s: ToolUseID = %q, want %q", tc.name, got.ToolUseID, tc.wantToolUseID)
		}
		if (got.IsError != nil) != tc.wantIsErrorSet || got.IsError != nil && *got.IsError != tc.wantIsError {
			t.Errorf("%s: IsError = %v, want set=%v value=%v", tc.name, got.IsError, tc.wantIsErrorSet, tc.wantIsError)
		}
		if got.ModelContent != tc.wantModelContent {
			t.Errorf("%s: ModelContent = %q, want %q", tc.name, got.ModelContent, tc.wantModelContent)
		}
		if tc.wantContentEmpty {
			if len(got.Content) != 0 {
				t.Errorf("%s: Content = %q, want empty", tc.name, got.Content)
			}
		} else if !strings.Contains(string(got.Content), tc.wantContentSub) {
			t.Errorf("%s: Content = %s, want substring %s", tc.name, got.Content, tc.wantContentSub)
		}
		if (got.Elided != nil) != tc.wantElidedSet || got.Elided != nil && got.Elided.Bytes != tc.wantElidedBytes {
			t.Errorf("%s: Elided = %#v, want set=%v bytes=%d", tc.name, got.Elided, tc.wantElidedSet, tc.wantElidedBytes)
		}
		if (got.RespondedBy != nil) != tc.wantRespondedSet || got.RespondedBy != nil && got.RespondedBy.UserID != tc.wantRespondedUser {
			t.Errorf("%s: RespondedBy = %#v, want set=%v user=%q", tc.name, got.RespondedBy, tc.wantRespondedSet, tc.wantRespondedUser)
		}
		if !inBytes(raw, got.Content) {
			t.Errorf("%s: Content was copied instead of aliasing raw", tc.name)
		}
	}
}

func TestToolResultContentCapacityCapped(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		raw  string
	}{
		{"fast-array", `{"type":"tool_result","toolUseId":"u1","content":[{"type":"text","text":"hi"}]}`},
		{"fast-string", `{"type":"tool_result","toolUseId":"u1","content":"hello"}`},
		{"slow-duplicate-content", `{"type":"tool_result","toolUseId":"u1","content":[{"type":"text","text":"a"}],"content":[{"type":"text","text":"b"}]}`},
		{"slow-escaped-content-key", `{"type":"tool_result","toolUseId":"u1","con\u0074ent":[{"type":"text","text":"hi"}]}`},
	}
	for _, tc := range cases {
		raw := []byte(tc.raw)
		got, ok := decodeToolResult(raw)
		if !ok {
			t.Fatalf("%s: decodeToolResult failed", tc.name)
		}
		if cap(got.Content) != len(got.Content) {
			t.Errorf("%s: cap(Content) = %d, want len %d", tc.name, cap(got.Content), len(got.Content))
		}
		before := append([]byte(nil), raw...)
		got.Content = append(got.Content, 'X')
		if !reflect.DeepEqual(raw, before) {
			t.Errorf("%s: append to Content changed the block raw bytes", tc.name)
		}
	}
	if sub := within([]byte(`{"a":"hi"}`), []byte(`"hi"`)); cap(sub) != len(sub) {
		t.Errorf("within: cap = %d, want len %d", cap(sub), len(sub))
	}
}

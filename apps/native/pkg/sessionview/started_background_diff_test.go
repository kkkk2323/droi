package sessionview

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
	"github.com/kkkk2323/droid-sdk-go/protocol"
)

// Reference copy of the previous startedBackground reader.
func refStartedBackground(v *View, call *transcript.ToolCall) bool {
	if call == nil {
		return false
	}
	cv := v.callView(call)
	if cv.started == nil {
		b := false
		if r := call.Result; r != nil && (r.IsError == nil || !*r.IsError) &&
			bytes.Contains(r.Content, backgroundStartedNeedle) {
			b = transcript.StartedBackground(call)
		}
		cv.started = &b
	}
	return *cv.started
}

func TestStartedBackgroundMatchesReference(t *testing.T) {
	str := func(s string) json.RawMessage { return json.RawMessage(s) }
	text := func(s string) string {
		b, _ := json.Marshal(map[string]any{"type": "text", "text": s})
		return string(b)
	}
	image := `{"type":"image","source":{"type":"base64","mediaType":"image/jpeg","data":"AAAA"}}`
	run := func(name string, call *transcript.ToolCall) {
		t.Helper()
		vNew := &View{}
		vRef := &View{}
		got := vNew.startedBackground(call)
		want := refStartedBackground(vRef, call)
		if got != want {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
	run("nil", nil)
	run("nil-result", &transcript.ToolCall{})
	yes := true
	run("error", &transcript.ToolCall{Result: &protocol.ToolResult{IsError: &yes, Content: str(`"Background process started (PID: 12)"`)}})
	run("no", &transcript.ToolCall{Result: &protocol.ToolResult{IsError: &[]bool{false}[0], Content: str(`"hello"`)}})
	run("string-bg", &transcript.ToolCall{Result: &protocol.ToolResult{Content: str(`"Background process started (PID: 12)\nCommand: x"`)}})
	run("array-bg", &transcript.ToolCall{Result: &protocol.ToolResult{Content: str("[" + text("Background process started (PID: 12)") + "," + image + "]")}})
	run("data-marker-only", &transcript.ToolCall{Result: &protocol.ToolResult{Content: str("[" + text("hello") + ",{\"type\":\"image\",\"source\":{\"type\":\"base64\",\"data\":\"Background process started (PID: 12)\"}}]")}})
	run("escaped-bg", &transcript.ToolCall{Result: &protocol.ToolResult{Content: str(`"\u0042ackground process started (PID: 12)"`)}})
	run("escaped-bg-plus-data-needle", &transcript.ToolCall{Result: &protocol.ToolResult{Content: str("[" + text("\\u0042ackground process started (PID: 12)") + ",{\"type\":\"image\",\"source\":{\"type\":\"base64\",\"data\":\"Background process started (PID: 12)\"}}]")}})
	run("bad-pid", &transcript.ToolCall{Result: &protocol.ToolResult{Content: str(`"Background process started (PID: x)"`)}})
	run("invalid-json", &transcript.ToolCall{Result: &protocol.ToolResult{Content: str(`["Background process started (PID: 12)"`)}})
	run("marker-other-case", &transcript.ToolCall{Result: &protocol.ToolResult{Content: str(`"background process started (PID: 12)"`)}})
}

func FuzzStartedBackgroundMatchesReference(f *testing.F) {
	f.Add([]byte(`"Background process started (PID: 12)"`), false)
	f.Add([]byte("[{\"text\":\"Background process started (PID: 12)\",\"type\":\"text\"}]"), false)
	f.Add([]byte("[]"), false)
	f.Fuzz(func(t *testing.T, content []byte, isError bool) {
		var errPtr *bool
		if isError {
			v := true
			errPtr = &v
		}
		call := &transcript.ToolCall{Result: &protocol.ToolResult{IsError: errPtr, Content: json.RawMessage(content)}}
		got := (&View{}).startedBackground(call)
		want := refStartedBackground(&View{}, call)
		if got != want {
			t.Fatalf("startedBackground(%q, %v) = %v, want %v", content, isError, got, want)
		}
	})
}

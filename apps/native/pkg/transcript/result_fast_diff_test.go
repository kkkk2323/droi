package transcript

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/protocol"
)

func refDecodeToolResultBlock(b protocol.ContentBlock) (protocol.ToolResult, bool) {
	var r protocol.ToolResult
	if json.Unmarshal(b.Raw, &r) != nil {
		return protocol.ToolResult{}, false
	}
	r.Content = within(b.Raw, r.Content)
	return r, true
}

func refStartedJob(r *protocol.ToolResult, use protocol.ToolUse, at float64) *Job {
	text := strings.TrimSpace(refResultText(r))
	m := startedPID.FindStringSubmatch(text)
	if m == nil {
		return nil
	}
	j := &Job{ID: r.ToolUseID, StartedAt: at}
	j.PID, _ = strconv.Atoi(m[1])
	for _, line := range strings.Split(text, "\n") {
		if v, ok := strings.CutPrefix(line, "Command: "); ok && j.Command == "" {
			j.Command = v
		} else if v, ok := strings.CutPrefix(line, "Output: "); ok && j.OutputFile == "" {
			j.OutputFile = v
		}
	}
	j.withUse(use)
	return j
}

func refReadJobMessage(m *protocol.FactoryDroidMessage) *jobMessage {
	switch {
	case strings.HasPrefix(m.ID, executeCompletion):
		end := &jobEnd{id: strings.TrimPrefix(m.ID, executeCompletion)}
		if c := exitCode.FindStringSubmatch(messageText(*m)); c != nil {
			n, _ := strconv.Atoi(c[1])
			end.exitCode = &n
		}
		return &jobMessage{id: m.ID, createdAt: m.CreatedAt, blocks: blockRefsOf(m.Content), end: end}
	case strings.HasPrefix(m.ID, scriptCompletion):
		runID := idPart(m.ID[len(scriptCompletion):], 1)
		if runID == "" {
			runID = m.ID[strings.LastIndexByte(m.ID, ':')+1:]
		}
		end := &jobEnd{id: runID, script: true, status: terminalStatus(messageText(*m))}
		return &jobMessage{id: m.ID, createdAt: m.CreatedAt, blocks: blockRefsOf(m.Content), end: end}
	}
	var steps []jobStep
	for _, b := range m.Content {
		switch b.Type {
		case protocol.ContentBlockTypeToolUse:
			if !bytes.Contains(b.Raw, []byte(`"command"`)) &&
				!bytes.Contains(b.Raw, []byte(`"summary"`)) &&
				!bytes.Contains(b.Raw, []byte(ScriptTool)) &&
				!bytes.Contains(b.Raw, []byte(WaitForScriptTool)) &&
				!bytes.Contains(b.Raw, []byte(WaitForTool)) {
				continue
			}
			if id, name, ok := toolUseMeta(b.Raw); ok {
				steps = append(steps, jobStep{isUse: true, raw: b.Raw, useID: id, useName: name})
			}
		case protocol.ContentBlockTypeToolResult:
			hasStarted := bytes.Contains(b.Raw, []byte(backgroundStarted))
			if !hasStarted && !bytes.Contains(b.Raw, []byte("toolCallId")) {
				continue
			}
			r, ok := decode[protocol.ToolResult](b)
			if !ok {
				continue
			}
			if hasStarted {
				if j := refStartedJob(&r, protocol.ToolUse{}, m.CreatedAt); j != nil {
					steps = append(steps, jobStep{toolUseID: r.ToolUseID, started: j})
					continue
				}
			}
			if run, status := refRunAnswer(&r); run != "" {
				steps = append(steps, jobStep{toolUseID: r.ToolUseID, run: run, status: status})
			}
		}
	}
	if len(steps) == 0 && len(m.Content) <= 2 {
		return nil
	}
	return &jobMessage{id: m.ID, createdAt: m.CreatedAt, blocks: blockRefsOf(m.Content), steps: steps}
}

func fastToolResultCases() []struct {
	name string
	raw  string
} {
	cases := []struct {
		name string
		raw  string
	}{
		{"canonical", `{"type":"tool_result","toolUseId":"run-1","content":[{"type":"text","text":"hi"},{"type":"image","source":{"type":"base64","mediaType":"image/jpeg","data":"AAAA"}}]}`},
		{"canonical-sorted", `{"content":[{"source":{"data":"AAAA","mediaType":"image/jpeg","type":"base64"},"type":"image"},{"text":"hi","type":"text"}],"toolUseId":"run-1","type":"tool_result"}`},
		{"canonical-escaped-text", `{"type":"tool_result","toolUseId":"run-1","content":[{"type":"text","text":"{\"toolCallId\":\"run-1\",\"status\":\"completed\"}"},{"type":"image","source":{"type":"base64","mediaType":"image/jpeg","data":"AAAA"}}]}`},
		{"whitespace", "\n\t{ \"type\" : \"tool_result\" , \"toolUseId\" : \"run-1\" , \"content\" : [ { \"type\" : \"text\" , \"text\" : \"hi\" } ] }\n"},
		{"empty-object", "{}"},
		{"only-content", `{"content":[]}`},
		{"null-content", `{"type":"tool_result","toolUseId":"run-1","content":null}`},
		{"string-content", `{"type":"tool_result","toolUseId":"run-1","content":"hello"}`},
		{"object-content", `{"type":"tool_result","toolUseId":"run-1","content":{"type":"text","text":"hi"}}`},
		{"number-content", `{"type":"tool_result","toolUseId":"run-1","content":5}`},
		{"bool-content", `{"type":"tool_result","toolUseId":"run-1","content":true}`},
		{"dup-content", `{"type":"tool_result","content":[{"type":"text","text":"a"}],"content":[{"type":"text","text":"b"}]}`},
		{"dup-content-null", `{"type":"tool_result","content":null,"content":[{"type":"text","text":"b"}]}`},
		{"escaped-key", `{"type":"tool_result","toolUse\u0049d":"run-1","con\u0074ent":[{"type":"text","text":"a"}]}`},
		{"case-keys", `{"TYPE":"tool_result","ToolUseId":"run-1","Content":[{"type":"text","text":"a"}]}`},
		{"upper-content", `{"type":"tool_result","CONTENT":[{"type":"text","text":"a"}]}`},
		{"unknown-field", `{"type":"tool_result","toolUseId":"run-1","extra":{"a":[1,2]},"content":[{"type":"text","text":"a"}]}`},
		{"extra-tool-use-id", `{"type":"tool_result","toolUseId":"run-1","tool_use_id":"legacy-1","content":[{"type":"text","text":"hi"}]}`},
		{"only-snake-case-keys", `{"type":"tool_result","tool_use_id":"legacy-1","is_error":true,"model_content":"m","content":[{"type":"text","text":"hi"},{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"QQ=="}}]}`},
		{"case-folded-tooluseid", `{"type":"tool_result","ToolUseID":"run-1","content":[{"type":"text","text":"hi"}]}`},
		{"unknown-object-key", `{"type":"tool_result","toolUseId":"run-1","extra":{"a":[1,2]},"content":[{"type":"text","text":"hi"}]}`},
		{"escaped-string", `{"type":"tool_result","id":"a\\nb","toolUseId":"run-1","content":[{"type":"text","text":"a\\nb"}]}`},
		{"unicode-string", `{"type":"tool_result","id":"a\\u00e9","toolUseId":"run-1","content":[{"type":"text","text":"a\\u00e9"}]}`},
		{"invalid-utf8-content", "{\"type\":\"tool_result\",\"toolUseId\":\"run-1\",\"content\":[{\"type\":\"text\",\"text\":\"a\xffb\"}]}"},
		{"invalid-utf8-block", "{\"type\":\"tool_result\",\"toolUseId\":\"run-1\",\"content\":[{\"type\":\"image\",\"source\":{\"type\":\"base64\",\"data\":\"a\xffb\"}}]}"},
		{"bad-content-json", `{"type":"tool_result","toolUseId":"run-1","content":[{"type":"text","text":"a"}`},
		{"bad-block-json", `{"type":"tool_result","toolUseId":"run-1","content":[]`},
		{"trailing", `{"type":"tool_result","content":[]} x`},
		{"iserror-true", `{"type":"tool_result","toolUseId":"run-1","isError":true,"content":[]}`},
		{"iserror-false", `{"type":"tool_result","toolUseId":"run-1","isError":false,"content":[]}`},
		{"iserror-null", `{"type":"tool_result","toolUseId":"run-1","isError":null,"content":[]}`},
		{"model-content", `{"type":"tool_result","toolUseId":"run-1","modelContent":"m","content":[]}`},
		{"elided", `{"type":"tool_result","toolUseId":"run-1","elided":{"reason":"x"},"content":[]}`},
		{"responded-by", `{"type":"tool_result","toolUseId":"run-1","respondedBy":{"type":"user"},"content":[]}`},
		{"type-number", `{"type":5,"toolUseId":"run-1","content":[]}`},
		{"useid-number", `{"type":"tool_result","toolUseId":5,"content":[]}`},
		{"content-array-weird-part", `{"type":"tool_result","toolUseId":"run-1","content":[{"type":5}]}`},
		{"content-array-unknown-part-field", `{"type":"tool_result","toolUseId":"run-1","content":[{"type":"text","text":"a","x":1}]}`},
		{"content-array-image-escaped-data", `{"type":"tool_result","toolUseId":"run-1","content":[{"type":"image","source":{"type":"base64","data":"AA\\u003d\\u003d"}}]}`},
		{"content-array-image-unicode-data", `{"type":"tool_result","toolUseId":"run-1","content":[{"type":"image","source":{"type":"base64","data":"AA\u00E9"}}]}`},
		{"top-array", `[{"type":"text","text":"a"}]`},
		{"top-null", "null"},
		{"top-empty", ""},
		{"dup-useid", `{"type":"tool_result","toolUseId":"a","toolUseId":"b","content":[]}`},
		{"case-useid", `{"type":"tool_result","TOOLUSEID":"run-1","content":[]}`},
		{"escaped-useid-key", `{"type":"tool_result","toolUse\u0049d":"run-1","content":[]}`},
		{"dup-iserror", `{"type":"tool_result","isError":true,"isError":false,"content":[]}`},
		{"content-empty-array", `{"type":"tool_result","toolUseId":"run-1","content":[]}`},
		{"content-null-part", `{"type":"tool_result","toolUseId":"run-1","content":[null]}`},
		{"content-string", `{"type":"tool_result","toolUseId":"run-1","content":"hello"}`},
		{"content-string-escaped", `{"type":"tool_result","toolUseId":"run-1","content":"a\nb\u00e9\"c"}`},
		{"content-string-bad-escape", `{"type":"tool_result","toolUseId":"run-1","content":"bad\q"}`},
		{"content-string-invalid-utf8", "{\"type\":\"tool_result\",\"toolUseId\":\"run-1\",\"content\":\"a\xffb\"}"},
		{"content-string-raw-control", "{\"type\":\"tool_result\",\"toolUseId\":\"run-1\",\"content\":\"a\x01b\"}"},
	}
	for _, tc := range toolResultShapeCases() {
		cases = append(cases, struct {
			name string
			raw  string
		}{tc.name, tc.raw})
	}
	return cases
}

func TestDecodeBlockToolResultMatchesReference(t *testing.T) {
	t.Parallel()
	for _, tc := range fastToolResultCases() {
		b := protocol.ContentBlock{Type: protocol.ContentBlockTypeToolResult, Raw: json.RawMessage(tc.raw)}
		want, wantOK := refDecodeToolResultBlock(b)
		got := decodeBlock(b, "m:0")
		if got.ok != wantOK {
			t.Errorf("%s: ok = %v, want %v", tc.name, got.ok, wantOK)
			continue
		}
		if !wantOK {
			if got.result == nil || !reflect.DeepEqual(*got.result, want) {
				t.Errorf("%s: failed result = %#v, want zero %#v", tc.name, got.result, want)
			}
			continue
		}
		if got.result == nil || !reflect.DeepEqual(*got.result, want) {
			t.Errorf("%s: result = %#v, want %#v", tc.name, got.result, want)
		}
		if !bytes.Equal(got.result.Content, want.Content) {
			t.Errorf("%s: content = %q, want %q", tc.name, got.result.Content, want.Content)
		}
	}
}

func toolResultMessage(raw string, isError bool) protocol.FactoryDroidMessage {
	content := []byte(raw)
	if isError {
		// Keep the raw block as given; isError is inside the block.
	}
	return protocol.FactoryDroidMessage{
		ID:        "m-tool",
		Role:      protocol.MessageRoleAssistant,
		CreatedAt: 10,
		Content: []protocol.ContentBlock{{
			Type: protocol.ContentBlockTypeToolResult,
			Raw:  json.RawMessage(content),
		}},
	}
}

func TestReadJobMessageMatchesReference(t *testing.T) {
	t.Parallel()
	runEnv := `{"toolCallId":"run-1","status":"completed"}`
	runEnvEscaped := `{"toolCallId":"run-1","status":"completed"}`
	runEnvEscaped = strings.Replace(runEnvEscaped, "toolCallId", "\\u0074oolCallId", 1)
	runEnvUpper := `{"TOOLCALLID":"run-1","STATUS":"completed"}`
	imageWith := func(data string) string {
		return `{"type":"image","source":{"type":"base64","mediaType":"image/jpeg","data":"` + data + `"}}`
	}
	image := imageWith("AAAA")
	bigData := strings.Repeat("A", 70*1024)
	bigImage := imageWith(bigData)
	text := func(s string) string { return `{"type":"text","text":` + strconv.Quote(s) + "}" }
	rawEscapedMarkerText := `{"type":"text","text":"\u0042ackground process started (PID: 123)"}`
	rawUnicodeEnvText := `{"type":"text","text":"{\"\u0074oolCallId\":\"run-1\",\"status\":\"completed\"}"}`
	type want int
	const (
		wantNone want = iota
		wantRun
		wantStarted
	)
	cases := []struct {
		name          string
		raw           string
		want          want
		wantRun       string
		wantStatus    string
		wantToolUseID string
		wantPID       int
		wantCommand   string
		wantOutput    string
	}{
		{"run-array", `{"type":"tool_result","toolUseId":"run-1","content":[` + text(runEnv) + "," + image + "]}", wantRun, "run-1", "completed", "run-1", 0, "", ""},
		{"run-string", `{"type":"tool_result","toolUseId":"run-1","content":` + strconv.Quote(runEnv) + "}", wantRun, "run-1", "completed", "run-1", 0, "", ""},
		{"run-escaped-env", `{"type":"tool_result","toolUseId":"run-1","content":[` + text(runEnvEscaped) + "," + image + "]}", wantNone, "", "", "", 0, "", ""},
		{"run-upper-env", `{"type":"tool_result","toolUseId":"run-1","content":[` + text(runEnvUpper) + "," + image + "]}", wantNone, "", "", "", 0, "", ""},
		{"run-unicode-escaped-env", `{"type":"tool_result","toolUseId":"run-1","content":[` + rawUnicodeEnvText + "," + image + "]}", wantNone, "", "", "", 0, "", ""},
		{"run-unicode-escaped-env-data-marker", `{"type":"tool_result","toolUseId":"run-1","content":[` + rawUnicodeEnvText + "," + imageWith("toolCallId") + "]}", wantRun, "run-1", "completed", "run-1", 0, "", ""},
		{"marker-in-data-run", `{"type":"tool_result","toolUseId":"run-1","content":[` + text(runEnvEscaped) + "," + imageWith("Background process started (PID: 123)") + "]}", wantRun, "run-1", "completed", "run-1", 0, "", ""},
		{"toolcallid-in-data-escaped-env", `{"type":"tool_result","toolUseId":"run-1","content":[` + text(runEnvEscaped) + "," + imageWith("toolCallId") + "]}", wantRun, "run-1", "completed", "run-1", 0, "", ""},
		{"bg-string", `{"type":"tool_result","toolUseId":"job-1","content":` + strconv.Quote("Background process started (PID: 123)\nCommand: sleep 1\nOutput: /tmp/o") + "}", wantStarted, "", "", "job-1", 123, "sleep 1", "/tmp/o"},
		{"bg-array", `{"type":"tool_result","toolUseId":"job-1","content":[` + text("Background process started (PID: 456)") + "," + text("Command: echo hi") + "]}", wantStarted, "", "", "job-1", 456, "echo hi", ""},
		{"bg-escaped-json", `{"type":"tool_result","toolUseId":"job-1","content":"\u0042ackground process started (PID: 123)"}`, wantNone, "", "", "", 0, "", ""},
		{"bg-escaped-json-with-run", `{"type":"tool_result","toolUseId":"job-1","content":[` + rawEscapedMarkerText + "," + text(runEnv) + "]}", wantRun, "run-1", "completed", "job-1", 0, "", ""},
		{"bg-escaped-json-with-data-marker", `{"type":"tool_result","toolUseId":"job-1","content":[` + rawEscapedMarkerText + "," + imageWith("Background process started (PID: 123)") + "]}", wantStarted, "", "", "job-1", 123, "", ""},
		{"bg-run-both", `{"type":"tool_result","toolUseId":"job-1","content":[` + text("Background process started (PID: 123)") + "," + text(runEnv) + "]}", wantStarted, "", "", "job-1", 123, "", ""},
		{"bg-escaped-with-run", `{"type":"tool_result","toolUseId":"job-1","content":[` + text("\\u0042ackground process started (PID: 123)") + "," + text(runEnv) + "]}", wantRun, "run-1", "completed", "job-1", 0, "", ""},
		{"run-marker-in-model", `{"type":"tool_result","toolUseId":"run-1","modelContent":"Background process started","content":[` + text(runEnvEscaped) + "]}", wantRun, "run-1", "completed", "run-1", 0, "", ""},
		{"no-markers", `{"type":"tool_result","toolUseId":"run-1","content":[` + text("hello") + "]}", wantNone, "", "", "", 0, "", ""},
		{"null-content", `{"type":"tool_result","toolUseId":"run-1","content":null}`, wantNone, "", "", "", 0, "", ""},
		{"malformed-with-marker", `{"type":"tool_result","toolUseId":"run-1","content":[` + text(runEnv) + "] x}", wantNone, "", "", "", 0, "", ""},
		{"malformed-no-marker", `{"type":"tool_result","toolUseId":"run-1","content":[] x}`, wantNone, "", "", "", 0, "", ""},
		{"empty-content", `{"type":"tool_result","toolUseId":"run-1","content":[]}`, wantNone, "", "", "", 0, "", ""},
		{"non-script-json", `{"type":"tool_result","toolUseId":"run-1","content":` + strconv.Quote(`{"toolCallId":"run-1","status":"weird"}`) + "}", wantNone, "", "", "", 0, "", ""},
		{"status-running", `{"type":"tool_result","toolUseId":"run-1","content":` + strconv.Quote(`{"toolCallId":"run-1","status":"running"}`) + "}", wantRun, "run-1", "running", "run-1", 0, "", ""},
		{"bg-no-pid", `{"type":"tool_result","toolUseId":"job-1","content":` + strconv.Quote("Background process started\nCommand: x") + "}", wantNone, "", "", "", 0, "", ""},
		{"large-run-array", `{"type":"tool_result","toolUseId":"run-1","content":[` + text(runEnv) + "," + bigImage + "]}", wantRun, "run-1", "completed", "run-1", 0, "", ""},
		{"large-run-escaped-env", `{"type":"tool_result","toolUseId":"run-1","content":[` + text(runEnvEscaped) + "," + bigImage + "]}", wantNone, "", "", "", 0, "", ""},
		{"large-no-markers", `{"type":"tool_result","toolUseId":"run-1","content":[` + bigImage + "]}", wantNone, "", "", "", 0, "", ""},
		{"large-marker-in-data-run", `{"type":"tool_result","toolUseId":"run-1","content":[` + text(runEnvEscaped) + "," + imageWith("Background process started (PID: 123) "+bigData) + "]}", wantRun, "run-1", "completed", "run-1", 0, "", ""},
		{"large-toolcallid-in-data-escaped-env", `{"type":"tool_result","toolUseId":"run-1","content":[` + text(runEnvEscaped) + "," + imageWith("toolCallId "+bigData) + "]}", wantRun, "run-1", "completed", "run-1", 0, "", ""},
		{"large-bg", `{"type":"tool_result","toolUseId":"job-1","content":` + strconv.Quote("Background process started (PID: 123)\nCommand: sleep 1\nOutput: /tmp/o\n"+strings.Repeat("x", 70*1024)) + "}", wantStarted, "", "", "job-1", 123, "sleep 1", "/tmp/o"},
		{"large-upper-key-model-marker", `{"type":"tool_result","toolUseId":"run-1","modelContent":"toolCallId","content":[` + text(runEnvUpper) + "," + bigImage + "]}", wantRun, "run-1", "completed", "run-1", 0, "", ""},
		{"large-mixed-key-model-marker", `{"type":"tool_result","toolUseId":"run-1","modelContent":"toolCallId","content":[` + text(`{"ToolCallID":"run-1","STATUS":"completed"}`) + "," + bigImage + "]}", wantRun, "run-1", "completed", "run-1", 0, "", ""},
		{"large-upper-key-data-marker", `{"type":"tool_result","toolUseId":"run-1","content":[` + text(runEnvUpper) + "," + imageWith("toolCallId "+bigData) + "]}", wantRun, "run-1", "completed", "run-1", 0, "", ""},
		{"large-lower-key-model-marker", `{"type":"tool_result","toolUseId":"run-1","modelContent":"toolCallId","content":[` + text(runEnv) + "," + bigImage + "]}", wantRun, "run-1", "completed", "run-1", 0, "", ""},
	}
	for _, tc := range cases {
		m := toolResultMessage(tc.raw, false)
		got := readJobMessage(&m)
		want := refReadJobMessage(&m)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %#v, want %#v", tc.name, got, want)
		}
		switch tc.want {
		case wantNone:
			if got != nil {
				t.Errorf("%s: got %#v, want nil", tc.name, got)
			}
		case wantRun:
			if got == nil || len(got.steps) != 1 || got.steps[0].started != nil ||
				got.steps[0].run != tc.wantRun || got.steps[0].status != tc.wantStatus ||
				got.steps[0].toolUseID != tc.wantToolUseID {
				t.Errorf("%s: got %#v, want run %q status %q tool %q", tc.name, got, tc.wantRun, tc.wantStatus, tc.wantToolUseID)
			}
		case wantStarted:
			if got == nil || len(got.steps) != 1 || got.steps[0].started == nil {
				t.Errorf("%s: got %#v, want one started job", tc.name, got)
				continue
			}
			st := got.steps[0].started
			if st.ID != tc.wantToolUseID || st.PID != tc.wantPID || st.Command != tc.wantCommand || st.OutputFile != tc.wantOutput ||
				got.steps[0].toolUseID != tc.wantToolUseID {
				t.Errorf("%s: started = %#v, want id=%q pid=%d command=%q output=%q", tc.name, st, tc.wantToolUseID, tc.wantPID, tc.wantCommand, tc.wantOutput)
			}
		}
	}
	// A few message-level cases: tool_use plus tool_result and empty messages.
	m := protocol.FactoryDroidMessage{ID: "m2", Role: protocol.MessageRoleAssistant, CreatedAt: 20, Content: []protocol.ContentBlock{
		{Type: protocol.ContentBlockTypeToolUse, Raw: json.RawMessage(`{"type":"tool_use","id":"u1","name":"Execute","input":{"command":"sleep 1"}}`)},
		{Type: protocol.ContentBlockTypeToolResult, Raw: json.RawMessage(`{"type":"tool_result","toolUseId":"u1","content":` + strconv.Quote(runEnv) + "}")},
	}}
	if got, want := readJobMessage(&m), refReadJobMessage(&m); !reflect.DeepEqual(got, want) {
		t.Errorf("mixed message: got %#v, want %#v", got, want)
	}
	empty := protocol.FactoryDroidMessage{ID: "m3", Role: protocol.MessageRoleAssistant}
	if got, want := readJobMessage(&empty), refReadJobMessage(&empty); !reflect.DeepEqual(got, want) {
		t.Errorf("empty message: got %#v, want %#v", got, want)
	}
}

func FuzzDecodeBlockToolResultMatchesReference(f *testing.F) {
	for _, tc := range fastToolResultCases() {
		f.Add([]byte(tc.raw))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		b := protocol.ContentBlock{Type: protocol.ContentBlockTypeToolResult, Raw: json.RawMessage(raw)}
		want, wantOK := refDecodeToolResultBlock(b)
		got := decodeBlock(b, "m:0")
		if got.ok != wantOK {
			t.Fatalf("ok = %v, want %v for %q", got.ok, wantOK, raw)
		}
		if !wantOK {
			if got.result == nil || !reflect.DeepEqual(*got.result, want) {
				t.Fatalf("failed result = %#v, want zero %#v", got.result, want)
			}
			return
		}
		if got.result == nil || !reflect.DeepEqual(*got.result, want) {
			t.Fatalf("result = %#v, want %#v for %q", got.result, want, raw)
		}
	})
}

func FuzzReadJobMessageMatchesReference(f *testing.F) {
	for _, tc := range fastToolResultCases() {
		f.Add([]byte(tc.raw))
	}
	runEnv := `{"toolCallId":"run-1","status":"completed"}`
	text := func(s string) string { return `{"type":"text","text":` + strconv.Quote(s) + "}" }
	bigImage := func(data string) string {
		return `{"type":"image","source":{"type":"base64","mediaType":"image/jpeg","data":"` + data + `"}}`
	}
	bigData := strings.Repeat("A", 70*1024)
	f.Add([]byte(`{"type":"tool_result","toolUseId":"run-1","content":` + strconv.Quote(runEnv) + "}"))
	f.Add([]byte(`{"type":"tool_result","toolUseId":"run-1","content":[` + text(runEnv) + "," + bigImage(bigData) + `]}`))
	f.Add([]byte(`{"type":"tool_result","toolUseId":"run-1","content":[` + text(runEnv) + "," + bigImage("Background process started (PID: 123) "+bigData) + `]}`))
	f.Add([]byte(`{"type":"tool_result","toolUseId":"run-1","content":[` + bigImage(bigData) + `]}`))
	f.Add([]byte(`{"type":"tool_result","toolUseId":"run-1","modelContent":"toolCallId","content":[` + text(`{"TOOLCALLID":"run-1","STATUS":"completed"}`) + "," + bigImage(bigData) + `]}`))
	f.Add([]byte(`{"type":"tool_result","toolUseId":"run-1","content":[` + text(`{"TOOLCALLID":"run-1","STATUS":"completed"}`) + "," + bigImage("toolCallId "+bigData) + `]}`))
	f.Add([]byte(`{"type":"tool_result","toolUseId":"run-1","modelContent":"toolCallId","content":[` + text(`{"ToolCallID":"run-1","STATUS":"completed"}`) + "," + bigImage(bigData) + `]}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		check := func(block []byte) {
			m := toolResultMessage(string(block), false)
			got := readJobMessage(&m)
			want := refReadJobMessage(&m)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %#v, want %#v for %q", got, want, block)
			}
		}
		check(raw)
		// Build large blocks from small fuzz inputs so the 64 KB marker scan
		// sees mutated text with a marker elsewhere in the block.
		quoted := strconv.Quote(string(raw))
		pad := strings.Repeat("A", 64*1024)
		check([]byte(`{"type":"tool_result","toolUseId":"run-1","modelContent":"toolCallId","content":[{"type":"text","text":` + quoted + `},{"type":"image","source":{"type":"base64","mediaType":"image/jpeg","data":"` + pad + `"}}]}`))
		check([]byte(`{"type":"tool_result","toolUseId":"run-1","content":[{"type":"text","text":` + quoted + `},{"type":"image","source":{"type":"base64","mediaType":"image/jpeg","data":"toolCallId ` + pad + `"}}]}`))
	})
}

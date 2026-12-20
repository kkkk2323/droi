package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
)

func realScriptCall(id string, useID, name string, input map[string]any) map[string]any {
	use := map[string]any{"type": "tool_use", "id": useID, "name": name, "input": input}
	use["scriptExecution"] = map[string]any{"runId": id, "outerToolUseId": id}
	return use
}

func realScriptResult(id, output, logPath string) fakedaemon.Message {
	return fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": id, "content": []map[string]any{
		{"type": "text", "text": output},
		{"type": "text", "text": fmt.Sprintf("[Script completed · 6 calls · log: %s]", logPath)},
		{"type": "text", "text": fmt.Sprintf(`{"toolCallId":%q,"status":"completed"}`, id)},
	}}}}
}

// realScriptScenario is the real Droid chain: two exploration Scripts that
// print text() output, separated by reasoning, with an Edit after.
func realScriptScenario() fakedaemon.Scenario {
	script1 := `// Search and read theme files
await tools.exa.web_search_exa({ query: 'Droi theme tokens' });
await tools.Read({ file_path: 'apps/native/pkg/theme/theme.go' });
await tools.Read({ file_path: 'apps/native/pkg/theme/tokens.go' });
await tools.Read({ file_path: 'apps/native/pkg/theme/colors.go' });
await tools.Glob({ pattern: 'apps/native/pkg/theme/*.go' });
await tools.Grep({ pattern: 'hard-coded' });`
	script2 := `// Fetch docs and read files
await tools.exa.web_fetch_exa({ url: 'https://docs.example.com/theme' });
await tools.Read({ file_path: 'apps/native/pkg/theme/surface.go' });
await tools.Read({ file_path: 'apps/native/pkg/theme/contrast.go' });
await tools.Read({ file_path: 'apps/native/pkg/theme/typography.go' });
await tools.Read({ file_path: 'apps/native/pkg/theme/radius.go' });
await tools.Grep({ pattern: 'contrast' });`
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "Audit the theme and check recent references."},
		{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "s1", "name": "Script", "input": map[string]any{"script": script1, "inputs": map[string]any{"notes": "theme notes"}}},
		}},
	}
	s1 := []struct {
		id   string
		name string
		in   map[string]any
	}{
		{"n1", "exa__web_search_exa", map[string]any{"query": "Droi theme tokens"}},
		{"n2", "Read", map[string]any{"file_path": "apps/native/pkg/theme/theme.go"}},
		{"n3", "Read", map[string]any{"file_path": "apps/native/pkg/theme/tokens.go"}},
		{"n4", "Read", map[string]any{"file_path": "apps/native/pkg/theme/colors.go"}},
		{"n5", "Glob", map[string]any{"pattern": "apps/native/pkg/theme/*.go"}},
		{"n6", "Grep", map[string]any{"pattern": "hard-coded"}},
	}
	for _, c := range s1 {
		msgs = append(msgs,
			fakedaemon.Message{Role: "assistant", Content: []map[string]any{realScriptCall("s1", c.id, c.name, c.in)}},
			fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": c.id, "content": "package theme"}}},
		)
	}
	msgs = append(msgs,
		realScriptResult("s1", "Search found 2 theme references.\nRead 3 theme files.", "/tmp/droi-script-s1.log"),
		fakedaemon.Message{Role: "assistant", Content: []map[string]any{
			{"type": "thinking", "thinking": "Checking the search results.", "signature": "sig", "durationMs": 4000},
		}},
		fakedaemon.Message{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "s2", "name": "Script", "input": map[string]any{"script": script2}},
		}},
	)
	s2 := []struct {
		id   string
		name string
		in   map[string]any
	}{
		{"m1", "exa__web_fetch_exa", map[string]any{"url": "https://docs.example.com/theme"}},
		{"m2", "Read", map[string]any{"file_path": "apps/native/pkg/theme/surface.go"}},
		{"m3", "Read", map[string]any{"file_path": "apps/native/pkg/theme/contrast.go"}},
		{"m4", "Read", map[string]any{"file_path": "apps/native/pkg/theme/typography.go"}},
		{"m5", "Read", map[string]any{"file_path": "apps/native/pkg/theme/radius.go"}},
		{"m6", "Grep", map[string]any{"pattern": "contrast"}},
	}
	for _, c := range s2 {
		msgs = append(msgs,
			fakedaemon.Message{Role: "assistant", Content: []map[string]any{realScriptCall("s2", c.id, c.name, c.in)}},
			fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": c.id, "content": "package theme"}}},
		)
	}
	msgs = append(msgs,
		realScriptResult("s2", "Fetched the theme docs and found 4 contrast mentions.", "/tmp/droi-script-s2.log"),
		fakedaemon.Message{Role: "assistant", Content: []map[string]any{
			{"type": "thinking", "thinking": "Now update the token.", "signature": "sig", "durationMs": 17000},
		}},
		fakedaemon.Message{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "e1", "name": "Edit", "input": map[string]any{"file_path": "apps/native/pkg/theme/tokens.go", "old_string": "a", "new_string": "b"}},
		}},
		fakedaemon.Message{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "e1", "content": "{\"success\":true,\"diffLines\":[{\"type\":\"added\",\"content\":\"b\",\"lineNumber\":{\"new\":1}}]}"}}},
		fakedaemon.Message{Role: "assistant", Text: "Updated the theme tokens."},
	)
	return fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{
		{Title: "Real script audit", Cwd: "/Users/dev/droi", Messages: msgs},
	}}
}

func TestZeroNestedScriptWithOutputStaysStandaloneAndShowsOutput(t *testing.T) {
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "run script"},
		{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "s1", "name": "Script", "input": map[string]any{"script": "await text('hello');"}},
		}},
		{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "s1", "content": []map[string]any{
			{"type": "text", "text": "printed output"},
			{"type": "text", "text": "[Script completed · 1 call]"},
			{"type": "text", "text": `{"toolCallId":"s1","status":"completed"}`},
		}}}},
	}
	h := newHarness(t, fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Zero script", Cwd: "/repo", Messages: msgs}}}, "")
	h.until("the list", func() bool { return h.hasText("Zero script") })
	h.a.Go(Route{Name: "session", SessionID: h.d.Sessions[0].SessionID})
	h.until("the standalone Script row", func() bool { return h.hasText("Script: script: await text('hello');") })
	for _, txt := range h.tt.Texts() {
		if strings.HasPrefix(txt, "Read ") || strings.HasPrefix(txt, "Searched ") {
			t.Fatalf("zero-nested Script became a blank Activity Summary: %q", h.tt.Texts())
		}
	}
	h.click("Script: script: await text('hello');")
	h.until("the Script output", func() bool { return h.hasText("printed output") })
}

func TestWaitForScriptWithOutputFoldsBesideReadAndShowsOutput(t *testing.T) {
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "wait script"},
		{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "w1", "name": "WaitForScript", "input": map[string]any{"toolCallId": "s1"}},
			{"type": "tool_use", "id": "r1", "name": "Read", "input": map[string]any{"file_path": "/repo/a.go"}},
		}},
		{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "w1", "content": []map[string]any{
			{"type": "text", "text": "printed output"},
			{"type": "text", "text": `{"toolCallId":"s1","status":"completed"}`},
		}}}},
		{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "r1", "content": "package a"}}},
	}
	h := newHarness(t, fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Wait output", Cwd: "/repo", Messages: msgs}}}, "")
	h.until("the list", func() bool { return h.hasText("Wait output") })
	h.a.Go(Route{Name: "session", SessionID: h.d.Sessions[0].SessionID})
	var summaryLabel string
	h.until("the folded summary", func() bool {
		for _, txt := range h.tt.Texts() {
			if strings.HasPrefix(txt, "Read 1 file") {
				summaryLabel = txt
				return true
			}
		}
		return false
	})
	if h.hasText("WaitForScript: toolCallId: s1") || h.hasText("Read: /repo/a.go") {
		t.Fatalf("WaitForScript/Read rows visible before expanding: %q", h.tt.Texts())
	}
	h.click(summaryLabel)
	h.until("the WaitForScript and Read rows", func() bool {
		return h.hasText("WaitForScript: toolCallId: s1") && h.hasText("Read: /repo/a.go")
	})
	h.click("WaitForScript: toolCallId: s1")
	h.until("the WaitForScript output", func() bool { return h.hasText("printed output") })
}

func TestRealScriptsWithTextOutputFoldIntoOneActivitySummary(t *testing.T) {
	sc := realScriptScenario()
	h := newHarness(t, sc, "")
	h.until("the list", func() bool { return h.hasText("Real script audit") })
	h.a.Go(Route{Name: "session", SessionID: h.d.Sessions[0].SessionID})
	var summaryLabel string
	h.until("the summary", func() bool {
		for _, txt := range h.tt.Texts() {
			if strings.HasPrefix(txt, "Edited 1 file") {
				summaryLabel = txt
				return true
			}
		}
		return false
	})
	if summaryLabel == "" || !strings.Contains(summaryLabel, "Read 7 files") || !strings.Contains(summaryLabel, "Searched 5 times") {
		t.Fatalf("summary = %q, want Edited 1 file · Read 7 files · Searched 5 times", summaryLabel)
	}
	if strings.Contains(summaryLabel, "Ran 1 tool") || strings.Contains(summaryLabel, "Other") {
		t.Fatalf("metadata leaked into the summary: %q", summaryLabel)
	}
	if n := h.textCount(summaryLabel); n != 1 {
		t.Fatalf("summary appears %d times, want one merged Activity Summary: %q", n, h.tt.Texts())
	}
	if h.hasText("Search found 2 theme references.") {
		t.Fatal("the Script output is shown before expanding the summary")
	}
	if h.hasText("Edit: apps/native/pkg/theme/tokens.go") {
		t.Fatalf("the folded Edit row is visible before expanding: %q", h.tt.Texts())
	}
	h.click(summaryLabel)
	h.until("the script blocks, thoughts and Edit", func() bool {
		return h.hasText("// Search and read theme files") && h.hasText("// Fetch docs and read files") &&
			h.hasText("Thoughts · 2") && h.hasText("Edit: apps/native/pkg/theme/tokens.go")
	})
	if !h.finds("// Search and read theme files 6 calls") || !h.finds("// Fetch docs and read files 6 calls") {
		t.Fatalf("MCP calls did not map into their Script sections: %q", h.tt.Texts())
	}
	if h.hasText("exa__web_search_exa · Grep") {
		t.Fatalf("an extra unmapped MCP section appeared: %q", h.tt.Texts())
	}
	h.click("Script: web_search_exa · Read · Glob · Grep")
	h.until("the first Script output", func() bool {
		return h.hasText("Search found 2 theme references.") && h.hasText("SOURCE") && h.hasText("INPUTS.NOTES") &&
			h.hasText("theme notes") && h.hasText("6 calls") && h.hasText("/tmp/droi-script-s1.log")
	})
	h.tt.Scroll(ui.Point{X: 450, Y: 320}, 0, 1600)
	h.frame()
	h.click("Script: web_fetch_exa · Read · Grep")
	h.until("the second Script output", func() bool {
		return h.hasText("Fetched the theme docs and found 4 contrast mentions.") && h.hasText("/tmp/droi-script-s2.log")
	})
}

package transcript

import (
	"encoding/json"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/protocol"
)

func TestApplyPatchRequiresBuiltinToolName(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"foo__ApplyPatch", "mcp__x__ApplyPatch"} {
		c := &ToolCall{Use: protocol.ToolUse{ID: "ap", Name: name}, Input: map[string]any{"input": "not a patch"}}
		if isApplyPatch(c) {
			t.Errorf("%q must not be treated as the builtin ApplyPatch", name)
		}
	}
	if !isApplyPatch(&ToolCall{Use: protocol.ToolUse{ID: "ap", Name: "ApplyPatch"}}) {
		t.Fatal("builtin ApplyPatch must be recognized")
	}
}

func TestApplyPatchSummaryInputAndDiff(t *testing.T) {
	patch := `*** Begin Patch
*** Update File: apps/native/pkg/foo.go
@@
 func hello() {
-	return "old"
+	return "new"
+	// extra
 }
*** End Patch`

	rawIn, _ := json.Marshal(map[string]any{"input": patch})
	c := &ToolCall{
		Use:      protocol.ToolUse{ID: "ap1", Name: "ApplyPatch"},
		Input:    map[string]any{"input": patch},
		Keys:     []string{"input"},
		RawInput: rawIn,
	}

	if got := Summary(c); got != "apps/native/pkg/foo.go" {
		t.Fatalf("Summary = %q, want %q", got, "apps/native/pkg/foo.go")
	}
	if got := InputText(c); got != "apps/native/pkg/foo.go" {
		t.Fatalf("InputText = %q, want %q", got, "apps/native/pkg/foo.go")
	}

	// While pending (no result yet), ReadResult falls back to the patch input diff.
	res := ReadResult(c)
	if res.Diff == nil || res.Diff.Added != 2 || res.Diff.Removed != 1 {
		t.Fatalf("pending diff = %+v, want +2 -1", res.Diff)
	}

	// Once the Daemon returns a persisted unified diff result, ReadResult uses
	// its exact line numbers.
	resultJSON := `{"success":true,"file_path":"apps/native/pkg/foo.go","display_operation":"update","diff":"Index: foo.go\n===\n--- foo.go\n+++ foo.go\n@@ -10,3 +10,4 @@\n func hello() {\n-\treturn \"old\"\n+\treturn \"new\"\n+\t// extra\n }\n"}`
	c.Result = &protocol.ToolResult{ToolUseID: "ap1", Content: json.RawMessage(mustJSON(resultJSON))}
	res = ReadResult(c)
	if res.Diff == nil || res.Diff.Added != 2 || res.Diff.Removed != 1 {
		t.Fatalf("result diff = %+v, want +2 -1", res.Diff)
	}
	if res.Diff.Lines[0].Old != 10 || res.Diff.Lines[0].New != 10 {
		t.Errorf("first line numbers = (%d,%d), want (10,10)", res.Diff.Lines[0].Old, res.Diff.Lines[0].New)
	}
	if res.Diff.Lines[1].Type != "removed" || res.Diff.Lines[1].Old != 11 || res.Diff.Lines[1].New != 0 {
		t.Errorf("removed line = %+v", res.Diff.Lines[1])
	}
	if res.Diff.Lines[2].Type != "added" || res.Diff.Lines[2].New != 11 || res.Diff.Lines[2].Old != 0 {
		t.Errorf("added line = %+v", res.Diff.Lines[2])
	}
}

func TestApplyPatchMultiFile(t *testing.T) {
	patch := `*** Begin Patch
*** Update File: a.go
@@
-oldA
+newA
*** Add File: b.go
+line1
+line2
*** End Patch`
	rawIn, _ := json.Marshal(map[string]any{"input": patch})
	c := &ToolCall{
		Use:      protocol.ToolUse{ID: "ap2", Name: "ApplyPatch"},
		Input:    map[string]any{"input": patch},
		Keys:     []string{"input"},
		RawInput: rawIn,
	}

	if got := Summary(c); got != "a.go (+1)" {
		t.Errorf("Summary = %q, want %q", got, "a.go (+1)")
	}
	if got := InputText(c); got != "a.go\nb.go" {
		t.Errorf("InputText = %q, want %q", got, "a.go\nb.go")
	}
	res := ReadResult(c)
	if res.Diff == nil || res.Diff.Added != 3 || res.Diff.Removed != 1 {
		t.Fatalf("multi-file diff = %+v, want +3 -1", res.Diff)
	}
	if res.Diff.Lines[0].Type != "header" || res.Diff.Lines[0].Content != "a.go" {
		t.Errorf("expected file header for multi-file diff, got %+v", res.Diff.Lines[0])
	}
}

func mustJSON(s string) []byte {
	b, _ := json.Marshal(s)
	return b
}

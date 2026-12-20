package transcript

import (
	"reflect"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/protocol"
)

func scriptCall(script string, nested ...*ToolCall) *ToolCall {
	return &ToolCall{
		Use:    protocol.ToolUse{ID: "s1", Name: ScriptTool},
		Input:  map[string]any{"script": script},
		Nested: nested,
	}
}

func nestedCall(id, name string) *ToolCall {
	return &ToolCall{Use: protocol.ToolUse{ID: id, Name: name}}
}

func TestScriptSections(t *testing.T) {
	script := `// Read the three configs
const a = await tools.Read({ file_path: 'pnpm-workspace.yaml' });
await tools.Read({ file_path: 'theme.go' });
await tools.Read({ file_path: 'rows.go' });

// Search for hard-coded colors
const hits = await tools.Grep({ pattern: '#[0-9a-f]{6}' });

/* Read every theme surface
   and contrast test */
for (const f of files) {
  await tools.Read({ file_path: f });
}
// Check existing tests
await tools.Execute({ command: 'go test' });
`
	got := ScriptSections(scriptCall(script))
	want := []ScriptSection{
		{Comment: "// Read the three configs", Tools: []string{"Read", "Read", "Read"}},
		{Comment: "// Search for hard-coded colors", Tools: []string{"Grep"}},
		{Comment: "/* Read every theme surface and contrast test */", Tools: []string{"Read"}},
		{Comment: "// Check existing tests", Tools: []string{"Execute"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sections = %#v\nwant %#v", got, want)
	}
}

func TestScriptSectionsWithoutComments(t *testing.T) {
	got := ScriptSections(scriptCall("await tools.Read({ file_path: 'a' });\nawait tools.memory.memory_search({ query: 'x' });"))
	if len(got) != 1 || got[0].Comment != "" || !reflect.DeepEqual(got[0].Tools, []string{"Read", "memory_search"}) {
		t.Fatalf("sections = %#v", got)
	}
	if got := ScriptSections(&ToolCall{Use: protocol.ToolUse{ID: "x", Name: "Read"}}); got != nil {
		t.Fatalf("non-Script sections = %#v", got)
	}
}

func TestMapScriptCallsFollowsSectionsAndLoops(t *testing.T) {
	script := "// Read the three configs\n" +
		"await tools.Read({ file_path: 'a' });\nawait tools.Read({ file_path: 'b' });\nawait tools.Read({ file_path: 'c' });\n" +
		"// Read every theme surface\nfor (const f of files) { await tools.Read({ file_path: f }); }\n" +
		"// Search for hard-coded colors\nawait tools.Grep({ pattern: 'x' });\n"
	call := scriptCall(script,
		nestedCall("n1", "Read"), nestedCall("n2", "Read"), nestedCall("n3", "Read"),
		nestedCall("n4", "Read"), nestedCall("n5", "Read"),
		nestedCall("n6", "Grep"),
		nestedCall("n7", "memory_search"),
	)
	mapped, unknown := MapScriptCalls(call)
	if len(mapped) != 3 {
		t.Fatalf("mapped = %#v", mapped)
	}
	ids := func(cs []*ToolCall) []string {
		out := make([]string, len(cs))
		for i, c := range cs {
			out[i] = c.Use.ID
		}
		return out
	}
	if got := ids(mapped[0].Calls); !reflect.DeepEqual(got, []string{"n1", "n2", "n3"}) {
		t.Errorf("first section calls = %v", got)
	}
	if got := ids(mapped[1].Calls); !reflect.DeepEqual(got, []string{"n4", "n5"}) {
		t.Errorf("second section calls = %v", got)
	}
	if got := ids(mapped[2].Calls); !reflect.DeepEqual(got, []string{"n6"}) {
		t.Errorf("third section calls = %v", got)
	}
	if got := ids(unknown); !reflect.DeepEqual(got, []string{"n7"}) {
		t.Errorf("unknown calls = %v", got)
	}
}

func TestIsExplorationTool(t *testing.T) {
	for _, name := range []string{"Read", "Grep", "Glob", "LS", "WebSearch", "FetchUrl", "WebFetch"} {
		if !IsExplorationTool(name) {
			t.Errorf("%s is not an exploration tool", name)
		}
	}
	for _, name := range []string{"Edit", "Create", "Execute", "Task", "AskUser", "Script", "memory___search"} {
		if IsExplorationTool(name) {
			t.Errorf("%s is an exploration tool", name)
		}
	}
}

package transcript

import (
	"fmt"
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

func TestIsReadOnlyWebToolRejectsUnknownSuffixesAndVerbs(t *testing.T) {
	allowed := []string{
		"web_search", "web_search_exa", "web_search_advanced_exa", "web_fetch", "web_fetch_exa",
		"web_reader", "metaso_web_search", "metaso_web_reader", "fetch_url",
		"exa__web_search_exa", "exa___web_fetch_exa", "metaso__metaso_web_search", "metaso__web_reader",
	}
	for _, name := range allowed {
		if !IsReadOnlyWebTool(name) || !IsExplorationTool(name) || !IsSearchTool(name) || !IsLowNoiseTool(name) {
			t.Errorf("%s should be a read-only web tool", name)
		}
	}
	for _, name := range []string{
		"web_search_export", "web_fetch_download", "web_search_notify", "web_fetch_to_file",
		"web_search_sync", "web_fetch_and_index", "web_search_apply", "web_fetch_replace",
		"web_search_store", "web_fetch_to_disk", "web_search_writer", "web_fetch_uploader",
		"web_search_alert",
	} {
		if IsReadOnlyWebTool(name) || IsExplorationTool(name) || IsSearchTool(name) || IsLowNoiseTool(name) {
			t.Errorf("%s must not be a read-only web tool", name)
		}
	}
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
		{Comment: "/* Read every theme surface and contrast test */", Tools: []string{"Read"}, Repeat: true},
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

func TestScriptSectionsParsesMultiSegmentMCPPaths(t *testing.T) {
	script := `// Search and read theme files
await tools.exa.web_search_exa({ query: 'x' });
await tools.mcp.exa.web_search_exa({ query: 'y' });
await tools.Read({ file_path: 'a' });
await tools.memory.memory_search({ query: 'z' });
`
	sections := ScriptSections(scriptCall(script))
	if len(sections) != 1 || sections[0].Comment != "// Search and read theme files" {
		t.Fatalf("sections = %#v", sections)
	}
	if got, want := sections[0].Tools, []string{"web_search_exa", "web_search_exa", "Read", "memory_search"}; !reflect.DeepEqual(got, want) {
		t.Errorf("tools = %v, want %v", got, want)
	}
	if got, want := sections[0].ToolPaths, []string{"exa__web_search_exa", "mcp__exa__web_search_exa", "Read", "memory__memory_search"}; !reflect.DeepEqual(got, want) {
		t.Errorf("tool paths = %v, want %v", got, want)
	}
	if got, want := ScriptToolNames(script), []string{"web_search_exa", "Read", "memory_search"}; !reflect.DeepEqual(got, want) {
		t.Errorf("ScriptToolNames = %v, want %v", got, want)
	}
}

func TestScriptSectionsIgnoresCommentMarkersInStrings(t *testing.T) {
	script := `// Search and read
await tools.Glob({ pattern: 'apps/native/pkg/theme/*.go' });
await tools.Grep({ pattern: 'https://example.com' });
await tools.Read({ file_path: 'apps/native/pkg/theme/theme.go' });
`
	got := ScriptSections(scriptCall(script))
	if len(got) != 1 || got[0].Comment != "// Search and read" {
		t.Fatalf("sections = %#v", got)
	}
	if want := []string{"Glob", "Grep", "Read"}; !reflect.DeepEqual(got[0].Tools, want) {
		t.Fatalf("tools = %v, want %v", got[0].Tools, want)
	}
}

func TestMapScriptCallsMapsMultiSegmentMCPPaths(t *testing.T) {
	script1 := `// Search and read theme files
await tools.exa.web_search_exa({ query: 'x' });
await tools.Read({ file_path: 'a' });
await tools.Read({ file_path: 'b' });
await tools.Read({ file_path: 'c' });
await tools.Glob({ pattern: 'apps/native/pkg/theme/*.go' });
await tools.Grep({ pattern: 'hard-coded' });
`
	calls1 := []*ToolCall{
		nestedCall("n1", "exa__web_search_exa"),
		nestedCall("n2", "Read"), nestedCall("n3", "Read"), nestedCall("n4", "Read"),
		nestedCall("n5", "Glob"), nestedCall("n6", "Grep"),
	}
	call1 := scriptCall(script1, calls1...)
	mapped, unknown := MapScriptCalls(call1)
	if len(unknown) != 0 || len(mapped) != 1 || mapped[0].Comment != "// Search and read theme files" || len(mapped[0].Calls) != 6 {
		t.Fatalf("mapped = %#v, unknown = %v", mapped, unknown)
	}
	for i, c := range mapped[0].Calls {
		if c != calls1[i] {
			t.Fatalf("call %d = %s, want %s", i, c.Use.ID, calls1[i].Use.ID)
		}
	}
	if got := ScriptSectionComment(call1, ScriptSections(call1)); got != "// Search and read theme files" {
		t.Errorf("last call comment = %q", got)
	}

	script2 := `// Fetch docs and read files
await tools.exa.web_fetch_exa({ url: 'https://example.com' });
await tools.Read({ file_path: 'd' });
await tools.Read({ file_path: 'e' });
await tools.Read({ file_path: 'f' });
await tools.Read({ file_path: 'g' });
await tools.Grep({ pattern: 'contrast' });
`
	calls2 := []*ToolCall{
		nestedCall("m1", "exa__web_fetch_exa"),
		nestedCall("m2", "Read"), nestedCall("m3", "Read"), nestedCall("m4", "Read"), nestedCall("m5", "Read"),
		nestedCall("m6", "Grep"),
	}
	mapped, unknown = MapScriptCalls(scriptCall(script2, calls2...))
	if len(unknown) != 0 || len(mapped) != 1 || mapped[0].Comment != "// Fetch docs and read files" || len(mapped[0].Calls) != 6 {
		t.Fatalf("second mapped = %#v, unknown = %v", mapped, unknown)
	}

	script3 := "// MCP search\nawait tools.mcp.exa.web_search_exa({});\n"
	for _, name := range []string{"mcp__exa__web_search_exa", "mcp___exa___web_search_exa"} {
		nested := nestedCall("mcp1", name)
		mapped, unknown = MapScriptCalls(scriptCall(script3, nested))
		if len(unknown) != 0 || len(mapped) != 1 || len(mapped[0].Calls) != 1 || mapped[0].Calls[0] != nested {
			t.Errorf("%s: mapped = %#v, unknown = %v", name, mapped, unknown)
		}
	}
	_, unknown = MapScriptCalls(scriptCall(script3, nestedCall("other", "metaso__web_search_exa")))
	if len(unknown) != 1 {
		t.Fatalf("a different server's tool mapped: unknown = %v", unknown)
	}

	// A real Daemon MCP name uses triple underscores; another server's same
	// short tool name must not fall back into exa's section.
	script4 := "// Exa search\nawait tools.exa.web_search_exa({});\n// Metaso fetch\nawait tools.metaso.web_fetch_exa({});\n"
	exa := nestedCall("e1", "exa___web_search_exa")
	metaso := nestedCall("m1", "metaso___web_search_exa")
	mapped, unknown = MapScriptCalls(scriptCall(script4, exa, metaso))
	if len(mapped) != 1 || mapped[0].Comment != "// Exa search" || len(mapped[0].Calls) != 1 || mapped[0].Calls[0] != exa {
		t.Fatalf("cross-server mapped = %#v", mapped)
	}
	if len(unknown) != 1 || unknown[0] != metaso {
		t.Fatalf("cross-server unknown = %v, want metaso", unknown)
	}
	metasoSection := nestedCall("m2", "metaso___web_search_exa")
	mapped, unknown = MapScriptCalls(scriptCall("// Metaso search\nawait tools.metaso.web_search_exa({});\n", metasoSection))
	if len(unknown) != 0 || len(mapped) != 1 || len(mapped[0].Calls) != 1 || mapped[0].Calls[0] != metasoSection {
		t.Fatalf("metaso triple-underscore mapped = %#v, unknown = %v", mapped, unknown)
	}
}

func TestMapScriptCallsMapsWorkstreamDoubleUnderscoreNames(t *testing.T) {
	script := "// Inspect\n" +
		"await tools.droi_workstream.list_agents({});\n" +
		"await tools.droi_workstream.update_task({ task_id: 'TASK-1' });\n" +
		"// Write\n" +
		"await tools.droi_workstream.write_shared_file({ path: 'plan.md' });\n"
	calls := []*ToolCall{
		nestedCall("n1", "droi-workstream__list_agents"),
		nestedCall("n2", "droi-workstream___update_task"),
		nestedCall("n3", "mcp__droi-workstream__write_shared_file"),
	}
	mapped, unknown := MapScriptCalls(scriptCall(script, calls...))
	if len(unknown) != 0 || len(mapped) != 2 {
		t.Fatalf("mapped = %#v, unknown = %v", mapped, unknown)
	}
	if mapped[0].Comment != "// Inspect" || len(mapped[0].Calls) != 2 || mapped[0].Calls[0] != calls[0] || mapped[0].Calls[1] != calls[1] {
		t.Fatalf("inspect section = %#v", mapped[0])
	}
	if mapped[1].Comment != "// Write" || len(mapped[1].Calls) != 1 || mapped[1].Calls[0] != calls[2] {
		t.Fatalf("write section = %#v", mapped[1])
	}
	_, unknown = MapScriptCalls(scriptCall("// Agents\nawait tools.droi_workstream.list_agents({});\n", nestedCall("x", "other__list_agents")))
	if len(unknown) != 1 {
		t.Fatalf("cross-server Workstream call mapped: unknown = %v", unknown)
	}
}

func TestScriptSectionsLexesJSRegexQuotesAndTemplates(t *testing.T) {
	cases := []struct {
		name     string
		script   string
		comments []string
		tools    [][]string
	}{
		{
			name: "regex ending with // then a tool call",
			script: "// Read configs\n" +
				"const re = /https?:\\/\\//; await tools.Read({ file_path: 'a' });\n" +
				"await tools.Grep({ pattern: 'x' });\n",
			comments: []string{"// Read configs"},
			tools:    [][]string{{"Read", "Grep"}},
		},
		{
			name: "regex on its own line does not leak into comments",
			script: "// Read configs\n" +
				"const re = /https?:\\/\\//;\n" +
				"await tools.Read({ file_path: 'a' });\n" +
				"// Search\n" +
				"await tools.Grep({ pattern: 'x' });\n",
			comments: []string{"// Read configs", "// Search"},
			tools:    [][]string{{"Read"}, {"Grep"}},
		},
		{
			name: "regex with a quote does not open a string",
			script: "const re = /'/;\n" +
				"// Read configs\n" +
				"await tools.Read({ file_path: 'a' });\n" +
				"// Search\n" +
				"await tools.Grep({ pattern: 'x' });\n",
			comments: []string{"// Read configs", "// Search"},
			tools:    [][]string{{"Read"}, {"Grep"}},
		},
		{
			name: "regex with escaped slash and star does not start a block comment",
			script: "const re = /\\/*/;\n" +
				"// Read configs\n" +
				"await tools.Read({ file_path: 'a' });\n",
			comments: []string{"// Read configs"},
			tools:    [][]string{{"Read"}},
		},
		{
			name: "regex character class with slash",
			script: "const re = /[/]/;\n" +
				"// Search\n" +
				"await tools.Grep({ pattern: 'x' });\n",
			comments: []string{"// Search"},
			tools:    [][]string{{"Grep"}},
		},
		{
			name: "fake tool call inside a multiline template is ignored",
			script: "const t = `line one\n" +
				"await tools.Read({ file_path: 'fake' });\n" +
				"line three`;\n" +
				"// Search\n" +
				"await tools.Grep({ pattern: 'x' });\n",
			comments: []string{"// Search"},
			tools:    [][]string{{"Grep"}},
		},
		{
			name: "fake tool call inside a string is ignored",
			script: "const s = \"await tools.Read({ file_path: 'fake' })\";\n" +
				"// Search\n" +
				"await tools.Grep({ pattern: 'x' });\n",
			comments: []string{"// Search"},
			tools:    [][]string{{"Grep"}},
		},
		{
			name: "unclosed single quote resets at the newline",
			script: "// Read configs\n" +
				"await tools.Read({ file_path: 'a' });\n" +
				"const s = 'oops;\n" +
				"// Search\n" +
				"await tools.Grep({ pattern: 'x' });\n",
			comments: []string{"// Read configs", "// Search"},
			tools:    [][]string{{"Read"}, {"Grep"}},
		},
		{
			name: "strings with escaped quotes and template URLs keep comments",
			script: "// Strings\n" +
				"const a = \"a \\\" // b\";\n" +
				"const u = `https://example.com/a//b`;\n" +
				"await tools.Read({ file_path: 'a' });\n" +
				"// Search\n" +
				"await tools.Grep({ pattern: 'x' });\n",
			comments: []string{"// Strings", "// Search"},
			tools:    [][]string{{"Read"}, {"Grep"}},
		},
		{
			name: "postfix increment followed by division keeps the tail note",
			script: "// Read configs\n" +
				"await tools.Read({ file_path: 'a' });\n" +
				"const ratio = a++ / b; // Tail note\n" +
				"await tools.Grep({ pattern: 'x' });\n",
			comments: []string{"// Read configs", "// Tail note"},
			tools:    [][]string{{"Read"}, {"Grep"}},
		},
		{
			name: "postfix decrement followed by division keeps the tail note",
			script: "// Read configs\n" +
				"await tools.Read({ file_path: 'a' });\n" +
				"const ratio = a-- / b; // Tail note\n" +
				"await tools.Grep({ pattern: 'x' });\n",
			comments: []string{"// Read configs", "// Tail note"},
			tools:    [][]string{{"Read"}, {"Grep"}},
		},
		{
			name: "string literal followed by division keeps the tail note",
			script: "// Read configs\n" +
				"await tools.Read({ file_path: 'a' });\n" +
				"const ratio = \"8\" / 2; // Tail note\n" +
				"await tools.Grep({ pattern: 'x' });\n",
			comments: []string{"// Read configs", "// Tail note"},
			tools:    [][]string{{"Read"}, {"Grep"}},
		},
		{
			name: "template literal followed by division keeps the tail note",
			script: "// Read configs\n" +
				"await tools.Read({ file_path: 'a' });\n" +
				"const ratio = `8` / 2; // Tail note\n" +
				"await tools.Grep({ pattern: 'x' });\n",
			comments: []string{"// Read configs", "// Tail note"},
			tools:    [][]string{{"Read"}, {"Grep"}},
		},
		{
			name: "regex literal followed by division keeps the tail note",
			script: "// Read configs\n" +
				"await tools.Read({ file_path: 'a' });\n" +
				"const ratio = /a/ / 2; // Tail note\n" +
				"await tools.Grep({ pattern: 'x' });\n",
			comments: []string{"// Read configs", "// Tail note"},
			tools:    [][]string{{"Read"}, {"Grep"}},
		},
		{
			name: "template interpolation exposes real tool calls",
			script: "// Read configs\n" +
				"const x = `value: ${await tools.Read({ file_path: 'a' })}`;\n" +
				"// Search\n" +
				"await tools.Grep({ pattern: 'x' });\n",
			comments: []string{"// Read configs", "// Search"},
			tools:    [][]string{{"Read"}, {"Grep"}},
		},
		{
			name: "if condition followed by regex keeps the tail note",
			script: "// Read configs\n" +
				"await tools.Read({ file_path: 'a' });\n" +
				"if (ok) /https?:\\/\\//.test(url); // Tail note\n" +
				"await tools.Grep({ pattern: 'x' });\n",
			comments: []string{"// Read configs", "// Tail note"},
			tools:    [][]string{{"Read"}, {"Grep"}},
		},
		{
			name: "else followed by regex with a quote keeps the tail note",
			script: "// Read configs\n" +
				"await tools.Read({ file_path: 'a' });\n" +
				"if (ok) x(); else /'/g.test(url); // Tail note\n" +
				"await tools.Grep({ pattern: 'x' });\n",
			comments: []string{"// Read configs", "// Tail note"},
			tools:    [][]string{{"Read"}, {"Grep"}},
		},
		{
			name: "nested template backticks do not leak comments",
			script: "// Read configs\n" +
				"const t = `${x ? `b // c` : ''}`;\n" +
				"await tools.Read({ file_path: 'a' });\n" +
				"// Search\n" +
				"await tools.Grep({ pattern: 'x' });\n",
			comments: []string{"// Read configs", "// Search"},
			tools:    [][]string{{"Read"}, {"Grep"}},
		},
		{
			name: "nested template interpolation exposes real tool calls",
			script: "// Read configs\n" +
				"const t = `${x ? `${await tools.Read({ file_path: 'a' })}` : ''}`;\n" +
				"// Search\n" +
				"await tools.Grep({ pattern: 'x' });\n",
			comments: []string{"// Read configs", "// Search"},
			tools:    [][]string{{"Read"}, {"Grep"}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ScriptSections(scriptCall(c.script))
			if len(got) != len(c.comments) {
				t.Fatalf("sections = %#v", got)
			}
			for i, s := range got {
				if s.Comment != c.comments[i] {
					t.Errorf("section %d comment = %q, want %q", i, s.Comment, c.comments[i])
				}
				if !reflect.DeepEqual(s.Tools, c.tools[i]) {
					t.Errorf("section %d tools = %v, want %v", i, s.Tools, c.tools[i])
				}
			}
		})
	}
}

func TestMapScriptCallsTemplateInterpolationMapsReadToFirstSection(t *testing.T) {
	script := "// Read configs\n" +
		"const x = `value: ${await tools.Read({ file_path: 'a' })}`;\n" +
		"// Search\n" +
		"await tools.Grep({ pattern: 'x' });\n"
	read := nestedCall("n1", "Read")
	grep := nestedCall("n2", "Grep")
	mapped, unknown := MapScriptCalls(scriptCall(script, read, grep))
	if len(unknown) != 0 {
		t.Fatalf("unknown = %v", unknown)
	}
	if len(mapped) != 2 {
		t.Fatalf("mapped = %#v", mapped)
	}
	if mapped[0].Comment != "// Read configs" || len(mapped[0].Calls) != 1 || mapped[0].Calls[0] != read {
		t.Fatalf("first section = %#v", mapped[0])
	}
	if mapped[1].Comment != "// Search" || len(mapped[1].Calls) != 1 || mapped[1].Calls[0] != grep {
		t.Fatalf("second section = %#v", mapped[1])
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
	sections := ScriptSections(call)
	known := scriptCall(script, nestedCall("n1", "Read"), nestedCall("n6", "Grep"))
	if got := ScriptSectionComment(known, sections); got != "// Search for hard-coded colors" {
		t.Errorf("last call comment = %q", got)
	}
	if got := ScriptSectionComment(scriptCall(script), sections); got != "// Read the three configs" {
		t.Errorf("empty script comment = %q", got)
	}
	if got := ScriptSectionComment(call, sections); got != "" {
		t.Errorf("unknown last call comment = %q", got)
	}
}

func TestMapScriptCallsStaysInLoopSectionBeforeLaterSameTool(t *testing.T) {
	script := "// Read configs\n" +
		"for (const f of configs) {\n" +
		"  await tools.Read({ file_path: f });\n" +
		"  await tools.Read({ file_path: f });\n" +
		"}\n" +
		"// Read themes\n" +
		"await tools.Read({ file_path: 'theme.go' });\n"
	var nested []*ToolCall
	for i := range 10 {
		nested = append(nested, nestedCall(fmt.Sprintf("a%d", i), "Read"))
	}
	nested = append(nested, nestedCall("b0", "Read"))
	mapped, unknown := MapScriptCalls(scriptCall(script, nested...))
	if len(unknown) != 0 {
		t.Fatalf("unknown = %v", unknown)
	}
	if len(mapped) != 2 {
		t.Fatalf("mapped = %#v", mapped)
	}
	if len(mapped[0].Calls) != 10 || len(mapped[1].Calls) != 1 || mapped[1].Calls[0].Use.ID != "b0" {
		t.Fatalf("loop section got %d calls, later section got %d", len(mapped[0].Calls), len(mapped[1].Calls))
	}
	if got := ScriptSectionComment(scriptCall(script, nested...), ScriptSections(scriptCall(script))); got != "// Read themes" {
		t.Errorf("last call comment = %q", got)
	}
}

func TestIsExplorationTool(t *testing.T) {
	for _, name := range []string{
		"Read", "Grep", "Glob", "LS", "WebSearch", "FetchUrl", "WebFetch",
		"web_search", "web_fetch", "web_reader", "web_search_advanced_exa", "web-search-exa",
		"exa__web_search_exa", "exa__web_fetch_exa", "exa___web_search_exa",
		"metaso__web_search", "metaso__metaso_web_search", "metaso__web_reader",
		"droi-workstream__list_agents", "droi-workstream___list_tasks", "droi_workstream__read_task",
		"droi_workstream___list_agents", "mcp__droi-workstream__list_agents", "mcp__droi_workstream__read_task",
		"mcp__droi-workstream___list_agents", "mcp___droi-workstream___read_task", "mcp___exa___web_search_exa",
	} {
		if !IsExplorationTool(name) {
			t.Errorf("%s is not an exploration tool", name)
		}
		if !IsSearchTool(name) && name != "Read" && !IsReadOnlyWorkstreamTool(name) {
			t.Errorf("%s is not a search tool", name)
		}
	}
	for _, name := range []string{
		"Edit", "Create", "Execute", "Task", "AskUser", "Script", "memory___search", "memory___memory_search",
		"exa__web_search_write", "metaso__web_send", "mcp__web_search_execute", "web_search_and_write", "write_web_search",
		"droi-workstream___create_task", "droi-workstream__update_task", "droi-workstream___spawn_agent",
		"droi-workstream__write_shared_file", "mcp__droi-workstream__create_task", "droi_workstream__send_message",
		"mcp__droi-workstream___update_task", "mcp___droi-workstream___update_task",
		"ToolSearch", "TodoWrite",
	} {
		if IsExplorationTool(name) {
			t.Errorf("%s is an exploration tool", name)
		}
	}
	if IsSearchTool("droi-workstream__list_agents") || IsSearchTool("droi_workstream___read_task") {
		t.Error("read-only Workstream queries are lookups, not searches")
	}
	for _, name := range []string{"ToolSearch", "TodoWrite"} {
		if !IsMetadataTool(name) || !IsLowNoiseTool(name) {
			t.Errorf("%s is not quiet metadata", name)
		}
	}
	if IsMetadataTool("Read") || IsMetadataTool("memory___memory_search") {
		t.Error("exploration or unknown tools are metadata")
	}
	if IsLowNoiseTool("memory___memory_search") || IsLowNoiseTool("exa__web_search_write") {
		t.Error("unknown or write MCP tools are low-noise")
	}
}

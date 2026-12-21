package sessionview

import (
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"

	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

func TestBuildVisualizationDocument(t *testing.T) {
	t.Run("injects CSP, theme tokens, CSS kit, and tooltip/height bootstrap", func(t *testing.T) {
		doc := buildVisualizationDocument(
			`<div class="vis-card"><div class="vis-title">Chart</div></div>`,
			theme.Of(theme.Dark),
			"Geist",
		)
		for _, want := range []string{
			`data-theme="dark"`,
			`Content-Security-Policy`,
			`connect-src 'none'`,
			`--vis-slot-1:#ff5a00;`,
			`.vis-card{`,
			`__droi_vis_h:`,
			`<div class="vis-title">Chart</div>`,
		} {
			if !strings.Contains(doc, want) {
				t.Errorf("document missing %q", want)
			}
		}
	})

	t.Run("inlines bundled d3 runtime only when requested", func(t *testing.T) {
		plain := buildVisualizationDocument(`<div class="vis-card">hi</div>`, theme.Of(theme.Light), "")
		if strings.Contains(plain, "d3js.org") {
			t.Error("plain visualization unexpectedly included d3")
		}
		withD3 := buildVisualizationDocument(
			`<div class="vis-card"></div><script data-runtime="d3"></script><script>d3.select("body");</script>`,
			theme.Of(theme.Light),
			"",
		)
		if strings.Contains(withD3, `data-runtime="d3"`) {
			t.Error("d3 placeholder script tag was not replaced")
		}
		if !strings.Contains(withD3, "d3") || len(withD3) < 100000 {
			t.Errorf("expected bundled d3 runtime inlined, got len=%d", len(withD3))
		}
	})
}

func TestParseVisHeightTitle(t *testing.T) {
	if h, ok := parseVisHeightTitle("__droi_vis_h:320"); !ok || h != 320 {
		t.Errorf("got (%v, %v), want (320, true)", h, ok)
	}
	if h, ok := parseVisHeightTitle("__droi_vis_h:10"); !ok || h != visMinHeight {
		t.Errorf("clamp min: got (%v, %v), want (%v, true)", h, ok, visMinHeight)
	}
	if h, ok := parseVisHeightTitle("__droi_vis_h:99999"); !ok || h != visMaxHeight {
		t.Errorf("clamp max: got (%v, %v), want (%v, true)", h, ok, visMaxHeight)
	}
	if _, ok := parseVisHeightTitle("normal title"); ok {
		t.Error("expected normal title to be ignored")
	}
}

func TestVisualizationFallbackInSessionView(t *testing.T) {
	reply := "Summary:\n\n<droid-visualization>\n<div class=\"vis-card\"><div class=\"vis-title\">Top-1 Accuracy</div></div>\n</droid-visualization>\n\nDone."
	h := newHarness(t, wideTableScenario(reply))
	h.until("visualization fallback card", func() bool {
		return h.hasText("Top-1 Accuracy") && h.hasText("Done.")
	})
	if h.hasText("<droid-visualization>") {
		t.Errorf("raw visualization tag leaked into transcript: %q", h.tt.Texts())
	}
}

func TestStreamingAfterVisualizationDoesNotRemakeWebView(t *testing.T) {
	var newWebViewCalls int
	h := newHarnessWithEnv(t, deployScenario(&fakedaemon.Turn{
		Kind: "reply",
		Deltas: []string{
			"Intro\n\n<droid-visualization>\n<div class=\"vis-card\"><div class=\"vis-title\">Live Replay</div></div>\n</droid-visualization>\n\n",
			"After part 1. ",
			"After part 2. ",
			"After part 3. ",
			"Final sentence.",
		},
	}), func(e *Env) {
		e.NewWebView = func(mygo.WebViewOptions) (*mygo.WebView, error) {
			newWebViewCalls++
			// Return nil so the fallback card mounts without a live OS window,
			// while still letting us count how many times visualizationBlock mounted.
			return nil, nil
		}
	})
	h.send("Show chart")
	h.until("visualization mounted", func() bool { return h.hasText("Live Replay") })
	remakesAtMount := len(h.tt.Remakes())
	h.until("final sentence streamed", func() bool { return h.hasText("Final sentence.") })
	if newWebViewCalls != 1 {
		t.Errorf("NewWebView called %d times while trailing Markdown streamed, want 1", newWebViewCalls)
	}
	// Trailing Markdown streams into the same ui.For row without triggering
	// any sessionview Dynamic remakes of the reply block.
	for _, r := range h.tt.Remakes()[remakesAtMount:] {
		if strings.Contains(r.At, "/sessionview/") {
			t.Errorf("unexpected sessionview Dynamic remake while trailing Markdown streamed: %+v", r)
		}
	}
}

func TestApplyPatchInScriptShowsFileAndDiff(t *testing.T) {
	patch := "*** Begin Patch\n*** Update File: apps/native/pkg/foo.go\n@@\n func hello() {\n-\treturn \"old\"\n+\treturn \"new\"\n+\t// extra\n }\n*** End Patch"
	resultJSON := `{"success":true,"file_path":"apps/native/pkg/foo.go","display_operation":"update","diff":"@@ -10,3 +10,4 @@\n func hello() {\n-\treturn \"old\"\n+\treturn \"new\"\n+\t// extra\n }\n"}`
	sc := fakedaemon.Scenario{
		Sessions: []fakedaemon.SessionSpec{{
			Title: "Patch view",
			Cwd:   "/tmp/w",
			Messages: []fakedaemon.Message{
				{Role: "user", Content: []map[string]any{{"type": "text", "text": "Patch foo"}}},
				{Role: "assistant", Content: []map[string]any{
					{
						"type": "tool_use", "id": "sc_1", "name": "Script",
						"input": map[string]any{"script": "await tools.ApplyPatch({ input: inputs.p })"},
					},
					{
						"type": "tool_use", "id": "ap_1", "name": "ApplyPatch",
						"input":           map[string]any{"input": patch},
						"scriptExecution": map[string]any{"runId": "sc_1", "outerToolUseId": "sc_1"},
					},
				}},
				{Role: "tool", Content: []map[string]any{
					{"type": "tool_result", "toolUseId": "ap_1", "content": resultJSON},
					{"type": "tool_result", "toolUseId": "sc_1", "content": "[Script completed]"},
				}},
			},
		}},
	}
	h := newHarness(t, sc)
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
	h.click(summaryLabel)
	h.until("the Script step", func() bool { return h.hasText("Script · ApplyPatch") })
	h.click("Script · ApplyPatch")
	h.until("ApplyPatch row shows file and diff counts", func() bool {
		return h.hasText("apps/native/pkg/foo.go") && h.hasText("+2 −1")
	})
	if h.hasText("Begin Patch") {
		t.Fatalf("ApplyPatch row leaked raw patch header: %q", h.tt.Texts())
	}
	if err := h.tt.Click("ApplyPatch: apps/native/pkg/foo.go"); err != nil {
		t.Fatalf("expand ApplyPatch row: %v", err)
	}
	h.until("ApplyPatch expanded diff", func() bool {
		return h.hasText(`return "old"`) && h.hasText(`return "new"`)
	})
}

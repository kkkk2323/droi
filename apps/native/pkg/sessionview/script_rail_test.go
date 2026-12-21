package sessionview

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	droid "github.com/kkkk2323/droid-sdk-go"
	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

func thinkingScriptScenario() fakedaemon.Scenario {
	scriptCode := "const cfg = await tools.Read({ file_path: 'apps/native/pkg/theme/theme.go' });\n" +
		"await tools.Edit({ file_path: 'apps/native/pkg/sessionview/script_rail.go' });\n" +
		"await tools.Execute({ command: 'go test ./apps/native/pkg/sessionview' });\n" +
		"await tools.Grep({ pattern: 'scriptRailGutter', path: 'apps/native/pkg/sessionview' });"

	return fakedaemon.Scenario{
		Sessions: []fakedaemon.SessionSpec{{
			Title: "Thinking State Rail",
			Cwd:   "/Users/dev/droi",
			Messages: []fakedaemon.Message{
				{Role: "user", Text: "Upgrade Script mode with an activity rail and compact target chips."},
				{Role: "assistant", Content: []map[string]any{
					{
						"type": "tool_use", "id": "sc_main", "name": "Script",
						"input": map[string]any{"script": scriptCode},
					},
					{
						"type": "tool_use", "id": "n_read", "name": "Read",
						"input":           map[string]any{"file_path": "apps/native/pkg/theme/theme.go"},
						"scriptExecution": map[string]any{"runId": "sc_main", "outerToolUseId": "sc_main"},
					},
					{
						"type": "tool_use", "id": "n_edit", "name": "Edit",
						"input":           map[string]any{"file_path": "apps/native/pkg/sessionview/script_rail.go", "old_string": "a", "new_string": "b"},
						"scriptExecution": map[string]any{"runId": "sc_main", "outerToolUseId": "sc_main"},
					},
					{
						"type": "tool_use", "id": "n_exec", "name": "Execute",
						"input":           map[string]any{"command": "go test ./apps/native/pkg/sessionview"},
						"scriptExecution": map[string]any{"runId": "sc_main", "outerToolUseId": "sc_main"},
					},
					{
						"type": "tool_use", "id": "n_grep", "name": "Grep",
						"input":           map[string]any{"pattern": "scriptRailGutter", "path": "apps/native/pkg/sessionview"},
						"scriptExecution": map[string]any{"runId": "sc_main", "outerToolUseId": "sc_main"},
					},
				}},
				{Role: "tool", Content: []map[string]any{
					{"type": "tool_result", "toolUseId": "n_read", "content": "package theme\n// Tokens hold design colors."},
					{"type": "tool_result", "toolUseId": "n_edit", "content": `{"diffLines":[{"type":"unchanged","content":"func rail() {","lineNumber":{"old":10,"new":10}},{"type":"removed","content":"\tborder(Dashed)","lineNumber":{"old":11}},{"type":"added","content":"\tscriptRailGutter(k, t, id, state)","lineNumber":{"new":11}},{"type":"added","content":"\trenderScriptChipSummary(parts)","lineNumber":{"new":12}},{"type":"unchanged","content":"}","lineNumber":{"old":12,"new":13}}]}`},
					{"type": "tool_result", "toolUseId": "n_exec", "isError": true, "content": "FAIL: TestScriptRail (exit status 1)"},
				}},
			},
		}},
	}
}

// While a turn runs, its 3×3 mark ripples and the single-line header names the
// current action; the timeline is open with the running step active.
func TestThinkingStateMarkAnimatesWhileRunning(t *testing.T) {
	h := newHarness(t, thinkingScriptScenario())
	h.markWorking("executing_tool")
	h.until("the running Thinking State", func() bool {
		return h.hasText("Running Script") && h.hasText("Steps")
	})
	before := bytes.Clone(h.tt.Image().Pix)
	h.clock = h.clock.Add(350 * time.Millisecond)
	h.tt.Advance(350 * time.Millisecond)
	after := bytes.Clone(h.tt.Image().Pix)
	if bytes.Equal(before, after) {
		t.Fatal("expected the running 3×3 mark to animate pixels across frames")
	}
}

// Under Reduce Motion the mark rests as a still grid and no frame keeps
// mutating pixels.
func TestThinkingStateReduceMotionStatic(t *testing.T) {
	ui.TakeTurn(t)
	theme.RegisterFonts()
	d := fakedaemon.Start(t, thinkingScriptScenario())
	ctl := controller.New(controller.Config{
		URL:                 d.URL,
		Credential:          func(context.Context) (*droid.Credential, error) { return &droid.Credential{APIKey: "fk-test"}, nil },
		DefaultMessageLimit: LoadedMessageLimit,
	})
	t.Cleanup(func() { ctl.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := ctl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	k := kit.New(theme.Parse("light"), theme.FontChoice(""), theme.TextSize(""), 1)
	v := New(d.Sessions[0].SessionID, Env{
		Controller: ctl,
		Ctx:        context.Background(),
		Kit:        func() *kit.Kit { return k },
	})
	v.Open()
	start := time.Now()
	tt := ui.NewTesterWith(func() {
		k.BindTheme()
		v.Build(nil)
	}, 860, 640, ui.TesterOptions{Now: start, ReduceMotion: true})
	t.Cleanup(func() { assertCleanReactive(t, tt) })
	if err := d.Notify(d.Sessions[0].SessionID, map[string]any{"type": "droid_working_state_changed", "newState": "executing_tool"}); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(8 * time.Second)
	for {
		tt.Frame()
		found := false
		for _, txt := range tt.Texts() {
			if txt == "Running Script" {
				found = true
				break
			}
		}
		if found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for reduce-motion Thinking State; texts=%q", tt.Texts())
		}
		time.Sleep(20 * time.Millisecond)
	}

	snap1 := bytes.Clone(tt.Image().Pix)
	tt.Advance(400 * time.Millisecond)
	snap2 := bytes.Clone(tt.Image().Pix)
	if !bytes.Equal(snap1, snap2) {
		t.Fatal("expected static pixels under ReduceMotion")
	}
}

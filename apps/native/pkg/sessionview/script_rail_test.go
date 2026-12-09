package sessionview

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	droid "github.com/kkkk2323/droid-sdk-go"
	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

func scriptRailShowcaseScenario() fakedaemon.Scenario {
	scriptCode := "const cfg = await tools.Read({ file_path: 'apps/native/pkg/theme/theme.go' });\n" +
		"await tools.Edit({ file_path: 'apps/native/pkg/sessionview/script_rail.go' });\n" +
		"await tools.Execute({ command: 'go test ./apps/native/pkg/sessionview' });\n" +
		"await tools.Grep({ pattern: 'scriptRailGutter', path: 'apps/native/pkg/sessionview' });"

	return fakedaemon.Scenario{
		Sessions: []fakedaemon.SessionSpec{{
			Title: "Script Activity Rail",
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

func TestScriptActivityRailReactiveAndAnimation(t *testing.T) {
	h := newHarness(t, scriptRailShowcaseScenario())
	h.until("script rail mounted", func() bool {
		return h.hasText("4 calls") && h.hasText("theme.go") && h.hasText("Failed") && h.hasText("Running")
	})

	// Running dot pulses across frames without causing reactive warnings.
	before := bytes.Clone(h.tt.Image().Pix)
	h.clock = h.clock.Add(350 * time.Millisecond)
	h.tt.Advance(350 * time.Millisecond)
	after := bytes.Clone(h.tt.Image().Pix)
	if bytes.Equal(before, after) {
		t.Fatal("expected pulsing running rail dot to animate pixels across frames")
	}

	// Clicking a nested row expands its detail panel while keeping the rail clean.
	if err := h.tt.Click("Read: apps/native/pkg/theme/theme.go"); err != nil {
		t.Fatalf("expand nested Read: %v", err)
	}
	h.until("nested Read panel opened", func() bool { return h.hasText("Tokens hold design colors.") })

	// Clicking the Script header opens scriptDetail.
	if err := h.tt.Click("Script: Read · Edit · Execute · Grep"); err != nil {
		t.Fatalf("expand Script group: %v", err)
	}
	h.until("script source opened", func() bool { return h.hasText("SOURCE") })
}

func TestScriptActivityRailReduceMotion(t *testing.T) {
	ui.TakeTurn(t)
	theme.RegisterFonts()
	d := fakedaemon.Start(t, scriptRailShowcaseScenario())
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

	deadline := time.Now().Add(8 * time.Second)
	for {
		tt.Frame()
		found := false
		for _, txt := range tt.Texts() {
			if txt == "4 calls" {
				found = true
				break
			}
		}
		if found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for reduce-motion rail; texts=%q", tt.Texts())
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Under ReduceMotion, static frames should not keep mutating pixels.
	snap1 := bytes.Clone(tt.Image().Pix)
	tt.Advance(400 * time.Millisecond)
	snap2 := bytes.Clone(tt.Image().Pix)
	if !bytes.Equal(snap1, snap2) {
		t.Fatal("expected static pixels under ReduceMotion")
	}
}

func TestScriptActivityRailScreenshots(t *testing.T) {
	dir := os.Getenv("DROI_SCRIPT_RAIL_SHOTS")
	if dir == "" {
		t.Skip("set DROI_SCRIPT_RAIL_SHOTS to write rendered screenshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	themes := []struct {
		name string
		file string
	}{
		{"light", "script-rail-light.png"},
		{"dark", "script-rail-dark.png"},
		{"solarized-light", "script-rail-solarized.png"},
	}

	for _, tc := range themes {
		t.Run(tc.name, func(t *testing.T) {
			ui.TakeTurn(t)
			theme.RegisterFonts()
			d := fakedaemon.Start(t, scriptRailShowcaseScenario())
			ctl := controller.New(controller.Config{
				URL:                 d.URL,
				Credential:          func(context.Context) (*droid.Credential, error) { return &droid.Credential{APIKey: "fk-test"}, nil },
				DefaultMessageLimit: LoadedMessageLimit,
			})
			defer ctl.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := ctl.Connect(ctx); err != nil {
				t.Fatal(err)
			}
			k := kit.New(theme.Parse(tc.name), theme.FontChoice(""), theme.TextSize(""), 1)
			v := New(d.Sessions[0].SessionID, Env{
				Controller: ctl,
				Ctx:        context.Background(),
				Kit:        func() *kit.Kit { return k },
			})
			v.Open()
			now := time.Now()
			tt := ui.NewTesterWith(func() {
				k.BindTheme()
				v.Build(nil)
			}, 780, 620, ui.TesterOptions{Now: now, Dark: tc.name == "dark"})

			deadline := time.Now().Add(8 * time.Second)
			for {
				tt.Frame()
				has := false
				for _, s := range tt.Texts() {
					if s == "4 calls" {
						has = true
						break
					}
				}
				if has {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("timeout waiting for rail")
				}
				time.Sleep(20 * time.Millisecond)
			}

			// Open Edit row to verify rail continuity across an expanded detail card.
			if err := tt.Click("Edit: apps/native/pkg/sessionview/script_rail.go"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(180 * time.Millisecond)
			tt.Advance(120 * time.Millisecond)

			out := filepath.Join(dir, tc.file)
			f, err := os.Create(out)
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, tt.Image()); err != nil {
				_ = f.Close()
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

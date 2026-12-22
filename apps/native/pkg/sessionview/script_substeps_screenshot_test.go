package sessionview

import (
	"encoding/json"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

func substepShotCall(id, name string, input map[string]any, text string, isErr bool, start, end float64) *transcript.ToolCall {
	errFlag := isErr
	raw, _ := json.Marshal([]map[string]any{{"type": "text", "text": text}})
	return &transcript.ToolCall{
		Use:       protocol.ToolUse{ID: id, Name: name},
		Input:     input,
		Result:    &protocol.ToolResult{IsError: &errFlag, Content: raw},
		StartedAt: start,
		EndedAt:   end,
	}
}

func substepShotScript(id string, start, end float64, nested ...*transcript.ToolCall) *transcript.ToolCall {
	c := scriptTestCall(id, "// preview\nawait tools.Execute({});", nested, scriptCompletedContent(id, "completed"))
	c.StartedAt, c.EndedAt = start, end
	return c
}

func substepShotEntries() ([]*transcript.Entry, *transcript.ToolCall, *transcript.ToolCall) {
	editFile := func(id, path string, start, end float64) *transcript.ToolCall {
		return substepShotCall(id, "Edit", map[string]any{"file_path": path, "old_string": "a", "new_string": "b"}, "{\"success\":true}", false, start, end)
	}
	createFile := func(id, path string, start, end float64) *transcript.ToolCall {
		return substepShotCall(id, "Create", map[string]any{"file_path": path, "content": "package x\n"}, "{\"success\":true}", false, start, end)
	}
	command := func(id, summary, cmd string, start, end float64) *transcript.ToolCall {
		return substepShotCall(id, "Execute", map[string]any{"summary": summary, "command": cmd}, "ok\n\n[Process exited with code 0]", false, start, end)
	}

	s1 := substepShotScript("s1", 1000, 1158,
		editFile("n_edit1", "apps/native/pkg/jsonrender/jsonrender.go", 1000, 1158),
	)
	s2 := substepShotScript("s2", 2000, 3000,
		command("n_test1", "Run jsonrender unit tests", "go test ./apps/native/pkg/jsonrender/...", 2000, 2890),
		command("n_fmt1", "Check Go formatting", "gofmt -l apps/native", 2890, 3000),
	)
	run := substepShotCall("n_run", "Execute", map[string]any{
		"summary": "Run renderer tests",
		"command": "go test ./apps/native/pkg/sessionview -run TestScriptIndent -v",
	}, "--- PASS: TestScriptIndent (0.41s)\nPASS\nok    github.com/kkkk2323/droi/apps/native/pkg/sessionview  0.412s\n\n[Process exited with code 0]", false, 4000, 4269)
	vet := substepShotCall("n_vet", "Execute", map[string]any{
		"summary": "Run vet on windows",
		"command": "GOOS=windows go vet ./apps/native/...",
	}, "vet: build failed\n\n[Process exited with code 1]", true, 4269, 4420)
	s3 := substepShotScript("s3", 4000, 4420,
		editFile("n_edit2", "apps/native/pkg/theme/theme.go", 4000, 4000),
		createFile("n_create2", "apps/native/pkg/sessionview/ui_blocks.go", 4000, 4000),
		run, vet,
	)
	s4 := substepShotScript("s4", 5000, 7300,
		command("n_theme", "Run theme tests", "go test ./apps/native/pkg/theme/...", 5000, 5640),
		command("n_kit", "Run kit tests", "go test ./apps/native/pkg/kit/...", 5640, 6160),
		command("n_fmt2", "Check Go formatting", "gofmt -l apps/native", 6160, 6340),
		command("n_session", "Run sessionview tests", "go test ./apps/native/pkg/sessionview/...", 6340, 6810),
		command("n_vet2", "Run vet", "go vet ./apps/native/...", 6810, 7300),
	)

	d19 := 19.0
	entries := []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 500, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "preview"}}},
		{ID: "a1", CreatedAt: 1000, Blocks: []transcript.Block{
			{Kind: transcript.Thinking, ID: "a1:0", Text: "plan", DurationMs: &d19, CreatedAt: 981},
			{Kind: transcript.Tools, ID: "a1:1", Calls: []*transcript.ToolCall{s1, s2, s3, s4}, CreatedAt: 1000},
			{Kind: transcript.Thinking, ID: "a1:2", Text: "done", CreatedAt: 8000},
		}},
	}
	return entries, s3, run
}

func substepShotImage(t *testing.T, themeName theme.Name, out string) {
	t.Helper()
	ui.TakeTurn(t)
	theme.RegisterFonts()
	k := kit.New(themeName, theme.FontChoice(""), theme.TextSize(""), 1)
	entries, s3, run := substepShotEntries()
	v := newViewForRows()
	v.env.Kit = func() *kit.Kit { return k }
	rows := v.cachedRows(entries, "", false)
	if len(rows) != 2 || rows[1].activity == nil {
		t.Fatalf("rows = %d, want one Thinking State", len(rows))
	}
	g := rows[1].activity
	var stepID string
	for i := range g.steps {
		if g.steps[i].kind == stepScript && g.steps[i].call != nil && g.steps[i].call.Use.ID == s3.Use.ID {
			stepID = g.steps[i].id
			break
		}
	}
	if stepID == "" {
		t.Fatal("Script step s3 not found")
	}
	v.Flag("substep:"+stepID+":"+run.Use.ID, false).Set(true)
	row := transcriptRow{kind: rowActivitySummary, key: g.key, activity: g}
	slotData := ui.NewSignalFunc(row, sameTranscriptRow)
	slot := &rowSlot{kind: rowActivitySummary, key: g.key, data: slotData}
	nowSig := ui.NewSignal(time.UnixMilli(9000))
	start := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	tt := ui.NewTesterWith(func() {
		k.BindTheme()
		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Background(k.T.Background),
		).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.PaddingY(k.Px(16))).Children(func() {
				Column(k).Children(func() {
					v.thinkingTimeline(slot, nowSig)
				})
			})
		})
	}, 768, 1200, ui.TesterOptions{Now: start, ReduceMotion: true})
	tt.SetScale(2)
	if err := tt.Hover("运行 2 条命令"); err != nil {
		t.Fatalf("hover Script parent row: %v; texts=%q", err, tt.Texts())
	}
	img := tt.Image()
	bg := img.RGBAAt(0, 0)
	top, bottom := -1, -1
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			if img.RGBAAt(x, y) != bg {
				if top < 0 {
					top = y
				}
				bottom = y
				break
			}
		}
	}
	pad := int(20 * 2)
	y0 := max(0, top-pad)
	y1 := min(img.Bounds().Dy(), bottom+1+pad)
	cropped := image.NewRGBA(image.Rect(0, 0, img.Bounds().Dx(), y1-y0))
	draw.Draw(cropped, cropped.Bounds(), img, image.Point{Y: y0}, draw.Src)
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, cropped); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s: %dx%d", filepath.Base(out), cropped.Bounds().Dx(), cropped.Bounds().Dy())
}

func TestScriptSubstepsScreenshot(t *testing.T) {
	dir := os.Getenv("DROI_SCRIPT_SUBSTEPS_SHOTS")
	if dir == "" {
		t.Skip("set DROI_SCRIPT_SUBSTEPS_SHOTS to write the comparison images")
	}
	prev := l10n.Code()
	l10n.Set(string(l10n.Chinese), "")
	defer l10n.Set(string(prev), "")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name  string
		theme theme.Name
	}{
		{"task71-script-substeps-light.png", theme.Light},
		{"task71-script-substeps-dark.png", theme.Dark},
	} {
		substepShotImage(t, c.theme, filepath.Join(dir, c.name))
	}
}

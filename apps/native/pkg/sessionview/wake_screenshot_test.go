package sessionview

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
)

func TestWakeInThinkingStateScreenshot(t *testing.T) {
	out := os.Getenv("DROI_WAKE_THINKING_SHOT")
	if out == "" {
		t.Skip("set DROI_WAKE_THINKING_SHOT to write the comparison image")
	}
	prev := l10n.Code()
	l10n.Set(string(l10n.Chinese), "")
	defer l10n.Set(string(prev), "")

	h := newHarness(t, thinkingScenario(
		fakedaemon.Message{Role: "user", Text: "修复登录测试的偶发失败"},
		fakedaemon.Message{Role: "assistant", Content: []map[string]any{
			{"type": "thinking", "thinking": "先运行测试确认失败点。", "signature": "s1", "durationMs": 1200},
			thinkingToolUse("x1", "Execute", map[string]any{"command": "go test ./apps/native/..."}),
			{"type": "tool_use", "id": "bg", "name": "Script", "input": map[string]any{
				"script": "// @script: {\"startInBackground\": true}\nawait tools.Execute({ command: 'go test ./apps/native/...' })",
			}},
		}},
		fakedaemon.Message{Role: "tool", Content: []map[string]any{
			{"type": "tool_result", "toolUseId": "x1", "content": "PASS"},
			{"type": "tool_result", "toolUseId": "bg", "content": []map[string]any{
				{"type": "text", "text": "[Script running · 0.0 s elapsed · 0 pending calls]"},
				{"type": "text", "text": `{"toolCallId":"bg","status":"running"}`},
			}},
		}},
	))
	h.until("the session loaded", func() bool {
		s := h.ctl.Store().Session(h.v.ID())
		return s != nil && s.LoadState() == session.Loaded
	})
	s := &wakeLiveSender{h: h, id: h.v.ID()}
	if msgs := h.ctl.Store().Session(h.v.ID()).Messages(); len(msgs) > 0 {
		s.now = msgs[len(msgs)-1].CreatedAt
	}
	s.message(map[string]any{
		"id": "repl-tool-call:bg-1", "role": "assistant", "visibility": "user_only",
		"content": []any{map[string]any{
			"type": "tool_use", "id": "bg-1", "name": "Execute",
			"input":           map[string]any{"command": "go test ./apps/native/..."},
			"scriptExecution": map[string]any{"runId": "bg", "outerToolUseId": "bg"},
		}},
	})
	s.message(map[string]any{
		"id": "script-completion:" + s.id + ":bg:bg", "role": "user", "visibility": "llm_only",
		"content": []any{map[string]any{"type": "text", "text": `Script bg reached its terminal state with result {"toolCallId":"bg","status":"completed","result":null}. This is a new asynchronous lifecycle event.`}},
	})
	s.message(map[string]any{
		"id": "a-script", "role": "assistant",
		"content": []any{
			map[string]any{"type": "thinking", "thinking": "后台 Script 已结束，检查输出并定位失败用例。", "signature": "s2", "durationMs": 1600},
			map[string]any{"type": "tool_use", "id": "s1", "name": "Script", "input": map[string]any{"script": "await tools.Execute({ command: 'go test ./apps/native/...' });\nawait tools.Grep({ pattern: 'flaky' });"}},
		},
	})
	s.message(map[string]any{
		"id": "t-script", "role": "tool",
		"content": []any{map[string]any{"type": "tool_result", "toolUseId": "s1", "content": []any{
			map[string]any{"type": "text", "text": "[Script completed · 2 calls · log: /tmp/script.log]"},
			map[string]any{"type": "text", "text": `{"toolCallId":"s1","status":"completed"}`},
		}}},
	})
	s.message(map[string]any{
		"id": "a-think", "role": "assistant",
		"content": []any{map[string]any{"type": "thinking", "thinking": "整理修复方案。", "signature": "s3", "durationMs": 900}},
	})
	s.idle(0)

	var header string
	h.until("the merged Thinking State", func() bool {
		for _, text := range h.tt.Texts() {
			if strings.Contains(text, "命令") && strings.Contains(text, "运行") {
				header = text
				return true
			}
		}
		return false
	})
	h.tt.Resize(1000, 720)
	h.frame()
	collapsed := h.tt.Image()

	h.clickPrefix(header)
	h.until("the wake step in the timeline", func() bool {
		return h.hasText(l10n.L("Steps")) && h.hasText(l10n.L("Background Script finished")) &&
			h.hasText("Execute") && h.hasText("Script · Execute · Grep")
	})
	h.frame()
	expanded := h.tt.Image()

	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, wakeSideBySide(collapsed, expanded)); err != nil {
		t.Fatal(err)
	}
}

func wakeSideBySide(a, b image.Image) image.Image {
	ab, bb := a.Bounds(), b.Bounds()
	const gap = 12
	width := ab.Dx() + gap + bb.Dx()
	height := max(ab.Dy(), bb.Dy())
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(out, out.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(out, image.Rect(0, 0, ab.Dx(), ab.Dy()), a, ab.Min, draw.Src)
	draw.Draw(out, image.Rect(ab.Dx()+gap, 0, ab.Dx()+gap+bb.Dx(), bb.Dy()), b, bb.Min, draw.Src)
	return out
}

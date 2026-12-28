package app

import (
	"image"
	"image/draw"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
)

// TestStopAllScreenshot writes crops of the Agents panel's Stop all control
// in its enabled, disabled and stopping states.
func TestStopAllScreenshot(t *testing.T) {
	dir := os.Getenv("DROI_STOP_ALL_SHOTS")
	if dir == "" {
		t.Skip("set DROI_STOP_ALL_SHOTS to write the comparison images")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	prev := l10n.Code()
	l10n.Set(string(l10n.Chinese), "")
	defer l10n.Set(string(prev), "")

	for _, c := range []struct {
		name string
		th   string
	}{
		{"light", "light"},
		{"dark", "dark"},
	} {
		fake := &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}
		h := workstreamsHarness(t, fake, func(cfg *Config) {
			prefs.Theme.Set(cfg.Prefs, c.th)
			prefs.Language.Set(cfg.Prefs, string(l10n.Chinese))
			prefs.WorkstreamPane.Set(cfg.Prefs, 300)
		})
		h.until("the Session list", func() bool { return h.hasText("Payment migration lead") })
		h.a.Go(Route{Name: "session", SessionID: "orch-1"})
		h.until("the Workstream page", func() bool { return h.finds("Workstream 标签页") })
		h.notifyState("agent-1", "waiting_for_tool_confirmation")
		h.notifyState("agent-2", "thinking")
		h.until("enabled Stop all", func() bool {
			_, ok := h.tt.AccessByRole(ui.RoleButton, "全部停止")
			return ok && h.hasText("1 个在等 · 1 个运行中")
		})
		h.settle()
		writePNG(filepath.Join(dir, "stop-all-"+c.name+"-enabled.png"), stopAllPanelCrop(t, h))

		h.notifyState("agent-1", "idle")
		h.notifyState("agent-2", "idle")
		h.until("disabled Stop all", func() bool {
			btn, ok := h.tt.AccessByRole(ui.RoleButton, "全部停止")
			return ok && btn.Disabled && h.hasText("2 个空闲")
		})
		h.settle()
		writePNG(filepath.Join(dir, "stop-all-"+c.name+"-disabled.png"), stopAllPanelCrop(t, h))

		h.notifyState("agent-2", "thinking")
		h.until("working again", func() bool {
			_, ok := h.tt.AccessByRole(ui.RoleButton, "全部停止")
			return ok && h.hasText("1 个运行中 · 1 个空闲")
		})
		gate := make(chan struct{})
		var once sync.Once
		closeGate := func() { once.Do(func() { close(gate) }) }
		t.Cleanup(closeGate)
		fake.mu.Lock()
		fake.interruptGates = map[string]chan struct{}{"agent-2": gate}
		fake.mu.Unlock()
		h.click("全部停止")
		h.until("stop all dialog", func() bool { return h.hasText("停止所有运行中的 Agent？") })
		h.click("全部停止")
		h.until("stopping spinner", func() bool {
			_, ok := h.tt.AccessByRole(ui.RoleProgress, "正在停止…")
			return ok
		})
		h.settle()
		writePNG(filepath.Join(dir, "stop-all-"+c.name+"-stopping.png"), stopAllPanelCrop(t, h))
		closeGate()
		h.until("stopped", func() bool { return h.hasText("已停止 1 个 Agent。") })
	}
}

func stopAllPanelCrop(t *testing.T, h *harness) image.Image {
	t.Helper()
	img := h.tt.Image()
	panel, ok := h.tt.AccessByRole(ui.RoleGroup, "Workstream 面板")
	if !ok {
		t.Fatalf("no Workstream panel in %+v", h.tt.AccessAll())
	}
	scale := float32(img.Bounds().Dx()) / refW
	b := panel.Bounds
	hDIP := min(b.H, float32(230))
	x0 := int(b.X * scale)
	y0 := int(b.Y * scale)
	x1 := int((b.X + b.W) * scale)
	y1 := int((b.Y + hDIP) * scale)
	x0, y0 = max(0, x0), max(0, y0)
	x1, y1 = min(img.Bounds().Dx(), x1), min(img.Bounds().Dy(), y1)
	out := image.NewRGBA(image.Rect(0, 0, x1-x0, y1-y0))
	draw.Draw(out, out.Bounds(), img, image.Point{X: x0, Y: y0}, draw.Src)
	return out
}

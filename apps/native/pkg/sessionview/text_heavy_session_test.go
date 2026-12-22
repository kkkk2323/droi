package sessionview

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

const (
	textHeavySessionID    = "text-heavy-0000-4000-8000-000000000001"
	textHeavyLatestMarker = "Synthetic text-heavy latest reply marker"
	textHeavySamples      = 5
	textHeavyToolCalls    = 499
)

var textHeavySizes = []int{2 * 1024, 20 * 1024, 200 * 1024}

type textHeavyFixture struct {
	id            string
	retained      []protocol.FactoryDroidMessage
	rawBytes      int64
	stringResults int
	arrayResults  int
	markerResults int
}

// textHeavyBlob builds synthetic tool output with non-ASCII text and many
// JSON escapes: newlines, quotes and backslashes on every line.
func textHeavyBlob(seed, n int) string {
	var b strings.Builder
	b.Grow(n + 128)
	for i := 0; b.Len() < n; i++ {
		fmt.Fprintf(&b, "line %d-%d: \"value\" path=c:\\tmp\\out\\%d.txt note=é中日本語 tab=\t\n", seed, i, i%17)
	}
	return b.String()
}

func textHeavySplit(s string, parts int) []string {
	out := make([]string, 0, parts)
	for i := 1; i < parts; i++ {
		pos := len(s) * i / parts
		for pos < len(s) && s[pos]&0xc0 == 0x80 {
			pos++
		}
		if pos > 0 && pos < len(s) {
			out = append(out, s[:pos])
			s = s[pos:]
		}
	}
	return append(out, s)
}

func textHeavyTextBlock(s string) map[string]any {
	return map[string]any{"type": "text", "text": s}
}

func textHeavyBuild() (*textHeavyFixture, error) {
	fx := &textHeavyFixture{id: textHeavySessionID}
	base := float64(1767225600000)
	parent := ""
	ts := base
	add := func(role string, blocks ...map[string]any) error {
		content := make([]protocol.ContentBlock, 0, len(blocks))
		for _, b := range blocks {
			raw, err := json.Marshal(b)
			if err != nil {
				return err
			}
			fx.rawBytes += int64(len(raw))
			content = append(content, protocol.ContentBlock{Type: b["type"].(string), Raw: raw})
		}
		id := fmt.Sprintf("th-m-%04d", len(fx.retained)+1)
		fx.retained = append(fx.retained, protocol.FactoryDroidMessage{
			ID: id, ParentID: parent, Role: protocol.MessageRole(role), Visibility: protocol.MessageVisibilityBoth,
			Content: content, CreatedAt: ts, UpdatedAt: ts,
		})
		parent = id
		ts += 1000
		return nil
	}
	if err := add("user", textHeavyTextBlock("Synthetic text-heavy request")); err != nil {
		return nil, err
	}
	for i := 0; i < textHeavyToolCalls; i++ {
		callID := fmt.Sprintf("th-call-%03d", i)
		if err := add("assistant", map[string]any{
			"type": "tool_use", "id": callID, "name": "Read",
			"input": map[string]any{"file_path": fmt.Sprintf("/tmp/synthetic/text/%03d.txt", i)},
		}); err != nil {
			return nil, err
		}
		size := textHeavySizes[i%len(textHeavySizes)]
		text := textHeavyBlob(i, size)
		var content any
		if i == 0 || i == 125 || i == 250 || i == 375 {
			fx.markerResults++
			env := fmt.Sprintf(`{"toolCallId":"run-%d","status":"completed"}`, i)
			if i%2 == 0 {
				content = env
				fx.stringResults++
			} else {
				content = []any{textHeavyTextBlock(text), textHeavyTextBlock(env)}
				fx.arrayResults++
			}
		} else if i%2 == 0 {
			content = text
			fx.stringResults++
		} else {
			parts := 2
			if i%4 == 3 {
				parts = 3
			}
			var blocks []any
			for _, p := range textHeavySplit(text, parts) {
				blocks = append(blocks, textHeavyTextBlock(p))
			}
			content = blocks
			fx.arrayResults++
		}
		if err := add("tool", map[string]any{"type": "tool_result", "toolUseId": callID, "content": content}); err != nil {
			return nil, err
		}
	}
	reply := textHeavyLatestMarker + "\n" + strings.Repeat("Synthetic summary line\n", 13)
	if err := add("assistant", textHeavyTextBlock(reply)); err != nil {
		return nil, err
	}
	return fx, nil
}

type textHeavySample struct {
	LoadMs      float64
	LoadAllocMb float64
}

func textHeavyMeasure(tb testing.TB, fx *textHeavyFixture, k *kit.Kit) textHeavySample {
	tb.Helper()
	ctl := controller.New(controller.Config{})
	store := ctl.Store()
	store.LoadSession(fx.id, fx.retained, session.LoadOptions{WorkingState: protocol.DroidWorkingStateIdle})

	runtime.GC()
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	start := time.Now()
	v := New(fx.id, Env{
		Controller: ctl,
		Ctx:        context.Background(),
		Kit:        func() *kit.Kit { return k },
	})
	tt := ui.NewTesterWith(func() {
		k.BindTheme()
		v.Build(nil)
	}, imgHeavyWindowW, imgHeavyWindowH, ui.TesterOptions{Now: imgHeavyNowFixed()})
	deadline := time.Now().Add(30 * time.Second)
	for !tt.HasText(textHeavyLatestMarker) {
		if time.Now().After(deadline) {
			tb.Fatalf("text-heavy load: latest marker not visible; texts=%q", tt.Texts())
		}
		time.Sleep(time.Millisecond)
		tt.Frame()
	}
	loadEnd := time.Now()
	runtime.ReadMemStats(&m1)
	sample := textHeavySample{
		LoadMs:      float64(loadEnd.Sub(start)) / float64(time.Millisecond),
		LoadAllocMb: float64(m1.TotalAlloc-m0.TotalAlloc) / 1e6,
	}
	tt.Close()
	v.Release()
	ctl.Close()
	return sample
}

func TestTextHeavySessionBenchmark(t *testing.T) {
	if os.Getenv("DROI_TEXT_HEAVY_BENCH") == "" {
		t.Skip("set DROI_TEXT_HEAVY_BENCH=1 to run the text-heavy Session benchmark")
	}
	ui.TakeTurn(t)
	theme.RegisterFonts()

	fx, err := textHeavyBuild()
	if err != nil {
		t.Fatal(err)
	}
	if len(fx.retained) != 1000 {
		t.Fatalf("text-heavy fixture: messages=%d, want 1000", len(fx.retained))
	}
	t.Logf("fixture text-heavy: messages=%d raw_mb=%.2f string_results=%d array_results=%d marker_results=%d sizes=%v",
		len(fx.retained), float64(fx.rawBytes)/1e6, fx.stringResults, fx.arrayResults, fx.markerResults, textHeavySizes)

	k := imgHeavyKit()
	imgHeavyWaitIdle(runtime.NumGoroutine())
	_ = textHeavyMeasure(t, fx, k)
	imgHeavyWaitIdle(runtime.NumGoroutine())
	baseG := runtime.NumGoroutine()

	samples := make([]textHeavySample, 0, textHeavySamples)
	for i := 0; i < textHeavySamples; i++ {
		imgHeavyWaitIdle(baseG)
		s := textHeavyMeasure(t, fx, k)
		imgHeavyWaitIdle(baseG)
		samples = append(samples, s)
		t.Logf("text-heavy sample %d: load_ms=%.1f load_alloc_mb=%.3f", i, s.LoadMs, s.LoadAllocMb)
	}
	ms := make([]float64, len(samples))
	mb := make([]float64, len(samples))
	for i, s := range samples {
		ms[i] = s.LoadMs
		mb[i] = s.LoadAllocMb
	}
	medMs, noiseMs := imgHeavyMedianNoise(ms)
	medMb, noiseMb := imgHeavyMedianNoise(mb)
	t.Logf("METRIC text-heavy load_ms median=%.3f noise=%.3f samples=%v", medMs, noiseMs, ms)
	t.Logf("METRIC text-heavy load_alloc_mb median=%.3f noise=%.3f samples=%v", medMb, noiseMb, mb)
}

package sessionview

import (
	"image"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
)

type inkBox struct {
	minX, minY, maxX, maxY int
	count                  int
}

func (b inkBox) centerX() float64 { return (float64(b.minX) + float64(b.maxX)) / 2 }
func (b inkBox) centerY() float64 { return (float64(b.minY) + float64(b.maxY)) / 2 }

// TestThinkingMarkAlignment measures the rendered 3×3 mark, the header word
// and the timeline dot. The mark's center must align with the text's glyph
// center vertically and with the 16px timeline dot horizontally within 1px.
func TestThinkingMarkAlignment(t *testing.T) {
	msgs := []fakedaemon.Message{
		{Role: "user", Text: "Run the tests"},
		{Role: "assistant", Content: []map[string]any{
			thinkingToolUse("r1", "Read", map[string]any{"file_path": "apps/a.go"}),
		}},
		thinkingToolResult("r1", "package a"),
	}
	for _, c := range []struct {
		name     string
		lang     string
		word     string
		steps    string
		stepWord string
		scale    float32
	}{
		{"en-2x", "", "Thinking", "Steps", "Read 1 file", 2},
		{"en-1x", "", "Thinking", "Steps", "Read 1 file", 1},
		{"zh-2x", string(l10n.Chinese), "思考中", "步骤", "读取 1 个文件", 2},
		{"zh-1x", string(l10n.Chinese), "思考中", "步骤", "读取 1 个文件", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			l10n.Set(c.lang, "")
			t.Cleanup(func() { l10n.Set("", "") })
			h := newHarness(t, thinkingScenario(msgs...))
			h.tt.SetScale(c.scale)
			h.markWorking(protocol.DroidWorkingStateThinking)
			h.until("the running Thinking State", func() bool { return h.hasText(c.steps) })
			h.tt.MoveTo(ui.Point{X: 899, Y: 639})
			h.frame()
			h.frame()

			img := h.tt.Image()
			bg := img.RGBAAt(2, 2)
			bgR, bgG, bgB := int(bg.R), int(bg.G), int(bg.B)
			var g *activityGroup
			for i := range h.v.rowCache.rows {
				r := &h.v.rowCache.rows[i]
				if r.kind == rowActivitySummary && r.activity != nil {
					g = r.activity
				}
			}
			if g == nil {
				t.Fatal("no Thinking State")
			}
			trigger, ok := h.tt.Find(h.v.activityAccessibleLabel(g, h.clock))
			if !ok {
				t.Fatalf("no trigger in %q", h.tt.Texts())
			}
			word, ok := h.tt.Find(c.word)
			if !ok {
				t.Fatalf("no word %q in %q", c.word, h.tt.Texts())
			}
			step, ok := h.tt.Find(c.stepWord)
			if !ok {
				t.Fatalf("no step %q in %q", c.stepWord, h.tt.Texts())
			}
			scan := func(x0, y0, x1, y1 float32) inkBox {
				area := image.Rect(int(x0*c.scale), int(y0*c.scale), int(x1*c.scale)+1, int(y1*c.scale)+1).Intersect(img.Bounds())
				b := inkBox{minX: area.Max.X, minY: area.Max.Y, maxX: area.Min.X, maxY: area.Min.Y}
				for y := area.Min.Y; y < area.Max.Y; y++ {
					for x := area.Min.X; x < area.Max.X; x++ {
						p := img.RGBAAt(x, y)
						d := absInt(int(p.R)-bgR) + absInt(int(p.G)-bgG) + absInt(int(p.B)-bgB)
						if d > 20 {
							b.count++
							if x < b.minX {
								b.minX = x
							}
							if y < b.minY {
								b.minY = y
							}
							if x > b.maxX {
								b.maxX = x
							}
							if y > b.maxY {
								b.maxY = y
							}
						}
					}
				}
				return b
			}
			mark := scan(trigger.X+8, trigger.Y, word.X-2, trigger.Y+trigger.H)
			glyph := scan(word.X, trigger.Y, word.X+word.W, trigger.Y+trigger.H)
			dot := scan(trigger.X+8, step.Y, trigger.X+8+16, step.Y+step.H)
			if mark.count == 0 || glyph.count == 0 || dot.count == 0 {
				t.Fatalf("missing ink: mark=%d glyph=%d dot=%d", mark.count, glyph.count, dot.count)
			}
			sc := float64(c.scale)
			dY := (mark.centerY() - glyph.centerY()) / sc
			dX := (mark.centerX() - dot.centerX()) / sc
			t.Logf("%s: mark=(%.2f, %.2f) css, glyph=(%.2f, %.2f) css, dotX=%.2f css; mark-glyph Y=%.2fpx, mark-dot X=%.2fpx",
				c.name, mark.centerX()/sc, mark.centerY()/sc, glyph.centerX()/sc, glyph.centerY()/sc, dot.centerX()/sc, dY, dX)
			if abs(dY) > 1 {
				t.Errorf("mark center Y differs from %q glyph center by %.2fpx, want at most 1px", c.word, dY)
			}
			if abs(dX) > 1 {
				t.Errorf("mark center X differs from timeline dot center by %.2fpx, want at most 1px", dX)
			}
		})
	}
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

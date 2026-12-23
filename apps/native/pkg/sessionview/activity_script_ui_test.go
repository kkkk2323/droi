package sessionview

import (
	"context"
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

type substepUI struct {
	t        *testing.T
	v        *View
	k        *kit.Kit
	tt       *ui.Tester
	slot     *rowSlot
	slotData *ui.Signal[transcriptRow]
	now      *ui.Signal[time.Time]
	g        *activityGroup
	entries  []*transcript.Entry
}

func substepUIEntries(calls ...*transcript.ToolCall) []*transcript.Entry {
	return []*transcript.Entry{
		{ID: "u1", User: true, CreatedAt: 500, Blocks: []transcript.Block{{Kind: transcript.Text, ID: "u1:0", Text: "go"}}},
		{ID: "a1", CreatedAt: 1000, Blocks: []transcript.Block{{Kind: transcript.Tools, ID: "a1:1", Calls: calls}}},
	}
}

func newSubstepUI(t *testing.T, entries []*transcript.Entry, appearance kit.Appearance) *substepUI {
	t.Helper()
	return newSubstepUIWithMotion(t, entries, appearance, true)
}

func newSubstepUIWithMotion(t *testing.T, entries []*transcript.Entry, appearance kit.Appearance, reduceMotion bool) *substepUI {
	t.Helper()
	return newSubstepUIAtWidth(t, entries, appearance, 900, reduceMotion)
}

func newSubstepUIAtWidth(t *testing.T, entries []*transcript.Entry, appearance kit.Appearance, width float32, reduceMotion bool) *substepUI {
	t.Helper()
	if appearance.Theme == "" {
		appearance.Theme = theme.Light
	}
	if appearance.Zoom == 0 {
		appearance.Zoom = 1
	}
	if appearance.Density == "" {
		appearance.Density = theme.DensityComfortable
	}
	ui.TakeTurn(t)
	theme.RegisterFonts()
	k := kit.NewAppearance(appearance)
	nowTime := time.UnixMilli(10000)
	v := New("substeps-test", Env{
		Ctx: context.Background(),
		Kit: func() *kit.Kit { return k },
		Now: func() time.Time { return nowTime },
	})
	rows := v.cachedRows(entries, "", false)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 {
		t.Fatalf("groups = %d, want 1", len(groups))
	}
	g := groups[0]
	row := transcriptRow{kind: rowActivitySummary, key: g.key, activity: g}
	slotData := ui.NewSignalFunc(row, sameTranscriptRow)
	slot := &rowSlot{kind: rowActivitySummary, key: g.key, data: slotData}
	now := ui.NewSignal(time.UnixMilli(10000))
	start := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	tt := ui.NewTesterWith(func() {
		k.BindTheme()
		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Background(k.T.Background),
		).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.PaddingY(k.Px(16))).Children(func() {
				Column(k).Children(func() {
					v.thinkingTimeline(slot, now)
				})
			})
		})
	}, width, 1000, ui.TesterOptions{Now: start, ReduceMotion: reduceMotion})
	t.Cleanup(func() { assertCleanReactive(t, tt) })
	tt.Frame()
	return &substepUI{t: t, v: v, k: k, tt: tt, slot: slot, slotData: slotData, now: now, g: g, entries: entries}
}

func (h *substepUI) disclosure(name string) (ui.AccessInfo, bool) {
	for _, a := range h.tt.AccessAll() {
		if a.Role == ui.RoleDisclosure && a.Name == name {
			return a, true
		}
	}
	return ui.AccessInfo{}, false
}

func (h *substepUI) disclosures() []ui.AccessInfo {
	var out []ui.AccessInfo
	for _, a := range h.tt.AccessAll() {
		if a.Role == ui.RoleDisclosure {
			out = append(out, a)
		}
	}
	return out
}

func (h *substepUI) clickDisclosure(name string) {
	h.t.Helper()
	a, ok := h.disclosure(name)
	if !ok {
		h.t.Fatalf("no disclosure %q; texts=%q", name, h.tt.Texts())
	}
	h.tt.ClickAt(a.Bounds.Center())
	h.tt.Frame()
}

func (h *substepUI) hasText(text string) bool {
	for _, got := range h.tt.Texts() {
		if got == text {
			return true
		}
	}
	return false
}

func TestScriptSubstepsUIRenderExitAndDedupe(t *testing.T) {
	withLanguage(t, "en", "en-US")
	c1 := substepShotCall("c1", "Execute", map[string]any{"summary": "Run jsonrender unit tests", "command": "go test ./apps/native/pkg/jsonrender/..."}, "ok\n\n[Process exited with code 0]", false, 1000, 1890)
	c2 := substepShotCall("c2", "Execute", map[string]any{"summary": "go test ./apps/native/pkg/kit/...", "command": "go test ./apps/native/pkg/kit/..."}, "ok\n\n[Process exited with code 0]", false, 2000, 2520)
	c3 := substepShotCall("c3", "Execute", map[string]any{"command": "gofmt -l apps/native"}, "\n[Process exited with code 0]", false, 2600, 2710)
	c4 := substepShotCall("c4", "Execute", map[string]any{"summary": "Run vet on windows", "command": "GOOS=windows go vet ./apps/native/..."}, "vet failed\n\n[Process exited with code 1]", true, 2800, 2951)
	script := substepShotScript("s1", 1000, 2951, c1, c2, c3, c4)
	h := newSubstepUI(t, substepUIEntries(script), kit.Appearance{})

	parent, ok := h.disclosure("Ran 4 commands")
	if !ok || parent.Expanded {
		t.Fatalf("parent disclosure = %+v, ok=%v", parent, ok)
	}
	for _, name := range []string{
		"Run jsonrender unit tests go test ./apps/native/pkg/jsonrender/...",
		"go test ./apps/native/pkg/kit/...",
		"gofmt -l apps/native",
		"Run vet on windows GOOS=windows go vet ./apps/native/...",
	} {
		if _, ok := h.disclosure(name); !ok {
			t.Errorf("missing child disclosure %q; disclosures=%+v", name, h.disclosures())
		}
	}
	if !h.hasText("exit 1") || !h.hasText("890 ms") || !h.hasText("151 ms") {
		t.Fatalf("missing exit or duration texts: %q", h.tt.Texts())
	}
	if h.hasText("Run vet on windows Run vet on windows") {
		t.Fatal("duplicated child summary")
	}
}

func TestScriptSubstepsUIFoldHighSignalAndChinese(t *testing.T) {
	withLanguage(t, "zh-Hans", "zh-CN")
	c1 := substepShotCall("c1", "Execute", map[string]any{"summary": "Run theme tests", "command": "go test ./apps/native/pkg/theme/..."}, "ok", false, 1000, 1640)
	c2 := substepShotCall("c2", "Execute", map[string]any{"summary": "Run kit tests", "command": "go test ./apps/native/pkg/kit/..."}, "ok", false, 1640, 2160)
	c3 := substepShotCall("c3", "Execute", map[string]any{"summary": "Check Go formatting", "command": "gofmt -l apps/native"}, "ok", false, 2160, 2340)
	c4 := substepShotCall("c4", "Execute", map[string]any{"summary": "Run vet on windows", "command": "GOOS=windows go vet ./apps/native/..."}, "vet failed\n\n[Process exited with code 2]", true, 2340, 2491)
	c5 := substepShotCall("c5", "Execute", map[string]any{"summary": "Run sessionview tests", "command": "go test ./apps/native/pkg/sessionview/..."}, "ok", false, 2491, 2961)
	c6 := substepShotCall("c6", "Execute", map[string]any{"summary": "Run vet", "command": "go vet ./apps/native/..."}, "ok", false, 2961, 3451)
	c7 := &transcript.ToolCall{
		Use:       protocol.ToolUse{ID: "c7", Name: "Execute"},
		Input:     map[string]any{"summary": "Run smoke tests", "command": "go test ./apps/native -run TestSmoke"},
		StartedAt: 9000,
	}
	script := substepShotScript("s1", 1000, 9000, c1, c2, c3, c4, c5, c6, c7)
	h := newSubstepUI(t, substepUIEntries(script), kit.Appearance{})

	if !h.hasText("运行 6 条命令") {
		t.Fatalf("missing semantic parent label; texts=%q", h.tt.Texts())
	}
	if _, ok := h.disclosure("Run vet on windows GOOS=windows go vet ./apps/native/..."); !ok {
		t.Fatal("failed child row not shown")
	}
	if _, ok := h.disclosure("Run smoke tests go test ./apps/native -run TestSmoke"); !ok {
		t.Fatal("running child row after the fold not shown")
	}
	if _, ok := h.disclosure("Run sessionview tests go test ./apps/native/pkg/sessionview/..."); ok {
		t.Fatal("hidden child row mounted before expanding")
	}
	if !h.hasText("exit 2") || !h.hasText("+2 条命令") {
		t.Fatalf("missing exit pill or fold button: %q", h.tt.Texts())
	}
	if err := h.tt.Click("+2 条命令"); err != nil {
		t.Fatalf("click fold button: %v", err)
	}
	h.tt.Frame()
	if _, ok := h.disclosure("Run sessionview tests go test ./apps/native/pkg/sessionview/..."); !ok {
		t.Fatal("folded child row did not appear after expanding")
	}
	if !h.hasText("收起") {
		t.Fatalf("missing collapse label after expanding: %q", h.tt.Texts())
	}
	if err := h.tt.Click("收起"); err != nil {
		t.Fatalf("click collapse button: %v", err)
	}
	h.tt.Frame()
	if _, ok := h.disclosure("Run sessionview tests go test ./apps/native/pkg/sessionview/..."); ok {
		t.Fatal("folded child row still mounted after collapsing")
	}
	if strings.Contains(strings.Join(h.tt.Texts(), "|"), "Script ·") {
		t.Fatal("old Script · label leaked")
	}
}

func TestScriptSubstepsUIInlineExpandIndependentAndKeyboard(t *testing.T) {
	withLanguage(t, "en", "en-US")
	c1 := substepShotCall("c1", "Execute", map[string]any{"summary": "Run tests", "command": "go test ./..."}, "PASS\n\n[Process exited with code 0]", false, 1000, 1890)
	c2 := substepShotCall("c2", "Execute", map[string]any{"summary": "Check formatting", "command": "gofmt -l ."}, "ok", false, 1900, 2000)
	script := substepShotScript("s1", 1000, 2000, c1, c2)
	h := newSubstepUI(t, substepUIEntries(script), kit.Appearance{})
	stepID := h.g.steps[0].id
	child := "Run tests go test ./..."
	parent := "Ran 2 commands"
	if a, ok := h.disclosure(child); !ok || a.Expanded {
		t.Fatalf("child initial = %+v, ok=%v", a, ok)
	}
	h.clickDisclosure(child)
	if a, ok := h.disclosure(child); !ok || !a.Expanded {
		t.Fatalf("child after click = %+v, ok=%v", a, ok)
	}
	if !h.hasText("$ go test ./...") || !h.hasText("PASS") {
		t.Fatalf("child detail missing after click: %q", h.tt.Texts())
	}
	if a, ok := h.disclosure(parent); !ok || a.Expanded {
		t.Fatalf("parent expanded after child click: %+v, ok=%v", a, ok)
	}
	if sig := h.v.stepOpen[stepID]; sig != nil && sig.Peek() {
		t.Fatal("parent step open signal changed by child click")
	}
	h.clickDisclosure(child)
	if a, ok := h.disclosure(child); !ok || a.Expanded {
		t.Fatalf("child after second click = %+v, ok=%v", a, ok)
	}
	if h.hasText("PASS") {
		t.Fatal("child detail still visible after collapse")
	}
	if err := h.tt.Focus(child); err != nil {
		t.Fatalf("focus child: %v", err)
	}
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if a, ok := h.disclosure(child); !ok || !a.Expanded {
		t.Fatalf("child after Enter = %+v, ok=%v", a, ok)
	}
	if !h.hasText("PASS") {
		t.Fatal("Enter did not open child detail")
	}
	h.tt.Key(0, ui.KeySpace)
	h.tt.Frame()
	if a, ok := h.disclosure(child); !ok || a.Expanded {
		t.Fatalf("child after Space = %+v, ok=%v", a, ok)
	}
}

func TestScriptSubstepsUIStreamingKeepsExpandedState(t *testing.T) {
	withLanguage(t, "en", "en-US")
	c1 := substepShotCall("c1", "Execute", map[string]any{"summary": "Run tests", "command": "go test ./..."}, "first output\n\n[Process exited with code 0]", false, 1000, 1890)
	script := substepShotScript("s1", 1000, 1890, c1)
	h := newSubstepUI(t, substepUIEntries(script), kit.Appearance{})
	child := "Run tests go test ./..."
	h.clickDisclosure(child)
	if !h.hasText("first output") {
		t.Fatal("child output missing before stream update")
	}

	c2 := substepShotCall("c2", "Execute", map[string]any{"summary": "Check formatting", "command": "gofmt -l ."}, "ok", false, 2000, 2100)
	script2 := substepShotScript("s1", 1000, 2100, c1, c2)
	entries2 := substepUIEntries(script2)
	rows := h.v.cachedRows(entries2, "", false)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 {
		t.Fatalf("groups after stream = %d, want 1", len(groups))
	}
	g2 := groups[0]
	h.slotData.Set(transcriptRow{kind: rowActivitySummary, key: g2.key, activity: g2})
	h.tt.Frame()
	if !h.hasText("first output") {
		t.Fatalf("expanded child lost after stream update: %q", h.tt.Texts())
	}
	if a, ok := h.disclosure(child); !ok || !a.Expanded {
		t.Fatalf("child expanded state lost: %+v, ok=%v", a, ok)
	}
	if _, ok := h.disclosure("Check formatting gofmt -l ."); !ok {
		t.Fatalf("streamed child row missing: %+v", h.disclosures())
	}
}

func TestScriptSubstepsUIHoverSourceHintAndParentOpen(t *testing.T) {
	withLanguage(t, "en", "en-US")
	c1 := substepShotCall("c1", "Execute", map[string]any{"summary": "Run tests", "command": "go test ./..."}, "ok", false, 1000, 1890)
	script := substepShotScript("s1", 1000, 1890, c1)
	h := newSubstepUI(t, substepUIEntries(script), kit.Appearance{})
	parent, ok := h.disclosure("Ran 1 command")
	if !ok {
		t.Fatalf("no parent disclosure: %+v", h.disclosures())
	}
	region := image.Rect(
		int(parent.Bounds.X+parent.Bounds.W-120),
		int(parent.Bounds.Y),
		int(parent.Bounds.X+parent.Bounds.W-40),
		int(parent.Bounds.Y+parent.Bounds.H),
	)
	diff := func(a, b image.Image) int {
		count := 0
		for y := region.Min.Y; y < region.Max.Y; y++ {
			for x := region.Min.X; x < region.Max.X; x++ {
				if a.At(x, y) != b.At(x, y) {
					count++
				}
			}
		}
		return count
	}
	before := h.tt.Image()
	if err := h.tt.Hover("Ran 1 command"); err != nil {
		t.Fatalf("hover parent: %v", err)
	}
	hovered := h.tt.Image()
	if diff(before, hovered) == 0 {
		t.Fatal("hovering the Script parent did not reveal the code hint")
	}
	h.tt.MoveTo(ui.Point{X: 0, Y: 0})
	left := h.tt.Image()
	if diff(before, left) != 0 {
		t.Fatal("code hint stayed visible after the pointer left")
	}
	if err := h.tt.Focus("Ran 1 command"); err != nil {
		t.Fatalf("focus parent: %v", err)
	}
	focused := h.tt.Image()
	if diff(before, focused) == 0 {
		t.Fatal("focusing the Script parent did not reveal the code hint")
	}
	h.clickDisclosure("Ran 1 command")
	if a, ok := h.disclosure("Ran 1 command"); !ok || !a.Expanded {
		t.Fatalf("parent after click = %+v, ok=%v", a, ok)
	}
	if !h.hasText("SOURCE") {
		t.Fatalf("parent panel did not show Source: %q", h.tt.Texts())
	}
}

func TestScriptSubstepsUIFailedNonCommandRow(t *testing.T) {
	withLanguage(t, "en", "en-US")
	read := scriptResultCall("r1", "Read", map[string]any{"file_path": "apps/a.go"}, "permission denied\nmore detail", true)
	read.StartedAt, read.EndedAt = 1000, 1050
	script := substepShotScript("s1", 1000, 1050, read)
	h := newSubstepUI(t, substepUIEntries(script), kit.Appearance{})
	if _, ok := h.disclosure("Reading a.go permission denied"); !ok {
		t.Fatalf("failed non-command row missing: %+v", h.disclosures())
	}
	if h.hasText("exit 1") {
		t.Fatalf("non-command row rendered a command exit pill: %q", h.tt.Texts())
	}
	if !h.hasText("a.go") {
		t.Fatalf("file chip missing beside failed row: %q", h.tt.Texts())
	}
}

func TestScriptSubstepsUIRunningDotPulses(t *testing.T) {
	withLanguage(t, "en", "en-US")
	running := &transcript.ToolCall{
		Use:       protocol.ToolUse{ID: "c1", Name: "Execute"},
		Input:     map[string]any{"summary": "Run tests", "command": "go test ./..."},
		StartedAt: 9000,
	}
	script := substepShotScript("s1", 9000, 9000, running)
	h := newSubstepUIWithMotion(t, substepUIEntries(script), kit.Appearance{}, false)
	before := h.tt.Image()
	h.tt.Advance(350 * time.Millisecond)
	after := h.tt.Image()
	same := true
	for y := before.Bounds().Min.Y; y < before.Bounds().Max.Y && same; y++ {
		for x := before.Bounds().Min.X; x < before.Bounds().Max.X; x++ {
			if before.At(x, y) != after.At(x, y) {
				same = false
				break
			}
		}
	}
	if same {
		t.Fatal("running child dot did not pulse across frames")
	}
	if !h.hasText("1s") {
		t.Fatalf("running child duration missing: %q", h.tt.Texts())
	}
}

func TestScriptSubstepsUIThemesAndDensities(t *testing.T) {
	for _, c := range []struct {
		name       string
		appearance kit.Appearance
	}{
		{"light comfortable", kit.Appearance{Theme: theme.Light, Density: theme.DensityComfortable, Zoom: 1}},
		{"dark comfortable", kit.Appearance{Theme: theme.Dark, Density: theme.DensityComfortable, Zoom: 1}},
		{"light compact", kit.Appearance{Theme: theme.Light, Density: theme.DensityCompact, Zoom: 1}},
		{"dark compact", kit.Appearance{Theme: theme.Dark, Density: theme.DensityCompact, Zoom: 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			withLanguage(t, "en", "en-US")
			c1 := substepShotCall("c1", "Execute", map[string]any{"summary": "Run tests", "command": "go test ./..."}, "ok\n\n[Process exited with code 0]", false, 1000, 1890)
			c2 := substepShotCall("c2", "Execute", map[string]any{"summary": "Run vet", "command": "go vet ./..."}, "boom\n\n[Process exited with code 1]", true, 1900, 2051)
			script := substepShotScript("s1", 1000, 2051, c1, c2)
			h := newSubstepUI(t, substepUIEntries(script), c.appearance)
			if _, ok := h.disclosure("Ran 2 commands"); !ok {
				t.Fatalf("missing parent: %+v", h.disclosures())
			}
			if _, ok := h.disclosure("Run tests go test ./..."); !ok {
				t.Fatalf("missing child: %+v", h.disclosures())
			}
			if !h.hasText("exit 1") || !h.hasText("890 ms") || !h.hasText("151 ms") {
				t.Fatalf("missing exit or durations: %q", h.tt.Texts())
			}
		})
	}
}

func TestNestedFailureScriptStaysVisibleBeyondStepLimit(t *testing.T) {
	withLanguage(t, "en", "en-US")
	calls := make([]*transcript.ToolCall, 0, 51)
	for i := 0; i < 25; i++ {
		calls = append(calls,
			doneCall(fmt.Sprintf("r%d", i), "Read", map[string]any{"file_path": fmt.Sprintf("/repo/r%d.go", i)}, false),
			doneCall(fmt.Sprintf("g%d", i), "Grep", map[string]any{"pattern": fmt.Sprintf("p%d", i)}, false),
		)
	}
	bad := scriptResultCall("bad", "Execute", map[string]any{"summary": "Run vet", "command": "go vet ./..."}, "boom\n\n[Process exited with code 1]", true)
	script := substepShotScript("s1", 1000, 2000, bad)
	calls = append(calls, script)

	rows := newViewForRows().cachedRows(substepUIEntries(calls...), "", false)
	groups := activitySummaryRows(rows)
	if len(groups) != 1 {
		t.Fatalf("groups = %d, want 1", len(groups))
	}
	g := groups[0]
	if len(g.steps) != 51 {
		t.Fatalf("steps = %d, want 51", len(g.steps))
	}
	last := &g.steps[len(g.steps)-1]
	if last.kind != stepScript || last.status != stepDoneStatus || !last.hasNestedFailure {
		t.Fatalf("last step = kind %v status %v nestedFailure %v", last.kind, last.status, last.hasNestedFailure)
	}
	if !thinkingStepHighSignal(last) {
		t.Fatal("a Script with a nested failure is not high signal")
	}
	visible := visibleSteps(g.steps, thinkingStepsDefault)
	if len(visible) != 51 || visible[len(visible)-1] != 50 {
		t.Fatalf("visible steps = %v, want 51 steps including the failed Script", visible)
	}

	h := newSubstepUI(t, substepUIEntries(calls...), kit.Appearance{})
	if _, ok := h.disclosure("Ran 1 command"); !ok {
		t.Fatalf("failed Script parent not mounted: %+v", h.disclosures())
	}
	if _, ok := h.disclosure("Run vet go vet ./..."); !ok {
		t.Fatalf("failed Script substep not mounted: %+v", h.disclosures())
	}
	if h.hasText("Show 1 more step") {
		t.Fatal("the failed Script was folded behind Show more")
	}
}

func TestScriptSubstepsUIShowLessChevronPointsUp(t *testing.T) {
	withLanguage(t, "zh-Hans", "zh-CN")
	calls := make([]*transcript.ToolCall, 0, 6)
	for i := 0; i < 6; i++ {
		calls = append(calls, substepShotCall(
			fmt.Sprintf("c%d", i), "Execute",
			map[string]any{"summary": fmt.Sprintf("命令 %d", i), "command": "echo hi"},
			"ok\n\n[Process exited with code 0]", false, float64(1000+i*100), float64(1050+i*100),
		))
	}
	script := substepShotScript("s1", 1000, 2000, calls...)
	h := newSubstepUIAtWidth(t, substepUIEntries(script), kit.Appearance{}, 720, true)

	iconHalves := func(label string) (top, bottom int) {
		t.Helper()
		r, ok := h.tt.Find(label)
		if !ok {
			t.Fatalf("no %q: %q", label, h.tt.Texts())
		}
		img := h.tt.Image()
		bg := img.RGBAAt(0, 0)
		mid := r.Y + r.H/2
		for y := int(r.Y + 6); y < int(r.Y+18); y++ {
			for x := int(r.X + 6); x < int(r.X+18); x++ {
				if img.RGBAAt(x, y) != bg {
					if float32(y) < mid {
						top++
					} else {
						bottom++
					}
				}
			}
		}
		return top, bottom
	}

	moreTop, moreBottom := iconHalves("+3 条命令")
	if moreTop <= moreBottom {
		t.Fatalf("more chevron-down pixels top=%d bottom=%d, want pointing down", moreTop, moreBottom)
	}
	if err := h.tt.Click("+3 条命令"); err != nil {
		t.Fatalf("click more: %v", err)
	}
	h.tt.Frame()
	lessTop, lessBottom := iconHalves("收起")
	if lessBottom <= lessTop {
		t.Fatalf("Show less chevron pixels top=%d bottom=%d, want rotated up", lessTop, lessBottom)
	}
}

type substepLayoutBoxes struct {
	trigger  ui.Rect
	summary  ui.Rect
	command  ui.Rect
	pill     ui.Rect
	duration ui.Rect
}

func substepLayoutAt(t *testing.T, width float32, summary, command, result string, isErr bool) substepLayoutBoxes {
	t.Helper()
	call := substepShotCall("c1", "Execute", map[string]any{"summary": summary, "command": command}, result, isErr, 1000, 3000)
	script := substepShotScript("s1", 1000, 9000, call)
	h := newSubstepUIAtWidth(t, substepUIEntries(script), kit.Appearance{}, width, true)
	text := scriptSubstepTextOf(call)
	trigger, ok := h.disclosure(text.accessible)
	if !ok {
		t.Fatalf("width %.0f: no substep trigger %q; disclosures=%+v", width, text.accessible, h.disclosures())
	}
	box := substepLayoutBoxes{trigger: trigger.Bounds}
	if summary != "" {
		r, ok := h.tt.Find(summary)
		if !ok {
			t.Fatalf("width %.0f: no summary %q: %q", width, summary, h.tt.Texts())
		}
		box.summary = r
	}
	if command != "" {
		r, ok := h.tt.Find(command)
		if !ok {
			t.Fatalf("width %.0f: no command %q: %q", width, command, h.tt.Texts())
		}
		box.command = r
	}
	if r, ok := h.tt.Find("exit 1"); ok {
		box.pill = r
	}
	if r, ok := h.tt.Find("2 秒"); ok {
		box.duration = r
	}
	return box
}

func TestScriptSubstepsUISummaryKeepsWidthBesideLongCommand(t *testing.T) {
	withLanguage(t, "zh-Hans", "zh-CN")
	longCmd := `ssh win.myhome "powershell -NoProfile -Command \"Get-Content C:\\Users\\clive\\work\\logs\\droi.log -Tail 80\"" && echo done && echo more and more text here to make this command very long`
	shortSummary := "确认远程主机连通性"
	mediumSummary := "检查 Windows 构建状态"
	longSummary := strings.Repeat("长", 45)
	failed := "bad\n\n[Process exited with code 1]"

	for _, width := range []float32{480, 720} {
		t.Run(fmt.Sprintf("%.0f DIP", width), func(t *testing.T) {
			base := substepLayoutAt(t, width, shortSummary, longCmd, failed, true)
			if base.pill.W == 0 || base.duration.W == 0 {
				t.Fatalf("right metadata missing: pill=%+v duration=%+v", base.pill, base.duration)
			}
			innerWidth := base.trigger.W - 16
			cap := innerWidth * 0.65
			rightEdge := base.trigger.X + base.trigger.W
			t.Logf("width %.0f: trigger=%.2f inner=%.2f cap=%.2f short summary=%.2f command=%.2f pill.X=%.2f duration.X=%.2f", width, base.trigger.W, innerWidth, cap, base.summary.W, base.command.W, base.pill.X, base.duration.X)
			if base.pill.X+base.pill.W > rightEdge+0.5 || base.duration.X+base.duration.W > rightEdge+0.5 {
				t.Fatalf("right metadata overflows row: pill=%+v duration=%+v rightEdge=%.2f", base.pill, base.duration, rightEdge)
			}

			// Short and medium summaries stay whole while the long command
			// gives up the remaining width.
			for _, c := range []struct {
				name, summary string
			}{
				{"short", shortSummary},
				{"medium", mediumSummary},
			} {
				got := substepLayoutAt(t, width, c.summary, longCmd, failed, true)
				ref := substepLayoutAt(t, width, c.summary, "", failed, true)
				t.Logf("width %.0f: %s summary=%.2f intrinsic=%.2f command=%.2f", width, c.name, got.summary.W, ref.summary.W, got.command.W)
				if absF32(got.summary.W-ref.summary.W) > 0.5 {
					t.Errorf("%s summary width %.2f, intrinsic %.2f (squeezed)", c.name, got.summary.W, ref.summary.W)
				}
				if got.summary.X+got.summary.W > got.command.X+0.5 {
					t.Errorf("%s summary overlaps command: summary=%+v command=%+v", c.name, got.summary, got.command)
				}
				if got.command.W <= 0 || got.command.X+got.command.W > got.pill.X+0.5 {
					t.Errorf("%s command box %+v, pill %+v", c.name, got.command, got.pill)
				}
				if absF32(got.pill.X-base.pill.X) > 0.5 || absF32(got.duration.X-base.duration.X) > 0.5 {
					t.Errorf("%s shifted right metadata: pill=%.2f duration=%.2f", c.name, got.pill.X, got.duration.X)
				}
			}

			lng := substepLayoutAt(t, width, longSummary, longCmd, failed, true)
			t.Logf("width %.0f: long summary=%.2f command=%.2f pill.X=%.2f duration.X=%.2f", width, lng.summary.W, lng.command.W, lng.pill.X, lng.duration.X)
			if lng.summary.W > cap+0.5 || lng.summary.W < cap-1.0 {
				t.Errorf("long summary width %.2f, want cap %.2f", lng.summary.W, cap)
			}
			if lng.summary.X+lng.summary.W > lng.command.X+0.5 || lng.command.X+lng.command.W > lng.pill.X+0.5 {
				t.Errorf("long summary row overlaps: summary=%+v command=%+v pill=%+v", lng.summary, lng.command, lng.pill)
			}
			if lng.pill.X+lng.pill.W > rightEdge+0.5 || lng.duration.X+lng.duration.W > rightEdge+0.5 {
				t.Errorf("long summary pushed right metadata: pill=%+v duration=%+v rightEdge=%.2f", lng.pill, lng.duration, rightEdge)
			}
			if absF32(lng.pill.X-base.pill.X) > 0.5 || absF32(lng.duration.X-base.duration.X) > 0.5 {
				t.Errorf("long summary shifted right metadata: pill=%.2f duration=%.2f", lng.pill.X, lng.duration.X)
			}

			// A single text.main without a command preview keeps the full
			// available width, not the 65% cap used beside a command.
			chars := 22
			if width > 600 {
				chars = 35
			}
			onlySummary := strings.Repeat("长", chars)
			only := substepLayoutAt(t, width, onlySummary, "", failed, true)
			wide := substepLayoutAt(t, 900, onlySummary, "", failed, true)
			t.Logf("width %.0f: main-only summary=%.2f (cap %.2f, wide %.2f)", width, only.summary.W, cap, wide.summary.W)
			if only.summary.W <= cap+4 {
				t.Errorf("main-only summary width %.2f capped by %.2f", only.summary.W, cap)
			}
			if absF32(only.summary.W-wide.summary.W) > 0.5 {
				t.Errorf("main-only summary width %.2f, want full %.2f", only.summary.W, wide.summary.W)
			}
			if only.summary.X+only.summary.W > only.pill.X+0.5 {
				t.Errorf("main-only summary overlaps pill: summary=%+v pill=%+v", only.summary, only.pill)
			}
		})
	}
}

func absF32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

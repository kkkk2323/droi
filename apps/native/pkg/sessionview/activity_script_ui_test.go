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
	}, 900, 1000, ui.TesterOptions{Now: start, ReduceMotion: reduceMotion})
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

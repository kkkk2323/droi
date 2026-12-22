package sessionview

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/mdblocks"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

const plotSample = "```plot title=\"API latency\" subtitle=\"p50 vs p95\" type=line unit=ms height=220\n" +
	"{\"x\":[\"Mon\",\"Tue\",\"Wed\",\"Thu\",\"Fri\",\"Sat\",\"Sun\"],\"series\":[{\"name\":\"p50\",\"values\":[42,38,45,40,36,33,31]},{\"name\":\"p95\",\"values\":[120,112,128,110,104,98,92]}]}\n" +
	"```"

const diffSample = "```diff file=apps/native/pkg/sessionview/markdown.go title=\"Reply rendering\"\n" +
	"diff --git a/apps/native/pkg/sessionview/markdown.go b/apps/native/pkg/sessionview/markdown.go\n" +
	"--- a/apps/native/pkg/sessionview/markdown.go\n" +
	"+++ b/apps/native/pkg/sessionview/markdown.go\n" +
	"@@ -528,12 +528,18 @@ func (v *View) replyRow(slot *rowSlot, style MarkdownStyle) {\n" +
	" \ttextFn := func() string {\n" +
	" \t\tr := slot.data.Get()\n" +
	"-\t\treturn r.e.Blocks[r.block].Text\n" +
	"+\t\tif r.e == nil || r.block < 0 {\n" +
	"+\t\t\treturn \"\"\n" +
	"+\t\t}\n" +
	"+\t\treturn r.e.Blocks[r.block].Text\n" +
	" \t}\n" +
	"-\tui.Show(jsonrender.HasRenderTag(textFn()), func() {\n" +
	"+\tui.Show(jsonrender.NeedsSplit(textFn()), func() {\n" +
	" \t\tv.replySegments(k, o, textFn)\n" +
	" \t}, func() {\n" +
	" \t\tmarkdownText(textFn, o)\n" +
	"@@ -640,7 +646,7 @@ func (v *View) reply(text string, style MarkdownStyle) {\n" +
	" \tk := v.kit()\n" +
	" \to := v.md.Options(k, style)\n" +
	"-\tif !jsonrender.HasRenderTag(text) {\n" +
	"+\tif !jsonrender.NeedsSplit(text) {\n" +
	" \t\tmarkdown.View(text, o)\n" +
	" \t\treturn\n" +
	" \t}\n" +
	"```"

const metricsSample = "```metrics title=\"Release health\"\n" +
	"[{\"label\":\"Requests\",\"value\":\"1.24M\",\"delta\":\"+12.4%\",\"trend\":\"up\",\"tone\":\"success\",\"note\":\"Last 24 hours\"}," +
	"{\"label\":\"P95 latency\",\"value\":\"142ms\",\"delta\":\"-32ms\",\"trend\":\"down\",\"tone\":\"success\",\"note\":\"Edge region\"}," +
	"{\"label\":\"Errors\",\"value\":\"0.18%\",\"delta\":\"+0.04%\",\"trend\":\"up\",\"tone\":\"warning\",\"note\":\"5xx responses\"}," +
	"{\"label\":\"Queue depth\",\"value\":\"38\",\"delta\":\"flat\",\"trend\":\"flat\",\"tone\":\"muted\",\"note\":\"Jobs waiting\"}]\n" +
	"```"

const tabsSample = ":::tabs\n" +
	":::tab[Summary]\n" +
	"### Release 1.107.4\n\n" +
	"| Check | Result |\n| --- | --- |\n| Unit tests | Passed |\n| View tests | Passed |\n| Release assets | 24 |\n\n" +
	"```metrics\n" +
	"[{\"label\":\"Assets\",\"value\":\"24\",\"delta\":\"+24\",\"trend\":\"up\",\"tone\":\"info\"},{\"label\":\"Open bugs\",\"value\":\"0\",\"delta\":\"none\",\"trend\":\"flat\",\"tone\":\"muted\"}]\n" +
	"```\n" +
	":::tab[Chart]\n" +
	plotSample + "\n\n" +
	"The p95 curve stays below 130 ms across the week.\n" +
	":::tab[Notes]\n" +
	"Ordinary Markdown still works inside a tab, with **bold**, `code` and lists:\n\n- First note\n- Second note\n" +
	":::\n"

func renderUIBlockMarkdown(t *testing.T, th theme.Name, src string, w, h float32) *ui.Tester {
	t.Helper()
	ui.TakeTurn(t)
	theme.RegisterFonts()
	k := kit.New(th, theme.FontChoice(""), theme.TextSize(""), 1)
	m := &Markdown{}
	o := m.Options(k, MarkdownStyle{Size: 13, Roomy: 15, Wide: true})
	v := &View{}
	tt := ui.NewTester(func() {
		k.BindTheme()
		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Padding(k.Px(20), k.Px(24)),
			s.Background(k.T.Background),
		).Children(func() {
			v.richReply(k, o, func() string { return src }, func() bool { return true }, func() bool { return false })
		})
	}, w, h)
	t.Cleanup(func() { assertCleanReactive(t, tt) })
	tt.Frame()
	return tt
}

func TestUIBlocksRenderAll(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	for _, th := range []theme.Name{theme.Light, theme.Dark} {
		tt := renderUIBlockMarkdown(t, th, strings.Join([]string{
			"# Native blocks",
			"",
			plotSample,
			"",
			diffSample,
			"",
			metricsSample,
			"",
			tabsSample,
		}, "\n"), 1000, 1500)
		for _, want := range []string{"API latency", "p50", "p95", "Reply rendering", "apps/native/pkg/sessionview/markdown.go", "Release health", "Requests", "P95 latency", "Summary", "Release 1.107.4", "Chart"} {
			if _, ok := tt.Find(want); !ok {
				t.Errorf("%s: missing %q; texts: %v", th, want, tt.Texts())
			}
		}
	}
}

func writePNG(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func TestUIBlocksScreenshots(t *testing.T) {
	out := os.Getenv("DROI_UI_BLOCKS_SHOTS")
	if out == "" {
		t.Skip("set DROI_UI_BLOCKS_SHOTS to write the UI block screenshots")
	}
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	shots := []struct {
		name string
		src  string
		w, h float32
	}{
		{"plot", plotSample, 900, 420},
		{"diff", diffSample, 980, 560},
		{"metrics", metricsSample, 900, 260},
		{"tabs-report", tabsSample, 980, 700},
	}
	for _, th := range []theme.Name{theme.Light, theme.Dark} {
		for _, sh := range shots {
			tt := renderUIBlockMarkdown(t, th, sh.src, sh.w, sh.h)
			tt.Resize(sh.w, sh.h)
			tt.Frame()
			tt.Frame()
			img := tt.Image()
			path := filepath.Join(out, "task67-"+sh.name+"-"+string(th)+".png")
			if err := writePNG(path, img); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func renderUIBlockReactive(t *testing.T, th theme.Name, src *ui.Signal[string], streaming *ui.Signal[bool], w, h float32) *ui.Tester {
	t.Helper()
	ui.TakeTurn(t)
	theme.RegisterFonts()
	k := kit.New(th, theme.FontChoice(""), theme.TextSize(""), 1)
	m := &Markdown{}
	o := m.Options(k, MarkdownStyle{Size: 13, Roomy: 15, Wide: true})
	v := &View{}
	tt := ui.NewTester(func() {
		k.BindTheme()
		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Padding(k.Px(20), k.Px(24)),
			s.Background(k.T.Background),
		).Children(func() {
			v.richReply(k, o, src.Get, func() bool { return !streaming.Get() }, streaming.Get)
		})
	}, w, h)
	t.Cleanup(func() { assertCleanReactive(t, tt) })
	tt.Frame()
	return tt
}

func countDifferentPixels(a, b *image.RGBA) int {
	ab, bb := a.Bounds(), b.Bounds()
	if ab.Dx() != bb.Dx() || ab.Dy() != bb.Dy() {
		return -1
	}
	n := 0
	for y := ab.Min.Y; y < ab.Max.Y; y++ {
		for x := ab.Min.X; x < ab.Max.X; x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				n++
			}
		}
	}
	return n
}

func TestPlotLegendTogglesSeries(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	src := ui.NewSignal(plotSample)
	streaming := ui.NewSignal(false)
	tt := renderUIBlockReactive(t, theme.Light, src, streaming, 900, 420)
	if !tt.Checked("Toggle p95") || !tt.Checked("Toggle p50") {
		t.Fatalf("legend starts unchecked: %v", tt.Texts())
	}
	before := tt.Image()
	if err := tt.Click("Toggle p95"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.Checked("Toggle p95") {
		t.Error("Toggle p95 still checked after click")
	}
	after := tt.Image()
	if d := countDifferentPixels(before, after); d <= 0 {
		t.Errorf("hiding p95 changed %d pixels", d)
	}
	if err := tt.Click("Toggle p95"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Checked("Toggle p95") {
		t.Error("Toggle p95 not checked after second click")
	}
}

func TestPlotStreamsFromPlaceholder(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	src := ui.NewSignal("```plot title=Live\n")
	streaming := ui.NewSignal(true)
	tt := renderUIBlockReactive(t, theme.Light, src, streaming, 900, 420)
	tt.Advance(time.Second)
	tt.Frame()
	if !tt.HasText("Waiting for data…") {
		t.Fatalf("placeholder missing: %v", tt.Texts())
	}
	src.Set("```plot title=Live\n[{\"x\":\"Mon\",\"v\":12},")
	tt.Advance(time.Second)
	tt.Frame()
	if !tt.HasText("Toggle v") {
		t.Fatalf("partial data did not draw a series: %v", tt.Texts())
	}
	if tt.HasText("Waiting for data…") {
		t.Error("placeholder stayed after data arrived")
	}
	src.Set("```plot title=Live\n[{\"x\":\"Mon\",\"v\":12},{\"x\":\"Tue\",\"v\":18}]\n```")
	tt.Advance(time.Second)
	tt.Frame()
	if !tt.HasText("Tue") {
		t.Fatalf("second label missing: %v", tt.Texts())
	}
}

func TestTabsSwitchKeyboardAndKeepSelectionWhileStreaming(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	first := ":::tabs\n:::tab[First]\nFirst body\n:::tab[Second]\nSecond body\n"
	src := ui.NewSignal(first)
	streaming := ui.NewSignal(true)
	tt := renderUIBlockReactive(t, theme.Light, src, streaming, 900, 420)
	tt.Advance(time.Second)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleTabList, "Tabs"); !ok {
		t.Fatalf("no tab list: %+v", tt.AccessAll())
	}
	if _, ok := tt.AccessByRole(ui.RoleTab, "Second"); !ok {
		t.Fatalf("no Second tab: %+v", tt.AccessAll())
	}
	if !tt.HasText("First body") {
		t.Fatalf("first tab not shown: %v", tt.Texts())
	}
	if err := tt.Click("Second"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Second body") || tt.HasText("First body") {
		t.Fatalf("click did not switch: %v", tt.Texts())
	}
	// A streaming delta keeps the chosen tab.
	src.Set(first + "\nSecond delta.")
	tt.Advance(time.Second)
	tt.Frame()
	if !tt.HasText("Second delta.") || !tt.HasText("Second body") || tt.HasText("First body") {
		t.Fatalf("selection lost on delta: %v", tt.Texts())
	}
	// A new tab arriving keeps the chosen tab too.
	src.Set(first + "\nSecond delta.\n:::tab[Third]\nThird body\n:::\n")
	tt.Advance(time.Second)
	tt.Frame()
	if !tt.HasText("Second body") || tt.HasText("Third body") || !tt.HasText("Third") {
		t.Fatalf("selection lost on new tab: %v", tt.Texts())
	}
	if err := tt.Focus("Second"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !tt.HasText("Third body") || tt.HasText("Second body") {
		t.Fatalf("right arrow did not select Third: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if !tt.HasText("Second body") || tt.HasText("Third body") {
		t.Fatalf("left arrow did not return to Second: %v", tt.Texts())
	}
}

func TestDiffLayoutCollapseAndCopy(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	src := ui.NewSignal(diffSample)
	streaming := ui.NewSignal(false)
	tt := renderUIBlockReactive(t, theme.Light, src, streaming, 980, 560)
	if !tt.HasText("apps/native/pkg/sessionview/markdown.go") || !tt.HasText("+6") || !tt.HasText("−3") {
		t.Fatalf("diff header missing: %v", tt.Texts())
	}
	if tt.HasText("Old text") {
		t.Fatalf("unified diff shows old side: %v", tt.Texts())
	}
	if err := tt.Click("Split"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Old text") || !tt.HasText("New text") {
		t.Fatalf("split diff missing sides: %v", tt.Texts())
	}
	if err := tt.Click("Unified"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if tt.HasText("Old text") {
		t.Fatalf("unified diff kept old side: %v", tt.Texts())
	}
	if err := tt.Click("Copy patch"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Clipboard(); !strings.Contains(got, "diff --git a/apps/native/pkg/sessionview/markdown.go") {
		t.Errorf("copied patch = %q", got)
	}
	// Narrow width forces Unified even after Split was chosen.
	if err := tt.Click("Split"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Old text") {
		t.Fatalf("split not applied before resize: %v", tt.Texts())
	}
	tt.Resize(520, 560)
	tt.Frame()
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("Split"); ok {
		t.Errorf("Split control stayed visible in a narrow card: %v", tt.Texts())
	}
	if tt.HasText("Old text") {
		t.Errorf("narrow diff stayed split: %v", tt.Texts())
	}
	tt.Resize(980, 560)
	tt.Frame()
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Old text") {
		t.Errorf("wide diff did not restore Split: %v", tt.Texts())
	}
}

func TestMultiFileDiffCollapsesSubheader(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	multi := "```diff title=Two files\n" +
		"diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1,2 +1,2 @@\n-old\n+new\n keep\n" +
		"diff --git a/b.go b/b.go\n--- a/b.go\n+++ b/b.go\n@@ -10,1 +10,2 @@\n one\n+two\n" +
		"```"
	src := ui.NewSignal(multi)
	streaming := ui.NewSignal(false)
	tt := renderUIBlockReactive(t, theme.Light, src, streaming, 900, 600)
	if !tt.HasText("a.go") || !tt.HasText("b.go") || !tt.HasText("+1") {
		t.Fatalf("multi-file header missing: %v", tt.Texts())
	}
	if !tt.HasText("@@ -10,1 +10,2 @@") {
		t.Fatalf("second hunk header missing: %v", tt.Texts())
	}
	if err := tt.Click("Toggle b.go"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("@@ -10,1 +10,2 @@") {
		t.Fatalf("collapsed file still shows its hunk: %v", tt.Texts())
	}
	if !tt.HasText("@@ -1,2 +1,2 @@") {
		t.Fatalf("collapsing b.go hid a.go: %v", tt.Texts())
	}
	if err := tt.Click("Toggle b.go"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("@@ -10,1 +10,2 @@") {
		t.Fatalf("expanded file did not show its hunk: %v", tt.Texts())
	}
}

func TestMetricsStreamIncrementally(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	src := ui.NewSignal("```metrics title=Live\n[{\"label\":\"Requests\",\"value\":\"1.2M\",\"delta\":\"+4%\",\"trend\":\"up\"}")
	streaming := ui.NewSignal(true)
	tt := renderUIBlockReactive(t, theme.Light, src, streaming, 900, 320)
	tt.Advance(time.Second)
	tt.Frame()
	if !tt.HasText("Requests") || !tt.HasText("+4%") {
		t.Fatalf("first metric missing: %v", tt.Texts())
	}
	src.Set("```metrics title=Live\n[{\"label\":\"Requests\",\"value\":\"1.2M\",\"delta\":\"+4%\",\"trend\":\"up\"},{\"label\":\"Errors\",\"value\":\"0.1%\"}")
	tt.Advance(time.Second)
	tt.Frame()
	if !tt.HasText("Errors") {
		t.Fatalf("second metric missing: %v", tt.Texts())
	}
}

func TestFencedAndInlineUILiteralsStayLiteral(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	reply := "Use `:::tabs` in prose.\n\n```md\n:::tabs\n:::tab[Not a tab]\n:::plot\n```\n"
	src := ui.NewSignal(reply)
	streaming := ui.NewSignal(false)
	tt := renderUIBlockReactive(t, theme.Light, src, streaming, 900, 360)
	if _, ok := tt.AccessByRole(ui.RoleTabList, "Tabs"); ok {
		t.Fatalf("a literal :::tabs in a fence made tabs: %+v", tt.AccessAll())
	}
	if !tt.HasText("Not a tab") {
		t.Fatalf("fenced literal missing: %v", tt.Texts())
	}
}

func TestCopyReplyKeepsRawMarkdownWithUIBlocks(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	reply := "Before\n\n" + plotSample + "\n\n" + tabsSample + "\nAfter"
	h := newHarness(t, wideTableScenario(reply))
	h.tt.Resize(1000, 900)
	h.until("the reply", func() bool {
		return h.hasText("Before") && h.hasText("After") && h.hasText("API latency")
	})
	if err := h.tt.Click("Copy reply"); err != nil {
		t.Fatal(err)
	}
	if got := h.tt.Clipboard(); got != reply {
		t.Errorf("Copy reply = %q, want raw Markdown %q", got, reply)
	}
}

func TestPlotTypesRender(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	cases := []struct {
		name string
		src  string
		want string
	}{
		{"bar", "```plot type=bar title=Traffic\n[{\"x\":\"Mon\",\"web\":10,\"api\":4},{\"x\":\"Tue\",\"web\":14,\"api\":7}]\n```", "Toggle api"},
		{"area", "```plot type=area title=Memory\n[{\"x\":\"Mon\",\"used\":10},{\"x\":\"Tue\",\"used\":14}]\n```", "Toggle used"},
		{"pie", "```plot type=pie title=Share\n[{\"name\":\"Chrome\",\"value\":62},{\"name\":\"Safari\",\"value\":38}]\n```", "Toggle Chrome"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := ui.NewSignal(tc.src)
			streaming := ui.NewSignal(false)
			tt := renderUIBlockReactive(t, theme.SolarizedLight, src, streaming, 900, 420)
			if !tt.HasText(tc.want) {
				t.Fatalf("missing %q: %v", tc.want, tt.Texts())
			}
		})
	}
}

func TestTabsContainJSONRender(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	reply := ":::tabs\n:::tab[Text]\nPlain tab.\n:::tab[Table]\n<json-render>" +
		`{"root":"t","elements":{"t":{"type":"Table","props":{"columns":[{"header":"Name","key":"n"}],"rows":[{"n":"Alpha"},{"n":"Beta"}]},"children":[]}}}` +
		"</json-render>\n:::\n"
	src := ui.NewSignal(reply)
	streaming := ui.NewSignal(false)
	tt := renderUIBlockReactive(t, theme.Light, src, streaming, 900, 420)
	if err := tt.Click("Table"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Alpha") || !tt.HasText("Beta") {
		t.Fatalf("json-render table missing in tab: %v", tt.Texts())
	}
}

func TestDiffStreamsFromPlaceholder(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	src := ui.NewSignal("```diff file=src/x.go\ndif")
	streaming := ui.NewSignal(true)
	tt := renderUIBlockReactive(t, theme.Light, src, streaming, 900, 480)
	tt.Advance(time.Second)
	tt.Frame()
	if !tt.HasText("Loading diff…") {
		t.Fatalf("placeholder missing: %v", tt.Texts())
	}
	src.Set("```diff file=src/x.go\n--- a/src/x.go\n+++ b/src/x.go\n@@ -1,2 +1,2 @@\n-old\n+new\n keep")
	tt.Advance(time.Second)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("src/x.go") || !tt.HasText("+1") || !tt.HasText("−1") {
		t.Fatalf("diff card missing after structure: %v", tt.Texts())
	}
	src.Set("```diff file=src/x.go\n--- a/src/x.go\n+++ b/src/x.go\n@@ -1,2 +1,3 @@\n-old\n+new\n+more\n keep")
	tt.Advance(time.Second)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("+2") || !tt.HasText("@@ -1,2 +1,3 @@") {
		t.Fatalf("streamed diff did not update: %v", tt.Texts())
	}
}

func TestDiffNonDiffFallsBackToCode(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	src := ui.NewSignal("```diff\njust some prose\nnot a patch\n```")
	streaming := ui.NewSignal(false)
	tt := renderUIBlockReactive(t, theme.Light, src, streaming, 900, 360)
	if !tt.HasText("just some prose") {
		t.Fatalf("fallback code missing: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "Copy patch"); ok {
		t.Fatalf("non-diff text became a diff card: %v", tt.Texts())
	}
}

func TestDiffStreamingKeepsCollapsedState(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	base := "```diff\n" +
		"diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1,2 +1,2 @@\n-old\n+new\n keep\n" +
		"diff --git a/b.go b/b.go\n--- a/b.go\n+++ b/b.go\n@@ -10,1 +10,3 @@\n one\n+two"
	src := ui.NewSignal(base)
	streaming := ui.NewSignal(true)
	tt := renderUIBlockReactive(t, theme.Light, src, streaming, 900, 600)
	tt.Advance(time.Second)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("@@ -10,1 +10,3 @@") {
		t.Fatalf("second file hunk missing: %v", tt.Texts())
	}
	if err := tt.Click("Toggle b.go"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("@@ -10,1 +10,3 @@") {
		t.Fatalf("b.go did not collapse: %v", tt.Texts())
	}
	// Stream the next line of b.go; the section must stay collapsed.
	src.Set(base + "\n+three\n```")
	tt.Advance(time.Second)
	tt.Frame()
	tt.Frame()
	if tt.HasText("@@ -10,1 +10,3 @@") {
		t.Fatalf("streaming reopened collapsed b.go: %v", tt.Texts())
	}
	if !tt.HasText("@@ -1,2 +1,2 @@") {
		t.Fatalf("collapsing b.go hid a.go: %v", tt.Texts())
	}
	if !tt.HasText("+3") {
		t.Fatalf("streamed stats did not update: %v", tt.Texts())
	}
	if err := tt.Click("Toggle b.go"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("@@ -10,1 +10,3 @@") {
		t.Fatalf("expanding b.go did not show its hunk: %v", tt.Texts())
	}
}

func TestDiffBinaryAndEmptyFileBodies(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	cases := []struct {
		name string
		src  string
		want string
	}{
		{"binary", "```diff\ndiff --git a/logo.png b/logo.png\nBinary files a/logo.png and b/logo.png differ\n```", "Binary file"},
		{"mode only", "```diff\ndiff --git a/x.sh b/x.sh\nold mode 100644\nnew mode 100755\n```", "No textual changes"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := ui.NewSignal(tc.src)
			streaming := ui.NewSignal(false)
			tt := renderUIBlockReactive(t, theme.Light, src, streaming, 900, 360)
			if !tt.HasText(tc.want) {
				t.Fatalf("missing %q: %v", tc.want, tt.Texts())
			}
			if tc.want == "Binary file" && tt.HasText("No textual changes") {
				t.Errorf("binary file also showed no changes: %v", tt.Texts())
			}
		})
	}
}

func TestPlotBottomTicks(t *testing.T) {
	labels := []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}
	xs := []float32{0, 1, 2, 3, 4, 5, 6}
	wide := plotBottomTicks(labels, xs, 900)
	if len(wide) != len(labels) {
		t.Fatalf("wide week ticks = %+v, want all 7 labels", wide)
	}
	for i, tick := range wide {
		if tick.Label != labels[i] {
			t.Errorf("wide tick %d = %q, want %q", i, tick.Label, labels[i])
		}
	}
	narrow := plotBottomTicks(labels, xs, 180)
	if len(narrow) >= len(labels) || len(narrow) < 2 {
		t.Fatalf("narrow week ticks = %+v, want sparse labels", narrow)
	}
	var prevStep int
	for i := 1; i < len(narrow); i++ {
		step := int(narrow[i].Value) - int(narrow[i-1].Value)
		if step <= 0 {
			t.Fatalf("narrow ticks are not increasing: %+v", narrow)
		}
		if i > 1 && step != prevStep {
			t.Fatalf("narrow ticks are not evenly spaced: %+v", narrow)
		}
		prevStep = step
	}
}

func TestPlotLegendStableWhenSeriesArrive(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	src := ui.NewSignal("```plot\n[{\"x\":\"Mon\",\"b\":1},{\"x\":\"Tue\",\"b\":2}]")
	streaming := ui.NewSignal(true)
	tt := renderUIBlockReactive(t, theme.Light, src, streaming, 900, 420)
	tt.Advance(time.Second)
	tt.Frame()
	if err := tt.Click("Toggle b"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.Checked("Toggle b") {
		t.Fatal("b stayed checked after click")
	}
	src.Set("```plot\n[{\"x\":\"Mon\",\"a\":3,\"b\":1},{\"x\":\"Tue\",\"a\":4,\"b\":2}]")
	tt.Advance(time.Second)
	tt.Frame()
	tt.Frame()
	if tt.Checked("Toggle b") {
		t.Errorf("b toggle lost its hidden state after a arrived: %v", tt.Texts())
	}
	if !tt.Checked("Toggle a") {
		t.Errorf("new series a should start visible: %v", tt.Texts())
	}
}

func TestPlotLegendKeysNeverCollide(t *testing.T) {
	data := mdblocks.PlotData{
		Labels: []string{"A", "A#2", "A", ""},
		Series: []mdblocks.PlotSeries{{Name: "A"}, {Name: "A#2"}, {Name: "A"}, {Name: ""}},
	}
	for name, keys := range map[string][]string{
		"series": plotSeriesKeys(data),
		"pie":    plotPieKeys(data),
	} {
		if len(keys) != len(data.Series) {
			t.Fatalf("%s keys = %v", name, keys)
		}
		seen := map[string]bool{}
		for _, key := range keys {
			if seen[key] {
				t.Errorf("%s key %q collides: %v", name, key, keys)
			}
			seen[key] = true
		}
	}
}

func TestDiffLanguageInference(t *testing.T) {
	if l := diffLanguage("", mdblocks.DiffFile{NewName: "src/app.go"}); l == nil || l.Name != "Go" {
		t.Errorf("inferred from .go = %+v", l)
	}
	if l := diffLanguage("", mdblocks.DiffFile{FallbackName: "notes.md"}); l == nil || l.Name != "Markdown" {
		t.Errorf("inferred from fallback .md = %+v", l)
	}
	if l := diffLanguage("python", mdblocks.DiffFile{NewName: "src/app.go"}); l == nil || l.Name != "Python" {
		t.Errorf("lang meta = %+v", l)
	}
	if l := diffLanguage("", mdblocks.DiffFile{NewName: "no-extension"}); l != nil {
		t.Errorf("unknown name gave %+v", l)
	}
}

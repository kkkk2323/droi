package sessionview

import (
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/session"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

func TestParseLocalPath(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	existing := filepath.Join(cwd, "notes.md")
	if err := os.WriteFile(existing, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		raw     string
		cwd     string
		stat    func(string) (bool, bool)
		want    string
		wantDir bool
		wantOK  bool
	}{
		{
			name: "file URL with Chinese and spaces",
			raw:  "file:///Users/clive/Desktop/PDF%20%E5%9B%BE%E6%96%87%E7%89%88%EF%BC%884%20%E9%A1%B5%EF%BC%89.pdf",
			want: "/Users/clive/Desktop/PDF 图文版（4 页）.pdf", wantOK: true,
		},
		{
			name: "file URL with localhost",
			raw:  "file://localhost/Users/clive/My%20Docs/a.pdf",
			want: "/Users/clive/My Docs/a.pdf", wantOK: true,
		},
		{
			name: "tilde path",
			raw:  "~/Desktop/a.pdf",
			want: filepath.Join(home, "Desktop/a.pdf"), wantOK: true,
		},
		{
			name: "unix directory trailing slash",
			raw:  "/abs/dir/",
			want: "/abs/dir", wantDir: true, wantOK: true,
		},
		{
			name: "windows file URL",
			raw:  "file:///C:/a/b.pdf",
			want: "C:/a/b.pdf", wantOK: true,
		},
		{
			name: "windows drive backslash",
			raw:  "C:\\a\\b.md",
			want: "C:\\a\\b.md", wantOK: true,
		},
		{
			name: "relative file exists",
			raw:  "notes.md",
			cwd:  cwd,
			want: existing, wantOK: true,
		},
		{
			name:    "relative dir exists",
			raw:     "sub/",
			cwd:     cwd,
			stat:    func(string) (bool, bool) { return true, true },
			want:    filepath.Join(cwd, "sub"),
			wantDir: true,
			wantOK:  true,
		},
		{name: "relative file missing", raw: "missing.md", cwd: cwd, wantOK: false},
		{name: "relative plain word", raw: "guide", cwd: cwd, stat: func(string) (bool, bool) { return true, false }, wantOK: false},
		{name: "anchor", raw: "#section", wantOK: false},
		{name: "https", raw: "https://example.com/a.pdf", wantOK: false},
		{name: "agent", raw: "agent://abc", wantOK: false},
		{name: "document", raw: "document://plan.md", wantOK: false},
		{name: "task", raw: "task://TASK-1", wantOK: false},
		{name: "mailto", raw: "mailto:a@example.com", wantOK: false},
	}
	for _, c := range cases {
		got, ok := parseLocalPath(c.raw, c.cwd, c.stat)
		if ok != c.wantOK {
			t.Errorf("%s: parseLocalPath(%q) ok=%v, want %v", c.name, c.raw, ok, c.wantOK)
			continue
		}
		if !ok {
			continue
		}
		if got.Path != c.want || got.DirHint != c.wantDir {
			t.Errorf("%s: parseLocalPath(%q) = %+v, want path=%q dir=%v", c.name, c.raw, got, c.want, c.wantDir)
		}
	}
}

func TestLocalDisplayHelpers(t *testing.T) {
	if got := localBaseName("/Users/clive/Desktop/report.pdf"); got != "report.pdf" {
		t.Errorf("localBaseName unix = %q", got)
	}
	if got := localBaseName("C:\\Users\\clive\\report.md"); got != "report.md" {
		t.Errorf("localBaseName windows = %q", got)
	}
	if got := shortenHomePath("/Users/clive/Desktop/a.pdf", "/Users/clive"); got != "~/Desktop/a.pdf" {
		t.Errorf("shortenHomePath = %q", got)
	}
	if got := shortenHomePath("/Users/clive2/a.pdf", "/Users/clive"); got != "/Users/clive2/a.pdf" {
		t.Errorf("shortenHomePath similar home = %q", got)
	}
	if got := compactWebURL("https://github.com/kkkk2323/droi/"); got != "github.com/kkkk2323/droi" {
		t.Errorf("compactWebURL = %q", got)
	}
	if got := compactDisplayPath("/very/long/path/that/goes/on/and/on/to/a/PDF/file.pdf"); !strings.Contains(got, "…") || !strings.HasSuffix(got, "file.pdf") {
		t.Errorf("compactDisplayPath = %q, want middle ellipsis keeping filename", got)
	}
}

func TestLocalStatCache(t *testing.T) {
	calls := 0
	m := &Markdown{statFn: func(string) (bool, bool) { calls++; return true, false }}
	if exists, isDir := m.statPath("/cache/test"); !exists || isDir {
		t.Fatalf("statPath = (%v, %v)", exists, isDir)
	}
	if exists, _ := m.statPath("/cache/test"); !exists {
		t.Fatal("second statPath did not hit cache")
	}
	if calls != 1 {
		t.Errorf("stat called %d times within TTL, want 1", calls)
	}
}

func renderLocalLinks(t *testing.T, m *Markdown, src string) (*ui.Tester, *markdown.Options) {
	t.Helper()
	ui.TakeTurn(t)
	theme.RegisterFonts()
	k := kit.New(theme.Light, theme.FontChoice(""), theme.TextSize(""), 1)
	o := m.Options(k, MarkdownStyle{Size: 13})
	tt := ui.NewTester(func() {
		k.BindTheme()
		ui.Column().Style(s.Width(s.Fill), s.Padding(k.Px(16))).Children(func() {
			markdown.View(src, o)
		})
	}, 760, 420)
	t.Cleanup(func() { assertCleanReactive(t, tt) })
	tt.Frame()
	return tt, o
}

func findRoleLink(t *testing.T, tt *ui.Tester, name string) ui.Rect {
	t.Helper()
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleLink && strings.HasPrefix(a.Name, name) {
			return a.Bounds
		}
	}
	t.Fatalf("no link %q; access: %+v", name, tt.AccessAll())
	return ui.Rect{}
}

func clickRoleLink(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	b := findRoleLink(t, tt, name)
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
}

func rightClickRoleLink(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	b := findRoleLink(t, tt, name)
	tt.RightClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
}

func localLinkFixture(t *testing.T) (file, dir, missing string, src string) {
	t.Helper()
	root := t.TempDir()
	file = filepath.Join(root, "PDF 图文版（4 页）.pdf")
	if err := os.WriteFile(file, []byte("%PDF-1.4"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(root, "交付目录")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	missing = filepath.Join(root, "missing.pdf")
	fileURL := func(p string) string { return (&url.URL{Scheme: "file", Path: p}).String() }
	dirURL := (&url.URL{Scheme: "file", Path: dir + string(os.PathSeparator)}).String()
	src = "1. [PDF 图文版](" + fileURL(file) + ")\n" +
		"2. [交付目录](" + dirURL + ")\n" +
		"3. [网页](https://github.com/kkkk2323/droi)\n" +
		"4. [不存在](" + fileURL(missing) + ")\n" +
		"5. [后端](agent://7b1f6a5c-1111-2222-3333-444455556666)\n"
	return file, dir, missing, src
}

func TestLocalAndWebLinkTooltips(t *testing.T) {
	file, dir, _, src := localLinkFixture(t)
	m := linkTestMarkdown()
	m.Local = func() bool { return true }
	tt, o := renderLocalLinks(t, m, src)
	if o.Theme.Link != theme.Of(theme.Light).Tint {
		t.Errorf("Theme.Link = %+v, want Tint", o.Theme.Link)
	}
	if c, ok := m.linkColor(kit.New(theme.Light, theme.FontChoice(""), theme.TextSize(""), 1), "https://github.com/kkkk2323/droi"); ok || c.IsSet() {
		t.Errorf("web link overrode Theme.Link: %+v %v", c, ok)
	}
	// Ordinary links render with a leading icon and theme blue text.
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"￼⁠PDF 图文版", "￼⁠交付目录", "￼⁠网页"} {
		if !strings.Contains(texts, want) {
			t.Errorf("missing leading icon before %q in %q", want, texts)
		}
	}
	band := findRoleLink(t, tt, "PDF 图文版")
	blue := countNear(tt.Image(), ui.Rect{X: band.X - 4, Y: band.Y, W: band.W + 8, H: band.H}, theme.Of(theme.Light).Tint, 60)
	if blue == 0 {
		t.Errorf("PDF link is not drawn in theme Tint: %+v", band)
	}

	hoverRoleLink(t, tt, "PDF 图文版")
	if !tt.HasText(filepath.Base(file)) || !tt.HasText("Click to open") {
		t.Errorf("file tooltip missing: %q", tt.Texts())
	}
	if want := compactDisplayPath(file); !tt.HasText(want) {
		t.Errorf("file tooltip should show its path %q: %q", want, tt.Texts())
	}

	tt.MoveTo(ui.Point{X: 0, Y: 0})
	tt.Advance(time.Second)
	hoverRoleLink(t, tt, "交付目录")
	if !tt.HasText(filepath.Base(dir)) || !tt.HasText("Click to open folder") {
		t.Errorf("folder tooltip missing: %q", tt.Texts())
	}

	tt.MoveTo(ui.Point{X: 0, Y: 0})
	tt.Advance(time.Second)
	hoverRoleLink(t, tt, "网页")
	if !tt.HasText("github.com") || !tt.HasText("github.com/kkkk2323/droi") || !tt.HasText("Click to open in browser") {
		t.Errorf("web tooltip missing: %q", tt.Texts())
	}

	tt.MoveTo(ui.Point{X: 0, Y: 0})
	tt.Advance(time.Second)
	hoverRoleLink(t, tt, "不存在")
	if !tt.HasText("missing.pdf") || !tt.HasText("File not found") {
		t.Errorf("missing file tooltip missing: %q", tt.Texts())
	}

	tt.MoveTo(ui.Point{X: 0, Y: 0})
	tt.Advance(time.Second)
	hoverRoleLink(t, tt, "后端")
	if !tt.HasText("Working · Workstream 后端") || !tt.HasText("Splitting API and event stream") {
		t.Errorf("workstream tooltip regressed: %q", tt.Texts())
	}
}

func TestLocalLinkClicksAndRemoteSafety(t *testing.T) {
	file, dir, missing, src := localLinkFixture(t)
	var opened []string
	m := linkTestMarkdown()
	m.Local = func() bool { return true }
	m.OpenLocal = func(p string) error { opened = append(opened, p); return nil }
	tt, _ := renderLocalLinks(t, m, src)

	clickRoleLink(t, tt, "PDF 图文版")
	clickRoleLink(t, tt, "交付目录")
	clickRoleLink(t, tt, "不存在")
	if !slices.Equal(opened, []string{file, dir}) {
		t.Errorf("OpenLocal paths = %q, want [%q %q]", opened, file, dir)
	}
	if len(tt.OpenedURLs()) != 0 {
		t.Errorf("unexpected external URLs: %q", tt.OpenedURLs())
	}

	// Web link opens in the system browser through ui.Current().OpenURL.
	clickRoleLink(t, tt, "网页")
	if got := tt.OpenedURLs(); !slices.Equal(got, []string{"https://github.com/kkkk2323/droi"}) {
		t.Errorf("opened URLs = %q", got)
	}

	// Remote mode refuses to open local paths.
	opened = nil
	remote := linkTestMarkdown()
	remote.Local = func() bool { return false }
	remote.OpenLocal = func(p string) error { opened = append(opened, p); return nil }
	rtt, _ := renderLocalLinks(t, remote, src)
	clickRoleLink(t, rtt, "PDF 图文版")
	clickRoleLink(t, rtt, "交付目录")
	if len(opened) != 0 {
		t.Errorf("remote mode opened local paths: %q", opened)
	}
	hoverRoleLink(t, rtt, "PDF 图文版")
	if !rtt.HasText("Only available on this computer") {
		t.Errorf("remote tooltip missing local-only hint: %q", rtt.Texts())
	}
	_ = missing
}

func TestRelativeLocalLinkUsesSessionCwd(t *testing.T) {
	cwd := t.TempDir()
	rel := filepath.Join(cwd, "notes.md")
	if err := os.WriteFile(rel, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	var opened []string
	m := &Markdown{
		Local:     func() bool { return true },
		Cwd:       func() string { return cwd },
		OpenLocal: func(p string) error { opened = append(opened, p); return nil },
	}
	tt, _ := renderLocalLinks(t, m, "Read [notes](notes.md).\n")
	clickRoleLink(t, tt, "notes")
	if !slices.Equal(opened, []string{rel}) {
		t.Errorf("relative OpenLocal = %q, want %q", opened, rel)
	}
}

func TestLocalAndWebLinkMenus(t *testing.T) {
	_, dir, missing, src := localLinkFixture(t)
	var opened, revealed []string
	m := linkTestMarkdown()
	m.Local = func() bool { return true }
	m.OpenLocal = func(p string) error { opened = append(opened, p); return nil }
	m.RevealLocal = func(p string) error { revealed = append(revealed, p); return nil }
	tt, _ := renderLocalLinks(t, m, src)

	rightClickRoleLink(t, tt, "PDF 图文版")
	menu := tt.Menu()
	for _, want := range []string{"Open", "Show in Folder", "Copy path"} {
		if !slices.Contains(menu, want) {
			t.Errorf("file menu %q missing %q", menu, want)
		}
	}
	tt.CloseMenu()
	rightClickRoleLink(t, tt, "PDF 图文版")
	if err := tt.ChooseMenuItem("Copy path"); err != nil {
		t.Fatalf("choose Copy path: %v", err)
	}
	if got := tt.Clipboard(); got != filepath.Join(filepath.Dir(dir), "PDF 图文版（4 页）.pdf") {
		t.Errorf("Copy path copied %q", got)
	}
	rightClickRoleLink(t, tt, "PDF 图文版")
	if err := tt.ChooseMenuItem("Open"); err != nil {
		t.Fatal(err)
	}
	rightClickRoleLink(t, tt, "PDF 图文版")
	if err := tt.ChooseMenuItem("Show in Folder"); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 1 || len(revealed) != 1 {
		t.Errorf("menu actions opened=%q revealed=%q", opened, revealed)
	}

	// Missing local path keeps Copy path but offers no Open or Show in Folder.
	rightClickRoleLink(t, tt, "不存在")
	menu = tt.Menu()
	if !slices.Contains(menu, "Copy path") || slices.Contains(menu, "Open") || slices.Contains(menu, "Show in Folder") {
		t.Errorf("missing file menu = %q", menu)
	}
	tt.CloseMenu()
	_ = missing

	// Web link menu.
	rightClickRoleLink(t, tt, "网页")
	menu = tt.Menu()
	if !slices.Contains(menu, "Open link") || !slices.Contains(menu, "Copy link") {
		t.Errorf("web menu = %q", menu)
	}
	if err := tt.ChooseMenuItem("Copy link"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Clipboard(); got != "https://github.com/kkkk2323/droi" {
		t.Errorf("Copy link copied %q", got)
	}
	rightClickRoleLink(t, tt, "网页")
	if err := tt.ChooseMenuItem("Open link"); err != nil {
		t.Fatal(err)
	}
	if got := tt.OpenedURLs(); !slices.Equal(got, []string{"https://github.com/kkkk2323/droi"}) {
		t.Errorf("Open link opened %q", got)
	}
}

func TestOrdinaryIconExceptionsAndGaps(t *testing.T) {
	k := kit.New(theme.Light, theme.FontChoice(""), theme.TextSize(""), 1)
	m := &Markdown{Local: func() bool { return true }}
	if _, ok := m.linkIcon(k, "#section", 13); ok {
		t.Error("anchor got an icon")
	}
	if _, ok := m.linkIcon(k, "mailto:a@example.com", 13); ok {
		t.Error("mailto got an icon")
	}
	if m.linkPreview(k, "#section") != nil || m.linkPreview(k, "mailto:a@example.com") != nil {
		t.Error("anchor or mailto got a custom preview")
	}
	web, ok := m.linkIcon(k, "https://example.com", 13)
	if !ok {
		t.Fatal("web icon missing")
	}
	if got := web.Width - (web.Height + web.Depth); got < k.Px(3)-0.01 {
		t.Errorf("web arrow gap = %.1f, want >= %.1f", got, k.Px(3))
	}
	for _, dest := range []string{"file:///tmp/a.pdf", "file:///tmp/dir/"} {
		obj, ok := m.linkIcon(k, dest, 13)
		if !ok {
			t.Fatalf("local icon missing for %s", dest)
		}
		if got := obj.Width - (obj.Height + obj.Depth); got < k.Px(4)-0.01 {
			t.Errorf("%s gap = %.1f, want >= %.1f", dest, got, k.Px(4))
		}
	}
}

func TestWorkstreamLinkMenuKeepsViewMenu(t *testing.T) {
	ui.TakeTurn(t)
	theme.RegisterFonts()
	k := kit.New(theme.Light, theme.FontChoice(""), theme.TextSize(""), 1)
	m := linkTestMarkdown()
	o := m.Options(k, MarkdownStyle{Size: 13})
	tt := ui.NewTester(func() {
		k.BindTheme()
		ui.Column().Selectable().ContextMenu(func(menu *ui.Menu) {
			menu.Item("Outer")
			menu.Separator()
			menu.EditItems()
		}).Style(s.Width(s.Fill), s.Padding(k.Px(16))).Children(func() {
			markdown.View("See [Backend](agent://7b1f6a5c-1111-2222-3333-444455556666).\n", o)
		})
	}, 600, 160)
	t.Cleanup(func() { assertCleanReactive(t, tt) })
	tt.Frame()
	rightClickRoleLink(t, tt, "Backend")
	if menu := tt.Menu(); !slices.Contains(menu, "Outer") {
		t.Errorf("workstream link menu = %q, want outer view menu", menu)
	}
}

func TestNewWiresLocalLinkHooks(t *testing.T) {
	sc := fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{
		Title: "One", Cwd: "/Users/dev/acme-web",
		Messages: []fakedaemon.Message{{Role: "user", Text: "hi"}},
	}}}
	var opened, revealed []string
	h := newHarnessWithEnv(t, sc, func(env *Env) {
		env.Local = func() bool { return false }
		env.OpenLocal = func(p string) error { opened = append(opened, p); return nil }
		env.RevealLocal = func(p string) error { revealed = append(revealed, p); return nil }
	})
	h.until("the Session loaded", func() bool { return h.ctl.Store().LoadState(h.v.ID()) == session.Loaded })
	if got := h.v.md.Cwd(); got != "/Users/dev/acme-web" {
		t.Errorf("wired Cwd = %q, want /Users/dev/acme-web", got)
	}
	if h.v.md.Local == nil || h.v.md.Local() {
		t.Errorf("wired Local = %v, want false", h.v.md.Local != nil && h.v.md.Local())
	}
	if h.v.md.OpenLocal == nil || h.v.md.RevealLocal == nil {
		t.Error("OpenLocal/RevealLocal not wired from Env")
	}
	_ = opened
	_ = revealed
}

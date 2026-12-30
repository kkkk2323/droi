package droiapp

import (
	"slices"
	"testing"

	"github.com/kkkk2323/droi/apps/native/internal/ownership"
	"github.com/kkkk2323/droi/apps/native/pkg/extension"
	"github.com/kkkk2323/droi/apps/native/pkg/host"
	"github.com/kkkk2323/droi/apps/native/pkg/icons"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/sessionview"
)

func TestExtensionsJoin(t *testing.T) {
	ran := ""
	a := extension.Extension{
		Name: "a",
		Overlay: func(*host.Host) host.OverlayOptions {
			return host.OverlayOptions{MCPServers: map[string]host.MCPServer{"db": {Autonomy: "low"}}}
		},
		SystemPrompt: func() string { return "Use db for data. " },
		Commands:     map[string]func([]string) int{"db-server": func(args []string) int { ran = args[0]; return 3 }},
		Pages:        []extension.Page{{ID: "p1"}},
	}
	b := extension.Extension{
		Name: "b",
		Overlay: func(*host.Host) host.OverlayOptions {
			return host.OverlayOptions{MCPServers: map[string]host.MCPServer{"db": {}, "wiki": {}}}
		},
		SystemPrompt: func() string { return "  " },
		Pages:        []extension.Page{{ID: "p2"}},
		SettingsTabs: []extension.SettingsTab{{ID: "s"}},
	}
	signedIn := ""
	c := extension.Extension{
		SystemPrompt: func() string { return "Wiki has the runbooks." },
		SignIn:       func(extension.Env) { signedIn = "c" },
	}
	d := extension.Extension{SignIn: func(extension.Env) { signedIn = "d" }}
	x := newExtensions([]extension.Extension{a, b, c, d})
	o := x.overlay(nil)
	if len(o.MCPServers) != 2 || o.MCPServers["db"].Autonomy != "low" {
		t.Errorf("overlay %+v", o)
	}
	if got := x.systemPrompt(); got != "Use db for data.\n\nWiki has the runbooks." {
		t.Errorf("prompt %q", got)
	}
	if cmd := x.command("db-server"); cmd == nil || cmd([]string{"x"}) != 3 || ran != "x" {
		t.Error("db-server")
	}
	if x.command("host") != nil || x.command("nope") != nil {
		t.Error("a command no extension has")
	}
	if len(x.pages) != 2 || x.pages[1].ID != "p2" || len(x.settingsTabs) != 1 {
		t.Errorf("pages %v, tabs %v", x.pages, x.settingsTabs)
	}
	if x.signIn == nil {
		t.Fatal("no sign-in page")
	}
	if x.signIn(extension.Env{}); signedIn != "c" {
		t.Errorf("sign-in page of %q, want the first's", signedIn)
	}
	if newExtensions(nil).signIn != nil {
		t.Error("a sign-in page without an extension")
	}
}

func TestExtensionsHideToolsOnce(t *testing.T) {
	x := newExtensions([]extension.Extension{
		{HiddenTools: func(*host.Host) []string { return []string{"WebSearch", "mcp:corp/old"} }},
		{},
		{HiddenTools: func(*host.Host) []string { return []string{"WebSearch", "FetchUrl"} }},
	})
	if got := x.hiddenTools(nil); !slices.Equal(got, []string{"WebSearch", "mcp:corp/old", "FetchUrl"}) {
		t.Errorf("hidden %v", got)
	}
	if got := newExtensions(nil).hiddenTools(nil); got != nil {
		t.Errorf("hidden without an extension: %v", got)
	}
}

func TestExtensionsRegister(t *testing.T) {
	defer l10n.Set("", "en-US")
	newExtensions([]extension.Extension{{
		Icons:      map[string][]byte{"droiapp-test-db": []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M4 4h16"/></svg>`)},
		Chinese:    map[string]string{"Orders board (droiapp test)": "订单看板"},
		ToolViews:  map[string]sessionview.ToolView{"droiapp-test___q": {Open: true}},
		Components: map[string]sessionview.Component{"DroiappTest": func(*kit.Kit, map[string]any, func()) {}},
	}}).register()
	if icons.Get("droiapp-test-db") == nil {
		t.Error("icon")
	}
	l10n.Set("zh-Hans", "")
	if got := l10n.T("Orders board (droiapp test)"); got != "订单看板" {
		t.Errorf("words %q", got)
	}
}

type testExtPRLinkParser struct {
	name      string
	panicName bool
}

func (p testExtPRLinkParser) Name() string {
	if p.panicName {
		panic("name")
	}
	return p.name
}

func (p testExtPRLinkParser) ParsePRLink(raw string) (extension.PRLink, bool) {
	if raw != "https://portal.example.com/prs/12345/29" {
		return extension.PRLink{}, false
	}
	return extension.PRLink{
		Platform: "codeup", NativeKey: "12345", Host: "codeup.example.com",
		Number: 29, URL: raw,
	}, true
}

func (p testExtPRLinkParser) ExtractPRLinks(string) []extension.PRLink { return nil }

func TestExtensionsRegisterPRLinkParsers(t *testing.T) {
	ownership.ResetPRLinkParsersForTest()
	t.Cleanup(ownership.ResetPRLinkParsersForTest)
	good := testExtPRLinkParser{name: "ext-portal"}
	newExtensions([]extension.Extension{{
		PRLinkParsers: []extension.PRLinkParser{
			good,
			testExtPRLinkParser{name: "Ext Portal"},
			testExtPRLinkParser{panicName: true},
			good,
		},
	}}).register()
	if got := ownership.RegisteredPRLinkParsers(); len(got) != 1 {
		t.Fatalf("registered parsers = %d, want 1", len(got))
	}
	link, ok := ownership.PRLinkFromURL("https://portal.example.com/prs/12345/29")
	if !ok || link.Parser != "ext-portal" || link.Number != 29 || link.Repo.NativeKey != "12345" {
		t.Fatalf("extension parser link = (%+v, %v)", link, ok)
	}
}

package ownership

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/pkg/webhook"
)

type testPRLinkParser struct {
	name         string
	parse        func(string) (webhook.PRLink, bool)
	extract      func(string) []webhook.PRLink
	panicName    bool
	panicParse   bool
	panicExtract bool
}

func (p *testPRLinkParser) Name() string {
	if p.panicName {
		panic("name panic")
	}
	return p.name
}

func (p *testPRLinkParser) ParsePRLink(raw string) (webhook.PRLink, bool) {
	if p.panicParse {
		panic("parse panic")
	}
	if p.parse != nil {
		return p.parse(raw)
	}
	return webhook.PRLink{}, false
}

func (p *testPRLinkParser) ExtractPRLinks(text string) []webhook.PRLink {
	if p.panicExtract {
		panic("extract panic")
	}
	if p.extract != nil {
		return p.extract(text)
	}
	return nil
}

var testPortalLinkRe = regexp.MustCompile(`https://portal\.example\.com/prs/([0-9]+)/([0-9]+)`)

func testPortalLink(raw string) (webhook.PRLink, bool) {
	m := testPortalLinkRe.FindStringSubmatch(raw)
	if len(m) != 3 {
		return webhook.PRLink{}, false
	}
	return webhook.PRLink{
		Platform: "codeup", NativeKey: m[1], Host: "codeup.example.com",
		Number: atoiTest(m[2]), URL: m[0],
	}, true
}

func atoiTest(s string) int {
	n := 0
	for _, r := range s {
		n = n*10 + int(r-'0')
	}
	return n
}

func newTestPortalParser() *testPRLinkParser {
	return &testPRLinkParser{
		name: "portal",
		parse: func(raw string) (webhook.PRLink, bool) {
			return testPortalLink(raw)
		},
		extract: func(text string) []webhook.PRLink {
			var out []webhook.PRLink
			for _, m := range testPortalLinkRe.FindAllString(text, -1) {
				if link, ok := testPortalLink(m); ok {
					out = append(out, link)
				}
			}
			return out
		},
	}
}

func resetTestPRLinkParsers(t *testing.T) {
	t.Helper()
	ResetPRLinkParsersForTest()
	t.Cleanup(ResetPRLinkParsersForTest)
}

func TestPRLinkParserRegistryValidationAndNames(t *testing.T) {
	resetTestPRLinkParsers(t)
	for name, p := range map[string]webhook.PRLinkParser{
		"nil":       nil,
		"empty":     &testPRLinkParser{name: ""},
		"uppercase": &testPRLinkParser{name: "Portal"},
		"space":     &testPRLinkParser{name: "portal parser"},
		"slash":     &testPRLinkParser{name: "portal/parser"},
		"panic":     &testPRLinkParser{panicName: true},
	} {
		if err := RegisterPRLinkParser(p); err == nil {
			t.Errorf("RegisterPRLinkParser(%s) accepted", name)
		}
	}
	first := newTestPortalParser()
	if err := RegisterPRLinkParser(first); err != nil {
		t.Fatalf("RegisterPRLinkParser = %v", err)
	}
	if err := RegisterPRLinkParser(newTestPortalParser()); err == nil {
		t.Fatal("duplicate parser name accepted")
	}
	got := RegisteredPRLinkParsers()
	if len(got) != 1 || got[0] != first {
		t.Fatalf("RegisteredPRLinkParsers = %v", got)
	}
}

func TestPRLinkParserNormalizesLinkAndBuiltinWins(t *testing.T) {
	resetTestPRLinkParsers(t)
	greedy := &testPRLinkParser{
		name: "greedy",
		parse: func(string) (webhook.PRLink, bool) {
			return webhook.PRLink{
				Platform: "github", NativeKey: "hijack/repo", URLSlug: "github.com/hijack/repo",
				Host: "github.com", Number: 99, URL: "https://github.com/hijack/repo/pull/99",
			}, true
		},
	}
	if err := RegisterPRLinkParser(newTestPortalParser()); err != nil {
		t.Fatal(err)
	}
	if err := RegisterPRLinkParser(greedy); err != nil {
		t.Fatal(err)
	}

	ref, n, ok := ParsePRURL("https://portal.example.com/prs/12345/29")
	if !ok || n != 29 || ref.Platform != "codeup" || ref.NativeKey != "12345" || ref.Host != "codeup.example.com" {
		t.Fatalf("ParsePRURL portal = (%+v, %d, %v)", ref, n, ok)
	}
	link, ok := PRLinkFromURL("https://portal.example.com/prs/12345/29")
	if !ok || link.Parser != "portal" || link.Number != 29 || link.URL != "https://portal.example.com/prs/12345/29" {
		t.Fatalf("PRLinkFromURL portal = (%+v, %v)", link, ok)
	}
	if link, ok := PRLinkFromURL("https://portal.example.com/prs/12345/29"); !ok || !Matches(link.Repo, ref) {
		t.Fatalf("parser link repo %+v does not match %+v", link.Repo, ref)
	}

	// Built-in GitHub, GitLab and Codeup rules run before registered parsers.
	for _, raw := range []string{
		"https://github.com/Example/Monorepo/pull/12",
		"https://gitlab.example.com/group/proj/-/merge_requests/7",
		"https://codeup.example.com/team/web/change/42",
	} {
		link, ok := PRLinkFromURL(raw)
		if !ok || link.Parser != "" {
			t.Fatalf("builtin %q = (%+v, %v), want a built-in link", raw, link, ok)
		}
	}
}

func TestPRLinkParserSanitizesResultsAndRecoversPanics(t *testing.T) {
	resetTestPRLinkParsers(t)
	bad := &testPRLinkParser{
		name: "bad",
		parse: func(raw string) (webhook.PRLink, bool) {
			switch raw {
			case "https://portal.example.com/zero":
				return webhook.PRLink{Platform: "codeup", NativeKey: "12345", Number: 0, URL: "https://portal.example.com/zero"}, true
			case "https://portal.example.com/js":
				return webhook.PRLink{Platform: "codeup", NativeKey: "12345", Number: 1, URL: "javascript:alert(1)"}, true
			case "https://portal.example.com/ftp":
				return webhook.PRLink{Platform: "codeup", NativeKey: "12345", Number: 2, URL: "ftp://portal.example.com/prs/1"}, true
			case "https://portal.example.com/user":
				return webhook.PRLink{Platform: "codeup", NativeKey: "12345", Number: 3, URL: "https://user:pass@portal.example.com/prs/1"}, true
			case "https://portal.example.com/control":
				return webhook.PRLink{Platform: "codeup", NativeKey: "12345", Number: 4, URL: "https://portal.example.com/prs/1\nnext"}, true
			case "https://portal.example.com/anonymous":
				return webhook.PRLink{Number: 5, URL: "https://portal.example.com/prs/1"}, true
			case "https://portal.example.com/panic":
				panic("parse boom")
			}
			return webhook.PRLink{}, false
		},
		extract: func(string) []webhook.PRLink {
			return []webhook.PRLink{
				{Platform: "codeup", NativeKey: "12345", Host: "codeup.example.com", Number: 6, URL: "https://portal.example.com/prs/12345/6"},
				{Platform: "codeup", NativeKey: "12345", Host: "codeup.example.com", Number: 7, URL: "javascript:alert(7)"},
			}
		},
	}
	panicExtract := &testPRLinkParser{name: "boom-extract", panicExtract: true}
	for _, p := range []webhook.PRLinkParser{bad, panicExtract} {
		if err := RegisterPRLinkParser(p); err != nil {
			t.Fatal(err)
		}
	}
	for _, raw := range []string{
		"https://portal.example.com/zero",
		"https://portal.example.com/js",
		"https://portal.example.com/ftp",
		"https://portal.example.com/user",
		"https://portal.example.com/control",
		"https://portal.example.com/anonymous",
		"https://portal.example.com/panic",
	} {
		if link, ok := PRLinkFromURL(raw); ok {
			t.Errorf("PRLinkFromURL(%q) kept bad link %+v", raw, link)
		}
	}
	if _, ok := PRLinkFromURL("https://portal.example.com/panic"); ok {
		t.Fatal("panicking parser returned a link")
	}

	text := "See https://github.com/example/monorepo/pull/3, https://portal.example.com/prs/12345/6 and javascript:alert(7)"
	links := ExtractPRLinks(text)
	if len(links) != 2 {
		t.Fatalf("ExtractPRLinks = %+v, want builtin and sanitized parser link", links)
	}
	if links[0].Parser != "" || links[0].Number != 3 || links[1].Parser != "bad" || links[1].Number != 6 {
		t.Fatalf("ExtractPRLinks = %+v", links)
	}
}

func TestExtractPRLinksCapsParserResultsAndDeduplicates(t *testing.T) {
	resetTestPRLinkParsers(t)
	many := &testPRLinkParser{
		name: "many",
		extract: func(string) []webhook.PRLink {
			out := make([]webhook.PRLink, 0, 80)
			for i := 1; i <= 80; i++ {
				u := fmt.Sprintf("https://portal.example.com/prs/12345/%d", i)
				out = append(out, webhook.PRLink{Platform: "codeup", NativeKey: "12345", Host: "codeup.example.com", Number: i, URL: u})
			}
			return out
		},
	}
	if err := RegisterPRLinkParser(many); err != nil {
		t.Fatal(err)
	}
	links := ExtractPRLinks("bulk portal links")
	if len(links) != MaxExtractedPRLinks {
		t.Fatalf("ExtractPRLinks cap = %d, want %d", len(links), MaxExtractedPRLinks)
	}
	if links[0].Number != 1 || links[MaxExtractedPRLinks-1].Number != MaxExtractedPRLinks {
		t.Fatalf("capped links = %d..%d", links[0].Number, links[len(links)-1].Number)
	}

	// A link duplicated by a parser and by the built-in rules is kept once.
	ResetPRLinkParsersForTest()
	dup := &testPRLinkParser{
		name: "dup",
		parse: func(raw string) (webhook.PRLink, bool) {
			return webhook.PRLink{
				Platform: "github", NativeKey: "example/monorepo", Host: "github.com",
				Number: 12, URL: "https://github.com/example/monorepo/pull/12?dup=1",
			}, true
		},
		extract: func(string) []webhook.PRLink {
			return []webhook.PRLink{{
				Platform: "github", NativeKey: "example/monorepo", Host: "github.com",
				Number: 12, URL: "https://github.com/example/monorepo/pull/12?dup=1",
			}}
		},
	}
	if err := RegisterPRLinkParser(dup); err != nil {
		t.Fatal(err)
	}
	if links := ExtractPRLinks("https://github.com/example/monorepo/pull/12"); len(links) != 1 || links[0].Parser != "" {
		t.Fatalf("duplicate kept twice: %+v", links)
	}
}

func TestParserRepoRefMatchesOnlySameHostAndPlatform(t *testing.T) {
	resetTestPRLinkParsers(t)
	if err := RegisterPRLinkParser(newTestPortalParser()); err != nil {
		t.Fatal(err)
	}
	link, ok := PRLinkFromURL("https://portal.example.com/prs/12345/29")
	if !ok || link.Repo.Platform != "codeup" || link.Repo.NativeKey != "12345" || link.Repo.Host != "codeup.example.com" {
		t.Fatalf("portal link = (%+v, %v)", link, ok)
	}
	same, ok := EventRepo(automations.WebhookEvent{
		Platform: "codeup", Repo: "12345",
		RepoURL: "https://codeup.example.com/org/monorepo.git", PRNumber: 29,
	})
	if !ok || !Matches(link.Repo, same) {
		t.Fatalf("same-host event %+v does not match %+v", same, link.Repo)
	}
	other, ok := EventRepo(automations.WebhookEvent{
		Platform: "codeup", Repo: "12345",
		RepoURL: "https://codeup.other.example.com/org/monorepo.git", PRNumber: 29,
	})
	if !ok {
		t.Fatal("other-host event produced no repo")
	}
	if Matches(link.Repo, other) {
		t.Fatalf("cross-host event %+v matched %+v", other, link.Repo)
	}
	github, ok := EventRepo(automations.WebhookEvent{Platform: "github", Repo: "12345"})
	if ok && Matches(link.Repo, github) {
		t.Fatalf("cross-platform event %+v matched %+v", github, link.Repo)
	}
}

func TestPRLinkParserConcurrentAccess(t *testing.T) {
	resetTestPRLinkParsers(t)
	if err := RegisterPRLinkParser(newTestPortalParser()); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := 0; n < 50; n++ {
				if _, ok := PRLinkFromURL("https://portal.example.com/prs/12345/29"); !ok {
					errs <- errors.New("parser link missing")
					return
				}
				if got := ExtractPRLinks("https://portal.example.com/prs/12345/29"); len(got) != 1 {
					errs <- fmt.Errorf("extract = %+v", got)
					return
				}
				_ = RegisteredPRLinkParsers()
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestPRLinkParserRejectsNativeKeyWithoutHost(t *testing.T) {
	resetTestPRLinkParsers(t)
	parser := &testPRLinkParser{
		name: "identity",
		parse: func(raw string) (webhook.PRLink, bool) {
			switch raw {
			case "https://portal.example.com/prs/12345/29":
				return webhook.PRLink{Platform: "codeup", NativeKey: "12345", Number: 29, URL: raw}, true
			case "https://portal.example.com/prs/12345/30":
				return webhook.PRLink{Platform: "codeup", NativeKey: "12345", Host: "codeup.example.com", Number: 30, URL: raw}, true
			case "https://portal.example.com/prs/777/7":
				return webhook.PRLink{Platform: "portal", URLSlug: "portal.example.com/team/repo", Number: 7, URL: raw}, true
			}
			return webhook.PRLink{}, false
		},
	}
	if err := RegisterPRLinkParser(parser); err != nil {
		t.Fatal(err)
	}
	if link, ok := PRLinkFromURL("https://portal.example.com/prs/12345/29"); ok {
		t.Fatalf("bare NativeKey without Host accepted: %+v", link)
	}
	if link, ok := PRLinkFromURL("https://portal.example.com/prs/12345/30"); !ok ||
		link.Repo.NativeKey != "12345" || link.Repo.Host != "codeup.example.com" {
		t.Fatalf("NativeKey with Host = (%+v, %v)", link, ok)
	}
	slugLink, ok := PRLinkFromURL("https://portal.example.com/prs/777/7")
	if !ok || slugLink.Repo.URLSlug != "portal.example.com/team/repo" || slugLink.Repo.Host != "portal.example.com" {
		t.Fatalf("URLSlug identity = (%+v, %v)", slugLink, ok)
	}
	sameHost, ok := EventRepo(automations.WebhookEvent{
		Platform: "portal", RepoURL: "https://portal.example.com/team/repo.git",
	})
	if !ok || !Matches(slugLink.Repo, sameHost) {
		t.Fatalf("URLSlug identity did not match same host: %+v vs %+v", slugLink.Repo, sameHost)
	}
}

func TestCleanHTTPURL(t *testing.T) {
	for _, good := range []string{
		"https://portal.example.com/prs/12345/29",
		"http://portal.example.com/x?tab=1#diff",
	} {
		if got, ok := CleanHTTPURL(good); !ok || got != good {
			t.Errorf("CleanHTTPURL(%q) = (%q, %v)", good, got, ok)
		}
	}
	for _, bad := range []string{
		"",
		"javascript:alert(1)",
		"ftp://portal.example.com/prs/1",
		"https://user:pass@portal.example.com/prs/1",
		"https://portal.example.com/prs/1\nnext",
		"https://portal.example.com/a b",
		"//portal.example.com/prs/1",
		strings.Repeat("https://portal.example.com/", 100),
	} {
		if got, ok := CleanHTTPURL(bad); ok {
			t.Errorf("CleanHTTPURL(%q) = (%q, true)", bad, got)
		}
	}
}

package gitprovider

import (
	"slices"
	"testing"
)

func TestParseURLRecognizesServicesAndPrefixes(t *testing.T) {
	cases := []struct {
		raw      string
		provider ProviderID
		host     string
		repo     string
		number   int
		url      string
		prefix   string
	}{
		{"https://github.com/acme/pay/pull/219", GitHub, "github.com", "acme/pay", 219, "https://github.com/acme/pay/pull/219", "#"},
		{"https://github.com/acme/pay/pull/219/files", GitHub, "github.com", "acme/pay", 219, "https://github.com/acme/pay/pull/219", "#"},
		{"https://gitlab.com/group/sub/repo/-/merge_requests/42", GitLab, "gitlab.com", "group/sub/repo", 42, "https://gitlab.com/group/sub/repo/-/merge_requests/42", "!"},
		{"https://gitlab.example.com/group/sub/repo/-/merge_requests/42", GitLab, "gitlab.example.com", "group/sub/repo", 42, "https://gitlab.example.com/group/sub/repo/-/merge_requests/42", "!"},
		{"https://gitlab.example.com/group/repo/merge_requests/7", GitLab, "gitlab.example.com", "group/repo", 7, "https://gitlab.example.com/group/repo/merge_requests/7", "!"},
		{"https://codeup.aliyun.com/org/team/repo/change/128", Codeup, "codeup.aliyun.com", "org/team/repo", 128, "https://codeup.aliyun.com/org/team/repo/change/128", "!"},
		{"https://codeup.aliyun.com/org/repo/merge_requests/9", Codeup, "codeup.aliyun.com", "org/repo", 9, "https://codeup.aliyun.com/org/repo/merge_requests/9", "!"},
		{"https://team.devops.aliyuncs.com/org/repo/change/3", Codeup, "team.devops.aliyuncs.com", "org/repo", 3, "https://team.devops.aliyuncs.com/org/repo/change/3", "!"},
	}
	for _, tc := range cases {
		ref, ok := ParseURL(tc.raw)
		if !ok {
			t.Fatalf("ParseURL(%q) failed", tc.raw)
		}
		if ref.Provider != tc.provider || ref.Host != tc.host || ref.Repo != tc.repo || ref.Number != tc.number || ref.URL != tc.url {
			t.Errorf("ParseURL(%q) = %+v, want provider=%s host=%s repo=%s number=%d url=%s", tc.raw, ref, tc.provider, tc.host, tc.repo, tc.number, tc.url)
		}
		if got := Info(ref.Provider).Prefix; got != tc.prefix {
			t.Errorf("prefix for %s = %q, want %q", ref.Provider, got, tc.prefix)
		}
	}
}

func TestParseURLRejectsSpoofedHostsAndUnknownServices(t *testing.T) {
	cases := []struct {
		raw      string
		provider ProviderID
	}{
		{"https://github.com.evil.example/acme/pay/pull/1", Unknown},
		{"https://evilgithub.com/acme/pay/pull/1", Unknown},
		{"https://codeup.aliyun.com.evil.example/org/repo/change/1", Unknown},
		{"https://evil.devops.aliyuncs.com.example/org/repo/change/1", Unknown},
		{"https://git.corp.example/team/repo/pull/12", Unknown},
		{"https://git.corp.example/team/repo/change/12", Unknown},
		{"https://github.com/acme/pay/issues/12", Unknown},
		{"https://github.com/acme/pay/pull/abc", Unknown},
	}
	for _, tc := range cases {
		ref, ok := ParseURL(tc.raw)
		if tc.raw == "https://github.com/acme/pay/issues/12" || tc.raw == "https://github.com/acme/pay/pull/abc" {
			if ok {
				t.Errorf("ParseURL(%q) = %+v, want no pull request", tc.raw, ref)
			}
			continue
		}
		if !ok {
			t.Fatalf("ParseURL(%q) failed, want link-only ref", tc.raw)
		}
		if ref.Provider != tc.provider {
			t.Errorf("ParseURL(%q) provider = %q, want %q", tc.raw, ref.Provider, tc.provider)
		}
		if ref.URL == "" || ref.Repo == "" || ref.Number == 0 {
			t.Errorf("ParseURL(%q) = %+v, want canonical link-only ref", tc.raw, ref)
		}
	}
	// A spoofed GitLab host is not GitLab either.
	if ref, ok := ParseURL("https://gitlab.com.evil.example/group/repo/-/merge_requests/1"); ok && ref.Provider == GitLab {
		t.Errorf("spoofed GitLab host recognized as GitLab: %+v", ref)
	}
}

func TestParseURLConfiguredCodeupHost(t *testing.T) {
	SetCodeupHosts("codeup.corp.example")
	t.Cleanup(func() { SetCodeupHosts() })
	ref, ok := ParseURL("https://codeup.corp.example/org/repo/change/5")
	if !ok || ref.Provider != Codeup {
		t.Fatalf("configured Codeup host = %+v, %v", ref, ok)
	}
	if ref, ok := ParseURL("https://codeup.corp.example.evil.test/org/repo/change/5"); !ok || ref.Provider != Unknown {
		t.Fatalf("lookalike of configured host = %+v, %v", ref, ok)
	}
}

func TestParseRemoteAndRepoSlug(t *testing.T) {
	cases := []struct {
		remote   string
		provider ProviderID
		host     string
		repo     string
	}{
		{"https://github.com/acme/pay.git", GitHub, "github.com", "acme/pay"},
		{"git@github.com:acme/pay.git", GitHub, "github.com", "acme/pay"},
		{"ssh://git@gitlab.example.com:2222/group/sub/repo.git", GitLab, "gitlab.example.com", "group/sub/repo"},
		{"https://codeup.aliyun.com/org/repo.git", Codeup, "codeup.aliyun.com", "org/repo"},
		{"https://codeup.aliyun.com/org/team/repo.git", Codeup, "codeup.aliyun.com", "org/team/repo"},
		{"git@codeup.aliyun.com:org/team/repo.git", Codeup, "codeup.aliyun.com", "org/team/repo"},
	}
	for _, tc := range cases {
		ref, ok := ParseRemote(tc.remote)
		if !ok {
			t.Fatalf("ParseRemote(%q) failed", tc.remote)
		}
		if ref.Provider != tc.provider || ref.Host != tc.host || ref.Repo != tc.repo {
			t.Errorf("ParseRemote(%q) = %+v, want provider=%s host=%s repo=%s", tc.remote, ref, tc.provider, tc.host, tc.repo)
		}
	}
	ref, _ := ParseURL("https://codeup.aliyun.com/org/team/repo/change/128")
	if ref.RepoSlug() != "codeup.aliyun.com/org/team/repo" || ref.RepoShort() != "repo" {
		t.Errorf("repo helpers = %q / %q", ref.RepoSlug(), ref.RepoShort())
	}
	if ref.Key() != "codeup:codeup.aliyun.com/org/team/repo#128" {
		t.Errorf("key = %q", ref.Key())
	}
}

func TestNormalizeAndExtractPRURLs(t *testing.T) {
	text := "Opened https://codeup.aliyun.com/org/repo/change/12 and https://github.com/a/b/pull/7. Also `https://github.com/a/b/pull/99`."
	if got := NormalizePRURL("https://github.com/a/b/pull/7?foo=1#x"); got != "https://github.com/a/b/pull/7" {
		t.Errorf("NormalizePRURL = %q", got)
	}
	got := ExtractPRURLs(text)
	want := []string{
		"https://codeup.aliyun.com/org/repo/change/12",
		"https://github.com/a/b/pull/7",
		"https://github.com/a/b/pull/99",
	}
	if !slices.Equal(got, want) {
		t.Errorf("ExtractPRURLs = %v, want %v", got, want)
	}
	if got := NormalizePRURL("not a pr https://example.com/docs"); got != "" {
		t.Errorf("NormalizePRURL non-PR = %q", got)
	}
}

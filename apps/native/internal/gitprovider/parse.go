package gitprovider

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// codeupHostMu guards codeupExtraHosts, the configured Codeup API/web host
// (a Region instance, or a custom domain).
var (
	codeupHostMu      sync.RWMutex
	codeupExtraHosts  = map[string]bool{}
	defaultCodeupHost = "codeup.aliyun.com"
	regionHostSuffix  = ".devops.aliyuncs.com"
)

// SetCodeupHosts replaces the configured Codeup hosts recognized in links
// and remotes, in addition to codeup.aliyun.com and Region instance hosts.
// The Host's Git provider service calls it when its settings change.
func SetCodeupHosts(hosts ...string) {
	m := map[string]bool{}
	for _, h := range hosts {
		if h = normalizeHost(h); h != "" {
			m[h] = true
		}
	}
	codeupHostMu.Lock()
	codeupExtraHosts = m
	codeupHostMu.Unlock()
}

func normalizeHost(host string) string {
	host = strings.TrimSpace(strings.ToLower(host))
	if host == "" {
		return ""
	}
	if u, err := url.Parse("https://" + host); err == nil && u.Host != "" {
		return strings.ToLower(u.Host)
	}
	return host
}

func hostnameOf(host string) string {
	host = normalizeHost(host)
	if i := strings.LastIndexByte(host, ':'); i >= 0 && !strings.Contains(host[i:], "]") {
		return host[:i]
	}
	return host
}

// IsCodeupHost reports whether host belongs to Codeup: codeup.aliyun.com,
// a Region instance under devops.aliyuncs.com, or the configured host.
func IsCodeupHost(host string) bool {
	h := normalizeHost(host)
	if h == "" {
		return false
	}
	hn := hostnameOf(h)
	if h == defaultCodeupHost || hn == defaultCodeupHost {
		return true
	}
	if strings.HasSuffix(hn, regionHostSuffix) && len(hn) > len(regionHostSuffix) {
		return true
	}
	codeupHostMu.RLock()
	extra := codeupExtraHosts
	ok := extra[h] || extra[hn]
	codeupHostMu.RUnlock()
	return ok
}

// IsGitHubHost reports whether host is github.com or one of its subdomains.
func IsGitHubHost(host string) bool {
	hn := hostnameOf(host)
	return hn == "github.com" || strings.HasSuffix(hn, ".github.com")
}

// IsGitLabHost reports whether host is gitlab.com, one of its subdomains,
// or a host conventionally named gitlab.* (self-hosted GitLab).
func IsGitLabHost(host string) bool {
	hn := hostnameOf(host)
	return hn == "gitlab.com" || strings.HasSuffix(hn, ".gitlab.com") || strings.HasPrefix(hn, "gitlab.")
}

// ProviderForHost classifies a host, without a path. Self-hosted GitLab is
// only recognized from its /-/merge_requests/ path.
func ProviderForHost(host string) ProviderID {
	switch {
	case IsGitHubHost(host):
		return GitHub
	case IsGitLabHost(host):
		return GitLab
	case IsCodeupHost(host):
		return Codeup
	}
	return Unknown
}

var (
	// prURLFindRe finds candidate URLs in prose and messages.
	prURLFindRe = regexp.MustCompile("https?://[^\\s\"'<>`\\)\\]\\\\]+")
	// prPathRe matches the PR-like path suffixes of all three services and
	// the generic /pull/<n>, /merge_requests/<n> and /change/<n> forms.
	prPathRe = regexp.MustCompile(`(?i)^(.*?)/(?:-/)?(pull|merge_requests|change)/(\d+)(?:/.*)?$`)
)

// ParseURL parses a pull request URL. Links on services Droi cannot look
// up still parse, with Provider Unknown, so they show as Link only.
func ParseURL(raw string) (Ref, bool) {
	return ParseURLWith(raw, "")
}

// ParseURLWith parses raw, adding extraCodeupHosts to the configured Codeup
// hosts for this call.
func ParseURLWith(raw string, extraCodeupHosts ...string) (Ref, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Ref{}, false
	}
	// Accept a URL embedded in prose, as the old regex did.
	if !strings.HasPrefix(strings.ToLower(raw), "http://") && !strings.HasPrefix(strings.ToLower(raw), "https://") {
		m := prURLFindRe.FindString(raw)
		if m == "" {
			return Ref{}, false
		}
		raw = m
	}
	raw = strings.TrimRight(raw, ".,;:!?")
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Ref{}, false
	}
	host := strings.ToLower(u.Host)
	path := strings.TrimRight(u.EscapedPath(), "/")
	if path == "" {
		return Ref{}, false
	}
	// Work on the decoded path so %2F in repository paths is preserved as
	// part of the path, while matching the ASCII suffix.
	decodedPath, err := url.PathUnescape(path)
	if err != nil {
		decodedPath = path
	}
	idx := prPathRe.FindStringSubmatchIndex(decodedPath)
	if idx == nil {
		return Ref{}, false
	}
	repo := strings.Trim(decodedPath[idx[2]:idx[3]], "/")
	kind := strings.ToLower(decodedPath[idx[4]:idx[5]])
	number, _ := strconv.Atoi(decodedPath[idx[6]:idx[7]])
	if repo == "" || number <= 0 {
		return Ref{}, false
	}
	provider := classify(host, kind, extraCodeupHosts)
	// Canonical URL keeps the original path up to the PR number.
	canonPath := decodedPath[:idx[7]]
	canon := (&url.URL{Scheme: u.Scheme, Host: host, Path: canonPath}).String()
	return Ref{Provider: provider, Host: host, Repo: repo, Number: number, URL: canon}, true
}

// isSpoofHost reports a host that starts with a known service's domain and
// continues with another domain, such as github.com.evil.example.
func isSpoofHost(host string) bool {
	hn := hostnameOf(host)
	for _, brand := range []string{"github.com.", "gitlab.com.", "codeup.aliyun.com.", "devops.aliyuncs.com."} {
		if strings.HasPrefix(hn, brand) {
			return true
		}
	}
	return false
}

func classify(host, kind string, extraCodeupHosts []string) ProviderID {
	codeup := IsCodeupHost(host)
	for _, h := range extraCodeupHosts {
		if hn := normalizeHost(h); hn != "" && (host == hn || hostnameOf(host) == hostnameOf(hn)) {
			codeup = true
		}
	}
	if codeup {
		// On Codeup, /change/<n> is the current form and
		// /merge_requests/<n> the legacy one; /pull/<n> is not a Codeup
		// pull request path.
		if kind == "change" || kind == "merge_requests" {
			return Codeup
		}
		return Unknown
	}
	if isSpoofHost(host) {
		return Unknown
	}
	switch kind {
	case "pull":
		if IsGitHubHost(host) {
			return GitHub
		}
		return Unknown
	case "merge_requests":
		// GitLab, self-hosted or hosted; the /-/ form and the legacy form
		// both occur.
		return GitLab
	}
	return Unknown
}

// NormalizePRURL finds the first pull request URL in raw and returns its
// canonical form, or "" when raw has none.
func NormalizePRURL(raw string) string {
	if ref, ok := ParseURL(raw); ok {
		return ref.URL
	}
	// Try every URL in a longer text, as the old regex found one inside it.
	for _, m := range prURLFindRe.FindAllString(raw, -1) {
		if ref, ok := ParseURL(m); ok {
			return ref.URL
		}
	}
	return ""
}

// ExtractPRURLs returns the canonical pull request URLs in text, in order
// and without duplicates.
func ExtractPRURLs(text string) []string {
	if text == "" {
		return nil
	}
	matches := prURLFindRe.FindAllString(text, -1)
	var out []string
	for _, m := range matches {
		ref, ok := ParseURL(m)
		if !ok {
			continue
		}
		u := ref.URL
		dup := false
		for _, seen := range out {
			if seen == u {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, u)
		}
	}
	return out
}

// ParseRemote parses a Git remote (https, ssh or scp-like) into a Ref
// without a number. The provider is Unknown for a host Droi does not know.
func ParseRemote(remote string) (Ref, bool) {
	remote = strings.TrimSpace(remote)
	if remote == "" {
		return Ref{}, false
	}
	var host, path string
	if strings.Contains(remote, "://") {
		u, err := url.Parse(remote)
		if err != nil || u.Host == "" {
			return Ref{}, false
		}
		host = strings.ToLower(u.Hostname())
		path = u.Path
	} else {
		colon := strings.IndexByte(remote, ':')
		if colon <= 0 {
			return Ref{}, false
		}
		if at := strings.IndexByte(remote, '@'); at >= 0 && at < colon {
			remote = remote[at+1:]
			colon = strings.IndexByte(remote, ':')
		}
		host, path = remote[:colon], remote[colon+1:]
		host = strings.ToLower(strings.TrimSpace(host))
	}
	path = strings.Trim(path, "/")
	path = strings.TrimSuffix(path, ".git")
	path = strings.Trim(path, "/")
	if host == "" || path == "" {
		return Ref{}, false
	}
	return Ref{Provider: ProviderForHost(host), Host: host, Repo: path}, true
}

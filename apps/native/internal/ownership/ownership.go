// Package ownership normalizes repository identities and resolves which
// Workstream owns an inbound PR or branch event. It is Host-side logic: it does
// not depend on the UI, Daemon, or transcript files.
package ownership

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
)

const (
	// MaxEntries bounds the persisted PR ownership cache.
	MaxEntries = 1000
	// MaxPerWorkstream bounds one Workstream's PR ownership cache.
	MaxPerWorkstream = 200
)

// Reason codes recorded on routing decisions and delivery audit records.
const (
	ReasonPROwner              = "pr_owner"
	ReasonBranchOwner          = "branch_owner"
	ReasonOwnedBranchShared    = "owned_branch_shared"
	ReasonAmbiguousPROwner     = "ambiguous_pr_owner"
	ReasonAmbiguousBranchOwner = "ambiguous_branch_owner"
	ReasonNotOwned             = "not_owned"
	ReasonWorkstreamArchived   = "workstream_archived"
	ReasonOwnershipUnavailable = "ownership_unavailable"
)

// Ownership sources in the PR cache.
const (
	SourceTask     = "task"
	SourceReport   = "report"
	SourceReply    = "reply"
	SourceArtifact = "artifact"
	SourceBranch   = "branch"
)

// RepoRef is a repository identity shared with the automations package. A
// repository may be identified by its provider-native key (for example
// GitHub owner/repo or Codeup project id), by a normalized host/path URL
// slug, or both. RepoName alone never matches.
type RepoRef = automations.RepoRef

// Entry is one remembered PR ownership record.
type Entry struct {
	Repo           RepoRef `json:"repo"`
	PRNumber       int     `json:"number"`
	URL            string  `json:"url,omitempty"`
	WorkstreamID   string  `json:"workstreamId"`
	AgentSessionID string  `json:"agentSessionId,omitempty"`
	TaskID         string  `json:"taskId,omitempty"`
	Source         string  `json:"source,omitempty"`
	SourceBranch   string  `json:"sourceBranch,omitempty"`
	UpdatedAt      string  `json:"updatedAt,omitempty"`
}

// Decision is the Ownership Index's answer for one event. It describes at most
// one target; conflicts return Matched=false with an ambiguous reason code.
type Decision struct {
	Matched        bool
	WorkstreamID   string
	WorkstreamName string
	AgentSessionID string
	AgentName      string
	Reason         string
}

// PRLink is one PR URL found in text or a task link.
type PRLink struct {
	Repo   RepoRef
	Number int
	URL    string
	// Parser is the registered PRLinkParser that produced the link, empty for
	// the built-in GitHub, GitLab and Codeup rules.
	Parser string
}

var prURLRe = regexp.MustCompile(`(?i)https?://[^\s"<>)\]\\]+/(?:pull|merge_requests|change)/(\d+)`)

// ParsePRURL extracts a PR URL and its normalized repository from raw. It
// recognizes the built-in GitHub /pull/<n>, GitLab /-/merge_requests/<n> or
// /merge_requests/<n>, and Codeup /change/<n> links, then asks the registered
// PRLinkParsers.
func ParsePRURL(raw string) (RepoRef, int, bool) {
	if ref, n, ok := ParseBuiltinPRURL(raw); ok {
		return ref, n, true
	}
	if link, ok := parserPRLink(raw); ok {
		return link.Repo, link.Number, true
	}
	return RepoRef{}, 0, false
}

// ParseBuiltinPRURL extracts a PR URL using only the built-in GitHub, GitLab
// and Codeup rules.
func ParseBuiltinPRURL(raw string) (RepoRef, int, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return RepoRef{}, 0, false
	}
	m := prURLRe.FindString(raw)
	if m == "" {
		return RepoRef{}, 0, false
	}
	u, err := url.Parse(m)
	if err != nil {
		return RepoRef{}, 0, false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	p := strings.Trim(u.Path, "/")
	if host == "" || p == "" {
		return RepoRef{}, 0, false
	}
	lp := strings.ToLower(p)
	type marker struct {
		part, platform string
		codeup         bool
	}
	markers := []marker{
		{"/-/merge_requests/", "gitlab", false},
		{"/merge_requests/", "gitlab", false},
		{"/pull/", "github", false},
		{"/change/", "codeup", true},
	}
	for _, mk := range markers {
		i := strings.Index(lp, mk.part)
		if i <= 0 {
			continue
		}
		repoPath := strings.Trim(p[:i], "/")
		rest := p[i+len(mk.part):]
		numPart, _, _ := strings.Cut(rest, "/")
		n, err := strconv.Atoi(numPart)
		if err != nil || n <= 0 || repoPath == "" {
			return RepoRef{}, 0, false
		}
		repoPath = trimGitSuffix(repoPath)
		if repoPath == "" {
			return RepoRef{}, 0, false
		}
		ref := RepoRef{Platform: mk.platform, URLSlug: strings.ToLower(host + "/" + repoPath), Host: host}
		if !mk.codeup {
			ref.NativeKey = strings.ToLower(repoPath)
		}
		return ref, n, true
	}
	return RepoRef{}, 0, false
}

// PRLinkFromURL parses one PR URL into a PRLink with its canonical URL. It
// tries the built-in rules first, then the registered PRLinkParsers.
func PRLinkFromURL(raw string) (PRLink, bool) {
	if link, ok := BuiltinPRLinkFromURL(raw); ok {
		return link, true
	}
	return parserPRLink(raw)
}

// BuiltinPRLinkFromURL parses one PR URL using only the built-in GitHub,
// GitLab and Codeup rules.
func BuiltinPRLinkFromURL(raw string) (PRLink, bool) {
	raw = strings.TrimSpace(raw)
	m := prURLRe.FindString(raw)
	if m == "" {
		return PRLink{}, false
	}
	return builtinPRLinkFromMatch(m)
}

func builtinPRLinkFromMatch(m string) (PRLink, bool) {
	ref, n, ok := ParseBuiltinPRURL(m)
	if !ok {
		return PRLink{}, false
	}
	// Reconstruct the canonical URL from the match without query or fragment.
	if u, err := url.Parse(m); err == nil {
		u.RawQuery, u.Fragment = "", ""
		return PRLink{Repo: ref, Number: n, URL: strings.TrimRight(u.String(), "/")}, true
	}
	return PRLink{Repo: ref, Number: n, URL: m}, true
}

// RepoFromURL normalizes a repository root, clone URL, or PR URL to a RepoRef.
func RepoFromURL(raw string) (RepoRef, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return RepoRef{}, false
	}
	if ref, _, ok := ParsePRURL(raw); ok {
		return ref, true
	}
	u, ok := parseRemoteURL(raw)
	if !ok {
		return RepoRef{}, false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	p := strings.Trim(u.Path, "/")
	p = trimGitSuffix(p)
	if host == "" || p == "" {
		return RepoRef{}, false
	}
	return RepoRef{URLSlug: strings.ToLower(host + "/" + p), Host: host}, true
}

// RepoFromRemote normalizes a git remote URL (HTTPS, SSH, or scp-like).
func RepoFromRemote(raw string) (RepoRef, bool) {
	return RepoFromURL(raw)
}

func parseRemoteURL(raw string) (*url.URL, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, false
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" {
			return nil, false
		}
		return u, true
	}
	// scp-like syntax: [user@]host:path
	colon := strings.IndexByte(raw, ':')
	if colon <= 0 {
		return nil, false
	}
	hostPart := raw[:colon]
	if at := strings.LastIndexByte(hostPart, '@'); at >= 0 {
		hostPart = hostPart[at+1:]
	}
	hostPart = strings.TrimSpace(hostPart)
	p := strings.TrimSpace(raw[colon+1:])
	if hostPart == "" || p == "" || strings.ContainsAny(hostPart, "/\\") {
		return nil, false
	}
	return &url.URL{Host: hostPart, Path: p}, true
}

func trimGitSuffix(p string) string {
	p = strings.TrimRight(p, "/")
	if len(p) >= 4 && strings.EqualFold(p[len(p)-4:], ".git") {
		p = strings.TrimSuffix(p[:len(p)-4], "/")
	}
	return p
}

// ExtractPRLinks finds PR links in text and deduplicates them by repository
// and number. Fenced and inline code are ignored, matching the UI's PR panel.
// Built-in links come first, then the registered PRLinkParsers' links, capped
// at MaxExtractedPRLinks.
func ExtractPRLinks(text string) []PRLink {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	cleaned := stripInlineCode(stripFencedCode(text))
	var out []PRLink
	add := func(link PRLink) {
		if len(out) >= MaxExtractedPRLinks {
			return
		}
		for _, existing := range out {
			if existing.URL == link.URL || (existing.Number == link.Number && Matches(existing.Repo, link.Repo)) {
				return
			}
		}
		out = append(out, link)
	}
	for _, m := range prURLRe.FindAllString(cleaned, -1) {
		if link, ok := builtinPRLinkFromMatch(m); ok {
			add(link)
		}
	}
	for _, rp := range parserSnapshot() {
		if len(out) >= MaxExtractedPRLinks {
			break
		}
		for _, raw := range safeParserExtract(rp.parser, cleaned) {
			if len(out) >= MaxExtractedPRLinks {
				break
			}
			if link, ok := sanitizeParserPRLink(rp.name, raw); ok {
				add(link)
			}
		}
	}
	return out
}

func stripFencedCode(text string) string {
	lines := strings.Split(text, "\n")
	kept := make([]string, 0, len(lines))
	inFence := false
	var fenceChar byte
	fenceLen := 0
	for _, line := range lines {
		trimmed := strings.TrimLeft(strings.TrimSuffix(line, "\r"), " \t")
		if !inFence {
			if len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') {
				ch := trimmed[0]
				n := 0
				for n < len(trimmed) && trimmed[n] == ch {
					n++
				}
				if n >= 3 && !(ch == '`' && strings.ContainsRune(trimmed[n:], '`')) {
					inFence, fenceChar, fenceLen = true, ch, n
					continue
				}
			}
			kept = append(kept, line)
			continue
		}
		if len(trimmed) >= fenceLen && trimmed[0] == fenceChar {
			n := 0
			for n < len(trimmed) && trimmed[n] == fenceChar {
				n++
			}
			if n >= fenceLen && strings.Trim(trimmed[n:], " \t") == "" {
				inFence = false
			}
		}
	}
	return strings.Join(kept, "\n")
}

func stripInlineCode(text string) string {
	var b strings.Builder
	for i := 0; i < len(text); {
		if text[i] != '`' {
			b.WriteByte(text[i])
			i++
			continue
		}
		tickLen := 0
		for i+tickLen < len(text) && text[i+tickLen] == '`' {
			tickLen++
		}
		closed := false
		for j := i + tickLen; j < len(text); {
			if text[j] != '`' {
				j++
				continue
			}
			runLen := 0
			for j+runLen < len(text) && text[j+runLen] == '`' {
				runLen++
			}
			if runLen == tickLen {
				i = j + runLen
				closed = true
				break
			}
			j += runLen
		}
		if !closed {
			b.WriteString(text[i : i+tickLen])
			i += tickLen
		}
	}
	return b.String()
}

// EventRepo builds the normalized repository identity of an event from its
// platform, native Repo key, RepoURL, and PR URL.
func EventRepo(ev automations.WebhookEvent) (RepoRef, bool) {
	platform := strings.ToLower(strings.TrimSpace(ev.Platform))
	out := RepoRef{Platform: platform}
	repo := strings.TrimSpace(ev.Repo)
	if repo != "" {
		if strings.Contains(repo, "://") || strings.HasPrefix(repo, "git@") {
			if ref, ok := RepoFromRemote(repo); ok {
				out.URLSlug, out.Host = ref.URLSlug, ref.Host
			}
		} else {
			key := strings.ToLower(strings.Trim(repo, "/"))
			key = trimGitSuffix(key)
			switch platform {
			case "codeup":
				out.NativeKey = strings.ToLower(strings.TrimSpace(repo))
			case "github", "gitlab":
				out.NativeKey = key
			default:
				out.NativeKey = key
			}
		}
	}
	for _, raw := range []string{ev.RepoURL, ev.URL} {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if ref, _, ok := ParsePRURL(raw); ok {
			if out.URLSlug == "" {
				out.URLSlug, out.Host = ref.URLSlug, ref.Host
			}
			if out.Platform == "" {
				out.Platform = ref.Platform
			}
			if out.NativeKey == "" && ref.NativeKey != "" && (out.Platform == "" || ref.Platform == "" || out.Platform == ref.Platform) {
				out.NativeKey = ref.NativeKey
			}
		} else if ref, ok := RepoFromURL(raw); ok {
			if out.URLSlug == "" {
				out.URLSlug, out.Host = ref.URLSlug, ref.Host
			}
		}
	}
	if out.NativeKey == "" && out.URLSlug == "" {
		return RepoRef{}, false
	}
	return out, true
}

// Matches reports whether two RepoRefs identify the same repository using
// strong identities only: same-platform native keys, exact normalized URL
// slugs, or a slash-form native key matching a URL slug's repository path.
// RepoName is never consulted.
func Matches(a, b RepoRef) bool {
	return automations.RepoRefsMatch(a, b)
}

func normalizeRef(r RepoRef) RepoRef {
	return automations.NormalizeRepoRef(r)
}

package app

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/internal/ownership"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

const (
	prRefreshInterval = 15 * time.Second
	prRemoteCacheTTL  = 60 * time.Second
	prGHCacheTTL      = 60 * time.Second
	prGHTimeout       = 5 * time.Second
	maxPRGHConcurrent = 4
	maxPRLookups      = 20
)

// prLinkKind tells how a PR row's link was recognized.
type prLinkKind uint8

const (
	// prKindBuiltin is a built-in GitHub, GitLab or Codeup link.
	prKindBuiltin prLinkKind = iota
	// prKindCustom is an explicit task pr_url link that no built-in rule or
	// registered parser recognizes.
	prKindCustom
	// prKindParsed is a link normalized by a registered PRLinkParser.
	prKindParsed
)

// workstreamPR is one pull request associated with a Workstream agent.
type workstreamPR struct {
	URL        string
	RawURL     string // original link with query and fragment, when known
	Number     int
	Title      string
	State      string // "open", "draft", "merged", "closed"; "" when unknown
	SessionID  string
	AgentTitle string
	Branch     string
	// LinkOnly marks a link whose status the Daemon cannot resolve, such as a
	// Codeup /change/ link or an explicit custom task link: the row only opens
	// the URL and never asks the Daemon or gh for state.
	LinkOnly bool
	// trusted marks a PR from an explicit source (Agent artifact or task
	// pr_url link) rather than a URL quoted in an agent's prose.
	trusted bool
	// kind separates built-in links from custom task links and links a
	// registered PRLinkParser normalized.
	kind prLinkKind
	// Provider is the parser's platform label for prKindParsed rows.
	Provider string
}

// openURL is the link to open or copy: the original when known, else the
// canonical URL kept for deduplication.
func (pr workstreamPR) openURL() string {
	if pr.RawURL != "" {
		return pr.RawURL
	}
	return pr.URL
}

type prSnapshot struct {
	wsID    string
	list    []workstreamPR
	byAgent map[string][]workstreamPR
	have    bool
	reading bool
}

type prGHMeta struct {
	Checks    string // "pass", "fail", "pending"
	Review    string // "APPROVED", "CHANGES_REQUESTED", "REVIEW_REQUIRED"
	Mergeable string // "CONFLICTING", "MERGEABLE", "UNKNOWN"
	URL       string
	Number    int
	Title     string
	State     string // "open", "draft", "merged", "closed"; "" when not resolved
	Branch    string
	at        time.Time
}

// prGHQuery asks local gh for a GitHub PR by URL or, when URL is empty, the
// Pull Request whose head is Branch in Dir.
type prGHQuery struct {
	URL    string
	Branch string
	Dir    string
}

type prRemoteEntry struct {
	slugs map[string]bool
	at    time.Time
}

type prCache struct {
	wsID       string
	sig        string
	at         time.Time
	list       []workstreamPR
	byAgent    map[string][]workstreamPR
	remotes    map[string]prRemoteEntry
	ghMu       sync.Mutex
	gh         map[string]prGHMeta
	ghFetching map[string]bool
	have       bool
	reading    bool
	gen        uint64
	// view holds the PRs panel's search, filter and sort choices, kept
	// across panel switches and polls; lazily made.
	view *prViewFilter
}

// prViewFilter holds the PRs panel's search, filter and sort choices.
type prViewFilter struct {
	query  *ui.Signal[string]
	state  *ui.Signal[string]
	review *ui.Signal[string]
	checks *ui.Signal[string]
	sortBy *ui.Signal[string]
}

const (
	prFilterAll = "all"

	// prSortUpdated is the default order: the PR whose agent worked last
	// first. prSortCreated orders by when that agent started.
	prSortUpdated = "updated"
	prSortCreated = "created"
)

func (pc *prCache) filter() *prViewFilter {
	if pc.view == nil {
		pc.view = &prViewFilter{
			query:  ui.NewSignal(""),
			state:  ui.NewSignal(prFilterAll),
			review: ui.NewSignal(prFilterAll),
			checks: ui.NewSignal(prFilterAll),
			sortBy: ui.NewSignal(prSortUpdated),
		}
	}
	return pc.view
}

func (f *prViewFilter) reset() {
	f.query.Set("")
	f.state.Set(prFilterAll)
	f.review.Set(prFilterAll)
	f.checks.Set(prFilterAll)
}

// active reports whether the search field or any filter narrows the list.
func (f *prViewFilter) active() bool {
	return strings.TrimSpace(f.query.Get()) != "" || f.state.Get() != prFilterAll ||
		f.review.Get() != prFilterAll || f.checks.Get() != prFilterAll
}

// searchOnly reports whether only the search field narrows the list.
func (f *prViewFilter) searchOnly() bool {
	return strings.TrimSpace(f.query.Get()) != "" && f.state.Get() == prFilterAll &&
		f.review.Get() == prFilterAll && f.checks.Get() == prFilterAll
}

// prMatchesQuery reports whether pr matches the search: a part of its title,
// branch or agent name, or its whole number as 219 or #219.
func prMatchesQuery(pr workstreamPR, query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	for _, field := range []string{pr.Title, pr.Branch, pr.AgentTitle} {
		if strings.Contains(strings.ToLower(field), q) {
			return true
		}
	}
	if pr.Number > 0 {
		num := strconv.Itoa(pr.Number)
		if q == num || q == "#"+num {
			return true
		}
	}
	return false
}

func prMatchesState(pr workstreamPR, want string) bool {
	return want == "" || want == prFilterAll || pr.State == want
}

// prMatchesReview matches the gh review decision: approved, changes (changes
// requested) or pending (review required). A PR with no review decision
// known matches only All.
func prMatchesReview(meta prGHMeta, want string) bool {
	switch want {
	case "", prFilterAll:
		return true
	case "approved":
		return meta.Review == "APPROVED"
	case "changes":
		return meta.Review == "CHANGES_REQUESTED"
	case "pending":
		return meta.Review == "REVIEW_REQUIRED"
	}
	return true
}

// prMatchesChecks matches the gh checks state: pass, pending (running) or
// fail. A PR with no checks known matches only All.
func prMatchesChecks(meta prGHMeta, want string) bool {
	switch want {
	case "", prFilterAll:
		return true
	case "pass":
		return meta.Checks == "pass"
	case "pending":
		return meta.Checks == "pending"
	case "fail":
		return meta.Checks == "fail"
	}
	return true
}

// prOrderTimes are when a PR's agent started and last worked: the nearest
// timestamps a PR has to its creation and its update.
type prOrderTimes struct {
	created time.Time
	updated time.Time
}

func parseWorkstreamTime(raw string) time.Time {
	if raw == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t
	}
	return time.Time{}
}

// prOrderTimesOf reads the agent a PR belongs to: created when the agent
// started, updated at its last activity or last report.
func (a *App) prOrderTimesOf(wsID, sessionID string) prOrderTimes {
	if sessionID == "" {
		return prOrderTimes{}
	}
	w := a.findWorkstream(wsID)
	if w == nil {
		return prOrderTimes{}
	}
	for _, ag := range w.Agents {
		if ag.SessionID != sessionID && a.resolve(ag.SessionID) != a.resolve(sessionID) {
			continue
		}
		out := prOrderTimes{created: parseWorkstreamTime(ag.CreatedAt)}
		out.updated = parseWorkstreamTime(ag.LastActivityAt)
		if out.updated.IsZero() && ag.LastReport != nil {
			out.updated = parseWorkstreamTime(ag.LastReport.At)
		}
		return out
	}
	return prOrderTimes{}
}

// prFallbackOrder is the stable tie break when there is no time to compare:
// the highest number first, then title, then URL.
func prFallbackOrder(x, y workstreamPR) int {
	if c := cmp.Compare(y.Number, x.Number); c != 0 {
		return c
	}
	if c := cmp.Compare(y.Title, x.Title); c != 0 {
		return c
	}
	return cmp.Compare(x.URL, y.URL)
}

// sortPRs orders the PRs by the chosen sort, with prFallbackOrder keeping the
// order stable where no time is known.
func sortPRs(list []workstreamPR, sortBy string, times func(workstreamPR) prOrderTimes) []workstreamPR {
	out := slices.Clone(list)
	slices.SortStableFunc(out, func(x, y workstreamPR) int {
		tx, ty := times(x), times(y)
		var a, b time.Time
		if sortBy == prSortCreated {
			a, b = tx.created, ty.created
		} else {
			a, b = tx.updated, ty.updated
		}
		switch {
		case a.Equal(b):
			return prFallbackOrder(x, y)
		case a.After(b):
			return -1
		default:
			return 1
		}
	})
	return out
}

func (pc *prCache) remoteSlugs(dir string, now time.Time) map[string]bool {
	if dir == "" {
		return nil
	}
	if ent, ok := pc.remotes[dir]; ok && now.Sub(ent.at) < prRemoteCacheTTL {
		return ent.slugs
	}
	slugs := gitRemoteSlugs(dir)
	if pc.remotes == nil {
		pc.remotes = map[string]prRemoteEntry{}
	}
	pc.remotes[dir] = prRemoteEntry{slugs: slugs, at: now}
	return slugs
}

var prURLRe = regexp.MustCompile(`https?://[^\s"<>)\]\\]+/(?:pull|merge_requests|change)/(\d+)`)

func normalizePRURL(raw string) string {
	m := prURLRe.FindString(raw)
	if m == "" {
		return ""
	}
	u, err := url.Parse(m)
	if err != nil {
		return m
	}
	u.RawQuery, u.Fragment = "", ""
	return strings.TrimRight(u.String(), "/")
}

func prNumberFromURL(raw string) int {
	m := prURLRe.FindStringSubmatch(normalizePRURL(raw))
	if len(m) < 2 {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

func prRepoSlug(raw string) string {
	norm := normalizePRURL(raw)
	if norm == "" {
		return ""
	}
	u, err := url.Parse(norm)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	p := strings.Trim(u.Path, "/")
	lp := strings.ToLower(p)
	var repo string
	switch {
	case strings.Index(lp, "/pull/") > 0:
		repo = p[:strings.Index(lp, "/pull/")]
	case strings.Index(lp, "/-/merge_requests/") > 0:
		repo = p[:strings.Index(lp, "/-/merge_requests/")]
	case strings.Index(lp, "/merge_requests/") > 0:
		repo = p[:strings.Index(lp, "/merge_requests/")]
	case strings.Index(lp, "/change/") > 0:
		repo = p[:strings.Index(lp, "/change/")]
	}
	repo = strings.Trim(repo, "/")
	if host == "" || repo == "" {
		return ""
	}
	return strings.ToLower(host + "/" + repo)
}

func prRepoShort(raw string) string {
	slug := prRepoSlug(raw)
	if slug == "" {
		return ""
	}
	if _, repo, ok := strings.Cut(slug, "/"); ok && repo != "" {
		return repo
	}
	return slug
}

// prLinkKey is the canonical key used to merge and dedupe a PR link: the
// built-in canonical URL when a built-in rule matches, else the clean http(s)
// link without its fragment or trailing slash.
func prLinkKey(raw string) string {
	if norm := normalizePRURL(raw); norm != "" {
		return norm
	}
	clean, ok := ownership.CleanHTTPURL(raw)
	if !ok {
		return ""
	}
	u, err := url.Parse(clean)
	if err != nil {
		return ""
	}
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/")
}

func prLinkHost(raw string) string {
	clean, ok := ownership.CleanHTTPURL(raw)
	if !ok {
		return ""
	}
	u, err := url.Parse(clean)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// cleanLinkLabel makes a task link's Label single-line and bounded.
func cleanLinkLabel(raw string) string {
	var b strings.Builder
	space := false
	for _, r := range raw {
		if unicode.IsSpace(r) {
			space = b.Len() > 0
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if runes := []rune(out); len(runes) > 200 {
		out = strings.TrimSpace(string(runes[:200]))
	}
	return out
}

// prProviderLabel is the display name of a parsed link's platform.
func prProviderLabel(platform string) string {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "":
		return ""
	case "github":
		return L("GitHub")
	case "gitlab":
		return L("GitLab")
	case "codeup":
		return L("Codeup")
	default:
		return cleanLinkLabel(platform)
	}
}

func prHostInRemotes(host string, remotes map[string]bool) bool {
	if host == "" {
		return false
	}
	for slug := range remotes {
		if h, _, ok := strings.Cut(slug, "/"); ok && h == host {
			return true
		}
	}
	return false
}

// prParserRepoMatch checks a parser link's repository against the Workstream's
// remotes: a URL slug must match a remote slug, else a host must match a remote
// host. sameHost reports whether the parser link names a repository on a host
// the Workstream already uses. Without remotes every parser link is allowed.
func prParserRepoMatch(repo ownership.RepoRef, remotes map[string]bool) (allowed, sameHost bool) {
	if len(remotes) == 0 {
		return true, false
	}
	if slug := strings.Trim(strings.ToLower(strings.TrimSpace(repo.URLSlug)), "/"); slug != "" {
		if remotes[slug] {
			return true, true
		}
		if host, _, ok := strings.Cut(slug, "/"); ok && prHostInRemotes(host, remotes) {
			return false, true
		}
		if prHostInRemotes(strings.ToLower(strings.TrimSpace(repo.Host)), remotes) {
			return false, true
		}
		return false, false
	}
	if host := strings.ToLower(strings.TrimSpace(repo.Host)); host != "" {
		if prHostInRemotes(host, remotes) {
			return true, true
		}
		return false, false
	}
	return false, true
}

func prDisplayURL(raw string) string {
	key := prLinkKey(raw)
	if key == "" {
		return ""
	}
	key = strings.TrimPrefix(key, "https://")
	return strings.TrimPrefix(key, "http://")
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
				rest := trimmed[n:]
				if n >= 3 && !(ch == '`' && strings.ContainsRune(rest, '`')) {
					inFence = true
					fenceChar = ch
					fenceLen = n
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
	b.Grow(len(text))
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

func stripMarkdownCode(text string) string {
	return stripInlineCode(stripFencedCode(text))
}

func extractPRURLs(text string) []string {
	if text == "" {
		return nil
	}
	cleaned := stripMarkdownCode(text)
	matches := prURLRe.FindAllString(cleaned, -1)
	if len(matches) == 0 {
		return nil
	}
	var out []string
	for _, m := range matches {
		if norm := normalizePRURL(m); norm != "" && !slices.Contains(out, norm) {
			out = append(out, norm)
		}
	}
	return out
}

func findGitConfigPaths(dir string) []string {
	if dir == "" {
		return nil
	}
	cur := filepath.Clean(dir)
	for {
		dotGit := filepath.Join(cur, ".git")
		info, err := os.Stat(dotGit)
		if err == nil {
			if info.IsDir() {
				return []string{filepath.Join(dotGit, "config")}
			}
			b, rerr := os.ReadFile(dotGit)
			if rerr != nil {
				return nil
			}
			var gitdir string
			for _, line := range strings.Split(string(b), "\n") {
				line = strings.TrimSpace(line)
				if len(line) >= len("gitdir:") && strings.EqualFold(line[:len("gitdir:")], "gitdir:") {
					gitdir = strings.TrimSpace(line[len("gitdir:"):])
					break
				}
			}
			if gitdir == "" {
				return nil
			}
			if !filepath.IsAbs(gitdir) {
				gitdir = filepath.Join(cur, gitdir)
			}
			var paths []string
			if cb, cerr := os.ReadFile(filepath.Join(gitdir, "commondir")); cerr == nil {
				common := strings.TrimSpace(string(cb))
				if common != "" {
					if !filepath.IsAbs(common) {
						common = filepath.Join(gitdir, common)
					}
					paths = append(paths, filepath.Join(common, "config"))
				}
			}
			paths = append(paths, filepath.Join(gitdir, "config"))
			return paths
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return nil
}

func stripGitConfigComment(line string) string {
	inQuote := false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '"':
			inQuote = !inQuote
		case '#', ';':
			if !inQuote {
				return line[:i]
			}
		}
	}
	return line
}

func parseGitConfigRemotes(data string) []string {
	var urls []string
	inRemote := false
	for _, rawLine := range strings.Split(data, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(rawLine, "\r"))
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' && line[len(line)-1] == ']' {
			inner := strings.TrimSpace(line[1 : len(line)-1])
			inRemote = len(inner) > len("remote") &&
				strings.EqualFold(inner[:len("remote")], "remote") &&
				(inner[len("remote")] == ' ' || inner[len("remote")] == '\t' || inner[len("remote")] == '"')
			continue
		}
		if !inRemote {
			continue
		}
		line = strings.TrimSpace(stripGitConfigComment(line))
		key, val, ok := strings.Cut(line, "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(key), "url") {
			continue
		}
		val = strings.TrimSpace(val)
		val = strings.Trim(val, `"'`)
		if val != "" {
			urls = append(urls, val)
		}
	}
	return urls
}

func normalizeGitRemoteSlug(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil {
			return ""
		}
		host := strings.ToLower(u.Hostname())
		p := strings.Trim(u.Path, "/")
		p = strings.TrimSuffix(p, ".git")
		p = strings.Trim(p, "/")
		if host == "" || p == "" {
			return ""
		}
		return strings.ToLower(host + "/" + p)
	}
	colon := strings.IndexByte(raw, ':')
	if colon <= 0 {
		return ""
	}
	if at := strings.IndexByte(raw, '@'); at >= 0 && at < colon {
		raw = raw[at+1:]
		colon = strings.IndexByte(raw, ':')
	}
	host, p, ok := strings.Cut(raw, ":")
	if !ok {
		return ""
	}
	host = strings.ToLower(strings.TrimSpace(host))
	p = strings.Trim(strings.TrimSpace(p), "/")
	p = strings.TrimSuffix(p, ".git")
	p = strings.Trim(p, "/")
	if host == "" || p == "" {
		return ""
	}
	return strings.ToLower(host + "/" + p)
}

func gitRemoteSlugs(dir string) map[string]bool {
	paths := findGitConfigPaths(dir)
	if len(paths) == 0 {
		return nil
	}
	var slugs map[string]bool
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		for _, u := range parseGitConfigRemotes(string(b)) {
			if slug := normalizeGitRemoteSlug(u); slug != "" {
				if slugs == nil {
					slugs = map[string]bool{}
				}
				slugs[slug] = true
			}
		}
	}
	return slugs
}

// gitDirOf returns the .git directory of dir, following a worktree's gitdir
// pointer file, or "" when dir is not in a Git working tree.
func gitDirOf(dir string) string {
	if dir == "" {
		return ""
	}
	dotGit := filepath.Join(dir, ".git")
	info, err := os.Stat(dotGit)
	if err != nil {
		return ""
	}
	if info.IsDir() {
		return dotGit
	}
	b, err := os.ReadFile(dotGit)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if len(line) >= len("gitdir:") && strings.EqualFold(line[:len("gitdir:")], "gitdir:") {
			gitdir := strings.TrimSpace(line[len("gitdir:"):])
			if gitdir == "" {
				return ""
			}
			if !filepath.IsAbs(gitdir) {
				gitdir = filepath.Join(dir, gitdir)
			}
			return gitdir
		}
	}
	return ""
}

func gitCommonDir(gitDir string) string {
	if b, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil {
		common := strings.TrimSpace(string(b))
		if common != "" {
			if !filepath.IsAbs(common) {
				common = filepath.Join(gitDir, common)
			}
			return common
		}
	}
	return gitDir
}

// worktreeHeadBranch reads the checked-out branch of dir's worktree from
// .git/HEAD without running git. It returns "" for a detached HEAD.
func worktreeHeadBranch(dir string) string {
	gitDir := gitDirOf(dir)
	if gitDir == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(b))
	ref, ok := strings.CutPrefix(line, "ref:")
	if !ok {
		return ""
	}
	ref = strings.TrimSpace(ref)
	name, ok := strings.CutPrefix(ref, "refs/heads/")
	if !ok {
		return ""
	}
	return strings.TrimSpace(name)
}

// gitDefaultBranch reads origin's default branch from refs/remotes/origin/HEAD,
// which is a symlink in some checkouts and a ref file in others.
func gitDefaultBranch(dir string) string {
	gitDir := gitDirOf(dir)
	if gitDir == "" {
		return ""
	}
	for _, gd := range []string{gitDir, gitCommonDir(gitDir)} {
		p := filepath.Join(gd, "refs", "remotes", "origin", "HEAD")
		if target, err := os.Readlink(p); err == nil {
			target = strings.TrimSpace(target)
			if name, ok := strings.CutPrefix(target, "refs/remotes/origin/"); ok {
				return name
			}
		}
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		line := strings.TrimSpace(string(b))
		line = strings.TrimSpace(strings.TrimPrefix(line, "ref:"))
		if name, ok := strings.CutPrefix(line, "refs/remotes/origin/"); ok {
			return name
		}
	}
	return ""
}

func isLikelyDefaultBranch(dir, branch string) bool {
	if branch == "" {
		return true
	}
	if branch == "main" || branch == "master" {
		return true
	}
	return branch == gitDefaultBranch(dir)
}

// agentCurrentBranch is the branch an agent's worktree is on now, falling back
// to the recorded ag.Branch. Agents can switch branches from inside their
// worktree while the Host record still names the old one.
func agentCurrentBranch(ag gateway.WorkstreamAgent, cwd string) string {
	if ag.WorktreePath != "" {
		if b := worktreeHeadBranch(ag.WorktreePath); b != "" {
			return b
		}
	} else if ag.Branch != "" && cwd != "" {
		if b := worktreeHeadBranch(cwd); b != "" {
			return b
		}
	}
	return ag.Branch
}

type prQueryPlan struct {
	sig      string
	subjects []protocol.DaemonPullRequestSubject
	fallback []workstreamPR
	agents   map[string]prAgentMeta
}

type prAgentMeta struct {
	tab    string
	title  string
	branch string
	cwd    string
}

// prTasks is the Workstream's cached task list, in the same thread the PR
// plan runs. A caller that renders reactively reads tasksSig first so a task
// update reloads the plan.
func (a *App) prTasks(wsID string) []gateway.WorkstreamTask {
	ws := &a.workstreams
	ws.ensure()
	if ws.tasks.wsID != wsID || !ws.tasks.have {
		return nil
	}
	return ws.tasks.list
}

func (a *App) prPlanSignature(wsID string, w *gateway.Workstream, listed []sessions.Summary) string {
	if w == nil {
		return ""
	}
	var sigParts []string
	sigParts = append(sigParts, wsID)
	for _, ag := range w.Agents {
		sid := a.resolve(ag.SessionID)
		cwd := cmp.Or(ag.WorktreePath, w.Workspace)
		branch := agentCurrentBranch(ag, cwd)
		reportAt := ""
		if ag.LastReport != nil {
			reportAt = ag.LastReport.At
		}
		sigParts = append(sigParts, "a:"+ag.SessionID+":"+sid+":"+ag.ArchivedAt+":"+ag.LastActivityAt+":"+reportAt)
		if ag.Branch != "" || branch != "" || cwd != "" {
			sigParts = append(sigParts, "b:"+sid+":"+ag.Branch+":"+branch)
		}
		ids := []string{sid}
		if ag.SessionID != "" && ag.SessionID != sid {
			ids = append(ids, ag.SessionID)
		}
		for _, id := range ids {
			if id == "" {
				continue
			}
			if sum := findSummary(listed, id); sum != nil {
				for _, art := range sum.Artifacts {
					if art.Kind == string(protocol.SessionArtifactKindPullRequest) {
						if key := prLinkKey(art.URL); key != "" {
							sigParts = append(sigParts, "u:"+sid+":"+key)
						}
					}
				}
			}
		}
		if ag.LastReport != nil {
			for _, link := range ownership.ExtractPRLinks(ag.LastReport.Text) {
				if key := prLinkKey(link.URL); key != "" {
					sigParts = append(sigParts, "u:"+sid+":"+key)
				}
			}
		}
	}
	for _, tk := range a.prTasks(wsID) {
		for _, ln := range tk.Links {
			if ln.Type != "pr_url" && ln.Type != "pr" {
				continue
			}
			if key := prLinkKey(ln.Value); key != "" {
				sigParts = append(sigParts, "t:"+key+":"+cleanLinkLabel(ln.Label))
			}
		}
	}
	return strings.Join(sigParts, "|")
}

// prRecordSignature is the PR query plan's reactive inputs from the
// Workstream record, the listed Sessions and the tasks, without reading
// local Git files. watchWorkstreamPRs watches it so working/waiting
// activity alone does not rebuild the plan; the refresh timer still probes
// worktree branches and remotes.
func (a *App) prRecordSignature(wsID string, w *gateway.Workstream, listed []sessions.Summary) string {
	if w == nil {
		return ""
	}
	wanted := make(map[string]bool, len(w.Agents)*2)
	for _, ag := range w.Agents {
		sid := a.resolve(ag.SessionID)
		if sid != "" {
			wanted[sid] = true
		}
		if ag.SessionID != "" && ag.SessionID != sid {
			wanted[ag.SessionID] = true
		}
	}
	artifacts := make(map[string][]sessions.Artifact, len(wanted))
	for i := range listed {
		id := listed[i].SessionID
		if !wanted[id] {
			continue
		}
		for _, art := range listed[i].Artifacts {
			if art.Kind == string(protocol.SessionArtifactKindPullRequest) {
				artifacts[id] = append(artifacts[id], art)
			}
		}
	}
	var b strings.Builder
	b.WriteString(wsID)
	b.WriteString("|w:" + w.Workspace)
	for _, ag := range w.Agents {
		sid := a.resolve(ag.SessionID)
		b.WriteString("|a:" + ag.SessionID + ":" + sid + ":" + ag.Title + ":" + ag.ArchivedAt + ":" + ag.LastActivityAt)
		b.WriteString("|c:" + ag.WorktreePath + ":" + ag.Branch)
		if ag.LastReport != nil {
			b.WriteString("|r:" + ag.LastReport.At)
			for _, link := range ownership.ExtractPRLinks(ag.LastReport.Text) {
				if key := prLinkKey(link.URL); key != "" {
					b.WriteString("|ru:" + key)
				}
			}
		}
		ids := []string{sid}
		if ag.SessionID != "" && ag.SessionID != sid {
			ids = append(ids, ag.SessionID)
		}
		for _, id := range ids {
			if id == "" {
				continue
			}
			for _, art := range artifacts[id] {
				if key := prLinkKey(art.URL); key != "" {
					b.WriteString("|u:" + sid + ":" + key + ":" + art.Title)
				}
			}
		}
	}
	for _, tk := range a.prTasks(wsID) {
		b.WriteString("|t:" + tk.ID)
		for _, ln := range tk.Links {
			b.WriteString("|l:" + ln.Type + ":" + ln.Value + ":" + ln.Label)
		}
		for _, fk := range []string{"owner_agent", "assignee"} {
			if v, ok := tk.Fields[fk].(string); ok {
				b.WriteString("|f:" + fk + ":" + v)
			}
		}
	}
	return b.String()
}

func (a *App) buildPRQueryPlan(wsID string, w *gateway.Workstream, listed []sessions.Summary) prQueryPlan {
	return a.buildPRQueryPlanWith(wsID, w, listed, gitRemoteSlugs)
}

func (a *App) buildPRQueryPlanWith(wsID string, w *gateway.Workstream, listed []sessions.Summary, fetchRemotes func(string) map[string]bool) prQueryPlan {
	plan := prQueryPlan{agents: map[string]prAgentMeta{}}
	if w == nil {
		return plan
	}
	remotesByDir := map[string]map[string]bool{}
	remotesFor := func(dir string) map[string]bool {
		if dir == "" {
			return nil
		}
		if r, ok := remotesByDir[dir]; ok {
			return r
		}
		r := fetchRemotes(dir)
		remotesByDir[dir] = r
		return r
	}
	var sigParts []string
	sigParts = append(sigParts, wsID)
	seenURL := map[string]bool{}
	type candidatePR struct {
		url      string
		rawURL   string
		title    string
		number   int
		trusted  bool
		kind     prLinkKind
		provider string
	}
	for _, ag := range w.Agents {
		sid := a.resolve(ag.SessionID)
		title := trimOr(ag.Title, L("Agent"))
		cwd := cmp.Or(ag.WorktreePath, w.Workspace)
		repoDir := cmp.Or(w.Workspace, ag.WorktreePath)
		remotes := remotesFor(repoDir)
		branch := agentCurrentBranch(ag, cwd)
		meta := prAgentMeta{tab: ag.SessionID, title: title, branch: branch, cwd: cwd}
		plan.agents[ag.SessionID] = meta
		plan.agents[sid] = meta
		reportAt := ""
		if ag.LastReport != nil {
			reportAt = ag.LastReport.At
		}
		sigParts = append(sigParts, "a:"+ag.SessionID+":"+sid+":"+ag.ArchivedAt+":"+ag.LastActivityAt+":"+reportAt)
		if ag.Branch != "" || branch != "" || cwd != "" {
			sub, err := protocol.NewDaemonPullRequestSubject(protocol.DaemonPullRequestSubjectBranch{
				Kind:      protocol.DaemonPullRequestSubjectKindBranch,
				SessionID: sid,
				Cwd:       cwd,
			})
			if err == nil {
				plan.subjects = append(plan.subjects, sub)
				sigParts = append(sigParts, "b:"+sid+":"+ag.Branch+":"+branch)
			}
		}
		var candidates []candidatePR
		addCandidate := func(c candidatePR) {
			key := prLinkKey(c.url)
			if key == "" {
				return
			}
			c.url = key
			raw := strings.TrimSpace(c.rawURL)
			if raw == "" {
				raw = key
			}
			c.rawURL = raw
			if c.kind == prKindBuiltin {
				if len(remotes) > 0 {
					if slug := prRepoSlug(key); slug == "" || !remotes[slug] {
						return
					}
				}
				if c.number == 0 {
					c.number = prNumberFromURL(key)
				}
			}
			for i := range candidates {
				if candidates[i].url != key {
					continue
				}
				if candidates[i].title == "" && c.title != "" {
					candidates[i].title = c.title
				}
				if candidates[i].rawURL == key && raw != key {
					candidates[i].rawURL = raw
				}
				if c.trusted {
					candidates[i].trusted = true
				}
				if c.number != 0 && candidates[i].number == 0 {
					candidates[i].number = c.number
				}
				if c.kind != prKindBuiltin {
					candidates[i].kind = c.kind
					if candidates[i].provider == "" {
						candidates[i].provider = c.provider
					}
				}
				return
			}
			candidates = append(candidates, c)
		}
		ids := []string{sid}
		if ag.SessionID != "" && ag.SessionID != sid {
			ids = append(ids, ag.SessionID)
		}
		for _, id := range ids {
			if id == "" {
				continue
			}
			if sum := findSummary(listed, id); sum != nil {
				for _, art := range sum.Artifacts {
					if art.Kind != string(protocol.SessionArtifactKindPullRequest) {
						continue
					}
					if link, ok := ownership.BuiltinPRLinkFromURL(art.URL); ok {
						addCandidate(candidatePR{url: link.URL, rawURL: art.URL, title: art.Title, trusted: true})
						continue
					}
					if link, ok := ownership.PRLinkFromURL(art.URL); ok && link.Parser != "" {
						if allowed, _ := prParserRepoMatch(link.Repo, remotes); !allowed {
							continue
						}
						addCandidate(candidatePR{
							url: link.URL, rawURL: art.URL, title: art.Title, number: link.Number,
							trusted: true, kind: prKindParsed, provider: prProviderLabel(link.Repo.Platform),
						})
					}
				}
			}
		}
		if ag.LastReport != nil {
			for _, link := range ownership.ExtractPRLinks(ag.LastReport.Text) {
				if link.Parser != "" {
					if allowed, _ := prParserRepoMatch(link.Repo, remotes); !allowed {
						continue
					}
					addCandidate(candidatePR{
						url: link.URL, rawURL: link.URL, number: link.Number,
						kind: prKindParsed, provider: prProviderLabel(link.Repo.Platform),
					})
					continue
				}
				addCandidate(candidatePR{url: link.URL, rawURL: link.URL})
			}
		}
		for _, cand := range candidates {
			if seenURL[cand.url] {
				continue
			}
			linkOnly := cand.kind != prKindBuiltin || !isPRStatusURL(cand.url)
			if cand.kind == prKindBuiltin && linkOnly && !cand.trusted && !isCodeupURL(cand.url) && len(remotes) == 0 {
				continue
			}
			seenURL[cand.url] = true
			plan.fallback = append(plan.fallback, workstreamPR{
				URL:        cand.url,
				RawURL:     cand.rawURL,
				Number:     cand.number,
				Title:      cand.title,
				LinkOnly:   linkOnly,
				SessionID:  ag.SessionID,
				AgentTitle: title,
				trusted:    cand.trusted,
				kind:       cand.kind,
				Provider:   cand.provider,
			})
			if cand.kind != prKindBuiltin || linkOnly {
				sigParts = append(sigParts, "u:"+sid+":"+cand.url)
				continue
			}
			sub, err := protocol.NewDaemonPullRequestSubject(protocol.DaemonPullRequestSubjectURL{
				Kind:      protocol.DaemonPullRequestSubjectKindURL,
				SessionID: sid,
				Cwd:       cwd,
				URL:       cand.url,
			})
			if err == nil {
				plan.subjects = append(plan.subjects, sub)
				sigParts = append(sigParts, "u:"+sid+":"+cand.url)
			}
		}
	}
	// Task pr_url links are explicit, trusted Workstream-level sources.
	// Built-in links still pass the same remote check as agent candidates: a
	// link to another repository on a known Git host stays excluded, while a
	// link to another host, a registered parser's link or any other clean
	// http(s) link stays as a neutral Link only row.
	taskRemotes := remotesFor(w.Workspace)
	taskOwner := func(tk gateway.WorkstreamTask) (tabID, sid, title string) {
		match := func(v string) (string, string, string) {
			if v == "" {
				return "", "", ""
			}
			for _, ag := range w.Agents {
				resolved := a.resolve(ag.SessionID)
				if ag.SessionID == v || resolved == v || (ag.Title != "" && strings.EqualFold(ag.Title, v)) {
					return ag.SessionID, resolved, trimOr(ag.Title, L("Agent"))
				}
			}
			return "", "", ""
		}
		for _, ln := range tk.Links {
			if ln.Type != "session" && ln.Type != "session_id" {
				continue
			}
			if tab, sid, title := match(ln.Value); tab != "" {
				return tab, sid, title
			}
		}
		for _, fk := range []string{"owner_agent", "assignee"} {
			if v, ok := tk.Fields[fk].(string); ok && v != "" {
				if tab, sid, title := match(v); tab != "" {
					return tab, sid, title
				}
			}
		}
		return "", "", ""
	}
	for _, tk := range a.prTasks(wsID) {
		var ownerTab, ownerSID, ownerTitle string
		ownerResolved := false
		for _, ln := range tk.Links {
			if ln.Type != "pr_url" && ln.Type != "pr" {
				continue
			}
			raw := strings.TrimSpace(ln.Value)
			cleanURL, ok := ownership.CleanHTTPURL(raw)
			if !ok {
				continue
			}
			label := cleanLinkLabel(ln.Label)
			cand := candidatePR{rawURL: raw, trusted: true, title: label}
			if link, ok := ownership.BuiltinPRLinkFromURL(cleanURL); ok {
				key := prLinkKey(link.URL)
				if key == "" {
					continue
				}
				matchedRemote := len(taskRemotes) == 0
				if !matchedRemote {
					if slug := prRepoSlug(key); slug != "" && taskRemotes[slug] {
						matchedRemote = true
					} else if prHostInRemotes(prLinkHost(key), taskRemotes) {
						continue
					}
				}
				cand.url = key
				cand.number = link.Number
				if matchedRemote {
					cand.kind = prKindBuiltin
					cand.title = ""
				} else {
					cand.kind = prKindCustom
				}
			} else if link, ok := ownership.PRLinkFromURL(cleanURL); ok && link.Parser != "" {
				allowed, sameHost := prParserRepoMatch(link.Repo, taskRemotes)
				if !allowed && sameHost {
					continue
				}
				cand.url = link.URL
				cand.number = link.Number
				if allowed {
					cand.kind = prKindParsed
					cand.provider = prProviderLabel(link.Repo.Platform)
				} else {
					// The parser assigns this link to a different host than the
					// Workstream's remotes: keep the explicit task link as a
					// neutral Link only row without that repository identity.
					cand.kind = prKindCustom
				}
			} else {
				cand.url = cleanURL
				cand.kind = prKindCustom
			}
			key := prLinkKey(cand.url)
			if key == "" {
				continue
			}
			cand.url = key
			sigParts = append(sigParts, "t:"+key+":"+label)
			if seenURL[key] {
				for i := range plan.fallback {
					if plan.fallback[i].URL != key {
						continue
					}
					plan.fallback[i].trusted = true
					if plan.fallback[i].RawURL == key && raw != key {
						plan.fallback[i].RawURL = raw
					}
					if plan.fallback[i].Title == "" && cand.title != "" {
						plan.fallback[i].Title = cand.title
					}
					if cand.number != 0 && plan.fallback[i].Number == 0 {
						plan.fallback[i].Number = cand.number
					}
					if cand.kind != prKindBuiltin && cand.kind != plan.fallback[i].kind {
						plan.fallback[i].kind = cand.kind
						plan.fallback[i].LinkOnly = true
						if plan.fallback[i].Provider == "" {
							plan.fallback[i].Provider = cand.provider
						}
					}
					break
				}
				continue
			}
			if !ownerResolved {
				ownerTab, ownerSID, ownerTitle = taskOwner(tk)
				ownerResolved = true
			}
			seenURL[key] = true
			linkOnly := cand.kind != prKindBuiltin || !isPRStatusURL(key)
			plan.fallback = append(plan.fallback, workstreamPR{
				URL:        key,
				RawURL:     raw,
				Number:     cand.number,
				Title:      cand.title,
				LinkOnly:   linkOnly,
				SessionID:  ownerTab,
				AgentTitle: ownerTitle,
				trusted:    true,
				kind:       cand.kind,
				Provider:   cand.provider,
			})
			if linkOnly {
				continue
			}
			sub, err := protocol.NewDaemonPullRequestSubject(protocol.DaemonPullRequestSubjectURL{
				Kind:      protocol.DaemonPullRequestSubjectKindURL,
				SessionID: ownerSID,
				Cwd:       w.Workspace,
				URL:       key,
			})
			if err == nil {
				plan.subjects = append(plan.subjects, sub)
				sigParts = append(sigParts, "u:"+ownerSID+":"+key)
			}
		}
	}
	plan.sig = strings.Join(sigParts, "|")
	return plan
}

// watchWorkstreamPRs drives PR resolution reactively while an Agents or PRs
// tab is mounted, refreshing when the query plan changes or every prRefreshInterval.
func (a *App) watchWorkstreamPRs(wsID string) {
	c := ui.Current()
	ws := &a.workstreams
	ws.ensure()

	ui.Watch(func() bool {
		return a.workstreamReactive(wsID) != nil && a.cfg.Gateway != nil
	}, func(ready, _ bool) {
		if ready {
			a.loadTasks(wsID, false)
		}
	})

	var cancel func()
	alive := true
	ui.OnCleanup(func() {
		alive = false
		if cancel != nil {
			cancel()
			cancel = nil
		}
	})

	var schedule func()
	schedule = func() {
		if !alive {
			return
		}
		cancel = c.After(prRefreshInterval, func() {
			if !alive {
				return
			}
			a.loadTasks(wsID, false)
			a.loadWorkstreamPRs(wsID, false)
			schedule()
		})
	}

	ui.Watch(func() string {
		w := a.workstreamReactive(wsID)
		listed := a.allListed()
		_ = ws.tasksSig.Get()
		if w == nil {
			return ""
		}
		return a.prRecordSignature(wsID, w, listed)
	}, func(sig, _ string) {
		if cancel != nil {
			cancel()
			cancel = nil
		}
		if sig == "" {
			return
		}
		a.loadWorkstreamPRs(wsID, false)
		schedule()
	})
}

func (a *App) loadWorkstreamPRs(wsID string, force bool) {
	w := a.findWorkstream(wsID)
	if w == nil {
		return
	}
	ws := &a.workstreams
	ws.ensure()
	pc := &ws.prs
	listed := a.listedNow()
	sig := a.prPlanSignature(wsID, w, listed)
	now := a.cfg.Now()
	sigChanged := pc.have && pc.wsID == wsID && pc.sig != sig
	stale := !pc.have || pc.wsID != wsID || sigChanged || now.Sub(pc.at) >= prRefreshInterval
	if !force && !stale {
		return
	}
	if pc.reading && pc.wsID == wsID && !force {
		return
	}
	plan := a.buildPRQueryPlanWith(wsID, w, listed, func(dir string) map[string]bool {
		return pc.remoteSlugs(dir, now)
	})
	plan.sig = sig
	if len(plan.subjects) == 0 {
		list, byAgent := mergeWorkstreamPRs(nil, plan.fallback, plan.agents, true, nil)
		pc.gen++
		pc.reading = false
		pc.have, pc.wsID, pc.sig, pc.at = true, wsID, plan.sig, now
		pc.list, pc.byAgent = list, byAgent
		ws.prsSig.Set(prSnapshot{wsID: wsID, list: list, byAgent: byAgent, have: true})
		return
	}
	resolve := ws.resolvePRs
	ghFetch := a.prGHFetcher(w)
	if resolve == nil && a.ctl == nil {
		list, byAgent := mergeWorkstreamPRs(nil, plan.fallback, plan.agents, true, nil)
		pc.have, pc.wsID, pc.sig, pc.at = true, wsID, plan.sig, now
		pc.list, pc.byAgent = list, byAgent
		ws.prsSig.Set(prSnapshot{wsID: wsID, list: list, byAgent: byAgent, have: true})
		return
	}
	shouldInvalidate := force || sigChanged
	pc.gen++
	gen := pc.gen
	pc.reading = true
	pc.wsID = wsID
	ws.prsSig.Set(prSnapshot{wsID: pc.wsID, list: pc.list, byAgent: pc.byAgent, have: pc.have, reading: true})
	go func() {
		lookups := make([]protocol.DaemonPullRequestLookup, 0, len(plan.subjects))
		for _, sub := range plan.subjects {
			reason := protocol.DaemonPullRequestLookupReasonBranchResolved
			if sub.Kind == protocol.DaemonPullRequestSubjectKindURL {
				reason = protocol.DaemonPullRequestLookupReasonTranscriptLink
			}
			if force {
				reason = protocol.DaemonPullRequestLookupReasonManualRefresh
			}
			lookup := protocol.DaemonPullRequestLookup{
				Subject: sub,
				Reason:  reason,
			}
			if shouldInvalidate {
				inv := true
				lookup.Invalidate = &inv
			}
			lookups = append(lookups, lookup)
		}
		var resolved []protocol.DaemonPullRequestStatusResult
		var callFn func(protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error)
		if resolve != nil {
			callFn = func(p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
				return resolve(a.ctx, p)
			}
		} else if cl, cerr := a.ctl.Client(); cerr == nil {
			callFn = func(p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
				return cl.ResolvePullRequestStatuses(a.ctx, p)
			}
		}
		if callFn != nil {
			for i := 0; i < len(lookups); i += maxPRLookups {
				batch := lookups[i:min(i+maxPRLookups, len(lookups))]
				res, err := callFn(protocol.ResolvePullRequestStatusesParams{Lookups: batch})
				if err == nil && res != nil {
					resolved = append(resolved, res.Statuses...)
				}
			}
		}
		local := a.localGHResolvedPRs(plan, resolved, ghFetch)
		list, byAgent := mergeWorkstreamPRs(resolved, plan.fallback, plan.agents, false, local)
		a.post(func() {
			ws.ensure()
			if pc.gen != gen {
				return
			}
			pc.reading, pc.have = false, true
			pc.wsID, pc.sig, pc.at = wsID, plan.sig, a.cfg.Now()
			pc.list, pc.byAgent = list, byAgent
			ws.prsSig.Set(prSnapshot{wsID: wsID, list: list, byAgent: byAgent, have: true, reading: false})
			// If inputs changed while this lookup was in flight, re-run immediately.
			if curW := a.findWorkstream(wsID); curW != nil {
				if curPlan := a.buildPRQueryPlan(wsID, curW, a.listedNow()); curPlan.sig != pc.sig {
					a.loadWorkstreamPRs(wsID, false)
				}
			}
		})
	}()
}

func isFallbackUnavailableReason(r protocol.DaemonPullRequestUnavailableReason) bool {
	return r == protocol.DaemonPullRequestUnavailableReasonRateLimited ||
		r == protocol.DaemonPullRequestUnavailableReasonUnsupportedRemote
}

func resultAllowsURLFallback(r protocol.DaemonPullRequestStatusResult) (string, bool) {
	sv, err := r.Subject.Value()
	if err != nil {
		return "", false
	}
	u, ok := sv.(*protocol.DaemonPullRequestSubjectURL)
	if !ok {
		return "", false
	}
	key := normalizePRURL(u.URL)
	if key == "" {
		return "", false
	}
	if r.Record != nil {
		if r.Record.State == protocol.DaemonPullRequestStateUnavailable && isFallbackUnavailableReason(r.Record.Reason) {
			return key, true
		}
		return "", false
	}
	if r.Status != nil {
		if stv, err := r.Status.Value(); err == nil {
			if unavail, ok := stv.(*protocol.DaemonPullRequestStatusUnavailable); ok && isFallbackUnavailableReason(unavail.Reason) {
				return key, true
			}
		}
	}
	return "", false
}

// resultIsNone reports that the Daemon explicitly found no PR for a subject,
// which must never be resurrected by a fallback.
func resultIsNone(r protocol.DaemonPullRequestStatusResult) bool {
	if r.Record != nil {
		return r.Record.State == protocol.DaemonPullRequestStateNone
	}
	if r.Status != nil {
		if sv, err := r.Status.Value(); err == nil {
			_, ok := sv.(*protocol.DaemonPullRequestStatusNone)
			return ok
		}
	}
	return false
}

type prResultOutcomes struct {
	resolved        map[string]bool
	disproved       map[string]bool
	legacyAllowed   map[string]bool
	branchResolved  map[string]bool
	branchDisproved map[string]bool
}

func classifyPRResults(results []protocol.DaemonPullRequestStatusResult, agents map[string]prAgentMeta) prResultOutcomes {
	out := prResultOutcomes{
		resolved:        map[string]bool{},
		disproved:       map[string]bool{},
		legacyAllowed:   map[string]bool{},
		branchResolved:  map[string]bool{},
		branchDisproved: map[string]bool{},
	}
	for _, r := range results {
		var urlKey, branchSID string
		if sv, err := r.Subject.Value(); err == nil {
			switch s := sv.(type) {
			case *protocol.DaemonPullRequestSubjectURL:
				urlKey = normalizePRURL(s.URL)
			case *protocol.DaemonPullRequestSubjectBranch:
				branchSID = s.SessionID
			}
		}
		if pr, ok := prFromResult(r, agents); ok {
			if urlKey != "" {
				out.resolved[urlKey] = true
			}
			if u := normalizePRURL(pr.URL); u != "" {
				out.resolved[u] = true
			}
			if branchSID != "" {
				out.branchResolved[branchSID] = true
			}
			continue
		}
		if resultIsNone(r) {
			if urlKey != "" {
				out.disproved[urlKey] = true
			}
			if branchSID != "" {
				out.branchDisproved[branchSID] = true
			}
			continue
		}
		if key, ok := resultAllowsURLFallback(r); ok {
			out.legacyAllowed[key] = true
		}
	}
	return out
}

func ghQueryKey(q prGHQuery) string {
	switch {
	case q.URL != "":
		return normalizePRURL(q.URL)
	case q.Branch != "":
		return "branch:" + q.Dir + ":" + q.Branch
	}
	return ""
}

// localGHResolvedPRs resolves GitHub PR candidates the Daemon could not
// finish (unavailable, omitted, or a failed batch) with the computer's own
// gh, in bounded concurrent requests with a cache. It runs on the PR loader's
// goroutine, never on the UI thread.
func (a *App) localGHResolvedPRs(plan prQueryPlan, results []protocol.DaemonPullRequestStatusResult, fetch func(context.Context, prGHQuery) (prGHMeta, error)) []workstreamPR {
	if fetch == nil {
		return nil
	}
	outcomes := classifyPRResults(results, plan.agents)
	type ghJob struct {
		key string
		q   prGHQuery
		pr  workstreamPR
	}
	var jobs []ghJob
	seen := map[string]bool{}
	add := func(q prGHQuery, pr workstreamPR) {
		key := ghQueryKey(q)
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		jobs = append(jobs, ghJob{key: key, q: q, pr: pr})
	}
	for _, fb := range plan.fallback {
		key := prLinkKey(fb.URL)
		if key == "" || fb.LinkOnly || !isGitHubPRURL(key) || outcomes.resolved[key] || outcomes.disproved[key] {
			continue
		}
		add(prGHQuery{URL: key}, fb)
	}
	for _, sub := range plan.subjects {
		if sub.Kind != protocol.DaemonPullRequestSubjectKindBranch {
			continue
		}
		sv, err := sub.Value()
		if err != nil {
			continue
		}
		b, ok := sv.(*protocol.DaemonPullRequestSubjectBranch)
		if !ok {
			continue
		}
		meta := plan.agents[b.SessionID]
		if meta.branch == "" || outcomes.branchResolved[b.SessionID] || outcomes.branchDisproved[b.SessionID] {
			continue
		}
		if isLikelyDefaultBranch(meta.cwd, meta.branch) {
			continue
		}
		add(prGHQuery{Branch: meta.branch, Dir: meta.cwd}, workstreamPR{
			SessionID:  meta.tab,
			AgentTitle: meta.title,
			Branch:     meta.branch,
		})
	}
	if len(jobs) == 0 {
		return nil
	}
	pc := &a.workstreams.prs
	now := a.cfg.Now()
	var due []ghJob
	resolved := map[string]prGHMeta{}
	pc.ghMu.Lock()
	if pc.ghFetching == nil {
		pc.ghFetching = map[string]bool{}
	}
	for _, j := range jobs {
		if ent, ok := pc.gh[j.key]; ok && now.Sub(ent.at) < prGHCacheTTL {
			if ent.State != "" {
				resolved[j.key] = ent
			}
			continue
		}
		if pc.ghFetching[j.key] {
			continue
		}
		pc.ghFetching[j.key] = true
		due = append(due, j)
	}
	pc.ghMu.Unlock()
	if len(due) > 0 {
		type ghResult struct {
			key  string
			meta prGHMeta
		}
		sem := make(chan struct{}, maxPRGHConcurrent)
		resultsCh := make(chan ghResult, len(due))
		var wg sync.WaitGroup
		for _, j := range due {
			wg.Add(1)
			go func(j ghJob) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				tctx, cancel := context.WithTimeout(a.ctx, prGHTimeout)
				meta, err := fetch(tctx, j.q)
				cancel()
				meta.at = a.cfg.Now()
				if err == nil && meta.URL == "" && j.q.URL != "" {
					meta.URL = j.q.URL
				}
				pc.ghMu.Lock()
				delete(pc.ghFetching, j.key)
				if pc.gh == nil {
					pc.gh = map[string]prGHMeta{}
				}
				if err == nil && meta.State != "" {
					pc.gh[j.key] = meta
					if u := normalizePRURL(meta.URL); u != "" {
						pc.gh[u] = meta
					}
				} else if prev, had := pc.gh[j.key]; had {
					prev.at = meta.at
					pc.gh[j.key] = prev
				} else {
					pc.gh[j.key] = prGHMeta{at: meta.at}
				}
				pc.ghMu.Unlock()
				resultsCh <- ghResult{key: j.key, meta: meta}
			}(j)
		}
		wg.Wait()
		close(resultsCh)
		for res := range resultsCh {
			if res.meta.State != "" {
				resolved[res.key] = res.meta
			}
		}
	}
	var out []workstreamPR
	for _, j := range jobs {
		meta, ok := resolved[j.key]
		if !ok || meta.State == "" {
			continue
		}
		url := normalizePRURL(meta.URL)
		if url == "" && j.q.URL != "" {
			url = normalizePRURL(j.q.URL)
		}
		if url == "" || !isGitHubPRURL(url) {
			continue
		}
		pr := j.pr
		pr.URL = url
		pr.Number = meta.Number
		if pr.Number == 0 {
			pr.Number = prNumberFromURL(url)
		}
		pr.Title = meta.Title
		pr.State = meta.State
		if meta.Branch != "" {
			pr.Branch = meta.Branch
		}
		out = append(out, pr)
	}
	return out
}

func mergeWorkstreamPRs(results []protocol.DaemonPullRequestStatusResult, fallback []workstreamPR, agents map[string]prAgentMeta, offline bool, local []workstreamPR) ([]workstreamPR, map[string][]workstreamPR) {
	byURL := map[string]workstreamPR{}
	var order []string
	upsert := func(pr workstreamPR) {
		key := prLinkKey(pr.URL)
		if key == "" {
			return
		}
		pr.URL = key
		if pr.Number == 0 {
			pr.Number = prNumberFromURL(key)
		}
		if prev, ok := byURL[key]; ok {
			if pr.Title == "" {
				pr.Title = prev.Title
			}
			if pr.SessionID == "" {
				pr.SessionID = prev.SessionID
			}
			if pr.AgentTitle == "" {
				pr.AgentTitle = prev.AgentTitle
			}
			if pr.Branch == "" {
				pr.Branch = prev.Branch
			}
			if pr.State == "" {
				pr.State = prev.State
			}
			if pr.RawURL == "" {
				pr.RawURL = prev.RawURL
			}
			if pr.Number == 0 {
				pr.Number = prev.Number
			}
			if pr.kind == prKindBuiltin && prev.kind != prKindBuiltin {
				pr.kind = prev.kind
				pr.Provider = cmp.Or(pr.Provider, prev.Provider)
				pr.LinkOnly = prev.LinkOnly
			}
			byURL[key] = pr
			return
		}
		byURL[key] = pr
		order = append(order, key)
	}
	for _, pr := range local {
		upsert(pr)
	}
	for _, r := range results {
		if pr, ok := prFromResult(r, agents); ok {
			upsert(pr)
		}
	}
	outcomes := classifyPRResults(results, agents)
	for _, fb := range fallback {
		key := prLinkKey(fb.URL)
		if key == "" {
			continue
		}
		if cur, ok := byURL[key]; ok {
			if cur.Title == "" && fb.Title != "" {
				cur.Title = fb.Title
			}
			if fb.RawURL != "" && fb.RawURL != key {
				cur.RawURL = fb.RawURL
			}
			byURL[key] = cur
			continue
		}
		if offline {
			upsert(fb)
			continue
		}
		if outcomes.resolved[key] || outcomes.disproved[key] {
			continue
		}
		if outcomes.legacyAllowed[key] || fb.trusted || fb.LinkOnly {
			upsert(fb)
		}
	}
	list := make([]workstreamPR, 0, len(order))
	for _, key := range order {
		list = append(list, byURL[key])
	}
	slices.SortStableFunc(list, func(x, y workstreamPR) int { return cmp.Compare(y.Number, x.Number) })
	byAgent := map[string][]workstreamPR{}
	for _, pr := range list {
		if pr.SessionID != "" {
			byAgent[pr.SessionID] = append(byAgent[pr.SessionID], pr)
		}
	}
	return list, byAgent
}

func prFromResult(r protocol.DaemonPullRequestStatusResult, agents map[string]prAgentMeta) (workstreamPR, bool) {
	var sid, subjURL string
	isBranchSubject := false
	if sv, err := r.Subject.Value(); err == nil {
		switch s := sv.(type) {
		case *protocol.DaemonPullRequestSubjectBranch:
			sid = s.SessionID
			isBranchSubject = true
		case *protocol.DaemonPullRequestSubjectURL:
			sid, subjURL = s.SessionID, s.URL
		}
	}
	if isBranchSubject && r.IsDefaultBranch != nil && *r.IsDefaultBranch {
		return workstreamPR{}, false
	}
	meta := agents[sid]
	branch := r.Branch
	if isBranchSubject && branch == "" {
		branch = meta.branch
	}
	pr := workstreamPR{
		SessionID:  cmp.Or(meta.tab, sid),
		AgentTitle: meta.title,
		Branch:     branch,
	}
	if r.Record != nil {
		st := string(r.Record.State)
		if st == string(protocol.DaemonPullRequestStateOpen) ||
			st == string(protocol.DaemonPullRequestStateDraft) ||
			st == string(protocol.DaemonPullRequestStateMerged) ||
			st == string(protocol.DaemonPullRequestStateClosed) {
			pr.State = st
			pr.URL = cmp.Or(r.Record.URL, subjURL)
			pr.Title = r.Record.Title
			if r.Record.Number != nil {
				pr.Number = int(*r.Record.Number)
			}
		}
	}
	if pr.URL == "" && r.Status != nil {
		if sv, err := r.Status.Value(); err == nil {
			if open, ok := sv.(*protocol.DaemonPullRequestStatusOpen); ok {
				pr.URL = cmp.Or(open.URL, subjURL)
				pr.Title = cmp.Or(pr.Title, open.Title)
				if pr.State == "" {
					pr.State = "open"
				}
			}
		}
	}
	if pr.URL == "" {
		return workstreamPR{}, false
	}
	return pr, true
}

func (a *App) agentPRsReactive(wsID, tab, resolvedID string) []workstreamPR {
	a.workstreams.ensure()
	snap := a.workstreams.prsSig.Get()
	if snap.wsID != wsID || len(snap.byAgent) == 0 {
		return nil
	}
	if prs := snap.byAgent[tab]; len(prs) > 0 {
		return prs
	}
	if resolvedID != "" && resolvedID != tab {
		return snap.byAgent[resolvedID]
	}
	return nil
}

func prStatusVisual(t *theme.Tokens, state string) (icon string, color s.Color, label string) {
	switch state {
	case "open":
		return "git-pull-request", t.Success, L("Open")
	case "draft":
		return "git-pull-request", t.MutedForeground, L("Draft")
	case "merged":
		return "circle-check", t.Info, L("Merged")
	case "closed":
		return "circle-x", t.DestructiveForeground, L("Closed")
	default:
		return "external-link", t.MutedForeground, L("Link only")
	}
}

// prVisual is the icon, colour and status label of one row: custom and parsed
// links use a neutral globe instead of a Git host's external-link.
func prVisual(t *theme.Tokens, pr workstreamPR) (icon string, color s.Color, label string) {
	if pr.State == "" && (pr.kind == prKindCustom || pr.kind == prKindParsed) {
		return "globe", t.MutedForeground, L("Link only")
	}
	return prStatusVisual(t, pr.State)
}

func (a *App) agentPRBadge(prURL string, shownPRs *ui.Memo[[]workstreamPR], initial workstreamPR) {
	k, t := a.kit, a.kit.T
	c := ui.Current()
	prMemo := ui.NewMemoFunc(func() workstreamPR {
		for _, pr := range shownPRs.Get() {
			if pr.URL == prURL {
				return pr
			}
		}
		return initial
	}, nil)

	numFn := func() string {
		if n := prMemo.Get().Number; n > 0 {
			return "#" + strconv.Itoa(n)
		}
		return L("PR")
	}
	visual := func() (string, s.Color, string) {
		return prVisual(t, prMemo.Get())
	}
	colorFn := func() s.Color {
		_, color, _ := visual()
		return color
	}
	labelFn := func() string {
		_, _, statusLabel := visual()
		return L("Pull request %s, %s", numFn(), statusLabel)
	}
	tipFn := func() string {
		pr := prMemo.Get()
		_, _, statusLabel := prVisual(t, pr)
		if pr.Title != "" {
			return pr.Title + " (" + statusLabel + ")"
		}
		return numFn() + " · " + statusLabel
	}

	ui.ButtonBase().Key("pr:"+prURL).Label(labelFn).Tooltip(tipFn).Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		s.Height(k.Px(18)), s.PaddingX(k.Px(5)), s.Gap(k.Px(3)), s.NoShrink(true),
		s.Radius(k.Px(4)), s.BorderWidth(1),
		s.BorderColor(func() s.Color { return colorFn().Alpha(0.35) }),
		s.Background(func() s.Color { return colorFn().Alpha(0.1) }),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(t.Muted.Alpha(0.4))),
	).OnClick(func() {
		c.OpenURL(prMemo.Peek().openURL())
	}).Children(func() {
		k.DynamicIcon(func() string {
			icon, _, _ := visual()
			return icon
		}, 10, s.Color{}).Style(s.TextColor(colorFn))
		kit.TextOf(k, numFn, 10, 14).Style(s.FontWeight(s.Medium), s.TextColor(colorFn), s.Font(k.Mono))
	})
}

func (a *App) agentMorePRsBadge(wsID string, counts func() (more, total int)) {
	k, t := a.kit, a.kit.T
	label := func() string {
		more, _ := counts()
		return "+" + strconv.Itoa(more)
	}
	tip := func() string {
		_, total := counts()
		return L("Show all %d pull requests", total)
	}
	ui.ButtonBase().Key("pr-more").Label(tip).Tooltip(tip).Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		s.Height(k.Px(18)), s.PaddingX(k.Px(5)), s.NoShrink(true),
		s.Radius(k.Px(4)), theme.Border(t.Border), s.Background(t.Muted.Alpha(0.5)),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(t.Muted)),
	).OnClick(func() {
		a.setWsState(wsID, func(u *workstreamUI) { u.Panel = panelPRs })
	}).Children(func() {
		kit.TextOf(k, label, 10, 14).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground), s.Font(k.Mono))
	})
}

func (a *App) prsPanel(wsID string) {
	k, t := a.kit, a.kit.T
	ws := &a.workstreams
	ws.ensure()

	a.watchWorkstreamPRs(wsID)
	filter := ws.prs.filter()

	empty := func(title, text string) {
		ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(k.Px(2)), s.PaddingX(k.Px(24))).Children(func() {
			k.Text(title, k.Dense(12, 13), k.Dense(18, 20)).Role(ui.RoleStatus).Style(s.FontWeight(s.Medium))
			if text != "" {
				k.Text(text, k.Dense(11, 12), k.Dense(16, 18)).Style(s.TextColor(t.MutedForeground), s.TextAlign(s.Center))
			}
		})
	}

	ui.Show(func() bool { return a.workstreamReactive(wsID) == nil }, func() {
		empty(L("Loading pull requests…"), "")
	}, func() {
		listMemo := ui.NewMemoFunc(func() []workstreamPR {
			snap := ws.prsSig.Get()
			if snap.wsID != wsID {
				return nil
			}
			return snap.list
		}, nil)

		ui.Effect(func() {
			a.ensureGHPRMeta(wsID, listMemo.Get())
		})

		// filterMemo is the list the user sees: searched, filtered by State,
		// Review and Checks, then ordered by the chosen sort.
		filterMemo := ui.NewMemoFunc(func() []workstreamPR {
			list := listMemo.Get()
			if len(list) == 0 {
				return nil
			}
			ws.ghPRVerSig.Get()
			query, state := filter.query.Get(), filter.state.Get()
			review, checks := filter.review.Get(), filter.checks.Get()
			out := make([]workstreamPR, 0, len(list))
			for _, pr := range list {
				if !prMatchesQuery(pr, query) || !prMatchesState(pr, state) {
					continue
				}
				meta := ws.prs.ghMeta(pr.URL)
				if !prMatchesReview(meta, review) || !prMatchesChecks(meta, checks) {
					continue
				}
				out = append(out, pr)
			}
			return sortPRs(out, filter.sortBy.Get(), func(pr workstreamPR) prOrderTimes {
				return a.prOrderTimesOf(wsID, pr.SessionID)
			})
		}, nil)

		ui.Row().Style(
			s.NoShrink(true), s.Height(k.Px(34)), s.PaddingX(k.Px(12)), s.Gap(k.Px(6)),
			s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border.Alpha(0.6)),
		).Children(func() {
			kit.TextOf(k, func() string {
				count := len(listMemo.Get())
				if count == 1 {
					return L("1 pull request")
				}
				return L("%d pull requests", count)
			}, k.Dense(11, 12), 16).Style(s.TextColor(t.MutedForeground), s.Grow(1))
			k.IconButton("refresh-cw", L("Refresh pull requests"), 26).
				Disabled(func() bool { return ws.prsSig.Get().reading }).
				OnClick(func() { a.loadWorkstreamPRs(wsID, true) })
		})

		ui.Show(func() bool { return len(listMemo.Get()) > 0 }, func() {
			ui.Column().Style(s.NoShrink(true), s.Padding(0, k.Px(12), k.Px(8), k.Px(12)), s.Gap(k.Px(6))).Children(func() {
				ui.Row().Style(
					s.Grow(1), s.MinWidth(0), s.Radius(k.Px(8)), theme.Border(t.Input), s.Background(t.Background),
					s.Align(s.Center), s.PaddingX(k.Px(8)), s.Gap(k.Px(6)),
				).Children(func() {
					k.Icon("search", 14, t.MutedForeground)
					ui.TextInputBase(filter.query).Placeholder(L("Search pull requests…")).
						Label(L("Search pull requests")).Style(
						s.Grow(1), s.MinWidth(0), s.Height(k.Px(k.Dense(28, 30))),
						s.FontSize(k.Px(k.Dense(12, 13))), s.TextColor(t.Foreground),
					)
				})
				ui.Row().Style(s.Wrap(true), s.Gap(k.Px(2)), s.Align(s.Center)).Children(func() {
					stateOpts := []kit.Option{
						{Value: prFilterAll, Label: L("State: Any")},
						{Value: "open", Label: L("State: Open")},
						{Value: "draft", Label: L("State: Draft")},
						{Value: "merged", Label: L("State: Merged")},
						{Value: "closed", Label: L("State: Closed")},
					}
					reviewOpts := []kit.Option{
						{Value: prFilterAll, Label: L("Review: Any")},
						{Value: "approved", Label: L("Review: Approved")},
						{Value: "changes", Label: L("Review: Changes requested")},
						{Value: "pending", Label: L("Review: Pending")},
					}
					checksOpts := []kit.Option{
						{Value: prFilterAll, Label: L("Checks: Any")},
						{Value: "pass", Label: L("Checks: Passed")},
						{Value: "pending", Label: L("Checks: Running")},
						{Value: "fail", Label: L("Checks: Failed")},
					}
					sortOpts := []kit.Option{
						{Value: prSortUpdated, Label: L("Sort: Updated")},
						{Value: prSortCreated, Label: L("Sort: Created")},
					}
					k.QuietSelectWith(L("State filter"), "", filter.state.Get, func() []kit.Option { return stateOpts }, filter.state.Set)
					k.QuietSelectWith(L("Review filter"), "", filter.review.Get, func() []kit.Option { return reviewOpts }, filter.review.Set)
					k.QuietSelectWith(L("Checks filter"), "", filter.checks.Get, func() []kit.Option { return checksOpts }, filter.checks.Set)
					k.QuietSelectWith(L("Sort pull requests"), "", filter.sortBy.Get, func() []kit.Option { return sortOpts }, filter.sortBy.Set)
					ui.Show(func() bool { return filter.active() }, func() {
						k.SmallButton(kit.Ghost, L("Clear filters"), "x").OnClick(filter.reset).
							Style(s.Height(k.Px(24)), s.PaddingX(k.Px(6)))
					})
				})
			})
		})

		type prsViewKind uint8
		const (
			prsLoading prsViewKind = iota
			prsEmpty
			prsNoMatch
			prsList
		)
		kindMemo := ui.NewMemo(func() prsViewKind {
			snap := ws.prsSig.Get()
			if (!snap.have || snap.wsID != wsID) && snap.reading {
				return prsLoading
			}
			if len(listMemo.Get()) == 0 {
				return prsEmpty
			}
			if len(filterMemo.Get()) == 0 {
				return prsNoMatch
			}
			return prsList
		})

		ui.DynamicOn(kindMemo.Get, func(kind prsViewKind) {
			switch kind {
			case prsLoading:
				empty(L("Loading pull requests…"), "")
			case prsEmpty:
				empty(L("No pull requests yet"), L("Pull requests opened by this workstream’s agents show up here."))
			case prsNoMatch:
				ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(k.Px(4)), s.PaddingX(k.Px(24))).Children(func() {
					k.Text(L("No matching pull requests"), k.Dense(12, 13), k.Dense(18, 20)).Role(ui.RoleStatus).Style(s.FontWeight(s.Medium))
					kit.TextOf(k, func() string {
						if filter.searchOnly() {
							return L("No pull requests match your search.")
						}
						return L("No pull requests match these filters.")
					}, k.Dense(11, 12), k.Dense(16, 18)).Style(s.TextColor(t.MutedForeground), s.TextAlign(s.Center))
					k.SmallButton(kit.Outline, L("Reset filters"), "x").OnClick(filter.reset)
				})
			case prsList:
				ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(k.Px(6), k.Px(8), k.Px(12), k.Px(8))).Children(func() {
					ui.Column().Role(ui.RoleList).Label(L("Pull requests")).Style(s.Gap(k.Px(2))).Children(func() {
						ui.For(filterMemo.Get, func(pr workstreamPR) string { return pr.URL }, func(initial workstreamPR) {
							a.prRow(wsID, initial.URL, filterMemo, initial)
						})
					})
				})
			}
		})
	})
}

func isGitHubPRURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return (host == "github.com" || strings.HasSuffix(host, ".github.com")) && strings.Contains(strings.ToLower(u.Path), "/pull/")
}

// isPRStatusURL reports whether the Daemon can resolve the link's status:
// GitHub pull requests and GitLab merge requests on any host, including
// GitHub Enterprise and self-hosted GitLab. Codeup /change/ links are not.
func isPRStatusURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	lp := strings.ToLower(u.Path)
	return strings.Contains(lp, "/pull/") || strings.Contains(lp, "/merge_requests/")
}

// isCodeupURL reports whether raw is a Codeup link; the Daemon cannot query
// Codeup merge requests, so untrusted prose keeps only Codeup hosts.
func isCodeupURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return strings.HasPrefix(strings.ToLower(u.Hostname()), "codeup.")
}

func hasGitDir(dir string) bool {
	if dir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

func hasLocalGitRepo(w *gateway.Workstream) bool {
	if w == nil {
		return false
	}
	if hasGitDir(w.Workspace) {
		return true
	}
	for _, ag := range w.Agents {
		if hasGitDir(ag.WorktreePath) {
			return true
		}
	}
	return false
}

// prGHFetcher returns how this window asks local gh about a PR: the test hook
// when one is set, else the gh CLI on this computer when not following another
// computer and the Workstream has a local checkout.
func (a *App) prGHFetcher(w *gateway.Workstream) func(context.Context, prGHQuery) (prGHMeta, error) {
	ws := &a.workstreams
	if a.following() {
		return nil
	}
	if ws.ghView != nil {
		return ws.ghView
	}
	if ws.resolvePRs != nil || a.ctl == nil || !hasLocalGitRepo(w) {
		return nil
	}
	return execGHPRView
}

func (pc *prCache) ghMeta(rawURL string) prGHMeta {
	pc.ghMu.Lock()
	defer pc.ghMu.Unlock()
	return pc.gh[rawURL]
}

func (a *App) ensureGHPRMeta(wsID string, list []workstreamPR) {
	w := a.findWorkstream(wsID)
	if len(list) == 0 || w == nil || a.following() {
		return
	}
	ws := &a.workstreams
	fetch := a.prGHFetcher(w)
	if fetch == nil {
		return
	}
	pc := &ws.prs
	now := a.cfg.Now()
	var due []string
	pc.ghMu.Lock()
	for _, pr := range list {
		if pr.LinkOnly || (pr.State != "open" && pr.State != "draft") || !isGitHubPRURL(pr.URL) {
			continue
		}
		if pc.ghFetching[pr.URL] {
			continue
		}
		if ent, ok := pc.gh[pr.URL]; ok && now.Sub(ent.at) < prGHCacheTTL {
			continue
		}
		if pc.ghFetching == nil {
			pc.ghFetching = map[string]bool{}
		}
		pc.ghFetching[pr.URL] = true
		due = append(due, pr.URL)
	}
	pc.ghMu.Unlock()
	if len(due) == 0 {
		return
	}
	for _, prURL := range due {
		go func(u string) {
			tctx, cancel := context.WithTimeout(a.ctx, prGHTimeout)
			meta, err := fetch(tctx, prGHQuery{URL: u})
			cancel()
			meta.at = a.cfg.Now()
			pc.ghMu.Lock()
			delete(pc.ghFetching, u)
			if pc.gh == nil {
				pc.gh = map[string]prGHMeta{}
			}
			if err == nil {
				pc.gh[u] = meta
			} else if prev, had := pc.gh[u]; had {
				prev.at = meta.at
				pc.gh[u] = prev
			} else {
				pc.gh[u] = prGHMeta{at: meta.at}
			}
			pc.ghMu.Unlock()
			a.post(func() {
				ws.ensure()
				ws.ghPRVerSig.Set(ws.ghPRVerSig.Peek() + 1)
			})
		}(prURL)
	}
}

func validGHBranchRef(branch string) bool {
	if branch == "" || strings.HasPrefix(branch, "-") {
		return false
	}
	for _, r := range branch {
		if r <= ' ' || strings.ContainsRune("~^:?*[\\", r) {
			return false
		}
	}
	return true
}

func ghPRState(state string, draft bool) string {
	switch strings.ToUpper(strings.TrimSpace(state)) {
	case "MERGED":
		return "merged"
	case "CLOSED":
		return "closed"
	case "OPEN":
		if draft {
			return "draft"
		}
		return "open"
	}
	return ""
}

func execGHPRView(ctx context.Context, q prGHQuery) (prGHMeta, error) {
	if _, err := exec.LookPath("gh"); err != nil {
		return prGHMeta{}, err
	}
	ref := ""
	switch {
	case q.URL != "":
		if !isGitHubPRURL(q.URL) {
			return prGHMeta{}, fmt.Errorf("not a GitHub pull request URL")
		}
		ref = q.URL
	case q.Branch != "":
		if !validGHBranchRef(q.Branch) {
			return prGHMeta{}, fmt.Errorf("invalid branch name")
		}
		ref = q.Branch
	default:
		return prGHMeta{}, fmt.Errorf("no pull request reference")
	}
	cmd := exec.CommandContext(ctx, "gh", "pr", "view", ref, "--json",
		"url,number,title,state,isDraft,headRefName,statusCheckRollup,reviewDecision,mergeable")
	if q.Dir != "" {
		cmd.Dir = q.Dir
	}
	out, err := cmd.Output()
	if err != nil {
		return prGHMeta{}, err
	}
	var payload struct {
		URL               string `json:"url"`
		Number            int    `json:"number"`
		Title             string `json:"title"`
		State             string `json:"state"`
		IsDraft           bool   `json:"isDraft"`
		HeadRefName       string `json:"headRefName"`
		StatusCheckRollup []struct {
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
			State      string `json:"state"`
		} `json:"statusCheckRollup"`
		ReviewDecision string `json:"reviewDecision"`
		Mergeable      string `json:"mergeable"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		return prGHMeta{}, err
	}
	meta := prGHMeta{
		URL:       normalizePRURL(payload.URL),
		Number:    payload.Number,
		Title:     strings.TrimSpace(payload.Title),
		State:     ghPRState(payload.State, payload.IsDraft),
		Branch:    strings.TrimSpace(payload.HeadRefName),
		Review:    strings.ToUpper(strings.TrimSpace(payload.ReviewDecision)),
		Mergeable: strings.ToUpper(strings.TrimSpace(payload.Mergeable)),
	}
	if len(payload.StatusCheckRollup) > 0 {
		allPass := true
		for _, c := range payload.StatusCheckRollup {
			concl := strings.ToUpper(c.Conclusion)
			st := strings.ToUpper(cmp.Or(c.Status, c.State))
			switch {
			case concl == "FAILURE" || concl == "TIMED_OUT" || concl == "CANCELLED" || concl == "ACTION_REQUIRED" || st == "FAILURE" || st == "ERROR":
				meta.Checks = "fail"
			case concl == "" && (st == "IN_PROGRESS" || st == "QUEUED" || st == "PENDING" || st == "EXPECTED"):
				allPass = false
			case concl != "SUCCESS" && concl != "NEUTRAL" && concl != "SKIPPED" && st != "SUCCESS":
				allPass = false
			}
			if meta.Checks == "fail" {
				break
			}
		}
		if meta.Checks == "" {
			if allPass {
				meta.Checks = "pass"
			} else {
				meta.Checks = "pending"
			}
		}
	}
	return meta, nil
}

func prGHBadgeText(t *theme.Tokens, meta prGHMeta) (string, s.Color) {
	if meta.Mergeable == "CONFLICTING" {
		return L("Conflict"), t.DestructiveForeground
	}
	if meta.Review == "CHANGES_REQUESTED" {
		return L("Changes requested"), t.DestructiveForeground
	}
	switch meta.Checks {
	case "fail":
		return L("Checks failed"), t.DestructiveForeground
	case "pending":
		return L("Checks running"), t.AttentionForeground
	case "pass":
		if meta.Review == "APPROVED" {
			return L("Ready"), t.Success
		}
		return L("Checks passed"), t.Success
	}
	if meta.Review == "APPROVED" {
		return L("Approved"), t.Success
	}
	return "", s.Color{}
}

func (a *App) prRow(wsID, prURL string, listMemo *ui.Memo[[]workstreamPR], initial workstreamPR) {
	k, t := a.kit, a.kit.T
	c := ui.Current()
	ws := &a.workstreams
	ws.ensure()
	prMemo := ui.NewMemoFunc(func() workstreamPR {
		for _, pr := range listMemo.Get() {
			if pr.URL == prURL {
				return pr
			}
		}
		return initial
	}, nil)

	headingFn := func() string {
		pr := prMemo.Get()
		num := ""
		if pr.Number > 0 {
			num = "#" + strconv.Itoa(pr.Number)
		}
		title := pr.Title
		if title != "" && (title == num || title == strings.TrimPrefix(num, "#")) {
			title = ""
		}
		switch {
		case num != "" && title != "":
			return num + " " + title
		case title != "":
			return title
		case num != "" && prRepoShort(pr.URL) != "":
			return prRepoShort(pr.URL) + num
		case num != "" && prDisplayURL(pr.URL) != "":
			return num + " " + prDisplayURL(pr.URL)
		case prDisplayURL(pr.URL) != "":
			return prDisplayURL(pr.URL)
		default:
			return cmp.Or(num, pr.Branch, L("PR"))
		}
	}
	subFn := func() string {
		pr := prMemo.Get()
		_, _, statusLabel := prVisual(t, pr)
		var subParts []string
		subParts = append(subParts, statusLabel)
		if pr.kind != prKindBuiltin {
			if pr.Provider != "" {
				subParts = append(subParts, pr.Provider)
			}
			if host := prLinkHost(pr.URL); host != "" {
				subParts = append(subParts, host)
			}
		}
		if pr.AgentTitle != "" {
			subParts = append(subParts, pr.AgentTitle)
		}
		if pr.Branch != "" {
			subParts = append(subParts, pr.Branch)
		}
		return strings.Join(subParts, " · ")
	}
	visual := func() (string, s.Color, string) {
		return prVisual(t, prMemo.Get())
	}
	type ghBadge struct {
		label string
		color s.Color
	}
	ghMemo := ui.NewMemo(func() ghBadge {
		ws.ghPRVerSig.Get()
		pr := prMemo.Get()
		if pr.State != "open" && pr.State != "draft" {
			return ghBadge{}
		}
		lbl, col := prGHBadgeText(t, ws.prs.ghMeta(pr.URL))
		return ghBadge{label: lbl, color: col}
	})

	ui.Row().Key("pr-row:" + prURL).Role(ui.RoleListItem).Children(func() {
		b := ui.ButtonBase().
			Label(func() string {
				_, _, statusLabel := visual()
				return listName(headingFn(), statusLabel)
			}).
			Tooltip(prURL).
			Style(
				s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start),
				s.Grow(1), s.MinWidth(0), s.Padding(k.Px(6), k.Px(8), k.Px(6), k.Px(8)),
				s.Gap(k.Px(8)), s.Radius(k.Px(8)), s.Cursor(s.CursorPointer),
				s.Hover(s.Background(t.Muted.Alpha(0.6))),
			).
			OnClick(func() { c.OpenURL(prMemo.Peek().openURL()) }).
			Children(func() {
				ui.Box().Style(s.Width(k.Px(16)), s.Height(k.Px(16)), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
					k.DynamicIcon(func() string {
						icon, _, _ := visual()
						return icon
					}, 14, s.Color{}).Style(s.TextColor(func() s.Color {
						_, color, _ := visual()
						return color
					}))
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(k.Px(1))).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(6)), s.MinWidth(0)).Children(func() {
						kit.TextOf(k, headingFn, k.Dense(12, 13), k.Dense(18, 19.5)).Style(
							s.FontWeight(s.Medium), s.TextColor(t.Foreground), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
						)
						ui.Show(func() bool { return ghMemo.Get().label != "" }, func() {
							ui.Box().Style(
								s.Height(k.Px(16)), s.PaddingX(k.Px(5)), s.Align(s.Center), s.NoShrink(true),
								s.Radius(k.Px(4)), s.BorderWidth(1),
								s.BorderColor(func() s.Color { return ghMemo.Get().color.Alpha(0.35) }),
								s.Background(func() s.Color { return ghMemo.Get().color.Alpha(0.1) }),
							).Children(func() {
								kit.TextOf(k, func() string { return ghMemo.Get().label }, 10, 14).Style(
									s.FontWeight(s.Medium), s.TextColor(func() s.Color { return ghMemo.Get().color }),
								)
							})
						})
					})
					kit.TextOf(k, subFn, k.Dense(11, 12), k.Dense(16, 17)).Style(
						s.TextColor(t.MutedForeground), s.SingleLine(true),
					)
				})
				k.Icon("arrow-up-right", 12, t.MutedForeground)
			})
		b.ContextMenu(func(m *ui.Menu) {
			if sid := prMemo.Peek().SessionID; sid != "" {
				m.Item(L("Open agent")).OnClick(func() { a.openAgent(wsID, sid) })
			}
			m.Item(L("Open in browser")).OnClick(func() { c.OpenURL(prMemo.Peek().openURL()) })
			m.Item(L("Copy link")).OnClick(func() { c.WriteClipboard(prMemo.Peek().openURL()) })
		})
	})
}

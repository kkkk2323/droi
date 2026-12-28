package automations

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
)

// WebhookProviders are the provider choices offered in the editor.
var WebhookProviders = []string{
	WebhookProviderGit,
	WebhookProviderGitHub,
	WebhookProviderCodeup,
	WebhookProviderGeneric,
}

// WebhookProviderLabels are the l10n catalog keys for each WebhookProvider.
var WebhookProviderLabels = map[string]string{
	WebhookProviderGit:     l10n.N("GitHub & Codeup"),
	WebhookProviderGitHub:  l10n.N("GitHub"),
	WebhookProviderCodeup:  l10n.N("Codeup"),
	WebhookProviderGeneric: l10n.N("Generic"),
}

// PRReviewReviewMarkerPrefix is stamped into automated review comments so
// incremental runs recognize their own comments and never trigger a loop.
const PRReviewMarkerPrefix = "<!-- droi-pr-review:"

// PRReviewPresetName is the default name of the built-in PR Auto-Review template.
const PRReviewPresetName = "PR Auto-Review"

// PRReviewPresetPrompt is the cross-platform prompt used by the PR Auto-Review
// template. It delegates review methodology to Droid's built-in review skill
// and routes GitHub vs Codeup read/write calls to their native tools.
const PRReviewPresetPrompt = `Review the pull request described in the webhook event above.

If no ` + "`## Webhook Event`" + ` header is present (for example when started manually with Run now), stop and report that a GitHub or Codeup PR webhook event is required rather than guessing a PR.

1. Activate and follow the built-in ` + "`review`" + ` skill (also respect any ` + "`REVIEW.md`" + ` or ` + "`review-guidelines`" + ` in the repository). Only report high-confidence, actionable bugs, logic errors, security issues, or breaking contract changes; skip style nitpicks.
2. Check ` + "`platform`" + ` in the event header:
   - **github**:
     - Read PR details, existing comments, and diff using ` + "`gh pr view`" + ` and ` + "`gh pr diff`" + ` on the target ` + "`repo`" + ` and ` + "`pr_number`" + `. If you need wider file context across the repository, shallow-clone into a temporary directory under ` + "`/tmp`" + `, inspect what you need, and delete the temp directory when done.
     - Post findings as a PR review (inline comments on exact diff lines plus a concise summary) via ` + "`gh api repos/{repo}/pulls/{pr_number}/reviews`" + `. End BOTH the summary body and every inline comment with ` + "`<!-- droi-pr-review: sha={head_sha} -->`" + `.
   - **codeup**:
     - Read PR metadata, existing comments (` + "`reviewedShas`" + `), diff, and surrounding codebase context via the OpsLens MCP tools (` + "`codeup_pr`" + `, ` + "`codeup_pr_diff`" + `, ` + "`codeup_file`" + `, ` + "`codeup_grep`" + `) — no local clone is needed.
     - Post each actionable finding as an inline comment with ` + "`codeup_pr_comment`" + ` (` + "`file_path`" + `, ` + "`line_number`" + `, ` + "`review_sha: {head_sha}`" + `), followed by one concise ` + "`GLOBAL_COMMENT`" + ` summary (also with ` + "`review_sha: {head_sha}`" + `). If ` + "`codeup_pr_comment`" + ` is not available in your tool catalog, output the review findings in your final response and explicitly state that they were not posted to Codeup.
3. If this event is an incremental push (` + "`synchronize`" + ` / ` + "`push_update`" + `), read existing comments first (including earlier ` + "`<!-- droi-pr-review: ... -->`" + ` comments) and do not repeat findings that were already raised and unchanged.
4. If no high-confidence issues are found, post a brief one-line LGTM summary comment with the review SHA marker.`

// WebhookEvent is a normalized inbound webhook event ready to inject into a run.
type WebhookEvent struct {
	Platform     string
	EventType    string
	Action       string
	Repo         string
	RepoName     string
	PRNumber     int
	Title        string
	Author       string
	SourceBranch string
	TargetBranch string
	HeadSHA      string
	URL          string
	CommentBody  string
	RawPayload   string

	// PRKey identifies a single pull request for per-PR coalescing/serialization.
	PRKey string
	// EventKey uniquely identifies one reviewable trigger for SHA/comment dedup.
	EventKey string
	// Summary is a concise one-line description shown in the Runs list.
	Summary string
}

// Coalesceable reports whether newer pushes on the same PR may replace ev
// while it sits in the pending queue. Explicit comment triggers are never
// coalesced away by pushes or other comments.
func (ev WebhookEvent) Coalesceable() bool {
	return ev.PRKey != "" && (ev.EventType == "pull_request" || ev.EventType == "merge_request")
}

// PromptHeader formats ev as a compact context block prepended to the
// Automation's prompt.
func (ev WebhookEvent) PromptHeader() string {
	var b strings.Builder
	b.WriteString("## Webhook Event\n")
	write := func(k, v string) {
		if strings.TrimSpace(v) != "" {
			fmt.Fprintf(&b, "- %s: %s\n", k, strings.TrimSpace(v))
		}
	}
	write("platform", ev.Platform)
	write("event", ev.EventType)
	write("action", ev.Action)
	write("repo", ev.Repo)
	if ev.RepoName != "" && ev.RepoName != ev.Repo {
		write("repo_name", ev.RepoName)
	}
	if ev.PRNumber > 0 {
		write("pr_number", strconv.Itoa(ev.PRNumber))
	}
	write("title", ev.Title)
	write("author", ev.Author)
	write("source_branch", ev.SourceBranch)
	write("target_branch", ev.TargetBranch)
	write("head_sha", ev.HeadSHA)
	write("url", ev.URL)
	if strings.TrimSpace(ev.CommentBody) != "" {
		b.WriteString("\n### Triggering Comment\n")
		b.WriteString(cut(strings.TrimSpace(ev.CommentBody), 4000))
		b.WriteString("\n")
	}
	if strings.TrimSpace(ev.RawPayload) != "" {
		b.WriteString("\n### Payload\n```json\n")
		b.WriteString(cut(strings.TrimSpace(ev.RawPayload), 16000))
		b.WriteString("\n```\n")
	}
	return b.String()
}

// FollowUpPrompt builds a concise follow-up turn prompt when reusing an
// existing Session for the same PR, preserving prompt-cache prefix while
// supplying the new webhook event details.
func (ev WebhookEvent) FollowUpPrompt() string {
	var b strings.Builder
	b.WriteString(ev.PromptHeader())
	b.WriteString("\nA new webhook event arrived for this same pull request. Continue in this session using your existing context and the review instructions from the first message:\n")
	if strings.TrimSpace(ev.CommentBody) != "" {
		b.WriteString("- Address the triggering comment directly (inspect the latest diff or files only if needed) and reply on the PR with the review SHA marker.\n")
	} else {
		b.WriteString("- Inspect only what changed since your last review in this session, avoid repeating findings already raised and unchanged, and post any new actionable findings (or a brief LGTM update) with the new `head_sha` review marker.\n")
	}
	return b.String()
}

func sha256Equal(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ha := sha256.Sum256([]byte(a))
	hb := sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}

func verifyGitHubHMAC(secret, header string, body []byte) bool {
	if secret == "" || !strings.HasPrefix(header, "sha256=") {
		return false
	}
	got, err := hex.DecodeString(strings.TrimPrefix(header, "sha256="))
	if err != nil || len(got) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return subtle.ConstantTimeCompare(got, mac.Sum(nil)) == 1
}

// VerifyWebhook checks the request's signature or secret token against secret
// for provider ("git", "github", "codeup", or "generic") and returns the
// detected concrete platform ("github", "codeup", or "generic").
func VerifyWebhook(provider, secret string, headers http.Header, body []byte) (string, bool) {
	if secret == "" {
		return "", false
	}
	switch provider {
	case "", WebhookProviderGit:
		if headers.Get("X-Hub-Signature-256") != "" || headers.Get("X-GitHub-Event") != "" {
			return WebhookProviderGitHub, verifyGitHubHMAC(secret, headers.Get("X-Hub-Signature-256"), body)
		}
		if headers.Get("Codeup-Event") != "" || headers.Get("X-Codeup-Token") != "" {
			return WebhookProviderCodeup, sha256Equal(headers.Get("X-Codeup-Token"), secret)
		}
		return "", false
	case WebhookProviderGitHub:
		return WebhookProviderGitHub, verifyGitHubHMAC(secret, headers.Get("X-Hub-Signature-256"), body)
	case WebhookProviderCodeup:
		return WebhookProviderCodeup, sha256Equal(headers.Get("X-Codeup-Token"), secret)
	case WebhookProviderGeneric:
		if sig := headers.Get("X-Hub-Signature-256"); sig != "" {
			return WebhookProviderGeneric, verifyGitHubHMAC(secret, sig, body)
		}
		if tok := strings.TrimSpace(headers.Get("X-Webhook-Secret")); tok != "" {
			return WebhookProviderGeneric, sha256Equal(tok, secret)
		}
		auth := strings.TrimSpace(headers.Get("Authorization"))
		if len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
			return WebhookProviderGeneric, sha256Equal(strings.TrimSpace(auth[7:]), secret)
		}
		return WebhookProviderGeneric, false
	default:
		return "", false
	}
}

var (
	reviewMentionRe = regexp.MustCompile(`(?i)(?:^|[\s(])(?:@droi\b|/review\b)`)
	inlineCodeRe    = regexp.MustCompile("`[^`\n]*`")
)

func stripQuotedAndCode(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var kept []string
	inFence := false
	fenceChar := byte(0)
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !inFence {
			if strings.HasPrefix(trimmed, "```") {
				inFence, fenceChar = true, '`'
				continue
			}
			if strings.HasPrefix(trimmed, "~~~") {
				inFence, fenceChar = true, '~'
				continue
			}
			if strings.HasPrefix(trimmed, ">") {
				continue
			}
			kept = append(kept, inlineCodeRe.ReplaceAllString(line, " "))
			continue
		}
		if (fenceChar == '`' && strings.HasPrefix(trimmed, "```")) || (fenceChar == '~' && strings.HasPrefix(trimmed, "~~~")) {
			inFence = false
		}
	}
	return strings.Join(kept, "\n")
}

func containsReviewMention(text string) bool {
	if strings.Contains(text, PRReviewMarkerPrefix) {
		return false
	}
	return reviewMentionRe.MatchString(stripQuotedAndCode(text))
}

// PRTerminalEvent is a verified pull request merged, closed or reopened
// webhook event. It is used for Workstream notices, never to start an
// Automation run.
type PRTerminalEvent struct {
	Platform     string
	Repo         string
	RepoName     string
	Number       int
	Title        string
	URL          string
	SourceBranch string
	// State is "merged", "closed" or "open" (reopened).
	State string
}

// ParsePRTerminalEvent reads the merged/closed/reopened event of a verified
// GitHub or Codeup webhook. Official Codeup examples document only
// object_attributes.action = "open"; the merge/close/reopen action strings
// are matched by their common names and, when the action is absent, by the
// merge request's state.
func ParsePRTerminalEvent(platform string, headers http.Header, body []byte) (PRTerminalEvent, bool, error) {
	switch platform {
	case WebhookProviderGitHub:
		return parseGitHubTerminalEvent(headers, body)
	case WebhookProviderCodeup:
		return parseCodeupTerminalEvent(headers, body)
	}
	return PRTerminalEvent{}, false, nil
}

func parseGitHubTerminalEvent(headers http.Header, body []byte) (PRTerminalEvent, bool, error) {
	if strings.ToLower(strings.TrimSpace(headers.Get("X-GitHub-Event"))) != "pull_request" {
		return PRTerminalEvent{}, false, nil
	}
	var p struct {
		Action      string `json:"action"`
		Number      int    `json:"number"`
		PullRequest struct {
			Number  int    `json:"number"`
			Title   string `json:"title"`
			HTMLURL string `json:"html_url"`
			Merged  bool   `json:"merged"`
			Head    struct {
				Ref string `json:"ref"`
			} `json:"head"`
		} `json:"pull_request"`
		Repository struct {
			FullName string `json:"full_name"`
			Name     string `json:"name"`
		} `json:"repository"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return PRTerminalEvent{}, false, fmt.Errorf("invalid GitHub pull_request JSON: %w", err)
	}
	action := strings.ToLower(strings.TrimSpace(p.Action))
	var state string
	switch action {
	case "closed":
		if p.PullRequest.Merged {
			state = "merged"
		} else {
			state = "closed"
		}
	case "reopened":
		state = "open"
	default:
		return PRTerminalEvent{}, false, nil
	}
	num := p.PullRequest.Number
	if num == 0 {
		num = p.Number
	}
	if p.Repository.FullName == "" || num <= 0 {
		return PRTerminalEvent{}, false, nil
	}
	return PRTerminalEvent{
		Platform: WebhookProviderGitHub, Repo: p.Repository.FullName, RepoName: p.Repository.Name,
		Number: num, Title: p.PullRequest.Title, URL: p.PullRequest.HTMLURL,
		SourceBranch: p.PullRequest.Head.Ref, State: state,
	}, true, nil
}

func parseCodeupTerminalEvent(headers http.Header, body []byte) (PRTerminalEvent, bool, error) {
	var envelope struct {
		ObjectKind string `json:"object_kind"`
		Repository struct {
			Name     string `json:"name"`
			Homepage string `json:"homepage"`
		} `json:"repository"`
		ObjectAttributes json.RawMessage `json:"object_attributes"`
		MergeRequest     *struct {
			LocalID         int    `json:"local_id"`
			IID             int    `json:"iid"`
			ProjectID       int64  `json:"project_id"`
			TargetProjectID int64  `json:"target_project_id"`
			Title           string `json:"title"`
			State           string `json:"state"`
			Action          string `json:"action"`
			SourceBranch    string `json:"source_branch"`
			URL             string `json:"url"`
			WebURL          string `json:"web_url"`
		} `json:"merge_request"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return PRTerminalEvent{}, false, fmt.Errorf("invalid Codeup webhook JSON: %w", err)
	}
	eventHeader := strings.TrimSpace(headers.Get("Codeup-Event"))
	kind := strings.ToLower(strings.TrimSpace(envelope.ObjectKind))
	if !(kind == "merge_request" || strings.EqualFold(eventHeader, "Merge Request Hook")) {
		return PRTerminalEvent{}, false, nil
	}
	var mr struct {
		Action          string `json:"action"`
		State           string `json:"state"`
		LocalID         int    `json:"local_id"`
		IID             int    `json:"iid"`
		ProjectID       int64  `json:"project_id"`
		TargetProjectID int64  `json:"target_project_id"`
		Title           string `json:"title"`
		SourceBranch    string `json:"source_branch"`
		URL             string `json:"url"`
		WebURL          string `json:"web_url"`
	}
	if len(envelope.ObjectAttributes) > 0 && string(envelope.ObjectAttributes) != "null" {
		if err := json.Unmarshal(envelope.ObjectAttributes, &mr); err != nil {
			return PRTerminalEvent{}, false, fmt.Errorf("invalid Codeup merge_request attributes: %w", err)
		}
	}
	if m := envelope.MergeRequest; m != nil {
		if mr.Action == "" {
			mr.Action = m.Action
		}
		if mr.State == "" {
			mr.State = m.State
		}
		if mr.LocalID == 0 {
			mr.LocalID = m.LocalID
		}
		if mr.IID == 0 {
			mr.IID = m.IID
		}
		if mr.ProjectID == 0 {
			mr.ProjectID = m.ProjectID
		}
		if mr.TargetProjectID == 0 {
			mr.TargetProjectID = m.TargetProjectID
		}
		if mr.Title == "" {
			mr.Title = m.Title
		}
		if mr.SourceBranch == "" {
			mr.SourceBranch = m.SourceBranch
		}
		if mr.URL == "" {
			mr.URL = m.URL
		}
		if mr.WebURL == "" {
			mr.WebURL = m.WebURL
		}
	}
	action := strings.ToLower(strings.TrimSpace(mr.Action))
	stateField := strings.ToLower(strings.TrimSpace(mr.State))
	state := ""
	switch action {
	case "merge", "merged", "accept", "accepted":
		state = "merged"
	case "close", "closed":
		state = "closed"
	case "reopen", "reopened":
		state = "open"
	case "":
		switch stateField {
		case "merged":
			state = "merged"
		case "closed":
			state = "closed"
		}
	default:
		return PRTerminalEvent{}, false, nil
	}
	if state == "" {
		return PRTerminalEvent{}, false, nil
	}
	localID := mr.LocalID
	if localID == 0 {
		localID = mr.IID
	}
	projID := mr.ProjectID
	if projID == 0 {
		projID = mr.TargetProjectID
	}
	if projID <= 0 || localID <= 0 {
		return PRTerminalEvent{}, false, nil
	}
	url := mr.WebURL
	if url == "" {
		url = mr.URL
	}
	return PRTerminalEvent{
		Platform: WebhookProviderCodeup, Repo: strconv.FormatInt(projID, 10),
		RepoName: envelope.Repository.Name, Number: localID, Title: mr.Title,
		URL: url, SourceBranch: mr.SourceBranch, State: state,
	}, true, nil
}

// ParseWebhookEvent normalizes a verified webhook payload into a WebhookEvent.
// When relevant is false and err is nil, the event is intentionally ignored
// (e.g. ping, draft PR, merged/closed PR, or unrelated comment).
func ParseWebhookEvent(platform string, headers http.Header, body []byte) (ev WebhookEvent, relevant bool, ignoreReason string, err error) {
	switch platform {
	case WebhookProviderGitHub:
		return parseGitHubWebhook(headers, body)
	case WebhookProviderCodeup:
		return parseCodeupWebhook(headers, body)
	case WebhookProviderGeneric:
		return parseGenericWebhook(headers, body)
	default:
		return WebhookEvent{}, false, "", fmt.Errorf("unsupported webhook platform %q", platform)
	}
}

func parseGitHubWebhook(headers http.Header, body []byte) (WebhookEvent, bool, string, error) {
	event := strings.ToLower(strings.TrimSpace(headers.Get("X-GitHub-Event")))
	switch event {
	case "ping":
		return WebhookEvent{}, false, "ping", nil
	case "pull_request":
		var p struct {
			Action      string `json:"action"`
			Number      int    `json:"number"`
			PullRequest struct {
				Number  int    `json:"number"`
				Title   string `json:"title"`
				HTMLURL string `json:"html_url"`
				Draft   bool   `json:"draft"`
				State   string `json:"state"`
				User    struct {
					Login string `json:"login"`
				} `json:"user"`
				Head struct {
					Ref string `json:"ref"`
					SHA string `json:"sha"`
				} `json:"head"`
				Base struct {
					Ref string `json:"ref"`
				} `json:"base"`
			} `json:"pull_request"`
			Repository struct {
				FullName string `json:"full_name"`
				Name     string `json:"name"`
			} `json:"repository"`
		}
		if err := json.Unmarshal(body, &p); err != nil {
			return WebhookEvent{}, false, "", fmt.Errorf("invalid GitHub pull_request JSON: %w", err)
		}
		if p.PullRequest.Draft {
			return WebhookEvent{}, false, "draft pull request", nil
		}
		switch p.Action {
		case "opened", "reopened", "ready_for_review", "synchronize":
		default:
			return WebhookEvent{}, false, "ignored pull_request action " + p.Action, nil
		}
		num := p.PullRequest.Number
		if num == 0 {
			num = p.Number
		}
		repo := p.Repository.FullName
		if repo == "" || num <= 0 {
			return WebhookEvent{}, false, "", fmt.Errorf("GitHub pull_request missing repository or number")
		}
		prKey := fmt.Sprintf("github:%s#%d", repo, num)
		eventKey := prKey
		if p.PullRequest.Head.SHA != "" {
			eventKey = prKey + "@" + p.PullRequest.Head.SHA
		}
		return WebhookEvent{
			Platform:     WebhookProviderGitHub,
			EventType:    "pull_request",
			Action:       p.Action,
			Repo:         repo,
			RepoName:     p.Repository.Name,
			PRNumber:     num,
			Title:        p.PullRequest.Title,
			Author:       p.PullRequest.User.Login,
			SourceBranch: p.PullRequest.Head.Ref,
			TargetBranch: p.PullRequest.Base.Ref,
			HeadSHA:      p.PullRequest.Head.SHA,
			URL:          p.PullRequest.HTMLURL,
			PRKey:        prKey,
			EventKey:     eventKey,
			Summary:      fmt.Sprintf("github: %s #%d (%s)", repo, num, p.Action),
		}, true, "", nil

	case "issue_comment":
		var p struct {
			Action string `json:"action"`
			Issue  struct {
				Number      int    `json:"number"`
				Title       string `json:"title"`
				State       string `json:"state"`
				HTMLURL     string `json:"html_url"`
				PullRequest *struct {
					URL string `json:"url"`
				} `json:"pull_request"`
			} `json:"issue"`
			Comment struct {
				ID      int64  `json:"id"`
				Body    string `json:"body"`
				HTMLURL string `json:"html_url"`
				User    struct {
					Login string `json:"login"`
					Type  string `json:"type"`
				} `json:"user"`
			} `json:"comment"`
			Repository struct {
				FullName string `json:"full_name"`
				Name     string `json:"name"`
			} `json:"repository"`
		}
		if err := json.Unmarshal(body, &p); err != nil {
			return WebhookEvent{}, false, "", fmt.Errorf("invalid GitHub issue_comment JSON: %w", err)
		}
		if p.Action != "created" {
			return WebhookEvent{}, false, "ignored comment action " + p.Action, nil
		}
		if p.Issue.PullRequest == nil {
			return WebhookEvent{}, false, "issue comment is not on a pull request", nil
		}
		if p.Issue.State != "" && p.Issue.State != "open" {
			return WebhookEvent{}, false, "pull request is not open", nil
		}
		if strings.EqualFold(p.Comment.User.Type, "Bot") {
			return WebhookEvent{}, false, "bot comment", nil
		}
		if !containsReviewMention(p.Comment.Body) {
			return WebhookEvent{}, false, "comment does not mention @droi or /review", nil
		}
		repo := p.Repository.FullName
		num := p.Issue.Number
		if repo == "" || num <= 0 {
			return WebhookEvent{}, false, "", fmt.Errorf("GitHub issue_comment missing repository or PR number")
		}
		prKey := fmt.Sprintf("github:%s#%d", repo, num)
		eventKey := fmt.Sprintf("%s#comment-%d", prKey, p.Comment.ID)
		if p.Comment.ID == 0 {
			eventKey = ""
		}
		return WebhookEvent{
			Platform:    WebhookProviderGitHub,
			EventType:   "issue_comment",
			Action:      "comment",
			Repo:        repo,
			RepoName:    p.Repository.Name,
			PRNumber:    num,
			Title:       p.Issue.Title,
			Author:      p.Comment.User.Login,
			URL:         p.Issue.HTMLURL,
			CommentBody: p.Comment.Body,
			PRKey:       prKey,
			EventKey:    eventKey,
			Summary:     fmt.Sprintf("github: %s #%d (comment)", repo, num),
		}, true, "", nil

	default:
		return WebhookEvent{}, false, "ignored GitHub event " + event, nil
	}
}

func parseCodeupWebhook(headers http.Header, body []byte) (WebhookEvent, bool, string, error) {
	var envelope struct {
		ObjectKind string `json:"object_kind"`
		Repository struct {
			Name     string `json:"name"`
			Homepage string `json:"homepage"`
		} `json:"repository"`
		User struct {
			Name     string `json:"name"`
			Username string `json:"username"`
		} `json:"user"`
		ObjectAttributes json.RawMessage `json:"object_attributes"`
		MergeRequest     *struct {
			LocalID         int    `json:"local_id"`
			IID             int    `json:"iid"`
			ProjectID       int64  `json:"project_id"`
			TargetProjectID int64  `json:"target_project_id"`
			Title           string `json:"title"`
			State           string `json:"state"`
			WorkInProgress  bool   `json:"work_in_progress"`
			SourceBranch    string `json:"source_branch"`
			TargetBranch    string `json:"target_branch"`
			URL             string `json:"url"`
			LastCommit      struct {
				ID string `json:"id"`
			} `json:"last_commit"`
		} `json:"merge_request"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return WebhookEvent{}, false, "", fmt.Errorf("invalid Codeup webhook JSON: %w", err)
	}
	eventHeader := strings.TrimSpace(headers.Get("Codeup-Event"))
	kind := strings.ToLower(strings.TrimSpace(envelope.ObjectKind))

	switch {
	case kind == "merge_request" || strings.EqualFold(eventHeader, "Merge Request Hook"):
		var mr struct {
			Action         string `json:"action"`
			IsUpdateByPush bool   `json:"is_update_by_push"`
			WorkInProgress bool   `json:"work_in_progress"`
			State          string `json:"state"`
			LocalID        int    `json:"local_id"`
			IID            int    `json:"iid"`
			ProjectID      int64  `json:"project_id"`
			TargetProjID   int64  `json:"target_project_id"`
			Title          string `json:"title"`
			SourceBranch   string `json:"source_branch"`
			TargetBranch   string `json:"target_branch"`
			URL            string `json:"url"`
			LastCommit     struct {
				ID string `json:"id"`
			} `json:"last_commit"`
		}
		if err := json.Unmarshal(envelope.ObjectAttributes, &mr); err != nil {
			return WebhookEvent{}, false, "", fmt.Errorf("invalid Codeup merge_request attributes: %w", err)
		}
		if mr.WorkInProgress {
			return WebhookEvent{}, false, "work-in-progress merge request", nil
		}
		action := strings.ToLower(strings.TrimSpace(mr.Action))
		normalizedAction := action
		switch action {
		case "open", "reopen":
		case "update":
			if !mr.IsUpdateByPush {
				return WebhookEvent{}, false, "merge request metadata update without push", nil
			}
			normalizedAction = "push_update"
		default:
			return WebhookEvent{}, false, "ignored merge_request action " + action, nil
		}
		localID := mr.LocalID
		if localID == 0 {
			localID = mr.IID
		}
		projID := mr.ProjectID
		if projID == 0 {
			projID = mr.TargetProjID
		}
		if projID <= 0 || localID <= 0 {
			return WebhookEvent{}, false, "", fmt.Errorf("Codeup merge_request missing project_id or local_id")
		}
		repoID := strconv.FormatInt(projID, 10)
		repoLabel := envelope.Repository.Name
		if repoLabel == "" {
			repoLabel = repoID
		}
		author := envelope.User.Name
		if author == "" {
			author = envelope.User.Username
		}
		prKey := fmt.Sprintf("codeup:%s!%d", repoID, localID)
		eventKey := prKey
		if mr.LastCommit.ID != "" {
			eventKey = prKey + "@" + mr.LastCommit.ID
		}
		return WebhookEvent{
			Platform:     WebhookProviderCodeup,
			EventType:    "merge_request",
			Action:       normalizedAction,
			Repo:         repoID,
			RepoName:     envelope.Repository.Name,
			PRNumber:     localID,
			Title:        mr.Title,
			Author:       author,
			SourceBranch: mr.SourceBranch,
			TargetBranch: mr.TargetBranch,
			HeadSHA:      mr.LastCommit.ID,
			URL:          mr.URL,
			PRKey:        prKey,
			EventKey:     eventKey,
			Summary:      fmt.Sprintf("codeup: %s !%d (%s)", repoLabel, localID, normalizedAction),
		}, true, "", nil

	case kind == "note" || strings.EqualFold(eventHeader, "Note Hook"):
		var note struct {
			ID           int64  `json:"id"`
			Note         string `json:"note"`
			NoteBizID    string `json:"note_biz_id"`
			NoteableType string `json:"noteable_type"`
			System       bool   `json:"system"`
			ProjectID    int64  `json:"project_id"`
			URL          string `json:"url"`
		}
		if err := json.Unmarshal(envelope.ObjectAttributes, &note); err != nil {
			return WebhookEvent{}, false, "", fmt.Errorf("invalid Codeup note attributes: %w", err)
		}
		if note.System {
			return WebhookEvent{}, false, "system note", nil
		}
		if !strings.EqualFold(note.NoteableType, "MergeRequest") || envelope.MergeRequest == nil {
			return WebhookEvent{}, false, "note is not on a merge request", nil
		}
		if envelope.MergeRequest.WorkInProgress {
			return WebhookEvent{}, false, "work-in-progress merge request", nil
		}
		mrState := strings.ToLower(strings.TrimSpace(envelope.MergeRequest.State))
		if mrState != "" && mrState != "opened" && mrState != "open" && mrState != "reopened" {
			return WebhookEvent{}, false, "merge request is not open (" + mrState + ")", nil
		}
		if !containsReviewMention(note.Note) {
			return WebhookEvent{}, false, "note does not mention @droi or /review", nil
		}
		projID := envelope.MergeRequest.ProjectID
		if projID == 0 {
			projID = envelope.MergeRequest.TargetProjectID
		}
		if projID == 0 {
			projID = note.ProjectID
		}
		localID := envelope.MergeRequest.LocalID
		if localID == 0 {
			localID = envelope.MergeRequest.IID
		}
		if projID <= 0 || localID <= 0 {
			return WebhookEvent{}, false, "", fmt.Errorf("Codeup note missing project_id or local_id")
		}
		repoID := strconv.FormatInt(projID, 10)
		repoLabel := envelope.Repository.Name
		if repoLabel == "" {
			repoLabel = repoID
		}
		author := envelope.User.Name
		if author == "" {
			author = envelope.User.Username
		}
		prKey := fmt.Sprintf("codeup:%s!%d", repoID, localID)
		eventKey := ""
		if note.NoteBizID != "" {
			eventKey = prKey + "#note-" + note.NoteBizID
		} else if note.ID > 0 {
			eventKey = fmt.Sprintf("%s#note-%d", prKey, note.ID)
		}
		return WebhookEvent{
			Platform:     WebhookProviderCodeup,
			EventType:    "note",
			Action:       "comment",
			Repo:         repoID,
			RepoName:     envelope.Repository.Name,
			PRNumber:     localID,
			Title:        envelope.MergeRequest.Title,
			Author:       author,
			SourceBranch: envelope.MergeRequest.SourceBranch,
			TargetBranch: envelope.MergeRequest.TargetBranch,
			HeadSHA:      envelope.MergeRequest.LastCommit.ID,
			URL:          envelope.MergeRequest.URL,
			CommentBody:  note.Note,
			PRKey:        prKey,
			EventKey:     eventKey,
			Summary:      fmt.Sprintf("codeup: %s !%d (comment)", repoLabel, localID),
		}, true, "", nil

	default:
		return WebhookEvent{}, false, "ignored Codeup event " + kind, nil
	}
}

func parseGenericWebhook(headers http.Header, body []byte) (WebhookEvent, bool, string, error) {
	eventKey := strings.TrimSpace(headers.Get("X-Delivery-ID"))
	if eventKey == "" {
		eventKey = strings.TrimSpace(headers.Get("X-Event-ID"))
	}
	eventType := strings.TrimSpace(headers.Get("X-Event-Type"))
	if eventType == "" {
		eventType = "webhook"
	}
	summary := "webhook: " + eventType
	return WebhookEvent{
		Platform:   WebhookProviderGeneric,
		EventType:  eventType,
		Action:     "received",
		RawPayload: string(body),
		EventKey:   eventKey,
		Summary:    summary,
	}, true, "", nil
}

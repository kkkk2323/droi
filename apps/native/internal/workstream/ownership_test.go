package workstream

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/internal/ownership"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/webhook"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
)

func newOwnershipTestCoordinator(t *testing.T) *Coordinator {
	t.Helper()
	dir := t.TempDir()
	now := func() time.Time { return time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC) }
	logf := func(s string) { t.Log(s) }
	return &Coordinator{
		cfg:       Config{Dir: dir, Now: now, Log: logf},
		ownership: ownership.Open(filepath.Join(dir, "ownership.json"), now, logf),
		all:       map[string]*Workstream{},
	}
}

type ownershipPortalParser struct{}

func (ownershipPortalParser) Name() string { return "ownership-portal-test" }

func (ownershipPortalParser) ParsePRLink(raw string) (webhook.PRLink, bool) {
	const prefix = "https://portal.example.com/prs/12345/"
	if !strings.HasPrefix(raw, prefix) {
		return webhook.PRLink{}, false
	}
	n, err := strconv.Atoi(strings.TrimPrefix(raw, prefix))
	if err != nil || n <= 0 {
		return webhook.PRLink{}, false
	}
	return webhook.PRLink{
		Platform: "codeup", NativeKey: "12345", Host: "codeup.example.com",
		Number: n, URL: raw,
	}, true
}

func (p ownershipPortalParser) ExtractPRLinks(text string) []webhook.PRLink {
	var out []webhook.PRLink
	for _, field := range strings.Fields(text) {
		field = strings.Trim(field, ".,;()[]")
		if link, ok := p.ParsePRLink(field); ok {
			out = append(out, link)
		}
	}
	return out
}

type ownershipParseOnlyParser struct{}

func (ownershipParseOnlyParser) Name() string { return "ownership-parse-only-test" }

func (ownershipParseOnlyParser) ParsePRLink(raw string) (webhook.PRLink, bool) {
	const prefix = "https://portal.example.com/prs/12345/"
	if !strings.HasPrefix(raw, prefix) {
		return webhook.PRLink{}, false
	}
	n, err := strconv.Atoi(strings.TrimPrefix(raw, prefix))
	if err != nil || n <= 0 {
		return webhook.PRLink{}, false
	}
	return webhook.PRLink{
		Platform: "codeup", NativeKey: "12345", Host: "codeup.example.com",
		Number: n, URL: raw,
	}, true
}

func (ownershipParseOnlyParser) ExtractPRLinks(string) []webhook.PRLink { return nil }

func TestResolveWebhookOwnershipTaskUsesParsePRLink(t *testing.T) {
	ownership.ResetPRLinkParsersForTest()
	t.Cleanup(ownership.ResetPRLinkParsersForTest)
	if err := ownership.RegisterPRLinkParser(ownershipParseOnlyParser{}); err != nil {
		t.Fatal(err)
	}
	c := newOwnershipTestCoordinator(t)
	ctx := context.Background()
	repo := ownershipWorkspaceRepo(t, "https://codeup.example.com/org/monorepo.git")
	c.all = map[string]*Workstream{
		"ws-parse": {
			ID: "ws-parse", Title: "Parse only parser", Workspace: repo,
			Agents: []*Agent{
				{SessionID: "ses-link", Title: "Link owner", Branch: "feat/link"},
				{SessionID: "ses-field", Title: "Field owner", Branch: "feat/field"},
			},
		},
	}
	writeOwnershipTask(t, c, "ws-parse", "parse-link-task",
		[]gateway.WorkstreamTaskLink{
			{Type: "session_id", Value: "ses-link"},
			{Type: "pr_url", Value: "https://portal.example.com/prs/12345/31"},
		}, nil)
	writeOwnershipTask(t, c, "ws-parse", "parse-field-task", nil, map[string]any{
		"owner_agent": "Field owner",
		"pr_url":      "https://portal.example.com/prs/12345/32",
	})
	for _, tc := range []struct {
		number int
		agent  string
	}{
		{31, "ses-link"},
		{32, "ses-field"},
	} {
		ev := automations.WebhookEvent{
			Platform: "codeup", EventType: "merge_request", Action: "opened",
			Repo: "12345", RepoURL: "https://codeup.example.com/org/monorepo.git",
			PRNumber: tc.number,
		}
		dec := c.ResolveWebhookOwnership(ctx, ev)
		if !dec.Matched || dec.WorkstreamID != "ws-parse" || dec.AgentSessionID != tc.agent ||
			dec.Reason != ownership.ReasonPROwner {
			t.Fatalf("PR %d ownership = %+v", tc.number, dec)
		}
	}
}

func TestResolveWebhookOwnershipCustomPortalParserNoBranch(t *testing.T) {
	ownership.ResetPRLinkParsersForTest()
	t.Cleanup(ownership.ResetPRLinkParsersForTest)
	if err := ownership.RegisterPRLinkParser(ownershipPortalParser{}); err != nil {
		t.Fatal(err)
	}
	c := newOwnershipTestCoordinator(t)
	ctx := context.Background()
	repo := ownershipWorkspaceRepo(t, "https://codeup.example.com/org/monorepo.git")
	wsP := &Workstream{
		ID: "ws-portal", Title: "Portal linkage", Workspace: repo,
		Agents: []*Agent{{
			SessionID: "ses-p1", Title: "Portal API",
			WorktreePath: ownershipBranchWorktree(t, "feat/other"), Branch: "feat/other",
		}},
	}
	wsR := &Workstream{
		ID: "ws-report", Title: "Report linkage",
		Workspace: ownershipWorkspaceRepo(t, "https://codeup.example.com/org/other.git"),
		Agents: []*Agent{{
			SessionID: "ses-r1", Title: "Report agent", Branch: "feat/report",
			LastReport: &Report{Kind: "done", Text: "Opened https://portal.example.com/prs/12345/30", At: "2026-12-29T10:00:00Z"},
		}},
	}
	c.all = map[string]*Workstream{"ws-portal": wsP, "ws-report": wsR}
	writeOwnershipTask(t, c, "ws-portal", "portal-task", []gateway.WorkstreamTaskLink{
		{Type: "session_id", Value: "ses-p1"},
		{Type: "pr_url", Value: "https://portal.example.com/prs/12345/29"},
	}, nil)

	ev := automations.WebhookEvent{
		Platform: "codeup", EventType: "merge_request", Action: "push_update",
		Repo: "12345", RepoURL: "https://codeup.example.com/org/monorepo.git", PRNumber: 29,
	}
	if dec := c.ResolveWebhookOwnership(ctx, ev); !dec.Matched || dec.WorkstreamID != "ws-portal" ||
		dec.AgentSessionID != "ses-p1" || dec.Reason != ownership.ReasonPROwner {
		t.Fatalf("task portal PR ownership = %+v", dec)
	}
	reopened := ownership.Open(filepath.Join(c.cfg.Dir, "ownership.json"), nil, nil)
	found := false
	for _, e := range reopened.Entries() {
		if e.PRNumber != 29 {
			continue
		}
		found = true
		if e.URL != "https://portal.example.com/prs/12345/29" || e.Repo.Platform != "codeup" ||
			e.Repo.NativeKey != "12345" || e.Repo.Host != "codeup.example.com" ||
			e.TaskID != "portal-task" || e.Source != ownership.SourceTask {
			t.Fatalf("portal ownership entry = %+v", e)
		}
	}
	if !found {
		t.Fatalf("portal PR entry missing: %+v", reopened.Entries())
	}

	reportEv := automations.WebhookEvent{
		Platform: "codeup", EventType: "merge_request", Action: "opened",
		Repo: "12345", RepoURL: "https://codeup.example.com/org/monorepo.git", PRNumber: 30,
	}
	if dec := c.ResolveWebhookOwnership(ctx, reportEv); !dec.Matched || dec.WorkstreamID != "ws-report" ||
		dec.AgentSessionID != "ses-r1" || dec.Reason != ownership.ReasonPROwner {
		t.Fatalf("report portal PR ownership = %+v", dec)
	}

	otherEv := ev
	otherEv.RepoURL = "https://codeup.other.example.com/org/monorepo.git"
	if dec := c.ResolveWebhookOwnership(ctx, otherEv); dec.Matched {
		t.Fatalf("cross-host portal event matched %+v", dec)
	}
}

func ownershipWorkspaceRepo(t *testing.T, remote string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "repo")
	writeOwnershipFile(t, filepath.Join(dir, ".git", "config"), "[remote \"origin\"]\n\turl = "+remote+"\n")
	return dir
}

func ownershipBranchWorktree(t *testing.T, branch string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "wt")
	writeOwnershipFile(t, filepath.Join(dir, ".git", "HEAD"), "ref: refs/heads/"+branch+"\n")
	return dir
}

func writeOwnershipFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o666); err != nil {
		t.Fatal(err)
	}
}

func writeOwnershipTask(t *testing.T, c *Coordinator, wsID, id string, links []gateway.WorkstreamTaskLink, fields map[string]any) {
	t.Helper()
	now := c.cfg.Now().UTC().Format(time.RFC3339)
	rec := TaskRecord{
		ID: id, Title: "Owned PR", Status: TaskInReview, Links: links, Fields: fields,
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}
	b, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	writeOwnershipFile(t, filepath.Join(c.SharedFolder(wsID), tasksDirName, id, taskFileName), string(b))
}

func TestResolveWebhookOwnershipPRSourcesBranchFeedbackAndCodeup(t *testing.T) {
	c := newOwnershipTestCoordinator(t)
	ctx := context.Background()
	repo := ownershipWorkspaceRepo(t, "git@github.com:example/monorepo.git")
	wsA := &Workstream{
		ID: "ws-a", Title: "Payments", Workspace: repo,
		Agents: []*Agent{{SessionID: "ses-a1", Title: "API", WorktreePath: ownershipBranchWorktree(t, "feat/pay"), Branch: "feat/pay"}},
	}
	wsB := &Workstream{
		ID: "ws-b", Title: "Billing", Workspace: repo,
		Agents: []*Agent{{SessionID: "ses-b1", Title: "Web", WorktreePath: ownershipBranchWorktree(t, "feat/web"), Branch: "feat/web"}},
	}
	c.all = map[string]*Workstream{"ws-a": wsA, "ws-b": wsB}

	writeOwnershipTask(t, c, "ws-a", "pr-task-1",
		[]gateway.WorkstreamTaskLink{
			{Type: "session_id", Value: "ses-a1"},
			{Type: "pr_url", Value: "https://github.com/example/monorepo/pull/101"},
		}, nil)
	ev := automations.WebhookEvent{
		Platform: "github", EventType: "pull_request", Action: "opened",
		Repo: "example/monorepo", RepoURL: "https://github.com/example/monorepo",
		URL: "https://github.com/example/monorepo/pull/101", PRNumber: 101, SourceBranch: "feat/web",
	}
	if dec := c.ResolveWebhookOwnership(ctx, ev); !dec.Matched || dec.WorkstreamID != "ws-a" || dec.AgentSessionID != "ses-a1" || dec.Reason != ownership.ReasonPROwner {
		t.Fatalf("task PR ownership = %+v", dec)
	}

	branchEv := automations.WebhookEvent{
		Platform: "github", EventType: "pull_request", Action: "synchronize",
		Repo: "example/monorepo", RepoURL: "https://github.com/example/monorepo",
		URL: "https://github.com/example/monorepo/pull/102", PRNumber: 102,
		SourceBranch: "feat/pay", TargetBranch: "main",
	}
	if dec := c.ResolveWebhookOwnership(ctx, branchEv); !dec.Matched || dec.WorkstreamID != "ws-a" || dec.AgentSessionID != "ses-a1" || dec.Reason != ownership.ReasonBranchOwner {
		t.Fatalf("branch ownership = %+v", dec)
	}
	reopened := ownership.Open(filepath.Join(c.cfg.Dir, "ownership.json"), nil, nil)
	foundFeedback := false
	for _, e := range reopened.Entries() {
		if e.PRNumber == 102 && e.WorkstreamID == "ws-a" && e.AgentSessionID == "ses-a1" && e.Source == ownership.SourceBranch {
			foundFeedback = true
		}
	}
	if !foundFeedback {
		t.Fatalf("branch feedback not persisted: %+v", reopened.Entries())
	}

	commentEv := automations.WebhookEvent{
		Platform: "github", EventType: "issue_comment", Action: "comment",
		Repo: "example/monorepo", RepoURL: "https://github.com/example/monorepo",
		URL: "https://github.com/example/monorepo/pull/102", PRNumber: 102,
	}
	if dec := c.ResolveWebhookOwnership(ctx, commentEv); !dec.Matched || dec.WorkstreamID != "ws-a" || dec.AgentSessionID != "ses-a1" || dec.Reason != ownership.ReasonPROwner {
		t.Fatalf("comment after branch feedback = %+v", dec)
	}

	wsA.Agents[0].LastReport = &Report{Kind: "done", Text: "Opened https://github.com/example/monorepo/pull/103", At: "2026-12-29T10:00:00Z"}
	reportEv := automations.WebhookEvent{
		Platform: "github", EventType: "pull_request", Action: "opened",
		Repo: "example/monorepo", RepoURL: "https://github.com/example/monorepo",
		URL: "https://github.com/example/monorepo/pull/103", PRNumber: 103,
	}
	if dec := c.ResolveWebhookOwnership(ctx, reportEv); !dec.Matched || dec.WorkstreamID != "ws-a" || dec.AgentSessionID != "ses-a1" || dec.Reason != ownership.ReasonPROwner {
		t.Fatalf("LastReport ownership = %+v", dec)
	}

	writeOwnershipTask(t, c, "ws-a", "pr-task-2", nil, map[string]any{
		"owner_agent": "API",
		"pr_url":      "https://github.com/example/monorepo/pull/105",
	})
	fieldEv := reportEv
	fieldEv.PRNumber, fieldEv.URL = 105, "https://github.com/example/monorepo/pull/105"
	if dec := c.ResolveWebhookOwnership(ctx, fieldEv); !dec.Matched || dec.WorkstreamID != "ws-a" || dec.AgentSessionID != "ses-a1" {
		t.Fatalf("task field owner = %+v", dec)
	}

	writeOwnershipTask(t, c, "ws-a", "pr-task-3",
		[]gateway.WorkstreamTaskLink{{Type: "pr_url", Value: "https://github.com/example/monorepo/pull/106"}}, nil)
	wsEv := reportEv
	wsEv.PRNumber, wsEv.URL = 106, "https://github.com/example/monorepo/pull/106"
	if dec := c.ResolveWebhookOwnership(ctx, wsEv); !dec.Matched || dec.WorkstreamID != "ws-a" || dec.AgentSessionID != "" || dec.Reason != ownership.ReasonPROwner {
		t.Fatalf("workstream-level task ownership = %+v", dec)
	}

	c.all["ws-c"] = &Workstream{
		ID: "ws-c", Title: "Refunds", Workspace: ownershipWorkspaceRepo(t, "https://codeup.example.com/team/web.git"),
		Agents: []*Agent{{SessionID: "ses-c1", Title: "Reader", WorktreePath: ownershipBranchWorktree(t, "feat/refund"), Branch: "feat/refund"}},
	}
	codeupBranch := automations.WebhookEvent{
		Platform: "codeup", EventType: "merge_request", Action: "push_update",
		Repo: "123456", RepoURL: "https://codeup.example.com/team/web.git",
		URL: "https://codeup.example.com/team/web/change/42", PRNumber: 42, SourceBranch: "feat/refund",
	}
	if dec := c.ResolveWebhookOwnership(ctx, codeupBranch); !dec.Matched || dec.WorkstreamID != "ws-c" || dec.AgentSessionID != "ses-c1" || dec.Reason != ownership.ReasonBranchOwner {
		t.Fatalf("codeup branch ownership = %+v", dec)
	}
	codeupNote := automations.WebhookEvent{
		Platform: "codeup", EventType: "note", Action: "comment",
		Repo: "123456", RepoURL: "https://codeup.example.com/team/web.git",
		URL: "https://codeup.example.com/team/web/change/42", PRNumber: 42,
	}
	if dec := c.ResolveWebhookOwnership(ctx, codeupNote); !dec.Matched || dec.WorkstreamID != "ws-c" || dec.AgentSessionID != "ses-c1" || dec.Reason != ownership.ReasonPROwner {
		t.Fatalf("codeup note after branch feedback = %+v", dec)
	}
}

func TestResolveWebhookOwnershipIgnoresTargetBranchArchivedAndListener(t *testing.T) {
	c := newOwnershipTestCoordinator(t)
	ctx := context.Background()
	repo := ownershipWorkspaceRepo(t, "https://github.com/example/monorepo.git")
	c.all = map[string]*Workstream{
		"ws-a": {
			ID: "ws-a", Title: "Payments", Workspace: repo,
			Agents: []*Agent{
				{SessionID: "ses-a1", Title: "API", WorktreePath: ownershipBranchWorktree(t, "mainline"), Branch: "mainline"},
				{SessionID: "ses-a2", Title: "Old", WorktreePath: ownershipBranchWorktree(t, "feat/archived-agent"), Branch: "feat/archived-agent", ArchivedAt: "2026-12-28T00:00:00Z"},
				{SessionID: "ses-a3", Title: "Listener", Branch: "feat/listener", Unattended: true},
			},
		},
		"ws-b": {
			ID: "ws-b", Title: "Billing", Workspace: repo,
			Agents: []*Agent{{SessionID: "ses-b1", Title: "Web", WorktreePath: ownershipBranchWorktree(t, "feat/live"), Branch: "feat/live"}},
		},
		"ws-archived": {
			ID: "ws-archived", Title: "Old workstream", Workspace: repo, ArchivedAt: "2026-12-28T00:00:00Z",
			Agents: []*Agent{{SessionID: "ses-old", Title: "Dead", WorktreePath: ownershipBranchWorktree(t, "feat/archived-ws"), Branch: "feat/archived-ws"}},
		},
	}
	resolve := func(source, target string) ownership.Decision {
		return c.ResolveWebhookOwnership(ctx, automations.WebhookEvent{
			Platform: "github", EventType: "pull_request", Action: "synchronize",
			Repo: "example/monorepo", RepoURL: "https://github.com/example/monorepo",
			SourceBranch: source, TargetBranch: target,
		})
	}
	if dec := resolve("feat/other", "mainline"); dec.Matched || dec.Reason != ownership.ReasonNotOwned {
		t.Fatalf("target branch matched: %+v", dec)
	}
	if dec := resolve("", "mainline"); dec.Matched || dec.Reason != ownership.ReasonNotOwned {
		t.Fatalf("target-only branch matched: %+v", dec)
	}
	if dec := resolve("feat/archived-ws", ""); dec.Matched || dec.Reason != ownership.ReasonNotOwned {
		t.Fatalf("archived workstream matched: %+v", dec)
	}
	if dec := resolve("feat/archived-agent", ""); dec.Matched || dec.Reason != ownership.ReasonNotOwned {
		t.Fatalf("archived agent matched: %+v", dec)
	}
	if dec := resolve("feat/listener", ""); dec.Matched || dec.Reason != ownership.ReasonNotOwned {
		t.Fatalf("listener matched branch: %+v", dec)
	}
	if dec := resolve("feat/live", ""); !dec.Matched || dec.WorkstreamID != "ws-b" || dec.Reason != ownership.ReasonBranchOwner {
		t.Fatalf("active agent branch = %+v", dec)
	}
}

func TestResolveWebhookOwnershipConflictsSharedAndRepoName(t *testing.T) {
	c := newOwnershipTestCoordinator(t)
	ctx := context.Background()
	repo := ownershipWorkspaceRepo(t, "https://github.com/example/monorepo.git")
	ws1 := &Workstream{
		ID: "ws-1", Title: "One", Workspace: repo,
		Agents: []*Agent{
			{SessionID: "ses-1a", Title: "Alpha", WorktreePath: ownershipBranchWorktree(t, "feat/shared"), Branch: "feat/shared"},
			{SessionID: "ses-1b", Title: "Beta", WorktreePath: ownershipBranchWorktree(t, "feat/other"), Branch: "feat/other"},
		},
	}
	ws2 := &Workstream{
		ID: "ws-2", Title: "Two", Workspace: repo,
		Agents: []*Agent{{SessionID: "ses-2a", Title: "Gamma", WorktreePath: ownershipBranchWorktree(t, "feat/shared"), Branch: "feat/shared"}},
	}
	c.all = map[string]*Workstream{"ws-1": ws1, "ws-2": ws2}
	event := func(pr int, source string) automations.WebhookEvent {
		url := ""
		if pr > 0 {
			url = "https://github.com/example/monorepo/pull/" + itoa(pr)
		}
		return automations.WebhookEvent{
			Platform: "github", EventType: "pull_request", Action: "opened",
			Repo: "example/monorepo", RepoURL: "https://github.com/example/monorepo",
			URL: url, PRNumber: pr, SourceBranch: source,
		}
	}
	if dec := c.ResolveWebhookOwnership(ctx, event(0, "feat/shared")); dec.Matched || dec.Reason != ownership.ReasonAmbiguousBranchOwner {
		t.Fatalf("cross-workstream shared branch = %+v", dec)
	}
	ws2.Agents[0].Branch = "feat/elsewhere"
	ws2.Agents[0].WorktreePath = ownershipBranchWorktree(t, "feat/elsewhere")
	ws1.Agents[1].Branch = "feat/shared"
	ws1.Agents[1].WorktreePath = ownershipBranchWorktree(t, "feat/shared")
	if dec := c.ResolveWebhookOwnership(ctx, event(0, "feat/shared")); !dec.Matched || dec.WorkstreamID != "ws-1" || dec.AgentSessionID != "" || dec.Reason != ownership.ReasonOwnedBranchShared {
		t.Fatalf("same-workstream shared branch = %+v", dec)
	}

	writeOwnershipTask(t, c, "ws-1", "pr-task-1",
		[]gateway.WorkstreamTaskLink{{Type: "session_id", Value: "ses-1a"}, {Type: "pr_url", Value: "https://github.com/example/monorepo/pull/200"}}, nil)
	writeOwnershipTask(t, c, "ws-2", "pr-task-1",
		[]gateway.WorkstreamTaskLink{{Type: "session_id", Value: "ses-2a"}, {Type: "pr_url", Value: "https://github.com/example/monorepo/pull/200"}}, nil)
	if dec := c.ResolveWebhookOwnership(ctx, event(200, "")); dec.Matched || dec.Reason != ownership.ReasonAmbiguousPROwner {
		t.Fatalf("cross-workstream exact PR = %+v", dec)
	}

	ws2.Agents[0].Branch = "feat/other"
	ws2.Agents[0].WorktreePath = ownershipBranchWorktree(t, "feat/other")
	writeOwnershipTask(t, c, "ws-1", "pr-task-2",
		[]gateway.WorkstreamTaskLink{{Type: "session_id", Value: "ses-1a"}, {Type: "pr_url", Value: "https://github.com/example/monorepo/pull/201"}}, nil)
	if dec := c.ResolveWebhookOwnership(ctx, event(201, "feat/other")); !dec.Matched || dec.WorkstreamID != "ws-1" || dec.AgentSessionID != "ses-1a" || dec.Reason != ownership.ReasonPROwner {
		t.Fatalf("exact PR did not outrank other workstream branch = %+v", dec)
	}

	byName := automations.WebhookEvent{
		Platform: "github", EventType: "pull_request", Action: "opened",
		RepoName: "monorepo", SourceBranch: "feat/shared",
	}
	if dec := c.ResolveWebhookOwnership(ctx, byName); dec.Matched || dec.Reason != ownership.ReasonNotOwned {
		t.Fatalf("RepoName only matched = %+v", dec)
	}
}

func TestAgentLastReplyAndReportFeedOwnership(t *testing.T) {
	t.Parallel()
	const replyURL = "https://github.com/example/monorepo/pull/77"
	const reportURL = "https://github.com/example/monorepo/pull/78"
	f := newFixture(t, fakedaemon.Scenario{Turn: reply("Opened " + replyURL + " for review.")})
	made := f.create("", "")
	id := f.spawn(made.OrchestratorID, "API", "Open a pull request.")
	f.idle(id)
	issueEvent := func(url string, number int) automations.WebhookEvent {
		return automations.WebhookEvent{
			Platform: "github", EventType: "issue_comment", Action: "comment",
			Repo: "example/monorepo", RepoURL: "https://github.com/example/monorepo",
			URL: url, PRNumber: number,
		}
	}
	f.waitFor("LastReply ownership", func() bool {
		dec := f.c.ResolveWebhookOwnership(f.ctx, issueEvent(replyURL, 77))
		return dec.Matched && dec.WorkstreamID == made.WorkstreamID && dec.AgentSessionID == id && dec.Reason == ownership.ReasonPROwner
	})
	if _, err := f.call(ToolReport, map[string]any{"kind": "done", "message": "Also opened " + reportURL}, id); err != nil {
		t.Fatal(err)
	}
	dec := f.c.ResolveWebhookOwnership(f.ctx, issueEvent(reportURL, 78))
	if !dec.Matched || dec.WorkstreamID != made.WorkstreamID || dec.AgentSessionID != id || dec.Reason != ownership.ReasonPROwner {
		t.Fatalf("report ownership = %+v", dec)
	}
	stored := ownership.Open(filepath.Join(f.c.cfg.Dir, "ownership.json"), nil, nil)
	sources := map[int]string{}
	for _, e := range stored.Entries() {
		sources[e.PRNumber] = e.Source
	}
	if sources[77] != ownership.SourceReply || sources[78] != ownership.SourceReport {
		t.Fatalf("ownership sources = %+v", sources)
	}
}

func TestResolveWebhookOwnershipCrossHostAndPlatform(t *testing.T) {
	c := newOwnershipTestCoordinator(t)
	ctx := context.Background()
	enterpriseRepo := ownershipWorkspaceRepo(t, "git@github.example.com:example/monorepo.git")
	gitlabRepo := ownershipWorkspaceRepo(t, "https://gitlab.example.com/example/monorepo.git")
	githubRepo := ownershipWorkspaceRepo(t, "https://github.com/example/monorepo.git")
	agent := func(id string) []*Agent {
		return []*Agent{{SessionID: id, Title: id, WorktreePath: ownershipBranchWorktree(t, "feat/cross"), Branch: "feat/cross"}}
	}
	c.all = map[string]*Workstream{
		"ws-enterprise": {ID: "ws-enterprise", Title: "Enterprise", Workspace: enterpriseRepo, Agents: agent("ses-ent")},
		"ws-gitlab":     {ID: "ws-gitlab", Title: "GitLab", Workspace: gitlabRepo, Agents: agent("ses-gl")},
	}
	event := automations.WebhookEvent{
		Platform: "github", EventType: "pull_request", Action: "opened",
		Repo: "example/monorepo", RepoURL: "https://github.com/example/monorepo",
		URL: "https://github.com/example/monorepo/pull/1", PRNumber: 1, SourceBranch: "feat/cross",
	}
	if dec := c.ResolveWebhookOwnership(ctx, event); dec.Matched || dec.Reason != ownership.ReasonNotOwned {
		t.Fatalf("cross-host/public GitHub matched: %+v", dec)
	}
	c.all["ws-github"] = &Workstream{ID: "ws-github", Title: "GitHub", Workspace: githubRepo, Agents: agent("ses-gh")}
	if dec := c.ResolveWebhookOwnership(ctx, event); !dec.Matched || dec.WorkstreamID != "ws-github" || dec.AgentSessionID != "ses-gh" || dec.Reason != ownership.ReasonBranchOwner {
		t.Fatalf("same-host GitHub branch ownership = %+v", dec)
	}
	writeOwnershipTask(t, c, "ws-enterprise", "ent-task",
		[]gateway.WorkstreamTaskLink{
			{Type: "session_id", Value: "ses-ent"},
			{Type: "pr_url", Value: "https://github.example.com/example/monorepo/pull/55"},
		}, nil)
	exact := event
	exact.PRNumber, exact.URL, exact.SourceBranch = 55, "https://github.com/example/monorepo/pull/55", ""
	if dec := c.ResolveWebhookOwnership(ctx, exact); dec.Matched || dec.Reason != ownership.ReasonNotOwned {
		t.Fatalf("enterprise exact PR matched public GitHub: %+v", dec)
	}
}

func TestResolveWebhookOwnershipArchivedAndListenerPreciseOwnership(t *testing.T) {
	c := newOwnershipTestCoordinator(t)
	ctx := context.Background()
	repo := ownershipWorkspaceRepo(t, "https://github.com/example/monorepo.git")
	c.all = map[string]*Workstream{
		"ws-a": {
			ID: "ws-a", Title: "Payments", Workspace: repo,
			Agents: []*Agent{
				{SessionID: "ses-arch", Title: "Old", WorktreePath: ownershipBranchWorktree(t, "feat/old"), Branch: "feat/old", ArchivedAt: "2026-12-28T00:00:00Z"},
				{SessionID: "ses-listen", Title: "Listener", Branch: "feat/listen", Unattended: true},
				{SessionID: "ses-active", Title: "Active", WorktreePath: ownershipBranchWorktree(t, "feat/live"), Branch: "feat/live"},
			},
		},
	}
	writeOwnershipTask(t, c, "ws-a", "task-arch", []gateway.WorkstreamTaskLink{
		{Type: "session_id", Value: "ses-arch"},
		{Type: "pr_url", Value: "https://github.com/example/monorepo/pull/301"},
	}, nil)
	writeOwnershipTask(t, c, "ws-a", "task-listen", []gateway.WorkstreamTaskLink{
		{Type: "session_id", Value: "ses-listen"},
		{Type: "pr_url", Value: "https://github.com/example/monorepo/pull/302"},
	}, nil)
	c.ownership.Record(ownership.Entry{
		Repo:           ownership.RepoRef{Platform: "github", NativeKey: "example/monorepo", URLSlug: "github.com/example/monorepo", Host: "github.com"},
		PRNumber:       303,
		WorkstreamID:   "ws-a",
		AgentSessionID: "ses-arch",
		Source:         ownership.SourceTask,
		TaskID:         "manual-303",
	})
	for _, pr := range []int{301, 302, 303} {
		ev := automations.WebhookEvent{
			Platform: "github", EventType: "issue_comment", Action: "comment",
			Repo: "example/monorepo", RepoURL: "https://github.com/example/monorepo",
			URL: "https://github.com/example/monorepo/pull/" + itoa(pr), PRNumber: pr,
		}
		dec := c.ResolveWebhookOwnership(ctx, ev)
		if !dec.Matched || dec.WorkstreamID != "ws-a" || dec.AgentSessionID != "" || dec.Reason != ownership.ReasonPROwner {
			t.Fatalf("PR %d archived/listener ownership = %+v", pr, dec)
		}
	}
}

func TestResolveWebhookOwnershipArchivedWorkstreamBlocksBranchFallback(t *testing.T) {
	c := newOwnershipTestCoordinator(t)
	ctx := context.Background()
	repo := ownershipWorkspaceRepo(t, "https://github.com/example/monorepo.git")
	c.all = map[string]*Workstream{
		"ws-old": {
			ID: "ws-old", Title: "Old", Workspace: repo, ArchivedAt: "2026-12-28T00:00:00Z",
			Agents: []*Agent{{SessionID: "ses-old", Title: "Old", Branch: "feat/other"}},
		},
		"ws-b": {
			ID: "ws-b", Title: "Active", Workspace: repo,
			Agents: []*Agent{{SessionID: "ses-b", Title: "Same", WorktreePath: ownershipBranchWorktree(t, "feat/same"), Branch: "feat/same"}},
		},
	}
	writeOwnershipTask(t, c, "ws-old", "arch-task",
		[]gateway.WorkstreamTaskLink{{Type: "pr_url", Value: "https://github.com/example/monorepo/pull/303"}}, nil)
	event := automations.WebhookEvent{
		Platform: "github", EventType: "pull_request", Action: "opened",
		Repo: "example/monorepo", RepoURL: "https://github.com/example/monorepo",
		URL: "https://github.com/example/monorepo/pull/303", PRNumber: 303, SourceBranch: "feat/same",
	}
	if dec := c.ResolveWebhookOwnership(ctx, event); dec.Matched || dec.Reason != ownership.ReasonWorkstreamArchived {
		t.Fatalf("archived task PR fell through to active branch: %+v", dec)
	}
	c.ownership.Record(ownership.Entry{
		Repo:     ownership.RepoRef{Platform: "github", NativeKey: "example/monorepo", URLSlug: "github.com/example/monorepo", Host: "github.com"},
		PRNumber: 305, WorkstreamID: "ws-old", Source: ownership.SourceTask, TaskID: "old-store-305",
	})
	event.PRNumber, event.URL = 305, "https://github.com/example/monorepo/pull/305"
	if dec := c.ResolveWebhookOwnership(ctx, event); dec.Matched || dec.Reason != ownership.ReasonWorkstreamArchived {
		t.Fatalf("archived store PR fell through to active branch: %+v", dec)
	}

	writeOwnershipTask(t, c, "ws-old", "arch-task-304",
		[]gateway.WorkstreamTaskLink{{Type: "pr_url", Value: "https://github.com/example/monorepo/pull/304"}}, nil)
	writeOwnershipTask(t, c, "ws-b", "active-task-304",
		[]gateway.WorkstreamTaskLink{
			{Type: "session_id", Value: "ses-b"},
			{Type: "pr_url", Value: "https://github.com/example/monorepo/pull/304"},
		}, nil)
	event.PRNumber, event.URL = 304, "https://github.com/example/monorepo/pull/304"
	if dec := c.ResolveWebhookOwnership(ctx, event); !dec.Matched || dec.WorkstreamID != "ws-b" || dec.AgentSessionID != "ses-b" || dec.Reason != ownership.ReasonPROwner {
		t.Fatalf("active exact PR did not outrank archived copy: %+v", dec)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

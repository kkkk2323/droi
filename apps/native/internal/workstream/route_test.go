package workstream

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/internal/ownership"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

func routeTestAutomation() automations.Automation {
	return automations.Automation{
		ID: "router", Name: "Monorepo router", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGitHub, TargetMode: automations.TargetModeRoute,
		Route: &automations.RouteConfig{
			Repo: automations.RepoRef{Platform: "github", NativeKey: "example/monorepo", URLSlug: "github.com/example/monorepo", Host: "github.com"},
		},
	}
}

func routePR(action string, pr int, source string) automations.WebhookEvent {
	return automations.WebhookEvent{
		Platform: "github", EventType: "pull_request", Action: action,
		Repo: "example/monorepo", RepoURL: "https://github.com/example/monorepo",
		URL: "https://github.com/example/monorepo/pull/101", PRNumber: pr,
		Title: "Fix payment retry", SourceBranch: source, TargetBranch: "main",
		Summary: "github: example/monorepo (event)",
	}
}

func routeTestCoordinator(t *testing.T, repo string, ws ...*Workstream) *Coordinator {
	t.Helper()
	c := newOwnershipTestCoordinator(t)
	c.all = map[string]*Workstream{}
	for _, w := range ws {
		if w.Workspace == "" {
			w.Workspace = repo
		}
		c.all[w.ID] = w
	}
	return c
}

func TestResolveRouteExactBranchLifecycleAndDiscussion(t *testing.T) {
	ctx := context.Background()
	repo := ownershipWorkspaceRepo(t, "git@github.com:example/monorepo.git")
	ws := &Workstream{
		ID: "ws-a", Title: "Payments", OrchestratorID: "orch-a",
		Agents: []*Agent{{SessionID: "ses-a1", Title: "API", WorktreePath: ownershipBranchWorktree(t, "feat/pay"), Branch: "feat/pay"}},
	}
	c := routeTestCoordinator(t, repo, ws)
	writeOwnershipTask(t, c, "ws-a", "task-101", []gateway.WorkstreamTaskLink{
		{Type: "session_id", Value: "ses-a1"},
		{Type: "pr_url", Value: "https://github.com/example/monorepo/pull/101"},
	}, nil)
	a := routeTestAutomation()

	opened := routePR("opened", 101, "feat/other")
	dec := c.ResolveRoute(ctx, a, opened)
	if !dec.Routed || dec.Reason != ownership.ReasonPROwner || dec.Target.WorkstreamID != "ws-a" ||
		dec.Target.AgentSessionID != "ses-a1" || dec.Target.SessionID != "ses-a1" || dec.Target.Mode != automations.DeliveryModeWake ||
		dec.Target.WorkstreamName != "Payments" || dec.Target.AgentName != "API" {
		t.Fatalf("exact PR route = %+v", dec)
	}

	merged := routePR("merged", 101, "feat/other")
	dec = c.ResolveRoute(ctx, a, merged)
	if !dec.Routed || dec.Reason != automations.RouteReasonLifecycleNotice || dec.Target.SessionID != "orch-a" ||
		dec.Target.AgentSessionID != "" || dec.Target.Mode != automations.DeliveryModeNotice {
		t.Fatalf("lifecycle route = %+v", dec)
	}
	a.Route.LifecycleMode = automations.DeliveryModeWake
	dec = c.ResolveRoute(ctx, a, merged)
	if !dec.Routed || dec.Reason != automations.RouteReasonLifecycleWake || dec.Target.Mode != automations.DeliveryModeWake {
		t.Fatalf("lifecycle wake route = %+v", dec)
	}
	a.Route.LifecycleMode = ""

	comment := automations.WebhookEvent{
		Platform: "github", EventType: "issue_comment", Action: "comment",
		Repo: "example/monorepo", RepoURL: "https://github.com/example/monorepo",
		URL: "https://github.com/example/monorepo/pull/101", PRNumber: 101,
	}
	dec = c.ResolveRoute(ctx, a, comment)
	if !dec.Routed || dec.Reason != ownership.ReasonPROwner || dec.Target.AgentSessionID != "ses-a1" || dec.Target.Mode != automations.DeliveryModeWake {
		t.Fatalf("discussion route = %+v", dec)
	}

	branch := routePR("synchronize", 102, "feat/pay")
	dec = c.ResolveRoute(ctx, a, branch)
	if !dec.Routed || dec.Reason != ownership.ReasonBranchOwner || dec.Target.AgentSessionID != "ses-a1" || dec.Target.SessionID != "ses-a1" {
		t.Fatalf("branch route = %+v", dec)
	}
	comment102 := comment
	comment102.PRNumber = 102
	comment102.URL = "https://github.com/example/monorepo/pull/102"
	dec = c.ResolveRoute(ctx, a, comment102)
	if !dec.Routed || dec.Reason != ownership.ReasonPROwner || dec.Target.AgentSessionID != "ses-a1" {
		t.Fatalf("branch feedback exact route = %+v", dec)
	}

	targetOnly := routePR("opened", 0, "someone-else")
	targetOnly.TargetBranch = "feat/pay"
	dec = c.ResolveRoute(ctx, a, targetOnly)
	if dec.Routed || dec.FilteredWhy != automations.RouteReasonNoMatchingWorkstream {
		t.Fatalf("target branch matched = %+v", dec)
	}

	mismatch := routePR("opened", 103, "feat/pay")
	mismatch.Repo = "example/other"
	mismatch.RepoURL = "https://github.com/example/other"
	mismatch.URL = "https://github.com/example/other/pull/103"
	if dec := c.ResolveRoute(ctx, a, mismatch); dec.Routed || dec.FilteredWhy != automations.RouteReasonRepoMismatch {
		t.Fatalf("repo mismatch = %+v", dec)
	}
	unknownRepo := automations.WebhookEvent{Platform: "github", EventType: "pull_request", Action: "opened"}
	if dec := c.ResolveRoute(ctx, a, unknownRepo); dec.Routed || dec.FilteredWhy != automations.RouteReasonRepoUnknown {
		t.Fatalf("unknown repo = %+v", dec)
	}
	unhandled := routePR("labeled", 101, "feat/other")
	unhandled.EventType = "issues"
	if dec := c.ResolveRoute(ctx, a, unhandled); dec.Routed || dec.FilteredWhy != automations.RouteReasonUnhandledEvent {
		t.Fatalf("unhandled = %+v", dec)
	}
}

func TestResolveRouteArchivedAmbiguousOwnersAndModes(t *testing.T) {
	ctx := context.Background()
	repo := ownershipWorkspaceRepo(t, "https://github.com/example/monorepo.git")
	wsA := &Workstream{
		ID: "ws-a", Title: "Payments", OrchestratorID: "orch-a",
		Agents: []*Agent{
			{SessionID: "ses-a1", Title: "API", WorktreePath: ownershipBranchWorktree(t, "feat/pay"), Branch: "feat/pay"},
			{SessionID: "ses-a-old", Title: "Old API", ArchivedAt: "2026-12-28T00:00:00Z"},
			{SessionID: "ses-worker", Title: "Worker", WorktreePath: ownershipBranchWorktree(t, "feat/team"), Branch: "feat/team"},
			{SessionID: "ses-worker2", Title: "Worker 2", WorktreePath: ownershipBranchWorktree(t, "feat/team"), Branch: "feat/team"},
		},
	}
	wsB := &Workstream{
		ID: "ws-b", Title: "Billing", OrchestratorID: "orch-b",
		Agents: []*Agent{
			{SessionID: "ses-b1", Title: "Web", WorktreePath: ownershipBranchWorktree(t, "feat/shared"), Branch: "feat/shared"},
		},
	}
	wsOld := &Workstream{
		ID: "ws-old", Title: "Archived", OrchestratorID: "orch-old", ArchivedAt: "2026-12-28T00:00:00Z",
	}
	c := routeTestCoordinator(t, repo, wsA, wsB, wsOld)

	// An archived Workstream's exact PR never falls through to an active
	// same-named branch or a fallback rule.
	writeOwnershipTask(t, c, "ws-old", "task-old", []gateway.WorkstreamTaskLink{
		{Type: "pr_url", Value: "https://github.com/example/monorepo/pull/200"},
	}, nil)
	oldBranch := wsA.Agents[0]
	oldBranch.WorktreePath = ownershipBranchWorktree(t, "feat/archived-branch")
	oldBranch.Branch = "feat/archived-branch"
	a := routeTestAutomation()
	a.Route.Fallback = []automations.RouteFallbackRule{{ID: "r1", BranchPrefix: "feat/", WorkstreamID: "ws-a"}}
	evOld := routePR("synchronize", 200, "feat/archived-branch")
	if dec := c.ResolveRoute(ctx, a, evOld); dec.Routed || dec.FilteredWhy != automations.RouteReasonWorkstreamArchived {
		t.Fatalf("archived PR interception = %+v", dec)
	}

	// An exact record whose owner agent is archived falls back to the
	// Workstream orchestrator with the configured MissingOwnerMode.
	c.ownership.Record(ownership.Entry{
		Repo:     ownership.RepoRef{Platform: "github", NativeKey: "example/monorepo", URLSlug: "github.com/example/monorepo", Host: "github.com"},
		PRNumber: 201, WorkstreamID: "ws-a", AgentSessionID: "ses-a-old", Source: ownership.SourceReport,
	})
	ev201 := routePR("opened", 201, "")
	dec := c.ResolveRoute(ctx, a, ev201)
	if !dec.Routed || dec.Reason != automations.RouteReasonOwnerAgentArchived || dec.Target.AgentSessionID != "" || dec.Target.SessionID != "orch-a" || dec.Target.Mode != automations.DeliveryModeNotice {
		t.Fatalf("archived owner default = %+v", dec)
	}
	a.Route.MissingOwnerMode = automations.DeliveryModeWake
	dec = c.ResolveRoute(ctx, a, ev201)
	if !dec.Routed || dec.Reason != automations.RouteReasonOwnerAgentArchived || dec.Target.Mode != automations.DeliveryModeWake {
		t.Fatalf("archived owner wake = %+v", dec)
	}
	a.Route.MissingOwnerMode = automations.RouteMissingOwnerDrop
	if dec := c.ResolveRoute(ctx, a, ev201); dec.Routed || dec.FilteredWhy != automations.RouteReasonOwnerAgentArchived {
		t.Fatalf("archived owner drop = %+v", dec)
	}
	a.Route.MissingOwnerMode = ""

	// Workstream-level ownership without an agent falls back the same way.
	writeOwnershipTask(t, c, "ws-a", "task-202", []gateway.WorkstreamTaskLink{
		{Type: "pr_url", Value: "https://github.com/example/monorepo/pull/202"},
	}, nil)
	ev202 := routePR("opened", 202, "")
	dec = c.ResolveRoute(ctx, a, ev202)
	if !dec.Routed || dec.Reason != automations.RouteReasonOwnerMissing || dec.Target.SessionID != "orch-a" || dec.Target.Mode != automations.DeliveryModeNotice {
		t.Fatalf("missing owner = %+v", dec)
	}
	merged202 := routePR("merged", 202, "")
	dec = c.ResolveRoute(ctx, a, merged202)
	if !dec.Routed || dec.Reason != automations.RouteReasonLifecycleNotice || dec.Target.SessionID != "orch-a" {
		t.Fatalf("lifecycle with ws-level owner = %+v", dec)
	}

	// Exact PR records in two active Workstreams are ambiguous and never
	// fall back to rules.
	writeOwnershipTask(t, c, "ws-a", "task-203-a", []gateway.WorkstreamTaskLink{{Type: "pr_url", Value: "https://github.com/example/monorepo/pull/203"}}, nil)
	writeOwnershipTask(t, c, "ws-b", "task-203-b", []gateway.WorkstreamTaskLink{{Type: "pr_url", Value: "https://github.com/example/monorepo/pull/203"}}, nil)
	ev203 := routePR("opened", 203, "feat/any")
	if dec := c.ResolveRoute(ctx, a, ev203); dec.Routed || dec.FilteredWhy != automations.RouteReasonAmbiguousPROwner {
		t.Fatalf("ambiguous PR owner = %+v", dec)
	}

	// Same branch in two Workstreams is ambiguous.
	wsA.Agents[0].WorktreePath = ownershipBranchWorktree(t, "feat/shared")
	wsA.Agents[0].Branch = "feat/shared"
	evShared := routePR("opened", 204, "feat/shared")
	if dec := c.ResolveRoute(ctx, a, evShared); dec.Routed || dec.FilteredWhy != automations.RouteReasonAmbiguousBranchOwner {
		t.Fatalf("ambiguous branch owner = %+v", dec)
	}

	// Two active agents of one Workstream on the same branch route to that
	// Workstream's orchestrator with a notice.
	evTeam := routePR("opened", 205, "feat/team")
	dec = c.ResolveRoute(ctx, a, evTeam)
	if !dec.Routed || dec.Reason != automations.RouteReasonAmbiguousBranchSameWorkstream || dec.Target.SessionID != "orch-a" || dec.Target.AgentSessionID != "" || dec.Target.Mode != automations.DeliveryModeNotice {
		t.Fatalf("shared branch same workstream = %+v", dec)
	}

	// An active Workstream whose orchestrator session cannot be resolved is
	// filtered target_unavailable.
	wsEmpty := &Workstream{ID: "ws-empty", Title: "Empty"}
	c.all["ws-empty"] = wsEmpty
	writeOwnershipTask(t, c, "ws-empty", "task-500", []gateway.WorkstreamTaskLink{{Type: "pr_url", Value: "https://github.com/example/monorepo/pull/500"}}, nil)
	if dec := c.ResolveRoute(ctx, a, routePR("opened", 500, "")); dec.Routed || dec.FilteredWhy != automations.RouteReasonTargetUnavailable {
		t.Fatalf("unavailable orchestrator = %+v", dec)
	}
}

func TestResolveRouteFallbackRulesAndValidation(t *testing.T) {
	ctx := context.Background()
	repo := ownershipWorkspaceRepo(t, "https://github.com/example/monorepo.git")
	wsA := &Workstream{
		ID: "ws-a", Title: "Payments", OrchestratorID: "orch-a",
		Agents: []*Agent{
			{SessionID: "ses-listener", Title: "Listener", Unattended: true},
			{SessionID: "ses-worker", Title: "Worker", Branch: "feat/worker",
				WorktreePath: ownershipBranchWorktree(t, "feat/worker")},
		},
	}
	wsB := &Workstream{ID: "ws-b", Title: "Billing", OrchestratorID: "orch-b",
		Agents: []*Agent{{SessionID: "ses-b1", Title: "Web", WorktreePath: ownershipBranchWorktree(t, "feat/web"), Branch: "feat/web"}}}
	wsOld := &Workstream{ID: "ws-old", Title: "Archived", OrchestratorID: "orch-old", ArchivedAt: "2026-12-28T00:00:00Z",
		Agents: []*Agent{{SessionID: "ses-old-listener", Title: "Old Listener", Unattended: true}}}
	wsAArch := &Workstream{ID: "ws-a-arch", Title: "Archived listener", OrchestratorID: "orch-x",
		Agents: []*Agent{{SessionID: "ses-arch-listener", Title: "Old", Unattended: true, ArchivedAt: "2026-12-28T00:00:00Z"}}}
	c := routeTestCoordinator(t, repo, wsA, wsB, wsOld, wsAArch)
	a := routeTestAutomation()
	a.Route.Fallback = []automations.RouteFallbackRule{
		{ID: "r1", BranchPrefix: "feature/", WorkstreamID: "ws-a", AgentSessionID: "ses-listener", Mode: automations.DeliveryModeWake},
		{ID: "r2", Labels: []string{"bug"}, TitleRegex: "^fix: ", PathPrefixes: []string{"src/"}, WorkstreamID: "ws-a"},
		{ID: "r3", BranchPrefix: "old/", WorkstreamID: "ws-old"},
		{ID: "r4", BranchPrefix: "old/", WorkstreamID: "ws-a", Mode: automations.DeliveryModeWake},
	}

	// First matching rule wins, all conditions of a rule are AND, labels are
	// case-insensitive, and PathPrefixes need ChangedPaths.
	ev := routePR("opened", 300, "feature/x")
	ev.Labels = []string{"Bug"}
	ev.Title = "fix: bug"
	ev.ChangedPaths = []string{"src/main.go"}
	dec := c.ResolveRoute(ctx, a, ev)
	if !dec.Routed || dec.Reason != "fallback_rule:r1" || dec.Target.WorkstreamID != "ws-a" ||
		dec.Target.AgentSessionID != "ses-listener" || dec.Target.SessionID != "ses-listener" || dec.Target.Mode != automations.DeliveryModeWake {
		t.Fatalf("fallback listener = %+v", dec)
	}

	ev2 := routePR("opened", 301, "other")
	ev2.Labels = []string{"BUG"}
	ev2.Title = "fix: crash"
	ev2.ChangedPaths = []string{"src/app.go"}
	dec = c.ResolveRoute(ctx, a, ev2)
	if !dec.Routed || dec.Reason != "fallback_rule:r2" || dec.Target.WorkstreamID != "ws-a" ||
		dec.Target.AgentSessionID != "" || dec.Target.SessionID != "orch-a" || dec.Target.Mode != automations.DeliveryModeNotice {
		t.Fatalf("fallback AND conditions = %+v", dec)
	}
	for name, mutate := range map[string]func(*automations.WebhookEvent){
		"no changed paths": func(e *automations.WebhookEvent) { e.ChangedPaths = nil },
		"wrong path":       func(e *automations.WebhookEvent) { e.ChangedPaths = []string{"docs/readme.md"} },
		"wrong label":      func(e *automations.WebhookEvent) { e.Labels = []string{"docs"} },
		"wrong title":      func(e *automations.WebhookEvent) { e.Title = "chore: tidy" },
	} {
		e := ev2
		mutate(&e)
		if dec := c.ResolveRoute(ctx, a, e); dec.Routed || dec.FilteredWhy != automations.RouteReasonNoMatchingWorkstream {
			t.Fatalf("%s: %+v", name, dec)
		}
	}

	// A matching rule whose target is archived or an ordinary worker agent
	// is skipped and the next rule applies.
	evOld := routePR("opened", 302, "old/thing")
	dec = c.ResolveRoute(ctx, a, evOld)
	if !dec.Routed || dec.Reason != "fallback_rule:r4" || dec.Target.SessionID != "orch-a" || dec.Target.Mode != automations.DeliveryModeWake {
		t.Fatalf("archived target skipped = %+v", dec)
	}
	a.Route.Fallback = []automations.RouteFallbackRule{
		{ID: "w1", BranchPrefix: "staff/", WorkstreamID: "ws-a", AgentSessionID: "ses-worker"},
		{ID: "w2", BranchPrefix: "staff/", WorkstreamID: "ws-a"},
	}
	evWorker := routePR("opened", 303, "staff/team")
	dec = c.ResolveRoute(ctx, a, evWorker)
	if !dec.Routed || dec.Reason != "fallback_rule:w2" || dec.Target.SessionID != "orch-a" || dec.Target.AgentSessionID != "" {
		t.Fatalf("worker target skipped = %+v", dec)
	}

	// Validation accepts active orchestrators and listeners and refuses
	// archived targets, ordinary worker agents, and missing targets.
	valid := automations.RouteConfig{Fallback: []automations.RouteFallbackRule{
		{ID: "a", BranchPrefix: "x/", WorkstreamID: "ws-a"},
		{ID: "b", BranchPrefix: "y/", WorkstreamID: "ws-a", AgentSessionID: "ses-listener"},
	}}
	if err := c.ValidateRoute(ctx, valid); err != nil {
		t.Fatalf("valid route rejected: %v", err)
	}
	for name, rule := range map[string]automations.RouteFallbackRule{
		"missing ws":        {ID: "x", BranchPrefix: "x/", WorkstreamID: "nope"},
		"archived ws":       {ID: "x", BranchPrefix: "x/", WorkstreamID: "ws-old"},
		"ordinary worker":   {ID: "x", BranchPrefix: "x/", WorkstreamID: "ws-a", AgentSessionID: "ses-worker"},
		"archived listener": {ID: "x", BranchPrefix: "x/", WorkstreamID: "ws-a-arch", AgentSessionID: "ses-arch-listener"},
		"archived agent":    {ID: "x", BranchPrefix: "x/", WorkstreamID: "ws-a", AgentSessionID: "ses-old-listener"},
		"missing agent":     {ID: "x", BranchPrefix: "x/", WorkstreamID: "ws-a", AgentSessionID: "ses-none"},
	} {
		if err := c.ValidateRoute(ctx, automations.RouteConfig{Fallback: []automations.RouteFallbackRule{rule}}); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}

func TestWorkstreamRepositoriesSummary(t *testing.T) {
	repo := ownershipWorkspaceRepo(t, "https://github.com/example/monorepo.git")
	wt := ownershipBranchWorktree(t, "feat/pay")
	ws := &Workstream{ID: "ws-a", Title: "Payments", OrchestratorID: "orch-a", Workspace: repo,
		Agents: []*Agent{{SessionID: "ses-a1", Title: "API", WorktreePath: wt, Branch: "feat/pay"}}}
	c := routeTestCoordinator(t, repo, ws)
	c.ownership.Record(ownership.Entry{
		Repo:     ownership.RepoRef{Platform: "github", NativeKey: "example/monorepo", URLSlug: "github.com/example/monorepo", Host: "github.com"},
		PRNumber: 1, WorkstreamID: "ws-a", Source: ownership.SourceTask,
	})
	c.ownership.Record(ownership.Entry{
		Repo:     ownership.RepoRef{Platform: "gitlab", URLSlug: "gitlab.example.com/group/libs", Host: "gitlab.example.com"},
		PRNumber: 2, WorkstreamID: "ws-a", Source: ownership.SourceTask,
	})
	repos := c.repositoriesFor(*ws, []Agent{*ws.Agents[0]})
	if len(repos) != 2 {
		t.Fatalf("repositories = %+v", repos)
	}
	if repos[0].URLSlug != "github.com/example/monorepo" || repos[1].URLSlug != "gitlab.example.com/group/libs" {
		t.Fatalf("repositories order = %+v", repos)
	}
	b, _ := json.Marshal(repos)
	if strings.Contains(string(b), repo) || strings.Contains(string(b), wt) {
		t.Fatalf("repositories leak local paths: %s", b)
	}
	if got := c.repositoriesFor(Workstream{ID: "none"}, nil); len(got) != 0 {
		t.Fatalf("no workspace repos = %+v", got)
	}
}

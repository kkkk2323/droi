package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/internal/ownership"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/webhook"
)

func prTestRepo(t *testing.T, remote string) string {
	t.Helper()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf("[remote \"origin\"]\n\turl = %s\n", remote)
	if err := os.WriteFile(filepath.Join(repo, ".git", "config"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	return repo
}

func setPRTestTasks(f *fakeWorkstreams, tasks []gateway.WorkstreamTask) {
	f.mu.Lock()
	f.tasks = tasks
	f.mu.Unlock()
}

func resolveUnavailableAll(reason protocol.DaemonPullRequestUnavailableReason) func(context.Context, protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
	return func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		var statuses []protocol.DaemonPullRequestStatusResult
		for _, lk := range p.Lookups {
			sv, err := lk.Subject.Value()
			if err != nil {
				continue
			}
			switch sv.(type) {
			case *protocol.DaemonPullRequestSubjectURL:
				statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
					Subject: lk.Subject,
					Record: &protocol.DaemonPullRequestRecord{
						State:  protocol.DaemonPullRequestStateUnavailable,
						Reason: reason,
					},
				})
			case *protocol.DaemonPullRequestSubjectBranch:
				statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
					Subject: lk.Subject,
					Record:  &protocol.DaemonPullRequestRecord{State: protocol.DaemonPullRequestStateNone},
				})
			}
		}
		return &protocol.ResolvePullRequestStatusesResult{Statuses: statuses}, nil
	}
}

// A task pr_url link is a trusted PR source: it passes the Git remote check,
// loads without opening the Tasks tab, and survives a Daemon lookup failure.
func TestPRPanelShowsTaskPRLinkAndLoadsTasksWithoutTasksTab(t *testing.T) {
	repo := prTestRepo(t, "https://github.com/kkkk2323/droi.git")
	w := paymentWorkstream()
	w.Workspace = repo
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{w},
		tasks: []gateway.WorkstreamTask{{
			ID: "TASK-4", Title: "Fix PR panel", Status: "in_review",
			Links: []gateway.WorkstreamTaskLink{
				{Type: "pr_url", Value: "https://github.com/kkkk2323/droi/pull/384", Label: "#384"},
				{Type: "pr_url", Value: "https://github.com/acme/pay/pull/219", Label: "#219"},
			},
		}},
	}
	h := workstreamsHarness(t, fake, nil)
	var mu sync.Mutex
	var seen []string
	h.a.workstreams.resolvePRs = func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		var statuses []protocol.DaemonPullRequestStatusResult
		for _, lk := range p.Lookups {
			sv, err := lk.Subject.Value()
			if err != nil {
				continue
			}
			switch s := sv.(type) {
			case *protocol.DaemonPullRequestSubjectURL:
				mu.Lock()
				seen = append(seen, s.URL)
				mu.Unlock()
				statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
					Subject: lk.Subject,
					Record: &protocol.DaemonPullRequestRecord{
						State:  protocol.DaemonPullRequestStateUnavailable,
						Reason: protocol.DaemonPullRequestUnavailableReasonLookupFailed,
					},
				})
			case *protocol.DaemonPullRequestSubjectBranch:
				statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
					Subject: lk.Subject,
					Record:  &protocol.DaemonPullRequestRecord{State: protocol.DaemonPullRequestStateNone},
				})
			}
		}
		return &protocol.ResolvePullRequestStatusesResult{Statuses: statuses}, nil
	}

	h.openOrchestrator()
	h.click("PRs")
	h.until("task PR link shown", func() bool { return h.finds("kkkk2323/droi#384, Link only") })
	h.settle()
	if h.hasText("#219") || h.finds("acme/pay#219, Link only") {
		t.Fatalf("external task PR leaked: %q", h.tt.Texts())
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Contains(seen, "https://github.com/kkkk2323/droi/pull/384") || slices.Contains(seen, "https://github.com/acme/pay/pull/219") {
		t.Fatalf("lookup URLs = %v", seen)
	}
}

// Daemon lookup_failed is resolved by local gh pr view with its real title,
// state, branch, and checks badge; a cached refresh does not run gh again.
func TestPRPanelResolvesUnavailablePRWithLocalGH(t *testing.T) {
	repo := prTestRepo(t, "https://github.com/kkkk2323/droi.git")
	w := paymentWorkstream()
	w.Workspace = repo
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{w},
		tasks: []gateway.WorkstreamTask{{
			ID: "TASK-4", Title: "PR panel", Status: "in_review",
			Links: []gateway.WorkstreamTaskLink{{Type: "pr_url", Value: "https://github.com/kkkk2323/droi/pull/384", Label: "#384"}},
		}},
	}
	h := workstreamsHarness(t, fake, nil)
	h.a.workstreams.resolvePRs = resolveUnavailableAll(protocol.DaemonPullRequestUnavailableReasonLookupFailed)
	var ghCalls atomic.Int32
	var hadDeadline atomic.Bool
	h.a.workstreams.ghView = func(ctx context.Context, q prGHQuery) (prGHMeta, error) {
		if _, ok := ctx.Deadline(); ok {
			hadDeadline.Store(true)
		}
		if q.URL != "https://github.com/kkkk2323/droi/pull/384" {
			return prGHMeta{}, fmt.Errorf("unexpected gh query %+v", q)
		}
		ghCalls.Add(1)
		return prGHMeta{
			URL:       "https://github.com/kkkk2323/droi/pull/384",
			Number:    384,
			Title:     "fix(workstream): archive idempotency, merged settings picker, and compaction limit",
			State:     "open",
			Branch:    "fix/workstream-settings-archive-compaction",
			Checks:    "pass",
			Review:    "REVIEW_REQUIRED",
			Mergeable: "MERGEABLE",
		}, nil
	}
	h.tt.Resize(refW, 820)
	h.openOrchestrator()
	h.click("PRs")
	const label = "#384 fix(workstream): archive idempotency, merged settings picker, and compaction limit, Open"
	h.until("gh resolved PR", func() bool { return h.finds(label) && h.hasText("Checks passed") })
	h.until("branch shown", func() bool { return h.hasText("Open · fix/workstream-settings-archive-compaction") })
	if !hadDeadline.Load() {
		t.Fatal("gh fallback query had no timeout")
	}
	if got := ghCalls.Load(); got != 1 {
		t.Fatalf("gh calls = %d, want 1", got)
	}
	h.shot("workstream-prs-panel-fixed")

	h.click("Refresh pull requests")
	h.until("refresh complete", func() bool { return !h.a.workstreams.prsSig.Peek().reading })
	h.settle()
	if got := ghCalls.Load(); got != 1 {
		t.Fatalf("cached refresh called gh %d times", got)
	}
}

// Trusted task links and artifacts fall back when the Daemon reports any
// unavailable reason and local gh also fails; unverified LastReport prose does
// not for lookup_failed.
func TestPRPanelKeepsTrustedFallbacksWhenDaemonUnavailableAndGHFails(t *testing.T) {
	repo := prTestRepo(t, "https://github.com/kkkk2323/droi.git")
	sc := workstreamsScenario()
	w := paymentWorkstream()
	w.Workspace = repo
	w.Agents[0].LastReport = &gateway.WorkstreamReport{
		Kind: "done",
		Text: "Opened https://github.com/kkkk2323/droi/pull/337",
		At:   w.CreatedAt,
	}
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{w},
		tasks: []gateway.WorkstreamTask{{
			ID: "TASK-4", Title: "PR panel", Status: "in_review",
			Links: []gateway.WorkstreamTaskLink{{Type: "pr_url", Value: "https://github.com/kkkk2323/droi/pull/384", Label: "#384"}},
		}},
	}
	h := workstreamsHarnessOf(t, sc, fake, nil)
	h.a.workstreams.resolvePRs = func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		var statuses []protocol.DaemonPullRequestStatusResult
		for _, lk := range p.Lookups {
			sv, err := lk.Subject.Value()
			if err != nil {
				continue
			}
			switch s := sv.(type) {
			case *protocol.DaemonPullRequestSubjectURL:
				reason := protocol.DaemonPullRequestUnavailableReasonLookupFailed
				if strings.HasSuffix(s.URL, "/338") {
					reason = protocol.DaemonPullRequestUnavailableReasonUnknown
				}
				statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
					Subject: lk.Subject,
					Record:  &protocol.DaemonPullRequestRecord{State: protocol.DaemonPullRequestStateUnavailable, Reason: reason},
				})
			case *protocol.DaemonPullRequestSubjectBranch:
				statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
					Subject: lk.Subject,
					Record:  &protocol.DaemonPullRequestRecord{State: protocol.DaemonPullRequestStateNone},
				})
			}
		}
		return &protocol.ResolvePullRequestStatusesResult{Statuses: statuses}, nil
	}
	var mu sync.Mutex
	var ghURLs []string
	h.a.workstreams.ghView = func(_ context.Context, q prGHQuery) (prGHMeta, error) {
		mu.Lock()
		ghURLs = append(ghURLs, q.URL)
		mu.Unlock()
		return prGHMeta{}, errors.New("gh unavailable")
	}

	h.openOrchestrator()
	h.a.mu.Lock()
	for i := range h.a.listed {
		if h.a.listed[i].SessionID == "agent-1" {
			h.a.listed[i].Artifacts = append(h.a.listed[i].Artifacts, sessions.Artifact{
				Kind:  string(protocol.SessionArtifactKindPullRequest),
				URL:   "https://github.com/kkkk2323/droi/pull/338",
				Title: "Artifact fallback",
			})
		}
	}
	h.a.listVer++
	h.a.mu.Unlock()
	h.a.scheduleSync()

	h.click("PRs")
	h.until("trusted fallbacks shown", func() bool {
		return h.finds("kkkk2323/droi#384, Link only") && h.finds("#338 Artifact fallback, Link only")
	})
	h.settle()
	if h.finds("kkkk2323/droi#337, Link only") || h.hasText("#337") {
		t.Fatalf("untrusted LastReport fallback leaked: %q", h.tt.Texts())
	}
	mu.Lock()
	defer mu.Unlock()
	for _, want := range []string{
		"https://github.com/kkkk2323/droi/pull/384",
		"https://github.com/kkkk2323/droi/pull/338",
		"https://github.com/kkkk2323/droi/pull/337",
	} {
		if !slices.Contains(ghURLs, want) {
			t.Fatalf("gh fallback not tried for %s: %v", want, ghURLs)
		}
	}
}

// A Daemon answer of state none disproves a trusted task PR link: neither
// fallback nor local gh resurrects it.
func TestPRPanelDoesNotResurrectDisprovedTaskPRLink(t *testing.T) {
	repo := prTestRepo(t, "https://github.com/kkkk2323/droi.git")
	w := paymentWorkstream()
	w.Workspace = repo
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{w},
		tasks: []gateway.WorkstreamTask{{
			ID: "TASK-4", Title: "PR panel", Status: "in_review",
			Links: []gateway.WorkstreamTaskLink{{Type: "pr_url", Value: "https://github.com/kkkk2323/droi/pull/384", Label: "#384"}},
		}},
	}
	h := workstreamsHarness(t, fake, nil)
	h.a.workstreams.resolvePRs = func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		var statuses []protocol.DaemonPullRequestStatusResult
		for _, lk := range p.Lookups {
			sv, err := lk.Subject.Value()
			if err != nil {
				continue
			}
			switch sv.(type) {
			case *protocol.DaemonPullRequestSubjectURL, *protocol.DaemonPullRequestSubjectBranch:
				statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
					Subject: lk.Subject,
					Record:  &protocol.DaemonPullRequestRecord{State: protocol.DaemonPullRequestStateNone},
				})
			}
		}
		return &protocol.ResolvePullRequestStatusesResult{Statuses: statuses}, nil
	}
	var ghCalls atomic.Int32
	h.a.workstreams.ghView = func(context.Context, prGHQuery) (prGHMeta, error) {
		ghCalls.Add(1)
		return prGHMeta{}, errors.New("gh should not be called")
	}
	h.openOrchestrator()
	h.click("PRs")
	h.until("tasks loaded", func() bool { return h.a.workstreams.tasks.have && len(h.a.workstreams.tasks.list) == 1 })
	h.settle()
	if h.hasText("#384") {
		t.Fatalf("disproved task PR resurrected: %q", h.tt.Texts())
	}
	if got := ghCalls.Load(); got != 0 {
		t.Fatalf("gh called %d times for a disproved PR", got)
	}
}

func TestWorktreeBranchHelpersAndDefaultBranch(t *testing.T) {
	gitDir := filepath.Join(t.TempDir(), "gitdir")
	wtDir := filepath.Join(t.TempDir(), "worktree")
	if err := os.MkdirAll(filepath.Join(gitDir, "refs", "remotes", "origin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: "+gitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/feature/worktree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "refs", "remotes", "origin", "HEAD"), []byte("ref: refs/remotes/origin/develop\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := worktreeHeadBranch(wtDir); got != "feature/worktree" {
		t.Fatalf("worktreeHeadBranch = %q", got)
	}
	if !isLikelyDefaultBranch(wtDir, "develop") || !isLikelyDefaultBranch(wtDir, "main") || isLikelyDefaultBranch(wtDir, "feature/worktree") {
		t.Fatal("default branch classification is wrong")
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("0123456789abcdef0123456789abcdef01234567\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := worktreeHeadBranch(wtDir); got != "" {
		t.Fatalf("detached HEAD read %q", got)
	}
}

// An agent that switched branches inside its worktree has its current branch
// read from .git/HEAD and queried locally when the Daemon leaves the branch
// unresolved.
func TestPRPanelResolvesBranchFromWorktreeHeadWithLocalGH(t *testing.T) {
	wsRepo := prTestRepo(t, "https://github.com/kkkk2323/droi.git")
	gitDir := filepath.Join(t.TempDir(), "gitdir")
	wtDir := filepath.Join(t.TempDir(), "worktree")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/fix/worktree-branch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: "+gitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := paymentWorkstream()
	w.Workspace = wsRepo
	w.Agents = []gateway.WorkstreamAgent{w.Agents[0]}
	w.Agents[0].WorktreePath = wtDir
	w.Agents[0].Branch = "droid/stale-branch"
	w.Agents[0].LastReport = nil
	sc := workstreamsScenario()
	fake := &fakeWorkstreams{list: []gateway.Workstream{w}}
	h := workstreamsHarnessOf(t, sc, fake, nil)
	h.a.workstreams.resolvePRs = func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		var statuses []protocol.DaemonPullRequestStatusResult
		for _, lk := range p.Lookups {
			sv, err := lk.Subject.Value()
			if err != nil {
				continue
			}
			if _, ok := sv.(*protocol.DaemonPullRequestSubjectBranch); ok {
				statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
					Subject: lk.Subject,
					Record: &protocol.DaemonPullRequestRecord{
						State:  protocol.DaemonPullRequestStateUnavailable,
						Reason: protocol.DaemonPullRequestUnavailableReasonLookupFailed,
					},
				})
			}
		}
		return &protocol.ResolvePullRequestStatusesResult{Statuses: statuses}, nil
	}
	var mu sync.Mutex
	var queries []prGHQuery
	h.a.workstreams.ghView = func(_ context.Context, q prGHQuery) (prGHMeta, error) {
		mu.Lock()
		queries = append(queries, q)
		mu.Unlock()
		if q.Branch == "fix/worktree-branch" && q.Dir == wtDir {
			return prGHMeta{
				URL:       "https://github.com/kkkk2323/droi/pull/384",
				Number:    384,
				Title:     "Worktree branch PR",
				State:     "open",
				Branch:    "fix/worktree-branch",
				Checks:    "pass",
				Review:    "REVIEW_REQUIRED",
				Mergeable: "MERGEABLE",
			}, nil
		}
		return prGHMeta{}, fmt.Errorf("unexpected gh query %+v", q)
	}
	h.openOrchestrator()
	h.click("PRs")
	h.until("branch PR shown", func() bool {
		return h.finds("#384 Worktree branch PR, Open") && h.hasText("fix/worktree-branch") && h.hasText("Checks passed")
	})
	mu.Lock()
	defer mu.Unlock()
	if slices.ContainsFunc(queries, func(q prGHQuery) bool {
		return q.Branch != "" && q.Branch != "fix/worktree-branch"
	}) {
		t.Fatalf("queried stale or default branch: %+v", queries)
	}
	if !slices.ContainsFunc(queries, func(q prGHQuery) bool {
		return q.Branch == "fix/worktree-branch" && q.Dir == wtDir
	}) {
		t.Fatalf("worktree branch not queried: %+v", queries)
	}
}

// A worktree on the default branch never gets a local gh branch query.
func TestPRPanelSkipsGHBranchQueryForDefaultBranch(t *testing.T) {
	wsRepo := prTestRepo(t, "https://github.com/kkkk2323/droi.git")
	gitDir := filepath.Join(t.TempDir(), "gitdir")
	wtDir := filepath.Join(t.TempDir(), "worktree")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: "+gitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := paymentWorkstream()
	w.Workspace = wsRepo
	w.Agents = []gateway.WorkstreamAgent{w.Agents[0]}
	w.Agents[0].WorktreePath = wtDir
	w.Agents[0].Branch = "main"
	w.Agents[0].LastReport = nil
	fake := &fakeWorkstreams{list: []gateway.Workstream{w}}
	h := workstreamsHarness(t, fake, nil)
	h.a.workstreams.resolvePRs = func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		var statuses []protocol.DaemonPullRequestStatusResult
		for _, lk := range p.Lookups {
			sv, err := lk.Subject.Value()
			if err != nil {
				continue
			}
			if _, ok := sv.(*protocol.DaemonPullRequestSubjectBranch); ok {
				statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
					Subject: lk.Subject,
					Record: &protocol.DaemonPullRequestRecord{
						State:  protocol.DaemonPullRequestStateUnavailable,
						Reason: protocol.DaemonPullRequestUnavailableReasonLookupFailed,
					},
				})
			}
		}
		return &protocol.ResolvePullRequestStatusesResult{Statuses: statuses}, nil
	}
	var ghCalls atomic.Int32
	h.a.workstreams.ghView = func(context.Context, prGHQuery) (prGHMeta, error) {
		ghCalls.Add(1)
		return prGHMeta{}, errors.New("unexpected gh call")
	}
	h.openOrchestrator()
	h.click("PRs")
	h.until("prs loaded", func() bool { return h.a.workstreams.prsSig.Peek().have })
	h.settle()
	if got := ghCalls.Load(); got != 0 {
		t.Fatalf("gh called %d times for default branch", got)
	}
}

// Local gh resolution is bounded, gives each query a timeout, and caches
// results across refreshes.
func TestPRPanelLocalGHLimitsConcurrencyAndCaches(t *testing.T) {
	repo := prTestRepo(t, "https://github.com/kkkk2323/droi.git")
	w := paymentWorkstream()
	w.Workspace = repo
	for i := range w.Agents {
		w.Agents[i].Branch = ""
		w.Agents[i].LastReport = nil
	}
	var tasks []gateway.WorkstreamTask
	for n := 601; n <= 610; n++ {
		tasks = append(tasks, gateway.WorkstreamTask{
			ID: fmt.Sprintf("TASK-%d", n), Title: "PR", Status: "in_review",
			Links: []gateway.WorkstreamTaskLink{{Type: "pr_url", Value: fmt.Sprintf("https://github.com/kkkk2323/droi/pull/%d", n), Label: fmt.Sprintf("#%d", n)}},
		})
	}
	fake := &fakeWorkstreams{list: []gateway.Workstream{w}, tasks: tasks}
	h := workstreamsHarness(t, fake, nil)
	h.a.workstreams.resolvePRs = resolveUnavailableAll(protocol.DaemonPullRequestUnavailableReasonLookupFailed)
	var current, maxSeen, calls atomic.Int32
	var deadlineOK atomic.Bool
	started := make(chan struct{}, len(tasks)+2)
	release := make(chan struct{})
	h.a.workstreams.ghView = func(ctx context.Context, q prGHQuery) (prGHMeta, error) {
		if _, ok := ctx.Deadline(); ok {
			deadlineOK.Store(true)
		}
		calls.Add(1)
		cur := current.Add(1)
		for {
			old := maxSeen.Load()
			if cur <= old || maxSeen.CompareAndSwap(old, cur) {
				break
			}
		}
		started <- struct{}{}
		<-release
		current.Add(-1)
		num := prNumberFromURL(q.URL)
		return prGHMeta{URL: q.URL, Number: num, Title: fmt.Sprintf("PR %d", num), State: "open", Branch: "branch-x"}, nil
	}
	go func() {
		for range maxPRGHConcurrent {
			<-started
		}
		close(release)
	}()
	h.openOrchestrator()
	h.until("all task PRs resolved", func() bool {
		snap := h.a.workstreams.prsSig.Peek()
		return snap.wsID == "ws-1" && len(snap.list) == len(tasks)
	})
	if got := maxSeen.Load(); got < 2 || got > maxPRGHConcurrent {
		t.Fatalf("max concurrent gh calls = %d, want 2..%d", got, maxPRGHConcurrent)
	}
	if !deadlineOK.Load() {
		t.Fatal("gh queries lacked a timeout deadline")
	}
	if got := calls.Load(); got != int32(len(tasks)) {
		t.Fatalf("gh calls = %d, want %d", got, len(tasks))
	}
	h.a.loadWorkstreamPRs("ws-1", true)
	h.until("cached refresh done", func() bool { return !h.a.workstreams.prsSig.Peek().reading })
	if got := calls.Load(); got != int32(len(tasks)) {
		t.Fatalf("cached refresh called gh %d times", got)
	}
}

// Adding a task pr_url link after the PR panel opened refreshes it without a
// manual Refresh click.
func TestPRPanelRefreshesWhenTaskPRLinkAdded(t *testing.T) {
	repo := prTestRepo(t, "https://github.com/kkkk2323/droi.git")
	w := paymentWorkstream()
	w.Workspace = repo
	for i := range w.Agents {
		w.Agents[i].Branch = ""
		w.Agents[i].LastReport = nil
	}
	fake := &fakeWorkstreams{list: []gateway.Workstream{w}}
	h := workstreamsHarness(t, fake, nil)
	num384 := float64(384)
	h.a.workstreams.resolvePRs = func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		var statuses []protocol.DaemonPullRequestStatusResult
		for _, lk := range p.Lookups {
			sv, err := lk.Subject.Value()
			if err != nil {
				continue
			}
			switch s := sv.(type) {
			case *protocol.DaemonPullRequestSubjectURL:
				if s.URL == "https://github.com/kkkk2323/droi/pull/384" {
					statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
						Subject: lk.Subject,
						Record: &protocol.DaemonPullRequestRecord{
							State:  protocol.DaemonPullRequestStateOpen,
							URL:    s.URL,
							Title:  "Task added PR",
							Number: &num384,
						},
					})
				}
			case *protocol.DaemonPullRequestSubjectBranch:
				statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
					Subject: lk.Subject,
					Record:  &protocol.DaemonPullRequestRecord{State: protocol.DaemonPullRequestStateNone},
				})
			}
		}
		return &protocol.ResolvePullRequestStatusesResult{Statuses: statuses}, nil
	}
	h.openOrchestrator()
	h.click("PRs")
	h.until("empty before task link", func() bool {
		return h.a.workstreams.tasks.have && h.a.workstreams.prsSig.Peek().have && len(h.a.workstreams.prsSig.Peek().list) == 0
	})
	setPRTestTasks(fake, []gateway.WorkstreamTask{{
		ID: "TASK-4", Title: "Add PR", Status: "in_review",
		Links: []gateway.WorkstreamTaskLink{{Type: "pr_url", Value: "https://github.com/kkkk2323/droi/pull/384", Label: "#384"}},
	}})
	h.a.loadTasks("ws-1", true)
	h.until("task link PR appears without manual refresh", func() bool {
		return h.finds("#384 Task added PR, Open")
	})
}

// An artifact issued by an agent after the panel opened triggers a refresh.
func TestPRPanelRefreshesWhenAgentArtifactArrives(t *testing.T) {
	repo := prTestRepo(t, "https://github.com/kkkk2323/droi.git")
	w := paymentWorkstream()
	w.Workspace = repo
	for i := range w.Agents {
		w.Agents[i].Branch = ""
		w.Agents[i].LastReport = nil
	}
	h := workstreamsHarness(t, &fakeWorkstreams{list: []gateway.Workstream{w}}, nil)
	num338 := float64(338)
	h.a.workstreams.resolvePRs = func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		var statuses []protocol.DaemonPullRequestStatusResult
		for _, lk := range p.Lookups {
			sv, err := lk.Subject.Value()
			if err != nil {
				continue
			}
			switch s := sv.(type) {
			case *protocol.DaemonPullRequestSubjectURL:
				if s.URL == "https://github.com/kkkk2323/droi/pull/338" {
					statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
						Subject: lk.Subject,
						Record: &protocol.DaemonPullRequestRecord{
							State:  protocol.DaemonPullRequestStateOpen,
							URL:    s.URL,
							Title:  "New artifact PR",
							Number: &num338,
						},
					})
				}
			case *protocol.DaemonPullRequestSubjectBranch:
				statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
					Subject: lk.Subject,
					Record:  &protocol.DaemonPullRequestRecord{State: protocol.DaemonPullRequestStateNone},
				})
			}
		}
		return &protocol.ResolvePullRequestStatusesResult{Statuses: statuses}, nil
	}
	h.openOrchestrator()
	h.click("PRs")
	h.until("empty before artifact", func() bool {
		return h.a.workstreams.prsSig.Peek().have && len(h.a.workstreams.prsSig.Peek().list) == 0
	})
	h.a.mu.Lock()
	for i := range h.a.listed {
		if h.a.listed[i].SessionID == "agent-1" {
			h.a.listed[i].Artifacts = append(h.a.listed[i].Artifacts, sessions.Artifact{
				Kind:  string(protocol.SessionArtifactKindPullRequest),
				URL:   "https://github.com/kkkk2323/droi/pull/338",
				Title: "New artifact PR",
			})
		}
	}
	h.a.listVer++
	h.a.mu.Unlock()
	h.a.scheduleSync()
	h.until("artifact PR appears without manual refresh", func() bool {
		return h.finds("#338 New artifact PR, Open")
	})
}

func TestGHPRStateAndBranchRefValidation(t *testing.T) {
	if got := ghPRState("OPEN", false); got != "open" {
		t.Fatalf("OPEN = %q", got)
	}
	if got := ghPRState("OPEN", true); got != "draft" {
		t.Fatalf("OPEN draft = %q", got)
	}
	if got := ghPRState("MERGED", false); got != "merged" {
		t.Fatalf("MERGED = %q", got)
	}
	if got := ghPRState("CLOSED", false); got != "closed" {
		t.Fatalf("CLOSED = %q", got)
	}
	if got := ghPRState("weird", false); got != "" {
		t.Fatalf("weird = %q", got)
	}
	for _, good := range []string{"main", "fix/workstream-settings-archive-compaction", "feature/x"} {
		if !validGHBranchRef(good) {
			t.Fatalf("valid branch rejected: %q", good)
		}
	}
	for _, bad := range []string{"", "-flag", "has space", "a:b", "a..b"} {
		if bad == "a..b" {
			continue
		}
		if validGHBranchRef(bad) {
			t.Fatalf("invalid branch accepted: %q", bad)
		}
	}
}

func TestPRURLParsingSupportsCodeupChangeLinksAndLinkOnlyVisual(t *testing.T) {
	const codeup = "https://codeup.example.com/example-org/example-repo/change/42?tab=notes#diff"
	const normalized = "https://codeup.example.com/example-org/example-repo/change/42"
	if got := normalizePRURL(codeup); got != normalized {
		t.Fatalf("normalizePRURL codeup = %q, want %q", got, normalized)
	}
	for _, tc := range []struct {
		raw  string
		want int
	}{
		{codeup, 42},
		{"https://codeup.example.com/example-org/example-repo/change/42?foo=/pull/7", 42},
		{"https://github.com/example-org/example-repo/pull/7?x=/change/99", 7},
	} {
		if got := prNumberFromURL(tc.raw); got != tc.want {
			t.Fatalf("prNumberFromURL(%q) = %d, want %d", tc.raw, got, tc.want)
		}
	}
	if got := (workstreamPR{URL: normalized, RawURL: codeup}).openURL(); got != codeup {
		t.Fatalf("openURL = %q, want original %q", got, codeup)
	}
	if got := prRepoSlug(codeup); got != "codeup.example.com/example-org/example-repo" {
		t.Fatalf("prRepoSlug codeup = %q", got)
	}
	if got := extractPRURLs("Opened " + codeup); !slices.Equal(got, []string{normalized}) {
		t.Fatalf("extractPRURLs codeup = %v, want [%s]", got, normalized)
	}
	if isPRStatusURL(codeup) {
		t.Fatal("Codeup link must not be queried for status")
	}
	if !isPRStatusURL("https://github.com/example-org/example-repo/pull/7") {
		t.Fatal("GitHub pull request must be queried for status")
	}
	if !isPRStatusURL("https://gitlab.example.com/example-org/example-repo/-/merge_requests/9") {
		t.Fatal("GitLab merge request must be queried for status")
	}
	if !isPRStatusURL("https://github.enterprise.example.com/example-org/example-repo/pull/7") {
		t.Fatal("GitHub Enterprise pull request must be queried for status")
	}
	if !isCodeupURL("https://codeup.example.com/example-org/example-repo/change/42") || isCodeupURL("https://docs.example.com/guide/change/42") {
		t.Fatal("Codeup host classification is wrong")
	}

	tokens := theme.Of(theme.Light)
	if icon, color, label := prStatusVisual(tokens, "open"); icon != "git-pull-request" || color != tokens.Success || label != "Open" {
		t.Fatalf("open visual = %q %v %q", icon, color, label)
	}
	for _, state := range []string{"", "unknown"} {
		if icon, color, label := prStatusVisual(tokens, state); icon != "external-link" || color != tokens.MutedForeground || label != "Link only" {
			t.Fatalf("state %q visual = %q %v %q", state, icon, color, label)
		}
	}
}

// A Codeup /change/ link is parsed, shown as a neutral Link only row, never
// sent to the Daemon for status, and clicking it opens its original URL.
func TestPRPanelShowsCodeupChangeLinkAsLinkOnlyWithoutDaemonLookup(t *testing.T) {
	w := paymentWorkstream()
	for i := range w.Agents {
		w.Agents[i].Branch = ""
		w.Agents[i].LastReport = nil
	}
	const (
		githubURL = "https://github.com/example-org/example-repo/pull/7"
		codeupURL = "https://codeup.example.com/example-org/example-repo/change/12?tab=notes#diff"
	)
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{w},
		tasks: []gateway.WorkstreamTask{{
			ID: "TASK-1", Title: "Ship changes", Status: "in_review",
			Links: []gateway.WorkstreamTaskLink{
				{Type: "pr_url", Value: githubURL, Label: "#7"},
				{Type: "pr_url", Value: codeupURL, Label: "#12"},
			},
		}},
	}
	h := workstreamsHarness(t, fake, nil)
	var mu sync.Mutex
	var lookedUp []string
	num7 := float64(7)
	h.a.workstreams.resolvePRs = func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		var statuses []protocol.DaemonPullRequestStatusResult
		for _, lk := range p.Lookups {
			sv, err := lk.Subject.Value()
			if err != nil {
				continue
			}
			switch s := sv.(type) {
			case *protocol.DaemonPullRequestSubjectURL:
				mu.Lock()
				lookedUp = append(lookedUp, s.URL)
				mu.Unlock()
				if s.URL == githubURL {
					statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
						Subject: lk.Subject,
						Record: &protocol.DaemonPullRequestRecord{
							State:  protocol.DaemonPullRequestStateOpen,
							URL:    s.URL,
							Title:  "Example change",
							Number: &num7,
						},
					})
				}
			case *protocol.DaemonPullRequestSubjectBranch:
				statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
					Subject: lk.Subject,
					Record:  &protocol.DaemonPullRequestRecord{State: protocol.DaemonPullRequestStateNone},
				})
			}
		}
		return &protocol.ResolvePullRequestStatusesResult{Statuses: statuses}, nil
	}
	h.tt.Resize(refW, 820)
	h.openOrchestrator()
	h.click("PRs")
	h.until("GitHub PR and Codeup link shown", func() bool {
		return h.finds("#7 Example change, Open") && h.finds("example-org/example-repo#12, Link only")
	})
	h.shot("workstream-pr-panel-link-only")
	mu.Lock()
	for _, u := range lookedUp {
		if strings.Contains(u, "/change/") {
			mu.Unlock()
			t.Fatalf("Codeup link sent to Daemon: %v", lookedUp)
		}
	}
	mu.Unlock()
	h.click("example-org/example-repo#12, Link only")
	h.until("Codeup link opened", func() bool {
		return slices.Contains(h.tt.OpenedURLs(), codeupURL)
	})
}

// A GitHub Enterprise /pull/<n> link is still queried by the Daemon for its
// status instead of becoming Link only.
func TestPRPanelQueriesGitHubEnterprisePullRequest(t *testing.T) {
	w := paymentWorkstream()
	for i := range w.Agents {
		w.Agents[i].Branch = ""
		w.Agents[i].LastReport = nil
	}
	const enterpriseURL = "https://github.enterprise.example.com/example-org/example-repo/pull/7"
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{w},
		tasks: []gateway.WorkstreamTask{{
			ID: "TASK-1", Title: "Enterprise PR", Status: "in_review",
			Links: []gateway.WorkstreamTaskLink{{Type: "pr_url", Value: enterpriseURL, Label: "#7"}},
		}},
	}
	h := workstreamsHarness(t, fake, nil)
	var mu sync.Mutex
	var lookedUp []string
	num7 := float64(7)
	h.a.workstreams.resolvePRs = func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		var statuses []protocol.DaemonPullRequestStatusResult
		for _, lk := range p.Lookups {
			sv, err := lk.Subject.Value()
			if err != nil {
				continue
			}
			switch s := sv.(type) {
			case *protocol.DaemonPullRequestSubjectURL:
				mu.Lock()
				lookedUp = append(lookedUp, s.URL)
				mu.Unlock()
				if s.URL == enterpriseURL {
					statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
						Subject: lk.Subject,
						Record: &protocol.DaemonPullRequestRecord{
							State:  protocol.DaemonPullRequestStateOpen,
							URL:    s.URL,
							Title:  "Enterprise change",
							Number: &num7,
						},
					})
				}
			case *protocol.DaemonPullRequestSubjectBranch:
				statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
					Subject: lk.Subject,
					Record:  &protocol.DaemonPullRequestRecord{State: protocol.DaemonPullRequestStateNone},
				})
			}
		}
		return &protocol.ResolvePullRequestStatusesResult{Statuses: statuses}, nil
	}
	h.openOrchestrator()
	h.click("PRs")
	h.until("enterprise PR shown with Daemon state", func() bool {
		return h.finds("#7 Enterprise change, Open")
	})
	mu.Lock()
	defer mu.Unlock()
	if !slices.Contains(lookedUp, enterpriseURL) {
		t.Fatalf("GitHub Enterprise URL not sent to Daemon: %v", lookedUp)
	}
}

// Untrusted prose keeps Codeup /change/ links but never treats a docs
// /change/<n> link as a pull request.
func TestPRPanelProseIgnoresNonCodeupChangeLinks(t *testing.T) {
	w := paymentWorkstream()
	for i := range w.Agents {
		w.Agents[i].Branch = ""
		w.Agents[i].LastReport = nil
	}
	w.Agents[0].LastReport = &gateway.WorkstreamReport{
		Kind: "done",
		Text: "See https://codeup.example.com/example-org/example-repo/change/12 and https://docs.example.com/guide/change/42",
		At:   w.CreatedAt,
	}
	h := workstreamsHarness(t, &fakeWorkstreams{list: []gateway.Workstream{w}}, nil)
	var mu sync.Mutex
	var lookedUp []string
	h.a.workstreams.resolvePRs = func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		var statuses []protocol.DaemonPullRequestStatusResult
		for _, lk := range p.Lookups {
			sv, err := lk.Subject.Value()
			if err != nil {
				continue
			}
			switch s := sv.(type) {
			case *protocol.DaemonPullRequestSubjectURL:
				mu.Lock()
				lookedUp = append(lookedUp, s.URL)
				mu.Unlock()
			case *protocol.DaemonPullRequestSubjectBranch:
				statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
					Subject: lk.Subject,
					Record:  &protocol.DaemonPullRequestRecord{State: protocol.DaemonPullRequestStateNone},
				})
			}
		}
		return &protocol.ResolvePullRequestStatusesResult{Statuses: statuses}, nil
	}
	h.openOrchestrator()
	h.click("PRs")
	h.until("Codeup prose link shown", func() bool {
		return h.finds("example-org/example-repo#12, Link only")
	})
	h.settle()
	if h.hasText("guide#42") || h.finds("guide#42, Link only") {
		t.Fatalf("non-Codeup /change/ prose link shown as PR: %q", h.tt.Texts())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(lookedUp) != 0 {
		t.Fatalf("LinkOnly prose links sent to Daemon: %v", lookedUp)
	}
}

type testPanelPortalParser struct{}

func (testPanelPortalParser) Name() string { return "panel-portal" }

func (testPanelPortalParser) ParsePRLink(raw string) (webhook.PRLink, bool) {
	switch raw {
	case "https://portal.example.com/prs/12345/29", "https://portal.example.com/prs/12345/30":
		n := 29
		if strings.HasSuffix(raw, "/30") {
			n = 30
		}
		return webhook.PRLink{
			Platform: "codeup", NativeKey: "12345", Host: "codeup.example.com",
			Number: n, URL: raw,
		}, true
	}
	return webhook.PRLink{}, false
}

func (p testPanelPortalParser) ExtractPRLinks(text string) []webhook.PRLink {
	var out []webhook.PRLink
	for _, raw := range []string{
		"https://portal.example.com/prs/12345/29",
		"https://portal.example.com/prs/12345/30",
	} {
		if !strings.Contains(text, raw) {
			continue
		}
		if link, ok := p.ParsePRLink(raw); ok {
			out = append(out, link)
		}
	}
	return out
}

// An explicit task pr_url on a custom host stays as a neutral Link only row
// even with a Git remote configured: no Daemon or gh query, click opens the
// original link, and bad schemes or credentials are rejected.
func TestPRPanelShowsCustomTaskPRLinkAsNeutralLinkOnly(t *testing.T) {
	ownership.ResetPRLinkParsersForTest()
	t.Cleanup(ownership.ResetPRLinkParsersForTest)
	repo := prTestRepo(t, "https://codeup.example.com/org/monorepo.git")
	w := paymentWorkstream()
	w.Workspace = repo
	for i := range w.Agents {
		w.Agents[i].Branch = ""
		w.Agents[i].LastReport = nil
	}
	const customURL = "https://portal.example.com/review/4321?tab=files#diff"
	const docsURL = "https://docs.example.org/review/88"
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{w},
		tasks: []gateway.WorkstreamTask{{
			ID: "TASK-7", Title: "Custom PR links", Status: "in_review",
			Links: []gateway.WorkstreamTaskLink{
				{Type: "pr_url", Value: customURL, Label: "Portal\n   review   four two one"},
				{Type: "pr", Value: docsURL},
				{Type: "pr_url", Value: "https://gitlab.other.example.com/group/proj/-/merge_requests/9", Label: "Other GitLab"},
				{Type: "pr_url", Value: "javascript:alert(1)", Label: "Bad scheme"},
				{Type: "pr_url", Value: "https://user:pass@portal.example.com/review/99", Label: "Creds"},
				{Type: "pr_url", Value: "ftp://portal.example.com/review/100", Label: "FTP"},
			},
		}},
	}
	h := workstreamsHarness(t, fake, nil)
	var mu sync.Mutex
	var lookedUp []string
	var ghCalls atomic.Int32
	h.a.workstreams.resolvePRs = func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		mu.Lock()
		for _, lk := range p.Lookups {
			if sv, err := lk.Subject.Value(); err == nil {
				if u, ok := sv.(*protocol.DaemonPullRequestSubjectURL); ok {
					lookedUp = append(lookedUp, u.URL)
				}
			}
		}
		mu.Unlock()
		return &protocol.ResolvePullRequestStatusesResult{}, nil
	}
	h.a.workstreams.ghView = func(context.Context, prGHQuery) (prGHMeta, error) {
		ghCalls.Add(1)
		return prGHMeta{}, errors.New("gh should not be called")
	}
	h.tt.Resize(refW, 820)
	h.openOrchestrator()
	h.click("PRs")
	h.until("custom task links shown", func() bool {
		return h.finds("Portal review four two one, Link only") &&
			h.finds("docs.example.org/review/88, Link only") &&
			h.finds("#9 Other GitLab, Link only")
	})
	h.until("custom link subtitle", func() bool {
		return h.hasText("Link only · portal.example.com") &&
			h.hasText("Link only · docs.example.org") &&
			h.hasText("Link only · gitlab.other.example.com")
	})
	h.settle()
	for _, rejected := range []string{"Bad scheme", "alert(1)", "Creds", "user:pass", "FTP"} {
		if h.hasText(rejected) {
			t.Fatalf("rejected task link text %q shown: %q", rejected, h.tt.Texts())
		}
	}
	mu.Lock()
	gotLookups := slices.Clone(lookedUp)
	mu.Unlock()
	if len(gotLookups) != 0 {
		t.Fatalf("custom task links sent to Daemon: %v", gotLookups)
	}
	if got := ghCalls.Load(); got != 0 {
		t.Fatalf("custom task links triggered %d gh calls", got)
	}
	h.click("Portal review four two one, Link only")
	h.until("custom link opened", func() bool {
		return slices.Contains(h.tt.OpenedURLs(), customURL)
	})

	tokens := theme.Of(theme.Light)
	for _, kind := range []prLinkKind{prKindCustom, prKindParsed} {
		icon, color, label := prVisual(tokens, workstreamPR{kind: kind})
		if icon != "globe" || color != tokens.MutedForeground || label != "Link only" {
			t.Fatalf("kind %d visual = %q %v %q", kind, icon, color, label)
		}
	}
	if got := prLinkKey(customURL); got != "https://portal.example.com/review/4321?tab=files" {
		t.Fatalf("prLinkKey custom = %q", got)
	}
	if got := cleanLinkLabel("  Portal\n\treview  "); got != "Portal review" {
		t.Fatalf("cleanLinkLabel = %q", got)
	}
}

// Free text in an agent report keeps only built-in Git host links; an ordinary
// link on a custom host is not shown unless a parser recognizes it.
func TestPRPanelIgnoresFreeTextOrdinaryLinks(t *testing.T) {
	ownership.ResetPRLinkParsersForTest()
	t.Cleanup(ownership.ResetPRLinkParsersForTest)
	w := paymentWorkstream()
	for i := range w.Agents {
		w.Agents[i].Branch = ""
		w.Agents[i].LastReport = nil
	}
	w.Agents[0].LastReport = &gateway.WorkstreamReport{
		Kind: "done", Text: "See https://portal.example.com/prs/12345/29 and https://docs.example.com/guide", At: w.CreatedAt,
	}
	h := workstreamsHarness(t, &fakeWorkstreams{list: []gateway.Workstream{w}}, nil)
	h.openOrchestrator()
	h.click("PRs")
	h.until("prs loaded", func() bool { return h.a.workstreams.prsSig.Peek().have })
	h.settle()
	if h.hasText("portal.example.com") || h.hasText("docs.example.com") {
		t.Fatalf("free text ordinary links shown as PRs: %q", h.tt.Texts())
	}
}

// A registered PRLinkParser lights up both task pr_url links and agent report
// links: Number and URL show, the row stays neutral Link only with the parser
// platform, and neither the Daemon nor gh is queried.
func TestPRPanelShowsParserLinksFromAgentAndTask(t *testing.T) {
	ownership.ResetPRLinkParsersForTest()
	t.Cleanup(ownership.ResetPRLinkParsersForTest)
	if err := ownership.RegisterPRLinkParser(testPanelPortalParser{}); err != nil {
		t.Fatal(err)
	}
	repo := prTestRepo(t, "https://codeup.example.com/org/monorepo.git")
	w := paymentWorkstream()
	w.Workspace = repo
	for i := range w.Agents {
		w.Agents[i].Branch = ""
		w.Agents[i].LastReport = nil
	}
	w.Agents[0].LastReport = &gateway.WorkstreamReport{
		Kind: "done",
		Text: "Opened https://portal.example.com/prs/12345/30 and https://docs.example.com/guide",
		At:   w.CreatedAt,
	}
	const taskPortalURL = "https://portal.example.com/prs/12345/29"
	const genericURL = "https://portal.example.com/review/42"
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{w},
		tasks: []gateway.WorkstreamTask{{
			ID: "TASK-8", Title: "Portal PRs", Status: "in_review",
			Links: []gateway.WorkstreamTaskLink{
				{Type: "pr_url", Value: taskPortalURL, Label: "Portal review 29"},
				{Type: "pr_url", Value: genericURL},
			},
		}},
	}
	h := workstreamsHarness(t, fake, nil)
	var mu sync.Mutex
	var lookedUp []string
	var ghCalls atomic.Int32
	h.a.workstreams.resolvePRs = func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		mu.Lock()
		for _, lk := range p.Lookups {
			if sv, err := lk.Subject.Value(); err == nil {
				if u, ok := sv.(*protocol.DaemonPullRequestSubjectURL); ok {
					lookedUp = append(lookedUp, u.URL)
				}
			}
		}
		mu.Unlock()
		return &protocol.ResolvePullRequestStatusesResult{}, nil
	}
	h.a.workstreams.ghView = func(context.Context, prGHQuery) (prGHMeta, error) {
		ghCalls.Add(1)
		return prGHMeta{}, errors.New("gh should not be called")
	}
	h.tt.Resize(refW, 820)
	h.openOrchestrator()
	h.click("PRs")
	h.until("parser links shown", func() bool {
		return h.finds("#29 Portal review 29, Link only") &&
			h.finds("#30 portal.example.com/prs/12345/30, Link only") &&
			h.finds("portal.example.com/review/42, Link only")
	})
	h.until("parser subtitles", func() bool {
		return h.hasText("Link only · Codeup · portal.example.com") &&
			h.hasText("Link only · Codeup · portal.example.com · gRPC endpoints")
	})
	h.settle()
	if h.hasText("docs.example.com") {
		t.Fatalf("ordinary report link shown with parser: %q", h.tt.Texts())
	}
	mu.Lock()
	gotLookups := slices.Clone(lookedUp)
	mu.Unlock()
	if len(gotLookups) != 0 {
		t.Fatalf("parser links sent to Daemon: %v", gotLookups)
	}
	if got := ghCalls.Load(); got != 0 {
		t.Fatalf("parser links triggered %d gh calls", got)
	}
	h.click("#29 Portal review 29, Link only")
	h.until("task portal link opened", func() bool {
		return slices.Contains(h.tt.OpenedURLs(), taskPortalURL)
	})
	h.shot("pr-panel-custom-pr-url")
}

type testCrossRepoPortalParser struct{}

func (testCrossRepoPortalParser) Name() string { return "panel-cross-repo" }

func (testCrossRepoPortalParser) ParsePRLink(raw string) (webhook.PRLink, bool) {
	switch raw {
	case "https://portal.example.com/prs/999/1", "https://portal.example.com/prs/999/3", "https://portal.example.com/prs/999/4":
		n := 1
		switch {
		case strings.HasSuffix(raw, "/3"):
			n = 3
		case strings.HasSuffix(raw, "/4"):
			n = 4
		}
		return webhook.PRLink{
			Platform: "github", NativeKey: "other-org/other-repo",
			URLSlug: "github.com/other-org/other-repo", Host: "github.com",
			Number: n, URL: raw,
		}, true
	case "https://portal.example.com/prs/999/2":
		return webhook.PRLink{
			Platform: "codeup", NativeKey: "999",
			URLSlug: "codeup.example.com/other/repo", Host: "codeup.example.com",
			Number: 2, URL: raw,
		}, true
	}
	return webhook.PRLink{}, false
}

func (p testCrossRepoPortalParser) ExtractPRLinks(text string) []webhook.PRLink {
	var out []webhook.PRLink
	for _, raw := range []string{
		"https://portal.example.com/prs/999/1",
		"https://portal.example.com/prs/999/2",
		"https://portal.example.com/prs/999/3",
		"https://portal.example.com/prs/999/4",
	} {
		if !strings.Contains(text, raw) {
			continue
		}
		if link, ok := p.ParsePRLink(raw); ok {
			out = append(out, link)
		}
	}
	return out
}

// A parser link to another repository does not enter the Workstream's PR
// panel. An explicit task link whose parser repository lives on a different
// host than the remotes falls back to a plain Link only row without the
// parser's repository identity, while a different repository on the same host
// is excluded like a built-in task link.
func TestPRPanelCrossRepoParserLinks(t *testing.T) {
	ownership.ResetPRLinkParsersForTest()
	t.Cleanup(ownership.ResetPRLinkParsersForTest)
	if err := ownership.RegisterPRLinkParser(testCrossRepoPortalParser{}); err != nil {
		t.Fatal(err)
	}
	repo := prTestRepo(t, "https://codeup.example.com/org/monorepo.git")
	w := paymentWorkstream()
	w.Workspace = repo
	for i := range w.Agents {
		w.Agents[i].Branch = ""
		w.Agents[i].LastReport = nil
	}
	w.Agents[0].LastReport = &gateway.WorkstreamReport{
		Kind: "done", Text: "Opened https://portal.example.com/prs/999/3", At: w.CreatedAt,
	}
	const foreignURL = "https://portal.example.com/prs/999/1"
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{w},
		tasks: []gateway.WorkstreamTask{{
			ID: "TASK-9", Title: "Cross repo parser", Status: "in_review",
			Links: []gateway.WorkstreamTaskLink{
				{Type: "pr_url", Value: foreignURL, Label: "Foreign repo portal"},
				{Type: "pr_url", Value: "https://portal.example.com/prs/999/2", Label: "Same host other repo"},
			},
		}},
	}
	h := workstreamsHarness(t, fake, nil)
	var mu sync.Mutex
	var lookedUp []string
	var ghCalls atomic.Int32
	h.a.workstreams.resolvePRs = func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		mu.Lock()
		for _, lk := range p.Lookups {
			if sv, err := lk.Subject.Value(); err == nil {
				if u, ok := sv.(*protocol.DaemonPullRequestSubjectURL); ok {
					lookedUp = append(lookedUp, u.URL)
				}
			}
		}
		mu.Unlock()
		return &protocol.ResolvePullRequestStatusesResult{}, nil
	}
	h.a.workstreams.ghView = func(context.Context, prGHQuery) (prGHMeta, error) {
		ghCalls.Add(1)
		return prGHMeta{}, errors.New("gh should not be called")
	}
	h.tt.Resize(refW, 820)
	h.openOrchestrator()
	h.a.mu.Lock()
	for i := range h.a.listed {
		if h.a.listed[i].SessionID == "agent-1" {
			h.a.listed[i].Artifacts = append(h.a.listed[i].Artifacts, sessions.Artifact{
				Kind:  string(protocol.SessionArtifactKindPullRequest),
				URL:   "https://portal.example.com/prs/999/4",
				Title: "Cross repo artifact",
			})
		}
	}
	h.a.listVer++
	h.a.mu.Unlock()
	h.a.scheduleSync()
	h.click("PRs")
	h.until("foreign task portal row shown as plain link", func() bool {
		return h.finds("#1 Foreign repo portal, Link only")
	})
	h.until("foreign task portal subtitle", func() bool {
		return h.hasText("Link only · portal.example.com")
	})
	h.settle()
	for _, rejected := range []string{
		"Same host other repo", "999/2", "999/3", "Cross repo artifact", "999/4",
		"other-org/other-repo", "Link only · GitHub · portal.example.com",
	} {
		if h.hasText(rejected) {
			t.Fatalf("cross-repo parser link leaked %q: %q", rejected, h.tt.Texts())
		}
	}
	mu.Lock()
	gotLookups := slices.Clone(lookedUp)
	mu.Unlock()
	if len(gotLookups) != 0 {
		t.Fatalf("cross-repo parser links sent to Daemon: %v", gotLookups)
	}
	if got := ghCalls.Load(); got != 0 {
		t.Fatalf("cross-repo parser links triggered %d gh calls", got)
	}
	h.click("#1 Foreign repo portal, Link only")
	h.until("foreign task portal opened", func() bool {
		return slices.Contains(h.tt.OpenedURLs(), foreignURL)
	})
}

package hostrun

import (
	"cmp"
	"context"
	"log"
	"strings"
	"time"

	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/internal/gitprovider"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

func (s *Services) git() *gitprovider.Service {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gitSvc
}

func (s *Services) gitNoticeStore() *gitprovider.NoticeStore {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gitNotices
}

// gitLookup queries one pull request: Codeup on the Host, GitHub and GitLab
// through the Daemon's resolver.
func (s *Services) gitLookup(ctx context.Context, q gitprovider.Query) (gitprovider.Snapshot, error) {
	if q.Ref != nil && q.Ref.Provider == gitprovider.Codeup || (q.Ref == nil && q.Provider == gitprovider.Codeup) {
		if svc := s.git(); svc != nil {
			return svc.Lookup(ctx, q)
		}
	}
	return s.gitDaemonLookup(ctx, q)
}

func (s *Services) gitDaemonLookup(ctx context.Context, q gitprovider.Query) (gitprovider.Snapshot, error) {
	now := time.Now()
	ref := gitprovider.Ref{}
	if q.Ref != nil {
		ref = *q.Ref
	} else {
		ref = gitprovider.Ref{Provider: q.Provider, Host: q.Host, Repo: q.Repo}
	}
	fail := func(reason gitprovider.Reason) (gitprovider.Snapshot, error) {
		return gitprovider.Snapshot{Ref: ref, State: gitprovider.StateUnavailable, Reason: reason, FetchedAt: now}, nil
	}
	cl, err := s.Sessions.Client()
	if err != nil {
		return fail(gitprovider.ReasonLookupFailed)
	}
	var subject protocol.DaemonPullRequestSubject
	if q.Ref != nil {
		subject, err = protocol.NewDaemonPullRequestSubject(protocol.DaemonPullRequestSubjectURL{
			Kind: protocol.DaemonPullRequestSubjectKindURL,
			URL:  cmp.Or(ref.URL, "https://"+ref.Host+"/"+ref.Repo+"/pull/"+itoa(ref.Number)),
		})
	} else {
		subject, err = protocol.NewDaemonPullRequestSubject(protocol.DaemonPullRequestSubjectBranch{
			Kind: protocol.DaemonPullRequestSubjectKindBranch,
			Cwd:  q.Dir,
		})
	}
	if err != nil {
		return fail(gitprovider.ReasonLookupFailed)
	}
	invalidate := true
	res, err := cl.ResolvePullRequestStatuses(ctx, protocol.ResolvePullRequestStatusesParams{
		Lookups: []protocol.DaemonPullRequestLookup{{Subject: subject, Invalidate: &invalidate}},
	})
	if err != nil || res == nil || len(res.Statuses) == 0 {
		return fail(gitprovider.ReasonLookupFailed)
	}
	r := res.Statuses[0]
	snap := gitprovider.Snapshot{Ref: ref, FetchedAt: now}
	if r.Record != nil {
		snap.State = gitprovider.MapDaemonState(string(r.Record.State))
		snap.Title = r.Record.Title
		snap.BaseBranch = r.Record.BaseBranch
		snap.URL = r.Record.URL
		if r.Record.Number != nil && *r.Record.Number > 0 {
			snap.Number = int(*r.Record.Number)
		}
		if r.Record.Reason != "" {
			snap.Reason = mapDaemonReason(string(r.Record.Reason))
		}
	}
	if r.Status != nil {
		if sv, err := r.Status.Value(); err == nil {
			switch st := sv.(type) {
			case *protocol.DaemonPullRequestStatusOpen:
				snap.URL = cmp.Or(snap.URL, st.URL)
				snap.Title = cmp.Or(snap.Title, st.Title)
				if snap.State == "" || snap.State == gitprovider.StateUnknown {
					snap.State = gitprovider.StateOpen
				}
			case *protocol.DaemonPullRequestStatusUnavailable:
				snap.State = gitprovider.StateUnavailable
				snap.Reason = mapDaemonReason(string(st.Reason))
			case *protocol.DaemonPullRequestStatusNone:
				snap.State = gitprovider.StateNone
				snap.Reason = gitprovider.ReasonNotFound
			}
		}
	}
	if snap.State == "" || snap.State == gitprovider.StateUnknown {
		if snap.Reason != "" {
			snap.State = gitprovider.StateUnavailable
		} else {
			snap.State = gitprovider.StateNone
			snap.Reason = gitprovider.ReasonNotFound
		}
	}
	if snap.URL == "" && r.Record != nil && r.Record.URL != "" {
		snap.URL = r.Record.URL
	}
	if snap.URL != "" {
		if parsed, ok := gitprovider.ParseURL(snap.URL); ok {
			if snap.Number == 0 {
				snap.Number = parsed.Number
			}
			if snap.Ref.Host == "" {
				snap.Ref = parsed
			}
		}
	}
	snap.Branch = r.Branch
	if snap.Ref.Host == "" || snap.Ref.Repo == "" {
		if parsed, ok := gitprovider.ParseURL(snap.URL); ok {
			snap.Ref = parsed
		}
	}
	return snap, nil
}

func mapDaemonReason(raw string) gitprovider.Reason {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "not_authenticated", "unauthenticated", "auth_required", "no_token":
		return gitprovider.ReasonAuthFailed
	case "forbidden", "permission_denied":
		return gitprovider.ReasonForbidden
	case "not_found":
		return gitprovider.ReasonNotFound
	case "rate_limited":
		return gitprovider.ReasonRateLimited
	case "timeout", "timed_out":
		return gitprovider.ReasonTimeout
	case "unsupported_remote", "unsupported_provider", "not_supported":
		return gitprovider.ReasonUnsupportedRemote
	case "":
		return ""
	}
	return gitprovider.ReasonLookupFailed
}

func itoa(n int) string {
	if n <= 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// gitTargets lists active Workstreams with their pull request links and
// non-default branches. Archived Workstreams are skipped.
func (s *Services) gitTargets(ctx context.Context) ([]gitprovider.PollTarget, error) {
	s.mu.Lock()
	ws := s.Workstreams
	s.mu.Unlock()
	if ws == nil {
		return nil, nil
	}
	list, err := ws.List(ctx)
	if err != nil {
		return nil, err
	}
	var listed []protocol.DaemonAvailableSessionInfo
	if cl, err := s.Sessions.Client(); err == nil {
		limit := float64(200)
		yes := true
		if res, err := cl.ListAvailableSessions(ctx, protocol.ListAvailableSessionsParams{
			Limit: &limit, IncludeArchived: &yes,
		}); err == nil && res != nil {
			listed = res.Sessions
		}
	}
	var out []gitprovider.PollTarget
	for _, w := range list {
		if w.ArchivedAt != "" {
			continue
		}
		t := gitprovider.PollTarget{WorkstreamID: w.ID, OrchestratorID: w.OrchestratorID}
		seenURL := map[string]bool{}
		addURL := func(raw string) {
			ref, ok := gitprovider.ParseURL(raw)
			if !ok || ref.Provider == gitprovider.Unknown {
				return
			}
			if seenURL[ref.Key()] {
				return
			}
			seenURL[ref.Key()] = true
			t.URLs = append(t.URLs, ref.URL)
		}
		if tasks, err := ws.ListTasks(ctx, w.ID, nil); err == nil {
			for _, tk := range tasks {
				for _, ln := range tk.Links {
					if ln.Type == "pr_url" || ln.Type == "pr" {
						addURL(ln.Value)
					}
				}
			}
		}
		seenBranch := map[string]bool{}
		addBranch := func(dir, branch string) {
			dir = strings.TrimSpace(dir)
			branch = strings.TrimSpace(branch)
			if dir == "" || branch == "" {
				return
			}
			for _, remote := range gitprovider.GitRemotes(dir) {
				ref, ok := gitprovider.ParseRemote(remote)
				if !ok || ref.Provider == gitprovider.Unknown {
					continue
				}
				key := string(ref.Provider) + ":" + ref.RepoSlug() + "@" + branch
				if seenBranch[key] {
					continue
				}
				seenBranch[key] = true
				t.Branches = append(t.Branches, gitprovider.BranchQuery{
					Provider: ref.Provider, Host: ref.Host, Repo: ref.Repo, Branch: branch, Dir: dir,
				})
			}
		}
		agentIDs := map[string]bool{}
		for _, ag := range w.Agents {
			if ag.SessionID != "" {
				agentIDs[ag.SessionID] = true
			}
		}
		addBranch(w.Workspace, gitprovider.WorktreeHeadBranch(w.Workspace))
		for i := range listed {
			ls := &listed[i]
			owned := agentIDs[ls.SessionID]
			for _, tag := range ls.Tags {
				if tag.Name == "droi.workstream" && tag.Metadata["workstreamId"] == w.ID {
					owned = true
				}
			}
			if !owned {
				continue
			}
			for _, art := range ls.Artifacts {
				if art.Kind == protocol.SessionArtifactKindPullRequest {
					addURL(art.URL)
				}
			}
			if ls.Worktree != nil && ls.Worktree.Branch != "" {
				dir := cmp.Or(ls.Worktree.Path, ls.Worktree.RepoRoot)
				addBranch(dir, ls.Worktree.Branch)
			}
		}
		if len(t.URLs) > 0 || len(t.Branches) > 0 {
			out = append(out, t)
		}
	}
	return out, nil
}

// notifyPRNotice writes the muted user notice and the model-only reminder
// into the Workstream's Orchestrator Session. Neither starts a turn.
func (s *Services) notifyPRNotice(ctx context.Context, notice gitprovider.Notice) error {
	number := cmp.Or(notice.Number, notice.Ref.Number)
	url := cmp.Or(notice.URL, notice.Ref.URL)
	pn := transcript.PRNotice{
		Provider: string(notice.Ref.Provider),
		Number:   number,
		Title:    notice.Title,
		State:    string(notice.State),
		URL:      url,
	}
	text := transcript.FormatPRNotice(pn)
	if text == "" {
		return nil
	}
	if err := s.Sessions.Notice(ctx, notice.OrchestratorID, text); err != nil {
		return err
	}
	if err := s.Sessions.Brief(ctx, notice.OrchestratorID, transcript.PRNoticeBrief(pn)); err != nil {
		log.Println("[git providers] notice brief:", err)
	}
	return nil
}

// gitTerminalFromWebhook turns a verified merged/closed/reopened webhook
// event into a notice for the Workstreams whose pull request it names. It
// starts no Automation run.
func (s *Services) gitTerminalFromWebhook(ctx context.Context, ev automations.PRTerminalEvent) error {
	store := s.gitNoticeStore()
	if store == nil {
		return nil
	}
	now := time.Now()
	provider := gitprovider.GitHub
	if ev.Platform == automations.WebhookProviderCodeup {
		provider = gitprovider.Codeup
	}
	ref := gitprovider.Ref{Provider: provider, Repo: ev.Repo, Number: ev.Number, URL: ev.URL}
	if parsed, ok := gitprovider.ParseURL(ev.URL); ok {
		ref = parsed
		if ref.Number == 0 {
			ref.Number = ev.Number
		}
	}
	if ref.Number == 0 {
		ref.Number = ev.Number
	}
	state := gitprovider.StateClosed
	switch ev.State {
	case "merged":
		state = gitprovider.StateMerged
	case "open":
		state = gitprovider.StateOpen
	}
	targets, err := s.gitTargets(ctx)
	if err != nil {
		return err
	}
	var owners []gitprovider.PollTarget
	for _, t := range targets {
		if targetMatchesTerminal(t, ref, ev) {
			owners = append(owners, t)
		}
	}
	if len(owners) == 0 {
		return nil
	}
	if state == gitprovider.StateOpen {
		store.Observe(ref, state, now)
		return nil
	}
	notify, key, prev := store.Observe(ref, state, now)
	if !notify {
		return nil
	}
	for _, t := range owners {
		notice := gitprovider.Notice{
			Ref: ref, State: state, Title: ev.Title, URL: cmp.Or(ref.URL, ev.URL),
			Number: ref.Number, WorkstreamID: t.WorkstreamID, OrchestratorID: t.OrchestratorID, At: now,
		}
		if err := s.notifyPRNotice(ctx, notice); err != nil {
			store.Revert(key, prev)
			return err
		}
	}
	return nil
}

func targetMatchesTerminal(t gitprovider.PollTarget, ref gitprovider.Ref, ev automations.PRTerminalEvent) bool {
	for _, raw := range t.URLs {
		tr, ok := gitprovider.ParseURL(raw)
		if !ok {
			continue
		}
		if ref.Number > 0 && tr.Number == ref.Number && tr.Provider == ref.Provider {
			if ref.Repo != "" && tr.Repo != "" {
				if strings.EqualFold(tr.RepoSlug(), ref.RepoSlug()) {
					return true
				}
			} else if ref.Host == "" && tr.Repo == ref.Repo {
				return true
			}
		}
	}
	if ev.SourceBranch == "" {
		return false
	}
	for _, bq := range t.Branches {
		if bq.Branch != ev.SourceBranch || bq.Provider != ref.Provider {
			continue
		}
		if ref.Provider == gitprovider.GitHub {
			if strings.EqualFold(bq.Host+"/"+bq.Repo, "github.com/"+ev.Repo) {
				return true
			}
			continue
		}
		// Codeup webhooks name a numeric project id, not the repo path;
		// the repository name at the end of the path is the closest match.
		if ev.RepoName != "" {
			short := bq.Repo
			if i := strings.LastIndexByte(short, '/'); i >= 0 {
				short = short[i+1:]
			}
			if strings.EqualFold(short, ev.RepoName) {
				return true
			}
		}
	}
	return false
}

// GatewayGitProviders is gateway.Options.GitProviders.
func (s *Services) GatewayGitProviders() gateway.GitProviders {
	if s == nil {
		return nil
	}
	return gitProviderGateway{s: s}
}

type gitProviderGateway struct{ s *Services }

func (g gitProviderGateway) PullRequests(ctx context.Context, req gateway.GitPullRequestsRequest) (gateway.GitPullRequestsResponse, error) {
	out := gateway.GitPullRequestsResponse{Snapshots: make([]gateway.GitPRSnapshot, 0, len(req.Queries))}
	for _, q := range req.Queries {
		var snap gitprovider.Snapshot
		var err error
		switch {
		case q.URL != "":
			ref, ok := gitprovider.ParseURL(q.URL)
			if !ok || ref.Provider == gitprovider.Unknown {
				snap = gitprovider.Snapshot{State: gitprovider.StateUnavailable, Reason: gitprovider.ReasonUnsupportedRemote, FetchedAt: time.Now()}
			} else {
				snap, err = g.s.gitLookup(ctx, gitprovider.Query{Ref: &ref})
			}
		case q.Branch != "":
			provider := gitprovider.ProviderID(q.Provider)
			if provider == "" {
				provider = gitprovider.Codeup
			}
			snap, err = g.s.gitLookup(ctx, gitprovider.Query{
				Provider: provider, Host: q.Host, Repo: q.Repo, Branch: q.Branch,
			})
		default:
			snap = gitprovider.Snapshot{State: gitprovider.StateUnavailable, Reason: gitprovider.ReasonLookupFailed, FetchedAt: time.Now()}
		}
		if err != nil {
			snap = gitprovider.Snapshot{State: gitprovider.StateUnavailable, Reason: gitprovider.ReasonLookupFailed, FetchedAt: time.Now()}
		}
		out.Snapshots = append(out.Snapshots, toGatewaySnapshot(snap))
	}
	return out, nil
}

func toGatewaySnapshot(s gitprovider.Snapshot) gateway.GitPRSnapshot {
	g := gateway.GitPRSnapshot{
		Provider: string(s.Ref.Provider), Host: s.Ref.Host, Repo: s.Ref.Repo,
		URL: cmp.Or(s.URL, s.Ref.URL), Title: s.Title, State: string(s.State),
		Number: cmp.Or(s.Number, s.Ref.Number), Branch: s.Branch, BaseBranch: s.BaseBranch,
		Checks: string(s.Checks), Review: string(s.Review), Conflict: string(s.Conflict),
		UnresolvedComments: s.UnresolvedComments, Reason: string(s.Reason), Stale: s.Stale,
	}
	if g.Number == 0 {
		g.Number = s.Ref.Number
	}
	if !s.FetchedAt.IsZero() {
		g.FetchedAt = s.FetchedAt.UTC().Format(time.RFC3339)
	}
	return g
}

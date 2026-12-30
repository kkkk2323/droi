package workstream

import (
	"context"
	"slices"
	"sort"
	"strings"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/internal/ownership"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

type ownershipAgentView struct {
	SessionID    string
	PreviousIDs  []string
	Title        string
	WorktreePath string
	Branch       string
	Archived     bool
	Unattended   bool
	LastReport   *Report
}

type ownershipWorkstreamView struct {
	ID           string
	Title        string
	Workspace    string
	Orchestrator string
	Archived     bool
	Agents       []ownershipAgentView
}

func (c *Coordinator) ownershipSnapshot() []ownershipWorkstreamView {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]ownershipWorkstreamView, 0, len(c.all))
	for _, w := range c.all {
		v := ownershipWorkstreamView{
			ID: w.ID, Title: w.Title, Workspace: w.Workspace, Orchestrator: w.OrchestratorID,
			Archived: w.ArchivedAt != "" || c.archiving[w.ID],
			Agents:   make([]ownershipAgentView, 0, len(w.Agents)),
		}
		for _, a := range w.Agents {
			var report *Report
			if a.LastReport != nil {
				cp := *a.LastReport
				report = &cp
			}
			v.Agents = append(v.Agents, ownershipAgentView{
				SessionID:    a.SessionID,
				PreviousIDs:  slices.Clone(a.PreviousSessionIDs),
				Title:        a.Title,
				WorktreePath: a.WorktreePath,
				Branch:       a.Branch,
				Archived:     a.ArchivedAt != "",
				Unattended:   a.Unattended,
				LastReport:   report,
			})
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (c *Coordinator) rememberPRText(workstreamID, agentID, source, branch, text string) {
	if c.ownership == nil || workstreamID == "" || strings.TrimSpace(text) == "" {
		return
	}
	for _, link := range ownership.ExtractPRLinks(text) {
		c.ownership.Record(ownership.Entry{
			Repo:           link.Repo,
			PRNumber:       link.Number,
			URL:            link.URL,
			WorkstreamID:   workstreamID,
			AgentSessionID: agentID,
			Source:         source,
			SourceBranch:   branch,
		})
	}
}

func (c *Coordinator) syncOwnershipIndex(views []ownershipWorkstreamView) {
	if c.ownership == nil {
		return
	}
	for _, ws := range views {
		if ws.Archived {
			continue
		}
		tasks, _, err := c.listTasks(ws.ID, nil)
		if err == nil {
			for _, tk := range tasks {
				ownerID := ownershipTaskOwner(ws, tk)
				for _, link := range ownershipTaskPRLinks(tk) {
					c.ownership.Record(ownership.Entry{
						Repo:           link.Repo,
						PRNumber:       link.Number,
						URL:            link.URL,
						WorkstreamID:   ws.ID,
						AgentSessionID: ownerID,
						TaskID:         tk.ID,
						Source:         ownership.SourceTask,
					})
				}
			}
		}
		for _, ag := range ws.Agents {
			if ag.Archived || ag.Unattended || ag.LastReport == nil {
				continue
			}
			c.rememberPRText(ws.ID, ag.SessionID, ownership.SourceReport, ag.Branch, ag.LastReport.Text)
		}
	}
}

// ownershipTaskPRLinks reads a task's explicit pr_url links. Each value holds
// one URL, so PRLinkFromURL asks a registered parser's ParsePRLink first even
// when that parser's ExtractPRLinks does not scan bare text; a value with no
// directly parseable link falls back to text extraction.
func ownershipTaskPRLinks(tk gateway.WorkstreamTask) []ownership.PRLink {
	var texts []string
	for _, ln := range tk.Links {
		if ln.Type == "pr_url" || ln.Type == "pr" {
			texts = append(texts, ln.Value)
		}
	}
	for _, key := range []string{"pr_url", "pr"} {
		if v, ok := tk.Fields[key].(string); ok && strings.TrimSpace(v) != "" {
			texts = append(texts, v)
		}
	}
	var out []ownership.PRLink
	for _, text := range texts {
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		if link, ok := ownership.PRLinkFromURL(text); ok {
			out = append(out, link)
			continue
		}
		out = append(out, ownership.ExtractPRLinks(text)...)
	}
	return out
}

func ownershipTaskOwner(ws ownershipWorkstreamView, tk gateway.WorkstreamTask) string {
	candidates := make([]string, 0, 4)
	for _, ln := range tk.Links {
		if ln.Type == "session_id" || ln.Type == "session" {
			candidates = append(candidates, strings.TrimSpace(ln.Value))
		}
	}
	for _, key := range []string{"owner_agent", "assignee"} {
		if v, ok := tk.Fields[key].(string); ok && strings.TrimSpace(v) != "" {
			candidates = append(candidates, strings.TrimSpace(v))
		}
	}
	for _, c := range candidates {
		for _, a := range ws.Agents {
			if a.Archived || a.Unattended {
				continue
			}
			if matchAgentRef(a, c) {
				return a.SessionID
			}
		}
	}
	return ""
}

func matchAgentRef(a ownershipAgentView, ref string) bool {
	if ref == "" {
		return false
	}
	if a.SessionID == ref || slices.Contains(a.PreviousIDs, ref) {
		return true
	}
	return a.Title != "" && strings.EqualFold(a.Title, ref)
}

// ownershipSourcePriority ranks exact PR records the way the plan does:
// Task with an active Agent > Task Workstream-level > Agent report/reply >
// branch-hit memory > older records.
func ownershipSourcePriority(e ownership.Entry, hasAgent bool) int {
	switch e.Source {
	case ownership.SourceTask:
		if hasAgent {
			return 4
		}
		return 3
	case ownership.SourceReport, ownership.SourceReply, ownership.SourceArtifact:
		return 2
	case ownership.SourceBranch:
		return 1
	default:
		return 0
	}
}

// archivedWorkstreamOwnsPR detects an exact PR record in an archived
// Workstream so a same-named branch in an active Workstream cannot claim it.
func (c *Coordinator) archivedWorkstreamOwnsPR(views []ownershipWorkstreamView, repo ownership.RepoRef, number int) bool {
	if number <= 0 {
		return false
	}
	for _, ws := range views {
		if !ws.Archived {
			continue
		}
		for _, ag := range ws.Agents {
			if ag.Unattended || ag.LastReport == nil {
				continue
			}
			for _, link := range ownership.ExtractPRLinks(ag.LastReport.Text) {
				if link.Number == number && ownership.Matches(link.Repo, repo) {
					return true
				}
			}
		}
		tasks, _, err := c.listTasks(ws.ID, nil)
		if err != nil {
			continue
		}
		for _, tk := range tasks {
			for _, link := range ownershipTaskPRLinks(tk) {
				if link.Number == number && ownership.Matches(link.Repo, repo) {
					return true
				}
			}
		}
	}
	return false
}

func findWorkstreamView(views []ownershipWorkstreamView, id string) (ownershipWorkstreamView, bool) {
	for _, ws := range views {
		if ws.ID == id {
			return ws, true
		}
	}
	return ownershipWorkstreamView{}, false
}

func findActiveAgentView(ws ownershipWorkstreamView, sessionID string) (ownershipAgentView, bool) {
	if sessionID == "" {
		return ownershipAgentView{}, false
	}
	for _, a := range ws.Agents {
		if a.Archived || a.Unattended {
			continue
		}
		if a.SessionID == sessionID || slices.Contains(a.PreviousIDs, sessionID) {
			return a, true
		}
	}
	return ownershipAgentView{}, false
}

func agentCurrentBranch(a ownershipAgentView) string {
	if a.WorktreePath != "" {
		if b := ownership.WorktreeBranch(a.WorktreePath); b != "" {
			return b
		}
	}
	return strings.TrimSpace(a.Branch)
}

func agentRepoRefs(ws ownershipWorkstreamView, a ownershipAgentView) []ownership.RepoRef {
	var dirs []string
	if a.WorktreePath != "" {
		dirs = append(dirs, a.WorktreePath)
	}
	if ws.Workspace != "" && !slices.Contains(dirs, ws.Workspace) {
		dirs = append(dirs, ws.Workspace)
	}
	var refs []ownership.RepoRef
	for _, dir := range dirs {
		for _, ref := range ownership.GitRemoteRefs(dir) {
			dup := false
			for _, existing := range refs {
				if existing.URLSlug == ref.URLSlug {
					dup = true
					break
				}
			}
			if !dup {
				refs = append(refs, ref)
			}
		}
	}
	return refs
}

func eventMatchesRefs(eventRepo ownership.RepoRef, refs []ownership.RepoRef) bool {
	for _, ref := range refs {
		if ownership.Matches(eventRepo, ref) {
			return true
		}
	}
	return false
}

type branchCandidate struct {
	ws    ownershipWorkstreamView
	agent ownershipAgentView
}

type exactOwnership struct {
	matched   bool
	ambiguous bool
	archived  bool
	ws        ownershipWorkstreamView
	agent     ownershipAgentView
	hasAgent  bool
	entry     ownership.Entry
}

type branchOwnership struct {
	matched   bool
	shared    bool
	ambiguous bool
	ws        ownershipWorkstreamView
	agent     ownershipAgentView
	hasAgent  bool
}

func (c *Coordinator) resolveExactPR(views []ownershipWorkstreamView, eventRepo ownership.RepoRef, ev automations.WebhookEvent) exactOwnership {
	if ev.PRNumber <= 0 {
		return exactOwnership{}
	}
	type exactCandidate struct {
		entry    ownership.Entry
		ws       ownershipWorkstreamView
		agent    ownershipAgentView
		hasAgent bool
	}
	var cands []exactCandidate
	archivedExact := false
	for _, entry := range c.ownership.Entries() {
		if entry.PRNumber != ev.PRNumber || !ownership.Matches(entry.Repo, eventRepo) {
			continue
		}
		ws, ok := findWorkstreamView(views, entry.WorkstreamID)
		if !ok {
			continue
		}
		if ws.Archived {
			archivedExact = true
			continue
		}
		var cand exactCandidate
		cand.entry, cand.ws = entry, ws
		if entry.AgentSessionID != "" {
			// An archived or read-only owner falls back to the active
			// Workstream instead of discarding the PR ownership record.
			if ag, ok := findActiveAgentView(ws, entry.AgentSessionID); ok {
				cand.agent, cand.hasAgent = ag, true
			}
		}
		cands = append(cands, cand)
	}
	if len(cands) > 0 {
		wsIDs := map[string]bool{}
		for _, cand := range cands {
			wsIDs[cand.ws.ID] = true
		}
		if len(wsIDs) > 1 {
			return exactOwnership{ambiguous: true}
		}
		sort.SliceStable(cands, func(i, j int) bool {
			a, b := cands[i], cands[j]
			if ap, bp := ownershipSourcePriority(a.entry, a.hasAgent), ownershipSourcePriority(b.entry, b.hasAgent); ap != bp {
				return ap > bp
			}
			if a.entry.UpdatedAt != b.entry.UpdatedAt {
				return a.entry.UpdatedAt > b.entry.UpdatedAt
			}
			return a.entry.AgentSessionID < b.entry.AgentSessionID
		})
		if ev.SourceBranch != "" {
			for _, cand := range cands {
				if cand.hasAgent && agentCurrentBranch(cand.agent) == ev.SourceBranch {
					return exactOwnership{matched: true, ws: cand.ws, agent: cand.agent, hasAgent: true, entry: cand.entry}
				}
			}
		}
		chosen := cands[0]
		return exactOwnership{matched: true, ws: chosen.ws, agent: chosen.agent, hasAgent: chosen.hasAgent, entry: chosen.entry}
	}
	if archivedExact || c.archivedWorkstreamOwnsPR(views, eventRepo, ev.PRNumber) {
		return exactOwnership{archived: true}
	}
	return exactOwnership{}
}

func (c *Coordinator) resolveBranch(views []ownershipWorkstreamView, eventRepo ownership.RepoRef, ev automations.WebhookEvent) branchOwnership {
	if strings.TrimSpace(ev.SourceBranch) == "" {
		return branchOwnership{}
	}
	var cands []branchCandidate
	for _, ws := range views {
		if ws.Archived {
			continue
		}
		for _, ag := range ws.Agents {
			if ag.Archived || ag.Unattended {
				continue
			}
			if agentCurrentBranch(ag) != ev.SourceBranch {
				continue
			}
			if !eventMatchesRefs(eventRepo, agentRepoRefs(ws, ag)) {
				continue
			}
			dup := false
			for _, existing := range cands {
				if existing.ws.ID == ws.ID && existing.agent.SessionID == ag.SessionID {
					dup = true
					break
				}
			}
			if !dup {
				cands = append(cands, branchCandidate{ws: ws, agent: ag})
			}
		}
	}
	if len(cands) == 1 {
		cand := cands[0]
		if ev.PRNumber > 0 {
			rawURL := strings.TrimSpace(ev.URL)
			if link, ok := ownership.PRLinkFromURL(rawURL); ok {
				rawURL = link.URL
			}
			rawURL = cutRuneString(rawURL, 500)
			c.ownership.RecordOwned(ownership.Entry{
				Repo:           eventRepo,
				PRNumber:       ev.PRNumber,
				URL:            rawURL,
				WorkstreamID:   cand.ws.ID,
				AgentSessionID: cand.agent.SessionID,
				Source:         ownership.SourceBranch,
				SourceBranch:   ev.SourceBranch,
			})
		}
		return branchOwnership{matched: true, ws: cand.ws, agent: cand.agent, hasAgent: true}
	}
	if len(cands) > 1 {
		wsIDs := map[string]bool{}
		for _, cand := range cands {
			wsIDs[cand.ws.ID] = true
		}
		if len(wsIDs) == 1 {
			return branchOwnership{shared: true, ws: cands[0].ws}
		}
		return branchOwnership{ambiguous: true}
	}
	return branchOwnership{}
}

// ResolveWebhookOwnership resolves which active Workstream (and Agent, when
// unambiguous) owns ev. It is the Host truth for OwnedOnly filtering and
// repository routing; it never depends on the UI. A branch ownership hit
// with a PR number writes the PR -> Agent mapping to ownership.json so later
// events without source_branch (for example GitHub issue comments) resolve
// to the same Agent.
func (c *Coordinator) ResolveWebhookOwnership(_ context.Context, ev automations.WebhookEvent) ownership.Decision {
	views := c.ownershipSnapshot()
	c.syncOwnershipIndex(views)
	eventRepo, ok := ownership.EventRepo(ev)
	if !ok {
		return ownership.Decision{Reason: ownership.ReasonNotOwned}
	}

	// 1. Exact PR ownership.
	exact := c.resolveExactPR(views, eventRepo, ev)
	if exact.ambiguous {
		return ownership.Decision{Reason: ownership.ReasonAmbiguousPROwner}
	}
	if exact.matched {
		dec := ownership.Decision{
			Matched: true, WorkstreamID: exact.ws.ID, WorkstreamName: exact.ws.Title,
			Reason: ownership.ReasonPROwner,
		}
		if exact.hasAgent {
			dec.AgentSessionID = exact.agent.SessionID
			dec.AgentName = exact.agent.Title
		}
		return dec
	}
	if exact.archived {
		return ownership.Decision{Reason: ownership.ReasonWorkstreamArchived}
	}

	// 2. Active Agent branch ownership (source branch only, never target).
	branch := c.resolveBranch(views, eventRepo, ev)
	if branch.matched {
		return ownership.Decision{
			Matched: true, WorkstreamID: branch.ws.ID, WorkstreamName: branch.ws.Title,
			AgentSessionID: branch.agent.SessionID, AgentName: branch.agent.Title,
			Reason: ownership.ReasonBranchOwner,
		}
	}
	if branch.shared {
		return ownership.Decision{
			Matched: true, WorkstreamID: branch.ws.ID, WorkstreamName: branch.ws.Title,
			Reason: ownership.ReasonOwnedBranchShared,
		}
	}
	if branch.ambiguous {
		return ownership.Decision{Reason: ownership.ReasonAmbiguousBranchOwner}
	}
	return ownership.Decision{Reason: ownership.ReasonNotOwned}
}

func cutRuneString(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

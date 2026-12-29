package workstream

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/internal/automationwork"
	"github.com/kkkk2323/droi/apps/native/internal/ownership"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

func routeFiltered(why string) automationwork.RouteDecision {
	return automationwork.RouteDecision{FilteredWhy: why}
}

func routeRouted(target automationwork.RouteTarget, reason string) automationwork.RouteDecision {
	if target.SessionID == "" || target.WorkstreamID == "" || target.Mode == "" {
		return routeFiltered(automations.RouteReasonTargetUnavailable)
	}
	return automationwork.RouteDecision{Routed: true, Target: target, Reason: reason}
}

func (c *Coordinator) routeOrchestrator(ws ownershipWorkstreamView, mode, reason string) automationwork.RouteDecision {
	current, state := c.ResolveSession(ws.Orchestrator)
	if state != TargetOK || current == "" {
		return routeFiltered(automations.RouteReasonTargetUnavailable)
	}
	return routeRouted(automationwork.RouteTarget{
		WorkstreamID: ws.ID, WorkstreamName: ws.Title, SessionID: current, Mode: mode,
	}, reason)
}

func (c *Coordinator) routeAgent(ws ownershipWorkstreamView, ag ownershipAgentView, mode, reason string) automationwork.RouteDecision {
	current, state := c.ResolveSession(ag.SessionID)
	if state != TargetOK || current == "" {
		return routeFiltered(automations.RouteReasonTargetUnavailable)
	}
	return routeRouted(automationwork.RouteTarget{
		WorkstreamID: ws.ID, WorkstreamName: ws.Title,
		AgentSessionID: ag.SessionID, AgentName: ag.Title,
		SessionID: current, Mode: mode,
	}, reason)
}

func lifecycleRouteReason(mode string) string {
	if mode == automations.DeliveryModeWake {
		return automations.RouteReasonLifecycleWake
	}
	return automations.RouteReasonLifecycleNotice
}

// ResolveRoute resolves one event for a repository router. It returns at
// most one target (maxRouteTargets = 1): exact PR ownership, then active
// agent source-branch ownership, then ordered fallback rules, else filtered.
func (c *Coordinator) ResolveRoute(_ context.Context, a automations.Automation, ev automations.WebhookEvent) automationwork.RouteDecision {
	if !a.IsRoute() || a.Route == nil {
		return routeFiltered(automations.RouteReasonRouteInvalid)
	}
	eventRepo, ok := ownership.EventRepo(ev)
	if !ok {
		return routeFiltered(automations.RouteReasonRepoUnknown)
	}
	if !ownership.Matches(eventRepo, a.Route.Repo) {
		return routeFiltered(automations.RouteReasonRepoMismatch)
	}
	class := ev.Class()
	if class == automations.EventClassUnhandled {
		return routeFiltered(automations.RouteReasonUnhandledEvent)
	}
	views := c.ownershipSnapshot()
	c.syncOwnershipIndex(views)

	// 1. Exact PR ownership.
	exact := c.resolveExactPR(views, eventRepo, ev)
	if exact.ambiguous {
		return routeFiltered(automations.RouteReasonAmbiguousPROwner)
	}
	if exact.matched {
		if class == automations.EventClassLifecycle {
			mode := a.Route.LifecycleMode
			if mode != automations.DeliveryModeWake {
				mode = automations.DeliveryModeNotice
			}
			return c.routeOrchestrator(exact.ws, mode, lifecycleRouteReason(mode))
		}
		if exact.hasAgent {
			return c.routeAgent(exact.ws, exact.agent, automations.DeliveryModeWake, ownership.ReasonPROwner)
		}
		reason := automations.RouteReasonOwnerMissing
		if exact.entry.AgentSessionID != "" {
			reason = automations.RouteReasonOwnerAgentArchived
		}
		return c.missingOwnerRoute(exact.ws, a.Route.MissingOwnerMode, reason)
	}
	if exact.archived {
		return routeFiltered(automations.RouteReasonWorkstreamArchived)
	}

	// 2. Active Agent source-branch ownership (never TargetBranch).
	branch := c.resolveBranch(views, eventRepo, ev)
	if branch.matched {
		if class == automations.EventClassLifecycle {
			mode := a.Route.LifecycleMode
			if mode != automations.DeliveryModeWake {
				mode = automations.DeliveryModeNotice
			}
			return c.routeOrchestrator(branch.ws, mode, lifecycleRouteReason(mode))
		}
		return c.routeAgent(branch.ws, branch.agent, automations.DeliveryModeWake, ownership.ReasonBranchOwner)
	}
	if branch.shared {
		if class == automations.EventClassLifecycle {
			mode := a.Route.LifecycleMode
			if mode != automations.DeliveryModeWake {
				mode = automations.DeliveryModeNotice
			}
			return c.routeOrchestrator(branch.ws, mode, lifecycleRouteReason(mode))
		}
		return c.routeOrchestrator(branch.ws, automations.DeliveryModeNotice, automations.RouteReasonAmbiguousBranchSameWorkstream)
	}
	if branch.ambiguous {
		return routeFiltered(automations.RouteReasonAmbiguousBranchOwner)
	}

	// 3. Fallback rules.
	return c.resolveRouteFallback(views, a.Route, ev)
}

func (c *Coordinator) missingOwnerRoute(ws ownershipWorkstreamView, mode, reason string) automationwork.RouteDecision {
	switch mode {
	case automations.RouteMissingOwnerDrop:
		return routeFiltered(reason)
	case automations.DeliveryModeWake:
	default:
		mode = automations.DeliveryModeNotice
	}
	return c.routeOrchestrator(ws, mode, reason)
}

const maxRouteTitleRegexCache = 256

// routeRegexCache bounds compiled fallback TitleRegex values so repeated
// configuration edits cannot grow the cache without limit.
type routeRegexCache struct {
	mu    sync.Mutex
	items map[string]*regexp.Regexp
}

func (c *routeRegexCache) getOrCompile(expr string) (*regexp.Regexp, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if re, ok := c.items[expr]; ok {
		return re, true
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil, false
	}
	if c.items == nil || len(c.items) >= maxRouteTitleRegexCache {
		c.items = make(map[string]*regexp.Regexp, maxRouteTitleRegexCache)
	}
	c.items[expr] = re
	return re, true
}

func (c *Coordinator) routeTitleRegexp(expr string) (*regexp.Regexp, bool) {
	if expr == "" {
		return nil, true
	}
	return c.routeRegex.getOrCompile(expr)
}

func findAgentByRef(ws ownershipWorkstreamView, ref string) (ownershipAgentView, bool) {
	if ref == "" {
		return ownershipAgentView{}, false
	}
	for _, a := range ws.Agents {
		if a.SessionID == ref || slices.Contains(a.PreviousIDs, ref) {
			return a, true
		}
	}
	return ownershipAgentView{}, false
}

func (c *Coordinator) resolveRouteFallback(views []ownershipWorkstreamView, route *automations.RouteConfig, ev automations.WebhookEvent) automationwork.RouteDecision {
	for _, rule := range route.Fallback {
		re, ok := c.routeTitleRegexp(rule.TitleRegex)
		if rule.TitleRegex != "" && !ok {
			continue
		}
		if !rule.MatchesWith(ev, re) {
			continue
		}
		ws, ok := findWorkstreamView(views, rule.WorkstreamID)
		if !ok || ws.Archived {
			continue
		}
		mode := rule.Mode
		if mode != automations.DeliveryModeWake {
			mode = automations.DeliveryModeNotice
		}
		reason := automations.RouteReasonFallbackRulePrefix + rule.ID
		if rule.AgentSessionID == "" {
			decision := c.routeOrchestrator(ws, mode, reason)
			if decision.Routed {
				return decision
			}
			continue
		}
		ag, ok := findAgentByRef(ws, rule.AgentSessionID)
		if !ok || ag.Archived || !ag.Unattended {
			continue
		}
		decision := c.routeAgent(ws, ag, mode, reason)
		if decision.Routed {
			return decision
		}
	}
	return routeFiltered(automations.RouteReasonNoMatchingWorkstream)
}

// OwnershipFor implements automationwork.RouteResolver.
func (c *Coordinator) OwnershipFor(ctx context.Context, ev automations.WebhookEvent) automationwork.OwnershipResult {
	return c.ResolveWebhookOwnership(ctx, ev)
}

// ValidateRoute checks fallback targets against active Workstreams and
// read-only listeners. Ordinary worker agents are never valid targets.
func (c *Coordinator) ValidateRoute(_ context.Context, route automations.RouteConfig) error {
	views := c.ownershipSnapshot()
	for _, rule := range route.Fallback {
		ws, ok := findWorkstreamView(views, rule.WorkstreamID)
		if !ok || ws.Archived {
			return &automations.InvalidError{Reason: fmt.Sprintf("fallback rule %s must target an active Workstream", rule.ID)}
		}
		if rule.AgentSessionID == "" {
			if current, state := c.ResolveSession(ws.Orchestrator); state != TargetOK || current == "" {
				return &automations.InvalidError{Reason: fmt.Sprintf("fallback rule %s must target an active Workstream orchestrator", rule.ID)}
			}
			continue
		}
		ag, ok := findAgentByRef(ws, rule.AgentSessionID)
		if !ok || ag.Archived || !ag.Unattended {
			return &automations.InvalidError{Reason: fmt.Sprintf("fallback rule %s must target an active read-only listener of its Workstream", rule.ID)}
		}
		if current, state := c.ResolveSession(ag.SessionID); state != TargetOK || current == "" {
			return &automations.InvalidError{Reason: fmt.Sprintf("fallback rule %s must target an active read-only listener of its Workstream", rule.ID)}
		}
	}
	return nil
}

// repositoriesFor summarizes the repositories a Workstream's workspace and
// agent worktrees point at, plus repositories recorded in the ownership
// index for it. The result holds only normalized identities, never paths or
// secrets.
func (c *Coordinator) repositoriesFor(w Workstream, agents []Agent) []gateway.RepoRefView {
	var refs []automations.RepoRef
	add := func(ref automations.RepoRef) {
		ref = automations.NormalizeRepoRef(ref)
		if ref.NativeKey == "" && ref.URLSlug == "" {
			return
		}
		for _, existing := range refs {
			if automations.RepoRefsMatch(existing, ref) {
				return
			}
		}
		refs = append(refs, ref)
	}
	if strings.TrimSpace(w.Workspace) != "" {
		for _, ref := range ownership.GitRemoteRefs(w.Workspace) {
			add(ref)
		}
	}
	for _, a := range agents {
		if strings.TrimSpace(a.WorktreePath) != "" {
			for _, ref := range ownership.GitRemoteRefs(a.WorktreePath) {
				add(ref)
			}
		}
	}
	if c.ownership != nil {
		for _, e := range c.ownership.Entries() {
			if e.WorkstreamID == w.ID {
				add(e.Repo)
			}
		}
	}
	sort.SliceStable(refs, func(i, j int) bool {
		if refs[i].URLSlug != refs[j].URLSlug {
			return refs[i].URLSlug < refs[j].URLSlug
		}
		if refs[i].NativeKey != refs[j].NativeKey {
			return refs[i].NativeKey < refs[j].NativeKey
		}
		return refs[i].Platform < refs[j].Platform
	})
	out := make([]gateway.RepoRefView, 0, len(refs))
	for _, ref := range refs {
		out = append(out, gateway.RepoRefView{
			Platform: ref.Platform, NativeKey: ref.NativeKey,
			URLSlug: ref.URLSlug, Host: ref.Host,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

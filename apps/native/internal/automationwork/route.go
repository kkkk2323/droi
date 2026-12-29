package automationwork

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"time"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/internal/ownership"
)

// maxRouteTargets is the hard unicast bound: one inbound event produces at
// most one route target.
const maxRouteTargets = 1

const (
	routeTargetFailureLimit = 5
	routeTargetCooldown     = 10 * time.Minute
)

// ErrRouteAutomation refuses RunNow and DeliverNow for a repository router:
// routers only route verified webhook events.
var ErrRouteAutomation = errors.New("this is a repository router; it routes webhook events and cannot be run or delivered manually")

// RouteTarget is the single destination of a routed event.
type RouteTarget struct {
	WorkstreamID   string
	WorkstreamName string
	AgentSessionID string
	AgentName      string
	SessionID      string
	Mode           string
}

// RouteDecision is a repository router's routing answer for one event.
type RouteDecision struct {
	Routed      bool
	Target      RouteTarget
	Reason      string
	FilteredWhy string
}

// OwnershipResult is the Ownership Index's answer for Plan A filtering.
type OwnershipResult = ownership.Decision

// RouteResolver resolves repository routing against the Host's Workstreams
// and validates router configurations. hostrun fills it from the Coordinator.
type RouteResolver interface {
	ResolveRoute(ctx context.Context, a automations.Automation, ev automations.WebhookEvent) RouteDecision
	OwnershipFor(ctx context.Context, ev automations.WebhookEvent) OwnershipResult
	ValidateRoute(ctx context.Context, route automations.RouteConfig) error
}

func routeConfigEqual(a, b *automations.RouteConfig) bool {
	return reflect.DeepEqual(a, b)
}

// ValidateRoute checks a repository router's targets against the Host's
// current Workstreams; it is a no-op with an error when routing is unavailable.
func (s *Scheduler) ValidateRoute(ctx context.Context, route automations.RouteConfig) error {
	if s.cfg.Route == nil {
		return errors.New("Workstream routing is not available yet.")
	}
	return s.cfg.Route.ValidateRoute(ctx, route)
}

// validateRouteTargets enforces fallback target validation on every save of a
// repository router, whichever path saves it.
func validateRouteTargets(resolver RouteResolver, a automations.Automation) error {
	if !a.IsRoute() || a.Route == nil {
		return nil
	}
	if resolver == nil {
		return &automations.InvalidError{Reason: "Workstream routing is not available yet."}
	}
	if err := resolver.ValidateRoute(context.Background(), *a.Route); err != nil {
		var invalid *automations.InvalidError
		if errors.As(err, &invalid) {
			return err
		}
		return &automations.InvalidError{Reason: err.Error()}
	}
	return nil
}

func routeQuotaKey(id, workstreamID string) string {
	return id + "\x00" + workstreamID
}

func routeInFlightKey(ev automations.WebhookEvent, bodyHash string) string {
	if ev.EventKey != "" {
		return "e:" + ev.EventKey
	}
	if bodyHash != "" {
		return "b:" + bodyHash
	}
	return ""
}

func (s *Scheduler) routeInFlightLocked(id, key string) bool {
	if key == "" {
		return false
	}
	return s.routeInFlight[id][key] > 0
}

func (s *Scheduler) addRouteInFlightLocked(id, key string) {
	if key == "" {
		return
	}
	if s.routeInFlight[id] == nil {
		s.routeInFlight[id] = map[string]int{}
	}
	s.routeInFlight[id][key]++
}

func (s *Scheduler) clearRouteInFlight(id, key string) {
	if key == "" {
		return
	}
	s.mu.Lock()
	if m := s.routeInFlight[id]; m != nil {
		if m[key] <= 1 {
			delete(m, key)
		} else {
			m[key]--
		}
		if len(m) == 0 {
			delete(s.routeInFlight, id)
		}
	}
	s.mu.Unlock()
}

func (s *Scheduler) routeTargetCoolingDownLocked(id, targetWS string, now time.Time) bool {
	if targetWS == "" {
		return false
	}
	m := s.routeTargetCooldown[id]
	if m == nil {
		return false
	}
	until, ok := m[targetWS]
	if !ok {
		return false
	}
	if !now.Before(until) {
		delete(m, targetWS)
		if len(m) == 0 {
			delete(s.routeTargetCooldown, id)
		}
		return false
	}
	return true
}

func (s *Scheduler) noteRouteTargetSuccessLocked(id, targetWS string) {
	if targetWS == "" {
		return
	}
	if m := s.routeTargetFailures[id]; m != nil {
		delete(m, targetWS)
		if len(m) == 0 {
			delete(s.routeTargetFailures, id)
		}
	}
	if m := s.routeTargetCooldown[id]; m != nil {
		delete(m, targetWS)
		if len(m) == 0 {
			delete(s.routeTargetCooldown, id)
		}
	}
}

func (s *Scheduler) noteRouteTargetFailureLocked(id, targetWS string, now time.Time) {
	if targetWS == "" {
		return
	}
	if s.routeTargetFailures[id] == nil {
		s.routeTargetFailures[id] = map[string]int{}
	}
	s.routeTargetFailures[id][targetWS]++
	if s.routeTargetFailures[id][targetWS] < routeTargetFailureLimit {
		return
	}
	delete(s.routeTargetFailures[id], targetWS)
	if len(s.routeTargetFailures[id]) == 0 {
		delete(s.routeTargetFailures, id)
	}
	if s.routeTargetCooldown[id] == nil {
		s.routeTargetCooldown[id] = map[string]time.Time{}
	}
	s.routeTargetCooldown[id][targetWS] = now.Add(routeTargetCooldown)
	s.logf("automations: cooling down target %s of router %s for %s after %d failures", targetWS, id, routeTargetCooldown, routeTargetFailureLimit)
}

var routeFilteredTexts = map[string]string{
	automations.RouteReasonNoMatchingWorkstream:          "no matching Workstream",
	automations.RouteReasonAmbiguousPROwner:              "ambiguous PR owner",
	automations.RouteReasonAmbiguousBranchOwner:          "ambiguous branch owner",
	automations.RouteReasonAmbiguousBranchSameWorkstream: "ambiguous branch owner in Workstream",
	automations.RouteReasonWorkstreamArchived:            "Workstream is archived",
	automations.RouteReasonUnhandledEvent:                "event is not handled by repository routers",
	automations.RouteReasonRepoUnknown:                   "repository is unknown",
	automations.RouteReasonRepoMismatch:                  "event repository does not match this router",
	automations.RouteReasonTargetUnavailable:             "target Workstream session is unavailable",
	automations.RouteReasonTargetCoolingDown:             "target is cooling down after repeated failures",
	automations.RouteReasonOwnerMissing:                  "no active PR owner",
	automations.RouteReasonOwnerAgentArchived:            "PR owner agent is archived",
	automations.RouteReasonNotOwned:                      "not owned by any Workstream",
	automations.RouteReasonOwnershipUnavailable:          "Workstream routing is not available",
	automations.RouteReasonRouteInvalid:                  "router configuration is invalid",
	automations.RouteReasonPayloadFilter:                 "payload did not match the filter",
}

func routeFilteredReason(why string) string {
	if text, ok := routeFilteredTexts[why]; ok {
		return text
	}
	if why == "" {
		return "event was not routed"
	}
	return why
}

func routeTargetLabel(t RouteTarget) string {
	ws := strings.TrimSpace(t.WorkstreamName)
	if ws == "" {
		ws = strings.TrimSpace(t.WorkstreamID)
	}
	if ws == "" {
		return ""
	}
	agent := strings.TrimSpace(t.AgentName)
	if agent == "" {
		if t.AgentSessionID != "" {
			agent = t.AgentSessionID
		} else {
			agent = "orchestrator"
		}
	}
	return cleanRoutePart(ws) + "/" + cleanRoutePart(agent)
}

// triggerRouteWebhook admits one verified webhook event for a repository
// router. Routing resolution and all Workstream/task/disk reads happen
// outside s.mu; after re-locking it re-reads the Automation and checks
// stopped state, payloadRegex, configuration changes, dedupe, per-target
// quotas, pause state and cooldown before admitting one delivery.
func (s *Scheduler) triggerRouteWebhook(ctx context.Context, id string, ev automations.WebhookEvent, body []byte) (WebhookResult, error) {
	base := WebhookResult{EventKey: ev.EventKey, EventSummary: ev.Summary}
	hasBody := body != nil
	bodyHash := ""
	if ev.EventKey == "" && hasBody {
		bodyHash = automations.BodyHash(body)
	}
	for attempt := 0; attempt < 8; attempt++ {
		s.mu.Lock()
		if s.stopped {
			s.unlock(false)
			return WebhookResult{}, ErrUnavailable
		}
		a, err := s.store.Get(id)
		if err != nil {
			s.unlock(false)
			return WebhookResult{}, err
		}
		if !a.IsWebhook() {
			s.unlock(false)
			return WebhookResult{}, ErrNotWebhook
		}
		if !a.IsRoute() {
			s.unlock(false)
			return s.TriggerWebhookBody(ctx, id, ev, body)
		}
		record := func(d automations.Delivery) WebhookResult {
			s.saveDeliveryLocked(id, d)
			s.unlock(false)
			base.Status, base.Reason, base.DeliveryID = string(d.Status), d.Reason, d.ID
			base.RouteOutcome, base.RouteReason, base.RouteTarget = d.RouteOutcome, d.RouteReason, d.RouteTarget
			base.RouteWorkstreamID, base.RouteAgentSessionID = d.RouteWorkstreamID, d.RouteAgentSessionID
			return base
		}
		if a.PayloadRegex != "" {
			re, cerr := s.webhookRegexpLocked(a)
			if cerr != nil {
				d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliveryFailed, "invalid payload regex", ev.EventKey, ev.Summary)
				d.RouteOutcome, d.RouteReason = "filtered", automations.RouteReasonRouteInvalid
				s.saveDeliveryLocked(id, d)
				s.markWebhookRecordedLocked(id, ev.EventKey, bodyHash, hasBody)
				s.unlock(true)
				base.Status, base.Reason, base.DeliveryID = string(d.Status), d.Reason, d.ID
				base.RouteOutcome, base.RouteReason = d.RouteOutcome, d.RouteReason
				return base, nil
			}
			if !re.Match(webhookRegexBody(body)) {
				d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliveryFiltered, "payload did not match the filter", ev.EventKey, ev.Summary)
				d.RouteOutcome, d.RouteReason = "filtered", automations.RouteReasonPayloadFilter
				return record(d), nil
			}
		}
		snapshot := a
		if a.Route != nil {
			rc := *a.Route
			snapshot.Route = &rc
		}
		s.unlock(false)
		decision := RouteDecision{FilteredWhy: automations.RouteReasonOwnershipUnavailable}
		if s.cfg.Route != nil {
			decision = s.cfg.Route.ResolveRoute(ctx, snapshot, ev)
		}
		s.mu.Lock()
		if s.stopped {
			s.unlock(false)
			return WebhookResult{}, ErrUnavailable
		}
		latest, err := s.store.Get(id)
		if err != nil {
			s.unlock(false)
			return WebhookResult{}, err
		}
		if !latest.IsWebhook() {
			s.unlock(false)
			return WebhookResult{}, ErrNotWebhook
		}
		if !latest.IsRoute() {
			s.unlock(false)
			return s.TriggerWebhookBody(ctx, id, ev, body)
		}
		if latest.PayloadRegex != snapshot.PayloadRegex || !routeConfigEqual(latest.Route, snapshot.Route) {
			s.unlock(false)
			continue
		}
		a = latest
		now := s.cfg.Now()
		applyRouted := func(d *automations.Delivery, reason string) {
			d.RouteOutcome, d.RouteReason = "routed", reason
			d.RouteTarget = routeTargetLabel(decision.Target)
			d.RouteWorkstreamID = decision.Target.WorkstreamID
			d.RouteAgentSessionID = decision.Target.AgentSessionID
			d.TargetSessionID = decision.Target.SessionID
			d.Mode = decision.Target.Mode
		}
		if !decision.Routed {
			why := decision.FilteredWhy
			if why == "" {
				why = automations.RouteReasonNotOwned
			}
			d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliveryFiltered, routeFilteredReason(why), ev.EventKey, ev.Summary)
			d.RouteOutcome, d.RouteReason = "filtered", why
			return record(d), nil
		}
		if decision.Target.SessionID == "" || decision.Target.WorkstreamID == "" ||
			(decision.Target.Mode != automations.DeliveryModeWake && decision.Target.Mode != automations.DeliveryModeNotice) {
			why := automations.RouteReasonTargetUnavailable
			d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliveryFiltered, routeFilteredReason(why), ev.EventKey, ev.Summary)
			d.RouteOutcome, d.RouteReason = "filtered", why
			return record(d), nil
		}
		inFlightKey := routeInFlightKey(ev, bodyHash)
		if ev.EventKey != "" && (s.isSeenLocked(id, ev.EventKey) || s.routeInFlightLocked(id, inFlightKey)) {
			d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliveryDeduped, "event already processed", ev.EventKey, ev.Summary)
			applyRouted(&d, decision.Reason)
			return record(d), nil
		}
		if ev.EventKey == "" && bodyHash != "" && (s.isRecentBodyLocked(id, bodyHash) || s.routeInFlightLocked(id, inFlightKey)) {
			d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliveryDeduped, "duplicate payload", ev.EventKey, ev.Summary)
			applyRouted(&d, decision.Reason)
			return record(d), nil
		}
		quotaKey := routeQuotaKey(id, decision.Target.WorkstreamID)
		if a.MaxRunsPerHour > 0 && s.hourCountLocked(quotaKey, now) >= a.MaxRunsPerHour {
			d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliveryRateCapped, "hourly limit reached (workstream)", ev.EventKey, ev.Summary)
			applyRouted(&d, decision.Reason)
			return record(d), nil
		}
		if a.MaxRunsPerDay > 0 && s.dayCountLocked(quotaKey, now) >= a.MaxRunsPerDay {
			d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliveryRateCapped, "daily limit reached (workstream)", ev.EventKey, ev.Summary)
			applyRouted(&d, decision.Reason)
			return record(d), nil
		}
		if a.Paused {
			d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliverySkipped, "automation is paused", ev.EventKey, ev.Summary)
			applyRouted(&d, decision.Reason)
			return record(d), nil
		}
		if s.routeTargetCoolingDownLocked(id, decision.Target.WorkstreamID, now) {
			why := automations.RouteReasonTargetCoolingDown
			d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliveryFiltered, routeFilteredReason(why), ev.EventKey, ev.Summary)
			d.RouteOutcome, d.RouteReason = "filtered", why
			d.RouteTarget = routeTargetLabel(decision.Target)
			d.RouteWorkstreamID = decision.Target.WorkstreamID
			d.RouteAgentSessionID = decision.Target.AgentSessionID
			return record(d), nil
		}
		d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliveryQueued, "", ev.EventKey, ev.Summary)
		applyRouted(&d, decision.Reason)
		if !s.beginWorkLocked() {
			s.unlock(false)
			return WebhookResult{}, ErrUnavailable
		}
		s.saveDeliveryLocked(id, d)
		s.incrementHourLocked(quotaKey, now)
		s.incrementDayLocked(quotaKey, now)
		s.addRouteInFlightLocked(id, inFlightKey)
		s.unlock(true)
		defer s.wg.Done()
		defer s.clearRouteInFlight(id, inFlightKey)
		evCopy := ev
		return s.deliverTarget(ctx, a, d, &evCopy, bodyHash, hasBody), nil
	}
	return WebhookResult{}, errors.New("repository router configuration kept changing while routing")
}

// RecordRouteFiltered records a router webhook event the parser ignored as
// a route-filtered delivery, for clear audit without deduplication state.
func (s *Scheduler) RecordRouteFiltered(id, why, summary string) {
	s.mu.Lock()
	if s.closed {
		s.unlock(false)
		return
	}
	a, err := s.store.Get(id)
	if err != nil || !a.IsRoute() {
		s.unlock(false)
		return
	}
	if why == "" {
		why = automations.RouteReasonUnhandledEvent
	}
	d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliveryFiltered, routeFilteredReason(why), "", summary)
	d.RouteOutcome, d.RouteReason = "filtered", why
	s.saveDeliveryLocked(id, d)
	s.unlock(true)
}

// syntheticRouteEvent builds a synthetic actionable PR event for the
// router's repository so TestDelivery can preview the routing decision
// without delivering to a real Session.
func syntheticRouteEvent(route *automations.RouteConfig) automations.WebhookEvent {
	ev := automations.WebhookEvent{
		EventType: "pull_request", Action: "opened",
		Title: "Test event", SourceBranch: "test/route",
		Summary: "Test event", RawPayload: string(TestDeliveryPayload),
	}
	if route != nil {
		repo := automations.NormalizeRepoRef(route.Repo)
		ev.Platform = repo.Platform
		ev.Repo = repo.NativeKey
		if repo.URLSlug != "" {
			ev.RepoURL = "https://" + repo.URLSlug
		}
		if repo.Platform == automations.WebhookProviderCodeup {
			ev.EventType, ev.Action = "merge_request", "open"
		}
	}
	return ev
}

// testRouteDelivery previews a repository router's routing decision for a
// synthetic event and records it in deliveries.jsonl. It never delivers to
// or wakes a real Session.
func (s *Scheduler) testRouteDelivery(ctx context.Context, id string) (automations.Delivery, error) {
	s.mu.Lock()
	if s.stopped {
		s.unlock(false)
		return automations.Delivery{}, ErrUnavailable
	}
	a, err := s.store.Get(id)
	if err != nil {
		s.unlock(false)
		return automations.Delivery{}, err
	}
	if !a.IsWebhook() {
		s.unlock(false)
		return automations.Delivery{}, ErrNotWebhook
	}
	if !a.IsRoute() {
		s.unlock(false)
		return s.TestDelivery(ctx, id)
	}
	const summary = "Test event"
	if a.PayloadRegex != "" {
		re, cerr := s.webhookRegexpLocked(a)
		if cerr != nil {
			d := s.newDeliveryLocked(a, automations.TriggerTest, automations.DeliveryFailed, "invalid payload regex", "", summary)
			d.RouteOutcome, d.RouteReason = "filtered", automations.RouteReasonRouteInvalid
			s.saveDeliveryLocked(id, d)
			s.unlock(true)
			return d, nil
		}
		if !re.Match(webhookRegexBody(TestDeliveryPayload)) {
			d := s.newDeliveryLocked(a, automations.TriggerTest, automations.DeliveryFiltered, "payload did not match the filter", "", summary)
			d.RouteOutcome, d.RouteReason = "filtered", automations.RouteReasonPayloadFilter
			s.saveDeliveryLocked(id, d)
			s.unlock(true)
			return d, nil
		}
	}
	snapshot := a
	if a.Route != nil {
		rc := *a.Route
		snapshot.Route = &rc
	}
	s.unlock(false)
	decision := RouteDecision{FilteredWhy: automations.RouteReasonOwnershipUnavailable}
	if s.cfg.Route != nil {
		decision = s.cfg.Route.ResolveRoute(ctx, snapshot, syntheticRouteEvent(snapshot.Route))
	}
	s.mu.Lock()
	if s.stopped {
		s.unlock(false)
		return automations.Delivery{}, ErrUnavailable
	}
	latest, err := s.store.Get(id)
	if err != nil {
		s.unlock(false)
		return automations.Delivery{}, err
	}
	if !latest.IsWebhook() {
		s.unlock(false)
		return automations.Delivery{}, ErrNotWebhook
	}
	if !latest.IsRoute() {
		s.unlock(false)
		return s.TestDelivery(ctx, id)
	}
	if decision.Routed && s.routeTargetCoolingDownLocked(id, decision.Target.WorkstreamID, s.cfg.Now()) {
		decision = RouteDecision{FilteredWhy: automations.RouteReasonTargetCoolingDown}
	}
	d := s.newDeliveryLocked(latest, automations.TriggerTest, automations.DeliverySkipped, "", "", summary)
	if decision.Routed && decision.Target.SessionID != "" && decision.Target.WorkstreamID != "" &&
		(decision.Target.Mode == automations.DeliveryModeWake || decision.Target.Mode == automations.DeliveryModeNotice) {
		d.Status = automations.DeliverySkipped
		d.Reason = "test delivery preview; no event was sent"
		d.RouteOutcome, d.RouteReason = "routed", decision.Reason
		d.RouteTarget = routeTargetLabel(decision.Target)
		d.RouteWorkstreamID = decision.Target.WorkstreamID
		d.RouteAgentSessionID = decision.Target.AgentSessionID
		d.TargetSessionID = decision.Target.SessionID
		d.Mode = decision.Target.Mode
	} else {
		why := decision.FilteredWhy
		if decision.Routed || why == "" {
			why = automations.RouteReasonTargetUnavailable
		}
		d.Status = automations.DeliveryFiltered
		d.Reason = routeFilteredReason(why)
		d.RouteOutcome, d.RouteReason = "filtered", why
	}
	s.saveDeliveryLocked(id, d)
	s.unlock(true)
	return d, nil
}

package automationwork

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/internal/ownership"
)

const (
	maxPendingWebhooks           = 64
	maxWebhookUnavailableRetries = 3
)

// WebhookResult describes how the Scheduler handled a verified webhook
// event: "queued", "dispatched", "deduped", "skipped" or "failed".
type WebhookResult struct {
	Status              string
	DeliveryID          string
	RunID               string
	EventKey            string
	EventSummary        string
	Reason              string
	RouteOutcome        string
	RouteReason         string
	RouteTarget         string
	RouteWorkstreamID   string
	RouteAgentSessionID string
}

func (s *Scheduler) webhookCtx() context.Context {
	s.mu.Lock()
	ctx := s.runCtx
	s.mu.Unlock()
	if ctx != nil {
		return ctx
	}
	return s.baseCtx
}

// WebhookSecret returns the stored webhook secret for id without generating
// one; an Automation without a secret is ErrNotWebhook.
func (s *Scheduler) WebhookSecret(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.store.Get(id)
	if err != nil {
		return "", err
	}
	if !a.IsWebhook() {
		return "", ErrNotWebhook
	}
	secret, err := s.store.WebhookSecret(id)
	if err != nil {
		return "", err
	}
	if secret == "" {
		return "", ErrNotWebhook
	}
	return secret, nil
}

// RotateWebhookSecret replaces the webhook secret for id.
func (s *Scheduler) RotateWebhookSecret(id string) (string, error) {
	s.mu.Lock()
	a, err := s.store.Get(id)
	if err != nil {
		s.unlock(false)
		return "", err
	}
	if !a.IsWebhook() {
		s.unlock(false)
		return "", ErrNotWebhook
	}
	secret, err := s.store.RotateWebhookSecret(id)
	s.unlock(err == nil)
	return secret, err
}

// TriggerWebhook admits a verified, relevant webhook event for Automation id.
func (s *Scheduler) TriggerWebhook(id string, ev automations.WebhookEvent) (WebhookResult, error) {
	return s.TriggerWebhookContext(context.Background(), id, ev)
}

// TriggerWebhookContext admits a verified, relevant webhook event for
// Automation id without a raw body (compatibility for callers that only
// have the normalized event). New admissions use TriggerWebhookBody.
func (s *Scheduler) TriggerWebhookContext(ctx context.Context, id string, ev automations.WebhookEvent) (WebhookResult, error) {
	return s.TriggerWebhookBody(ctx, id, ev, nil)
}

// TriggerWebhookBody admits a verified, relevant webhook event for
// Automation id: applying payloadRegex to the first 1 MiB, deduplicating by
// EventKey or a body hash for events without one, enforcing maxRunsPerHour,
// coalescing pending code-update events for the same PRKey, enforcing
// MaxConcurrency and queue bounds, and launching the run asynchronously
// under s.wg so Close() waits for all in-flight starts. An Automation with a
// target Session delivers into it instead of starting a run.
func (s *Scheduler) TriggerWebhookBody(ctx context.Context, id string, ev automations.WebhookEvent, body []byte) (WebhookResult, error) {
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
	if a.IsRoute() {
		s.unlock(false)
		return s.triggerRouteWebhook(ctx, id, ev, body)
	}
	base := WebhookResult{EventKey: ev.EventKey, EventSummary: ev.Summary}
	now := s.cfg.Now()
	hasBody := body != nil
	bodyHash := ""
	if ev.EventKey == "" && hasBody {
		bodyHash = automations.BodyHash(body)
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
			s.saveDeliveryLocked(id, d)
			s.markWebhookRecordedLocked(id, ev.EventKey, bodyHash, hasBody)
			s.unlock(true)
			base.Status, base.Reason, base.DeliveryID = string(d.Status), d.Reason, d.ID
			return base, nil
		}
		if !re.Match(webhookRegexBody(body)) {
			d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliveryFiltered, "payload did not match the filter", ev.EventKey, ev.Summary)
			return record(d), nil
		}
	}
	if !automations.LegacyWebhookRelevant(ev) {
		d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliverySkipped, "event is not enabled for this automation", ev.EventKey, ev.Summary)
		return record(d), nil
	}
	routeOutcome, routeReason, routeTarget, routeWorkstreamID, routeAgentSessionID := "", "", "", "", ""
	applyRoute := func(d *automations.Delivery) {
		if routeOutcome == "" {
			return
		}
		d.RouteOutcome, d.RouteReason, d.RouteTarget = routeOutcome, routeReason, routeTarget
		d.RouteWorkstreamID, d.RouteAgentSessionID = routeWorkstreamID, routeAgentSessionID
	}
	if a.OwnedOnly {
		// Ownership resolution scans Tasks and may write ownership.json. Do it
		// outside Scheduler's global lock; re-read the Automation afterwards
		// so close/delete/config changes during resolution stay safe.
		s.unlock(false)
		decision := ownership.Decision{Reason: ownership.ReasonOwnershipUnavailable}
		if s.cfg.Ownership != nil {
			decision = s.cfg.Ownership(ctx, ev)
		} else if s.cfg.Route != nil {
			decision = s.cfg.Route.OwnershipFor(ctx, ev)
		}
		s.mu.Lock()
		if s.stopped {
			s.unlock(false)
			return WebhookResult{}, ErrUnavailable
		}
		a, err = s.store.Get(id)
		if err != nil {
			s.unlock(false)
			return WebhookResult{}, err
		}
		if !a.IsWebhook() {
			s.unlock(false)
			return WebhookResult{}, ErrNotWebhook
		}
		if a.OwnedOnly {
			targetWS := s.targetWorkstream(a.TargetSessionID)
			owned := decision.Matched && targetWS != "" && decision.WorkstreamID == targetWS
			reason := decision.Reason
			if reason == "" {
				if decision.Matched {
					reason = ownership.ReasonPROwner
				} else {
					reason = ownership.ReasonNotOwned
				}
			}
			if !owned {
				if decision.Matched && decision.WorkstreamID != targetWS {
					reason = ownership.ReasonNotOwned
				}
				d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliveryFiltered, ownershipFilteredReason(reason), ev.EventKey, ev.Summary)
				d.RouteOutcome, d.RouteReason = "filtered", reason
				return record(d), nil
			}
			routeOutcome, routeReason = "routed", reason
			routeWorkstreamID, routeAgentSessionID = decision.WorkstreamID, decision.AgentSessionID
			routeTarget = routeTargetText(decision)
		}
	}
	if ev.EventKey != "" && s.isSeenLocked(id, ev.EventKey) {
		d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliveryDeduped, "event already processed", ev.EventKey, ev.Summary)
		applyRoute(&d)
		return record(d), nil
	}
	if ev.EventKey == "" && bodyHash != "" && s.isRecentBodyLocked(id, bodyHash) {
		d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliveryDeduped, "duplicate payload", ev.EventKey, ev.Summary)
		applyRoute(&d)
		return record(d), nil
	}
	if a.MaxRunsPerHour > 0 && s.hourCountLocked(id, now) >= a.MaxRunsPerHour {
		d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliveryRateCapped, "hourly limit reached", ev.EventKey, ev.Summary)
		applyRoute(&d)
		return record(d), nil
	}
	if a.MaxRunsPerDay > 0 && s.dayCountLocked(id, now) >= a.MaxRunsPerDay {
		d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliveryRateCapped, "daily limit reached", ev.EventKey, ev.Summary)
		applyRoute(&d)
		return record(d), nil
	}
	if a.Paused {
		d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliverySkipped, "automation is paused", ev.EventKey, ev.Summary)
		applyRoute(&d)
		return record(d), nil
	}
	if a.TargetsSession() {
		d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliveryQueued, "", ev.EventKey, ev.Summary)
		applyRoute(&d)
		if !s.beginWorkLocked() {
			s.unlock(false)
			return WebhookResult{}, ErrUnavailable
		}
		s.saveDeliveryLocked(id, d)
		s.incrementHourLocked(id, now)
		s.incrementDayLocked(id, now)
		s.unlock(false)
		defer s.wg.Done()
		evCopy := ev
		return s.deliverTarget(ctx, a, d, &evCopy, bodyHash, hasBody), nil
	}
	limit := a.EffectiveConcurrency()
	samePRBusy := ev.PRKey != "" && s.hasActivePRLocked(id, ev.PRKey)
	if samePRBusy || len(s.active[id]) >= limit {
		if !s.willQueueLocked(id, ev) {
			s.unlock(false)
			return WebhookResult{}, ErrWebhookQueueFull
		}
		s.supersedePendingLocked(id, ev)
		d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliveryQueued, "", ev.EventKey, ev.Summary)
		applyRoute(&d)
		s.saveDeliveryLocked(id, d)
		s.enqueuePendingLocked(id, pendingWebhook{ev: ev, deliveryID: d.ID})
		s.incrementHourLocked(id, now)
		s.incrementDayLocked(id, now)
		s.markWebhookRecordedLocked(id, ev.EventKey, bodyHash, hasBody)
		s.unlock(true)
		base.Status, base.DeliveryID = string(d.Status), d.ID
		return base, nil
	}
	act := s.beginWebhookLocked(a, ev, 0, now, "")
	d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliveryDispatched, "", ev.EventKey, ev.Summary)
	applyRoute(&d)
	d.RunID = act.run.RunID
	act.deliveryID = d.ID
	s.saveDeliveryLocked(id, d)
	s.incrementHourLocked(id, now)
	s.incrementDayLocked(id, now)
	s.markWebhookRecordedLocked(id, ev.EventKey, bodyHash, hasBody)
	runID := act.run.RunID
	// Register with s.wg before unlocking so Close() cannot return while this start is pending.
	s.wg.Add(1)
	s.unlock(true)
	go func() {
		defer s.wg.Done()
		_, _ = s.start(s.webhookCtx(), a, act, time.Time{})
	}()
	base.Status, base.RunID, base.DeliveryID = string(d.Status), runID, d.ID
	return base, nil
}

func ownershipFilteredReason(reason string) string {
	switch reason {
	case ownership.ReasonNotOwned:
		return "not owned by this Workstream"
	case ownership.ReasonAmbiguousPROwner:
		return "ambiguous PR owner"
	case ownership.ReasonAmbiguousBranchOwner:
		return "ambiguous branch owner"
	case ownership.ReasonWorkstreamArchived:
		return "workstream is archived"
	case ownership.ReasonOwnershipUnavailable:
		return "ownership index is not available"
	case "":
		return "not owned by this Workstream"
	}
	return reason
}

func routeTargetText(d ownership.Decision) string {
	ws := strings.TrimSpace(d.WorkstreamName)
	if ws == "" {
		ws = strings.TrimSpace(d.WorkstreamID)
	}
	if ws == "" {
		return ""
	}
	agent := strings.TrimSpace(d.AgentName)
	if agent == "" {
		if d.AgentSessionID != "" {
			agent = d.AgentSessionID
		} else {
			agent = "orchestrator"
		}
	}
	return cleanRoutePart(ws) + "/" + cleanRoutePart(agent)
}

func cleanRoutePart(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > 60 {
		r = r[:60]
	}
	return string(r)
}

// webhookRegexBody is the first 1 MiB of body used by payloadRegex,
// backed up to a UTF-8 rune boundary when the limit splits a multi-byte rune.
func webhookRegexBody(body []byte) []byte {
	if len(body) <= automations.WebhookRegexLimit {
		return body
	}
	n := automations.WebhookRegexLimit
	for n > 0 && automations.WebhookRegexLimit-n < 3 && !utf8.RuneStart(body[n]) {
		n--
	}
	return body[:n]
}

// willQueueLocked reports whether ev can join the pending queue: a
// coalesceable event may replace the one for its PRKey. s.mu is held.
func (s *Scheduler) willQueueLocked(id string, ev automations.WebhookEvent) bool {
	q := s.pending[id]
	if ev.Coalesceable() {
		for i := range q {
			if q[i].ev.Coalesceable() && q[i].ev.PRKey == ev.PRKey {
				return true
			}
		}
	}
	return len(q) < maxPendingWebhooks
}

// supersedePendingLocked marks the delivery of a pending code-update event
// that ev replaces; s.mu is held.
func (s *Scheduler) supersedePendingLocked(id string, ev automations.WebhookEvent) {
	if !ev.Coalesceable() {
		return
	}
	for i := range s.pending[id] {
		old := s.pending[id][i]
		if old.ev.Coalesceable() && old.ev.PRKey == ev.PRKey && old.deliveryID != "" {
			s.updateDeliveryLocked(id, old.deliveryID, string(automations.DeliverySkipped), "superseded by a newer push", "", "")
		}
	}
}

func (s *Scheduler) beginWebhookLocked(a automations.Automation, ev automations.WebhookEvent, retryCount int, now time.Time, deliveryID string) *active {
	prompt := a.Prompt
	if header := ev.PromptHeader(); header != "" {
		prompt = header + "\n" + a.Prompt
	}
	var resumeID, resumePrompt string
	if ev.PRKey != "" {
		cwd := a.WorkingDirectory
		if cwd == "" {
			cwd = s.store.Folder(a.ID)
		}
		if ps, ok := s.ensurePRSessionsLoadedLocked(a.ID)[ev.PRKey]; ok &&
			ps.SessionID != "" &&
			ps.Model == a.Model &&
			ps.Cwd == cwd &&
			ps.Autonomy == a.Autonomy {
			resumeID = ps.SessionID
			resumePrompt = ev.FollowUpPrompt()
		}
	}
	act := &active{
		run: automations.Run{
			RunID:        uuid.NewString(),
			AutomationID: a.ID,
			Trigger:      automations.TriggerWebhook,
			Status:       automations.RunRunning,
			StartedAt:    now,
			EventKey:     ev.EventKey,
			EventSummary: ev.Summary,
		},
		ev:              ev,
		prKey:           ev.PRKey,
		prompt:          prompt,
		resumeSessionID: resumeID,
		resumePrompt:    resumePrompt,
		retryCount:      retryCount,
		deliveryID:      deliveryID,
	}
	s.active[a.ID] = append(s.active[a.ID], act)
	return act
}

func (s *Scheduler) ensurePRSessionsLoadedLocked(id string) map[string]automations.PRSession {
	if m, ok := s.prSessions[id]; ok {
		return m
	}
	m, err := s.store.PRSessions(id)
	if err != nil {
		s.logf("automations: pr sessions of %s: %v", id, err)
	}
	if m == nil {
		m = map[string]automations.PRSession{}
	}
	s.prSessions[id] = m
	return m
}

func (s *Scheduler) markPRSessionLocked(id, prKey string, ps automations.PRSession) {
	if prKey == "" || ps.SessionID == "" {
		return
	}
	m := s.ensurePRSessionsLoadedLocked(id)
	m[prKey] = ps
	if err := s.store.SavePRSessions(id, m); err != nil {
		s.logf("automations: save pr sessions of %s: %v", id, err)
	}
}

func (s *Scheduler) ensureSeenLoadedLocked(id string) []string {
	if keys, ok := s.seen[id]; ok {
		return keys
	}
	keys, err := s.store.SeenEvents(id)
	if err != nil {
		s.logf("automations: seen events of %s: %v", id, err)
	}
	if keys == nil {
		keys = []string{}
	}
	s.seen[id] = keys
	return keys
}

func (s *Scheduler) isSeenLocked(id, key string) bool {
	if key == "" {
		return false
	}
	if slices.Contains(s.ensureSeenLoadedLocked(id), key) {
		return true
	}
	for _, act := range s.active[id] {
		if act.run.EventKey == key {
			return true
		}
	}
	for _, item := range s.pending[id] {
		if item.ev.EventKey == key {
			return true
		}
	}
	return false
}

func (s *Scheduler) markSeenLocked(id, key string) {
	if key == "" {
		return
	}
	keys := s.ensureSeenLoadedLocked(id)
	if slices.Contains(keys, key) {
		return
	}
	keys = append(keys, key)
	if len(keys) > automations.MaxSeenEvents {
		keys = keys[len(keys)-automations.MaxSeenEvents:]
	}
	s.seen[id] = keys
	if err := s.store.SaveSeenEvents(id, keys); err != nil {
		s.logf("automations: save seen events of %s: %v", id, err)
	}
}

func (s *Scheduler) hasActivePRLocked(id, prKey string) bool {
	for _, act := range s.active[id] {
		if act.prKey == prKey {
			return true
		}
	}
	return false
}

// enqueuePendingLocked queues item for id. Only coalesceable code-update events
// for the same PRKey replace an existing queued code-update event; explicit
// comment triggers are preserved independently. Returns false when at capacity.
func (s *Scheduler) enqueuePendingLocked(id string, item pendingWebhook) bool {
	q := s.pending[id]
	if item.ev.Coalesceable() {
		for i := range q {
			if q[i].ev.Coalesceable() && q[i].ev.PRKey == item.ev.PRKey {
				q[i] = item
				s.pending[id] = q
				return true
			}
		}
	}
	if len(q) >= maxPendingWebhooks {
		return false
	}
	s.pending[id] = append(q, item)
	return true
}

// requeueRetryLocked puts an already-admitted webhook event back in the queue
// with a backoff timestamp after ErrUnavailable, unless a newer push for the
// same PR is already queued.
func (s *Scheduler) requeueRetryLocked(id string, item pendingWebhook) {
	q := s.pending[id]
	if item.ev.Coalesceable() {
		for _, existing := range q {
			if existing.ev.Coalesceable() && existing.ev.PRKey == item.ev.PRKey {
				s.updateDeliveryLocked(id, item.deliveryID, string(automations.DeliverySkipped), "superseded by a newer push", "", "")
				return
			}
		}
	}
	if len(q) >= maxPendingWebhooks {
		s.logf("automations: webhook retry queue full for %s; dropping %s", id, item.ev.EventKey)
		s.updateDeliveryLocked(id, item.deliveryID, string(automations.DeliveryFailed), "webhook queue is full", "", "")
		return
	}
	s.pending[id] = append(q, item)
}

func platformCompatible(provider, platform string) bool {
	switch provider {
	case "", automations.WebhookProviderGit:
		return platform == automations.WebhookProviderGitHub || platform == automations.WebhookProviderCodeup
	default:
		return provider == platform
	}
}

func (s *Scheduler) reconcilePendingLocked(old, saved automations.Automation) []queuedStart {
	if !saved.IsWebhook() {
		for _, item := range s.pending[saved.ID] {
			s.updateDeliveryLocked(saved.ID, item.deliveryID, string(automations.DeliverySkipped), "automation no longer accepts webhooks", "", "")
		}
		delete(s.pending, saved.ID)
		return nil
	}
	if old.WebhookProvider != saved.WebhookProvider {
		if q := s.pending[saved.ID]; len(q) > 0 {
			var kept []pendingWebhook
			for _, item := range q {
				if platformCompatible(saved.WebhookProvider, item.ev.Platform) {
					kept = append(kept, item)
				} else {
					s.updateDeliveryLocked(saved.ID, item.deliveryID, string(automations.DeliverySkipped), "provider changed", "", "")
				}
			}
			if len(kept) == 0 {
				delete(s.pending, saved.ID)
			} else {
				s.pending[saved.ID] = kept
			}
		}
	}
	if saved.Paused {
		return nil
	}
	return s.drainPendingLocked(saved.ID)
}

func (s *Scheduler) drainPendingLocked(id string) []queuedStart {
	if s.stopped {
		return nil
	}
	q := s.pending[id]
	if len(q) == 0 {
		return nil
	}
	a, err := s.store.Get(id)
	if err != nil {
		if errors.Is(err, automations.ErrNotFound) {
			delete(s.pending, id)
		}
		return nil
	}
	if !a.IsWebhook() {
		for _, item := range q {
			s.updateDeliveryLocked(id, item.deliveryID, string(automations.DeliverySkipped), "automation no longer accepts webhooks", "", "")
		}
		delete(s.pending, id)
		return nil
	}
	// Preserve pending items while paused so resuming runs them deterministically.
	if a.Paused {
		return nil
	}
	if a.TargetsSession() {
		delete(s.pending, id)
		for _, item := range q {
			s.updateDeliveryLocked(id, item.deliveryID, string(automations.DeliverySkipped), "automation now delivers to a session", "", "")
		}
		return nil
	}
	// Detach before checking isSeenLocked so queued items do not match themselves.
	delete(s.pending, id)
	limit := a.EffectiveConcurrency()
	now := s.cfg.Now()
	var out []queuedStart
	var kept []pendingWebhook
	for _, item := range q {
		if !item.notBefore.IsZero() && item.notBefore.After(now) {
			kept = append(kept, item)
			continue
		}
		if len(s.active[id]) >= limit || (item.ev.PRKey != "" && s.hasActivePRLocked(id, item.ev.PRKey)) {
			kept = append(kept, item)
			continue
		}
		// Queued events were marked seen on admission; do not re-check here.
		act := s.beginWebhookLocked(a, item.ev, item.retryCount, now, item.deliveryID)
		out = append(out, queuedStart{a: a, act: act})
	}
	if len(kept) > 0 {
		s.pending[id] = kept
	}
	if len(out) > 0 {
		s.wg.Add(len(out))
	}
	return out
}

func (s *Scheduler) launchQueued(starts []queuedStart) {
	if len(starts) == 0 {
		return
	}
	ctx := s.webhookCtx()
	for _, q := range starts {
		go func() {
			defer s.wg.Done()
			_, _ = s.start(ctx, q.a, q.act, time.Time{})
		}()
	}
}

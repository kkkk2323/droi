package automationwork

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
)

// ErrTargetAutomation refuses RunNow for an Automation that delivers into
// an existing Session; DeliverNow does that instead.
var ErrTargetAutomation = errors.New("this automation delivers to an existing session; use deliver")

// maxWebhookPerMinute bounds authenticated webhook requests per Automation.
const maxWebhookPerMinute = 60

// deliveryRetryWait is the wait before a delivery whose Daemon was
// unreachable is tried again; tests shorten it.
var deliveryRetryWait = time.Minute

// EventDelivery is one event or prompt to deliver into an existing Session.
type EventDelivery struct {
	DeliveryID      string
	TargetSessionID string
	// Mode is "wake" (the default) or "notice".
	Mode       string
	WakeText   string
	NoticeText string
	// OnStatus reports queued, dispatched, skipped and failed; it must not
	// block and is never called with the Scheduler's lock held by the caller.
	OnStatus func(status, reason, sessionID string)
}

// SessionDeliverer delivers into an existing Session. hostrun wires it to
// the Workstreams' Coordinator.
type SessionDeliverer interface {
	DeliverEvent(ctx context.Context, d EventDelivery) (status, reason string)
}

// deliveryRecorded reports whether status is an admitted or final state
// that marks the event as seen.
func deliveryRecorded(status string) bool {
	switch automations.DeliveryStatus(status) {
	case automations.DeliveryQueued, automations.DeliveryDispatched, automations.DeliveryFailed:
		return true
	}
	return false
}

// newDeliveryLocked builds a delivery record for a; s.mu is held.
func (s *Scheduler) newDeliveryLocked(a automations.Automation, trigger automations.Trigger, status automations.DeliveryStatus, reason, eventKey, summary string) automations.Delivery {
	return automations.Delivery{
		ID:              "d_" + uuid.NewString(),
		At:              s.cfg.Now(),
		Trigger:         trigger,
		Status:          status,
		Reason:          reason,
		EventKey:        eventKey,
		Summary:         summary,
		TargetSessionID: a.TargetSessionID,
		Mode:            a.EffectiveDeliveryMode(),
	}
}

// saveDeliveryLocked writes d; s.mu is held.
func (s *Scheduler) saveDeliveryLocked(id string, d automations.Delivery) {
	if err := s.store.SaveDelivery(id, d, s.cfg.Now()); err != nil {
		s.logf("automations: delivery %s of %s: %v", d.ID, id, err)
	}
}

// updateDelivery updates one delivery record by id; it takes s.mu itself
// and is safe as a SessionDeliverer callback.
func (s *Scheduler) updateDelivery(id, deliveryID, status, reason, sessionID, runID string) {
	if deliveryID == "" {
		return
	}
	s.mu.Lock()
	changed := s.updateDeliveryLocked(id, deliveryID, status, reason, sessionID, runID)
	s.unlock(changed)
}

// updateDeliveryLocked updates one delivery record; s.mu is held. A closed
// Scheduler ignores late async OnStatus callbacks so nothing is written
// after Close has returned.
func (s *Scheduler) updateDeliveryLocked(id, deliveryID, status, reason, sessionID, runID string) bool {
	if deliveryID == "" || s.closed {
		return false
	}
	list, err := s.store.Deliveries(id)
	if err != nil {
		s.logf("automations: deliveries of %s: %v", id, err)
		return false
	}
	i := slices.IndexFunc(list, func(d automations.Delivery) bool { return d.ID == deliveryID })
	if i < 0 {
		return false
	}
	d := list[i]
	oldStatus := d.Status
	statusChanged := false
	if status != "" {
		next := automations.DeliveryStatus(status)
		// A finished delivery never changes again: a late synchronous return
		// must not undo an OnStatus that already finished it.
		if !deliveryFinished(d.Status) || d.Status == next {
			statusChanged = d.Status != next
			d.Status = next
			d.Reason = reason
		}
	}
	if sessionID != "" {
		d.SessionID = sessionID
	}
	if runID != "" {
		d.RunID = runID
	}
	s.saveDeliveryLocked(id, d)
	changed := false
	// Target deliveries are the automation's own outcome; new-session runs
	// count their RunFailed once through noteRunOutcomeLocked instead.
	// Repository router failures isolate per target Workstream and never
	// auto-pause the whole router.
	if statusChanged && oldStatus != d.Status && d.Trigger != automations.TriggerTest {
		routeRouter := false
		if d.RouteOutcome == "routed" && d.RouteWorkstreamID != "" {
			if a, err := s.store.Get(id); err == nil {
				routeRouter = a.IsRoute()
			}
		}
		if routeRouter {
			switch d.Status {
			case automations.DeliveryDispatched:
				s.noteRouteTargetSuccessLocked(id, d.RouteWorkstreamID)
				changed = true
			case automations.DeliveryFailed:
				// host_stopped and daemon_unavailable are Host/Daemon-wide
				// conditions, not failures of this target Workstream.
				if d.Reason != "host_stopped" && d.Reason != "daemon_unavailable" {
					s.noteRouteTargetFailureLocked(id, d.RouteWorkstreamID, s.cfg.Now())
					changed = true
				}
			}
		} else if d.TargetSessionID != "" {
			switch d.Status {
			case automations.DeliveryDispatched:
				s.clearFailuresLocked(id)
				changed = true
			case automations.DeliveryFailed:
				if d.Reason != "host_stopped" {
					s.noteFailureLocked(id)
					changed = true
				}
			}
		}
	}
	return changed
}

// deliveryFinished reports whether status is a final delivery state.
func deliveryFinished(st automations.DeliveryStatus) bool {
	return st != "" && st != automations.DeliveryQueued
}

// deliveryTracker keeps the latest OnStatus reported for a delivery, safe
// for the Coordinator's delivery loop to call while DeliverEvent runs.
type deliveryTracker struct {
	mu      sync.Mutex
	status  string
	reason  string
	session string
}

func (t *deliveryTracker) set(status, reason, session string) {
	t.mu.Lock()
	if status != "" {
		t.status, t.reason = status, reason
	}
	if session != "" {
		t.session = session
	}
	t.mu.Unlock()
}

func (t *deliveryTracker) get() (status, reason, session string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.status, t.reason, t.session
}

// RecordWebhookSkipped records a webhook event the parser ignored on purpose.
func (s *Scheduler) RecordWebhookSkipped(id, reason, summary string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	a, err := s.store.Get(id)
	if err != nil {
		return
	}
	d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliverySkipped, reason, "", summary)
	s.saveDeliveryLocked(id, d)
}

// RecordWebhookFailed records a webhook delivery that failed after a
// successful verification, such as a provider parse panic. A final failed
// delivery records its event key or body hash for deduplication.
func (s *Scheduler) RecordWebhookFailed(id, reason, summary, eventKey string, body []byte) {
	s.mu.Lock()
	if s.closed {
		s.unlock(false)
		return
	}
	a, err := s.store.Get(id)
	if err != nil {
		s.unlock(false)
		return
	}
	d := s.newDeliveryLocked(a, automations.TriggerWebhook, automations.DeliveryFailed, reason, eventKey, summary)
	s.saveDeliveryLocked(id, d)
	hasBody := body != nil
	bodyHash := ""
	if eventKey == "" && hasBody {
		bodyHash = automations.BodyHash(body)
	}
	s.markWebhookRecordedLocked(id, eventKey, bodyHash, hasBody)
	s.unlock(true)
}

// AllowWebhook is the authenticated per-Automation limit: 60 requests a
// minute, counted on the Scheduler's clock.
func (s *Scheduler) AllowWebhook(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.cfg.Now()
	cutoff := now.Add(-time.Minute)
	ts := s.webhookTimes[id]
	keep := ts[:0]
	for _, t := range ts {
		if t.After(cutoff) {
			keep = append(keep, t)
		}
	}
	if len(keep) >= maxWebhookPerMinute {
		s.webhookTimes[id] = keep
		return false
	}
	s.webhookTimes[id] = append(keep, now)
	return true
}

// failLeftoverDeliveries marks deliveries left queued by an earlier process
// as failed; s.mu is held.
func (s *Scheduler) failLeftoverDeliveries() {
	list, err := s.store.List()
	if err != nil {
		s.logf("automations: %v", err)
		return
	}
	now := s.cfg.Now()
	for _, a := range list {
		ds, err := s.store.Deliveries(a.ID)
		if err != nil {
			s.logf("automations: deliveries of %s: %v", a.ID, err)
			continue
		}
		for _, d := range ds {
			if d.Status != automations.DeliveryQueued {
				continue
			}
			d.Status, d.Reason = automations.DeliveryFailed, "host_stopped"
			if err := s.store.SaveDelivery(a.ID, d, now); err != nil {
				s.logf("automations: delivery %s of %s: %v", d.ID, a.ID, err)
			}
		}
	}
}

// deliveryTexts are the wake and notice texts for a delivery into an
// existing Session. An event's text carries the Host's [Event ...] header
// (no summary) and the untrusted block; a schedule's text is the prompt.
func (s *Scheduler) deliveryTexts(a automations.Automation, ev *automations.WebhookEvent) (wake, notice string) {
	if ev == nil {
		wake = a.Prompt
		notice = s.scheduleNotice(a)
		return wake, notice
	}
	wake = automations.EventHeader(a.Name, a.ID) + "\n" + ev.PromptHeader() + "\n" + a.Prompt
	notice = automations.NoticeText(a.Name, ev.Summary)
	return wake, notice
}

func (s *Scheduler) scheduleNotice(a automations.Automation) string {
	detail := strings.TrimSpace(a.Schedule)
	if _, loc, err := s.schedule(a); err == nil {
		_, off := s.cfg.Now().In(loc).Zone()
		detail = automations.Describe(a.Schedule, off)
	}
	return automations.AutomationNotice(a.Name, detail)
}

// deliverTarget sends one delivery into a.targetSessionId through the
// Coordinator and updates its record. It never holds s.mu across the call.
func (s *Scheduler) deliverTarget(ctx context.Context, a automations.Automation, d automations.Delivery, ev *automations.WebhookEvent, bodyHash string, hasBody bool) WebhookResult {
	return s.deliverTargetAttempt(ctx, a, d, ev, bodyHash, hasBody, 0)
}

func (s *Scheduler) deliverTargetAttempt(ctx context.Context, a automations.Automation, d automations.Delivery, ev *automations.WebhookEvent, bodyHash string, hasBody bool, attempt int) WebhookResult {
	base := WebhookResult{
		DeliveryID: d.ID, EventSummary: d.Summary,
		RouteOutcome: d.RouteOutcome, RouteReason: d.RouteReason, RouteTarget: d.RouteTarget,
		RouteWorkstreamID: d.RouteWorkstreamID, RouteAgentSessionID: d.RouteAgentSessionID,
	}
	if ev != nil {
		base.EventKey, base.EventSummary = ev.EventKey, ev.Summary
	}
	deliverer := s.cfg.Deliver
	if deliverer == nil {
		s.updateDelivery(a.ID, d.ID, string(automations.DeliveryFailed), "session delivery is not available", "", "")
		if ev != nil {
			s.mu.Lock()
			s.markWebhookRecordedLocked(a.ID, ev.EventKey, bodyHash, hasBody)
			s.unlock(true)
		}
		base.Status, base.Reason = string(automations.DeliveryFailed), "session delivery is not available"
		return base
	}
	// Close cancels an in-flight delivery with the Scheduler.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(s.baseCtx, cancel)
	defer stop()
	wake, notice := s.deliveryTexts(a, ev)
	target := d.TargetSessionID
	if target == "" {
		target = a.TargetSessionID
	}
	mode := d.Mode
	if mode == "" {
		mode = a.EffectiveDeliveryMode()
	}
	var tracker deliveryTracker
	req := EventDelivery{
		DeliveryID: d.ID, TargetSessionID: target, Mode: mode,
		WakeText: wake, NoticeText: notice,
		OnStatus: func(status, reason, sessionID string) {
			tracker.set(status, reason, sessionID)
			s.updateDelivery(a.ID, d.ID, status, reason, sessionID, "")
		},
	}
	status, reason := deliverer.DeliverEvent(ctx, req)
	lastStatus, lastReason, lastSession := tracker.get()
	if status == "" {
		status, reason = lastStatus, lastReason
	}
	// An OnStatus that already finished the delivery wins over a queued
	// return that arrived later.
	if lastStatus != "" && deliveryFinished(automations.DeliveryStatus(lastStatus)) && !deliveryFinished(automations.DeliveryStatus(status)) {
		status, reason = lastStatus, lastReason
	}
	if status == "" {
		status, reason = string(automations.DeliveryFailed), "session delivery returned no status"
	}
	// OnStatus may not have fired, as when no Coordinator is up yet; keep
	// the record in step with the status returned.
	s.updateDelivery(a.ID, d.ID, status, reason, lastSession, "")
	if deliveryRecorded(status) && ev != nil && d.Trigger != automations.TriggerTest {
		s.mu.Lock()
		s.markWebhookRecordedLocked(a.ID, ev.EventKey, bodyHash, hasBody)
		s.unlock(true)
	}
	if status == string(automations.DeliveryQueued) && reason == "daemon_unavailable" {
		if attempt < maxWebhookUnavailableRetries {
			s.retryDelivery(a, d, ev, bodyHash, hasBody, attempt+1)
		} else {
			status, reason = string(automations.DeliveryFailed), "daemon_unavailable"
			s.updateDelivery(a.ID, d.ID, status, reason, "", "")
		}
	}
	base.Status, base.Reason = status, reason
	return base
}

// retryDelivery tries a delivery whose Daemon was unreachable after a
// minute; Close stops it and waits for it.
func (s *Scheduler) retryDelivery(a automations.Automation, d automations.Delivery, ev *automations.WebhookEvent, bodyHash string, hasBody bool, attempt int) {
	if !s.beginWork() {
		s.updateDelivery(a.ID, d.ID, string(automations.DeliveryFailed), "host_stopped", "", "")
		return
	}
	go func() {
		defer s.wg.Done()
		timer := time.NewTimer(deliveryRetryWait)
		defer timer.Stop()
		select {
		case <-s.baseCtx.Done():
			s.updateDelivery(a.ID, d.ID, string(automations.DeliveryFailed), "host_stopped", "", "")
			return
		case <-timer.C:
		}
		s.mu.Lock()
		stopped := s.stopped
		s.mu.Unlock()
		if stopped {
			s.updateDelivery(a.ID, d.ID, string(automations.DeliveryFailed), "host_stopped", "", "")
			return
		}
		s.deliverTargetAttempt(s.baseCtx, a, d, ev, bodyHash, hasBody, attempt)
	}()
}

// DeliverNow delivers a target Automation once, paused or not, and answers
// its delivery record.
func (s *Scheduler) DeliverNow(ctx context.Context, id string) (automations.Delivery, error) {
	s.mu.Lock()
	a, err := s.store.Get(id)
	if err != nil {
		s.unlock(false)
		return automations.Delivery{}, err
	}
	if a.IsRoute() {
		s.unlock(false)
		return automations.Delivery{}, ErrRouteAutomation
	}
	if !a.TargetsSession() {
		s.unlock(false)
		return automations.Delivery{}, ErrTargetAutomation
	}
	d := s.newDeliveryLocked(a, automations.TriggerManual, automations.DeliveryQueued, "", "", "")
	if !s.beginWorkLocked() {
		s.unlock(false)
		return automations.Delivery{}, ErrUnavailable
	}
	s.saveDeliveryLocked(id, d)
	s.unlock(true)
	defer s.wg.Done()
	s.deliverTarget(ctx, a, d, nil, "", false)
	s.mu.Lock()
	list, _ := s.store.Deliveries(id)
	s.unlock(false)
	for _, x := range list {
		if x.ID == d.ID {
			return x, nil
		}
	}
	return d, nil
}

// TestDeliveryPayload is the synthetic webhook body a test delivery runs
// through payloadRegex and the delivery pipeline.
var TestDeliveryPayload = []byte(`{"event":"test","message":"Droi test event"}`)

// TestDelivery runs one test event for a webhook Automation, skipping its
// signature, deduplication, paused check and hourly/daily caps while still
// applying payloadRegex and the normal delivery path. The delivery record's
// trigger is "test".
func (s *Scheduler) TestDelivery(ctx context.Context, id string) (automations.Delivery, error) {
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
	if a.IsRoute() {
		s.unlock(false)
		return s.testRouteDelivery(ctx, id)
	}
	const summary = "Test event"
	if a.PayloadRegex != "" {
		re, cerr := s.webhookRegexpLocked(a)
		if cerr != nil {
			d := s.newDeliveryLocked(a, automations.TriggerTest, automations.DeliveryFailed, "invalid payload regex", "", summary)
			s.saveDeliveryLocked(id, d)
			s.unlock(true)
			return d, nil
		}
		if !re.Match(webhookRegexBody(TestDeliveryPayload)) {
			d := s.newDeliveryLocked(a, automations.TriggerTest, automations.DeliveryFiltered, "payload did not match the filter", "", summary)
			s.saveDeliveryLocked(id, d)
			s.unlock(true)
			return d, nil
		}
	}
	ev := automations.WebhookEvent{
		Platform: "test", EventType: "test", Action: "test", Summary: summary,
		RawPayload: string(TestDeliveryPayload),
	}
	now := s.cfg.Now()
	if a.TargetsSession() {
		d := s.newDeliveryLocked(a, automations.TriggerTest, automations.DeliveryQueued, "", "", summary)
		if !s.beginWorkLocked() {
			s.unlock(false)
			return automations.Delivery{}, ErrUnavailable
		}
		s.saveDeliveryLocked(id, d)
		s.unlock(true)
		defer s.wg.Done()
		evCopy := ev
		s.deliverTarget(ctx, a, d, &evCopy, "", false)
		s.mu.Lock()
		list, _ := s.store.Deliveries(id)
		s.unlock(false)
		for _, x := range list {
			if x.ID == d.ID {
				return x, nil
			}
		}
		return d, nil
	}
	if len(s.active[id]) >= a.EffectiveConcurrency() {
		s.unlock(false)
		return automations.Delivery{}, ErrRunning
	}
	act := s.beginWebhookLocked(a, ev, 0, now, "")
	act.run.Trigger = automations.TriggerTest
	d := s.newDeliveryLocked(a, automations.TriggerTest, automations.DeliveryDispatched, "", "", summary)
	d.RunID = act.run.RunID
	act.deliveryID = d.ID
	s.saveDeliveryLocked(id, d)
	s.wg.Add(1)
	s.unlock(true)
	go func() {
		defer s.wg.Done()
		_, _ = s.start(s.webhookCtx(), a, act, time.Time{})
	}()
	return d, nil
}

// PausedAutomation is one Automation PauseByTargets paused.
type PausedAutomation struct {
	ID   string
	Name string
}

// PauseByTargets pauses every active Automation whose target Session id is
// in targets, recording reason in state.json and announcing each through
// Config.AutoPaused. It returns the paused Automations.
func (s *Scheduler) PauseByTargets(targets []string, reason string) []PausedAutomation {
	if len(targets) == 0 {
		return nil
	}
	wanted := make(map[string]bool, len(targets))
	for _, t := range targets {
		if t != "" {
			wanted[t] = true
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	var out []PausedAutomation
	s.mu.Lock()
	list, err := s.store.List()
	if err != nil {
		s.logf("automations: %v", err)
		s.unlock(false)
		return nil
	}
	changed := false
	for _, a := range list {
		if a.Paused || !a.TargetsSession() || !wanted[a.TargetSessionID] {
			continue
		}
		if err := s.store.SetPaused(a.ID, true); err != nil {
			s.logf("automations: pausing %s: %v", a.ID, err)
			continue
		}
		if s.state.PausedReason == nil {
			s.state.PausedReason = map[string]string{}
		}
		s.state.PausedReason[a.ID] = reason
		a.Paused = true
		s.autoPaused = append(s.autoPaused, autoPausedNotice{a: a, reason: reason})
		out = append(out, PausedAutomation{ID: a.ID, Name: a.Name})
		changed = true
	}
	if changed {
		s.saveState()
	}
	s.unlock(changed)
	return out
}

// Deliveries are an Automation's delivery records, newest first, at most
// limit (all when limit is 0 or less).
func (s *Scheduler) Deliveries(id string, limit int) ([]automations.Delivery, error) {
	s.mu.Lock()
	list, err := s.store.Deliveries(id)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	slices.Reverse(list)
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list, nil
}

package automationwork

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
)

func TestRouteTargetFailuresIgnoreDaemonUnavailableAndHostStopped(t *testing.T) {
	for _, reason := range []string{"daemon_unavailable", "host_stopped"} {
		t.Run(reason, func(t *testing.T) {
			now := time.Date(2026, 11, 5, 10, 0, 0, 0, shanghai)
			dir := t.TempDir()
			del := &fakeDeliverer{fn: func(context.Context, EventDelivery) (string, string) {
				return "failed", reason
			}}
			rr := &fakeRouteResolver{decision: RouteDecision{Routed: true, Reason: automations.RouteReasonPROwner, Target: RouteTarget{
				WorkstreamID: "ws-a", WorkstreamName: "Payments", AgentSessionID: "ses-a", AgentName: "API",
				SessionID: "cur-a", Mode: automations.DeliveryModeWake,
			}}}
			s := newRouteTestScheduler(t, dir, &now, del, rr)
			defer s.Close()
			saved, err := s.Save(routeTestAutomation())
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < routeTargetFailureLimit; i++ {
				res, err := s.TriggerWebhook(saved.ID, eventWithKey(i*2+1, fmt.Sprintf("global-fail-%d", i)))
				if err != nil || res.Status != string(automations.DeliveryFailed) {
					t.Fatalf("global failure %d = (%+v, %v)", i, res, err)
				}
			}
			s.mu.Lock()
			cooling := len(s.routeTargetCooldown[saved.ID]) > 0
			failures := len(s.routeTargetFailures[saved.ID]) > 0
			s.mu.Unlock()
			if cooling || failures {
				t.Fatalf("%s counted as target failure: cooling=%v failures=%v", reason, cooling, failures)
			}
			del.mu.Lock()
			del.fn = nil
			del.mu.Unlock()
			res, err := s.TriggerWebhook(saved.ID, eventWithKey(99, "after-global-failure"))
			if err != nil || res.Status != string(automations.DeliveryDispatched) {
				t.Fatalf("delivery after %s = (%+v, %v)", reason, res, err)
			}
		})
	}
}

func TestRoutePausedAndDedupePrecedeTargetCooldown(t *testing.T) {
	now := time.Date(2026, 11, 5, 10, 0, 0, 0, shanghai)
	dir := t.TempDir()
	del := &fakeDeliverer{fn: func(context.Context, EventDelivery) (string, string) {
		return "failed", "target_failed"
	}}
	rr := &fakeRouteResolver{decision: RouteDecision{Routed: true, Reason: automations.RouteReasonPROwner, Target: RouteTarget{
		WorkstreamID: "ws-a", WorkstreamName: "Payments", AgentSessionID: "ses-a", AgentName: "API",
		SessionID: "cur-a", Mode: automations.DeliveryModeWake,
	}}}
	s := newRouteTestScheduler(t, dir, &now, del, rr)
	defer s.Close()
	saved, err := s.Save(routeTestAutomation())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < routeTargetFailureLimit; i++ {
		res, err := s.TriggerWebhook(saved.ID, eventWithKey(i*2+1, fmt.Sprintf("cool-fail-%d", i)))
		if err != nil || res.Status != string(automations.DeliveryFailed) {
			t.Fatalf("failure %d = (%+v, %v)", i, res, err)
		}
	}
	// Replaying an already admitted (failed) event is deduped, not cooled.
	res, err := s.TriggerWebhook(saved.ID, eventWithKey(1, "cool-fail-0"))
	if err != nil || res.Status != string(automations.DeliveryDeduped) || res.RouteOutcome != "routed" {
		t.Fatalf("replay during cooldown = (%+v, %v)", res, err)
	}
	// A paused router is skipped, not reported as target cooling down.
	if err := s.SetPaused(saved.ID, true); err != nil {
		t.Fatal(err)
	}
	res, err = s.TriggerWebhook(saved.ID, eventWithKey(21, "paused-cooling"))
	if err != nil || res.Status != string(automations.DeliverySkipped) || res.Reason != "automation is paused" || res.RouteOutcome != "routed" {
		t.Fatalf("paused during cooldown = (%+v, %v)", res, err)
	}
	if err := s.SetPaused(saved.ID, false); err != nil {
		t.Fatal(err)
	}
	res, err = s.TriggerWebhook(saved.ID, eventWithKey(23, "still-cooling"))
	if err != nil || res.Status != string(automations.DeliveryFiltered) || res.RouteReason != automations.RouteReasonTargetCoolingDown {
		t.Fatalf("unpaused still cooling = (%+v, %v)", res, err)
	}
}

func TestRouteSkippedDeliveryDoesNotWriteSeen(t *testing.T) {
	now := time.Date(2026, 11, 5, 10, 0, 0, 0, shanghai)
	dir := t.TempDir()
	del := &fakeDeliverer{fn: func(context.Context, EventDelivery) (string, string) {
		return "skipped", "target_archived"
	}}
	rr := &fakeRouteResolver{decision: RouteDecision{Routed: true, Reason: automations.RouteReasonPROwner, Target: RouteTarget{
		WorkstreamID: "ws-a", WorkstreamName: "Payments", AgentSessionID: "ses-a", AgentName: "API",
		SessionID: "cur-a", Mode: automations.DeliveryModeWake,
	}}}
	s := newRouteTestScheduler(t, dir, &now, del, rr)
	defer s.Close()
	saved, err := s.Save(routeTestAutomation())
	if err != nil {
		t.Fatal(err)
	}
	ev := eventWithKey(31, "skipped-key")
	res, err := s.TriggerWebhook(saved.ID, ev)
	if err != nil || res.Status != string(automations.DeliverySkipped) || res.Reason != "target_archived" || res.RouteOutcome != "routed" {
		t.Fatalf("skipped delivery = (%+v, %v)", res, err)
	}
	if seen, _ := s.store.SeenEvents(saved.ID); len(seen) != 0 {
		t.Fatalf("skipped delivery wrote seen: %v", seen)
	}
	del.mu.Lock()
	del.fn = nil
	del.mu.Unlock()
	res, err = s.TriggerWebhook(saved.ID, ev)
	if err != nil || res.Status != string(automations.DeliveryDispatched) {
		t.Fatalf("replay after skipped = (%+v, %v)", res, err)
	}
	if seen, _ := s.store.SeenEvents(saved.ID); len(seen) != 1 || seen[0] != "skipped-key" {
		t.Fatalf("admitted replay did not write seen: %v", seen)
	}
	if calls := len(del.calls()); calls != 2 {
		t.Fatalf("deliverer calls = %d, want 2", calls)
	}

	// The same applies to events identified by a body hash.
	evBody := eventWithKey(33, "")
	body := []byte("{\"event\":\"route-skip-body\"}")
	del.mu.Lock()
	del.fn = func(context.Context, EventDelivery) (string, string) { return "skipped", "target_archived" }
	del.mu.Unlock()
	res, err = s.TriggerWebhookBody(context.Background(), saved.ID, evBody, body)
	if err != nil || res.Status != string(automations.DeliverySkipped) {
		t.Fatalf("skipped body delivery = (%+v, %v)", res, err)
	}
	if bodies, _ := s.store.RecentBodies(saved.ID); len(bodies) != 0 {
		t.Fatalf("skipped delivery wrote recent body: %+v", bodies)
	}
	del.mu.Lock()
	del.fn = nil
	del.mu.Unlock()
	res, err = s.TriggerWebhookBody(context.Background(), saved.ID, evBody, body)
	if err != nil || res.Status != string(automations.DeliveryDispatched) {
		t.Fatalf("body replay after skipped = (%+v, %v)", res, err)
	}
	if bodies, _ := s.store.RecentBodies(saved.ID); len(bodies) != 1 {
		t.Fatalf("admitted body replay did not write recent body: %+v", bodies)
	}
	// Ensure body replay dedupes once seen.
	res, err = s.TriggerWebhookBody(context.Background(), saved.ID, evBody, body)
	if err != nil || res.Status != string(automations.DeliveryDeduped) || !strings.Contains(res.Reason, "duplicate payload") {
		t.Fatalf("body duplicate = (%+v, %v)", res, err)
	}
}

package automationwork

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/internal/ownership"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

type fakeRouteResolver struct {
	mu            sync.Mutex
	decision      RouteDecision
	fn            func(context.Context, automations.Automation, automations.WebhookEvent) RouteDecision
	validateErr   error
	validateCalls int
	lastRoute     automations.RouteConfig
	resolveCalls  int
}

func (f *fakeRouteResolver) ResolveRoute(ctx context.Context, a automations.Automation, ev automations.WebhookEvent) RouteDecision {
	f.mu.Lock()
	f.resolveCalls++
	fn := f.fn
	dec := f.decision
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, a, ev)
	}
	return dec
}

func (f *fakeRouteResolver) OwnershipFor(context.Context, automations.WebhookEvent) OwnershipResult {
	return ownership.Decision{}
}

func (f *fakeRouteResolver) ValidateRoute(_ context.Context, route automations.RouteConfig) error {
	f.mu.Lock()
	f.validateCalls++
	f.lastRoute = route
	err := f.validateErr
	f.mu.Unlock()
	return err
}

func (f *fakeRouteResolver) setDecision(dec RouteDecision) {
	f.mu.Lock()
	f.decision = dec
	f.mu.Unlock()
}

func (f *fakeRouteResolver) setFn(fn func(context.Context, automations.Automation, automations.WebhookEvent) RouteDecision) {
	f.mu.Lock()
	f.fn = fn
	f.mu.Unlock()
}

func routeTestAutomation() automations.Automation {
	return automations.Automation{
		Name: "Monorepo router", Prompt: "Extra instructions.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGeneric, TargetMode: automations.TargetModeRoute,
		Route: &automations.RouteConfig{
			Repo: automations.RepoRef{Platform: "github", NativeKey: "example/monorepo", URLSlug: "github.com/example/monorepo", Host: "github.com"},
		},
	}
}

func newRouteTestScheduler(t *testing.T, dir string, now *time.Time, del SessionDeliverer, rr RouteResolver) *Scheduler {
	t.Helper()
	return New(Config{
		Dir: dir, Starter: &fakeStarter{}, Now: func() time.Time { return *now },
		Location: shanghai, Hold: func() func() { return func() {} },
		Deliver: del, Route: rr,
	})
}

func routeTestEvent(pr int) automations.WebhookEvent {
	return automations.WebhookEvent{
		Platform: "github", EventType: "pull_request", Action: "opened",
		Repo: "example/monorepo", RepoURL: "https://github.com/example/monorepo",
		URL: "https://github.com/example/monorepo/pull/1", PRNumber: pr,
		Title: "Fix payments", SourceBranch: "feat/pay",
		EventKey: fmt.Sprintf("github:example/monorepo#%d@sha", pr),
		Summary:  "github: example/monorepo (opened)",
	}
}

func eventWithKey(pr int, key string) automations.WebhookEvent {
	ev := routeTestEvent(pr)
	ev.EventKey = key
	return ev
}

func TestRouteWebhookFilteredRoutedDedupeAndTestPreview(t *testing.T) {
	if maxRouteTargets != 1 {
		t.Fatalf("maxRouteTargets = %d, want 1", maxRouteTargets)
	}
	now := time.Date(2026, 11, 5, 10, 0, 0, 0, shanghai)
	dir := t.TempDir()
	del := &fakeDeliverer{}
	rr := &fakeRouteResolver{decision: RouteDecision{FilteredWhy: automations.RouteReasonNoMatchingWorkstream}}
	s := newRouteTestScheduler(t, dir, &now, del, rr)
	defer s.Close()
	ctx := context.Background()

	saved, err := s.Save(routeTestAutomation())
	if err != nil {
		t.Fatal(err)
	}
	ev := eventWithKey(10, "github:example/monorepo#10@a")
	res, err := s.TriggerWebhook(saved.ID, ev)
	if err != nil || res.Status != string(automations.DeliveryFiltered) || res.RouteOutcome != "filtered" || res.RouteReason != automations.RouteReasonNoMatchingWorkstream {
		t.Fatalf("filtered route = (%+v, %v)", res, err)
	}
	if len(del.calls()) != 0 {
		t.Fatalf("filtered event delivered: %+v", del.calls())
	}
	if seen, _ := s.store.SeenEvents(saved.ID); len(seen) != 0 {
		t.Fatalf("filtered event wrote seen: %v", seen)
	}
	recs, _ := s.Deliveries(saved.ID, 0)
	if len(recs) != 1 || recs[0].Status != automations.DeliveryFiltered || recs[0].RouteOutcome != "filtered" || recs[0].RouteReason != automations.RouteReasonNoMatchingWorkstream {
		t.Fatalf("filtered audit = %+v", recs)
	}

	target := RouteTarget{
		WorkstreamID: "ws-a", WorkstreamName: "Payments",
		AgentSessionID: "ses-a", AgentName: "API",
		SessionID: "cur-a", Mode: automations.DeliveryModeWake,
	}
	rr.setDecision(RouteDecision{Routed: true, Target: target, Reason: automations.RouteReasonPROwner})
	res, err = s.TriggerWebhook(saved.ID, ev)
	if err != nil || res.Status != string(automations.DeliveryDispatched) || res.RouteOutcome != "routed" || res.RouteReason != automations.RouteReasonPROwner ||
		res.RouteTarget != "Payments/API" || res.RouteWorkstreamID != "ws-a" || res.RouteAgentSessionID != "ses-a" {
		t.Fatalf("routed event = (%+v, %v)", res, err)
	}
	got := del.calls()
	if len(got) != 1 || got[0].TargetSessionID != "cur-a" || got[0].Mode != automations.DeliveryModeWake ||
		!strings.Contains(got[0].WakeText, "Extra instructions.") || !strings.Contains(got[0].WakeText, "[Event \"Monorepo router\" ("+saved.ID+")]") {
		t.Fatalf("routed delivery = %+v", got)
	}
	recs, _ = s.Deliveries(saved.ID, 0)
	if len(recs) != 2 || recs[0].Status != automations.DeliveryDispatched || recs[0].RouteOutcome != "routed" ||
		recs[0].RouteReason != automations.RouteReasonPROwner || recs[0].RouteTarget != "Payments/API" ||
		recs[0].RouteWorkstreamID != "ws-a" || recs[0].RouteAgentSessionID != "ses-a" ||
		recs[0].TargetSessionID != "cur-a" || recs[0].Mode != automations.DeliveryModeWake {
		t.Fatalf("routed audit = %+v", recs)
	}
	if seen, _ := s.store.SeenEvents(saved.ID); len(seen) != 1 || seen[0] != ev.EventKey {
		t.Fatalf("admitted seen = %v", seen)
	}

	res, err = s.TriggerWebhook(saved.ID, ev)
	if err != nil || res.Status != string(automations.DeliveryDeduped) || res.RouteOutcome != "routed" || res.RouteReason != automations.RouteReasonPROwner {
		t.Fatalf("deduped route = (%+v, %v)", res, err)
	}
	if len(del.calls()) != 1 {
		t.Fatalf("duplicate delivered: %+v", del.calls())
	}

	// Test delivery previews the route without waking the target or writing
	// deduplication state.
	d, err := s.TestDelivery(ctx, saved.ID)
	if err != nil || d.Status != automations.DeliverySkipped || d.RouteOutcome != "routed" || d.RouteReason != automations.RouteReasonPROwner ||
		d.RouteTarget != "Payments/API" || d.RouteWorkstreamID != "ws-a" || d.RouteAgentSessionID != "ses-a" ||
		d.TargetSessionID != "cur-a" || d.Mode != automations.DeliveryModeWake || !strings.Contains(d.Reason, "preview") {
		t.Fatalf("route test preview = (%+v, %v)", d, err)
	}
	if len(del.calls()) != 1 {
		t.Fatalf("test preview delivered: %+v", del.calls())
	}
	if seen, _ := s.store.SeenEvents(saved.ID); len(seen) != 1 {
		t.Fatalf("test preview wrote seen: %v", seen)
	}
	rr.setDecision(RouteDecision{FilteredWhy: automations.RouteReasonTargetUnavailable})
	d, err = s.TestDelivery(ctx, saved.ID)
	if err != nil || d.Status != automations.DeliveryFiltered || d.RouteOutcome != "filtered" || d.RouteReason != automations.RouteReasonTargetUnavailable {
		t.Fatalf("filtered test preview = (%+v, %v)", d, err)
	}

	if _, err := s.RunNow(ctx, saved.ID); !errors.Is(err, ErrRouteAutomation) {
		t.Fatalf("RunNow route = %v", err)
	}
	if _, err := s.DeliverNow(ctx, saved.ID); !errors.Is(err, ErrRouteAutomation) {
		t.Fatalf("DeliverNow route = %v", err)
	}
}

func TestRouteLifecycleSameSHAIsNotDeduped(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 5, 10, 0, 0, 0, shanghai)
	newResolver := func() *fakeRouteResolver {
		return &fakeRouteResolver{fn: func(_ context.Context, _ automations.Automation, ev automations.WebhookEvent) RouteDecision {
			if ev.Class() == automations.EventClassLifecycle {
				return RouteDecision{Routed: true, Reason: automations.RouteReasonLifecycleWake, Target: RouteTarget{
					WorkstreamID: "ws-a", WorkstreamName: "Payments", SessionID: "cur-orch", Mode: automations.DeliveryModeWake,
				}}
			}
			return RouteDecision{Routed: true, Reason: automations.RouteReasonPROwner, Target: RouteTarget{
				WorkstreamID: "ws-a", WorkstreamName: "Payments", AgentSessionID: "ses-a", AgentName: "API",
				SessionID: "cur-agent", Mode: automations.DeliveryModeWake,
			}}
		}}
	}
	check := func(t *testing.T, del *fakeDeliverer, s *Scheduler, id string, opened, merged, replay gateway.WebhookDelivery) {
		t.Helper()
		if opened.Status != string(automations.DeliveryDispatched) || opened.RouteReason != automations.RouteReasonPROwner ||
			opened.RouteTarget != "Payments/API" || opened.RouteAgentSessionID != "ses-a" {
			t.Fatalf("opened route = %+v", opened)
		}
		if merged.Status != string(automations.DeliveryDispatched) || merged.RouteReason != automations.RouteReasonLifecycleWake ||
			merged.RouteTarget != "Payments/orchestrator" || merged.RouteAgentSessionID != "" || merged.EventKey == opened.EventKey {
			t.Fatalf("merged route = %+v (opened key %q)", merged, opened.EventKey)
		}
		if replay.Status != string(automations.DeliveryDeduped) || replay.RouteReason != automations.RouteReasonLifecycleWake ||
			replay.RouteTarget != "Payments/orchestrator" {
			t.Fatalf("merged replay = %+v", replay)
		}
		calls := del.calls()
		if len(calls) != 2 || calls[0].TargetSessionID != "cur-agent" || calls[1].TargetSessionID != "cur-orch" ||
			calls[1].Mode != automations.DeliveryModeWake {
			t.Fatalf("deliveries = %+v", calls)
		}
		seen, err := s.store.SeenEvents(id)
		if err != nil || len(seen) != 2 || seen[0] != opened.EventKey || seen[1] != merged.EventKey {
			t.Fatalf("seen events = %v, %v", seen, err)
		}
	}

	t.Run("codeup", func(t *testing.T) {
		dir := t.TempDir()
		del := &fakeDeliverer{}
		s := newRouteTestScheduler(t, dir, &now, del, newResolver())
		defer s.Close()
		a := routeTestAutomation()
		a.WebhookProvider = automations.WebhookProviderGit
		a.Route = &automations.RouteConfig{
			Repo:          automations.RepoRef{Platform: "codeup", NativeKey: "12345", URLSlug: "codeup.example.com/team/web"},
			LifecycleMode: automations.DeliveryModeWake,
		}
		saved, err := s.Save(a)
		if err != nil {
			t.Fatal(err)
		}
		secret, err := s.WebhookSecret(saved.ID)
		if err != nil || secret == "" {
			t.Fatalf("webhook secret = %q, %v", secret, err)
		}
		gh := &GatewayHost{Scheduler: s}
		body := func(action, state string) []byte {
			return []byte(fmt.Sprintf(`{"object_kind":"merge_request","repository":{"name":"web"},"user":{"name":"Dev"},"object_attributes":{"action":%q,"is_update_by_push":false,"work_in_progress":false,"state":%q,"local_id":29,"project_id":12345,"title":"Fix","source_branch":"fix/pay","target_branch":"main","url":"https://codeup.example.com/team/web/change/29","last_commit":{"id":"abc123"}}}`, action, state))
		}
		send := func(payload []byte) gateway.WebhookDelivery {
			t.Helper()
			h := http.Header{}
			h.Set("Codeup-Event", "Merge Request Hook")
			h.Set("X-Codeup-Token", secret)
			res, status, err := gh.DeliverWebhook(ctx, saved.ID, h, nil, payload)
			if err != nil || status != http.StatusAccepted {
				t.Fatalf("DeliverWebhook = (%+v, %d, %v)", res, status, err)
			}
			return res
		}
		opened := send(body("open", "opened"))
		merged := send(body("merge", "merged"))
		replay := send(body("merge", "merged"))
		if opened.EventKey != "codeup:12345!29@abc123" || merged.EventKey != "codeup:12345!29:merged@abc123" {
			t.Fatalf("Codeup event keys = opened %q merged %q", opened.EventKey, merged.EventKey)
		}
		check(t, del, s, saved.ID, opened, merged, replay)
	})

	t.Run("github", func(t *testing.T) {
		dir := t.TempDir()
		del := &fakeDeliverer{}
		s := newRouteTestScheduler(t, dir, &now, del, newResolver())
		defer s.Close()
		a := routeTestAutomation()
		a.WebhookProvider = automations.WebhookProviderGit
		a.Route = &automations.RouteConfig{
			Repo: automations.RepoRef{
				Platform: "github", NativeKey: "example/monorepo",
				URLSlug: "github.com/example/monorepo", Host: "github.com",
			},
			LifecycleMode: automations.DeliveryModeWake,
		}
		saved, err := s.Save(a)
		if err != nil {
			t.Fatal(err)
		}
		secret, err := s.WebhookSecret(saved.ID)
		if err != nil || secret == "" {
			t.Fatalf("webhook secret = %q, %v", secret, err)
		}
		gh := &GatewayHost{Scheduler: s}
		body := func(action string, merged bool, state string) []byte {
			return []byte(fmt.Sprintf(`{"action":%q,"number":29,"repository":{"full_name":"example/monorepo","name":"monorepo","html_url":"https://github.com/example/monorepo"},"pull_request":{"number":29,"title":"Fix","html_url":"https://github.com/example/monorepo/pull/29","draft":false,"merged":%v,"state":%q,"head":{"ref":"fix/pay","sha":"abc123"},"base":{"ref":"main"}}}`, action, merged, state))
		}
		send := func(payload []byte) gateway.WebhookDelivery {
			t.Helper()
			mac := hmac.New(sha256.New, []byte(secret))
			mac.Write(payload)
			h := http.Header{}
			h.Set("X-GitHub-Event", "pull_request")
			h.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
			res, status, err := gh.DeliverWebhook(ctx, saved.ID, h, nil, payload)
			if err != nil || status != http.StatusAccepted {
				t.Fatalf("DeliverWebhook = (%+v, %d, %v)", res, status, err)
			}
			return res
		}
		opened := send(body("opened", false, "open"))
		merged := send(body("closed", true, "closed"))
		replay := send(body("closed", true, "closed"))
		if opened.EventKey != "github:example/monorepo#29@abc123" || merged.EventKey != "github:example/monorepo#29:merged@abc123" {
			t.Fatalf("GitHub event keys = opened %q merged %q", opened.EventKey, merged.EventKey)
		}
		check(t, del, s, saved.ID, opened, merged, replay)
	})
}

func TestRoutePerTargetHourlyQuotaAndRestore(t *testing.T) {
	now := time.Date(2026, 11, 5, 10, 0, 0, 0, shanghai)
	dir := t.TempDir()
	del := &fakeDeliverer{}
	rr := &fakeRouteResolver{fn: func(_ context.Context, _ automations.Automation, ev automations.WebhookEvent) RouteDecision {
		if ev.PRNumber%2 == 1 {
			return RouteDecision{Routed: true, Reason: automations.RouteReasonPROwner, Target: RouteTarget{
				WorkstreamID: "ws-a", WorkstreamName: "Payments", AgentSessionID: "ses-a", AgentName: "API", SessionID: "cur-a", Mode: automations.DeliveryModeWake,
			}}
		}
		return RouteDecision{Routed: true, Reason: automations.RouteReasonBranchOwner, Target: RouteTarget{
			WorkstreamID: "ws-b", WorkstreamName: "Billing", AgentSessionID: "ses-b", AgentName: "Web", SessionID: "cur-b", Mode: automations.DeliveryModeWake,
		}}
	}}
	s := newRouteTestScheduler(t, dir, &now, del, rr)
	a := routeTestAutomation()
	a.MaxRunsPerHour = 1
	saved, err := s.Save(a)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []struct {
		ok     bool
		reason string
	}{
		{true, ""}, {true, ""}, {false, "hourly limit reached (workstream)"}, {false, "hourly limit reached (workstream)"},
	} {
		res, err := s.TriggerWebhook(saved.ID, eventWithKey(i+1, fmt.Sprintf("ev-hour-%d", i)))
		if err != nil {
			t.Fatal(err)
		}
		if want.ok {
			if res.Status != string(automations.DeliveryDispatched) {
				t.Fatalf("PR%d status = %+v", i+1, res)
			}
		} else if res.Status != string(automations.DeliveryRateCapped) || res.Reason != want.reason || res.RouteOutcome != "routed" {
			t.Fatalf("PR%d rate cap = %+v", i+1, res)
		}
	}
	if len(del.calls()) != 2 {
		t.Fatalf("deliveries = %d, want 2 (one each target)", len(del.calls()))
	}
	s.Close()

	// Counts are restored per target from deliveries.jsonl.
	del2 := &fakeDeliverer{}
	s2 := newRouteTestScheduler(t, dir, &now, del2, rr)
	defer s2.Close()
	for i := 0; i < 2; i++ {
		res, err := s2.TriggerWebhook(saved.ID, eventWithKey(i+5, fmt.Sprintf("ev-hour-restore-%d", i)))
		if err != nil || res.Status != string(automations.DeliveryRateCapped) || res.Reason != "hourly limit reached (workstream)" {
			t.Fatalf("restored cap %d = (%+v, %v)", i, res, err)
		}
	}
	if len(del2.calls()) != 0 {
		t.Fatalf("restored cap delivered: %+v", del2.calls())
	}
}

func TestRoutePerTargetDailyQuotaAndRestore(t *testing.T) {
	now := time.Date(2026, 11, 5, 10, 0, 0, 0, shanghai)
	dir := t.TempDir()
	del := &fakeDeliverer{}
	rr := &fakeRouteResolver{fn: func(_ context.Context, _ automations.Automation, ev automations.WebhookEvent) RouteDecision {
		if ev.PRNumber%2 == 1 {
			return RouteDecision{Routed: true, Reason: automations.RouteReasonPROwner, Target: RouteTarget{
				WorkstreamID: "ws-a", WorkstreamName: "Payments", SessionID: "cur-a", Mode: automations.DeliveryModeNotice,
			}}
		}
		return RouteDecision{Routed: true, Reason: automations.RouteReasonBranchOwner, Target: RouteTarget{
			WorkstreamID: "ws-b", WorkstreamName: "Billing", SessionID: "cur-b", Mode: automations.DeliveryModeNotice,
		}}
	}}
	s := newRouteTestScheduler(t, dir, &now, del, rr)
	a := routeTestAutomation()
	a.MaxRunsPerDay = 1
	saved, err := s.Save(a)
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.TriggerWebhook(saved.ID, eventWithKey(1, "ev-day-a1"))
	if err != nil || res.Status != string(automations.DeliveryDispatched) {
		t.Fatalf("first A = (%+v, %v)", res, err)
	}
	res, err = s.TriggerWebhook(saved.ID, eventWithKey(3, "ev-day-a2"))
	if err != nil || res.Status != string(automations.DeliveryRateCapped) || res.Reason != "daily limit reached (workstream)" {
		t.Fatalf("capped A = (%+v, %v)", res, err)
	}
	res, err = s.TriggerWebhook(saved.ID, eventWithKey(2, "ev-day-b1"))
	if err != nil || res.Status != string(automations.DeliveryDispatched) {
		t.Fatalf("first B = (%+v, %v)", res, err)
	}
	res, err = s.TriggerWebhook(saved.ID, eventWithKey(4, "ev-day-b2"))
	if err != nil || res.Status != string(automations.DeliveryRateCapped) || res.Reason != "daily limit reached (workstream)" {
		t.Fatalf("capped B = (%+v, %v)", res, err)
	}
	if len(del.calls()) != 2 {
		t.Fatalf("deliveries = %d, want 2", len(del.calls()))
	}
	s.Close()

	del2 := &fakeDeliverer{}
	s2 := newRouteTestScheduler(t, dir, &now, del2, rr)
	defer s2.Close()
	for i, key := range []string{"ev-day-r1", "ev-day-r2"} {
		res, err := s2.TriggerWebhook(saved.ID, eventWithKey(i+5, key))
		if err != nil || res.Status != string(automations.DeliveryRateCapped) {
			t.Fatalf("restored daily cap %d = (%+v, %v)", i, res, err)
		}
	}
	now = time.Date(2026, 11, 6, 10, 0, 0, 0, shanghai)
	res, err = s2.TriggerWebhook(saved.ID, eventWithKey(7, "ev-day-next"))
	if err != nil || res.Status != string(automations.DeliveryDispatched) || len(del2.calls()) != 1 {
		t.Fatalf("next day = (%+v, %v) calls=%d", res, err, len(del2.calls()))
	}
}

func TestRouteTargetCooldownIsolationResetRecoveryAndRestart(t *testing.T) {
	now := time.Date(2026, 11, 5, 10, 0, 0, 0, shanghai)
	dir := t.TempDir()
	del := &fakeDeliverer{}
	setFailA := func(fail bool) {
		del.mu.Lock()
		del.fn = func(_ context.Context, d EventDelivery) (string, string) {
			if d.TargetSessionID == "cur-a" && fail {
				return "failed", "target_failed"
			}
			return "dispatched", ""
		}
		del.mu.Unlock()
	}
	setFailA(true)
	rr := &fakeRouteResolver{fn: func(_ context.Context, _ automations.Automation, ev automations.WebhookEvent) RouteDecision {
		if ev.PRNumber%2 == 1 {
			return RouteDecision{Routed: true, Reason: automations.RouteReasonPROwner, Target: RouteTarget{
				WorkstreamID: "ws-a", WorkstreamName: "Payments", AgentSessionID: "ses-a", AgentName: "API", SessionID: "cur-a", Mode: automations.DeliveryModeWake,
			}}
		}
		return RouteDecision{Routed: true, Reason: automations.RouteReasonBranchOwner, Target: RouteTarget{
			WorkstreamID: "ws-b", WorkstreamName: "Billing", AgentSessionID: "ses-b", AgentName: "Web", SessionID: "cur-b", Mode: automations.DeliveryModeWake,
		}}
	}}
	s := newRouteTestScheduler(t, dir, &now, del, rr)
	saved, err := s.Save(routeTestAutomation())
	if err != nil {
		t.Fatal(err)
	}
	send := func(pr int, key string) WebhookResult {
		t.Helper()
		res, err := s.TriggerWebhook(saved.ID, eventWithKey(pr, key))
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	for i := 0; i < routeTargetFailureLimit; i++ {
		res := send(i*2+1, fmt.Sprintf("fail-a-%d", i))
		if res.Status != string(automations.DeliveryFailed) {
			t.Fatalf("failure %d = %+v", i, res)
		}
	}
	if it, err := s.Get(saved.ID); err != nil || it.Paused {
		t.Fatalf("router auto-paused after target failures: %+v %v", it, err)
	}
	if res := send(11, "cooldown-a"); res.Status != string(automations.DeliveryFiltered) || res.RouteOutcome != "filtered" || res.RouteReason != automations.RouteReasonTargetCoolingDown {
		t.Fatalf("cooled target = %+v", res)
	}
	if calls := len(del.calls()); calls != routeTargetFailureLimit {
		t.Fatalf("cooling target still delivered: calls=%d", calls)
	}
	if res := send(2, "healthy-b"); res.Status != string(automations.DeliveryDispatched) || res.RouteReason != automations.RouteReasonBranchOwner {
		t.Fatalf("healthy target = %+v", res)
	}
	now = now.Add(routeTargetCooldown - time.Second)
	if res := send(13, "cooling-still"); res.Status != string(automations.DeliveryFiltered) || res.RouteReason != automations.RouteReasonTargetCoolingDown {
		t.Fatalf("still cooling = %+v", res)
	}
	now = now.Add(time.Second)
	setFailA(false)
	if res := send(15, "recovered-a"); res.Status != string(automations.DeliveryDispatched) {
		t.Fatalf("recovered target = %+v", res)
	}
	setFailA(true)
	for i := 0; i < 4; i++ {
		if res := send(17+2*i, fmt.Sprintf("reset-fail-%d", i)); res.Status != string(automations.DeliveryFailed) {
			t.Fatalf("reset fail %d = %+v", i, res)
		}
	}
	setFailA(false)
	if res := send(25, "reset-success"); res.Status != string(automations.DeliveryDispatched) {
		t.Fatalf("reset success = %+v", res)
	}
	setFailA(true)
	for i := 0; i < 4; i++ {
		if res := send(27+2*i, fmt.Sprintf("after-reset-fail-%d", i)); res.Status != string(automations.DeliveryFailed) {
			t.Fatalf("after reset fail %d = %+v", i, res)
		}
	}
	if res := send(35, "fifth-fail"); res.Status != string(automations.DeliveryFailed) {
		t.Fatalf("fifth failure = %+v", res)
	}
	if res := send(37, "after-fifth"); res.Status != string(automations.DeliveryFiltered) || res.RouteReason != automations.RouteReasonTargetCoolingDown {
		t.Fatalf("cooldown after reset = %+v", res)
	}
	s.Close()

	// Cooldown state is in memory only: a restart clears it.
	del2 := &fakeDeliverer{}
	s2 := newRouteTestScheduler(t, dir, &now, del2, rr)
	defer s2.Close()
	res, err := s2.TriggerWebhook(saved.ID, eventWithKey(39, "after-restart"))
	if err != nil || res.Status != string(automations.DeliveryDispatched) || len(del2.calls()) != 1 {
		t.Fatalf("after restart = (%+v, %v) calls=%d", res, err, len(del2.calls()))
	}
}

func TestRouteRevalidatesAfterUnlockAndSerializesConcurrentDuplicates(t *testing.T) {
	now := time.Date(2026, 11, 5, 10, 0, 0, 0, shanghai)
	dir := t.TempDir()
	del := &fakeDeliverer{}
	rr := &fakeRouteResolver{}
	s := newRouteTestScheduler(t, dir, &now, del, rr)
	defer s.Close()
	ctx := context.Background()
	saved, err := s.Save(routeTestAutomation())
	if err != nil {
		t.Fatal(err)
	}
	targetA := RouteTarget{WorkstreamID: "ws-a", WorkstreamName: "Payments", AgentSessionID: "ses-a", AgentName: "API", SessionID: "cur-a", Mode: automations.DeliveryModeWake}
	targetB := RouteTarget{WorkstreamID: "ws-b", WorkstreamName: "Billing", SessionID: "cur-b", Mode: automations.DeliveryModeNotice}

	// 1. payloadRegex changed while the resolver ran: the latest automation
	// is re-read and the filter applies.
	entered := make(chan struct{})
	release := make(chan struct{})
	rr.setFn(func(context.Context, automations.Automation, automations.WebhookEvent) RouteDecision {
		close(entered)
		<-release
		return RouteDecision{Routed: true, Target: targetA, Reason: automations.RouteReasonPROwner}
	})
	type result struct {
		res WebhookResult
		err error
	}
	done := make(chan result, 1)
	go func() {
		res, err := s.TriggerWebhookBody(ctx, saved.ID, eventWithKey(1, "race-payload"), []byte("{\"x\":1}"))
		done <- result{res, err}
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("resolver was not called outside the lock")
	}
	saved.PayloadRegex = "does-not-match"
	if _, err := s.Save(saved); err != nil {
		t.Fatal(err)
	}
	close(release)
	r := <-done
	if r.err != nil || r.res.Status != string(automations.DeliveryFiltered) || r.res.RouteOutcome != "filtered" || r.res.RouteReason != automations.RouteReasonPayloadFilter {
		t.Fatalf("payload change during resolve = (%+v, %v)", r.res, r.err)
	}
	if len(del.calls()) != 0 {
		t.Fatalf("delivered after payload change: %+v", del.calls())
	}
	saved.PayloadRegex = ""
	if _, err := s.Save(saved); err != nil {
		t.Fatal(err)
	}

	// 2. Paused while resolving: skipped, no seen, so the same event is
	// admitted after resume.
	entered = make(chan struct{})
	release = make(chan struct{})
	rr.setFn(func(context.Context, automations.Automation, automations.WebhookEvent) RouteDecision {
		close(entered)
		<-release
		return RouteDecision{Routed: true, Target: targetA, Reason: automations.RouteReasonPROwner}
	})
	done = make(chan result, 1)
	go func() {
		res, err := s.TriggerWebhookBody(ctx, saved.ID, eventWithKey(2, "race-pause"), []byte("{}"))
		done <- result{res, err}
	}()
	<-entered
	if err := s.SetPaused(saved.ID, true); err != nil {
		t.Fatal(err)
	}
	close(release)
	r = <-done
	if r.err != nil || r.res.Status != string(automations.DeliverySkipped) || r.res.Reason != "automation is paused" || r.res.RouteOutcome != "routed" {
		t.Fatalf("paused during resolve = (%+v, %v)", r.res, r.err)
	}
	if seen, _ := s.store.SeenEvents(saved.ID); len(seen) != 0 {
		t.Fatalf("paused event wrote seen: %v", seen)
	}
	if err := s.SetPaused(saved.ID, false); err != nil {
		t.Fatal(err)
	}
	rr.setFn(nil)
	rr.setDecision(RouteDecision{Routed: true, Target: targetA, Reason: automations.RouteReasonPROwner})
	res, err := s.TriggerWebhookBody(ctx, saved.ID, eventWithKey(2, "race-pause"), []byte("{}"))
	if err != nil || res.Status != string(automations.DeliveryDispatched) {
		t.Fatalf("resumed event = (%+v, %v)", res, err)
	}

	// 3. Route configuration changed while resolving: it resolves again with
	// the latest configuration.
	calls := 0
	var mu sync.Mutex
	entered = make(chan struct{})
	release = make(chan struct{})
	rr.setFn(func(context.Context, automations.Automation, automations.WebhookEvent) RouteDecision {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 {
			close(entered)
			<-release
			return RouteDecision{Routed: true, Target: targetA, Reason: automations.RouteReasonPROwner}
		}
		return RouteDecision{Routed: true, Target: targetB, Reason: automations.RouteReasonBranchOwner}
	})
	done = make(chan result, 1)
	go func() {
		res, err := s.TriggerWebhookBody(ctx, saved.ID, eventWithKey(3, "race-config"), []byte("{}"))
		done <- result{res, err}
	}()
	<-entered
	it, err := s.Get(saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	next := it.Automation
	routeCopy := *next.Route
	next.Route = &routeCopy
	next.Route.LifecycleMode = automations.DeliveryModeWake
	if _, err := s.Save(next); err != nil {
		t.Fatal(err)
	}
	close(release)
	r = <-done
	if r.err != nil || r.res.Status != string(automations.DeliveryDispatched) || r.res.RouteWorkstreamID != "ws-b" || r.res.RouteReason != automations.RouteReasonBranchOwner {
		t.Fatalf("config change during resolve = (%+v, %v)", r.res, r.err)
	}
	mu.Lock()
	if calls != 2 {
		t.Fatalf("resolver calls = %d, want 2", calls)
	}
	mu.Unlock()
	got := del.calls()
	if len(got) != 2 || got[1].TargetSessionID != "cur-b" || got[1].Mode != automations.DeliveryModeNotice {
		t.Fatalf("deliveries after re-resolve = %+v", got)
	}

	// 4. Two concurrent identical events both resolve outside the lock, but
	// only one is admitted and delivered; the other is deduped.
	var enteredBoth sync.WaitGroup
	enteredBoth.Add(2)
	releaseBoth := make(chan struct{})
	rr.setFn(func(context.Context, automations.Automation, automations.WebhookEvent) RouteDecision {
		enteredBoth.Done()
		<-releaseBoth
		return RouteDecision{Routed: true, Target: targetA, Reason: automations.RouteReasonPROwner}
	})
	results := make(chan result, 2)
	for i := 0; i < 2; i++ {
		go func() {
			res, err := s.TriggerWebhookBody(ctx, saved.ID, eventWithKey(4, "race-duplicate"), []byte("{}"))
			results <- result{res, err}
		}()
	}
	both := make(chan struct{})
	go func() {
		enteredBoth.Wait()
		close(both)
	}()
	select {
	case <-both:
	case <-time.After(5 * time.Second):
		t.Fatal("two concurrent resolutions did not both run outside the lock")
	}
	close(releaseBoth)
	statuses := map[string]int{}
	for i := 0; i < 2; i++ {
		r := <-results
		if r.err != nil {
			t.Fatal(r.err)
		}
		statuses[r.res.Status]++
	}
	if statuses[string(automations.DeliveryDispatched)] != 1 || statuses[string(automations.DeliveryDeduped)] != 1 {
		t.Fatalf("concurrent duplicate statuses = %v", statuses)
	}
	if got := del.calls(); len(got) != 3 {
		t.Fatalf("concurrent duplicate deliveries = %d, want 3 total", len(got))
	}
}

func TestGatewayHostRouteSaveValidateLegacyClientAndPreview(t *testing.T) {
	now := time.Date(2026, 11, 5, 10, 0, 0, 0, shanghai)
	dir := t.TempDir()
	del := &fakeDeliverer{}
	rr := &fakeRouteResolver{decision: RouteDecision{Routed: true, Reason: automations.RouteReasonPROwner, Target: RouteTarget{
		WorkstreamID: "ws-a", WorkstreamName: "Payments", AgentSessionID: "ses-a", AgentName: "API", SessionID: "cur-a", Mode: automations.DeliveryModeWake,
	}}}
	s := newRouteTestScheduler(t, dir, &now, del, rr)
	defer s.Close()
	gh := &GatewayHost{Scheduler: s}
	ctx := context.Background()

	in := gateway.Automation{
		Name: "Monorepo router", TriggerMode: "webhook", WebhookProvider: "generic",
		TargetMode: "route",
		Route: &gateway.RouteConfig{
			Repo:             gateway.RepoRefView{URLSlug: "https://github.com/Example/Monorepo.git"},
			MissingOwnerMode: "wake",
			Fallback: []gateway.RouteFallbackRule{{
				BranchPrefix: "feature/", Labels: []string{"Bug"}, WorkstreamID: "ws-a",
			}},
		},
	}
	saved, err := gh.Save(ctx, in)
	if err != nil {
		t.Fatalf("save route: %v", err)
	}
	if saved.ID == "" || saved.TargetMode != automations.TargetModeRoute || saved.Route == nil ||
		saved.Route.Repo.URLSlug != "github.com/example/monorepo" || saved.Route.Repo.Host != "github.com" ||
		saved.Route.MissingOwnerMode != "wake" || len(saved.Route.Fallback) != 1 || saved.Route.Fallback[0].ID != "r1" ||
		len(saved.Route.Fallback[0].Labels) != 1 || saved.Route.Fallback[0].Labels[0] != "bug" ||
		!strings.HasPrefix(saved.WebhookSecret, "whsec_") {
		t.Fatalf("saved route = %+v", saved)
	}
	if rr.validateCalls == 0 {
		t.Fatal("route targets were not validated on save")
	}
	list, err := gh.List(ctx)
	if err != nil || len(list) != 1 || list[0].Route == nil || list[0].WebhookSecret != "" || list[0].TargetMode != automations.TargetModeRoute {
		t.Fatalf("list route = %+v %v", list, err)
	}

	// A second router for the same repository is refused.
	dup := in
	dup.Name = "Second router"
	dup.Route = &gateway.RouteConfig{Repo: gateway.RepoRefView{Platform: "github", NativeKey: "example/monorepo", URLSlug: "github.com/example/monorepo", Host: "github.com"}}
	var refused *gateway.RefusedRequest
	if _, err := gh.Save(ctx, dup); !errors.As(err, &refused) || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("duplicate router = %v", err)
	}

	// An older Client saving the router back without routing fields is
	// refused instead of silently downgrading it.
	old := saved
	old.TargetMode = ""
	old.Route = nil
	old.Prompt = "changed by old client"
	if _, err := gh.Save(ctx, old); !errors.As(err, &refused) || !strings.Contains(err.Error(), "supports repository routing") {
		t.Fatalf("old client save = %v", err)
	}
	if it, err := s.Get(saved.ID); err != nil || !it.IsRoute() || it.Prompt == "changed by old client" {
		t.Fatalf("router downgraded = %+v %v", it, err)
	}

	// Route target validation errors refuse the save.
	rr.mu.Lock()
	rr.validateErr = errors.New("fallback rule r1 must target an active Workstream")
	rr.mu.Unlock()
	bad := in
	bad.Name = "Bad target"
	bad.Route = &gateway.RouteConfig{Repo: gateway.RepoRefView{URLSlug: "github.com/example/other"},
		Fallback: []gateway.RouteFallbackRule{{BranchPrefix: "x/", WorkstreamID: "ws-missing"}}}
	if _, err := gh.Save(ctx, bad); err == nil || !strings.Contains(err.Error(), "must target an active Workstream") {
		t.Fatalf("invalid route save = %v", err)
	}
	rr.mu.Lock()
	rr.validateErr = nil
	rr.mu.Unlock()
	if list, _ := gh.List(ctx); len(list) != 1 {
		t.Fatalf("invalid save persisted: %+v", list)
	}

	if _, err := gh.Run(ctx, saved.ID); !errors.As(err, &refused) || !strings.Contains(err.Error(), "repository router") {
		t.Fatalf("Run route = %v", err)
	}
	if _, err := gh.Deliver(ctx, saved.ID); !errors.As(err, &refused) || !strings.Contains(err.Error(), "repository router") {
		t.Fatalf("Deliver route = %v", err)
	}
	d, err := gh.TestDelivery(ctx, saved.ID)
	if err != nil || d.Status != string(automations.DeliverySkipped) || d.RouteOutcome != "routed" || d.RouteTarget != "Payments/API" ||
		d.RouteWorkstreamID != "ws-a" || d.RouteAgentSessionID != "ses-a" || d.TargetSessionID != "cur-a" || d.Mode != automations.DeliveryModeWake {
		t.Fatalf("TestDelivery route = (%+v, %v)", d, err)
	}
	if len(del.calls()) != 0 {
		t.Fatalf("preview delivered: %+v", del.calls())
	}

	headers := http.Header{}
	headers.Set("X-Webhook-Secret", saved.WebhookSecret)
	headers.Set("X-Delivery-ID", "gen-1")
	headers.Set("X-Event-Type", "pull_request")
	res, status, err := gh.DeliverWebhook(ctx, saved.ID, headers, nil, []byte("{\"action\":\"opened\"}"))
	if err != nil || status != http.StatusAccepted || res.Status != string(automations.DeliveryDispatched) ||
		res.RouteOutcome != "routed" || res.RouteReason != automations.RouteReasonPROwner || res.RouteTarget != "Payments/API" ||
		res.RouteWorkstreamID != "ws-a" || res.RouteAgentSessionID != "ses-a" {
		t.Fatalf("DeliverWebhook route = (%+v, %d, %v)", res, status, err)
	}
	if got := del.calls(); len(got) != 1 || got[0].TargetSessionID != "cur-a" || got[0].Mode != automations.DeliveryModeWake {
		t.Fatalf("webhook delivery = %+v", got)
	}
	recs, err := gh.Deliveries(ctx, saved.ID, 10)
	if err != nil || len(recs) < 2 || recs[0].RouteOutcome != "routed" || recs[0].RouteReason != automations.RouteReasonPROwner {
		t.Fatalf("route deliveries = %+v %v", recs, err)
	}
}

func TestAutomationsMCPFailClosedForRouters(t *testing.T) {
	h := setupToolHarness(t)
	h.s.cfg.Route = &fakeRouteResolver{}
	route, err := h.s.Save(routeTestAutomation())
	if err != nil {
		t.Fatal(err)
	}
	normal := h.save(automations.Automation{Name: "Normal", Schedule: "0 9 * * *", Prompt: "Go."})

	text, err := callAs(t, h, "client-1", ToolList, map[string]any{})
	if err != nil || strings.Contains(text, route.ID) || !strings.Contains(text, normal.ID) {
		t.Fatalf("client list = %q %v", text, err)
	}
	text, err = callAs(t, h, "orch-1", ToolList, map[string]any{})
	if err != nil || strings.Contains(text, route.ID) {
		t.Fatalf("orchestrator list = %q %v", text, err)
	}

	for _, args := range []map[string]any{
		{"target_mode": "route"},
		{"route": map[string]any{"repo": map[string]any{}}},
		{"fallback": []any{map[string]any{"workstreamId": "ws-1"}}},
		{"unknown_field": true},
	} {
		create := map[string]any{"name": "X", "prompt": "P", "schedule": "0 9 * * *"}
		for k, v := range args {
			create[k] = v
		}
		if _, err := callAs(t, h, "client-1", ToolCreate, create); err == nil || !strings.Contains(err.Error(), "unknown field") {
			t.Fatalf("create with %v = %v", args, err)
		}
		update := map[string]any{"id": normal.ID}
		for k, v := range args {
			update[k] = v
		}
		if _, err := callAs(t, h, "client-1", ToolUpdate, update); err == nil || !strings.Contains(err.Error(), "unknown field") {
			t.Fatalf("update with %v = %v", args, err)
		}
		pause := map[string]any{"id": normal.ID, "paused": true}
		for k, v := range args {
			pause[k] = v
		}
		if _, err := callAs(t, h, "client-1", ToolPause, pause); err == nil || !strings.Contains(err.Error(), "unknown field") {
			t.Fatalf("pause with %v = %v", args, err)
		}
		run := map[string]any{"id": normal.ID}
		for k, v := range args {
			run[k] = v
		}
		if _, err := callAs(t, h, "client-1", ToolRun, run); err == nil || !strings.Contains(err.Error(), "unknown field") {
			t.Fatalf("run with %v = %v", args, err)
		}
	}

	for _, tc := range []struct {
		session string
		tool    string
		args    map[string]any
	}{
		{"client-1", ToolPause, map[string]any{"id": route.ID, "paused": true}},
		{"client-1", ToolRun, map[string]any{"id": route.ID}},
		{"client-1", ToolUpdate, map[string]any{"id": route.ID, "name": "Hijack"}},
		{"orch-1", ToolPause, map[string]any{"id": route.ID, "paused": true}},
		{"orch-1", ToolRun, map[string]any{"id": route.ID}},
	} {
		if _, err := callAs(t, h, tc.session, tc.tool, tc.args); err == nil || !strings.Contains(err.Error(), "Repository routers can only be managed") {
			t.Fatalf("%s %s route = %v", tc.session, tc.tool, err)
		}
	}

	// The tool schema still exposes no routing fields.
	srv := ToolServer(h.s, func() string { return "Asia/Shanghai" })
	var tools []struct {
		Name        string         `json:"name"`
		InputSchema map[string]any `json:"inputSchema"`
	}
	if err := json.Unmarshal(srv.Tools(), &tools); err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		if tool.InputSchema["additionalProperties"] != false {
			t.Fatalf("%s schema allows additional properties", tool.Name)
		}
		props, _ := tool.InputSchema["properties"].(map[string]any)
		for _, forbidden := range []string{"target_mode", "targetMode", "route", "fallback", "route_config"} {
			if _, ok := props[forbidden]; ok {
				t.Fatalf("%s schema exposes %s", tool.Name, forbidden)
			}
		}
	}
}

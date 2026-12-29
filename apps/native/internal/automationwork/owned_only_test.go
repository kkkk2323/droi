package automationwork

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/internal/ownership"
	"github.com/kkkk2323/droi/apps/native/pkg/webhook"
)

func TestOwnedOnlyFilteredBeforeDedupeQuotaAndDelivery(t *testing.T) {
	dir := t.TempDir()
	del := &fakeDeliverer{}
	decision := ownership.Decision{}
	calls := 0
	s := New(Config{
		Dir: dir, Starter: newWebhookTestStarter(), Deliver: del,
		Hold: func() func() { return func() {} },
		Access: ToolAccess{WorkstreamOf: func(id string) string {
			if id == "sess-1" {
				return "ws-pay"
			}
			return ""
		}},
		Ownership: func(context.Context, automations.WebhookEvent) ownership.Decision {
			calls++
			return decision
		},
	})
	defer s.Close()

	saved, err := s.Save(automations.Automation{
		Name: "Owned hook", Prompt: "Review.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGitHub,
		TargetSessionID: "sess-1", DeliveryMode: automations.DeliveryModeNotice,
		MaxRunsPerHour: 1, MaxRunsPerDay: 1, OwnedOnly: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ev := automations.WebhookEvent{
		Platform: "github", EventType: "pull_request", Action: "opened",
		Repo: "example/monorepo", RepoURL: "https://github.com/example/monorepo",
		URL: "https://github.com/example/monorepo/pull/7", PRNumber: 7,
		EventKey: "github:example/monorepo#7@abc", Summary: "github: example/monorepo #7 (opened)",
	}

	decision = ownership.Decision{Matched: true, WorkstreamID: "ws-other", WorkstreamName: "Other", AgentSessionID: "ses-2", AgentName: "Web", Reason: ownership.ReasonPROwner}
	res, err := s.TriggerWebhook(saved.ID, ev)
	if err != nil || res.Status != string(automations.DeliveryFiltered) || res.RouteOutcome != "filtered" || res.RouteReason != ownership.ReasonNotOwned {
		t.Fatalf("foreign owned filter = (%+v, %v)", res, err)
	}
	if len(del.calls()) != 0 {
		t.Fatalf("filtered event delivered: %+v", del.calls())
	}
	recs, _ := s.Deliveries(saved.ID, 10)
	if len(recs) != 1 || recs[0].Status != automations.DeliveryFiltered || recs[0].RouteOutcome != "filtered" || recs[0].RouteReason != ownership.ReasonNotOwned {
		t.Fatalf("filtered audit = %+v", recs)
	}

	decision = ownership.Decision{Reason: ownership.ReasonAmbiguousPROwner}
	res, err = s.TriggerWebhook(saved.ID, ev)
	if err != nil || res.Status != string(automations.DeliveryFiltered) || res.RouteOutcome != "filtered" || res.RouteReason != ownership.ReasonAmbiguousPROwner {
		t.Fatalf("ambiguous filter = (%+v, %v)", res, err)
	}
	decision = ownership.Decision{Reason: ownership.ReasonOwnershipUnavailable}
	res, err = s.TriggerWebhook(saved.ID, ev)
	if err != nil || res.Status != string(automations.DeliveryFiltered) || res.RouteOutcome != "filtered" || res.RouteReason != ownership.ReasonOwnershipUnavailable {
		t.Fatalf("unavailable filter = (%+v, %v)", res, err)
	}
	decision = ownership.Decision{Reason: ownership.ReasonWorkstreamArchived}
	res, err = s.TriggerWebhook(saved.ID, ev)
	if err != nil || res.Status != string(automations.DeliveryFiltered) || res.RouteOutcome != "filtered" || res.RouteReason != ownership.ReasonWorkstreamArchived {
		t.Fatalf("archived workstream filter = (%+v, %v)", res, err)
	}
	if calls != 4 || len(del.calls()) != 0 {
		t.Fatalf("calls=%d delivered=%d after filters", calls, len(del.calls()))
	}

	decision = ownership.Decision{Matched: true, WorkstreamID: "ws-pay", WorkstreamName: "Payments", AgentSessionID: "sess-1", AgentName: "API", Reason: ownership.ReasonPROwner}
	res, err = s.TriggerWebhook(saved.ID, ev)
	if err != nil || res.Status != string(automations.DeliveryDispatched) || res.RouteOutcome != "routed" || res.RouteReason != ownership.ReasonPROwner || res.RouteTarget != "Payments/API" {
		t.Fatalf("owned dispatch = (%+v, %v)", res, err)
	}
	if got := del.calls(); len(got) != 1 || got[0].TargetSessionID != "sess-1" {
		t.Fatalf("owned delivery = %+v", got)
	}
	recs, _ = s.Deliveries(saved.ID, 10)
	if len(recs) != 5 || recs[0].RouteOutcome != "routed" || recs[0].RouteReason != ownership.ReasonPROwner || recs[0].RouteTarget != "Payments/API" {
		t.Fatalf("routed audit = %+v", recs)
	}

	res, err = s.TriggerWebhook(saved.ID, ev)
	if err != nil || res.Status != string(automations.DeliveryDeduped) || res.RouteOutcome != "routed" || res.RouteReason != ownership.ReasonPROwner {
		t.Fatalf("deduped owned event = (%+v, %v)", res, err)
	}
	if len(del.calls()) != 1 {
		t.Fatalf("duplicate delivered: %+v", del.calls())
	}

	ev2 := ev
	ev2.PRNumber, ev2.URL, ev2.EventKey = 8, "https://github.com/example/monorepo/pull/8", "github:example/monorepo#8@def"
	res, err = s.TriggerWebhook(saved.ID, ev2)
	if err != nil || res.Status != string(automations.DeliveryRateCapped) || res.RouteOutcome != "routed" {
		t.Fatalf("quota after filtered = (%+v, %v)", res, err)
	}
	if len(del.calls()) != 1 {
		t.Fatalf("rate-capped event delivered: %+v", del.calls())
	}

	unknown, err := s.Save(automations.Automation{
		Name: "Unknown target", Prompt: "Review.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGitHub,
		TargetSessionID: "sess-unknown", OwnedOnly: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ev3 := ev
	ev3.PRNumber, ev3.URL, ev3.EventKey = 9, "https://github.com/example/monorepo/pull/9", "github:example/monorepo#9@ghi"
	res, err = s.TriggerWebhook(unknown.ID, ev3)
	if err != nil || res.Status != string(automations.DeliveryFiltered) || res.RouteReason != ownership.ReasonNotOwned {
		t.Fatalf("unknown target workstream = (%+v, %v)", res, err)
	}
}

func TestLegacyWebhookGateBlocksLifecycleAfterPayloadFilter(t *testing.T) {
	del := &fakeDeliverer{}
	s := New(Config{
		Dir: t.TempDir(), Starter: newWebhookTestStarter(), Deliver: del,
		Hold: func() func() { return func() {} },
	})
	defer s.Close()
	saved, err := s.Save(automations.Automation{
		Name: "Legacy hook", Prompt: "Review.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGitHub,
		TargetSessionID: "sess-1", DeliveryMode: automations.DeliveryModeNotice,
	})
	if err != nil {
		t.Fatal(err)
	}
	merged := automations.WebhookEvent{
		Platform: "github", EventType: "pull_request", Action: "merged",
		Repo: "example/monorepo", URL: "https://github.com/example/monorepo/pull/5", PRNumber: 5,
		EventKey: "github:example/monorepo#5@merge", Summary: "github: example/monorepo #5 (merged)",
	}
	res, err := s.TriggerWebhook(saved.ID, merged)
	if err != nil || res.Status != string(automations.DeliverySkipped) || res.Reason != "event is not enabled for this automation" {
		t.Fatalf("merged on legacy automation = (%+v, %v)", res, err)
	}
	if len(del.calls()) != 0 {
		t.Fatalf("merged event delivered: %+v", del.calls())
	}
	opened := merged
	opened.Action, opened.EventKey, opened.Summary = "opened", "github:example/monorepo#5@open", "github: example/monorepo #5 (opened)"
	res, err = s.TriggerWebhook(saved.ID, opened)
	if err != nil || res.Status != string(automations.DeliveryDispatched) {
		t.Fatalf("opened on legacy automation = (%+v, %v)", res, err)
	}
	if len(del.calls()) != 1 {
		t.Fatalf("opened delivery = %+v", del.calls())
	}

	regexSaved, err := s.Save(automations.Automation{
		Name: "Regex legacy", Prompt: "Review.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGitHub,
		TargetSessionID: "sess-2", DeliveryMode: automations.DeliveryModeNotice,
		PayloadRegex: "opened",
	})
	if err != nil {
		t.Fatal(err)
	}
	merged.EventKey = "github:example/monorepo#6@merge"
	res, err = s.TriggerWebhookBody(context.Background(), regexSaved.ID, merged, []byte(`{"action":"closed"}`))
	if err != nil || res.Status != string(automations.DeliveryFiltered) || !strings.Contains(res.Reason, "payload") {
		t.Fatalf("payload filter should run before legacy gate = (%+v, %v)", res, err)
	}
}

func TestOwnedOnlyToolCreateUpdateListAndValidation(t *testing.T) {
	h := setupToolHarness(t)
	text, err := callAs(t, h, "orch-1", ToolCreate, map[string]any{
		"name": "Owned hook", "prompt": "Review events.", "trigger": "webhook",
		"webhook_provider": "github", "target_session_id": "current", "owned_only": true,
	})
	if err != nil {
		t.Fatalf("create owned_only: %v", err)
	}
	if !strings.Contains(text, `"automationId": "owned-hook"`) {
		t.Fatalf("create result = %s", text)
	}
	it, err := h.s.Get("owned-hook")
	if err != nil || !it.OwnedOnly || it.Prompt != "Review events." {
		t.Fatalf("saved owned = (%+v, %v)", it, err)
	}
	text, err = callAs(t, h, "orch-1", ToolList, map[string]any{})
	if err != nil || !strings.Contains(text, `"ownedOnly": true`) {
		t.Fatalf("list owned = %q %v", text, err)
	}
	if _, err := callAs(t, h, "orch-1", ToolUpdate, map[string]any{"id": "owned-hook", "owned_only": false}); err != nil {
		t.Fatalf("update owned_only false: %v", err)
	}
	if it, _ := h.s.Get("owned-hook"); it.OwnedOnly {
		t.Fatalf("owned_only not cleared: %+v", it)
	}
	if _, err := callAs(t, h, "orch-1", ToolUpdate, map[string]any{"id": "owned-hook", "owned_only": true}); err != nil {
		t.Fatalf("update owned_only true: %v", err)
	}
	if it, _ := h.s.Get("owned-hook"); !it.OwnedOnly {
		t.Fatalf("owned_only not set: %+v", it)
	}

	if _, err := callAs(t, h, "client-1", ToolCreate, map[string]any{
		"name": "Missing target", "prompt": "Review.", "trigger": "webhook",
		"webhook_provider": "github", "owned_only": true,
	}); err == nil || !strings.Contains(err.Error(), "needs a Workstream session") {
		t.Fatalf("owned_only without target = %v", err)
	}
	if _, err := callAs(t, h, "client-1", ToolCreate, map[string]any{
		"name": "Schedule owned", "prompt": "Review.", "schedule": "0 9 * * *", "owned_only": true,
	}); err == nil || !strings.Contains(err.Error(), "only for webhook") {
		t.Fatalf("owned_only on schedule = %v", err)
	}
	if _, err := callAs(t, h, "client-1", ToolCreate, map[string]any{
		"name": "Bad owned", "prompt": "Review.", "trigger": "webhook",
		"webhook_provider": "github", "target_session_id": "current", "owned_only": "yes",
	}); err == nil || !strings.Contains(err.Error(), "must be true or false") {
		t.Fatalf("non-bool owned_only = %v", err)
	}
	if _, err := callAs(t, h, "orch-1", ToolCreate, map[string]any{
		"name": "Other owned", "prompt": "Review.", "trigger": "webhook",
		"webhook_provider": "github", "target_session_id": "other-1", "owned_only": true,
	}); err == nil {
		t.Fatal("orchestrator created owned_only targeting another workstream")
	}
	if _, err := callAs(t, h, "agent-1", ToolCreate, map[string]any{
		"name": "Agent owned", "prompt": "Review.", "trigger": "webhook",
		"webhook_provider": "github", "target_session_id": "current", "owned_only": true,
	}); err == nil {
		t.Fatal("agent created owned_only automation")
	}
}
func TestOwnedOnlyResolutionDoesNotHoldSchedulerLock(t *testing.T) {
	del := &fakeDeliverer{}
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseFn := func() { releaseOnce.Do(func() { close(release) }) }
	s := New(Config{
		Dir: t.TempDir(), Starter: newWebhookTestStarter(), Deliver: del,
		Hold: func() func() { return func() {} },
		Access: ToolAccess{WorkstreamOf: func(id string) string {
			if id == "sess-1" {
				return "ws-pay"
			}
			return ""
		}},
		Ownership: func(context.Context, automations.WebhookEvent) ownership.Decision {
			close(started)
			<-release
			return ownership.Decision{
				Matched: true, WorkstreamID: "ws-pay", WorkstreamName: "Payments",
				AgentSessionID: "ses-1", AgentName: "API", Reason: ownership.ReasonPROwner,
			}
		},
	})
	defer func() { releaseFn(); s.Close() }()
	saved, err := s.Save(automations.Automation{
		Name: "Owned hook", Prompt: "Review.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGitHub,
		TargetSessionID: "sess-1", DeliveryMode: automations.DeliveryModeNotice, OwnedOnly: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ev := automations.WebhookEvent{
		Platform: "github", EventType: "pull_request", Action: "opened",
		Repo: "example/monorepo", RepoURL: "https://github.com/example/monorepo",
		URL: "https://github.com/example/monorepo/pull/7", PRNumber: 7,
		EventKey: "github:example/monorepo#7@lock", Summary: "opened",
	}
	type outcome struct {
		res WebhookResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := s.TriggerWebhook(saved.ID, ev)
		done <- outcome{res: res, err: err}
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("ownership resolution did not start")
	}

	getDone := make(chan error, 1)
	go func() {
		_, err := s.Get(saved.ID)
		getDone <- err
	}()
	select {
	case err := <-getDone:
		if err != nil {
			t.Fatalf("Get during ownership resolution: %v", err)
		}
	case <-time.After(2 * time.Second):
		releaseFn()
		t.Fatal("Scheduler.Get blocked while ownership resolution was running")
	}
	releaseFn()
	select {
	case out := <-done:
		if out.err != nil || out.res.Status != string(automations.DeliveryDispatched) || out.res.RouteOutcome != "routed" {
			t.Fatalf("owned dispatch = (%+v, %v)", out.res, out.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("webhook did not finish after ownership resolution")
	}
	if calls := del.calls(); len(calls) != 1 || calls[0].TargetSessionID != "sess-1" {
		t.Fatalf("delivery calls = %+v", calls)
	}
}

func TestExtensionProviderEventPassesLegacyGate(t *testing.T) {
	del := &fakeDeliverer{}
	s := New(Config{
		Dir: t.TempDir(), Starter: newWebhookTestStarter(), Deliver: del,
		Hold: func() func() { return func() {} },
	})
	defer s.Close()
	ext := uniqueExtensionProvider("phase1-legacy-ext", func(name string) webhook.Provider {
		return extTestProvider{name: name, label: "Legacy Ext"}
	})
	saved, err := s.Save(automations.Automation{
		Name: "Legacy target", Prompt: "Review.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: ext, TargetSessionID: "sess-1", DeliveryMode: automations.DeliveryModeNotice,
	})
	if err != nil {
		t.Fatal(err)
	}
	ev := automations.WebhookEvent{
		Provider: ext, Platform: "github", EventType: "pull_request", Action: "merged",
		Repo: "example/monorepo", URL: "https://github.com/example/monorepo/pull/5", PRNumber: 5,
		EventKey: ext + "#5", Summary: "extension merged",
	}
	res, err := s.TriggerWebhook(saved.ID, ev)
	if err != nil || res.Status != string(automations.DeliveryDispatched) {
		t.Fatalf("extension merged event = (%+v, %v)", res, err)
	}
	if calls := del.calls(); len(calls) != 1 {
		t.Fatalf("extension provider event did not deliver: %+v", calls)
	}
	builtin := ev
	builtin.Provider, builtin.EventKey = automations.WebhookProviderGitHub, "github#5"
	res, err = s.TriggerWebhook(saved.ID, builtin)
	if err != nil || res.Status != string(automations.DeliverySkipped) {
		t.Fatalf("built-in merged event = (%+v, %v)", res, err)
	}
	if calls := del.calls(); len(calls) != 1 {
		t.Fatalf("built-in merged event delivered: %+v", calls)
	}
}

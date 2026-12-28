package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

func TestAutomationTestDeliveryButtonCurlSnippetAndPausedReason(t *testing.T) {
	fake := boundAutomationFake(t)
	at := time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339)
	a := &fake.list[0]
	a.Paused = true
	a.PausedReason = "Paused automatically after repeated failures."
	a.LastDelivery = &gateway.AutomationDelivery{ID: "d_prev", At: at, Trigger: "webhook", Status: "failed", Reason: "daemon_unavailable"}
	fake.deliveries["daily-review"] = []gateway.AutomationDelivery{*a.LastDelivery}
	h := automationsHarnessWithWorkstreams(t, fake, boundAutomationWorkstreams(), nil)
	closeTransport(t, h)
	h.tt.Resize(1440, 1300)
	h.click("Automations")
	h.until("the automation row", func() bool { return h.hasText("Daily review") })
	h.click("Daily review")
	h.until("detail with test delivery and paused reason", func() bool {
		return h.hasText("Paused automatically after repeated failures.") && h.hasButton("Send test event") && h.finds("curl example")
	})
	if !h.hasText("Replace <secret> with the webhook secret. The real secret is never shown here.") {
		t.Fatalf("missing curl help: %q", h.tt.Texts())
	}
	if h.hasText("whsec_initial_secret_0001") || h.hasText("whsec_rotated_secret_0002") {
		t.Fatalf("a real secret is shown: %q", h.tt.Texts())
	}
	h.click("Copy curl example")
	snippet := h.tt.Clipboard()
	if !strings.Contains(snippet, "https://relay.example/c/test-relay/webhooks/daily-review") ||
		!strings.Contains(snippet, "X-Webhook-Secret: <secret>") || strings.Contains(snippet, "whsec_") {
		t.Fatalf("curl snippet %q", snippet)
	}
	h.click("Send test event")
	h.until("test delivery notice", func() bool {
		return h.hasText("Test event delivered.")
	})
	if !slices.ContainsFunc(fake.deliveries["daily-review"], func(d gateway.AutomationDelivery) bool { return d.ID == "d_test" && d.Trigger == "test" }) {
		t.Fatalf("test delivery not recorded: %+v", fake.deliveries["daily-review"])
	}
	h.shot("events-p2-test-delivery")
	h.assertClean()
}

func TestWorkstreamAutomationDetailTestDeliveryCurlAndPausedReason(t *testing.T) {
	auto := wsAutomationTestFixture()
	for i := range auto.list {
		if auto.list[i].ID == "ws-paused" {
			auto.list[i].PausedReason = "The session it delivers to was archived."
		}
	}
	w := paymentWorkstream()
	w.PreviousOrchestratorIDs = []string{"orch-old"}
	w.Agents[1].PreviousSessionIDs = []string{"agent-2-old"}
	other := gateway.Workstream{ID: "ws-2", Title: "Billing", OrchestratorID: "orch-2"}
	h := automationsHarnessWithWorkstreamsOn(t, workstreamsScenario(), auto, &fakeWorkstreams{list: []gateway.Workstream{w, other}}, nil)
	closeTransport(t, h)
	h.openOrchestrator()
	openWsAutomationsTab(t, h)
	h.until("list", func() bool { return h.hasText("Alert triage") && h.hasText("Paused monitor") })
	h.click("Paused monitor")
	h.until("paused reason in compact detail", func() bool {
		return h.hasText("The session it delivers to was archived.") && h.finds("Open in Automations page")
	})
	h.click("Alert triage")
	h.until("webhook detail with curl and test button", func() bool {
		return h.hasButton("Send test event") && h.finds("curl example") && h.hasButton("Copy curl example")
	})
	h.tt.Resize(1440, 1400)
	h.settle()
	h.click("Copy curl example")
	if s := h.tt.Clipboard(); !strings.Contains(s, "X-Webhook-Secret: <secret>") || !strings.Contains(s, "/webhooks/ws-hook") {
		t.Fatalf("compact curl snippet %q", s)
	}
	h.click("Send test event")
	h.until("compact test delivery notice", func() bool { return h.hasText("Test event delivered.") })
	h.assertClean()
}

func TestAgentsRowRepeatIconAndPopoverForAssociatedAutomations(t *testing.T) {
	at := time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339)
	next := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	auto := &fakeAutomations{
		list: []gateway.Automation{
			{
				ID: "hook-1", Name: "Alert triage", TargetSessionID: "agent-1",
				TriggerMode: automations.TriggerModeWebhook, WebhookProvider: automations.WebhookProviderGitHub,
				NextRunAt:    next,
				LastDelivery: &gateway.AutomationDelivery{ID: "d2", At: at, Trigger: "webhook", Status: "dispatched", Summary: "github: acme/pay #7 opened"},
			},
			{
				ID: "old-feed", Name: "Old agent feed", TargetSessionID: "agent-1-old", Paused: true,
				PausedReason: "The session it delivers to was archived.",
				Schedule:     "0 9 * * *", NextRunAt: next,
				LastDelivery: &gateway.AutomationDelivery{ID: "d3", At: at, Trigger: "schedule", Status: "failed", Reason: "daemon_unavailable"},
			},
		},
		runs: map[string][]gateway.AutomationRun{},
		deliveries: map[string][]gateway.AutomationDelivery{
			"hook-1":   {{ID: "d2", At: at, Trigger: "webhook", Status: "dispatched", Summary: "github: acme/pay #7 opened"}},
			"old-feed": {{ID: "d3", At: at, Trigger: "schedule", Status: "failed", Reason: "daemon_unavailable"}},
		},
	}
	w := paymentWorkstream()
	w.Agents = []gateway.WorkstreamAgent{
		{SessionID: "agent-1", PreviousSessionIDs: []string{"agent-1-old"}, Title: "gRPC endpoints", Branch: "droi/grpc-endpoints", CreatedAt: at},
		{SessionID: "agent-2", PreviousSessionIDs: []string{"agent-2-old"}, Title: "Client switch", Branch: "droi/client-switch", CreatedAt: at},
		{SessionID: "agent-4", Title: "Ordinary worker", Branch: "droi/ordinary", CreatedAt: at},
	}
	h := automationsHarnessWithWorkstreamsOn(t, workstreamsScenario(), auto, &fakeWorkstreams{list: []gateway.Workstream{w}}, nil)
	closeTransport(t, h)
	h.openOrchestrator()
	h.tt.Resize(1440, 1100)
	h.until("agents panel rows", func() bool {
		return h.hasText("gRPC endpoints") && h.hasText("Client switch") && h.hasText("Ordinary worker")
	})
	icons := []ui.AccessInfo{}
	for _, a := range h.tt.AccessAll() {
		if a.Role == ui.RoleButton && a.Name == "Session automations" {
			icons = append(icons, a)
		}
	}
	if len(icons) != 1 {
		t.Fatalf("got %d Session automations buttons, want 1 (only associated agents): %+v", len(icons), icons)
	}
	// The first associated row (agent-1) has an active automation and a next run.
	hasNext := func() bool { _, ok := h.findPrefix("Next run"); return ok }
	h.click("Session automations")
	h.until("automation popover", func() bool {
		return h.hasText("Alert triage") && h.hasText("Dispatched") && hasNext() && h.hasButton("Pause automation")
	})
	_ = at
	h.shot("events-p2-agents-repeat-popover")
	// Quick pause updates the Host through the Gateway.
	h.click("Pause automation")
	h.until("quick pause from popover", func() bool {
		return slices.Contains(auto.calls(&auto.paused), "pause hook-1") && h.hasButton("Resume automation")
	})
	// Clicking the automation opens its detail page.
	h.click("Alert triage")
	h.until("automation detail from popover", func() bool {
		r := h.a.Route()
		return r.Name == "automations" && r.Automation == "hook-1"
	})
	h.assertClean()
}

func TestAgentsRepeatPopoverResolvesPreviousSessionIDAndAllPaused(t *testing.T) {
	at := time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339)
	next := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	auto := &fakeAutomations{
		list: []gateway.Automation{{
			ID: "old-feed", Name: "Old agent feed", TargetSessionID: "agent-2-old", Paused: true,
			PausedReason: "The session it delivers to was archived.",
			Schedule:     "*/15 * * * *", NextRunAt: next,
			LastDelivery: &gateway.AutomationDelivery{ID: "d3", At: at, Trigger: "schedule", Status: "failed", Reason: "daemon_unavailable"},
		}},
		runs:       map[string][]gateway.AutomationRun{},
		deliveries: map[string][]gateway.AutomationDelivery{"old-feed": {{ID: "d3", At: at, Trigger: "schedule", Status: "failed", Reason: "daemon_unavailable"}}},
	}
	w := paymentWorkstream()
	w.Agents = []gateway.WorkstreamAgent{
		{SessionID: "agent-2", PreviousSessionIDs: []string{"agent-2-old"}, Title: "Client switch", Branch: "droi/client-switch", CreatedAt: at},
		{SessionID: "agent-4", Title: "Ordinary worker", Branch: "droi/ordinary", CreatedAt: at},
	}
	h := automationsHarnessWithWorkstreamsOn(t, workstreamsScenario(), auto, &fakeWorkstreams{list: []gateway.Workstream{w}}, nil)
	closeTransport(t, h)
	h.openOrchestrator()
	h.until("agent rows", func() bool { return h.hasText("Client switch") && h.hasText("Ordinary worker") })
	count := 0
	for _, a := range h.tt.AccessAll() {
		if a.Role == ui.RoleButton && a.Name == "Session automations" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("got %d repeat icons, want 1: %+v", count, h.tt.AccessAll())
	}
	hasNext := func() bool { _, ok := h.findPrefix("Next run"); return ok }
	h.click("Session automations")
	h.until("paused popover lists previous-id automation", func() bool {
		return h.hasText("Old agent feed") && h.hasText("Failed") && h.hasButton("Resume automation") && hasNext() && h.hasText("Schedule")
	})
	h.click("Resume automation")
	h.until("resume from popover", func() bool {
		return slices.Contains(auto.calls(&auto.paused), "resume old-feed") && h.hasButton("Pause automation")
	})
	h.assertClean()
}

func TestAutomationsBySessionMapsCurrentAndPreviousIDs(t *testing.T) {
	w := gateway.Workstream{
		ID: "ws-1", OrchestratorID: "orch", PreviousOrchestratorIDs: []string{"orch-old"},
		Agents: []gateway.WorkstreamAgent{
			{SessionID: "a1", PreviousSessionIDs: []string{"a1-old"}},
			{SessionID: "a2"},
		},
	}
	list := []gateway.Automation{
		{ID: "o", Name: "Orch", TargetSessionID: "orch-old"},
		{ID: "x", Name: "X", TargetSessionID: "a1-old"},
		{ID: "y", Name: "Y", TargetSessionID: "a1"},
		{ID: "none", Name: "None"},
		{ID: "other", Name: "Other", TargetSessionID: "elsewhere"},
	}
	m := wsAutomationsBySession(list, w)
	if len(m["orch"]) != 1 || m["orch"][0].ID != "o" {
		t.Fatalf("orchestrator mapping %+v", m)
	}
	if got := []string{m["a1"][0].ID, m["a1"][1].ID}; !slices.Equal(got, []string{"x", "y"}) {
		t.Fatalf("agent mapping %+v", m)
	}
	if len(m["a2"]) != 0 || len(m["elsewhere"]) != 0 {
		t.Fatalf("unexpected mapping %+v", m)
	}
}

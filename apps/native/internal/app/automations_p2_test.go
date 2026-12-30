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
	a.MaxRunsPerHour = 10
	a.MaxRunsPerDay = 25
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
	if !h.hasText("GitHub uses X-Hub-Signature-256 (HMAC-SHA256 of the request body with the webhook secret); Codeup uses X-Codeup-Token. Use Send test event to test without signing.") {
		t.Fatalf("missing curl help: %q", h.tt.Texts())
	}
	if h.hasText("whsec_initial_secret_0001") || h.hasText("whsec_rotated_secret_0002") {
		t.Fatalf("a real secret is shown: %q", h.tt.Texts())
	}
	if !h.hasText("Hourly limit") || !h.hasText("Daily limit") || !h.hasText("25") {
		t.Fatalf("missing daily limit fact: %q", h.tt.Texts())
	}
	h.click("Copy curl example")
	snippet := h.tt.Clipboard()
	if !strings.Contains(snippet, "https://relay.example/c/test-relay/webhooks/daily-review") ||
		!strings.Contains(snippet, "X-Hub-Signature-256: sha256=<hmac>") || !strings.Contains(snippet, "X-GitHub-Event: ping") ||
		strings.Contains(snippet, "X-Webhook-Secret") || strings.Contains(snippet, "whsec_") {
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
	h.until("paused reason in detail dialog", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return dialog && h.hasText("The session it delivers to was archived.") && h.finds("Open in Automations page")
	})
	h.tt.Key(0, ui.KeyEscape)
	h.until("paused dialog closed", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return !dialog
	})
	h.click("Alert triage")
	h.until("webhook detail with curl and test button", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return dialog && h.finds("curl example") && h.finds("Copy curl example") && h.hasButton("Send test event")
	})
	h.tt.Resize(1440, 1400)
	h.settle()
	clickRole(t, h, ui.RoleButton, "Copy curl example")
	if s := h.tt.Clipboard(); !strings.Contains(s, "X-Hub-Signature-256: sha256=<hmac>") || !strings.Contains(s, "X-GitHub-Event: ping") ||
		strings.Contains(s, "X-Webhook-Secret") || strings.Contains(s, "whsec_") || !strings.Contains(s, "/webhooks/ws-hook") {
		t.Fatalf("compact curl snippet %q", s)
	}
	clickRole(t, h, ui.RoleButton, "Send test event")
	h.until("compact test delivery notice", func() bool { return h.hasText("Test event delivered.") })
	h.assertClean()
}

func TestAgentsRowAutomationTriggerAndPopoverForAssociatedAutomations(t *testing.T) {
	at := time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339)
	next := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	auto := &fakeAutomations{
		list: []gateway.Automation{
			{
				ID: "hook-1", Name: "Alert triage", TargetSessionID: "agent-1",
				Schedule: "0 9 * * *", NextRunAt: next,
				LastDelivery: &gateway.AutomationDelivery{ID: "d2", At: at, Trigger: "schedule", Status: "dispatched", Summary: "Checked overnight pull requests"},
			},
			{
				ID: "old-feed", Name: "Old agent feed", TargetSessionID: "agent-1-old", Paused: true,
				PausedReason: "The session it delivers to was archived.",
				TriggerMode:  automations.TriggerModeWebhook, WebhookProvider: automations.WebhookProviderGitHub,
				NextRunAt:    next,
				LastDelivery: &gateway.AutomationDelivery{ID: "d3", At: at, Trigger: "webhook", Status: "failed", Reason: "daemon_unavailable"},
			},
		},
		runs: map[string][]gateway.AutomationRun{},
		deliveries: map[string][]gateway.AutomationDelivery{
			"hook-1":   {{ID: "d2", At: at, Trigger: "schedule", Status: "dispatched", Summary: "Checked overnight pull requests"}},
			"old-feed": {{ID: "d3", At: at, Trigger: "webhook", Status: "failed", Reason: "daemon_unavailable"}},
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
	// The automations list is read separately from the Workstream; wait for
	// its row action before asserting which agents carry the trigger.
	const triggerLabel = "View automations for gRPC endpoints"
	h.until("associated agent automation buttons", func() bool {
		for _, a := range h.tt.AccessAll() {
			if a.Role == ui.RoleButton && a.Name == triggerLabel {
				return true
			}
		}
		return false
	})
	icons := []ui.AccessInfo{}
	for _, a := range h.tt.AccessAll() {
		if a.Role == ui.RoleButton && a.Name == triggerLabel {
			icons = append(icons, a)
		}
	}
	if len(icons) != 1 {
		t.Fatalf("got %d automation trigger buttons, want 1 (only associated agents): %+v", len(icons), icons)
	}
	// The active scheduled automation shows its next run; the paused one
	// never shows a next run even if its snapshot carries one.
	countNextRun := func() int {
		n := 0
		for _, s := range h.tt.Texts() {
			if strings.HasPrefix(s, "Next run ") {
				n++
			}
		}
		return n
	}
	h.click(triggerLabel)
	h.until("automation popover", func() bool {
		return h.hasText("Alert triage") && h.hasText("Old agent feed") && h.hasText("Dispatched") && h.hasButton("Pause automation")
	})
	if countNextRun() != 1 {
		t.Fatalf("popover next runs = %d, want 1 (active only): %q", countNextRun(), h.tt.Texts())
	}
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

func TestAgentsAutomationTriggerResolvesPreviousSessionIDAndAllPaused(t *testing.T) {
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
	const triggerLabel = "View automations for Client switch (all paused)"
	count := 0
	for _, a := range h.tt.AccessAll() {
		if a.Role == ui.RoleButton && a.Name == triggerLabel {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("got %d all-paused automation triggers, want 1: %+v", count, h.tt.AccessAll())
	}
	h.click(triggerLabel)
	h.until("paused popover lists previous-id automation", func() bool {
		return h.hasText("Old agent feed") && h.hasText("Failed") && h.hasButton("Resume automation") && h.hasText("Schedule")
	})
	for _, s := range h.tt.Texts() {
		if strings.HasPrefix(s, "Next run ") {
			t.Fatalf("paused automation shows a next run: %q", s)
		}
	}
	h.click("Resume automation")
	h.until("resume from popover", func() bool {
		return slices.Contains(auto.calls(&auto.paused), "resume old-feed") && h.hasButton("Pause automation")
	})
	h.assertClean()
}

func TestWebhookCurlExampleByProvider(t *testing.T) {
	endpoint := "https://relay.example/c/relay-id/webhooks/demo"
	cases := []struct {
		provider string
		want     []string
		not      []string
		help     []string
	}{
		{automations.WebhookProviderGeneric, []string{"X-Webhook-Secret: <secret>", "-d '{\"event\":\"test\",\"message\":\"hello\"}'"}, []string{"X-Hub-Signature-256", "X-Codeup-Token"}, []string{"Replace <secret> with the webhook secret."}},
		{automations.WebhookProviderCodeup, []string{"X-Codeup-Token: <secret>", "Codeup-Event: Merge Request Hook", "\"local_id\":1", "\"project_id\":1"}, []string{"X-Webhook-Secret", "X-Hub-Signature-256"}, []string{"Replace <secret> with the webhook secret."}},
		{automations.WebhookProviderGitHub, []string{"X-GitHub-Event: ping", "X-Hub-Signature-256: sha256=<hmac>", "-d '{\"zen\":\"ping\"}'"}, []string{"X-Webhook-Secret", "X-Codeup-Token"}, []string{"HMAC-SHA256", "Send test event"}},
		{automations.WebhookProviderGit, []string{"X-GitHub-Event: ping", "X-Hub-Signature-256: sha256=<hmac>"}, []string{"X-Webhook-Secret"}, []string{"X-Hub-Signature-256", "X-Codeup-Token", "Send test event"}},
		{"", []string{"X-Hub-Signature-256: sha256=<hmac>"}, []string{"X-Webhook-Secret"}, []string{"Send test event"}},
		{"custom-provider", nil, []string{"X-Webhook-Secret", "X-Codeup-Token", "X-Hub-Signature-256"}, []string{"requires its own signature headers", "Send test event"}},
	}
	for _, tc := range cases {
		e := gateway.Automation{WebhookURL: endpoint, WebhookProvider: tc.provider}
		snippet, help := webhookCurlExample(e)
		if tc.provider == "custom-provider" {
			if snippet != "" {
				t.Errorf("%s snippet = %q, want empty", tc.provider, snippet)
			}
		} else if !strings.Contains(snippet, "curl -X POST '"+endpoint+"'") {
			t.Errorf("%s snippet lacks endpoint: %q", tc.provider, snippet)
		}
		for _, want := range tc.want {
			if !strings.Contains(snippet, want) {
				t.Errorf("%s snippet lacks %q: %q", tc.provider, want, snippet)
			}
		}
		for _, bad := range tc.not {
			if strings.Contains(snippet, bad) {
				t.Errorf("%s snippet must not contain %q: %q", tc.provider, bad, snippet)
			}
		}
		for _, want := range tc.help {
			if !strings.Contains(help, want) {
				t.Errorf("%s help lacks %q: %q", tc.provider, want, help)
			}
		}
		if strings.Contains(snippet+help, "whsec_") {
			t.Errorf("%s example leaks a secret: %q %q", tc.provider, snippet, help)
		}
	}
	if snippet, help := webhookCurlExample(gateway.Automation{WebhookProvider: automations.WebhookProviderGeneric}); snippet != "" || help == "" {
		t.Errorf("empty endpoint = (%q, %q)", snippet, help)
	}
}

func TestAutomationNextRunHidesPausedAndWebhook(t *testing.T) {
	now := time.Date(2026, 11, 5, 8, 0, 0, 0, time.UTC)
	next := "2026-11-05T10:00:00Z"
	active := gateway.Automation{NextRunAt: next}
	if got := automationNextRunLabel(active, now); !strings.HasPrefix(got, "Next run ") {
		t.Fatalf("active schedule next run = %q", got)
	}
	if got := automationNextRunLabel(gateway.Automation{NextRunAt: next, Paused: true}, now); got != "" {
		t.Fatalf("paused next run = %q", got)
	}
	if got := automationNextRunLabel(gateway.Automation{NextRunAt: next, TriggerMode: automations.TriggerModeWebhook}, now); got != "" {
		t.Fatalf("webhook next run = %q", got)
	}
	if got := automationNextRunLabel(gateway.Automation{NextRunAt: ""}, now); got != "" {
		t.Fatalf("missing next run = %q", got)
	}
	if got := automationNextRunLabel(gateway.Automation{NextRunAt: "not-a-time"}, now); got != "" {
		t.Fatalf("invalid next run = %q", got)
	}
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

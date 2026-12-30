package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

// clickRole clicks the center of the first accessible element with role and name.
func clickRole(t *testing.T, h *harness, role ui.AccessRole, name string) {
	t.Helper()
	info, ok := h.tt.AccessByRole(role, name)
	if !ok {
		t.Fatalf("no role %v named %q: %q", role, name, h.tt.Texts())
	}
	keepTime(h.tt)
	h.tt.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: info.Bounds.Y + info.Bounds.H/2})
	h.frame()
}

// openWsAutomationsTab opens the Automations tab of the Workstream panel.
func openWsAutomationsTab(t *testing.T, h *harness) {
	t.Helper()
	info, ok := h.tt.AccessByRole(ui.RoleTab, "Automations")
	if !ok || info.Bounds.W <= 0 || info.Bounds.H <= 0 {
		t.Fatalf("Automations tab is not visible: %+v ok=%v: %q", info.Bounds, ok, h.tt.Texts())
	}
	clickRole(t, h, ui.RoleTab, "Automations")
	h.until("the Automations panel", func() bool { return h.finds("Search automations") })
}

func wsAutomationTestFixture() *fakeAutomations {
	at := time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339)
	auto := &fakeAutomations{
		list: []gateway.Automation{
			{
				ID: "ws-hook", Name: "Alert triage", Prompt: "Summarize the event and say what needs action.",
				TargetSessionID: "agent-1", DeliveryMode: automations.DeliveryModeWake,
				TriggerMode: automations.TriggerModeWebhook, WebhookProvider: automations.WebhookProviderGitHub,
				WebhookPath: "/webhooks/ws-hook", WebhookURL: "https://relay.example/c/test-relay/webhooks/ws-hook",
				PayloadRegex: "pull_request", MaxRunsPerHour: 10,
				LastDelivery: &gateway.AutomationDelivery{
					ID: "d2", Trigger: "webhook", Summary: "github: pull_request opened", Status: "dispatched",
					TargetSessionID: "agent-1", Mode: automations.DeliveryModeWake, At: at,
				},
			},
			{
				ID: "ws-sched", Name: "Nightly review", Prompt: "Review overnight changes.",
				Schedule: "0 9 * * *", TargetSessionID: "orch-1", DeliveryMode: automations.DeliveryModeNotice,
				LastDelivery: &gateway.AutomationDelivery{
					ID: "d3", Trigger: "schedule", Reason: "daemon_unavailable", Status: "failed",
					TargetSessionID: "orch-1", Mode: automations.DeliveryModeNotice, At: at,
				},
			},
			{
				ID: "ws-paused", Name: "Paused monitor", Prompt: "Check the queue.",
				Schedule: "*/15 * * * *", TargetSessionID: "agent-2", Paused: true,
			},
			{
				ID: "ws-prev", Name: "Old handoff", Prompt: "Follow the previous orchestrator.",
				TargetSessionID: "orch-old", DeliveryMode: automations.DeliveryModeWake,
			},
			{
				ID: "ws-prev-agent", Name: "Old agent feed", Prompt: "Follow a previous agent session.",
				TargetSessionID: "agent-2-old", DeliveryMode: automations.DeliveryModeWake,
				TriggerMode: automations.TriggerModeWebhook, WebhookProvider: automations.WebhookProviderGeneric,
				WebhookPath: "/webhooks/ws-prev-agent",
			},
			{
				ID: "global", Name: "Global digest", Prompt: "Digest the day.",
				Schedule: "0 8 * * *",
			},
			{
				ID: "other", Name: "Other workstream", Prompt: "Belongs elsewhere.",
				Schedule: "0 7 * * *", TargetSessionID: "orch-2",
			},
		},
		runs: map[string][]gateway.AutomationRun{},
		deliveries: map[string][]gateway.AutomationDelivery{
			"ws-hook": {
				{ID: "d2", Trigger: "webhook", Summary: "github: pull_request opened", Status: "dispatched", At: at},
				{ID: "d1", Trigger: "webhook", Reason: "payload filter", Status: "filtered", At: at},
			},
		},
	}
	return auto
}

func workstreamAutomationsHarness(t *testing.T) (*harness, *fakeAutomations) {
	t.Helper()
	w := paymentWorkstream()
	w.PreviousOrchestratorIDs = []string{"orch-old"}
	w.Agents[1].PreviousSessionIDs = []string{"agent-2-old"}
	other := gateway.Workstream{ID: "ws-2", Title: "Billing", OrchestratorID: "orch-2"}
	auto := wsAutomationTestFixture()
	h := automationsHarnessWithWorkstreamsOn(t, workstreamsScenario(), auto, &fakeWorkstreams{list: []gateway.Workstream{w, other}}, nil)
	closeTransport(t, h)
	h.openOrchestrator()
	return h, auto
}

func TestWorkstreamAutomationsTabListsFiltersAndQuickPause(t *testing.T) {
	h, _ := workstreamAutomationsHarness(t)
	openWsAutomationsTab(t, h)
	h.until("this workstream's automations", func() bool {
		return h.hasText("Alert triage") && h.hasText("Nightly review") && h.hasText("Paused monitor")
	})
	for _, want := range []string{"Old handoff", "Old agent feed", "Dispatched · github: pull_request opened", "Failed · daemon_unavailable"} {
		if !h.hasText(want) {
			t.Fatalf("missing %q in panel: %q", want, h.tt.Texts())
		}
	}
	for _, other := range []string{"Global digest", "Other workstream"} {
		if h.hasText(other) {
			t.Errorf("automation outside the workstream shown: %q: %q", other, h.tt.Texts())
		}
	}

	h.replaceText("Search automations", "night")
	h.until("search narrows the list", func() bool {
		return h.hasText("Nightly review") && !h.hasText("Alert triage") && !h.hasText("Paused monitor")
	})
	h.replaceText("Search automations", "")
	h.until("search cleared", func() bool { return h.hasText("Alert triage") && h.hasText("Paused monitor") })

	h.click("Paused")
	h.until("paused filter", func() bool {
		return h.hasText("Paused monitor") && !h.hasText("Alert triage") && !h.hasText("Nightly review")
	})
	h.click("All")
	h.until("all filter", func() bool { return h.hasText("Alert triage") && h.hasText("Nightly review") })

	h.click("Pause Alert triage")
	h.until("quick pause", func() bool {
		calls := h.tt.Texts()
		_ = calls
		_, ok := h.tt.AccessByRole(ui.RoleButton, "Resume Alert triage")
		return ok && h.hasText("Paused.")
	})
	h.click("Resume Alert triage")
	h.until("quick resume", func() bool {
		_, ok := h.tt.AccessByRole(ui.RoleButton, "Pause Alert triage")
		return ok && h.hasText("Resumed.")
	})

	h.click("Alert triage")
	h.until("automation details dialog", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return dialog && h.hasText("Deliver to") && h.hasText("Wake the session") && h.hasText("Summarize the event and say what needs action.") &&
			h.hasText("All statuses") && !h.hasText("Loading events") && h.hasText("Filtered payload filter")
	})
	if h.hasText("Nightly review") == false {
		t.Fatal("the list disappeared when the detail opened")
	}
	link, ok := h.tt.AccessByRole(ui.RoleLink, "Payment migration · gRPC endpoints")
	if !ok || link.Bounds.W <= 0 {
		t.Fatalf("deliver-to session link missing: %q", h.tt.Texts())
	}
	for _, want := range []string{"https://relay.example/c/test-relay/webhooks/ws-hook", "pull_request", "10", "Events", "github: pull_request opened", "payload filter"} {
		if !h.hasText(want) {
			t.Errorf("detail missing %q: %q", want, h.tt.Texts())
		}
	}
	h.tt.Resize(1440, 1100)
	h.frame()
	h.shot("events-p1b-workstream-automations")
}

func TestWorkstreamWebhookCreateClearingMaxRunsMeansUnlimited(t *testing.T) {
	h, auto := workstreamAutomationsHarness(t)
	openWsAutomationsTab(t, h)
	h.until("list", func() bool { return h.hasText("Alert triage") })
	clickRole(t, h, ui.RoleButton, "New automation")
	h.until("in-workstream create form", func() bool { return h.finds("Automation name") })
	h.tt.Resize(1440, 1400)
	h.frame()
	clickRole(t, h, ui.RoleTextField, "Automation name")
	h.tt.Type("Unlimited hook")
	clickRole(t, h, ui.RoleTextField, "Automation prompt")
	h.tt.Type("Handle the event.")
	clickRole(t, h, ui.RoleRadio, "Webhook")
	h.until("webhook fields", func() bool {
		return h.finds("Payload filter (regex)") && h.finds("Max runs per hour") && h.finds("Max runs per day")
	})
	clickRole(t, h, ui.RoleTextField, "Max runs per hour")
	h.tt.Key(ui.Cmd, ui.KeyA)
	h.tt.Key(0, ui.KeyBackspace)
	clickRole(t, h, ui.RoleTextField, "Max runs per day")
	h.tt.Type("12")
	h.frame()
	clickRole(t, h, ui.RoleButton, "Create automation")
	h.until("created unlimited", func() bool {
		saved, ok := auto.lastSaved()
		return ok && saved.Name == "Unlimited hook"
	})
	saved, _ := auto.lastSaved()
	if saved.MaxRunsPerHour != 0 || saved.MaxRunsPerDay != 12 || saved.TargetSessionID != "orch-1" || saved.TriggerMode != automations.TriggerModeWebhook {
		t.Fatalf("saved unlimited = %+v", saved)
	}
	h.until("created automation details dialog", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return dialog && h.finds("Unlimited hook")
	})
}

func TestWorkstreamAutomationsDetailLinksEditAndDelete(t *testing.T) {
	h, auto := workstreamAutomationsHarness(t)
	openWsAutomationsTab(t, h)
	h.until("alert row", func() bool { return h.hasText("Alert triage") })
	h.click("Alert triage")
	h.until("detail dialog", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return dialog && h.finds("Open in Automations page")
	})

	clickRole(t, h, ui.RoleLink, "Payment migration · gRPC endpoints")
	h.until("deliver-to session", func() bool {
		r := h.a.Route()
		return r.Name == "session" && r.SessionID == "orch-1" && h.a.wsState("ws-1").Active == "agent-1"
	})
	if _, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details"); dialog {
		t.Fatal("detail dialog stayed open after opening its target session")
	}

	h.a.Go(Route{Name: "session", SessionID: "orch-1"})
	h.frame()
	h.until("workstream page", func() bool { return h.finds("Workstream tabs") })
	if !h.finds("Search automations") {
		openWsAutomationsTab(t, h)
	}
	h.until("alert row third", func() bool { return h.hasText("Alert triage") })
	h.click("Alert triage")
	h.until("detail third", func() bool { return h.finds("Open in Automations page") })
	h.click("Edit automation")
	h.until("edit automation dialog", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Edit automation")
		return dialog && h.finds("Automation name")
	})
	clickRole(t, h, ui.RoleTextField, "Automation name")
	h.tt.Key(ui.Cmd, ui.KeyA)
	h.tt.Type("Alert triage updated")
	clickRole(t, h, ui.RoleButton, "Save changes")
	h.until("edited automation detail", func() bool {
		saved, ok := auto.lastSaved()
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return ok && saved.ID == "ws-hook" && saved.Name == "Alert triage updated" && dialog && h.finds("Alert triage updated")
	})
	h.click("Delete automation")
	h.until("delete dialog", func() bool { return h.hasText("Delete “Alert triage updated”?") })
	h.clickConfirm()
	h.until("deleted automation", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return len(auto.calls(&auto.deleted)) == 1 && auto.calls(&auto.deleted)[0] == "ws-hook" && !dialog
	})
	h.until("deleted notice", func() bool { return h.hasText("Deleted “Alert triage updated”.") })
	if _, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details"); dialog {
		t.Fatal("detail dialog stayed open after deleting")
	}
	h.click("Nightly review")
	h.until("nightly detail", func() bool { return h.finds("Open in Automations page") })
	h.click("Open in Automations page")
	h.until("automations page", func() bool {
		r := h.a.Route()
		return r.Name == "automations" && r.Automation == "ws-sched"
	})
}

func TestWorkstreamAutomationsCreateWebhookShowsOneTimeSecret(t *testing.T) {
	h, auto := workstreamAutomationsHarness(t)
	openWsAutomationsTab(t, h)
	h.until("list", func() bool { return h.hasText("Alert triage") })
	clickRole(t, h, ui.RoleButton, "New automation")
	h.until("in-workstream create form", func() bool { return h.finds("Automation name") })
	for _, gone := range []string{"Session ID", "Paste a Workstream session ID"} {
		if h.hasText(gone) {
			t.Errorf("form shows a manual session id field: %q: %q", gone, h.tt.Texts())
		}
	}
	if !h.finds("Payment migration · Orchestrator") {
		t.Fatalf("default target is not the orchestrator: %q", h.tt.Texts())
	}

	// The target dropdown offers the orchestrator and active agents only.
	h.click("Payment migration · Orchestrator")
	h.until("target menu", func() bool { return h.hasText("Payment migration · Client switch") })
	if !h.hasText("Payment migration · Orchestrator") || !h.hasText("Payment migration · gRPC endpoints") {
		t.Fatalf("target menu misses a valid target: %q", h.tt.Texts())
	}
	if h.hasText("Old cleanup") || strings.Contains(strings.Join(h.tt.Texts(), " "), "Session ID") {
		t.Fatalf("target menu has an archived agent or manual id: %q", h.tt.Texts())
	}
	h.click("Payment migration · gRPC endpoints")

	clickRole(t, h, ui.RoleRadio, "Webhook")
	h.until("webhook fields", func() bool {
		return h.finds("Payload filter (regex)") && h.hasText("After saving, the webhook URL and a one-time secret appear in the automation details. Copy the secret then; it will not be shown again.")
	})
	h.tt.Resize(1440, 1400)
	h.frame()
	h.click("GitHub & Codeup")
	h.until("provider menu", func() bool { return h.hasText("Codeup") && h.hasText("Generic") })
	h.click("GitHub")
	h.until("provider chosen", func() bool { return !h.hasText("Codeup") && h.finds("GitHub") })

	clickRole(t, h, ui.RoleTextField, "Automation name")
	h.tt.Type("Push triage")
	clickRole(t, h, ui.RoleTextField, "Automation prompt")
	h.tt.Type("Summarize the push.")
	clickRole(t, h, ui.RoleTextField, "Payload filter (regex)")
	h.tt.Type("action")
	h.frame()
	h.shot("events-p1b-workstream-create")
	clickRole(t, h, ui.RoleButton, "Create automation")
	h.until("automation created and detail opened", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return dialog && h.hasText("whsec_initial_secret_0001") && h.finds("Push triage")
	})
	if !h.hasText("Copy this secret now. It will not be shown again.") {
		t.Errorf("no one-time secret warning: %q", h.tt.Texts())
	}
	if !h.hasText("https://relay.example/c/test-relay/webhooks/push-triage") {
		t.Errorf("webhook URL not shown: %q", h.tt.Texts())
	}
	h.shot("events-p1b-workstream-created")
	h.click("Copy webhook secret")
	if got := h.tt.Clipboard(); got != "whsec_initial_secret_0001" {
		t.Errorf("clipboard = %q, want the secret", got)
	}
	h.click("Copy webhook URL")
	if got := h.tt.Clipboard(); got != "https://relay.example/c/test-relay/webhooks/push-triage" {
		t.Errorf("clipboard = %q, want the webhook URL", got)
	}
	saved, ok := auto.lastSaved()
	if !ok {
		t.Fatal("nothing saved")
	}
	if saved.Name != "Push triage" || saved.TargetSessionID != "agent-1" || saved.TriggerMode != automations.TriggerModeWebhook ||
		saved.WebhookProvider != automations.WebhookProviderGitHub || saved.PayloadRegex != "action" ||
		saved.MaxRunsPerHour != automations.DefaultMaxRunsPerHour || saved.DeliveryMode != automations.DeliveryModeWake {
		t.Fatalf("saved automation = %+v", saved)
	}

	clickRole(t, h, ui.RoleButton, "Close")
	h.until("detail closed", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return !dialog && !h.hasText("whsec_initial_secret_0001")
	})
	h.click("Push triage")
	h.until("created automation detail hidden secret", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return dialog && h.hasText("Secret is hidden. Rotate to get a new one.") && !h.hasText("whsec_initial_secret_0001")
	})
	if !h.hasText("Push triage") || !h.hasText("action") {
		t.Fatalf("detail misses the created automation: %q", h.tt.Texts())
	}
}

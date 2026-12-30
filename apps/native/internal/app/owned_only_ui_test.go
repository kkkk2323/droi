package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

func TestGlobalOwnedOnlyCheckboxAndFilteredEvent(t *testing.T) {
	fake := boundAutomationFake(t)
	h := automationsHarnessWithWorkstreams(t, fake, boundAutomationWorkstreams(), nil)
	h.tt.Resize(1440, 1400)
	h.frame()
	h.click("Automations")
	h.until("the webhook Automation row", func() bool { return h.hasText("Daily review") && h.hasText("On webhook") })
	h.click("Daily review")
	h.until("the bound Automation detail", func() bool {
		return h.hasText(boundTargetLabel) && h.hasText("Delivery")
	})
	h.click("Edit automation")
	h.until("the editor", func() bool { return h.finds("Automation prompt") && h.finds("Webhook provider") })
	h.until("the ownership checkbox", func() bool {
		_, ok := h.tt.AccessByRole(ui.RoleCheckBox, "Only this Workstream's PRs and branches")
		return ok
	})
	if !h.finds("Only deliver webhook events owned by this Workstream. Other events are filtered without waking the session.") {
		t.Fatalf("ownership help missing: %q", h.tt.Texts())
	}
	clickRole(t, h, ui.RoleCheckBox, "Only this Workstream's PRs and branches")
	h.settle()
	h.shot("phase1-owned-only-ui")
	clickRole(t, h, ui.RoleButton, "Save changes")
	h.until("saved owned automation", func() bool {
		saved, ok := fake.lastSaved()
		return ok && saved.OwnedOnly && h.hasText("Saved.")
	})
	saved, _ := fake.lastSaved()
	if saved.OwnedOnly != true || saved.TargetSessionID != boundTargetID || saved.TriggerMode != automations.TriggerModeWebhook {
		t.Fatalf("saved automation = %+v", saved)
	}
	h.until("ownership fact after save", func() bool {
		return h.hasText("Ownership") && h.hasText("Only this Workstream's PRs and branches")
	})

	at := time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339)
	fake.mu.Lock()
	fake.deliveries["daily-review"] = []gateway.AutomationDelivery{
		{
			ID: "d_3", At: at, Trigger: "webhook", Status: "dispatched",
			RouteOutcome: "routed", RouteReason: "pr_owner", RouteTarget: "Payments/API",
			Summary: "github: github.com/example/monorepo #7 (opened)",
		},
		{
			ID: "d_2", At: at, Trigger: "webhook", Status: "filtered",
			RouteOutcome: "filtered", RouteReason: "not_owned",
			Summary: "github: github.com/example/monorepo #8 (opened)",
		},
		{ID: "d_1", At: at, Trigger: "webhook", Status: "filtered", Reason: "payload filter"},
	}
	fake.mu.Unlock()
	h.a.loadDeliveries("daily-review", true)
	h.until("routed and filtered events", func() bool {
		return h.hasText("routed -> Payments/API (pr_owner)") &&
			h.hasText("filtered (not_owned)") &&
			h.hasText("payload filter")
	})
	texts := strings.ToLower(strings.Join(h.tt.Texts(), " "))
	if strings.Contains(texts, "filtered filtered") || strings.Contains(texts, "filtered · filtered") {
		t.Fatalf("duplicate filtered status in events: %q", h.tt.Texts())
	}
	h.assertClean()
}

func TestWorkstreamOwnedOnlyCheckboxDetailAndFilterReason(t *testing.T) {
	w := paymentWorkstream()
	w.PreviousOrchestratorIDs = []string{"orch-old"}
	w.Agents[1].PreviousSessionIDs = []string{"agent-2-old"}
	other := gateway.Workstream{ID: "ws-2", Title: "Billing", OrchestratorID: "orch-2"}
	auto := wsAutomationTestFixture()
	at := time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339)
	auto.list[0].OwnedOnly = true
	auto.deliveries["ws-hook"] = append([]gateway.AutomationDelivery{{
		ID: "d_owned", Trigger: "webhook", Status: "filtered",
		RouteOutcome: "filtered", RouteReason: "not_owned",
		Summary: "github: github.com/example/monorepo #8 (opened)", At: at,
	}}, auto.deliveries["ws-hook"]...)
	h := automationsHarnessWithWorkstreamsOn(t, workstreamsScenario(), auto, &fakeWorkstreams{list: []gateway.Workstream{w, other}}, nil)
	closeTransport(t, h)
	h.openOrchestrator()

	openWsAutomationsTab(t, h)
	h.until("list", func() bool { return h.hasText("Alert triage") })
	h.click("Alert triage")
	h.until("owned-only detail", func() bool {
		return h.hasText("Ownership") &&
			h.hasText("Only this Workstream's PRs and branches") &&
			h.hasText("filtered (not_owned)")
	})
	texts := strings.ToLower(strings.Join(h.tt.Texts(), " "))
	if strings.Contains(texts, "filtered filtered") || strings.Contains(texts, "filtered · filtered") {
		t.Fatalf("duplicate filtered status in workstream events: %q", h.tt.Texts())
	}

	h.tt.Key(0, ui.KeyEscape)
	h.until("detail closed", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return !dialog
	})
	clickRole(t, h, ui.RoleButton, "New automation")
	h.until("in-workstream create form", func() bool { return h.finds("Automation name") })
	h.tt.Resize(1440, 1400)
	h.frame()
	clickRole(t, h, ui.RoleTextField, "Automation name")
	h.tt.Type("Owned hook")
	clickRole(t, h, ui.RoleTextField, "Automation prompt")
	h.tt.Type("Handle owned events.")
	h.click("Webhook")
	h.until("webhook fields and checkbox", func() bool {
		_, ok := h.tt.AccessByRole(ui.RoleCheckBox, "Only this Workstream's PRs and branches")
		return h.finds("Payload filter (regex)") && ok &&
			h.finds("Only deliver webhook events owned by this Workstream. Other events are filtered without waking the session.")
	})
	clickRole(t, h, ui.RoleCheckBox, "Only this Workstream's PRs and branches")
	clickRole(t, h, ui.RoleButton, "Create automation")
	h.until("saved owned workstream hook", func() bool {
		saved, ok := auto.lastSaved()
		return ok && saved.Name == "Owned hook"
	})
	saved, _ := auto.lastSaved()
	if !saved.OwnedOnly || saved.TriggerMode != automations.TriggerModeWebhook || saved.TargetSessionID == "" {
		t.Fatalf("saved workstream hook = %+v", saved)
	}
	h.until("created detail ownership fact", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return dialog && h.hasText("Owned hook") && h.hasText("Ownership") &&
			h.hasText("Only this Workstream's PRs and branches")
	})

	// The default is off for a new Webhook Automation.
	h.tt.Key(0, ui.KeyEscape)
	h.until("created detail closed", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return !dialog && h.finds("Search automations")
	})
	h.click("New automation")
	h.until("fresh create form", func() bool { return h.finds("Automation name") })
	clickRole(t, h, ui.RoleTextField, "Automation name")
	h.tt.Type("Unfiltered hook")
	clickRole(t, h, ui.RoleTextField, "Automation prompt")
	h.tt.Type("Handle every event.")
	h.click("Webhook")
	h.until("fresh webhook fields", func() bool { return h.finds("Payload filter (regex)") })
	clickRole(t, h, ui.RoleButton, "Create automation")
	h.until("saved unfiltered hook", func() bool {
		saved, ok := auto.lastSaved()
		return ok && saved.Name == "Unfiltered hook"
	})
	unfiltered, _ := auto.lastSaved()
	if unfiltered.OwnedOnly {
		t.Fatalf("new workstream webhook defaulted to OwnedOnly: %+v", unfiltered)
	}
}

package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

func TestGlobalAutomationEditorWebhookFieldsAndValidation(t *testing.T) {
	fake := newFakeAutomations(t)
	h := automationsHarness(t, fake, nil)
	h.tt.Resize(refW, 1500)
	h.openAutomations()
	h.click("New automation")
	h.until("the form", func() bool { return h.finds("Automation name") })
	h.click("Webhook")
	h.until("webhook fields", func() bool {
		return h.finds("Payload filter (regex)") && h.finds("Max runs per hour") && h.finds("Max runs per day")
	})
	if !h.finds("GitHub & Codeup") {
		t.Fatalf("default webhook provider missing: %q", h.tt.Texts())
	}
	h.click("GitHub & Codeup")
	h.until("provider options", func() bool {
		return h.finds("GitHub") && h.finds("Codeup") && h.finds("Generic")
	})
	h.click("Codeup")
	h.until("provider chosen", func() bool { return !h.finds("Generic") && h.finds("Codeup") })

	clickRole(t, h, ui.RoleTextField, "Automation name")
	h.tt.Type("Event review")
	clickRole(t, h, ui.RoleTextField, "Automation prompt")
	h.tt.Type("Summarize the event.")
	clickRole(t, h, ui.RoleTextField, "Payload filter (regex)")
	h.tt.Type("(")
	clickRole(t, h, ui.RoleTextField, "Max runs per hour")
	h.tt.Key(ui.Cmd, ui.KeyA)
	h.tt.Type("61")
	h.frame()
	h.click("Create automation")
	h.until("regex error", func() bool { return h.hasText("Payload filter is not a valid regular expression:") })

	clickRole(t, h, ui.RoleTextField, "Payload filter (regex)")
	h.tt.Key(ui.Cmd, ui.KeyA)
	h.tt.Type("status")
	h.frame()
	h.click("Create automation")
	h.until("max runs error", func() bool { return h.hasText("Enter a number between 1 and 60, or leave empty for no limit.") })

	clickRole(t, h, ui.RoleTextField, "Max runs per hour")
	h.tt.Key(ui.Cmd, ui.KeyA)
	h.tt.Type("5")
	clickRole(t, h, ui.RoleTextField, "Max runs per day")
	h.tt.Key(ui.Cmd, ui.KeyA)
	h.tt.Type("1001")
	h.frame()
	h.click("Create automation")
	h.until("max runs per day error", func() bool { return h.hasText("Enter a number between 1 and 1000, or leave empty for no limit.") })

	clickRole(t, h, ui.RoleTextField, "Max runs per day")
	h.tt.Key(ui.Cmd, ui.KeyA)
	h.tt.Type("25")
	h.frame()
	h.click("Create automation")
	h.until("saved", func() bool {
		saved, ok := fake.lastSaved()
		return ok && saved.Name == "Event review"
	})
	saved, _ := fake.lastSaved()
	if saved.TriggerMode != automations.TriggerModeWebhook || saved.WebhookProvider != automations.WebhookProviderCodeup ||
		saved.PayloadRegex != "status" || saved.MaxRunsPerHour != 5 || saved.MaxRunsPerDay != 25 {
		t.Fatalf("saved = %+v", saved)
	}
}

func TestEditingWebhookAutomationPreservesMaxRunsPerDay(t *testing.T) {
	fake := boundAutomationFake(t)
	fake.list[0].MaxRunsPerHour = 5
	fake.list[0].MaxRunsPerDay = 37
	h := automationsHarnessWithWorkstreams(t, fake, boundAutomationWorkstreams(), nil)
	h.tt.Resize(refW, 1400)
	h.click("Automations")
	h.until("the automation row", func() bool { return h.hasText("Daily review") })
	h.click("Daily review")
	h.until("detail limits", func() bool { return h.hasText("Hourly limit") && h.hasText("Daily limit") && h.hasText("37") })
	h.click("Edit automation")
	h.until("editor fields", func() bool { return h.finds("Max runs per day") && h.finds("Max runs per hour") })
	h.click("Save changes")
	h.until("saved", func() bool { return h.hasText("Saved.") })
	saved, ok := fake.lastSaved()
	if !ok || saved.MaxRunsPerHour != 5 || saved.MaxRunsPerDay != 37 {
		t.Fatalf("saved limits = %+v", saved)
	}
	h.assertClean()
}

func TestClearingMaxRunsOnNewWebhookSavesUnlimited(t *testing.T) {
	fake := newFakeAutomations(t)
	h := automationsHarness(t, fake, nil)
	h.tt.Resize(refW, 1500)
	h.openAutomations()
	h.click("New automation")
	h.until("the form", func() bool { return h.finds("Automation name") })
	h.click("Webhook")
	h.until("webhook fields", func() bool { return h.finds("Max runs per hour") })
	clickRole(t, h, ui.RoleTextField, "Automation name")
	h.tt.Type("Unlimited review")
	clickRole(t, h, ui.RoleTextField, "Automation prompt")
	h.tt.Type("Summarize.")
	clickRole(t, h, ui.RoleTextField, "Max runs per hour")
	h.tt.Key(ui.Cmd, ui.KeyA)
	h.tt.Key(0, ui.KeyBackspace)
	h.frame()
	h.click("Create automation")
	h.until("saved unlimited", func() bool {
		saved, ok := fake.lastSaved()
		return ok && saved.Name == "Unlimited review"
	})
	saved, _ := fake.lastSaved()
	if saved.MaxRunsPerHour != 0 {
		t.Fatalf("cleared max runs saved as %d, want unlimited (0)", saved.MaxRunsPerHour)
	}
}

func TestGlobalBoundDetailResolvesPreviousIDAndLinksTarget(t *testing.T) {
	fake := boundAutomationFake(t)
	fake.list[0].TargetSessionID = "agent-old"
	w := paymentWorkstream()
	w.Title = "Payment migration"
	w.Agents[0].PreviousSessionIDs = []string{"agent-old"}
	h := automationsHarnessWithWorkstreamsOn(t, workstreamsScenario(), fake, &fakeWorkstreams{list: []gateway.Workstream{w}}, nil)
	h.tt.Resize(refW, 1200)
	h.click("Automations")
	h.until("the automation row", func() bool { return h.hasText("Daily review") })
	h.click("Daily review")
	h.until("the resolved target link", func() bool {
		_, ok := h.tt.AccessByRole(ui.RoleLink, "Payment migration · gRPC endpoints")
		return ok && h.hasText("Deliver to") && h.hasText("Wake the session")
	})
	for _, unwanted := range []string{"up to 2 parallel", "Max parallel runs"} {
		if h.hasText(unwanted) {
			t.Errorf("bound target detail shows %q: %q", unwanted, h.tt.Texts())
		}
	}
	clickRole(t, h, ui.RoleLink, "Payment migration · gRPC endpoints")
	h.until("the target session opens", func() bool {
		r := h.a.Route()
		return r.Name == "session" && r.SessionID == "orch-1" && h.a.wsState("ws-1").Active == "agent-1"
	})
}

func TestTheEventsStatusFilterNarrowsAndSaysWhenEmpty(t *testing.T) {
	fake := newFakeAutomations(t)
	at := time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339)
	fake.deliveries["daily-review"] = []gateway.AutomationDelivery{
		{ID: "d_2", At: at, Trigger: "schedule", Status: "dispatched", Summary: "morning event"},
		{ID: "d_1", At: at, Trigger: "schedule", Status: "failed", Summary: "evening event", Reason: "daemon_unavailable"},
	}
	h := automationsHarness(t, fake, nil)
	h.tt.Resize(refW, 1300)
	h.openDailyReview()
	h.until("the events", func() bool { return h.hasText("morning event") && h.hasText("evening event") })
	choose := func(trigger, item string) {
		t.Helper()
		h.click(trigger)
		h.frame()
		h.click(item)
		h.frame()
	}
	choose("Event status", "Failed")
	h.until("failed events only", func() bool { return h.hasText("evening event") && !h.hasText("morning event") })
	choose("Event status", "Skipped")
	h.until("no skipped events", func() bool { return h.hasText("No events with this status.") })
	choose("Event status", "All statuses")
	h.until("all events", func() bool { return h.hasText("morning event") && h.hasText("evening event") })
}

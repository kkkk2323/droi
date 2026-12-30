package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

func workstreamAutomationDialogHarness(t *testing.T, w gateway.Workstream, auto *fakeAutomations, fw *fakeWorkstreams) *harness {
	t.Helper()
	if fw == nil {
		fw = &fakeWorkstreams{list: []gateway.Workstream{w}}
	}
	if auto == nil {
		auto = wsAutomationTestFixture()
	}
	h := automationsHarnessWithWorkstreamsOn(t, workstreamsScenario(), auto, fw, nil)
	closeTransport(t, h)
	h.openOrchestrator()
	return h
}

func TestWorkstreamAutomationDetailDialogActionsSecretAndEvents(t *testing.T) {
	h, auto := workstreamAutomationsHarness(t)
	openWsAutomationsTab(t, h)
	h.until("alert row", func() bool { return h.hasText("Alert triage") })
	h.click("Alert triage")
	h.until("detail dialog with events", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return dialog && h.finds("Open in Automations page") &&
			h.hasText("github: pull_request opened") && h.hasText("payload filter")
	})
	info, ok := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
	if !ok {
		t.Fatal("no detail dialog")
	}
	if info.Bounds.W < 580 || info.Bounds.W > 640 {
		t.Fatalf("detail dialog width = %.1f, want 580..640", info.Bounds.W)
	}
	if info.Bounds.X < 0 || info.Bounds.Y < 0 || info.Bounds.X+info.Bounds.W > refW+0.5 || info.Bounds.Y+info.Bounds.H > refH+0.5 {
		t.Fatalf("detail dialog %+v leaves the reference window", info.Bounds)
	}
	if diff := (info.Bounds.X + info.Bounds.W/2) - refW/2; diff < -1 || diff > 1 {
		t.Fatalf("detail dialog is not centered: %+v", info.Bounds)
	}
	for _, want := range []string{
		"Pause", "Send test event", "Edit automation", "Delete automation", "Open in Automations page",
		"Trigger", "Deliver to", "Delivery", "Wake the session", "Webhook provider", "GitHub",
		"Webhook URL", "https://relay.example/c/test-relay/webhooks/ws-hook",
		"Webhook secret", "Secret is hidden. Rotate to get a new one.", "Rotate webhook secret",
		"Payload filter", "pull_request", "Hourly limit", "10", "curl example",
		"Summarize the event and say what needs action.", "Events", "github: pull_request opened", "payload filter",
	} {
		if !h.finds(want) && !h.hasText(want) {
			t.Errorf("detail dialog missing %q: %q", want, h.tt.Texts())
		}
	}
	if _, ok := h.tt.AccessByRole(ui.RoleLink, "Payment migration · gRPC endpoints"); !ok {
		t.Fatalf("deliver-to session link missing: %q", h.tt.Texts())
	}
	if h.hasText("Generic webhooks can also pass the secret as ?secret= in the URL.") {
		t.Fatal("generic secret hint shown for GitHub")
	}

	h.tt.Resize(1440, 1200)
	h.frame()
	clickRole(t, h, ui.RoleButton, "Copy webhook URL")
	if got := h.tt.Clipboard(); got != "https://relay.example/c/test-relay/webhooks/ws-hook" {
		t.Fatalf("clipboard = %q, want webhook URL", got)
	}
	h.until("copied URL notice", func() bool { return h.hasText("Copied webhook URL.") })

	clickRole(t, h, ui.RoleButton, "Rotate webhook secret")
	h.until("rotated secret shown", func() bool {
		return h.hasText("whsec_rotated_secret_0002") && h.hasText("Copy this secret now. It will not be shown again.")
	})
	clickRole(t, h, ui.RoleButton, "Copy webhook secret")
	if got := h.tt.Clipboard(); got != "whsec_rotated_secret_0002" {
		t.Fatalf("clipboard = %q, want rotated secret", got)
	}
	clickRole(t, h, ui.RoleButton, "Copy curl example")
	if s := h.tt.Clipboard(); !strings.Contains(s, "X-Hub-Signature-256: sha256=<hmac>") || strings.Contains(s, "whsec_") {
		t.Fatalf("curl example = %q", s)
	}

	clickRole(t, h, ui.RoleButton, "Pause")
	h.until("paused in dialog", func() bool {
		_, resume := h.tt.AccessByRole(ui.RoleButton, "Resume")
		return resume && h.hasText("Paused.")
	})
	clickRole(t, h, ui.RoleButton, "Resume")
	h.until("resumed in dialog", func() bool {
		_, pause := h.tt.AccessByRole(ui.RoleButton, "Pause")
		return pause && h.hasText("Resumed.")
	})
	clickRole(t, h, ui.RoleButton, "Send test event")
	h.until("test delivery in dialog", func() bool { return h.hasText("Test event delivered.") })
	auto.mu.Lock()
	delivered := len(auto.deliveries["ws-hook"])
	auto.mu.Unlock()
	if delivered == 0 {
		t.Fatal("no test delivery recorded")
	}

	h.tt.Key(0, ui.KeyEscape)
	h.until("Escape closes detail", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return !dialog && !h.hasText("whsec_rotated_secret_0002")
	})
	h.click("Alert triage")
	h.until("reopened detail hides secret", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return dialog && h.hasText("Secret is hidden. Rotate to get a new one.") && !h.hasText("whsec_rotated_secret_0002")
	})
	clickRole(t, h, ui.RoleButton, "Close")
	h.until("close button closes detail", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return !dialog
	})

	h.click("Old agent feed")
	h.until("generic detail", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return dialog && h.hasText("Generic webhooks can also pass the secret as ?secret= in the URL.")
	})
	h.tt.ClickAt(ui.Point{X: 20, Y: refH / 2})
	h.frame()
	h.until("backdrop click closes detail", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return !dialog
	})
}

func TestWorkstreamAutomationFreshSecretClearedOnPanelAndRouteExit(t *testing.T) {
	h, _ := workstreamAutomationsHarness(t)
	openWsAutomationsTab(t, h)
	h.until("alert row", func() bool { return h.hasText("Alert triage") })
	h.click("Alert triage")
	h.until("detail dialog", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return dialog && h.finds("Open in Automations page")
	})
	clickRole(t, h, ui.RoleButton, "Rotate webhook secret")
	h.until("rotated secret shown", func() bool {
		return h.hasText("whsec_rotated_secret_0002") && h.hasText("Copy this secret now. It will not be shown again.")
	})
	if got := h.a.automations.freshSecretSig.Peek()["ws-hook"]; got != "whsec_rotated_secret_0002" {
		t.Fatalf("fresh secret = %q, want rotated secret", got)
	}

	// Leaving the Automations panel unmounts it and destroys the secret.
	h.a.showPanel("ws-1", panelAgents)
	h.settle()
	h.until("panel cleanup clears secret", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return !dialog && len(h.a.automations.freshSecretSig.Peek()) == 0
	})
	openWsAutomationsTab(t, h)
	h.until("list after tab switch", func() bool { return h.hasText("Alert triage") })
	h.click("Alert triage")
	h.until("detail after tab switch hides secret", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return dialog && h.hasText("Secret is hidden. Rotate to get a new one.") && !h.hasText("whsec_rotated_secret_0002")
	})
	clickRole(t, h, ui.RoleButton, "Close")
	h.until("detail closed after tab switch", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return !dialog
	})

	// Leaving the Workstream route and returning must not show the secret again.
	h.click("Alert triage")
	h.until("detail dialog for route exit", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return dialog && h.finds("Open in Automations page")
	})
	clickRole(t, h, ui.RoleButton, "Rotate webhook secret")
	h.until("rotated secret shown before route exit", func() bool {
		return h.hasText("whsec_rotated_secret_0002") && h.hasText("Copy this secret now. It will not be shown again.")
	})
	h.openSettingsTab("general")
	h.until("route switch clears secret and closes dialog", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return !dialog && len(h.a.automations.freshSecretSig.Peek()) == 0
	})
	h.a.Go(Route{Name: "session", SessionID: "orch-1"})
	h.until("workstream page after route return", func() bool { return h.finds("Workstream tabs") })
	openWsAutomationsTab(t, h)
	h.until("list after route return", func() bool { return h.hasText("Alert triage") })
	h.click("Alert triage")
	h.until("detail after route return hides secret", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return dialog && h.hasText("Secret is hidden. Rotate to get a new one.") && !h.hasText("whsec_rotated_secret_0002")
	})
}

func TestWorkstreamNewListenerInlineAndTargetLabel(t *testing.T) {
	at := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	w := paymentWorkstream()
	w.Agents = append(w.Agents, gateway.WorkstreamAgent{
		SessionID: "listener-existing", Title: "Security triage", Unattended: true, CreatedAt: at,
	})
	other := gateway.Workstream{ID: "ws-2", Title: "Billing", OrchestratorID: "orch-2"}
	fw := &fakeWorkstreams{list: []gateway.Workstream{w, other}}
	auto := wsAutomationTestFixture()
	h := workstreamAutomationDialogHarness(t, w, auto, fw)
	h.tt.Resize(1440, 1200)
	h.frame()
	openWsAutomationsTab(t, h)
	h.until("list", func() bool { return h.hasText("Alert triage") })
	clickRole(t, h, ui.RoleButton, "New automation")
	h.until("new automation dialog", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "New automation")
		return dialog && h.finds("Automation name")
	})
	h.click("Payment migration · Orchestrator")
	h.until("target menu with listener", func() bool {
		return h.hasText("Listener · Security triage") && h.hasText("Payment migration · gRPC endpoints")
	})
	h.click("Listener · Security triage")
	h.until("existing listener selected", func() bool {
		return !h.hasText("Payment migration · gRPC endpoints") && h.hasText("Listener · Security triage")
	})

	clickRole(t, h, ui.RoleButton, "New read-only listener")
	h.until("inline listener form", func() bool {
		return h.finds("Listener name") && h.finds("Filter instructions") && h.finds("Listener model")
	})
	clickRole(t, h, ui.RoleTextField, "Listener name")
	h.tt.Type("Security triage 2")
	clickRole(t, h, ui.RoleTextField, "Filter instructions")
	h.tt.Type("Only report new failures.")
	pickModel(t, h, "Listener model", "GPT-5")
	pickEffort(t, h, "Listener model", "High")
	h.until("listener model picked", func() bool {
		return modelTrigger(t, h, "Listener model").Description == "GPT-5 · High"
	})
	clickRole(t, h, ui.RoleButton, "Create listener")
	h.until("listener created and selected", func() bool {
		in := fw.createdListeners()
		return len(in) == 1 && h.hasText("Listener · Security triage 2") && !h.finds("Listener name")
	})
	in := fw.createdListeners()[0]
	if in.WorkstreamID != "ws-1" || in.Title != "Security triage 2" || in.Prompt != "Only report new failures." ||
		in.Model != "gpt-5" || in.ReasoningEffort != "high" {
		t.Fatalf("listener request = %+v", in)
	}
	h.until("workstream refreshed with listener", func() bool {
		w := h.a.findWorkstream("ws-1")
		if w == nil {
			return false
		}
		for _, ag := range w.Agents {
			if ag.SessionID == "listener-1" && ag.Title == "Security triage 2" && ag.Unattended {
				return true
			}
		}
		return false
	})

	clickRole(t, h, ui.RoleTextField, "Automation name")
	h.tt.Type("Listener hook")
	clickRole(t, h, ui.RoleTextField, "Automation prompt")
	h.tt.Type("Triage new events.")
	clickRole(t, h, ui.RoleButton, "Create automation")
	h.until("automation created for listener", func() bool {
		saved, ok := auto.lastSaved()
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return ok && saved.Name == "Listener hook" && saved.TargetSessionID == "listener-1" &&
			dialog && h.hasText("Listener · Security triage 2")
	})
	if _, ok := h.tt.AccessByRole(ui.RoleLink, "Listener · Security triage 2"); !ok {
		t.Fatalf("listener target link missing: %q", h.tt.Texts())
	}
	saved, _ := auto.lastSaved()
	if saved.TargetSessionID != "listener-1" || saved.DeliveryMode != automations.DeliveryModeWake {
		t.Fatalf("saved automation = %+v", saved)
	}
}

func TestWorkstreamAutomationDialogScreenshots(t *testing.T) {
	at := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	w := paymentWorkstream()
	w.Agents = append(w.Agents, gateway.WorkstreamAgent{
		SessionID: "listener-existing", Title: "Security triage", Unattended: true, CreatedAt: at,
	})
	fw := &fakeWorkstreams{list: []gateway.Workstream{w}}
	auto := wsAutomationTestFixture()
	h := workstreamAutomationDialogHarness(t, w, auto, fw)
	openWsAutomationsTab(t, h)
	h.until("list", func() bool { return h.hasText("Alert triage") })
	h.click("Alert triage")
	h.until("detail dialog", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return dialog && h.finds("Open in Automations page")
	})
	h.tt.Resize(1200, 960)
	h.frame()
	clickRole(t, h, ui.RoleButton, "Rotate webhook secret")
	h.until("rotated secret for screenshot", func() bool { return h.hasText("whsec_rotated_secret_0002") })
	h.shot("ws-automation-dialog")
	h.tt.Key(0, ui.KeyEscape)
	h.until("detail closed", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "Automation details")
		return !dialog
	})

	clickRole(t, h, ui.RoleButton, "New automation")
	h.until("new automation dialog", func() bool {
		_, dialog := h.tt.AccessByRole(ui.RoleDialog, "New automation")
		return dialog && h.finds("Automation name")
	})
	clickRole(t, h, ui.RoleTextField, "Automation name")
	h.tt.Type("Security triage hook")
	clickRole(t, h, ui.RoleTextField, "Automation prompt")
	h.tt.Type("Triage new security events.")
	h.click("Payment migration · Orchestrator")
	h.until("target menu", func() bool { return h.hasText("Listener · Security triage") })
	h.click("Listener · Security triage")
	clickRole(t, h, ui.RoleButton, "New read-only listener")
	h.until("inline listener form", func() bool { return h.finds("Listener name") })
	clickRole(t, h, ui.RoleTextField, "Listener name")
	h.tt.Type("Security triage 2")
	clickRole(t, h, ui.RoleTextField, "Filter instructions")
	h.tt.Type("Only report new failures.")
	pickModel(t, h, "Listener model", "GPT-5")
	pickEffort(t, h, "Listener model", "High")
	h.until("listener model chosen", func() bool { return modelTrigger(t, h, "Listener model").Description == "GPT-5 · High" })
	h.tt.Resize(1200, 1040)
	h.frame()
	h.shot("ws-new-listener-dialog")
}

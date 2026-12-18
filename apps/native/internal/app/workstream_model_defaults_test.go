package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
)

// modelTrigger reads the accessible trigger button of a model field.
func modelTrigger(t *testing.T, h *harness, name string) ui.AccessInfo {
	t.Helper()
	btn, ok := h.tt.AccessByRole(ui.RoleButton, name)
	if !ok {
		t.Fatalf("no model trigger %q: %q", name, h.tt.Texts())
	}
	return btn
}

// pickModel opens the field's model picker, chooses model or fallback and
// waits for the popover to close.
func pickModel(t *testing.T, h *harness, field, row string) {
	t.Helper()
	h.click(field)
	h.until("model picker for "+field, func() bool { return h.finds("Choose a model") })
	h.click(row)
	h.until("picker closed for "+field, func() bool { return !h.finds("Choose a model") })
}

// pickEffort opens the field's picker and chooses a reasoning effort.
func pickEffort(t *testing.T, h *harness, field, effort string) {
	t.Helper()
	h.click(field)
	h.until("model picker for "+field, func() bool { return h.finds("Choose a model") })
	h.click(effort)
	h.click(field) // the trigger toggles the popover closed
	h.until("picker closed for "+field, func() bool { return !h.finds("Choose a model") })
}

// TestSettingsWorkstreamModelDefaultsSave checks Settings → Session defaults'
// Workstreams group: the orchestrator and agent defaults save to this device's
// prefs, adjust their efforts, and fall back to the session or orchestrator
// without changing Session defaults.
func TestSettingsWorkstreamModelDefaultsSave(t *testing.T) {
	h := newHarness(t, sessionsScenario(), "")
	h.openSessionDefaults()
	h.until("Workstreams defaults", func() bool {
		return h.finds("Default orchestrator model") && h.finds("Default agent model")
	})

	// Both start following Session defaults: the orchestrator the session's
	// model, the agent its orchestrator.
	if got := modelTrigger(t, h, "Default orchestrator model").Description; got != "Use session default" {
		t.Fatalf("orchestrator trigger = %q", got)
	}
	if got := modelTrigger(t, h, "Default agent model").Description; !strings.HasPrefix(got, "Inherit (") {
		t.Fatalf("agent trigger = %q", got)
	}

	pickModel(t, h, "Default orchestrator model", "Claude Opus 4.1")
	h.until("orchestrator default saved", func() bool {
		return prefs.WorkstreamOrchestratorModel.Get(h.a.prefs) == "claude-opus-4-1" &&
			prefs.WorkstreamOrchestratorEffort.Get(h.a.prefs) == "medium"
	})
	h.until("orchestrator trigger shows model and effort", func() bool {
		return modelTrigger(t, h, "Default orchestrator model").Description == "Claude Opus 4.1 · Medium"
	})
	pickEffort(t, h, "Default orchestrator model", "High")
	h.until("orchestrator effort saved", func() bool {
		return prefs.WorkstreamOrchestratorEffort.Get(h.a.prefs) == "high"
	})
	h.until("orchestrator trigger shows High", func() bool {
		return modelTrigger(t, h, "Default orchestrator model").Description == "Claude Opus 4.1 · High"
	})
	// The agent's fallback names the orchestrator it now inherits.
	h.until("agent fallback follows the orchestrator default", func() bool {
		return modelTrigger(t, h, "Default agent model").Description == "Inherit (Claude Opus 4.1 · High)"
	})

	pickModel(t, h, "Default agent model", "GPT-5")
	h.until("agent default saved with its default effort", func() bool {
		return prefs.WorkstreamAgentModel.Get(h.a.prefs) == "gpt-5" &&
			prefs.WorkstreamAgentEffort.Get(h.a.prefs) == "medium"
	})
	h.until("agent trigger shows GPT-5", func() bool {
		return modelTrigger(t, h, "Default agent model").Description == "GPT-5 · Medium"
	})
	pickEffort(t, h, "Default agent model", "Extra high")
	h.until("agent effort saved", func() bool {
		return prefs.WorkstreamAgentEffort.Get(h.a.prefs) == "xhigh"
	})
	h.until("agent trigger shows Extra high", func() bool {
		return modelTrigger(t, h, "Default agent model").Description == "GPT-5 · Extra high"
	})

	// Picking the fallback clears both model and effort.
	pickModel(t, h, "Default agent model", "Inherit (Claude Opus 4.1 · High)")
	h.until("agent fallback clears its prefs", func() bool {
		return prefs.WorkstreamAgentModel.Get(h.a.prefs) == "" &&
			prefs.WorkstreamAgentEffort.Get(h.a.prefs) == ""
	})
	pickModel(t, h, "Default orchestrator model", "Use session default")
	h.until("orchestrator fallback clears its prefs", func() bool {
		return prefs.WorkstreamOrchestratorModel.Get(h.a.prefs) == "" &&
			prefs.WorkstreamOrchestratorEffort.Get(h.a.prefs) == ""
	})
	// Session defaults are untouched: the Workstreams defaults live on this
	// device only.
	if dv := h.a.sessionDefaults(); dv == nil || dv.ModelID != "auto" || dv.ReasoningEffort != "none" {
		t.Fatalf("Session defaults changed: %+v", dv)
	}
	h.assertClean()
}

// TestSettingsWorkstreamModelDefaultsShot captures Settings → Session
// defaults' Workstreams group in the reference window when DROI_NATIVE_SHOTS
// names a folder.
func TestSettingsWorkstreamModelDefaultsShot(t *testing.T) {
	h := newHarness(t, sessionsScenario(), "")
	prefs.WorkstreamOrchestratorModel.Set(h.a.prefs, "claude-opus-4-1")
	prefs.WorkstreamOrchestratorEffort.Set(h.a.prefs, "high")
	prefs.WorkstreamAgentModel.Set(h.a.prefs, "gpt-5")
	prefs.WorkstreamAgentEffort.Set(h.a.prefs, "xhigh")
	h.a.syncPrefs()
	h.until("the Session list", func() bool { return h.hasText("Fix the login race") })
	h.click("Settings")
	h.click("Session defaults")
	h.until("the defaults", func() bool { return h.hasText("Limits for specific models") })
	h.tt.Scroll(ui.Point{X: refW - 160, Y: refH / 2}, 0, 6000)
	h.frame()
	h.until("Workstreams defaults in view", func() bool {
		btn, ok := h.tt.AccessByRole(ui.RoleButton, "Default orchestrator model")
		return ok && btn.Bounds.W > 0 && btn.Bounds.H > 28 && btn.Bounds.Y > 0 && btn.Bounds.Y+btn.Bounds.H <= refH
	})
	h.until("agent default in view", func() bool {
		btn, ok := h.tt.AccessByRole(ui.RoleButton, "Default agent model")
		return ok && btn.Bounds.W > 0 && btn.Bounds.H > 28 && btn.Bounds.Y > 0 && btn.Bounds.Y+btn.Bounds.H <= refH
	})
	h.shot("task16-settings-workstream-defaults")
	h.assertClean()
}

// panelControlInside checks a named control shows wholly inside box and the
// viewport.
func controlInside(t *testing.T, h *harness, role ui.AccessRole, name string, box ui.Rect) ui.Rect {
	t.Helper()
	a, ok := h.tt.AccessByRole(role, name)
	if !ok {
		t.Fatalf("no %v %q: %q", role, name, h.tt.Texts())
	}
	r := a.Bounds
	if r.W <= 0 || r.H <= 0 {
		t.Fatalf("%v %q is not visible: %+v", role, name, r)
	}
	if r.X < box.X || r.Y < box.Y || r.X+r.W > box.X+box.W || r.Y+r.H > box.Y+box.H {
		t.Fatalf("%v %q bounds %+v outside %+v", role, name, r, box)
	}
	if r.X < 0 || r.Y < 0 || r.X+r.W > refW || r.Y+r.H > refH {
		t.Fatalf("%v %q bounds %+v outside the window", role, name, r)
	}
	return r
}

// TestNewWorkstreamDialogPrefillsAndSendsWorkstreamModels checks the dialog
// brings in the Workstreams defaults, lets them change for one Workstream,
// sends them to the Host, and keeps every control visible at 1024×640.
func TestNewWorkstreamDialogPrefillsAndSendsWorkstreamModels(t *testing.T) {
	fake := &fakeWorkstreams{made: gateway.WorkstreamCreated{WorkstreamID: "ws-2", OrchestratorID: "orch-1"}}
	h := workstreamsHarness(t, fake, nil)
	h.until("the Session list", func() bool { return h.hasText("Payment migration lead") })
	prefs.WorkstreamOrchestratorModel.Set(h.a.prefs, "claude-opus-4-1")
	prefs.WorkstreamOrchestratorEffort.Set(h.a.prefs, "high")
	prefs.WorkstreamAgentModel.Set(h.a.prefs, "gpt-5")
	prefs.WorkstreamAgentEffort.Set(h.a.prefs, "xhigh")
	h.a.syncPrefs()

	h.click("New Workstream")
	h.until("the dialog prefilled", func() bool {
		return h.finds("Workstream name") &&
			modelTrigger(t, h, "Orchestrator model").Description == "Claude Opus 4.1 · High" &&
			modelTrigger(t, h, "Agent model").Description == "GPT-5 · Extra high"
	})
	dialog, ok := h.tt.AccessByRole(ui.RoleDialog, "New Workstream")
	if !ok {
		t.Fatalf("no dialog: %q", h.tt.Texts())
	}
	box := dialog.Bounds
	if box.X < 0 || box.Y < 0 || box.X+box.W > refW || box.Y+box.H > refH {
		t.Fatalf("dialog %+v leaves the 1024×640 window", box)
	}
	for _, tpl := range workstreamTemplates() {
		controlInside(t, h, ui.RoleRadio, tpl.Label, box)
	}
	controlInside(t, h, ui.RoleButton, "Orchestrator model", box)
	controlInside(t, h, ui.RoleButton, "Agent model", box)
	controlInside(t, h, ui.RoleButton, "Cancel", box)
	start := controlInside(t, h, ui.RoleButton, "Start", box)
	if start.H < 28 {
		t.Fatalf("Start button clipped: %+v", start)
	}
	for _, text := range []string{"Workstream name", "Workstream workspace"} {
		r, ok := h.tt.Find(text)
		if !ok || r.W <= 0 || r.Y < box.Y || r.Y+r.H > box.Y+box.H {
			t.Fatalf("field %q not visible inside %+v: %+v ok=%v", text, box, r, ok)
		}
	}
	h.shot("task16-new-workstream-models")

	// Adjust for this Workstream only: GPT-5 keeps High, then Extra high.
	pickModel(t, h, "Orchestrator model", "GPT-5")
	h.until("dialog orchestrator changed", func() bool {
		f := &h.a.workstreams.form
		return f.orchModelSig.Peek() == "gpt-5" && f.orchEffortSig.Peek() == "high"
	})
	pickEffort(t, h, "Orchestrator model", "Extra high")
	h.until("dialog orchestrator effort changed", func() bool {
		return h.a.workstreams.form.orchEffortSig.Peek() == "xhigh"
	})
	// GPT-5's Extra high is not offered by Claude Opus 4.1: it falls to its
	// default, Medium.
	pickModel(t, h, "Agent model", "Claude Opus 4.1")
	h.until("dialog agent changed with its default effort", func() bool {
		f := &h.a.workstreams.form
		return f.agentModelSig.Peek() == "claude-opus-4-1" && f.agentEffortSig.Peek() == "medium"
	})
	h.click("Workstream name")
	h.tt.Type("Model run")
	h.frame()
	h.click("Start")
	h.until("dialog closed and Workstream created", func() bool {
		c, _, _ := fake.calls()
		return !h.finds("Workstream name") && len(c) == 1
	})
	c, _, _ := fake.calls()
	in := c[0]
	if in.Model != "gpt-5" || in.ReasoningEffort != "xhigh" ||
		in.AgentModel != "claude-opus-4-1" || in.AgentReasoningEffort != "medium" {
		t.Fatalf("NewWorkstream models = %+v", in)
	}
	if prefs.WorkstreamOrchestratorModel.Get(h.a.prefs) != "claude-opus-4-1" ||
		prefs.WorkstreamOrchestratorEffort.Get(h.a.prefs) != "high" ||
		prefs.WorkstreamAgentModel.Get(h.a.prefs) != "gpt-5" ||
		prefs.WorkstreamAgentEffort.Get(h.a.prefs) != "xhigh" {
		t.Fatalf("global prefs changed by the dialog")
	}

	// The fallbacks send empty models: the Daemon's Session default and the
	// orchestrator's model take over.
	h.click("New Workstream")
	h.until("the dialog again", func() bool {
		return h.finds("Workstream name") &&
			modelTrigger(t, h, "Orchestrator model").Description == "Claude Opus 4.1 · High" &&
			modelTrigger(t, h, "Agent model").Description == "GPT-5 · Extra high"
	})
	pickModel(t, h, "Orchestrator model", "Use session default")
	pickModel(t, h, "Agent model", "Inherit (Auto Model)")
	h.click("Workstream name")
	h.tt.Type("Fallback run")
	h.frame()
	h.click("Start")
	h.until("second Workstream created", func() bool {
		c, _, _ := fake.calls()
		return len(c) == 2 && !h.finds("Workstream name")
	})
	c, _, _ = fake.calls()
	in = c[1]
	if in.Model != "" || in.ReasoningEffort != "" || in.AgentModel != "" || in.AgentReasoningEffort != "" {
		t.Fatalf("fallback NewWorkstream = %+v", in)
	}
}

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

func routerViewWorkstreams() []gateway.Workstream {
	w := paymentWorkstream()
	w.PreviousOrchestratorIDs = []string{"orch-old"}
	at := w.CreatedAt
	w.Repositories = []gateway.RepoRefView{{
		Platform: "github", NativeKey: "example/monorepo",
		URLSlug: "github.com/example/monorepo", Host: "github.com",
	}}
	w.Agents = append(w.Agents, gateway.WorkstreamAgent{
		SessionID: "listener-1", Title: "Alert watcher", CreatedAt: at, Unattended: true,
	})
	other := gateway.Workstream{
		ID: "ws-2", Title: "Billing", OrchestratorID: "orch-2", CreatedAt: at,
		Repositories: []gateway.RepoRefView{{
			Platform: "github", NativeKey: "example/billing",
			URLSlug: "github.com/example/billing", Host: "github.com",
		}},
	}
	return []gateway.Workstream{w, other}
}

func routerViewAutomation() gateway.Automation {
	return gateway.Automation{
		ID: "monorepo-router", Name: "Monorepo PR router", Prompt: "Triage this event.",
		TriggerMode: automations.TriggerModeWebhook, WebhookProvider: automations.WebhookProviderGit,
		TargetMode: automations.TargetModeRoute,
		Route: &gateway.RouteConfig{
			Repo: gateway.RepoRefView{
				Platform: "github", NativeKey: "example/monorepo",
				URLSlug: "github.com/example/monorepo", Host: "github.com",
			},
			LifecycleMode:    automations.DeliveryModeNotice,
			MissingOwnerMode: automations.DeliveryModeNotice,
			Fallback: []gateway.RouteFallbackRule{{
				ID: "r1", BranchPrefix: "feature/", WorkstreamID: "ws-1",
				AgentSessionID: "listener-1", Mode: automations.DeliveryModeWake,
			}},
		},
		WebhookPath: "/webhooks/monorepo-router",
		WebhookURL:  "https://relay.example/c/test-relay/webhooks/monorepo-router",
	}
}

func routerGlobalHarness(t *testing.T, auto *fakeAutomations) *harness {
	t.Helper()
	h := automationsHarnessWithWorkstreamsOn(t, workstreamsScenario(), auto, &fakeWorkstreams{list: routerViewWorkstreams()}, nil)
	closeTransport(t, h)
	h.tt.Resize(1440, 1400)
	h.frame()
	return h
}

func routerWorkstreamHarness(t *testing.T, router *gateway.Automation) (*harness, *fakeAutomations) {
	t.Helper()
	auto := wsAutomationTestFixture()
	if router != nil {
		auto.list = append(auto.list, *router)
	}
	h := automationsHarnessWithWorkstreamsOn(t, workstreamsScenario(), auto, &fakeWorkstreams{list: routerViewWorkstreams()}, nil)
	closeTransport(t, h)
	h.openOrchestrator()
	return h, auto
}

func TestGlobalRepositoryRouterCreateDetailEventsAndEdit(t *testing.T) {
	auto := newFakeAutomations(t)
	h := routerGlobalHarness(t, auto)
	h.click("Automations")
	h.until("router entry", func() bool {
		return h.hasText("Daily review") && h.finds("New repository router")
	})
	clickRole(t, h, ui.RoleButton, "New repository router")
	h.until("router editor", func() bool {
		return h.finds("Router name") && h.finds("Instructions for wakes") && h.finds("Event delivery")
	})
	for _, absent := range []string{"Max parallel runs", "Model and reasoning effort", "Payload filter (regex)", "Automation prompt"} {
		if h.finds(absent) {
			t.Errorf("router editor shows unrelated field %q", absent)
		}
	}
	h.until("detected repositories", func() bool { return h.finds("Enter a repository URL…") })
	clickRole(t, h, ui.RoleTextField, "Router name")
	h.tt.Type("Monorepo events")
	h.click("Enter a repository URL…")
	h.until("repository menu", func() bool {
		return h.finds("github.com/example/monorepo · 1 Workstream")
	})
	h.click("github.com/example/monorepo · 1 Workstream")

	clickRole(t, h, ui.RoleButton, "Fallback rules")
	h.until("fallback open", func() bool { return h.finds("Add rule") })
	clickRole(t, h, ui.RoleButton, "Add rule")
	h.until("rule row", func() bool { return h.finds("Rule 1") && h.finds("Branch starts with") })
	clickRole(t, h, ui.RoleTextField, "Branch starts with")
	h.tt.Type("feature/")
	clickRole(t, h, ui.RoleTextField, "Has label")
	h.tt.Type("priority")
	h.click("Choose a Workstream")
	h.until("workstream choices", func() bool { return h.finds("Payment migration") && h.finds("Billing") })
	h.click("Payment migration")
	h.click("Orchestrator")
	h.until("listener target", func() bool { return h.finds("Listener · Alert watcher") })
	h.click("Listener · Alert watcher")

	clickRole(t, h, ui.RoleButton, "Max runs per hour/day")
	h.until("limits open", func() bool { return h.finds("Max runs per hour") && h.finds("Max runs per day") })
	clickRole(t, h, ui.RoleTextField, "Max runs per hour")
	h.tt.Type("5")
	clickRole(t, h, ui.RoleTextField, "Instructions for wakes")
	h.tt.Type("Check the branch.")
	h.tt.Resize(1440, 1500)
	h.frame()
	h.shot("phase2b-repo-router-editor")

	clickRole(t, h, ui.RoleButton, "Create router")
	h.until("saved router", func() bool {
		saved, ok := auto.lastSaved()
		return ok && saved.Name == "Monorepo events"
	})
	saved, _ := auto.lastSaved()
	if saved.TargetMode != automations.TargetModeRoute || saved.Route == nil || saved.TriggerMode != automations.TriggerModeWebhook ||
		saved.TargetSessionID != "" || saved.WebhookProvider != automations.WebhookProviderGit || saved.Prompt != "Check the branch." ||
		saved.MaxRunsPerHour != 5 || saved.MaxRunsPerDay != 0 || saved.Route.LifecycleMode != automations.DeliveryModeNotice ||
		saved.Route.MissingOwnerMode != automations.DeliveryModeNotice {
		t.Fatalf("saved router = %+v route=%+v", saved, saved.Route)
	}
	if saved.Route.Repo.URLSlug != "github.com/example/monorepo" || saved.Route.Repo.NativeKey != "example/monorepo" || saved.Route.Repo.Platform != "github" {
		t.Fatalf("saved repository = %+v", saved.Route.Repo)
	}
	if len(saved.Route.Fallback) != 1 {
		t.Fatalf("saved fallback = %+v", saved.Route.Fallback)
	}
	rule := saved.Route.Fallback[0]
	if rule.BranchPrefix != "feature/" || len(rule.Labels) != 1 || rule.Labels[0] != "priority" ||
		rule.WorkstreamID != "ws-1" || rule.AgentSessionID != "listener-1" || rule.Mode != automations.DeliveryModeWake {
		t.Fatalf("saved fallback rule = %+v", rule)
	}

	h.until("router detail", func() bool {
		return h.hasText("Monorepo events") && h.hasText("whsec_initial_secret_0001") &&
			h.hasText("Copy this secret now. It will not be shown again.") && h.hasText("Send test event")
	})
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Run now"); ok {
		t.Fatal("router detail shows Run now")
	}
	for _, want := range []string{
		"github.com/example/monorepo", "GitHub & Codeup", "Notice the Workstream orchestrator",
		"Fallback rules", "https://relay.example/c/test-relay/webhooks/monorepo-events",
		"Check the branch.", "5", "Rotate",
	} {
		if !h.hasText(want) {
			t.Errorf("router detail missing %q: %q", want, h.tt.Texts())
		}
	}
	clickRole(t, h, ui.RoleButton, "Copy webhook secret")
	if got := h.tt.Clipboard(); got != "whsec_initial_secret_0001" {
		t.Fatalf("clipboard = %q, want one-time secret", got)
	}
	clickRole(t, h, ui.RoleButton, "Rotate webhook secret")
	h.until("rotated router secret", func() bool { return h.hasText("whsec_rotated_secret_0002") })

	routerID := h.a.Route().Automation
	if routerID == "" {
		t.Fatal("router detail route has no automation id")
	}
	at := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	auto.mu.Lock()
	auto.deliveries[routerID] = []gateway.AutomationDelivery{{
		ID: "d_filtered", At: at, Trigger: "webhook", Status: "filtered",
		RouteOutcome: "filtered", RouteReason: "no_matching_workstream",
		Summary: "github: github.com/example/monorepo #8 (opened)",
	}}
	auto.mu.Unlock()
	clickRole(t, h, ui.RoleButton, "Send test event")
	h.until("test route preview and events", func() bool {
		return h.hasText("Test event: routed -> Payment migration/API (pr_owner)") &&
			h.hasText("routed -> Payment migration/API (pr_owner)") &&
			h.hasText("filtered (no_matching_workstream)")
	})

	clickRole(t, h, ui.RoleButton, "Edit repository router")
	h.until("edit router fields", func() bool {
		return h.finds("Router name") && h.finds("Branch starts with") && h.hasText("Monorepo events")
	})
	clickRole(t, h, ui.RoleTextField, "Router name")
	h.tt.Key(ui.Cmd, ui.KeyA)
	h.tt.Type("Monorepo events v2")
	h.frame()
	clickRole(t, h, ui.RoleButton, "Save changes")
	h.until("edited router saved", func() bool {
		saved, ok := auto.lastSaved()
		return ok && saved.Name == "Monorepo events v2"
	})
	edited, _ := auto.lastSaved()
	if edited.ID != routerID || edited.TargetMode != automations.TargetModeRoute || edited.Route == nil ||
		len(edited.Route.Fallback) != 1 || edited.Route.Repo.URLSlug != "github.com/example/monorepo" ||
		edited.Prompt != "Check the branch." {
		t.Fatalf("edited router = %+v route=%+v", edited, edited.Route)
	}
	h.until("edited detail", func() bool {
		return h.hasText("Monorepo events v2") && h.hasText("Target repository")
	})

	h.click("All automations")
	h.until("router list row", func() bool {
		return h.hasText("Repository router · github.com/example/monorepo")
	})
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Run Monorepo events v2 now"); ok {
		t.Fatal("router list row shows Run now")
	}
}

func TestGlobalRepositoryRouterRejectsDuplicateAndAcceptsManualURL(t *testing.T) {
	auto := newFakeAutomations(t)
	router := routerViewAutomation()
	auto.list = append(auto.list, router)
	h := routerGlobalHarness(t, auto)
	h.click("Automations")
	h.until("router in list", func() bool {
		return h.hasText("Monorepo PR router") && h.hasText("Repository router · github.com/example/monorepo")
	})
	clickRole(t, h, ui.RoleButton, "New repository router")
	h.until("detected repositories", func() bool {
		return h.finds("Router name") && h.finds("Enter a repository URL…")
	})
	clickRole(t, h, ui.RoleTextField, "Router name")
	h.tt.Type("Duplicate router")
	h.click("Enter a repository URL…")
	h.until("repo menu", func() bool { return h.finds("github.com/example/monorepo · 1 Workstream") })
	h.click("github.com/example/monorepo · 1 Workstream")
	clickRole(t, h, ui.RoleButton, "Create router")
	h.until("duplicate error", func() bool {
		return h.hasText("A repository router for this repository already exists: Monorepo PR router")
	})
	if _, ok := auto.lastSaved(); ok {
		t.Fatal("duplicate router reached Save")
	}

	h.click("github.com/example/monorepo · 1 Workstream")
	h.until("manual option", func() bool { return h.finds("Enter a repository URL…") })
	h.click("Enter a repository URL…")
	h.until("manual URL field", func() bool {
		_, ok := h.tt.AccessByRole(ui.RoleTextField, "Repository URL")
		return ok
	})
	clickRole(t, h, ui.RoleTextField, "Repository URL")
	h.tt.Type("https://github.com/example/other.git")
	clickRole(t, h, ui.RoleButton, "Create router")
	h.until("manual router saved", func() bool {
		saved, ok := auto.lastSaved()
		return ok && saved.Name == "Duplicate router" && saved.Route != nil
	})
	manual, _ := auto.lastSaved()
	if manual.Route.Repo.URLSlug != "https://github.com/example/other.git" {
		t.Fatalf("manual repository = %+v, want raw URL for the Host to normalize", manual.Route.Repo)
	}
}

func TestWorkstreamRouterCoverageCardStatesAndOpenRouter(t *testing.T) {
	t.Run("active", func(t *testing.T) {
		router := routerViewAutomation()
		h, _ := routerWorkstreamHarness(t, &router)
		openWsAutomationsTab(t, h)
		h.until("active coverage card", func() bool {
			_, group := h.tt.AccessByRole(ui.RoleGroup, "Repository events for github.com/example/monorepo are routed by “Monorepo PR router”")
			_, open := h.tt.AccessByRole(ui.RoleButton, "Open router")
			return group && open && h.finds("monorepo") && h.finds("Monorepo PR router") && h.finds("github.com/example/monorepo")
		})
		h.tt.Resize(1440, 1100)
		h.frame()
		h.shot("phase2b-workstream-coverage-card")
		clickRole(t, h, ui.RoleButton, "Open router")
		h.until("router detail from workstream", func() bool {
			r := h.a.Route()
			return r.Name == "automations" && r.Automation == "monorepo-router" &&
				h.hasText("Target repository") && h.hasText("Monorepo PR router")
		})
	})
	t.Run("paused", func(t *testing.T) {
		router := routerViewAutomation()
		router.Paused = true
		h, _ := routerWorkstreamHarness(t, &router)
		openWsAutomationsTab(t, h)
		h.until("paused coverage card", func() bool {
			_, group := h.tt.AccessByRole(ui.RoleGroup, "Repository events for github.com/example/monorepo are not routed by “Monorepo PR router” while it is paused.")
			_, open := h.tt.AccessByRole(ui.RoleButton, "Open router")
			return group && open && h.finds("Paused") && h.finds("monorepo") &&
				h.finds("Monorepo PR router") && h.finds("github.com/example/monorepo")
		})
	})
	t.Run("none", func(t *testing.T) {
		router := routerViewAutomation()
		router.ID, router.Name = "other-router", "Other router"
		router.Route.Repo = gateway.RepoRefView{
			Platform: "github", NativeKey: "example/other",
			URLSlug: "github.com/example/other", Host: "github.com",
		}
		router.Route.Fallback = nil
		h, _ := routerWorkstreamHarness(t, &router)
		openWsAutomationsTab(t, h)
		h.until("workstream automations list", func() bool { return h.hasText("Alert triage") })
		_, active := h.tt.AccessByRole(ui.RoleGroup, "Repository events for github.com/example/monorepo are routed by “Monorepo PR router”")
		_, paused := h.tt.AccessByRole(ui.RoleGroup, "Repository events for github.com/example/monorepo are not routed by “Monorepo PR router” while it is paused.")
		if active || paused || h.hasText("Repository events for github.com/example/monorepo") {
			t.Fatalf("coverage card shown for an unrelated router: %q", h.tt.Texts())
		}
		if _, ok := h.tt.AccessByRole(ui.RoleButton, "Open router"); ok {
			t.Fatal("Open router shown without coverage")
		}
	})
}

func TestWorkstreamCreateWebhookShowsRouterHint(t *testing.T) {
	t.Run("with router", func(t *testing.T) {
		router := routerViewAutomation()
		h, _ := routerWorkstreamHarness(t, &router)
		openWsAutomationsTab(t, h)
		h.until("coverage card", func() bool { return h.hasText("Repository events for github.com/example/monorepo") })
		clickRole(t, h, ui.RoleButton, "New automation")
		h.until("workstream create form", func() bool { return h.finds("Automation name") })
		h.click("Webhook")
		h.until("router hint", func() bool {
			return h.hasText("This repository has a router; create a Workstream-only webhook only if you need a separate URL.")
		})
		h.click("Schedule")
		h.until("hint hidden for schedule", func() bool {
			return !h.hasText("This repository has a router; create a Workstream-only webhook only if you need a separate URL.")
		})
	})
	t.Run("without router", func(t *testing.T) {
		h, _ := routerWorkstreamHarness(t, nil)
		openWsAutomationsTab(t, h)
		h.until("workstream automations list", func() bool { return h.hasText("Alert triage") })
		clickRole(t, h, ui.RoleButton, "New automation")
		h.until("workstream create form", func() bool { return h.finds("Automation name") })
		h.click("Webhook")
		h.until("webhook fields", func() bool { return h.finds("Payload filter (regex)") })
		if strings.Contains(strings.Join(h.tt.Texts(), " "), "This repository has a router") {
			t.Fatalf("router hint shown without a covering router: %q", h.tt.Texts())
		}
	})
}

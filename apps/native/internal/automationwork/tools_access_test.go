package automationwork

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/pkg/webhook"
)

func p1bAccess() ToolAccess {
	return ToolAccess{
		Caller: func(id string) ToolCaller {
			switch id {
			case "orch-1", "orch-old":
				return ToolCaller{Role: CallerOrchestrator, WorkstreamID: "ws-1", CurrentSessionID: "orch-1"}
			case "agent-1", "agent-old":
				return ToolCaller{Role: CallerAgent, WorkstreamID: "ws-1", CurrentSessionID: "agent-1"}
			case "client-1":
				return ToolCaller{Role: CallerClient, CurrentSessionID: "client-1"}
			default:
				return ToolCaller{Role: CallerClient, CurrentSessionID: id}
			}
		},
		WorkstreamOf: func(id string) string {
			switch id {
			case "orch-1", "orch-old", "agent-1", "agent-old", "archived-1":
				return "ws-1"
			case "other-1":
				return "ws-2"
			}
			return ""
		},
		Member: func(wsID, id string) bool {
			if wsID == "ws-1" {
				switch id {
				case "orch-1", "orch-old", "agent-1", "agent-old", "archived-1":
					return true
				}
			}
			if wsID == "ws-2" && id == "other-1" {
				return true
			}
			return false
		},
		Resolve: func(id string) (string, string) {
			switch id {
			case "orch-old":
				return "orch-1", ""
			case "agent-old":
				return "agent-1", ""
			case "archived-1":
				return "archived-1", "target_archived"
			case "orch-1", "agent-1", "other-1":
				return id, ""
			}
			return "", "not_found"
		},
	}
}

func setupToolHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "10:00")
	h.s.cfg.Access = p1bAccess()
	h.s.cfg.RelayAddress = func() string { return "https://relay.example/c/r1" }
	return h
}

func callAs(t *testing.T, h *harness, sessionID, tool string, args map[string]any) (string, error) {
	t.Helper()
	srv := ToolServer(h.s, func() string { return "Asia/Shanghai" })
	res, err := srv.Call(context.Background(), tool, args, sessionID)
	if err != nil {
		return "", err
	}
	if res.IsError {
		t.Fatalf("%s: tool result error %+v", tool, res)
	}
	return resultText(res), nil
}

func TestToolSchemasExposeNewFieldsAndDynamicProviders(t *testing.T) {
	h := setupToolHarness(t)
	ext := uniqueExtensionProvider("p1b-schema-ext", func(name string) webhook.Provider {
		return extTestProvider{name: name, label: "Schema Ext",
			verify: func(string, webhook.Request) (string, bool) { return name, true },
			parse: func(string, webhook.Request) (webhook.Event, bool, string, error) {
				return webhook.Event{}, false, "", nil
			}}
	})
	srv := ToolServer(h.s, func() string { return "Asia/Shanghai" })
	var tools []struct {
		Name        string         `json:"name"`
		InputSchema map[string]any `json:"inputSchema"`
	}
	if err := json.Unmarshal(srv.Tools(), &tools); err != nil {
		t.Fatal(err)
	}
	byName := map[string]map[string]any{}
	for _, tool := range tools {
		byName[tool.Name] = tool.InputSchema
	}
	for _, name := range []string{ToolCreate, ToolUpdate} {
		props := byName[name]["properties"].(map[string]any)
		for _, field := range []string{"trigger", "webhook_provider", "target_session_id", "delivery_mode", "payload_filter", "owned_only", "max_runs_per_hour", "max_runs_per_day"} {
			if _, ok := props[field]; !ok {
				t.Errorf("%s lacks %s: %v", name, field, props)
			}
		}
		if _, ok := props["rotate_webhook_secret"]; ok {
			t.Errorf("%s exposes rotate_webhook_secret", name)
		}
		delivery := props["delivery_mode"].(map[string]any)
		if got := delivery["enum"].([]any); len(got) != 1 || got[0] != automations.DeliveryModeWake {
			t.Errorf("%s delivery_mode enum = %v", name, got)
		}
		providers := props["webhook_provider"].(map[string]any)["enum"].([]any)
		found := false
		for _, p := range providers {
			if p == ext {
				found = true
			}
		}
		if !found {
			t.Errorf("%s webhook_provider enum lacks extension %q: %v", name, ext, providers)
		}
	}
	if req := byName[ToolCreate]["required"].([]any); len(req) != 2 {
		t.Fatalf("create required = %v", req)
	}
	if req := byName[ToolUpdate]["required"].([]any); len(req) != 1 || req[0] != "id" {
		t.Fatalf("update required = %v", req)
	}
}

func TestToolCreateTargetRulesAndSecrets(t *testing.T) {
	h := setupToolHarness(t)
	h.s.cfg.Deliver = &fakeDeliverer{fn: func(context.Context, EventDelivery) (string, string) { return "queued", "" }}

	text, err := callAs(t, h, "client-1", ToolCreate, map[string]any{"name": "Global schedule", "prompt": "Run.", "schedule": "0 9 * * *"})
	if err != nil || !strings.Contains(text, `"automationId": "global-schedule"`) {
		t.Fatalf("client schedule = %q %v", text, err)
	}
	it, _ := h.s.Get("global-schedule")
	if it.TargetSessionID != "" || it.Autonomy != defaultAutonomy {
		t.Fatalf("global schedule saved %+v", it)
	}

	text, err = callAs(t, h, "client-1", ToolCreate, map[string]any{
		"name": "Client hook", "prompt": "Triage.", "trigger": "webhook", "webhook_provider": "generic",
		"delivery_mode": "wake", "payload_filter": `"status":"firing"`, "max_runs_per_hour": float64(7),
	})
	if err != nil {
		t.Fatalf("client webhook: %v", err)
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		t.Fatalf("create result not JSON: %q %v", text, err)
	}
	if result["automationId"] != "client-hook" || result["webhookPath"] != "/webhooks/client-hook" || result["webhookUrl"] != "https://relay.example/c/r1/webhooks/client-hook" {
		t.Fatalf("create result = %v", result)
	}
	if msg, _ := result["message"].(string); !strings.Contains(msg, "Automations page") || strings.Contains(msg, "whsec_") {
		t.Fatalf("create message = %q", msg)
	}
	secret, err := h.s.WebhookSecret("client-hook")
	if err != nil || secret == "" || strings.Contains(text, secret) {
		t.Fatalf("response leaked secret? %q secret=%q err=%v", text, secret, err)
	}
	it, _ = h.s.Get("client-hook")
	if it.TargetSessionID != "" || it.TriggerMode != automations.TriggerModeWebhook || it.WebhookProvider != "generic" ||
		it.PayloadRegex != `"status":"firing"` || it.MaxRunsPerHour != 7 || it.DeliveryMode != "" {
		t.Fatalf("client webhook saved %+v", it)
	}
	// A normal non-Workstream client session cannot target "current".
	if _, err := callAs(t, h, "client-1", ToolCreate, map[string]any{
		"name": "Client target", "prompt": "Triage.", "schedule": "0 9 * * *", "target_session_id": "current",
	}); err == nil || !strings.Contains(err.Error(), "not a Workstream session") {
		t.Fatalf("client current target = %v", err)
	}

	// Default max runs per hour for tool-created webhook automations; an
	// explicit 0 means no limit.
	text, err = callAs(t, h, "client-1", ToolCreate, map[string]any{"name": "Default cap", "prompt": "Go.", "trigger": "webhook", "webhook_provider": "generic"})
	if err != nil {
		t.Fatalf("default cap: %v", err)
	}
	if it, _ := h.s.Get("default-cap"); it.MaxRunsPerHour != 10 {
		t.Fatalf("default max runs = %d", it.MaxRunsPerHour)
	}
	text, err = callAs(t, h, "client-1", ToolCreate, map[string]any{"name": "Unlimited", "prompt": "Go.", "trigger": "webhook", "webhook_provider": "generic", "max_runs_per_hour": float64(0)})
	if err != nil {
		t.Fatalf("explicit unlimited cap: %v", err)
	}
	if it, _ := h.s.Get("unlimited"); it.MaxRunsPerHour != 0 {
		t.Fatalf("explicit unlimited max runs = %d", it.MaxRunsPerHour)
	}
	// Without Relay only the path appears and the hint points to the page.
	h.s.cfg.RelayAddress = nil
	text, err = callAs(t, h, "client-1", ToolCreate, map[string]any{"name": "No relay", "prompt": "Go.", "trigger": "webhook", "webhook_provider": "generic"})
	if err != nil {
		t.Fatalf("no relay: %v", err)
	}
	if !strings.Contains(text, `"webhookPath": "/webhooks/no-relay"`) || strings.Contains(text, `"webhookUrl"`) || !strings.Contains(text, "Automations page") {
		t.Fatalf("no relay result = %q", text)
	}
	h.s.cfg.RelayAddress = func() string { return "https://relay.example/c/r1" }

	// Refusals.
	for _, c := range []struct {
		name string
		args map[string]any
	}{
		{"notice", map[string]any{"name": "N", "prompt": "P", "schedule": "0 9 * * *", "target_session_id": "current", "delivery_mode": "notice"}},
		{"client other target", map[string]any{"name": "O", "prompt": "P", "schedule": "0 9 * * *", "target_session_id": "agent-1"}},
		{"unknown provider", map[string]any{"name": "U", "prompt": "P", "trigger": "webhook", "webhook_provider": "no-such-provider"}},
		{"bad regex", map[string]any{"name": "R", "prompt": "P", "trigger": "webhook", "webhook_provider": "generic", "payload_filter": "["}},
		{"too many runs", map[string]any{"name": "M", "prompt": "P", "trigger": "webhook", "webhook_provider": "generic", "max_runs_per_hour": float64(61)}},
	} {
		if _, err := callAs(t, h, "client-1", ToolCreate, c.args); err == nil {
			t.Errorf("%s accepted", c.name)
		}
	}
	if _, err := callAs(t, h, "", ToolCreate, map[string]any{"name": "Empty caller", "prompt": "P", "schedule": "0 9 * * *", "target_session_id": "current"}); err == nil {
		t.Fatal("current target accepted with no session")
	}

	// Orchestrator rules.
	if _, err := callAs(t, h, "orch-1", ToolCreate, map[string]any{"name": "No target", "prompt": "P", "schedule": "0 9 * * *"}); err == nil {
		t.Fatal("orchestrator created a global automation")
	}
	if _, err := callAs(t, h, "orch-1", ToolCreate, map[string]any{"name": "Empty target", "prompt": "P", "schedule": "0 9 * * *", "target_session_id": ""}); err == nil {
		t.Fatal("orchestrator created an empty-target automation")
	}
	if _, err := callAs(t, h, "orch-1", ToolCreate, map[string]any{"name": "Other target", "prompt": "P", "schedule": "0 9 * * *", "target_session_id": "other-1"}); err == nil {
		t.Fatal("orchestrator targeted another Workstream")
	}
	if _, err := callAs(t, h, "orch-1", ToolCreate, map[string]any{"name": "Archived", "prompt": "P", "schedule": "0 9 * * *", "target_session_id": "archived-1"}); err == nil || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("orchestrator targeted an archived session: %v", err)
	}
	if _, err := callAs(t, h, "orch-1", ToolCreate, map[string]any{"name": "OrchNotice", "prompt": "P", "schedule": "0 9 * * *", "target_session_id": "current", "delivery_mode": "notice"}); err == nil {
		t.Fatal("orchestrator set notice")
	}
	if _, err := callAs(t, h, "orch-1", ToolCreate, map[string]any{"name": "Orch Current", "prompt": "P", "schedule": "0 10 * * *", "target_session_id": "current"}); err != nil {
		t.Fatalf("orchestrator current: %v", err)
	}
	if it, _ := h.s.Get("orch-current"); it.TargetSessionID != "orch-1" {
		t.Fatalf("orchestrator current target = %q", it.TargetSessionID)
	}
	if _, err := callAs(t, h, "orch-1", ToolCreate, map[string]any{"name": "Orch Member", "prompt": "P", "trigger": "webhook", "webhook_provider": "generic", "target_session_id": "agent-old"}); err != nil {
		t.Fatalf("orchestrator member: %v", err)
	}
	if it, _ := h.s.Get("orch-member"); it.TargetSessionID != "agent-1" || it.MaxRunsPerHour != 10 {
		t.Fatalf("orchestrator member saved %+v", it)
	}
	// Workstream agents are refused outright.
	if _, err := callAs(t, h, "agent-1", ToolList, map[string]any{}); err == nil {
		t.Fatal("agent listed automations")
	}
	if _, err := callAs(t, h, "agent-1", ToolCreate, map[string]any{"name": "Agent", "prompt": "P", "schedule": "0 9 * * *", "target_session_id": "current"}); err == nil {
		t.Fatal("agent created an automation")
	}
}

func TestToolUpdateFourLayers(t *testing.T) {
	h := setupToolHarness(t)
	globalSchedule := h.save(automations.Automation{Name: "Global schedule", Schedule: "0 9 * * *", Prompt: "Original.", WorkingDirectory: "/tmp/a", Model: "glm-5.3-flash", Autonomy: "high"})
	globalWebhook := h.save(automations.Automation{Name: "Global webhook", TriggerMode: automations.TriggerModeWebhook, WebhookProvider: automations.WebhookProviderGeneric, Prompt: "Webhook prompt.", Model: "glm-5.3-flash", Autonomy: "high"})
	globalAskFree := h.save(automations.Automation{Name: "Ask free", Schedule: "0 9 * * *", Prompt: "Ask free prompt.", WorkingDirectory: "/tmp/free", Model: "glm-5.3-flash"})
	targetOwn := h.save(automations.Automation{Name: "WS target", TriggerMode: automations.TriggerModeWebhook, WebhookProvider: automations.WebhookProviderGeneric, Prompt: "Target prompt.", TargetSessionID: "agent-1", DeliveryMode: automations.DeliveryModeNotice})
	targetPrevious := h.save(automations.Automation{Name: "WS previous", Schedule: "0 9 * * *", Prompt: "Previous prompt.", TargetSessionID: "agent-old"})
	otherTarget := h.save(automations.Automation{Name: "Other target", Schedule: "0 9 * * *", Prompt: "Other.", TargetSessionID: "other-1"})
	clientTarget := h.save(automations.Automation{Name: "Client target", Schedule: "0 9 * * *", Prompt: "Client.", TargetSessionID: "client-1"})

	// Ordinary client edits a non-ask-free schedule/new-session automation.
	if _, err := callAs(t, h, "client-1", ToolUpdate, map[string]any{
		"id": globalSchedule.ID, "prompt": "Changed.", "workingDirectory": "/tmp/b", "model": "other-model", "autonomy": "low",
	}); err != nil {
		t.Fatalf("client schedule edit: %v", err)
	}
	if it, _ := h.s.Get(globalSchedule.ID); it.Prompt != "Changed." || it.WorkingDirectory != "/tmp/b" || it.Model != "other-model" || it.Autonomy != "low" {
		t.Fatalf("client schedule saved %+v", it)
	}
	if _, err := callAs(t, h, "client-1", ToolUpdate, map[string]any{"id": globalSchedule.ID, "target_session_id": "current"}); err == nil || !strings.Contains(err.Error(), "not a Workstream session") {
		t.Fatalf("client update target current = %v", err)
	}
	if _, err := callAs(t, h, "client-1", ToolUpdate, map[string]any{"id": globalSchedule.ID, "autonomy": ""}); err == nil {
		t.Fatal("client cleared autonomy")
	}
	if _, err := callAs(t, h, "client-1", ToolUpdate, map[string]any{"id": globalSchedule.ID, "rotate_webhook_secret": true}); err == nil {
		t.Fatal("rotate_webhook_secret accepted")
	}

	// Prompt/folder/model/effort of webhook and target automations are UI-only.
	for _, args := range []map[string]any{
		{"id": globalWebhook.ID, "prompt": "New."},
		{"id": globalWebhook.ID, "workingDirectory": "/tmp/x"},
		{"id": globalWebhook.ID, "model": "x"},
		{"id": globalWebhook.ID, "reasoningEffort": "high"},
		{"id": targetOwn.ID, "prompt": "New."},
		{"id": targetOwn.ID, "workingDirectory": "/tmp/x"},
		{"id": targetOwn.ID, "model": "x"},
		{"id": targetOwn.ID, "reasoningEffort": "high"},
	} {
		if _, err := callAs(t, h, "client-1", ToolUpdate, args); err == nil {
			t.Errorf("locked prompt edit accepted: %v", args)
		}
	}
	// Client can edit name, payload filter and max runs on a webhook automation.
	if _, err := callAs(t, h, "client-1", ToolUpdate, map[string]any{
		"id": globalWebhook.ID, "name": "Renamed webhook", "payload_filter": "firing", "max_runs_per_hour": float64(5),
	}); err != nil {
		t.Fatalf("client webhook metadata: %v", err)
	}
	if it, _ := h.s.Get(globalWebhook.ID); it.Name != "Renamed webhook" || it.PayloadRegex != "firing" || it.MaxRunsPerHour != 5 {
		t.Fatalf("webhook metadata saved %+v", it)
	}

	// askFree: same values allowed, changes refused with the original message.
	for _, same := range []map[string]any{
		{"prompt": "Ask free prompt."}, {"workingDirectory": "/tmp/free/"}, {"model": " glm-5.3-flash"},
	} {
		same["id"] = globalAskFree.ID
		if _, err := callAs(t, h, "client-1", ToolUpdate, same); err != nil {
			t.Fatalf("askFree same %v: %v", same, err)
		}
	}
	for _, args := range []map[string]any{
		{"id": globalAskFree.ID, "prompt": "Other."},
		{"id": globalAskFree.ID, "workingDirectory": "/tmp/other"},
		{"id": globalAskFree.ID, "model": "other"},
	} {
		if _, err := callAs(t, h, "client-1", ToolUpdate, args); err == nil || err.Error() != askFree {
			t.Errorf("askFree change %v = %v", args, err)
		}
	}
	for _, args := range []map[string]any{
		{"id": globalAskFree.ID, "target_session_id": "current"},
		{"id": globalAskFree.ID, "trigger": "webhook"},
		{"id": globalAskFree.ID, "autonomy": "low"},
	} {
		if _, err := callAs(t, h, "client-1", ToolUpdate, args); err == nil {
			t.Errorf("askFree structural change accepted: %v", args)
		}
	}

	// Client ownership: a legacy target outside a Workstream no longer
	// validates, and a Workstream automation is not the client's.
	if _, err := callAs(t, h, "client-1", ToolUpdate, map[string]any{"id": clientTarget.ID, "name": "My target"}); err == nil || !strings.Contains(err.Error(), "not a Workstream session") {
		t.Fatalf("client legacy target update = %v", err)
	}
	if _, err := callAs(t, h, "client-1", ToolUpdate, map[string]any{"id": targetOwn.ID, "name": "Stolen"}); err == nil {
		t.Fatal("client edited a Workstream automation")
	}

	// Orchestrator: allowed metadata and name on its Workstream; globals and others refused.
	if _, err := callAs(t, h, "orch-1", ToolUpdate, map[string]any{"id": targetPrevious.ID, "name": "Renamed previous"}); err != nil {
		t.Fatalf("orchestrator rename own: %v", err)
	}
	if _, err := callAs(t, h, "orch-1", ToolUpdate, map[string]any{"id": targetOwn.ID, "name": "Renamed target", "payload_filter": "firing", "max_runs_per_hour": float64(3)}); err != nil {
		t.Fatalf("orchestrator own metadata: %v", err)
	}
	if it, _ := h.s.Get(targetOwn.ID); it.Name != "Renamed target" || it.PayloadRegex != "firing" || it.MaxRunsPerHour != 3 {
		t.Fatalf("orchestrator own saved %+v", it)
	}
	for _, args := range []map[string]any{
		{"id": targetOwn.ID, "prompt": "Other."},
		{"id": targetOwn.ID, "workingDirectory": "/tmp/x"},
		{"id": targetOwn.ID, "model": "x"},
		{"id": targetOwn.ID, "reasoningEffort": "high"},
		{"id": targetOwn.ID, "target_session_id": "orch-1"},
		{"id": targetOwn.ID, "delivery_mode": "wake"},
		{"id": targetOwn.ID, "trigger": "schedule"},
		{"id": targetOwn.ID, "webhook_provider": "github"},
	} {
		if _, err := callAs(t, h, "orch-1", ToolUpdate, args); err == nil {
			t.Errorf("orchestrator forbidden edit accepted: %v", args)
		}
	}
	for _, id := range []string{globalSchedule.ID, globalWebhook.ID, otherTarget.ID} {
		if _, err := callAs(t, h, "orch-1", ToolUpdate, map[string]any{"id": id, "name": "Nope"}); err == nil {
			t.Errorf("orchestrator edited unowned %s", id)
		}
	}
	if _, err := callAs(t, h, "agent-1", ToolUpdate, map[string]any{"id": targetOwn.ID, "name": "Agent edit"}); err == nil {
		t.Fatal("agent edited an automation")
	}
	// Notice cannot be changed by tools.
	if _, err := callAs(t, h, "client-1", ToolUpdate, map[string]any{"id": targetOwn.ID, "delivery_mode": "wake"}); err == nil {
		t.Fatal("notice changed or unowned target edited")
	}
}

func TestUnavailableCallerIsRefused(t *testing.T) {
	h := setupToolHarness(t)
	h.s.cfg.Access = ToolAccess{Caller: func(string) ToolCaller { return ToolCaller{} }}
	for _, tool := range []string{ToolList, ToolCreate, ToolUpdate, ToolPause, ToolRun} {
		if _, err := callAs(t, h, "orch-1", tool, map[string]any{"id": "x", "name": "x", "prompt": "p", "schedule": "0 9 * * *", "paused": true}); err == nil ||
			!strings.Contains(err.Error(), "roles are not available") {
			t.Errorf("%s with unavailable caller = %v", tool, err)
		}
	}
	h.s.cfg.Access = ToolAccess{Caller: func(string) ToolCaller {
		return ToolCaller{Role: CallerClient, CurrentSessionID: "client-1"}
	}}
	if _, err := callAs(t, h, "client-1", ToolCreate, map[string]any{
		"name": "No resolver", "prompt": "P", "schedule": "0 9 * * *", "target_session_id": "current",
	}); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("target without Resolve = %v", err)
	}
}

func TestRunAutomationToolReportsTargetDeliveryStatus(t *testing.T) {
	h := setupToolHarness(t)
	a := h.save(automations.Automation{Name: "Target", Schedule: "0 9 * * *", Prompt: "Go.", TargetSessionID: "agent-1"})
	for _, tc := range []struct {
		status, reason, want, not string
	}{
		{"queued", "", "Queued delivery", ""},
		{"dispatched", "", "Dispatched delivery", ""},
		{"skipped", "not_found", "Skipped delivery", "Delivered"},
		{"failed", "target_archived", "Failed delivery", "Delivered"},
	} {
		h.s.cfg.Deliver = &fakeDeliverer{fn: func(context.Context, EventDelivery) (string, string) {
			return tc.status, tc.reason
		}}
		text, err := callAs(t, h, "orch-1", ToolRun, map[string]any{"id": a.ID})
		if err != nil {
			t.Fatalf("run %s: %v", tc.status, err)
		}
		if !strings.Contains(text, tc.want) || tc.not != "" && strings.Contains(text, tc.not) {
			t.Errorf("run %s = %q", tc.status, text)
		}
		if tc.reason != "" && !strings.Contains(text, tc.reason) {
			t.Errorf("run %s missing reason = %q", tc.status, text)
		}
	}
}

func TestToolListMetadataAndOwnership(t *testing.T) {
	h := setupToolHarness(t)
	global := h.save(automations.Automation{Name: "Global", Schedule: "0 9 * * *", Prompt: "G.", Autonomy: "high"})
	own := h.save(automations.Automation{
		Name: "WS hook", TriggerMode: automations.TriggerModeWebhook, WebhookProvider: automations.WebhookProviderGeneric,
		Prompt: "W.", TargetSessionID: "agent-1", PayloadRegex: "firing", MaxRunsPerHour: 6,
	})
	other := h.save(automations.Automation{Name: "Other", Schedule: "0 9 * * *", Prompt: "O.", TargetSessionID: "other-1"})
	client := h.save(automations.Automation{Name: "Client hook", TriggerMode: automations.TriggerModeWebhook, WebhookProvider: automations.WebhookProviderGeneric, Prompt: "C.", TargetSessionID: "client-1", DeliveryMode: automations.DeliveryModeNotice})

	text, err := callAs(t, h, "orch-1", ToolList, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, global.ID) || strings.Contains(text, other.ID) || strings.Contains(text, client.ID) || !strings.Contains(text, own.ID) {
		t.Fatalf("orchestrator list = %s", text)
	}
	if !strings.Contains(text, `"triggerMode": "webhook"`) || !strings.Contains(text, `"targetSessionId": "agent-1"`) ||
		!strings.Contains(text, `"webhookProvider": "generic"`) || !strings.Contains(text, `"payloadRegex": "firing"`) ||
		!strings.Contains(text, `"maxRunsPerHour": 6`) || strings.Contains(text, "whsec_") {
		t.Fatalf("orchestrator list metadata = %s", text)
	}

	text, err = callAs(t, h, "client-1", ToolList, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, global.ID) || !strings.Contains(text, client.ID) || strings.Contains(text, own.ID) || strings.Contains(text, other.ID) {
		t.Fatalf("client list = %s", text)
	}
	if !strings.Contains(text, `"deliveryMode": "notice"`) || strings.Contains(text, "whsec_") {
		t.Fatalf("client list delivery/secret = %s", text)
	}
	if _, err := callAs(t, h, "agent-1", ToolList, map[string]any{}); err == nil {
		t.Fatal("agent listed automations")
	}
}

func TestToolPauseRunOwnership(t *testing.T) {
	h := setupToolHarness(t)
	h.s.cfg.Deliver = &fakeDeliverer{fn: func(context.Context, EventDelivery) (string, string) { return "queued", "" }}
	global := h.save(automations.Automation{Name: "Global", Schedule: "0 9 * * *", Prompt: "G."})
	own := h.save(automations.Automation{Name: "Own", Schedule: "0 9 * * *", Prompt: "O.", TargetSessionID: "agent-1"})
	other := h.save(automations.Automation{Name: "Other", Schedule: "0 9 * * *", Prompt: "X.", TargetSessionID: "other-1"})
	clientOwn := h.save(automations.Automation{Name: "Client own", Schedule: "0 9 * * *", Prompt: "C.", TargetSessionID: "client-1"})

	if _, err := callAs(t, h, "orch-1", ToolPause, map[string]any{"id": own.ID, "paused": true}); err != nil {
		t.Fatalf("orchestrator pause own: %v", err)
	}
	if _, err := callAs(t, h, "orch-1", ToolPause, map[string]any{"id": global.ID, "paused": true}); err == nil {
		t.Fatal("orchestrator paused global")
	}
	if _, err := callAs(t, h, "orch-1", ToolPause, map[string]any{"id": other.ID, "paused": true}); err == nil {
		t.Fatal("orchestrator paused other")
	}
	if text, err := callAs(t, h, "orch-1", ToolRun, map[string]any{"id": own.ID}); err != nil || !strings.Contains(text, "Queued delivery") || !strings.Contains(text, "agent-1") {
		t.Fatalf("orchestrator run own: %q %v", text, err)
	}
	if _, err := callAs(t, h, "orch-1", ToolRun, map[string]any{"id": global.ID}); err == nil {
		t.Fatal("orchestrator ran global")
	}
	if _, err := callAs(t, h, "client-1", ToolPause, map[string]any{"id": own.ID, "paused": true}); err == nil {
		t.Fatal("client paused Workstream automation")
	}
	if _, err := callAs(t, h, "client-1", ToolRun, map[string]any{"id": own.ID}); err == nil {
		t.Fatal("client ran Workstream automation")
	}
	text, err := callAs(t, h, "client-1", ToolRun, map[string]any{"id": clientOwn.ID})
	if err != nil || !strings.Contains(text, "Queued delivery") || !strings.Contains(text, "client-1") {
		t.Fatalf("client ran own: %q %v", text, err)
	}
	if _, err := callAs(t, h, "agent-1", ToolPause, map[string]any{"id": own.ID, "paused": true}); err == nil {
		t.Fatal("agent paused an automation")
	}
}

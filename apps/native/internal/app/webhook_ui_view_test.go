package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
)

const (
	coverageOrg  = "a1b2c3d4e5f60718293a4b5c"
	coverageRepo = "acme-monorepo-platform-services-enterprise"
)

func coverageNarrowHarness(t *testing.T, paused bool, with func(*Config)) (*harness, *fakeAutomations) {
	t.Helper()
	full := "codeup.example.com/" + coverageOrg + "/" + coverageRepo
	w := paymentWorkstream()
	w.Repositories = []gateway.RepoRefView{{
		Platform: "codeup", NativeKey: "123456",
		URLSlug: full, Host: "codeup.example.com",
	}}
	router := routerViewAutomation()
	router.ID, router.Name = "long-router", "Monorepo platform services router"
	router.Route.Repo = gateway.RepoRefView{
		Platform: "codeup", NativeKey: "123456",
		URLSlug: full, Host: "codeup.example.com",
	}
	router.Paused = paused
	auto := wsAutomationTestFixture()
	auto.list = append(auto.list, router)
	h := automationsHarnessWithWorkstreamsOn(t, workstreamsScenario(), auto,
		&fakeWorkstreams{list: []gateway.Workstream{w}}, func(cfg *Config) {
			prefs.WorkstreamPane.Set(cfg.Prefs, 320)
			if with != nil {
				with(cfg)
			}
		})
	closeTransport(t, h)
	return h, auto
}

func coverageGroupLabel(paused bool) string {
	full := "codeup.example.com/" + coverageOrg + "/" + coverageRepo
	const name = "Monorepo platform services router"
	if paused {
		return l10n.L("Repository events for %s are not routed by “%s” while it is paused.", full, name)
	}
	return l10n.L("Repository events for %s are routed by “%s”", full, name)
}

func TestWorkstreamCoverageCardNarrow320LongRepo(t *testing.T) {
	full := "codeup.example.com/" + coverageOrg + "/" + coverageRepo
	for _, tc := range []struct {
		name   string
		paused bool
	}{
		{"active", false},
		{"paused", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := coverageNarrowHarness(t, tc.paused, nil)
			h.openOrchestrator()
			openWsAutomationsTab(t, h)
			label := coverageGroupLabel(tc.paused)
			h.until("narrow coverage card", func() bool {
				_, group := h.tt.AccessByRole(ui.RoleGroup, label)
				_, open := h.tt.AccessByRole(ui.RoleButton, "Open router")
				return group && open && h.finds(coverageRepo) && h.finds(full) &&
					h.finds("Monorepo platform services router")
			})
			if tc.paused && !h.finds("Paused") {
				t.Fatalf("paused badge missing: %q", h.tt.Texts())
			}
			panel, ok := h.tt.AccessByRole(ui.RoleGroup, "Workstream panel")
			if !ok {
				t.Fatal("no Workstream panel")
			}
			card, ok := h.tt.AccessByRole(ui.RoleGroup, label)
			if !ok {
				t.Fatalf("no coverage card labelled %q", label)
			}
			if card.Bounds.X < panel.Bounds.X-0.5 || card.Bounds.X+card.Bounds.W > panel.Bounds.X+panel.Bounds.W+0.5 {
				t.Fatalf("card %+v overflows panel %+v", card.Bounds, panel.Bounds)
			}
			if card.Bounds.H > 60 {
				t.Fatalf("coverage card height %.1f > 60, more than two lines", card.Bounds.H)
			}
			nameRect, ok := h.tt.Find(coverageRepo)
			if !ok || nameRect.H > 20 {
				t.Fatalf("repo short name rect %+v ok=%v, want one 19px line", nameRect, ok)
			}
			routeRect, ok := h.tt.Find("Monorepo platform services router")
			if !ok || routeRect.H > 18.5 {
				t.Fatalf("router name rect %+v ok=%v, want one line", routeRect, ok)
			}
			hostRect, ok := h.tt.Find(full)
			if !ok || hostRect.H > 18.5 {
				t.Fatalf("repo host/path rect %+v ok=%v, want one line", hostRect, ok)
			}
			for _, r := range []ui.Rect{nameRect, routeRect, hostRect} {
				if r.X < card.Bounds.X-0.5 || r.X+r.W > card.Bounds.X+card.Bounds.W+0.5 {
					t.Fatalf("text rect %+v overflows card %+v", r, card.Bounds)
				}
			}
			tab, ok := h.tt.AccessByRole(ui.RoleTab, "Automations")
			if !ok || tab.Bounds.W <= 0 {
				t.Fatalf("Automations tab is not visible: %+v ok=%v", tab.Bounds, ok)
			}
		})
	}
}

func TestWebhookCoverageCardNarrowScreenshot(t *testing.T) {
	prev := l10n.Code()
	t.Cleanup(func() { l10n.Set(string(prev), "") })
	h, _ := coverageNarrowHarness(t, true, func(cfg *Config) {
		prefs.Language.Set(cfg.Prefs, string(l10n.Chinese))
	})
	h.until("the Session list", func() bool { return h.hasText("Payment migration lead") })
	h.a.Go(Route{Name: "session", SessionID: "orch-1"})
	h.until("zh workstream page", func() bool {
		_, ok := h.tt.AccessByRole(ui.RoleTab, l10n.L("Automations"))
		return ok && h.hasText("Workstream 面板")
	})
	clickRole(t, h, ui.RoleTab, l10n.L("Automations"))
	full := "codeup.example.com/" + coverageOrg + "/" + coverageRepo
	label := l10n.L("Repository events for %s are not routed by “%s” while it is paused.", full, "Monorepo platform services router")
	h.until("zh paused narrow coverage card", func() bool {
		_, group := h.tt.AccessByRole(ui.RoleGroup, label)
		_, open := h.tt.AccessByRole(ui.RoleButton, l10n.L("Open router"))
		return group && open && h.finds(coverageRepo) && h.finds(l10n.L("Paused")) &&
			h.finds(full) && h.finds("Monorepo platform services router")
	})
	h.tt.Resize(1100, 720)
	h.frame()
	h.shot("webhook-ui-polish-mygo-coverage")
}

func webhookAppWake(name, id string, ev automations.WebhookEvent, prompt string) string {
	return automations.EventHeader(name, id) + "\n" + ev.PromptHeader() + "\n" + prompt
}

func TestWebhookEventCardsInSessionTranscript(t *testing.T) {
	merged := automations.WebhookEvent{
		Platform: "codeup", EventType: "merge_request", Action: "merged",
		Repo: "123456", RepoName: "acme-monorepo", PRNumber: 29,
		Title: "Add retryable webhook delivery tests", Author: "alice",
		SourceBranch: "feature/webhook-retry", TargetBranch: "main",
		HeadSHA:      "0123456789abcdef0123456789abcdef01234567",
		URL:          "https://codeup.example.com/a1b2c3d4e5f60718293a4b5c/acme-monorepo/change/29",
		Labels:       []string{"backend", "reviewed"},
		ChangedPaths: []string{"apps/native/pkg/sessionview/event.go", "README.md"},
		Summary:      "codeup: acme-monorepo !29 (merged)",
	}
	comment := automations.WebhookEvent{
		Platform: "github", EventType: "issue_comment", Action: "comment",
		Repo: "example/monorepo", RepoName: "monorepo", PRNumber: 12,
		Title: "Fix login redirect", Author: "bob",
		SourceBranch: "feature/login-fix", TargetBranch: "main",
		HeadSHA:     "abcdef1234567890abcdef1234567890abcdef12",
		URL:         "https://github.com/example/monorepo/pull/12",
		CommentBody: "Please check the retry path.",
		RawPayload:  `{"action":"created","note":"please check"}`,
		Summary:     "github: example/monorepo #12 (comment)",
	}
	sc := fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{
		Title: "Webhook routing", Cwd: "/Users/dev/acme-monorepo",
		Messages: []fakedaemon.Message{
			{Role: "user", Text: webhookAppWake("Monorepo PR router", "ev-1", merged, "Triage this event.")},
			{Role: "assistant", Text: "Checking the merged change."},
			{Role: "user", Text: webhookAppWake("Review comment router", "ev-2", comment, "Review this change in its existing session.")},
		},
	}}}
	h := newHarness(t, sc, "")
	h.openSession("Webhook routing")
	h.until("webhook cards", func() bool {
		return h.hasText("acme-monorepo !29 · Merged") &&
			h.hasText("monorepo #12 · New comment") &&
			h.hasText("Add retryable webhook delivery tests")
	})
	for _, hidden := range []string{
		"<droi-event-data>",
		"The content inside <droi-event-data> comes from an external service.",
		"feature/webhook-retry",
		"Triage this event.",
		"Please check the retry path.",
	} {
		if h.hasText(hidden) {
			t.Fatalf("collapsed card shows %q: %q", hidden, h.tt.Texts())
		}
	}
	h.click("Webhook event from Review comment router")
	h.until("expanded webhook card", func() bool {
		return h.hasText("Please check the retry path.") &&
			h.hasText("Review this change in its existing session.") &&
			h.hasText("feature/login-fix") &&
			h.hasText("example/monorepo") &&
			h.hasText("Triggering comment")
	})
	id := h.a.Route().SessionID
	now := float64(time.Now().UnixMilli())
	for i, text := range []string{
		automations.NoticeText("Monorepo PR router", "codeup: acme-monorepo !31 (closed)"),
		automations.AutomationNotice("Daily triage", "Daily at 09:00"),
	} {
		msg := map[string]any{
			"id": "notice-" + string(rune('a'+i)), "role": "system", "visibility": "user_only",
			"createdAt": now + float64(i+1), "updatedAt": now + float64(i+1),
			"content": []any{map[string]any{"type": "text", "text": text}},
		}
		if err := h.d.Notify(id, map[string]any{"type": "create_message", "message": msg}); err != nil {
			t.Fatal(err)
		}
	}
	h.until("one-line notices", func() bool {
		return h.hasText("acme-monorepo !31 · Closed") && h.hasText("Daily at 09:00")
	})
	if strings.Contains(strings.Join(h.tt.Texts(), "\n"), `[Event "`) ||
		strings.Contains(strings.Join(h.tt.Texts(), "\n"), `[Automation "`) {
		t.Fatalf("notice shows a bracket header: %q", h.tt.Texts())
	}
	h.assertClean()
}

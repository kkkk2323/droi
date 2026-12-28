package automationwork

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/pkg/webhook"
)

var extProviderSeq atomic.Int64

func uniqueExtensionProvider(base string, p func(string) webhook.Provider) string {
	name := fmt.Sprintf("%s-%d", base, extProviderSeq.Add(1))
	if err := automations.RegisterWebhookProvider(p(name)); err != nil {
		panic(err)
	}
	return name
}

func genericWebhookHeaders(t *testing.T, s *Scheduler, id, eventKey string) http.Header {
	t.Helper()
	secret, err := s.WebhookSecret(id)
	if err != nil || secret == "" {
		t.Fatalf("secret: %q %v", secret, err)
	}
	h := http.Header{}
	h.Set("X-Webhook-Secret", secret)
	h.Set("X-Event-Type", "alert")
	if eventKey != "" {
		h.Set("X-Delivery-ID", eventKey)
	}
	return h
}

func TestPayloadRegexFiltersFirstMiBAndCacheRefresh(t *testing.T) {
	h := newHarness(t, "10:00")
	s := h.s
	defer s.Close()
	gh := &GatewayHost{Scheduler: s}
	saved, err := s.Save(automations.Automation{
		Name: "Firing", Prompt: "Triage.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGeneric, PayloadRegex: `"status"\s*:\s*"firing"`,
	})
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"status":"resolved"}`)
	res, status, err := gh.DeliverWebhook(context.Background(), saved.ID, genericWebhookHeaders(t, s, saved.ID, ""), nil, body)
	if err != nil || status != http.StatusAccepted || res.Status != string(automations.DeliveryFiltered) {
		t.Fatalf("filtered = (%+v, %d, %v)", res, status, err)
	}
	if h.starter.count() != 0 {
		t.Fatalf("filtered event started %d runs", h.starter.count())
	}
	store := automations.Store{Dir: h.dir}
	if seen, _ := store.SeenEvents(saved.ID); len(seen) != 0 {
		t.Fatalf("filtered wrote seen events %v", seen)
	}
	if recent, _ := store.RecentBodies(saved.ID); len(recent) != 0 {
		t.Fatalf("filtered wrote recent bodies %v", recent)
	}
	recs, _ := s.Deliveries(saved.ID, 0)
	if len(recs) != 1 || recs[0].Status != automations.DeliveryFiltered || recs[0].Reason == "" {
		t.Fatalf("filtered records %+v", recs)
	}
	// The filter is cached by id+expression; an update invalidates it.
	if _, err := s.Update(saved.ID, func(old automations.Automation) (automations.Automation, error) {
		old.PayloadRegex = `"status"\s*:\s*"resolved"`
		return old, nil
	}); err != nil {
		t.Fatal(err)
	}
	res, status, err = gh.DeliverWebhook(context.Background(), saved.ID, genericWebhookHeaders(t, s, saved.ID, ""), nil, body)
	if err != nil || status != http.StatusAccepted || res.Status != string(automations.DeliveryDispatched) {
		t.Fatalf("after regex update = (%+v, %d, %v)", res, status, err)
	}
	waitFor(t, "the matching run", func() bool { return h.starter.count() == 1 })

	// Only the first 1 MiB participates in matching.
	saved2, err := s.Save(automations.Automation{
		Name: "Firing Two", Prompt: "Triage.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGeneric, PayloadRegex: `firing`,
	})
	if err != nil {
		t.Fatal(err)
	}
	late := append(bytes.Repeat([]byte("a"), automations.WebhookRegexLimit), []byte("firing")...)
	res, _, err = gh.DeliverWebhook(context.Background(), saved2.ID, genericWebhookHeaders(t, s, saved2.ID, "late"), nil, late)
	if err != nil || res.Status != string(automations.DeliveryFiltered) {
		t.Fatalf("late match = (%+v, %v)", res, err)
	}
	early := append([]byte("firing"), bytes.Repeat([]byte("a"), automations.WebhookRegexLimit)...)
	res, _, err = gh.DeliverWebhook(context.Background(), saved2.ID, genericWebhookHeaders(t, s, saved2.ID, "early"), nil, early)
	if err != nil || res.Status != string(automations.DeliveryDispatched) {
		t.Fatalf("early match = (%+v, %v)", res, err)
	}
}

func TestInvalidRuntimePayloadRegexFailsClosed(t *testing.T) {
	h := newHarness(t, "10:00")
	s := h.s
	s.cfg.Deliver = &fakeDeliverer{}
	gh := &GatewayHost{Scheduler: s}
	saved, err := s.Save(automations.Automation{
		Name: "Broken", Prompt: "Triage.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGeneric, PayloadRegex: "ok",
	})
	if err != nil {
		t.Fatal(err)
	}
	hb := "---\nname: Broken\ntrigger: webhook\nwebhookProvider: generic\npayloadRegex: \"[\"\n---\n\nTriage.\n"
	if err := os.WriteFile(filepath.Join(s.Folder(saved.ID), "HEARTBEAT.md"), []byte(hb), 0o644); err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"status":"firing"}`)
	headers := genericWebhookHeaders(t, s, saved.ID, "bad-regex-key")
	res, status, err := gh.DeliverWebhook(context.Background(), saved.ID, headers, nil, body)
	if err != nil || status != http.StatusAccepted || res.Status != string(automations.DeliveryFailed) || res.Reason != "invalid payload regex" {
		t.Fatalf("invalid regex = (%+v, %d, %v)", res, status, err)
	}
	recs, _ := s.Deliveries(saved.ID, 0)
	if len(recs) != 1 || recs[0].Status != automations.DeliveryFailed || recs[0].Reason != "invalid payload regex" {
		t.Fatalf("records %+v", recs)
	}
	if h.starter.count() != 0 {
		t.Fatalf("invalid regex started %d runs", h.starter.count())
	}
	store := automations.Store{Dir: h.dir}
	if seen, _ := store.SeenEvents(saved.ID); len(seen) != 1 || seen[0] != "bad-regex-key" {
		t.Fatalf("final failed did not record event key: %v", seen)
	}
	// A body without an EventKey records its hash on a terminal failure too.
	headers.Del("X-Delivery-ID")
	if res, _, err := gh.DeliverWebhook(context.Background(), saved.ID, headers, nil, body); err != nil || res.Status != string(automations.DeliveryFailed) {
		t.Fatalf("second invalid regex = (%+v, %v)", res, err)
	}
	if recent, _ := store.RecentBodies(saved.ID); len(recent) != 1 || recent[0].Hash != automations.BodyHash(body) {
		t.Fatalf("final failed did not record body hash: %v", recent)
	}
}

func TestBodyHashDedupeWithoutEventKeyAndTenMinuteWindow(t *testing.T) {
	h := newHarness(t, "10:00")
	s := h.s
	defer s.Close()
	gh := &GatewayHost{Scheduler: s}
	saved, err := s.Save(automations.Automation{
		Name: "Hook", Prompt: "Triage.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGeneric, MaxConcurrency: 8,
	})
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"status":"firing"}`)
	hdr := genericWebhookHeaders(t, s, saved.ID, "")
	res, _, err := gh.DeliverWebhook(context.Background(), saved.ID, hdr, nil, body)
	if err != nil || res.Status != string(automations.DeliveryDispatched) {
		t.Fatalf("first = (%+v, %v)", res, err)
	}
	waitFor(t, "the first run", func() bool { return h.starter.count() == 1 })
	res, _, err = gh.DeliverWebhook(context.Background(), saved.ID, hdr, nil, body)
	if err != nil || res.Status != string(automations.DeliveryDeduped) {
		t.Fatalf("body duplicate = (%+v, %v)", res, err)
	}
	if h.starter.count() != 1 {
		t.Fatalf("duplicate started a run: %d", h.starter.count())
	}
	// Same body with an explicit delivery id is not body-deduped.
	h2 := genericWebhookHeaders(t, s, saved.ID, "delivery-1")
	res, _, err = gh.DeliverWebhook(context.Background(), saved.ID, h2, nil, body)
	if err != nil || res.Status != string(automations.DeliveryDispatched) {
		t.Fatalf("event key one = (%+v, %v)", res, err)
	}
	waitFor(t, "the second run", func() bool { return h.starter.count() == 2 })
	res, _, err = gh.DeliverWebhook(context.Background(), saved.ID, h2, nil, body)
	if err != nil || res.Status != string(automations.DeliveryDeduped) {
		t.Fatalf("event key duplicate = (%+v, %v)", res, err)
	}
	h3 := genericWebhookHeaders(t, s, saved.ID, "delivery-2")
	res, _, err = gh.DeliverWebhook(context.Background(), saved.ID, h3, nil, body)
	if err != nil || (res.Status != string(automations.DeliveryDispatched) && res.Status != string(automations.DeliveryQueued)) {
		t.Fatalf("event key two = (%+v, %v)", res, err)
	}
	waitFor(t, "the third run", func() bool { return h.starter.count() == 3 })
	// After ten minutes the same body is processed again.
	h.set("10:11")
	res, _, err = gh.DeliverWebhook(context.Background(), saved.ID, hdr, nil, body)
	if err != nil || res.Status != string(automations.DeliveryDispatched) {
		t.Fatalf("after window = (%+v, %v)", res, err)
	}
	waitFor(t, "the fourth run", func() bool { return h.starter.count() == 4 })
}

func TestWebhookWritesDedupeStateOnlyForAdmittedOrTerminalFailure(t *testing.T) {
	h := newHarness(t, "10:00")
	s := h.s
	defer s.Close()
	gh := &GatewayHost{Scheduler: s}
	saved, err := s.Save(automations.Automation{
		Name: "Hook", Prompt: "Triage.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGeneric, PayloadRegex: `match`,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Filtered with an EventKey must not remember that key.
	hdr := genericWebhookHeaders(t, s, saved.ID, "filtered-key")
	body := []byte(`{"status":"quiet"}`)
	if res, _, err := gh.DeliverWebhook(context.Background(), saved.ID, hdr, nil, body); err != nil || res.Status != string(automations.DeliveryFiltered) {
		t.Fatalf("filtered = (%+v, %v)", res, err)
	}
	if _, err := s.Update(saved.ID, func(old automations.Automation) (automations.Automation, error) {
		old.PayloadRegex = ""
		return old, nil
	}); err != nil {
		t.Fatal(err)
	}
	if res, _, err := gh.DeliverWebhook(context.Background(), saved.ID, hdr, nil, body); err != nil || res.Status != string(automations.DeliveryDispatched) {
		t.Fatalf("filtered key was remembered: (%+v, %v)", res, err)
	}
	waitFor(t, "the run after filtered", func() bool { return h.starter.count() == 1 })
	// A skipped (paused) EventKey must not be remembered either.
	if err := s.SetPaused(saved.ID, true); err != nil {
		t.Fatal(err)
	}
	pausedHdr := genericWebhookHeaders(t, s, saved.ID, "paused-key")
	if res, _, err := gh.DeliverWebhook(context.Background(), saved.ID, pausedHdr, nil, []byte(`{"x":1}`)); err != nil || res.Status != string(automations.DeliverySkipped) {
		t.Fatalf("paused = (%+v, %v)", res, err)
	}
	if err := s.SetPaused(saved.ID, false); err != nil {
		t.Fatal(err)
	}
	if res, _, err := gh.DeliverWebhook(context.Background(), saved.ID, pausedHdr, nil, []byte(`{"x":1}`)); err != nil || res.Status != string(automations.DeliveryDispatched) {
		t.Fatalf("paused key was remembered: (%+v, %v)", res, err)
	}
	waitFor(t, "the run after resume", func() bool { return h.starter.count() == 2 })
}

func TestMaxRunsPerHourCapsAndRestores(t *testing.T) {
	h := newHarness(t, "10:00")
	s := h.s
	gh := &GatewayHost{Scheduler: s}
	saved, err := s.Save(automations.Automation{
		Name: "Capped", Prompt: "Triage.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGeneric, MaxRunsPerHour: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		res, status, err := gh.DeliverWebhook(context.Background(), saved.ID, genericWebhookHeaders(t, s, saved.ID, fmt.Sprintf("cap-%d", i)), nil, []byte(fmt.Sprintf(`{"n":%d}`, i)))
		if err != nil || status != http.StatusAccepted || res.Status != string(automations.DeliveryDispatched) {
			t.Fatalf("request %d = (%+v, %d, %v)", i, res, status, err)
		}
	}
	waitFor(t, "two runs", func() bool { return h.starter.count() == 2 })
	res, status, err := gh.DeliverWebhook(context.Background(), saved.ID, genericWebhookHeaders(t, s, saved.ID, "cap-3"), nil, []byte(`{"n":3}`))
	if err != nil || status != http.StatusAccepted || res.Status != string(automations.DeliveryRateCapped) {
		t.Fatalf("capped = (%+v, %d, %v)", res, status, err)
	}
	if h.starter.count() != 2 {
		t.Fatalf("rate-capped started a run: %d", h.starter.count())
	}
	recs, _ := s.Deliveries(saved.ID, 0)
	if len(recs) != 3 || recs[0].Status != automations.DeliveryRateCapped {
		t.Fatalf("records %+v", recs)
	}
	// The next UTC hour starts a fresh count.
	h.set("11:00")
	res, _, err = gh.DeliverWebhook(context.Background(), saved.ID, genericWebhookHeaders(t, s, saved.ID, "cap-4"), nil, []byte(`{"n":4}`))
	if err != nil || (res.Status != string(automations.DeliveryDispatched) && res.Status != string(automations.DeliveryQueued)) {
		t.Fatalf("next hour = (%+v, %v)", res, err)
	}
	// Restarting in the same hour restores queued/dispatched webhook admissions:
	// cap-4 is already the first of two admissions this hour.
	s.Close()
	h.set("11:00")
	h.open()
	s = h.s
	gh = &GatewayHost{Scheduler: s}
	res, _, err = gh.DeliverWebhook(context.Background(), saved.ID, genericWebhookHeaders(t, s, saved.ID, "cap-5"), nil, []byte(`{"n":5}`))
	if err != nil || (res.Status != string(automations.DeliveryDispatched) && res.Status != string(automations.DeliveryQueued)) {
		t.Fatalf("restored second admission = (%+v, %v)", res, err)
	}
	res, _, err = gh.DeliverWebhook(context.Background(), saved.ID, genericWebhookHeaders(t, s, saved.ID, "cap-6"), nil, []byte(`{"n":6}`))
	if err != nil || res.Status != string(automations.DeliveryRateCapped) {
		t.Fatalf("restored cap = (%+v, %v)", res, err)
	}
	// Zero means no hourly limit.
	h.set("12:00")
	unlimited, err := s.Save(automations.Automation{
		Name: "Unlimited", Prompt: "Triage.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGeneric, MaxRunsPerHour: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		res, _, err := gh.DeliverWebhook(context.Background(), unlimited.ID, genericWebhookHeaders(t, s, unlimited.ID, fmt.Sprintf("free-%d", i)), nil, []byte(fmt.Sprintf(`{"free":%d}`, i)))
		if err != nil || (res.Status != string(automations.DeliveryDispatched) && res.Status != string(automations.DeliveryQueued)) {
			t.Fatalf("unlimited %d = (%+v, %v)", i, res, err)
		}
	}
	s.Close()
}

func TestUnknownAndPanickingProvidersRecordFailures(t *testing.T) {
	h := newHarness(t, "10:00")
	s := h.s
	defer s.Close()
	gh := &GatewayHost{Scheduler: s}
	saveWebhook := func(provider string) automations.Automation {
		t.Helper()
		a, err := s.Save(automations.Automation{
			Name: "Ext " + provider, Prompt: "Triage.", TriggerMode: automations.TriggerModeWebhook,
			WebhookProvider: provider, MaxConcurrency: 1,
		})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	// Unknown provider: edit the stored provider after saving.
	known := uniqueExtensionProvider("p1b-ext-ok", func(name string) webhook.Provider {
		return extTestProvider{name: name, label: "Ext OK",
			verify: func(secret string, req webhook.Request) (string, bool) {
				return name, req.Headers.Get("X-Signature") == secret
			},
			parse: func(platform string, req webhook.Request) (webhook.Event, bool, string, error) {
				return webhook.Event{Platform: platform, EventType: "alert", Summary: "ext alert\nline", RawPayload: string(req.Body)}, true, "", nil
			}}
	})
	a := saveWebhook(known)
	secret, _ := s.WebhookSecret(a.ID)
	// Custom provider end-to-end: request body delivered and wrapped.
	hdr := http.Header{"X-Signature": {secret}}
	res, status, err := gh.DeliverWebhook(context.Background(), a.ID, hdr, nil, []byte(`{"alert":true}`))
	if err != nil || status != http.StatusAccepted || res.Status != string(automations.DeliveryDispatched) {
		t.Fatalf("custom provider = (%+v, %d, %v)", res, status, err)
	}
	waitFor(t, "the custom run", func() bool { return h.starter.count() == 1 })
	if got := h.starter.last().Prompt; !strings.Contains(got, "<droi-event-data>") || !strings.Contains(got, "ext alert line") {
		t.Fatalf("custom run prompt = %q", got)
	}

	// Unknown provider after it was unregistered from the Automation file.
	hbPath := filepath.Join(s.Folder(a.ID), "HEARTBEAT.md")
	content, err := os.ReadFile(hbPath)
	if err != nil {
		t.Fatal(err)
	}
	unknown := strings.Replace(string(content), "webhookProvider: "+known, "webhookProvider: gone-provider", 1)
	if unknown == string(content) {
		t.Fatalf("provider line not replaced in %q", content)
	}
	if err := os.WriteFile(hbPath, []byte(unknown), 0o644); err != nil {
		t.Fatal(err)
	}
	res, status, err = gh.DeliverWebhook(context.Background(), a.ID, hdr, nil, []byte(`{"alert":true}`))
	if err != nil || status != http.StatusAccepted || res.Status != string(automations.DeliveryFailed) || res.Reason != "unknown webhook provider" {
		t.Fatalf("unknown provider = (%+v, %d, %v)", res, status, err)
	}

	// Verify panic and Parse panic are recorded as failed, never crash.
	verifyPanic := uniqueExtensionProvider("p1b-ext-verify-panic", func(name string) webhook.Provider {
		return extTestProvider{name: name, label: "Verify Panic",
			verify: func(string, webhook.Request) (string, bool) { panic("verify boom") }}
	})
	b := saveWebhook(verifyPanic)
	bsec, _ := s.WebhookSecret(b.ID)
	res, status, err = gh.DeliverWebhook(context.Background(), b.ID, http.Header{"X-Signature": {bsec}}, nil, []byte(`{}`))
	if err != nil || status != http.StatusAccepted || res.Status != string(automations.DeliveryFailed) || res.Reason != "webhook provider failed" {
		t.Fatalf("verify panic = (%+v, %d, %v)", res, status, err)
	}
	parsePanic := uniqueExtensionProvider("p1b-ext-parse-panic", func(name string) webhook.Provider {
		return extTestProvider{name: name, label: "Parse Panic",
			verify: func(secret string, req webhook.Request) (string, bool) {
				return name, req.Headers.Get("X-Signature") == secret
			},
			parse: func(string, webhook.Request) (webhook.Event, bool, string, error) { panic("parse boom") }}
	})
	c := saveWebhook(parsePanic)
	csec, _ := s.WebhookSecret(c.ID)
	res, status, err = gh.DeliverWebhook(context.Background(), c.ID, http.Header{"X-Signature": {csec}}, nil, []byte(`{}`))
	if err != nil || status != http.StatusAccepted || res.Status != string(automations.DeliveryFailed) || res.Reason != "webhook provider failed" {
		t.Fatalf("parse panic = (%+v, %d, %v)", res, status, err)
	}
	recs, _ := s.Deliveries(a.ID, 0)
	if len(recs) < 2 || recs[0].Status != automations.DeliveryFailed || recs[0].Reason != "unknown webhook provider" {
		t.Fatalf("unknown records %+v", recs)
	}
}

type extTestProvider struct {
	name, label string
	verify      func(string, webhook.Request) (string, bool)
	parse       func(string, webhook.Request) (webhook.Event, bool, string, error)
}

func (p extTestProvider) Name() string  { return p.name }
func (p extTestProvider) Label() string { return p.label }
func (p extTestProvider) Verify(secret string, req webhook.Request) (string, bool) {
	return p.verify(secret, req)
}
func (p extTestProvider) Parse(platform string, req webhook.Request) (webhook.Event, bool, string, error) {
	return p.parse(platform, req)
}

func TestPlatformCompatibleWithExtensionProvider(t *testing.T) {
	if !platformCompatible("custom-alerts", "custom-alerts") {
		t.Fatal("extension provider platform should be compatible")
	}
	if platformCompatible("custom-alerts", "github") {
		t.Fatal("extension provider platform should not match github")
	}
	if !platformCompatible(automations.WebhookProviderGit, automations.WebhookProviderGitHub) ||
		!platformCompatible(automations.WebhookProviderGit, automations.WebhookProviderCodeup) {
		t.Fatal("git provider should accept github and codeup platforms")
	}
	if platformCompatible("github", "codeup") {
		t.Fatal("github should not accept codeup")
	}
}

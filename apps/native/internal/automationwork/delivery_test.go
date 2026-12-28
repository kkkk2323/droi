package automationwork

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/mcpserver"
)

type fakeDeliverer struct {
	mu  sync.Mutex
	got []EventDelivery
	fn  func(ctx context.Context, d EventDelivery) (string, string)
}

func (f *fakeDeliverer) DeliverEvent(ctx context.Context, d EventDelivery) (string, string) {
	f.mu.Lock()
	f.got = append(f.got, d)
	fn := f.fn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, d)
	}
	return "dispatched", ""
}

func (f *fakeDeliverer) calls() []EventDelivery {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]EventDelivery(nil), f.got...)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("no %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestTargetWebhookDeliversRecordsAndDedupes(t *testing.T) {
	dir := t.TempDir()
	del := &fakeDeliverer{}
	s := New(Config{Dir: dir, Starter: newWebhookTestStarter(), Deliver: del, Hold: func() func() { return func() {} }})
	defer s.Close()
	gh := &GatewayHost{Scheduler: s, ResolveTarget: func(id string) (string, string) { return "cur-" + id, "" }}

	saved, err := s.Save(automations.Automation{
		Name: "On-call", Prompt: "Triage this alert.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGeneric,
		TargetSessionID: "sess-1", DeliveryMode: automations.DeliveryModeNotice,
	})
	if err != nil {
		t.Fatal(err)
	}
	if saved.TargetSessionID != "sess-1" || saved.DeliveryMode != automations.DeliveryModeNotice {
		t.Fatalf("saved %+v", saved)
	}
	secret, err := s.WebhookSecret(saved.ID)
	if err != nil || secret == "" {
		t.Fatal(err)
	}
	headers := http.Header{}
	headers.Set("X-Webhook-Secret", secret)
	headers.Set("X-Event-Type", "alert")
	headers.Set("X-Delivery-ID", "d-1")
	body := []byte(`{"status":"firing","summary":"disk almost full"}`)

	res, status, err := gh.DeliverWebhook(context.Background(), saved.ID, headers, nil, body)
	if err != nil || status != http.StatusAccepted || res.Status != string(automations.DeliveryDispatched) || res.DeliveryID == "" {
		t.Fatalf("DeliverWebhook = (%+v, %d, %v)", res, status, err)
	}
	got := del.calls()
	if len(got) != 1 || got[0].TargetSessionID != "sess-1" || got[0].Mode != automations.DeliveryModeNotice {
		t.Fatalf("deliverer got %+v", got)
	}
	if !strings.HasPrefix(got[0].WakeText, "[Event \"On-call\" ("+saved.ID+")]") || !strings.Contains(got[0].WakeText, "<droi-event-data>") || !strings.Contains(got[0].WakeText, "Triage this alert.") {
		t.Fatalf("wake text %q", got[0].WakeText)
	}
	if got[0].NoticeText != "[Event \"On-call\"] webhook: alert" {
		t.Fatalf("notice text %q", got[0].NoticeText)
	}
	recs, _ := s.Deliveries(saved.ID, 0)
	if len(recs) != 1 || recs[0].Status != automations.DeliveryDispatched || recs[0].TargetSessionID != "sess-1" || recs[0].Mode != automations.DeliveryModeNotice {
		t.Fatalf("records %+v", recs)
	}

	// The same delivery id again is deduped and reaches no one.
	dup, status, err := gh.DeliverWebhook(context.Background(), saved.ID, headers, nil, body)
	if err != nil || status != http.StatusAccepted || dup.Status != string(automations.DeliveryDeduped) {
		t.Fatalf("duplicate = (%+v, %d, %v)", dup, status, err)
	}
	if len(del.calls()) != 1 {
		t.Fatalf("a duplicate was delivered: %+v", del.calls())
	}
	recs, _ = s.Deliveries(saved.ID, 0)
	if len(recs) != 2 || recs[0].Status != automations.DeliveryDeduped {
		t.Fatalf("records after duplicate %+v", recs)
	}

	// A paused Automation skips the delivery and records why.
	if err := s.SetPaused(saved.ID, true); err != nil {
		t.Fatal(err)
	}
	headers2 := headers.Clone()
	headers2.Set("X-Delivery-ID", "d-2")
	skipped, status, err := gh.DeliverWebhook(context.Background(), saved.ID, headers2, nil, body)
	if err != nil || status != http.StatusAccepted || skipped.Status != string(automations.DeliverySkipped) {
		t.Fatalf("paused = (%+v, %d, %v)", skipped, status, err)
	}
	if len(del.calls()) != 1 {
		t.Fatalf("a paused automation was delivered: %+v", del.calls())
	}

	// The secret may come as ?secret= instead of a header.
	if err := s.SetPaused(saved.ID, false); err != nil {
		t.Fatal(err)
	}
	headers3 := http.Header{}
	headers3.Set("X-Event-Type", "alert")
	headers3.Set("X-Delivery-ID", "d-3")
	q := url.Values{"secret": {secret}}
	if res, status, err := gh.DeliverWebhook(context.Background(), saved.ID, headers3, q, body); err != nil || status != http.StatusAccepted || res.Status != string(automations.DeliveryDispatched) {
		t.Fatalf("?secret= = (%+v, %d, %v)", res, status, err)
	}
	if len(del.calls()) != 2 {
		t.Fatalf("calls %+v", del.calls())
	}
}

func TestDeliverWebhookPostAuthRateLimitAndAsyncStatus(t *testing.T) {
	dir := t.TempDir()
	del := &fakeDeliverer{fn: func(_ context.Context, d EventDelivery) (string, string) {
		return "queued", ""
	}}
	s := New(Config{Dir: dir, Starter: newWebhookTestStarter(), Deliver: del, Hold: func() func() { return func() {} }})
	defer s.Close()
	gh := &GatewayHost{Scheduler: s}
	saved, err := s.Save(automations.Automation{
		Name: "On-call", Prompt: "Triage.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGeneric, TargetSessionID: "sess-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	secret, _ := s.WebhookSecret(saved.ID)
	headers := http.Header{}
	headers.Set("X-Webhook-Secret", secret)
	body := []byte(`{"a":1}`)
	var lastID string
	for i := 0; i < maxWebhookPerMinute; i++ {
		h := headers.Clone()
		h.Set("X-Delivery-ID", "d-"+time.Duration(i).String())
		res, status, err := gh.DeliverWebhook(context.Background(), saved.ID, h, nil, body)
		if err != nil || status != http.StatusAccepted || res.Status != string(automations.DeliveryQueued) {
			t.Fatalf("request %d = (%+v, %d, %v)", i, res, status, err)
		}
		lastID = res.DeliveryID
	}
	h := headers.Clone()
	h.Set("X-Delivery-ID", "over")
	if _, status, err := gh.DeliverWebhook(context.Background(), saved.ID, h, nil, body); err == nil || status != http.StatusTooManyRequests {
		t.Fatalf("over the limit = (%d, %v)", status, err)
	}
	if recs, _ := s.Deliveries(saved.ID, 0); len(recs) != maxWebhookPerMinute {
		t.Fatalf("the rate-limited request wrote a record: %d records", len(recs))
	}

	// The Coordinator reports a queued delivery's later dispatch through
	// OnStatus, which updates the same record.
	last := del.calls()[maxWebhookPerMinute-1]
	find := func(id string) automations.Delivery {
		recs, _ := s.Deliveries(saved.ID, 0)
		for _, d := range recs {
			if d.ID == id {
				return d
			}
		}
		t.Fatalf("no record %s", id)
		return automations.Delivery{}
	}
	if d := find(lastID); d.Status != automations.DeliveryQueued {
		t.Fatalf("record before flush %+v", d)
	}
	last.OnStatus("dispatched", "", "sess-1")
	waitFor(t, "the dispatched record", func() bool {
		d := find(lastID)
		return d.Status == automations.DeliveryDispatched && d.SessionID == "sess-1"
	})
}

func TestDeliverNowRunRefusalAndTargetSave(t *testing.T) {
	dir := t.TempDir()
	del := &fakeDeliverer{}
	s := New(Config{Dir: dir, Starter: newWebhookTestStarter(), Deliver: del, Hold: func() func() { return func() {} }})
	defer s.Close()
	gh := &GatewayHost{Scheduler: s, ResolveTarget: func(id string) (string, string) {
		if id == "prev-1" {
			return "cur-1", ""
		}
		return id, ""
	}}

	// A literal "current" is never stored.
	if _, err := gh.Save(context.Background(), gateway.Automation{Name: "x", Prompt: "y", Schedule: "0 9 * * *", TargetSessionID: "current"}); err == nil {
		t.Fatal("Save accepted targetSessionId current")
	}
	// A target the Workstreams cannot resolve is refused.
	gh.ResolveTarget = func(id string) (string, string) { return "", "target_archived" }
	if _, err := gh.Save(context.Background(), gateway.Automation{Name: "x", Prompt: "y", Schedule: "0 9 * * *", TargetSessionID: "old"}); err == nil || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("Save archived target = %v", err)
	}
	// A previous session id is stored as the current one.
	gh.ResolveTarget = func(id string) (string, string) {
		if id == "prev-1" {
			return "cur-1", ""
		}
		return id, ""
	}
	saved, err := gh.Save(context.Background(), gateway.Automation{Name: "On-call", Prompt: "Triage.", Schedule: "0 9 * * *", TargetSessionID: " prev-1 "})
	if err != nil || saved.TargetSessionID != "cur-1" {
		t.Fatalf("Save previous target = (%+v, %v)", saved, err)
	}

	// Run now refuses a target Automation; Deliver delivers it once.
	if _, err := gh.Run(context.Background(), saved.ID); err == nil {
		t.Fatal("Run accepted a target Automation")
	} else {
		var refused *gateway.RefusedRequest
		if !errors.As(err, &refused) {
			t.Fatalf("Run error = %v", err)
		}
	}
	d, err := gh.Deliver(context.Background(), saved.ID)
	if err != nil || d.Status != string(automations.DeliveryDispatched) || d.TargetSessionID != "cur-1" {
		t.Fatalf("Deliver = (%+v, %v)", d, err)
	}
	if len(del.calls()) != 1 || del.calls()[0].WakeText != "Triage." {
		t.Fatalf("deliverer got %+v", del.calls())
	}
	// A schedule delivery into a session is the prompt itself, and notice is
	// the one-line schedule notice.
	if recs, _ := gh.Deliveries(context.Background(), saved.ID, 0); len(recs) != 1 || recs[0].Trigger != string(automations.TriggerManual) {
		t.Fatalf("deliveries %+v", recs)
	}

	// A new-session Automation cannot be delivered with Deliver.
	plain, err := gh.Save(context.Background(), gateway.Automation{Name: "Daily", Prompt: "Report.", Schedule: "0 9 * * *"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gh.Deliver(context.Background(), plain.ID); err == nil {
		t.Fatal("Deliver accepted a new-session Automation")
	}
}

func TestTargetDeliveryRetriesDaemonUnavailableThenFails(t *testing.T) {
	old := deliveryRetryWait
	deliveryRetryWait = 10 * time.Millisecond
	t.Cleanup(func() { deliveryRetryWait = old })

	dir := t.TempDir()
	del := &fakeDeliverer{fn: func(context.Context, EventDelivery) (string, string) {
		return "queued", "daemon_unavailable"
	}}
	s := New(Config{Dir: dir, Starter: newWebhookTestStarter(), Deliver: del, Hold: func() func() { return func() {} }})
	defer s.Close()
	saved, err := s.Save(automations.Automation{
		Name: "On-call", Prompt: "Triage.", Schedule: "0 9 * * *", TargetSessionID: "sess-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.DeliverNow(context.Background(), saved.ID)
	if err != nil || d.Status != automations.DeliveryQueued || d.Reason != "daemon_unavailable" {
		t.Fatalf("DeliverNow = (%+v, %v)", d, err)
	}
	waitFor(t, "the delivery to fail after its retries", func() bool {
		recs, _ := s.Deliveries(saved.ID, 0)
		return len(recs) == 1 && recs[0].Status == automations.DeliveryFailed && recs[0].Reason == "daemon_unavailable"
	})
	if got := len(del.calls()); got != maxWebhookUnavailableRetries+1 {
		t.Fatalf("attempts = %d, want %d", got, maxWebhookUnavailableRetries+1)
	}

	// A busy queue (queued with no reason) is not retried by the Scheduler.
	busy := &fakeDeliverer{fn: func(context.Context, EventDelivery) (string, string) { return "queued", "" }}
	s2 := New(Config{Dir: t.TempDir(), Starter: newWebhookTestStarter(), Deliver: busy, Hold: func() func() { return func() {} }})
	defer s2.Close()
	a2, err := s2.Save(automations.Automation{Name: "On-call", Prompt: "Triage.", Schedule: "0 9 * * *", TargetSessionID: "sess-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s2.DeliverNow(context.Background(), a2.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond)
	if got := len(busy.calls()); got != 1 {
		t.Fatalf("busy delivery attempted %d times", got)
	}
}

func TestNewSessionWebhookWritesDeliveriesAndStartupRecovery(t *testing.T) {
	dir := t.TempDir()
	st := newWebhookTestStarter()
	s := New(Config{Dir: dir, Starter: st, Hold: func() func() { return func() {} }})
	defer s.Close()
	gh := &GatewayHost{Scheduler: s}
	saved, err := s.Save(automations.Automation{
		Name: "PR Review", Prompt: "Review.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGeneric, MaxConcurrency: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	secret, _ := s.WebhookSecret(saved.ID)
	body := []byte(`{"a":1}`)
	send := func(id string) WebhookResult {
		h := http.Header{}
		h.Set("X-Webhook-Secret", secret)
		h.Set("X-Delivery-ID", id)
		res, status, err := gh.DeliverWebhook(context.Background(), saved.ID, h, nil, body)
		if err != nil || status != http.StatusAccepted {
			t.Fatalf("DeliverWebhook(%s) = (%+v, %d, %v)", id, res, status, err)
		}
		return WebhookResult{Status: res.Status, DeliveryID: res.DeliveryID, RunID: res.RunID}
	}
	r1 := send("d-1")
	if r1.Status != string(automations.DeliveryDispatched) || r1.RunID == "" {
		t.Fatalf("first = %+v", r1)
	}
	spec1 := st.waitStart(t)
	r2 := send("d-2")
	if r2.Status != string(automations.DeliveryQueued) {
		t.Fatalf("second = %+v", r2)
	}
	recs, _ := s.Deliveries(saved.ID, 0)
	if len(recs) != 2 || recs[0].ID != r2.DeliveryID || recs[0].Status != automations.DeliveryQueued || recs[1].ID != r1.DeliveryID || recs[1].Status != automations.DeliveryDispatched {
		t.Fatalf("records while busy %+v", recs)
	}
	s.Finished(spec1.RunID, automations.RunSucceeded, "")
	spec2 := st.waitStart(t)
	waitFor(t, "the queued record to dispatch", func() bool {
		recs, _ := s.Deliveries(saved.ID, 0)
		for _, d := range recs {
			if d.ID == r2.DeliveryID {
				return d.Status == automations.DeliveryDispatched && d.RunID == spec2.RunID
			}
		}
		return false
	})
	s.Finished(spec2.RunID, automations.RunSucceeded, "")

	// A delivery left queued by an earlier process is failed at startup.
	if err := s.store.SaveDelivery(saved.ID, automations.Delivery{ID: "d_left", At: time.Now(), Trigger: automations.TriggerWebhook, Status: automations.DeliveryQueued}, time.Now()); err != nil {
		t.Fatal(err)
	}
	s2 := New(Config{Dir: dir, Starter: st, Hold: func() func() { return func() {} }})
	defer s2.Close()
	recs, _ = s2.Deliveries(saved.ID, 0)
	var found bool
	for _, d := range recs {
		if d.ID == "d_left" {
			found = true
			if d.Status != automations.DeliveryFailed || d.Reason != "host_stopped" {
				t.Fatalf("leftover %+v", d)
			}
		}
	}
	if !found {
		t.Fatalf("leftover record gone: %+v", recs)
	}
}

func TestRunAutomationToolDeliversATargetAutomation(t *testing.T) {
	dir := t.TempDir()
	del := &fakeDeliverer{fn: func(context.Context, EventDelivery) (string, string) { return "queued", "" }}
	s := New(Config{Dir: dir, Starter: newWebhookTestStarter(), Deliver: del, Hold: func() func() { return func() {} }})
	defer s.Close()
	saved, err := s.Save(automations.Automation{Name: "On-call", Prompt: "Triage.", Schedule: "0 9 * * *", TargetSessionID: "sess-1"})
	if err != nil {
		t.Fatal(err)
	}
	srv := ToolServer(s, LocalZone)
	res, err := srv.Call(context.Background(), ToolRun, map[string]any{"id": saved.ID}, "sess-1")
	if err != nil || !strings.Contains(resultText(res), "Queued delivery") || !strings.Contains(resultText(res), "sess-1") {
		t.Fatalf("run_automation = (%+v, %v)", res, err)
	}
}

func resultText(r mcpserver.Result) string {
	var b strings.Builder
	for _, c := range r.Content {
		b.WriteString(c.Text)
	}
	return b.String()
}

func TestWebhookSecretIsShownOnceAndNeverListed(t *testing.T) {
	dir := t.TempDir()
	s := New(Config{Dir: dir, Starter: newWebhookTestStarter(), Hold: func() func() { return func() {} }})
	defer s.Close()
	gh := &GatewayHost{Scheduler: s}
	created, err := gh.Save(context.Background(), gateway.Automation{
		Name: "Hook", Prompt: "Go.", TriggerMode: automations.TriggerModeWebhook, WebhookProvider: automations.WebhookProviderGeneric,
	})
	if err != nil || created.WebhookSecret == "" {
		t.Fatalf("create = (%+v, %v)", created, err)
	}
	if created.MaxRunsPerHour != 0 {
		t.Fatalf("Gateway Save changed explicit 0 to %d, want unlimited", created.MaxRunsPerHour)
	}
	secretFile := filepath.Join(s.Folder(created.ID), ".webhook-secret")
	if _, err := os.Stat(secretFile); err != nil {
		t.Fatalf("secret file: %v", err)
	}

	// An update neither returns the secret nor creates one.
	if err := os.Remove(secretFile); err != nil {
		t.Fatal(err)
	}
	updated, err := gh.Save(context.Background(), gateway.Automation{
		ID: created.ID, Name: "Hook 2", Prompt: "Go.", TriggerMode: automations.TriggerModeWebhook, WebhookProvider: automations.WebhookProviderGeneric,
	})
	if err != nil || updated.WebhookSecret != "" {
		t.Fatalf("update = (%+v, %v)", updated, err)
	}
	if _, err := os.Stat(secretFile); !os.IsNotExist(err) {
		t.Fatalf("an update generated a secret: %v", err)
	}
	// An inbound webhook with no stored secret is refused and generates none.
	h := http.Header{}
	h.Set("X-Webhook-Secret", created.WebhookSecret)
	if _, status, err := gh.DeliverWebhook(context.Background(), created.ID, h, nil, []byte(`{}`)); err == nil || status != http.StatusUnauthorized {
		t.Fatalf("missing secret inbound = (%d, %v)", status, err)
	}
	if _, err := os.Stat(secretFile); !os.IsNotExist(err) {
		t.Fatalf("an inbound webhook generated a secret: %v", err)
	}

	list, err := gh.List(context.Background())
	if err != nil || len(list) != 1 || list[0].WebhookSecret != "" {
		t.Fatalf("list %+v %v", list, err)
	}
	rotated, err := gh.RotateWebhookSecret(context.Background(), created.ID)
	if err != nil || rotated == "" || rotated == created.WebhookSecret {
		t.Fatalf("rotate = (%q, %v)", rotated, err)
	}
	if list, _ := gh.List(context.Background()); list[0].WebhookSecret != "" {
		t.Fatalf("list after rotate %+v", list[0])
	}
}

func TestTargetDeliveryAsyncDispatchedIsNotOverwrittenByQueuedReturn(t *testing.T) {
	dir := t.TempDir()
	del := &fakeDeliverer{fn: func(_ context.Context, d EventDelivery) (string, string) {
		// The Coordinator's delivery loop may finish before DeliverEvent
		// returns its first queued status.
		d.OnStatus("dispatched", "", "sess-1")
		return "queued", ""
	}}
	s := New(Config{Dir: dir, Starter: newWebhookTestStarter(), Deliver: del, Hold: func() func() { return func() {} }})
	defer s.Close()
	saved, err := s.Save(automations.Automation{Name: "On-call", Prompt: "Triage.", Schedule: "0 9 * * *", TargetSessionID: "sess-1"})
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.DeliverNow(context.Background(), saved.ID)
	if err != nil || d.Status != automations.DeliveryDispatched || d.SessionID != "sess-1" {
		t.Fatalf("DeliverNow = (%+v, %v)", d, err)
	}
	recs, _ := s.Deliveries(saved.ID, 0)
	if len(recs) != 1 || recs[0].Status != automations.DeliveryDispatched || recs[0].SessionID != "sess-1" {
		t.Fatalf("record was overwritten: %+v", recs)
	}
}

func TestPendingWebhooksSkippedWhenAutomationStopsAcceptingWebhooks(t *testing.T) {
	dir := t.TempDir()
	st := newWebhookTestStarter()
	s := New(Config{Dir: dir, Starter: st, Hold: func() func() { return func() {} }})
	defer s.Close()
	gh := &GatewayHost{Scheduler: s}
	saved, err := s.Save(automations.Automation{
		Name: "PR Review", Prompt: "Review.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGeneric, MaxConcurrency: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	secret, _ := s.WebhookSecret(saved.ID)
	body := []byte(`{"a":1}`)
	send := func(id string) WebhookResult {
		h := http.Header{}
		h.Set("X-Webhook-Secret", secret)
		h.Set("X-Delivery-ID", id)
		res, status, err := gh.DeliverWebhook(context.Background(), saved.ID, h, nil, body)
		if err != nil || status != http.StatusAccepted {
			t.Fatalf("DeliverWebhook(%s) = (%+v, %d, %v)", id, res, status, err)
		}
		return WebhookResult{Status: res.Status, DeliveryID: res.DeliveryID, RunID: res.RunID}
	}
	r1 := send("d-1")
	if r1.Status != string(automations.DeliveryDispatched) {
		t.Fatalf("first = %+v", r1)
	}
	spec := st.waitStart(t)
	r2 := send("d-2")
	if r2.Status != string(automations.DeliveryQueued) {
		t.Fatalf("second = %+v", r2)
	}
	// Switching the Automation to a schedule drops its pending webhook, but
	// the delivery record says why instead of staying queued.
	if _, err := s.Save(automations.Automation{
		ID: saved.ID, Name: "PR Review", Prompt: "Review.", TriggerMode: automations.TriggerModeSchedule,
		Schedule: "0 9 * * *",
	}); err != nil {
		t.Fatal(err)
	}
	recs, _ := s.Deliveries(saved.ID, 0)
	for _, d := range recs {
		if d.ID == r2.DeliveryID {
			if d.Status != automations.DeliverySkipped || d.Reason != "automation no longer accepts webhooks" {
				t.Fatalf("pending record after switch = %+v", d)
			}
			s.Finished(spec.RunID, automations.RunSucceeded, "")
			return
		}
	}
	t.Fatalf("no record %s in %+v", r2.DeliveryID, recs)
}

func TestSchedulerCloseWaitsForTickTargetDelivery(t *testing.T) {
	dir := t.TempDir()
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	del := &fakeDeliverer{fn: func(context.Context, EventDelivery) (string, string) {
		once.Do(func() { close(entered) })
		<-release
		return "dispatched", ""
	}}
	var nowMu sync.Mutex
	now := time.Date(2026, 4, 20, 8, 0, 0, 0, time.UTC)
	s := New(Config{
		Dir: dir, Starter: newWebhookTestStarter(), Deliver: del, Hold: func() func() { return func() {} },
		Location: time.UTC,
		Now: func() time.Time {
			nowMu.Lock()
			defer nowMu.Unlock()
			return now
		},
	})
	saved, err := s.Save(automations.Automation{
		Name: "On-call", Prompt: "Triage.", Schedule: "0 9 * * *", TargetSessionID: "sess-1",
		CreatedAt: time.Date(2026, 4, 20, 8, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	nowMu.Lock()
	now = now.Add(time.Hour)
	nowMu.Unlock()
	wg := s.tick(context.Background())
	<-entered
	closed := make(chan struct{})
	go func() {
		s.Close()
		close(closed)
	}()
	select {
	case <-closed:
		t.Fatal("Close returned while a tick target delivery was running")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not return after the delivery finished")
	}
	wg.Wait()
	recs, _ := s.Deliveries(saved.ID, 0)
	if len(recs) != 1 || recs[0].Status != automations.DeliveryDispatched {
		t.Fatalf("records after Close %+v", recs)
	}
}

func TestSchedulerCloseWaitsForHTTPAndRetryTargetDeliveries(t *testing.T) {
	// An HTTP target delivery in flight makes Close wait for it.
	dir := t.TempDir()
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	del := &fakeDeliverer{fn: func(context.Context, EventDelivery) (string, string) {
		once.Do(func() { close(entered) })
		<-release
		return "dispatched", ""
	}}
	s := New(Config{Dir: dir, Starter: newWebhookTestStarter(), Deliver: del, Hold: func() func() { return func() {} }})
	gh := &GatewayHost{Scheduler: s}
	saved, err := s.Save(automations.Automation{
		Name: "On-call", Prompt: "Triage.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGeneric, TargetSessionID: "sess-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	secret, _ := s.WebhookSecret(saved.ID)
	headers := http.Header{}
	headers.Set("X-Webhook-Secret", secret)
	headers.Set("X-Delivery-ID", "d-1")
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, status, err := gh.DeliverWebhook(context.Background(), saved.ID, headers, nil, []byte(`{}`)); err != nil || status != http.StatusAccepted {
			t.Errorf("DeliverWebhook = (%d, %v)", status, err)
		}
	}()
	<-entered
	closed := make(chan struct{})
	go func() {
		s.Close()
		close(closed)
	}()
	select {
	case <-closed:
		t.Fatal("Close returned while an HTTP target delivery was running")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not return")
	}
	<-done
	recs, _ := s.Deliveries(saved.ID, 0)
	if len(recs) != 1 || recs[0].Status != automations.DeliveryDispatched {
		t.Fatalf("records after Close %+v", recs)
	}
	// Once closed, no new delivery is admitted.
	if _, err := s.DeliverNow(context.Background(), saved.ID); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("DeliverNow after Close = %v", err)
	}
	if _, _, err := gh.DeliverWebhook(context.Background(), saved.ID, headers, nil, []byte(`{}`)); err == nil {
		t.Fatal("DeliverWebhook after Close was admitted")
	}

	// A retry waiting on its backoff is in s.wg too, and is failed when
	// Close cancels it.
	dir2 := t.TempDir()
	retrying := &fakeDeliverer{fn: func(context.Context, EventDelivery) (string, string) {
		return "queued", "daemon_unavailable"
	}}
	s2 := New(Config{Dir: dir2, Starter: newWebhookTestStarter(), Deliver: retrying, Hold: func() func() { return func() {} }})
	saved2, err := s2.Save(automations.Automation{Name: "On-call", Prompt: "Triage.", Schedule: "0 9 * * *", TargetSessionID: "sess-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s2.DeliverNow(context.Background(), saved2.ID); err != nil {
		t.Fatal(err)
	}
	s2.Close()
	recs2, _ := s2.Deliveries(saved2.ID, 0)
	if len(recs2) != 1 || recs2[0].Status != automations.DeliveryFailed || recs2[0].Reason != "host_stopped" {
		t.Fatalf("retry record after Close %+v", recs2)
	}
	if got := len(retrying.calls()); got != 1 {
		t.Fatalf("retry ran after Close: %d attempts", got)
	}
}

func TestOnStatusAfterCloseDoesNotWriteDeliveries(t *testing.T) {
	dir := t.TempDir()
	var mu sync.Mutex
	var callback func(status, reason, sessionID string)
	del := &fakeDeliverer{fn: func(_ context.Context, d EventDelivery) (string, string) {
		mu.Lock()
		callback = d.OnStatus
		mu.Unlock()
		return "queued", ""
	}}
	s := New(Config{Dir: dir, Starter: newWebhookTestStarter(), Deliver: del, Hold: func() func() { return func() {} }})
	saved, err := s.Save(automations.Automation{Name: "On-call", Prompt: "Triage.", Schedule: "0 9 * * *", TargetSessionID: "sess-1"})
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.DeliverNow(context.Background(), saved.ID)
	if err != nil || d.Status != automations.DeliveryQueued {
		t.Fatalf("DeliverNow = (%+v, %v)", d, err)
	}
	mu.Lock()
	late := callback
	mu.Unlock()
	if late == nil {
		t.Fatal("deliverer got no OnStatus")
	}
	s.Close()
	file := filepath.Join(s.Folder(saved.ID), "deliveries.jsonl")
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	// A Coordinator queue flushing after Close must not write the file.
	late("dispatched", "", "sess-1")
	late("failed", "host_stopped", "")
	after, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("deliveries.jsonl changed after Close:\n%s\n->\n%s", before, after)
	}
	recs, _ := s.Deliveries(saved.ID, 0)
	if len(recs) != 1 || recs[0].Status != automations.DeliveryQueued {
		t.Fatalf("records after late OnStatus: %+v", recs)
	}
}

package automationwork

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

func TestAutoPauseAfterFiveConsecutiveRunFailuresIgnoresInterruptedAndClearsOnSuccess(t *testing.T) {
	h := newHarness(t, "08:00")
	defer h.s.Close()
	a := h.save(automations.Automation{Name: "Daily report", Schedule: "0 9 * * *", Prompt: "Report."})
	ctx := context.Background()

	fail := func() {
		t.Helper()
		h.starter.mu.Lock()
		h.starter.fail = append(h.starter.fail, errors.New("boom"))
		h.starter.mu.Unlock()
		if _, err := h.s.RunNow(ctx, a.ID); err == nil {
			t.Fatal("failing start succeeded")
		}
	}
	for i := range 4 {
		fail()
		it := h.item(a.ID)
		if it.Paused || it.PausedReason != "" {
			t.Fatalf("paused after %d failures: %+v", i+1, it)
		}
	}
	// An interrupted run does not count as a failure.
	h.tick("09:00")
	if h.starter.count() == 0 {
		t.Fatal("scheduled run did not start")
	}
	runID := h.starter.last().RunID
	h.s.Finished(runID, automations.RunInterrupted, "The Daemon restarted during the run.")
	if it := h.item(a.ID); it.Paused || it.PausedReason != "" {
		t.Fatalf("interrupted run paused it: %+v", it)
	}
	// The fifth real failure auto-pauses it and records the reason.
	fail()
	it := h.item(a.ID)
	if !it.Paused || it.PausedReason != "Paused automatically after repeated failures." {
		t.Fatalf("after fifth failure %+v", it)
	}
	st, err := (automations.Store{Dir: h.dir}).State()
	if err != nil || st.PausedReason[a.ID] != it.PausedReason {
		t.Fatalf("state pausedReason %q / %v", st.PausedReason[a.ID], err)
	}
	h.mu.Lock()
	paused := append([]autoPausedNotice(nil), h.autoPaused...)
	h.mu.Unlock()
	if len(paused) != 1 || paused[0].a.ID != a.ID || paused[0].reason != it.PausedReason {
		t.Fatalf("AutoPaused calls %+v", paused)
	}
	gh := &GatewayHost{Scheduler: h.s}
	got, err := gh.List(ctx)
	if err != nil || len(got) != 1 || got[0].PausedReason != it.PausedReason || got[0].MaxRunsPerDay != 0 {
		t.Fatalf("gateway automation %+v err %v", got, err)
	}

	// A successful run clears the paused reason and resumes it.
	h.starter.mu.Lock()
	h.starter.fail = nil
	h.starter.mu.Unlock()
	run, err := h.s.RunNow(ctx, a.ID)
	if err != nil {
		t.Fatalf("RunNow after pause: %v", err)
	}
	h.s.Finished(run.RunID, automations.RunSucceeded, "")
	it = h.item(a.ID)
	if it.Paused || it.PausedReason != "" {
		t.Fatalf("after success %+v", it)
	}
	st, _ = (automations.Store{Dir: h.dir}).State()
	if _, ok := st.PausedReason[a.ID]; ok {
		t.Fatalf("success left pausedReason in state: %+v", st.PausedReason)
	}

	// A user resume clears the reason and the failure streak.
	for range 5 {
		fail()
	}
	if !h.item(a.ID).Paused {
		t.Fatal("second streak did not pause")
	}
	if err := h.s.SetPaused(a.ID, false); err != nil {
		t.Fatal(err)
	}
	it = h.item(a.ID)
	if it.Paused || it.PausedReason != "" {
		t.Fatalf("after user resume %+v", it)
	}
	fail()
	if h.item(a.ID).Paused {
		t.Fatal("one failure after user resume paused it; streak was not cleared")
	}
}

func TestTargetDeliveryFailuresAutoPauseAndIgnoreHostStopped(t *testing.T) {
	dir := t.TempDir()
	var mu sync.Mutex
	var paused []string
	var status = "failed"
	var reason = "delivery_failed"
	del := &fakeDeliverer{fn: func(context.Context, EventDelivery) (string, string) {
		mu.Lock()
		defer mu.Unlock()
		return status, reason
	}}
	s := New(Config{
		Dir: dir, Starter: &fakeStarter{}, Deliver: del,
		Now: func() time.Time { return at(t, "2026-11-05T10:00:00+08:00") },
		AutoPaused: func(a automations.Automation, why string) {
			mu.Lock()
			paused = append(paused, a.ID+":"+why)
			mu.Unlock()
		},
	})
	defer s.Close()
	ctx := context.Background()
	a, err := s.Save(automations.Automation{Name: "On-call", Prompt: "Triage.", TriggerMode: automations.TriggerModeWebhook, WebhookProvider: automations.WebhookProviderGeneric, TargetSessionID: "sess-1"})
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if _, err := s.DeliverNow(ctx, a.ID); err != nil {
			t.Fatal(err)
		}
	}
	it, _ := s.Get(a.ID)
	if !it.Paused || it.PausedReason != "Paused automatically after repeated failures." {
		t.Fatalf("target auto pause %+v", it)
	}
	mu.Lock()
	if len(paused) != 1 || paused[0] != a.ID+":Paused automatically after repeated failures." {
		mu.Unlock()
		t.Fatalf("AutoPaused %v", paused)
	}
	mu.Unlock()

	// A successful delivery clears the auto pause.
	mu.Lock()
	status, reason = "dispatched", ""
	mu.Unlock()
	if _, err := s.DeliverNow(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	it, _ = s.Get(a.ID)
	if it.Paused || it.PausedReason != "" {
		t.Fatalf("successful target delivery did not clear pause: %+v", it)
	}

	// host_stopped failures never count.
	b, err := s.Save(automations.Automation{Name: "Other", Prompt: "Triage.", TriggerMode: automations.TriggerModeWebhook, WebhookProvider: automations.WebhookProviderGeneric, TargetSessionID: "sess-2"})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	status, reason = "failed", "host_stopped"
	mu.Unlock()
	for range 6 {
		if _, err := s.DeliverNow(ctx, b.ID); err != nil {
			t.Fatal(err)
		}
	}
	if it, _ := s.Get(b.ID); it.Paused || it.PausedReason != "" {
		t.Fatalf("host_stopped deliveries paused: %+v", it)
	}
}

func TestPauseByTargetsPausesMatchingAutomationsAndClearsOnResume(t *testing.T) {
	h := newHarness(t, "10:00")
	defer h.s.Close()
	ctx := context.Background()
	a := h.save(automations.Automation{Name: "A", Prompt: "A.", TriggerMode: automations.TriggerModeWebhook, WebhookProvider: automations.WebhookProviderGeneric, TargetSessionID: "sess-a"})
	b := h.save(automations.Automation{Name: "B", Prompt: "B.", TriggerMode: automations.TriggerModeWebhook, WebhookProvider: automations.WebhookProviderGeneric, TargetSessionID: "sess-b"})
	paused := h.s.PauseByTargets([]string{"old-a", "sess-b"}, "The session it delivers to was archived.")
	if len(paused) != 1 || paused[0].ID != b.ID || paused[0].Name != "B" {
		t.Fatalf("PauseByTargets = %+v", paused)
	}
	if it := h.item(a.ID); it.Paused {
		t.Fatalf("unrelated automation paused: %+v", it)
	}
	it := h.item(b.ID)
	if !it.Paused || it.PausedReason != "The session it delivers to was archived." {
		t.Fatalf("target automation %+v", it)
	}
	h.mu.Lock()
	if len(h.autoPaused) != 1 || h.autoPaused[0].a.ID != b.ID {
		h.mu.Unlock()
		t.Fatalf("AutoPaused %+v", h.autoPaused)
	}
	h.mu.Unlock()
	if err := h.s.SetPaused(b.ID, false); err != nil {
		t.Fatal(err)
	}
	if it := h.item(b.ID); it.Paused || it.PausedReason != "" {
		t.Fatalf("after resume %+v", it)
	}
	// Already paused automations are left alone.
	if err := h.s.SetPaused(a.ID, true); err != nil {
		t.Fatal(err)
	}
	if got := h.s.PauseByTargets([]string{"sess-a"}, "reason"); len(got) != 0 {
		t.Fatalf("already paused matched: %+v", got)
	}
	_ = ctx
}

func TestMaxRunsPerDayCapsLocalDayAndRestores(t *testing.T) {
	h := newHarness(t, "2026-11-05T10:00:00+08:00")
	a := h.save(automations.Automation{
		Name: "Alerts", Prompt: "Triage.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGeneric, MaxRunsPerDay: 2,
	})
	ctx := context.Background()
	for i, want := range []string{"dispatched", "dispatched", "rate-capped"} {
		res, err := h.s.TriggerWebhookContext(ctx, a.ID, automations.WebhookEvent{EventKey: "e-" + string(rune('a'+i))})
		if err != nil || res.Status != want {
			t.Fatalf("event %d = (%+v, %v), want %s", i, res, err, want)
		}
		if want == "rate-capped" && res.Reason != "daily limit reached" {
			t.Fatalf("cap reason %q", res.Reason)
		}
	}
	recs, _ := h.s.Deliveries(a.ID, 0)
	if len(recs) != 3 || recs[0].Trigger != automations.TriggerWebhook || recs[0].Status != automations.DeliveryRateCapped || recs[0].Reason != "daily limit reached" {
		t.Fatalf("records %+v", recs)
	}
	// A restart on the same local day restores the daily count from deliveries.
	h.s.Close()
	now := func() time.Time {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.clock
	}
	s2 := New(Config{Dir: h.dir, Starter: h.starter, Now: now, Location: shanghai, Hold: func() func() { return func() {} }})
	defer s2.Close()
	res, err := s2.TriggerWebhookContext(ctx, a.ID, automations.WebhookEvent{EventKey: "e-d"})
	if err != nil || res.Status != "rate-capped" || res.Reason != "daily limit reached" {
		t.Fatalf("after restart same day = (%+v, %v)", res, err)
	}
	// The next local day starts fresh.
	h.set("2026-11-06T00:01:00+08:00")
	res, err = s2.TriggerWebhookContext(ctx, a.ID, automations.WebhookEvent{EventKey: "e-e"})
	if err != nil || res.Status != "dispatched" {
		t.Fatalf("next day = (%+v, %v)", res, err)
	}
}

func TestTestDeliverySkipsAuthDedupeAndCapsButRunsFilterAndPipeline(t *testing.T) {
	dir := t.TempDir()
	del := &fakeDeliverer{}
	starter := &fakeStarter{}
	s := New(Config{Dir: dir, Starter: starter, Deliver: del, Hold: func() func() { return func() {} }})
	defer s.Close()
	ctx := context.Background()
	gh := &GatewayHost{Scheduler: s}
	a, err := s.Save(automations.Automation{
		Name: "On-call", Prompt: "Triage.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGeneric, TargetSessionID: "sess-1",
		PayloadRegex: `"status":"firing"`, MaxRunsPerHour: 1, MaxRunsPerDay: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	// The synthetic test payload does not match this filter: filtered, trigger test.
	d, err := s.TestDelivery(ctx, a.ID)
	if err != nil || d.Status != automations.DeliveryFiltered || d.Trigger != automations.TriggerTest || d.Reason != "payload did not match the filter" {
		t.Fatalf("filtered test delivery %+v err %v", d, err)
	}
	if len(del.calls()) != 0 {
		t.Fatalf("filtered test delivery reached deliverer: %+v", del.calls())
	}
	// Match the test payload; paused and caps are skipped, so two tests dispatch.
	if _, err := s.Update(a.ID, func(old automations.Automation) (automations.Automation, error) {
		old.PayloadRegex = `"status"|"test"`
		return old, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPaused(a.ID, true); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		d, err := s.TestDelivery(ctx, a.ID)
		if err != nil || d.Status != automations.DeliveryDispatched || d.Trigger != automations.TriggerTest {
			t.Fatalf("test delivery %d = (%+v, %v)", i, d, err)
		}
	}
	if len(del.calls()) != 2 || del.calls()[0].DeliveryID == "" || del.calls()[0].TargetSessionID != "sess-1" {
		t.Fatalf("deliverer calls %+v", del.calls())
	}
	store := automations.Store{Dir: dir}
	if seen, _ := store.SeenEvents(a.ID); len(seen) != 0 {
		t.Fatalf("test delivery wrote seen events %v", seen)
	}
	if recent, _ := store.RecentBodies(a.ID); len(recent) != 0 {
		t.Fatalf("test delivery wrote recent bodies %v", recent)
	}
	// Test deliveries did not consume the hourly or daily cap: a normal event fits.
	if err := s.SetPaused(a.ID, false); err != nil {
		t.Fatal(err)
	}
	res, _, err := gh.DeliverWebhook(ctx, a.ID, genericWebhookHeaders(t, s, a.ID, ""), nil, []byte(`{"status":"firing"}`))
	if err != nil || res.Status != string(automations.DeliveryDispatched) {
		t.Fatalf("normal event after tests = (%+v, %v)", res, err)
	}
	d, err = s.TestDelivery(ctx, a.ID)
	if err != nil || d.Status != automations.DeliveryDispatched || d.Trigger != automations.TriggerTest {
		t.Fatalf("test delivery after cap = (%+v, %v)", d, err)
	}

	// A new-session webhook runs through the full pipeline with trigger test.
	b, err := s.Save(automations.Automation{
		Name: "New session", Prompt: "Report.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGeneric, MaxRunsPerHour: 1, MaxRunsPerDay: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	d, err = s.TestDelivery(ctx, b.ID)
	if err != nil || d.Status != automations.DeliveryDispatched || d.Trigger != automations.TriggerTest || d.RunID == "" {
		t.Fatalf("new-session test delivery = (%+v, %v)", d, err)
	}
	waitFor(t, "first test run active", func() bool {
		for _, r := range s.Active() {
			if r.RunID == d.RunID {
				return true
			}
		}
		return false
	})
	if spec := starter.last(); spec.Trigger != automations.TriggerTest || spec.Tags[0].Metadata["trigger"] != "test" {
		t.Fatalf("test run spec %+v", spec)
	}
	s.Finished(d.RunID, automations.RunSucceeded, "")
	d, err = s.TestDelivery(ctx, b.ID)
	if err != nil || d.Status != automations.DeliveryDispatched || d.RunID == "" {
		t.Fatalf("second new-session test = (%+v, %v)", d, err)
	}
	waitFor(t, "second test run active", func() bool {
		for _, r := range s.Active() {
			if r.RunID == d.RunID {
				return true
			}
		}
		return false
	})
	s.Finished(d.RunID, automations.RunSucceeded, "")
	// The test runs did not use the normal hourly/daily budget.
	wr, err := s.TriggerWebhookBody(ctx, b.ID, automations.WebhookEvent{EventKey: "normal-1"}, []byte(`{"a":1}`))
	if err != nil || wr.Status != "dispatched" {
		t.Fatalf("normal event after test runs = (%+v, %v)", wr, err)
	}

	// Non-webhook automations refuse a test event as a refused request.
	c, err := s.Save(automations.Automation{Name: "Daily", Schedule: "0 9 * * *", Prompt: "Report."})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.TestDelivery(ctx, c.ID); !errors.Is(err, ErrNotWebhook) {
		t.Fatalf("non-webhook TestDelivery err = %v", err)
	}
	if _, err := gh.TestDelivery(ctx, c.ID); err == nil {
		t.Fatal("GatewayHost.TestDelivery accepted a non-webhook automation")
	} else if _, refused := err.(*gateway.RefusedRequest); !refused {
		t.Fatalf("GatewayHost.TestDelivery err = %T %v", err, err)
	}
}

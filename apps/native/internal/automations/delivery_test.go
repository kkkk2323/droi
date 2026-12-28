package automations

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTargetFieldsRoundTripCleanAndValidate(t *testing.T) {
	store := Store{Dir: t.TempDir()}
	saved, err := store.Save(Automation{
		Name: "On-call", Prompt: "Triage.", TriggerMode: TriggerModeWebhook, WebhookProvider: WebhookProviderGeneric,
		TargetSessionID: "  sess-1  ", DeliveryMode: " NOTICE ",
		PayloadRegex: "  ^alert\\s+firing$  ", MaxRunsPerHour: 0,
		WorkingDirectory: "/tmp/x", Model: "m", ReasoningEffort: "high", Autonomy: "low", MaxConcurrency: 4,
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if saved.TargetSessionID != "sess-1" || saved.DeliveryMode != DeliveryModeNotice {
		t.Fatalf("target/delivery = %q/%q", saved.TargetSessionID, saved.DeliveryMode)
	}
	if saved.PayloadRegex != "  ^alert\\s+firing$  " {
		t.Fatalf("Clean trimmed payloadRegex: %q", saved.PayloadRegex)
	}
	if saved.MaxRunsPerHour != 0 {
		t.Fatalf("Clean changed 0 to %d", saved.MaxRunsPerHour)
	}
	if saved.WorkingDirectory != "" || saved.Model != "" || saved.ReasoningEffort != "" || saved.Autonomy != "" || saved.MaxConcurrency != 0 {
		t.Fatalf("Clean kept run-only fields: %+v", saved)
	}
	got, err := store.Get(saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.TargetSessionID != "sess-1" || got.DeliveryMode != DeliveryModeNotice || got.PayloadRegex != saved.PayloadRegex || got.MaxRunsPerHour != 0 {
		t.Fatalf("re-read %+v", got)
	}

	// Wake is the default and is stored as empty; an empty target clears the mode.
	cleaned := Clean(Automation{Name: "n", Prompt: "p", TriggerMode: TriggerModeWebhook, TargetSessionID: "s", DeliveryMode: DeliveryModeWake, MaxRunsPerHour: 7, PayloadRegex: "x"})
	if cleaned.DeliveryMode != "" || cleaned.MaxRunsPerHour != 7 || cleaned.PayloadRegex != "x" {
		t.Fatalf("Clean wake = %+v", cleaned)
	}
	cleaned = Clean(Automation{Name: "n", Prompt: "p", Schedule: "0 9 * * *", TargetSessionID: "", DeliveryMode: DeliveryModeNotice, PayloadRegex: "x", MaxRunsPerHour: 7})
	if cleaned.DeliveryMode != "" || cleaned.PayloadRegex != "" || cleaned.MaxRunsPerHour != 0 {
		t.Fatalf("Clean schedule = %+v", cleaned)
	}

	for _, bad := range []Automation{
		{Name: "n", Prompt: "p", TriggerMode: TriggerModeWebhook, TargetSessionID: "current"},
		{Name: "n", Prompt: "p", TriggerMode: TriggerModeWebhook, TargetSessionID: "s", DeliveryMode: "both"},
		{Name: "n", Prompt: "p", TriggerMode: TriggerModeWebhook, PayloadRegex: "("},
		{Name: "n", Prompt: "p", TriggerMode: TriggerModeWebhook, MaxRunsPerHour: MaxAllowedRunsPerHour + 1},
		{Name: "n", Prompt: "p", Schedule: "0 9 * * *", PayloadRegex: "x"},
		{Name: "n", Prompt: "p", Schedule: "0 9 * * *", MaxRunsPerHour: 5},
	} {
		if err := Validate(bad); err == nil {
			t.Errorf("Validate(%+v) = nil", bad)
		}
	}
}

func TestDeliveriesUpdateTrimAndRetention(t *testing.T) {
	store := Store{Dir: t.TempDir()}
	a, err := store.Save(Automation{Name: "On-call", Prompt: "Triage.", TriggerMode: TriggerModeWebhook, WebhookProvider: WebhookProviderGeneric})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	base := Delivery{ID: "d_1", At: now, Trigger: TriggerWebhook, Status: DeliveryQueued, EventKey: "k1", Summary: "one", TargetSessionID: "s1", Mode: "wake"}
	if err := store.SaveDelivery(a.ID, base, now); err != nil {
		t.Fatal(err)
	}
	base.Status, base.Reason = DeliveryDispatched, "ok"
	if err := store.SaveDelivery(a.ID, base, now); err != nil {
		t.Fatal(err)
	}
	list, err := store.Deliveries(a.ID)
	if err != nil || len(list) != 1 || list[0].Status != DeliveryDispatched || list[0].Reason != "ok" {
		t.Fatalf("update by id: %+v %v", list, err)
	}
	// An old record falls out of the 30 day retention.
	old := Delivery{ID: "d_old", At: now.Add(-DeliveryRetention - time.Hour), Trigger: TriggerSchedule, Status: DeliveryDispatched}
	if err := store.SaveDelivery(a.ID, old, now); err != nil {
		t.Fatal(err)
	}
	list, _ = store.Deliveries(a.ID)
	if len(list) != 1 || list[0].ID != "d_1" {
		t.Fatalf("retention kept: %+v", list)
	}
	// Long fields are cut, and the newest MaxDeliveries stay.
	for i := 0; i < MaxDeliveries+5; i++ {
		d := Delivery{
			ID: "d_" + strings.Repeat("x", i%3) + time.Duration(i).String(), At: now.Add(time.Duration(i) * time.Millisecond),
			Trigger: TriggerWebhook, Status: DeliveryQueued, Reason: strings.Repeat("r", 5000), Summary: strings.Repeat("s", 500),
		}
		if err := store.SaveDelivery(a.ID, d, now); err != nil {
			t.Fatal(err)
		}
	}
	list, _ = store.Deliveries(a.ID)
	if len(list) != MaxDeliveries {
		t.Fatalf("kept %d deliveries, want %d", len(list), MaxDeliveries)
	}
	last := list[len(list)-1]
	if len(last.Reason) > maxError || len(last.Summary) > 400 {
		t.Fatalf("long fields kept: reason %d summary %d", len(last.Reason), len(last.Summary))
	}
}

func TestParseHeartbeatNewFieldsAndBadMaxRuns(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "bad")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	hb := "---\nname: Bad\ntrigger: webhook\nwebhookProvider: generic\nmaxRunsPerHour: many\n---\n\nTriage.\n"
	if err := os.WriteFile(filepath.Join(folder, heartbeatFile), []byte(hb), 0o644); err != nil {
		t.Fatal(err)
	}
	list, err := (Store{Dir: dir}).List()
	if err != nil || len(list) != 1 || !strings.Contains(list[0].Invalid, "maxRunsPerHour") {
		t.Fatalf("list %+v %v", list, err)
	}
	if _, err := (Store{Dir: dir}).Get("bad"); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("Get bad = %v", err)
	}
}

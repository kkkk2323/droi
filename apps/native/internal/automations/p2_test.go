package automations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMaxRunsPerDayRoundTripValidationAndClean(t *testing.T) {
	dir := t.TempDir()
	st := Store{Dir: dir}
	saved, err := st.Save(Automation{
		Name: "Alerts", Prompt: "Triage.", TriggerMode: TriggerModeWebhook,
		WebhookProvider: WebhookProviderGeneric, MaxRunsPerDay: 25,
	})
	if err != nil {
		t.Fatal(err)
	}
	if saved.MaxRunsPerDay != 25 {
		t.Fatalf("saved maxRunsPerDay = %d", saved.MaxRunsPerDay)
	}
	raw, err := os.ReadFile(filepath.Join(st.Folder(saved.ID), heartbeatFile))
	if err != nil || !strings.Contains(string(raw), "maxRunsPerDay: 25\n") {
		t.Fatalf("HEARTBEAT.md %q err %v", raw, err)
	}
	got, err := st.Get(saved.ID)
	if err != nil || got.MaxRunsPerDay != 25 {
		t.Fatalf("parsed %+v err %v", got, err)
	}
	// Old files without the key mean no daily limit.
	old := "---\nname: Old\ntrigger: webhook\nwebhookProvider: generic\nschedule: \"\"\n---\n\nPrompt.\n"
	legacyDir := filepath.Join(t.TempDir(), "old")
	if err := os.MkdirAll(legacyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, heartbeatFile), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	legacy, err := parseHeartbeat(old)
	if err != nil || legacy.MaxRunsPerDay != 0 || legacy.MaxRunsPerHour != 0 {
		t.Fatalf("legacy defaults %+v err %v", legacy, err)
	}
	if _, err := parseHeartbeat(strings.Replace(old, "webhookProvider: generic\n", "webhookProvider: generic\nmaxRunsPerDay: nope\n", 1)); err == nil {
		t.Fatal("non-numeric maxRunsPerDay was accepted")
	}

	cleaned := Clean(Automation{Name: "n", Prompt: "p", Schedule: "0 9 * * *", MaxRunsPerDay: 9})
	if cleaned.MaxRunsPerDay != 0 {
		t.Fatalf("Clean kept maxRunsPerDay on a scheduled automation: %+v", cleaned)
	}
	for _, a := range []Automation{
		{Name: "n", Prompt: "p", TriggerMode: TriggerModeWebhook, MaxRunsPerDay: -1},
		{Name: "n", Prompt: "p", TriggerMode: TriggerModeWebhook, MaxRunsPerDay: MaxAllowedRunsPerDay + 1},
		{Name: "n", Prompt: "p", Schedule: "0 9 * * *", MaxRunsPerDay: 1},
	} {
		if err := Validate(a); err == nil {
			t.Errorf("Validate accepted %+v", a)
		}
	}
	if err := Validate(Automation{Name: "n", Prompt: "p", TriggerMode: TriggerModeWebhook, MaxRunsPerDay: 1}); err != nil {
		t.Errorf("Validate refused 1: %v", err)
	}
	if err := Validate(Automation{Name: "n", Prompt: "p", TriggerMode: TriggerModeWebhook, MaxRunsPerDay: MaxAllowedRunsPerDay}); err != nil {
		t.Errorf("Validate refused %d: %v", MaxAllowedRunsPerDay, err)
	}
}

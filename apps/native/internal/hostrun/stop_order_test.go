package hostrun

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/internal/workstream"
	"github.com/kkkk2323/droi/apps/native/pkg/host"
)

// Stopping the Services drains the Workstreams' delivery queue and records
// its failed(host_stopped) status before the Scheduler closes and stops
// accepting delivery updates.
func TestServicesStopDrainsQueuedDeliveriesBeforeClosingScheduler(t *testing.T) {
	dir := t.TempDir()
	wsDir := filepath.Join(dir, "workstreams", "ws-stop")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	rec := workstream.Workstream{
		ID: "ws-stop", Title: "Ops", Workspace: dir, OrchestratorID: "orch-sess", CreatedAt: now,
		Agents: []*workstream.Agent{{SessionID: "agent-sess", Title: "API", CreatedAt: now, Awaiting: true}},
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "workstream.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}

	h := host.New(host.Config{UserData: dir, Home: dir, Executable: "/opt/droi/droi", Env: func(string) string { return "" }})
	svc := StartServices(h)
	sched := svc.Scheduler()
	if sched == nil || svc.Workstreams == nil {
		svc.Stop()
		t.Fatalf("services did not start: sched=%v workstreams=%v", sched, svc.Workstreams)
	}
	a, err := sched.Save(automations.Automation{
		Name: "On-call", Prompt: "Triage.", TriggerMode: automations.TriggerModeSchedule,
		Schedule: "0 0 1 1 *", TargetSessionID: "agent-sess",
	})
	if err != nil {
		svc.Stop()
		t.Fatal(err)
	}
	d, err := sched.DeliverNow(context.Background(), a.ID)
	if err != nil || d.Status != automations.DeliveryQueued {
		svc.Stop()
		t.Fatalf("DeliverNow = (%+v, %v)", d, err)
	}
	store := automations.Store{Dir: filepath.Join(dir, "automations")}
	before, err := store.Deliveries(a.ID)
	if err != nil || len(before) != 1 || before[0].Status != automations.DeliveryQueued {
		svc.Stop()
		t.Fatalf("deliveries before Stop = (%+v, %v)", before, err)
	}

	svc.Stop()

	after, err := store.Deliveries(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 1 || after[0].Status != automations.DeliveryFailed || after[0].Reason != "host_stopped" {
		t.Fatalf("deliveries after Stop = %+v", after)
	}
}

package workstream

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

func TestTasksCRUDValidationAndHandOff(t *testing.T) {
	f := newFixture(t, fakeScenarioOK())
	made := f.create("", "")
	ctx := context.Background()

	// Create TASK-1 via tool.
	res, err := f.call(ToolCreateTask, map[string]any{
		"title":  "Implement auth",
		"notes":  "Add JWT verification",
		"stage":  "backend",
		"fields": map[string]any{"priority": "p0"},
	}, made.OrchestratorID)
	if err != nil {
		t.Fatal(err)
	}
	var created struct {
		Task gateway.WorkstreamTask `json:"task"`
	}
	if err := json.Unmarshal([]byte(res), &created); err != nil {
		t.Fatal(err)
	}
	if created.Task.ID != "TASK-1" || created.Task.Status != TaskTodo || created.Task.Version != 1 {
		t.Fatalf("created task %+v", created.Task)
	}

	// Update with stale expected_version fails with conflict; valid version succeeds.
	if _, err := f.call(ToolUpdateTask, map[string]any{
		"task_id":          "TASK-1",
		"status":           TaskInReview,
		"expected_version": float64(99),
	}, made.OrchestratorID); err == nil || !isConflict(err) {
		t.Fatalf("expected version conflict, got %v", err)
	}

	// Spawn agent with task_id: prepends task block, links session_id, transitions todo -> in_progress.
	if _, err := f.call(ToolSpawnAgent, map[string]any{
		"title":   "Auth",
		"prompt":  "Start auth work.",
		"task_id": "TASK-1",
	}, made.OrchestratorID); err != nil {
		t.Fatal(err)
	}
	ag := f.agent(made.WorkstreamID, f.c.all[made.WorkstreamID].Agents[0].SessionID)
	if !strings.Contains(f.lastSentText(ag.SessionID), "Task TASK-1: Implement auth") {
		t.Fatalf("prompt did not receive task block: %q", f.lastSentText(ag.SessionID))
	}
	tasks, err := f.c.ListTasks(ctx, made.WorkstreamID, nil)
	if err != nil || len(tasks) != 1 || tasks[0].Status != TaskInProgress || tasks[0].Version != 2 {
		t.Fatalf("tasks after spawn hand-off: %+v, %v", tasks, err)
	}
	if len(tasks[0].Links) != 1 || tasks[0].Links[0].Type != "session_id" || tasks[0].Links[0].Value != ag.SessionID {
		t.Fatalf("expected session_id link, got %+v", tasks[0].Links)
	}

	// Agents can read_task and list_tasks, but cannot create/update/delete.
	if _, err := f.call(ToolReadTask, map[string]any{"task_id": "TASK-1"}, ag.SessionID); err != nil {
		t.Fatalf("agent read_task failed: %v", err)
	}
	if _, err := f.call(ToolListTasks, map[string]any{}, ag.SessionID); err != nil {
		t.Fatalf("agent list_tasks failed: %v", err)
	}
	if _, err := f.call(ToolCreateTask, map[string]any{"title": "Nope"}, ag.SessionID); err == nil {
		t.Fatal("expected agent create_task refusal")
	}

	// Create TASK-2, delete TASK-1, create TASK-3 (must NOT reuse TASK-1).
	if _, err := f.call(ToolCreateTask, map[string]any{"title": "Second"}, made.OrchestratorID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.call(ToolDeleteTask, map[string]any{"task_id": "TASK-1"}, made.OrchestratorID); err != nil {
		t.Fatal(err)
	}
	res3, err := f.call(ToolCreateTask, map[string]any{"title": "Third"}, made.OrchestratorID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res3, `"id": "TASK-3"`) {
		t.Fatalf("expected TASK-3 without reusing deleted id, got %s", res3)
	}

	// Verify statusHistory is written on disk even though omitted from gateway output.
	b, err := os.ReadFile(filepath.Join(f.c.SharedFolder(made.WorkstreamID), tasksDirName, "TASK-3", taskFileName))
	if err != nil || !strings.Contains(string(b), `"statusHistory"`) {
		t.Fatalf("disk task file missing statusHistory: %v %s", err, b)
	}
}

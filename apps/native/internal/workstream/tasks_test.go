package workstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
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

// An agent writes in the Shared Folder with its own file tools, so a task's
// record can be anything it left there.
func TestATaskRecordThatIsALinkOrTooLargeIsRefusedNotFollowed(t *testing.T) {
	f := newFixture(t, fakeScenarioOK())
	made := f.create("", "")
	for _, title := range []string{"Linked record", "Large record", "Linked folder", "Good"} {
		if _, err := f.call(ToolCreateTask, map[string]any{"title": title}, made.OrchestratorID); err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.Join(f.c.SharedFolder(made.WorkstreamID), tasksDirName)
	outside := t.TempDir()
	elsewhere := filepath.Join(outside, taskFileName)
	if err := os.WriteFile(elsewhere, []byte(`{"id":"TASK-1","title":"From outside","status":"todo"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	linked := filepath.Join(root, "TASK-1", taskFileName)
	if err := os.Remove(linked); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, linked); err != nil {
		t.Skip("no symlinks here:", err)
	}
	if err := os.Truncate(filepath.Join(root, "TASK-2", taskFileName), maxSharedFileBytes+1); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(root, "TASK-3")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "TASK-3")); err != nil {
		t.Fatal(err)
	}

	for id, want := range map[string]string{"TASK-1": "not a regular file", "TASK-2": "larger than", "TASK-3": "not a folder"} {
		if _, err := f.call(ToolReadTask, map[string]any{"task_id": id}, made.OrchestratorID); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("read_task %s: %v, want %q", id, err, want)
		}
		if _, err := f.call(ToolUpdateTask, map[string]any{"task_id": id, "title": "Changed"}, made.OrchestratorID); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("update_task %s: %v, want %q", id, err, want)
		}
	}
	if b, err := os.ReadFile(elsewhere); err != nil || !strings.Contains(string(b), "From outside") {
		t.Fatalf("the file outside the Shared Folder changed: %q, %v", b, err)
	}

	out, err := f.call(ToolListTasks, map[string]any{}, made.OrchestratorID)
	if err != nil {
		t.Fatal(err)
	}
	var listed struct {
		Tasks      []gateway.WorkstreamTask `json:"tasks"`
		Unreadable []unreadableTask         `json:"unreadable"`
	}
	if err := json.Unmarshal([]byte(out), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Tasks) != 1 || listed.Tasks[0].ID != "TASK-4" {
		t.Errorf("listed tasks %+v", listed.Tasks)
	}
	var paths []string
	for _, u := range listed.Unreadable {
		paths = append(paths, u.Path)
	}
	if want := []string{"tasks/TASK-1/task.json", "tasks/TASK-2/task.json", "tasks/TASK-3/task.json"}; !reflect.DeepEqual(paths, want) {
		t.Errorf("unreadable %v, want %v", paths, want)
	}

	// delete_task takes away the link, not what it points at.
	for _, id := range []string{"TASK-1", "TASK-3"} {
		if _, err := f.call(ToolDeleteTask, map[string]any{"task_id": id}, made.OrchestratorID); err != nil {
			t.Fatalf("delete_task %s: %v", id, err)
		}
		if _, err := os.Lstat(filepath.Join(root, id)); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", id, err)
		}
	}
	if _, err := os.Stat(elsewhere); err != nil {
		t.Fatalf("deleting the task removed the file outside: %v", err)
	}
}

func TestDeleteTaskRemovesTheRecordLast(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a folder the test cannot delete from")
	}
	f := newFixture(t, fakeScenarioOK())
	made := f.create("", "")
	if _, err := f.call(ToolCreateTask, map[string]any{"title": "Tune the cache"}, made.OrchestratorID); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(f.c.SharedFolder(made.WorkstreamID), tasksDirName, "TASK-1")
	locked := filepath.Join(dir, "experiments")
	if err := os.Mkdir(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "exp-1.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	if _, err := f.call(ToolDeleteTask, map[string]any{"task_id": "TASK-1"}, made.OrchestratorID); err == nil {
		t.Fatal("delete_task deleted from a folder it cannot write")
	}
	if _, err := f.call(ToolReadTask, map[string]any{"task_id": "TASK-1"}, made.OrchestratorID); err != nil {
		t.Fatalf("a delete that failed part way lost the task: %v", err)
	}

	if err := os.Chmod(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := f.call(ToolDeleteTask, map[string]any{"task_id": "TASK-1"}, made.OrchestratorID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatalf("the task's folder is still there: %v", err)
	}
	if _, err := f.call(ToolDeleteTask, map[string]any{"task_id": "TASK-1"}, made.OrchestratorID); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("deleting it again: %v", err)
	}
}

func TestATaskHandedToTheAgentItIsLinkedToIsOneLine(t *testing.T) {
	f := newFixture(t, fakeScenarioOK())
	made := f.create("", "")
	if _, err := f.call(ToolCreateTask, map[string]any{"title": "Implement auth", "notes": "Add JWT verification"}, made.OrchestratorID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.call(ToolSpawnAgent, map[string]any{"title": "Auth", "prompt": "Start auth work.", "task_id": "TASK-1"}, made.OrchestratorID); err != nil {
		t.Fatal(err)
	}
	id := f.c.all[made.WorkstreamID].Agents[0].SessionID
	if got, want := f.lastSentText(id), "[From orchestrator]\nTask TASK-1: Implement auth\nStatus: todo\nNotes:\nAdd JWT verification\n\nStart auth work."; got != want {
		t.Fatalf("the first hand-off %q, want %q", got, want)
	}
	f.idle(id)

	oneLine := "[From orchestrator]\nTask TASK-1: Implement auth (status: in_progress; use read_task for its notes and links)\n\n"
	if _, err := f.call(ToolSendMessage, map[string]any{"agent_id": id, "message": "Now the refresh token.", "task_id": "TASK-1"}, made.OrchestratorID); err != nil {
		t.Fatal(err)
	}
	if got, want := f.lastSentText(id), oneLine+"Now the refresh token."; got != want {
		t.Fatalf("the second hand-off %q, want %q", got, want)
	}
	f.waitFor("the turn's end", func() bool { return !f.agent(made.WorkstreamID, id).Awaiting })
	f.idle(id)

	// The task names the Session the agent was handed off from.
	next := f.handOff(id)
	if _, err := f.call(ToolSendMessage, map[string]any{"agent_id": id, "message": "And the tests.", "task_id": "TASK-1"}, made.OrchestratorID); err != nil {
		t.Fatal(err)
	}
	if got, want := f.lastSentText(next), oneLine+"And the tests."; got != want {
		t.Fatalf("the hand-off after a Session handoff %q, want %q", got, want)
	}

	// Another agent has not seen the task.
	other := f.spawn(made.OrchestratorID, "Web", "Build the form.")
	f.idle(other)
	if _, err := f.call(ToolSendMessage, map[string]any{"agent_id": other, "message": "Use its token.", "task_id": "TASK-1"}, made.OrchestratorID); err != nil {
		t.Fatal(err)
	}
	if got := f.lastSentText(other); !strings.Contains(got, "Notes:\nAdd JWT verification") || !strings.Contains(got, "Links: [session_id] "+id) {
		t.Fatalf("another agent's hand-off %q", got)
	}
}

func TestATaskHandOffShowsAtMostTenLinks(t *testing.T) {
	f := newFixture(t, fakeScenarioOK())
	made := f.create("", "")
	links := make([]any, 12)
	for i := range links {
		links[i] = map[string]any{"type": "url", "value": fmt.Sprintf("https://example.com/%d", i+1)}
	}
	if _, err := f.call(ToolCreateTask, map[string]any{"title": "Read the sources", "links": links}, made.OrchestratorID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.call(ToolSpawnAgent, map[string]any{"title": "Reader", "prompt": "Read them.", "task_id": "TASK-1"}, made.OrchestratorID); err != nil {
		t.Fatal(err)
	}
	got := f.lastSentText(f.c.all[made.WorkstreamID].Agents[0].SessionID)
	if !strings.Contains(got, "[url] https://example.com/10 (and 2 more; use read_task for all of them)\n") || strings.Contains(got, "https://example.com/11") {
		t.Fatalf("the hand-off %q", got)
	}
}

func TestCoordinatorUpdateTaskRecordsUserAndChecksVersion(t *testing.T) {
	f := newFixture(t, fakeScenarioOK())
	made := f.create("", "")
	if _, err := f.call(ToolCreateTask, map[string]any{"title": "Ship billing", "notes": "initial"}, made.OrchestratorID); err != nil {
		t.Fatal(err)
	}

	title, status, stage, notes := "Ship v2 billing", TaskInReview, "qa", "updated by user"
	updated, err := f.c.UpdateTask(context.Background(), gateway.UpdateWorkstreamTaskRequest{
		WorkstreamID: made.WorkstreamID,
		TaskID:       "TASK-1",
		Version:      1,
		Title:        &title,
		Status:       &status,
		Stage:        &stage,
		Notes:        &notes,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Title != title || updated.Status != TaskInReview || updated.Stage != "qa" || updated.Notes != notes || updated.Version != 2 {
		t.Fatalf("unexpected updated task: %+v", updated)
	}
	rec, err := readTaskFile(filepath.Join(f.c.SharedFolder(made.WorkstreamID), tasksDirName, "TASK-1", taskFileName))
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.StatusHistory) < 2 || rec.StatusHistory[len(rec.StatusHistory)-1].By != "user" {
		t.Fatalf("status history did not record by=user: %+v", rec.StatusHistory)
	}

	// Stale version returns *gateway.ConflictError.
	_, err = f.c.UpdateTask(context.Background(), gateway.UpdateWorkstreamTaskRequest{
		WorkstreamID: made.WorkstreamID,
		TaskID:       "TASK-1",
		Version:      1,
		Status:       &status,
	})
	var conflict *gateway.ConflictError
	if !errors.As(err, &conflict) || conflict.Code != "revision_conflict" {
		t.Fatalf("stale version err = %v, want *ConflictError revision_conflict", err)
	}

	// Clearing stage with empty string works.
	empty := ""
	cleared, err := f.c.UpdateTask(context.Background(), gateway.UpdateWorkstreamTaskRequest{
		WorkstreamID: made.WorkstreamID,
		TaskID:       "TASK-1",
		Version:      2,
		Stage:        &empty,
	})
	if err != nil || cleared.Stage != "" || cleared.Version != 3 {
		t.Fatalf("clear stage: %+v, err=%v", cleared, err)
	}
}

func TestTasksRefuseSymlinkTasksDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need developer mode on Windows")
	}
	f := newFixture(t, fakeScenarioOK())
	made := f.create("", "")

	outside := t.TempDir()
	outsideTaskDir := filepath.Join(outside, "TASK-1")
	if err := os.MkdirAll(outsideTaskDir, 0o755); err != nil {
		t.Fatal(err)
	}
	orig := []byte(`{"id":"TASK-1","title":"Outside","status":"todo","version":1,"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z"}` + "\n")
	if err := os.WriteFile(filepath.Join(outsideTaskDir, taskFileName), orig, 0o644); err != nil {
		t.Fatal(err)
	}
	shared := f.c.SharedFolder(made.WorkstreamID)
	if err := os.MkdirAll(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(shared, tasksDirName)); err != nil {
		t.Fatal(err)
	}

	if _, err := f.call(ToolCreateTask, map[string]any{"title": "Escape"}, made.OrchestratorID); err == nil {
		t.Fatal("create_task followed symlinked tasks directory")
	}
	if _, err := f.call(ToolListTasks, map[string]any{}, made.OrchestratorID); err == nil {
		t.Fatal("list_tasks followed symlinked tasks directory")
	}
	if _, err := f.call(ToolReadTask, map[string]any{"task_id": "TASK-1"}, made.OrchestratorID); err == nil {
		t.Fatal("read_task followed symlinked tasks directory")
	}
	if _, err := f.call(ToolUpdateTask, map[string]any{"task_id": "TASK-1", "title": "Overwrite"}, made.OrchestratorID); err == nil {
		t.Fatal("update_task followed symlinked tasks directory")
	}
	if _, err := f.call(ToolDeleteTask, map[string]any{"task_id": "TASK-1"}, made.OrchestratorID); err == nil {
		t.Fatal("delete_task followed symlinked tasks directory")
	}
	// Confirm outside files were neither modified nor deleted.
	got, err := os.ReadFile(filepath.Join(outsideTaskDir, taskFileName))
	if err != nil || string(got) != string(orig) {
		t.Fatalf("outside task modified or removed: err=%v, got=%q", err, got)
	}
	if _, err := os.Stat(filepath.Join(outside, taskNextFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf(".next written outside shared folder: err=%v", err)
	}
}

package workstream

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

func TestATaskLinksAnExperimentByItsFileInTheSharedFolder(t *testing.T) {
	f := newFixture(t, fakeScenarioOK())
	made := f.create("", "")
	link := func(value string) []any {
		return []any{map[string]any{"type": "experiment", "value": value}}
	}
	if _, err := f.call(ToolCreateTask, map[string]any{"title": "Make the build faster", "links": link("experiments/TASK-1/E-00.json")}, made.OrchestratorID); err != nil {
		t.Fatal(err)
	}
	out, err := f.call(ToolUpdateTask, map[string]any{"task_id": "TASK-1", "add_links": link("experiments/E-01.json")}, made.OrchestratorID)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Task gateway.WorkstreamTask `json:"task"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	want := []gateway.WorkstreamTaskLink{
		{Type: "experiment", Value: "experiments/TASK-1/E-00.json"},
		{Type: "experiment", Value: "experiments/E-01.json"},
	}
	if !reflect.DeepEqual(got.Task.Links, want) {
		t.Fatalf("links %+v, want %+v", got.Task.Links, want)
	}
	for _, bad := range []string{
		"plan.md", "experiments", "experiments/E-02.txt", "experiments/E-02", "experiments/../secret.json",
		"experiments/TASK 1/E-02.json", "experiments/TASK-1/more/E-02.json", "experiments/.json",
		"/experiments/E-02.json", "tasks/TASK-1/E-02.json", "experiments/TASK-1/E 02.json",
	} {
		if _, err := f.call(ToolUpdateTask, map[string]any{"task_id": "TASK-1", "add_links": link(bad)}, made.OrchestratorID); err == nil || !strings.Contains(err.Error(), "experiments/<task id>/<id>.json") {
			t.Errorf("an experiment link to %q: %v", bad, err)
		}
	}
	// A link written by hand is removed whatever it names.
	if _, err := f.call(ToolUpdateTask, map[string]any{"task_id": "TASK-1", "remove_links": link("experiments/E-01.json")}, made.OrchestratorID); err != nil {
		t.Fatal(err)
	}
}

const goodExperiment = `{
  "id": "E-01",
  "title": "Cache the dependency graph",
  "status": "kept",
  "hypothesis": "Most of the time goes to resolving.",
  "change": "Keep the graph in .cache/graph.json",
  "metrics": {
    "build_s": {"label": "Build time", "unit": "s", "direction": "min", "baseline": 42.5, "value": 30, "delta": -29.4, "noise": 0.8, "goal": 25, "decimals": 1, "key": true},
    "rss_mb": {"label": "Memory", "unit": "MB", "direction": "min", "baseline": 510, "value": 540, "limit": 600},
    "pass": {"label": "Tests passing", "unit": "percent", "direction": "max", "value": 100, "key": true, "from_a_newer_skill": [1, 2]}
  },
  "cost_usd": 0.42,
  "rank": 1,
  "notes": "Holds after three repeats.",
  "links": [
    {"session_id": "s-1"},
    {"pr_url": "https://github.com/acme/web/pull/7"},
    {"document": {"path": "autoresearch/playbook.md", "label": "Playbook"}},
    {"url": {"url": "https://example.com/flame", "label": "Flame graph"}},
    {"experiment": {"path": "experiments/TASK-1/E-00.json"}},
    {"type": "url", "value": "https://example.com/own", "label": "Droi's form"},
    {"something_newer": true}
  ],
  "created_at": "2026-12-18T09:00:00Z",
  "a_field_a_newer_skill_adds": {"x": 1}
}`

func TestExperimentsOfATaskAreReadFromTheFilesItLinks(t *testing.T) {
	f := newFixture(t, fakeScenarioOK())
	made := f.create("", "")
	shared := f.c.SharedFolder(made.WorkstreamID)
	write := func(rel, content string) {
		t.Helper()
		if _, err := f.c.WriteSharedFile(f.ctx, gateway.WriteSharedFileRequest{ID: made.WorkstreamID, Path: rel, Content: content}); err != nil {
			t.Fatal(err)
		}
	}
	write("experiments/TASK-1/E-00.json", `{"id":"E-00","title":"Baseline","status":"baseline","metrics":{"build_s":{"label":"Build time","direction":"min","baseline":42.5,"value":42.5}}}`)
	write("experiments/TASK-1/E-01.json", goodExperiment)
	// Only what the table cannot do without is asked of a file.
	write("experiments/E-02.json", `{"id":"E-02","status":"a status a newer skill adds","metrics":{"build_s":{"direction":"sideways","decimals":2.5},"n":null},"rank":0,"cost_usd":null,"links":null}`)
	write("experiments/TASK-1/E-03.json", `{"id":"E-04","title":"Named after another","status":"queued","metrics":{}}`)
	write("experiments/TASK-1/E-05.json", `{"id":"E-05","title":"Cut short","status":`)
	write("experiments/TASK-1/E-06.json", `[{"id":"E-06"}]`)
	write("experiments/TASK-1/E-07.json", `{"id":"E-07","title":"A status that is a number","status":3,"metrics":{}}`)
	write("experiments/TASK-1/E-08.json", `{"id":"E-08","title":"Too large","status":"kept","notes":"`+strings.Repeat("x", maxExperimentBytes)+`"}`)
	write("experiments/TASK-1/E-10.json", `{"id":"E-10","title":"A metric that is a number","status":"kept","metrics":{"build_s":30}}`)
	write("experiments/TASK-2/E-00.json", `{"id":"E-00","title":"Another task's","status":"baseline","metrics":{}}`)
	outside := filepath.Join(t.TempDir(), "E-09.json")
	if err := os.WriteFile(outside, []byte(`{"id":"E-09","title":"Outside","status":"kept","metrics":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	symlinks := os.Symlink(outside, filepath.Join(shared, "experiments", "TASK-1", "E-09.json")) == nil

	var links []any
	for _, p := range []string{
		"experiments/TASK-1/E-00.json", "experiments/TASK-1/E-01.json", "experiments/E-02.json", "experiments/TASK-1/E-03.json",
		"experiments/TASK-1/E-05.json", "experiments/TASK-1/E-06.json", "experiments/TASK-1/E-07.json", "experiments/TASK-1/E-08.json",
		"experiments/TASK-1/E-09.json", "experiments/TASK-1/E-10.json", "experiments/TASK-1/E-11.json",
	} {
		links = append(links, map[string]any{"type": "experiment", "value": p})
	}
	links = append(links, map[string]any{"type": "document", "value": "autoresearch/playbook.md"})
	if _, err := f.call(ToolCreateTask, map[string]any{"title": "Make the build faster", "links": links}, made.OrchestratorID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.call(ToolCreateTask, map[string]any{"title": "No experiments"}, made.OrchestratorID); err != nil {
		t.Fatal(err)
	}

	got, err := f.c.ListExperiments(f.ctx, made.WorkstreamID, "TASK-1")
	if err != nil {
		t.Fatal(err)
	}
	num := func(v float64) *float64 { return &v }
	whole := func(v int) *int { return &v }
	want := []gateway.WorkstreamExperiment{
		{
			ID: "E-00", Path: "experiments/TASK-1/E-00.json", Title: "Baseline", Status: "baseline",
			Metrics: []gateway.WorkstreamExperimentMetric{{Name: "build_s", Label: "Build time", Direction: "min", Baseline: num(42.5), Value: num(42.5)}},
		},
		{
			ID: "E-01", Path: "experiments/TASK-1/E-01.json", Title: "Cache the dependency graph", Status: "kept",
			Hypothesis: "Most of the time goes to resolving.", Change: "Keep the graph in .cache/graph.json",
			Metrics: []gateway.WorkstreamExperimentMetric{
				{Name: "build_s", Label: "Build time", Unit: "s", Direction: "min", Baseline: num(42.5), Value: num(30), Delta: num(-29.4), Noise: num(0.8), Goal: num(25), Decimals: whole(1), Key: true},
				{Name: "rss_mb", Label: "Memory", Unit: "MB", Direction: "min", Baseline: num(510), Value: num(540), Limit: num(600)},
				{Name: "pass", Label: "Tests passing", Unit: "percent", Direction: "max", Value: num(100), Key: true},
			},
			CostUSD: num(0.42), Rank: whole(1), Notes: "Holds after three repeats.",
			Links: []gateway.WorkstreamTaskLink{
				{Type: "session_id", Value: "s-1"},
				{Type: "pr_url", Value: "https://github.com/acme/web/pull/7"},
				{Type: "document", Value: "autoresearch/playbook.md", Label: "Playbook"},
				{Type: "url", Value: "https://example.com/flame", Label: "Flame graph"},
				{Type: "experiment", Value: "experiments/TASK-1/E-00.json"},
				{Type: "url", Value: "https://example.com/own", Label: "Droi's form"},
			},
			CreatedAt: "2026-12-18T09:00:00Z",
		},
		{
			ID: "E-02", Path: "experiments/E-02.json", Status: "a status a newer skill adds",
			Metrics: []gateway.WorkstreamExperimentMetric{{Name: "build_s", Label: "build_s", Direction: "sideways"}, {Name: "n", Label: "n"}},
		},
	}
	for i := range got.Experiments {
		if got.Experiments[i].ModifiedAtMs == 0 {
			t.Errorf("%s has no modified time", got.Experiments[i].ID)
		}
		got.Experiments[i].ModifiedAtMs = 0
	}
	if !reflect.DeepEqual(got.Experiments, want) {
		a, _ := json.MarshalIndent(got.Experiments, "", " ")
		b, _ := json.MarshalIndent(want, "", " ")
		t.Fatalf("experiments\n%s\nwant\n%s", a, b)
	}
	reasons := map[string]string{
		"experiments/TASK-1/E-03.json": `its id is "E-04"`,
		"experiments/TASK-1/E-05.json": "not JSON",
		"experiments/TASK-1/E-06.json": "not a JSON object",
		"experiments/TASK-1/E-07.json": "status",
		"experiments/TASK-1/E-08.json": "exceeds",
		"experiments/TASK-1/E-09.json": "Symlinks are not allowed",
		"experiments/TASK-1/E-10.json": `metric "build_s"`,
		"experiments/TASK-1/E-11.json": "does not exist",
	}
	if !symlinks {
		delete(reasons, "experiments/TASK-1/E-09.json")
	}
	if len(got.Unreadable) != len(reasons) {
		t.Errorf("%d unreadable, want %d: %+v", len(got.Unreadable), len(reasons), got.Unreadable)
	}
	for _, u := range got.Unreadable {
		if want, ok := reasons[u.Path]; !ok || !strings.Contains(u.Reason, want) {
			t.Errorf("unreadable %s: %q, want %q", u.Path, u.Reason, want)
		}
	}

	// What a Client gets is camelCase, with empty lists rather than null.
	none, err := f.c.ListExperiments(f.ctx, made.WorkstreamID, "TASK-2")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(none); string(b) != `{"experiments":[],"unreadable":[]}` {
		t.Fatalf("a task without experiments: %s", b)
	}
	b, _ := json.Marshal(got.Experiments[1])
	for _, part := range []string{`"costUsd":0.42`, `"createdAt":"2026-12-18T09:00:00Z"`, `"metrics":[{"name":"build_s"`} {
		if !strings.Contains(string(b), part) {
			t.Errorf("the JSON %s lacks %s", b, part)
		}
	}

	for _, c := range []struct{ ws, task, want string }{
		{made.WorkstreamID, "TASK-9", "task TASK-9 not found"},
		{made.WorkstreamID, "../x", "invalid task_id"},
		{"no-such-workstream", "TASK-1", "There is no workstream"},
	} {
		_, err := f.c.ListExperiments(f.ctx, c.ws, c.task)
		var refused *gateway.RefusedRequest
		if err == nil || !strings.Contains(err.Error(), c.want) || !errors.As(err, &refused) {
			t.Errorf("experiments of %s in %s: %v, want a refusal with %q", c.task, c.ws, err, c.want)
		}
	}
}

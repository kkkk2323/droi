package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeWorkstreams is the Host's side, recording what it was asked.
type fakeWorkstreams struct {
	mu      sync.Mutex
	calls   []any
	fail    error
	changed func()
	// slow archives until the request's time is up.
	slow bool
}

func (f *fakeWorkstreams) record(call any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
	return f.fail
}

func (f *fakeWorkstreams) List(context.Context) ([]Workstream, error) {
	if err := f.record("list"); err != nil {
		return nil, err
	}
	return []Workstream{{
		ID: "payments-1a2b3c", Title: "Payments", Workspace: "/w/pay", SharedFolder: "/data/workstreams/payments-1a2b3c/shared",
		OrchestratorID: "lead", AgentModel: "glm-5.3-flash", CreatedAt: "2026-11-05T10:00:00Z",
		Agents: []WorkstreamAgent{{SessionID: "a1", Title: "API", WorktreePath: "/wt/a1", Branch: "main-wt", BaseBranch: "main", CreatedAt: "2026-11-05T10:01:00Z", Awaiting: true,
			LastReport: &WorkstreamReport{Kind: "done", Text: "Moved /pay", At: "2026-11-05T10:05:00Z"}}},
	}, {ID: "empty", Title: "Empty"}}, nil
}

func (f *fakeWorkstreams) Create(_ context.Context, w NewWorkstream) (WorkstreamCreated, error) {
	if err := f.record(w); err != nil {
		return WorkstreamCreated{}, err
	}
	return WorkstreamCreated{WorkstreamID: "payments-1a2b3c", OrchestratorID: "lead"}, nil
}

func (f *fakeWorkstreams) SetAgentSettings(_ context.Context, s WorkstreamSettings) error {
	return f.record(s)
}

func (f *fakeWorkstreams) Edit(_ context.Context, e WorkstreamEdit) error {
	return f.record(e)
}

func (f *fakeWorkstreams) Archive(ctx context.Context, id string) ([]string, error) {
	if err := f.record("archive " + id); err != nil {
		return nil, err
	}
	if f.slow {
		<-ctx.Done()
		return nil, fmt.Errorf("archiving agent %q: %w", "API", ctx.Err())
	}
	return []string{"/wt/a1"}, nil
}

func (f *fakeWorkstreams) InterruptAgent(_ context.Context, wsID, agentID string) error {
	return f.record("interrupt " + wsID + "/" + agentID)
}

func (f *fakeWorkstreams) RenameAgent(_ context.Context, wsID, agentID, title string) error {
	return f.record("rename " + wsID + "/" + agentID + ":" + title)
}

func (f *fakeWorkstreams) ArchiveAgent(_ context.Context, wsID, agentID string, force bool) (WorkstreamAgentArchived, error) {
	if err := f.record(fmt.Sprintf("archiveAgent %s/%s:%v", wsID, agentID, force)); err != nil {
		return WorkstreamAgentArchived{}, err
	}
	return WorkstreamAgentArchived{Removed: true}, nil
}

func (f *fakeWorkstreams) CreateListener(_ context.Context, in NewWorkstreamListener) (WorkstreamAgent, error) {
	if err := f.record(in); err != nil {
		return WorkstreamAgent{}, err
	}
	return WorkstreamAgent{
		SessionID: "listener-1", Title: in.Title, Model: in.Model, ReasoningEffort: in.ReasoningEffort,
		CreatedAt: "2026-11-05T10:06:00Z", Unattended: true,
	}, nil
}

func (f *fakeWorkstreams) ListTasks(_ context.Context, wsID string, statuses []string) ([]WorkstreamTask, error) {
	if err := f.record(fmt.Sprintf("tasks %s:%v", wsID, statuses)); err != nil {
		return nil, err
	}
	return []WorkstreamTask{{ID: "TASK-1", Title: "Ship", Status: "todo", Version: 1}}, nil
}

func (f *fakeWorkstreams) UpdateTask(_ context.Context, req UpdateWorkstreamTaskRequest) (WorkstreamTask, error) {
	if err := f.record(fmt.Sprintf("task-update %s:%s@%d", req.WorkstreamID, req.TaskID, req.Version)); err != nil {
		return WorkstreamTask{}, err
	}
	if req.Version == 99 {
		return WorkstreamTask{}, &ConflictError{Code: "revision_conflict", Reason: "stale version"}
	}
	title := "Ship"
	if req.Title != nil {
		title = *req.Title
	}
	status := "todo"
	if req.Status != nil {
		status = *req.Status
	}
	return WorkstreamTask{ID: req.TaskID, Title: title, Status: status, Version: req.Version + 1}, nil
}

func (f *fakeWorkstreams) ListExperiments(_ context.Context, wsID, taskID string) (WorkstreamExperiments, error) {
	if err := f.record("experiments " + wsID + ":" + taskID); err != nil {
		return WorkstreamExperiments{}, err
	}
	cost := 0.42
	return WorkstreamExperiments{Experiments: []WorkstreamExperiment{{ID: "E-01", Path: "experiments/TASK-1/E-01.json", Title: "Cache the graph", Status: "kept", CostUSD: &cost}}}, nil
}

func (f *fakeWorkstreams) ListLedgers(_ context.Context, wsID string) (WorkstreamLedgers, error) {
	if err := f.record("ledgers " + wsID); err != nil {
		return WorkstreamLedgers{}, err
	}
	est := 0.5
	return WorkstreamLedgers{
		Ledgers: []WorkstreamLedger{{ID: "pay", Path: "ledgers/pay.json", Title: "Payments", Promised: true, ProgressEstimate: &est}},
	}, nil
}

func (f *fakeWorkstreams) ListSharedFiles(_ context.Context, wsID, prefix string) ([]SharedFileEntry, error) {
	if err := f.record("files " + wsID + ":" + prefix); err != nil {
		return nil, err
	}
	return []SharedFileEntry{{Path: "plan.md", Size: 10}}, nil
}

func (f *fakeWorkstreams) ReadSharedFile(_ context.Context, wsID, relPath string) (SharedFileContent, error) {
	if err := f.record("read " + wsID + ":" + relPath); err != nil {
		return SharedFileContent{}, err
	}
	return SharedFileContent{Path: relPath, Content: "# Plan\n", Encoding: "utf8", Fingerprint: "abc"}, nil
}

func (f *fakeWorkstreams) WriteSharedFile(_ context.Context, req WriteSharedFileRequest) (SharedFileMeta, error) {
	if err := f.record(req); err != nil {
		return SharedFileMeta{}, err
	}
	return SharedFileMeta{Path: req.Path, ByteLength: int64(len(req.Content)), Fingerprint: "def"}, nil
}

func (f *fakeWorkstreams) DeleteSharedEntry(_ context.Context, wsID, relPath string) error {
	return f.record("delete " + wsID + ":" + relPath)
}

func (f *fakeWorkstreams) OnChange(fn func()) func() {
	f.mu.Lock()
	f.changed = fn
	f.mu.Unlock()
	return func() {
		f.mu.Lock()
		f.changed = nil
		f.mu.Unlock()
	}
}

func workstreamsGateway(t *testing.T) (*Gateway, *Client, *fakeWorkstreams) {
	ws := &fakeWorkstreams{}
	g, c := startClientGateway(t, func(o *Options) { o.Workstreams = ws })
	return g, c, ws
}

func workstreamURL(gatewayURL, token, endpoint string, q url.Values) string {
	if q == nil {
		q = url.Values{}
	}
	q.Set(TokenQuery, token)
	return gatewayURL + endpoint + "?" + q.Encode()
}

func do(t *testing.T, method, u, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, u, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestAClientListsStartsChangesAndArchivesWorkstreams(t *testing.T) {
	_, c, ws := workstreamsGateway(t)
	ctx := t.Context()
	list, err := c.Workstreams(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Agents[0].LastReport.Kind != "done" || list[0].SharedFolder == "" || list[1].Agents == nil {
		t.Fatalf("%+v", list)
	}
	in := NewWorkstream{Title: "Payments", Workspace: "/w/pay", Goal: "Move to gRPC.", Model: "claude-opus-4-1", ReasoningEffort: "high", AgentModel: "glm-5.3-flash"}
	made, err := c.CreateWorkstream(ctx, in)
	if err != nil || made != (WorkstreamCreated{WorkstreamID: "payments-1a2b3c", OrchestratorID: "lead"}) {
		t.Fatal(made, err)
	}
	set := WorkstreamSettings{ID: "payments-1a2b3c", AgentModel: "gpt-6", AgentReasoningEffort: "low"}
	if err := c.SetWorkstreamAgentSettings(ctx, set); err != nil {
		t.Fatal(err)
	}
	kept, err := c.ArchiveWorkstream(ctx, "payments-1a2b3c")
	if err != nil || !reflect.DeepEqual(kept, []string{"/wt/a1"}) {
		t.Fatal(kept, err)
	}
	if want := []any{"list", in, set, "archive payments-1a2b3c"}; !reflect.DeepEqual(ws.calls, want) {
		t.Fatalf("calls %#v", ws.calls)
	}
}

func TestAClientCreatesAWorkstreamListener(t *testing.T) {
	g, c, ws := workstreamsGateway(t)
	in := NewWorkstreamListener{
		WorkstreamID: "payments-1a2b3c", Title: "Alert watcher",
		Prompt: "Only report failing checks.", Model: "glm-5.3-flash", ReasoningEffort: "low",
	}
	got, err := c.CreateWorkstreamListener(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if got.SessionID != "listener-1" || got.Title != in.Title || !got.Unattended ||
		got.Model != in.Model || got.ReasoningEffort != in.ReasoningEffort {
		t.Fatalf("listener = %+v", got)
	}
	if want := []any{in}; !reflect.DeepEqual(ws.calls, want) {
		t.Fatalf("calls %#v", ws.calls)
	}
	if status, _ := do(t, "POST", workstreamURL(g.URL(), testToken, WorkstreamListenerCreatePath, nil), `{"title":"x"}`); status != 400 {
		t.Errorf("without a workstream: %d", status)
	}
	if status, _ := do(t, "GET", workstreamURL(g.URL(), testToken, WorkstreamListenerCreatePath, nil), ""); status != 405 {
		t.Errorf("GET: %d", status)
	}
	_, plain := startClientGateway(t, func(o *Options) { o.Workstreams = plainWorkstreams{&fakeWorkstreams{}} })
	if _, err := plain.CreateWorkstreamListener(t.Context(), in); !errors.Is(err, ErrNotFound) {
		t.Errorf("old host: %v", err)
	}
}

func TestTheGatewayRejectsInvalidWorkstreamModelSettings(t *testing.T) {
	g, _, ws := workstreamsGateway(t)
	tooLong := strings.Repeat("m", 121)
	cases := []struct {
		name, path, body string
	}{
		{"create long model", WorkstreamCreatePath, `{"title":"x","workspace":"/w","model":"` + tooLong + `"}`},
		{"create control model", WorkstreamCreatePath, `{"title":"x","workspace":"/w","model":"gpt-5\nnext"}`},
		{"create invalid agent effort", WorkstreamCreatePath, `{"title":"x","workspace":"/w","agentReasoningEffort":"extreme"}`},
		{"settings long agent model", WorkstreamSettingsPath, `{"id":"w1","agentModel":"` + tooLong + `"}`},
		{"settings control agent effort", WorkstreamSettingsPath, `{"id":"w1","agentReasoningEffort":"high\n"}`},
		{"settings invalid agent effort", WorkstreamSettingsPath, `{"id":"w1","agentReasoningEffort":"extreme"}`},
		{"listener long model", WorkstreamListenerCreatePath, `{"workstreamId":"w1","title":"Watcher","model":"` + tooLong + `"}`},
		{"listener control model", WorkstreamListenerCreatePath, `{"workstreamId":"w1","title":"Watcher","model":"gpt-5\nnext"}`},
		{"listener invalid effort", WorkstreamListenerCreatePath, `{"workstreamId":"w1","title":"Watcher","reasoningEffort":"extreme"}`},
		{"listener long effort", WorkstreamListenerCreatePath, `{"workstreamId":"w1","title":"Watcher","reasoningEffort":"` + strings.Repeat("e", 5000) + `"}`},
	}
	for _, tc := range cases {
		if status, body := do(t, "POST", workstreamURL(g.URL(), testToken, tc.path, nil), tc.body); status != 400 {
			t.Errorf("%s: status %d body %s", tc.name, status, body)
		}
	}
	if len(ws.calls) != 0 {
		t.Fatalf("invalid requests reached the host: %#v", ws.calls)
	}
	if status, body := do(t, "POST", workstreamURL(g.URL(), testToken, WorkstreamListenerCreatePath, nil),
		`{"workstreamId":"w1","title":"Watcher","model":"`+strings.Repeat("m", 120)+`","reasoningEffort":"xhigh"}`); status != 201 {
		t.Fatalf("valid boundary listener: status %d body %s", status, body)
	}
}

func TestAClientEditsAWorkstreamsNameAndSymbol(t *testing.T) {
	g, c, ws := workstreamsGateway(t)
	title, symbol := "Payments v2", "rocket"
	edit := WorkstreamEdit{ID: "payments-1a2b3c", Title: &title, Symbol: &symbol}
	if err := c.EditWorkstream(t.Context(), edit); err != nil {
		t.Fatal(err)
	}
	if want := []any{edit}; !reflect.DeepEqual(ws.calls, want) {
		t.Fatalf("calls %#v", ws.calls)
	}
	// A field left out stays nil, which the Host leaves alone, and "" is kept.
	empty := ""
	ws.calls = nil
	status, _ := do(t, "POST", workstreamURL(g.URL(), testToken, WorkstreamEditPath, nil), `{"id":"w","symbol":""}`)
	if want := []any{WorkstreamEdit{ID: "w", Symbol: &empty}}; status != 204 || !reflect.DeepEqual(ws.calls, want) {
		t.Fatalf("%d, calls %#v", status, ws.calls)
	}
	if status, _ := do(t, "POST", workstreamURL(g.URL(), testToken, WorkstreamEditPath, nil), `{"title":"x"}`); status != 400 {
		t.Errorf("without an id: %d", status)
	}
	if status, _ := do(t, "GET", workstreamURL(g.URL(), testToken, WorkstreamEditPath, nil), ""); status != 405 {
		t.Errorf("GET: %d", status)
	}
	if status, _ := do(t, "POST", workstreamURL(g.URL(), "nope", WorkstreamEditPath, nil), `{"id":"w"}`); status != 401 {
		t.Errorf("without the token: %d", status)
	}
}

// plainWorkstreams is an implementation from before Workstreams could be
// edited: only the interface's methods.
type plainWorkstreams struct{ Workstreams }

func TestAHostWhoseWorkstreamsCannotBeEditedAnswersNotFound(t *testing.T) {
	_, c := startClientGateway(t, func(o *Options) { o.Workstreams = plainWorkstreams{&fakeWorkstreams{}} })
	title := "x"
	if err := c.EditWorkstream(t.Context(), WorkstreamEdit{ID: "w", Title: &title}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

// An older Client reads a Host's list: what is new is left out when empty.
func TestTheNewWorkstreamFieldsAreLeftOutWhenEmpty(t *testing.T) {
	b, _ := json.Marshal(Workstream{ID: "w", Agents: []WorkstreamAgent{{SessionID: "a"}}})
	for _, field := range []string{"symbol", "orchestratorToolMode", "orchestratorScriptCapable", "starting", "toolMode", "toolModeModel", "scriptCapable", "lastActivityAt"} {
		if strings.Contains(string(b), field) {
			t.Errorf("%s is in %s", field, b)
		}
	}
	yes := true
	b, _ = json.Marshal(WorkstreamAgent{ToolMode: "direct_only", ScriptCapable: &yes, LastActivityAt: "t"})
	if !strings.Contains(string(b), `"toolMode":"direct_only"`) || !strings.Contains(string(b), `"scriptCapable":true`) {
		t.Errorf("%s", b)
	}
	if ValidWorkstreamSymbol("Flag") || ValidWorkstreamSymbol("a_b") || ValidWorkstreamSymbol(strings.Repeat("a", 33)) || !ValidWorkstreamSymbol("") || !ValidWorkstreamSymbol("git-branch-2") {
		t.Error("ValidWorkstreamSymbol")
	}
}

func TestWorkstreamRequestsNeedATokenTheRightMethodAndAWholeRequest(t *testing.T) {
	g, _, ws := workstreamsGateway(t)
	if status, _ := do(t, "GET", workstreamURL(g.URL(), "nope", WorkstreamsPath, nil), ""); status != 401 {
		t.Fatal(status)
	}
	if status, _ := do(t, "POST", workstreamURL(g.URL(), testToken, WorkstreamsPath, nil), ""); status != 405 {
		t.Fatal(status)
	}
	if status, _ := do(t, "GET", workstreamURL(g.URL(), testToken, WorkstreamCreatePath, nil), ""); status != 405 {
		t.Fatal(status)
	}
	if status, body := do(t, "POST", workstreamURL(g.URL(), testToken, WorkstreamCreatePath, nil), "not json"); status != 400 || body != `{"error":"The request is not JSON"}` {
		t.Fatal(status, body)
	}
	if status, _ := do(t, "POST", workstreamURL(g.URL(), testToken, WorkstreamSettingsPath, nil), `{"agentModel":"x"}`); status != 400 {
		t.Fatal(status)
	}
	if status, _ := do(t, "POST", workstreamURL(g.URL(), localToken, WorkstreamArchivePath, nil), ""); status != 400 {
		t.Fatal(status)
	}
	big := `{"title":"T","workspace":"/w","goal":"` + strings.Repeat("x", maxWorkstreamBody) + `"}`
	if status, body := do(t, "POST", workstreamURL(g.URL(), testToken, WorkstreamCreatePath, nil), big); status != 413 || body != `{"error":"The request is too large"}` {
		t.Fatal(status, body)
	}
	if len(ws.calls) != 0 {
		t.Fatal(ws.calls)
	}
	status, body := do(t, "POST", workstreamURL(g.URL(), testToken, WorkstreamCreatePath, nil), `{"title":"T","workspace":"/w","goal":"G"}`)
	if status != 201 || body != `{"workstreamId":"payments-1a2b3c","orchestratorId":"lead"}` {
		t.Fatal(status, body)
	}
	status, body = do(t, "POST", workstreamURL(g.URL(), testToken, WorkstreamArchivePath, url.Values{WorkstreamIDQuery: {"w"}}), "")
	if status != 200 || body != `{"keptWorktrees":["/wt/a1"]}` {
		t.Fatal(status, body)
	}
}

func TestARefusedWorkstreamRequestAnswers400WithTheReasonAnyOtherFailure500(t *testing.T) {
	_, c, ws := workstreamsGateway(t)
	ws.fail = &RefusedRequest{Reason: "Enter the goal."}
	_, err := c.CreateWorkstream(t.Context(), NewWorkstream{Title: "T"})
	var status *StatusError
	if !errors.As(err, &status) || status.Status != 400 || status.Message != "Enter the goal." {
		t.Fatalf("%#v", err)
	}
	ws.fail = errors.New("the Daemon is not running")
	_, err = c.ArchiveWorkstream(t.Context(), "w")
	if !errors.As(err, &status) || status.Status != 500 || status.Message != "the Daemon is not running" {
		t.Fatalf("%#v", err)
	}
}

func TestAGatewayWithoutWorkstreamsIs404(t *testing.T) {
	_, c := startClientGateway(t, nil)
	if _, err := c.Workstreams(t.Context()); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := c.CreateWorkstream(t.Context(), NewWorkstream{}); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestAnArchiveCutShortByTheHostsBoundAnswers504AndTheClientSaysSo(t *testing.T) {
	defer func(d time.Duration) { workstreamTimeout = d }(workstreamTimeout)
	workstreamTimeout = 200 * time.Millisecond
	g, c, ws := workstreamsGateway(t)
	ws.slow = true
	status, body := do(t, "POST", workstreamURL(g.URL(), testToken, WorkstreamArchivePath, url.Values{WorkstreamIDQuery: {"w"}}), "")
	if status != 504 || body != `{"error":"Archiving took too long, and some agents are not archived yet. Archive the workstream again to finish."}` {
		t.Fatal(status, body)
	}
	if _, err := c.ArchiveWorkstream(t.Context(), "w"); !errors.Is(err, ErrWorkstreamArchiveUnfinished) || err.Error() != "Archiving took too long, and some agents are not archived yet. Archive the workstream again to finish." {
		t.Fatalf("%#v", err)
	}
}

func TestAWorkstreamRequestIsAnsweredWithinTheRelaysWait(t *testing.T) {
	// The Relay answers 504 to a request its Host has not answered in 120 s
	// (pkg/relay's headTimeout); the Client waits for the Host's bound
	// and a request's own time.
	if relayWait := 120 * time.Second; workstreamTimeout > 100*time.Second || workstreamTimeout+requestTimeout >= relayWait {
		t.Fatalf("the Host takes up to %v", workstreamTimeout)
	}
}

func TestWorkstreamAgentTasksFilesAndEventsEndpoints(t *testing.T) {
	g, c, ws := workstreamsGateway(t)
	ctx := t.Context()

	if err := c.InterruptWorkstreamAgent(ctx, "w1", "a1"); err != nil {
		t.Fatal(err)
	}
	if err := c.RenameWorkstreamAgent(ctx, "w1", "a1", "Backend"); err != nil {
		t.Fatal(err)
	}
	if res, err := c.ArchiveWorkstreamAgent(ctx, "w1", "a1", true); err != nil || !res.Removed {
		t.Fatalf("archive agent: %+v, %v", res, err)
	}
	tasks, err := c.WorkstreamTasks(ctx, "w1", "todo", "in_progress")
	if err != nil || len(tasks) != 1 || tasks[0].ID != "TASK-1" {
		t.Fatalf("tasks: %+v, %v", tasks, err)
	}
	found, err := c.WorkstreamExperiments(ctx, "w1", "TASK-1")
	if err != nil || len(found.Experiments) != 1 || found.Experiments[0].ID != "E-01" || *found.Experiments[0].CostUSD != 0.42 {
		t.Fatalf("experiments: %+v, %v", found, err)
	}
	// Empty lists are lists, never null, for a Client that maps over them.
	experimentsURL := func(q url.Values) string { return workstreamURL(g.URL(), testToken, WorkstreamExperimentsPath, q) }
	if status, body := do(t, "GET", experimentsURL(url.Values{WorkstreamIDQuery: {"w1"}, WorkstreamTaskQuery: {"TASK-1"}}), ""); status != 200 ||
		body != `{"experiments":[{"id":"E-01","path":"experiments/TASK-1/E-01.json","title":"Cache the graph","status":"kept","metrics":[],"costUsd":0.42}],"unreadable":[]}` {
		t.Fatal(status, body)
	}
	if status, body := do(t, "GET", experimentsURL(url.Values{WorkstreamIDQuery: {"w1"}}), ""); status != 400 || body != `{"error":"Workstream ID and task are required"}` {
		t.Fatal(status, body)
	}
	if status, _ := do(t, "POST", experimentsURL(url.Values{WorkstreamIDQuery: {"w1"}, WorkstreamTaskQuery: {"TASK-1"}}), ""); status != 405 {
		t.Fatal(status)
	}
	ws.fail = &RefusedRequest{Reason: "task TASK-9 not found"}
	if status, body := do(t, "GET", experimentsURL(url.Values{WorkstreamIDQuery: {"w1"}, WorkstreamTaskQuery: {"TASK-9"}}), ""); status != 400 || body != `{"error":"task TASK-9 not found"}` {
		t.Fatal(status, body)
	}
	ws.fail = nil
	files, err := c.WorkstreamFiles(ctx, "w1", "notes")
	if err != nil || len(files) != 1 || files[0].Path != "plan.md" {
		t.Fatalf("files: %+v, %v", files, err)
	}
	content, err := c.ReadWorkstreamFile(ctx, "w1", "plan.md")
	if err != nil || content.Content != "# Plan\n" {
		t.Fatalf("read file: %+v, %v", content, err)
	}
	meta, err := c.WriteWorkstreamFile(ctx, WriteSharedFileRequest{ID: "w1", Path: "plan.md", Content: "# v2"})
	if err != nil || meta.Fingerprint != "def" {
		t.Fatalf("write file: %+v, %v", meta, err)
	}
	if err := c.DeleteWorkstreamFile(ctx, "w1", "plan.md"); err != nil {
		t.Fatal(err)
	}

	// Conflict (409) and Elsewhere (503) status mappings.
	ws.fail = &ConflictError{Code: "agent_busy", Reason: "busy"}
	var status *StatusError
	if _, err := c.ArchiveWorkstreamAgent(ctx, "w1", "a1", false); !errors.As(err, &status) || status.Status != 409 {
		t.Fatalf("expected 409 on conflict, got %v", err)
	}
	ws.fail = ErrWorkstreamsElsewhere
	if _, err := c.Workstreams(ctx); !errors.Is(err, ErrWorkstreamsElsewhere) {
		t.Fatalf("expected ErrWorkstreamsElsewhere, got %v", err)
	}
	ws.fail = nil

	// WebSocket /workstreams/events push.
	watchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	gotChanged := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		done <- c.WatchWorkstreams(watchCtx, func() {
			select {
			case gotChanged <- struct{}{}:
			default:
			}
		})
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		ws.mu.Lock()
		fn := ws.changed
		ws.mu.Unlock()
		if fn != nil {
			fn()
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case <-gotChanged:
	case err := <-done:
		t.Fatalf("WatchWorkstreams ended early: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for WS changed event")
	}
	cancel()

	// Older host without optional interfaces answers 404 (ErrNotFound).
	_, plainClient := startClientGateway(t, func(o *Options) { o.Workstreams = plainWorkstreams{&fakeWorkstreams{}} })
	if err := plainClient.InterruptWorkstreamAgent(ctx, "w1", "a1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("plain interrupt: %v", err)
	}
	if _, err := plainClient.WorkstreamTasks(ctx, "w1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("plain tasks: %v", err)
	}
	if _, err := plainClient.UpdateWorkstreamTask(ctx, UpdateWorkstreamTaskRequest{WorkstreamID: "w1", TaskID: "TASK-1", Version: 1}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("plain task update: %v", err)
	}
	doneStatus := "done"
	updatedTask, err := c.UpdateWorkstreamTask(ctx, UpdateWorkstreamTaskRequest{WorkstreamID: "w1", TaskID: "TASK-1", Version: 1, Status: &doneStatus})
	if err != nil || updatedTask.Status != "done" || updatedTask.Version != 2 {
		t.Fatalf("task update: %+v, err=%v", updatedTask, err)
	}
	var revStatus *StatusError
	if _, err := c.UpdateWorkstreamTask(ctx, UpdateWorkstreamTaskRequest{WorkstreamID: "w1", TaskID: "TASK-1", Version: 99, Status: &doneStatus}); !errors.As(err, &revStatus) || revStatus.Status != http.StatusConflict {
		t.Fatalf("stale task update: %v", err)
	}
	if _, err := plainClient.WorkstreamExperiments(ctx, "w1", "TASK-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("plain experiments: %v", err)
	}
	if _, err := plainClient.WorkstreamLedgers(ctx, "w1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("plain ledgers: %v", err)
	}
	ledgersOut, err := c.WorkstreamLedgers(ctx, "w1")
	if err != nil || len(ledgersOut.Ledgers) != 1 || ledgersOut.Ledgers[0].ID != "pay" {
		t.Fatalf("ledgers: %+v, err=%v", ledgersOut, err)
	}
	if _, err := plainClient.WorkstreamFiles(ctx, "w1", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("plain files: %v", err)
	}
	if err := plainClient.WatchWorkstreams(ctx, func() {}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("plain watch: %v", err)
	}
}

func TestGatewayCORSPreflight(t *testing.T) {
	g, _ := startClientGateway(t, func(o *Options) { o.Workstreams = &fakeWorkstreams{} })
	req, err := http.NewRequest(http.MethodOptions, g.URL()+WorkstreamCreatePath, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", "http://localhost:8081")
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Headers", "Content-Type")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("preflight status = %d, want 204", res.StatusCode)
	}
	if got := res.Header.Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("Allow-Origin = %q, want *", got)
	}
	if got := res.Header.Get("Access-Control-Allow-Methods"); !strings.Contains(got, "POST") || !strings.Contains(got, "DELETE") {
		t.Fatalf("Allow-Methods = %q, want POST & DELETE", got)
	}
	if got := res.Header.Get("Access-Control-Allow-Headers"); !strings.Contains(got, "Content-Type") {
		t.Fatalf("Allow-Headers = %q, want Content-Type", got)
	}
}

package workstream

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

func TestCreateListenerOpensIdleReadOnlyListenerWithPinnedModel(t *testing.T) {
	t.Parallel()
	f := newFixture(t, fakedaemon.Scenario{Turn: reply("ok")})
	made := f.create("model-a", "high")
	f.quietAgents(made.OrchestratorID)
	beforeInit := len(f.requests("daemon.initialize_session"))
	beforeMessages := len(f.requests("daemon.add_user_message"))
	a, err := f.c.CreateListener(f.ctx, gateway.NewWorkstreamListener{
		WorkstreamID: made.WorkstreamID, Title: "Alert watcher", Prompt: "Only report failing checks.",
		Model: "glm-5.3-flash", ReasoningEffort: "low",
	})
	if err != nil {
		t.Fatal(err)
	}
	if a.SessionID == "" || !a.Unattended || a.Awaiting || a.WorktreePath != "" || a.Branch != "" ||
		a.Title != "Alert watcher" {
		t.Fatalf("listener = %+v", a)
	}
	inits := f.requests("daemon.initialize_session")
	if len(inits) != beforeInit+1 {
		t.Fatalf("%d initialize_session, want %d", len(inits), beforeInit+1)
	}
	var ip initParams
	if err := json.Unmarshal(inits[len(inits)-1], &ip); err != nil {
		t.Fatal(err)
	}
	if ip.Worktree || ip.WorktreeNewBranch != "" || ip.Cwd != f.repo || ip.ModelID != "glm-5.3-flash" ||
		ip.ReasoningEffort != "low" {
		t.Fatalf("listener initialize_session %+v", ip)
	}
	if !reflect.DeepEqual(ip.DisabledToolIDs, listenerHidden()) {
		t.Fatalf("listener disabled tools %v, want %v", ip.DisabledToolIDs, listenerHidden())
	}
	if len(ip.Tags) != 1 || ip.Tags[0].Name != "droi.workstream" || ip.Tags[0].Metadata["role"] != "agent" ||
		ip.Tags[0].Metadata["unattended"] != "true" || ip.Tags[0].Metadata["workstreamId"] != made.WorkstreamID ||
		ip.Tags[0].Metadata["orchestratorId"] != made.OrchestratorID {
		t.Fatalf("listener tags %+v", ip.Tags)
	}
	for _, want := range []string{"# You are a read-only listener Agent", "Only report failing checks."} {
		if !strings.Contains(ip.SystemPrompt.Append, want) {
			t.Errorf("listener system prompt lacks %q:\n%s", want, ip.SystemPrompt.Append)
		}
	}
	if got := f.messages(a.SessionID); len(got) != 0 {
		t.Fatalf("listener started with messages %q", got)
	}
	if got := len(f.requests("daemon.add_user_message")); got != beforeMessages {
		t.Fatalf("created listener sent a message: %d add_user_message, want %d", got, beforeMessages)
	}
	rec := f.agent(made.WorkstreamID, a.SessionID)
	if !rec.Unattended || !rec.ModelPinned || rec.Awaiting || rec.WorktreePath != "" || rec.Branch != "" ||
		rec.BaseBranch != "" {
		t.Fatalf("listener record = %+v", rec)
	}
	list, err := f.c.List(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, w := range list {
		for _, ag := range w.Agents {
			if ag.SessionID == a.SessionID {
				found = true
				if !ag.Unattended || ag.WorktreePath != "" || ag.Branch != "" {
					t.Fatalf("listed listener = %+v", ag)
				}
			}
		}
	}
	if !found {
		t.Fatalf("listener not listed: %+v", list)
	}

	for _, bad := range []gateway.NewWorkstreamListener{
		{WorkstreamID: made.WorkstreamID, Title: " "},
		{WorkstreamID: made.WorkstreamID, Title: strings.Repeat("x", maxAgentTitle+1)},
		{WorkstreamID: made.WorkstreamID, Title: "Watcher", Prompt: strings.Repeat("p", maxListenerPrompt+1)},
		{WorkstreamID: made.WorkstreamID, Title: "Watcher", Model: strings.Repeat("m", 121)},
		{WorkstreamID: made.WorkstreamID, Title: "Watcher", Model: "gpt-5\nnext"},
		{WorkstreamID: made.WorkstreamID, Title: "Watcher", ReasoningEffort: "extreme"},
		{WorkstreamID: made.WorkstreamID, Title: "Watcher", ReasoningEffort: "high\n"},
		{WorkstreamID: made.WorkstreamID, Title: "Watcher", ReasoningEffort: strings.Repeat("e", 5000)},
		{WorkstreamID: "missing", Title: "Watcher"},
	} {
		if _, err := f.c.CreateListener(f.ctx, bad); err == nil {
			t.Errorf("CreateListener(%+v) accepted", bad)
		}
	}
}

func TestWorkstreamModelSettingsValidation(t *testing.T) {
	t.Parallel()
	f := newFixture(t, fakedaemon.Scenario{Turn: reply("ok")})
	made := f.create("model-a", "high")
	f.quietAgents(made.OrchestratorID)
	bad := []struct{ model, effort string }{
		{strings.Repeat("m", 121), ""},
		{"gpt-5\nnext", ""},
		{"gpt-5", "extreme"},
		{"gpt-5", "high\n"},
		{"gpt-5", strings.Repeat("e", 5000)},
	}
	beforeInits := len(f.requests("daemon.initialize_session"))
	for _, c := range bad {
		if _, err := f.c.Create(f.ctx, gateway.NewWorkstream{
			Title: "Bad model", Workspace: f.repo, Model: c.model, ReasoningEffort: c.effort,
		}); err == nil {
			t.Errorf("Create orchestrator model %q effort %q accepted", c.model, c.effort)
		}
		if _, err := f.c.Create(f.ctx, gateway.NewWorkstream{
			Title: "Bad agent model", Workspace: f.repo, AgentModel: c.model, AgentReasoningEffort: c.effort,
		}); err == nil {
			t.Errorf("Create agent model %q effort %q accepted", c.model, c.effort)
		}
		if _, err := f.c.CreateListener(f.ctx, gateway.NewWorkstreamListener{
			WorkstreamID: made.WorkstreamID, Title: "Watcher", Model: c.model, ReasoningEffort: c.effort,
		}); err == nil {
			t.Errorf("CreateListener model %q effort %q accepted", c.model, c.effort)
		}
		if err := f.c.SetAgentSettings(f.ctx, gateway.WorkstreamSettings{
			ID: made.WorkstreamID, AgentModel: c.model, AgentReasoningEffort: c.effort,
		}); err == nil {
			t.Errorf("SetAgentSettings model %q effort %q accepted", c.model, c.effort)
		}
	}
	if got := len(f.requests("daemon.initialize_session")); got != beforeInits {
		t.Fatalf("%d initialize_session after invalid settings, want %d", got, beforeInits)
	}
	list, err := f.c.List(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].AgentModel != "model-a" || list[0].AgentReasoningEffort != "high" {
		t.Fatalf("invalid settings changed the workstream: %+v", list)
	}
	if _, err := f.c.CreateListener(f.ctx, gateway.NewWorkstreamListener{
		WorkstreamID: made.WorkstreamID, Title: "Watcher", Model: strings.Repeat("m", 120), ReasoningEffort: "xhigh",
	}); err != nil {
		t.Fatalf("valid boundary model and effort refused: %v", err)
	}
}

func TestListenerPinnedModelSurvivesWorkstreamAgentSettings(t *testing.T) {
	t.Parallel()
	f := newFixture(t, fakedaemon.Scenario{Turn: reply("ok")})
	made := f.create("model-a", "high")
	f.quietAgents(made.OrchestratorID)
	pinned, err := f.c.CreateListener(f.ctx, gateway.NewWorkstreamListener{
		WorkstreamID: made.WorkstreamID, Title: "Cheap listener", Model: "glm-5.3-flash", ReasoningEffort: "low",
	})
	if err != nil {
		t.Fatal(err)
	}
	unpinned, err := f.c.CreateListener(f.ctx, gateway.NewWorkstreamListener{
		WorkstreamID: made.WorkstreamID, Title: "Follow listener",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !f.agent(made.WorkstreamID, pinned.SessionID).ModelPinned || f.agent(made.WorkstreamID, unpinned.SessionID).ModelPinned {
		t.Fatalf("pinned flags: pinned=%+v unpinned=%+v", f.agent(made.WorkstreamID, pinned.SessionID), f.agent(made.WorkstreamID, unpinned.SessionID))
	}
	// The Fake Daemon opens every Session on auto; simulate the settings a
	// real Daemon returns for the requested models.
	settleModel := func(id, model, effort string) {
		t.Helper()
		if err := f.r.UpdateSettings(f.ctx, protocol.UpdateSessionSettingsParams{
			SessionID: id, ModelID: model, ReasoningEffort: protocol.ReasoningEffort(effort),
		}); err != nil {
			t.Fatal(err)
		}
		f.waitFor("session model "+model, func() bool {
			s := f.r.Session(id)
			return s != nil && s.Settings().ModelID == model && string(s.Settings().ReasoningEffort) == effort
		})
		f.c.mu.Lock()
		w := f.c.all[made.WorkstreamID]
		ag := agentIn(w, id)
		ag.Model, ag.ReasoningEffort = model, effort
		f.c.save(w)
		f.c.mu.Unlock()
	}
	settleModel(pinned.SessionID, "glm-5.3-flash", "low")
	settleModel(unpinned.SessionID, "model-a", "high")
	before := len(f.requests("daemon.update_session_settings"))
	if err := f.c.SetAgentSettings(f.ctx, gateway.WorkstreamSettings{
		ID: made.WorkstreamID, AgentModel: "model-b", AgentReasoningEffort: "high",
	}); err != nil {
		t.Fatal(err)
	}
	f.waitFor("unpinned listener takes the workstream model", func() bool {
		s := f.r.Session(unpinned.SessionID)
		return s != nil && s.Settings().ModelID == "model-b" && string(s.Settings().ReasoningEffort) == "high"
	})
	ps := f.r.Session(pinned.SessionID)
	if ps == nil || ps.Settings().ModelID != "glm-5.3-flash" || string(ps.Settings().ReasoningEffort) != "low" {
		t.Fatalf("pinned listener settings changed: %+v", ps)
	}
	rec := f.agent(made.WorkstreamID, pinned.SessionID)
	if !rec.ModelPinned || rec.Model != "glm-5.3-flash" || rec.ReasoningEffort != "low" ||
		rec.PendingModel != "" || rec.PendingReasoningEffort != "" {
		t.Fatalf("pinned listener record = %+v", rec)
	}
	for _, u := range f.updates(before) {
		if u.SessionID == pinned.SessionID && u.ModelID == "model-b" {
			t.Fatalf("pinned listener was moved to the workstream model: %+v", u)
		}
	}
}

package workstream

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
)

func (f *fixture) barrier(id string) {
	f.t.Helper()
	_, a := f.c.agentOf(id)
	if a == nil {
		f.t.Fatalf("no agent %s", id)
	}
	if err := f.c.inOrder(f.ctx, a, func(context.Context) error { return nil }); err != nil {
		f.t.Fatalf("barrier %s: %v", id, err)
	}
}

func (f *fixture) spawnUnattended(orch, title, prompt string) string {
	f.t.Helper()
	before := len(f.requests("daemon.initialize_session"))
	if _, err := f.call(ToolSpawnAgent, map[string]any{"title": title, "prompt": prompt, "unattended": true}, orch); err != nil {
		f.t.Fatalf("spawn unattended: %v", err)
	}
	all := f.requests("daemon.initialize_session")
	if len(all) != before+1 {
		f.t.Fatalf("%d initialize_session, want %d", len(all), before+1)
	}
	var ip initParams
	if err := json.Unmarshal(all[len(all)-1], &ip); err != nil {
		f.t.Fatal(err)
	}
	return ip.SessionID
}

func (f *fixture) spawnListenerIdle(orch, title, prompt string) string {
	f.t.Helper()
	id := f.spawnUnattended(orch, title, prompt)
	f.waitFor("listener's first message", func() bool { return len(f.messages(id)) >= 1 })
	f.waitFor("listener idle", func() bool {
		s := f.r.Session(id)
		return s != nil && !working(s)
	})
	f.barrier(id)
	return id
}

func TestSpawnUnattendedCreatesReadOnlyListenerWithoutWorktree(t *testing.T) {
	t.Parallel()
	f := newFixture(t, fakedaemon.Scenario{Turn: reply("ok")})
	made := f.create("", "")
	f.quietAgents(made.OrchestratorID)
	before := len(f.requests("daemon.initialize_session"))
	text, err := f.call(ToolSpawnAgent, map[string]any{
		"title": "Alert watcher", "prompt": "Watch alert events and report new ones.", "unattended": true,
	}, made.OrchestratorID)
	if err != nil {
		t.Fatal(err)
	}
	all := f.requests("daemon.initialize_session")
	if len(all) != before+1 {
		t.Fatalf("initialize_session %d, want %d", len(all), before+1)
	}
	var ip initParams
	if err := json.Unmarshal(all[len(all)-1], &ip); err != nil {
		t.Fatal(err)
	}
	id := ip.SessionID
	if ip.Worktree || ip.WorktreeNewBranch != "" || ip.Cwd != f.repo {
		t.Fatalf("listener initialize_session %+v", ip)
	}
	if !reflect.DeepEqual(ip.DisabledToolIDs, listenerHidden()) {
		t.Fatalf("listener disabled tools %v, want %v", ip.DisabledToolIDs, listenerHidden())
	}
	if len(ip.Tags) != 1 || ip.Tags[0].Name != "droi.workstream" {
		t.Fatalf("listener tags %+v", ip.Tags)
	}
	md := ip.Tags[0].Metadata
	if md["role"] != "agent" || md["unattended"] != "true" || md["workstreamId"] != made.WorkstreamID || md["orchestratorId"] != made.OrchestratorID {
		t.Fatalf("listener tag metadata %+v", md)
	}
	for _, want := range []string{"# You are a read-only listener Agent", "Do not change code or files", "do not push", "do not create or update tasks", "do not ask the user questions", "call report once", "end your turn without calling report", "You work directly in"} {
		if !strings.Contains(ip.SystemPrompt.Append, want) {
			t.Errorf("listener prompt lacks %q:\n%s", want, ip.SystemPrompt.Append)
		}
	}
	for _, unwanted := range []string{"Always call report when an assignment is done", "write_shared_file writes a file", "Use AskUser", "put long material in the shared folder", "Loop tool", "## Repeatable work"} {
		if strings.Contains(ip.SystemPrompt.Append, unwanted) {
			t.Errorf("listener prompt keeps ordinary agent instruction %q:\n%s", unwanted, ip.SystemPrompt.Append)
		}
	}
	a := f.agent(made.WorkstreamID, id)
	if !a.Unattended || a.Awaiting || a.WorktreePath != "" || a.Branch != "" || a.BaseBranch != "" {
		t.Fatalf("listener record %+v", a)
	}
	if !strings.Contains(text, "Started agent") || !strings.Contains(text, "workspace "+f.repo) {
		t.Fatalf("spawn answer %q", text)
	}

	listed, err := f.call(ToolListAgents, map[string]any{}, made.OrchestratorID)
	if err != nil {
		t.Fatal(err)
	}
	var agents []listedAgent
	if err := json.Unmarshal([]byte(listed), &agents); err != nil {
		t.Fatalf("listed agents %q: %v", listed, err)
	}
	if len(agents) != 1 || agents[0].AgentID != id || !agents[0].Unattended {
		t.Fatalf("listed agents %+v", agents)
	}

	// A normal agent keeps its worktree and reports unattended false.
	normal := f.spawn(made.OrchestratorID, "API", "Move /pay.")
	if a := f.agent(made.WorkstreamID, normal); a.Unattended || !a.Awaiting || a.WorktreePath == "" {
		t.Fatalf("normal agent %+v", a)
	}
	listed, err = f.call(ToolListAgents, map[string]any{}, made.OrchestratorID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(listed, "\"unattended\": false") || !strings.Contains(listed, "\"unattended\": true") {
		t.Fatalf("listed agents lack unattended fields: %s", listed)
	}

	// Old records without the field load as ordinary agents.
	var old Agent
	if err := json.Unmarshal([]byte(`{"sessionId":"old","title":"Old","awaiting":false}`), &old); err != nil || old.Unattended {
		t.Fatalf("old record %+v err %v", old, err)
	}
}

func TestUnattendedListenerNeedsNoReportAndLoadsListenerToolsAfterRestart(t *testing.T) {
	t.Parallel()
	f := newFixture(t, fakedaemon.Scenario{Turn: reply("ok")})
	made := f.create("", "")
	f.quietAgents(made.OrchestratorID)
	id := f.spawnUnattended(made.OrchestratorID, "Alert watcher", "Watch alerts.")
	if err := f.d.Notify(id, map[string]any{"type": "droid_working_state_changed", "newState": "idle"}); err != nil {
		t.Fatal(err)
	}
	f.barrier(id)
	for _, m := range f.messages(made.OrchestratorID) {
		if strings.Contains(m, "Alert watcher") {
			t.Fatalf("unattended turn end sent a no-report notice: %q", m)
		}
	}
	f.idle(id)

	// A message from the orchestrator does not re-arm Awaiting or produce a
	// no-report notice for the listener.
	if _, err := f.call(ToolSendMessage, map[string]any{"agent_id": id, "message": "Review the queue."}, made.OrchestratorID); err != nil {
		t.Fatal(err)
	}
	f.waitFor("listener working on message", func() bool { return working(f.r.Session(id)) })
	if err := f.d.Notify(id, turnCompleted("completed")); err != nil {
		t.Fatal(err)
	}
	if err := f.d.Notify(id, map[string]any{"type": "droid_working_state_changed", "newState": "idle"}); err != nil {
		t.Fatal(err)
	}
	f.idle(id)
	f.barrier(id)
	if a := f.agent(made.WorkstreamID, id); a.Awaiting {
		t.Fatalf("message set Awaiting on listener: %+v", a)
	}
	for _, m := range f.messages(made.OrchestratorID) {
		if strings.Contains(m, "Alert watcher") {
			t.Fatalf("listener message turn sent a no-report notice: %q", m)
		}
	}

	// After a restart, the first delivery loads the listener's read-only tools.
	f.start()
	var log statusLog
	wake := "[Event \"Watcher\" (watch)]\n<droi-event-data>\npayload\n</droi-event-data>"
	if status, reason := f.c.DeliverEvent(f.ctx, EventDelivery{DeliveryID: "d-listener", Target: id, Mode: "wake", WakeText: wake, OnStatus: log.on}); status != "dispatched" || reason != "" {
		t.Fatalf("listener delivery = (%q, %q)", status, reason)
	}
	if got := f.loadedHiding(id); !reflect.DeepEqual(got, listenerHidden()) {
		t.Fatalf("listener reloaded hiding %v, want %v", got, listenerHidden())
	}
}

func TestUnattendedListenerFailuresPauseItsAutomationsAndIgnoreCancelledTurns(t *testing.T) {
	t.Parallel()
	f := newFixture(t, fakedaemon.Scenario{Turn: reply("ok")})
	made := f.create("", "")
	f.quietAgents(made.OrchestratorID)
	id := f.spawnUnattended(made.OrchestratorID, "Alert watcher", "Watch alerts.")

	var mu sync.Mutex
	var calls [][]string
	var reasons []string
	f.mu.Lock()
	f.pauseByTargets = func(targets []string, reason string) []string {
		mu.Lock()
		calls = append(calls, slices.Clone(targets))
		reasons = append(reasons, reason)
		mu.Unlock()
		return []string{"On-call watcher"}
	}
	f.mu.Unlock()

	finishTurn := func(reason, errMsg string) {
		t.Helper()
		if err := f.d.Notify(id, map[string]any{"type": "droid_working_state_changed", "newState": "streaming_assistant_message"}); err != nil {
			t.Fatal(err)
		}
		f.waitFor("listener working", func() bool { return working(f.r.Session(id)) })
		if errMsg != "" {
			if err := f.d.Notify(id, map[string]any{"type": "error", "message": errMsg, "errorType": "Error", "timestamp": "2026-11-05T00:00:00.000Z"}); err != nil {
				t.Fatal(err)
			}
		}
		if err := f.d.Notify(id, turnCompleted(reason)); err != nil {
			t.Fatal(err)
		}
		if err := f.d.Notify(id, map[string]any{"type": "droid_working_state_changed", "newState": "idle"}); err != nil {
			t.Fatal(err)
		}
		f.idle(id)
		f.barrier(id)
	}

	failureCount := func() int {
		_, a := f.c.agentOf(id)
		f.c.mu.Lock()
		defer f.c.mu.Unlock()
		return f.c.unattendedFailures[a]
	}

	// Cancelled turns (RunInterrupted) never count.
	for range 7 {
		finishTurn("cancelled", "")
	}
	mu.Lock()
	n := len(calls)
	mu.Unlock()
	if n != 0 {
		t.Fatalf("cancelled turns paused automations: %v", calls)
	}
	// Failed turns count only RunFailed; five in a row pause and notify.
	for i := range 4 {
		finishTurn("model_rate_limited", "429")
		f.waitFor("listener failure counted", func() bool { return failureCount() == i+1 })
		mu.Lock()
		n := len(calls)
		mu.Unlock()
		if n != 0 {
			t.Fatalf("paused after %d failures", i+1)
		}
	}
	finishTurn("model_provider_unavailable", "503")
	f.waitFor("listener pause call", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(calls) == 1
	})
	mu.Lock()
	if !slices.Contains(calls[0], id) || reasons[0] != "Paused because its listener Agent failed repeatedly." {
		mu.Unlock()
		t.Fatalf("pause calls %v reasons %v", calls, reasons)
	}
	mu.Unlock()
	f.waitFor("listener pause notice", func() bool {
		for _, m := range f.messages(made.OrchestratorID) {
			if strings.Contains(m, "It failed 5 turns in a row") && strings.Contains(m, "Paused: On-call watcher.") {
				return true
			}
		}
		return false
	})

	// A successful turn clears the streak, so four failures after it do not pause.
	if err := f.d.Notify(id, map[string]any{"type": "droid_working_state_changed", "newState": "streaming_assistant_message"}); err != nil {
		t.Fatal(err)
	}
	f.waitFor("listener working again", func() bool { return working(f.r.Session(id)) })
	if err := f.d.Notify(id, turnCompleted("completed")); err != nil {
		t.Fatal(err)
	}
	if err := f.d.Notify(id, map[string]any{"type": "droid_working_state_changed", "newState": "idle"}); err != nil {
		t.Fatal(err)
	}
	f.idle(id)
	f.barrier(id)
	f.waitFor("successful listener turn resets failures", func() bool { return failureCount() == 0 })
	for i := range 4 {
		finishTurn("model_rate_limited", "429")
		f.waitFor("listener failure counted after success", func() bool { return failureCount() == i+1 })
	}
	mu.Lock()
	if len(calls) != 1 {
		mu.Unlock()
		t.Fatalf("a completed turn did not reset the failure streak: %v", calls)
	}
	mu.Unlock()

	// With no Automation to pause, the failure notice must not claim that
	// Droi paused any.
	f.mu.Lock()
	f.pauseByTargets = func(targets []string, reason string) []string {
		mu.Lock()
		calls = append(calls, slices.Clone(targets))
		mu.Unlock()
		return nil
	}
	f.mu.Unlock()
	finishTurn("model_provider_unavailable", "503")
	f.waitFor("listener failure with nothing paused", func() bool {
		for _, m := range f.messages(made.OrchestratorID) {
			if strings.Contains(m, "It failed 5 turns in a row") && strings.Contains(m, "Nothing was paused.") {
				return true
			}
		}
		return false
	})
	for _, m := range f.messages(made.OrchestratorID) {
		if strings.Contains(m, "Nothing was paused.") && strings.Contains(m, "Droi paused its automations") {
			t.Fatalf("notice claimed a pause when nothing was paused: %q", m)
		}
	}
}

func TestArchivingAgentAndWorkstreamPausesAutomationsByAllSessionIDs(t *testing.T) {
	t.Parallel()
	f := newFixture(t, fakedaemon.Scenario{Turn: reply("ok")})
	made := f.create("", "")
	id := f.spawnListenerIdle(made.OrchestratorID, "Alert watcher", "Watch alerts.")

	var mu sync.Mutex
	var targets [][]string
	f.mu.Lock()
	f.pauseByTargets = func(ids []string, reason string) []string {
		mu.Lock()
		targets = append(targets, slices.Clone(ids))
		mu.Unlock()
		return nil
	}
	f.mu.Unlock()

	if _, err := f.c.ArchiveAgent(f.ctx, made.WorkstreamID, id, true); err != nil {
		t.Fatalf("ArchiveAgent: %v", err)
	}
	mu.Lock()
	if len(targets) != 1 || !slices.Contains(targets[0], id) {
		mu.Unlock()
		t.Fatalf("archive agent paused targets %v", targets)
	}
	mu.Unlock()

	if _, err := f.c.Archive(f.ctx, made.WorkstreamID); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(targets) < 2 {
		t.Fatalf("workstream archive did not pause targets: %v", targets)
	}
	last := targets[len(targets)-1]
	if !slices.Contains(last, made.OrchestratorID) || !slices.Contains(last, id) {
		t.Fatalf("workstream archive targets %v, want orchestrator and listener", last)
	}
}

func TestListenerBusyQueueMergesWakeEventsKeepingEventBoundaries(t *testing.T) {
	t.Parallel()
	f := newFixture(t, fakedaemon.Scenario{Turn: reply("ok")})
	made := f.create("", "")
	id := f.spawnListenerIdle(made.OrchestratorID, "Alert watcher", "Watch alerts.")

	f.setAwaiting(made.WorkstreamID, id, true)
	type rec struct {
		mu   sync.Mutex
		seen map[string]int
	}
	r := &rec{seen: map[string]int{}}
	onStatus := func(deliveryID string) func(status, reason, sessionID string) {
		return func(status, reason, sessionID string) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.seen[deliveryID+"="+status]++
		}
	}
	var wakeTexts []string
	for i := range 3 {
		wake := "[Event \"Watcher\" (watch-" + string(rune('a'+i)) + ")]\n" +
			"<droi-event-data>\n## Webhook Event\n- summary: event-" + string(rune('a'+i)) + "\n</droi-event-data>"
		wakeTexts = append(wakeTexts, wake)
		status, reason := f.c.DeliverEvent(f.ctx, EventDelivery{DeliveryID: "dl-" + string(rune('a'+i)), Target: id, Mode: "wake", WakeText: wake, OnStatus: onStatus("dl-" + string(rune('a'+i)))})
		if status != "queued" || reason != "" {
			t.Fatalf("delivery %d = (%q, %q)", i, status, reason)
		}
	}
	before := len(f.messages(id))
	f.setAwaiting(made.WorkstreamID, id, false)
	f.c.signalFlush(id)
	f.waitFor("merged listener turn", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.seen["dl-a=dispatched"] == 1 && r.seen["dl-b=dispatched"] == 1 && r.seen["dl-c=dispatched"] == 1
	})
	f.barrier(id)
	msgs := f.messages(id)[before:]
	if len(msgs) != 1 {
		t.Fatalf("listener got %d messages, want one merged turn: %q", len(msgs), msgs)
	}
	msg := msgs[0]
	if strings.Count(msg, "<droi-event-data>") != 3 || strings.Count(msg, "</droi-event-data>") != 3 {
		t.Fatalf("merged message lost event boundaries: %q", msg)
	}
	for _, want := range wakeTexts {
		if !strings.Contains(msg, want) {
			t.Fatalf("merged message lacks %q: %q", want, msg)
		}
	}
	pos := -1
	for _, want := range []string{"event-a", "event-b", "event-c"} {
		i := strings.Index(msg, want)
		if i <= pos {
			t.Fatalf("merged order wrong around %q: %q", want, msg)
		}
		pos = i
	}
	r.mu.Lock()
	if len(r.seen) != 6 {
		t.Fatalf("statuses %v", r.seen)
	}
	for _, id := range []string{"dl-a", "dl-b", "dl-c"} {
		if r.seen[id+"=queued"] != 1 || r.seen[id+"=dispatched"] != 1 {
			t.Fatalf("delivery %s statuses %v", id, r.seen)
		}
	}
	r.mu.Unlock()
}

func TestVisibleAgentBusyQueueDoesNotMergeWakes(t *testing.T) {
	t.Parallel()
	f := newFixture(t, fakedaemon.Scenario{Turn: reply("ok")})
	made := f.create("", "")
	agent := f.spawn(made.OrchestratorID, "API", "Move /pay.")
	f.waitFor("the agent's turn to end", func() bool { return !f.agent(made.WorkstreamID, agent).Awaiting })
	f.idle(agent)
	f.setAwaiting(made.WorkstreamID, agent, true)

	var log statusLog
	for i := range 2 {
		text := "<droi-event-data>\nvisible-" + string(rune('a'+i)) + "\n</droi-event-data>"
		if status, reason := f.c.DeliverEvent(f.ctx, EventDelivery{DeliveryID: "dv-" + string(rune('a'+i)), Target: agent, Mode: "wake", WakeText: text, OnStatus: log.on}); status != "queued" || reason != "" {
			t.Fatalf("delivery %d = (%q, %q)", i, status, reason)
		}
	}
	before := len(f.messages(agent))
	f.setAwaiting(made.WorkstreamID, agent, false)
	f.c.signalFlush(agent)
	log.wait(t, "dispatched:")
	f.waitFor("first visible wake", func() bool {
		msgs := f.messages(agent)[before:]
		return len(msgs) >= 1 && strings.Contains(msgs[0], "visible-a")
	})
	if msgs := f.messages(agent)[before:]; strings.Contains(msgs[0], "visible-b") {
		t.Fatalf("a visible Agent's wakes were merged: %q", msgs[0])
	}
	// A visible agent's turn end flushes the next event on its own.
	if err := f.d.Notify(agent, map[string]any{"type": "droid_working_state_changed", "newState": "idle"}); err != nil {
		t.Fatal(err)
	}
	f.setAwaiting(made.WorkstreamID, agent, false)
	f.c.signalFlush(agent)
	f.waitFor("second visible wake", func() bool {
		msgs := f.messages(agent)[before:]
		return len(msgs) >= 2 && strings.Contains(msgs[1], "visible-b")
	})
	if msgs := f.messages(agent)[before:]; strings.Contains(msgs[1], "visible-a") {
		t.Fatalf("a visible Agent's wakes were merged: %q", msgs[1])
	}
}

func TestListenerConcurrentDeliveriesEachDispatchExactlyOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t, fakedaemon.Scenario{Turn: reply("ok")})
	made := f.create("", "")
	id := f.spawnListenerIdle(made.OrchestratorID, "Alert watcher", "Watch alerts.")
	f.setAwaiting(made.WorkstreamID, id, true)

	const n = 12
	var mu sync.Mutex
	counts := map[string]int{}
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			did := "conc-" + string(rune('a'+i))
			wake := "<droi-event-data>\nconc-" + string(rune('a'+i)) + "\n</droi-event-data>"
			status, reason := f.c.DeliverEvent(f.ctx, EventDelivery{DeliveryID: did, Target: id, Mode: "wake", WakeText: wake, OnStatus: func(status, reason, sessionID string) {
				mu.Lock()
				counts[did+"="+status]++
				mu.Unlock()
			}})
			if status != "queued" || reason != "" {
				t.Errorf("delivery %d = (%q, %q)", i, status, reason)
			}
		}(i)
	}
	wg.Wait()
	f.setAwaiting(made.WorkstreamID, id, false)
	f.c.signalFlush(id)
	f.waitFor("all concurrent listener events dispatched", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for i := range n {
			if counts["conc-"+string(rune('a'+i))+"=dispatched"] != 1 {
				return false
			}
		}
		return true
	})
	f.c.mu.Lock()
	left := len(f.c.deliveryQueues)
	var detail []string
	for k, q := range f.c.deliveryQueues {
		detail = append(detail, fmt.Sprintf("%+v items=%d inflight=%d", k, len(q.items), len(q.inFlight)))
	}
	f.c.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d delivery queues left after concurrent flush: %v", left, detail)
	}
	mu.Lock()
	for i := range n {
		id := "conc-" + string(rune('a'+i))
		if counts[id+"=queued"] != 1 || counts[id+"=dispatched"] != 1 {
			t.Fatalf("delivery %s statuses %v", id, counts)
		}
	}
	mu.Unlock()
}

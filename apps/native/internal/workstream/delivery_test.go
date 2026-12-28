package workstream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/internal/automationwork"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

type statusLog struct {
	mu   sync.Mutex
	got  []string
	cond *sync.Cond
}

func (l *statusLog) initLocked() {
	if l.cond == nil {
		l.cond = sync.NewCond(&l.mu)
	}
}

func (l *statusLog) on(status, reason, sessionID string) {
	l.mu.Lock()
	l.initLocked()
	l.got = append(l.got, status+":"+reason)
	l.cond.Broadcast()
	l.mu.Unlock()
}

// wait blocks until the status recorded is, or fails at the deadline.
func (l *statusLog) wait(t *testing.T, want string) {
	t.Helper()
	l.mu.Lock()
	l.initLocked()
	expired := false
	timer := time.AfterFunc(5*time.Second, func() {
		l.mu.Lock()
		expired = true
		l.cond.Broadcast()
		l.mu.Unlock()
	})
	defer timer.Stop()
	for !slices.Contains(l.got, want) && !expired {
		l.cond.Wait()
	}
	found := slices.Contains(l.got, want)
	got := slices.Clone(l.got)
	l.mu.Unlock()
	if !found {
		t.Fatalf("no status %q; got %v", want, got)
	}
}

func (l *statusLog) has(want string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Contains(l.got, want)
}

func (l *statusLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.got)
}

func (f *fixture) setAwaiting(wsID, agentID string, v bool) {
	f.t.Helper()
	f.c.mu.Lock()
	w := f.c.all[wsID]
	a := agentIn(w, agentID)
	if a == nil {
		for _, ag := range w.Agents {
			if slices.Contains(ag.PreviousSessionIDs, agentID) {
				a = ag
				break
			}
		}
	}
	a.Awaiting = v
	f.c.save(w)
	f.c.mu.Unlock()
}

func TestResolveSessionCurrentPreviousAndArchived(t *testing.T) {
	t.Parallel()
	f := newFixture(t, fakedaemon.Scenario{Turn: reply("ok")})
	made := f.create("", "")
	agent := f.spawn(made.OrchestratorID, "API", "Move /pay.")
	f.waitFor("the agent's turn to end", func() bool { return !f.agent(made.WorkstreamID, agent).Awaiting })
	f.idle(agent)

	if cur, state := f.c.ResolveSession(made.OrchestratorID); cur != made.OrchestratorID || state != TargetOK {
		t.Fatalf("orchestrator resolves to (%q, %q)", cur, state)
	}
	if cur, state := f.c.ResolveSession(agent); cur != agent || state != TargetOK {
		t.Fatalf("agent resolves to (%q, %q)", cur, state)
	}
	if cur, state := f.c.ResolveSession("no-such-session"); cur != "" || state != TargetNotFound {
		t.Fatalf("unknown resolves to (%q, %q)", cur, state)
	}

	// A handed-off id follows the chain to the current session.
	next := f.handOff(made.OrchestratorID)
	f.waitFor("the handoff to resolve", func() bool {
		cur, state := f.c.ResolveSession(made.OrchestratorID)
		return cur == next && state == TargetOK
	})
	if cur, state := f.c.ResolveSession(next); cur != next || state != TargetOK {
		t.Fatalf("current orchestrator resolves to (%q, %q)", cur, state)
	}

	// An archived agent is refused with target_archived.
	if _, err := f.c.ArchiveAgent(f.ctx, made.WorkstreamID, agent, true); err != nil {
		t.Fatalf("ArchiveAgent: %v", err)
	}
	if cur, state := f.c.ResolveSession(agent); cur != agent || state != TargetArchived {
		t.Fatalf("archived agent resolves to (%q, %q)", cur, state)
	}

	// An archived Workstream is refused with workstream_archived.
	if _, err := f.c.Archive(f.ctx, made.WorkstreamID); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	if _, state := f.c.ResolveSession(next); state != TargetWorkstreamArchived {
		t.Fatalf("archived workstream resolves to %q", state)
	}
}

func TestDeliverEventLoadsRoleHiddenToolsAndNotice(t *testing.T) {
	t.Parallel()
	f := newFixture(t, fakedaemon.Scenario{Turn: reply("ok")})
	made := f.create("", "")
	agent := f.spawn(made.OrchestratorID, "API", "Move /pay.")
	f.waitFor("the agent's turn to end", func() bool { return !f.agent(made.WorkstreamID, agent).Awaiting })
	f.idle(agent)

	// A fresh Coordinator, as after a restart, loads the Session on its
	// first delivery with its role's hidden tools.
	f.start()
	var log statusLog
	text := "[Event \"On-call\" (on-call)]\n<droi-event-data>\nalert\n</droi-event-data>"
	if status, reason := f.c.DeliverEvent(f.ctx, EventDelivery{DeliveryID: "d1", Target: made.OrchestratorID, Mode: "wake", WakeText: text, OnStatus: log.on}); status != "dispatched" || reason != "" {
		t.Fatalf("deliver to orchestrator = (%q, %q)", status, reason)
	}
	if !slices.Contains(f.messages(made.OrchestratorID), text) {
		t.Fatalf("orchestrator messages %q", f.messages(made.OrchestratorID))
	}
	if got := f.loadedHiding(made.OrchestratorID); !reflect.DeepEqual(got, orchestratorHidden()) {
		t.Fatalf("orchestrator loaded hiding %v, want %v", got, orchestratorHidden())
	}

	if status, reason := f.c.DeliverEvent(f.ctx, EventDelivery{DeliveryID: "d2", Target: agent, Mode: "wake", WakeText: "second event", OnStatus: log.on}); status != "dispatched" || reason != "" {
		t.Fatalf("deliver to agent = (%q, %q)", status, reason)
	}
	if got := f.loadedHiding(agent); !reflect.DeepEqual(got, agentHidden()) {
		t.Fatalf("agent loaded hiding %v, want %v", got, agentHidden())
	}
	if !slices.Contains(agentHidden(), "mcp:droi-automations") {
		t.Fatalf("agentHidden lacks mcp:droi-automations: %v", agentHidden())
	}
	if slices.Contains(orchestratorHiddenForTest(), "mcp:droi-automations") {
		t.Fatalf("orchestratorHidden hides its own automations tools")
	}

	// A notice reaches the Session as a user-only message that starts no turn.
	f.idle(made.OrchestratorID)
	before := len(f.requests("daemon.add_user_message"))
	if status, reason := f.c.DeliverEvent(f.ctx, EventDelivery{DeliveryID: "d3", Target: made.OrchestratorID, Mode: "notice", NoticeText: "[Event \"On-call\"] disk almost full", OnStatus: log.on}); status != "dispatched" || reason != "" {
		t.Fatalf("notice = (%q, %q)", status, reason)
	}
	reqs := f.requests("daemon.add_user_message")
	if len(reqs) != before+1 {
		t.Fatalf("notice added %d messages, want 1", len(reqs)-before)
	}
	var p struct {
		SessionID     string `json:"sessionId"`
		Text          string `json:"text"`
		SkipAgentLoop *bool  `json:"skipAgentLoop"`
		Visibility    string `json:"visibility"`
		Role          string `json:"role"`
	}
	if err := json.Unmarshal(reqs[len(reqs)-1], &p); err != nil {
		t.Fatal(err)
	}
	if p.SessionID != made.OrchestratorID || p.Text != "[Event \"On-call\"] disk almost full" || p.SkipAgentLoop == nil || !*p.SkipAgentLoop || p.Visibility != "user_only" || p.Role != "user" {
		t.Fatalf("notice request %+v", p)
	}
	if !log.has("dispatched:") {
		t.Fatalf("statuses %v", log.all())
	}
}

// orchestratorHiddenForTest keeps the test above readable.
func orchestratorHiddenForTest() []string { return orchestratorHidden() }

func TestDeliverEventBusyQueuesAndFlushesInOrder(t *testing.T) {
	t.Parallel()
	f := newFixture(t, fakedaemon.Scenario{Turn: &fakedaemon.Turn{Kind: "reply", Deltas: []string{"ok"}, DelayMs: 300}})
	made := f.create("", "")
	agent := f.spawn(made.OrchestratorID, "API", "Move /pay.")
	f.waitFor("the agent's turn to end", func() bool { return !f.agent(made.WorkstreamID, agent).Awaiting })
	f.idle(agent)

	// A message from the orchestrator starts a real turn: the agent is busy.
	if _, err := f.call(ToolSendMessage, map[string]any{"agent_id": agent, "message": "Second job."}, made.OrchestratorID); err != nil {
		t.Fatal(err)
	}
	f.waitFor("the agent to be busy", func() bool {
		return f.agent(made.WorkstreamID, agent).Awaiting || working(f.r.Session(agent))
	})
	var log statusLog
	for i := 0; i < 3; i++ {
		text := fmt.Sprintf("event %d", i)
		if status, reason := f.c.DeliverEvent(f.ctx, EventDelivery{DeliveryID: fmt.Sprintf("d%d", i), Target: agent, Mode: "wake", WakeText: text, OnStatus: log.on}); status != "queued" || reason != "" {
			t.Fatalf("busy delivery %d = (%q, %q)", i, status, reason)
		}
	}
	for i := 0; i < 3; i++ {
		if slices.Contains(f.messages(agent), fmt.Sprintf("event %d", i)) {
			t.Fatalf("a busy target was sent event %d at once", i)
		}
	}
	// The queue flushes asynchronously as the agent goes idle, in order.
	f.waitFor("all three events", func() bool {
		msgs := f.messages(agent)
		return slices.Contains(msgs, "event 0") && slices.Contains(msgs, "event 1") && slices.Contains(msgs, "event 2")
	})
	msgs := f.messages(agent)
	i0, i1, i2 := slices.Index(msgs, "event 0"), slices.Index(msgs, "event 1"), slices.Index(msgs, "event 2")
	if !(i0 >= 0 && i0 < i1 && i1 < i2) {
		t.Fatalf("events out of order: %q", msgs)
	}
	if got := log.count("dispatched:"); got != 3 {
		t.Fatalf("dispatched statuses = %d (%v)", got, log.all())
	}
}

func TestDeliverEventQueueOverflowArchiveAndClose(t *testing.T) {
	t.Parallel()
	f := newFixture(t, fakedaemon.Scenario{Turn: &fakedaemon.Turn{Kind: "reply", Deltas: []string{"ok"}, DelayMs: 3000}})
	made := f.create("", "")
	agent := f.spawn(made.OrchestratorID, "API", "Move /pay.")
	f.waitFor("the agent to work", func() bool { return working(f.r.Session(agent)) })

	var log statusLog
	for i := 0; i < maxDeliveryQueue; i++ {
		if status, reason := f.c.DeliverEvent(f.ctx, EventDelivery{DeliveryID: fmt.Sprintf("dq%d", i), Target: agent, Mode: "wake", WakeText: fmt.Sprintf("queued %d", i), OnStatus: log.on}); status != "queued" || reason != "" {
			t.Fatalf("queued delivery %d = (%q, %q)", i, status, reason)
		}
	}
	if status, reason := f.c.DeliverEvent(f.ctx, EventDelivery{DeliveryID: "d33", Target: agent, Mode: "wake", WakeText: "overflow", OnStatus: log.on}); status != "skipped" || reason != "target_queue_full" {
		t.Fatalf("overflow = (%q, %q)", status, reason)
	}
	if !log.has("skipped:target_queue_full") {
		t.Fatalf("statuses %v", log.all())
	}
	// Archiving clears the queue and nothing queued is sent.
	if _, err := f.c.ArchiveAgent(f.ctx, made.WorkstreamID, agent, true); err != nil {
		t.Fatalf("ArchiveAgent: %v", err)
	}
	if !log.has("skipped:target_archived") {
		t.Fatalf("statuses after archive %v", log.all())
	}
	if slices.Contains(f.messages(agent), "queued 0") {
		t.Fatal("an archived target was sent a queued event")
	}

	// Close drains what is still queued as failed host_stopped.
	agent2 := f.spawn(made.OrchestratorID, "Web", "Move the web client.")
	f.waitFor("the second agent to work", func() bool { return working(f.r.Session(agent2)) })
	var closing statusLog
	if status, _ := f.c.DeliverEvent(f.ctx, EventDelivery{DeliveryID: "dc", Target: agent2, Mode: "wake", WakeText: "closing event", OnStatus: closing.on}); status != "queued" {
		t.Fatalf("delivery = %q", status)
	}
	f.c.Close()
	if !closing.has("failed:host_stopped") {
		t.Fatalf("statuses after Close %v", closing.all())
	}
}

func (l *statusLog) count(want string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, s := range l.got {
		if s == want {
			n++
		}
	}
	return n
}

type wsDeliverer struct{ c *Coordinator }

func (d wsDeliverer) DeliverEvent(ctx context.Context, e automationwork.EventDelivery) (string, string) {
	return d.c.DeliverEvent(ctx, EventDelivery{
		DeliveryID: e.DeliveryID, Target: e.TargetSessionID, Mode: e.Mode,
		WakeText: e.WakeText, NoticeText: e.NoticeText, OnStatus: e.OnStatus,
	})
}

type noRunStarter struct{}

func (noRunStarter) Start(context.Context, automationwork.RunSpec) (string, error) {
	return "", errors.New("no runs in this test")
}

// A generic webhook posted to a loopback Gateway reaches a Workstream
// orchestrator through the Coordinator: deduped, rate limited, recorded, and
// wrapped in <droi-event-data>; a notice mode Automation adds a user-only
// message that starts no turn.
func TestLoopbackGatewayDeliversGenericWebhookIntoOrchestrator(t *testing.T) {
	t.Parallel()
	f := newFixture(t, fakedaemon.Scenario{Turn: reply("ok")})
	made := f.create("", "")
	f.idle(made.OrchestratorID)

	sched := automationwork.New(automationwork.Config{
		Dir:     t.TempDir(),
		Starter: noRunStarter{},
		Deliver: wsDeliverer{c: f.c},
		Hold:    func() func() { return func() {} },
	})
	t.Cleanup(sched.Close)
	gh := &automationwork.GatewayHost{
		Scheduler: sched,
		ResolveTarget: func(id string) (string, string) {
			cur, state := f.c.ResolveSession(id)
			return cur, string(state)
		},
	}
	saved, err := sched.Save(automations.Automation{
		Name: "On-call", Prompt: "Triage this alert.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGeneric, TargetSessionID: made.OrchestratorID,
	})
	if err != nil {
		t.Fatal(err)
	}
	secret, err := sched.WebhookSecret(saved.ID)
	if err != nil || secret == "" {
		t.Fatal(err)
	}
	gw, err := gateway.Start(gateway.Options{
		Port:         0,
		PairingToken: func() string { return "pair-tok" },
		Automations:  gh,
	})
	if err != nil {
		t.Fatalf("gateway.Start: %v", err)
	}
	t.Cleanup(func() { _ = gw.Close() })

	post := func(id, deliveryID, secret string, body string) (int, gateway.WebhookDelivery) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, gw.URL()+"/webhooks/"+id, bytes.NewBufferString(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Webhook-Secret", secret)
		req.Header.Set("X-Event-Type", "alert")
		req.Header.Set("Content-Type", "application/json")
		if deliveryID != "" {
			req.Header.Set("X-Delivery-ID", deliveryID)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var d gateway.WebhookDelivery
		_ = json.Unmarshal(raw, &d)
		return resp.StatusCode, d
	}

	status, d := post(saved.ID, "evt-1", secret, `{"status":"firing","summary":"disk almost full"}`)
	if status != http.StatusAccepted || d.Status != string(automations.DeliveryDispatched) || d.DeliveryID == "" {
		t.Fatalf("first POST = %d %+v", status, d)
	}
	head := "[Event \"On-call\" (" + saved.ID + ")]"
	f.waitFor("the wrapped event in the orchestrator", func() bool {
		for _, m := range f.messages(made.OrchestratorID) {
			if strings.HasPrefix(m, head) && strings.Contains(m, "<droi-event-data>") && strings.Contains(m, "- platform: generic") && strings.Contains(m, "Triage this alert.") && strings.Contains(m, `{"status":"firing"`) {
				return true
			}
		}
		return false
	})

	// The same delivery id is deduped and adds no message.
	f.waitFor("the first turn to end", func() bool { return !f.r.Following(made.OrchestratorID) || !working(f.r.Session(made.OrchestratorID)) })
	msgsBefore := len(f.messages(made.OrchestratorID))
	status, d2 := post(saved.ID, "evt-1", secret, `{"status":"firing","summary":"disk almost full"}`)
	if status != http.StatusAccepted || d2.Status != string(automations.DeliveryDeduped) {
		t.Fatalf("duplicate POST = %d %+v", status, d2)
	}
	if got := len(f.messages(made.OrchestratorID)); got != msgsBefore {
		t.Fatalf("a duplicate added a message: %d -> %d", msgsBefore, got)
	}
	recs, err := gh.Deliveries(context.Background(), saved.ID, 0)
	if err != nil || len(recs) != 2 || recs[0].Status != string(automations.DeliveryDeduped) || recs[1].Status != string(automations.DeliveryDispatched) {
		t.Fatalf("deliveries = %+v %v", recs, err)
	}

	// The authenticated per-Automation limit is 60 a minute. Pausing keeps
	// the rest of this check off the orchestrator.
	if err := sched.SetPaused(saved.ID, true); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 58; i++ {
		status, d := post(saved.ID, "evt-paused-"+time.Duration(i).String(), secret, `{"a":1}`)
		if status != http.StatusAccepted || d.Status != string(automations.DeliverySkipped) {
			t.Fatalf("paused POST %d = %d %+v", i, status, d)
		}
	}
	if status, _ := post(saved.ID, "evt-over", secret, `{"a":1}`); status != http.StatusTooManyRequests {
		t.Fatalf("over the post-auth limit = %d, want 429", status)
	}

	// Notice mode: a user-only message that starts no turn.
	notice, err := sched.Save(automations.Automation{
		Name: "Notify", Prompt: "Triage.", TriggerMode: automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGeneric, TargetSessionID: made.OrchestratorID,
		DeliveryMode: automations.DeliveryModeNotice,
	})
	if err != nil {
		t.Fatal(err)
	}
	noticeSecret, _ := sched.WebhookSecret(notice.ID)
	f.idle(made.OrchestratorID)
	before := len(f.requests("daemon.add_user_message"))
	status, d3 := post(notice.ID, "evt-notice", noticeSecret, `{"status":"firing"}`)
	if status != http.StatusAccepted || d3.Status != string(automations.DeliveryDispatched) {
		t.Fatalf("notice POST = %d %+v", status, d3)
	}
	f.waitFor("the notice message", func() bool {
		reqs := f.requests("daemon.add_user_message")
		if len(reqs) <= before {
			return false
		}
		var p struct {
			SessionID     string `json:"sessionId"`
			Text          string `json:"text"`
			SkipAgentLoop *bool  `json:"skipAgentLoop"`
			Visibility    string `json:"visibility"`
			Role          string `json:"role"`
		}
		if json.Unmarshal(reqs[len(reqs)-1], &p) != nil {
			return false
		}
		return p.SessionID == made.OrchestratorID && strings.HasPrefix(p.Text, "[Event \"Notify\"]") && p.SkipAgentLoop != nil && *p.SkipAgentLoop && p.Visibility == "user_only" && p.Role == "user"
	})
}

func TestDeliverEventHandoffBusyQueueFlushesToCurrentSession(t *testing.T) {
	t.Parallel()
	f := newFixture(t, fakedaemon.Scenario{Turn: reply("ok")})
	made := f.create("", "")
	agent := f.spawn(made.OrchestratorID, "API", "Move /pay.")
	f.waitFor("the agent's turn to end", func() bool { return !f.agent(made.WorkstreamID, agent).Awaiting })
	f.idle(agent)

	next := f.handOff(agent)
	f.waitFor("the handoff to be visible", func() bool {
		cur, state := f.c.ResolveSession(agent)
		return cur == next && state == TargetOK
	})
	f.setAwaiting(made.WorkstreamID, agent, true)
	var log statusLog
	if status, reason := f.c.DeliverEvent(f.ctx, EventDelivery{DeliveryID: "d-handoff", Target: agent, Mode: "wake", WakeText: "after handoff", OnStatus: log.on}); status != "queued" || reason != "" {
		t.Fatalf("busy delivery after handoff = (%q, %q)", status, reason)
	}
	if slices.Contains(f.messages(next), "after handoff") {
		t.Fatal("a busy target was sent the event at once")
	}
	// The turn ends: the signal names the current Session, and the queued
	// event is flushed into it.
	f.setAwaiting(made.WorkstreamID, next, false)
	f.c.signalFlush(next)
	log.wait(t, "dispatched:")
	f.waitFor("the queued event in the handed-off session", func() bool {
		return slices.Contains(f.messages(next), "after handoff")
	})
	if got := log.count("dispatched:"); got != 1 {
		t.Fatalf("statuses %v", log.all())
	}
}

func TestDeliverEventHandoffMigratesQueuedEvents(t *testing.T) {
	t.Parallel()
	f := newFixture(t, fakedaemon.Scenario{Turn: reply("ok")})
	made := f.create("", "")
	agent := f.spawn(made.OrchestratorID, "API", "Move /pay.")
	f.waitFor("the agent's turn to end", func() bool { return !f.agent(made.WorkstreamID, agent).Awaiting })
	f.idle(agent)
	f.setAwaiting(made.WorkstreamID, agent, true)

	var log statusLog
	if status, _ := f.c.DeliverEvent(f.ctx, EventDelivery{DeliveryID: "d-before", Target: agent, Mode: "wake", WakeText: "queued before handoff", OnStatus: log.on}); status != "queued" {
		t.Fatalf("delivery = %q", status)
	}
	// The Session is handed off while the event waits; the queue moves with
	// it and an idle signal on the new Session flushes it there.
	next := f.handOff(agent)
	f.setAwaiting(made.WorkstreamID, agent, false)
	f.c.signalFlush(next)
	log.wait(t, "dispatched:")
	f.waitFor("the migrated event in the new session", func() bool {
		return slices.Contains(f.messages(next), "queued before handoff")
	})
	f.c.mu.Lock()
	left := 0
	for _, q := range f.c.deliveryQueues {
		left += len(q.items)
		if q.inFlight != nil {
			left++
		}
	}
	f.c.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d events left queued", left)
	}
}

func TestDeliverEventNewEventQueuesBehindOlderOnes(t *testing.T) {
	t.Parallel()
	f := newFixture(t, fakedaemon.Scenario{Turn: &fakedaemon.Turn{Kind: "reply", Deltas: []string{"ok"}, DelayMs: 100}})
	made := f.create("", "")
	agent := f.spawn(made.OrchestratorID, "API", "Move /pay.")
	f.waitFor("the agent's turn to end", func() bool { return !f.agent(made.WorkstreamID, agent).Awaiting })
	f.idle(agent)
	f.setAwaiting(made.WorkstreamID, agent, true)

	var log statusLog
	if status, _ := f.c.DeliverEvent(f.ctx, EventDelivery{DeliveryID: "d0", Target: agent, Mode: "wake", WakeText: "first", OnStatus: log.on}); status != "queued" {
		t.Fatalf("first delivery = %q", status)
	}
	// The target is idle now but its queue is not empty: the new event must
	// join the queue behind the older one, not overtake it.
	f.setAwaiting(made.WorkstreamID, agent, false)
	if status, reason := f.c.DeliverEvent(f.ctx, EventDelivery{DeliveryID: "d1", Target: agent, Mode: "wake", WakeText: "second", OnStatus: log.on}); status != "queued" || reason != "" {
		t.Fatalf("second delivery = (%q, %q)", status, reason)
	}
	f.waitFor("both events", func() bool {
		msgs := f.messages(agent)
		return slices.Contains(msgs, "first") && slices.Contains(msgs, "second")
	})
	msgs := f.messages(agent)
	i0, i1 := slices.Index(msgs, "first"), slices.Index(msgs, "second")
	if !(i0 >= 0 && i0 < i1) {
		t.Fatalf("events out of order: %q", msgs)
	}
}

func TestDeliverEventOrchestratorHandoffFlushesQueuedEvent(t *testing.T) {
	t.Parallel()
	f := newFixture(t, fakedaemon.Scenario{Turn: &fakedaemon.Turn{Kind: "reply", Deltas: slices.Repeat([]string{"."}, 3), DelayMs: 150}})
	made := f.create("", "")
	var log statusLog
	// The orchestrator is working its first turn: the event queues.
	if status, reason := f.c.DeliverEvent(f.ctx, EventDelivery{DeliveryID: "d-orch", Target: made.OrchestratorID, Mode: "wake", WakeText: "orchestrator event", OnStatus: log.on}); status != "queued" || reason != "" {
		t.Fatalf("busy orchestrator delivery = (%q, %q)", status, reason)
	}
	next := f.handOff(made.OrchestratorID)
	f.waitFor("the orchestrator handoff", func() bool {
		cur, state := f.c.ResolveSession(made.OrchestratorID)
		return cur == next && state == TargetOK
	})
	log.wait(t, "dispatched:")
	f.waitFor("the queued event in the handed-off orchestrator session", func() bool {
		return slices.Contains(f.messages(next), "orchestrator event")
	})
	if got := log.count("dispatched:"); got != 1 {
		t.Fatalf("statuses %v", log.all())
	}
}

// With no queued event, a handoff is not taken over by idle signals or a
// flush request: only action on real queued work may move the record.
func TestHandoffWithoutQueuedEventsIsNotTakenOverByFlush(t *testing.T) {
	t.Parallel()
	f := newFixture(t, fakedaemon.Scenario{Turn: reply("ok")})
	made := f.create("", "")
	agent := f.spawn(made.OrchestratorID, "API", "Move /pay.")
	f.waitFor("the agent's turn to end", func() bool { return !f.agent(made.WorkstreamID, agent).Awaiting })
	f.idle(agent)
	nextOrch := f.handOff(made.OrchestratorID)
	nextAgent := f.handOff(agent)

	f.c.signalFlush(made.OrchestratorID)
	f.c.signalFlush(nextOrch)
	f.c.signalFlush(agent)
	f.c.signalFlush(nextAgent)
	f.c.mu.Lock()
	if len(f.c.flushPending) != 0 || len(f.c.deliveryQueues) != 0 {
		f.c.mu.Unlock()
		t.Fatal("a signal with no queued event asked for a flush")
	}
	w := f.c.all[made.WorkstreamID]
	a := w.Agents[0]
	keyOrch := deliveryKey{Workstream: made.WorkstreamID}
	keyAgent := deliveryKey{Workstream: made.WorkstreamID, Agent: a}
	f.c.mu.Unlock()

	f.c.flushTarget(keyOrch)
	f.c.flushTarget(keyAgent)
	f.c.mu.Lock()
	defer f.c.mu.Unlock()
	if w.OrchestratorID != made.OrchestratorID || a.SessionID != agent {
		t.Fatalf("empty flush took over: orchestrator %s -> %s, agent %s -> %s", made.OrchestratorID, w.OrchestratorID, agent, a.SessionID)
	}
}

type deliveryRecorder struct {
	mu       sync.Mutex
	cond     *sync.Cond
	statuses map[string][]string
	terminal int
}

func newDeliveryRecorder() *deliveryRecorder {
	r := &deliveryRecorder{statuses: map[string][]string{}}
	r.cond = sync.NewCond(&r.mu)
	return r
}

func (r *deliveryRecorder) on(id string) func(status, reason, sessionID string) {
	return func(status, reason, _ string) {
		s := status
		if reason != "" {
			s += ":" + reason
		}
		r.mu.Lock()
		r.statuses[id] = append(r.statuses[id], s)
		if status != "queued" {
			r.terminal++
		}
		r.cond.Broadcast()
		r.mu.Unlock()
	}
}

func (r *deliveryRecorder) waitTerminal(t *testing.T, n int) map[string][]string {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	expired := false
	timer := time.AfterFunc(10*time.Second, func() {
		r.mu.Lock()
		expired = true
		r.cond.Broadcast()
		r.mu.Unlock()
	})
	defer timer.Stop()
	for r.terminal < n && !expired {
		r.cond.Wait()
	}
	out := map[string][]string{}
	for id, statuses := range r.statuses {
		out[id] = slices.Clone(statuses)
	}
	if expired || r.terminal < n {
		t.Fatalf("terminal statuses %d/%d: %v", r.terminal, n, out)
	}
	return out
}

// Queuing, flushing and taking over a handoff run concurrently: no event
// may be delivered twice, left queued, or finish without exactly one
// terminal status.
func TestDeliverEventConcurrentHandoffFlushDeliversExactlyOnce(t *testing.T) {
	f := newFixture(t, fakedaemon.Scenario{Turn: &fakedaemon.Turn{Kind: "reply", Deltas: []string{"ok"}, DelayMs: 5}})
	made := f.create("", "")
	agent := f.spawn(made.OrchestratorID, "API", "Move /pay.")
	f.waitFor("the agent's turn to end", func() bool { return !f.agent(made.WorkstreamID, agent).Awaiting })
	f.idle(agent)
	f.setAwaiting(made.WorkstreamID, agent, true)

	const total = 8
	rec := newDeliveryRecorder()
	texts := make([]string, total)
	for i := 0; i < 3; i++ {
		texts[i] = fmt.Sprintf("concurrent event %d", i)
		id := fmt.Sprintf("dc-%d", i)
		if status, reason := f.c.DeliverEvent(f.ctx, EventDelivery{DeliveryID: id, Target: agent, Mode: "wake", WakeText: texts[i], OnStatus: rec.on(id)}); status != "queued" || reason != "" {
			t.Fatalf("queued delivery %d = (%q, %q)", i, status, reason)
		}
	}
	f.setAwaiting(made.WorkstreamID, agent, false)

	var wg sync.WaitGroup
	var mu sync.Mutex
	var errs []string
	report := func(format string, args ...any) {
		mu.Lock()
		errs = append(errs, fmt.Sprintf(format, args...))
		mu.Unlock()
	}
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 3; i < total; i++ {
			texts[i] = fmt.Sprintf("concurrent event %d", i)
			id := fmt.Sprintf("dc-%d", i)
			status, reason := f.c.DeliverEvent(f.ctx, EventDelivery{DeliveryID: id, Target: agent, Mode: "wake", WakeText: texts[i], OnStatus: rec.on(id)})
			if reason != "" || (status != "queued" && status != "dispatched") {
				report("event %d = (%q, %q)", i, status, reason)
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			f.c.signalFlush(agent)
			time.Sleep(time.Millisecond)
		}
	}()

	next := f.handOff(agent)
	sessions := []string{agent, next}
	for j := 0; j < 6; j++ {
		if _, err := f.c.List(f.ctx); err != nil {
			report("List: %v", err)
		}
		time.Sleep(3 * time.Millisecond)
	}
	wg.Wait()
	if len(errs) > 0 {
		t.Fatalf("concurrent deliveries: %v", errs)
	}
	snap := rec.waitTerminal(t, total)
	for i := 0; i < total; i++ {
		id := fmt.Sprintf("dc-%d", i)
		var terminals []string
		for _, st := range snap[id] {
			if !strings.HasPrefix(st, "queued") {
				terminals = append(terminals, st)
			}
		}
		if len(terminals) != 1 || terminals[0] != "dispatched" {
			t.Errorf("%s statuses %v", id, snap[id])
		}
	}
	counts := map[string]int{}
	for _, sid := range sessions {
		for _, msg := range f.messages(sid) {
			counts[msg]++
		}
	}
	for i := 0; i < total; i++ {
		if counts[texts[i]] != 1 {
			t.Errorf("%q delivered %d times", texts[i], counts[texts[i]])
		}
	}
	f.waitFor("the queues to drain", func() bool {
		f.c.mu.Lock()
		defer f.c.mu.Unlock()
		for _, q := range f.c.deliveryQueues {
			if len(q.items) > 0 || q.inFlight != nil {
				return false
			}
		}
		return true
	})
}

func TestDeliverEventOrchestratorConcurrentHandoffFlushDeliversExactlyOnce(t *testing.T) {
	f := newFixture(t, fakedaemon.Scenario{Turn: &fakedaemon.Turn{Kind: "reply", Deltas: slices.Repeat([]string{"."}, 3), DelayMs: 30}})
	made := f.create("", "")
	rec := newDeliveryRecorder()
	const total = 4
	texts := make([]string, total)
	for i := 0; i < 2; i++ {
		texts[i] = fmt.Sprintf("orchestrator concurrent %d", i)
		id := fmt.Sprintf("oc-%d", i)
		status, reason := f.c.DeliverEvent(f.ctx, EventDelivery{DeliveryID: id, Target: made.OrchestratorID, Mode: "wake", WakeText: texts[i], OnStatus: rec.on(id)})
		if reason != "" || (status != "queued" && status != "dispatched") {
			t.Fatalf("orchestrator delivery %d = (%q, %q)", i, status, reason)
		}
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 2; i < total; i++ {
			texts[i] = fmt.Sprintf("orchestrator concurrent %d", i)
			id := fmt.Sprintf("oc-%d", i)
			_, _ = f.c.DeliverEvent(f.ctx, EventDelivery{DeliveryID: id, Target: made.OrchestratorID, Mode: "wake", WakeText: texts[i], OnStatus: rec.on(id)})
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 30; i++ {
			f.c.signalFlush(made.OrchestratorID)
			time.Sleep(time.Millisecond)
		}
	}()
	next := f.handOff(made.OrchestratorID)
	sessions := []string{made.OrchestratorID, next}
	for j := 0; j < 6; j++ {
		if _, err := f.c.List(f.ctx); err != nil {
			t.Fatalf("List: %v", err)
		}
		time.Sleep(3 * time.Millisecond)
	}
	wg.Wait()
	snap := rec.waitTerminal(t, total)
	for i := 0; i < total; i++ {
		id := fmt.Sprintf("oc-%d", i)
		var terminals []string
		for _, st := range snap[id] {
			if !strings.HasPrefix(st, "queued") {
				terminals = append(terminals, st)
			}
		}
		if len(terminals) != 1 || terminals[0] != "dispatched" {
			t.Errorf("%s statuses %v", id, snap[id])
		}
	}
	counts := map[string]int{}
	for _, sid := range sessions {
		for _, msg := range f.messages(sid) {
			counts[msg]++
		}
	}
	for i := 0; i < total; i++ {
		if counts[texts[i]] != 1 {
			t.Errorf("%q delivered %d times", texts[i], counts[texts[i]])
		}
	}
	f.waitFor("the queues to drain", func() bool {
		f.c.mu.Lock()
		defer f.c.mu.Unlock()
		for _, q := range f.c.deliveryQueues {
			if len(q.items) > 0 || q.inFlight != nil {
				return false
			}
		}
		return true
	})
}

// The busy check reads a stale busy snapshot while an idle signal arrives
// against the empty queue. Queueing the event afterwards must signal a
// flush itself, or the event would stay queued on an idle target forever.
func TestDeliverEventBusyBranchSignalsAfterEnqueueSoIdleSignalIsNotLost(t *testing.T) {
	f := newFixture(t, fakedaemon.Scenario{Turn: reply("ok")})
	made := f.create("", "")
	agent := f.spawn(made.OrchestratorID, "API", "Move /pay.")
	f.waitFor("the agent's turn to end", func() bool { return !f.agent(made.WorkstreamID, agent).Awaiting })
	f.idle(agent)

	seen := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	f.mu.Lock()
	f.beforeAnswer = func(method, sessionID string) map[string]any {
		if method != "daemon.list_opened_sessions" {
			return nil
		}
		var stale map[string]any
		once.Do(func() {
			close(seen)
			<-release
			stale = map[string]any{"result": map[string]any{"sessions": []protocol.DaemonOpenedSessionInfo{{
				SessionID:    agent,
				WorkingState: protocol.DroidWorkingStateStreamingAssistantMessage,
			}}}}
		})
		return stale
	}
	f.mu.Unlock()

	var log statusLog
	type deliveryResult struct{ status, reason string }
	results := make(chan deliveryResult, 1)
	go func() {
		status, reason := f.c.DeliverEvent(f.ctx, EventDelivery{DeliveryID: "d-lost", Target: agent, Mode: "wake", WakeText: "not lost", OnStatus: log.on})
		results <- deliveryResult{status, reason}
	}()
	select {
	case <-seen:
	case <-time.After(5 * time.Second):
		t.Fatal("the busy check did not list opened sessions")
	}
	// An idle signal arrives while the busy check waits, with no queue yet.
	f.c.signalFlush(agent)
	close(release)
	select {
	case res := <-results:
		if res.status != "queued" || res.reason != "" {
			t.Fatalf("DeliverEvent = (%q, %q)", res.status, res.reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("DeliverEvent did not return")
	}
	// No further idle signal is sent: the post-enqueue signal must flush.
	log.wait(t, "dispatched:")
	f.waitFor("the event delivered after the raced idle signal", func() bool {
		return slices.Contains(f.messages(agent), "not lost")
	})
	f.c.mu.Lock()
	defer f.c.mu.Unlock()
	key := deliveryKey{Workstream: made.WorkstreamID, Agent: f.c.all[made.WorkstreamID].Agents[0]}
	q := f.c.deliveryQueues[key]
	if len(f.c.flushPending) != 0 || q != nil && (len(q.items) != 0 || q.inFlight != nil) {
		t.Fatalf("queue left behind: pending=%v queue=%+v", f.c.flushPending, q)
	}
}

// Close during the busy check must not leave a queue item behind: the
// event fails host_stopped and reports it once.
func TestDeliverEventClosedDuringBusyCheckFailsWithoutQueuing(t *testing.T) {
	f := newFixture(t, fakedaemon.Scenario{Turn: reply("ok")})
	made := f.create("", "")
	agent := f.spawn(made.OrchestratorID, "API", "Move /pay.")
	f.waitFor("the agent's turn to end", func() bool { return !f.agent(made.WorkstreamID, agent).Awaiting })
	f.idle(agent)

	seen := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	f.mu.Lock()
	f.beforeAnswer = func(method, sessionID string) map[string]any {
		if method != "daemon.list_opened_sessions" {
			return nil
		}
		var stale map[string]any
		once.Do(func() {
			close(seen)
			<-release
			stale = map[string]any{"result": map[string]any{"sessions": []protocol.DaemonOpenedSessionInfo{{
				SessionID:    agent,
				WorkingState: protocol.DroidWorkingStateStreamingAssistantMessage,
			}}}}
		})
		return stale
	}
	f.mu.Unlock()

	var log statusLog
	results := make(chan string, 1)
	go func() {
		status, reason := f.c.DeliverEvent(f.ctx, EventDelivery{DeliveryID: "d-closed", Target: agent, Mode: "wake", WakeText: "closed", OnStatus: log.on})
		results <- status + ":" + reason
	}()
	select {
	case <-seen:
	case <-time.After(5 * time.Second):
		t.Fatal("the busy check did not list opened sessions")
	}
	closed := make(chan struct{})
	go func() {
		f.c.Close()
		close(closed)
	}()
	select {
	case <-f.c.life.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not cancel the Coordinator")
	}
	close(release)
	select {
	case got := <-results:
		if got != "failed:host_stopped" {
			t.Fatalf("DeliverEvent during Close = %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("DeliverEvent did not return")
	}
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return")
	}
	if got := log.count("failed:host_stopped"); got != 1 {
		t.Fatalf("statuses %v", log.all())
	}
	f.c.mu.Lock()
	defer f.c.mu.Unlock()
	if len(f.c.deliveryQueues) != 0 || len(f.c.flushPending) != 0 {
		t.Fatalf("queued after Close: queues=%v pending=%v", f.c.deliveryQueues, f.c.flushPending)
	}
}

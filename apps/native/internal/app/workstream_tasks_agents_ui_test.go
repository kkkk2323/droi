package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/defaults"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
)

// stopAllIcon asserts the Agents panel's Stop all control is a 24px icon
// button with the accessible name and tooltip, and that no text node shows
// the words "Stop all".
func stopAllIcon(t *testing.T, h *harness) ui.AccessInfo {
	t.Helper()
	btn, ok := h.tt.AccessByRole(ui.RoleButton, "Stop all")
	if !ok {
		t.Fatalf("no Stop all icon button in %+v", h.tt.AccessAll())
	}
	// MyGo beta.17 drops a tooltip from the description when it repeats the
	// name, so assistive technology does not read "Stop all" twice.
	if btn.Name != "Stop all" || btn.Description != "" {
		t.Fatalf("Stop all button name %q description %q", btn.Name, btn.Description)
	}
	if btn.Bounds.W != 24 || btn.Bounds.H != 24 {
		t.Fatalf("Stop all button bounds %+v, want 24x24", btn.Bounds)
	}
	for _, a := range h.tt.AccessAll() {
		if a.Role == ui.RoleText && a.Name == "Stop all" {
			t.Fatalf("Stop all is still a text node: %+v", a)
		}
	}
	return btn
}

type taskPRRecord struct {
	state  protocol.DaemonPullRequestState
	number int
	title  string
}

func resolveTaskPRs(records map[string]taskPRRecord) func(context.Context, protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
	return func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		var statuses []protocol.DaemonPullRequestStatusResult
		for _, lk := range p.Lookups {
			sv, err := lk.Subject.Value()
			if err != nil {
				continue
			}
			u, ok := sv.(*protocol.DaemonPullRequestSubjectURL)
			if !ok {
				continue
			}
			rec, ok := records[u.URL]
			if !ok {
				continue
			}
			n := float64(rec.number)
			statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
				Subject: lk.Subject,
				Record: &protocol.DaemonPullRequestRecord{
					State:  rec.state,
					URL:    u.URL,
					Title:  rec.title,
					Number: &n,
				},
			})
		}
		return &protocol.ResolvePullRequestStatusesResult{Statuses: statuses}, nil
	}
}

func TestTasksPanelV2CardsSearchFiltersBoardAndChips(t *testing.T) {
	longTitle := "深度对比 Factory.app 1.36.1 与 Droi 的 Workstreams 差异"
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		tasks: []gateway.WorkstreamTask{
			{
				ID: "TASK-1", Title: longTitle, Status: "in_progress", Stage: "review",
				Links: []gateway.WorkstreamTaskLink{
					{Type: "session_id", Value: "agent-1", Label: "Factory App 调研"},
					{Type: "pr_url", Value: "https://github.com/acme/pay/pull/38", Label: "#38"},
					{Type: "document", Value: "evidence/design.md"},
				},
			},
			{
				ID: "TASK-2", Title: "Verify client switch", Status: "done",
				Links: []gateway.WorkstreamTaskLink{{Type: "pr_url", Value: "https://github.com/acme/pay/pull/210", Label: "#210"}},
			},
			{
				ID: "TASK-3", Title: "Write migration docs", Status: "todo",
				Links: []gateway.WorkstreamTaskLink{{Type: "session_id", Value: "agent-2", Label: "Client switch"}},
			},
			{
				ID: "TASK-4", Title: "Review API contract", Status: "in_review",
				Links: []gateway.WorkstreamTaskLink{{Type: "session_id", Value: "agent-2", Label: "Client switch"}},
			},
		},
		sharedData: map[string]gateway.SharedFileContent{
			"evidence/design.md": {Path: "evidence/design.md", Content: "# Design\nDetails.", Encoding: "utf-8"},
		},
	}
	h := workstreamsHarness(t, fake, func(cfg *Config) { prefs.WorkstreamPane.Set(cfg.Prefs, 320) })
	h.a.workstreams.resolvePRs = resolveTaskPRs(map[string]taskPRRecord{
		"https://github.com/acme/pay/pull/38":  {state: protocol.DaemonPullRequestStateMerged, number: 38, title: "Design doc"},
		"https://github.com/acme/pay/pull/210": {state: protocol.DaemonPullRequestStateOpen, number: 210, title: "Client switch"},
	})
	h.openOrchestrator()
	h.click("Tasks")
	h.until("tasks V2 rendered", func() bool {
		return h.hasText(longTitle) && h.hasText("TASK-1") && h.hasText("review") &&
			h.hasText("#38") &&
			h.finds("Open agent Factory App 调研, Idle") &&
			h.finds("Open PR #38, Merged") &&
			h.finds("Open document design.md")
	})
	// The title owns the card width and wraps to two lines instead of one clipped line.
	if r, ok := h.tt.Find(longTitle); !ok || r.H < 30 {
		t.Fatalf("title box %+v ok=%v, want at least two lines", r, ok)
	}
	for _, text := range h.tt.Texts() {
		if strings.Contains(text, "https://github.com/acme/pay/pull/38") {
			t.Fatalf("raw PR URL shown in %q", text)
		}
	}
	h.shot("tasks-panel-v2")

	// Document chip opens the shared file preview.
	h.click("Open document design.md")
	h.until("document preview", func() bool {
		return h.hasText("evidence/design.md") && h.hasText("# Design\nDetails.")
	})
	h.click("Close")
	h.until("preview closed", func() bool { return !h.hasText("# Design\nDetails.") })

	// PR chip opens the PR URL.
	h.click("Open PR #38, Merged")
	if !slices.Contains(h.tt.OpenedURLs(), "https://github.com/acme/pay/pull/38") {
		t.Fatalf("opened URLs %v", h.tt.OpenedURLs())
	}

	// Search by title and id.
	h.replaceText("Search tasks", "docs")
	h.until("search filters tasks", func() bool {
		return h.hasText("Write migration docs") && !h.hasText(longTitle) && !h.hasText("Review API contract")
	})
	h.replaceText("Search tasks", "TASK-4")
	h.until("search by id", func() bool {
		return h.hasText("Review API contract") && !h.hasText("Write migration docs")
	})
	h.click("Clear filters")
	h.until("filters cleared", func() bool {
		return h.hasText(longTitle) && h.hasText("Review API contract") && !h.finds("Clear filters")
	})

	// Status filter.
	h.click("Status")
	h.frame()
	h.click("Done")
	h.until("status filter", func() bool {
		return h.hasText("Verify client switch") && !h.hasText(longTitle) && !h.hasText("Review API contract")
	})
	h.click("Clear filters")
	h.until("status filter cleared", func() bool { return h.hasText(longTitle) })

	// Agent filter.
	h.click("Agent")
	h.frame()
	h.click("Client switch")
	h.until("agent filter", func() bool {
		return h.hasText("Write migration docs") && h.hasText("Review API contract") &&
			!h.hasText(longTitle) && !h.hasText("Verify client switch")
	})
	h.click("Clear filters")
	h.until("agent filter cleared", func() bool { return h.hasText(longTitle) })

	// Board view: read-only columns of every status, with the same cards and edit dialogue.
	h.click("Board")
	h.until("board columns", func() bool {
		return h.hasText("Canceled") && h.hasText(longTitle) && h.hasText("Review API contract")
	})
	h.shot("tasks-panel-v2-board")
	h.click("Edit task TASK-1")
	h.until("board edit dialog", func() bool { return h.finds("Task title") })
	h.click("Cancel")
	h.until("dialog closed", func() bool { return !h.finds("Task title") })
	h.click("List")
	h.until("list back", func() bool { return !h.hasText("Canceled") })
}

func TestTasksPanelV2ChipsLiveAgentStatusAndOpenAgent(t *testing.T) {
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		tasks: []gateway.WorkstreamTask{{
			ID: "TASK-1", Title: "Ship the agent chips", Status: "in_progress",
			Links: []gateway.WorkstreamTaskLink{
				{Type: "session_id", Value: "agent-1", Label: "gRPC endpoints"},
				{Type: "session_id", Value: "agent-2", Label: "Client switch"},
				{Type: "pr_url", Value: "https://github.com/acme/pay/pull/38", Label: "#38"},
				{Type: "document", Value: "evidence/plan.md"},
			},
		}},
		sharedData: map[string]gateway.SharedFileContent{
			"evidence/plan.md": {Path: "evidence/plan.md", Content: "# Plan", Encoding: "utf-8"},
		},
	}
	h := workstreamsHarness(t, fake, nil)
	h.a.workstreams.resolvePRs = resolveTaskPRs(map[string]taskPRRecord{
		"https://github.com/acme/pay/pull/38": {state: protocol.DaemonPullRequestStateMerged, number: 38, title: "Agent chips"},
	})
	h.openOrchestrator()
	h.click("Tasks")
	h.until("agent, PR and document chips", func() bool {
		return h.finds("Open agent gRPC endpoints, Idle") &&
			h.finds("Open agent Client switch, Idle") &&
			h.finds("Open PR #38, Merged") &&
			h.finds("Open document plan.md")
	})
	h.notifyState("agent-1", "waiting_for_tool_confirmation")
	h.until("agent chip shows waiting", func() bool {
		return h.finds("Open agent gRPC endpoints, Waiting on you")
	})
	h.notifyState("agent-2", "thinking")
	h.until("agent chip shows working", func() bool {
		return h.finds("Open agent Client switch, Working")
	})
	h.click("Open agent Client switch, Working")
	h.until("agent opened from chip", func() bool { return h.a.wsState("ws-1").Active == "agent-2" })
}

func TestExperimentsSummaryBestOfHideDiscardedAndSpent(t *testing.T) {
	rank1 := 1
	cost := 0.35
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		tasks: []gateway.WorkstreamTask{{
			ID: "TASK-1", Title: "Cut checkout p95 latency", Status: "in_progress",
			Links: []gateway.WorkstreamTaskLink{
				{Type: "experiment", Value: "experiments/exp-000.json"},
				{Type: "experiment", Value: "experiments/exp-001.json"},
				{Type: "experiment", Value: "experiments/exp-002.json"},
				{Type: "experiment", Value: "experiments/exp-003.json"},
			},
		}},
		experiments: map[string]gateway.WorkstreamExperiments{
			"TASK-1": {Experiments: []gateway.WorkstreamExperiment{
				{ID: "EXP-000", Path: "experiments/exp-000.json", Title: "Baseline checkout", Status: "baseline"},
				{ID: "EXP-001", Path: "experiments/exp-001.json", Title: "Preload all catalogs", Status: "discarded"},
				{ID: "EXP-002", Path: "experiments/exp-002.json", Title: "Batch price lookup", Status: "kept", Rank: &rank1, CostUSD: &cost},
				{ID: "EXP-003", Path: "experiments/exp-003.json", Title: "Lazy load fonts", Status: "kept"},
			}},
		},
	}
	h := workstreamsHarness(t, fake, nil)
	h.openOrchestrator()
	h.click("Tasks")
	h.until("experiments summary", func() bool {
		return h.hasText("Best of 3") && h.hasText("Hide discarded") &&
			h.hasText("Spent $0.35") && h.hasText("EXP-001")
	})
	h.click("Hide discarded")
	h.until("discarded hidden", func() bool {
		return !h.hasText("EXP-001") && h.hasText("EXP-002") && h.hasText("EXP-000")
	})
	h.click("Hide discarded")
	h.until("discarded back", func() bool { return h.hasText("EXP-001") })
	h.shot("tasks-panel-v2-experiments")
}

func TestExperimentsSummaryNothingBeatsBaselineAndHidesSpent(t *testing.T) {
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		tasks: []gateway.WorkstreamTask{{
			ID: "TASK-1", Title: "Trim cold start", Status: "in_progress",
			Links: []gateway.WorkstreamTaskLink{
				{Type: "experiment", Value: "experiments/exp-000.json"},
				{Type: "experiment", Value: "experiments/exp-001.json"},
			},
		}},
		experiments: map[string]gateway.WorkstreamExperiments{
			"TASK-1": {Experiments: []gateway.WorkstreamExperiment{
				{ID: "EXP-000", Path: "experiments/exp-000.json", Title: "Baseline", Status: "baseline"},
				{ID: "EXP-001", Path: "experiments/exp-001.json", Title: "Bigger cache", Status: "discarded"},
			}},
		},
	}
	h := workstreamsHarness(t, fake, nil)
	h.openOrchestrator()
	h.click("Tasks")
	h.until("baseline summary", func() bool {
		return h.hasText("Nothing beats the baseline") && h.hasText("Hide discarded") && h.hasText("EXP-001")
	})
	for _, text := range h.tt.Texts() {
		if strings.HasPrefix(text, "Best of") || strings.HasPrefix(text, "Spent") {
			t.Fatalf("unexpected summary text %q", text)
		}
	}
	h.click("Hide discarded")
	h.until("discarded hidden", func() bool { return !h.hasText("EXP-001") && h.hasText("EXP-000") })
}

func TestAgentsPanelCountsLeadAndStopAllKeepsWaiting(t *testing.T) {
	w := paymentWorkstream()
	w.Agents[0].ToolMode = string(defaults.DirectOnly)
	w.Agents[0].ScriptCapable = ptr(false)
	w.Agents = append(w.Agents, gateway.WorkstreamAgent{
		SessionID: "orch-1", Title: "Payment migration lead", CreatedAt: w.CreatedAt,
	})
	gate := make(chan struct{})
	var closeGate sync.Once
	closeGateOnce := func() { closeGate.Do(func() { close(gate) }) }
	t.Cleanup(closeGateOnce)
	fake := &fakeWorkstreams{
		list:           []gateway.Workstream{w},
		interruptGates: map[string]chan struct{}{"agent-2": gate},
	}
	h := workstreamsHarness(t, fake, nil)
	h.openOrchestrator()
	h.notifyState("agent-1", "waiting_for_tool_confirmation")
	h.notifyState("agent-2", "thinking")
	h.until("counts, Lead, no Direct/Worker badges and Stop all", func() bool {
		_, stop := h.tt.AccessByRole(ui.RoleButton, "Stop all")
		return h.hasText("1 waiting · 1 working · 1 idle") && stop &&
			h.textCount("Lead") == 1 && h.textCount("Direct") == 0 &&
			h.textCount("Worker") == 0
	})
	h.settle()
	btn := stopAllIcon(t, h)
	if btn.Disabled || !btn.Focusable {
		t.Fatalf("Stop all button disabled=%v focusable=%v, want enabled and focusable", btn.Disabled, btn.Focusable)
	}
	h.shot("agents-panel-v2")
	if err := h.tt.Focus("Stop all"); err != nil {
		t.Fatal(err)
	}
	h.frame()
	if !h.tt.Focused("Stop all") {
		t.Fatal("the Stop all button did not take keyboard focus")
	}
	h.tt.Key(0, ui.KeyEnter)
	h.frame()
	h.until("stop all dialog", func() bool {
		return h.hasText("Stop all working agents?") &&
			h.hasText("1 working agent will stop: Client switch") &&
			h.hasText("Agents waiting on you stay open.")
	})
	fake.mu.Lock()
	before := slices.Clone(fake.interrupted)
	fake.mu.Unlock()
	if len(before) != 0 {
		t.Fatalf("agents interrupted before confirming: %v", before)
	}
	h.click("Stop all")
	h.until("stopping spinner", func() bool {
		_, ok := h.tt.AccessByRole(ui.RoleProgress, "Stopping…")
		return ok
	})
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Stop all"); ok {
		t.Fatal("the Stop all button is still active while stopping")
	}
	h.until("the interrupt started", func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.interrupted) == 1
	})
	spin, _ := h.tt.AccessByRole(ui.RoleProgress, "Stopping…")
	h.tt.ClickAt(ui.Point{X: spin.Bounds.X + spin.Bounds.W/2, Y: spin.Bounds.Y + spin.Bounds.H/2})
	h.frame()
	if h.hasText("Stop all working agents?") {
		t.Fatal("the confirm dialog reopened while stopping")
	}
	fake.mu.Lock()
	attempts := len(fake.interrupted)
	fake.mu.Unlock()
	if attempts != 1 {
		t.Fatalf("Stop all interrupted %d times while stopping, want 1", attempts)
	}
	closeGateOnce()
	h.until("working agent stopped", func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return slices.Contains(fake.interrupted, "ws-1/agent-2")
	})
	h.frame()
	fake.mu.Lock()
	got := slices.Clone(fake.interrupted)
	fake.mu.Unlock()
	if slices.Contains(got, "ws-1/agent-1") || slices.Contains(got, "ws-1/orch-1") {
		t.Fatalf("waiting or lead agent interrupted: %v", got)
	}
	h.until("stopped notice", func() bool { return h.hasText("Stopped 1 agent.") })
	if h.hasText("Stop all working agents?") {
		t.Fatal("stop all dialog stayed open")
	}
}

func TestAgentsPanelStopAllListsFailuresAndDisablesWhenIdle(t *testing.T) {
	sc := workstreamsScenario()
	sc.Sessions = append(sc.Sessions, fakedaemon.SessionSpec{
		Title: "Telemetry pipeline", Cwd: "/Users/dev/pay-worktrees/telemetry",
		Messages: []fakedaemon.Message{{Role: "user", Text: "go"}},
		Extra:    map[string]any{"sessionId": "agent-4", "tags": []map[string]any{workstreamTag("ws-1", sessions.WorkstreamAgent, "orch-1")}},
	})
	w := paymentWorkstream()
	w.Agents = append(w.Agents, gateway.WorkstreamAgent{
		SessionID: "agent-4", Title: "Telemetry pipeline", Branch: "droi/telemetry", CreatedAt: w.CreatedAt,
	})
	fake := &fakeWorkstreams{
		list:          []gateway.Workstream{w},
		interruptFail: map[string]error{"agent-2": errors.New("daemon lost")},
	}
	h := workstreamsHarnessOf(t, sc, fake, nil)
	h.openOrchestrator()
	h.notifyState("agent-1", "waiting_for_tool_confirmation")
	h.notifyState("agent-2", "thinking")
	h.notifyState("agent-4", "thinking")
	h.until("two working agents", func() bool {
		return h.hasText("1 waiting · 2 working") && h.finds("Stop all")
	})
	h.click("Stop all")
	h.until("stop all lists both workers", func() bool {
		return h.hasText("2 working agents will stop: Client switch, Telemetry pipeline") &&
			h.hasText("Agents waiting on you stay open.")
	})
	h.click("Stop all")
	h.until("failed interrupt reported", func() bool {
		return h.hasText("Could not stop: Client switch")
	})
	fake.mu.Lock()
	got := slices.Clone(fake.interrupted)
	fake.mu.Unlock()
	if !slices.Contains(got, "ws-1/agent-2") || !slices.Contains(got, "ws-1/agent-4") {
		t.Fatalf("working agents not both attempted: %v", got)
	}
	if slices.Contains(got, "ws-1/agent-1") {
		t.Fatalf("waiting agent interrupted: %v", got)
	}

	// With no working agents the Stop all button is disabled and does nothing.
	h.notifyState("agent-1", "idle")
	h.notifyState("agent-2", "idle")
	h.notifyState("agent-4", "idle")
	h.until("all idle", func() bool {
		if !h.hasText("3 idle") || h.hasText("working") {
			return false
		}
		btn, ok := h.tt.AccessByRole(ui.RoleButton, "Stop all")
		return ok && btn.Disabled
	})
	btn := stopAllIcon(t, h)
	if !btn.Disabled {
		t.Fatal("Stop all is enabled with no working agents")
	}
	if btn.Focusable {
		t.Fatal("disabled Stop all is still focusable")
	}
	center := ui.Point{X: btn.Bounds.X + btn.Bounds.W/2, Y: btn.Bounds.Y + btn.Bounds.H/2}
	h.tt.MoveTo(center)
	h.tt.Advance(time.Second)
	h.frame()
	if got := h.tt.Cursor(); got != s.CursorDefault {
		t.Fatalf("disabled Stop all cursor = %v, want default", got)
	}
	h.tt.ClickAt(center)
	h.frame()
	if h.hasText("Stop all working agents?") {
		t.Fatal("dialog opened with no working agents")
	}
}

// The Stop all icon button's right edge lines up with the agent rows, and
// the counts keep clear of it at the narrowest panel width and in the
// narrow-window drawer.
func TestAgentsPanelStopAllIconAlignsAndFitsNarrowPanel(t *testing.T) {
	w := paymentWorkstream()
	fake := &fakeWorkstreams{list: []gateway.Workstream{w}}
	h := workstreamsHarness(t, fake, func(cfg *Config) { prefs.WorkstreamPane.Set(cfg.Prefs, 300) })
	h.openOrchestrator()
	h.notifyState("agent-1", "waiting_for_tool_confirmation")
	h.notifyState("agent-2", "thinking")
	const counts = "1 waiting · 1 working"
	check := func(where string) {
		t.Helper()
		h.until(where+" counts and Stop all", func() bool {
			_, stop := h.tt.AccessByRole(ui.RoleButton, "Stop all")
			return h.hasText(counts) && stop
		})
		btn := stopAllIcon(t, h)
		count, ok := h.tt.Find(counts)
		if !ok {
			t.Fatalf("%s: no counts text", where)
		}
		if count.X+count.W > btn.Bounds.X+0.5 {
			t.Fatalf("%s: counts %+v overlap the Stop all button %+v", where, count, btn.Bounds)
		}
		row, ok := h.tt.AccessByRole(ui.RoleListItem, "Client switch, Working")
		if !ok {
			t.Fatalf("%s: no working agent row", where)
		}
		right := btn.Bounds.X + btn.Bounds.W
		rowRight := row.Bounds.X + row.Bounds.W
		if d := right - rowRight; d < -0.5 || d > 0.5 {
			t.Fatalf("%s: Stop all right edge %.1f, agent row right edge %.1f", where, right, rowRight)
		}
	}
	check("300px panel")

	h.tt.Resize(312, 700)
	h.frame()
	h.until("the Show panel button", func() bool { return h.finds("Show panel") })
	h.click("Show panel")
	h.until("the drawer", func() bool { return h.finds("Workstream panel") && h.hasText(counts) })
	check("narrow drawer")
}

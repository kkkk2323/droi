package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/internal/activity"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
)

func (h *harness) textCount(text string) int {
	n := 0
	for _, s := range h.tt.Texts() {
		if s == text {
			n++
		}
	}
	return n
}

// indexOf is the place of the first text on screen equal to text, -1 for
// none.
func (h *harness) indexOfText(text string) int {
	for i, s := range h.tt.Texts() {
		if s == text {
			return i
		}
	}
	return -1
}

// tabMenu chooses item from the menu of the tab of an agent titled title,
// which it finds by the tab's close button.
func (h *harness) tabMenu(title, item string) {
	h.t.Helper()
	r, ok := h.tt.Find("Close " + title)
	if !ok {
		h.t.Fatalf("no tab %q in %q", title, h.tt.Texts())
	}
	h.tt.RightClickAt(ui.Point{X: r.X - r.W/2, Y: r.Y + r.H/2})
	h.frame()
	if err := h.tt.ChooseMenuItem(item); err != nil {
		h.t.Fatal(err)
	}
	h.frame()
}

// openOrchestrator opens the page of Workstream ws-1.
func (h *harness) openOrchestrator() {
	h.t.Helper()
	h.until("the Session list", func() bool { return h.hasText("Payment migration lead") })
	h.a.Go(Route{Name: "session", SessionID: "orch-1"})
	h.until("the page", func() bool { return h.finds("Workstream tabs") })
}

// The sidebar lists a Workstream in a group of its own above the Workspaces,
// once, without its agents, under a title that starts another.
func TestTheSidebarListsWorkstreamsAboveTheWorkspaces(t *testing.T) {
	fake := &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}
	h := workstreamsHarness(t, fake, nil)
	h.until("the Session list", func() bool { return h.hasText("Fix the login race") && h.hasText("Payment migration lead") })
	if h.hasText("gRPC endpoints") || h.hasText("Client switch") {
		t.Fatalf("an agent is in the sidebar: %q", h.tt.Texts())
	}
	// A row is its name and its text.
	if n := h.textCount("Payment migration lead"); n != 2 {
		t.Fatalf("the orchestrator shows %d times: %q", n, h.tt.Texts())
	}
	for _, want := range []string{"Workstreams", "Beta", "New Workstream"} {
		if !h.hasText(want) && !h.finds(want) {
			t.Errorf("no %q in %q", want, h.tt.Texts())
		}
	}
	if !(h.indexOfText("Workstreams") < h.indexOfText("Payment migration lead") && h.indexOfText("Payment migration lead") < h.indexOfText("acme-web")) {
		t.Fatalf("the Workstreams are not above the Workspaces: %q", h.tt.Texts())
	}
	if h.finds("Workstreams, 1 waiting on you") {
		t.Fatal("the old top row is still there")
	}
}

// Settings' "Show Workstreams", off, takes the Workstreams group out of the
// sidebar, orchestrators included, and leaves the Workstreams as they are;
// on again, the group is back.
func TestShowWorkstreamsOffHidesTheGroup(t *testing.T) {
	fake := &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}
	h := workstreamsHarness(t, fake, nil)
	h.until("the Session list", func() bool { return h.hasText("Fix the login race") && h.hasText("Payment migration lead") })

	h.openSettingsTab("general")
	h.clickSwitch("Show Workstreams", func() bool { return !prefs.ShowWorkstreams.Get(h.a.prefs) })
	h.a.Go(Route{Name: "home"})
	h.until("the Session list", func() bool { return h.hasText("Fix the login race") })
	h.settle()
	for _, gone := range []string{"Workstreams", "Payment migration lead", "New Workstream"} {
		if h.hasText(gone) || h.finds(gone) {
			t.Errorf("%q is still in the sidebar: %q", gone, h.tt.Texts())
		}
	}
	if len(h.a.workstreams.list) != 1 {
		t.Fatalf("hiding the group changed the Workstreams: %v", h.a.workstreams.list)
	}

	h.openSettingsTab("general")
	h.clickSwitch("Show Workstreams", func() bool { return prefs.ShowWorkstreams.Get(h.a.prefs) })
	h.a.Go(Route{Name: "home"})
	h.until("the group again", func() bool { return h.hasText("Payment migration lead") && h.finds("New Workstream") })
}

// A Workstream's row says how many of its agents wait on the user or work.
func TestAWorkstreamRowSaysWhatItsAgentsDo(t *testing.T) {
	h := workstreamsHarness(t, &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
	h.until("the records", func() bool { return h.hasText("Payment migration lead") && h.a.workstreams.list != nil })
	h.notifyState("agent-1", "waiting_for_tool_confirmation")
	h.until("the waiting count", func() bool { return h.shows("1 waiting on you") })
	h.notifyState("agent-1", "idle")
	h.notifyState("agent-2", "thinking")
	h.until("the working count", func() bool { return h.shows("1 agent working") && !h.shows("1 waiting on you") })
	h.notifyState("agent-2", "idle")
	h.until("nothing said", func() bool { return !h.shows("1 agent working") })
	// Its own state wins.
	h.notifyState("agent-2", "thinking")
	h.until("the agent counted", func() bool { return h.shows("1 agent working") })
	h.notifyState("orch-1", "thinking")
	h.until("the orchestrator working itself", func() bool { return h.shows("Working") && !h.shows("1 agent working") })
}

// With no Workstream the group offers to start one, and so does its title.
func TestAnEmptyWorkstreamsGroupOffersTheFirst(t *testing.T) {
	h := workstreamsHarness(t, &fakeWorkstreams{}, func(cfg *Config) {})
	h.a.workstreams.setList([]gateway.Workstream{})
	sc := fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Fix the login race", Cwd: "/Users/dev/acme-web", Messages: []fakedaemon.Message{{Role: "user", Text: "Go on"}}}}}
	h = workstreamsHarnessOf(t, sc, &fakeWorkstreams{}, nil)
	h.until("the Session list", func() bool { return h.hasText("Fix the login race") })
	if !h.hasText("Beta") {
		t.Fatalf("no Workstreams title: %q", h.tt.Texts())
	}
	h.click("New Workstream")
	h.until("the dialog", func() bool { return h.finds("Workstream name") && h.finds("Choose a workspace") })
}

func TestWorkstreamLabelsAreWorkstreamsInChinese(t *testing.T) {
	h := workstreamsHarness(t, &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, func(cfg *Config) { prefs.Language.Set(cfg.Prefs, string(l10n.Chinese)) })
	t.Cleanup(func() { l10n.Set("", "") })
	h.until("the Session list", func() bool { return h.hasText("Payment migration lead") })
	h.notifyState("agent-1", "waiting_for_tool_confirmation")
	h.until("the row's status", func() bool { return h.shows("1 个等你处理") })
	if !h.shows("Workstreams") || !h.shows("新建 Workstream") && !h.finds("新建 Workstream") {
		t.Fatalf("the title is not Workstreams: %q", h.tt.Texts())
	}
	h.notifyState("agent-1", "idle")
	h.notifyState("agent-2", "thinking")
	h.until("the working status", func() bool { return h.shows("1 个 Agent 运行中") })
}

// Search finds no agent, by title or by what it says; an orchestrator stays.
func TestSearchLeavesWorkstreamAgentsOut(t *testing.T) {
	agent := sessions.Summary{SessionID: "agent-1", Title: "gRPC endpoints", Tags: []sessions.Tag{{Name: sessions.WorkstreamTag, Metadata: map[string]string{"workstreamId": "ws-1", "role": "agent"}}}}
	lead := sessions.Summary{SessionID: "orch-1", Title: "gRPC lead", Tags: []sessions.Tag{{Name: sessions.WorkstreamTag, Metadata: map[string]string{"workstreamId": "ws-1", "role": "orchestrator"}}}}
	listed := []sessions.Summary{agent, lead}
	if hits := titleHits(listed, "grpc"); len(hits) != 1 || hits[0].sessionID != "orch-1" {
		t.Fatalf("title hits %+v", hits)
	}
	res := &protocol.SearchSessionsResult{Sessions: []protocol.DaemonSearchSessionsSessionResult{{SessionID: "agent-1", Title: "gRPC endpoints"}, {SessionID: "orch-1", Title: "gRPC lead"}}}
	if hits := contentHits(res, listed); len(hits) != 1 || hits[0].sessionID != "orch-1" {
		t.Fatalf("content hits %+v", hits)
	}
}

// An agent this window has not loaded waits on a permission request, which
// its working state tells, or on a question, which only the Daemon's count
// of its prompts tells.
func TestHowAWorkstreamAgentWaits(t *testing.T) {
	a := &App{}
	a.workstreams.busy = map[string]activity.Activity{"asks": activity.NeedsInput, "asked": activity.NeedsInput, "works": activity.Working}
	a.workstreams.pending = map[string]pendingPrompts{"asked": {questions: 1}, "idle-asked": {questions: 1}, "works": {questions: 1}}
	type want struct {
		how      string
		fromList bool
	}
	for id, w := range map[string]want{
		"asks": {waitsApproval, false}, "asked": {waitsQuestion, true}, "idle-asked": {waitsQuestion, true}, "works": {}, "rests": {},
	} {
		if how, fromList := a.waitsOn(id); how != w.how || fromList != w.fromList {
			t.Errorf("%s waits on %q (from the list: %v), want %q (%v)", id, how, fromList, w.how, w.fromList)
		}
	}
}

// An orchestrator's page shows the agents in a side panel, grouped, each
// with what it does and no old report; the archived ones stay folded.
func TestAnOrchestratorPageListsItsAgentsInASidePanel(t *testing.T) {
	h := workstreamsHarness(t, &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
	h.openOrchestrator()
	h.notifyState("agent-1", "waiting_for_tool_confirmation")
	h.notifyState("agent-2", "thinking")
	h.until("the groups", func() bool {
		return h.hasText("Waiting on you") && h.hasText("Working") && h.finds("gRPC endpoints, Needs your approval")
	})
	if !h.finds("Client switch, Working") {
		t.Fatalf("no working row: %q", h.tt.Texts())
	}
	if h.hasText("Finished") || h.hasText("Idle") {
		t.Fatalf("an old report, or an empty group: %q", h.tt.Texts())
	}
	if h.hasText("Old cleanup") {
		t.Fatal("an archived agent shows before its group is opened")
	}
	h.click("Archived")
	h.until("the archived agent", func() bool { return h.finds("Old cleanup, Archived") })
	h.shot("workstream-panel")
	h.notifyState("agent-1", "idle")
	h.notifyState("agent-2", "idle")
	h.until("the idle group", func() bool {
		return h.hasText("Idle") && h.finds("gRPC endpoints, Idle") && h.finds("Client switch, Idle")
	})
	if h.hasText("Finished") {
		t.Fatalf("an idle agent shows its report: %q", h.tt.Texts())
	}
}

// A working agent never shows the report it made before the orchestrator
// gave it new work.
func TestAWorkingAgentDoesNotShowItsOldReport(t *testing.T) {
	w := paymentWorkstream()
	w.Agents[0].Awaiting = true
	h := workstreamsHarness(t, &fakeWorkstreams{list: []gateway.Workstream{w}}, nil)
	h.openOrchestrator()
	h.notifyState("agent-1", "thinking")
	h.until("the row", func() bool { return h.finds("gRPC endpoints, Working") })
	for _, s := range h.tt.Texts() {
		if strings.Contains(s, "Finished") || strings.Contains(s, "5m") {
			t.Fatalf("the old report shows in %q", h.tt.Texts())
		}
	}
}

// A click on an agent opens its Session in a tab of the page, where the
// composer talks to the agent; closing the tab goes back.
func TestAnAgentOpensInATabOfTheOrchestratorPage(t *testing.T) {
	h := workstreamsHarness(t, &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
	h.openOrchestrator()
	h.until("the agent's row", func() bool { return h.finds("gRPC endpoints, Idle") })
	h.click("gRPC endpoints, Idle")
	h.until("the tab", func() bool { return h.finds("Close gRPC endpoints") })
	if r := h.a.Route(); r.SessionID != "orch-1" {
		t.Fatalf("left the page: %+v", r)
	}
	st := h.a.wsState("ws-1")
	if st.Active != "agent-1" || len(st.Tabs) != 1 {
		t.Fatalf("state %+v", st)
	}
	h.until("the agent's Session", func() bool {
		return h.a.loaded("agent-1") && h.a.view("agent-1").workstreamPlaceholder() == "Message this agent…"
	})
	if h.finds("Orchestrator") {
		t.Fatal("the orchestrator's mark is on an agent's composer")
	}
	h.shot("workstream-agent-tab")
	h.click("Close gRPC endpoints")
	h.until("the orchestrator back", func() bool {
		return h.a.view("orch-1").workstreamPlaceholder() == "Message the orchestrator…" && h.finds("Message composer")
	})
	if h.finds("Orchestrator") {
		t.Fatal("the orchestrator's mark is on the orchestrator's composer")
	}
	if st := h.a.wsState("ws-1"); st.Active != "" || len(st.Tabs) != 0 {
		t.Fatalf("state %+v", st)
	}
}

// The orchestrator's composer has no Orchestrator mark, and keeps its
// attachments, model and effort, Spec, autonomy, tools and send controls.
func TestTheOrchestratorsComposerHasNoOrchestratorMark(t *testing.T) {
	h := workstreamsHarness(t, &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
	h.openOrchestrator()
	h.until("the composer", func() bool { return h.finds("Message composer") })
	h.settle()
	if h.finds("Orchestrator") {
		t.Fatalf("the Orchestrator mark is on the composer: %q", h.tt.Texts())
	}
	for _, s := range h.tt.Texts() {
		if s == "Orchestrator" {
			t.Fatalf("the Orchestrator mark is on the composer: %q", h.tt.Texts())
		}
	}
	for _, label := range []string{"Add image", "Model and reasoning effort", "Spec mode", "Autonomy: Low autonomy", "Skills and MCP servers", "Send"} {
		if !h.finds(label) {
			t.Errorf("no %q in %q", label, h.tt.Texts())
		}
	}
}

// An agent's Session opened from anywhere is its Workstream's tab.
func TestAnAgentSessionOpenedFromElsewhereIsATab(t *testing.T) {
	h := workstreamsHarness(t, &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
	h.until("the Session list", func() bool { return h.hasText("Payment migration lead") })
	h.a.Go(Route{Name: "session", SessionID: "agent-2"})
	if r := h.a.Route(); r.SessionID != "orch-1" {
		t.Fatalf("went to %+v", r)
	}
	h.until("the tab", func() bool { return h.finds("Close Client switch") })
	if st := h.a.wsState("ws-1"); st.Active != "agent-2" {
		t.Fatalf("state %+v", st)
	}
}

// The tabs close one by one, to the right of one, or all.
func TestAgentTabsClose(t *testing.T) {
	h := workstreamsHarness(t, &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
	h.openOrchestrator()
	h.until("the rows", func() bool { return h.finds("gRPC endpoints, Idle") && h.finds("Client switch, Idle") })
	h.click("gRPC endpoints, Idle")
	h.click("Client switch, Idle")
	h.until("both tabs", func() bool { return h.finds("Close gRPC endpoints") && h.finds("Close Client switch") })
	if st := h.a.wsState("ws-1"); len(st.Tabs) != 2 || st.Active != "agent-2" {
		t.Fatalf("state %+v", st)
	}
	// Hide the side panel so both tabs stand side by side at readable width.
	h.click("Hide panel")
	h.until("the panel gone", func() bool { return h.finds("Show panel") })
	// The first tab's menu closes what is to its right.
	h.tabMenu("gRPC endpoints", "Close tabs to the right")
	h.until("one tab", func() bool { return len(h.a.wsState("ws-1").Tabs) == 1 })
	if st := h.a.wsState("ws-1"); st.Tabs[0] != "agent-1" || st.Active != "agent-1" {
		t.Fatalf("state %+v", st)
	}
	h.tabMenu("gRPC endpoints", "Close all")
	h.until("no tabs", func() bool { return len(h.a.wsState("ws-1").Tabs) == 0 && h.a.wsState("ws-1").Active == "" })
}

// The tabs, and the panel put away, are kept: a new App on the same
// preferences finds them as they were.
func TestTabsAndThePanelAreKept(t *testing.T) {
	h := workstreamsHarness(t, &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
	h.openOrchestrator()
	h.until("the row", func() bool { return h.finds("gRPC endpoints, Idle") })
	h.click("gRPC endpoints, Idle")
	h.click("Hide panel")
	h.until("the panel gone", func() bool { return h.finds("Show panel") && !h.finds("Workstream panel") })
	st := h.a.wsState("ws-1")
	if !st.Closed || st.Active != "agent-1" {
		t.Fatalf("state %+v", st)
	}
	fresh := &App{prefs: h.a.prefs}
	if got := fresh.wsState("ws-1"); !got.Closed || got.Active != "agent-1" || len(got.Tabs) != 1 {
		t.Fatalf("not kept: %+v", got)
	}
	h.click("Show panel")
	h.until("the panel back", func() bool { return h.finds("Workstream panel") })
}

// The orchestrator's page asks the user to look at the agent that waits, and
// counts the agents at work while the panel is out of sight.
func TestTheOrchestratorPageNotesWhatWaitsAndWorks(t *testing.T) {
	h := workstreamsHarness(t, &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
	h.openOrchestrator()
	h.until("the composer", func() bool { return h.finds("Message composer") })
	if h.finds("Orchestrator") {
		t.Fatal("the Orchestrator mark is on the composer")
	}
	if h.finds("View Agent") {
		t.Fatal("an attention card before anything waits")
	}
	h.notifyState("agent-1", "waiting_for_tool_confirmation")
	h.until("the card", func() bool { return h.finds("View Agent") && h.finds("Needs your attention") })
	h.shot("workstream-attention")
	h.click("View Agent")
	h.until("the agent's tab", func() bool { return h.a.wsState("ws-1").Active == "agent-1" })
	// The agent's Session must be loaded to hear of the change: a change
	// sent before is the Daemon's to report when it loads.
	h.until("the agent's Session loaded", func() bool { return h.a.loaded("agent-1") })
	h.a.showTab("ws-1", "")
	h.notifyState("agent-1", "idle")
	h.notifyState("agent-2", "thinking")
	// The panel lists them: no count over the composer, only the sidebar's.
	h.until("agent working, the other at rest", func() bool { return h.finds("Client switch, Working") && !h.finds("View Agent") })
	if h.textCount("1 agent working") != 1 {
		t.Fatalf("the count shows with the panel open: %q", h.tt.Texts())
	}
	h.click("Hide panel")
	h.until("the count", func() bool { return h.textCount("1 agent working") == 2 })
	h.shot("workstream-working")
	// The sidebar's row has the same words: the button is the one that ends
	// the composer's top edge, at the right.
	box, ok := h.tt.Find("Message composer")
	if !ok {
		t.Fatalf("no composer: %q", h.tt.Texts())
	}
	h.tt.ClickAt(ui.Point{X: box.X + box.W - 70, Y: box.Y - 20})
	h.frame()
	h.until("the panel", func() bool { return h.finds("Workstream panel") })
}

// A started Workstream with no message yet greets its user.
func TestAnEmptyOrchestratorShowsTheWelcome(t *testing.T) {
	sc := workstreamsScenario()
	sc.Sessions[1].Messages = nil
	h := workstreamsHarnessOf(t, sc, &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
	h.openOrchestrator()
	h.until("the welcome", func() bool { return h.hasText("Welcome to your workstream!") })
	for _, want := range []string{"Working directory", "/Users/dev/pay", "How this workstream works", "Agents work on their own", "Shared notes and plans"} {
		if !h.hasText(want) {
			t.Errorf("no %q in %q", want, h.tt.Texts())
		}
	}
	h.shot("workstream-welcome")
	h.click("Hide panel")
	h.until("the panel gone", func() bool { return h.finds("Show panel") })
	h.click("Files")
	h.until("the panel on Files", func() bool { return h.finds("Workstream panel") && h.finds("Search files") })
}

// The dialog starts a Workstream from a name and a folder: Enter does, and no
// goal is asked; the models can be adjusted but default to empty fallbacks.
func TestStartingAWorkstreamFromTheDialog(t *testing.T) {
	fake := &fakeWorkstreams{made: gateway.WorkstreamCreated{WorkstreamID: "ws-2", OrchestratorID: "orch-1"}}
	h := workstreamsHarness(t, fake, nil)
	h.until("the Session list", func() bool { return h.hasText("Payment migration lead") })
	h.click("New Workstream")
	h.until("the dialog", func() bool { return h.finds("Workstream name") })
	if h.hasText("Goal") {
		t.Fatal("the dialog asks Goal")
	}
	for _, want := range []string{"Orchestrator model", "Agent model"} {
		if !h.finds(want) {
			t.Fatalf("the dialog has no %q", want)
		}
	}
	h.shot("workstream-new")
	start := h.finds("Start")
	if !start {
		t.Fatal("no Start")
	}
	h.click("Workstream name")
	h.tt.Type("Payment migration")
	h.frame()
	h.tt.Key(0, ui.KeyEnter)
	h.until("the orchestrator's page", func() bool { return h.a.Route().Name == "session" && h.a.Route().SessionID == "orch-1" })
	created, _, _ := fake.calls()
	if len(created) != 1 || created[0].Title != "Payment migration" || created[0].Goal != "" || created[0].Workspace == "" ||
		created[0].Model != "" || created[0].ReasoningEffort != "" || created[0].AgentModel != "" || created[0].AgentReasoningEffort != "" {
		t.Fatalf("created %+v", created)
	}
	if h.a.workstreams.newOpenSig.Peek() {
		t.Fatal("the dialog stays")
	}
}

// A name over 120 characters is cut, and an empty one does not start.
func TestTheDialogKeepsTheNameShortAndNeedsOne(t *testing.T) {
	fake := &fakeWorkstreams{made: gateway.WorkstreamCreated{WorkstreamID: "ws-2", OrchestratorID: "orch-1"}}
	h := workstreamsHarness(t, fake, nil)
	h.until("the Session list", func() bool { return h.hasText("Payment migration lead") })
	h.a.openNewWorkstream()
	h.frame()
	h.a.startWorkstream()
	if h.a.workstreams.form.errSig.Peek().msg == "" {
		t.Fatal("an empty name started")
	}
	h.a.workstreams.form.nameSig.Set(strings.Repeat("é", 150))
	h.frame()
	h.frame()
	if n := len([]rune(h.a.workstreams.form.nameSig.Peek())); n != workstreamNameMax {
		t.Fatalf("name of %d characters", n)
	}
	if created, _, _ := fake.calls(); len(created) != 0 {
		t.Fatalf("created %+v", created)
	}
}

// Archiving is asked from the orchestrator's menu, and its dialog archives.
func TestArchivingAWorkstreamFromItsMenu(t *testing.T) {
	fake := &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}, kept: []string{"/Users/dev/pay-worktrees/grpc"}}
	h := workstreamsHarness(t, fake, nil)
	h.openOrchestrator()
	h.click("Workstream menu")
	h.until("the menu", func() bool { return h.finds("Archive Workstream…") })
	h.click("Archive Workstream…")
	h.until("the dialog", func() bool { return h.finds("Archive Workstream") && h.hasText("Its agents stop and are archived") })
	h.click("Archive Workstream")
	h.until("archived", func() bool { _, _, archived := fake.calls(); return len(archived) == 1 && archived[0] == "ws-1" })
	if h.a.workstreams.archiveForSig.Peek() != "" {
		t.Fatal("the dialog stays")
	}
}

// Settings change the agents' model through the Host, and rename through the
// orchestrator's Session.
func TestWorkstreamSettingsSaveTheAgentModel(t *testing.T) {
	fake := &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}
	h := workstreamsHarness(t, fake, nil)
	h.openOrchestrator()
	h.click("Workstream settings")
	h.until("the dialog", func() bool { return h.hasText("Models") && h.hasText("Inherit") })
	h.shot("workstream-settings")
	h.a.saveAgentModel("ws-1", "claude-sonnet-5-5", "")
	h.until("saved", func() bool {
		_, settings, _ := fake.calls()
		return len(settings) == 1 && settings[0].AgentModel == "claude-sonnet-5-5"
	})
}

// Many open agent tabs stay readable in a scrollable strip without shrinking
// the orchestrator tab or pushing the bar's action buttons off-screen.
func TestAgentTabsScrollHorizontallyWhenOverflowing(t *testing.T) {
	sc := workstreamsScenario()
	w := paymentWorkstream()
	for i := 4; i <= 7; i++ {
		id := fmt.Sprintf("agent-%d", i)
		title := fmt.Sprintf("Worker %d", i)
		sc.Sessions = append(sc.Sessions, fakedaemon.SessionSpec{
			Title: title, Cwd: "/Users/dev/pay", Messages: []fakedaemon.Message{{Role: "user", Text: "hi"}},
			Extra: map[string]any{"sessionId": id, "tags": []map[string]any{workstreamTag("ws-1", sessions.WorkstreamAgent, "orch-1")}},
		})
		w.Agents = append(w.Agents, gateway.WorkstreamAgent{SessionID: id, Title: title, CreatedAt: w.CreatedAt})
	}
	h := workstreamsHarnessOf(t, sc, &fakeWorkstreams{list: []gateway.Workstream{w}}, nil)
	h.openOrchestrator()
	h.until("agent rows", func() bool { return h.finds("Worker 7, Idle") })
	for _, id := range []string{"agent-1", "agent-2", "agent-4", "agent-5", "agent-6", "agent-7"} {
		h.a.openAgent("ws-1", id)
		h.frame()
	}
	h.settle()
	orch, ok := h.tt.Find("Payment migration lead")
	if !ok || orch.W < 100 {
		t.Fatalf("orchestrator tab missing or crushed: %+v", orch)
	}
	settingsBtn, ok := h.tt.Find("Workstream settings")
	if !ok || settingsBtn.X+settingsBtn.W > refW {
		t.Fatalf("settings button pushed out of view: %+v", settingsBtn)
	}
	lastTab, ok := h.tt.Find("Close Worker 7")
	if !ok || lastTab.W == 0 {
		t.Fatalf("scrolled active tab close button not visible: %+v", lastTab)
	}
}

// Sidebar rows allow inline renaming via context menu (Enter saves, Escape
// cancels) and inline symbol picking without breaking row navigation.
func TestSidebarWorkstreamRenameAndInlineSymbolPicker(t *testing.T) {
	fake := &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}
	h := workstreamsHarness(t, fake, nil)
	h.until("the Session list", func() bool { return h.hasText("Payment migration lead") })

	// Inline symbol picker on the row's icon button.
	h.click("Change symbol for Payment migration lead")
	h.until("the symbol grid", func() bool { return h.finds("Workstream symbol: target") })
	h.click("Workstream symbol: target")
	h.until("the symbol edit", func() bool {
		for _, e := range fake.edited() {
			if e.Symbol != nil && *e.Symbol == "target" && e.Title == nil {
				return true
			}
		}
		return false
	})

	// Escape cancels inline rename without sending an edit.
	if err := h.tt.RightClick("Payment migration lead"); err != nil {
		t.Fatal(err)
	}
	h.frame()
	if err := h.tt.ChooseMenuItem("Rename"); err != nil {
		t.Fatal(err)
	}
	h.frame()
	h.until("rename input", func() bool { return h.finds("Workstream name") })
	h.tt.Key(0, ui.KeyEscape)
	h.frame()
	if h.finds("Workstream name") {
		t.Fatal("rename input stayed after Escape")
	}

	// Enter commits inline rename.
	if err := h.tt.RightClick("Payment migration lead"); err != nil {
		t.Fatal(err)
	}
	h.frame()
	if err := h.tt.ChooseMenuItem("Rename"); err != nil {
		t.Fatal(err)
	}
	h.frame()
	h.replaceText("Workstream name", "Checkout v2")
	h.tt.Key(0, ui.KeyEnter)
	h.until("the name edit", func() bool {
		for _, e := range fake.edited() {
			if e.Title != nil && *e.Title == "Checkout v2" && e.Symbol == nil {
				return true
			}
		}
		return false
	})

	// Clicking the row title still navigates to the orchestrator page.
	h.click("Payment migration lead")
	h.until("the orchestrator page", func() bool { return h.finds("Workstream tabs") })
}

// Focused rows in the Agents panel navigate with ArrowUp, ArrowDown, Home and
// End while previewing the corresponding agent tab.
func TestAgentsPanelKeyboardNavigation(t *testing.T) {
	h := workstreamsHarness(t, &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}}, nil)
	h.openOrchestrator()
	h.until("rows", func() bool { return h.finds("gRPC endpoints, Idle") && h.finds("Client switch, Idle") })

	// Move keyboard focus via Tab until it lands on the first visible Agent row.
	for range 80 {
		if h.tt.Focused("Client switch, Idle") {
			break
		}
		h.tt.Key(0, ui.KeyTab)
		h.frame()
	}
	if !h.tt.Focused("Client switch, Idle") {
		t.Fatal("could not tab to first agent row")
	}

	h.tt.Key(0, ui.KeyDown)
	h.until("second agent focused and opened", func() bool {
		return h.tt.Focused("gRPC endpoints, Idle") && h.a.wsState("ws-1").Active == "agent-1"
	})
	// Focus must stay on the panel list rather than jumping to the newly opened tab's composer.
	h.settle()
	if !h.tt.Focused("gRPC endpoints, Idle") {
		t.Fatal("composer stole focus after keyboard navigation")
	}

	h.tt.Key(0, ui.KeyUp)
	h.until("first agent focused and opened", func() bool {
		return h.tt.Focused("Client switch, Idle") && h.a.wsState("ws-1").Active == "agent-2"
	})
	h.tt.Key(0, ui.KeyEnd)
	h.until("end agent", func() bool { return h.tt.Focused("gRPC endpoints, Idle") })
	h.tt.Key(0, ui.KeyHome)
	h.until("home agent", func() bool { return h.tt.Focused("Client switch, Idle") })
}

// The Goal tab shows an empty state when no plan exists, then renders
// plan.md (or promise.md fallback) from the shared folder.
func TestGoalTabShowsPlanMarkdownAndEmptyState(t *testing.T) {
	dir := t.TempDir()
	w := paymentWorkstream()
	w.SharedFolder = dir
	clock := &movedClock{}
	openedCh := make(chan string, 1)
	h := workstreamsHarness(t, &fakeWorkstreams{list: []gateway.Workstream{w}}, func(cfg *Config) {
		cfg.Now = clock.now
		cfg.OpenPath = func(p string) error { openedCh <- p; return nil }
	})
	h.openOrchestrator()
	h.click("Goal")
	h.until("empty state", func() bool { return h.hasText("No plan yet") })

	planPath := filepath.Join(dir, "plan.md")
	if err := os.WriteFile(planPath, []byte("# Migration Plan\n\n- Step one\n- Step two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	clock.move(2 * time.Second)
	h.tt.Advance(2 * time.Second)
	h.until("plan rendered", func() bool {
		return h.hasText("plan.md") && h.hasText("Migration Plan") && h.hasText("Step one")
	})

	h.click("Open plan.md")
	select {
	case got := <-openedCh:
		if got != planPath {
			t.Fatalf("opened = %q, want %q", got, planPath)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for OpenPath(%q)", planPath)
	}

	// Removing plan.md falls back to promise.md when present.
	if err := os.Remove(planPath); err != nil {
		t.Fatal(err)
	}
	promisePath := filepath.Join(dir, "promise.md")
	if err := os.WriteFile(promisePath, []byte("## Promise\n\nAll tests stay green.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	clock.move(2 * time.Second)
	h.tt.Advance(2 * time.Second)
	h.until("promise rendered", func() bool {
		return h.hasText("promise.md") && h.hasText("All tests stay green.")
	})
}

// §5.1: Agent tabs clip inside their scrollable strip and never overlap the
// right-side action buttons even when subagent and git controls narrow the bar.
func TestAgentTabsClipAndNeverOverlapRightToolbar(t *testing.T) {
	sc := workstreamsScenario()
	sc.Sessions = append(sc.Sessions,
		fakedaemon.SessionSpec{
			Title: "Orch subagent task", Cwd: "/Users/dev/pay", Messages: []fakedaemon.Message{{Role: "user", Text: "hi"}},
			Extra: map[string]any{
				"sessionId": "sub-orch-1",
				"subagent": map[string]any{
					"callingSessionId": "orch-1", "callingToolUseId": "toolu_osub1",
					"subagentType": "worker", "description": "Orch subagent task", "status": "completed",
				},
			},
		},
		fakedaemon.SessionSpec{
			Title: "Subagent task", Cwd: "/Users/dev/pay", Messages: []fakedaemon.Message{{Role: "user", Text: "hi"}},
			Extra: map[string]any{
				"sessionId": "sub-1",
				"subagent": map[string]any{
					"callingSessionId": "agent-7", "callingToolUseId": "toolu_sub1",
					"subagentType": "worker", "description": "Subagent task", "status": "completed",
				},
			},
		},
	)
	w := paymentWorkstream()
	for i := 4; i <= 7; i++ {
		id := fmt.Sprintf("agent-%d", i)
		title := fmt.Sprintf("Very long worker tab %d", i)
		sc.Sessions = append(sc.Sessions, fakedaemon.SessionSpec{
			Title: title, Cwd: "/Users/dev/pay", Messages: []fakedaemon.Message{{Role: "user", Text: "hi"}},
			Extra: map[string]any{"sessionId": id, "tags": []map[string]any{workstreamTag("ws-1", sessions.WorkstreamAgent, "orch-1")}},
		})
		w.Agents = append(w.Agents, gateway.WorkstreamAgent{SessionID: id, Title: title, CreatedAt: w.CreatedAt})
	}
	h := workstreamsHarnessOf(t, sc, &fakeWorkstreams{list: []gateway.Workstream{w}}, nil)
	h.openOrchestrator()
	h.until("agent rows", func() bool { return h.finds("Very long worker tab 7, Idle") })
	for _, id := range []string{"agent-1", "agent-2", "agent-4", "agent-5", "agent-6", "agent-7"} {
		h.a.openAgent("ws-1", id)
		h.frame()
	}
	h.settle()
	subBtn, ok := h.tt.Find("1 subagent")
	if !ok {
		t.Fatalf("expected subagent toolbar button, got none")
	}
	tabList, ok := h.tt.Find("Workstream tabs")
	if !ok {
		t.Fatalf("expected Workstream tabs")
	}
	if tabList.X+tabList.W > subBtn.X+1 {
		t.Fatalf("tabList (%+v) overlaps subagent toolbar button (%+v)", tabList, subBtn)
	}
	if !h.finds("Orchestrator subagents") {
		t.Fatalf("expected top-level Orchestrator subagents group in panel")
	}
	h.shot("workstream-tabs-clipped")
}

// §5.2 & §5.3: Worker Task subagents stay collapsed by default under their owning
// Worker row, expand on click to jump to the subagent session, and every agent
// state + group header renders its status icon.
func TestWorkerSubagentsCollapsedByDefaultAndAllStateIcons(t *testing.T) {
	sc := workstreamsScenario()
	sc.Sessions = append(sc.Sessions,
		fakedaemon.SessionSpec{
			Title: "Trace RPC layer", Cwd: "/Users/dev/pay-worktrees/grpc", Messages: []fakedaemon.Message{{Role: "user", Text: "trace"}},
			Extra: map[string]any{
				"sessionId": "sub-w1",
				"subagent": map[string]any{
					"callingSessionId": "agent-1", "callingToolUseId": "toolu_w1",
					"subagentType": "worker", "description": "Trace RPC layer", "status": "completed",
				},
			},
		},
		fakedaemon.SessionSpec{
			Title: "Check TLS certs", Cwd: "/Users/dev/pay-worktrees/grpc", Messages: []fakedaemon.Message{{Role: "user", Text: "tls"}},
			Extra: map[string]any{
				"sessionId": "sub-w2",
				"subagent": map[string]any{
					"callingSessionId": "agent-1", "callingToolUseId": "toolu_w2",
					"subagentType": "worker", "description": "Check TLS certs", "status": "completed",
				},
			},
		},
	)
	w := paymentWorkstream()
	at := time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339)
	w.Agents = append(w.Agents, gateway.WorkstreamAgent{
		SessionID: "agent-blocked", Title: "Blocked worker", Branch: "droi/blocked", CreatedAt: at,
		LastReport: &gateway.WorkstreamReport{Kind: "blocked", Text: "Waiting on schema", At: at},
	})
	h := workstreamsHarnessOf(t, sc, &fakeWorkstreams{list: []gateway.Workstream{w}}, nil)
	h.openOrchestrator()
	h.until("subagent toggle", func() bool { return h.finds("gRPC endpoints, 2 subagents") })
	if h.finds("Trace RPC layer, Subagent") {
		t.Fatal("worker subagents should start collapsed by default")
	}
	// All visible state icons have clear accessible status labels.
	for _, want := range []string{"Done", "Blocked", "Idle"} {
		if !h.finds(want) {
			t.Fatalf("missing agent status icon label %q", want)
		}
	}
	h.click("Archived")
	h.until("archived icon", func() bool { return h.finds("Archived") })

	// Expanding worker subagents reveals them and allows opening one.
	h.click("gRPC endpoints, 2 subagents")
	h.until("expanded subagent", func() bool { return h.finds("Trace RPC layer, Subagent") })
	h.shot("workstream-subagents-expanded")
	h.click("Trace RPC layer, Subagent")
	h.until("navigated to subagent", func() bool { return h.a.Route().SessionID == "sub-w1" })
}

// §5.4: Files panel organizes the shared folder into a collapsible tree (folders
// collapsed by default, auto-expanded while searching).
func TestFilesPanelRendersCollapsibleFolderTree(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "perf", "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "perf", "data", "metrics.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "perf", "report.md"), []byte("# Perf"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "readme.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := paymentWorkstream()
	w.SharedFolder = dir
	h := workstreamsHarness(t, &fakeWorkstreams{list: []gateway.Workstream{w}}, nil)
	h.openOrchestrator()
	h.click("Files")
	h.until("tree root", func() bool { return h.finds("perf") && h.finds("readme.txt") })
	if h.finds(filepath.Join("perf", "report.md")) || h.finds(filepath.Join("perf", "data", "metrics.json")) {
		t.Fatal("nested files should stay hidden while folder is collapsed")
	}
	h.shot("workstream-files-tree-collapsed")

	h.click("perf")
	h.until("perf expanded", func() bool { return h.finds("data") && h.finds(filepath.Join("perf", "report.md")) })
	h.click("data")
	h.until("data expanded", func() bool { return h.finds(filepath.Join("perf", "data", "metrics.json")) })

	// Collapse perf again, then verify searching auto-expands matching directories.
	h.click("perf")
	h.until("perf collapsed", func() bool { return !h.finds(filepath.Join("perf", "report.md")) })
	h.click("Search files")
	h.tt.Type("metrics")
	h.until("search auto-expanded", func() bool { return h.finds(filepath.Join("perf", "data", "metrics.json")) })
}

// §5.5: PRs tab and clickable Agent row PR badges resolve statuses from the
// Daemon and fall back to PR URLs in agent reports.
func TestPRsTabAndAgentRowBadges(t *testing.T) {
	w := paymentWorkstream()
	w.Agents[0].LastReport = &gateway.WorkstreamReport{
		Kind: "done",
		Text: "Opened https://github.com/acme/pay/pull/219 for review.",
		At:   w.CreatedAt,
	}
	h := workstreamsHarness(t, &fakeWorkstreams{list: []gateway.Workstream{w}}, nil)
	num219 := float64(219)
	num210 := float64(210)
	h.a.workstreams.resolvePRs = func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		sub1, _ := protocol.NewDaemonPullRequestSubject(protocol.DaemonPullRequestSubjectURL{
			Kind: protocol.DaemonPullRequestSubjectKindURL, SessionID: "agent-1", URL: "https://github.com/acme/pay/pull/219",
		})
		sub2, _ := protocol.NewDaemonPullRequestSubject(protocol.DaemonPullRequestSubjectBranch{
			Kind: protocol.DaemonPullRequestSubjectKindBranch, SessionID: "agent-2",
		})
		return &protocol.ResolvePullRequestStatusesResult{
			Statuses: []protocol.DaemonPullRequestStatusResult{
				{
					Subject: sub1,
					Branch:  "droi/grpc-endpoints",
					Record: &protocol.DaemonPullRequestRecord{
						State:  protocol.DaemonPullRequestStateOpen,
						URL:    "https://github.com/acme/pay/pull/219",
						Title:  "Migrate gRPC endpoints",
						Number: &num219,
					},
				},
				{
					Subject: sub2,
					Branch:  "droi/client-switch",
					Record: &protocol.DaemonPullRequestRecord{
						State:  protocol.DaemonPullRequestStateMerged,
						URL:    "https://github.com/acme/pay/pull/210",
						Title:  "Switch client adapter",
						Number: &num210,
					},
				},
			},
		}, nil
	}
	h.openOrchestrator()
	h.until("agent PR badge", func() bool {
		return h.finds("Pull request #219, Open") && h.finds("Pull request #210, Merged")
	})
	h.click("PRs")
	h.until("PRs list", func() bool {
		return h.hasText("#219 Migrate gRPC endpoints") && h.hasText("#210 Switch client adapter")
	})
	h.shot("workstream-prs-tab")
}

// Workstream settings merges each model's reasoning effort into the global
// picker, and queues rapid agent model saves instead of dropping them while
// another save is in flight.
func TestWorkstreamSettingsAgentReasoningLevelsAndQueuedSave(t *testing.T) {
	gate := make(chan struct{})
	fake := &fakeWorkstreams{list: []gateway.Workstream{paymentWorkstream()}, setGate: gate}
	h := workstreamsHarness(t, fake, nil)
	h.openOrchestrator()
	h.click("Workstream settings")
	h.until("settings dialog", func() bool { return h.finds("Orchestrator model") && h.finds("Agent model") })
	for _, no := range []string{"Orchestrator reasoning", "Agent reasoning"} {
		if h.finds(no) {
			t.Fatalf("the separate %q row stayed", no)
		}
	}

	// Pick GPT-5 as Agent model, then pick Extra high (xhigh) from the merged
	// picker's Reasoning row.
	h.a.saveAgentModel("ws-1", "gpt-5", "")
	// While the first save is blocked on gate, trigger a second change to xhigh.
	h.a.saveAgentModel("ws-1", "gpt-5", "xhigh")
	close(gate)
	h.until("queued xhigh saved", func() bool {
		_, settings, _ := fake.calls()
		return len(settings) == 2 && settings[1].AgentModel == "gpt-5" && settings[1].AgentReasoningEffort == "xhigh"
	})
	h.settle()
	// The merged agent picker shows the effort on its trigger and offers Extra
	// high inside its panel.
	h.until("agent effort on trigger", func() bool { return h.finds("Agent model") && h.hasText("Extra high") })
	h.click("Agent model")
	h.until("xhigh option", func() bool { return h.hasText("Low") && h.hasText("Extra high") })
	h.shot("workstream-settings-reasoning")
}

const (
	workstreamLongModelID    = "custom:magpie-deepseek-v4-1-flash-1214-routing-group-a1b2c3"
	workstreamLongModelLabel = "Magpie · DeepSeek V4.1 Flash 1214 · routing group"
)

var workstreamSettingsModels = []map[string]any{
	{"id": "auto", "displayName": "Auto Model", "shortDisplayName": "Auto Model", "modelProvider": "factory",
		"supportedReasoningEfforts": []string{"none"}, "defaultReasoningEffort": "none",
		"isCustom": false, "tokenMultiplier": 1, "kind": "router"},
	{"id": "gpt-5", "displayName": "GPT-5", "shortDisplayName": "GPT-5", "modelProvider": "openai",
		"supportedReasoningEfforts": []string{"low", "medium", "high", "xhigh"}, "defaultReasoningEffort": "medium",
		"isCustom": false, "tokenMultiplier": 0.8},
	{"id": workstreamLongModelID, "displayName": workstreamLongModelLabel, "shortDisplayName": workstreamLongModelLabel,
		"modelProvider":             "generic-chat-completion-api",
		"supportedReasoningEfforts": []string{"low", "medium", "high", "xhigh"}, "defaultReasoningEffort": "high",
		"isCustom": true, "tokenMultiplier": 1},
}

// A long model name and its effort stay inside the Workstream settings rows,
// end in an ellipsis with the full name in the tooltip, and both model and
// effort are picked in the merged picker.
func TestWorkstreamSettingsLongModelNameFitsAndPicksEffort(t *testing.T) {
	sc := workstreamsScenario()
	sc.Input = map[string]any{"models": workstreamSettingsModels}
	sc.Sessions[1].Extra["settings"] = map[string]any{"modelId": "gpt-5", "reasoningEffort": "high"}
	w := paymentWorkstream()
	w.AgentModel = workstreamLongModelID
	w.AgentReasoningEffort = "xhigh"
	fake := &fakeWorkstreams{list: []gateway.Workstream{w}}
	h := workstreamsHarnessOf(t, sc, fake, nil)
	h.openOrchestrator()
	h.click("Workstream settings")
	h.until("the dialog with both models", func() bool {
		return h.finds("Orchestrator model") && h.finds("Agent model") &&
			h.hasText("GPT-5") && h.hasText(workstreamLongModelLabel)
	})
	h.until("the efforts on the triggers", func() bool { return h.hasText("High") && h.hasText("Extra high") })
	h.settle()

	panel, ok := h.tt.AccessByRole(ui.RoleDialog, "Workstream settings")
	if !ok {
		t.Fatalf("no dialog: %q", h.tt.Texts())
	}
	for _, name := range []string{"Orchestrator model", "Agent model"} {
		btn, ok := h.tt.AccessByRole(ui.RoleButton, name)
		if !ok {
			t.Fatalf("no %s trigger: %q", name, h.tt.Texts())
		}
		if btn.Bounds.X < panel.Bounds.X || btn.Bounds.X+btn.Bounds.W > panel.Bounds.X+panel.Bounds.W {
			t.Fatalf("%s trigger %+v overflows its dialog %+v", name, btn.Bounds, panel.Bounds)
		}
		if btn.Bounds.W > 280 {
			t.Fatalf("%s trigger is %v wide, past its 280px maximum", name, btn.Bounds.W)
		}
	}
	agent, _ := h.tt.AccessByRole(ui.RoleButton, "Agent model")
	if want := workstreamLongModelLabel + " · Extra high"; agent.Description != want {
		t.Fatalf("agent tooltip = %q, want %q", agent.Description, want)
	}
	orch, _ := h.tt.AccessByRole(ui.RoleButton, "Orchestrator model")
	if want := "GPT-5 · High"; orch.Description != want {
		t.Fatalf("orchestrator tooltip = %q, want %q", orch.Description, want)
	}
	h.shot("workstream-settings-overflow-fixed")

	// Change the agent's reasoning effort in the merged panel.
	h.click("Agent model")
	h.until("the model panel", func() bool { return h.finds("Choose a model") })
	h.click("Medium")
	h.until("agent effort saved", func() bool {
		_, settings, _ := fake.calls()
		return len(settings) == 1 && settings[0].AgentModel == workstreamLongModelID && settings[0].AgentReasoningEffort == "medium"
	})
	h.settle()
	agent, _ = h.tt.AccessByRole(ui.RoleButton, "Agent model")
	if want := workstreamLongModelLabel + " · Medium"; agent.Description != want {
		t.Fatalf("agent tooltip after effort pick = %q, want %q", agent.Description, want)
	}
	// Close and reopen: choosing Inherit clears the agent's own effort.
	h.click("Agent model")
	h.settle()
	h.click("Agent model")
	h.until("the model panel", func() bool { return h.finds("Choose a model") })
	inheritText := "Inherit (GPT-5 · High)"
	h.click(inheritText)
	h.until("inherit saved", func() bool {
		_, settings, _ := fake.calls()
		return len(settings) == 2 && settings[1].AgentModel == "" && settings[1].AgentReasoningEffort == ""
	})
	h.settle()
	if !h.hasText(inheritText) {
		t.Fatalf("the inherit trigger reads %q", h.tt.Texts())
	}
	// Pick the long model from Inherit, then pick Extra high for it.
	h.click("Agent model")
	h.until("the model panel", func() bool { return h.finds("Choose a model") })
	h.click("Magpie")
	h.until("the Magpie models", func() bool { return h.hasText(workstreamLongModelLabel) })
	h.click(workstreamLongModelLabel)
	h.until("agent model saved", func() bool {
		_, settings, _ := fake.calls()
		return len(settings) == 3 && settings[2].AgentModel == workstreamLongModelID && settings[2].AgentReasoningEffort == ""
	})
	h.settle()
	h.click("Agent model")
	h.until("the model panel", func() bool { return h.finds("Choose a model") && h.hasText("Extra high") })
	h.click("Extra high")
	h.until("agent effort saved", func() bool {
		_, settings, _ := fake.calls()
		return len(settings) == 4 && settings[3].AgentModel == workstreamLongModelID && settings[3].AgentReasoningEffort == "xhigh"
	})
}

func TestGitRemoteSlugsAndMarkdownCodeStripping(t *testing.T) {
	// Normal .git/config with GitHub SSH and HTTPS remotes.
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := `[core]
	repositoryformatversion = 0
[remote "origin"]
	url = git@github.com:kkkk2323/droi.git
[remote "gitlab"]
	url = ssh://git@gitlab.example.com:2222/group/sub/repo.git
`
	if err := os.WriteFile(filepath.Join(repo, ".git", "config"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	slugs := gitRemoteSlugs(repo)
	for _, want := range []string{"github.com/kkkk2323/droi", "gitlab.example.com/group/sub/repo"} {
		if !slugs[want] {
			t.Fatalf("missing remote slug %q in %v", want, slugs)
		}
	}

	// Git worktree with .git file pointing to worktree gitdir and commondir.
	mainGit := filepath.Join(t.TempDir(), ".git")
	wtGitDir := filepath.Join(mainGit, "worktrees", "wt1")
	wtDir := filepath.Join(t.TempDir(), "wt1")
	if err := os.MkdirAll(wtGitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mainGit, "config"), []byte("[remote \"origin\"]\n\turl = https://github.com/kkkk2323/droi.git\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtGitDir, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: "+wtGitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wtSlugs := gitRemoteSlugs(wtDir)
	if !wtSlugs["github.com/kkkk2323/droi"] {
		t.Fatalf("worktree remote slugs = %v", wtSlugs)
	}

	if got := prRepoSlug("https://gitlab.example.com/group/sub/repo/-/merge_requests/42"); got != "gitlab.example.com/group/sub/repo" {
		t.Fatalf("prRepoSlug gitlab = %q", got)
	}
	if got := prRepoSlug("https://github.com/kkkk2323/droi/pull/337"); got != "github.com/kkkk2323/droi" {
		t.Fatalf("prRepoSlug github = %q", got)
	}

	// Markdown code stripping removes fenced/inline code but preserves normal links and [`#337`](url).
	md := "```go\nurl := \"https://github.com/kkkk2323/droi/pull/999\"\n```\n" +
		"~~~\nhttps://github.com/kkkk2323/droi/pull/998\n~~~\n" +
		"Ignore `https://github.com/kkkk2323/droi/pull/888` and `[#777](https://github.com/kkkk2323/droi/pull/777)`.\n" +
		"Keep [`#337`](https://github.com/kkkk2323/droi/pull/337) and [#336](https://github.com/kkkk2323/droi/pull/336)."
	got := extractPRURLs(md)
	want := []string{"https://github.com/kkkk2323/droi/pull/337", "https://github.com/kkkk2323/droi/pull/336"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("extractPRURLs = %v, want %v", got, want)
	}
}

func TestPRsIgnoreChatHistoryCodeBlocksAndExternalRepos(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "config"), []byte("[remote \"origin\"]\n\turl = git@github.com:kkkk2323/droi.git\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Verify summariesOf maps DaemonAvailableSessionInfo.Artifacts into sessions.Summary.
	mapped := summariesOf([]protocol.DaemonAvailableSessionInfo{{
		SessionID: "agent-1",
		Artifacts: []protocol.SessionArtifact{
			{Kind: protocol.SessionArtifactKindPullRequest, URL: "https://github.com/kkkk2323/droi/pull/338", Title: "Artifact PR"},
		},
	}})
	if len(mapped) != 1 || len(mapped[0].Artifacts) != 1 || mapped[0].Artifacts[0].URL != "https://github.com/kkkk2323/droi/pull/338" {
		t.Fatalf("summariesOf did not map Artifacts: %+v", mapped)
	}

	sc := workstreamsScenario()
	sc.Sessions[2].Messages = []fakedaemon.Message{
		{Role: "user", Text: "Check https://github.com/kkkk2323/droi/pull/701"},
		{Role: "assistant", Content: []map[string]any{
			wsUse("t1", "Read", map[string]any{"file_path": "/tmp/test.go"}),
		}},
		wsResult("t1", `fixture := "https://github.com/acme/pay/pull/219"`, false),
		{Role: "assistant", Text: "Referenced historical https://github.com/kkkk2323/droi/pull/335 and https://github.com/kkkk2323/droi/pull/336.\n```go\nurl := \"https://github.com/kkkk2323/droi/pull/999\"\n```\nSee `https://github.com/kkkk2323/droi/pull/888`."},
	}

	w := paymentWorkstream()
	w.Workspace = repo
	w.Agents[0].Branch = ""
	w.Agents[1].Branch = ""
	w.Agents[2].Branch = ""
	w.Agents[0].LastReport = &gateway.WorkstreamReport{
		Kind: "done",
		Text: "```go\n\"https://github.com/kkkk2323/droi/pull/999\"\n```\nOpened https://github.com/kkkk2323/droi/pull/337 and compared https://github.com/acme/pay/pull/210",
		At:   w.CreatedAt,
	}

	h := workstreamsHarnessOf(t, sc, &fakeWorkstreams{list: []gateway.Workstream{w}}, nil)
	var seenURLs []string
	var seenReasons []protocol.DaemonPullRequestLookupReason
	num337, num338 := float64(337), float64(338)
	h.a.workstreams.resolvePRs = func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		var statuses []protocol.DaemonPullRequestStatusResult
		for _, lk := range p.Lookups {
			seenReasons = append(seenReasons, lk.Reason)
			if sv, err := lk.Subject.Value(); err == nil {
				if u, ok := sv.(*protocol.DaemonPullRequestSubjectURL); ok {
					seenURLs = append(seenURLs, u.URL)
					switch u.URL {
					case "https://github.com/kkkk2323/droi/pull/337":
						statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
							Subject: lk.Subject,
							Branch:  "droid/pr-fix",
							Record: &protocol.DaemonPullRequestRecord{
								State:  protocol.DaemonPullRequestStateOpen,
								URL:    u.URL,
								Title:  "Fix PR extraction",
								Number: &num337,
							},
						})
					case "https://github.com/kkkk2323/droi/pull/338":
						statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
							Subject: lk.Subject,
							Record: &protocol.DaemonPullRequestRecord{
								State:  protocol.DaemonPullRequestStateMerged,
								URL:    u.URL,
								Title:  "Artifact PR",
								Number: &num338,
							},
						})
					}
				}
			}
		}
		return &protocol.ResolvePullRequestStatusesResult{Statuses: statuses}, nil
	}

	h.openOrchestrator()
	h.a.mu.Lock()
	for i := range h.a.listed {
		if h.a.listed[i].SessionID == "agent-1" {
			h.a.listed[i].Artifacts = []sessions.Artifact{
				{Kind: string(protocol.SessionArtifactKindPullRequest), URL: "https://github.com/kkkk2323/droi/pull/338", Title: "Artifact PR"},
				{Kind: string(protocol.SessionArtifactKindPullRequest), URL: "https://github.com/acme/pay/pull/210", Title: "External Artifact"},
			}
		}
	}
	h.a.listVer++
	h.a.mu.Unlock()
	h.a.scheduleSync()
	// Open agent-1 so its session messages (including Assistant history & ToolResult) are loaded.
	h.until("agent row ready", func() bool { return h.hasText("gRPC endpoints") })
	h.click("gRPC endpoints")
	h.until("real PR #338 and #337 badges", func() bool {
		return h.finds("Pull request #338, Merged") && h.finds("Pull request #337, Open")
	})
	h.settle()

	for _, bad := range []string{"#335", "#336", "#219", "#210", "#999", "#888", "#701"} {
		if h.hasText(bad) || h.finds("Pull request "+bad+", Open") {
			t.Fatalf("unexpected false PR %s shown in texts=%q", bad, h.tt.Texts())
		}
	}
	for _, u := range seenURLs {
		if u != "https://github.com/kkkk2323/droi/pull/337" && u != "https://github.com/kkkk2323/droi/pull/338" {
			t.Fatalf("unexpected lookup URL %q", u)
		}
	}
	if !slices.Contains(seenReasons, protocol.DaemonPullRequestLookupReasonTranscriptLink) {
		t.Fatalf("expected TranscriptLink lookup reason, got %v", seenReasons)
	}

	h.click("PRs")
	h.until("PRs list has #338 and #337", func() bool {
		return h.hasText("#338 Artifact PR") && h.hasText("#337 Fix PR extraction")
	})
	for _, bad := range []string{"#335", "#336", "#219", "#210", "#999", "#888", "#701"} {
		if h.hasText(bad) {
			t.Fatalf("PRs list leaked false PR %s: %q", bad, h.tt.Texts())
		}
	}
}

func TestPRLookupsChunkedToMax20(t *testing.T) {
	w := paymentWorkstream()
	var links []string
	for n := 101; n <= 125; n++ {
		links = append(links, fmt.Sprintf("https://github.com/acme/pay/pull/%d", n))
	}
	w.Agents[0].LastReport = &gateway.WorkstreamReport{
		Kind: "done",
		Text: strings.Join(links, "\n"),
		At:   w.CreatedAt,
	}
	w.Agents[1].Branch = ""
	w.Agents[2].Branch = ""

	h := workstreamsHarness(t, &fakeWorkstreams{list: []gateway.Workstream{w}}, nil)
	var batchSizes []int
	totalLookups := 0
	num101, num125 := float64(101), float64(125)
	h.a.workstreams.resolvePRs = func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		batchSizes = append(batchSizes, len(p.Lookups))
		totalLookups += len(p.Lookups)
		if len(p.Lookups) > maxPRLookups {
			return nil, fmt.Errorf("too many lookups: %d", len(p.Lookups))
		}
		var statuses []protocol.DaemonPullRequestStatusResult
		for _, lk := range p.Lookups {
			if sv, err := lk.Subject.Value(); err == nil {
				if u, ok := sv.(*protocol.DaemonPullRequestSubjectURL); ok {
					switch u.URL {
					case "https://github.com/acme/pay/pull/101":
						statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
							Subject: lk.Subject,
							Record:  &protocol.DaemonPullRequestRecord{State: protocol.DaemonPullRequestStateMerged, URL: u.URL, Title: "First batch PR", Number: &num101},
						})
					case "https://github.com/acme/pay/pull/125":
						statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
							Subject: lk.Subject,
							Record:  &protocol.DaemonPullRequestRecord{State: protocol.DaemonPullRequestStateOpen, URL: u.URL, Title: "Second batch PR", Number: &num125},
						})
					}
				}
			}
		}
		return &protocol.ResolvePullRequestStatusesResult{Statuses: statuses}, nil
	}

	h.openOrchestrator()
	h.until("merged results across chunks", func() bool {
		return h.finds("Pull request #125, Open") && h.finds("Pull request #101, Merged")
	})
	if len(batchSizes) < 2 || totalLookups != 28 {
		t.Fatalf("expected >=2 chunked batches totaling 28 lookups, got batches=%v total=%d", batchSizes, totalLookups)
	}
	for _, n := range batchSizes {
		if n == 0 || n > maxPRLookups {
			t.Fatalf("invalid batch size %d in %v", n, batchSizes)
		}
	}
}

func TestPRsIgnoreDefaultBranchAndAvoidForcingBranchOnURL(t *testing.T) {
	w := paymentWorkstream()
	w.Agents[0].Branch = "main"
	w.Agents[1].Branch = "droid/pr"
	w.Agents[1].LastReport = &gateway.WorkstreamReport{
		Kind: "done",
		Text: "See https://github.com/kkkk2323/droi/pull/337",
		At:   w.CreatedAt,
	}
	w.Agents[2].Branch = ""

	h := workstreamsHarness(t, &fakeWorkstreams{list: []gateway.Workstream{w}}, nil)
	isDefault := true
	num90, num337 := float64(90), float64(337)
	h.a.workstreams.resolvePRs = func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		var statuses []protocol.DaemonPullRequestStatusResult
		for _, lk := range p.Lookups {
			sv, err := lk.Subject.Value()
			if err != nil {
				continue
			}
			switch s := sv.(type) {
			case *protocol.DaemonPullRequestSubjectBranch:
				if s.SessionID == "agent-1" {
					statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
						Subject:         lk.Subject,
						Branch:          "main",
						IsDefaultBranch: &isDefault,
						Record: &protocol.DaemonPullRequestRecord{
							State:  protocol.DaemonPullRequestStateOpen,
							URL:    "https://github.com/kkkk2323/droi/pull/90",
							Title:  "Default branch leak",
							Number: &num90,
						},
					})
				}
			case *protocol.DaemonPullRequestSubjectURL:
				if s.URL == "https://github.com/kkkk2323/droi/pull/337" {
					statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
						Subject: lk.Subject,
						Record: &protocol.DaemonPullRequestRecord{
							State:  protocol.DaemonPullRequestStateOpen,
							URL:    s.URL,
							Number: &num337,
						},
					})
				}
			}
		}
		return &protocol.ResolvePullRequestStatusesResult{Statuses: statuses}, nil
	}

	h.openOrchestrator()
	h.until("URL PR #337 badge", func() bool {
		return h.finds("Pull request #337, Open")
	})
	if h.finds("Pull request #90, Open") {
		t.Fatal("default branch PR #90 should be ignored")
	}

	h.click("PRs")
	h.until("PRs row without title uses short repo ref", func() bool {
		return h.hasText("kkkk2323/droi#337")
	})
	for _, txt := range h.tt.Texts() {
		if strings.Contains(txt, "droid/pr") {
			t.Fatalf("URL lookup PR should not inherit local agent branch droid/pr; got %q", h.tt.Texts())
		}
	}
}

func TestPRFallbackTightenedOnRPCError(t *testing.T) {
	sc := workstreamsScenario()
	w := paymentWorkstream()
	w.Agents[0].LastReport = &gateway.WorkstreamReport{
		Kind: "done",
		Text: "Mentioned https://github.com/acme/pay/pull/337",
		At:   w.CreatedAt,
	}

	h := workstreamsHarnessOf(t, sc, &fakeWorkstreams{list: []gateway.Workstream{w}}, nil)
	h.a.workstreams.resolvePRs = func(_ context.Context, _ protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		return nil, fmt.Errorf("daemon rpc error")
	}

	h.openOrchestrator()
	h.a.mu.Lock()
	for i := range h.a.listed {
		if h.a.listed[i].SessionID == "agent-1" {
			h.a.listed[i].Artifacts = []sessions.Artifact{
				{Kind: string(protocol.SessionArtifactKindPullRequest), URL: "https://github.com/acme/pay/pull/338", Title: "Artifact fallback"},
			}
		}
	}
	h.a.listVer++
	h.a.mu.Unlock()
	h.a.scheduleSync()
	h.frame()

	h.until("artifact fallback shown on RPC error", func() bool {
		return h.finds("Pull request #338, Link only")
	})
	h.settle()
	if h.finds("Pull request #337, Link only") {
		t.Fatal("unverified LastReport URL should not fall back when Daemon RPC errors")
	}
}

func TestPRsDoNotResurrectDisprovedFallbackAndInvalidateOnChange(t *testing.T) {
	w := paymentWorkstream()
	w.Agents[0].LastReport = &gateway.WorkstreamReport{
		Kind: "done",
		Text: strings.Join([]string{
			"Real: https://github.com/acme/pay/pull/337",
			"None: https://github.com/acme/pay/pull/219",
			"Failed: https://github.com/acme/pay/pull/210",
			"RateLimited: https://github.com/acme/pay/pull/205",
		}, "\n"),
		At: w.CreatedAt,
	}
	fake := &fakeWorkstreams{list: []gateway.Workstream{w}}
	h := workstreamsHarness(t, fake, nil)

	num337 := float64(337)
	merged := false
	var sawInvalidate bool
	h.a.workstreams.resolvePRs = func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		var statuses []protocol.DaemonPullRequestStatusResult
		for _, lk := range p.Lookups {
			if lk.Invalidate != nil && *lk.Invalidate {
				sawInvalidate = true
			}
			sv, err := lk.Subject.Value()
			if err != nil {
				continue
			}
			u, ok := sv.(*protocol.DaemonPullRequestSubjectURL)
			if !ok {
				continue
			}
			switch u.URL {
			case "https://github.com/acme/pay/pull/337":
				st := protocol.DaemonPullRequestStateOpen
				if merged {
					st = protocol.DaemonPullRequestStateMerged
				}
				statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
					Subject: lk.Subject,
					Record: &protocol.DaemonPullRequestRecord{
						State: st, URL: u.URL, Title: "Real PR", Number: &num337,
					},
				})
			case "https://github.com/acme/pay/pull/219":
				statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
					Subject: lk.Subject,
					Record:  &protocol.DaemonPullRequestRecord{State: protocol.DaemonPullRequestStateNone},
				})
			case "https://github.com/acme/pay/pull/210":
				statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
					Subject: lk.Subject,
					Record: &protocol.DaemonPullRequestRecord{
						State:  protocol.DaemonPullRequestStateUnavailable,
						Reason: protocol.DaemonPullRequestUnavailableReasonLookupFailed,
					},
				})
			case "https://github.com/acme/pay/pull/205":
				statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
					Subject: lk.Subject,
					Record: &protocol.DaemonPullRequestRecord{
						State:  protocol.DaemonPullRequestStateUnavailable,
						Reason: protocol.DaemonPullRequestUnavailableReasonRateLimited,
					},
				})
			}
		}
		return &protocol.ResolvePullRequestStatusesResult{Statuses: statuses}, nil
	}

	h.openOrchestrator()
	h.until("real and rate-limited PRs", func() bool {
		return h.finds("Pull request #337, Open") && h.finds("Pull request #205, Link only")
	})
	if h.finds("Pull request #219, Link only") || h.finds("Pull request #210, Link only") {
		t.Fatalf("disproved PRs were resurrected via fallback: %q", h.tt.Texts())
	}

	// Archiving the agent changes sig and must trigger Invalidate: true without waiting 15s.
	merged = true
	fake.mu.Lock()
	fake.list[0].Agents[0].ArchivedAt = time.Now().UTC().Format(time.RFC3339)
	fake.mu.Unlock()
	h.a.loadWorkstreams(true)
	h.until("archived group", func() bool { return h.finds("Archived") })
	h.click("Archived")
	h.until("PR #337 refreshed to Merged", func() bool {
		return sawInvalidate && h.finds("Pull request #337, Merged")
	})
}

func TestAgentRowLongChineseTitleAndMorePRsButton(t *testing.T) {
	w := paymentWorkstream()
	longTitle := "Factory App 界面与交互调研"
	w.Agents[0].Title = longTitle
	h := workstreamsHarness(t, &fakeWorkstreams{list: []gateway.Workstream{w}}, nil)

	num340, num338, num337 := float64(340), float64(338), float64(337)
	h.a.workstreams.resolvePRs = func(_ context.Context, _ protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		sub1, _ := protocol.NewDaemonPullRequestSubject(protocol.DaemonPullRequestSubjectBranch{Kind: protocol.DaemonPullRequestSubjectKindBranch, SessionID: "agent-1"})
		return &protocol.ResolvePullRequestStatusesResult{
			Statuses: []protocol.DaemonPullRequestStatusResult{
				{Subject: sub1, Branch: "b1", Record: &protocol.DaemonPullRequestRecord{State: protocol.DaemonPullRequestStateOpen, URL: "https://github.com/acme/pay/pull/337", Title: "Third", Number: &num337}},
				{Subject: sub1, Branch: "b2", Record: &protocol.DaemonPullRequestRecord{State: protocol.DaemonPullRequestStateOpen, URL: "https://github.com/acme/pay/pull/340", Title: "Newest", Number: &num340}},
				{Subject: sub1, Branch: "b3", Record: &protocol.DaemonPullRequestRecord{State: protocol.DaemonPullRequestStateMerged, URL: "https://github.com/acme/pay/pull/338", Title: "Second", Number: &num338}},
			},
		}, nil
	}

	h.openOrchestrator()
	h.until("two PR badges and +1", func() bool {
		return h.hasText(longTitle) &&
			h.finds("Pull request #340, Open") &&
			h.finds("Pull request #338, Merged") &&
			h.finds("Show all 3 pull requests")
	})
	if h.finds("Pull request #337, Open") {
		t.Fatal("expected at most 2 direct PR badges on agent row")
	}

	h.click("Show all 3 pull requests")
	h.until("switched to PRs tab", func() bool {
		return h.hasText("#340 Newest") && h.hasText("#338 Second") && h.hasText("#337 Third")
	})
}

func TestTasksTabListsGroupedTasksAndOpensOwner(t *testing.T) {
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		tasks: []gateway.WorkstreamTask{
			{
				ID:     "TASK-1",
				Title:  "Implement gRPC server",
				Status: "in_progress",
				Stage:  "implement",
				Links:  []gateway.WorkstreamTaskLink{{Type: "session_id", Value: "agent-1", Label: "gRPC endpoints"}},
			},
			{
				ID:     "TASK-2",
				Title:  "Verify client switch",
				Status: "done",
				Links:  []gateway.WorkstreamTaskLink{{Type: "pr_url", Value: "https://github.com/acme/pay/pull/210", Label: "#210"}},
			},
		},
	}
	h := workstreamsHarness(t, fake, nil)
	h.openOrchestrator()
	h.click("Tasks")
	h.until("tasks rendered", func() bool {
		return h.hasText("In progress") && h.hasText("Done") && h.hasText("TASK-1") && h.hasText("Implement gRPC server") && h.hasText("implement") && h.hasText("#210")
	})
	h.click("Open agent gRPC endpoints, Idle")
	h.until("agent opened from task", func() bool {
		return h.a.wsState("ws-1").Active == "agent-1"
	})
}

func TestAgentRowContextMenuInterruptRenameAndForceArchive(t *testing.T) {
	fake := &fakeWorkstreams{
		list:         []gateway.Workstream{paymentWorkstream()},
		archConflict: &gateway.ConflictError{Code: "agent_busy", Reason: "agent_busy: running"},
	}
	h := workstreamsHarness(t, fake, nil)
	h.openOrchestrator()
	h.notifyState("agent-2", "streaming_assistant_message")
	h.until("working row", func() bool { return h.finds("Client switch, Working") })
	if err := h.tt.RightClick("Client switch, Working"); err != nil {
		t.Fatal(err)
	}
	h.frame()
	if got := strings.Join(h.tt.Menu(), "|"); !strings.Contains(got, "Interrupt") || !strings.Contains(got, "Rename…") || !strings.Contains(got, "Archive") {
		t.Fatalf("unexpected agent menu: %q", h.tt.Menu())
	}
	if err := h.tt.ChooseMenuItem("Interrupt"); err != nil {
		t.Fatal(err)
	}
	h.until("interrupted recorded", func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return slices.Contains(fake.interrupted, "ws-1/agent-2")
	})

	// Rename via dialog.
	if err := h.tt.RightClick("Client switch, Working"); err != nil {
		t.Fatal(err)
	}
	h.frame()
	if err := h.tt.ChooseMenuItem("Rename…"); err != nil {
		t.Fatal(err)
	}
	h.until("rename dialog", func() bool { return h.finds("Agent name") })
	h.replaceText("Agent name", "Web client v2")
	h.click("Save")
	h.until("renamed in list", func() bool { return h.finds("Web client v2, Working") })

	// Archive hitting 409 conflict then Force archive.
	if err := h.tt.RightClick("Web client v2, Working"); err != nil {
		t.Fatal(err)
	}
	h.frame()
	if err := h.tt.ChooseMenuItem("Archive"); err != nil {
		t.Fatal(err)
	}
	h.until("force archive dialog", func() bool { return h.finds("Force archive") })
	h.click("Force archive")
	h.until("force archived", func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.agentArch) >= 2 && fake.agentArch[len(fake.agentArch)-1].Force
	})
}

func TestPRsTabContextMenuOpensAgentAndCachesQueries(t *testing.T) {
	w := paymentWorkstream()
	h := workstreamsHarness(t, &fakeWorkstreams{list: []gateway.Workstream{w}}, nil)
	var calls atomic.Int32
	num219 := float64(219)
	h.a.workstreams.resolvePRs = func(_ context.Context, _ protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		calls.Add(1)
		sub1, _ := protocol.NewDaemonPullRequestSubject(protocol.DaemonPullRequestSubjectBranch{Kind: protocol.DaemonPullRequestSubjectKindBranch, SessionID: "agent-1"})
		return &protocol.ResolvePullRequestStatusesResult{
			Statuses: []protocol.DaemonPullRequestStatusResult{
				{Subject: sub1, Branch: "droi/grpc-endpoints", Record: &protocol.DaemonPullRequestRecord{State: protocol.DaemonPullRequestStateOpen, URL: "https://github.com/acme/pay/pull/219", Title: "Migrate gRPC endpoints", Number: &num219}},
			},
		}, nil
	}
	h.openOrchestrator()
	h.click("PRs")
	h.until("pr listed", func() bool { return h.finds("#219 Migrate gRPC endpoints, Open") })
	before := calls.Load()
	for range 20 {
		h.tt.Frame()
	}
	if calls.Load() != before {
		t.Fatalf("resolvePRs called again on cached frames: before=%d after=%d", before, calls.Load())
	}
	if err := h.tt.RightClick("#219 Migrate gRPC endpoints, Open"); err != nil {
		t.Fatal(err)
	}
	h.frame()
	if err := h.tt.ChooseMenuItem("Open agent"); err != nil {
		t.Fatal(err)
	}
	h.until("opened agent tab from PR", func() bool {
		return h.a.wsState("ws-1").Active == "agent-1"
	})
}

func TestTasksTabShowsLinkedExperimentsAndOpensFile(t *testing.T) {
	rank1 := 1
	p95Base, p95Best, p95Bad := 420.0, 290.0, 510.0
	p95BestDelta, p95BadDelta := -31.0, 21.4
	memBase, memBest, memBad, memLimit := 180.0, 175.0, 240.0, 200.0
	memBestDelta, memBadDelta := -2.8, 33.3
	cost := 0.35
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		tasks: []gateway.WorkstreamTask{
			{
				ID:     "TASK-1",
				Title:  "Cut checkout p95 latency",
				Status: "in_progress",
				Stage:  "optimize",
				Links: []gateway.WorkstreamTaskLink{
					{Type: "experiment", Value: "experiments/exp-000.json"},
					{Type: "experiment", Value: "experiments/exp-001.json"},
					{Type: "experiment", Value: "experiments/exp-002.json"},
					{Type: "experiment", Value: "experiments/broken.json"},
				},
			},
			{
				ID:     "TASK-2",
				Title:  "Trim cold start",
				Status: "done",
				Links: []gateway.WorkstreamTaskLink{
					{Type: "experiment", Value: "experiments/exp-010.json"},
				},
			},
		},
		experiments: map[string]gateway.WorkstreamExperiments{
			"TASK-1": {
				Experiments: []gateway.WorkstreamExperiment{
					{
						ID: "EXP-000", Path: "experiments/exp-000.json", Title: "Baseline checkout", Status: "baseline",
						Metrics: []gateway.WorkstreamExperimentMetric{
							{Name: "p95", Label: "p95", Key: true, Direction: "min", Unit: "ms", Value: &p95Base, Baseline: &p95Base},
							{Name: "mem", Label: "RSS", Key: true, Direction: "min", Unit: "MB", Value: &memBase, Baseline: &memBase, Limit: &memLimit},
						},
					},
					{
						ID: "EXP-001", Path: "experiments/exp-001.json", Title: "Preload all catalogs", Status: "discarded",
						Metrics: []gateway.WorkstreamExperimentMetric{
							{Name: "p95", Label: "p95", Key: true, Direction: "min", Unit: "ms", Value: &p95Bad, Baseline: &p95Base, Delta: &p95BadDelta},
							{Name: "mem", Label: "RSS", Key: true, Direction: "min", Unit: "MB", Value: &memBad, Baseline: &memBase, Delta: &memBadDelta, Limit: &memLimit},
						},
					},
					{
						ID: "EXP-002", Path: "experiments/exp-002.json", Title: "Batch price lookup", Status: "kept", Rank: &rank1, CostUSD: &cost,
						Metrics: []gateway.WorkstreamExperimentMetric{
							{Name: "p95", Label: "p95", Key: true, Direction: "min", Unit: "ms", Value: &p95Best, Baseline: &p95Base, Delta: &p95BestDelta},
							{Name: "mem", Label: "RSS", Key: true, Direction: "min", Unit: "MB", Value: &memBest, Baseline: &memBase, Delta: &memBestDelta, Limit: &memLimit},
						},
					},
				},
				Unreadable: []gateway.WorkstreamExperimentUnreadable{
					{Path: "experiments/broken.json", Reason: "invalid JSON"},
				},
			},
			"TASK-2": {
				Experiments: []gateway.WorkstreamExperiment{
					{ID: "EXP-010", Path: "experiments/exp-010.json", Title: "Lazy load fonts", Status: "kept", Rank: &rank1},
				},
			},
		},
		sharedData: map[string]gateway.SharedFileContent{
			"experiments/exp-002.json": {
				Path:     "experiments/exp-002.json",
				Content:  `{"id":"EXP-002","title":"Batch price lookup","status":"kept"}`,
				Encoding: "utf-8",
			},
		},
	}

	h := workstreamsHarness(t, fake, nil)
	h.openOrchestrator()
	h.click("Tasks")
	h.until("in-progress task experiments auto-open", func() bool {
		return h.hasText("4 experiments") &&
			h.hasText("1 kept") &&
			h.hasText("EXP-002") &&
			h.hasText("Batch price lookup") &&
			h.hasText("Kept #1") &&
			h.hasText("290 ms") &&
			h.hasText("−31%") &&
			h.hasText("$0.35") &&
			h.hasText("1 linked file is not an experiment")
	})

	// Baseline sorts first, then Kept #1, then Discarded.
	if !(h.indexOfText("EXP-000") < h.indexOfText("EXP-002") && h.indexOfText("EXP-002") < h.indexOfText("EXP-001")) {
		t.Fatalf("unexpected experiment order: %q", h.tt.Texts())
	}
	// Done task's experiments start collapsed.
	if h.hasText("EXP-010") {
		t.Fatalf("done task experiments should start collapsed: %q", h.tt.Texts())
	}

	h.shot("workstream-tasks-experiments")

	// Expand done task's experiments.
	h.click("Experiments of TASK-2")
	h.until("done task experiment shown", func() bool { return h.hasText("EXP-010") && h.hasText("Lazy load fonts") })

	// Click an experiment row to open its Shared Folder file preview.
	h.click("Experiment EXP-002, Kept #1")
	h.until("experiment file preview opened", func() bool {
		return h.hasText("experiments/exp-002.json") && h.hasText(`{"id":"EXP-002","title":"Batch price lookup","status":"kept"}`)
	})

	// Close preview and collapse TASK-1's experiments.
	h.click("Close")
	h.click("Experiments of TASK-1")
	h.until("task 1 experiments collapsed", func() bool { return !h.hasText("EXP-002") })
}

// olderHostWorkstreams serves Workstreams and Tasks, but does not implement
// gateway.WorkstreamExperimentStore (like a Host running an older Droi).
type olderHostWorkstreams struct {
	inner *fakeWorkstreams
}

func (o *olderHostWorkstreams) List(ctx context.Context) ([]gateway.Workstream, error) {
	return o.inner.List(ctx)
}
func (o *olderHostWorkstreams) Create(ctx context.Context, w gateway.NewWorkstream) (gateway.WorkstreamCreated, error) {
	return o.inner.Create(ctx, w)
}
func (o *olderHostWorkstreams) SetAgentSettings(ctx context.Context, s gateway.WorkstreamSettings) error {
	return o.inner.SetAgentSettings(ctx, s)
}
func (o *olderHostWorkstreams) Archive(ctx context.Context, id string) ([]string, error) {
	return o.inner.Archive(ctx, id)
}
func (o *olderHostWorkstreams) ListTasks(ctx context.Context, wsID string, statuses []string) ([]gateway.WorkstreamTask, error) {
	return o.inner.ListTasks(ctx, wsID, statuses)
}

func TestTasksTabShowsOlderHostNoticeForExperiments(t *testing.T) {
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		tasks: []gateway.WorkstreamTask{
			{
				ID:     "TASK-1",
				Title:  "Cut checkout p95 latency",
				Status: "in_progress",
				Links:  []gateway.WorkstreamTaskLink{{Type: "experiment", Value: "experiments/exp-000.json"}},
			},
		},
	}
	h := startHarnessGateway(t, workstreamsScenario(), "", "", func(o *gateway.Options) {
		o.Workstreams = &olderHostWorkstreams{inner: fake}
	}, nil)
	closeTransport(t, h)
	h.openOrchestrator()
	h.click("Tasks")
	h.until("older host notice", func() bool {
		return h.hasText("The computer this workstream runs on has an older Droi that cannot read experiments. Update Droi there to see them.")
	})
}

func TestTasksTabEditsTaskAndHandlesVersionConflict(t *testing.T) {
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		tasks: []gateway.WorkstreamTask{
			{
				ID:      "TASK-1",
				Title:   "Implement gRPC server",
				Notes:   "Initial notes",
				Status:  "in_progress",
				Stage:   "implement",
				Version: 1,
			},
		},
	}
	h := workstreamsHarness(t, fake, nil)
	h.openOrchestrator()
	h.click("Tasks")
	h.until("task shown", func() bool { return h.hasText("Implement gRPC server") && h.finds("Edit task TASK-1") })

	h.click("Edit task TASK-1")
	h.until("edit dialog open", func() bool { return h.finds("Task title") && h.finds("Task stage") && h.finds("Task notes") })
	h.replaceText("Task title", "Ship gRPC server v2")
	h.replaceText("Task stage", "verify")
	h.shot("workstream-edit-task-dialog")
	h.click("Save")

	h.until("updated task shown", func() bool {
		return h.hasText("Ship gRPC server v2") && h.hasText("verify") && !h.finds("Task title")
	})

	// Open edit dialog again, bump server version behind the user's back, verify 409 notice.
	h.click("Edit task TASK-1")
	h.until("edit dialog reopened", func() bool { return h.finds("Task title") })
	fake.mu.Lock()
	fake.tasks[0].Version = 5
	fake.tasks[0].Title = "Updated by orchestrator"
	fake.mu.Unlock()
	h.replaceText("Task title", "Conflicting title")
	h.click("Save")
	h.until("conflict notice shown and latest title reloaded", func() bool {
		return h.hasText("This task changed while you were editing it. Reloaded the latest version.") &&
			h.a.workstreams.editTask != nil &&
			h.a.workstreams.editTask.version == 5 &&
			h.a.workstreams.editTask.titleSig.Peek() == "Updated by orchestrator"
	})
	// Saving again now uses reloaded version 5 and succeeds.
	h.replaceText("Task title", "Merged after conflict")
	h.click("Save")
	h.until("saved after conflict", func() bool {
		return h.hasText("Merged after conflict") && !h.finds("Task title")
	})
}

func TestWorkstreamChatLinksOpenAgentDocumentAndTask(t *testing.T) {
	sc := workstreamsScenario()
	sc.Sessions[1].Messages = []fakedaemon.Message{
		{Role: "user", Text: "Status?"},
		{Role: "assistant", Text: "See [gRPC endpoints](agent://agent-1), [Migration Plan](document://plan.md), and `TASK-1`."},
	}
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		tasks: []gateway.WorkstreamTask{
			{ID: "TASK-1", Title: "Implement gRPC server", Status: "in_progress", Version: 1},
		},
		sharedData: map[string]gateway.SharedFileContent{
			"plan.md": {Path: "plan.md", Content: "# Migration Plan\nAll endpoints.", Encoding: "utf-8"},
		},
	}
	h := workstreamsHarnessOf(t, sc, fake, nil)
	h.openOrchestrator()
	h.until("chat links rendered", func() bool {
		return h.hasText("gRPC endpoints") && h.hasText("Migration Plan") && h.hasText("TASK-1")
	})

	if !h.a.handleWorkstreamLink("orch-1", "document://plan.md#top") {
		t.Fatal("document:// link not handled")
	}
	h.until("document preview opened", func() bool {
		return h.hasText("plan.md") && h.hasText("# Migration Plan\nAll endpoints.")
	})
	h.click("Close")

	// First click when tasks cache is cold must load tasks AND open Edit task.
	if !h.a.handleWorkstreamLink("orch-1", "task://TASK-1") {
		t.Fatal("task:// link not handled")
	}
	h.until("tasks tab and edit task dialog opened on first click", func() bool {
		return h.hasText("Implement gRPC server") && h.finds("Task title")
	})
	h.click("Cancel")

	if !h.a.handleWorkstreamLink("orch-1", "agent://agent-1") {
		t.Fatal("agent:// link not handled")
	}
	h.until("agent tab opened from agent link", func() bool {
		return h.a.wsState("ws-1").Active == "agent-1"
	})
}

func TestWorkstreamOutcomeEvidenceImageLoadsFromSharedFolder(t *testing.T) {
	// 1x1 red PNG, base64 encoded.
	const pngB64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	sc := workstreamsScenario()
	sc.Sessions[1].Messages = []fakedaemon.Message{
		{Role: "user", Text: "Show the new checkout page."},
		{Role: "assistant", Text: "Captured the updated checkout:\n\n![Checkout screen](document://evidence/checkout.png)"},
	}
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		sharedData: map[string]gateway.SharedFileContent{
			"evidence/checkout.png": {
				Path:     "evidence/checkout.png",
				Content:  pngB64,
				Encoding: "base64",
			},
			"plan.md": {
				Path:     "plan.md",
				Content:  "# Plan",
				Encoding: "utf8",
			},
		},
	}
	h := workstreamsHarnessOf(t, sc, fake, nil)
	h.openOrchestrator()
	h.until("evidence image rendered as enlargeable button", func() bool {
		return h.finds("Checkout screen")
	})

	// Direct check: image decodes to 1x1 bitmap; non-image and traversal are rejected.
	src, err := h.a.loadWorkstreamImage("orch-1", "document://evidence/checkout.png")
	if err != nil || src == nil {
		t.Fatalf("loadWorkstreamImage valid png: src=%v err=%v", src, err)
	}
	if _, err := h.a.loadWorkstreamImage("orch-1", "document://plan.md"); err == nil {
		t.Fatal("non-image document:// should be rejected")
	}
	if _, err := h.a.loadWorkstreamImage("orch-1", "document://../secret.png"); err == nil {
		t.Fatal("traversal document:// image should be rejected")
	}
}

func TestWorkstreamOutcomeEvidenceImageWithoutBlankLineLoads(t *testing.T) {
	const pngB64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	sc := workstreamsScenario()
	sc.Sessions[1].Messages = []fakedaemon.Message{
		{Role: "user", Text: "Show the new checkout page."},
		{Role: "assistant", Text: "**Checkout screen**\n![Checkout screen](document://evidence/checkout.png)"},
	}
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		sharedData: map[string]gateway.SharedFileContent{
			"evidence/checkout.png": {
				Path:     "evidence/checkout.png",
				Content:  pngB64,
				Encoding: "base64",
			},
		},
	}
	h := workstreamsHarnessOf(t, sc, fake, nil)
	h.openOrchestrator()
	h.until("evidence image rendered as enlargeable button without a blank line", func() bool {
		_, ok := h.tt.AccessByRole(ui.RoleButton, "Checkout screen")
		return ok
	})
	for _, text := range h.tt.Texts() {
		if strings.Contains(text, "[Checkout screen]") {
			t.Fatalf("the image stayed as text: %q", h.tt.Texts())
		}
	}
}

func TestLedgerTabListsLedgersAndOpensDocumentsAndAgents(t *testing.T) {
	est := 0.65
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		ledgers: gateway.WorkstreamLedgers{
			Ledgers: []gateway.WorkstreamLedger{
				{
					ID:               "pay",
					Path:             "ledgers/pay.json",
					Title:            "Payment gRPC migration",
					Promised:         true,
					ProgressEstimate: &est,
					Status:           "Porting billing RPCs",
					Summary:          "Checkout complete; billing service underway.",
					RemainingWork:    "Cut over web client and run load test.",
					Documents:        []gateway.WorkstreamLedgerDocument{{Path: "promises/pay/promise.md", Label: "Promise"}},
					Efforts: []gateway.WorkstreamLedgerEffort{
						{
							ID:          "eff-1",
							Title:       "Billing endpoints",
							Description: "Moving charge and refund to gRPC",
							Agents:      []gateway.WorkstreamLedgerAgent{{SessionID: "agent-1", Assignment: "gRPC endpoints"}},
						},
					},
					History: []gateway.WorkstreamLedgerHistory{
						{ID: "h1", Title: "Approved zero-downtime rollout", Kind: "decision"},
					},
				},
			},
			Unreadable: []gateway.WorkstreamLedgerUnreadable{{Path: "ledgers/bad.json", Reason: "invalid JSON"}},
		},
		sharedData: map[string]gateway.SharedFileContent{
			"promises/pay/promise.md": {Path: "promises/pay/promise.md", Content: "# Promise\nZero downtime.", Encoding: "utf8"},
		},
	}
	h := workstreamsHarness(t, fake, nil)
	h.openOrchestrator()
	h.click("Ledger")
	h.until("ledger rendered", func() bool {
		return h.hasText("Payment gRPC migration") &&
			h.hasText("Promised") &&
			h.hasText("65%") &&
			h.hasText("Porting billing RPCs") &&
			h.hasText("Billing endpoints") &&
			h.hasText("Approved zero-downtime rollout") &&
			h.hasText("1 ledger file could not be read")
	})

	h.shot("workstream-ledger-tab")

	h.click("Open document Promise")
	h.until("promise doc preview opened", func() bool {
		return h.hasText("promises/pay/promise.md") && h.hasText("# Promise\nZero downtime.")
	})
	h.click("Close")

	h.click("Open agent gRPC endpoints")
	h.until("agent opened from ledger effort", func() bool {
		return h.a.wsState("ws-1").Active == "agent-1"
	})
}

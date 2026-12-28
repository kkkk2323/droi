package workstream

import (
	"strings"
	"testing"
)

func TestOrchestratorPromptStatesReuseReportingAndScheduleRules(t *testing.T) {
	p := OrchestratorPrompt("Payments", "/w/pay", "/d/ws/shared", true, VisualCaptureDroid)
	for _, want := range []string{
		"check list_agents first",
		"follow-ups on its own pull request or work in its area",
		"For unrelated work, spawn a fresh agent even when an idle one already knows the repository.",
		"Agents report on their own when work is done, a pull request opens or is ready, they are blocked, or news changes the plan or affects another area",
		"do not ask them for progress reports",
		"Use the Loop tool for a check in this session.",
		"For independent recurring work, propose an automation with AskUser: what it does, when it runs, where results land.",
		"Create it with droi-automations only after the user agrees.",
		"Each run starts a new session, so its prompt needs the full context and absolute paths.",
		"A scheduled run costs a full turn, so never schedule checks on work that already reports back.",
		"Every agent runs on this computer and shares its CPU, memory and ports.",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("orchestrator prompt lacks %q", want)
		}
	}
	for _, bad := range []string{
		"prefer send_message to reuse",
		"To check something on a schedule",
		"For user-visible deliverables (UI, charts, rendered outputs), ask the agent once per finished deliverable",
	} {
		if strings.Contains(p, bad) {
			t.Errorf("orchestrator prompt still has %q", bad)
		}
	}
}

func TestAgentPromptRequiresReportAndStatesReportingTriggers(t *testing.T) {
	p := AgentPrompt("API", "Payments", "/d/ws/shared", Place{Workspace: "/w/pay", Repository: "/w/pay", Branch: "droid/api"}, VisualCaptureDroid)
	for _, want := range []string{
		"**Always call report when an assignment is done**",
		"when you open a pull request, when it is ready for review or merge, when you are blocked, or when you learn something that changes the plan or affects another area",
		"Do not send progress reports.",
		`"done" for a finished assignment, "blocked" when blocked, or "update" for a pull request, plan change or cross-area news`,
		"Report a pull request with its URL as soon as you open it, and again when it is ready for review or merge.",
		"Other agents work on this computer while you do, and share its CPU, memory and ports.",
		"Files that were changed or added by someone else, the user or another agent, are their work: leave them as they are unless you are asked to change them.",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("agent prompt lacks %q", want)
		}
	}
	for _, bad := range []string{
		"When you finish a task",
		"Ask the orchestrator to coordinate cross-area work",
		"The user may also talk to you in this session",
		"When asked for outcome evidence",
	} {
		if strings.Contains(p, bad) {
			t.Errorf("agent prompt still has %q", bad)
		}
	}
}

func TestVisualCapturePromptVariants(t *testing.T) {
	const at = "\n## Session details\n"
	orchestrator := func(mode VisualCapture) string {
		return OrchestratorPrompt("Payments", "/w/pay", "/d/ws/shared", true, mode)
	}
	agent := func(mode VisualCapture) string {
		return AgentPrompt("API", "Payments", "/d/ws/shared", Place{Workspace: "/w/pay", Repository: "/w/pay", Branch: "droid/api"}, mode)
	}

	// Droid 1.39.0 and newer with visual capture on: droid owns the trigger
	// and the capture skill, so Droi adds only the shared folder, the
	// document:// format, the item limit and embedding it in the report.
	od := orchestrator(VisualCaptureDroid)
	for _, want := range []string{
		"Expect evidence for user-visible UI changes, at most 3 items per deliverable",
		"in evidence/ in the shared folder",
		"![description](document://evidence/<file>.png)",
		"[description](document://evidence/<file>.mp4)",
		"Copy each embed from an agent's report into your message as it appears",
		"put each image in its own paragraph, with a blank line before and after it",
	} {
		if !strings.Contains(od, want) {
			t.Errorf("droid orchestrator evidence lacks %q", want)
		}
	}
	if strings.Contains(od, "ask the agent once per deliverable") || strings.Contains(od, "invoke the capture skill") || strings.Contains(od, "attach it to any pull request") {
		t.Error("droid orchestrator evidence repeats droid's rules or requires PR attachment")
	}
	ad := agent(VisualCaptureDroid)
	for _, want := range []string{
		"Save each capture under evidence/ in the shared folder, not the capture temp folder",
		"embed it in your report as ![description](document://evidence/<file>.png)",
		"at most 3 items per deliverable",
		"Non-visual changes need no capture.",
		"Never include secrets, personal information or business data.",
		"Put each image in its own paragraph, with a blank line before and after it.",
	} {
		if !strings.Contains(ad, want) {
			t.Errorf("droid agent evidence lacks %q", want)
		}
	}
	for _, bad := range []string{"For a user-visible UI change, capture", "invoke the capture skill", "attach it to any pull request", "Do not skip"} {
		if strings.Contains(ad, bad) {
			t.Errorf("droid agent evidence repeats droid's rules or requires PR attachment: %q", bad)
		}
	}
	if strings.Contains(ad, "\n## Outcome evidence\n") {
		t.Error("agent prompt carries the orchestrator's evidence heading")
	}
	if !strings.Contains(ad, at) {
		t.Fatal("agent prompt lacks session details")
	}

	// Older droid: one short sentence triggers the capture.
	ol := orchestrator(VisualCaptureLegacy)
	if !strings.Contains(ol, "For UI deliverables, ask the agent once per deliverable, not per step") || !strings.Contains(ol, "at most 3 items") {
		t.Errorf("legacy orchestrator evidence: %s", ol)
	}
	al := agent(VisualCaptureLegacy)
	if !strings.Contains(al, "For a user-visible UI change, capture a screenshot or short video") || !strings.Contains(al, "not the repository") {
		t.Errorf("legacy agent evidence: %s", al)
	}

	// Visual capture off: Droi asks for no capture.
	oo := orchestrator(VisualCaptureOff)
	if strings.Contains(oo, "Expect evidence for user-visible UI changes") || strings.Contains(oo, "ask the agent once per deliverable") {
		t.Error("off orchestrator evidence asks for capture")
	}
	if !strings.Contains(oo, "Copy each embed from an agent's report") {
		t.Error("off orchestrator evidence does not forward embeds")
	}
	ao := agent(VisualCaptureOff)
	if strings.Contains(ao, "capture a screenshot or short video") || strings.Contains(ao, "Save each capture") {
		t.Error("off agent evidence asks for capture")
	}
	if !strings.Contains(ao, "If the user or orchestrator asks for visual evidence") {
		t.Error("off agent evidence does not allow on-demand capture")
	}
}

func TestAgentPromptPrefixIsSharedAcrossAgents(t *testing.T) {
	const marker = "\n## Session details\n"
	a := AgentPrompt("API", "Payments", "/d/ws/one", Place{Workspace: "/w/pay", Repository: "/w/pay", Branch: "droid/api"}, VisualCaptureDroid)
	b := AgentPrompt("Docs", "Payments", "/d/ws/two", Place{Workspace: "/w/pay", Repository: "/w/pay", Branch: "droid/docs"}, VisualCaptureDroid)
	pa, sa, ok := strings.Cut(a, marker)
	pb, sb, ok2 := strings.Cut(b, marker)
	if !ok || !ok2 || pa != pb {
		t.Error("agents of one workstream do not share the static prompt prefix")
	}
	for _, want := range []string{`- Agent title: "API"`, "- Shared folder: /d/ws/one", "on the branch droid/api"} {
		if !strings.Contains(sa, want) {
			t.Errorf("agent suffix lacks %q", want)
		}
	}
	for _, want := range []string{`- Agent title: "Docs"`, "- Shared folder: /d/ws/two", "on the branch droid/docs"} {
		if !strings.Contains(sb, want) {
			t.Errorf("other agent suffix lacks %q", want)
		}
	}
}

func toolDescription(t *testing.T, name string) string {
	t.Helper()
	for _, tool := range toolList {
		if tool["name"] == name {
			d, _ := tool["description"].(string)
			return d
		}
	}
	t.Fatalf("no tool %s", name)
	return ""
}

func TestTaskToolDescriptionsStateStatusNotesAndLinks(t *testing.T) {
	update := toolDescription(t, ToolUpdateTask)
	for _, want := range []string{
		"in_review while the task waits on the user",
		"in_progress when work resumes",
		"done when it is delivered",
		"canceled when it is dropped",
		"notes replaces the whole text",
		"read the task first and keep what still applies",
		"remove_links matches a link by type and value",
		"remove the old link and add the new one in the same call",
	} {
		if !strings.Contains(update, want) {
			t.Errorf("update_task description lacks %q", want)
		}
	}
	create := toolDescription(t, ToolCreateTask)
	for _, want := range []string{"tasks/<id>/task.json", "agent session", "pull request", "shared file", "experiment"} {
		if !strings.Contains(create, want) {
			t.Errorf("create_task description lacks %q", want)
		}
	}
	del := toolDescription(t, ToolDeleteTask)
	for _, want := range []string{"created by mistake or a duplicate", "update_task instead"} {
		if !strings.Contains(del, want) {
			t.Errorf("delete_task description lacks %q", want)
		}
	}
}

func TestLedgerSkillUsesPercentAndLimitsSummaryRemainingWorkAndHistory(t *testing.T) {
	for _, want := range []string{
		`"progressEstimate": 65`,
		"whole number from 0 to 100",
		"`100` when done",
		"Omit it until work toward the finish line has started",
		"never write `0` as a placeholder",
		"Avoid writing `1`",
		"at most 80 words",
		"at most four non-nested Markdown bullets, each under 10 words",
		"their decisions, the deliverables they asked for, and important results",
		"Routine progress, checks, fixes and agent activity get no entry",
		"`progressEstimate: 100`",
		"at most 3 items per deliverable",
	} {
		if !strings.Contains(ledgerSkill, want) {
			t.Errorf("ledger skill lacks %q", want)
		}
	}
	for _, bad := range []string{
		"`[0, 1]`",
		"0.65",
		`"progressEstimate": 0.4`,
		"`progressEstimate: 1`",
		"`progressEstimate: 0`",
	} {
		if strings.Contains(ledgerSkill, bad) {
			t.Errorf("ledger skill still has %q", bad)
		}
	}
}

func TestCoordinatorVisualCaptureDefaultsToDroid(t *testing.T) {
	var c Coordinator
	if got := c.visualCapture(); got != VisualCaptureDroid {
		t.Errorf("default visual capture = %v, want droid", got)
	}
	c.cfg.VisualCapture = func() VisualCapture { return VisualCaptureOff }
	if got := c.visualCapture(); got != VisualCaptureOff {
		t.Errorf("visual capture = %v, want off", got)
	}
}

func TestWorkstreamSessionsTakeTheConfiguredVisualCaptureMode(t *testing.T) {
	f := newFixture(t, fakeScenarioOK())
	f.c.cfg.VisualCapture = func() VisualCapture { return VisualCaptureOff }
	made := f.create("", "")
	orch := f.initialized(made.OrchestratorID)
	if strings.Contains(orch.SystemPrompt.Append, "Expect evidence for user-visible UI changes") {
		t.Error("orchestrator asks for visual evidence while visual capture is off")
	}
	if !strings.Contains(orch.SystemPrompt.Append, "Evidence in the shared folder is in evidence/") {
		t.Error("orchestrator lacks the off evidence rules")
	}
	id := f.spawn(made.OrchestratorID, "API", "Move /pay to gRPC.")
	ag := f.initialized(id)
	if strings.Contains(ag.SystemPrompt.Append, "Save each capture") {
		t.Error("agent asks for captures while visual capture is off")
	}
	if !strings.Contains(ag.SystemPrompt.Append, "If the user or orchestrator asks for visual evidence") {
		t.Error("agent lacks the on-demand evidence rules")
	}
}

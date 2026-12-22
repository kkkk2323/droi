package workstream

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/jsonrender"
	"github.com/kkkk2323/droi/apps/native/pkg/mdblocks"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
)

// droidSkills are the skills droid 1.36.1 offers an ordinary Session by
// itself, as daemon.list_skills names them. A Workstream skill with one of
// these names would take its place in every Session.
var droidSkills = []string{
	"agent-browser", "tuistory", "init", "deliver", "migrate", "install-code-review", "install-triage", "review", "simplify",
	"fix-pull-request", "session-navigation", "suggest-automations", "pdf-document", "powerpoint", "excel", "word-document",
	"install-qa", "security-review", "deep-security-review", "incident", "shared-context", "wiki", "wiki-video-gen", "install-wiki", "browse-wiki",
}

var frontmatter = regexp.MustCompile(`(?s)\A---\nname: ([a-z0-9-]+)\ndescription: ([^\n]+)\n---\n\n# `)

func TestEachWorkstreamSkillIsASkillFileUnderItsOwnName(t *testing.T) {
	if len(Skills()) == 0 {
		t.Fatal("no skills")
	}
	for name, text := range Skills() {
		m := frontmatter.FindStringSubmatch(text)
		if m == nil {
			t.Fatalf("%s does not start with a name and a one-line description: %.120q", name, text)
		}
		if m[1] != name {
			t.Errorf("%s names itself %q", name, m[1])
		}
		// The description is in every Session's context, a Workstream's or not.
		if n := len(m[2]); n > 400 {
			t.Errorf("%s's description is %d characters; every Session pays for each", name, n)
		}
		if slices.Contains(droidSkills, name) {
			t.Errorf("%s would replace droid's own skill of that name in every Session", name)
		}
		if !slices.Contains(sessions.WorkstreamSkills, name) {
			t.Errorf("%s is not among sessions.WorkstreamSkills, so every Session's slash menu would offer it", name)
		}
	}
	if len(sessions.WorkstreamSkills) != len(Skills()) {
		t.Errorf("sessions.WorkstreamSkills %v, the overlay carries %d", sessions.WorkstreamSkills, len(Skills()))
	}
}

func TestTheGenerativeUISkillIsBuiltIn(t *testing.T) {
	skills := BuiltinSkills()
	text, ok := skills[SkillGenerativeUI]
	if !ok {
		t.Fatalf("BuiltinSkills = %v", skills)
	}
	m := frontmatter.FindStringSubmatch(text)
	if m == nil || m[1] != SkillGenerativeUI || len(m[2]) > 400 {
		t.Fatalf("frontmatter: %q", text[:min(len(text), 260)])
	}
	if _, hidden := Skills()[SkillGenerativeUI]; hidden {
		t.Error("generative-ui is also a Workstream skill")
	}
	if slices.Contains(sessions.WorkstreamSkills, SkillGenerativeUI) {
		t.Error("generative-ui is hidden from the slash menu as a Workstream skill")
	}
	for _, part := range []string{"```plot", "```diff", "```metrics", ":::tabs", ":::tab[", "<droid-visualization>"} {
		if !strings.Contains(text, part) {
			t.Errorf("the skill lacks %q", part)
		}
	}
}

func TestTheAutoresearchSkillNamesDroisToolsAndFiles(t *testing.T) {
	text := Skills()[sessions.SkillAutoresearch]
	for _, part := range []string{
		ToolSpawnAgent, ToolSendMessage, ToolListAgents, ToolUpdateTask, ToolWriteSharedFile, ToolReport,
		"autoresearch/playbook.md", "experiments/<task id>/<id>.json", "runs/<task id>/ideas.md",
		`{"type": "experiment", "value": "experiments/TASK-1/E-02.json"}`,
		"Continue: load the autoresearch skill.",
		// What a Session that leads no Workstream does with it.
		"New Workstream has a Research starter",
	} {
		if !strings.Contains(text, part) {
			t.Errorf("the skill lacks %q", part)
		}
	}
	// Factory's tool names are not Droi's.
	for _, part := range []string{"SpawnAgent", "UpdateTask", "ReadTask", "flock"} {
		if strings.Contains(text, part) {
			t.Errorf("the skill names %q", part)
		}
	}
}

// The file the skill shows the model is one the Host reads, and the link it
// shows is one update_task takes.
func TestTheAutoresearchSkillsExampleIsAnExperimentDroiReads(t *testing.T) {
	text := Skills()[sessions.SkillAutoresearch]
	m := regexp.MustCompile("(?s)```json\n(.*?)\n```").FindStringSubmatch(text)
	if m == nil {
		t.Fatal("no example")
	}
	e, err := parseExperiment("experiments/TASK-1/E-02.json", []byte(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	if e.Status != "kept" || e.Rank == nil || *e.Rank != 1 || len(e.Metrics) != 2 || !e.Metrics[0].Key || e.Metrics[0].Name != "suite_s" ||
		len(e.Links) != 1 || e.Links[0].Type != "document" || e.Links[0].Value != "logs/TASK-1/E-02.md" {
		b, _ := json.Marshal(e)
		t.Fatalf("the example reads as %s", b)
	}
	// Its numbers are what its words say: the delta, and the bar at twice the noise.
	first := e.Metrics[0]
	if got := (*first.Value - *first.Baseline) / *first.Baseline * 100; got < *first.Delta-0.05 || got > *first.Delta+0.05 {
		t.Errorf("delta %v, the values give %.2f", *first.Delta, got)
	}
	if bar := *first.Baseline - 2**first.Noise; !strings.Contains(e.Notes, "at most 91 s") || bar != 91 {
		t.Errorf("the bar is %v; notes %q", bar, e.Notes)
	}
	link := regexp.MustCompile("`add_links: (\\[.*?\\])`").FindStringSubmatch(text)
	if link == nil {
		t.Fatal("no link example")
	}
	var raw []any
	if err := json.Unmarshal([]byte(link[1]), &raw); err != nil {
		t.Fatal(err)
	}
	links, err := parseTaskLinksArg(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := validateTaskLinks(links); err != nil {
		t.Fatalf("the skill's link example: %v", err)
	}
}

func TestOnlyTheResearchStarterHasABrief(t *testing.T) {
	if b, ok := starterBrief(""); b != "" || !ok {
		t.Errorf("no starter: %q, %v", b, ok)
	}
	if b, ok := starterBrief(" research "); !ok || !strings.Contains(b, `the skill "autoresearch"`) {
		t.Errorf("research: %q, %v", b, ok)
	}
	if _, ok := starterBrief("defense"); ok {
		t.Error("a starter Droi does not have was taken")
	}
}

func TestTheResearchStarterBriefsTheOrchestratorBeforeTheGoal(t *testing.T) {
	f := newFixture(t, fakeScenarioOK())
	type sent struct {
		SessionID     string `json:"sessionId"`
		Text          string `json:"text"`
		SkipAgentLoop bool   `json:"skipAgentLoop"`
		Visibility    string `json:"visibility"`
	}
	sentTo := func(id string) []sent {
		var out []sent
		for _, p := range f.requests("daemon.add_user_message") {
			var m sent
			_ = json.Unmarshal(p, &m)
			if m.SessionID == id {
				out = append(out, m)
			}
		}
		return out
	}
	made, err := f.c.Create(f.ctx, gateway.NewWorkstream{
		Title: "Faster build", Workspace: f.repo, Goal: "Make the build faster.", Starter: gateway.WorkstreamStarterResearch, Model: "glm-5.3-flash",
	})
	if err != nil {
		t.Fatal(err)
	}
	got := sentTo(made.OrchestratorID)
	if len(got) != 2 {
		t.Fatalf("%d messages to the orchestrator: %+v", len(got), got)
	}
	// The brief is for the model alone and starts no turn; the goal does.
	if brief := got[0]; !brief.SkipAgentLoop || brief.Visibility != "llm_only" ||
		!strings.HasPrefix(brief.Text, "<system-reminder>\nThis Workstream was started with the Research starter") ||
		!strings.HasSuffix(brief.Text, "\n</system-reminder>") || !strings.Contains(brief.Text, `the skill "autoresearch"`) {
		t.Errorf("the brief %+v", brief)
	}
	if goal := got[1]; goal.SkipAgentLoop || goal.Visibility != "" || goal.Text != "Make the build faster." {
		t.Errorf("the goal %+v", goal)
	}

	// Without a goal the brief waits for the user's first message.
	alone, err := f.c.Create(f.ctx, gateway.NewWorkstream{Title: "Faster tests", Workspace: f.repo, Starter: gateway.WorkstreamStarterResearch, Model: "glm-5.3-flash"})
	if err != nil {
		t.Fatal(err)
	}
	if got := sentTo(alone.OrchestratorID); len(got) != 1 || !got[0].SkipAgentLoop {
		t.Errorf("a starter without a goal sent %+v", got)
	}

	// No starter, no brief.
	plain := f.create("", "")
	if got := sentTo(plain.OrchestratorID); len(got) != 1 || got[0].SkipAgentLoop || got[0].Visibility != "" {
		t.Errorf("a Workstream without a starter was sent %+v", got)
	}

	// A starter this Droi does not have is refused before any Session starts.
	before := len(f.requests("daemon.initialize_session"))
	_, err = f.c.Create(f.ctx, gateway.NewWorkstream{Title: "Patch CVEs", Workspace: f.repo, Starter: "defense"})
	var refused *gateway.RefusedRequest
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), `no starter "defense"`) {
		t.Fatalf("an unknown starter: %v", err)
	}
	if n := len(f.requests("daemon.initialize_session")); n != before {
		t.Fatalf("a refused starter started %d Sessions", n-before)
	}
}

// extractSkillFence reads the first fence starting with marker (such as
// "```plot") from text, returning its info string and body.
func extractSkillFence(t *testing.T, text, marker string) (info, body string) {
	t.Helper()
	start := strings.Index(text, marker)
	if start < 0 {
		t.Fatalf("no %s fence", marker)
	}
	lineEnd := strings.IndexByte(text[start:], '\n')
	if lineEnd < 0 {
		t.Fatalf("unclosed %s opener", marker)
	}
	line := text[start : start+lineEnd]
	n := 0
	for n < len(line) && line[n] == '`' {
		n++
	}
	info = strings.TrimSpace(line[n:])
	bodyStart := start + lineEnd + 1
	closeMarker := "\n" + strings.Repeat("`", n)
	end := strings.Index(text[bodyStart:], closeMarker)
	if end < 0 {
		t.Fatalf("unclosed %s fence", marker)
	}
	return info, text[bodyStart : bodyStart+end]
}

func TestTheGenerativeUISkillExamplesParse(t *testing.T) {
	text := BuiltinSkills()[SkillGenerativeUI]
	if text == "" {
		t.Fatal("no generative-ui skill")
	}

	info, body := extractSkillFence(t, text, "```plot")
	plot := mdblocks.ParsePlot(info, body+"\n")
	if !plot.HasData() || plot.Type != "line" || plot.Title != "API latency" || plot.Unit != "ms" || len(plot.Series) != 2 || plot.Series[0].Name != "p50" || plot.Series[1].Name != "p95" {
		t.Fatalf("plot example = %+v", plot)
	}

	info, body = extractSkillFence(t, text, "```diff")
	diff := mdblocks.ParseDiff(info, body+"\n")
	if !diff.Recognized || len(diff.Files) != 1 || diff.Files[0].DisplayName() != "src/auth.ts" || diff.Added != 2 || diff.Deleted != 1 || diff.Title != "Refresh token" {
		t.Fatalf("diff example = %+v", diff)
	}

	info, body = extractSkillFence(t, text, "```metrics")
	metrics := mdblocks.ParseMetrics(info, body+"\n")
	if metrics.Title != "Release health" || len(metrics.Items) != 3 || metrics.Items[0].Label != "Requests" || metrics.Items[1].Delta != "-32ms" {
		t.Fatalf("metrics example = %+v", metrics)
	}

	// The tabs example sits in a 4-backtick fence, so the outer fence is
	// literal Markdown, and its inner content parses as three tabs.
	start := strings.Index(text, "````markdown")
	if start < 0 {
		t.Fatal("no tabs example fence")
	}
	end := strings.Index(text[start:], "\n````")
	if end < 0 {
		t.Fatal("unclosed tabs example fence")
	}
	rawFence := text[start : start+end+len("\n````")]
	if segs := jsonrender.SplitReply(rawFence); len(segs) != 1 || segs[0].Kind != jsonrender.Markdown {
		t.Fatalf("tabs example fence was parsed as blocks: %+v", segs)
	}
	_, tabsBody := extractSkillFence(t, text, "````markdown")
	segs := jsonrender.SplitReply(tabsBody)
	if len(segs) != 1 || segs[0].Kind != jsonrender.Tabs || segs[0].Tabs == nil || len(segs[0].Tabs.Tabs) != 3 {
		t.Fatalf("tabs example = %+v", segs)
	}
	labels := []string{segs[0].Tabs.Tabs[0].Label, segs[0].Tabs.Tabs[1].Label, segs[0].Tabs.Tabs[2].Label}
	if !slices.Equal(labels, []string{"Summary", "Chart", "Notes"}) {
		t.Fatalf("tab labels = %v", labels)
	}
	chart := segs[0].Tabs.Tabs[1].Content
	pinfo, pbody := extractSkillFence(t, chart, "```plot")
	if p := mdblocks.ParsePlot(pinfo, pbody+"\n"); !p.HasData() || p.Title != "Latency" {
		t.Fatalf("plot inside tabs example = %+v", p)
	}
}

package sessionview

import (
	"image"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
	"github.com/kkkk2323/droi/apps/native/pkg/workstream"
)

func TestIconsHaveContrastForStatusDots(t *testing.T) {
	for _, name := range theme.Names {
		tok := theme.Of(name)
		working := statusDot(tok, tok.Info, tok.InfoForeground)
		waiting := statusDot(tok, tok.Attention, tok.AttentionForeground)
		wc, ac := contrastRatio(working, tok.Background), contrastRatio(waiting, tok.Background)
		t.Logf("%s: working %.2f:1, waiting %.2f:1", name, wc, ac)
		if wc < 3 {
			t.Errorf("%s: working dot contrast %.2f:1, want >= 3:1", name, wc)
		}
		if ac < 3 {
			t.Errorf("%s: waiting dot contrast %.2f:1, want >= 3:1", name, ac)
		}
	}
	tok := theme.Of(theme.Light)
	if got := statusDot(tok, tok.Attention, tok.AttentionForeground); got != tok.AttentionForeground {
		t.Errorf("Light waiting dot = %v, want AttentionForeground %v", got, tok.AttentionForeground)
	}
}

func TestAgentLinkLookByState(t *testing.T) {
	k := kit.New(theme.Light, theme.FontChoice(""), theme.TextSize(""), 1)
	tok := k.T
	m := &Markdown{Agent: func(id string) (AgentInfo, bool) {
		if id == "nobody" {
			return AgentInfo{}, false
		}
		return AgentInfo{Title: id, State: id}, true
	}}
	cases := []struct {
		state      string
		wantRGB    s.Color
		wantHollow bool
		wantA      uint8
	}{
		{AgentStateWorking, tok.Foreground, false, 255},
		{AgentStateWaiting, tok.Foreground, false, 254},
		{AgentStateIdle, tok.Foreground, false, 253},
		{AgentStateArchived, tok.MutedForeground, true, 255},
	}
	for _, c := range cases {
		got, ok := m.linkColor(k, "agent://"+c.state)
		if !ok {
			t.Fatalf("linkColor(%s) not handled", c.state)
		}
		if got.R != c.wantRGB.R || got.G != c.wantRGB.G || got.B != c.wantRGB.B || got.A != c.wantA {
			t.Errorf("%s text color = %+v, want RGB %+v A %d", c.state, got, c.wantRGB, c.wantA)
		}
		info := AgentInfo{State: c.state}
		look := agentLinkLook(k, info, true)
		if look.dot.hollow != c.wantHollow {
			t.Errorf("%s hollow = %v, want %v", c.state, look.dot.hollow, c.wantHollow)
		}
	}
	// Waiting uses the stronger Light orange so its 6px dot reaches 3:1.
	wait := agentLinkLook(k, AgentInfo{State: AgentStateWaiting}, true)
	if wait.dot.color != tok.AttentionForeground {
		t.Errorf("Light waiting dot = %v, want AttentionForeground %v", wait.dot.color, tok.AttentionForeground)
	}
	// Empty State keeps the old Waiting bool meaning.
	if got := normalizeAgentState(AgentInfo{Waiting: true}); got != AgentStateWaiting {
		t.Errorf("Waiting fallback state = %q, want waiting", got)
	}
	if got := normalizeAgentState(AgentInfo{}); got != AgentStateIdle {
		t.Errorf("empty state = %q, want idle", got)
	}
	// Missing agent target is muted and hollow.
	missing, ok := m.linkColor(k, "agent://nobody")
	if !ok {
		t.Fatal("missing agent link not handled")
	}
	if missing.R != tok.MutedForeground.R || missing.G != tok.MutedForeground.G || missing.B != tok.MutedForeground.B {
		t.Errorf("missing agent color = %+v, want MutedForeground", missing)
	}
}

func TestTaskLinkLookByStatus(t *testing.T) {
	k := kit.New(theme.Light, theme.FontChoice(""), theme.TextSize(""), 1)
	tok := k.T
	statuses := []string{"todo", "in_progress", "in_review", "done", "canceled"}
	seen := map[s.Color]bool{}
	for _, st := range statuses {
		look := taskLinkLook(k, TaskInfo{ID: "TASK-1", Status: st}, true)
		key := encodedLinkColor(look.text, look.step)
		if seen[key] {
			t.Errorf("status %q shares its LinkColor key %+v; state rebuild would miss it", st, key)
		}
		seen[key] = true
		if st == "canceled" {
			if look.text.R != tok.MutedForeground.R || look.text.G != tok.MutedForeground.G || look.text.B != tok.MutedForeground.B {
				t.Errorf("canceled task text color = %+v, want MutedForeground", look.text)
			}
		}
	}
	if !taskLinkLook(k, TaskInfo{ID: "TASK-1", Status: "canceled"}, true).dot.hollow {
		t.Error("canceled task dot should be hollow")
	}
	if taskLinkLook(k, TaskInfo{ID: "TASK-1", Status: "in_progress"}, true).dot.hollow {
		t.Error("in_progress task dot should be filled")
	}
}

func TestLinkIconsLeaveBreathingGap(t *testing.T) {
	k := kit.New(theme.Light, theme.FontChoice(""), theme.TextSize(""), 1)
	m := linkTestMarkdown()
	for _, dest := range []string{"agent://ok", "task://TASK-7", "document://notes/plan.md"} {
		obj, ok := m.linkIcon(k, dest, 13)
		if !ok {
			t.Fatalf("linkIcon(%s) not handled", dest)
		}
		if got := obj.Width - (obj.Height + obj.Depth); got < k.Px(4)-0.01 {
			t.Errorf("%s icon width %.1f leaves %.1fpx gap, want >= %.1fpx", dest, obj.Width, got, k.Px(4))
		}
	}
}

func TestExternalLinksUseInkBlueAndBadge(t *testing.T) {
	k := kit.New(theme.Light, theme.FontChoice(""), theme.TextSize(""), 1)
	m := &Markdown{}
	if c, ok := m.linkColor(k, "https://example.com"); ok || c.IsSet() {
		t.Errorf("external link overrode Theme.Link: %+v, %v", c, ok)
	}
	if _, ok := m.linkIcon(k, "https://example.com", 13); !ok {
		t.Error("external link got no badge icon")
	}
	if fill := m.linkPreview(k, "https://example.com"); fill == nil {
		t.Error("external link got no Preview fill")
	}
	o := m.Options(k, MarkdownStyle{Size: 13})
	want := k.T.Foreground.Mix(k.T.Tint, 0.55)
	if o.Theme.Link != want {
		t.Errorf("markdown Theme.Link = %+v, want ink blue %+v", o.Theme.Link, want)
	}
	if o.Theme.LinkWeight != s.Medium {
		t.Errorf("markdown Theme.LinkWeight = %v, want Medium", o.Theme.LinkWeight)
	}
}

func linkTestMarkdown() *Markdown {
	return &Markdown{
		Agent: func(id string) (AgentInfo, bool) {
			switch id {
			case "7b1f6a5c-1111-2222-3333-444455556666":
				return AgentInfo{Title: "Workstream 后端", State: AgentStateWorking, Activity: "Splitting API and event stream"}, true
			case "old":
				return AgentInfo{Title: "Old plan", State: AgentStateArchived}, true
			}
			return AgentInfo{}, false
		},
		Task: func(id string) (TaskInfo, bool) {
			switch id {
			case "TASK-7":
				return TaskInfo{ID: "TASK-7", Title: "Fix login flow", Status: "in_progress"}, true
			case "TASK-8":
				return TaskInfo{ID: "TASK-8", Title: "Add docs", Status: "todo"}, true
			}
			return TaskInfo{}, false
		},
	}
}

func renderWorkstreamLinks(t *testing.T, m *Markdown, src string) *ui.Tester {
	t.Helper()
	ui.TakeTurn(t)
	theme.RegisterFonts()
	k := kit.New(theme.Light, theme.FontChoice(""), theme.TextSize(""), 1)
	o := m.Options(k, MarkdownStyle{Size: 13})
	o.OnLink = func(string) bool { return true }
	tt := ui.NewTester(func() {
		k.BindTheme()
		ui.Column().Style(s.Width(s.Fill), s.Padding(k.Px(16))).Children(func() {
			markdown.View(src, o)
		})
	}, 720, 320)
	t.Cleanup(func() { assertCleanReactive(t, tt) })
	tt.Frame()
	return tt
}

func hoverRoleLink(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	var bounds ui.Rect
	found := false
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleLink && strings.HasPrefix(a.Name, name) {
			bounds, found = a.Bounds, true
			break
		}
	}
	if !found {
		t.Fatalf("no link %q; access: %+v", name, tt.AccessAll())
	}
	tt.MoveTo(ui.Point{X: bounds.X + bounds.W/2, Y: bounds.Y + bounds.H/2})
	tt.Advance(time.Second)
}

func assertNoRawURIs(t *testing.T, tt *ui.Tester, banned ...string) {
	t.Helper()
	texts := strings.Join(tt.Texts(), "\n")
	for _, b := range banned {
		if strings.Contains(texts, b) {
			t.Errorf("tooltip texts contain %q: %q", b, texts)
		}
	}
}

func TestWorkstreamLinkTooltips(t *testing.T) {
	m := linkTestMarkdown()
	m.CodeLink = workstream.TaskCodeLink
	src := "Ask [Backend](agent://7b1f6a5c-1111-2222-3333-444455556666) and [Old plan](agent://old), [Ghost](agent://missing-uuid).\n\n" +
		"Read [plan.md](document://notes/plan.md) and [TASK-7](task://TASK-7) or `TASK-8`.\n"
	tt := renderWorkstreamLinks(t, m, src)

	hoverRoleLink(t, tt, "Backend")
	if !tt.HasText("Working · Workstream 后端") || !tt.HasText("Splitting API and event stream") {
		t.Errorf("agent tooltip missing: %q", tt.Texts())
	}
	assertNoRawURIs(t, tt, "agent://", "7b1f6a5c-1111-2222-3333-444455556666")

	tt.MoveTo(ui.Point{X: 0, Y: 0})
	tt.Advance(time.Second)
	hoverRoleLink(t, tt, "Old plan")
	if !tt.HasText("Archived · Old plan") || !tt.HasText("Open agent") {
		t.Errorf("archived tooltip missing: %q", tt.Texts())
	}
	assertNoRawURIs(t, tt, "agent://old")

	tt.MoveTo(ui.Point{X: 0, Y: 0})
	tt.Advance(time.Second)
	hoverRoleLink(t, tt, "Ghost")
	if !tt.HasText("Unavailable") || !tt.HasText("Not available for this workstream") {
		t.Errorf("missing agent tooltip: %q", tt.Texts())
	}
	assertNoRawURIs(t, tt, "agent://", "missing-uuid")

	tt.MoveTo(ui.Point{X: 0, Y: 0})
	tt.Advance(time.Second)
	hoverRoleLink(t, tt, "plan.md")
	if !tt.HasText("File · plan.md") || !tt.HasText("Open document plan.md") {
		t.Errorf("document tooltip missing: %q", tt.Texts())
	}
	assertNoRawURIs(t, tt, "document://", "notes/plan.md")

	tt.MoveTo(ui.Point{X: 0, Y: 0})
	tt.Advance(time.Second)
	hoverRoleLink(t, tt, "TASK-7")
	if !tt.HasText("Task · TASK-7") || !tt.HasText("In progress · Fix login flow") {
		t.Errorf("task link tooltip missing: %q", tt.Texts())
	}
	assertNoRawURIs(t, tt, "task://")

	tt.MoveTo(ui.Point{X: 0, Y: 0})
	tt.Advance(time.Second)
	hoverRoleLink(t, tt, "TASK-8")
	if !tt.HasText("Task · TASK-8") || !tt.HasText("Todo · Add docs") {
		t.Errorf("TASK-n code tooltip missing: %q", tt.Texts())
	}
	assertNoRawURIs(t, tt, "task://")
}

func countNear(img *image.RGBA, r ui.Rect, c s.Color, tol int) int {
	n := 0
	for y := max(0, int(r.Y)); y < min(img.Bounds().Dy(), int(r.Y+r.H)); y++ {
		for x := max(0, int(r.X)); x < min(img.Bounds().Dx(), int(r.X+r.W)); x++ {
			p := img.RGBAAt(x, y)
			if absInt(int(p.R)-int(c.R)) <= tol && absInt(int(p.G)-int(c.G)) <= tol && absInt(int(p.B)-int(c.B)) <= tol {
				n++
			}
		}
	}
	return n
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// TestAgentLinkDotFollowsState changes the agent's state behind a reactive
// revision and checks the paragraph rebuilds and repaints its dot.
func TestAgentLinkDotFollowsState(t *testing.T) {
	ui.TakeTurn(t)
	theme.RegisterFonts()
	k := kit.New(theme.Light, theme.FontChoice(""), theme.TextSize(""), 1)
	rev := ui.NewSignal(0)
	state := AgentStateWorking
	m := &Markdown{
		Agent: func(id string) (AgentInfo, bool) {
			return AgentInfo{Title: "Backend", State: state}, true
		},
		WorkstreamRev: func() uint64 { return uint64(rev.Get()) },
	}
	o := m.Options(k, MarkdownStyle{Size: 13})
	o.OnLink = func(string) bool { return true }
	tt := ui.NewTester(func() {
		k.BindTheme()
		ui.Column().Style(s.Width(s.Fill), s.Padding(k.Px(16))).Children(func() {
			markdown.View("See [Backend](agent://a).\n", o)
		})
	}, 600, 160)
	tt.Frame()
	link, ok := tt.AccessByRole(ui.RoleLink, "Backend")
	if !ok {
		t.Fatalf("no Backend link: %+v", tt.AccessAll())
	}
	band := ui.Rect{X: link.Bounds.X - k.Px(12), Y: link.Bounds.Y, W: link.Bounds.W + k.Px(12), H: link.Bounds.H}
	blue := countNear(tt.Image(), band, k.T.Info, 60)
	if blue == 0 {
		t.Fatalf("working dot not painted blue in %+v", band)
	}
	waiting := k.T.AttentionForeground
	if countNear(tt.Image(), band, waiting, 30) > 0 {
		t.Fatalf("working dot already has Light waiting orange")
	}

	state = AgentStateWaiting
	rev.Set(1)
	tt.Frame()
	if got := countNear(tt.Image(), band, waiting, 40); got == 0 {
		t.Errorf("waiting dot not repainted in AttentionForeground after state change")
	}
	if got := countNear(tt.Image(), band, k.T.Info, 40); got > 0 {
		t.Errorf("working blue remains after state change (%d pixels)", got)
	}
}

func TestTaskToolRowsRender(t *testing.T) {
	ui.TakeTurn(t)
	theme.RegisterFonts()
	k := kit.New(theme.Light, theme.FontChoice(""), theme.TextSize(""), 1)
	v := New("s-test", Env{Kit: func() *kit.Kit { return k }})
	tools := []string{
		transcript.ToolCreateTask,
		transcript.ToolReadTask,
		transcript.ToolListTasks,
		transcript.ToolUpdateTask,
		transcript.ToolDeleteTask,
	}
	tt := ui.NewTester(func() {
		k.BindTheme()
		ui.Column().Style(s.Width(s.Fill), s.Padding(k.Px(16))).Children(func() {
			for i, tool := range tools {
				id := "TASK-" + string(rune('1'+i))
				call := &transcript.ToolCall{
					Use:   protocol.ToolUse{ID: "call-" + id},
					Input: map[string]any{"task_id": id},
				}
				v.workstreamRow(call, tool)
			}
		})
	}, 720, 360)
	t.Cleanup(func() { assertCleanReactive(t, tt) })
	tt.Frame()
	for i := range tools {
		id := "TASK-" + string(rune('1'+i))
		if !tt.HasText(id) {
			t.Errorf("task row %s missing from %q", id, tt.Texts())
		}
	}
	for _, line := range []string{"Creating task", "Reading task", "Listing tasks", "Updating task", "Deleting task"} {
		if !tt.HasText(line) {
			t.Errorf("task row line %q missing from %q", line, tt.Texts())
		}
	}
}

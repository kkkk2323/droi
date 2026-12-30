package app

import (
	"image"
	"image/draw"
	"math"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// listenersFixture is a Workstream with two read-only listeners and two
// ordinary idle agents, plus one archived listener. The automations cover
// an active schedule, an active webhook, an all-paused schedule, and an
// agent with no automation.
func listenersFixture() (gateway.Workstream, *fakeAutomations) {
	now := time.Now()
	at := func(d time.Duration) string { return now.Add(-d).UTC().Format(time.RFC3339) }
	created := at(time.Hour)
	w := paymentWorkstream()
	w.Agents = []gateway.WorkstreamAgent{
		{SessionID: "agent-1", Title: "gRPC endpoints", Branch: "droi/grpc-endpoints", CreatedAt: created, LastActivityAt: at(13 * time.Minute)},
		{SessionID: "agent-2", Title: "Client switch", Branch: "droi/client-switch", CreatedAt: created, LastActivityAt: at(19 * time.Minute)},
		{SessionID: "listener-1", Title: "Build watcher", CreatedAt: created, LastActivityAt: at(2 * time.Minute), Unattended: true},
		{SessionID: "listener-2", Title: "Alert watcher", CreatedAt: created, LastActivityAt: at(7 * time.Minute), Unattended: true},
		{SessionID: "listener-old", Title: "Old watcher", CreatedAt: created, LastActivityAt: at(30 * time.Minute), Unattended: true, ArchivedAt: created},
	}
	auto := &fakeAutomations{
		list: []gateway.Automation{
			{ID: "flow-sched", Name: "Build watch", TargetSessionID: "listener-1", Schedule: "*/5 * * * *"},
			{ID: "alert-hook", Name: "Alert intake", TargetSessionID: "listener-2", TriggerMode: automations.TriggerModeWebhook, WebhookProvider: automations.WebhookProviderGeneric},
			{ID: "grpc-night", Name: "Nightly check", TargetSessionID: "agent-1", Schedule: "0 9 * * *", Paused: true},
		},
		runs:       map[string][]gateway.AutomationRun{},
		deliveries: map[string][]gateway.AutomationDelivery{},
	}
	return w, auto
}

func assertNear(t *testing.T, what string, got, want float32) {
	t.Helper()
	if math.Abs(float64(got-want)) > 0.5 {
		t.Fatalf("%s = %.1f, want %.1f", what, got, want)
	}
}

func TestListenersGroupOrderCountsStatusAndAutomationTriggers(t *testing.T) {
	w, auto := listenersFixture()
	h := automationsHarnessWithWorkstreamsOn(t, workstreamsScenario(), auto, &fakeWorkstreams{list: []gateway.Workstream{w}}, nil)
	closeTransport(t, h)
	h.openOrchestrator()
	h.tt.Resize(1200, 900)
	h.frame()
	h.until("listeners and idle rows", func() bool {
		return h.hasText("Listeners") && h.hasText("Idle") &&
			h.finds("Build watcher, Listener") &&
			h.finds("Alert watcher, Listener") &&
			h.finds("gRPC endpoints, Idle") &&
			h.finds("Client switch, Idle") &&
			h.hasText("4 idle")
	})
	if !(h.indexOfText("Listeners") < h.indexOfText("Idle")) {
		t.Fatalf("Listeners group is not above Idle: %q", h.tt.Texts())
	}
	if !(h.indexOfText("Build watcher") < h.indexOfText("Alert watcher")) {
		t.Fatalf("listener rows not sorted by recent activity: %q", h.tt.Texts())
	}
	if !(h.indexOfText("gRPC endpoints") < h.indexOfText("Client switch")) {
		t.Fatalf("idle rows not sorted by recent activity: %q", h.tt.Texts())
	}
	// Archived listeners stay in Archived, not in Listeners.
	if h.finds("Old watcher, Archived") {
		t.Fatal("archived listener shows before Archived is opened")
	}
	// The trigger labels distinguish event and schedule automations; the
	// all-paused trigger says so in its accessible name.
	flowTrigger := "View automations for Build watcher"
	alertTrigger := "View automations for Alert watcher"
	grpcTrigger := "View automations for gRPC endpoints (all paused)"
	for _, label := range []string{flowTrigger, alertTrigger, grpcTrigger} {
		if _, ok := h.tt.AccessByRole(ui.RoleButton, label); !ok {
			t.Fatalf("missing automation trigger %q: %+v", label, h.tt.AccessAll())
		}
	}
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "View automations for Client switch"); ok {
		t.Fatal("agent without automations has a trigger")
	}

	// Every row has the same main button width, title left edge, trigger
	// slot, and time right edge. The empty slot keeps the no-automation row
	// aligned with the automated rows.
	rows := []struct {
		label, title, time string
	}{
		{"Build watcher, Listener", "Build watcher", "2m"},
		{"Alert watcher, Listener", "Alert watcher", "7m"},
		{"gRPC endpoints, Idle", "gRPC endpoints", "13m"},
		{"Client switch, Idle", "Client switch", "19m"},
	}
	mainBounds := make([]ui.Rect, len(rows))
	titleX := make([]float32, len(rows))
	timeRight := make([]float32, len(rows))
	for i, row := range rows {
		info, ok := h.tt.AccessByRole(ui.RoleButton, row.label)
		if !ok {
			t.Fatalf("missing row %q", row.label)
		}
		mainBounds[i] = info.Bounds
		title, ok := h.tt.Find(row.title)
		if !ok {
			t.Fatalf("missing title %q", row.title)
		}
		titleX[i] = title.X
		clock, ok := h.tt.Find(row.time)
		if !ok {
			t.Fatalf("missing time %q: %q", row.time, h.tt.Texts())
		}
		timeRight[i] = clock.X + clock.W
	}
	for i := range rows {
		assertNear(t, "main button width "+rows[i].label, mainBounds[i].W, mainBounds[0].W)
		assertNear(t, "title left "+rows[i].title, titleX[i], titleX[0])
		assertNear(t, "time right "+rows[i].time, timeRight[i], timeRight[0])
	}
	for _, tc := range []struct {
		label string
		row   int
	}{
		{flowTrigger, 0},
		{alertTrigger, 1},
		{grpcTrigger, 2},
	} {
		info, ok := h.tt.AccessByRole(ui.RoleButton, tc.label)
		if !ok {
			t.Fatalf("missing trigger %q", tc.label)
		}
		assertNear(t, "trigger size "+tc.label, info.Bounds.W, 24)
		assertNear(t, "trigger height "+tc.label, info.Bounds.H, 24)
		assertNear(t, "trigger X "+tc.label, info.Bounds.X, mainBounds[tc.row].X+mainBounds[tc.row].W+4)
	}

	// A working listener stays in Listeners, keeps its status and activity,
	// counts as working, and can be stopped by Stop all.
	h.notifyState("listener-1", "thinking")
	h.until("working listener", func() bool {
		return h.finds("Build watcher, Listener, Working") && h.hasText("1 working · 3 idle")
	})
	if !(h.indexOfText("Build watcher") < h.indexOfText("Alert watcher")) {
		t.Fatalf("working listener moved out of Listeners: %q", h.tt.Texts())
	}
	h.click("Stop all")
	h.until("stop all lists the working listener", func() bool {
		return h.hasText("1 working agent will stop: Build watcher") && h.hasText("Agents waiting on you stay open.")
	})
	h.tt.Key(0, ui.KeyEscape)
	h.until("stop all closed", func() bool { return !h.hasText("Stop all working agents?") })
	h.notifyState("listener-1", "idle")
	h.until("listener idle again", func() bool {
		return h.finds("Build watcher, Listener") && h.hasText("4 idle")
	})

	// Archived listeners stay in Archived, outside the Listeners group.
	h.click("Archived")
	h.until("archived listener", func() bool { return h.finds("Old watcher, Archived") })

	// Listeners folds like any other group.
	h.click("Listeners")
	h.until("listeners folded", func() bool {
		return !h.finds("Build watcher, Listener") && h.finds("gRPC endpoints, Idle")
	})
	h.click("Listeners")
	h.until("listeners open again", func() bool { return h.finds("Build watcher, Listener") })
	h.assertClean()
}

// Compact density keeps the same row geometry, and the Chinese catalog uses
// the English Listener copy for the group, row role and trigger.
func TestListenersCompactDensityAndChineseCopy(t *testing.T) {
	w, auto := listenersFixture()
	h := automationsHarnessWithWorkstreamsOn(t, workstreamsScenario(), auto, &fakeWorkstreams{list: []gateway.Workstream{w}}, func(cfg *Config) {
		prefs.Density.Set(cfg.Prefs, string(theme.DensityCompact))
		prefs.WorkstreamPane.Set(cfg.Prefs, 320)
		prefs.Language.Set(cfg.Prefs, string(l10n.Chinese))
	})
	t.Cleanup(func() { l10n.Set("", "") })
	closeTransport(t, h)
	h.until("the Session list", func() bool { return h.hasText("Payment migration lead") })
	h.a.Go(Route{Name: "session", SessionID: "orch-1"})
	h.until("the page", func() bool { return h.finds("Workstream 标签页") })
	h.tt.Resize(1200, 800)
	h.frame()
	h.until("compact Chinese listeners", func() bool {
		return h.hasText("Listeners") && h.hasText("空闲") &&
			h.finds("Build watcher，Listener") &&
			h.finds("gRPC endpoints，空闲") &&
			h.hasText("4 个空闲")
	})
	for _, text := range append(h.tt.Texts(), h.tt.AccessAll()[0].Name) {
		if text == "只读监听" {
			t.Fatalf("old Chinese listener copy remains: %q", h.tt.Texts())
		}
	}
	for _, label := range []string{
		"查看 Build watcher 的自动化",
		"查看 Alert watcher 的自动化",
		"查看 gRPC endpoints 的自动化（已全部暂停）",
	} {
		if _, ok := h.tt.AccessByRole(ui.RoleButton, label); !ok {
			t.Fatalf("missing Chinese trigger %q", label)
		}
	}
	rows := []struct{ label, title, time string }{
		{"Build watcher，Listener", "Build watcher", "2 分钟"},
		{"Alert watcher，Listener", "Alert watcher", "7 分钟"},
		{"gRPC endpoints，空闲", "gRPC endpoints", "13 分钟"},
		{"Client switch，空闲", "Client switch", "19 分钟"},
	}
	mains := make([]ui.Rect, len(rows))
	rights := make([]float32, len(rows))
	titleX := make([]float32, len(rows))
	for i, row := range rows {
		info, ok := h.tt.AccessByRole(ui.RoleButton, row.label)
		if !ok {
			t.Fatalf("missing compact row %q: %q", row.label, h.tt.Texts())
		}
		mains[i] = info.Bounds
		assertNear(t, "compact row height", info.Bounds.H, 36)
		title, ok := h.tt.Find(row.title)
		if !ok {
			t.Fatalf("missing compact title %q", row.title)
		}
		titleX[i] = title.X
		clock, ok := h.tt.Find(row.time)
		if !ok {
			t.Fatalf("missing compact time %q: %q", row.time, h.tt.Texts())
		}
		rights[i] = clock.X + clock.W
	}
	for i := range rows {
		assertNear(t, "compact main width "+rows[i].label, mains[i].W, mains[0].W)
		assertNear(t, "compact title left "+rows[i].title, titleX[i], titleX[0])
		assertNear(t, "compact time right "+rows[i].time, rights[i], rights[0])
	}
	for _, tc := range []struct {
		label string
		row   int
	}{
		{"查看 Build watcher 的自动化", 0},
		{"查看 Alert watcher 的自动化", 1},
		{"查看 gRPC endpoints 的自动化（已全部暂停）", 2},
	} {
		info, ok := h.tt.AccessByRole(ui.RoleButton, tc.label)
		if !ok {
			t.Fatalf("missing compact trigger %q", tc.label)
		}
		assertNear(t, "compact trigger width "+tc.label, info.Bounds.W, 24)
		assertNear(t, "compact trigger height "+tc.label, info.Bounds.H, 24)
		assertNear(t, "compact trigger X "+tc.label, info.Bounds.X, mains[tc.row].X+mains[tc.row].W+4)
	}
	h.assertClean()
}

func TestAutomationRowIconChoosesWebhookOverClock(t *testing.T) {
	webhook := gateway.Automation{TriggerMode: automations.TriggerModeWebhook}
	scheduled := gateway.Automation{}
	active := gateway.Automation{}
	cases := []struct {
		name string
		list []gateway.Automation
		want string
	}{
		{"schedule only", []gateway.Automation{scheduled}, "clock"},
		{"webhook only", []gateway.Automation{webhook}, "webhook"},
		{"mixed prefers webhook", []gateway.Automation{active, webhook}, "webhook"},
	}
	for _, c := range cases {
		if got := wsAutomationRowIcon(c.list); got != c.want {
			t.Errorf("%s: wsAutomationRowIcon = %q, want %q", c.name, got, c.want)
		}
	}
}

// listenersScreenshotFixture shows the Chinese Agents panel with an active
// webhook listener, an active schedule listener, a plain idle agent, and an
// all-paused schedule agent.
func listenersScreenshotFixture() (gateway.Workstream, *fakeAutomations) {
	now := time.Now()
	at := func(d time.Duration) string { return now.Add(-d).UTC().Format(time.RFC3339) }
	created := at(time.Hour)
	w := paymentWorkstream()
	w.Agents = []gateway.WorkstreamAgent{
		{SessionID: "listener-1", Title: "构建监听", CreatedAt: created, LastActivityAt: at(20 * time.Second), Unattended: true},
		{SessionID: "listener-2", Title: "夜间巡检监听", CreatedAt: created, LastActivityAt: at(5 * time.Minute), Unattended: true},
		{SessionID: "agent-1", Title: "分诊中继", Branch: "droi/triage", CreatedAt: created, LastActivityAt: at(9 * time.Minute)},
		{SessionID: "agent-2", Title: "告警分诊", Branch: "droi/alerts", CreatedAt: created, LastActivityAt: at(14 * time.Minute)},
	}
	auto := &fakeAutomations{
		list: []gateway.Automation{
			{ID: "flow-hook", Name: "构建事件", TargetSessionID: "listener-1", TriggerMode: automations.TriggerModeWebhook, WebhookProvider: automations.WebhookProviderGeneric},
			{ID: "night-sched", Name: "夜间巡检", TargetSessionID: "listener-2", Schedule: "0 2 * * *"},
			{ID: "alert-sched", Name: "告警轮询", TargetSessionID: "agent-2", Schedule: "*/15 * * * *", Paused: true},
		},
		runs:       map[string][]gateway.AutomationRun{},
		deliveries: map[string][]gateway.AutomationDelivery{},
	}
	return w, auto
}

// TestListenersPanelScreenshot writes the real MyGo window crop used as the
// visual evidence for the Listeners group and automation triggers. Set
// DROI_LISTENERS_SHOT to an output PNG path to run it.
func TestListenersPanelScreenshot(t *testing.T) {
	outPath := os.Getenv("DROI_LISTENERS_SHOT")
	if outPath == "" {
		t.Skip("set DROI_LISTENERS_SHOT to write the Agents panel screenshot")
	}
	w, auto := listenersScreenshotFixture()
	h := automationsHarnessWithWorkstreamsOn(t, workstreamsScenario(), auto, &fakeWorkstreams{list: []gateway.Workstream{w}}, func(cfg *Config) {
		prefs.WorkstreamPane.Set(cfg.Prefs, 320)
		prefs.Language.Set(cfg.Prefs, string(l10n.Chinese))
	})
	t.Cleanup(func() { l10n.Set("", "") })
	closeTransport(t, h)
	h.until("the Session list", func() bool { return h.hasText("Payment migration lead") })
	h.a.Go(Route{Name: "session", SessionID: "orch-1"})
	h.until("the page", func() bool { return h.finds("Workstream 标签页") })
	h.until("the listeners screenshot state", func() bool {
		return h.hasText("Listeners") && h.hasText("空闲") &&
			h.finds("构建监听，Listener") &&
			h.finds("夜间巡检监听，Listener") &&
			h.finds("分诊中继，空闲") &&
			h.finds("告警分诊，空闲") &&
			h.hasText("查看 构建监听 的自动化") &&
			h.hasText("查看 夜间巡检监听 的自动化") &&
			h.hasText("查看 告警分诊 的自动化（已全部暂停）") &&
			h.hasText("刚刚") && h.hasText("5 分钟") && h.hasText("9 分钟") && h.hasText("14 分钟")
	})
	// Hover the first listener row so the screenshot shows the hover surface covering
	// the trailing webhook trigger.
	flow, ok := h.tt.AccessByRole(ui.RoleButton, "构建监听，Listener")
	if !ok {
		t.Fatalf("no Build watcher row: %q", h.tt.Texts())
	}
	h.tt.MoveTo(ui.Point{X: flow.Bounds.X + flow.Bounds.W/2, Y: flow.Bounds.Y + flow.Bounds.H/2})
	h.tt.Advance(time.Second)
	h.frame()
	img := h.tt.Image()
	panel, ok := h.tt.AccessByRole(ui.RoleGroup, "Workstream 面板")
	if !ok {
		t.Fatalf("no Workstream panel: %q", h.tt.Texts())
	}
	last, ok := h.tt.AccessByRole(ui.RoleButton, "告警分诊，空闲")
	if !ok {
		t.Fatalf("no last idle row: %q", h.tt.Texts())
	}
	scale := float32(img.Bounds().Dx()) / refW
	x0 := int(panel.Bounds.X * scale)
	x1 := int((panel.Bounds.X + panel.Bounds.W) * scale)
	y0 := int(panel.Bounds.Y * scale)
	bottom := last.Bounds.Y + last.Bounds.H + 16
	if maxBottom := panel.Bounds.Y + panel.Bounds.H; bottom > maxBottom {
		bottom = maxBottom
	}
	y1 := int(bottom * scale)
	x0, y0 = max(0, x0), max(0, y0)
	x1, y1 = min(img.Bounds().Dx(), x1), min(img.Bounds().Dy(), y1)
	crop := image.NewRGBA(image.Rect(0, 0, x1-x0, y1-y0))
	draw.Draw(crop, crop.Bounds(), img, image.Point{X: x0, Y: y0}, draw.Src)
	writePNG(outPath, crop)
	h.assertClean()
}

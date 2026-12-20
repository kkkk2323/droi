package app

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	droid "github.com/kkkk2323/droid-sdk-go"
	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/internal/computer"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/host"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droi/apps/native/pkg/sessiontimes"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// The reference screens are 1024x640 at 2x (tests/web/native-reference.spec.ts).
const refW, refH = 1024, 640

// harness is the window against a Fake Daemon: Update queues work for the
// test goroutine, which runs it before every frame, as the main thread would.
type harness struct {
	t     testing.TB
	d     *fakedaemon.Daemon
	gw    *gateway.Gateway
	ctl   *controller.Controller
	a     *App
	shown *ui.Signal[*App]
	tt    *ui.Tester

	mu       sync.Mutex
	queue    []func()
	addition string
	// scratchRoot is the Scratch folder the Gateway makes Workspaces in;
	// transcripts are the Gateway's answers for the session-file endpoint.
	scratchRoot string
	transcripts map[string]string
	// times are the Session Times the Gateway keeps, as the Host's.
	times *sessiontimes.Store

	// localToken is the window's token for the harness's own Gateway; cfg
	// is the Config the window was made with, which switchTo makes the next
	// one from; window is the Controller of the App shown; switches counts
	// the switches.
	localToken string
	cfg        Config
	window     *controller.Controller
	switches   int
}

// harnessCredential is the Factory credential the harness's Gateway holds.
const harnessCredential = "fk-test"

func newHarness(t testing.TB, sc fakedaemon.Scenario, themeName string) *harness {
	t.Helper()
	return newHarnessWith(t, sc, themeName, nil)
}

// newHarnessWith is newHarness with the app's Config changed by with.
func newHarnessWith(t testing.TB, sc fakedaemon.Scenario, themeName string, with func(*Config)) *harness {
	t.Helper()
	return startHarness(t, sc, themeName, "", with)
}

// startHarness is newHarnessWith with the System Prompt Addition the
// harness's Gateway holds, which the window's first draft already needs.
func startHarness(t testing.TB, sc fakedaemon.Scenario, themeName, addition string, with func(*Config)) *harness {
	t.Helper()
	return startHarnessGateway(t, sc, themeName, addition, nil, with)
}

// startHarnessGateway is startHarness with the Gateway's Options changed by
// withGateway.
func startHarnessGateway(t testing.TB, sc fakedaemon.Scenario, themeName, addition string, withGateway func(*gateway.Options), with func(*Config)) *harness {
	t.Helper()
	theme.RegisterFonts()
	d := fakedaemon.Start(t, sc)
	h := &harness{t: t, d: d, addition: addition, scratchRoot: filepath.Join(t.TempDir(), "chats"), transcripts: map[string]string{}, times: sessiontimes.Open("", nil)}
	localToken := gateway.NewLocalToken()
	opts := gateway.Options{
		DaemonURL:    func() string { return d.URL },
		PairingToken: func() string { return "pairing-token" },
		LocalToken:   func() string { return localToken },
		Credential: func(context.Context) (*droid.Credential, error) {
			return &droid.Credential{APIKey: harnessCredential}, nil
		},
		AppendSystemPrompt: func() string {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.addition
		},
		Scratch: &gateway.ScratchFolders{Root: func() string { return h.scratchRoot }, MoveToTrash: os.RemoveAll},
		FindSessionFile: func(id string) string {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.transcripts[id]
		},
		SessionTimes: h.times,
	}
	if withGateway != nil {
		withGateway(&opts)
	}
	gw, err := gateway.Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { gw.Close() })
	ctl := controller.New(controller.Config{
		URL:                  gw.DaemonSocketURL(localToken),
		Credential:           gateway.PlaceholderCredential,
		DefaultMessageLimit:  LoadedMessageLimit,
		MaxReconnectAttempts: 1000,
	})
	t.Cleanup(func() { ctl.Close() })
	client, err := gateway.NewClient(gw.DaemonSocketURL(localToken))
	if err != nil {
		t.Fatal(err)
	}
	h.gw, h.ctl, h.localToken = gw, ctl, localToken
	p := prefs.Memory()
	if themeName != "" {
		prefs.Theme.Set(p, themeName)
	}
	cfg := Config{
		Controller: ctl,
		Prefs:      p,
		Update: func(fn func()) {
			h.mu.Lock()
			h.queue = append(h.queue, fn)
			h.mu.Unlock()
		},
		Now:     func() time.Time { return time.Now() },
		Gateway: client,
		// The reference is the Local Client in the Desktop Shell's window:
		// traffic lights over the sidebar, and Finder with no icon to read.
		InsetTop:   true,
		OpenInApps: func() []host.OpenInApp { return []host.OpenInApp{{ID: "finder", Label: "Finder"}} },
		Switch:     h.switchTo,
	}
	if with != nil {
		with(&cfg)
	}
	h.cfg, h.window = cfg, cfg.Controller
	h.a = New(cfg)
	// Before the Gateway closes: the App's long poll of the Session Times
	// ends with it.
	t.Cleanup(func() { h.a.Close() })
	h.a.Start()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := ctl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	// The window draws whichever App is current, as main's does.
	h.shown = ui.NewSignal(h.a)
	startNow := time.Now()
	h.tt = ui.NewTesterWith(func() {
		ui.DynamicOn(h.shown.Get, func(cur *App) {
			if cur != nil {
				cur.View()
			}
		})
	}, refW, refH, ui.TesterOptions{Now: startNow})
	testerClockMu.Lock()
	testerClocks[h.tt] = startNow
	testerClockMu.Unlock()
	t.Cleanup(func() {
		testerClockMu.Lock()
		delete(testerClocks, h.tt)
		testerClockMu.Unlock()
	})
	h.tt.SetScale(2)
	h.frame()
	return h
}

// windowController is a Controller of the window to socketURL, as main
// makes one: an address that cannot be used gives no Gateway Client and a
// Controller that fails to resolve its URL.
func windowController(t testing.TB, socketURL string) (*controller.Controller, *gateway.Client) {
	t.Helper()
	cc := controller.Config{
		URL:                  socketURL,
		Credential:           gateway.PlaceholderCredential,
		DefaultMessageLimit:  LoadedMessageLimit,
		MaxConnectAttempts:   1,
		MaxReconnectAttempts: 1000,
	}
	client, err := gateway.NewClient(socketURL)
	if err != nil {
		client = nil
		cc.URL = ""
		cc.ResolveURL = func(context.Context) (string, error) { return "", err }
	}
	ctl := controller.New(cc)
	t.Cleanup(func() { ctl.Close() })
	return ctl, client
}

// switchTo is the window's Switch, as main's: a Controller and Gateway
// Client for the computer, a new App on them, and the old App and its
// Controller closed.
func (h *harness) switchTo(to *computer.Paired) {
	h.switches++
	url := h.gw.DaemonSocketURL(h.localToken)
	if to != nil {
		p := *to
		to, url = &p, p.SocketURL()
	}
	ctl, client := windowController(h.t, url)
	cfg := h.cfg
	cfg.Computer, cfg.Controller, cfg.Gateway = to, ctl, client
	old, oldCtl := h.a, h.window
	h.a, h.window = New(cfg), ctl
	h.a.Start()
	h.shown.Set(h.a)
	go ctl.Connect(context.Background())
	old.Close()
	oldCtl.Close()
}

func (h *harness) frame() {
	h.mu.Lock()
	q := h.queue
	h.queue = nil
	h.mu.Unlock()
	for _, fn := range q {
		fn()
	}
	if h.a != nil {
		h.a.syncClock()
	}
	keepTime(h.tt)
	h.tt.Frame()
}

// assertClean fails if MyGo 1.0 dev-mode reactive checks recorded any
// untracked reads, static effects, owned writes, or unguarded store writes.
func (h *harness) assertClean() {
	h.t.Helper()
	if got := h.tt.Untracked(); len(got) > 0 {
		h.t.Errorf("Untracked reads: %v", got)
	}
	if got := h.tt.StaticEffects(); len(got) > 0 {
		h.t.Errorf("StaticEffects: %v", got)
	}
	// MyGo beta.12's Markdown followResolvers updates its own reveal tick from
	// an effect; upstream marks that tick OwnedWrite in v1.0.0-beta.14, so the
	// write is this dependency's diagnostic false positive, not the view's.
	var owned []string
	for _, w := range h.tt.OwnedWrites() {
		if !strings.HasSuffix(w, "/ui/markdown/view.go:986") {
			owned = append(owned, w)
		}
	}
	if len(owned) > 0 {
		h.t.Errorf("OwnedWrites: %v", owned)
	}
	if got := h.tt.StoreWrites(); len(got) > 0 {
		h.t.Errorf("StoreWrites: %v", got)
	}
}

var (
	testerClockMu sync.Mutex
	testerClocks  = map[*ui.Tester]time.Time{}
)

// keepTime moves the Tester's clock to the system's: the Fake Daemon answers
// in real time, so the view's animations and timers have to follow it.
func keepTime(tt *ui.Tester) {
	now := time.Now()
	testerClockMu.Lock()
	prev, ok := testerClocks[tt]
	if !ok {
		testerClocks[tt] = now
		testerClockMu.Unlock()
		return
	}
	d := now.Sub(prev)
	if d > 0 {
		testerClocks[tt] = now
	}
	testerClockMu.Unlock()
	if d > 0 {
		tt.Advance(d)
	}
}

// until draws frames until ok holds, failing after a few seconds.
func (h *harness) until(what string, ok func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		h.frame()
		if ok() {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("never: %s; texts %q", what, h.tt.Texts())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (h *harness) hasText(sub string) bool {
	for _, s := range h.tt.Texts() {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func (h *harness) click(name string) {
	h.t.Helper()
	keepTime(h.tt)
	if err := h.tt.Click(name); err != nil {
		h.t.Fatalf("click %q: %v", name, err)
	}
	h.frame()
}

// settle waits for the Daemon's answers and the animations to end.
func (h *harness) settle() {
	for i := 0; i < 30; i++ {
		h.frame()
		time.Sleep(20 * time.Millisecond)
	}
	h.tt.MoveTo(ui.Point{X: refW - 1, Y: refH - 1})
	h.frame()
}

// shoot compares the window with the reference screen of that name and,
// when DROI_NATIVE_SHOTS names a folder, writes the shot and a diff there.
// When DROI_NATIVE_SHOTS is unset (normal test runs and CI), it renders one
// frame to verify layout/paint and skips the 600ms settle + full PNG diff.
func (h *harness) shoot(name string) float64 {
	h.t.Helper()
	dir := os.Getenv("DROI_NATIVE_SHOTS")
	if dir == "" {
		h.frame()
		return 0
	}
	h.settle()
	got := h.tt.Image()
	ref := readPNG(filepath.Join("..", "..", "testdata", "reference", name+".png"))
	diff, frac := diffImages(got, ref)
	_ = os.MkdirAll(dir, 0o755)
	writePNG(filepath.Join(dir, name+".png"), got)
	if diff != nil {
		writePNG(filepath.Join(dir, name+"-diff.png"), diff)
	}
	h.t.Logf("%s: %.2f%% of pixels differ from the reference", name, frac*100)
	return frac
}

func readPNG(path string) image.Image {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil
	}
	return img
}

func writePNG(path string, img image.Image) {
	f, err := os.Create(path)
	if err != nil {
		return
	}
	defer f.Close()
	_ = png.Encode(f, img)
}

// diffImages marks in red the pixels whose channels differ by more than
// 24 of 255, over a faded copy of the reference, and gives their share.
func diffImages(got, ref image.Image) (*image.RGBA, float64) {
	if ref == nil || got.Bounds() != ref.Bounds() {
		return nil, 1
	}
	b := got.Bounds()
	out := image.NewRGBA(b)
	bad := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r1, g1, b1, _ := got.At(x, y).RGBA()
			r2, g2, b2, _ := ref.At(x, y).RGBA()
			if far(r1, r2) || far(g1, g2) || far(b1, b2) {
				bad++
				out.Set(x, y, color.RGBA{255, 0, 0, 255})
				continue
			}
			l := uint8((r2>>8 + g2>>8 + b2>>8) / 3)
			l = 255 - (255-l)/4
			out.Set(x, y, color.RGBA{l, l, l, 255})
		}
	}
	return out, float64(bad) / float64(b.Dx()*b.Dy())
}

func far(a, b uint32) bool {
	d := int(a>>8) - int(b>>8)
	return d > 24 || d < -24
}

// history is the reference's "Fix the login race" Session.
func history() []fakedaemon.Message {
	return []fakedaemon.Message{
		{Role: "user", Text: "Login sometimes fails right after the token expires. Can you find out why?"},
		{Role: "assistant", Content: []map[string]any{
			{"type": "thinking", "thinking": "The token refresh is not awaited; I should confirm before editing.", "signature": "", "durationMs": 1400},
			{"type": "tool_use", "id": "call_1", "name": "Read", "input": map[string]any{"file_path": "src/auth/login.ts"}},
		}},
		{Role: "tool", Content: []map[string]any{
			{"type": "tool_result", "toolUseId": "call_1", "content": "export async function login(user) {\n  refreshToken(user)\n  return session(user)\n}"},
		}},
		{Role: "assistant", Text: strings.Join([]string{
			"`login()` calls `refreshToken()` without awaiting it, so `session()` can run with the stale token.",
			"",
			"I will add the missing `await` and a regression test:",
			"",
			"```ts",
			"export async function login(user) {",
			"  await refreshToken(user)",
			"  return session(user)",
			"}",
			"```",
			"",
			"- `src/auth/login.ts`: await the refresh",
			"- `src/auth/login.test.ts`: cover the expired-token path",
		}, "\n")},
	}
}

func sessionsScenario() fakedaemon.Scenario {
	return fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{
		{Title: "Refactor invoice generator", Cwd: "/Users/dev/billing-service", Messages: []fakedaemon.Message{{Role: "user", Text: "Refactor the invoice generator"}}},
		{Title: "Add dark mode toggle", Cwd: "/Users/dev/acme-web", Messages: []fakedaemon.Message{{Role: "user", Text: "Add dark mode"}}},
		{Title: "Fix the login race", Cwd: "/Users/dev/acme-web", Messages: history()},
	}}
}

func (h *harness) openSession(title string) {
	h.t.Helper()
	h.until("the Session list", func() bool { return h.hasText(title) })
	h.click(title)
}

// openRow opens Session id from its row in the sidebar. The list reorders as
// the Sessions' times change, and a click while a row moves lands on the row
// that took its place, so it clicks until id is open.
func (h *harness) openRow(title, id string) {
	h.t.Helper()
	h.until(title+" open", func() bool {
		if h.a.Route().SessionID != id {
			h.click(title)
		}
		return h.a.Route().SessionID == id
	})
}

func TestSessionView(t *testing.T) {
	for _, theme := range []string{"light", "dark", "solarized-light"} {
		t.Run(theme, func(t *testing.T) {
			h := newHarness(t, sessionsScenario(), theme)
			h.openSession("Fix the login race")
			h.until("the reply", func() bool { return h.hasText("regression test") })
			for _, want := range []string{"Login sometimes fails", "Copy", "Read 1 file · Took"} {
				if !h.hasText(want) {
					t.Errorf("no %q in %q", want, h.tt.Texts())
				}
			}
			h.shoot("session-" + theme)
		})
	}
}

func TestSessionExpanded(t *testing.T) {
	h := newHarness(t, sessionsScenario(), "")
	h.openSession("Fix the login race")
	h.until("the reply", func() bool { return h.hasText("regression test") })
	h.until("the activity summary", func() bool { _, ok := h.findPrefix("Read 1 file"); return ok })
	name, _ := h.findPrefix("Read 1 file")
	h.click(name)
	h.until("the Read row", func() bool { _, ok := h.findPrefix("Read:"); return ok })
	name, _ = h.findPrefix("Read:")
	h.click(name)
	h.until("the Read result", func() bool { return h.hasText("refreshToken(user)") })
	name, _ = h.findPrefix("Thought")
	h.click(name)
	h.until("the reasoning row", func() bool { _, ok := h.findPrefix("Reasoned for"); return ok })
	name, _ = h.findPrefix("Reasoned for")
	h.click(name)
	h.until("the reasoning", func() bool { return h.hasText("The token refresh is not awaited") })
	h.shoot("session-expanded")
}

// findPrefix is the first text on screen starting with prefix.
func (h *harness) findPrefix(prefix string) (string, bool) {
	for _, s := range h.tt.Texts() {
		if strings.HasPrefix(s, prefix) {
			return s, true
		}
	}
	return "", false
}

func TestSidebarHidden(t *testing.T) {
	h := newHarness(t, sessionsScenario(), "")
	h.openSession("Fix the login race")
	h.until("the reply", func() bool { return h.hasText("regression test") })
	h.click("Hide sidebar")
	h.shoot("sidebar-hidden")
}

// The sidebar's edge resizes the sidebar: a drag saves its width once, as it
// ends, between the narrowest and the widest; the arrows move it once the edge
// has the focus, and a double click puts back the default.
func TestTheSidebarEdgeResizesTheSidebar(t *testing.T) {
	h := newHarness(t, sessionsScenario(), "")
	h.until("the Session list", func() bool { return h.hasText("Fix the login race") })
	h.settle()
	saved := func() (float64, bool) {
		if _, ok := h.a.prefs.Get(prefs.SidebarWidth.Key); !ok {
			return 0, false
		}
		return prefs.SidebarWidth.Get(h.a.prefs), true
	}
	edgeAt := func() (float32, float32) {
		h.t.Helper()
		r, ok := h.tt.Find("Resize sidebar")
		if !ok {
			h.t.Fatalf("no sidebar edge; texts %q", h.tt.Texts())
		}
		return r.X + r.W/2, r.Y + r.H/2
	}
	px := func() float32 { return h.a.sidebarWidth() * 16 / h.a.kit.Rem }
	if got := px(); got != 224 {
		t.Fatalf("the sidebar starts %v px wide, want 224", got)
	}

	x, y := edgeAt()
	h.tt.Press(ui.Point{X: x, Y: y}, 0)
	h.frame()
	for _, dx := range []float32{20, 40, 60} {
		h.tt.MoveTo(ui.Point{X: x + dx, Y: y})
		h.frame()
	}
	if w, ok := saved(); ok {
		t.Fatalf("the drag saved %v before it ended", w)
	}
	if got := px(); got < 283 || got > 285 {
		t.Fatalf("the sidebar is %v px wide during the drag, want about 284", got)
	}
	h.tt.Release(ui.Point{X: x + 60, Y: y})
	h.frame()
	if w, ok := saved(); !ok || w != math.Round(float64(px())) {
		t.Fatalf("saved %v (%v) after the drag, the sidebar %v px", w, ok, px())
	}
	if nx, _ := edgeAt(); nx < x+59 || nx > x+61 {
		t.Fatalf("the edge is at %v after the drag, want about %v", nx, x+60)
	}

	x, y = edgeAt()
	h.tt.Press(ui.Point{X: x, Y: y}, 0)
	h.frame()
	h.tt.MoveTo(ui.Point{X: x - 600, Y: y})
	h.frame()
	h.tt.Release(ui.Point{X: x - 600, Y: y})
	h.frame()
	if w, _ := saved(); w != sidebarMinWidth {
		t.Fatalf("dragged far left, the sidebar is %v px, want %v", w, sidebarMinWidth)
	}

	x, y = edgeAt()
	h.tt.ClickAt(ui.Point{X: x, Y: y})
	h.frame()
	h.tt.Key(0, ui.KeyRight)
	h.frame()
	if w, _ := saved(); w != sidebarMinWidth+16 {
		t.Fatalf("after the right arrow the sidebar is %v px, want %v", w, sidebarMinWidth+16)
	}

	x, y = edgeAt()
	h.tt.ClickCount(ui.Point{X: x, Y: y}, 2)
	h.frame()
	if w, ok := saved(); ok {
		t.Fatalf("a double click left %v saved", w)
	}
	if got := px(); got != 224 {
		t.Fatalf("after a double click the sidebar is %v px, want 224", got)
	}

	// Hidden, the sidebar has no edge to drag.
	h.click("Hide sidebar")
	h.settle()
	if _, ok := h.tt.Find("Resize sidebar"); ok {
		t.Fatal("the hidden sidebar still has an edge")
	}
}

func TestNewSessionPage(t *testing.T) {
	h := newHarness(t, sessionsScenario(), "")
	h.until("the Session list", func() bool { return h.hasText("Fix the login race") })
	h.click("New session")
	h.until("the start button", func() bool { _, ok := h.tt.Find("Start session"); return ok })
	h.shoot("new-session")
}

// The Workspace opens a picker: its search narrows the recent Workspaces
// and Enter takes the one left; "Don't work in a project" leaves the
// question without one and "Work in a project" under the composer brings
// the picker back.
func TestTheWorkspacePickerSearchesAndCanPickNoProject(t *testing.T) {
	h := newHarness(t, sessionsScenario(), "")
	h.until("the Session list", func() bool { return h.hasText("Fix the login race") })
	h.click("New session")
	h.until("the start button", func() bool { _, ok := h.tt.Find("Start session"); return ok })
	h.click("Workspace")
	h.until("the search", func() bool { _, ok := h.tt.Find("Search projects"); return ok })
	// The texts of the picker's list: each row's label, its name and its path.
	listed := func() string {
		all := strings.Join(h.tt.Texts(), "|")
		_, after, _ := strings.Cut(all, "|Projects|")
		before, _, _ := strings.Cut(after, "|Other folder…")
		return before
	}
	if got := listed(); got != "acme-web|acme-web|/Users/dev/acme-web|billing-service|billing-service|/Users/dev/billing-service" {
		t.Fatalf("the picker lists %q", got)
	}
	h.tt.Type("bill")
	h.frame()
	if got := listed(); got != "billing-service|billing-service|/Users/dev/billing-service" {
		t.Fatalf("the search left %q", got)
	}
	h.tt.Key(0, ui.KeyEnter)
	h.frame()
	if got := h.a.newPage.pickSig.Peek(); got != "/Users/dev/billing-service" {
		t.Fatalf("Enter picked %q", got)
	}

	h.click("Workspace")
	h.click("Don't work in a project")
	h.until("the question without a project", func() bool { return h.hasText("What should we work on?") })
	if _, ok := h.tt.Find("Workspace"); ok {
		t.Fatal("the question still has a Workspace")
	}
	if _, ok := h.tt.Find("Start session"); !ok {
		t.Fatal("no start button")
	}
	h.click("Work in a project")
	h.until("the search", func() bool { _, ok := h.tt.Find("Search projects"); return ok })
	h.tt.Type("acme")
	h.tt.Key(0, ui.KeyEnter)
	h.until("the question with acme-web", func() bool { return h.hasText("What do you want to build in") })
	if got := h.a.newPage.pickSig.Peek(); got != "/Users/dev/acme-web" {
		t.Fatalf("the click picked %q", got)
	}
}

// Hiding the sidebar slides the main panel over, as the web Client's width
// transition does, rather than moving it at once.
func TestTheSidebarSlides(t *testing.T) {
	h := newHarness(t, sessionsScenario(), "")
	h.until("the Session list", func() bool { return h.hasText("Fix the login race") })
	h.click("New session")
	h.until("the start button", func() bool { _, ok := h.tt.Find("Start session"); return ok })
	h.settle()
	x := func() float32 {
		r, _ := h.tt.Find("Message composer")
		return r.X
	}
	start := x()
	_ = h.tt.Click("Hide sidebar")
	var seen []float32
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		h.frame()
		seen = append(seen, x())
		time.Sleep(10 * time.Millisecond)
	}
	end := seen[len(seen)-1]
	if end >= start {
		t.Fatalf("the composer stayed at %.0f", start)
	}
	between := false
	for _, v := range seen {
		between = between || v < start-1 && v > end+1
	}
	if !between {
		t.Fatalf("the composer jumped from %.0f to %.0f: %v", start, end, seen)
	}
}

// A paragraph of the reply is selectable and copies what was selected.
// Its text comes from the runs built inside it, so Selectable must come
// after them: before, a drag selected nothing and Copy copied "".
func TestAReplyParagraphCopiesItsSelection(t *testing.T) {
	h := newHarness(t, sessionsScenario(), "")
	h.openSession("Fix the login race")
	h.until("the reply", func() bool { return h.hasText("regression test") })
	h.settle()
	const para = "I will add the missing await and a regression test:"
	r, ok := h.tt.Find(para)
	if !ok {
		t.Fatalf("no paragraph %q", para)
	}
	h.tt.Press(ui.Point{X: r.X + 1, Y: r.Y + r.H/2}, 0)
	h.tt.MoveTo(ui.Point{X: r.X + r.W - 1, Y: r.Y + r.H/2})
	h.tt.Release(ui.Point{X: r.X + r.W - 1, Y: r.Y + r.H/2})
	h.frame()
	h.tt.Command("copy")
	h.frame()
	if got := h.tt.Clipboard(); got == "" || !strings.HasPrefix(para, got) {
		t.Fatalf("copied %q", got)
	}
}

// A right-click on a reply offers Copy and Select All, then copies its
// Markdown or quotes it in the message.
func TestAReplysMenu(t *testing.T) {
	h := newHarness(t, sessionsScenario(), "")
	h.openSession("Fix the login race")
	h.until("the reply", func() bool { return h.hasText("regression test") })
	h.settle()
	const para = "I will add the missing await and a regression test:"
	if err := h.tt.RightClick(para); err != nil {
		t.Fatal(err)
	}
	h.frame()
	if got, want := strings.Join(h.tt.Menu(), "|"), "Copy|-|Select All|-|Copy as Markdown|Quote in message"; got != want {
		t.Fatalf("menu %q, want %q", got, want)
	}
	if err := h.tt.ChooseMenuItem("Copy as Markdown"); err != nil {
		t.Fatal(err)
	}
	h.frame()
	if got := h.tt.Clipboard(); !strings.HasPrefix(got, "`login()` calls `refreshToken()`") || !strings.Contains(got, "```ts\n") {
		t.Fatalf("copied %q", got)
	}
	if err := h.tt.RightClick(para); err != nil {
		t.Fatal(err)
	}
	h.frame()
	if err := h.tt.ChooseMenuItem("Quote in message"); err != nil {
		t.Fatal(err)
	}
	h.frame()
	v := h.a.views[h.a.Route().SessionID]
	if got := v.composer.textSig.Peek(); !strings.HasPrefix(got, "> `login()` calls") || !strings.Contains(got, "\n> - `src/auth/login.ts`") || !strings.HasSuffix(got, "path\n\n") {
		t.Fatalf("composer %q", got)
	}
}

// The composer opens two lines high and grows a line at a time with what is
// typed, up to 8 lines, past which it scrolls.
func TestTheComposerGrowsWithItsText(t *testing.T) {
	h := newHarness(t, sessionsScenario(), "")
	h.openSession("Fix the login race")
	h.until("the composer", func() bool { _, ok := h.tt.Find("Message"); return ok })
	h.settle()
	height := func() float32 {
		r, _ := h.tt.Find("Message")
		return r.H
	}
	two := height()
	h.click("Message")
	h.tt.Type("one\ntwo\nthree")
	h.frame()
	line := h.a.kit.Px(h.a.kit.Dense(22, 24))
	if got := height() - two; got < line-1 || got > line+1 {
		t.Fatalf("three lines grew the composer by %.1f, want %.1f", got, line)
	}
	h.tt.Type(strings.Repeat("\nmore", 20))
	h.frame()
	if got := height() - two; got < 6*line-1 || got > 6*line+1 {
		t.Fatalf("23 lines grew the composer by %.1f, want %.1f", got, 6*line)
	}
}

// Settings → Density picks the sizes: Comfortable, the default, keeps the
// roomier rows Droi had before ADR 0025, and Compact the smaller ones.
func TestDensityPicksTheSidebarRowHeight(t *testing.T) {
	h := newHarness(t, sessionsScenario(), "")
	h.until("the Session list", func() bool { return h.hasText("Fix the login race") })
	h.settle()
	height := func() float32 {
		r, ok := h.tt.Find("New session")
		if !ok {
			t.Fatal("no New session row")
		}
		return r.H
	}
	if got, want := height(), h.a.kit.Px(32); got != want {
		t.Fatalf("Comfortable row is %.1f high, want %.1f", got, want)
	}
	prefs.Density.Set(h.a.prefs, string(theme.DensityCompact))
	h.a.applyPrefs()
	h.settle()
	if got, want := height(), h.a.kit.Px(28); got != want {
		t.Fatalf("Compact row is %.1f high, want %.1f", got, want)
	}
}

// A read of the Session list that answers after a newer one leaves the
// newer list in place.
func TestAnOlderListReadDoesNotOverwriteANewerOne(t *testing.T) {
	h := newHarness(t, sessionsScenario(), "")
	h.until("the Session list", func() bool { return h.hasText("Fix the login race") })
	older, newer := h.a.startList(), h.a.startList()
	list := func(title string) *protocol.ListAvailableSessionsResult {
		return &protocol.ListAvailableSessionsResult{Sessions: []protocol.DaemonAvailableSessionInfo{{SessionID: title, Title: title, Cwd: "/Users/dev/acme-web"}}}
	}
	h.a.setList(newer, list("Newer"), nil)
	h.a.setList(older, list("Older"), nil)
	h.a.mu.Lock()
	defer h.a.mu.Unlock()
	if len(h.a.listed) != 1 || h.a.listed[0].Title != "Newer" {
		t.Fatalf("listed %+v", h.a.listed)
	}
}

// Another Session's events leave the open transcript as it was built: a
// Session working in the background would otherwise build it again on
// every event.
func TestAnotherSessionDoesNotRebuildTheTranscript(t *testing.T) {
	h := newHarness(t, sessionsScenario(), "")
	h.openSession("Fix the login race")
	h.until("the reply", func() bool { return h.hasText("regression test") })
	h.settle()
	v := h.a.views[h.a.Route().SessionID]
	built := v.Built()
	var other string
	for _, s := range h.a.listedNow() {
		if s.Title == "Add dark mode toggle" {
			other = s.SessionID
		}
	}
	if _, err := h.a.ctl.LoadSession(context.Background(), protocol.LoadSessionParams{SessionID: other}); err != nil {
		t.Fatal(err)
	}
	h.until("the other Session", func() bool { return h.a.ctl.Store().Session(other) != nil })
	h.settle()
	if v.Built() != built {
		t.Fatalf("the transcript was built again at %d, after %d", v.Built(), built)
	}
}

// A drag selects across a reply's paragraphs, code block and list, and
// copies them without the list's markers or the code's line numbers and
// language.
func TestADragSelectsAcrossAReply(t *testing.T) {
	h := newHarness(t, sessionsScenario(), "")
	h.openSession("Fix the login race")
	h.until("the reply", func() bool { return h.hasText("regression test") })
	h.settle()
	const first = "login() calls refreshToken() without awaiting it, so session() can run with the stale token."
	const last = "src/auth/login.test.ts: cover the expired-token path"
	from, ok := h.tt.Find(first)
	if !ok {
		t.Fatalf("no paragraph %q", first)
	}
	to, ok := h.tt.Find(last)
	if !ok {
		t.Fatalf("no list item %q", last)
	}
	h.tt.Press(ui.Point{X: from.X + 1, Y: from.Y + 4}, 0)
	h.tt.MoveTo(ui.Point{X: to.X + to.W - 1, Y: to.Y + to.H - 4})
	h.tt.Release(ui.Point{X: to.X + to.W - 1, Y: to.Y + to.H - 4})
	h.frame()
	h.tt.Command("copy")
	h.frame()
	// markdown.CopyData separates Markdown blocks with blank lines while
	// keeping list items together.
	want := strings.Join([]string{
		first,
		"I will add the missing await and a regression test:",
		"export async function login(user) {\n  await refreshToken(user)\n  return session(user)\n}",
		"src/auth/login.ts: await the refresh\n" + last,
	}, "\n\n")
	if got := h.tt.Clipboard(); got != want {
		t.Fatalf("copied %q\nwant %q", got, want)
	}
}

// The end of a reply has a Copy button that copies the turn's text as
// Markdown, and the time without the word "took".
func TestAReplyEndsWithACopyButton(t *testing.T) {
	h := newHarness(t, sessionsScenario(), "")
	h.openSession("Fix the login race")
	h.until("the Copy button", func() bool { _, ok := h.tt.Find("Copy reply"); return ok })
	if h.hasText("took") {
		t.Fatalf("the turn's end still says took: %q", h.tt.Texts())
	}
	h.click("Copy reply")
	got := h.tt.Clipboard()
	if !strings.HasPrefix(got, "`login()` calls `refreshToken()`") || !strings.Contains(got, "```ts\nexport async function login(user) {") ||
		strings.Contains(got, "stale token.\n\n\n") || strings.Contains(got, "confirm before editing") {
		t.Fatalf("copied %q", got)
	}
}

func TestSettingsPages(t *testing.T) {
	h := newHarness(t, sessionsScenario(), "")
	h.until("the Session list", func() bool { return h.hasText("Fix the login race") })
	h.click("Settings")
	for _, tab := range []struct{ label, ref string }{
		{"General", "settings-general"},
		{"Session defaults", "settings-session-defaults"},
		{"Notifications", "settings-notifications"},
		{"About", "settings-about"},
	} {
		h.click(tab.label)
		h.until(tab.label+" heading", func() bool { return h.hasText(tab.label) })
		h.shoot(tab.ref)
	}
}

func TestSettingsGeneralSwitchInEachTheme(t *testing.T) {
	for _, theme := range []string{"light", "dark", "solarized-light"} {
		t.Run(theme, func(t *testing.T) {
			h := newHarness(t, sessionsScenario(), theme)
			h.until("the Session list", func() bool { return h.hasText("Fix the login race") })
			h.click("Settings")
			h.click("General")
			h.until("General heading", func() bool { return h.hasText("General") })
			h.shoot("settings-general-" + theme)
			prefs.ShowArchived.Set(h.cfg.Prefs, true)
			h.settle()
			h.shoot("settings-general-archived-" + theme)
		})
	}
}

func deployScenario(turn *fakedaemon.Turn) fakedaemon.Scenario {
	return fakedaemon.Scenario{
		Sessions: []fakedaemon.SessionSpec{{Title: "Deploy", Cwd: "/Users/dev/acme-web", Messages: []fakedaemon.Message{{Role: "user", Text: "hi"}}}},
		Turn:     turn,
	}
}

func (h *harness) send(text string) {
	h.t.Helper()
	// The composer takes text once the Session is loaded.
	h.until("the composer to take text", func() bool {
		if _, ok := h.tt.Find("Message"); !ok {
			return false
		}
		_ = h.tt.Click("Message")
		h.frame()
		h.tt.Type(text)
		h.frame()
		for _, v := range h.a.views {
			if v.composer.textSig.Peek() == text {
				return true
			}
		}
		return false
	})
	h.click("Send")
}

func TestPermissionCard(t *testing.T) {
	h := newHarness(t, deployScenario(&fakedaemon.Turn{Kind: "permission", Command: "rm -rf build", Reply: "Build directory removed."}), "")
	h.openSession("Deploy")
	h.send("Clean the build dir")
	h.until("the permission card", func() bool { return h.hasText("rm -rf build") })
	h.shoot("permission")
	h.click("Yes, allow")
	h.until("the reply after the permission", func() bool { return h.hasText("Build directory removed.") })
}

func TestAskUserCard(t *testing.T) {
	h := newHarness(t, deployScenario(&fakedaemon.Turn{Kind: "askUser", Question: "Which environment?", Options: []string{"staging", "production"}}), "")
	h.openSession("Deploy")
	h.send("Ship it")
	h.until("the question", func() bool { return h.hasText("Which environment?") })
	h.shoot("ask-user")
	// The question can be selected and copied.
	r, ok := h.tt.Find("Which environment?")
	if !ok {
		t.Fatal("no question")
	}
	h.tt.Press(ui.Point{X: r.X + 1, Y: r.Y + r.H/2}, 0)
	h.tt.MoveTo(ui.Point{X: r.X + r.W - 1, Y: r.Y + r.H/2})
	h.tt.Release(ui.Point{X: r.X + r.W - 1, Y: r.Y + r.H/2})
	h.frame()
	h.tt.Command("copy")
	h.frame()
	if got := h.tt.Clipboard(); got == "" || !strings.HasPrefix("Which environment?", got) {
		t.Fatalf("copied %q", got)
	}
}

func TestReplyStreams(t *testing.T) {
	h := newHarness(t, deployScenario(&fakedaemon.Turn{Kind: "reply", Deltas: []string{"Hello ", "from ", "the Daemon."}}), "")
	h.openSession("Deploy")
	h.send("Say hello")
	h.until("the streamed reply", func() bool { return h.hasText("Hello from the Daemon.") })
	if !h.hasText("Say hello") {
		t.Errorf("the sent message is not shown: %q", h.tt.Texts())
	}
}

package sessionview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	droid "github.com/kkkk2323/droid-sdk-go"
	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

// harness is one Session's View against a Fake Daemon in a MyGo 1.0 Tester.
type harness struct {
	t     *testing.T
	d     *fakedaemon.Daemon
	ctl   *controller.Controller
	v     *View
	tt    *ui.Tester
	clock time.Time
}

func newHarness(t *testing.T, sc fakedaemon.Scenario) *harness {
	t.Helper()
	return newHarnessWithEnv(t, sc, nil)
}

func newHarnessWithEnv(t *testing.T, sc fakedaemon.Scenario, configure func(*Env)) *harness {
	t.Helper()
	ui.TakeTurn(t)
	theme.RegisterFonts()
	d := fakedaemon.Start(t, sc)
	ctl := controller.New(controller.Config{
		URL:                 d.URL,
		Credential:          func(context.Context) (*droid.Credential, error) { return &droid.Credential{APIKey: "fk-test"}, nil },
		DefaultMessageLimit: LoadedMessageLimit,
	})
	t.Cleanup(func() { ctl.Close() })
	h := &harness{t: t, d: d, ctl: ctl}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := ctl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	k := kit.New(theme.Parse("light"), theme.FontChoice(""), theme.TextSize(""), 1)
	env := Env{
		Controller: ctl,
		Ctx:        context.Background(),
		Kit:        func() *kit.Kit { return k },
	}
	if configure != nil {
		configure(&env)
	}
	h.v = New(d.Sessions[0].SessionID, env)
	h.v.Open()
	start := time.Now()
	h.clock = start
	h.tt = ui.NewTesterWith(func() {
		k.BindTheme()
		h.v.Build(nil)
	}, 900, 640, ui.TesterOptions{Now: start})
	t.Cleanup(func() {
		assertCleanReactive(t, h.tt)
	})
	h.frame()
	return h
}

func assertCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %q", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects: %q", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned signal writes: %q", ow)
	}
	if sw := tt.StoreWrites(); len(sw) > 0 {
		t.Errorf("unmanaged store writes: %q", sw)
	}
}

func (h *harness) markWorking(state protocol.DroidWorkingState) {
	h.t.Helper()
	h.until("session loaded", func() bool {
		s := h.ctl.Store().Session(h.v.ID())
		return s != nil && s.LoadState() == session.Loaded
	})
	if err := h.d.Notify(h.v.ID(), map[string]any{"type": "droid_working_state_changed", "newState": string(state)}); err != nil {
		h.t.Fatal(err)
	}
	h.until("working state "+string(state), func() bool {
		s := h.ctl.Store().Session(h.v.ID())
		return s != nil && s.WorkingState() == state
	})
}

func (h *harness) frame() {
	if d := time.Since(h.clock); d > 0 {
		h.clock = h.clock.Add(d)
		h.tt.Advance(d)
		return
	}
	h.tt.Frame()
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

// send types text into the plain composer once the Session is loaded, and
// presses Enter.
func (h *harness) send(text string) {
	h.t.Helper()
	h.until("the Session loaded", func() bool { return h.ctl.Store().LoadState(h.v.ID()) == session.Loaded })
	// The load can land after the frame until drew last; a click on that
	// frame's composer can miss the one the loaded Session draws.
	h.frame()
	if err := h.tt.Click("Message"); err != nil {
		h.t.Fatal(err)
	}
	h.frame()
	h.tt.Type(text)
	h.frame()
	h.tt.Key(0, ui.KeyEnter)
	h.frame()
}

func deployScenario(turn *fakedaemon.Turn) fakedaemon.Scenario {
	return fakedaemon.Scenario{
		Sessions: []fakedaemon.SessionSpec{{Title: "Deploy", Cwd: "/Users/dev/acme-web", Messages: []fakedaemon.Message{{Role: "user", Text: "hi"}}}},
		Turn:     turn,
	}
}

func TestASessionsMessagesShow(t *testing.T) {
	h := newHarness(t, fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "Login", Cwd: "/Users/dev/acme-web", Messages: []fakedaemon.Message{
		{Role: "user", Text: "Why does login fail?"},
		{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "call_1", "name": "Read", "input": map[string]any{"file_path": "src/auth/login.ts"}},
		}},
		{Role: "tool", Content: []map[string]any{{"type": "tool_result", "toolUseId": "call_1", "content": "refreshToken(user)"}}},
		{Role: "assistant", Text: "`login()` does not **await** the refresh."},
	}}}})
	h.until("the reply", func() bool { return h.hasText("does not") })
	for _, want := range []string{"Why does login fail?", "Read", "await"} {
		if !h.hasText(want) {
			t.Errorf("no %q in %q", want, h.tt.Texts())
		}
	}
	if _, ok := h.tt.Find("Transcript"); !ok {
		t.Error("no transcript")
	}
}

func TestEnterInThePlainComposerSendsTheMessage(t *testing.T) {
	h := newHarness(t, deployScenario(&fakedaemon.Turn{Kind: "reply", Deltas: []string{"Hello ", "from ", "the Daemon."}}))
	h.send("Say hello")
	req, err := h.d.WaitForRequest("daemon.add_user_message", 1)
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || p.Text != "Say hello" {
		t.Fatalf("sent %s (%v)", req.Params, err)
	}
	h.until("the streamed reply", func() bool { return h.hasText("Hello from the Daemon.") })
	if !h.hasText("Say hello") {
		t.Errorf("the sent message is not shown: %q", h.tt.Texts())
	}
	if got := h.v.plain.text.Peek(); got != "" {
		t.Errorf("the composer kept %q", got)
	}
}

func TestAPermissionIsAnsweredFromItsCard(t *testing.T) {
	h := newHarness(t, deployScenario(&fakedaemon.Turn{Kind: "permission", Command: "rm -rf build", Reply: "Build directory removed."}))
	h.send("Clean the build dir")
	h.until("the permission card", func() bool { return h.hasText("rm -rf build") })
	if _, ok := h.tt.Find("Message"); ok {
		t.Error("the composer shows beside the permission card")
	}
	if err := h.tt.Click("Yes, allow"); err != nil {
		t.Fatal(err)
	}
	h.until("the reply after the permission", func() bool { return h.hasText("Build directory removed.") })
	if got := h.ctl.PendingPermissions(h.v.ID()); len(got) != 0 {
		t.Fatalf("still pending: %+v", got)
	}
	h.until("the composer back", func() bool { _, ok := h.tt.Find("Message"); return ok })
}

// A queued question sits above the plain composer, which stays; answering
// it shows the record and not the receipt.
func TestAQueuedQuestionSitsAboveThePlainComposer(t *testing.T) {
	h := newHarness(t, deployScenario(&fakedaemon.Turn{Kind: "queuedAskUser", Question: "Which region?", Options: []string{"eu-west", "us-east"},
		Context: "The region decides the CDN.", Reply: "Building meanwhile."}))
	h.send("Ship it")
	h.until("the queued question", func() bool { return h.hasText("Which region?") && h.hasText("Building meanwhile.") })
	if h.hasText("Waiting for you") || h.hasText("Needs your answer") {
		t.Errorf("a queued question claimed to wait on the user: %q", h.tt.Texts())
	}
	if !h.hasText("Asked you a question") {
		t.Errorf("the queued AskUser step is missing: %q", h.tt.Texts())
	}
	card, ok := h.tt.Find("Droid has a queued question")
	composer, hasComposer := h.tt.Find("Message")
	if !ok || !hasComposer || card.Y+card.H > composer.Y {
		t.Fatalf("the card %v (%v) is not above the composer %v (%v)", card, ok, composer, hasComposer)
	}
	if err := h.tt.Click("eu-west"); err != nil {
		t.Fatal(err)
	}
	h.frame()
	if err := h.tt.Click("Answer"); err != nil {
		t.Fatal(err)
	}
	h.until("the record", func() bool { return h.hasText("Answered queued questions") && h.hasText("Noted: eu-west.") })
	if _, ok := h.tt.Find("Droid has a queued question"); ok {
		t.Error("the card stays after the answer")
	}
}

// While droid retries the model request, the activity row says so, until
// the turn makes progress again.
func TestTheActivityRowSaysTheModelRequestIsRetried(t *testing.T) {
	h := newHarness(t, deployScenario(&fakedaemon.Turn{Kind: "reply", Deltas: []string{"One. ", "Two."}, DelayMs: 1500}))
	h.send("Go")
	h.until("the turn", func() bool { return h.ctl.Store().Session(h.v.ID()).WorkingState() != protocol.DroidWorkingStateIdle })
	if err := h.d.Notify(h.v.ID(), map[string]any{"type": "llm_retry", "attempt": 2, "reason": "rate_limited"}); err != nil {
		t.Fatal(err)
	}
	h.until("the retry", func() bool { return h.hasText("Retrying the model request (attempt 2)…") })
	h.until("the reply goes on", func() bool { return h.hasText("One.") && !h.hasText("Retrying the model request") })
}

func TestWaitsOnUser(t *testing.T) {
	queued, blocking := controller.AskUser{Queued: true}, controller.AskUser{}
	for _, c := range []struct {
		perms []controller.Permission
		asks  []controller.AskUser
		want  bool
	}{
		{nil, nil, false},
		{nil, []controller.AskUser{queued}, false},
		{nil, []controller.AskUser{queued, blocking}, true},
		{[]controller.Permission{{}}, []controller.AskUser{queued}, true},
	} {
		if got := WaitsOnUser(c.perms, c.asks); got != c.want {
			t.Errorf("WaitsOnUser(%d perms, %+v) = %v", len(c.perms), c.asks, got)
		}
	}
}

func TestAPermissionCancelsOnTheLeftAndAllowsOnTheRight(t *testing.T) {
	h := newHarness(t, deployScenario(&fakedaemon.Turn{Kind: "permission", Command: "rm -rf build", Reply: "Build directory removed."}))
	h.send("Clean the build dir")
	h.until("the permission card", func() bool { return h.hasText("rm -rf build") })
	at := map[string]ui.Rect{}
	for _, label := range []string{"No, cancel", "Yes, and always allow low impact commands", "Yes, allow"} {
		r, ok := h.tt.Find(label)
		if !ok {
			t.Fatalf("no %q in %q", label, h.tt.Texts())
		}
		at[label] = r
	}
	cancel, always, allow := at["No, cancel"], at["Yes, and always allow low impact commands"], at["Yes, allow"]
	if cancel.Y != allow.Y || always.Y != allow.Y {
		t.Errorf("the options are not on one row: %+v", at)
	}
	if !(cancel.X < always.X && always.X < allow.X) {
		t.Errorf("want No, cancel, then the always option, then Yes, allow from the left: %+v", at)
	}
}

func TestALongCommandKeepsThePermissionsOptionsInTheWindow(t *testing.T) {
	lines := make([]string, 80)
	for i := range lines {
		lines[i] = "echo step " + strconv.Itoa(i+1)
	}
	h := newHarness(t, deployScenario(&fakedaemon.Turn{Kind: "permission", Command: strings.Join(lines, "\n"), Reply: "Done."}))
	h.send("Run the steps")
	h.until("the permission card", func() bool { return h.hasText("echo step 1") })
	r, ok := h.tt.Find("Yes, allow")
	if !ok {
		t.Fatalf("no Yes, allow in %q", h.tt.Texts())
	}
	if r.Y+r.H > 640 {
		t.Fatalf("Yes, allow is at %+v, below the 640 high window", r)
	}
	if err := h.tt.Click("Yes, allow"); err != nil {
		t.Fatal(err)
	}
	h.until("the reply after the permission", func() bool { return h.hasText("Done.") })
}

func TestAPermissionCardFolds(t *testing.T) {
	h := newHarness(t, deployScenario(&fakedaemon.Turn{Kind: "permission", Command: "rm -rf build", Reply: "Build directory removed."}))
	h.send("Clean the build dir")
	h.until("the permission card", func() bool { return h.hasText("rm -rf build") })
	if err := h.tt.Click("Hide options"); err != nil {
		t.Fatal(err)
	}
	h.frame()
	if h.hasText("rm -rf build") {
		t.Error("the folded card still shows the command")
	}
	if _, ok := h.tt.Find("Yes, allow"); ok {
		t.Error("the folded card still shows its options")
	}
	if !h.hasText("Droid wants to run Execute") {
		t.Errorf("the folded card lost its title: %q", h.tt.Texts())
	}
	if err := h.tt.Click("Show options"); err != nil {
		t.Fatal(err)
	}
	h.frame()
	if err := h.tt.Click("Yes, allow"); err != nil {
		t.Fatal(err)
	}
	h.until("the reply after the permission", func() bool { return h.hasText("Build directory removed.") })
}

func TestQuoteText(t *testing.T) {
	for _, c := range []struct{ message, want string }{
		{"", "> a\n> b\n\n"},
		{"see", "see\n\n> a\n> b\n\n"},
		{"see\n", "see\n\n> a\n> b\n\n"},
		{"see\n\n", "see\n\n> a\n> b\n\n"},
	} {
		if got := QuoteText(c.message, " a\nb "); got != c.want {
			t.Errorf("QuoteText(%q) = %q, want %q", c.message, got, c.want)
		}
	}
}

// archiverCalls records the Daemon calls loadKeepingArchived makes, the
// loads included.
type archiverCalls struct {
	calls      []string
	loads      []error
	unarchive  error
	archiveErr error
}

func (a *archiverCalls) load() error {
	a.calls = append(a.calls, "load")
	err := a.loads[0]
	a.loads = a.loads[1:]
	return err
}

func (a *archiverCalls) UnarchiveSession(_ context.Context, p protocol.UnarchiveSessionParams) (*protocol.UnarchiveSessionResult, error) {
	a.calls = append(a.calls, "unarchive "+p.SessionID)
	return &protocol.UnarchiveSessionResult{Success: a.unarchive == nil}, a.unarchive
}

func (a *archiverCalls) ArchiveSession(_ context.Context, p protocol.ArchiveSessionParams) (*protocol.ArchiveSessionResult, error) {
	a.calls = append(a.calls, "archive "+p.SessionID)
	return &protocol.ArchiveSessionResult{Success: a.archiveErr == nil}, a.archiveErr
}

func TestAnArchivedSessionOpensAndStaysArchived(t *testing.T) {
	refused := errors.New("load failed")
	for _, tc := range []struct {
		name      string
		loads     []error
		unarchive error
		archive   error
		want      []string
		wantErr   error
	}{
		// droid 1.0 refuses to load an archived Session as if it did not know it.
		{"archived", []error{controller.ErrSessionNotFound, nil}, nil, nil, []string{"load", "unarchive s", "load", "archive s"}, nil},
		{"loaded at once", []error{nil}, nil, nil, []string{"load"}, nil},
		{"unknown", []error{controller.ErrSessionNotFound}, errors.New("Session not found"), nil, []string{"load", "unarchive s"}, controller.ErrSessionNotFound},
		{"other failure", []error{refused}, nil, nil, []string{"load"}, refused},
		{"archived, then the load fails", []error{controller.ErrSessionNotFound, refused}, nil, nil, []string{"load", "unarchive s", "load", "archive s"}, refused},
		{"archived, then archiving it again fails", []error{controller.ErrSessionNotFound, nil}, nil, refused, []string{"load", "unarchive s", "load", "archive s"}, refused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &archiverCalls{loads: tc.loads, unarchive: tc.unarchive, archiveErr: tc.archive}
			err := loadKeepingArchived(context.Background(), "s", a.load, func() (archiver, error) { return a, nil })
			if !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) {
				t.Errorf("error %v, want %v", err, tc.wantErr)
			}
			if strings.Join(a.calls, ", ") != strings.Join(tc.want, ", ") {
				t.Errorf("calls %q, want %q", a.calls, tc.want)
			}
		})
	}
}

func promptWindowTester(t *testing.T, w, h int, zoom float64, perms []controller.Permission, asks []controller.AskUser) (*View, *ui.Tester) {
	t.Helper()
	ui.TakeTurn(t)
	theme.RegisterFonts()
	k := kit.New(theme.Parse("light"), theme.FontChoice(""), theme.TextSize(""), zoom)
	v := New("s-test", Env{Kit: func() *kit.Kit { return k }})
	permsSig := ui.NewSignalFunc(perms, nil)
	asksSig := ui.NewSignalFunc(asks, nil)
	tt := ui.NewTester(func() {
		k.BindTheme()
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Style(s.Grow(1), s.MinHeight(0))
			Column(k).Style(s.NoShrink(true), s.Padding(0, k.Px(20), k.Px(8), k.Px(20))).Children(func() {
				v.Prompts(permsSig.Get, asksSig.Get)
			})
		})
	}, float32(w), float32(h))
	t.Cleanup(func() {
		assertCleanReactive(t, tt)
	})
	tt.Frame()
	return v, tt
}

func scriptPermFixture(calls []map[string]any, script string) controller.Permission {
	details, _ := json.Marshal(map[string]any{
		"type":        "script",
		"impactLevel": "medium",
		"calls":       calls,
	})
	rawScript, _ := json.Marshal(script)
	return controller.Permission{
		RequestID: "perm-script",
		SessionID: "s-test",
		ToolUses: []protocol.ToolConfirmationInfo{{
			ToolUse: protocol.ToolUse{
				ID:    "tool-script",
				Name:  "Script",
				Input: map[string]json.RawMessage{"script": rawScript},
			},
			Details: protocol.ToolConfirmationDetails{Raw: details},
		}},
		Options: []protocol.ToolConfirmationListItem{
			{Label: "Yes, allow", Value: protocol.ToolConfirmationOutcomeProceedOnce},
			{Label: "No, cancel", Value: protocol.ToolConfirmationOutcomeCancel},
		},
	}
}

func TestScriptPermissionKeepsOptionsInTheWindow(t *testing.T) {
	longLines := make([]string, 80)
	for i := range longLines {
		longLines[i] = fmt.Sprintf("python_step_%d = %d", i+1, i+1)
	}
	longCmd := strings.Join(longLines, "\n")

	assertButtonInWindow := func(t *testing.T, tt *ui.Tester, winH float32, label string) {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("no %q in %q", label, tt.Texts())
		}
		if r.Y+r.H > winH {
			t.Fatalf("%q is at %+v, below the %.0f high window", label, r, winH)
		}
	}

	t.Run("long multiline call detail", func(t *testing.T) {
		perm := scriptPermFixture([]map[string]any{{
			"toolName":     "Execute",
			"line":         2,
			"toolInput":    map[string]any{"command": longCmd},
			"confirmation": map[string]any{"type": "exec", "fullCommand": longCmd, "impactLevel": "medium"},
		}}, "import os\nos.execute('...')")
		_, tt := promptWindowTester(t, 900, 640, 1, []controller.Permission{perm}, nil)
		assertButtonInWindow(t, tt, 640, "No, cancel")
		assertButtonInWindow(t, tt, 640, "Yes, allow")
	})

	t.Run("expanded long script source", func(t *testing.T) {
		perm := scriptPermFixture([]map[string]any{{
			"toolName":     "Execute",
			"line":         1,
			"toolInput":    map[string]any{"command": "echo hi"},
			"confirmation": map[string]any{"type": "exec", "fullCommand": "echo hi", "impactLevel": "low"},
		}}, longCmd)
		_, tt := promptWindowTester(t, 900, 640, 1, []controller.Permission{perm}, nil)
		if err := tt.Click("Show source"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if _, ok := tt.Find("python_step_1 = 1"); !ok {
			t.Fatalf("expanded source missing first line in %q", tt.Texts())
		}
		assertButtonInWindow(t, tt, 640, "Yes, allow")
	})

	t.Run("many calls in script", func(t *testing.T) {
		calls := make([]map[string]any, 20)
		for i := range calls {
			cmd := fmt.Sprintf("echo call %d", i+1)
			calls[i] = map[string]any{
				"toolName":     "Execute",
				"line":         i + 1,
				"toolInput":    map[string]any{"command": cmd},
				"confirmation": map[string]any{"type": "exec", "fullCommand": cmd, "impactLevel": "low"},
			}
		}
		perm := scriptPermFixture(calls, "run()")
		_, tt := promptWindowTester(t, 900, 640, 1, []controller.Permission{perm}, nil)
		assertButtonInWindow(t, tt, 640, "Yes, allow")
	})

	t.Run("multiple long tool uses in one permission", func(t *testing.T) {
		rawCmd, _ := json.Marshal(longCmd)
		rawDetail, _ := json.Marshal(map[string]any{"type": "exec", "fullCommand": longCmd})
		uses := make([]protocol.ToolConfirmationInfo, 4)
		for i := range uses {
			uses[i] = protocol.ToolConfirmationInfo{
				ToolUse: protocol.ToolUse{
					ID:    fmt.Sprintf("u-%d", i),
					Name:  "Execute",
					Input: map[string]json.RawMessage{"command": rawCmd},
				},
				Details: protocol.ToolConfirmationDetails{Raw: rawDetail},
			}
		}
		perm := controller.Permission{
			RequestID: "perm-multi",
			SessionID: "s-test",
			ToolUses:  uses,
			Options: []protocol.ToolConfirmationListItem{
				{Label: "Yes, allow", Value: protocol.ToolConfirmationOutcomeProceedOnce},
				{Label: "No, cancel", Value: protocol.ToolConfirmationOutcomeCancel},
			},
		}
		_, tt := promptWindowTester(t, 900, 640, 1, []controller.Permission{perm}, nil)
		assertButtonInWindow(t, tt, 640, "Yes, allow")
	})

	t.Run("short window and zoomed text", func(t *testing.T) {
		perm := scriptPermFixture([]map[string]any{{
			"toolName":     "Execute",
			"line":         2,
			"toolInput":    map[string]any{"command": longCmd},
			"confirmation": map[string]any{"type": "exec", "fullCommand": longCmd, "impactLevel": "medium"},
		}}, longCmd)
		_, shortTT := promptWindowTester(t, 900, 420, 1, []controller.Permission{perm}, nil)
		assertButtonInWindow(t, shortTT, 420, "Yes, allow")

		_, zoomedTT := promptWindowTester(t, 900, 640, 1.5, []controller.Permission{perm}, nil)
		assertButtonInWindow(t, zoomedTT, 640, "Yes, allow")
	})
}

func TestLongAskUserOptionsKeepActionsInTheWindow(t *testing.T) {
	opts := make([]string, 15)
	descs := make([]string, 15)
	for i := range opts {
		opts[i] = fmt.Sprintf("Option %d", i+1)
		descs[i] = fmt.Sprintf("Detailed description for option %d", i+1)
	}
	ask := controller.AskUser{
		RequestID: "ask-long",
		SessionID: "s-test",
		Questions: []protocol.AskUserQuestion{{
			Index:              0,
			Topic:              "Scope",
			Question:           "Pick one option",
			Options:            opts,
			OptionDescriptions: descs,
		}},
	}
	_, tt := promptWindowTester(t, 900, 640, 1, nil, []controller.AskUser{ask})
	for _, label := range []string{"Cancel", "Answer"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("no %q in %q", label, tt.Texts())
		}
		if r.Y+r.H > 640 {
			t.Fatalf("%q is at %+v, below the 640 high window", label, r)
		}
	}
}

func TestMultipleStackedPromptsStayInTheWindow(t *testing.T) {
	lines := make([]string, 80)
	for i := range lines {
		lines[i] = fmt.Sprintf("echo step %d", i+1)
	}
	longCmd := strings.Join(lines, "\n")
	rawCmd, _ := json.Marshal(longCmd)
	rawDetail, _ := json.Marshal(map[string]any{"type": "exec", "fullCommand": longCmd})
	makePerm := func(id string) controller.Permission {
		return controller.Permission{
			RequestID: id,
			SessionID: "s-test",
			ToolUses: []protocol.ToolConfirmationInfo{{
				ToolUse: protocol.ToolUse{ID: id + "-u", Name: "Execute", Input: map[string]json.RawMessage{"command": rawCmd}},
				Details: protocol.ToolConfirmationDetails{Raw: rawDetail},
			}},
			Options: []protocol.ToolConfirmationListItem{
				{Label: "Yes, allow", Value: protocol.ToolConfirmationOutcomeProceedOnce},
				{Label: "No, cancel", Value: protocol.ToolConfirmationOutcomeCancel},
			},
		}
	}
	_, tt := promptWindowTester(t, 900, 640, 1, []controller.Permission{makePerm("p1"), makePerm("p2")}, nil)
	r1, ok1 := tt.Find("Permission request: Execute")
	if !ok1 {
		t.Fatalf("first permission card missing in %q", tt.Texts())
	}
	if r1.Y < 0 {
		t.Fatalf("permission card starts above the window: %+v", r1)
	}
	// The first card's options must fit inside the viewport.
	rBtn, okBtn := tt.Find("Yes, allow")
	if !okBtn {
		t.Fatalf("no Yes, allow in %q", tt.Texts())
	}
	if rBtn.Y+rBtn.H > 640 {
		t.Fatalf("Yes, allow is at %+v, below the 640 high window", rBtn)
	}
}

func TestWithdrawnQueuedRecordRendersCleanly(t *testing.T) {
	ui.TakeTurn(t)
	theme.RegisterFonts()
	k := kit.New(theme.Parse("light"), theme.FontChoice(""), theme.TextSize(""), 1)
	v := New("s-test", Env{Kit: func() *kit.Kit { return k }})

	render := func(recs []transcript.QueuedRecord) []string {
		tt := ui.NewTester(func() {
			k.BindTheme()
			Column(k).Style(s.Padding(k.Px(16))).Children(func() {
				v.queuedRecord(recs)
			})
		}, 600, 320)
		defer assertCleanReactive(t, tt)
		tt.Frame()
		return tt.Texts()
	}

	alone := render([]transcript.QueuedRecord{{
		ToolCallID: "call_w",
		State:      transcript.QueuedWithdrawn,
		Answers:    []transcript.QueuedAnswer{{Question: "Still need logs?"}},
	}})
	if !strings.Contains(strings.Join(alone, "\n"), "Withdrawn queued questions") || !strings.Contains(strings.Join(alone, "\n"), "Still need logs?") {
		t.Fatalf("alone withdrawn card missing expected text: %q", alone)
	}

	mixed := render([]transcript.QueuedRecord{
		{ToolCallID: "call_a", State: transcript.QueuedAnswered, Answers: []transcript.QueuedAnswer{{Question: "Env?", Answer: "prod"}}},
		{ToolCallID: "call_w", State: transcript.QueuedWithdrawn, Answers: []transcript.QueuedAnswer{{Question: "Region?"}}},
	})
	joined := strings.Join(mixed, "\n")
	if !strings.Contains(joined, "Answered queued questions") || !strings.Contains(joined, "prod") || !strings.Contains(joined, "withdrawn") {
		t.Fatalf("mixed queued card missing expected text: %q", mixed)
	}
}

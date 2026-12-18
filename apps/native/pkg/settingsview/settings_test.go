package settingsview

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	droid "github.com/kkkk2323/droid-sdk-go"
	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"

	"github.com/kkkk2323/droi/apps/native/pkg/defaults"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/models"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

func assertCleanGraph(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Errorf("untracked signal reads: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Errorf("static effects: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Errorf("owned writes: %v", got)
	}
	if got := tt.StoreWrites(); len(got) > 0 {
		t.Errorf("store writes: %v", got)
	}
}

// harness draws one section against a Fake Daemon: Update queues work for
// the test goroutine, which runs it before every frame.
type harness struct {
	t     *testing.T
	d     *fakedaemon.Daemon
	s     *Settings
	prefs *prefs.Store
	tt    *ui.Tester

	mu    sync.Mutex
	queue []func()
}

func newHarness(t *testing.T, build func(sv *Settings)) *harness {
	t.Helper()
	theme.RegisterFonts()
	d := fakedaemon.Start(t, fakedaemon.Scenario{})
	ctl := controller.New(controller.Config{
		URL:        d.URL,
		Credential: func(context.Context) (*droid.Credential, error) { return &droid.Credential{APIKey: "fk-test"}, nil },
	})
	t.Cleanup(func() { ctl.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := ctl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, d: d, prefs: prefs.Memory()}
	k := kit.New(theme.Light, "", "", 1)
	h.s = New(Env{
		Kit:      func() *kit.Kit { return k },
		Prefs:    h.prefs,
		Update:   h.update,
		Defaults: &Defaults{Controller: ctl, Update: h.update},
		Failed:   func(msg string) { t.Errorf("failed: %s", msg) },
	})
	h.tt = ui.NewTester(func() {
		k.BindTheme()
		ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(k.Px(24)), s.Padding(k.Px(32))).Children(func() { build(h.s) })
		})
	}, 900, 2000)
	h.frame()
	return h
}

func (h *harness) update(fn func()) {
	h.mu.Lock()
	h.queue = append(h.queue, fn)
	h.mu.Unlock()
}

func (h *harness) frame() {
	h.mu.Lock()
	q := h.queue
	h.queue = nil
	h.mu.Unlock()
	for _, fn := range q {
		fn()
	}
	h.tt.Frame()
}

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

func (h *harness) click(name string) {
	h.t.Helper()
	if err := h.tt.Click(name); err != nil {
		h.t.Fatalf("click %q: %v", name, err)
	}
	h.frame()
}

func (h *harness) hasText(sub string) bool {
	for _, txt := range h.tt.Texts() {
		if strings.Contains(txt, sub) {
			return true
		}
	}
	return false
}

// Picking a theme keeps it in the preferences and has the app apply it.
func TestGeneralKeepsTheThemePicked(t *testing.T) {
	applied := 0
	h := newHarness(t, func(sv *Settings) { sv.General(func() { applied++ }) })
	assertCleanGraph(t, h.tt)
	for _, want := range []string{"Appearance", "Language", "Font", "Text size"} {
		if !h.hasText(want) {
			t.Errorf("no %q in %q", want, h.tt.Texts())
		}
	}
	h.click("Theme")
	h.click("Dark")
	assertCleanGraph(t, h.tt)
	if got := prefs.Theme.Get(h.prefs); got != string(theme.Dark) || applied != 1 {
		t.Fatalf("theme %q, applied %d times", got, applied)
	}
}

// A Session default picked is saved through the Daemon and shown at once.
func TestSessionDefaultsSavesAPick(t *testing.T) {
	h := newHarness(t, func(sv *Settings) {
		sv.SessionDefaults("", func() { ui.Text("From the app") })
	})
	h.until("the defaults", func() bool { return h.hasText("Limits for specific models") })
	assertCleanGraph(t, h.tt)
	if !h.hasText("Shared with the droid CLI") || !h.hasText("From the app") {
		t.Fatalf("no note or banner: %q", h.tt.Texts())
	}
	h.click("Default interaction mode")
	h.click("Spec")
	req, err := h.d.WaitForRequest("daemon.update_session_defaults", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(req.Params), `"spec"`) {
		t.Fatalf("update_session_defaults %s", req.Params)
	}
	if dv := h.s.env.Defaults.Get(); dv == nil || dv.InteractionMode != "spec" {
		t.Fatalf("the defaults shown: %+v", dv)
	}
	// Toggling Compact automatically updates the switch and saves without
	// rebuilding the section tree.
	madeBefore := h.tt.Stats().Made
	h.click("Compact automatically")
	if _, err := h.d.WaitForRequest("daemon.update_session_defaults", 2); err != nil {
		t.Fatal(err)
	}
	if got := h.tt.Stats().Made; got != madeBefore {
		t.Fatalf("toggling switch created %d elements (want 0)", got-madeBefore)
	}
	assertCleanGraph(t, h.tt)
}

func sampleChoices() []models.Choice {
	m1 := 1.0
	m2 := 0.5
	return []models.Choice{
		{ID: "claude-opus-4-6", Label: "Claude Opus 4.6", Provider: "anthropic", ReasoningEfforts: []string{"low", "medium", "high"}, Multiplier: &m1},
		{ID: "gpt-5.4", Label: "GPT-5.4", Provider: "openai", ReasoningEfforts: []string{"medium", "high"}, Multiplier: &m2},
		{ID: "gemini-3-pro", Label: "Gemini 3 Pro", Provider: "google", ReasoningEfforts: []string{"low", "high"}},
	}
}

func TestModelPickerPopoverSearchKeyboardAndStar(t *testing.T) {
	theme.RegisterFonts()
	k := kit.New(theme.Light, "", "", 1)
	store := prefs.Memory()
	open := ui.NewSignal(false)
	var st PickerState
	model := ui.NewSignal("claude-opus-4-6")
	effort := ui.NewSignal("high")
	toolMode := ui.NewSignal(defaults.DirectOnly)
	choices := sampleChoices()

	tt := ui.NewTester(func() {
		k.BindTheme()
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Start), s.Justify(s.End), s.Padding(24)).Children(func() {
			ModelPicker(k, store, open, &st,
				func() []models.Choice { return choices },
				model.Get, effort.Get,
				model.Set, effort.Set,
				&ToolModeChoice{Value: toolMode.Get, OnChange: toolMode.Set},
			)
		})
	}, 700, 500)
	tt.Frame()
	assertCleanGraph(t, tt)
	if !tt.HasText("Claude Opus 4.6") || !tt.HasText("High") {
		t.Fatalf("trigger texts: %q", tt.Texts())
	}

	// Open the popover: Search models has AutoFocus so typing filters right away.
	if err := tt.Click("Model and reasoning effort"); err != nil {
		t.Fatalf("open picker: %v", err)
	}
	tt.Frame()
	assertCleanGraph(t, tt)
	if !open.Peek() || !tt.HasText("GPT-5.4") {
		t.Fatalf("popover did not open: open=%v texts=%q", open.Peek(), tt.Texts())
	}
	tt.Type("gpt")
	tt.Frame()
	if tt.HasText("Gemini 3 Pro") || !tt.HasText("GPT-5.4") {
		t.Fatalf("autofocused search did not filter: %q", tt.Texts())
	}
	st.query.Set("")
	tt.Frame()

	// Clicking the star button toggles favorites without closing or picking the model.
	if err := tt.Click("Star GPT-5.4"); err != nil {
		t.Fatalf("star model: %v", err)
	}
	tt.Frame()
	if !open.Peek() {
		t.Fatal("starring a model closed the picker")
	}
	if model.Peek() != "claude-opus-4-6" {
		t.Fatalf("starring changed model to %q", model.Peek())
	}
	if !prefs.FavoriteModels.Has(store, "gpt-5.4") {
		t.Fatal("gpt-5.4 was not starred")
	}

	// Change reasoning effort and tool mode inside the popover.
	if err := tt.Click("Medium"); err != nil {
		t.Fatalf("pick effort: %v", err)
	}
	tt.Frame()
	if effort.Peek() != "medium" {
		t.Fatalf("effort = %q, want medium", effort.Peek())
	}
	if err := tt.Click("Script"); err != nil {
		t.Fatalf("pick tool mode: %v", err)
	}
	tt.Frame()
	if toolMode.Peek() != defaults.ScriptOnly {
		t.Fatalf("toolMode = %q, want %q", toolMode.Peek(), defaults.ScriptOnly)
	}

	// Re-focus Search models. Clicking Star GPT-5.4 hovered row 1 (GPT-5.4);
	// KeyDown moves to row 2 (Gemini 3 Pro), KeyUp returns to row 1, and Enter picks it.
	if err := tt.Click("Search models"); err != nil {
		t.Fatalf("focus search: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if st.highlight.Peek() != 2 {
		t.Fatalf("highlight after KeyDown = %d, want 2", st.highlight.Peek())
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if st.highlight.Peek() != 1 {
		t.Fatalf("highlight after KeyUp = %d, want 1", st.highlight.Peek())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if open.Peek() {
		t.Fatal("Enter did not close picker")
	}
	if model.Peek() != "gpt-5.4" {
		t.Fatalf("model = %q, want gpt-5.4", model.Peek())
	}
	assertCleanGraph(t, tt)
}

// A settings-row model field with a long model name and its reasoning effort
// stays within its slot, ends with an ellipsis, and names both in its tooltip.
func TestModelEffortFieldTruncatesLongModelNameAndDescribesIt(t *testing.T) {
	theme.RegisterFonts()
	k := kit.New(theme.Light, "", "", 1)
	store := prefs.Memory()
	const longLabel = "Magpie · DeepSeek V4.1 Flash 1214 · routing group"
	choices := []models.Choice{{
		ID: "custom:magpie-deepseek-v4-1-flash-1214-a1b2c3", Label: longLabel,
		Provider: "generic-chat-completion-api", IsCustom: true,
		ReasoningEfforts: []string{"low", "medium", "high", "xhigh"}, DefaultReasoningEffort: "high",
	}}
	for _, tc := range []struct {
		name string
		slot float32
	}{{"slot 240", 240}, {"slot 200", 200}} {
		t.Run(tc.name, func(t *testing.T) {
			open := ui.NewSignal(false)
			var st PickerState
			model := ui.NewSignal(choices[0].ID)
			effort := ui.NewSignal("xhigh")
			tt := ui.NewTester(func() {
				k.BindTheme()
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16)).Children(func() {
					ui.Row().Style(s.Width(k.Px(tc.slot)), s.NoShrink(true), s.Justify(s.End)).Children(func() {
						ModelEffortField(k, store, "Model", nil, nil, open, &st,
							func() []models.Choice { return choices },
							model.Get, effort.Get,
							model.Set, effort.Set,
						)
					})
				})
			}, 360, 200)
			tt.Frame()
			assertCleanGraph(t, tt)

			btn, ok := tt.AccessByRole(ui.RoleButton, "Model")
			if !ok {
				t.Fatalf("no trigger: %q", tt.Texts())
			}
			if btn.Bounds.W > tc.slot {
				t.Fatalf("trigger %v wide, past its %v slot", btn.Bounds.W, tc.slot)
			}
			if btn.Bounds.X < 16 || btn.Bounds.X+btn.Bounds.W > 16+tc.slot {
				t.Fatalf("trigger %+v outside its slot [16, %v]", btn.Bounds, 16+tc.slot)
			}
			if want := longLabel + " · Extra high"; btn.Description != want {
				t.Fatalf("tooltip = %q, want %q", btn.Description, want)
			}
			lbl := "Extra high"
			effortRect, ok := tt.Find(lbl)
			if !ok {
				t.Fatalf("no %q in %q", lbl, tt.Texts())
			}
			if effortRect.X < btn.Bounds.X || effortRect.X+effortRect.W > btn.Bounds.X+btn.Bounds.W {
				t.Fatalf("effort %+v is squeezed out of the trigger %+v", effortRect, btn.Bounds)
			}

			if err := tt.Click("Model"); err != nil {
				t.Fatalf("open picker: %v", err)
			}
			tt.Frame()
			if !open.Peek() {
				t.Fatal("the panel did not open")
			}
			if err := tt.Click("Medium"); err != nil {
				t.Fatalf("pick effort: %v", err)
			}
			tt.Frame()
			if effort.Peek() != "medium" {
				t.Fatalf("effort = %q, want medium", effort.Peek())
			}
			assertCleanGraph(t, tt)
		})
	}
}

func TestModelPickerPhoneSheet(t *testing.T) {
	theme.RegisterFonts()
	k := kit.NewAppearance(kit.Appearance{Theme: theme.Light, Phone: true})
	store := prefs.Memory()
	open := ui.NewSignal(false)
	var st PickerState
	model := ui.NewSignal("claude-opus-4-6")
	effort := ui.NewSignal("high")
	choices := sampleChoices()

	tt := ui.NewTester(func() {
		k.BindTheme()
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16)).Children(func() {
			ModelPickerCompact(k, store, open, &st,
				func() []models.Choice { return choices },
				model.Get, effort.Get,
				model.Set, effort.Set,
				nil,
			)
		})
	}, 390, 844)
	tt.Frame()
	assertCleanGraph(t, tt)

	if err := tt.Click("Model and reasoning effort"); err != nil {
		t.Fatalf("open sheet: %v", err)
	}
	tt.Advance(450 * time.Millisecond)
	assertCleanGraph(t, tt)
	if !open.Peek() || !tt.HasText("Choose a model") || !tt.HasText("GPT-5.4") {
		t.Fatalf("sheet did not open: open=%v texts=%q", open.Peek(), tt.Texts())
	}

	if err := tt.Click("GPT-5.4"); err != nil {
		t.Fatalf("pick model in sheet: %v", err)
	}
	tt.Advance(450 * time.Millisecond)
	if open.Peek() || model.Peek() != "gpt-5.4" {
		t.Fatalf("after pick: open=%v model=%q", open.Peek(), model.Peek())
	}
	assertCleanGraph(t, tt)
}

// When droid's legacy-model-upgrade layer rewrites a newly picked older model
// (for example gemini-3.8-flash -> gemini-4-hydrogen or gpt-6.1-sol ->
// gpt-6.2-sol), Save retries once with acknowledgeLegacyModelId so the choice
// sticks. When the Daemon rewrote a non-legacy model for another reason and
// rejects the acknowledgement, Save does not report a failure.
func TestDefaultsSaveAcknowledgesLegacyModel(t *testing.T) {
	upgrades := map[string]string{
		"gemini-3.8-flash": "gemini-4-hydrogen",
		"gpt-6.1-sol":      "gpt-6.2-sol",
	}
	var (
		mu              sync.Mutex
		compactionModel = "gemini-4-hydrogen"
		subagentModels  = map[string]string{"lightModel": "custom:magpie-openai-gpt-6-1-sol-abcdef"}
		overrides       = map[string]bool{}
		updates         []map[string]any
		rejectAck       bool
	)
	effective := func() map[string]any {
		cm := compactionModel
		if up, ok := upgrades[cm]; ok && !overrides[cm] {
			cm = up
		}
		sub := map[string]string{}
		for k, v := range subagentModels {
			if up, ok := upgrades[v]; ok && !overrides[v] {
				v = up
			}
			sub[k] = v
		}
		return map[string]any{
			"compactionModel":       cm,
			"subagentModelSettings": sub,
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			_, raw, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var req struct {
				ID     string         `json:"id"`
				Method string         `json:"method"`
				Params map[string]any `json:"params"`
			}
			if err := json.Unmarshal(raw, &req); err != nil {
				return
			}
			var resp map[string]any
			switch req.Method {
			case "daemon.authenticate":
				resp = map[string]any{"type": "response", "id": req.ID, "result": map[string]any{"authenticated": true}}
			case "daemon.get_default_settings":
				mu.Lock()
				resp = map[string]any{"type": "response", "id": req.ID, "result": effective()}
				mu.Unlock()
			case "daemon.update_session_defaults":
				mu.Lock()
				updates = append(updates, req.Params)
				ack, _ := req.Params["acknowledgeLegacyModelId"].(string)
				if ack != "" && rejectAck {
					resp = map[string]any{"type": "response", "id": req.ID, "error": map[string]any{"code": -32603, "message": "Model is not legacy"}}
				} else {
					if ack != "" {
						overrides[ack] = true
					}
					if cm, ok := req.Params["compactionModel"].(string); ok {
						compactionModel = cm
					}
					if sub, ok := req.Params["subagentModelSettings"].(map[string]any); ok {
						for k, v := range sub {
							if str, ok := v.(string); ok {
								subagentModels[k] = str
							}
						}
					}
					resp = map[string]any{"type": "response", "id": req.ID, "result": map[string]any{"success": true, "defaults": effective()}}
				}
				mu.Unlock()
			default:
				resp = map[string]any{"type": "response", "id": req.ID, "result": map[string]any{}}
			}
			b, _ := json.Marshal(resp)
			if err := conn.Write(r.Context(), websocket.MessageText, b); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	ctl := controller.New(controller.Config{
		URL:        "ws" + strings.TrimPrefix(srv.URL, "http"),
		Credential: func(context.Context) (*droid.Credential, error) { return &droid.Credential{APIKey: "fk-test"}, nil },
	})
	t.Cleanup(func() { ctl.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := ctl.Connect(ctx); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{}, 16)
	var failedErr error
	defs := &Defaults{
		Controller: ctl,
		Update: func(fn func()) {
			fn()
			select {
			case done <- struct{}{}:
			default:
			}
		},
	}
	wait := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			if ok() {
				return
			}
			select {
			case <-done:
			case <-deadline:
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}

	defs.Get()
	wait("initial defaults", func() bool { return defs.Get() != nil })

	// 1. Summary model: gemini-3.8-flash is rewritten to gemini-4-hydrogen on
	// the first call, then acknowledged and kept.
	cm := "gemini-3.8-flash"
	defs.Save(*defs.Get(), defaults.Patch{CompactionModel: &cm}, func(err error) { failedErr = err })
	wait("compaction model reload", func() bool {
		mu.Lock()
		n := len(updates)
		mu.Unlock()
		return n >= 2 && defs.Get().CompactionModel == "gemini-3.8-flash"
	})
	mu.Lock()
	if len(updates) != 2 || updates[0]["acknowledgeLegacyModelId"] != nil || updates[1]["acknowledgeLegacyModelId"] != "gemini-3.8-flash" {
		t.Fatalf("compaction updates = %v", updates)
	}
	mu.Unlock()

	// 2. Subagent light task model: gpt-6.1-sol is rewritten to gpt-6.2-sol,
	// then acknowledged and kept.
	dv := *defs.Get()
	defs.Save(dv, defaults.Patch{SubagentModelSettings: defaults.WithSubagentTierModel(dv.SubagentModelSettings, "light", "gpt-6.1-sol")}, func(err error) { failedErr = err })
	wait("subagent model reload", func() bool {
		mu.Lock()
		n := len(updates)
		mu.Unlock()
		return n >= 4 && defs.Get().SubagentModelSettings["lightModel"] == "gpt-6.1-sol"
	})
	mu.Lock()
	if len(updates) != 4 || updates[2]["acknowledgeLegacyModelId"] != nil || updates[3]["acknowledgeLegacyModelId"] != "gpt-6.1-sol" {
		t.Fatalf("subagent updates = %v", updates)
	}
	// 3. A retry rejected as "Model is not legacy" does not fail the save.
	delete(overrides, "gemini-3.8-flash")
	rejectAck = true
	mu.Unlock()

	defs.Save(*defs.Get(), defaults.Patch{CompactionModel: &cm}, func(err error) { failedErr = err })
	wait("non-legacy retry completion", func() bool {
		mu.Lock()
		n := len(updates)
		mu.Unlock()
		return n >= 6 && defs.Get().CompactionModel == "gemini-4-hydrogen"
	})
	if failedErr != nil {
		t.Fatalf("unexpected save error: %v", failedErr)
	}
}

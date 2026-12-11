package app

import (
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"

	"github.com/kkkk2323/droi/apps/native/internal/readiness"
)

func f64(v float64) *float64 { return &v }

func saveReadinessShot(t *testing.T, h *harness, name string) {
	t.Helper()
	dir := os.Getenv("DROI_READINESS_SHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	img := h.tt.Image()
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func makeSampleReadinessRepo(t *testing.T, root string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".factory"), 0o755); err != nil {
		t.Fatal(err)
	}
	rep := readiness.Report{
		ReportID:     "rep-local-1",
		CreatedAt:    time.Now().Add(-15 * time.Minute).UnixMilli(),
		RepoURL:      "https://github.com/acme/opslens",
		Branch:       "main",
		CommitHash:   "a1b2c3d4e5f6",
		DroidVersion: "1.32.3",
		ModelUsed:    &readiness.ModelUsed{ID: "claude-opus-5-5", ReasoningEffort: "high"},
		Apps: map[string]readiness.AppInfo{
			"apps/web": {Description: "Main OpsLens SPA & Nitro server"},
		},
		Report: map[string]readiness.SignalEvaluation{
			// Style: 3 passed, 1 failed
			"lint_config":        {Numerator: f64(1), Denominator: 1, Rationale: "ESLint configured in eslint.config.js"},
			"type_check":         {Numerator: f64(1), Denominator: 1, Rationale: "TypeScript strict mode via tsc -b"},
			"formatter":          {Numerator: f64(1), Denominator: 1, Rationale: "Prettier with tailwindcss plugin"},
			"tech_debt_tracking": {Numerator: f64(0), Denominator: 1, Rationale: "No automated TODO/FIXME tracking in CI"},
			// Task Discovery: all 4 passed -> COMPLETE badge
			"issue_templates":       {Numerator: f64(1), Denominator: 1, Rationale: "Issue templates present"},
			"issue_labeling_system": {Numerator: f64(1), Denominator: 1, Rationale: "Canonical triage labels documented"},
			"backlog_health":        {Numerator: f64(1), Denominator: 1, Rationale: "Issues have clear titles"},
			"pr_templates":          {Numerator: f64(1), Denominator: 1, Rationale: "PR template present"},
			// Testing: 1 passed, 1 failed, 1 skipped
			"unit_tests_exist":        {Numerator: f64(1), Denominator: 1, Rationale: "Vitest unit tests in tests/"},
			"integration_tests_exist": {Numerator: f64(0), Denominator: 1, Rationale: "No end-to-end suite configured"},
			"flaky_test_detection":    {Numerator: nil, Denominator: 1, Rationale: "Not applicable for small suite"},
			// Docs: 2 passed
			"readme":    {Numerator: f64(1), Denominator: 1, Rationale: "README.md covers setup"},
			"agents_md": {Numerator: f64(1), Denominator: 1, Rationale: "AGENTS.md defines repo conventions"},
			// Build: 1 failed
			"fast_ci_feedback": {Numerator: f64(0), Denominator: 1, Rationale: "CI averages 14 minutes"},
			// Security: 2 failed to land at Level 4 (~67%) -> Wait: 10 passed / 14 measured = 71.4% -> Level 4
			"branch_protection": {Numerator: f64(0), Denominator: 1, Rationale: "Main branch allows direct push"},
			"secret_scanning":   {Numerator: f64(0), Denominator: 1, Rationale: "Secret scanning not enabled in CI"},
		},
	}
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".factory", "readiness-report.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReadinessSlashCommandsInComposerAndNewSession(t *testing.T) {
	ws := t.TempDir()
	h := newHarness(t, fakedaemon.Scenario{
		Sessions: []fakedaemon.SessionSpec{{
			Title:    "Dev work",
			Cwd:      ws,
			Messages: []fakedaemon.Message{{Role: "user", Text: "hi"}},
		}},
		Turn: &fakedaemon.Turn{Kind: "reply", Deltas: []string{"Starting evaluation"}},
	}, "")
	h.openSession("Dev work")
	h.until("the Session loaded", func() bool { return h.hasText("Context used") })
	h.click("Message")
	h.tt.Type("/readiness")
	h.until("readiness-report suggestion", func() bool {
		return h.hasText("readiness-report") && h.hasText("readiness-fix")
	})
	h.tt.Key(0, ui.KeyTab)
	h.frame()
	h.tt.Type("focus on tests")
	h.frame()
	if got := h.a.views[h.a.Route().SessionID].composer.textSig.Peek(); got != "/readiness-report focus on tests" {
		t.Fatalf("composer text = %q", got)
	}
	h.click("Send")
	h.until("the daemon received /readiness-report", func() bool {
		return h.hasText("Starting evaluation")
	})

	// Also verify the New session page offers both commands.
	h.click("New session")
	h.until("start button", func() bool { _, ok := h.tt.Find("Start session"); return ok })
	h.click("Message")
	h.typeInto("/readiness")
	h.until("new session readiness suggestions", func() bool {
		return h.hasText("readiness-report") && h.hasText("readiness-fix")
	})
	h.assertClean()
}

func TestReadinessOverviewDetailAndCriterionFix(t *testing.T) {
	tmp := t.TempDir()
	repoWithReport := filepath.Join(tmp, "opslens")
	repoWithout := filepath.Join(tmp, "fresh-service")
	makeSampleReadinessRepo(t, repoWithReport)
	if err := os.MkdirAll(filepath.Join(repoWithout, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, fakedaemon.Scenario{
		Sessions: []fakedaemon.SessionSpec{
			{Title: "OpsLens work", Cwd: repoWithReport, Messages: []fakedaemon.Message{{Role: "user", Text: "hi"}}},
			{Title: "Fresh work", Cwd: repoWithout, Messages: []fakedaemon.Message{{Role: "user", Text: "hi"}}},
		},
		Turn: &fakedaemon.Turn{Kind: "reply", Deltas: []string{"Fixing criterion now"}},
	}, "")

	h.until("sidebar sessions", func() bool { return h.hasText("OpsLens work") })
	h.click("Readiness")
	h.until("readiness overview loaded", func() bool {
		return h.hasText("Agent Readiness") && h.hasText("1 / 2") && h.hasText("opslens") && h.hasText("fresh-service")
	})
	saveReadinessShot(t, h, "01-overview")

	// Open the evaluated repository's detail view.
	h.click("View opslens")
	h.until("detail view loaded", func() bool {
		return h.hasText("PASS RATE BY CATEGORY") && h.hasText("LEVEL BREAKDOWN") && h.hasText("COMPLETE")
	})
	saveReadinessShot(t, h, "02-detail")

	// Scroll down to inspect criteria sections, filter to Failed, and open Technical Debt Tracking dialog.
	h.tt.Resize(refW, 1100)
	h.frame()
	saveReadinessShot(t, h, "02b-criteria")

	h.click("Failed (5)")
	h.until("failed criterion shown", func() bool {
		return h.hasText("Technical Debt Tracking") && !h.hasText("Linter Configuration")
	})
	h.click("Technical Debt Tracking")
	h.until("criterion detail dialog", func() bool {
		return h.hasText("EVALUATION RATIONALE") && h.hasText("No automated TODO/FIXME tracking in CI") && h.hasText("Fix with Droid")
	})
	saveReadinessShot(t, h, "03-dialog")

	// Trigger per-criterion fix and verify it starts a new Session and sends /readiness-fix.
	h.click("Fix Technical Debt Tracking")
	h.until("fix session opened and sent prompt", func() bool {
		if h.a.Route().Name != "session" {
			return false
		}
		return h.hasText("Fixing criterion now")
	})
	id := h.a.Route().SessionID
	st := h.ctl.Store().Session(id)
	if st == nil {
		t.Fatal("fix session not in store")
	}
	foundPrompt := false
	for _, m := range st.Messages() {
		for _, b := range m.Content {
			if strings.Contains(string(b.Raw), "/readiness-fix") && strings.Contains(string(b.Raw), "tech_debt_tracking") {
				foundPrompt = true
			}
		}
	}
	if !foundPrompt {
		t.Fatalf("fix session messages did not contain targeted /readiness-fix prompt")
	}
	h.assertClean()
}

func TestReadinessAnalyzeStartsReportSession(t *testing.T) {
	tmp := t.TempDir()
	repoWithout := filepath.Join(tmp, "brand-new-repo")
	if err := os.MkdirAll(filepath.Join(repoWithout, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, fakedaemon.Scenario{
		Sessions: []fakedaemon.SessionSpec{
			{Title: "Init", Cwd: repoWithout, Messages: []fakedaemon.Message{{Role: "user", Text: "hi"}}},
		},
		Turn: &fakedaemon.Turn{Kind: "reply", Deltas: []string{"Running readiness report"}},
	}, "")

	h.until("sidebar", func() bool { return h.hasText("Init") })
	h.click("Readiness")
	h.until("analyze button", func() bool { return h.hasText("brand-new-repo") && h.hasText("Not evaluated") })
	h.click("Analyze brand-new-repo")
	h.until("report session started", func() bool {
		return h.a.Route().Name == "session" && h.hasText("Running readiness report")
	})
	h.assertClean()
}

package readiness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/protocol"
)

func fptr(v float64) *float64 { return &v }

func TestScoreCalculationAndLevels(t *testing.T) {
	report := &Report{
		RepoURL: "https://github.com/example/repo",
		Report: map[string]SignalEvaluation{
			// Style: 2 passed, 1 failed (1/2 partial -> 0.5), 1 skipped
			"lint_config":      {Numerator: fptr(2), Denominator: 2, Rationale: "eslint configured"},
			"type_check":       {Numerator: fptr(1), Denominator: 1, Rationale: "tsc strict"},
			"formatter":        {Numerator: fptr(1), Denominator: 2, Rationale: "only 1 of 2 apps"},
			"pre_commit_hooks": {Numerator: nil, Denominator: 1, Rationale: "not applicable"},
			// Testing: 1 passed out of 1 measured (others unmeasured -> not complete)
			"unit_tests_exist": {Numerator: fptr(1), Denominator: 1, Rationale: "vitest"},
			// Custom criterion: must not change built-in level
			"org_custom_rule": {Numerator: fptr(0), Denominator: 1, Rationale: "missing"},
		},
	}

	got := Score(report)
	// Measured built-in ratios: 1 + 1 + 0.5 + 1 = 3.5 across 4 measured signals => 87.5% => Level 5
	if got.MeasuredCount != 4 {
		t.Fatalf("MeasuredCount = %d, want 4", got.MeasuredCount)
	}
	if got.PassedCount != 3 || got.FailedCount != 1 || got.SkippedCount != 1 {
		t.Fatalf("counts = passed:%d failed:%d skipped:%d, want 3/1/1", got.PassedCount, got.FailedCount, got.SkippedCount)
	}
	if got.Level != 5 {
		t.Fatalf("Level = %d (%.1f%%), want 5", got.Level, got.OverallPercent)
	}
	if got.HasNextLevel {
		t.Fatal("Level 5 should not report a next level")
	}

	// Style category pass rate: 2 passed / 3 measured = 66.67%
	styleRate := got.CategoryRatesByID[CategoryStyle]
	if styleRate < 66.6 || styleRate > 66.7 {
		t.Fatalf("style pass rate = %.2f, want ~66.67", styleRate)
	}

	// Custom criteria appear in their own trailing section.
	lastCat := got.Categories[len(got.Categories)-1]
	if !lastCat.Custom || len(lastCat.Items) != 1 || lastCat.Items[0].Criterion.ID != "org_custom_rule" {
		t.Fatalf("unexpected custom category: %+v", lastCat)
	}
}

func TestScoreLevelThresholdsAndComplete(t *testing.T) {
	// All 4 task_discovery criteria pass -> Complete must be true.
	// 4 passed out of 10 measured -> 40% -> Level 3, needs 2 checks to reach 60% (Level 4).
	signals := map[string]SignalEvaluation{
		"issue_templates":       {Numerator: fptr(1), Denominator: 1},
		"issue_labeling_system": {Numerator: fptr(1), Denominator: 1},
		"backlog_health":        {Numerator: fptr(1), Denominator: 1},
		"pr_templates":          {Numerator: fptr(1), Denominator: 1},
		"lint_config":           {Numerator: fptr(0), Denominator: 1},
		"type_check":            {Numerator: fptr(0), Denominator: 1},
		"formatter":             {Numerator: fptr(0), Denominator: 1},
		"pre_commit_hooks":      {Numerator: fptr(0), Denominator: 1},
		"strict_typing":         {Numerator: fptr(0), Denominator: 1},
		"unit_tests_exist":      {Numerator: fptr(0), Denominator: 1},
	}
	got := Score(&Report{Report: signals})
	if got.Level != 3 {
		t.Fatalf("Level = %d (%.1f%%), want 3", got.Level, got.OverallPercent)
	}
	if !got.HasNextLevel || got.NextLevel != 4 || got.ChecksForNextLevel != 2 {
		t.Fatalf("next level = has:%v next:%d checks:%d, want true/4/2", got.HasNextLevel, got.NextLevel, got.ChecksForNextLevel)
	}
	var foundTD bool
	for _, cat := range got.Categories {
		if cat.ID == CategoryTaskDiscovery {
			foundTD = true
			if !cat.Complete {
				t.Fatal("Task Discovery should be Complete when all 4 criteria pass")
			}
		}
		if cat.ID == CategoryStyle && cat.Complete {
			t.Fatal("Style should not be Complete when criteria fail")
		}
	}
	if !foundTD {
		t.Fatal("Task Discovery category missing")
	}
}

func TestLocalLoadAndCachePersistence(t *testing.T) {
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "demo-repo")
	sub := filepath.Join(repo, "packages", "web")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, ".factory"), 0o755); err != nil {
		t.Fatal(err)
	}

	raw := Report{
		ReportID:   "rep-1",
		CreatedAt:  1733900000000,
		RepoURL:    "https://github.com/acme/demo",
		CommitHash: "abc1234",
		Branch:     "main",
		Report: map[string]SignalEvaluation{
			"lint_config": {Numerator: fptr(1), Denominator: 1, Rationale: "ok"},
			"readme":      {Numerator: fptr(0), Denominator: 1, Rationale: "missing"},
		},
	}
	b, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".factory", "readiness-report.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}

	cachePath := filepath.Join(tmp, "readiness-cache.json")
	cache := OpenCache(cachePath)
	snap := cache.LoadForWorkspace(sub, "demo-repo", true)
	if !snap.HasReport || snap.Report == nil {
		t.Fatal("expected local report to load from repo root")
	}
	if snap.RepoRoot != repo {
		t.Fatalf("RepoRoot = %q, want %q", snap.RepoRoot, repo)
	}
	if snap.Score.Level != 3 {
		t.Fatalf("Level = %d (%.1f%%), want 3 (50%%)", snap.Score.Level, snap.Score.OverallPercent)
	}
	if len(snap.History) != 1 {
		t.Fatalf("History len = %d, want 1", len(snap.History))
	}

	// Reopen cache from disk and verify cached report survives even with readDisk=false.
	reopened := OpenCache(cachePath)
	snap2 := reopened.LoadForWorkspace(repo, "demo-repo", false)
	if !snap2.HasReport || snap2.Report.ReportID != "rep-1" {
		t.Fatalf("reopened cache did not return report: %+v", snap2)
	}
}

func TestExtractFromMessages(t *testing.T) {
	rawBlock, err := json.Marshal(map[string]any{
		"type": "tool_use",
		"id":   "toolu_1",
		"name": "analytics.readiness_store",
		"input": map[string]any{
			"repoUrl":    "https://github.com/acme/demo",
			"commitHash": "deadbeef",
			"branch":     "main",
			"report": map[string]any{
				"lint_config": map[string]any{"numerator": 1, "denominator": 1, "rationale": "oxlint"},
				"type_check":  map[string]any{"numerator": 1, "denominator": 1, "rationale": "tsc"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	msgs := []protocol.FactoryDroidMessage{
		{
			Role:      protocol.MessageRoleAssistant,
			CreatedAt: 1733900005000,
			Content:   []protocol.ContentBlock{{Type: protocol.ContentBlockTypeToolUse, Raw: rawBlock}},
		},
	}

	rep, ok := ExtractFromMessages(msgs, "sess-1")
	if !ok || rep == nil {
		t.Fatal("expected report to be extracted from tool_use message")
	}
	if rep.SourceSessionID != "sess-1" || rep.CommitHash != "deadbeef" || rep.Source != "cache" {
		t.Fatalf("unexpected extracted report metadata: %+v", rep)
	}
	sc := Score(rep)
	if sc.Level != 5 || sc.PassedCount != 2 {
		t.Fatalf("extracted score = level %d passed %d, want 5 / 2", sc.Level, sc.PassedCount)
	}
}

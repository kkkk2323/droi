package readiness

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
)

// SignalEvaluation is one criterion's score and rationale in a readiness report.
type SignalEvaluation struct {
	Numerator   *float64 `json:"numerator"`
	Denominator float64  `json:"denominator"`
	Rationale   string   `json:"rationale"`
}

// AppInfo describes one discovered application in a repository.
type AppInfo struct {
	Description string `json:"description"`
}

// ModelUsed records which model produced a report.
type ModelUsed struct {
	ID              string `json:"id"`
	ReasoningEffort string `json:"reasoningEffort,omitempty"`
}

// Report matches the JSON schema written to .factory/readiness-report.json and
// passed to analytics.readiness_store.
type Report struct {
	ReportID            string                      `json:"reportId,omitempty"`
	CreatedAt           int64                       `json:"createdAt,omitempty"`
	SourceSessionID     string                      `json:"sourceSessionId,omitempty"`
	RepoURL             string                      `json:"repoUrl"`
	Apps                map[string]AppInfo          `json:"apps,omitempty"`
	Report              map[string]SignalEvaluation `json:"report"`
	CommitHash          string                      `json:"commitHash,omitempty"`
	Branch              string                      `json:"branch,omitempty"`
	HasLocalChanges     bool                        `json:"hasLocalChanges,omitempty"`
	HasNonRemoteCommits bool                        `json:"hasNonRemoteCommits,omitempty"`
	ModelUsed           *ModelUsed                  `json:"modelUsed,omitempty"`
	DroidVersion        string                      `json:"droidVersion,omitempty"`

	// Source is "local" (.factory/readiness-report.json) or "cache" (captured
	// from a Session's readiness_store call). Not persisted in local reports.
	Source string `json:"source,omitempty"`
}

// Status is a criterion's evaluation outcome.
type Status uint8

const (
	StatusUnmeasured Status = iota
	StatusPassed
	StatusFailed
	StatusSkipped
)

// CriterionResult is one criterion paired with its evaluation and status.
type CriterionResult struct {
	Criterion Criterion
	Custom    bool
	Status    Status
	Passed    float64
	Total     float64
	Rationale string
}

// ScoreLabel formats the criterion's X/Y score, or "N/A" when skipped/unmeasured.
func (c CriterionResult) ScoreLabel() string {
	if c.Status == StatusSkipped || c.Status == StatusUnmeasured || c.Total <= 0 {
		return "N/A"
	}
	return fmt.Sprintf("%s/%s", trimNum(c.Passed), trimNum(c.Total))
}

func trimNum(v float64) string {
	if math.Abs(v-math.Round(v)) < 1e-6 {
		return fmt.Sprintf("%.0f", math.Round(v))
	}
	return fmt.Sprintf("%.1f", v)
}

// CategoryResult groups criteria under one technical pillar.
type CategoryResult struct {
	ID         Category
	Name       string
	Custom     bool
	PassRate   float64 // 0..100 among measured non-skipped criteria
	HasRate    bool
	Passed     int
	Failed     int
	Skipped    int
	Unmeasured int
	Measured   int
	Complete   bool
	Items      []CriterionResult
}

// LevelBreakdown is the pass percentage of built-in criteria at one level.
type LevelBreakdown struct {
	Level   int
	Name    string
	Percent float64
	Passed  int // scaled by 100, matching droid's checksPassed
	Total   int // scaled by 100
	Count   int // measured criteria at this level
}

// ScoreResult is the computed score breakdown of a Report.
type ScoreResult struct {
	Level              int
	LevelName          string
	LevelDescription   string
	OverallPercent     float64 // 0..100
	ChecksPassed       int     // scaled by 100
	ChecksTotal        int     // scaled by 100
	MeasuredCount      int
	PassedCount        int
	FailedCount        int
	SkippedCount       int
	UnmeasuredCount    int
	ChecksForNextLevel int
	HasNextLevel       bool
	NextLevel          int
	LevelBreakdowns    []LevelBreakdown
	Categories         []CategoryResult
	CategoryRatesByID  map[Category]float64
}

// EvaluationRatio returns numerator/denominator when measured and positive.
func EvaluationRatio(ev SignalEvaluation, ok bool) (float64, bool) {
	if !ok || ev.Numerator == nil || ev.Denominator <= 0 {
		return 0, false
	}
	r := *ev.Numerator / ev.Denominator
	if r < 0 {
		r = 0
	}
	if r > 1 {
		r = 1
	}
	return r, true
}

// LevelFromPercent maps the overall pass percentage (0..100) to Level 1..5,
// matching droid's calculateLevelFromPercent.
func LevelFromPercent(percent float64) int {
	switch {
	case percent >= 80:
		return 5
	case percent >= 60:
		return 4
	case percent >= 40:
		return 3
	case percent >= 20:
		return 2
	default:
		return 1
	}
}

// Score evaluates a Report using the same algorithm as Droid CLI.
func Score(r *Report) ScoreResult {
	var signals map[string]SignalEvaluation
	if r != nil {
		signals = r.Report
	}

	levelRatios := make([]float64, len(Levels))
	levelCounts := make([]int, len(Levels))
	var totalRatioSum float64
	totalSignals := 0

	byCat := make(map[Category]*CategoryResult, len(Categories)+1)
	orderedCats := make([]*CategoryResult, 0, len(Categories)+1)
	for _, cat := range Categories {
		cr := &CategoryResult{ID: cat.ID, Name: cat.Name}
		byCat[cat.ID] = cr
		orderedCats = append(orderedCats, cr)
	}

	var passedCount, failedCount, skippedCount, unmeasuredCount int

	for _, c := range Criteria {
		ev, exists := signals[c.ID]
		res := CriterionResult{
			Criterion: c,
			Rationale: strings.TrimSpace(ev.Rationale),
		}
		if !exists {
			res.Status = StatusUnmeasured
			unmeasuredCount++
		} else if ev.Numerator == nil {
			res.Status = StatusSkipped
			res.Total = ev.Denominator
			skippedCount++
		} else {
			res.Passed = *ev.Numerator
			res.Total = ev.Denominator
			if ev.Denominator > 0 && *ev.Numerator >= ev.Denominator {
				res.Status = StatusPassed
				passedCount++
			} else {
				res.Status = StatusFailed
				failedCount++
			}
			if ratio, ok := EvaluationRatio(ev, true); ok {
				idx := c.Level - 1
				if idx >= 0 && idx < len(Levels) {
					levelRatios[idx] += ratio
					levelCounts[idx]++
				}
				totalRatioSum += ratio
				totalSignals++
			}
		}

		if cat := byCat[c.Category]; cat != nil {
			cat.Items = append(cat.Items, res)
			switch res.Status {
			case StatusPassed:
				cat.Passed++
				cat.Measured++
			case StatusFailed:
				cat.Failed++
				cat.Measured++
			case StatusSkipped:
				cat.Skipped++
			case StatusUnmeasured:
				cat.Unmeasured++
			}
		}
	}

	// Collect any organization-defined custom criteria present in the report
	// without affecting the built-in readiness level.
	var customIDs []string
	for id := range signals {
		if _, builtIn := criteriaByID[id]; !builtIn {
			customIDs = append(customIDs, id)
		}
	}
	slices.Sort(customIDs)
	if len(customIDs) > 0 {
		customCat := &CategoryResult{
			ID:     CategoryCustom,
			Name:   l10n.N("Custom Criteria"),
			Custom: true,
		}
		for _, id := range customIDs {
			ev := signals[id]
			res := CriterionResult{
				Criterion: Criterion{
					ID:       id,
					Name:     humanizeID(id),
					Category: CategoryCustom,
					Level:    3,
					Scope:    ScopeRepository,
				},
				Custom:    true,
				Rationale: strings.TrimSpace(ev.Rationale),
			}
			if ev.Numerator == nil {
				res.Status = StatusSkipped
				res.Total = ev.Denominator
				customCat.Skipped++
			} else {
				res.Passed = *ev.Numerator
				res.Total = ev.Denominator
				if ev.Denominator > 0 && *ev.Numerator >= ev.Denominator {
					res.Status = StatusPassed
					customCat.Passed++
				} else {
					res.Status = StatusFailed
					customCat.Failed++
				}
				customCat.Measured++
			}
			customCat.Items = append(customCat.Items, res)
		}
		orderedCats = append(orderedCats, customCat)
	}

	levelBreakdowns := make([]LevelBreakdown, len(Levels))
	for i, ld := range Levels {
		pct := 0.0
		if levelCounts[i] > 0 {
			pct = (levelRatios[i] / float64(levelCounts[i])) * 100
		}
		levelBreakdowns[i] = LevelBreakdown{
			Level:   ld.Level,
			Name:    ld.Name,
			Percent: pct,
			Passed:  int(math.Round(levelRatios[i] * 100)),
			Total:   levelCounts[i] * 100,
			Count:   levelCounts[i],
		}
	}

	overallPercent := 0.0
	if totalSignals > 0 {
		overallPercent = (totalRatioSum / float64(totalSignals)) * 100
	}
	level := LevelFromPercent(overallPercent)
	info := LevelInfo(level)

	hasNext := level < 5 && totalSignals > 0
	checksNeeded := 0
	nextLevel := level
	if hasNext {
		nextLevel = level + 1
		nextThreshold := float64(level * 20)
		needPct := math.Max(0, nextThreshold-overallPercent)
		checksNeeded = int(math.Ceil((needPct / 100) * float64(totalSignals)))
	}

	catsOut := make([]CategoryResult, 0, len(orderedCats))
	catRates := make(map[Category]float64, len(Categories))
	for _, cat := range orderedCats {
		if cat.Measured > 0 {
			cat.PassRate = (float64(cat.Passed) / float64(cat.Measured)) * 100
			cat.HasRate = true
			if !cat.Custom {
				catRates[cat.ID] = cat.PassRate
			}
		}
		applicable := cat.Measured + cat.Unmeasured
		cat.Complete = applicable > 0 && cat.Unmeasured == 0 && cat.Failed == 0
		catsOut = append(catsOut, *cat)
	}

	return ScoreResult{
		Level:              level,
		LevelName:          info.Name,
		LevelDescription:   info.Description,
		OverallPercent:     overallPercent,
		ChecksPassed:       int(math.Round(totalRatioSum * 100)),
		ChecksTotal:        totalSignals * 100,
		MeasuredCount:      totalSignals,
		PassedCount:        passedCount,
		FailedCount:        failedCount,
		SkippedCount:       skippedCount,
		UnmeasuredCount:    unmeasuredCount,
		ChecksForNextLevel: checksNeeded,
		HasNextLevel:       hasNext,
		NextLevel:          nextLevel,
		LevelBreakdowns:    levelBreakdowns,
		Categories:         catsOut,
		CategoryRatesByID:  catRates,
	}
}

// RepoSnapshot pairs a Workspace with its latest readiness report (if any).
type RepoSnapshot struct {
	Workspace string
	Label     string
	RepoRoot  string
	Report    *Report
	Score     ScoreResult
	HasReport bool
	History   []HistoryPoint
}

// HistoryPoint records one historical score for a workspace.
type HistoryPoint struct {
	CreatedAt      int64   `json:"createdAt"`
	Level          int     `json:"level"`
	OverallPercent float64 `json:"overallPercent"`
	CommitHash     string  `json:"commitHash,omitempty"`
}

// OverviewSummary aggregates readiness across tracked local workspaces.
type OverviewSummary struct {
	OrgLevel          int
	HasOrgLevel       bool
	TrackedCount      int
	TotalCount        int
	AvgPassRate       float64
	LastUpdated       int64
	CategoryPassRates map[Category]float64
	CategoryHasData   map[Category]bool
}

// Summarize computes aggregate metrics across a slice of RepoSnapshots.
func Summarize(repos []RepoSnapshot) OverviewSummary {
	out := OverviewSummary{
		TotalCount:        len(repos),
		CategoryPassRates: make(map[Category]float64, len(Categories)),
		CategoryHasData:   make(map[Category]bool, len(Categories)),
	}
	var levelSum int
	var pctSum float64
	catSums := make(map[Category]float64, len(Categories))
	catCounts := make(map[Category]int, len(Categories))

	for _, r := range repos {
		if !r.HasReport || r.Report == nil {
			continue
		}
		out.TrackedCount++
		levelSum += r.Score.Level
		pctSum += r.Score.OverallPercent
		if r.Report.CreatedAt > out.LastUpdated {
			out.LastUpdated = r.Report.CreatedAt
		}
		for catID, rate := range r.Score.CategoryRatesByID {
			catSums[catID] += rate
			catCounts[catID]++
		}
	}

	if out.TrackedCount > 0 {
		avg := levelSum / out.TrackedCount
		if avg < 1 {
			avg = 1
		}
		if avg > 5 {
			avg = 5
		}
		out.OrgLevel = avg
		out.HasOrgLevel = true
		out.AvgPassRate = pctSum / float64(out.TrackedCount)
	}
	for _, c := range Categories {
		if n := catCounts[c.ID]; n > 0 {
			out.CategoryPassRates[c.ID] = catSums[c.ID] / float64(n)
			out.CategoryHasData[c.ID] = true
		}
	}
	return out
}

func humanizeID(id string) string {
	parts := strings.Split(id, "_")
	for i, p := range parts {
		if p == "" {
			continue
		}
		parts[i] = strings.ToUpper(p[:1]) + p[1:]
	}
	return strings.Join(parts, " ")
}

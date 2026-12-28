package gitprovider

import (
	"encoding/json"
	"strings"
	"time"
)

// Codeup's OpenAPI shapes, from GetChangeRequest and
// ListChangeRequestCICheckList. Pointers distinguish a field the response
// left out from a real zero.

type codeupChangeRequest struct {
	LocalID                *int                 `json:"localId"`
	ProjectID              *int64               `json:"projectId"`
	Title                  string               `json:"title"`
	Status                 string               `json:"status"`
	ConflictCheckStatus    string               `json:"conflictCheckStatus"`
	AllRequirementsPass    *bool                `json:"allRequirementsPass"`
	SourceBranch           string               `json:"sourceBranch"`
	TargetBranch           string               `json:"targetBranch"`
	WebURL                 string               `json:"webUrl"`
	DetailURL              string               `json:"detailUrl"`
	UnResolvedCommentCount *int                 `json:"unResolvedCommentCount"`
	TotalCommentCount      *int                 `json:"totalCommentCount"`
	Reviewers              *[]codeupReviewer    `json:"reviewers"`
	WorkInProgress         *bool                `json:"workInProgress"`
	WorkInProgressSnake    *bool                `json:"work_in_progress"`
	CheckList              []codeupCheck        `json:"checkList"`
	CheckStatInfo          *codeupCheckStatInfo `json:"checkStatInfo"`
	CommitStatuses         []codeupCommitStatus `json:"commitStatuses"`
}

type codeupReviewer struct {
	Name                string `json:"name"`
	Username            string `json:"username"`
	HasReviewed         *bool  `json:"hasReviewed"`
	ReviewOpinionStatus string `json:"reviewOpinionStatus"`
}

type codeupCheck struct {
	TaskName string `json:"taskName"`
	State    string `json:"state"`
	Required *bool  `json:"required"`
}

type codeupCheckStatInfo struct {
	ErrorCount      *int `json:"errorCount"`
	FailureCount    *int `json:"failureCount"`
	InProgressCount *int `json:"inProgressCount"`
	RunningCount    *int `json:"runningCount"`
	SuccessCount    *int `json:"successCount"`
}

type codeupCommitStatus struct {
	Context  string `json:"context"`
	State    string `json:"state"`
	Required *bool  `json:"required"`
}

type codeupPatchSet struct {
	PatchSetBizID        string `json:"patchSetBizId"`
	CommitID             string `json:"commitId"`
	VersionNo            int    `json:"versionNo"`
	CreateTime           string `json:"createTime"`
	RelatedMergeItemType string `json:"relatedMergeItemType"`
}

type codeupCICheckList struct {
	CheckList      []codeupCheck        `json:"checkList"`
	CheckStatInfo  *codeupCheckStatInfo `json:"checkStatInfo"`
	CommitStatuses []codeupCommitStatus `json:"commitStatuses"`
	Status         string               `json:"status"`
}

// codeupState maps Codeup's status values. An unknown value stays unknown,
// never Open. UNDER_DEV is development (a draft); a workInProgress flag
// makes any open request a draft.
func codeupState(status string, wip *bool) State {
	if wip != nil && *wip {
		return StateDraft
	}
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "MERGED":
		return StateMerged
	case "CLOSED":
		return StateClosed
	case "UNDER_REVIEW", "TO_BE_MERGED":
		return StateOpen
	case "UNDER_DEV":
		return StateDraft
	}
	return StateUnknown
}

func codeupConflict(status string) Conflict {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "NO_CONFLICT":
		return ConflictClean
	case "HAS_CONFLICT":
		return ConflictConflicting
	}
	return ConflictUnknown
}

func codeupReview(reviewers *[]codeupReviewer) Review {
	if reviewers == nil || len(*reviewers) == 0 {
		return ReviewUnknown
	}
	anyReviewed := false
	allPass := true
	for _, r := range *reviewers {
		opinion := strings.ToUpper(strings.TrimSpace(r.ReviewOpinionStatus))
		reviewed := r.HasReviewed != nil && *r.HasReviewed
		if opinion == "NOT_PASS" {
			return ReviewChangesRequested
		}
		if reviewed || opinion == "PASS" {
			anyReviewed = true
		}
		if !reviewed || opinion != "PASS" {
			allPass = false
		}
	}
	if anyReviewed && allPass {
		return ReviewApproved
	}
	if anyReviewed {
		return ReviewRequired
	}
	return ReviewRequired
}

// codeupChecks aggregates checkList, then commitStatuses, then checkStatInfo.
// When none of them says anything, the result is unknown.
func codeupChecks(list []codeupCheck, statuses []codeupCommitStatus, stat *codeupCheckStatInfo, tabStatus string) Checks {
	if len(list) > 0 {
		allPass := true
		any := false
		for _, c := range list {
			switch strings.ToUpper(strings.TrimSpace(c.State)) {
			case "FAIL", "FAILED", "ERROR":
				return ChecksFail
			case "RUNNING", "IN_PROGRESS", "PENDING", "QUEUED":
				allPass = false
				any = true
			case "PASS", "SUCCESS", "SKIPPED", "NEUTRAL":
				any = true
			default:
				allPass = false
				any = true
			}
		}
		if allPass && any {
			return ChecksPass
		}
		return ChecksPending
	}
	if len(statuses) > 0 {
		allPass := true
		any := false
		for _, c := range statuses {
			switch strings.ToLower(strings.TrimSpace(c.State)) {
			case "failed", "failure", "error":
				return ChecksFail
			case "pending", "running", "in_progress", "queued":
				allPass = false
				any = true
			case "success", "skipped", "neutral":
				any = true
			default:
				allPass = false
				any = true
			}
		}
		if allPass && any {
			return ChecksPass
		}
		return ChecksPending
	}
	if stat != nil {
		n := func(p *int) int {
			if p == nil {
				return 0
			}
			return *p
		}
		total := n(stat.ErrorCount) + n(stat.FailureCount) + n(stat.InProgressCount) + n(stat.RunningCount) + n(stat.SuccessCount)
		if total > 0 {
			if n(stat.ErrorCount) > 0 || n(stat.FailureCount) > 0 {
				return ChecksFail
			}
			if n(stat.InProgressCount) > 0 || n(stat.RunningCount) > 0 {
				return ChecksPending
			}
			if n(stat.SuccessCount) > 0 {
				return ChecksPass
			}
		}
	}
	switch strings.ToUpper(strings.TrimSpace(tabStatus)) {
	case "PASS":
		return ChecksPass
	case "FAIL":
		return ChecksFail
	case "RUNNING":
		return ChecksPending
	}
	return ChecksUnknown
}

func selectLatestCodeupPatchSet(raw []byte) string {
	var items []codeupPatchSet
	if err := json.Unmarshal(raw, &items); err != nil {
		var wrapped struct {
			Result []codeupPatchSet `json:"result"`
		}
		if json.Unmarshal(raw, &wrapped) != nil {
			return ""
		}
		items = wrapped.Result
	}
	var best *codeupPatchSet
	for i := range items {
		p := &items[i]
		if !strings.EqualFold(strings.TrimSpace(p.RelatedMergeItemType), "MERGE_SOURCE") || p.PatchSetBizID == "" {
			continue
		}
		if best == nil || p.VersionNo > best.VersionNo ||
			(p.VersionNo == best.VersionNo && p.CreateTime > best.CreateTime) {
			best = p
		}
	}
	if best == nil {
		return ""
	}
	return best.PatchSetBizID
}

// codeupSnapshot maps a GetChangeRequest answer into the unified model.
func codeupSnapshot(ref Ref, cr codeupChangeRequest, checks Checks, now time.Time) Snapshot {
	snap := Snapshot{
		Ref:                ref,
		State:              codeupState(cr.Status, firstBool(cr.WorkInProgress, cr.WorkInProgressSnake)),
		Title:              strings.TrimSpace(cr.Title),
		Number:             ref.Number,
		URL:                ref.URL,
		Branch:             strings.TrimSpace(cr.SourceBranch),
		BaseBranch:         strings.TrimSpace(cr.TargetBranch),
		Checks:             checks,
		Review:             codeupReview(cr.Reviewers),
		Conflict:           codeupConflict(cr.ConflictCheckStatus),
		UnresolvedComments: cr.UnResolvedCommentCount,
		FetchedAt:          now,
	}
	if cr.LocalID != nil && *cr.LocalID > 0 {
		snap.Number = *cr.LocalID
		snap.Ref.Number = *cr.LocalID
	}
	if u := strings.TrimSpace(firstString(cr.WebURL, cr.DetailURL)); u != "" {
		if parsed, ok := ParseURL(u); ok {
			// Keep the link the user can open, while preserving the
			// configured web host for repo/key identity.
			snap.URL = parsed.URL
			snap.Ref.URL = parsed.URL
			if snap.Ref.Repo == "" {
				snap.Ref.Repo = parsed.Repo
			}
		} else if strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") {
			snap.URL = u
			snap.Ref.URL = u
		}
	}
	return snap
}

func firstBool(a, b *bool) *bool {
	if a != nil {
		return a
	}
	return b
}

func firstString(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

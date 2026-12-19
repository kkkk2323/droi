package app

import (
	"strings"

	"github.com/kkkk2323/droi/apps/native/internal/alerts"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
)

type runCompletion struct {
	endedAt, prevEndedAt int64
}

// automationRunOf is the Automation a listed run Session belongs to, unless
// it is a subagent or archived.
func automationRunOf(s sessions.Summary) (id, name string) {
	if s.CallingSessionID != "" || s.ArchivedAt != "" {
		return "", ""
	}
	return sessions.AutomationRun(s.Tags)
}

// automationRunSummary finds the listed summary of Session id.
func (a *App) automationRunSummary(id string) (sessions.Summary, bool) {
	for _, s := range a.listedNow() {
		if s.SessionID == id {
			return s, true
		}
	}
	return sessions.Summary{}, false
}

// alertAutomationCompletion raises a completion alert for an Automation run
// whose Session Times EndedAt just advanced in an incremental snapshot. It
// skips the open run, waits for a summary that has not listed yet, and lets
// watchAlerts deduplicate a loaded run.
func (a *App) alertAutomationCompletion(id string, endedAt, prevEndedAt int64) {
	if r := a.routeSig.Peek(); r.Name == "session" && r.SessionID == id {
		return
	}
	s, ok := a.automationRunSummary(id)
	if !ok {
		if a.pendingRunCompletions == nil {
			a.pendingRunCompletions = map[string]runCompletion{}
		}
		a.pendingRunCompletions[id] = runCompletion{endedAt: endedAt, prevEndedAt: prevEndedAt}
		return
	}
	if a.pendingRunCompletions != nil {
		delete(a.pendingRunCompletions, id)
	}
	aid, name := automationRunOf(s)
	if aid == "" || !a.sessionUnreadNow(id) {
		return
	}
	title := trimOr(name, trimOr(s.Title, L("Untitled session")))
	a.raiseAutomationTimesCompletion(id, title, endedAt, prevEndedAt)
}

// flushPendingRunCompletions retries completions that arrived before their
// run Session was in the listed Sessions.
func (a *App) flushPendingRunCompletions() {
	if len(a.pendingRunCompletions) == 0 {
		return
	}
	pending := a.pendingRunCompletions
	a.pendingRunCompletions = nil
	for id, c := range pending {
		a.alertAutomationCompletion(id, c.endedAt, c.prevEndedAt)
	}
}

// raiseFromStore is raise for watchAlerts' Store events. An Automation run's
// completion shares its one-per-EndedAt dedup with followTimes.
func (a *App) raiseFromStore(id, title string, ev alerts.Event) {
	if ev == alerts.Completion {
		if s, ok := a.automationRunSummary(id); ok {
			if aid, _ := automationRunOf(s); aid != "" {
				a.raiseStoreAutomationCompletion(id, title)
				return
			}
		}
	}
	a.raise(id, title, ev)
}

// raiseAutomationTimesCompletion raises the Session Times path's completion
// once. The Store path may already have reported the same turn: its pending
// EndedAt is consumed, or a later snapshot may carry the same EndedAt that
// was already raised.
func (a *App) raiseAutomationTimesCompletion(id, title string, endedAt, prevEndedAt int64) {
	if a.alertedEnded == nil {
		a.alertedEnded = map[string]int64{}
	}
	if a.alertedEnded[id] == endedAt {
		return
	}
	if pending, ok := a.storeAlertPending[id]; ok {
		delete(a.storeAlertPending, id)
		if pending >= prevEndedAt {
			a.alertedEnded[id] = endedAt
			return
		}
	}
	a.alertedEnded[id] = endedAt
	a.raise(id, title, alerts.Completion)
}

// raiseStoreAutomationCompletion raises watchAlerts' completion for an
// Automation run, unless Session Times already reported this turn, and leaves
// its EndedAt pending so a Times snapshot catching up does not alert again.
func (a *App) raiseStoreAutomationCompletion(id, title string) {
	if a.alertedEnded == nil {
		a.alertedEnded = map[string]int64{}
	}
	endedAt := a.sessionEndedAt(id)
	if endedAt > 0 && a.alertedEnded[id] >= endedAt {
		// followTimes already raised this EndedAt, or an earlier alert's
		// EndedAt is still what this window shows and followTimes will raise
		// the new one when its snapshot arrives.
		return
	}
	if s, ok := a.automationRunSummary(id); ok {
		_, name := automationRunOf(s)
		title = trimOr(name, trimOr(s.Title, title))
	}
	title = trimOr(strings.TrimSpace(title), L("Untitled session"))
	a.alertedEnded[id] = endedAt
	if a.storeAlertPending == nil {
		a.storeAlertPending = map[string]int64{}
	}
	a.storeAlertPending[id] = endedAt
	a.raise(id, title, alerts.Completion)
}

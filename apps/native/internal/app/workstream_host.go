package app

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/defaults"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droi/apps/native/pkg/sessionview"
)

// starterBlank is the New Workstream dialog's choice of no starter.
const starterBlank = "blank"

// newWorkstreamOf is what the Host is asked to start: the name, the folder,
// the symbol and the starter; the first message comes from the user in the
// orchestrator's page.
func newWorkstreamOf(name, workspace, symbol, starter string) gateway.NewWorkstream {
	if starter == starterBlank {
		starter = ""
	}
	return gateway.NewWorkstream{Title: name, Workspace: workspace, Symbol: symbol, Starter: starter}
}

// starterMissingBrief is what the orchestrator is told when the user chose a
// starter and the Host, an older Droi, started the Workstream without it.
// Such a Host does not say so, and the window shows no notice once the
// dialog closes, so the orchestrator tells the user with its first answer.
const starterMissingBrief = `The user chose the Research starter for this Workstream, but the Droi that runs it is older than the window that started it and has no autoresearch. When the user's next message arrives, tell them that first, and that updating Droi on that computer brings it; then go on with their message as usual.`

// briefStarterMissing sends starterMissingBrief to the orchestrator orch, for
// its model alone and without starting a turn.
func (a *App) briefStarterMissing(orch string) {
	if a.ctl == nil || orch == "" {
		return
	}
	go func() {
		cl, err := a.ctl.Client()
		if err != nil {
			return
		}
		if _, err := cl.LoadSession(a.ctx, protocol.LoadSessionParams{SessionID: orch}); err != nil {
			return
		}
		skip := true
		_, _ = cl.AddUserMessage(a.ctx, protocol.AddUserMessageParams{
			SessionID:     orch,
			Text:          "<system-reminder>\n" + starterMissingBrief + "\n</system-reminder>",
			SkipAgentLoop: &skip,
			Visibility:    protocol.MessageVisibilityLLMOnly,
		})
	}()
}

// editWorkstream gives Workstream id a new name or symbol; nil leaves one as it
// is. A Host without edits only renames the orchestrator's Session.
func (a *App) editWorkstream(id string, title, symbol *string) {
	gw := a.cfg.Gateway
	if gw == nil || id == "" {
		return
	}
	if title != nil {
		trimmed := strings.TrimSpace(*title)
		if trimmed == "" {
			title = nil
		} else {
			title = &trimmed
		}
	}
	if title != nil {
		if orch := a.orchestratorSession(id); orch != "" {
			if sel := findSummary(a.listedNow(), orch); sel != nil && sel.Title == *title {
				title = nil
			}
		}
	}
	if title == nil && symbol == nil {
		return
	}
	go func() {
		err := gw.EditWorkstream(a.ctx, gateway.WorkstreamEdit{ID: id, Title: title, Symbol: symbol})
		if errors.Is(err, gateway.ErrNotFound) && title != nil {
			if orch := a.orchestratorSession(id); orch != "" {
				a.renameSession(orch, *title)
			}
			return
		}
		a.post(func() {
			if err != nil {
				a.setWsNotice(L("Could not save the workstream: %s", err), true)
				return
			}
			a.reloadList()
			a.loadWorkstreams(true)
		})
	}()
}

// agentInfo is what a transcript's rows say of the agent whose Session is id:
// its name and what it does or waits for. ok is false for a Session no
// Workstream lists as an agent. Called inside sessionview's untracked row body,
// so it reads non-tracking snapshots only.
func (a *App) agentInfo(id string) (sessionview.AgentInfo, bool) {
	for _, w := range a.workstreams.list {
		for _, ag := range w.Agents {
			if ag.SessionID != id && a.resolve(ag.SessionID) != a.resolve(id) {
				continue
			}
			group, how := a.agentStatus(ag)
			return sessionview.AgentInfo{
				Title:    ag.Title,
				Activity: a.agentActivity(a.resolve(ag.SessionID), group, how),
				Waiting:  group == "waiting",
				State:    group,
			}, true
		}
	}
	return sessionview.AgentInfo{}, false
}

// pruneWsStates drops what the window keeps of Workstreams the Host no longer
// has, and the tabs of agents it no longer has or has archived, other than
// the one shown.
func (a *App) pruneWsStates() {
	s := &a.workstreams
	if s.list == nil {
		return
	}
	a.wsState("")
	for id, u := range s.ui {
		w := a.findWorkstream(id)
		if w == nil {
			a.setWsState(id, func(u *workstreamUI) { *u = workstreamUI{} })
			continue
		}
		var updated []string
		changed := false
		for _, tab := range u.Tabs {
			var matched *gateway.WorkstreamAgent
			nextTab := tab
			for i := range w.Agents {
				ag := &w.Agents[i]
				resolvedAg := a.resolve(ag.SessionID)
				if ag.SessionID == tab || resolvedAg == tab {
					matched = ag
					nextTab = resolvedAg
					break
				}
				if a.resolve(tab) == ag.SessionID {
					matched = ag
					nextTab = ag.SessionID
					break
				}
			}
			if matched == nil {
				changed = true
				continue
			}
			if nextTab != tab {
				changed = true
			}
			if matched.ArchivedAt != "" && nextTab != u.Active && tab != u.Active {
				changed = true
				continue
			}
			if !slices.Contains(updated, nextTab) {
				updated = append(updated, nextTab)
			} else {
				changed = true
			}
		}
		active := u.Active
		if active != "" {
			resolvedActive := a.resolve(active)
			if resolvedActive != active {
				active = resolvedActive
				changed = true
			}
		}
		if changed {
			a.setWsState(id, func(u *workstreamUI) {
				u.Tabs = updated
				u.Active = active
			})
		}
	}
}

// How far a model is known to run Script.
const (
	scriptUnknown = iota
	scriptYes
	scriptNo
)

// scriptModels is what the Host said of the models that may use Script, and
// when it was asked.
type scriptModels struct {
	list   gateway.ScriptModelList
	have   bool
	at     time.Time
	asking bool
}

// scriptModelsFresh is how long the Host's list of Script models is kept.
const scriptModelsFresh = time.Minute

// loadScriptModels asks the Host which models may use Script, unless it did
// lately; a Host that cannot say leaves every model unknown.
func (a *App) loadScriptModels(force bool) {
	s := &a.workstreams.script
	gw := a.cfg.Gateway
	if gw == nil || s.asking || (!force && !s.at.IsZero() && a.cfg.Now().Sub(s.at) < scriptModelsFresh) {
		return
	}
	s.asking = true
	go func() {
		list, err := gw.ScriptModels(a.ctx)
		a.post(func() {
			s.asking, s.at = false, a.cfg.Now()
			s.list, s.have = list, err == nil
			a.workstreams.bumpScriptVer()
		})
	}()
}

// scriptCapable is whether the Host runs tools of model as Script: the
// Host's list, and this computer's Settings when the window is on it. A
// custom model takes its base model's answer from the Daemon, so it is never
// said to be left out.
func (a *App) scriptCapable(model string) int {
	if !a.following() && slices.Contains(prefs.ScriptModels.Get(a.prefs), model) {
		return scriptYes
	}
	s := a.workstreams.script
	if !s.have {
		return scriptUnknown
	}
	allowed, known := s.list.Allows(model)
	switch {
	case allowed:
		return scriptYes
	case known && !strings.HasPrefix(model, "custom:"):
		return scriptNo
	}
	return scriptUnknown
}

// directMark is whether the row of an agent says it can use only Direct tools
// while this device would give it Script, and why.
func (a *App) directMark(ag gateway.WorkstreamAgent) (bool, string) {
	return directMarkFor(ag.ToolMode, ag.ScriptCapable, defaults.DefaultToolMode(a.prefs) == defaults.DirectOnly, a.following())
}

// directMarkFor is whether a Session in tool mode mode wears the mark and what
// it says. A device that asks for Direct makes it no news, but only this
// computer's default is known here: while following another computer, the
// Session's own mode and the Host's word on its model are all there is.
func directMarkFor(mode string, scriptCapable *bool, deviceDirect, following bool) (bool, string) {
	if mode != string(defaults.DirectOnly) || (!following && deviceDirect) {
		return false, ""
	}
	switch {
	case scriptCapable != nil && !*scriptCapable:
		return true, L("This model is not in the Script models, so it can use only Direct tools. Add it in Settings, Script models.")
	case scriptCapable != nil:
		return true, L("Script is allowed for this model now. It takes effect after its model changes, and for agents started from now on.")
	}
	return true, L("It can use only Direct tools.")
}

// orchestratorDirect is directMark for the orchestrator of the Workstream.
func (a *App) orchestratorDirect(w *gateway.Workstream) (bool, string) {
	if w == nil {
		return false, ""
	}
	return directMarkFor(w.OrchestratorToolMode, w.OrchestratorScriptCapable, defaults.DefaultToolMode(a.prefs) == defaults.DirectOnly, a.following())
}

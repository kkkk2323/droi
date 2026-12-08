package app

import (
	"cmp"
	"slices"

	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
	"github.com/kkkk2323/droi/apps/native/pkg/subagents"
)

// computeKnownSubagents derives the unified list from the Daemon's list plus
// subagents the Store already knows of. The Daemon announces a subagent
// (child_session_available) before its Session is on disk, so the list may
// lack it until the run ends, or carry it without its caller. Every view
// (Task cards, the header's menu and trail, the sidebar) reads this one memo,
// so they cannot tell different stories.
func (a *App) computeKnownSubagents() []sessions.Summary {
	listed := a.listedSig.Get()
	_ = a.storeMetaRevSig.Get()
	if a.ctl == nil {
		return listed
	}
	store := a.ctl.Store()
	type child struct{ parent, toolUse, id string }
	var children []child
	for parent, byTool := range store.SubagentSessionIDsByParent() {
		for toolUse, id := range byTool {
			children = append(children, child{parent, toolUse, id})
		}
	}
	if len(children) == 0 {
		return listed
	}
	slices.SortFunc(children, func(x, y child) int {
		return cmp.Or(cmp.Compare(x.id, y.id), cmp.Compare(x.parent, y.parent), cmp.Compare(x.toolUse, y.toolUse))
	})

	at := make(map[string]int, len(listed))
	for i, s := range listed {
		at[s.SessionID] = i
	}
	owned := false
	var extra []sessions.Summary
	for _, ch := range children {
		if j, ok := at[ch.id]; ok {
			if listed[j].CallingSessionID == "" {
				if !owned {
					listed, owned = slices.Clone(listed), true
				}
				listed[j].CallingSessionID, listed[j].CallingToolUseID = ch.parent, ch.toolUse
			}
			continue
		}
		var title, cwd string
		if h := store.Session(ch.id); h != nil {
			title, cwd = h.Title(), h.Cwd()
		}
		if sum, ok := store.SubagentInvocationSummary(ch.id); ok && title == "" && sum.Description != "" {
			title = subagents.SubagentName(sum.SubagentType) + ": " + sum.Description
		}
		extra = append(extra, sessions.Summary{
			SessionID:        ch.id,
			CallingSessionID: ch.parent,
			CallingToolUseID: ch.toolUse,
			UpdatedAt:        a.subagentSeen(ch.id),
			Title:            title,
			Cwd:              cwd,
		})
	}
	if len(extra) > 0 {
		if !owned {
			listed = slices.Clip(listed)
		}
		listed = append(listed, extra...)
	}
	return listed
}

// subagentSeen is when this window first heard of a subagent the list does
// not have, as its row's time.
func (a *App) subagentSeen(id string) int64 {
	if a.subagentFirstSeen == nil {
		a.subagentFirstSeen = map[string]int64{}
	}
	if t, ok := a.subagentFirstSeen[id]; ok {
		return t
	}
	t := a.cfg.Now().Unix()
	a.subagentFirstSeen[id] = t
	return t
}

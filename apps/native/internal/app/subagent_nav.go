package app

import (
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
	"github.com/kkkk2323/droi/apps/native/pkg/sessionview"
	"github.com/kkkk2323/droi/apps/native/pkg/subagents"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// subagentNav is what the header knows of the Session's place among
// subagents: the Sessions above it (for a subagent), the subagents of the
// same caller, and those it called itself.
type subagentNav struct {
	trail    []subagents.SessionRef
	siblings []sessions.Summary
	called   []sessions.Summary
	runs     map[string]subagents.Run
}

func (a *App) subagentNavOf(listed []sessions.Summary, sel *sessions.Summary, id string) subagentNav {
	var n subagentNav
	_ = a.storeMetaRevSig.Get()
	// A subagent just started is in the Store before the list has it.
	if (sel == nil || sel.CallingSessionID == "") && a.ctl != nil {
		if h := a.ctl.Store().Session(id); h != nil {
			if caller, toolUse := h.CallingSession(); caller != "" {
				sum := sessions.Summary{SessionID: id, Title: h.Title()}
				if sel != nil {
					sum = *sel
				}
				sum.CallingSessionID, sum.CallingToolUseID = caller, toolUse
				sel = &sum
			}
		}
	}
	if sel == nil {
		return n
	}
	if sel.CallingSessionID != "" {
		n.trail = subagents.CallerTrail(listed, id, sel.CallingSessionID)
		n.siblings = subagents.Siblings(listed, sel.CallingSessionID)
	}
	callers := []string{id}
	for _, x := range sessions.ContinuationChain(listed, *sel) {
		callers = append(callers, x.SessionID)
	}
	n.called = subagents.Of(listed, callers)
	if len(n.siblings)+len(n.called) > 0 {
		n.runs = map[string]subagents.Run{}
		for _, list := range [][]sessions.Summary{n.siblings, n.called} {
			for _, x := range list {
				if r, ok := a.subagentRun(x.SessionID); ok {
					n.runs[x.SessionID] = r
				}
			}
		}
	}
	return n
}

// subagentMark is a subagent's state in a menu row: a spinner while it
// runs, a check once done, a dashed circle otherwise.
func (a *App) subagentMark(run func() (subagents.Run, bool)) {
	k, t := a.kit, a.kit.T
	ui.DynamicOn(func() subagents.Status {
		r, ok := run()
		if !ok {
			return ""
		}
		if subagents.IsRunning(r.Status) {
			return subagents.Running
		}
		if r.Status == subagents.Completed {
			return subagents.Completed
		}
		return ""
	}, func(st subagents.Status) {
		switch st {
		case subagents.Running:
			k.Spinner(14, t.Info).Role(ui.RoleImage).Label(L("Running"))
		case subagents.Completed:
			k.Icon("check", 14, t.Success).Role(ui.RoleImage).Label(L("Completed"))
		default:
			k.Icon("circle-dashed", 14, t.MutedForeground)
		}
	})
}

// subagentItem is a SubagentRow inside a menu: its state, title and age,
// and a button that stops it while it runs.
func (a *App) subagentItem(open *ui.Signal[bool], item sessions.Summary, run func() (subagents.Run, bool), checked bool, onPick func()) {
	k, t := a.kit, a.kit.T
	ui.Row().Key(item.SessionID).Style(s.Gap(k.Px(2)), s.Align(s.Center)).Children(func() {
		hi := s.Of(s.Background(t.Accent), s.TextColor(t.AccentForeground))
		b := ui.ButtonBase().Role(ui.RoleMenuItem).Label(item.Title).Checked(checked).OnClick(func() {
			open.Set(false)
			if onPick != nil {
				onPick()
			}
		}).BaseStyle(
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(k.Px(8)),
			s.Padding(k.Px(6), k.Px(8)),
			s.Radius(k.Px(6)),
			s.Grow(1),
			s.MinWidth(0),
			s.Cursor(s.CursorPointer),
			s.TextColor(t.PopoverForeground),
			s.Hover(hi),
			s.Focused(hi),
		)
		b.Children(func() {
			a.subagentMark(run)
			k.Text(trimOr(item.Title, L("Untitled session")), 14, 20).Style(
				s.SingleLine(true),
				s.Grow(1),
				s.MinWidth(0),
			)
			kit.TextOf(k, func() string {
				return relativeTime(time.Unix(item.UpdatedAt, 0), a.now())
			}, 12, 16).Style(
				s.TextColor(t.MutedForeground),
				s.FontFeatures("tnum"),
				s.NoShrink(true),
			)
			if checked {
				k.Icon("check", 14, s.Color{})
			}
		})
		ui.Show(func() bool {
			r, ok := run()
			return ok && subagents.IsRunning(r.Status) && a.ctl != nil
		}, func() {
			sessionview.StopSubagentButton(k).OnClick(func() {
				sessionview.StopSubagent(a.ctx, a.ctl, item.SessionID)
			})
		})
	})
}

func (a *App) subagentPopup(anchor ui.Element, open *ui.Signal[bool], end bool, fn func()) {
	k, t := a.kit, a.kit.T
	sizeR := ui.Current().Size()
	place := ui.Placement{Side: ui.SideBottom, Offset: k.Px(6)}
	if end {
		place.Align = s.End
	}
	ui.PopoverBase(anchor, open, func(p ui.Element) {
		p.Role(ui.RoleMenu).Label(L("Subagents")).Style(
			s.Width(func() s.Length { return s.Px(min(k.Px(320), sizeR.Get().Width-k.Px(16))) }),
			s.MaxHeight(func() s.Length { return s.Px(min(k.Px(384), sizeR.Get().Height-k.Px(60))) }),
			s.Overflow(s.Clip),
			s.Padding(k.Px(4)),
			theme.Surface(t.Popover, t.Border, k.Px(8)),
			s.TextColor(t.PopoverForeground),
			s.Shadow(s.BoxShadow{Y: k.Px(10), Blur: k.Px(15), Spread: -k.Px(3), Color: t.Shadow}),
		)
		ui.Column().Style(s.Width(s.Fill)).Children(fn)
	}, place)
}

// subagentMenu is the header's way into the Session's subagents: how many,
// how many still running.
func (v *sessionView) subagentMenu(nav func() subagentNav) {
	a := v.a
	k, t := a.kit, a.kit.T
	ui.Show(func() bool { return len(nav().called) > 0 }, func() {
		runningCount := func() int {
			n := nav()
			running := 0
			for _, x := range n.called {
				if r, ok := n.runs[x.SessionID]; ok && subagents.IsRunning(r.Status) {
					running++
				}
			}
			return running
		}
		countText := func() string {
			return countL(len(nav().called), l10n.N("%d subagent"), l10n.N("%d subagents"))
		}
		labelText := func() string {
			c := countText()
			if r := runningCount(); r > 0 {
				return L("%s, %d running", c, r)
			}
			return c
		}
		b := ui.ButtonBase().Role(ui.RoleMenuButton).Label(labelText).Expanded(v.subOpenSig).
			OnClick(func() { v.subOpenSig.Set(!v.subOpenSig.Peek()) }).
			BaseStyle(
				s.Direction(s.Horizontal),
				s.Align(s.Center),
				s.Height(k.Px(28)),
				s.Gap(k.Px(6)),
				s.PaddingX(k.Px(8)),
				s.Radius(k.Px(6)),
				s.Cursor(s.CursorPointer),
				s.TextColor(t.MutedForeground),
				s.Hover(s.Background(t.Accent), s.TextColor(t.Foreground)),
			).
			Style(s.When(v.subOpenSig, s.Background(t.Accent), s.TextColor(t.Foreground)))
		b.Children(func() {
			ui.Show(func() bool { return runningCount() > 0 }, func() {
				k.Spinner(14, t.Info)
			}, func() {
				k.Icon("bot", 14, s.Color{})
			})
			kit.TextOf(k, countText, 12, 16).Style(s.SingleLine(true))
			k.Icon("chevron-down", 12, s.Color{})
		})
		a.subagentPopup(b, v.subOpenSig, true, func() {
			ui.For(func() []sessions.Summary { return nav().called }, func(x sessions.Summary) string { return x.SessionID }, func(x sessions.Summary) {
				id := x.SessionID
				a.subagentItem(v.subOpenSig, x, func() (subagents.Run, bool) {
					r, ok := nav().runs[id]
					return r, ok
				}, false, func() {
					a.Go(Route{Name: "session", SessionID: id})
				})
			})
		})
	})
}

// sessionTrail is a subagent's title as a trail: the Sessions above it
// lead back, and the last crumb switches to another subagent of the same
// caller.
func (v *sessionView) sessionTrail(nav func() subagentNav, title func() string) {
	a := v.a
	k, t := a.kit, a.kit.T
	ui.Row().Role(ui.RoleGroup).Label(L("Session hierarchy")).Style(s.MinWidth(0), s.Gap(k.Px(2)), s.Align(s.Center)).Children(func() {
		ui.For(func() []subagents.SessionRef { return nav().trail }, func(r subagents.SessionRef) string { return r.SessionID }, func(crumb subagents.SessionRef) {
			ui.Row().Key(crumb.SessionID).Style(s.MinWidth(0), s.Shrink(1), s.Gap(k.Px(2)), s.Align(s.Center)).Children(func() {
				b := ui.ButtonBase().Role(ui.RoleButton).Label(crumb.Title).OnClick(func() {
					a.Go(Route{Name: "session", SessionID: crumb.SessionID})
				}).BaseStyle(
					s.Direction(s.Horizontal),
					s.Align(s.Center),
					s.MaxWidth(k.Px(192)),
					s.Padding(k.Px(2), k.Px(6)),
					s.Radius(k.Px(6)),
					s.Shrink(1),
					s.MinWidth(0),
					s.Cursor(s.CursorPointer),
					s.TextColor(t.MutedForeground),
					s.Hover(s.Background(t.Accent), s.TextColor(t.Foreground)),
				)
				b.Children(func() {
					k.Text(crumb.Title, 14, 20).Style(s.FontWeight(s.Medium), s.SingleLine(true))
				})
				k.Icon("chevron-right", 14, t.MutedForeground.Alpha(0.6))
			})
		})

		hasOtherSiblings := func() bool {
			return slices.ContainsFunc(nav().siblings, func(x sessions.Summary) bool { return x.SessionID != v.id })
		}
		ui.Show(hasOtherSiblings, func() {
			b := ui.ButtonBase().Role(ui.RoleMenuButton).Label(title).Expanded(v.trailOpenSig).
				OnClick(func() { v.trailOpenSig.Set(!v.trailOpenSig.Peek()) }).
				BaseStyle(
					s.Direction(s.Horizontal),
					s.Align(s.Center),
					s.Gap(k.Px(4)),
					s.Padding(k.Px(2), k.Px(6)),
					s.Radius(k.Px(6)),
					s.MinWidth(0),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(t.Accent)),
				).
				Style(s.When(v.trailOpenSig, s.Background(t.Accent)))
			b.Children(func() {
				kit.TextOf(k, title, 14, 20).Role(ui.RoleHeading).Style(
					s.FontWeight(s.Medium),
					s.TextColor(t.Foreground),
					s.SingleLine(true),
					s.Shrink(1),
				)
				k.Icon("chevron-down", 14, t.MutedForeground)
			})
			a.subagentPopup(b, v.trailOpenSig, false, func() {
				ui.For(func() []sessions.Summary { return nav().siblings }, func(x sessions.Summary) string { return x.SessionID }, func(x sessions.Summary) {
					id := x.SessionID
					a.subagentItem(v.trailOpenSig, x, func() (subagents.Run, bool) {
						r, ok := nav().runs[id]
						return r, ok
					}, id == v.id, func() {
						if id != v.id {
							a.Go(Route{Name: "session", SessionID: id})
						}
					})
				})
			})
		}, func() {
			// With no other subagent of the same caller the menu would be empty.
			kit.TextOf(k, title, 14, 20).Role(ui.RoleHeading).Style(
				s.FontWeight(s.Medium),
				s.TextColor(t.Foreground),
				s.SingleLine(true),
				s.Shrink(1),
				s.Padding(k.Px(2), k.Px(6)),
			)
		})
	})
}

// subagentRun is what the Store knows of one subagent's run.
func (a *App) subagentRun(id string) (subagents.Run, bool) {
	if a.ctl == nil {
		return subagents.Run{}, false
	}
	return sessionview.SubagentRun(a.ctl.Store(), id)
}

package sessionview

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

// The states a Workstream agent can be in, as AgentInfo.State reports them.
const (
	AgentStateWorking  = "working"
	AgentStateWaiting  = "waiting"
	AgentStateIdle     = "idle"
	AgentStateArchived = "archived"
)

// AgentInfo is what the app knows of a Workstream's agent by its Session id:
// its name and what it does or waits for now, "" for an idle one.
type AgentInfo struct {
	Title    string
	Activity string
	// Waiting marks an agent that waits on the user.
	Waiting bool
	// State is working, waiting, idle or archived. An empty State falls
	// back to Waiting, then idle, so callers that only set Waiting keep
	// their old meaning.
	State string
}

// TaskInfo is what the app knows of a Workstream task by its id, for task://
// links in a transcript.
type TaskInfo struct {
	ID     string
	Title  string
	Status string // todo, in_progress, in_review, done or canceled
}

// wsRow is a Workstream tool call's row: one line with its icon, what it did
// and how it went, and optionally a panel, a button to an agent's tab, or a
// click of its own.
type wsRow struct {
	icon string
	// title is the agent's name in bold; line says what happened to it.
	title, line string
	// badge is a small mark after the line, such as a report's kind.
	badge      string
	badgeColor func() s.Color
	state      transcript.CallState
	// agent is the Session of the agent the row opens from its button.
	agent string
	// panel draws what the row opens to; nil when it opens to nothing.
	panel func()
	// click is what the whole row does when it opens to nothing.
	click func()
}

// agentOf is the agent a call is about with its name filled in from the
// app when the call has not told it yet.
func (v *View) agentOf(call *transcript.ToolCall) (id, title string, info AgentInfo) {
	id, title = transcript.AgentOf(call)
	if v.env.Agent != nil && id != "" {
		if got, ok := v.env.Agent(id); ok {
			info = got
			// The app's name for the agent is its own; a title in a result
			// may be cut at a quote.
			if got.Title != "" {
				title = got.Title
			}
		}
	}
	return id, title, info
}

// workstreamRow draws the row of a Workstream tool call.
func (v *View) workstreamRow(call *transcript.ToolCall, tool string) {
	k, t := v.look()
	id, title, info := v.agentOf(call)
	name := title
	if name == "" && id != "" {
		name = id[:min(len(id), 8)]
	}
	r := wsRow{state: transcript.StateOf(call), agent: id}
	r.line = transcript.WorkstreamLine(call, tool, name)
	failure := ""
	if r.state == transcript.CallFailed {
		failure = transcript.ResultText(call.Result)
	}
	prose := func(text string) func() {
		return func() {
			ui.Column().Selectable().Style(
				s.Padding(k.Px(10), k.Px(14), k.Px(12), k.Px(14)), s.Gap(k.Px(8)),
			).Children(func() {
				v.reply(text, mdReply)
				if failure != "" {
					k.Text(failure, 11.5, 17.25).Selectable().Style(
						s.Font(k.Mono), s.TextColor(t.DestructiveForeground),
					)
				}
			})
		}
	}
	plain := func(text string) func() {
		return func() {
			ui.Column().Selectable().Style(s.Padding(k.Px(10))).Children(func() {
				color := t.MutedForeground
				if r.state == transcript.CallFailed {
					color = t.DestructiveForeground
				}
				k.Text(text, 11.5, 17.25).Selectable().Style(s.Font(k.Mono), s.TextColor(color))
			})
		}
	}
	switch tool {
	case transcript.ToolSpawnAgent:
		r.icon, r.title = "bot", title
		if r.title == "" {
			r.title = l10n.L("New agent")
		}
		// The agent's own state says more than "Started" once it runs.
		if r.state == transcript.CallDone && info.Activity != "" {
			r.line = info.Activity
		}
		prompt, _ := call.Input["prompt"].(string)
		if strings.TrimSpace(prompt) != "" || failure != "" {
			r.panel = prose(prompt)
		}
		if r.state != transcript.CallDone {
			r.agent = ""
		}
	case transcript.ToolSendMessage:
		r.icon = "send"
		message, _ := call.Input["message"].(string)
		if strings.TrimSpace(message) != "" || failure != "" {
			r.panel = prose(message)
		}
	case transcript.ToolListAgents:
		r.icon, r.agent = "users", ""
		r.click = v.env.OpenAgents
		if failure != "" {
			r.panel, r.click = plain(failure), nil
		}
	case transcript.ToolInterruptAgent:
		r.icon = "square"
		if failure != "" {
			r.panel = plain(failure)
		}
	case transcript.ToolRenameAgent:
		r.icon = "pencil"
		if r.state != transcript.CallFailed {
			if next, _ := call.Input["title"].(string); strings.TrimSpace(next) != "" {
				r.line = transcript.WorkstreamLine(call, tool, strings.TrimSpace(next))
			}
		}
		if failure != "" {
			r.panel = plain(failure)
		}
	case transcript.ToolArchiveAgent:
		r.icon = "archive"
		if text := transcript.ResultText(call.Result); text != "" {
			r.panel = plain(text)
		}
	case transcript.ToolReport:
		r.icon, r.agent = "send", ""
		kind, _ := call.Input["kind"].(string)
		r.badge, r.badgeColor = v.reportKind(kind)
		message, _ := call.Input["message"].(string)
		if strings.TrimSpace(message) != "" || failure != "" {
			r.panel = prose(message)
		}
	case transcript.ToolCreateTask, transcript.ToolReadTask, transcript.ToolListTasks, transcript.ToolUpdateTask, transcript.ToolDeleteTask:
		r.icon, r.agent = "list-todo", ""
		if taskID, _ := call.Input["task_id"].(string); strings.TrimSpace(taskID) != "" {
			r.title = strings.TrimSpace(taskID)
		} else if taskTitle, _ := call.Input["title"].(string); strings.TrimSpace(taskTitle) != "" {
			r.title = strings.TrimSpace(taskTitle)
		}
		if text := transcript.ResultText(call.Result); text != "" {
			r.panel = plain(text)
		} else if failure != "" {
			r.panel = plain(failure)
		}
	case transcript.ToolWriteSharedFile:
		r.icon, r.agent = "file-text", ""
		if p, _ := call.Input["path"].(string); strings.TrimSpace(p) != "" {
			r.title = strings.TrimSpace(p)
		}
		if content, _ := call.Input["content"].(string); strings.TrimSpace(content) != "" || failure != "" {
			r.panel = prose(content)
		}
	}
	v.wsRow(call.Use.ID, r)
}

// reportKind is the mark of a report's kind: its words and its colour.
func (v *View) reportKind(kind string) (string, func() s.Color) {
	t := v.kit().T
	switch kind {
	case "done":
		return l10n.L("Done"), func() s.Color { return t.Success }
	case "blocked":
		return l10n.L("Blocked"), func() s.Color { return t.AttentionForeground }
	case "update":
		return l10n.L("Update"), func() s.Color { return t.MutedForeground }
	}
	return "", nil
}

// wsRow draws a row of a Workstream tool call.
func (v *View) wsRow(key string, r wsRow) {
	k, t := v.look()
	open := v.flag("ws:"+key, false)
	label := r.line
	if r.title != "" {
		label = r.title + ": " + r.line
	}
	ui.Column().Key(key).Children(func() {
		var p *ui.CollapsibleParts
		content := func(chevron func()) {
			fg, iconColor := t.Foreground, t.MutedForeground
			if r.state == transcript.CallFailed {
				fg, iconColor = t.DestructiveForeground, t.DestructiveForeground
			}
			k.Icon(r.icon, 14, iconColor)
			if r.title != "" {
				k.Text(r.title, 12.5, 18.75).Style(
					s.FontWeight(s.Medium), s.TextColor(fg), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				)
			}
			lineColor := t.MutedForeground
			if r.title == "" {
				lineColor = fg
			}
			lineStyle := s.Of(s.TextColor(lineColor), s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0))
			if r.title == "" {
				lineStyle = s.Of(lineStyle, s.FontWeight(s.Medium))
			}
			k.Text(r.line, 12.5, 18.75).Style(lineStyle)
			if r.badge != "" {
				ui.Row().Style(
					s.Height(k.Px(16)), s.PaddingX(k.Px(5)), s.Align(s.Center), s.NoShrink(true),
					theme.Border(t.Border), s.Radius(k.Px(4)),
				).Children(func() {
					k.Text(r.badge, 10, 14).Style(s.FontWeight(s.Medium), s.TextColor(r.badgeColor()))
				})
			}
			switch r.state {
			case transcript.CallRunning:
				k.Spinner(14, t.MutedForeground).Role(ui.RoleStatus).Label(l10n.L("Running"))
			case transcript.CallFailed:
				k.Icon("circle-x", 14, t.DestructiveForeground).Label(l10n.L("Failed"))
			default:
				k.Icon("check", 14, t.Success).Label(l10n.L("Succeeded"))
			}
			if chevron != nil {
				chevron()
			} else {
				// Room for the chevron the rows that open have, so that the marks
				// stand in one column.
				ui.Box().Style(s.Width(k.Px(14)), s.Height(k.Px(14)), s.NoShrink(true))
			}
		}
		// lead is what opens or acts: the trigger, the button or the plain row.
		lead := func() ui.Element {
			switch {
			case r.panel != nil:
				p = v.rowTrigger(open, label)
				p.Trigger.Children(func() {
					content(func() { v.quietChevron(open, 14) })
				})
				return p.Trigger
			case r.click != nil:
				b := ui.ButtonBase().Label(label).Style(
					s.Direction(s.Horizontal), s.Align(s.Center),
					s.Width(s.Fill), s.Height(k.Px(28)), s.Gap(k.Px(8)),
					s.PaddingX(k.Px(6)), s.MarginLeft(-k.Px(6)),
					s.Radius(k.Px(8)), s.FontSize(k.Px(12.5)), s.Cursor(s.CursorPointer),
					s.Hover(s.Background(t.Muted.Alpha(0.7))),
				).OnClick(r.click)
				b.Children(func() { content(nil) })
				return b
			}
			return ui.Row().Role(ui.RoleStatus).Label(label).Style(
				s.Width(s.Fill), s.Height(k.Px(28)), s.Gap(k.Px(8)), s.Align(s.Center),
			).Children(func() { content(nil) })
		}
		if v.env.OpenSession == nil {
			lead()
		} else {
			// The slot at the right is there on every row, so that the marks
			// of the rows stand in one column.
			ui.Row().Style(s.Gap(k.Px(4)), s.Align(s.Center)).Children(func() {
				lead().Style(s.Shrink(1), s.MinWidth(0))
				if r.agent == "" {
					ui.Box().Style(s.Width(k.Px(28)), s.Height(k.Px(28)), s.NoShrink(true))
					return
				}
				name := r.title
				if name == "" {
					name = r.agent
				}
				agentID := r.agent
				k.IconButton("arrow-up-right", l10n.L("Open %s", name), 28).OnClick(func() {
					v.env.OpenSession(agentID)
				})
			})
		}
		if r.panel != nil {
			p.Panel(func(ui.Element) {
				ui.Column().Style(
					s.Margin(k.Px(2), 0, k.Px(4), 0),
					theme.Surface(t.Card.Alpha(0.6), t.Border, k.Px(10)),
					s.Overflow(s.Clip),
				).Children(r.panel)
			})
		}
	})
}

// liftedCall reports whether one call is eligible for workstream lifting (ok)
// and whether it contributes at least one leaf workstream call (hasLeaf).
func (v *View) liftedCall(call *transcript.ToolCall) (ok bool, hasLeaf bool) {
	if call.Lifecycle {
		run := v.scriptRun(call)
		if st := run.Status; st == "failed" || st == "cancelled" || st == "stalled" {
			return false, false
		}
		// What the program printed or returned is shown by its row.
		if strings.TrimSpace(run.Output) != "" || strings.TrimSpace(run.Value) != "" {
			return false, false
		}
		for _, inner := range call.Nested {
			if _, ws := transcript.WorkstreamTool(inner); !ws {
				return false, false
			}
			hasLeaf = true
		}
		return true, hasLeaf
	}
	_, ws := transcript.WorkstreamTool(call)
	return ws, ws
}

// lifted is whether a cluster holds only calls of the Workstream's tools, made
// directly or by Scripts that ran well and said nothing, which then show as
// rows of their own with no cluster or Script row over them: a Script that
// failed, or was cancelled, or has output, keeps its row.
func (v *View) lifted(b transcript.Block) bool {
	hasLeaf := false
	for _, call := range b.Calls {
		ok, leaf := v.liftedCall(call)
		if !ok {
			return false
		}
		if leaf {
			hasLeaf = true
		}
	}
	return hasLeaf
}

// groupHeader is the line over a run of calls done to several agents: what
// was done to how many. Clicking it folds or unfolds the group's calls.
func (v *View) groupHeader(slot *rowSlot) {
	k, t := v.look()
	init := slot.data.Peek()
	tool, _ := transcript.WorkstreamTool(init.call)
	icon := map[string]string{
		transcript.ToolSpawnAgent: "bot", transcript.ToolSendMessage: "send",
		transcript.ToolInterruptAgent: "square", transcript.ToolRenameAgent: "pencil",
		transcript.ToolArchiveAgent: "archive",
	}[tool]
	open := v.flag("wsgroup:"+init.groupKey, true)
	tr := ui.ButtonBase().Group().Label(func() string { return slot.data.Get().label }).Expanded(open).Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.AlignSelf(s.Start),
		s.Height(k.Px(24)), s.Gap(k.Px(6)), s.PaddingX(k.Px(6)), s.MarginLeft(-k.Px(6)),
		s.Radius(k.Px(8)), s.Cursor(s.CursorPointer),
		s.TextColor(t.MutedForeground),
		s.Hover(s.TextColor(t.Foreground)),
		s.Focused(s.TextColor(t.Foreground)),
	).OnClick(func() {
		open.Set(!open.Peek())
		v.rowsGen++
		v.hold()
		v.syncRows(0, true)
	})
	tr.Children(func() {
		k.Icon(icon, 12, s.Color{})
		kit.TextOf(k, func() string { return slot.data.Get().label }, 12, 16).Style(
			s.FontWeight(s.Medium), s.SingleLine(true),
		)
		k.Icon("chevron-right", 12, s.Color{}).Style(
			s.Rotate(func() float32 {
				if open.Get() {
					return 90
				}
				return 0
			}),
			s.Opacity(func() float32 {
				if open.Get() {
					return 0
				}
				return 1
			}),
			s.GroupHover(s.Opacity(1)),
			s.GroupFocusWithin(s.Opacity(1)),
		)
	})
}

// activitySegmentRow is the trigger of a folded run of thinking and regular
// tool calls in a Workstream orchestrator's transcript.
func (v *View) activitySegmentRow(slot *rowSlot) {
	k, t := v.look()
	open := v.flag(slot.key, false)
	labelFn := func() string {
		r := slot.data.Get()
		if r.segWorking {
			return l10n.L("Working · %d events", r.segEvents)
		}
		return l10n.L("Activity · %d events", r.segEvents)
	}
	failedFn := func() string {
		if n := slot.data.Get().segFailed; n > 0 {
			return l10n.L("%d failed", n)
		}
		return ""
	}
	accLabel := func() string {
		lbl := labelFn()
		if fl := failedFn(); fl != "" {
			return lbl + ", " + fl
		}
		return lbl
	}
	tr := ui.ButtonBase().Label(accLabel).Expanded(open).Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.AlignSelf(s.Start),
		s.Height(k.Px(24)), s.Gap(k.Px(6)), s.PaddingX(k.Px(6)), s.MarginLeft(-k.Px(6)),
		s.Radius(k.Px(8)), s.Cursor(s.CursorPointer),
		s.TextColor(t.MutedForeground),
		s.Hover(s.TextColor(t.Foreground)),
		s.Focused(s.TextColor(t.Foreground)),
	).OnClick(func() {
		open.Set(!open.Peek())
		v.rowsGen++
		v.hold()
		v.syncRows(0, true)
	})
	tr.Children(func() {
		ui.Show(func() bool { return slot.data.Get().segWorking }, func() {
			k.Spinner(12, t.MutedForeground)
		})
		kit.TextOf(k, labelFn, 12, 16).Style(s.FontWeight(s.Medium), s.SingleLine(true))
		ui.Show(func() bool { return slot.data.Get().segFailed > 0 }, func() {
			kit.TextOf(k, failedFn, 11.5, 16).Style(
				s.TextColor(t.DestructiveForeground), s.FontFeatures("tnum"), s.SingleLine(true),
			)
		})
		k.Icon("chevron-right", 12, s.Color{}).Style(
			s.Rotate(func() float32 {
				if open.Get() {
					return 90
				}
				return 0
			}),
		)
	})
}

// agentMessageCard is a message the Host gave the orchestrator for an agent's
// report: a card that opens to the report, with a button to the agent.
func (v *View) agentMessageCard(id string, m transcript.AgentMessage) {
	k, t := v.look()
	open := v.flag("agentmsg:"+id, false)
	_, _, info := v.agentOf(&transcript.ToolCall{Input: map[string]any{"agent_id": m.ID}})
	title := m.Title
	if title == "" {
		title = info.Title
	}
	heading := l10n.L("Received message from %s", title)
	badge, color := v.reportKind(m.Kind)
	v.column().Role(ui.RoleGroup).Label(heading).Style(s.PaddingY(k.Px(12))).Children(func() {
		ui.Column().Style(
			s.Width(s.Fill), theme.Surface(t.Card.Alpha(0.6), t.Border, k.Px(12)), s.Overflow(s.Clip),
		).Children(func() {
			var p *ui.CollapsibleParts
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				p = ui.CollapsibleBase(open)
				p.Trigger.Label(heading).OnChange(func() { v.hold() }).Style(
					s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(k.Px(10)),
					s.Padding(k.Px(8), k.Px(10)), s.Cursor(s.CursorPointer),
					s.Hover(s.Background(t.Muted.Alpha(0.6))),
				).Children(func() {
					ui.Box().Style(
						s.Width(k.Px(28)), s.Height(k.Px(28)), s.Radius(k.Px(8)),
						s.Background(t.Muted), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
					).Children(func() {
						k.Icon("inbox", 14, t.MutedForeground)
					})
					// The fixed words on a line of their own, then the name, which
					// is cut last, with the kind after it.
					ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
						k.Text(l10n.L("Received message from"), 13, 19.5).Style(
							s.FontWeight(s.Medium), s.TextColor(t.Foreground), s.SingleLine(true),
						)
						ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
							k.Text(title, 12, 18).Style(
								s.TextColor(t.MutedForeground), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
							)
							if badge != "" {
								ui.Row().Style(
									s.Height(k.Px(16)), s.PaddingX(k.Px(5)), s.Align(s.Center), s.NoShrink(true),
									theme.Border(t.Border), s.Radius(k.Px(4)),
								).Children(func() {
									k.Text(badge, 10, 14).Style(s.FontWeight(s.Medium), s.TextColor(color()))
								})
							}
						})
					})
					v.chevron(open, 14, t.MutedForeground)
				})
				if v.env.OpenSession != nil {
					k.IconButton("arrow-up-right", l10n.L("Open %s", title), 28).Style(s.MarginRight(k.Px(8))).OnClick(func() {
						v.env.OpenSession(m.ID)
					})
				}
			})
			p.Panel(func(ui.Element) {
				ui.Column().Selectable().Style(
					s.BorderWidth(1, 0, 0, 0), s.BorderColor(t.Border),
					s.Padding(k.Px(10), k.Px(14), k.Px(12), k.Px(14)),
				).Children(func() {
					v.reply(m.Body, mdReply)
				})
			})
		})
	})
}

// orchestratorMessageCard renders an instruction sent by the orchestrator to an agent.
func (v *View) orchestratorMessageCard(id, body string) {
	k, t := v.look()
	open := v.flag("orchmsg:"+id, true)
	heading := l10n.L("From orchestrator")
	v.column().Role(ui.RoleGroup).Label(l10n.L("Orchestrator message")).Style(s.PaddingY(k.Px(12))).Children(func() {
		ui.Column().Style(
			s.Width(s.Fill), theme.Surface(t.Card.Alpha(0.6), t.Border, k.Px(12)), s.Overflow(s.Clip),
		).Children(func() {
			p := ui.CollapsibleBase(open)
			p.Trigger.Label(heading).OnChange(func() { v.hold() }).Style(
				s.Width(s.Fill), s.Gap(k.Px(10)),
				s.Padding(k.Px(8), k.Px(10)), s.Cursor(s.CursorPointer),
				s.Hover(s.Background(t.Muted.Alpha(0.6))),
			).Children(func() {
				ui.Box().Style(
					s.Width(k.Px(28)), s.Height(k.Px(28)), s.Radius(k.Px(8)),
					s.Background(t.Muted), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				).Children(func() {
					k.Icon("bot", 14, t.MutedForeground)
				})
				k.Text(heading, 13, 19.5).Style(
					s.FontWeight(s.Medium), s.TextColor(t.Foreground),
					s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0),
				)
				v.chevron(open, 14, t.MutedForeground)
			})
			p.Panel(func(ui.Element) {
				ui.Column().Selectable().Style(
					s.BorderWidth(1, 0, 0, 0), s.BorderColor(t.Border),
					s.Padding(k.Px(10), k.Px(14), k.Px(12), k.Px(14)),
				).Children(func() {
					v.reply(body, mdReply)
				})
			})
		})
	})
}

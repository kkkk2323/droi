package sessionview

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/models"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

var mdSpec = MarkdownStyle{Size: 14}

// specCard is an ExitSpecMode call in the transcript: the plan Spec mode
// made, under its title and how the user answered it.
func (v *View) specCard(slot *rowSlot) {
	ui.DynamicOn(func() *transcript.ToolCall {
		r := slot.data.Get()
		if r.e == nil || r.block < 0 || r.block >= len(r.e.Blocks) {
			return nil
		}
		return r.e.Blocks[r.block].Call
	}, func(call *transcript.ToolCall) {
		if call == nil {
			return
		}
		v.renderSpecCard(call)
	})
}

func (v *View) renderSpecCard(call *transcript.ToolCall) {
	k, t := v.look()
	spec := transcript.ReadSpec(call)
	title := spec.Title
	if title == "" {
		title = l10n.L("Plan")
	}
	open := v.flag("spec:"+call.Use.ID, true)
	ui.Column().Role(ui.RoleGroup).Label(l10n.L("Spec: %s", title)).Style(
		theme.Surface(t.Card.Alpha(0.6), t.Border, k.Px(12)), s.Overflow(s.Clip),
	).Children(func() {
		p := ui.CollapsibleBase(open)
		p.Trigger.Label(l10n.L("Spec: %s", title)).OnChange(func() { v.hold() }).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Width(s.Fill),
			s.Gap(k.Px(10)), s.Padding(k.Px(8), k.Px(10)), s.Cursor(s.CursorPointer),
			s.Hover(s.Background(t.Muted.Alpha(0.6))),
		).Children(func() {
			ui.Box().Style(
				s.Width(k.Px(28)), s.Height(k.Px(28)), s.Radius(k.Px(8)),
				s.Background(t.Muted), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			).Children(func() {
				k.Icon("list-checks", 14, t.MutedForeground)
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.End)).Children(func() {
					k.Text("Spec", 13, 19.5).Style(s.FontWeight(s.Medium), s.TextColor(t.Foreground), s.NoShrink(true))
					k.Text(title, 13, 19.5).Style(s.TextColor(t.MutedForeground), s.SingleLine(true), s.Shrink(1))
				})
				specState(k, spec)
			})
			v.chevron(open, 14, t.MutedForeground)
		})
		p.Panel(func(ui.Element) {
			ui.Column().Style(
				s.BorderWidth(1, 0, 0, 0), s.BorderColor(t.Border),
				s.Padding(k.Px(10), k.Px(14), k.Px(12), k.Px(14)), s.Gap(k.Px(8)),
			).Children(func() {
				if spec.Plan == "" {
					k.Text(l10n.L("Writing the plan…"), 13, 19.5).Style(s.TextColor(t.MutedForeground))
					return
				}
				ui.Column().Selectable().Children(func() {
					markdown.View(spec.Plan, v.md.Options(k, mdSpec))
				})
				if spec.Comment != "" {
					ui.Row().Style(
						s.Gap(k.Px(6)), s.Align(s.Start), s.Padding(k.Px(6), k.Px(10)),
						s.Radius(k.Px(8)), s.Background(t.Muted.Alpha(0.6)),
					).Children(func() {
						k.Icon("message-square", 12, t.MutedForeground).Style(s.MarginTop(k.Px(3)))
						k.Text(spec.Comment, 12.5, 19).Selectable().Style(s.TextColor(t.Foreground), s.Grow(1), s.MinWidth(0))
					})
				}
			})
		})
	})
}

// handoffCard is the first message of a Session an approved spec started:
// the plan it carries out, folded under its title as the spec's card is,
// with the user's note and the file that holds the planning.
func (v *View) handoffCard(id string, h transcript.SpecHandoff) {
	k, t := v.look()
	title := transcript.PlanTitle(h.Plan)
	open := v.flag("handoff:"+id, false)
	v.column().Role(ui.RoleGroup).Label(l10n.L("You")).Style(s.Align(s.End), s.PaddingY(k.Px(12))).Children(func() {
		ui.Column().Role(ui.RoleGroup).Label(l10n.L("Approved plan")).Style(
			s.Width(s.Fill), s.MaxWidth(s.Percent(85)),
			theme.Surface(t.Card.Alpha(0.6), t.Border, k.Px(12)), s.Overflow(s.Clip),
		).Children(func() {
			p := ui.CollapsibleBase(open)
			p.Trigger.Label(l10n.L("Approved plan")).OnChange(func() { v.hold() }).Style(
				s.Direction(s.Horizontal), s.Align(s.Center), s.Width(s.Fill),
				s.Gap(k.Px(10)), s.Padding(k.Px(8), k.Px(10)), s.Cursor(s.CursorPointer),
				s.Hover(s.Background(t.Muted.Alpha(0.6))),
			).Children(func() {
				ui.Box().Style(
					s.Width(k.Px(28)), s.Height(k.Px(28)), s.Radius(k.Px(8)),
					s.Background(t.Muted), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				).Children(func() {
					k.Icon("list-checks", 14, t.MutedForeground)
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					k.Text(l10n.L("Approved plan"), 13, 19.5).Style(s.FontWeight(s.Medium), s.TextColor(t.Foreground))
					if title != "" {
						k.Text(title, 11.5, 17.25).Style(s.TextColor(t.MutedForeground), s.SingleLine(true))
					}
				})
				v.chevron(open, 14, t.MutedForeground)
			})
			p.Panel(func(ui.Element) {
				ui.Column().Style(
					s.BorderWidth(1, 0, 0, 0), s.BorderColor(t.Border),
					s.Padding(k.Px(10), k.Px(14), k.Px(12), k.Px(14)), s.Gap(k.Px(8)),
				).Children(func() {
					if h.Note != "" {
						ui.Row().Style(
							s.Gap(k.Px(6)), s.Align(s.Start), s.Padding(k.Px(6), k.Px(10)),
							s.Radius(k.Px(8)), s.Background(t.Muted.Alpha(0.6)),
						).Children(func() {
							k.Icon("message-square", 12, t.MutedForeground).Style(s.MarginTop(k.Px(3)))
							k.Text(h.Note, 12.5, 19).Selectable().Style(s.TextColor(t.Foreground), s.Grow(1), s.MinWidth(0))
						})
					}
					ui.Column().Selectable().Children(func() {
						markdown.View(h.Plan, v.md.Options(k, mdSpec))
					})
					k.Text(l10n.L("Planning details are in %s", h.Source), 11.5, 17.25).Selectable().Style(s.TextColor(t.MutedForeground))
				})
			})
		})
	})
}

// specState is the line under a spec's title: waiting, approved (here or
// in a new Session), or sent back to plan further.
func specState(k *kit.Kit, spec transcript.SpecPlan) {
	t := k.T
	icon, color, label := "clock", t.AttentionForeground, l10n.L("Waiting for your review")
	switch spec.State {
	case transcript.SpecApproved:
		icon, color, label = "check", t.Success, l10n.L("Approved")
		if spec.NewSession {
			label = l10n.L("Approved, carried out in a new session")
		}
	case transcript.SpecRejected:
		icon, color, label = "pencil", t.MutedForeground, l10n.L("Sent back to plan further")
	}
	ui.Row().Role(ui.RoleStatus).Label(label).Style(s.Gap(k.Px(4)), s.Align(s.Center)).Children(func() {
		k.Icon(icon, 12, color)
		k.Text(label, 11.5, 17.25).Style(s.TextColor(t.MutedForeground), s.SingleLine(true), s.Shrink(1))
	})
}

// specChoice is what a proceed option of the Daemon's spec review picks:
// the autonomy the work runs at, and whether it runs in a new Session.
type specChoice struct {
	level      string
	newSession bool
}

var specChoices = map[protocol.ToolConfirmationOutcome]specChoice{
	protocol.ToolConfirmationOutcomeProceedOnce:             {"off", false},
	protocol.ToolConfirmationOutcomeProceedAutoRunLow:       {"low", false},
	protocol.ToolConfirmationOutcomeProceedAutoRunMedium:    {"medium", false},
	protocol.ToolConfirmationOutcomeProceedAutoRunHigh:      {"high", false},
	protocol.ToolConfirmationOutcomeProceedNewSession:       {"off", true},
	protocol.ToolConfirmationOutcomeProceedNewSessionLow:    {"low", true},
	protocol.ToolConfirmationOutcomeProceedNewSessionMedium: {"medium", true},
	protocol.ToolConfirmationOutcomeProceedNewSessionHigh:   {"high", true},
}

var specLevels = []string{"off", "low", "medium", "high"}

// specAnswer is what the user picked and typed on a spec review so far.
type specAnswer struct {
	level      *ui.Signal[string]
	newSession *ui.Signal[bool]
	comment    *ui.Signal[string]
}

// isSpecReview tells a permission that asks to approve Spec mode's plan.
func isSpecReview(p controller.Permission) bool {
	return len(p.ToolUses) == 1 && p.ToolUses[0].ConfirmationType == protocol.ToolConfirmationTypeExitSpecMode
}

// specReview stands in for the composer while Spec mode's plan waits for
// approval: the plan is the transcript's card above, and this asks how to
// go on.
func (v *View) specReview(p controller.Permission) {
	k, t := v.look()
	if v.specs == nil {
		v.specs = map[string]*specAnswer{}
	}
	offered := map[specChoice]protocol.ToolConfirmationOutcome{}
	var extra []protocol.ToolConfirmationListItem
	cancel := protocol.ToolConfirmationOutcome("")
	for _, o := range p.Options {
		if o.Value == protocol.ToolConfirmationOutcomeCancel {
			cancel = o.Value
			continue
		}
		if ch, ok := specChoices[o.Value]; ok {
			offered[ch] = o.Value
			continue
		}
		extra = append(extra, o)
	}
	st := v.specs[p.RequestID]
	if st == nil {
		initLevel := ""
		if sess := v.env.Controller.Store().Session(v.id); sess != nil {
			initLevel = string(sess.Settings().AutonomyLevel)
		}
		if _, ok := offered[specChoice{initLevel, false}]; !ok {
			initLevel = "off"
		}
		st = &specAnswer{
			level:      ui.NewSignal(initLevel),
			newSession: ui.NewSignal(false),
			comment:    ui.NewSignal(""),
		}
		v.specs[p.RequestID] = st
	}
	canNew := ui.NewMemo(func() bool {
		_, ok := offered[specChoice{st.level.Get(), true}]
		return ok
	})
	busy := func() bool { return v.isAnswering(p.RequestID) }
	answer := func(a controller.PermissionAnswer, after func()) {
		if !v.beginAnswer(p.RequestID) {
			return
		}
		id := p.RequestID
		go func() {
			err := v.env.Controller.RespondToPermission(v.env.Ctx, id, a)
			v.endAnswer(id, err)
			if err == nil && after != nil {
				v.postUI(after)
			}
		}()
	}
	title := ""
	if d, err := p.ToolUses[0].Details.Value(); err == nil {
		if es, ok := d.(*protocol.ExitSpecModeConfirmationDetails); ok {
			title = es.Title
		}
	}
	v.promptCard(p.RequestID, l10n.L("Review the spec"), func() {
		ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
			k.Icon("list-checks", 12, t.MutedForeground)
			k.Text("Spec", 11, 16.5).Style(s.FontWeight(s.Semibold), s.TextColor(t.MutedForeground), s.NoShrink(true))
			if title != "" {
				k.Text(title, 11, 16.5).Style(s.TextColor(t.MutedForeground), s.SingleLine(true), s.Shrink(1))
			}
		})
		k.Text(l10n.L("Approve the plan above to start the work, or keep planning."), 13, 18).Style(
			s.FontWeight(s.Medium), s.MarginTop(k.Px(6)),
		)
		ui.Box().Style(s.MarginTop(k.Px(8)), theme.Surface(t.Background, t.Input, k.Px(8))).Children(func() {
			k.TextArea(st.comment, l10n.L("Comment for Droid"), l10n.L("Add a note for Droid (optional)"),
				kit.AreaStyle{Pad: [4]float32{6, 10, 6, 10}, Size: 12.5, Line: 19, MinLines: 1, MaxLines: 5, Color: t.Foreground})
		})
		for _, o := range extra {
			opt := o
			v.optionRow(string(opt.Value), opt.Label, "", nil, ui.RoleButton, func() {
				answer(controller.PermissionAnswer{SelectedOption: opt.Value, Comment: strings.TrimSpace(st.comment.Peek())}, nil)
			}, func() {
				k.Icon("check", 12, t.Primary)
			}).Disabled(busy).Style(s.MarginTop(k.Px(4)))
		}
		ui.Row().Style(s.Wrap(true), s.Gap(k.Px(8)), s.Align(s.Center), s.MarginTop(k.Px(8))).Children(func() {
			optsFn := func() []kit.Option {
				ns := st.newSession.Get()
				var opts []kit.Option
				for _, l := range specLevels {
					if _, ok := offered[specChoice{l, ns}]; ok {
						opts = append(opts, kit.Option{Value: l, Label: l10n.T(models.AutonomyLabels[l])})
					}
				}
				return opts
			}
			ui.Show(func() bool { return len(optsFn()) > 0 }, func() {
				k.QuietSelectWith(l10n.L("Autonomy after approval"), "shield-check", st.level.Get, optsFn, func(next string) {
					st.level.Set(next)
					if _, ok := offered[specChoice{next, true}]; !ok {
						st.newSession.Set(false)
					}
				})
			})
			ui.Show(canNew, func() {
				ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
					k.Toggle(l10n.L("Start in a new session"), st.newSession)
					k.Text(l10n.L("New session"), 12, 16).Unselectable().Style(s.TextColor(t.MutedForeground))
				})
			})
			ui.Spacer()
			small := func(variant kit.Variant, label func() string) ui.Element {
				b := k.Button(variant, 28, false, "").Label(label).Style(s.PaddingX(k.Px(10)), s.FontSize(k.Px(12)))
				color := t.Foreground
				if variant == kit.Primary {
					color = t.PrimaryForeground
				}
				b.Children(func() { kit.TextOf(k, label, 12, 16).Style(s.FontWeight(s.Medium), s.TextColor(color)) })
				return b
			}
			if cancel != "" {
				small(kit.Outline, func() string { return l10n.L("Keep planning") }).Disabled(busy).OnClick(func() {
					note := strings.TrimSpace(st.comment.Peek())
					// The Daemon does not hand a declined plan's comment to the
					// model; it goes as the next message instead.
					answer(controller.PermissionAnswer{SelectedOption: cancel}, func() {
						if note != "" {
							v.Send(note, nil, "")
						}
					})
				})
			}
			proceedLabel := func() string {
				if st.newSession.Get() {
					return l10n.L("Proceed in a new session")
				}
				return l10n.L("Proceed")
			}
			canProceed := ui.NewMemo(func() bool {
				_, ok := offered[specChoice{st.level.Get(), st.newSession.Get()}]
				return ok
			})
			small(kit.Primary, proceedLabel).Disabled(func() bool { return !canProceed.Get() || busy() }).AutoFocus().OnClick(func() {
				ns := st.newSession.Peek()
				if choice, ok := offered[specChoice{st.level.Peek(), ns}]; ok {
					answer(controller.PermissionAnswer{
						SelectedOption:             choice,
						Comment:                    strings.TrimSpace(st.comment.Peek()),
						ClientStartsHandoffSession: ns,
					}, nil)
				}
			})
		})
	})
}

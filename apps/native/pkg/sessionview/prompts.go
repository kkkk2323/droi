package sessionview

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

// askState is what the user picked and typed on an AskUser card so far.
type askState struct {
	step   int
	chosen map[int][]string
	custom map[int]*string
	// folded hides the answers, so that the transcript above can be read.
	folded bool
}

// customAnswer is the answer typed for question idx. Its text input is
// bound to it: MyGo writes an edit after the build, so it outlives it.
func (st *askState) customAnswer(idx int) *string {
	p := st.custom[idx]
	if p == nil {
		p = new(string)
		st.custom[idx] = p
	}
	return p
}

// WaitsOnUser reports that the agent waits for one of the Prompts to be
// answered: a permission, or a question set other than a queued one, past
// which the agent keeps working. Those stand in for the composer; queued
// sets alone sit above it.
func WaitsOnUser(perms []controller.Permission, asks []controller.AskUser) bool {
	return len(perms) > 0 || slices.ContainsFunc(asks, func(a controller.AskUser) bool { return !a.Queued })
}

// Prompts are the Session's open Prompts, perms and asks as the Controller
// has them pending, drawn in the composer's place, or above it when all are
// queued question sets: a card each, which answers the Daemon.
func (v *View) Prompts(c *ui.Context, perms []controller.Permission, asks []controller.AskUser) {
	if len(v.specs) > 0 {
		keep := make(map[string]bool, len(perms))
		for _, p := range perms {
			keep[p.RequestID] = true
		}
		for id := range v.specs {
			if !keep[id] {
				delete(v.specs, id)
			}
		}
	}
	if len(v.asks) > 0 {
		keep := make(map[string]bool, len(asks))
		for _, q := range asks {
			keep[q.RequestID] = true
		}
		for id := range v.asks {
			if !keep[id] {
				delete(v.asks, id)
			}
		}
	}
	if len(perms) == 0 && len(asks) == 0 {
		v.promptErr = ""
	}
	k, t := v.look()
	container := ui.Column(c).Gap(k.Px(8)).Shrink(0)
	if maxH := promptsMaxHeight(c, k); maxH > 0 {
		container = ui.Scroll(c).MaxHeight(maxH).Gap(k.Px(8)).Shrink(0)
	}
	container.Children(func() {
		if v.promptErr != "" {
			k.Text(c, v.promptErr, 12, 16).Role(ui.RoleStatus).TextColor(t.DestructiveForeground)
		}
		for _, p := range perms {
			if isSpecReview(p) {
				v.specReview(c, p)
				continue
			}
			v.permissionCard(c, p)
		}
		escUsed := false
		for _, q := range asks {
			v.askUserCard(c, q, !escUsed && !q.Queued)
			if !q.Queued {
				escUsed = true
			}
		}
	})
}

func (v *View) beginAnswer(requestID string) bool {
	if v.answering == nil {
		v.answering = map[string]bool{}
	}
	if v.answering[requestID] {
		return false
	}
	v.answering[requestID] = true
	v.promptErr = ""
	return true
}

func (v *View) endAnswer(requestID string, err error) {
	v.env.Update(func() {
		delete(v.answering, requestID)
		if err != nil {
			msg := err.Error()
			lower := strings.ToLower(msg)
			if !strings.Contains(lower, "no pending") && !strings.Contains(lower, "not found") {
				v.promptErr = msg
			}
		}
	})
}

// promptDetailMaxHeight caps a prompt card's scrollable body so its action
// buttons stay inside the window, even when the window is short or text is
// zoomed.
func promptDetailMaxHeight(c *ui.Context, k *kit.Kit) float32 {
	cap := k.Px(240)
	if _, h := c.Size(); h > 0 {
		if avail := h - k.Px(260); avail < cap {
			cap = max(k.Px(96), avail)
		}
	}
	return cap
}

// promptsMaxHeight bounds the Prompts stack as a safety net when multiple
// cards stack or the window is very short.
func promptsMaxHeight(c *ui.Context, k *kit.Kit) float32 {
	if _, h := c.Size(); h > 0 {
		return max(k.Px(160), h-k.Px(140))
	}
	return 0
}

// promptCard is the frame both cards share: rounded-xl, a hairline, and the
// card colour of the composer they stand in for.
func (v *View) promptCard(c *ui.Context, key, label string, fn func()) {
	k, t := v.look()
	ui.Column(c.Key(key)).Role(ui.RoleGroup).Label(label).Radius(k.Px(12)).Border(1, t.Border).Background(t.Card).
		Padding(k.Px(10), k.Px(12), k.Px(8), k.Px(12)).Children(fn)
}

// smallButton is a prompt card's button: 28 high, its label at 11.
func (v *View) smallButton(c *ui.Context, variant kit.Variant, label string) ui.Element {
	k, t := v.look()
	b := k.Button(c, variant, 28, false, label).PaddingX(k.Px(8)).FontSize(k.Px(11))
	color := t.Foreground
	if variant == kit.Primary {
		color = t.PrimaryForeground
	}
	b.Children(func() { k.Text(c, label, 11, 16).FontWeight(500).TextColor(color) })
	return b
}

// optionRow is an answer as a full-width row; a click picks it. It is
// framed like a field, so that it reads as a control on the card (whose
// white matches the page's), with a radio or a check box in front when it
// is one.
func (v *View) optionRow(c *ui.Context, key, label, detail string, checked bool, role ui.Role, trailing func()) ui.Element {
	k, t := v.look()
	b := ui.ButtonBase(c.Key(key)).Role(role).Label(label).MinHeight(k.Px(36)).FillWidth().Gap(k.Px(8)).Padding(k.Px(6), k.Px(10)).
		Radius(k.Px(8)).Border(1, t.Input).Background(t.Background).Justify(ui.Start).Cursor(ui.CursorPointer)
	if detail != "" {
		b.Description(detail)
	}
	choice := role == ui.RoleRadio || role == ui.RoleCheckBox
	if choice {
		b.Checked(checked)
	}
	switch {
	case checked:
		b.Border(1, t.Tint).Background(t.Tint.Alpha(0.08))
	case b.Focused():
		b.Border(1, t.Tint.Alpha(0.6))
	case b.Hovered():
		b.Background(t.Muted)
	}
	b.Children(func() {
		if choice {
			v.choiceMark(c, role == ui.RoleCheckBox, checked)
		}
		if detail == "" {
			k.Text(c, label, k.Dense(12, 13), k.Dense(16, 18)).FontWeight(500).Grow(1).MinWidth(0)
		} else {
			ui.Column(c).Grow(1).MinWidth(0).Gap(k.Px(1)).Children(func() {
				k.Text(c, label, k.Dense(12, 13), k.Dense(16, 18)).FontWeight(500)
				k.Text(c, detail, k.Dense(11, 12), k.Dense(15, 17)).TextColor(t.MutedForeground)
			})
		}
		trailing()
	})
	return b
}

// choiceMark is the radio, or the check box, in front of an option: an
// empty ring until it is picked, then filled with the tint.
func (v *View) choiceMark(c *ui.Context, box, checked bool) {
	k, t := v.look()
	radius := k.Px(7)
	if box {
		radius = k.Px(4)
	}
	m := ui.Box(c).Size(k.Px(14), k.Px(14)).Shrink(0).Center().Radius(radius).Border(1, t.Ring)
	if !checked {
		return
	}
	white := t.OnFill
	m.Border(1, t.Tint).Background(t.Tint).Children(func() {
		if box {
			k.Icon(c, "check", 10, white)
		} else {
			ui.Box(c).Size(k.Px(6), k.Px(6)).Radius(k.Px(3)).Background(white)
		}
	})
}

func (v *View) permissionCard(c *ui.Context, p controller.Permission) {
	k, t := v.look()
	names := make([]string, len(p.ToolUses))
	for i, u := range p.ToolUses {
		names[i] = u.ToolUse.Name
	}
	title := strings.Join(names, ", ")
	folded := v.flag("perm-folded:"+p.RequestID, false)
	v.promptCard(c, p.RequestID, l10n.L("Permission request: %s", title), func() {
		fold := l10n.L("Hide options")
		if *folded {
			fold = l10n.L("Show options")
		}
		header := ui.ButtonBase(c).Label(fold).Expanded(!*folded).FillWidth().Gap(k.Px(8)).Justify(ui.Start).Cursor(ui.CursorPointer)
		chevron := t.MutedForeground
		if header.Hovered() {
			chevron = t.Foreground
		}
		header.Children(func() {
			ui.Row(c).Gap(k.Px(6)).Children(func() {
				k.Icon(c, "shield-alert", 12, t.Attention)
				k.Text(c, l10n.L("Permission"), 11, 16.5).FontWeight(600).TextColor(t.Attention)
			})
			ui.Spacer(c)
			rot := float32(0)
			if *folded {
				rot = 180
			}
			k.Icon(c, "chevron-down", 12, chevron).Rotate(rot)
		})
		if header.Clicked() {
			*folded = !*folded
		}
		heading := k.Text(c, l10n.L("Droid wants to run %s", title), 13, 18).FontWeight(500).Margin(k.Px(6), 0, 0, 0)
		if *folded {
			heading.SingleLine()
			return
		}
		if len(p.ToolUses) > 0 {
			// A long command, a Script with multi-line or many calls, open source,
			// or several tool uses together would push the options below the window.
			ui.Scroll(c).MaxHeight(promptDetailMaxHeight(c, k)).Margin(k.Px(8), 0, 0, 0).Radius(k.Px(8)).Clip().Children(func() {
				ui.Column(c).Gap(k.Px(4)).Children(func() {
					for _, u := range p.ToolUses {
						details := u.Details.Raw
						if sp := transcript.ParseScriptPermission(details); sp != nil {
							v.scriptPermission(c, u, sp)
							continue
						}
						input, _ := json.Marshal(u.ToolUse.Input)
						ui.Box(c).Radius(k.Px(8)).Background(t.Muted).Clip().Children(func() {
							k.Text(c, transcript.PermissionDetail(details, input), 12, 20).Font(k.Mono).Selectable().Padding(k.Px(6), k.Px(10))
						})
					}
				})
			})
		}
		var cancels, allows []protocol.ToolConfirmationListItem
		for _, opt := range p.Options {
			if opt.Value == "cancel" {
				cancels = append(cancels, opt)
			} else {
				allows = append(allows, opt)
			}
		}
		busy := v.answering[p.RequestID]
		answer := func(b ui.Element, opt protocol.ToolConfirmationListItem) {
			if b.Disabled(busy).Clicked() && v.beginAnswer(p.RequestID) {
				id, value := p.RequestID, opt.Value
				go func() {
					err := v.env.Controller.RespondToPermission(v.env.Ctx, id, controller.PermissionAnswer{SelectedOption: value})
					v.endAnswer(id, err)
				}()
			}
		}
		// Cancel sits alone on the left; the Daemon's first option, the plain
		// allow, is the primary button at the far right.
		ui.Row(c).Gap(k.Px(8)).AlignItems(ui.Start).Margin(k.Px(10), 0, 0, 0).Children(func() {
			for _, opt := range cancels {
				answer(v.smallButton(c, kit.Ghost, opt.Label).Shrink(0), opt)
			}
			ui.Row(c).Wrap().Justify(ui.End).Gap(k.Px(6)).Grow(1).MinWidth(0).Children(func() {
				for i := len(allows) - 1; i >= 1; i-- {
					answer(v.smallButton(c, kit.Outline, allows[i].Label), allows[i])
				}
				if len(allows) > 0 {
					b := v.smallButton(c, kit.Primary, allows[0].Label).AutoFocus()
					answer(b, allows[0])
				}
			})
		})
	})
}

var impactTone = map[string]func(t *kit.Kit) ui.Color{
	"low":    func(k *kit.Kit) ui.Color { return k.T.MutedForeground },
	"medium": func(k *kit.Kit) ui.Color { return k.T.AttentionForeground },
	"high":   func(k *kit.Kit) ui.Color { return k.T.DestructiveForeground },
}

// scriptPermission is a Script's request: the calls in its source by
// line, and the program a click away.
func (v *View) scriptPermission(c *ui.Context, u protocol.ToolConfirmationInfo, sp *transcript.ScriptPermission) {
	k, t := v.look()
	var input struct{ Script string }
	if raw, ok := u.ToolUse.Input["script"]; ok {
		_ = json.Unmarshal(raw, &input.Script)
	}
	open := v.flag("perm-source:"+u.ToolUse.ID, len(sp.Calls) == 0)
	marked := map[int]bool{}
	for _, call := range sp.Calls {
		marked[call.Line] = true
	}
	ui.Column(c).Radius(k.Px(8)).Background(t.Muted).Clip().Children(func() {
		if len(sp.Calls) > 0 {
			ui.Column(c).Role(ui.RoleList).Label(l10n.L("Calls in the Script")).PaddingY(k.Px(4)).Children(func() {
				for _, call := range sp.Calls {
					ui.Row(c).AlignItems(ui.Start).Gap(k.Px(8)).Padding(k.Px(2), k.Px(10)).Children(func() {
						k.Text(c, "L"+strconv.Itoa(call.Line), 11, 20).Font(k.Mono).TextColor(t.MutedForeground.Alpha(0.7)).Width(k.Px(32)).FontFeatures("tnum").Shrink(0)
						k.Text(c, call.Tool, 12, 20).FontWeight(500).Shrink(0)
						k.Text(c, call.Detail, 12, 20).Font(k.Mono).Selectable().Grow(1).MinWidth(0)
						if call.Impact != "" {
							color := t.MutedForeground
							if f := impactTone[call.Impact]; f != nil {
								color = f(k)
							}
							k.Text(c, call.Impact, 11, 16.5).TextColor(color).Shrink(0)
						}
					})
				}
			})
		}
		if input.Script == "" {
			return
		}
		label := l10n.L("Show source")
		if *open {
			label = l10n.L("Hide source")
		}
		b := ui.ButtonBase(c).Label(label).Expanded(*open).FillWidth().Height(k.Px(24)).Gap(k.Px(4)).PaddingX(k.Px(10)).Justify(ui.Start).
			BorderWidth(1, 0, 0, 0).BorderColor(t.Border).Cursor(ui.CursorPointer)
		color := t.MutedForeground
		if b.Hovered() {
			color = t.Foreground
		}
		b.Children(func() {
			rot := float32(0)
			if *open {
				rot = 90
			}
			k.Icon(c, "chevron-right", 12, color).Rotate(rot)
			k.Text(c, label, 11, 16.5).TextColor(color)
		})
		if b.Clicked() {
			*open = !*open
		}
		if *open {
			sourceView(c, k, input.Script, marked, 0)
		}
	})
}

func (v *View) askUserCard(c *ui.Context, q controller.AskUser, allowEsc bool) {
	k, t := v.look()
	if v.asks == nil {
		v.asks = map[string]*askState{}
	}
	st := v.asks[q.RequestID]
	if st == nil {
		st = &askState{chosen: map[int][]string{}, custom: map[int]*string{}}
		v.asks[q.RequestID] = st
	}
	if st.step >= len(q.Questions) {
		return
	}
	question := q.Questions[st.step]
	idx := int(question.Index)
	multi := question.MultiSelect != nil && *question.MultiSelect
	selected := st.chosen[idx]
	typed := *st.customAnswer(idx)
	canContinue := len(selected) > 0 || strings.TrimSpace(typed) != ""
	last := st.step+1 == len(q.Questions)
	busy := v.answering[q.RequestID]
	cancel := func() {
		if !v.beginAnswer(q.RequestID) {
			return
		}
		id := q.RequestID
		yes := true
		go func() {
			err := v.env.Controller.RespondToAskUser(v.env.Ctx, id, protocol.AskUserResult{Cancelled: &yes, Answers: []protocol.AskUserCollectedAnswer{}})
			v.endAnswer(id, err)
		}()
	}
	advance := func() {
		if !canContinue || busy {
			return
		}
		if !last {
			st.step++
			return
		}
		if !v.beginAnswer(q.RequestID) {
			return
		}
		answers := make([]protocol.AskUserCollectedAnswer, len(q.Questions))
		for i, qq := range q.Questions {
			ans := strings.TrimSpace(*st.customAnswer(int(qq.Index)))
			if ans == "" {
				ans = strings.Join(st.chosen[int(qq.Index)], ", ")
			}
			answers[i] = protocol.AskUserCollectedAnswer{Index: qq.Index, Question: qq.Question, Answer: ans}
		}
		id := q.RequestID
		go func() {
			err := v.env.Controller.RespondToAskUser(v.env.Ctx, id, protocol.AskUserResult{Answers: answers})
			v.endAnswer(id, err)
		}()
	}
	label, dismiss := l10n.L("Droid has a question"), l10n.L("Cancel")
	if q.Queued {
		label, dismiss = l10n.L("Droid has a queued question"), l10n.L("Dismiss")
	}
	v.promptCard(c, q.RequestID, label, func() {
		// Escape stops the turn past a queued set, as without it.
		if allowEsc && !q.Queued && c.Shortcut(0, ui.KeyEscape) {
			cancel()
		}
		fold := l10n.L("Hide options")
		if st.folded {
			fold = l10n.L("Show options")
		}
		header := ui.ButtonBase(c).Label(fold).Expanded(!st.folded).FillWidth().Gap(k.Px(8)).Justify(ui.Start).Cursor(ui.CursorPointer)
		chevron := t.MutedForeground
		if header.Hovered() {
			chevron = t.Foreground
		}
		header.Children(func() {
			ui.Row(c).Gap(k.Px(6)).Children(func() {
				k.Icon(c, "message-circle-question-mark", 12, t.MutedForeground)
				k.Text(c, question.Topic, 11, 16.5).FontWeight(600).TextColor(t.MutedForeground)
			})
			if q.Queued {
				ui.Row(c).Height(k.Px(18)).PaddingX(k.Px(6)).Radius(k.Px(5)).Background(t.Muted).Tooltip(l10n.L("Droid keeps working and reads your answer later")).Children(func() {
					k.Text(c, l10n.L("Not blocking"), 10, 15).FontWeight(500).TextColor(t.MutedForeground)
				})
			}
			if len(q.Questions) > 1 {
				ui.Row(c).Height(k.Px(18)).PaddingX(k.Px(6)).Radius(k.Px(5)).Background(t.Muted).Children(func() {
					k.Text(c, strconv.Itoa(st.step+1)+" / "+strconv.Itoa(len(q.Questions)), 10, 15).FontWeight(500).FontFeatures("tnum").TextColor(t.MutedForeground)
				})
			}
			ui.Spacer(c)
			rot := float32(0)
			if st.folded {
				rot = 180
			}
			k.Icon(c, "chevron-down", 12, chevron).Rotate(rot)
		})
		if header.Clicked() {
			st.folded = !st.folded
		}
		if ctx := strings.TrimSpace(q.Context); ctx != "" && !st.folded {
			k.Text(c, ctx, 12, 18).TextColor(t.MutedForeground).Margin(k.Px(6), 0, 0, 0).Selectable()
		}
		text := k.Text(c, question.Question, 13, 18).FontWeight(500).Margin(k.Px(6), 0, 0, 0).Selectable()
		if st.folded {
			text.SingleLine()
			return
		}
		if ctx := strings.TrimSpace(question.Context); ctx != "" {
			k.Text(c, ctx, 12, 18).TextColor(t.MutedForeground).Margin(k.Px(2), 0, 0, 0).Selectable()
		}
		if len(question.Options) > 0 {
			role, group := ui.RoleRadio, ui.RoleRadioGroup
			if multi {
				role, group = ui.RoleCheckBox, ui.RoleGroup
			}
			ui.Scroll(c).MaxHeight(promptDetailMaxHeight(c, k)).Margin(k.Px(10), 0, 0, 0).Children(func() {
				ui.Column(c).Role(group).Label(question.Question).Gap(k.Px(4)).Children(func() {
					for i, opt := range question.Options {
						checked := slices.Contains(selected, opt)
						detail := ""
						if i < len(question.OptionDescriptions) {
							detail = question.OptionDescriptions[i]
						}
						row := v.optionRow(c, opt, opt, detail, checked, role, func() {})
						if row.Clicked() {
							*st.customAnswer(idx) = ""
							switch {
							case !multi:
								st.chosen[idx] = []string{opt}
							case checked:
								next := []string{}
								for _, s := range selected {
									if s != opt {
										next = append(next, s)
									}
								}
								st.chosen[idx] = next
							default:
								st.chosen[idx] = append(append([]string{}, selected...), opt)
							}
						}
					}
				})
			})
		}
		filled := strings.TrimSpace(typed) != ""
		field := ui.Row(c).Height(k.Px(34)).Gap(k.Px(8)).PaddingX(k.Px(10)).Margin(k.Px(4), 0, 0, 0).Radius(k.Px(8)).
			Border(1, t.Input).Background(t.Background)
		if filled {
			field.Border(1, t.Tint).Background(t.Tint.Alpha(0.06))
		}
		field.Children(func() {
			pen := t.MutedForeground
			if filled {
				pen = t.Tint
			}
			k.Icon(c, "pencil", 12, pen)
			value := st.customAnswer(idx)
			in := ui.TextInputBase(c, value).Label(l10n.L("Other answer for: %s", question.Question)).Placeholder(l10n.L("Or type your own answer")).
				Grow(1).MinWidth(0).FontSize(k.Px(k.Dense(12, 13))).TextColor(t.Foreground)
			if in.Focused() {
				field.Border(1, t.Tint.Alpha(0.6))
			}
			if in.Changed() {
				if strings.TrimSpace(*value) != "" {
					st.chosen[idx] = nil
				}
			}
			if in.Submitted() {
				advance()
			}
		})
		ui.Row(c).Gap(k.Px(8)).Margin(k.Px(8), 0, 0, 0).Children(func() {
			if st.step > 0 && v.smallButton(c, kit.Ghost, l10n.L("Back")).Disabled(busy).Clicked() {
				st.step--
			}
			ui.Spacer(c)
			if v.smallButton(c, kit.Ghost, dismiss).Disabled(busy).Clicked() {
				cancel()
			}
			next := l10n.L("Next")
			if last {
				next = l10n.L("Answer")
			}
			go_ := v.smallButton(c, kit.Primary, next).Disabled(!canContinue || busy)
			if go_.Clicked() {
				advance()
			}
		})
	})
}

package sessionview

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

// askState is what the user picked and typed on an AskUser card so far.
type askState struct {
	step   *ui.Signal[int]
	chosen *ui.Signal[map[int][]string]
	custom map[int]*ui.Signal[string]
	// folded hides the answers, so that the transcript above can be read.
	folded *ui.Signal[bool]
}

// customAnswer is the signal holding the answer typed for question idx.
func (st *askState) customAnswer(idx int) *ui.Signal[string] {
	sig := st.custom[idx]
	if sig == nil {
		sig = ui.NewSignal("")
		st.custom[idx] = sig
	}
	return sig
}

// WaitsOnUser reports that the agent waits for one of the Prompts to be
// answered: a permission, or a question set other than a queued one, past
// which the agent keeps working. Those stand in for the composer; queued
// sets alone sit above it.
func WaitsOnUser(perms []controller.Permission, asks []controller.AskUser) bool {
	return len(perms) > 0 || slices.ContainsFunc(asks, func(a controller.AskUser) bool { return !a.Queued })
}

// promptDetailMaxHeight caps a prompt card's scrollable body so its action
// buttons stay inside the window, even when the window is short or text is
// zoomed.
func promptDetailMaxHeight(k *kit.Kit, sizeR ui.Reader[ui.Size]) func() s.Length {
	return func() s.Length {
		cap := k.Px(240)
		if h := sizeR.Get().Height; h > 0 {
			if avail := h - k.Px(260); avail < cap {
				cap = max(k.Px(96), avail)
			}
		}
		return s.Px(cap)
	}
}

// promptsMaxHeight bounds the Prompts stack as a safety net when multiple
// cards stack or the window is very short.
func promptsMaxHeight(k *kit.Kit, sizeR ui.Reader[ui.Size]) func() s.Length {
	return func() s.Length {
		if h := sizeR.Get().Height; h > 0 {
			return s.Px(max(k.Px(160), h-k.Px(140)))
		}
		return s.Auto
	}
}

// Prompts mounts the Session's open Prompts (perms and asks as reactive
// getters; either may be nil), drawn in the composer's place, or above it
// when all are queued question sets: a card each, which answers the Daemon.
func (v *View) Prompts(perms func() []controller.Permission, asks func() []controller.AskUser) {
	k, t := v.look()
	sizeR := ui.Current().Size()
	ui.ScrollView().Style(s.MaxHeight(promptsMaxHeight(k, sizeR)), s.NoShrink(true)).Children(func() {
		ui.Column().Style(s.Gap(k.Px(8))).Children(func() {
			ui.Show(func() bool { return v.promptErrSig.Get() != "" }, func() {
				kit.TextOf(k, v.promptErrSig, 12, 16).Role(ui.RoleStatus).Style(s.TextColor(t.DestructiveForeground))
			})
			if perms != nil {
				firstPermID := ui.NewMemo(func() string {
					if list := perms(); len(list) > 0 {
						return list[0].RequestID
					}
					return ""
				})
				ui.For(perms, func(p controller.Permission) string { return p.RequestID }, func(p controller.Permission) {
					if isSpecReview(p) {
						v.specReview(p)
						return
					}
					v.permissionCard(p, p.RequestID == firstPermID.Peek())
				})
			}
			if asks != nil {
				firstEscID := ui.NewMemo(func() string {
					for _, q := range asks() {
						if !q.Queued {
							return q.RequestID
						}
					}
					return ""
				})
				ui.Watch(func() bool {
					pEmpty := perms == nil || len(perms()) == 0
					return pEmpty && len(asks()) == 0
				}, func(empty, _ bool) {
					if empty && v.promptErrSig.Peek() != "" {
						v.mu.Lock()
						v.promptErrMsg = ""
						v.mu.Unlock()
						v.promptErrSig.Set("")
					}
				})
				ui.For(asks, func(q controller.AskUser) string { return q.RequestID }, func(q controller.AskUser) {
					v.askUserCard(q, firstEscID)
				})
			}
		})
	})
}

func (v *View) isAnswering(requestID string) bool {
	return v.answering != nil && v.answering.Has(requestID)
}

func (v *View) beginAnswer(requestID string) bool {
	if v.answering == nil {
		v.answering = ui.NewSet[string]()
	}
	if v.answering.Has(requestID) {
		return false
	}
	v.answering.Add(requestID)
	v.mu.Lock()
	v.promptErrMsg = ""
	v.mu.Unlock()
	v.promptErrSig.Set("")
	return true
}

func (v *View) endAnswer(requestID string, err error) {
	v.postUI(func() {
		if v.answering != nil {
			v.answering.Delete(requestID)
		}
		if err != nil {
			msg := err.Error()
			lower := strings.ToLower(msg)
			if !strings.Contains(lower, "no pending") && !strings.Contains(lower, "not found") {
				v.mu.Lock()
				v.promptErrMsg = msg
				v.mu.Unlock()
				v.syncErr()
			}
		}
	})
}

// promptCard is the frame both cards share: rounded-xl, a hairline, and the
// card colour of the composer they stand in for.
func (v *View) promptCard(key, label string, fn func()) {
	k, t := v.look()
	ui.Column().Key(key).Role(ui.RoleGroup).Label(label).Style(
		theme.Surface(t.Card, t.Border, k.Px(12)),
		s.Padding(k.Px(10), k.Px(12), k.Px(8), k.Px(12)),
	).Children(fn)
}

// smallButton is a prompt card's button: 28 high, its label at 11.
func (v *View) smallButton(variant kit.Variant, label string) ui.Element {
	k, t := v.look()
	b := k.Button(variant, 28, false, label).Style(s.PaddingX(k.Px(8)), s.FontSize(k.Px(11)))
	color := t.Foreground
	if variant == kit.Primary {
		color = t.PrimaryForeground
	}
	b.Children(func() { k.Text(label, 11, 16).Style(s.FontWeight(s.Medium), s.TextColor(color)) })
	return b
}

// optionRow is an answer as a full-width row; a click picks it. It is
// framed like a field, so that it reads as a control on the card (whose
// white matches the page's), with a radio or a check box in front when it
// is one.
func (v *View) optionRow(key, label, detail string, checked func() bool, role ui.AccessRole, onClick func(), trailing func()) ui.Element {
	k, t := v.look()
	choice := role == ui.RoleRadio || role == ui.RoleCheckBox
	b := ui.ButtonBase().Key(key).Role(role).Label(label).Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start),
		s.MinHeight(k.Px(36)), s.Width(s.Fill), s.Gap(k.Px(8)), s.Padding(k.Px(6), k.Px(10)),
		theme.Surface(t.Background, t.Input, k.Px(8)), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(t.Muted)),
		s.Focused(s.BorderColor(t.Tint.Alpha(0.6))),
		s.Checked(s.BorderColor(t.Tint), s.Background(t.Tint.Alpha(0.08))),
	)
	if detail != "" {
		b.Description(detail)
	}
	if choice && checked != nil {
		b.Checked(checked)
	}
	if onClick != nil {
		b.OnClick(onClick)
	}
	b.Children(func() {
		if choice && checked != nil {
			v.choiceMark(role == ui.RoleCheckBox, checked)
		}
		if detail == "" {
			k.Text(label, k.Dense(12, 13), k.Dense(16, 18)).Style(s.FontWeight(s.Medium), s.Grow(1), s.MinWidth(0))
		} else {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(k.Px(1))).Children(func() {
				k.Text(label, k.Dense(12, 13), k.Dense(16, 18)).Style(s.FontWeight(s.Medium))
				k.Text(detail, k.Dense(11, 12), k.Dense(15, 17)).Style(s.TextColor(t.MutedForeground))
			})
		}
		if trailing != nil {
			trailing()
		}
	})
	return b
}

// choiceMark is the radio, or the check box, in front of an option: an
// empty ring until it is picked, then filled with the tint.
func (v *View) choiceMark(box bool, checked func() bool) {
	k, t := v.look()
	radius := k.Px(7)
	if box {
		radius = k.Px(4)
	}
	ui.Box().Style(
		s.Width(k.Px(14)), s.Height(k.Px(14)), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center),
		s.Radius(radius), theme.Border(t.Ring),
		s.When(checked, s.Of(s.BorderColor(t.Tint), s.Background(t.Tint))),
	).Children(func() {
		ui.Show(checked, func() {
			if box {
				k.Icon("check", 10, t.OnFill)
			} else {
				ui.Box().Style(s.Width(k.Px(6)), s.Height(k.Px(6)), s.Radius(k.Px(3)), s.Background(t.OnFill))
			}
		})
	})
}

func (v *View) permissionCard(p controller.Permission, autoFocus bool) {
	k, t := v.look()
	names := make([]string, len(p.ToolUses))
	for i, u := range p.ToolUses {
		names[i] = u.ToolUse.Name
	}
	title := strings.Join(names, ", ")
	folded := v.flag("perm-folded:"+p.RequestID, false)
	foldLabel := func() string {
		if folded.Get() {
			return l10n.L("Show options")
		}
		return l10n.L("Hide options")
	}
	sizeR := ui.Current().Size()
	v.promptCard(p.RequestID, l10n.L("Permission request: %s", title), func() {
		header := ui.ButtonBase().Label(foldLabel).Expanded(func() bool { return !folded.Get() }).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start),
			s.Width(s.Fill), s.Gap(k.Px(8)), s.Cursor(s.CursorPointer),
			s.TextColor(t.MutedForeground), s.Hover(s.TextColor(t.Foreground)),
		).OnClick(func() { folded.Set(!folded.Peek()) })
		header.Children(func() {
			ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
				k.Icon("shield-alert", 12, t.Attention)
				k.Text(l10n.L("Permission"), 11, 16.5).Style(s.FontWeight(s.Semibold), s.TextColor(t.Attention))
			})
			ui.Spacer()
			k.Icon("chevron-down", 12, s.Color{}).Style(s.Rotate(func() float32 {
				if folded.Get() {
					return 180
				}
				return 0
			}))
		})
		k.Text(l10n.L("Droid wants to run %s", title), 13, 18).Style(
			s.FontWeight(s.Medium), s.MarginTop(k.Px(6)), s.SingleLine(folded),
		)
		ui.Show(func() bool { return !folded.Get() }, func() {
			if len(p.ToolUses) > 0 {
				// A long command, a Script with multi-line or many calls, open source,
				// or several tool uses together would push the options below the window.
				ui.ScrollView().Style(
					s.MaxHeight(promptDetailMaxHeight(k, sizeR)), s.MarginTop(k.Px(8)),
					s.Radius(k.Px(8)), s.Overflow(s.Scroll),
				).Children(func() {
					ui.Column().Style(s.Gap(k.Px(4))).Children(func() {
						for _, u := range p.ToolUses {
							details := u.Details.Raw
							if sp := transcript.ParseScriptPermission(details); sp != nil {
								v.scriptPermission(u, sp)
								continue
							}
							input, _ := json.Marshal(u.ToolUse.Input)
							ui.Box().Style(s.Radius(k.Px(8)), s.Background(t.Muted), s.Overflow(s.Clip)).Children(func() {
								k.Text(transcript.PermissionDetail(details, input), 12, 20).Selectable().Style(
									s.Font(k.Mono), s.Padding(k.Px(6), k.Px(10)),
								)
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
			busy := func() bool { return v.isAnswering(p.RequestID) }
			answer := func(b ui.Element, opt protocol.ToolConfirmationListItem) {
				id, value := p.RequestID, opt.Value
				b.Disabled(busy).OnClick(func() {
					if !v.beginAnswer(id) {
						return
					}
					go func() {
						v.endAnswer(id, v.env.Controller.RespondToPermission(v.env.Ctx, id, controller.PermissionAnswer{SelectedOption: value}))
					}()
				})
			}
			// Cancel sits alone on the left; the Daemon's first option, the plain
			// allow, is the primary button at the far right.
			ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Start), s.MarginTop(k.Px(10))).Children(func() {
				for _, opt := range cancels {
					answer(v.smallButton(kit.Ghost, opt.Label).Style(s.NoShrink(true)), opt)
				}
				ui.Row().Style(s.Wrap(true), s.Justify(s.End), s.Gap(k.Px(6)), s.Grow(1), s.MinWidth(0)).Children(func() {
					for i := len(allows) - 1; i >= 1; i-- {
						answer(v.smallButton(kit.Outline, allows[i].Label), allows[i])
					}
					if len(allows) > 0 {
						b := v.smallButton(kit.Primary, allows[0].Label)
						if autoFocus {
							b = b.AutoFocus()
						}
						answer(b, allows[0])
					}
				})
			})
		})
	})
}

var impactTone = map[string]func(k *kit.Kit) s.Color{
	"low":    func(k *kit.Kit) s.Color { return k.T.MutedForeground },
	"medium": func(k *kit.Kit) s.Color { return k.T.AttentionForeground },
	"high":   func(k *kit.Kit) s.Color { return k.T.DestructiveForeground },
}

// scriptPermission is a Script's request: the calls in its source by
// line, and the program a click away.
func (v *View) scriptPermission(u protocol.ToolConfirmationInfo, sp *transcript.ScriptPermission) {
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
	ui.Column().Style(s.Radius(k.Px(8)), s.Background(t.Muted), s.Overflow(s.Clip)).Children(func() {
		if len(sp.Calls) > 0 {
			ui.Column().Role(ui.RoleList).Label(l10n.L("Calls in the Script")).Style(s.PaddingY(k.Px(4))).Children(func() {
				for _, call := range sp.Calls {
					ui.Row().Style(s.Align(s.Start), s.Gap(k.Px(8)), s.Padding(k.Px(2), k.Px(10))).Children(func() {
						k.Text("L"+strconv.Itoa(call.Line), 11, 20).Style(
							s.Font(k.Mono), s.TextColor(t.MutedForeground.Alpha(0.7)),
							s.Width(k.Px(32)), s.FontFeatures("tnum"), s.NoShrink(true),
						)
						k.Text(call.Tool, 12, 20).Style(s.FontWeight(s.Medium), s.NoShrink(true))
						k.Text(call.Detail, 12, 20).Selectable().Style(s.Font(k.Mono), s.Grow(1), s.MinWidth(0))
						if call.Impact != "" {
							color := t.MutedForeground
							if f := impactTone[call.Impact]; f != nil {
								color = f(k)
							}
							k.Text(call.Impact, 11, 16.5).Style(s.TextColor(color), s.NoShrink(true))
						}
					})
				}
			})
		}
		if input.Script == "" {
			return
		}
		lbl := func() string {
			if open.Get() {
				return l10n.L("Hide source")
			}
			return l10n.L("Show source")
		}
		b := ui.ButtonBase().Label(lbl).Expanded(open).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start),
			s.Width(s.Fill), s.Height(k.Px(24)), s.Gap(k.Px(4)), s.PaddingX(k.Px(10)),
			s.BorderWidth(1, 0, 0, 0), s.BorderColor(t.Border), s.Cursor(s.CursorPointer),
			s.TextColor(t.MutedForeground), s.Hover(s.TextColor(t.Foreground)),
		).OnClick(func() { open.Set(!open.Peek()) })
		b.Children(func() {
			k.Icon("chevron-right", 12, s.Color{}).Style(s.Rotate(func() float32 {
				if open.Get() {
					return 90
				}
				return 0
			}))
			kit.TextOf(k, lbl, 11, 16.5)
		})
		ui.Show(open, func() {
			sourceView(k, input.Script, marked, 0)
		})
	})
}

func (v *View) askUserCard(q controller.AskUser, firstEscID *ui.Memo[string]) {
	k, t := v.look()
	if len(q.Questions) == 0 {
		return
	}
	if v.asks == nil {
		v.asks = map[string]*askState{}
	}
	st := v.asks[q.RequestID]
	if st == nil {
		st = &askState{
			step:   ui.NewSignal(0),
			chosen: ui.NewSignalFunc(map[int][]string{}, nil),
			custom: map[int]*ui.Signal[string]{},
			folded: ui.NewSignal(false),
		}
		v.asks[q.RequestID] = st
	}
	busy := func() bool { return v.isAnswering(q.RequestID) }
	cancel := func() {
		if !v.beginAnswer(q.RequestID) {
			return
		}
		id := q.RequestID
		yes := true
		go func() {
			v.endAnswer(id, v.env.Controller.RespondToAskUser(v.env.Ctx, id, protocol.AskUserResult{
				Cancelled: &yes,
				Answers:   []protocol.AskUserCollectedAnswer{},
			}))
		}()
	}
	label, dismiss := l10n.L("Droid has a question"), l10n.L("Cancel")
	if q.Queued {
		label, dismiss = l10n.L("Droid has a queued question"), l10n.L("Dismiss")
	}

	sizeR := ui.Current().Size()
	v.promptCard(q.RequestID, label, func() {
		// Escape stops the turn past a queued set, as without it.
		if !q.Queued {
			ui.Shortcut(0, ui.KeyEscape, func() {
				if firstEscID.Peek() == q.RequestID {
					cancel()
				}
			})
		}
		ui.DynamicOn(st.step.Get, func(step int) {
			if step < 0 || step >= len(q.Questions) {
				return
			}
			question := q.Questions[step]
			idx := int(question.Index)
			multi := question.MultiSelect != nil && *question.MultiSelect
			last := step+1 == len(q.Questions)
			customSig := st.customAnswer(idx)

			canContinue := ui.NewMemo(func() bool {
				return len(st.chosen.Get()[idx]) > 0 || strings.TrimSpace(customSig.Get()) != ""
			})
			advance := func() {
				if !canContinue.Peek() || busy() {
					return
				}
				if !last {
					st.step.Set(step + 1)
					return
				}
				if !v.beginAnswer(q.RequestID) {
					return
				}
				chosenMap := st.chosen.Peek()
				answers := make([]protocol.AskUserCollectedAnswer, len(q.Questions))
				for i, qq := range q.Questions {
					ans := strings.TrimSpace(st.customAnswer(int(qq.Index)).Peek())
					if ans == "" {
						ans = strings.Join(chosenMap[int(qq.Index)], ", ")
					}
					answers[i] = protocol.AskUserCollectedAnswer{Index: qq.Index, Question: qq.Question, Answer: ans}
				}
				id := q.RequestID
				go func() {
					v.endAnswer(id, v.env.Controller.RespondToAskUser(v.env.Ctx, id, protocol.AskUserResult{Answers: answers}))
				}()
			}

			foldLabel := func() string {
				if st.folded.Get() {
					return l10n.L("Show options")
				}
				return l10n.L("Hide options")
			}
			header := ui.ButtonBase().Label(foldLabel).Expanded(func() bool { return !st.folded.Get() }).Style(
				s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start),
				s.Width(s.Fill), s.Gap(k.Px(8)), s.Cursor(s.CursorPointer),
				s.TextColor(t.MutedForeground), s.Hover(s.TextColor(t.Foreground)),
			).OnClick(func() { st.folded.Set(!st.folded.Peek()) })
			header.Children(func() {
				ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
					k.Icon("message-circle-question-mark", 12, t.MutedForeground)
					k.Text(question.Topic, 11, 16.5).Style(s.FontWeight(s.Semibold), s.TextColor(t.MutedForeground))
				})
				if q.Queued {
					ui.Row().Tooltip(l10n.L("Droid keeps working and reads your answer later")).Style(
						s.Height(k.Px(18)), s.PaddingX(k.Px(6)), s.Align(s.Center),
						s.Radius(k.Px(5)), s.Background(t.Muted),
					).Children(func() {
						k.Text(l10n.L("Not blocking"), 10, 15).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground))
					})
				}
				if len(q.Questions) > 1 {
					ui.Row().Style(
						s.Height(k.Px(18)), s.PaddingX(k.Px(6)), s.Align(s.Center),
						s.Radius(k.Px(5)), s.Background(t.Muted),
					).Children(func() {
						k.Text(strconv.Itoa(step+1)+" / "+strconv.Itoa(len(q.Questions)), 10, 15).Style(
							s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.TextColor(t.MutedForeground),
						)
					})
				}
				ui.Spacer()
				k.Icon("chevron-down", 12, s.Color{}).Style(s.Rotate(func() float32 {
					if st.folded.Get() {
						return 180
					}
					return 0
				}))
			})

			if ctx := strings.TrimSpace(q.Context); ctx != "" {
				ui.Show(func() bool { return !st.folded.Get() }, func() {
					k.Text(ctx, 12, 18).Selectable().Style(s.TextColor(t.MutedForeground), s.MarginTop(k.Px(6)))
				})
			}
			k.Text(question.Question, 13, 18).Selectable().Style(
				s.FontWeight(s.Medium), s.MarginTop(k.Px(6)), s.SingleLine(st.folded),
			)
			ui.Show(func() bool { return !st.folded.Get() }, func() {
				if ctx := strings.TrimSpace(question.Context); ctx != "" {
					k.Text(ctx, 12, 18).Selectable().Style(s.TextColor(t.MutedForeground), s.MarginTop(k.Px(2)))
				}
				if len(question.Options) > 0 {
					role, group := ui.RoleRadio, ui.RoleRadioGroup
					if multi {
						role, group = ui.RoleCheckBox, ui.RoleGroup
					}
					ui.ScrollView().Style(s.MaxHeight(promptDetailMaxHeight(k, sizeR)), s.MarginTop(k.Px(10))).Children(func() {
						ui.Column().Role(group).Label(question.Question).Style(s.Gap(k.Px(4))).Children(func() {
							for i, opt := range question.Options {
								opt := opt
								detail := ""
								if i < len(question.OptionDescriptions) {
									detail = question.OptionDescriptions[i]
								}
								checkedFn := func() bool { return slices.Contains(st.chosen.Get()[idx], opt) }
								v.optionRow(opt, opt, detail, checkedFn, role, func() {
									customSig.Set("")
									prev := st.chosen.Peek()
									nextMap := make(map[int][]string, len(prev)+1)
									for k, val := range prev {
										nextMap[k] = val
									}
									selected := prev[idx]
									switch {
									case !multi:
										nextMap[idx] = []string{opt}
									case slices.Contains(selected, opt):
										var filtered []string
										for _, cur := range selected {
											if cur != opt {
												filtered = append(filtered, cur)
											}
										}
										nextMap[idx] = filtered
									default:
										nextMap[idx] = append(append([]string{}, selected...), opt)
									}
									st.chosen.Set(nextMap)
								}, nil)
							}
						})
					})
				}
				filled := ui.NewMemo(func() bool { return strings.TrimSpace(customSig.Get()) != "" })
				ui.Row().Style(
					s.Height(k.Px(34)), s.Gap(k.Px(8)), s.PaddingX(k.Px(10)), s.MarginTop(k.Px(4)),
					s.Align(s.Center), theme.Surface(t.Background, t.Input, k.Px(8)),
					s.When(filled, s.Of(s.BorderColor(t.Tint), s.Background(t.Tint.Alpha(0.06)))),
					s.FocusWithin(s.BorderColor(t.Tint.Alpha(0.6))),
				).Children(func() {
					k.Icon("pencil", 12, s.Color{}).Style(
						s.TextColor(t.MutedForeground),
						s.When(filled, s.TextColor(t.Tint)),
					)
					in := ui.TextInputBase(customSig).Placeholder(l10n.L("Or type your own answer")).OnChange(func() {
						if strings.TrimSpace(customSig.Peek()) != "" {
							prev := st.chosen.Peek()
							if len(prev[idx]) > 0 {
								nextMap := make(map[int][]string, len(prev))
								for k, val := range prev {
									nextMap[k] = val
								}
								delete(nextMap, idx)
								st.chosen.Set(nextMap)
							}
						}
					}).OnSubmit(advance)
					in.Label(l10n.L("Other answer for: %s", question.Question)).Style(
						s.Grow(1), s.MinWidth(0), s.FontSize(k.Px(k.Dense(12, 13))), s.TextColor(t.Foreground),
					)
				})
				ui.Row().Style(s.Gap(k.Px(8)), s.MarginTop(k.Px(8))).Children(func() {
					if step > 0 {
						v.smallButton(kit.Ghost, l10n.L("Back")).Disabled(busy).OnClick(func() { st.step.Set(step - 1) })
					}
					ui.Spacer()
					v.smallButton(kit.Ghost, dismiss).Disabled(busy).OnClick(cancel)
					next := l10n.L("Next")
					if last {
						next = l10n.L("Answer")
					}
					v.smallButton(kit.Primary, next).Disabled(func() bool { return !canContinue.Get() || busy() }).OnClick(advance)
				})
			})
		})
	})
}

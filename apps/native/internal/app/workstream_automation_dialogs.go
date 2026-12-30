package app

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/models"
	"github.com/kkkk2323/droi/apps/native/pkg/settingsview"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

func (a *App) clearFreshAutomationSecret(id string) {
	st := &a.automations
	st.init()
	secrets := maps.Clone(st.freshSecretSig.Peek())
	if _, ok := secrets[id]; !ok {
		return
	}
	delete(secrets, id)
	st.freshSecretSig.Set(secrets)
}

// clearFreshAutomationSecrets drops every one-time webhook secret held in
// memory, for when a panel or route showing them is left.
func (a *App) clearFreshAutomationSecrets() {
	st := &a.automations
	st.init()
	if len(st.freshSecretSig.Peek()) == 0 {
		return
	}
	st.freshSecretSig.Set(map[string]string{})
}

// keepOnlyFreshAutomationSecret drops every one-time secret except the one
// for id, for a navigation to its Automations detail page right after create
// or rotate.
func (a *App) keepOnlyFreshAutomationSecret(id string) {
	st := &a.automations
	st.init()
	secrets := st.freshSecretSig.Peek()
	if len(secrets) == 0 {
		return
	}
	if _, ok := secrets[id]; ok && len(secrets) == 1 {
		return
	}
	next := map[string]string{}
	if sec, ok := secrets[id]; ok {
		next[id] = sec
	}
	st.freshSecretSig.Set(next)
}

func (a *App) wsAutomationRotateSecret(p *wsAutomationPanelState, id string) {
	gw := a.cfg.Gateway
	if gw == nil || p.acting.Peek() != "" {
		return
	}
	name := id
	if e := a.findAutomationNow(id); e != nil {
		name = trimOr(e.Name, e.ID)
	}
	p.acting.Set(id)
	p.notice.Set(wsNotice{})
	go func() {
		sec, err := gw.RotateAutomationWebhookSecret(a.ctx, id)
		a.post(func() {
			p.acting.Set("")
			if err != nil {
				p.notice.Set(wsNotice{text: a.failure(l10n.N("rotate secret"), name, err), isErr: true, at: a.now()})
				return
			}
			st := &a.automations
			st.init()
			secrets := maps.Clone(st.freshSecretSig.Peek())
			if secrets == nil {
				secrets = map[string]string{}
			}
			secrets[id] = sec
			st.freshSecretSig.Set(secrets)
			p.notice.Set(wsNotice{text: L("Rotated webhook secret. Update it in GitHub or Codeup."), at: a.now()})
		})
	}()
}

func (a *App) wsAutomationToggleListenerForm(p *wsAutomationPanelState) {
	if p.listenerOpen.Peek() {
		p.listenerOpen.Set(false)
		p.listenerErr.Set("")
		return
	}
	p.listenerName.Set("")
	p.listenerPrompt.Set("")
	p.listenerModel.Set("")
	p.listenerEffort.Set("")
	p.listenerModelOpen.Set(false)
	p.listenerErr.Set("")
	p.listenerOpen.Set(true)
}

func (a *App) wsAutomationCreateListener(p *wsAutomationPanelState) {
	if p.listenerBusy.Peek() {
		return
	}
	name := strings.TrimSpace(p.listenerName.Peek())
	p.listenerErr.Set("")
	if name == "" {
		p.listenerErr.Set(L("Enter a listener name."))
		return
	}
	gw := a.cfg.Gateway
	if gw == nil {
		p.listenerErr.Set(L("Could not create: %s", L("not connected")))
		return
	}
	p.listenerBusy.Set(true)
	in := gateway.NewWorkstreamListener{
		WorkstreamID: p.wsID, Title: name, Prompt: strings.TrimSpace(p.listenerPrompt.Peek()),
		Model: p.listenerModel.Peek(), ReasoningEffort: p.listenerEffort.Peek(),
	}
	go func() {
		ag, err := gw.CreateWorkstreamListener(a.ctx, in)
		a.post(func() {
			p.listenerBusy.Set(false)
			if err != nil {
				p.listenerErr.Set(a.failure(l10n.N("create listener"), name, err))
				return
			}
			ws := &a.workstreams
			ws.ensure()
			list := slices.Clone(ws.listSnapshot())
			updated := false
			for i := range list {
				if list[i].ID == p.wsID {
					list[i].Agents = append(slices.Clone(list[i].Agents), ag)
					updated = true
					break
				}
			}
			if updated {
				ws.setList(list)
			}
			a.loadWorkstreams(true)
			p.form.targetSig.Set(ag.SessionID)
			p.listenerOpen.Set(false)
			p.listenerName.Set("")
			p.listenerPrompt.Set("")
			p.listenerModel.Set("")
			p.listenerEffort.Set("")
			p.listenerModelOpen.Set(false)
			p.listenerErr.Set("")
		})
	}()
}

func (a *App) wsAutomationCancelForm(p *wsAutomationPanelState) {
	if p.acting.Peek() != "" {
		return
	}
	editID := p.editingID.Peek()
	p.formOpen.Set(false)
	p.editingID.Set("")
	p.formErr.Set("")
	p.resetListenerForm()
	if editID != "" {
		if a.findAutomationNow(editID) != nil {
			p.notice.Set(wsNotice{})
			p.selected.Set(editID)
			p.detailOpen.Set(true)
		}
	}
}

func (a *App) wsAutomationFact(label string, value func() string) {
	a.wsAutomationFactStyle(label, value, true)
}

func (a *App) wsAutomationFactWrap(label string, value func() string) {
	a.wsAutomationFactStyle(label, value, false)
}

func (a *App) wsAutomationFactStyle(label string, value func() string, singleLine bool) {
	k, t := a.kit, a.kit.T
	ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Start)).Children(func() {
		k.Text(label, 12, 20).Style(s.Width(k.Px(112)), s.NoShrink(true), s.TextColor(t.MutedForeground))
		kit.TextOf(k, value, 12, 20).Style(s.Grow(1), s.MinWidth(0), s.When(func() bool { return singleLine }, s.SingleLine(true)))
	})
}

func (a *App) wsAutomationDetailDialog(p *wsAutomationPanelState) {
	k, t := a.kit, a.kit.T
	c := ui.Current()
	ui.DialogBase(p.detailOpen, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(t.Scrim))
		panel.Role(ui.RoleDialog).Label(L("Automation details")).Style(
			s.Width(func() s.Length { return s.Px(min(k.Px(620), c.Size().Get().Width-k.Px(32))) }),
			s.Padding(0), theme.Surface(t.Popover, t.Border, k.Px(12)),
			s.TextColor(t.PopoverForeground), s.Overflow(s.Clip),
			s.Shadow(s.BoxShadow{Y: k.Px(20), Blur: k.Px(25), Spread: -k.Px(5), Color: t.Shadow}),
		)
		ui.DynamicOn(p.selected.Get, func(id string) {
			if id == "" {
				return
			}
			e := a.findAutomationNow(id)
			if e == nil {
				ui.Column().Style(s.Gap(k.Px(10)), s.Padding(k.Px(18)), s.Width(s.Fill)).Children(func() {
					k.Text(L("This automation is no longer available."), 13, 20).Style(s.TextColor(t.MutedForeground))
					k.SmallButton(kit.Outline, L("Close"), "").OnClick(func() { p.detailOpen.Set(false) }).Style(s.AlignSelf(s.Start))
				})
				return
			}
			name := trimOr(e.Name, id)
			cur := func() gateway.Automation {
				if cur := a.findAutomation(id); cur != nil {
					return *cur
				}
				return *e
			}
			curNow := func() gateway.Automation {
				if cur := a.findAutomationNow(id); cur != nil {
					return *cur
				}
				return *e
			}
			busy := func() bool { return p.acting.Get() != "" }
			w := a.findWorkstream(p.wsID)
			if w == nil {
				w = &gateway.Workstream{ID: p.wsID}
			}
			freshSecret := func() string { return a.automations.freshSecretSig.Get()[id] }
			freshSecretNow := func() string { return a.automations.freshSecretSig.Peek()[id] }
			provider := func() string { return cur().WebhookProvider }

			ui.Column().Style(s.Width(s.Fill), s.MinHeight(0)).Children(func() {
				ui.Row().Style(
					s.Align(s.Center), s.Gap(k.Px(8)), s.Padding(k.Px(12), k.Px(16)),
					s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border),
				).Children(func() {
					ui.DynamicOn(func() string {
						if cur().Paused {
							return "paused"
						}
						return "active"
					}, func(state string) {
						if state == "paused" {
							kit.Dot(k.Px(8), t.MutedForeground)
						} else {
							kit.Dot(k.Px(8), t.Success)
						}
					})
					kit.TextOf(k, func() string {
						if cur := a.findAutomation(id); cur != nil {
							return trimOr(cur.Name, id)
						}
						return name
					}, k.Dense(14, 15), 22).Role(ui.RoleHeading).Style(
						s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontWeight(s.Semibold),
					)
					k.IconButton("x", L("Close"), 28).OnClick(func() { p.detailOpen.Set(false) })
				})

				ui.ScrollView().Style(
					s.MaxHeight(func() s.Length {
						return s.Px(max(k.Px(180), c.Size().Get().Height-k.Px(120)))
					}),
					s.Shrink(1),
				).Children(func() {
					ui.Column().Style(
						s.Width(s.Fill), s.Padding(k.Px(14), k.Px(16), k.Px(16), k.Px(16)), s.Gap(k.Px(12)),
					).Children(func() {
						ui.DynamicOn(func() string { return p.notice.Get().text }, func(text string) {
							if text == "" {
								return
							}
							n := p.notice.Peek()
							color, icon := t.Success, "circle-check"
							if n.isErr {
								color, icon = t.DestructiveForeground, "circle-alert"
							}
							ui.Row().Role(ui.RoleStatus).Label(text).Style(
								s.Gap(k.Px(6)), s.Align(s.Start), s.Padding(k.Px(6), k.Px(8)),
								s.Radius(k.Px(8)), s.Background(t.Muted.Alpha(0.5)),
							).Children(func() {
								k.Icon(icon, 14, color)
								kit.TextOf(k, func() string { return p.notice.Get().text }, 12, 18).Style(s.Grow(1), s.MinWidth(0))
							})
						})
						ui.Show(func() bool {
							cur := a.findAutomation(id)
							return cur != nil && cur.Paused && cur.PausedReason != ""
						}, func() {
							ui.Row().Role(ui.RoleStatus).Label(func() string {
								if cur := a.findAutomation(id); cur != nil {
									return pausedReasonLabel(cur.PausedReason)
								}
								return ""
							}).Style(
								s.Gap(k.Px(6)), s.Align(s.Start), s.Padding(k.Px(6), k.Px(8)),
								s.Radius(k.Px(8)), s.Background(t.Muted.Alpha(0.5)),
							).Children(func() {
								k.Icon("circle-pause", 14, t.MutedForeground)
								kit.TextOf(k, func() string {
									if cur := a.findAutomation(id); cur != nil {
										return pausedReasonLabel(cur.PausedReason)
									}
									return ""
								}, 12, 18).Style(s.TextColor(t.MutedForeground), s.Grow(1), s.MinWidth(0))
							})
						})
						ui.Row().Style(s.Gap(k.Px(6)), s.Wrap(true)).Children(func() {
							ui.DynamicOn(func() string {
								if cur().Paused {
									return "resume"
								}
								return "pause"
							}, func(action string) {
								if action == "resume" {
									k.SmallButton(kit.Outline, L("Resume"), "play").Label(L("Resume")).Disabled(busy).
										OnClick(func() { a.wsAutomationSetPaused(p, id, false) })
								} else {
									k.SmallButton(kit.Outline, L("Pause"), "pause").Label(L("Pause")).Disabled(busy).
										OnClick(func() { a.wsAutomationSetPaused(p, id, true) })
								}
							})
							ui.Show(func() bool { return cur().TriggerMode == automations.TriggerModeWebhook }, func() {
								k.SmallButton(kit.Outline, L("Send test event"), "send").Label(L("Send test event")).Disabled(busy).
									OnClick(func() { a.wsAutomationTestDelivery(p, id) })
							})
							k.SmallButton(kit.Outline, L("Edit"), "pencil").Label(L("Edit automation")).
								OnClick(func() { a.wsAutomationOpenEdit(p, id) })
							k.SmallButton(kit.Outline, L("Delete"), "trash").Label(L("Delete automation")).Disabled(busy).
								OnClick(func() { p.confirmDelete.Set(true) })
							k.SmallButton(kit.Ghost, L("Open in Automations page"), "external-link").Label(L("Open in Automations page")).
								OnClick(func() {
									p.detailOpen.Set(false)
									a.Go(Route{Name: "automations", Automation: id})
								})
						})

						ui.Column().Style(s.Gap(k.Px(7))).Children(func() {
							a.wsAutomationFact(L("Trigger"), func() string {
								cur := a.findAutomation(id)
								if cur == nil {
									return ""
								}
								return wsAutomationSourceLabel(*cur)
							})
							ui.Show(func() bool {
								cur := a.findAutomation(id)
								return cur != nil && cur.TriggerMode != automations.TriggerModeWebhook && strings.TrimSpace(cur.Schedule) != ""
							}, func() {
								a.wsAutomationFact(L("Schedule"), func() string {
									cur := a.findAutomation(id)
									if cur == nil {
										return ""
									}
									return cur.Schedule
								})
							})
							target := curNow().TargetSessionID
							ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Start)).Children(func() {
								k.Text(L("Deliver to"), 12, 20).Style(
									s.Width(k.Px(112)), s.NoShrink(true), s.TextColor(t.MutedForeground),
								)
								ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
									current, label, ok := wsAutomationTargetInfo(*w, target)
									if ok && current != "" {
										b := ui.ButtonBase().Role(ui.RoleLink).Label(label).
											OnClick(func() {
												p.detailOpen.Set(false)
												a.Go(Route{Name: "session", SessionID: current})
											}).Style(s.Padding(0), s.Height(k.Px(20)), s.AlignSelf(s.Start), s.Cursor(s.CursorPointer))
										b.Children(func() {
											k.Text(label, 13, 20).Style(s.TextColor(t.Tint), s.SingleLine(true))
										})
									} else {
										kit.TextOf(k, func() string { return label }, 13, 20).Style(s.SingleLine(true))
									}
								})
							})
							a.wsAutomationFact(L("Delivery"), func() string {
								cur := a.findAutomation(id)
								if cur == nil {
									return ""
								}
								return deliveryModeLabel(cur.DeliveryMode)
							})
							ui.Show(func() bool {
								cur := a.findAutomation(id)
								return cur != nil && cur.OwnedOnly
							}, func() {
								a.wsAutomationFact(L("Ownership"), func() string {
									return L("Only this Workstream's PRs and branches")
								})
							})
						})

						ui.Show(func() bool { return cur().TriggerMode == automations.TriggerModeWebhook }, func() {
							ui.Column().Style(s.Gap(k.Px(7))).Children(func() {
								a.wsAutomationFact(L("Webhook provider"), func() string {
									return webhookProviderLabel(provider())
								})
								ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Start)).Children(func() {
									k.Text(L("Webhook URL"), 12, 20).Style(
										s.Width(k.Px(112)), s.NoShrink(true), s.TextColor(t.MutedForeground),
									)
									ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(k.Px(4))).Children(func() {
										endpoint := func() string {
											cur := cur()
											return cmp.Or(cur.WebhookURL, cur.WebhookPath)
										}
										ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
											kit.TextOf(k, endpoint, 12, 20).Selectable().Style(
												s.Font(k.Mono), s.Grow(1), s.MinWidth(0),
											)
											ui.Show(func() bool { return endpoint() != "" }, func() {
												k.IconButton("copy", L("Copy webhook URL"), 24).OnClick(func() {
													if u := cmp.Or(curNow().WebhookURL, curNow().WebhookPath); u != "" {
														a.copyToClipboard(u)
														p.notice.Set(wsNotice{text: L("Copied webhook URL."), at: a.now()})
													}
												})
											})
										})
										ui.Show(func() bool { return cur().WebhookURL == "" }, func() {
											k.Text(L("Turn on Remote Access with a Relay in Settings to get a public URL for GitHub or Codeup."), 12, 18).Style(
												s.TextColor(t.MutedForeground),
											)
										})
									})
								})
								ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Start)).Children(func() {
									k.Text(L("Webhook secret"), 12, 20).Style(
										s.Width(k.Px(112)), s.NoShrink(true), s.TextColor(t.MutedForeground),
									)
									ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(k.Px(6))).Children(func() {
										ui.DynamicOn(func() string { return freshSecret() }, func(sec string) {
											if sec == "" {
												k.Text(L("Secret is hidden. Rotate to get a new one."), 12, 18).Style(
													s.TextColor(t.MutedForeground),
												)
												return
											}
											ui.Column().Style(s.Gap(k.Px(4))).Children(func() {
												k.Text(L("Copy this secret now. It will not be shown again."), 12, 18).Style(
													s.TextColor(t.MutedForeground),
												)
												ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Center)).Children(func() {
													kit.TextOf(k, func() string { return freshSecret() }, 12, 20).Selectable().Style(
														s.Font(k.Mono), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
													)
													k.IconButton("copy", L("Copy webhook secret"), 24).Disabled(busy).OnClick(func() {
														if sec := freshSecretNow(); sec != "" {
															a.copyToClipboard(sec)
															p.notice.Set(wsNotice{text: L("Copied webhook secret."), at: a.now()})
														}
													})
												})
											})
										})
										k.SmallButton(kit.Outline, L("Rotate"), "refresh-cw").Label(L("Rotate webhook secret")).
											Disabled(busy).OnClick(func() { a.wsAutomationRotateSecret(p, id) }).
											Style(s.AlignSelf(s.Start))
										ui.Show(func() bool { return provider() == automations.WebhookProviderGeneric }, func() {
											k.Text(L("Generic webhooks can also pass the secret as ?secret= in the URL."), 12, 18).Style(
												s.TextColor(t.MutedForeground),
											)
										})
									})
								})
								a.formField(L("curl example"), nil, nil, func() {
									snippet := func() string {
										s, _ := webhookCurlExample(cur())
										return s
									}
									help := func() string {
										_, h := webhookCurlExample(cur())
										return h
									}
									ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Start)).Children(func() {
										ui.Column().Style(s.Gap(k.Px(4)), s.Grow(1), s.MinWidth(0)).Children(func() {
											ui.Show(func() bool { return snippet() != "" }, func() {
												kit.TextOf(k, snippet, 11, 17).Style(s.Font(k.Mono), s.TextColor(t.Foreground))
											})
											kit.TextOf(k, help, 11, 16).Style(s.TextColor(t.MutedForeground))
										})
										ui.Show(func() bool { return snippet() != "" }, func() {
											k.IconButton("copy", L("Copy curl example"), 24).OnClick(func() {
												if s := snippet(); s != "" {
													a.copyToClipboard(s)
													p.notice.Set(wsNotice{text: L("Copied curl example."), at: a.now()})
												}
											}).Style(s.AlignSelf(s.Start))
										})
									})
								})
								ui.Show(func() bool { return cur().PayloadRegex != "" }, func() {
									a.wsAutomationFactWrap(L("Payload filter"), func() string {
										return cur().PayloadRegex
									})
								})
								ui.Show(func() bool { return cur().MaxRunsPerHour > 0 }, func() {
									a.wsAutomationFact(L("Hourly limit"), func() string {
										return strconv.Itoa(cur().MaxRunsPerHour)
									})
								})
								ui.Show(func() bool { return cur().MaxRunsPerDay > 0 }, func() {
									a.wsAutomationFact(L("Daily limit"), func() string {
										return strconv.Itoa(cur().MaxRunsPerDay)
									})
								})
							})
						})

						ui.Column().Style(s.Gap(k.Px(6))).Children(func() {
							a.sectionTitle(L("Prompt"), nil)
							ui.Column().Style(
								s.Padding(k.Px(8), k.Px(10)), s.Radius(k.Px(8)), s.Background(t.Muted.Alpha(0.5)),
							).Children(func() {
								kit.TextOf(k, func() string {
									cur := a.findAutomation(id)
									if cur == nil {
										return ""
									}
									return cur.Prompt
								}, 12, 18).Style(s.TextColor(t.Foreground))
							})
						})
						a.deliveriesList(id)
					})
				})
			})
		})
	})
}

func (a *App) wsAutomationFormDialog(p *wsAutomationPanelState) {
	k, t := a.kit, a.kit.T
	c := ui.Current()
	ui.DialogBase(p.formOpen, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(t.Scrim))
		title := func() string {
			if p.editingID.Get() != "" {
				return L("Edit automation")
			}
			return L("New automation")
		}
		panel.Role(ui.RoleDialog).Label(func() string { return title() }).Style(
			s.Width(func() s.Length { return s.Px(min(k.Px(620), c.Size().Get().Width-k.Px(32))) }),
			s.Padding(0), theme.Surface(t.Popover, t.Border, k.Px(12)),
			s.TextColor(t.PopoverForeground), s.Overflow(s.Clip),
			s.Shadow(s.BoxShadow{Y: k.Px(20), Blur: k.Px(25), Spread: -k.Px(5), Color: t.Shadow}),
		)
		ui.Column().Style(s.Width(s.Fill), s.MinHeight(0)).Children(func() {
			ui.Row().Style(
				s.Align(s.Center), s.Gap(k.Px(8)), s.Padding(k.Px(12), k.Px(16)),
				s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border),
			).Children(func() {
				kit.TextOf(k, func() string { return title() }, k.Dense(14, 15), 22).Role(ui.RoleHeading).Style(
					s.Grow(1), s.MinWidth(0), s.FontWeight(s.Semibold),
				)
				k.IconButton("x", L("Close"), 28).Disabled(func() bool { return p.acting.Get() != "" }).
					OnClick(func() { a.wsAutomationCancelForm(p) })
			})
			ui.ScrollView().Style(
				s.MaxHeight(func() s.Length {
					return s.Px(max(k.Px(180), c.Size().Get().Height-k.Px(170)))
				}),
				s.Shrink(1),
			).Children(func() {
				ui.Column().Style(
					s.Width(s.Fill), s.Padding(k.Px(14), k.Px(16), k.Px(16), k.Px(16)), s.Gap(k.Px(12)),
				).Children(func() {
					a.wsAutomationFormFields(p)
				})
			})
			ui.Row().Style(
				s.Gap(k.Px(8)), s.Justify(s.End), s.Padding(k.Px(10), k.Px(16)),
				s.BorderWidth(1, 0, 0, 0), s.BorderColor(t.Border),
			).Children(func() {
				k.SmallButton(kit.Ghost, L("Cancel"), "").Disabled(func() bool { return p.acting.Get() != "" }).
					OnClick(func() { a.wsAutomationCancelForm(p) })
				editing := p.editingID.Peek() != ""
				label, busyLabel, action := L("Create automation"), L("Creating…"), "create"
				if editing {
					label, busyLabel, action = L("Save changes"), L("Saving…"), "save"
				}
				ui.DynamicOn(func() string {
					if p.acting.Get() == action {
						return "busy"
					}
					return "idle"
				}, func(state string) {
					if state == "busy" {
						k.SmallButton(kit.Primary, busyLabel, "").Label(label).Disabled(func() bool { return true })
					} else {
						k.SmallButton(kit.Primary, label, "").Label(label).
							Disabled(func() bool { return p.acting.Get() != "" }).
							OnClick(func() { a.wsAutomationSave(p) })
					}
				})
			})
		})
	})
}

func (a *App) wsAutomationFormFields(p *wsAutomationPanelState) {
	k, t := a.kit, a.kit.T
	f := p.form
	coveragePresent := ui.NewMemo(func() bool {
		w := a.workstreamReactive(p.wsID)
		if w == nil {
			return false
		}
		return len(workstreamRouterCoverage(*w, a.automations.listSig.Get())) > 0
	})
	ui.DynamicOn(func() string { return p.formErr.Get() }, func(msg string) {
		if msg == "" {
			return
		}
		ui.Row().Role(ui.RoleStatus).Label(msg).Style(
			s.Gap(k.Px(6)), s.Align(s.Start), s.Padding(k.Px(6), k.Px(8)),
			s.Radius(k.Px(8)), s.Background(t.Destructive.Alpha(0.08)),
		).Children(func() {
			k.Icon("circle-alert", 14, t.DestructiveForeground)
			kit.TextOf(k, func() string { return p.formErr.Get() }, 12, 18).Style(
				s.TextColor(t.DestructiveForeground), s.Grow(1), s.MinWidth(0),
			)
		})
	})
	a.formField(L("Name"), nil, nil, func() {
		k.Field(f.nameSig, L("Automation name"), L("Alert triage"), false, false)
	})
	a.formField(L("Prompt"), nil, nil, func() {
		ui.Row().Style(
			s.Radius(k.Px(10)), s.BorderWidth(1), s.BorderColor(t.Border), s.Background(t.Background),
		).Children(func() {
			k.TextArea(f.promptSig, L("Automation prompt"), L("Summarize the event and say what needs action."),
				kit.AreaStyle{Pad: [4]float32{8, 10, 8, 10}, Size: 13, Line: 19, MinLines: 3, Color: t.Foreground})
		})
	})
	a.formField(L("Deliver to"), nil, nil, func() {
		ui.Column().Style(s.Gap(k.Px(8))).Children(func() {
			ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
				k.FieldSelectWith(L("Deliver to"), f.targetSig.Get, func() []kit.Option {
					w := a.findWorkstream(p.wsID)
					if w == nil {
						return nil
					}
					var opts []kit.Option
					for _, target := range wsAutomationTargets(*w) {
						opts = append(opts, kit.Option{Value: target.id, Label: target.label})
					}
					return opts
				}, nil, func(next string) { f.targetSig.Set(next) })
				k.SmallButton(kit.Outline, L("New read-only listener"), "plus").Label(L("New read-only listener")).
					Disabled(func() bool { return p.listenerBusy.Get() || p.acting.Get() != "" }).
					OnClick(func() { a.wsAutomationToggleListenerForm(p) })
			})
			k.Text(L("Choose the orchestrator, an active agent, or a read-only listener of this workstream."), 12, 18).Style(
				s.TextColor(t.MutedForeground),
			)
			ui.Show(func() bool { return p.listenerOpen.Get() }, func() {
				a.wsAutomationListenerFields(p)
			})
		})
	})
	a.formField(L("Delivery"), func() string {
		if f.deliveryModeSig.Get() == automations.DeliveryModeNotice {
			return L("Shows the event in the session’s transcript for you only. The model never sees it and no turn starts.")
		}
		return L("Sends the event as a new turn in the session. If the session is busy, the event waits and is delivered when it is idle.")
	}, nil, func() {
		ui.Row().Children(func() {
			k.SegmentedWith(L("Delivery"), f.deliveryModeSig.Get, func() []kit.Option {
				return []kit.Option{
					{Value: automations.DeliveryModeWake, Label: L("Wake the session")},
					{Value: automations.DeliveryModeNotice, Label: L("Notice only")},
				}
			}, func(next string) { f.deliveryModeSig.Set(next) })
		})
	})
	a.formField(L("Trigger"), nil, nil, func() {
		ui.Row().Children(func() {
			k.SegmentedWith(L("Trigger"), f.triggerModeSig.Get, func() []kit.Option {
				return []kit.Option{
					{Value: automations.TriggerModeSchedule, Label: L("Schedule")},
					{Value: automations.TriggerModeWebhook, Label: L("Webhook")},
				}
			}, func(next string) {
				f.triggerModeSig.Set(next)
				f.errSig.Set("")
				f.errOnSig.Set("")
			})
		})
	})
	ui.DynamicOn(f.triggerModeSig.Get, func(trigger string) {
		if trigger == automations.TriggerModeWebhook {
			ui.Show(func() bool { return coveragePresent.Get() }, func() {
				ui.Row().Role(ui.RoleStatus).Style(
					s.Gap(k.Px(6)), s.Align(s.Start), s.Padding(k.Px(6), k.Px(8)),
					s.Radius(k.Px(8)), s.Background(t.Muted.Alpha(0.5)),
				).Children(func() {
					k.Icon("git-branch", 12, t.MutedForeground).Style(s.MarginTop(k.Px(2)), s.NoShrink(true))
					kit.TextOf(k, func() string {
						return L("This repository has a router; create a Workstream-only webhook only if you need a separate URL.")
					}, k.Dense(11, 12), k.Dense(16, 18)).Style(
						s.TextColor(t.MutedForeground), s.Grow(1), s.MinWidth(0),
					)
				})
			})
			a.formField(L("Ownership"), func() string {
				return L("Only deliver webhook events owned by this Workstream. Other events are filtered without waking the session.")
			}, nil, func() {
				ui.DynamicOn(func() string {
					if f.ownedOnlySig.Get() {
						return "on"
					}
					return "off"
				}, func(state string) {
					a.checkRow(L("Only this Workstream's PRs and branches"), state == "on", func() {
						f.ownedOnlySig.Set(!f.ownedOnlySig.Peek())
					})
				})
			})
			a.formField(L("Webhook provider"), func() string {
				return L("The provider verifies each request's signature or token before parsing its event.")
			}, nil, func() {
				ui.Row().Children(func() {
					k.FieldSelectWith(L("Webhook provider"), f.providerSig.Get, func() []kit.Option {
						return webhookProviderSelectOptions(f.providerSig.Get())
					}, nil, func(next string) { f.providerSig.Set(next) })
				})
			})
			a.formField(L("Payload filter (regex)"), func() string {
				return L("Optional RE2 regular expression matched against the first 1 MiB of the webhook body; empty runs every delivery.")
			}, nil, func() {
				k.Field(f.payloadRegexSig, L("Payload filter (regex)"), `{"status":"firing"}`, false, false)
			})
			a.formField(L("Max runs per hour"), func() string {
				return L("Enter 1 to 60, or leave empty for no limit. New webhook automations default to 10.")
			}, nil, func() {
				k.Field(f.maxRunsSig, L("Max runs per hour"), L("No limit"), true, false)
			})
			a.formField(L("Max runs per day"), func() string {
				return L("Optional limit counted per local natural day: enter 1 to 1000, or leave empty for no limit.")
			}, nil, func() {
				k.Field(f.maxRunsDaySig, L("Max runs per day"), L("No limit"), true, false)
			})
			k.Text(L("After saving, the webhook URL and a one-time secret appear in the automation details. Copy the secret then; it will not be shown again."), k.Dense(11, 12), k.Dense(17, 19)).Style(
				s.TextColor(t.MutedForeground),
			)
		} else {
			a.scheduleEditorField(f, nil)
		}
	})
}

func (a *App) wsAutomationListenerFields(p *wsAutomationPanelState) {
	k, t := a.kit, a.kit.T
	choices := func() []models.Choice {
		if dv := a.sessionDefaults(); dv != nil {
			return dv.Models
		}
		return nil
	}
	ui.Column().Role(ui.RoleGroup).Label(L("New read-only listener")).Style(
		s.Gap(k.Px(8)), s.Padding(k.Px(10)), s.Radius(k.Px(8)),
		s.BorderWidth(1), s.BorderColor(t.Border), s.Background(t.Muted.Alpha(0.4)),
	).Children(func() {
		k.Text(L("New read-only listener"), 12, 18).Style(s.FontWeight(s.Medium))
		k.Text(L("The listener starts idle and wakes only when an event arrives."), 12, 18).Style(
			s.TextColor(t.MutedForeground),
		)
		ui.DynamicOn(func() string { return p.listenerErr.Get() }, func(msg string) {
			if msg == "" {
				return
			}
			ui.Row().Role(ui.RoleStatus).Label(msg).Style(
				s.Gap(k.Px(6)), s.Align(s.Start), s.Padding(k.Px(6), k.Px(8)),
				s.Radius(k.Px(8)), s.Background(t.Destructive.Alpha(0.08)),
			).Children(func() {
				k.Icon("circle-alert", 14, t.DestructiveForeground)
				kit.TextOf(k, func() string { return p.listenerErr.Get() }, 12, 18).Style(
					s.TextColor(t.DestructiveForeground), s.Grow(1), s.MinWidth(0),
				)
			})
		})
		a.formField(L("Name"), nil, nil, func() {
			k.Field(p.listenerName, L("Listener name"), L("Alert triage"), false, false)
		})
		a.formField(L("Filter instructions"), func() string {
			return L("Optional criteria this listener uses to judge new events.")
		}, nil, func() {
			ui.Row().Style(
				s.Radius(k.Px(10)), s.BorderWidth(1), s.BorderColor(t.Border), s.Background(t.Background),
			).Children(func() {
				k.TextArea(p.listenerPrompt, L("Filter instructions"), L("Only report failing checks and security issues."),
					kit.AreaStyle{Pad: [4]float32{8, 10, 8, 10}, Size: 13, Line: 19, MinLines: 2, Color: t.Foreground})
			})
		})
		a.formField(L("Listener model"), func() string {
			return L("Runs use the Workstream agent model unless you pick a model for this listener.")
		}, nil, func() {
			ui.Row().Children(func() {
				settingsview.ModelEffortField(k, a.prefs, L("Listener model"),
					func() string { return L("Workstream agent model") },
					func() bool { return p.listenerBusy.Get() },
					p.listenerModelOpen, &p.listenerPicker, choices,
					p.listenerModel.Get, p.listenerEffort.Get,
					func(mid string) {
						p.listenerModel.Set(mid)
						if !modelHasEffort(ui.Untrack(choices), mid, p.listenerEffort.Peek()) {
							p.listenerEffort.Set("")
						}
					}, p.listenerEffort.Set)
			})
		})
		ui.Row().Style(s.Gap(k.Px(8)), s.Justify(s.End), s.MarginTop(k.Px(2))).Children(func() {
			k.SmallButton(kit.Ghost, L("Cancel"), "").Disabled(func() bool { return p.listenerBusy.Get() }).
				OnClick(func() {
					p.listenerOpen.Set(false)
					p.listenerErr.Set("")
				})
			ui.DynamicOn(func() string {
				if p.listenerBusy.Get() {
					return "busy"
				}
				return "idle"
			}, func(state string) {
				if state == "busy" {
					k.SmallButton(kit.Primary, L("Creating…"), "").Label(L("Create listener")).Disabled(func() bool { return true })
				} else {
					k.SmallButton(kit.Primary, L("Create listener"), "").Label(L("Create listener")).
						Disabled(func() bool { return p.listenerBusy.Get() || p.acting.Get() != "" }).
						OnClick(func() { a.wsAutomationCreateListener(p) })
				}
			})
		})
	})
}

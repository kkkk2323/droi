package app

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
)

type wsAutomationTarget struct {
	id, label string
}

func wsAutomationTargets(w gateway.Workstream) []wsAutomationTarget {
	title := trimOr(w.Title, w.ID)
	var out []wsAutomationTarget
	if w.OrchestratorID != "" {
		out = append(out, wsAutomationTarget{w.OrchestratorID, title + " · " + L("Orchestrator")})
	}
	for _, ag := range w.Agents {
		if ag.SessionID == "" || ag.ArchivedAt != "" || ag.SessionID == w.OrchestratorID {
			continue
		}
		out = append(out, wsAutomationTarget{ag.SessionID, title + " · " + trimOr(ag.Title, L("Agent"))})
	}
	return out
}

func wsAutomationTargetInfo(w gateway.Workstream, target string) (current, label string, ok bool) {
	if target == "" {
		return "", "", false
	}
	title := trimOr(w.Title, w.ID)
	if w.OrchestratorID == target || slices.Contains(w.PreviousOrchestratorIDs, target) {
		return w.OrchestratorID, title + " · " + L("Orchestrator"), w.OrchestratorID != ""
	}
	for _, ag := range w.Agents {
		if ag.SessionID == target || slices.Contains(ag.PreviousSessionIDs, target) {
			return ag.SessionID, title + " · " + trimOr(ag.Title, L("Agent")), ag.SessionID != ""
		}
	}
	short := target
	if len(short) > 12 {
		short = short[:8] + "…"
	}
	return "", short, false
}

func automationTargetsWorkstream(e gateway.Automation, w gateway.Workstream) bool {
	t := strings.TrimSpace(e.TargetSessionID)
	if t == "" {
		return false
	}
	if t == w.OrchestratorID || slices.Contains(w.PreviousOrchestratorIDs, t) {
		return true
	}
	for _, ag := range w.Agents {
		if t == ag.SessionID || slices.Contains(ag.PreviousSessionIDs, t) {
			return true
		}
	}
	return false
}

// wsAutomationsBySession maps each Automation targeting a Session of w,
// current or previous, to that Session's current id.
func wsAutomationsBySession(list []gateway.Automation, w gateway.Workstream) map[string][]gateway.Automation {
	out := map[string][]gateway.Automation{}
	for _, e := range list {
		t := strings.TrimSpace(e.TargetSessionID)
		if t == "" {
			continue
		}
		if t == w.OrchestratorID || slices.Contains(w.PreviousOrchestratorIDs, t) {
			if w.OrchestratorID != "" {
				out[w.OrchestratorID] = append(out[w.OrchestratorID], e)
			}
			continue
		}
		for _, ag := range w.Agents {
			if ag.SessionID != "" && (t == ag.SessionID || slices.Contains(ag.PreviousSessionIDs, t)) {
				out[ag.SessionID] = append(out[ag.SessionID], e)
				break
			}
		}
	}
	for id := range out {
		slices.SortFunc(out[id], func(x, y gateway.Automation) int {
			return cmp.Or(cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)), cmp.Compare(x.ID, y.ID))
		})
	}
	return out
}

func wsAutomationSourceLabel(e gateway.Automation) string {
	if e.TriggerMode != automations.TriggerModeWebhook {
		return L("Schedule")
	}
	if e.WebhookProvider == "" || e.WebhookProvider == automations.WebhookProviderGeneric {
		return L("Webhook")
	}
	if l, ok := automations.WebhookProviderLabel(e.WebhookProvider); ok && l != "" {
		return l10n.T(l)
	}
	return e.WebhookProvider
}

func wsAutomationDeliveryText(e gateway.Automation) string {
	if e.LastDelivery == nil {
		return ""
	}
	d := e.LastDelivery
	if d.RouteOutcome == "filtered" && d.RouteReason != "" {
		return deliveryDetail(*d)
	}
	status := deliveryStatusLabel(d.Status)
	if detail := deliveryDetail(*d); detail != "" {
		return status + " · " + detail
	}
	return status
}

type wsAutomationPanelState struct {
	wsID          string
	query         *ui.Signal[string]
	status        *ui.Signal[string]
	selected      *ui.Signal[string]
	creating      *ui.Signal[bool]
	createdID     *ui.Signal[string]
	createdName   *ui.Signal[string]
	createdURL    *ui.Signal[string]
	createdPath   *ui.Signal[string]
	createdSecret *ui.Signal[string]
	acting        *ui.Signal[string]
	notice        *ui.Signal[wsNotice]
	confirmDelete *ui.Signal[bool]
	form          *automationForm
	formErr       *ui.Signal[string]
}

func newWSAutomationPanelState(wsID string) *wsAutomationPanelState {
	f := newAutomationForm(nil)
	f.targetModeSig = ui.NewSignal("existing")
	return &wsAutomationPanelState{
		wsID:          wsID,
		query:         ui.NewSignal(""),
		status:        ui.NewSignal("all"),
		selected:      ui.NewSignal(""),
		creating:      ui.NewSignal(false),
		createdID:     ui.NewSignal(""),
		createdName:   ui.NewSignal(""),
		createdURL:    ui.NewSignal(""),
		createdPath:   ui.NewSignal(""),
		createdSecret: ui.NewSignal(""),
		acting:        ui.NewSignal(""),
		notice:        ui.NewSignal(wsNotice{}),
		confirmDelete: ui.NewSignal(false),
		form:          f,
		formErr:       ui.NewSignal(""),
	}
}

func (p *wsAutomationPanelState) resetForm(w gateway.Workstream) {
	f := p.form
	f.nameSig.Set("")
	f.promptSig.Set("")
	f.triggerModeSig.Set(automations.TriggerModeSchedule)
	f.providerSig.Set(automations.WebhookProviderGit)
	f.concurrencySig.Set(strconv.Itoa(automations.DefaultWebhookConcurrency))
	f.payloadRegexSig.Set("")
	f.maxRunsSig.Set(strconv.Itoa(automations.DefaultMaxRunsPerHour))
	f.maxRunsDaySig.Set("")
	f.repeatSig.Set(automations.Daily)
	f.weekdaySig.Set(0)
	f.clockSig.Set("09:00")
	f.minuteSig.Set("00")
	f.customSig.Set("")
	f.timezoneSig.Set("")
	f.modelSig.Set("")
	f.effortSig.Set("")
	f.autonomySig.Set("")
	f.workdirSig.Set("")
	f.targetModeSig.Set("existing")
	targets := wsAutomationTargets(w)
	target := ""
	if len(targets) > 0 {
		target = targets[0].id
	}
	f.targetSig.Set(target)
	f.deliveryModeSig.Set(automations.DeliveryModeWake)
	f.ownedOnlySig.Set(false)
	f.errSig.Set("")
	f.errOnSig.Set("")
	p.formErr.Set("")
	p.notice.Set(wsNotice{})
	p.acting.Set("")
	p.createdID.Set("")
	p.createdName.Set("")
	p.createdURL.Set("")
	p.createdPath.Set("")
	p.createdSecret.Set("")
}

func webhookProviderSelectOptions(current string) []kit.Option {
	names := automations.WebhookProviderNames()
	opts := make([]kit.Option, 0, len(names)+1)
	for _, p := range names {
		label := p
		if l, ok := automations.WebhookProviderLabel(p); ok && l != "" {
			label = l10n.T(l)
		}
		opts = append(opts, kit.Option{Value: p, Label: label})
	}
	if current != "" && !slices.Contains(names, current) {
		opts = append(opts, kit.Option{Value: current, Label: current})
	}
	return opts
}

func (a *App) wsAutomationOpenDetail(p *wsAutomationPanelState, id string) {
	p.creating.Set(false)
	p.createdID.Set("")
	p.createdName.Set("")
	p.createdURL.Set("")
	p.createdPath.Set("")
	p.createdSecret.Set("")
	p.notice.Set(wsNotice{})
	p.selected.Set(id)
	a.loadDeliveries(id, true)
}

func (a *App) wsAutomationSetPaused(p *wsAutomationPanelState, id string, pause bool) {
	gw := a.cfg.Gateway
	if gw == nil || p.acting.Peek() != "" {
		return
	}
	name := id
	if e := a.findAutomationNow(id); e != nil {
		name = trimOr(e.Name, e.ID)
	}
	action, done := l10n.N("resume"), L("Resumed.")
	if pause {
		action, done = l10n.N("pause"), L("Paused.")
	}
	p.acting.Set(id)
	p.notice.Set(wsNotice{})
	go func() {
		err := gw.PauseAutomation(a.ctx, id, pause)
		a.post(func() {
			p.acting.Set("")
			if err != nil {
				p.notice.Set(wsNotice{text: a.failure(action, name, err), isErr: true, at: a.now()})
				return
			}
			p.notice.Set(wsNotice{text: done, at: a.now()})
			a.loadAutomations(true)
		})
	}()
}

func (a *App) wsAutomationTestDelivery(p *wsAutomationPanelState, id string) {
	gw := a.cfg.Gateway
	if gw == nil || p.acting.Peek() != "" {
		return
	}
	name := id
	if e := a.findAutomationNow(id); e != nil {
		name = trimOr(e.Name, e.ID)
	}
	action := l10n.N("send test event")
	p.acting.Set(id)
	p.notice.Set(wsNotice{})
	go func() {
		d, err := gw.TestDelivery(a.ctx, id)
		a.post(func() {
			p.acting.Set("")
			if err != nil {
				p.notice.Set(wsNotice{text: a.failure(action, name, err), isErr: true, at: a.now()})
				return
			}
			p.notice.Set(wsNotice{text: testDeliveryNotice(d.Status), isErr: d.Status == "skipped" || d.Status == "failed", at: a.now()})
			a.loadAutomations(true)
			a.loadDeliveries(id, true)
		})
	}()
}

func (a *App) wsAutomationDelete(p *wsAutomationPanelState, id, name string) {
	gw := a.cfg.Gateway
	if gw == nil || p.acting.Peek() != "" {
		return
	}
	p.acting.Set(id)
	p.notice.Set(wsNotice{})
	go func() {
		err := gw.DeleteAutomation(a.ctx, id)
		a.post(func() {
			p.acting.Set("")
			if err != nil {
				p.notice.Set(wsNotice{text: a.failure(l10n.N("delete"), name, err), isErr: true, at: a.now()})
				return
			}
			if p.selected.Peek() == id {
				p.selected.Set("")
			}
			p.notice.Set(wsNotice{text: L("Deleted “%s”.", name), at: a.now()})
			a.loadAutomations(true)
		})
	}()
}

func (a *App) wsAutomationCreate(p *wsAutomationPanelState) {
	if p.acting.Peek() != "" {
		return
	}
	f := p.form
	name := strings.TrimSpace(f.nameSig.Peek())
	prompt := strings.TrimSpace(f.promptSig.Peek())
	target := strings.TrimSpace(f.targetSig.Peek())
	trigger := f.triggerModeSig.Peek()
	isWebhook := trigger == automations.TriggerModeWebhook
	p.formErr.Set("")
	f.errSig.Set("")
	f.errOnSig.Set("")
	fail := func(msg string) { p.formErr.Set(msg) }
	if name == "" {
		fail(L("Enter an automation name."))
		return
	}
	if prompt == "" {
		fail(L("Enter a prompt for the automation to run."))
		return
	}
	if target == "" {
		fail(L("Choose a session in this workstream."))
		return
	}
	var expr string
	var scheduleErr error
	if !isWebhook {
		ui.Untrack(func() struct{} {
			expr, scheduleErr = f.schedule()
			return struct{}{}
		})
		if scheduleErr != nil {
			f.errSig.Set(scheduleErr.Error())
			f.errOnSig.Set("schedule")
			fail(scheduleErr.Error())
			return
		}
	}
	payloadRegex := f.payloadRegexSig.Peek()
	maxRunsRaw := strings.TrimSpace(f.maxRunsSig.Peek())
	maxRuns := 0
	maxRunsDayRaw := strings.TrimSpace(f.maxRunsDaySig.Peek())
	maxRunsDay := 0
	if isWebhook {
		if payloadRegex != "" {
			if _, err := regexp.Compile(payloadRegex); err != nil {
				fail(L("Payload filter is not a valid regular expression: %s", err))
				return
			}
		}
		if maxRunsRaw != "" {
			n, err := strconv.Atoi(maxRunsRaw)
			if err != nil || n < 1 || n > automations.MaxAllowedRunsPerHour {
				fail(L("Enter a number between 1 and 60, or leave empty for no limit."))
				return
			}
			maxRuns = n
		}
		if maxRunsDayRaw != "" {
			n, err := strconv.Atoi(maxRunsDayRaw)
			if err != nil || n < 1 || n > automations.MaxAllowedRunsPerDay {
				fail(L("Enter a number between 1 and 1000, or leave empty for no limit."))
				return
			}
			maxRunsDay = n
		}
	}
	in := gateway.Automation{
		Name:            name,
		Prompt:          prompt,
		TargetSessionID: target,
		DeliveryMode:    cmp.Or(f.deliveryModeSig.Peek(), automations.DeliveryModeWake),
		OwnedOnly:       isWebhook && f.ownedOnlySig.Peek(),
	}
	if isWebhook {
		in.TriggerMode = automations.TriggerModeWebhook
		in.WebhookProvider = f.providerSig.Peek()
		in.PayloadRegex = payloadRegex
		in.MaxRunsPerHour = maxRuns
		in.MaxRunsPerDay = maxRunsDay
	} else {
		in.Schedule = expr
	}
	gw := a.cfg.Gateway
	if gw == nil {
		fail(L("Could not create: %s", L("not connected")))
		return
	}
	p.acting.Set("create")
	go func() {
		saved, err := gw.SaveAutomation(a.ctx, in)
		a.post(func() {
			p.acting.Set("")
			if err != nil {
				p.formErr.Set(a.failure(l10n.N("create"), name, err))
				return
			}
			a.putAutomation(saved)
			p.formErr.Set("")
			p.creating.Set(false)
			p.selected.Set("")
			p.createdID.Set(saved.ID)
			p.createdName.Set(saved.Name)
			p.createdURL.Set(saved.WebhookURL)
			path := saved.WebhookPath
			if path == "" && saved.TriggerMode == automations.TriggerModeWebhook {
				path = gateway.WebhookPrefix + saved.ID
			}
			p.createdPath.Set(path)
			p.createdSecret.Set(saved.WebhookSecret)
			if saved.WebhookSecret != "" {
				p.notice.Set(wsNotice{text: L("Created. Copy the webhook URL and secret now; the secret will not be shown again."), at: a.now()})
			} else {
				p.notice.Set(wsNotice{text: L("Created. It runs on its schedule, and Run now starts one at once."), at: a.now()})
			}
			a.loadAutomations(true)
		})
	}()
}

// workstreamAutomationsPanel is the Automations tab of a Workstream's side
// panel: list, compact detail, and the in-panel new automation form.
func (a *App) workstreamAutomationsPanel(wsID string) {
	k := a.kit
	st := &a.automations
	st.init()
	p := newWSAutomationPanelState(wsID)
	ui.Current().Post(func() { a.loadAutomations(false) })

	queryMemo := ui.NewMemo(func() string { return strings.ToLower(strings.TrimSpace(p.query.Get())) })
	view := func() string {
		switch {
		case p.creating.Get():
			return "create"
		case p.createdID.Get() != "":
			return "created"
		default:
			return "list"
		}
	}
	wReactive := func() *gateway.Workstream { return a.workstreamReactive(wsID) }
	listOf := func() []gateway.Automation {
		w := wReactive()
		if w == nil {
			return nil
		}
		all := st.listSig.Get()
		out := make([]gateway.Automation, 0, len(all))
		for _, e := range all {
			if automationTargetsWorkstream(e, *w) {
				out = append(out, e)
			}
		}
		slices.SortFunc(out, func(x, y gateway.Automation) int {
			return cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
		})
		return out
	}
	shownList := func() []gateway.Automation {
		list := listOf()
		q := queryMemo.Get()
		status := p.status.Get()
		out := make([]gateway.Automation, 0, len(list))
		for _, e := range list {
			if status == "active" && e.Paused {
				continue
			}
			if status == "paused" && !e.Paused {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(e.Name), q) && !strings.Contains(strings.ToLower(e.ID), q) {
				continue
			}
			out = append(out, e)
		}
		return out
	}

	// Delete confirmation lives in the panel so its detail action can ask.
	ui.DialogBase(p.confirmDelete, func(backdrop, panel ui.Element) {
		id := p.selected.Peek()
		e := a.findAutomationNow(id)
		if e == nil {
			return
		}
		name := trimOr(e.Name, e.ID)
		a.confirmDialogPanel(backdrop, panel, p.confirmDelete, L("Delete “%s”?", name),
			L("It stops running and its folder in Droi’s data is removed. The sessions of its past runs stay."),
			func(onConfirm func()) {
				a.dangerButton(L("Delete"), func() bool { return p.acting.Get() != "" }, onConfirm)
			},
			func() { a.wsAutomationDelete(p, id, name) })
	})

	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.MinWidth(0)).Children(func() {
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(k.Px(10), k.Px(12), k.Px(14), k.Px(12))).Children(func() {
			ui.DynamicOn(view, func(v string) {
				switch v {
				case "create":
					a.wsAutomationCreateView(p)
				case "created":
					a.wsAutomationCreatedView(p)
				default:
					a.wsAutomationListView(p, listOf, shownList)
				}
			})
		})
	})
}

func (a *App) wsAutomationListView(p *wsAutomationPanelState, listOf, shownList func() []gateway.Automation) {
	k, t := a.kit, a.kit.T
	coverage := ui.NewMemoFunc(func() []routerCoverage {
		w := a.workstreamReactive(p.wsID)
		if w == nil {
			return nil
		}
		return workstreamRouterCoverage(*w, a.automations.listSig.Get())
	}, slices.Equal)
	ui.Column().Style(s.Gap(k.Px(8))).Children(func() {
		ui.Show(func() bool { return len(coverage.Get()) > 0 }, func() {
			ui.Column().Style(s.Gap(k.Px(6))).Children(func() {
				ui.For(coverage.Get, func(c routerCoverage) string {
					return c.AutomationID + "\x00" + c.Repo + "\x00" + strconv.FormatBool(c.Paused)
				}, func(initial routerCoverage) {
					a.wsRouterCoverageCard(initial)
				})
			})
		})
		ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
			ui.Row().Style(
				s.Grow(1), s.MinWidth(0), s.Height(k.Px(30)), s.Radius(k.Px(8)),
				s.BorderWidth(1), s.BorderColor(t.Input), s.Background(t.Background),
				s.Align(s.Center), s.PaddingX(k.Px(8)), s.Gap(k.Px(6)),
			).Children(func() {
				k.Icon("search", 14, t.MutedForeground)
				ui.TextInputBase(p.query).Placeholder(L("Search automations…")).Label(L("Search automations")).Style(
					s.Grow(1), s.MinWidth(0), s.Height(k.Px(28)),
					s.FontSize(k.Px(k.Dense(12, 13))), s.TextColor(t.Foreground),
				)
			})
			k.SmallButton(kit.Outline, L("New"), "plus").Label(L("New automation")).Disabled(func() bool {
				return p.acting.Get() != ""
			}).OnClick(func() {
				w := a.findWorkstream(p.wsID)
				if w == nil {
					return
				}
				p.resetForm(*w)
				p.selected.Set("")
				p.creating.Set(true)
			}).Style(s.Height(k.Px(30)), s.NoShrink(true))
		})
		ui.Row().Style(s.Align(s.Center)).Children(func() {
			k.SegmentedWith(L("Status filter"), p.status.Get, func() []kit.Option {
				return []kit.Option{
					{Value: "all", Label: L("All")},
					{Value: "active", Label: L("Active")},
					{Value: "paused", Label: L("Paused")},
				}
			}, func(next string) { p.status.Set(next) })
		})
		ui.DynamicOn(func() string { return p.notice.Get().text }, func(text string) {
			if text == "" {
				return
			}
			n := p.notice.Peek()
			color := t.Success
			icon := "circle-check"
			if n.isErr {
				color, icon = t.DestructiveForeground, "circle-alert"
			}
			ui.Row().Role(ui.RoleStatus).Label(text).Style(
				s.Gap(k.Px(6)), s.Align(s.Start), s.Padding(k.Px(6), k.Px(8)),
				s.Radius(k.Px(8)), s.Background(t.Muted.Alpha(0.5)),
			).Children(func() {
				k.Icon(icon, 14, color)
				kit.TextOf(k, func() string { return p.notice.Get().text }, 12, 18).Style(
					s.TextColor(t.Foreground), s.Grow(1), s.MinWidth(0),
				)
			})
		})
		stateMemo := ui.NewMemo(func() string {
			w := a.workstreamReactive(p.wsID)
			errMsg := a.automations.listErrSig.Get()
			list := listOf()
			switch {
			case w == nil && errMsg == "":
				return "loading"
			case w == nil:
				return "failed"
			case list == nil && errMsg == "":
				return "loading"
			case list == nil:
				return "failed"
			case len(list) == 0:
				return "empty"
			case len(shownList()) == 0:
				return "nomatch"
			default:
				return "list"
			}
		})
		ui.DynamicOn(stateMemo.Get, func(state string) {
			switch state {
			case "loading":
				a.skeletonRows(L("Loading automations"), 2, 36)
			case "failed":
				a.loadFailed(func() string { return L("Automations did not load: %s", a.automations.listErrSig.Get()) }, func() { a.loadAutomations(true) })
			case "empty":
				ui.Column().Style(s.Align(s.Center), s.Gap(k.Px(4)), s.Padding(k.Px(18), k.Px(10))).Children(func() {
					k.Text(L("No automations yet"), k.Dense(12, 13), k.Dense(18, 20)).Role(ui.RoleStatus).Style(s.FontWeight(s.Medium))
					k.Text(L("Create one to deliver webhooks or scheduled runs into this workstream."), k.Dense(11, 12), k.Dense(16, 18)).Style(
						s.TextColor(t.MutedForeground), s.TextAlign(s.Center),
					)
					k.SmallButton(kit.Outline, L("New automation"), "plus").Label(L("New automation")).OnClick(func() {
						if w := a.findWorkstream(p.wsID); w != nil {
							p.resetForm(*w)
							p.selected.Set("")
							p.creating.Set(true)
						}
					}).Style(s.MarginTop(k.Px(4)))
				})
			case "nomatch":
				ui.Column().Style(s.Align(s.Center), s.Padding(k.Px(18), k.Px(10))).Children(func() {
					k.Text(L("No matching automations"), k.Dense(12, 13), k.Dense(18, 20)).Role(ui.RoleStatus).Style(s.FontWeight(s.Medium))
					k.Text(L("Try a different search or status."), k.Dense(11, 12), k.Dense(16, 18)).Style(
						s.TextColor(t.MutedForeground), s.TextAlign(s.Center),
					)
				})
			case "list":
				ui.Column().Role(ui.RoleList).Label(L("Automations")).Style(s.Gap(k.Px(2))).Children(func() {
					ui.For(shownList, func(e gateway.Automation) string { return e.ID }, func(initial gateway.Automation) {
						a.wsAutomationRow(p, initial)
					})
				})
			}
		})
		ui.DynamicOn(func() string { return p.selected.Get() }, func(selected string) {
			if selected == "" {
				return
			}
			ui.Column().Style(s.Gap(k.Px(2)), s.MarginTop(k.Px(4))).Children(func() {
				ui.Box().Style(s.Height(1), s.Background(t.Border))
				a.wsAutomationDetailView(p, selected)
			})
		})
	})
}

func (a *App) wsAutomationRow(p *wsAutomationPanelState, initial gateway.Automation) {
	k, t := a.kit, a.kit.T
	cur := func() gateway.Automation {
		if e := a.findAutomation(initial.ID); e != nil {
			return *e
		}
		return initial
	}
	ui.Row().Style(
		s.Align(s.Center), s.Gap(k.Px(2)), s.Padding(k.Px(2), 0),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border.Alpha(0.6)),
	).Children(func() {
		main := ui.ButtonBase().Key(initial.ID).Role(ui.RoleListItem).
			Label(func() string { return cur().Name }).
			OnClick(func() { a.wsAutomationOpenDetail(p, initial.ID) }).
			Style(
				s.Direction(s.Horizontal), s.Align(s.Center), s.Grow(1), s.MinWidth(0),
				s.Gap(k.Px(8)), s.Padding(k.Px(8), k.Px(6)), s.Radius(k.Px(8)),
				s.Cursor(s.CursorPointer), s.Hover(s.Background(t.Muted.Alpha(0.5))),
			)
		main.Children(func() {
			ui.DynamicOn(func() string {
				if cur().Paused {
					return "paused"
				}
				return "active"
			}, func(state string) {
				if state == "paused" {
					kit.Dot(k.Px(7), t.MutedForeground)
				} else {
					kit.Dot(k.Px(7), t.Success)
				}
			})
			ui.Column().Style(s.Gap(k.Px(1)), s.Grow(1), s.MinWidth(0)).Children(func() {
				kit.TextOf(k, func() string { return trimOr(cur().Name, cur().ID) }, k.Dense(12, 13), k.Dense(17, 19)).Style(
					s.SingleLine(true), s.Shrink(1), s.MinWidth(0), s.FontWeight(s.Medium),
				)
				ui.Row().Style(s.Gap(k.Px(5)), s.Align(s.Center), s.MinWidth(0)).Children(func() {
					kit.TextOf(k, func() string { return wsAutomationSourceLabel(cur()) }, k.Dense(10, 11), 15).Style(
						s.TextColor(t.MutedForeground), s.NoShrink(true),
					)
					ui.Show(func() bool { return wsAutomationDeliveryText(cur()) != "" }, func() {
						kit.TextOf(k, func() string { return "· " + wsAutomationDeliveryText(cur()) }, k.Dense(10, 11), 15).Style(
							s.TextColor(t.MutedForeground), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
						)
					})
				})
			})
		})
		ui.DynamicOn(func() string {
			if cur().Paused {
				return "resume"
			}
			return "pause"
		}, func(action string) {
			if action == "resume" {
				k.IconButton("play", "", 26).
					Label(func() string { return L("Resume %s", trimOr(cur().Name, cur().ID)) }).
					Tooltip(L("Resume")).Disabled(func() bool { return p.acting.Get() != "" }).
					OnClick(func() { a.wsAutomationSetPaused(p, initial.ID, false) })
			} else {
				k.IconButton("pause", "", 26).
					Label(func() string { return L("Pause %s", trimOr(cur().Name, cur().ID)) }).
					Tooltip(L("Pause")).Disabled(func() bool { return p.acting.Get() != "" }).
					OnClick(func() { a.wsAutomationSetPaused(p, initial.ID, true) })
			}
		})
	})
}

func (a *App) wsAutomationDetailView(p *wsAutomationPanelState, id string) {
	k, t := a.kit, a.kit.T
	eptr := a.findAutomationNow(id)
	if eptr == nil {
		ui.Column().Style(s.Gap(k.Px(8))).Children(func() {
			k.SmallButton(kit.Ghost, L("Back"), "arrow-left").OnClick(func() { p.selected.Set("") })
			k.Text(L("This automation is no longer available."), 13, 20).Style(s.TextColor(t.MutedForeground))
		})
		return
	}
	_ = eptr
	w := a.findWorkstream(p.wsID)
	if w == nil {
		w = &gateway.Workstream{ID: p.wsID}
	}
	ui.Column().Style(s.Gap(k.Px(12))).Children(func() {
		ui.Row().Style(s.Gap(k.Px(4)), s.Align(s.Center)).Children(func() {
			k.IconButton("arrow-left", L("Back to automations"), 28).OnClick(func() {
				p.selected.Set("")
				p.notice.Set(wsNotice{})
			})
			kit.TextOf(k, func() string {
				if cur := a.findAutomation(id); cur != nil {
					return trimOr(cur.Name, id)
				}
				return id
			}, k.Dense(13, 14), 20).Style(
				s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontWeight(s.Medium),
			)
			ui.DynamicOn(func() string {
				if cur := a.findAutomation(id); cur != nil && cur.Paused {
					return "paused"
				}
				return "active"
			}, func(state string) {
				if state == "paused" {
					kit.Dot(k.Px(7), t.MutedForeground)
				} else {
					kit.Dot(k.Px(7), t.Success)
				}
			})
		})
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
				if cur := a.findAutomation(id); cur != nil && cur.Paused {
					return "resume"
				}
				return "pause"
			}, func(action string) {
				if action == "resume" {
					k.SmallButton(kit.Outline, L("Resume"), "play").Label(L("Resume")).Disabled(func() bool { return p.acting.Get() != "" }).
						OnClick(func() { a.wsAutomationSetPaused(p, id, false) })
				} else {
					k.SmallButton(kit.Outline, L("Pause"), "pause").Label(L("Pause")).Disabled(func() bool { return p.acting.Get() != "" }).
						OnClick(func() { a.wsAutomationSetPaused(p, id, true) })
				}
			})
			ui.Show(func() bool {
				cur := a.findAutomation(id)
				return cur != nil && cur.TriggerMode == automations.TriggerModeWebhook
			}, func() {
				k.SmallButton(kit.Outline, L("Send test event"), "send").Label(L("Send test event")).Disabled(func() bool { return p.acting.Get() != "" }).
					OnClick(func() { a.wsAutomationTestDelivery(p, id) })
			})
			k.SmallButton(kit.Outline, L("Edit"), "pencil").Label(L("Edit automation")).OnClick(func() {
				a.Go(Route{Name: "automations", Automation: id, Tab: editAutomationTab})
			})
			k.SmallButton(kit.Outline, L("Delete"), "trash").Label(L("Delete automation")).Disabled(func() bool { return p.acting.Get() != "" }).
				OnClick(func() { p.confirmDelete.Set(true) })
		})
		ui.Column().Style(s.Gap(k.Px(7))).Children(func() {
			a.wsAutomationFact(L("Trigger"), func() string {
				cur := a.findAutomation(id)
				if cur == nil {
					return ""
				}
				return wsAutomationSourceLabel(*cur)
			})
			cur := a.findAutomationNow(id)
			target := ""
			if cur != nil {
				target = cur.TargetSessionID
			}
			a.formField(L("Deliver to"), nil, nil, func() {
				current, label, ok := wsAutomationTargetInfo(*w, target)
				if ok && current != "" {
					b := ui.ButtonBase().Role(ui.RoleLink).Label(label).
						OnClick(func() { a.Go(Route{Name: "session", SessionID: current}) }).
						Style(s.Padding(0), s.Height(k.Px(20)), s.AlignSelf(s.Start), s.Cursor(s.CursorPointer))
					b.Children(func() {
						k.Text(label, 13, 20).Style(s.TextColor(t.Tint), s.SingleLine(true))
					})
				} else {
					kit.TextOf(k, func() string { return label }, 13, 20).Style(s.SingleLine(true))
				}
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
			ui.Show(func() bool {
				cur := a.findAutomation(id)
				return cur != nil && cur.TriggerMode == automations.TriggerModeWebhook
			}, func() {
				a.wsAutomationFactWrap(L("Webhook URL"), func() string {
					cur := a.findAutomation(id)
					if cur == nil {
						return ""
					}
					return cmp.Or(cur.WebhookURL, cur.WebhookPath)
				})
				a.formField(L("curl example"), nil, nil, func() {
					snippet := func() string {
						cur := a.findAutomation(id)
						if cur == nil {
							return ""
						}
						s, _ := webhookCurlExample(*cur)
						return s
					}
					help := func() string {
						cur := a.findAutomation(id)
						if cur == nil {
							return ""
						}
						_, h := webhookCurlExample(*cur)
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
			})
			ui.Show(func() bool {
				cur := a.findAutomation(id)
				return cur != nil && cur.PayloadRegex != ""
			}, func() {
				a.wsAutomationFactWrap(L("Payload filter"), func() string {
					cur := a.findAutomation(id)
					if cur == nil {
						return ""
					}
					return cur.PayloadRegex
				})
			})
			ui.Show(func() bool {
				cur := a.findAutomation(id)
				return cur != nil && cur.MaxRunsPerHour > 0
			}, func() {
				a.wsAutomationFact(L("Hourly limit"), func() string {
					cur := a.findAutomation(id)
					if cur == nil {
						return ""
					}
					return strconv.Itoa(cur.MaxRunsPerHour)
				})
			})
			ui.Show(func() bool {
				cur := a.findAutomation(id)
				return cur != nil && cur.MaxRunsPerDay > 0
			}, func() {
				a.wsAutomationFact(L("Daily limit"), func() string {
					cur := a.findAutomation(id)
					if cur == nil {
						return ""
					}
					return strconv.Itoa(cur.MaxRunsPerDay)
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
					if cur == nil || strings.TrimSpace(cur.Prompt) == "" {
						return ""
					}
					return cur.Prompt
				}, 12, 18).Style(s.TextColor(t.Foreground))
			})
		})
		k.SmallButton(kit.Ghost, L("Open in Automations page"), "external-link").OnClick(func() {
			a.Go(Route{Name: "automations", Automation: id})
		}).Style(s.AlignSelf(s.Start))
		a.deliveriesList(id)
	})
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

func (a *App) wsAutomationCreateView(p *wsAutomationPanelState) {
	k, t := a.kit, a.kit.T
	f := p.form
	coveragePresent := ui.NewMemo(func() bool {
		w := a.workstreamReactive(p.wsID)
		if w == nil {
			return false
		}
		return len(workstreamRouterCoverage(*w, a.automations.listSig.Get())) > 0
	})
	ui.Column().Style(s.Gap(k.Px(12))).Children(func() {
		ui.Row().Style(s.Gap(k.Px(4)), s.Align(s.Center)).Children(func() {
			k.IconButton("arrow-left", L("Back to automations"), 28).OnClick(func() {
				p.creating.Set(false)
				p.formErr.Set("")
			})
			k.Text(L("New automation"), k.Dense(13, 14), 20).Style(s.FontWeight(s.Medium))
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
		a.formField(L("Deliver to"), func() string {
			return L("Choose the orchestrator or an active agent of this workstream.")
		}, nil, func() {
			ui.Row().Children(func() {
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
				k.Text(L("After saving, the webhook URL and a one-time secret appear here. Copy the secret then; it will not be shown again."), k.Dense(11, 12), k.Dense(17, 19)).Style(
					s.TextColor(t.MutedForeground),
				)
			} else {
				a.scheduleEditorField(f, nil)
			}
		})
		ui.Row().Style(s.Gap(k.Px(8)), s.Justify(s.End), s.MarginTop(k.Px(4))).Children(func() {
			k.SmallButton(kit.Ghost, L("Cancel"), "").OnClick(func() {
				p.creating.Set(false)
				p.formErr.Set("")
			})
			ui.DynamicOn(func() string {
				if p.acting.Get() == "create" {
					return "creating"
				}
				return "idle"
			}, func(state string) {
				if state == "creating" {
					k.SmallButton(kit.Primary, L("Creating…"), "").Label(L("Create automation")).Disabled(func() bool { return true })
				} else {
					k.SmallButton(kit.Primary, L("Create automation"), "").Label(L("Create automation")).
						Disabled(func() bool { return p.acting.Get() != "" }).
						OnClick(func() { a.wsAutomationCreate(p) })
				}
			})
		})
	})
}

func (a *App) wsAutomationCreatedView(p *wsAutomationPanelState) {
	k, t := a.kit, a.kit.T
	id := p.createdID.Peek()
	e := a.findAutomationNow(id)
	var cold gateway.Automation
	if e != nil {
		cold = *e
	} else {
		cold = gateway.Automation{ID: id, Name: p.createdName.Peek(), WebhookURL: p.createdURL.Peek(), WebhookPath: p.createdPath.Peek()}
	}
	w := a.findWorkstream(p.wsID)
	target := cold.TargetSessionID
	label := target
	if w != nil {
		_, l, _ := wsAutomationTargetInfo(*w, target)
		if l != "" {
			label = l
		}
	}
	secret := p.createdSecret.Peek()
	ui.Column().Style(s.Gap(k.Px(12))).Children(func() {
		ui.Row().Style(s.Gap(k.Px(4)), s.Align(s.Center)).Children(func() {
			k.IconButton("arrow-left", L("Back to automations"), 28).OnClick(func() {
				p.createdID.Set("")
				p.createdSecret.Set("")
				p.createdURL.Set("")
				p.createdPath.Set("")
				p.notice.Set(wsNotice{})
			})
			k.Text(L("Automation created"), k.Dense(13, 14), 20).Style(s.FontWeight(s.Medium))
		})
		ui.DynamicOn(func() string { return p.notice.Get().text }, func(text string) {
			if text == "" {
				return
			}
			ui.Row().Role(ui.RoleStatus).Label(text).Style(
				s.Gap(k.Px(6)), s.Align(s.Start), s.Padding(k.Px(6), k.Px(8)),
				s.Radius(k.Px(8)), s.Background(t.Muted.Alpha(0.5)),
			).Children(func() {
				k.Icon("circle-check", 14, t.Success)
				kit.TextOf(k, func() string { return p.notice.Get().text }, 12, 18).Style(s.Grow(1), s.MinWidth(0))
			})
		})
		ui.Column().Style(s.Gap(k.Px(7))).Children(func() {
			a.wsAutomationFact(L("Name"), func() string { return cold.Name })
			a.wsAutomationFactWrap(L("Deliver to"), func() string { return label })
			a.wsAutomationFact(L("Delivery"), func() string { return deliveryModeLabel(cold.DeliveryMode) })
			ui.Show(func() bool { return cold.OwnedOnly }, func() {
				a.wsAutomationFact(L("Ownership"), func() string { return L("Only this Workstream's PRs and branches") })
			})
			a.wsAutomationFact(L("Trigger"), func() string { return wsAutomationSourceLabel(cold) })
		})
		if cold.TriggerMode == automations.TriggerModeWebhook {
			url := cmp.Or(p.createdURL.Peek(), p.createdPath.Peek())
			ui.Column().Style(s.Gap(k.Px(6))).Children(func() {
				a.sectionTitle(L("Webhook URL"), nil)
				ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Start)).Children(func() {
					kit.TextOf(k, func() string { return cmp.Or(p.createdURL.Get(), p.createdPath.Get()) }, 12, 18).Style(
						s.Font(k.Mono), s.Grow(1), s.MinWidth(0),
					)
					k.IconButton("copy", L("Copy webhook URL"), 26).OnClick(func() {
						if u := cmp.Or(p.createdURL.Peek(), p.createdPath.Peek()); u != "" {
							a.copyToClipboard(u)
							p.notice.Set(wsNotice{text: L("Copied webhook URL."), at: a.now()})
						}
					})
				})
				ui.Show(func() bool { return p.createdURL.Get() == "" }, func() {
					k.Text(L("Turn on Remote Access with a Relay in Settings to get a public URL."), 12, 18).Style(
						s.TextColor(t.MutedForeground),
					)
				})
				ui.Show(func() bool { return url != "" }, func() {
					ui.Show(func() bool { return secret != "" }, func() {
						a.sectionTitle(L("Webhook secret"), nil)
						ui.Column().Style(s.Gap(k.Px(4))).Children(func() {
							k.Text(L("Copy this secret now. It will not be shown again."), 12, 18).Style(
								s.TextColor(t.MutedForeground),
							)
							ui.Row().Style(
								s.Gap(k.Px(6)), s.Align(s.Center), s.Padding(k.Px(6), k.Px(8)),
								s.Radius(k.Px(8)), s.Background(t.Muted.Alpha(0.5)),
							).Children(func() {
								kit.TextOf(k, func() string { return secret }, 12, 18).Style(
									s.Font(k.Mono), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
								)
								k.IconButton("copy", L("Copy webhook secret"), 26).OnClick(func() {
									if sec := p.createdSecret.Peek(); sec != "" {
										a.copyToClipboard(sec)
										p.notice.Set(wsNotice{text: L("Copied webhook secret."), at: a.now()})
									}
								})
							})
						})
					})
				})
			})
		}
		ui.Row().Style(s.Gap(k.Px(8)), s.Wrap(true)).Children(func() {
			k.SmallButton(kit.Primary, L("View automation"), "").Disabled(func() bool { return e == nil }).OnClick(func() {
				a.wsAutomationOpenDetail(p, id)
			})
			k.SmallButton(kit.Outline, L("Open in Automations page"), "external-link").OnClick(func() {
				a.Go(Route{Name: "automations", Automation: id})
			})
		})
	})
}

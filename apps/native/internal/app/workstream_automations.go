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
		label := title + " · " + trimOr(ag.Title, L("Agent"))
		if ag.Unattended {
			label = wsAutomationListenerLabel(ag)
		}
		out = append(out, wsAutomationTarget{ag.SessionID, label})
	}
	return out
}

// wsAutomationListenerLabel is how a read-only listener is named in delivery
// targets, matching the repository router's fallback target picker.
func wsAutomationListenerLabel(ag gateway.WorkstreamAgent) string {
	return L("Listener · %s", trimOr(ag.Title, ag.SessionID))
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
			label := title + " · " + trimOr(ag.Title, L("Agent"))
			if ag.Unattended {
				label = wsAutomationListenerLabel(ag)
			}
			return ag.SessionID, label, ag.SessionID != ""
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

// wsAutomationRowIcon names the icon on an agent row's automation trigger:
// a webhook if any automation is event-driven, else a clock for schedules.
func wsAutomationRowIcon(list []gateway.Automation) string {
	for _, e := range list {
		if e.TriggerMode == automations.TriggerModeWebhook {
			return "webhook"
		}
	}
	return "clock"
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
	detailOpen    *ui.Signal[bool]
	formOpen      *ui.Signal[bool]
	editingID     *ui.Signal[string]
	acting        *ui.Signal[string]
	notice        *ui.Signal[wsNotice]
	confirmDelete *ui.Signal[bool]
	form          *automationForm
	formErr       *ui.Signal[string]

	listenerOpen      *ui.Signal[bool]
	listenerName      *ui.Signal[string]
	listenerPrompt    *ui.Signal[string]
	listenerModel     *ui.Signal[string]
	listenerEffort    *ui.Signal[string]
	listenerModelOpen *ui.Signal[bool]
	listenerPicker    pickerState
	listenerErr       *ui.Signal[string]
	listenerBusy      *ui.Signal[bool]
}

func newWSAutomationPanelState(wsID string) *wsAutomationPanelState {
	f := newAutomationForm(nil)
	f.targetModeSig = ui.NewSignal("existing")
	return &wsAutomationPanelState{
		wsID:              wsID,
		query:             ui.NewSignal(""),
		status:            ui.NewSignal("all"),
		selected:          ui.NewSignal(""),
		detailOpen:        ui.NewSignal(false),
		formOpen:          ui.NewSignal(false),
		editingID:         ui.NewSignal(""),
		acting:            ui.NewSignal(""),
		notice:            ui.NewSignal(wsNotice{}),
		confirmDelete:     ui.NewSignal(false),
		form:              f,
		formErr:           ui.NewSignal(""),
		listenerOpen:      ui.NewSignal(false),
		listenerName:      ui.NewSignal(""),
		listenerPrompt:    ui.NewSignal(""),
		listenerModel:     ui.NewSignal(""),
		listenerEffort:    ui.NewSignal(""),
		listenerModelOpen: ui.NewSignal(false),
		listenerErr:       ui.NewSignal(""),
		listenerBusy:      ui.NewSignal(false),
	}
}

func (p *wsAutomationPanelState) resetListenerForm() {
	p.listenerOpen.Set(false)
	p.listenerName.Set("")
	p.listenerPrompt.Set("")
	p.listenerModel.Set("")
	p.listenerEffort.Set("")
	p.listenerModelOpen.Set(false)
	p.listenerErr.Set("")
	p.listenerBusy.Set(false)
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
	p.resetListenerForm()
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
	p.notice.Set(wsNotice{})
	p.selected.Set(id)
	p.detailOpen.Set(true)
	a.loadDeliveries(id, true)
}

func (a *App) wsAutomationOpenCreate(p *wsAutomationPanelState) {
	w := a.findWorkstream(p.wsID)
	if w == nil {
		return
	}
	p.detailOpen.Set(false)
	p.resetForm(*w)
	p.editingID.Set("")
	p.formOpen.Set(true)
}

func (a *App) wsAutomationOpenEdit(p *wsAutomationPanelState, id string) {
	e := a.findAutomationNow(id)
	if e == nil {
		return
	}
	w := a.findWorkstream(p.wsID)
	if w == nil {
		w = &gateway.Workstream{ID: p.wsID}
	}
	p.detailOpen.Set(false)
	cp := *e
	f := newAutomationForm(&cp)
	f.targetModeSig.Set("existing")
	target := strings.TrimSpace(cp.TargetSessionID)
	if target != "" {
		if current, _, ok := wsAutomationTargetInfo(*w, target); ok && current != "" {
			target = current
		}
	} else if targets := wsAutomationTargets(*w); len(targets) > 0 {
		target = targets[0].id
	}
	f.targetSig.Set(target)
	p.form = f
	p.formErr.Set("")
	p.acting.Set("")
	p.notice.Set(wsNotice{})
	p.resetListenerForm()
	p.editingID.Set(id)
	p.formOpen.Set(true)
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
				p.detailOpen.Set(false)
				p.selected.Set("")
			}
			a.clearFreshAutomationSecret(id)
			p.notice.Set(wsNotice{text: L("Deleted “%s”.", name), at: a.now()})
			a.loadAutomations(true)
		})
	}()
}

func (a *App) wsAutomationSave(p *wsAutomationPanelState) {
	if p.acting.Peek() != "" {
		return
	}
	f := p.form
	editID := p.editingID.Peek()
	existing := a.findAutomationNow(editID)
	if editID != "" && existing == nil {
		p.formErr.Set(L("This automation is no longer available."))
		return
	}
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
	var in gateway.Automation
	if existing != nil {
		in = *existing
	}
	in.Name = name
	in.Prompt = prompt
	in.TargetSessionID = target
	in.DeliveryMode = cmp.Or(f.deliveryModeSig.Peek(), automations.DeliveryModeWake)
	in.OwnedOnly = isWebhook && target != "" && f.ownedOnlySig.Peek()
	in.TriggerMode = ""
	in.Schedule = ""
	in.Timezone = ""
	in.WebhookProvider = ""
	in.WebhookURL = ""
	in.WebhookPath = ""
	in.WebhookSecret = ""
	in.PayloadRegex = ""
	in.MaxRunsPerHour = 0
	in.MaxRunsPerDay = 0
	if isWebhook {
		in.TriggerMode = automations.TriggerModeWebhook
		in.WebhookProvider = f.providerSig.Peek()
		in.PayloadRegex = payloadRegex
		in.MaxRunsPerHour = maxRuns
		in.MaxRunsPerDay = maxRunsDay
	} else {
		in.Schedule = expr
		if existing != nil {
			in.Timezone = existing.Timezone
		}
	}
	gw := a.cfg.Gateway
	if gw == nil {
		fail(L("Could not create: %s", L("not connected")))
		return
	}
	creating := existing == nil
	action := "create"
	verb := l10n.N("create")
	if !creating {
		action = "save"
		verb = l10n.N("save")
	}
	p.acting.Set(action)
	go func() {
		saved, err := gw.SaveAutomation(a.ctx, in)
		a.post(func() {
			p.acting.Set("")
			if err != nil {
				p.formErr.Set(a.failure(verb, name, err))
				return
			}
			a.putAutomation(saved)
			p.formErr.Set("")
			p.formOpen.Set(false)
			p.editingID.Set("")
			p.selected.Set(saved.ID)
			notice := L("Saved.")
			if creating {
				if saved.WebhookSecret != "" {
					notice = L("Created. Copy the webhook URL and secret now; the secret will not be shown again.")
				} else {
					notice = L("Created. It runs on its schedule, and Run now starts one at once.")
				}
			}
			p.notice.Set(wsNotice{text: notice, at: a.now()})
			p.detailOpen.Set(true)
			a.loadAutomations(true)
		})
	}()
}

// workstreamAutomationsPanel is the Automations tab of a Workstream's side
// panel: the list, with detail and create/edit forms in centered dialogs.
func (a *App) workstreamAutomationsPanel(wsID string) {
	k := a.kit
	st := &a.automations
	st.init()
	p := newWSAutomationPanelState(wsID)
	ui.OnCleanup(func() {
		p.detailOpen.Set(false)
		p.formOpen.Set(false)
		p.confirmDelete.Set(false)
		a.clearFreshAutomationSecrets()
	})
	ui.Current().Post(func() { a.loadAutomations(false) })

	queryMemo := ui.NewMemo(func() string { return strings.ToLower(strings.TrimSpace(p.query.Get())) })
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

	ui.Watch(p.detailOpen.Get, func(open, prev bool) {
		if prev && !open {
			if id := p.selected.Peek(); id != "" {
				a.clearFreshAutomationSecret(id)
			}
			p.selected.Set("")
		}
	})

	// Delete confirmation lives here so the detail dialog can ask.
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

	a.wsAutomationDetailDialog(p)
	a.wsAutomationFormDialog(p)

	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.MinWidth(0)).Children(func() {
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(k.Px(10), k.Px(12), k.Px(14), k.Px(12))).Children(func() {
			a.wsAutomationListView(p, listOf, shownList)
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
				a.wsAutomationOpenCreate(p)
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
		ui.Show(func() bool {
			return p.notice.Get().text != "" && !p.detailOpen.Get() && !p.formOpen.Get()
		}, func() {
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
						a.wsAutomationOpenCreate(p)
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

package app

import (
	"cmp"
	"fmt"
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
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

const (
	newRouterTab    = "router"
	manualRepoValue = "__manual__"
)

func isRouteAutomation(e gateway.Automation) bool {
	return e.TargetMode == automations.TargetModeRoute
}

func routeRepoRef(v gateway.RepoRefView) automations.RepoRef {
	return automations.RepoRef{Platform: v.Platform, NativeKey: v.NativeKey, URLSlug: v.URLSlug, Host: v.Host}
}

func normalizedRouteRepo(v gateway.RepoRefView) automations.RepoRef {
	return automations.NormalizeRepoRef(routeRepoRef(v))
}

// routeRepoText is a repository's normalized display form: host/path when
// known, else host/native key, else the strongest available identity.
func routeRepoText(v gateway.RepoRefView) string {
	r := normalizedRouteRepo(v)
	if r.URLSlug != "" {
		return r.URLSlug
	}
	if r.Host != "" && r.NativeKey != "" {
		return r.Host + "/" + r.NativeKey
	}
	return cmp.Or(r.NativeKey, r.Host, r.Platform)
}

type routerRepoOption struct {
	key   string
	label string
	ref   gateway.RepoRefView
}

func (a *App) routerRepoOptions(workstreams []gateway.Workstream) []routerRepoOption {
	var opts []routerRepoOption
	for _, w := range workstreams {
		if w.ArchivedAt != "" {
			continue
		}
		for _, rv := range w.Repositories {
			key := routeRepoText(rv)
			if key == "" {
				continue
			}
			norm := normalizedRouteRepo(rv)
			if slices.ContainsFunc(opts, func(o routerRepoOption) bool {
				return automations.RepoRefsMatch(normalizedRouteRepo(o.ref), norm)
			}) {
				continue
			}
			opts = append(opts, routerRepoOption{key: key, label: key, ref: rv})
		}
	}
	slices.SortFunc(opts, func(x, y routerRepoOption) int {
		return cmp.Or(cmp.Compare(strings.ToLower(x.key), strings.ToLower(y.key)), cmp.Compare(x.key, y.key))
	})
	for i := range opts {
		count := 0
		norm := normalizedRouteRepo(opts[i].ref)
		for _, w := range workstreams {
			if w.ArchivedAt != "" {
				continue
			}
			if slices.ContainsFunc(w.Repositories, func(rv gateway.RepoRefView) bool {
				return automations.RepoRefsMatch(normalizedRouteRepo(rv), norm)
			}) {
				count++
			}
		}
		if count == 1 {
			opts[i].label = L("%s · 1 Workstream", opts[i].key)
		} else if count > 1 {
			opts[i].label = L("%s · %d Workstreams", opts[i].key, count)
		}
	}
	return opts
}

func routerWorkstreams(workstreams []gateway.Workstream) []gateway.Workstream {
	out := make([]gateway.Workstream, 0, len(workstreams))
	for _, w := range workstreams {
		if w.ArchivedAt == "" {
			out = append(out, w)
		}
	}
	slices.SortFunc(out, func(x, y gateway.Workstream) int {
		return cmp.Or(
			cmp.Compare(strings.ToLower(trimOr(x.Title, x.ID)), strings.ToLower(trimOr(y.Title, y.ID))),
			cmp.Compare(x.ID, y.ID),
		)
	})
	return out
}

func routerWorkstreamSelectOptions(workstreams []gateway.Workstream) []kit.Option {
	opts := []kit.Option{{Value: "", Label: L("Choose a Workstream")}}
	for _, w := range workstreams {
		opts = append(opts, kit.Option{Value: w.ID, Label: trimOr(w.Title, w.ID)})
	}
	return opts
}

func findRouterWorkstream(workstreams []gateway.Workstream, id string) *gateway.Workstream {
	for i := range workstreams {
		if workstreams[i].ID == id {
			return &workstreams[i]
		}
	}
	return nil
}

func routerTargetSelectOptions(w *gateway.Workstream, current string) []kit.Option {
	opts := []kit.Option{{Value: "", Label: L("Orchestrator")}}
	if w != nil {
		for _, ag := range w.Agents {
			if ag.SessionID == "" || ag.ArchivedAt != "" || !ag.Unattended {
				continue
			}
			opts = append(opts, kit.Option{Value: ag.SessionID, Label: L("Listener · %s", trimOr(ag.Title, ag.SessionID))})
		}
	}
	if current != "" && !slices.ContainsFunc(opts, func(o kit.Option) bool { return o.Value == current }) {
		opts = append(opts, kit.Option{Value: current, Label: L("Unavailable listener")})
	}
	return opts
}

func routeLifecyclePolicyLabel(mode string) string {
	if mode == automations.DeliveryModeWake {
		return L("Wake the Workstream orchestrator")
	}
	return L("Notice the Workstream orchestrator")
}

func routeMissingOwnerPolicyLabel(mode string) string {
	switch mode {
	case automations.DeliveryModeWake:
		return L("Wake the Workstream orchestrator")
	case automations.RouteMissingOwnerDrop:
		return L("Drop")
	default:
		return L("Notice the Workstream orchestrator")
	}
}

func routeLifecyclePolicyOptions() []kit.Option {
	return []kit.Option{
		{Value: automations.DeliveryModeNotice, Label: routeLifecyclePolicyLabel(automations.DeliveryModeNotice)},
		{Value: automations.DeliveryModeWake, Label: routeLifecyclePolicyLabel(automations.DeliveryModeWake)},
	}
}

func routeMissingOwnerPolicyOptions() []kit.Option {
	return []kit.Option{
		{Value: automations.DeliveryModeNotice, Label: routeMissingOwnerPolicyLabel(automations.DeliveryModeNotice)},
		{Value: automations.DeliveryModeWake, Label: routeMissingOwnerPolicyLabel(automations.DeliveryModeWake)},
		{Value: automations.RouteMissingOwnerDrop, Label: routeMissingOwnerPolicyLabel(automations.RouteMissingOwnerDrop)},
	}
}

func routeRuleModeOptions() []kit.Option {
	return []kit.Option{
		{Value: automations.DeliveryModeNotice, Label: L("Notice")},
		{Value: automations.DeliveryModeWake, Label: L("Wake")},
	}
}

func splitRouteLabels(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if label := strings.TrimSpace(part); label != "" {
			out = append(out, label)
		}
	}
	return out
}

type routeRuleForm struct {
	id           string
	branchSig    *ui.Signal[string]
	labelsSig    *ui.Signal[string]
	titleSig     *ui.Signal[string]
	wsSig        *ui.Signal[string]
	targetSig    *ui.Signal[string]
	modeSig      *ui.Signal[string]
	pathPrefixes []string
}

type routeForm struct {
	nameSig         *ui.Signal[string]
	providerSig     *ui.Signal[string]
	repoPickSig     *ui.Signal[string]
	repoURLSig      *ui.Signal[string]
	lifecycleSig    *ui.Signal[string]
	missingOwnerSig *ui.Signal[string]
	promptSig       *ui.Signal[string]
	maxRunsSig      *ui.Signal[string]
	maxRunsDaySig   *ui.Signal[string]
	errSig          *ui.Signal[string]
	repoManualSig   *ui.Signal[bool]
	fallbackOpenSig *ui.Signal[bool]
	limitsOpenSig   *ui.Signal[bool]
	rulesSig        *ui.Signal[[]*routeRuleForm]
	nextRule        int
}

func (a *App) newRouteForm(e *gateway.Automation) *routeForm {
	name, provider, repoURL := "", automations.WebhookProviderGit, ""
	lifecycle, missingOwner, prompt := automations.DeliveryModeNotice, automations.DeliveryModeNotice, ""
	maxRuns, maxDay, limitsOpen := "", "", false
	var rules []*routeRuleForm
	if e != nil && e.Route != nil {
		name = e.Name
		provider = cmp.Or(e.WebhookProvider, automations.WebhookProviderGit)
		repoURL = routeRepoText(e.Route.Repo)
		lifecycle = cmp.Or(e.Route.LifecycleMode, automations.DeliveryModeNotice)
		missingOwner = cmp.Or(e.Route.MissingOwnerMode, automations.DeliveryModeNotice)
		prompt = e.Prompt
		if e.MaxRunsPerHour > 0 {
			maxRuns, limitsOpen = strconv.Itoa(e.MaxRunsPerHour), true
		}
		if e.MaxRunsPerDay > 0 {
			maxDay, limitsOpen = strconv.Itoa(e.MaxRunsPerDay), true
		}
	}
	f := &routeForm{
		nameSig:         ui.NewSignal(name),
		providerSig:     ui.NewSignal(provider),
		repoPickSig:     ui.NewSignal(manualRepoValue),
		repoURLSig:      ui.NewSignal(repoURL),
		lifecycleSig:    ui.NewSignal(lifecycle),
		missingOwnerSig: ui.NewSignal(missingOwner),
		promptSig:       ui.NewSignal(prompt),
		maxRunsSig:      ui.NewSignal(maxRuns),
		maxRunsDaySig:   ui.NewSignal(maxDay),
		errSig:          ui.NewSignal(""),
		repoManualSig:   ui.NewSignal(true),
		fallbackOpenSig: ui.NewSignal(false),
		limitsOpenSig:   ui.NewSignal(limitsOpen),
	}
	if e != nil && e.Route != nil {
		for _, rule := range e.Route.Fallback {
			id := rule.ID
			if id == "" || slices.ContainsFunc(rules, func(r *routeRuleForm) bool { return r.id == id }) {
				id = f.newRuleID(rules)
			}
			rules = append(rules, &routeRuleForm{
				id:           id,
				branchSig:    ui.NewSignal(rule.BranchPrefix),
				labelsSig:    ui.NewSignal(strings.Join(rule.Labels, ", ")),
				titleSig:     ui.NewSignal(rule.TitleRegex),
				wsSig:        ui.NewSignal(rule.WorkstreamID),
				targetSig:    ui.NewSignal(rule.AgentSessionID),
				modeSig:      ui.NewSignal(cmp.Or(rule.Mode, automations.DeliveryModeNotice)),
				pathPrefixes: append([]string(nil), rule.PathPrefixes...),
			})
		}
	}
	f.rulesSig = ui.NewSignalFunc[[]*routeRuleForm](rules, nil)
	f.fallbackOpenSig = ui.NewSignal(len(rules) > 0)
	return f
}

func (f *routeForm) newRuleID(rules []*routeRuleForm) string {
	for {
		f.nextRule++
		id := fmt.Sprintf("r%d", f.nextRule)
		if !slices.ContainsFunc(rules, func(r *routeRuleForm) bool { return r.id == id }) {
			return id
		}
	}
}

func (f *routeForm) addRule() {
	rules := f.rulesSig.Peek()
	if len(rules) >= automations.MaxFallbackRules {
		return
	}
	r := &routeRuleForm{
		id:        f.newRuleID(rules),
		branchSig: ui.NewSignal(""),
		labelsSig: ui.NewSignal(""),
		titleSig:  ui.NewSignal(""),
		wsSig:     ui.NewSignal(""),
		targetSig: ui.NewSignal(""),
		modeSig:   ui.NewSignal(automations.DeliveryModeNotice),
	}
	next := append(append([]*routeRuleForm(nil), rules...), r)
	f.rulesSig.Set(next)
}

func (f *routeForm) removeRule(id string) {
	rules := f.rulesSig.Peek()
	next := make([]*routeRuleForm, 0, len(rules))
	for _, r := range rules {
		if r.id != id {
			next = append(next, r)
		}
	}
	f.rulesSig.Set(next)
}

func (a *App) routeRepoForForm(f *routeForm, initial *gateway.Automation) gateway.RepoRefView {
	raw := strings.TrimSpace(f.repoURLSig.Peek())
	if raw == "" {
		return gateway.RepoRefView{}
	}
	candidate := gateway.RepoRefView{URLSlug: raw}
	if initial != nil && initial.Route != nil && routeRepoText(initial.Route.Repo) == routeRepoText(candidate) {
		return initial.Route.Repo
	}
	for _, opt := range a.routerRepoOptions(a.automations.targetsSig.Peek()) {
		if opt.key == raw || routeRepoText(opt.ref) == routeRepoText(candidate) {
			return opt.ref
		}
	}
	return candidate
}

func (a *App) routerDuplicate(candidate gateway.RepoRefView, selfID string) *gateway.Automation {
	c := normalizedRouteRepo(candidate)
	list := a.automations.listSig.Peek()
	for i := range list {
		e := list[i]
		if e.ID == selfID || !isRouteAutomation(e) || e.Route == nil {
			continue
		}
		if automations.RepoRefsMatch(c, normalizedRouteRepo(e.Route.Repo)) {
			return &list[i]
		}
	}
	return nil
}

func (a *App) routerDisclosure(label string, open *ui.Signal[bool]) {
	k, t := a.kit, a.kit.T
	b := ui.ButtonBase().Label(label).Expanded(open).OnClick(func() {
		open.Set(!open.Peek())
	}).Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.AlignSelf(s.Start),
		s.Height(k.Px(24)), s.Gap(k.Px(4)), s.PaddingX(k.Px(6)),
		s.Radius(k.Px(8)), s.Cursor(s.CursorPointer), s.TextColor(t.MutedForeground),
		s.Hover(s.TextColor(t.Foreground)),
	)
	b.Children(func() {
		kit.TextOf(k, label, 12, 16).Style(s.FontWeight(s.Medium))
		k.Icon("chevron-right", 12, s.Color{}).Style(s.Rotate(func() float32 {
			if open.Get() {
				return 90
			}
			return 0
		}))
	})
}

func (a *App) routerCompactField(label string, body func()) {
	k, t := a.kit, a.kit.T
	ui.Column().Style(s.Grow(1), s.MinWidth(k.Px(0)), s.Gap(k.Px(4))).Children(func() {
		k.Text(label, k.Dense(10, 11), k.Dense(14, 16)).Style(
			s.TextColor(t.MutedForeground), s.SingleLine(true),
		)
		body()
	})
}

func (a *App) routerEditor(id string) {
	k, t := a.kit, a.kit.T
	st := &a.automations
	st.init()
	st.formGen++
	var initial *gateway.Automation
	if id != "" {
		if found := a.findAutomationNow(id); found != nil {
			cp := *found
			initial = &cp
		}
	}
	f := a.newRouteForm(initial)
	ui.Current().Post(func() { a.loadTargetSessions() })

	crumbs, title := []crumb{allAutomations(), staticCrumb(L("New repository router"), "", Route{})}, L("New repository router")
	back := Route{Name: "automations"}
	if initial != nil {
		back = Route{Name: "automations", Automation: initial.ID}
		name := trimOr(initial.Name, initial.ID)
		crumbs = []crumb{allAutomations(), staticCrumb(name, name, back), staticCrumb(L("Edit"), "", Route{})}
		title = L("Edit repository router")
	}
	busy := func() bool { return st.actingSig.Get() != "" }
	a.automationHeader(crumbs, func() string { return title }, nil, func() {
		k.SmallButton(kit.Ghost, L("Cancel"), "").OnClick(func() { a.Go(back) })
		label, busyLabel, action := L("Save changes"), L("Saving…"), "save"
		if initial == nil {
			label, busyLabel, action = L("Create router"), L("Creating…"), "create"
		}
		saving := ui.NewMemo(func() bool { return st.actingSig.Get() == action })
		ui.Show(saving, func() {
			k.SmallButton(kit.Primary, busyLabel, "").Label(label).Disabled(busy).OnClick(func() {
				a.saveRouter(initial, f)
			})
		}, func() {
			k.SmallButton(kit.Primary, label, "").Label(label).Disabled(busy).OnClick(func() {
				a.saveRouter(initial, f)
			})
		})
	})
	a.automationNotice()
	ui.DynamicOn(func() string { return f.errSig.Get() }, func(msg string) {
		if msg == "" {
			return
		}
		ui.Row().Role(ui.RoleStatus).Label(msg).Style(
			s.Gap(k.Px(6)), s.Align(s.Start), s.Padding(k.Px(6), k.Px(8)),
			s.Radius(k.Px(8)), s.Background(t.Destructive.Alpha(0.08)),
		).Children(func() {
			k.Icon("circle-alert", 14, t.DestructiveForeground)
			kit.TextOf(k, func() string { return f.errSig.Get() }, 12, 18).Style(
				s.TextColor(t.DestructiveForeground), s.Grow(1), s.MinWidth(0),
			)
		})
	})

	ui.Column().Role(ui.RoleGroup).Label(title).Style(s.Gap(k.Px(16))).Children(func() {
		ui.DynamicOn(func() string { return routerTargetsSignature(st.targetsSig.Get()) }, func(string) {
			allWS := st.targetsSig.Peek()
			repos := a.routerRepoOptions(allWS)
			workstreams := routerWorkstreams(allWS)
			a.formField(L("Name"), nil, nil, func() {
				k.Field(f.nameSig, L("Router name"), L("Monorepo PR router"), false, false)
			})
			a.formField(L("Webhook provider"), func() string {
				return L("The provider verifies each request's signature or token before parsing its event.")
			}, nil, func() {
				k.FieldSelectWith(L("Webhook provider"), f.providerSig.Get, func() []kit.Option {
					return webhookProviderSelectOptions(f.providerSig.Get())
				}, nil, func(next string) { f.providerSig.Set(next) })
			})
			a.formField(L("Target repository"), func() string {
				return L("Pick a repository found in your Workstreams, or paste its URL; the Host normalizes it.")
			}, nil, func() {
				if len(repos) > 0 {
					k.FieldSelectWith(L("Detected repository"), f.repoPickSig.Get, func() []kit.Option {
						opts := []kit.Option{{Value: manualRepoValue, Label: L("Enter a repository URL…")}}
						for _, repo := range repos {
							opts = append(opts, kit.Option{Value: repo.key, Label: repo.label})
						}
						return opts
					}, nil, func(next string) {
						prev := f.repoPickSig.Peek()
						f.repoPickSig.Set(next)
						if next == manualRepoValue {
							if prev != manualRepoValue {
								f.repoURLSig.Set("")
							}
							f.repoManualSig.Set(true)
							return
						}
						f.repoManualSig.Set(false)
						f.repoURLSig.Set(next)
					}).Style(s.Width(s.Fill))
				}
				ui.Show(func() bool { return f.repoManualSig.Get() || len(repos) == 0 }, func() {
					k.Field(f.repoURLSig, L("Repository URL"), "https://github.com/example/monorepo", true, false)
				})
			})
			a.formField(L("Event delivery"), nil, nil, func() {
				ui.Row().Style(s.Gap(k.Px(12)), s.Align(s.Start)).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						a.formField(L("Merged / closed"), func() string {
							return L("Sent to the Workstream orchestrator.")
						}, nil, func() {
							k.FieldSelectWith(L("Merged / closed"), f.lifecycleSig.Get, routeLifecyclePolicyOptions, nil, func(next string) {
								f.lifecycleSig.Set(next)
							})
						})
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						a.formField(L("No active PR owner"), func() string {
							return L("Sent to the Workstream orchestrator, or dropped.")
						}, nil, func() {
							k.FieldSelectWith(L("No active PR owner"), f.missingOwnerSig.Get, routeMissingOwnerPolicyOptions, nil, func(next string) {
								f.missingOwnerSig.Set(next)
							})
						})
					})
				})
			})

			ui.Column().Style(s.Gap(k.Px(8))).Children(func() {
				ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Center)).Children(func() {
					a.routerDisclosure(L("Fallback rules"), f.fallbackOpenSig)
					kit.TextOf(k, func() string { return fmt.Sprintf("%d/%d", len(f.rulesSig.Get()), automations.MaxFallbackRules) }, 12, 16).Style(
						s.TextColor(t.MutedForeground), s.FontFeatures("tnum"), s.SingleLine(true),
					)
				})
				ui.Show(func() bool { return f.fallbackOpenSig.Get() }, func() {
					ui.Column().Style(
						s.Gap(k.Px(10)), s.Padding(k.Px(10), k.Px(12)), s.Radius(k.Px(10)),
						s.BorderWidth(1), s.BorderColor(t.Border), s.Background(t.Muted.Alpha(0.3)),
					).Children(func() {
						kit.TextOf(k, func() string {
							if len(f.rulesSig.Get()) == 0 {
								return L("Unmatched events are dropped without waking a model.")
							}
							return L("Rules run in order; all conditions in a rule must match.")
						}, 12, 18).Style(s.TextColor(t.MutedForeground))
						ui.For(f.rulesSig, func(r *routeRuleForm) string { return r.id }, func(initialRule *routeRuleForm) {
							rule := initialRule
							ui.Column().Style(s.Gap(k.Px(8)), s.PaddingBottom(k.Px(10)), s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border.Alpha(0.6))).Children(func() {
								ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Center)).Children(func() {
									kit.TextOf(k, func() string {
										idx := slices.IndexFunc(f.rulesSig.Get(), func(r *routeRuleForm) bool { return r.id == rule.id })
										if idx < 0 {
											idx = 0
										}
										return L("Rule %d", idx+1)
									}, 12, 16).Style(s.FontWeight(s.Medium))
									ui.Spacer()
									k.IconButton("trash", L("Remove rule"), 24).Label(func() string {
										idx := slices.IndexFunc(f.rulesSig.Get(), func(r *routeRuleForm) bool { return r.id == rule.id })
										if idx < 0 {
											idx = 0
										}
										return L("Remove rule %d", idx+1)
									}).OnClick(func() { f.removeRule(rule.id) })
								})
								ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Start)).Children(func() {
									a.routerCompactField(L("Branch starts with"), func() {
										k.Field(rule.branchSig, L("Branch starts with"), "feature/", true, false)
									})
									a.routerCompactField(L("Has label"), func() {
										k.Field(rule.labelsSig, L("Has label"), "bug, priority", false, false)
									})
									a.routerCompactField(L("Title matches"), func() {
										k.Field(rule.titleSig, L("Title matches"), "^(fix|feat):", true, false)
									})
								})
								ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Start)).Children(func() {
									a.routerCompactField(L("Workstream"), func() {
										k.FieldSelectWith(L("Workstream"), rule.wsSig.Get, func() []kit.Option {
											return routerWorkstreamSelectOptions(workstreams)
										}, nil, func(next string) {
											rule.wsSig.Set(next)
											rule.targetSig.Set("")
											rule.modeSig.Set(automations.DeliveryModeNotice)
										})
									})
									a.routerCompactField(L("Target"), func() {
										k.FieldSelectWith(L("Target"), rule.targetSig.Get, func() []kit.Option {
											return routerTargetSelectOptions(findRouterWorkstream(workstreams, rule.wsSig.Get()), rule.targetSig.Get())
										}, nil, func(next string) {
											rule.targetSig.Set(next)
											if next != "" {
												rule.modeSig.Set(automations.DeliveryModeWake)
											}
										})
									})
									a.routerCompactField(L("Mode"), func() {
										k.FieldSelectWith(L("Mode"), rule.modeSig.Get, routeRuleModeOptions, nil, func(next string) {
											rule.modeSig.Set(next)
										})
									})
								})
							})
						})
						ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Center)).Children(func() {
							ui.DynamicOn(func() string {
								return fmt.Sprintf("%t:%d", len(f.rulesSig.Get()) < automations.MaxFallbackRules, len(f.rulesSig.Get()))
							}, func(string) {
								if len(f.rulesSig.Peek()) >= automations.MaxFallbackRules {
									k.SmallButton(kit.Outline, L("Add rule"), "plus").Label(L("Add rule")).Disabled(func() bool { return true })
								} else {
									k.SmallButton(kit.Outline, L("Add rule"), "plus").Label(L("Add rule")).OnClick(func() { f.addRule() })
								}
							})
						})
					})
				})
			})

			a.formField(L("Instructions for wakes"), func() string {
				return L("Optional instruction appended to each wake message. Notices do not include it.")
			}, nil, func() {
				ui.Row().Style(
					s.Radius(k.Px(10)), s.BorderWidth(1), s.BorderColor(t.Border), s.Background(t.Background),
				).Children(func() {
					k.TextArea(f.promptSig, L("Instructions for wakes"), L("Triage the event and report what needs action."),
						kit.AreaStyle{Pad: [4]float32{8, 12, 8, 12}, Size: 13, Line: 19, MinLines: 3, Color: t.Foreground})
				})
			})

			ui.Column().Style(s.Gap(k.Px(8))).Children(func() {
				a.routerDisclosure(L("Max runs per hour/day"), f.limitsOpenSig)
				ui.Show(func() bool { return f.limitsOpenSig.Get() }, func() {
					ui.Column().Style(
						s.Gap(k.Px(10)), s.Padding(k.Px(10), k.Px(12)), s.Radius(k.Px(10)),
						s.BorderWidth(1), s.BorderColor(t.Border), s.Background(t.Muted.Alpha(0.3)),
					).Children(func() {
						a.formField(L("Max runs per hour"), func() string {
							return L("Per Workstream. Enter 1 to 60, or leave empty for no limit.")
						}, nil, func() {
							k.Field(f.maxRunsSig, L("Max runs per hour"), L("No limit"), true, false)
						})
						a.formField(L("Max runs per day"), func() string {
							return L("Per Workstream. Enter 1 to 1000, or leave empty for no limit.")
						}, nil, func() {
							k.Field(f.maxRunsDaySig, L("Max runs per day"), L("No limit"), true, false)
						})
					})
				})
			})
		})
	})
}

func routerTargetsSignature(wsList []gateway.Workstream) string {
	var b strings.Builder
	for _, w := range wsList {
		fmt.Fprintf(&b, "w:%s|%s|%s|%s;", w.ID, w.Title, w.ArchivedAt, w.OrchestratorID)
		for _, ag := range w.Agents {
			fmt.Fprintf(&b, "a:%s|%s|%s|%t;", ag.SessionID, ag.Title, ag.ArchivedAt, ag.Unattended)
		}
		for _, rv := range w.Repositories {
			fmt.Fprintf(&b, "r:%s|%s|%s|%s;", rv.Platform, rv.NativeKey, rv.URLSlug, rv.Host)
		}
	}
	return b.String()
}

func (a *App) saveRouter(initial *gateway.Automation, f *routeForm) {
	st := &a.automations
	st.init()
	if st.actingSig.Peek() != "" {
		return
	}
	f.errSig.Set("")
	name := strings.TrimSpace(f.nameSig.Peek())
	if name == "" {
		f.errSig.Set(L("Enter a router name."))
		return
	}
	if strings.TrimSpace(f.repoURLSig.Peek()) == "" {
		f.errSig.Set(L("Choose a repository or enter its URL."))
		return
	}
	maxRuns, maxDay := 0, 0
	if raw := strings.TrimSpace(f.maxRunsSig.Peek()); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > automations.MaxAllowedRunsPerHour {
			f.errSig.Set(L("Enter a number between 1 and 60, or leave empty for no limit."))
			return
		}
		maxRuns = n
	}
	if raw := strings.TrimSpace(f.maxRunsDaySig.Peek()); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > automations.MaxAllowedRunsPerDay {
			f.errSig.Set(L("Enter a number between 1 and 1000, or leave empty for no limit."))
			return
		}
		maxDay = n
	}
	var fallback []gateway.RouteFallbackRule
	for _, r := range f.rulesSig.Peek() {
		branch := strings.TrimSpace(r.branchSig.Peek())
		labels := splitRouteLabels(r.labelsSig.Peek())
		title := strings.TrimSpace(r.titleSig.Peek())
		ws := strings.TrimSpace(r.wsSig.Peek())
		target := strings.TrimSpace(r.targetSig.Peek())
		mode := cmp.Or(r.modeSig.Peek(), automations.DeliveryModeNotice)
		if branch == "" && len(labels) == 0 && title == "" && len(r.pathPrefixes) == 0 {
			f.errSig.Set(L("Each fallback rule needs at least one condition."))
			return
		}
		if ws == "" {
			f.errSig.Set(L("Choose a Workstream for each fallback rule."))
			return
		}
		if title != "" {
			if _, err := regexp.Compile(title); err != nil {
				f.errSig.Set(L("Title regex is not a valid regular expression: %s", err))
				return
			}
		}
		fallback = append(fallback, gateway.RouteFallbackRule{
			ID: r.id, BranchPrefix: branch, Labels: labels, TitleRegex: title,
			PathPrefixes: append([]string(nil), r.pathPrefixes...),
			WorkstreamID: ws, AgentSessionID: target, Mode: mode,
		})
	}
	repo := a.routeRepoForForm(f, initial)
	selfID := ""
	if initial != nil {
		selfID = initial.ID
	}
	if other := a.routerDuplicate(repo, selfID); other != nil {
		f.errSig.Set(L("A repository router for this repository already exists: %s", trimOr(other.Name, other.ID)))
		return
	}
	in := gateway.Automation{
		Name:            name,
		Prompt:          strings.TrimSpace(f.promptSig.Peek()),
		TriggerMode:     automations.TriggerModeWebhook,
		WebhookProvider: cmp.Or(strings.TrimSpace(f.providerSig.Peek()), automations.WebhookProviderGit),
		TargetMode:      automations.TargetModeRoute,
		Route: &gateway.RouteConfig{
			Repo:             repo,
			LifecycleMode:    cmp.Or(f.lifecycleSig.Peek(), automations.DeliveryModeNotice),
			MissingOwnerMode: cmp.Or(f.missingOwnerSig.Peek(), automations.DeliveryModeNotice),
			Fallback:         fallback,
		},
		MaxRunsPerHour: maxRuns,
		MaxRunsPerDay:  maxDay,
	}
	if initial != nil {
		in.ID, in.Paused, in.PayloadRegex = initial.ID, initial.Paused, initial.PayloadRegex
	}
	gw := a.cfg.Gateway
	if gw == nil {
		f.errSig.Set(L("Could not %s: %s", l10n.T(l10n.N("create")), L("not connected")))
		return
	}
	formGen := st.formGen
	wasRoute := a.Route()
	var saved gateway.Automation
	save := func() (err error) {
		saved, err = gw.SaveAutomation(a.ctx, in)
		return err
	}
	opened := func() {
		a.putAutomation(saved)
		if a.Route() == wasRoute && st.formGen == formGen {
			a.Go(Route{Name: "automations", Automation: saved.ID})
		}
	}
	if initial != nil {
		a.act(initial.ID, l10n.N("save"), L("Saved."), save, opened)
		return
	}
	a.act("", l10n.N("create"), L("Created. Copy the webhook URL and secret below to connect your repository webhook."), save, opened)
}

func (a *App) routerDetailView(id string) {
	k, t := a.kit, a.kit.T
	st := &a.automations
	st.init()
	ui.Current().Post(func() { a.loadDeliveries(id, false) })
	cur := func() gateway.Automation {
		if e := a.findAutomation(id); e != nil {
			return *e
		}
		return gateway.Automation{ID: id}
	}
	name := func() string {
		e := cur()
		return trimOr(e.Name, e.ID)
	}
	busy := func() bool { return st.actingSig.Get() != "" }
	status := func() string { return automationStatus(cur()) }
	freshSecret := func() string { return st.freshSecretSig.Get()[id] }
	freshSecretNow := func() string { return st.freshSecretSig.Peek()[id] }

	a.automationHeader([]crumb{allAutomations(), {label: name}}, name, func() {
		k.StatusPillWith(
			func() bool { return status() == "active" },
			func() string { return automations.StatusLabel(status()) },
		)
	}, func() {
		k.SmallButton(kit.Outline, L("Send test event"), "send").Label(L("Send test event")).Disabled(busy).OnClick(func() {
			a.testAutomation(id)
		})
		k.SmallButton(kit.Outline, L("Edit"), "pencil").Label(L("Edit repository router")).Disabled(busy).OnClick(func() {
			a.Go(Route{Name: "automations", Automation: id, Tab: editAutomationTab})
		})
		more := k.IconButton("ellipsis", L("More actions"), 32).Expanded(st.menuOpenSig).Disabled(busy).OnClick(func() {
			st.menuOpenSig.Set(!st.menuOpenSig.Peek())
		})
		k.MenuPopup(more, st.menuOpenSig, true, L("More actions"), func() {
			ui.Show(func() bool { return cur().Paused }, func() {
				k.MenuItem(st.menuOpenSig, "play", L("Resume"), func() { a.setPaused(id, false) })
			}, func() {
				k.MenuItem(st.menuOpenSig, "pause", L("Pause"), func() { a.setPaused(id, true) })
			})
			k.MenuItem(st.menuOpenSig, "trash", L("Delete…"), func() { st.confirmDeleteSig.Set(true) })
		})
	})
	a.automationNotice()
	ui.Show(func() bool { return cur().Invalid != "" }, func() {
		ui.Row().Role(ui.RoleStatus).Label(func() string { return cur().Invalid }).Style(s.Gap(k.Px(8)), s.Align(s.Start)).Children(func() {
			k.Icon("circle-alert", 14, t.DestructiveForeground).Style(s.MarginTop(k.Px(3)))
			kit.TextOf(k, func() string { return cur().Invalid }, 13, 20).Style(s.TextColor(t.DestructiveForeground), s.Grow(1), s.MinWidth(0))
		})
	})
	ui.Show(func() bool { e := cur(); return e.Paused && e.PausedReason != "" }, func() {
		ui.Row().Role(ui.RoleStatus).Label(func() string { return pausedReasonLabel(cur().PausedReason) }).Style(
			s.Gap(k.Px(8)), s.Align(s.Start), s.Padding(k.Px(6), k.Px(8)),
			s.Radius(k.Px(8)), s.Background(t.Muted.Alpha(0.5)),
		).Children(func() {
			k.Icon("circle-pause", 14, t.MutedForeground).Style(s.MarginTop(k.Px(3)))
			kit.TextOf(k, func() string { return pausedReasonLabel(cur().PausedReason) }, 12, 18).Style(s.TextColor(t.MutedForeground), s.Grow(1), s.MinWidth(0))
		})
	})

	ui.Column().Role(ui.RoleGroup).Label(L("Details")).Style(s.Gap(k.Px(8))).Children(func() {
		a.fact(L("Target repository"), func() {
			kit.TextOf(k, func() string {
				if e := cur(); e.Route != nil {
					return routeRepoText(e.Route.Repo)
				}
				return ""
			}, 12, 20).Style(s.Font(k.Mono), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
		})
		a.fact(L("Webhook provider"), func() {
			kit.TextOf(k, func() string { return webhookProviderLabel(cur().WebhookProvider) }, 13, 20).Style(s.SingleLine(true))
		})
		a.fact(L("Merged / closed"), func() {
			kit.TextOf(k, func() string {
				if e := cur(); e.Route != nil {
					return routeLifecyclePolicyLabel(e.Route.LifecycleMode)
				}
				return ""
			}, 13, 20).Style(s.SingleLine(true))
		})
		a.fact(L("No active PR owner"), func() {
			kit.TextOf(k, func() string {
				if e := cur(); e.Route != nil {
					return routeMissingOwnerPolicyLabel(e.Route.MissingOwnerMode)
				}
				return ""
			}, 13, 20).Style(s.SingleLine(true))
		})
		a.fact(L("Fallback rules"), func() {
			kit.TextOf(k, func() string {
				if e := cur(); e.Route != nil {
					return strconv.Itoa(len(e.Route.Fallback))
				}
				return "0"
			}, 13, 20).Style(s.FontFeatures("tnum"), s.SingleLine(true))
		})
		ui.Show(func() bool { return cur().MaxRunsPerHour > 0 }, func() {
			a.fact(L("Hourly limit per Workstream"), func() {
				kit.TextOf(k, func() string { return strconv.Itoa(cur().MaxRunsPerHour) }, 13, 20).Style(s.FontFeatures("tnum"), s.SingleLine(true))
			})
		})
		ui.Show(func() bool { return cur().MaxRunsPerDay > 0 }, func() {
			a.fact(L("Daily limit per Workstream"), func() {
				kit.TextOf(k, func() string { return strconv.Itoa(cur().MaxRunsPerDay) }, 13, 20).Style(s.FontFeatures("tnum"), s.SingleLine(true))
			})
		})
		a.fact(L("Webhook URL"), func() {
			endpoint := func() string {
				e := cur()
				if e.WebhookURL != "" {
					return e.WebhookURL
				}
				return e.WebhookPath
			}
			kit.TextOf(k, endpoint, 12, 20).Style(s.Font(k.Mono), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
			k.IconButton("copy", L("Copy webhook URL"), 24).OnClick(func() {
				if u := endpoint(); u != "" {
					a.copyToClipboard(u)
					st.noticeSig.Set(automationNoticeState{text: L("Copied webhook URL."), at: a.cfg.Now()})
				}
			})
		})
		ui.Show(func() bool { return cur().WebhookURL == "" }, func() {
			a.fact("", func() {
				k.Text(L("Turn on Remote Access with a Relay in Settings to get a public URL for GitHub or Codeup."), 12, 18).Style(
					s.TextColor(t.MutedForeground), s.Shrink(1), s.MinWidth(0),
				)
			})
		})
		a.fact(L("Secret"), func() {
			ui.Show(func() bool { return freshSecret() != "" }, func() {
				ui.Column().Style(s.Gap(k.Px(4)), s.Grow(1), s.MinWidth(0)).Children(func() {
					k.Text(L("Copy this secret now. It will not be shown again."), 12, 18).Style(
						s.TextColor(t.MutedForeground), s.Shrink(1), s.MinWidth(0),
					)
					ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Center)).Children(func() {
						kit.TextOf(k, freshSecret, 12, 20).Style(s.Font(k.Mono), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
						k.IconButton("copy", L("Copy webhook secret"), 24).Disabled(busy).OnClick(func() {
							if sec := freshSecretNow(); sec != "" {
								a.copyToClipboard(sec)
								st.noticeSig.Set(automationNoticeState{text: L("Copied webhook secret."), at: a.cfg.Now()})
							}
						})
					})
				})
			}, func() {
				k.Text(L("Secret is hidden. Rotate to get a new one."), 12, 18).Style(
					s.TextColor(t.MutedForeground), s.Grow(1), s.MinWidth(0),
				)
			})
			k.SmallButton(kit.Outline, L("Rotate"), "refresh-cw").Label(L("Rotate webhook secret")).Disabled(busy).OnClick(func() {
				a.rotateWebhookSecret(id)
			})
		})
	})
	ui.Show(func() bool { return strings.TrimSpace(cur().Prompt) != "" }, func() {
		ui.Column().Style(s.Gap(k.Px(8))).Children(func() {
			a.sectionTitle(L("Instructions for wakes"), nil)
			ui.Column().Style(
				s.Padding(k.Px(10), k.Px(12)), s.Radius(k.Px(8)), s.Background(t.Muted.Alpha(0.5)),
			).Children(func() {
				kit.TextOf(k, func() string { return cur().Prompt }, 13, 20).Style(s.TextColor(t.Foreground))
			})
		})
	})
	a.deliveriesList(id)
}

// routeRepoShortName is the last path segment of a normalized repository
// text: the short name shown in a narrow coverage card.
func routeRepoShortName(text string) string {
	trimmed := strings.TrimRight(text, "/")
	if i := strings.LastIndexByte(trimmed, '/'); i >= 0 {
		return trimmed[i+1:]
	}
	return trimmed
}

type routerCoverage struct {
	AutomationID string
	Name         string
	Repo         string
	Paused       bool
}

func workstreamRouterCoverage(w gateway.Workstream, list []gateway.Automation) []routerCoverage {
	if len(w.Repositories) == 0 {
		return nil
	}
	var out []routerCoverage
	for _, e := range list {
		if !isRouteAutomation(e) || e.Route == nil || e.Invalid != "" {
			continue
		}
		for _, repo := range w.Repositories {
			if !automations.RepoRefsMatch(routeRepoRef(repo), routeRepoRef(e.Route.Repo)) {
				continue
			}
			out = append(out, routerCoverage{
				AutomationID: e.ID,
				Name:         trimOr(e.Name, e.ID),
				Repo:         routeRepoText(e.Route.Repo),
				Paused:       e.Paused,
			})
			break
		}
	}
	slices.SortFunc(out, func(x, y routerCoverage) int {
		return cmp.Or(cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)), cmp.Compare(x.AutomationID, y.AutomationID))
	})
	return out
}

func (a *App) wsRouterCoverageCard(cov routerCoverage) {
	k, t := a.kit, a.kit.T
	label := L("Repository events for %s are routed by “%s”", cov.Repo, cov.Name)
	if cov.Paused {
		label = L("Repository events for %s are not routed by “%s” while it is paused.", cov.Repo, cov.Name)
	}
	ui.Column().Role(ui.RoleGroup).Label(label).Style(
		s.Padding(k.Px(8), k.Px(10)), s.Radius(k.Px(8)),
		s.BorderWidth(1), s.BorderColor(t.Border), s.Background(t.Muted.Alpha(0.5)),
	).Children(func() {
		ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Start)).Children(func() {
			icon := "git-branch"
			if cov.Paused {
				icon = "circle-pause"
			}
			k.Icon(icon, 13, t.MutedForeground).Style(s.MarginTop(k.Px(3)), s.NoShrink(true))
			ui.Column().Style(s.Gap(k.Px(2)), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Row().Style(s.Gap(k.Px(4)), s.Align(s.Center), s.MinWidth(0)).Children(func() {
					k.Text(routeRepoShortName(cov.Repo), k.Dense(12, 13), k.Dense(17, 19)).Tooltip(cov.Repo).Style(
						s.FontWeight(s.Medium), s.TextColor(t.Foreground),
						s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
					)
					if cov.Paused {
						ui.Row().Style(
							s.Height(k.Px(16)), s.PaddingX(k.Px(5)), s.Align(s.Center), s.Justify(s.Center),
							s.NoShrink(true), theme.Border(t.Border), s.Radius(k.Px(4)),
						).Children(func() {
							k.Text(L("Paused"), 10, 14).Style(s.FontWeight(s.Medium), s.TextColor(t.AttentionForeground))
						})
					}
				})
				ui.Row().Tooltip(L("Repository router · %s", cov.Repo)).Style(
					s.Gap(k.Px(4)), s.Align(s.Center), s.MinWidth(0),
				).Children(func() {
					k.Text(cov.Name, k.Dense(10, 11), k.Dense(15, 17)).Style(
						s.TextColor(t.MutedForeground), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
						s.MaxWidth(s.Percent(62)),
					)
					k.Text("·", k.Dense(10, 11), k.Dense(15, 17)).Style(s.TextColor(t.MutedForeground), s.NoShrink(true))
					k.Text(cov.Repo, k.Dense(10, 11), k.Dense(15, 17)).Tooltip(cov.Repo).Style(
						s.TextColor(t.MutedForeground), s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0),
					)
				})
			})
			k.IconButton("arrow-up-right", L("Open router"), 24).Tooltip(L("Open router")).OnClick(func() {
				a.Go(Route{Name: "automations", Automation: cov.AutomationID})
			}).Style(s.NoShrink(true), s.MarginTop(-k.Px(1)))
		})
	})
}

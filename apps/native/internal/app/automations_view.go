package app

import (
	"cmp"
	"errors"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
	"unsafe"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/activity"
	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/models"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
	"github.com/kkkk2323/droi/apps/native/pkg/settingsview"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// The Host's Automations come through the Gateway (ADR 0035). This
// computer's Host tells the window when they change (Config.AutomationsChanged);
// another computer's are read again now and then, and the runs of the one
// shown more often.
const (
	automationsRefresh = 30 * time.Second
	runsRefresh        = 15 * time.Second
	runningRefresh     = 3 * time.Second
)

// The Route.Tab of the page that creates one, and of the one that edits
// Route.Automation.
const (
	newAutomationTab  = "new"
	editAutomationTab = "edit"
)

// noticeFor is how long the page says an action went well.
const noticeFor = 4 * time.Second

// rowMotion slides the rows of the page's lists to their places as one
// comes or goes, and fades a new one in from just above.
var rowMotion = s.Of(
	s.Enter(s.Opacity(0), s.Y(-4)),
	ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut},
		Position:  true,
		Colors:    true,
		Opacity:   true,
		Pose:      true,
	}),
)

type automationNoticeState struct {
	text string
	err  bool
	at   time.Time
}

// automationsState is the Automations page's reactive state, kept between mounts.
// Main thread only.
type automationsState struct {
	// Fetch scheduling bookkeeping.
	listAt    time.Time
	loading   bool
	listAgain bool

	runsAt    map[string]time.Time
	runsBusy  map[string]bool
	runsGen   map[string]uint64
	runsAgain map[string]bool
	loadGen   uint64
	formGen   uint64

	deliveriesAt    map[string]time.Time
	deliveriesBusy  map[string]bool
	deliveriesGen   map[string]uint64
	deliveriesAgain map[string]bool

	// Live runs / daemon runs indexing.
	liveKey       string
	daemonByID    map[string][]sessions.Summary
	daemonByUUID  map[string][]sessions.Summary
	daemonListPtr *sessions.Summary
	daemonListLen int
	daemonIndexed bool

	// Reactive signals (lazily initialized by init).
	listSig          *ui.Signal[[]gateway.Automation]
	listErrSig       *ui.Signal[string]
	unavailableSig   *ui.Signal[automationTrouble]
	factorySig       *ui.Signal[[]gateway.FactoryAutomation]
	factoryErrSig    *ui.Signal[string]
	zoneSig          *ui.Signal[string]
	runsSig          *ui.Signal[map[string][]gateway.AutomationRun]
	runsErrSig       *ui.Signal[map[string]string]
	actingSig        *ui.Signal[string]
	actingOnSig      *ui.Signal[string]
	noticeSig        *ui.Signal[automationNoticeState]
	menuOpenSig      *ui.Signal[bool]
	confirmDeleteSig *ui.Signal[bool]
	promptOpenSig    *ui.Signal[bool]
	secretOpenSig    *ui.Signal[bool]
	// freshSecretSig holds the webhook secret a create or a rotate just
	// answered, by Automation, until the page is left; the list never holds it.
	freshSecretSig *ui.Signal[map[string]string]
	// deliveriesSig holds the delivery records read for a detail page.
	deliveriesSig     *ui.Signal[map[string][]gateway.AutomationDelivery]
	deliveriesErrSig  *ui.Signal[map[string]string]
	deliveryStatusSig *ui.Signal[string]
	// targetsSig holds this computer's Workstreams, for the editor's
	// existing-session picker.
	targetsSig     *ui.Signal[[]gateway.Workstream]
	targetsErrSig  *ui.Signal[string]
	movingSig      *ui.Signal[gateway.FactoryAutomation]
	confirmMoveSig *ui.Signal[bool]
	liveSig        *ui.Signal[[]sessions.Summary]
	waitingSig     *ui.Signal[map[string]bool]
	busySig        *ui.Signal[map[string]activity.Activity]
	daemonRevSig   *ui.Signal[uint64]
}

func (st *automationsState) init() {
	if st.listSig == nil {
		st.listSig = ui.NewSignalFunc[[]gateway.Automation](nil, nil)
	}
	if st.listErrSig == nil {
		st.listErrSig = ui.NewSignal("")
	}
	if st.unavailableSig == nil {
		st.unavailableSig = ui.NewSignal(troubleNone)
	}
	if st.factorySig == nil {
		st.factorySig = ui.NewSignalFunc[[]gateway.FactoryAutomation](nil, nil)
	}
	if st.factoryErrSig == nil {
		st.factoryErrSig = ui.NewSignal("")
	}
	if st.zoneSig == nil {
		st.zoneSig = ui.NewSignal("")
	}
	if st.runsSig == nil {
		st.runsSig = ui.NewSignalFunc(map[string][]gateway.AutomationRun{}, nil)
	}
	if st.runsErrSig == nil {
		st.runsErrSig = ui.NewSignalFunc(map[string]string{}, nil)
	}
	if st.actingSig == nil {
		st.actingSig = ui.NewSignal("")
	}
	if st.actingOnSig == nil {
		st.actingOnSig = ui.NewSignal("")
	}
	if st.noticeSig == nil {
		st.noticeSig = ui.NewSignalFunc(automationNoticeState{}, nil)
	}
	if st.menuOpenSig == nil {
		st.menuOpenSig = ui.NewSignal(false)
	}
	if st.confirmDeleteSig == nil {
		st.confirmDeleteSig = ui.NewSignal(false)
	}
	if st.promptOpenSig == nil {
		st.promptOpenSig = ui.NewSignal(false)
	}
	if st.secretOpenSig == nil {
		st.secretOpenSig = ui.NewSignal(false)
	}
	if st.freshSecretSig == nil {
		st.freshSecretSig = ui.NewSignalFunc(map[string]string{}, maps.Equal)
	}
	if st.deliveriesSig == nil {
		st.deliveriesSig = ui.NewSignalFunc(map[string][]gateway.AutomationDelivery{}, nil)
	}
	if st.deliveriesErrSig == nil {
		st.deliveriesErrSig = ui.NewSignalFunc(map[string]string{}, nil)
	}
	if st.deliveryStatusSig == nil {
		st.deliveryStatusSig = ui.NewSignal("")
	}
	if st.targetsSig == nil {
		st.targetsSig = ui.NewSignalFunc[[]gateway.Workstream](nil, nil)
	}
	if st.targetsErrSig == nil {
		st.targetsErrSig = ui.NewSignal("")
	}
	if st.movingSig == nil {
		st.movingSig = ui.NewSignalFunc(gateway.FactoryAutomation{}, nil)
	}
	if st.confirmMoveSig == nil {
		st.confirmMoveSig = ui.NewSignal(false)
	}
	if st.liveSig == nil {
		st.liveSig = ui.NewSignalFunc[[]sessions.Summary](nil, nil)
	}
	if st.waitingSig == nil {
		st.waitingSig = ui.NewSignalFunc(map[string]bool{}, maps.Equal)
	}
	if st.busySig == nil {
		st.busySig = ui.NewSignalFunc(map[string]activity.Activity{}, maps.Equal)
	}
	if st.daemonRevSig == nil {
		st.daemonRevSig = ui.NewSignal[uint64](0)
	}
}

// noteLiveRuns finds the Automations' runs at work among the listed
// Sessions: the Daemon reports every Session's working state, a run's too.
func (a *App) noteLiveRuns(listed []sessions.Summary, busy map[string]activity.Activity) {
	st := &a.automations
	st.init()
	a.indexDaemonRuns(listed)
	var live []sessions.Summary
	var ids []string
	var waiting map[string]bool
	for _, x := range listed {
		if x.CallingSessionID != "" || busy[x.SessionID] == "" {
			continue
		}
		if id, _ := sessions.AutomationRun(x.Tags); id != "" && x.ArchivedAt == "" {
			live = append(live, x)
			if busy[x.SessionID] == activity.NeedsInput {
				if waiting == nil {
					waiting = map[string]bool{}
				}
				waiting[x.SessionID] = true
			}
		}
	}
	slices.SortStableFunc(live, newestFirst)
	for _, x := range live {
		ids = append(ids, x.SessionID)
	}
	st.busySig.Set(busy)
	st.liveSig.Set(live)
	st.waitingSig.Set(waiting)
	key := strings.Join(ids, ",")
	if key == st.liveKey {
		return
	}
	st.liveKey = key
	if a.routeSig.Peek().Name == "automations" {
		a.onAutomationsChanged()
	}
}

func newestFirst(p, q sessions.Summary) int { return int(q.UpdatedAt - p.UpdatedAt) }

// indexDaemonRuns indexes the Daemon's runs among the listed Sessions, once
// per backing list slice: activity-only updates reuse the existing index.
func (a *App) indexDaemonRuns(listed []sessions.Summary) {
	st := &a.automations
	ptr := unsafe.SliceData(listed)
	if st.daemonIndexed && st.daemonListPtr == ptr && st.daemonListLen == len(listed) {
		return
	}
	st.daemonIndexed, st.daemonListPtr, st.daemonListLen = true, ptr, len(listed)
	st.daemonByID, st.daemonByUUID = map[string][]sessions.Summary{}, map[string][]sessions.Summary{}
	for _, x := range listed {
		id, uuid := daemonRun(x.Tags)
		if x.CallingSessionID != "" || id == "" {
			continue
		}
		st.daemonByID[id] = append(st.daemonByID[id], x)
		if uuid != "" {
			st.daemonByUUID[uuid] = append(st.daemonByUUID[uuid], x)
		}
	}
	for _, runs := range st.daemonByID {
		slices.SortStableFunc(runs, newestFirst)
	}
	for _, runs := range st.daemonByUUID {
		slices.SortStableFunc(runs, newestFirst)
	}
	st.daemonRevSig.Update(func(n uint64) uint64 { return n + 1 })
}

// daemonRun is the Factory automation the Daemon started the Session as a
// run of (sessions.AutomationTag): its folder name and, when it has one,
// its uuid; "" for none.
func daemonRun(tags []sessions.Tag) (id, uuid string) {
	for _, t := range tags {
		if t.Name == sessions.AutomationTag && t.Metadata["type"] == "run" {
			return t.Metadata["automationId"], t.Metadata["automationUuid"]
		}
	}
	return "", ""
}

// daemonRunsOfMoved are the Daemon's runs of the Factory automation e was
// moved from, newest first. As the Daemon does (local-history.ts), a uuid
// matches alone: a later automation may take a deleted one's folder name.
func (a *App) daemonRunsOfMoved(e gateway.Automation) []sessions.Summary {
	st := &a.automations
	st.init()
	_ = st.daemonRevSig.Get()
	name := cmp.Or(e.ForkedFromName, e.ForkedFrom)
	if e.ForkedFrom == name {
		return st.daemonByID[name]
	}
	return st.daemonByUUID[e.ForkedFrom]
}

// daemonRunsOf are the Daemon's runs of the Factory automation id, newest
// first.
func (a *App) daemonRunsOf(id string) []sessions.Summary {
	st := &a.automations
	st.init()
	_ = st.daemonRevSig.Get()
	return st.daemonByID[id]
}

// onAutomationsChanged reads the list, and the runs of the Automation shown,
// again.
func (a *App) onAutomationsChanged() {
	a.loadAutomations(true)
	if id := a.routeSig.Peek().Automation; id != "" {
		a.loadRuns(id, true)
	}
}

// liveRuns are the busy runs of the Automation id. Reactive.
func (a *App) liveRuns(id string) int {
	st := &a.automations
	st.init()
	n := 0
	for _, x := range st.liveSig.Get() {
		if aid, _ := sessions.AutomationRun(x.Tags); aid == id {
			n++
		}
	}
	return n
}

// runLive is whether the run's Session is busy now. Reactive.
func (a *App) runLive(sessionID string) bool {
	st := &a.automations
	st.init()
	for _, x := range st.liveSig.Get() {
		if x.SessionID == sessionID {
			return true
		}
	}
	return false
}

// automationForm is the local reactive state of an editor mount.
type automationForm struct {
	nameSig         *ui.Signal[string]
	promptSig       *ui.Signal[string]
	triggerModeSig  *ui.Signal[string]
	providerSig     *ui.Signal[string]
	concurrencySig  *ui.Signal[string]
	payloadRegexSig *ui.Signal[string]
	maxRunsSig      *ui.Signal[string]
	maxRunsDaySig   *ui.Signal[string]
	clockSig        *ui.Signal[string]
	minuteSig       *ui.Signal[string]
	customSig       *ui.Signal[string]
	workdirSig      *ui.Signal[string]
	repeatSig       *ui.Signal[automations.Repeat]
	weekdaySig      *ui.Signal[time.Weekday]
	timezoneSig     *ui.Signal[string]
	modelSig        *ui.Signal[string]
	effortSig       *ui.Signal[string]
	autonomySig     *ui.Signal[string]
	modelOpenSig    *ui.Signal[bool]
	targetModeSig   *ui.Signal[string]
	targetSig       *ui.Signal[string]
	deliveryModeSig *ui.Signal[string]
	ownedOnlySig    *ui.Signal[bool]
	picker          pickerState
	errSig          *ui.Signal[string]
	errOnSig        *ui.Signal[string]
}

// newAutomationForm initializes an editor's signals from e, or to a new
// Automation's defaults when e is nil.
func newAutomationForm(e *gateway.Automation) *automationForm {
	f := &automationForm{
		nameSig:         ui.NewSignal(""),
		promptSig:       ui.NewSignal(""),
		triggerModeSig:  ui.NewSignal(automations.TriggerModeSchedule),
		providerSig:     ui.NewSignal(automations.WebhookProviderGit),
		concurrencySig:  ui.NewSignal(strconv.Itoa(automations.DefaultWebhookConcurrency)),
		payloadRegexSig: ui.NewSignal(""),
		maxRunsSig:      ui.NewSignal(strconv.Itoa(automations.DefaultMaxRunsPerHour)),
		maxRunsDaySig:   ui.NewSignal(""),
		clockSig:        ui.NewSignal("09:00"),
		minuteSig:       ui.NewSignal("00"),
		customSig:       ui.NewSignal(""),
		workdirSig:      ui.NewSignal(""),
		repeatSig:       ui.NewSignal(automations.Daily),
		weekdaySig:      ui.NewSignal(time.Weekday(0)),
		timezoneSig:     ui.NewSignal(""),
		modelSig:        ui.NewSignal(""),
		effortSig:       ui.NewSignal(""),
		autonomySig:     ui.NewSignal(""),
		modelOpenSig:    ui.NewSignal(false),
		targetModeSig:   ui.NewSignal("new"),
		targetSig:       ui.NewSignal(""),
		deliveryModeSig: ui.NewSignal(automations.DeliveryModeWake),
		ownedOnlySig:    ui.NewSignal(false),
		errSig:          ui.NewSignal(""),
		errOnSig:        ui.NewSignal(""),
	}
	if e != nil {
		// A schedule read in a zone of its own stays as it is written.
		sc := automations.Schedule{Repeat: automations.Custom, Custom: e.Schedule, Hour: 9}
		if e.Timezone == "" {
			sc = automations.Parse(e.Schedule, 0)
		}
		minute := strconv.Itoa(sc.Minute)
		if len(minute) < 2 {
			minute = "0" + minute
		}
		mode := automations.TriggerModeSchedule
		if e.TriggerMode == automations.TriggerModeWebhook {
			mode = automations.TriggerModeWebhook
		}
		provider := cmp.Or(e.WebhookProvider, automations.WebhookProviderGit)
		conc := e.MaxConcurrency
		if conc <= 0 {
			conc = automations.DefaultWebhookConcurrency
		}
		f.nameSig = ui.NewSignal(e.Name)
		f.promptSig = ui.NewSignal(e.Prompt)
		f.triggerModeSig = ui.NewSignal(mode)
		f.providerSig = ui.NewSignal(provider)
		f.concurrencySig = ui.NewSignal(strconv.Itoa(conc))
		f.payloadRegexSig = ui.NewSignal(e.PayloadRegex)
		maxRuns := ""
		if e.MaxRunsPerHour > 0 {
			maxRuns = strconv.Itoa(e.MaxRunsPerHour)
		}
		f.maxRunsSig = ui.NewSignal(maxRuns)
		maxRunsDay := ""
		if e.MaxRunsPerDay > 0 {
			maxRunsDay = strconv.Itoa(e.MaxRunsPerDay)
		}
		f.maxRunsDaySig = ui.NewSignal(maxRunsDay)
		f.modelSig = ui.NewSignal(e.Model)
		f.effortSig = ui.NewSignal(e.ReasoningEffort)
		f.autonomySig = ui.NewSignal(e.Autonomy)
		f.timezoneSig = ui.NewSignal(e.Timezone)
		f.repeatSig = ui.NewSignal(sc.Repeat)
		f.weekdaySig = ui.NewSignal(sc.Weekday)
		f.customSig = ui.NewSignal(sc.Custom)
		f.clockSig = ui.NewSignal(automations.Clock(sc.Hour, sc.Minute))
		f.minuteSig = ui.NewSignal(minute)
		f.workdirSig = ui.NewSignal(e.WorkingDirectory)
		if e.TargetSessionID != "" {
			f.targetModeSig = ui.NewSignal("existing")
			f.targetSig = ui.NewSignal(e.TargetSessionID)
			f.deliveryModeSig = ui.NewSignal(cmp.Or(e.DeliveryMode, automations.DeliveryModeWake))
		}
		f.ownedOnlySig = ui.NewSignal(e.OwnedOnly)
	}
	return f
}

// enterAutomations starts a page of Automations afresh.
func (a *App) enterAutomations(r Route) {
	st := &a.automations
	st.init()
	st.confirmDeleteSig.Set(false)
	st.confirmMoveSig.Set(false)
	st.menuOpenSig.Set(false)
	st.promptOpenSig.Set(false)
	st.secretOpenSig.Set(false)
	st.deliveryStatusSig.Set("")
	st.noticeSig.Set(automationNoticeState{})
	if r.Tab != "" {
		st.formGen++
	}
	// A one-time secret stays only while its own page is open.
	switch {
	case r.Automation == "":
		st.freshSecretSig.Set(map[string]string{})
	case r.Tab != "":
		secrets := maps.Clone(st.freshSecretSig.Peek())
		if secrets != nil {
			delete(secrets, r.Automation)
			st.freshSecretSig.Set(secrets)
		}
	}
}

// loadAutomations reads the Automations and the Factory automations from
// the Gateway, off the UI thread.
func (a *App) loadAutomations(force bool) {
	st := &a.automations
	st.init()
	if st.loading {
		st.listAgain = st.listAgain || force
		return
	}
	gw := a.cfg.Gateway
	if gw == nil || !force && !st.listAt.IsZero() && a.cfg.Now().Sub(st.listAt) < automationsRefresh {
		return
	}
	st.loading = true
	st.loadGen++
	gen := st.loadGen
	needZone := st.zoneSig.Peek() == ""
	go func() {
		list, err := gw.Automations(a.ctx)
		var factory []gateway.FactoryAutomation
		var factoryErr error
		zone := ""
		if err == nil {
			// Without them (the Daemon not up yet) the section stays out.
			factory, factoryErr = gw.FactoryAutomations(a.ctx)
			if needZone {
				zone, _ = gw.AutomationZone(a.ctx)
			}
		}
		a.post(func() {
			if gw != a.cfg.Gateway || gen != st.loadGen {
				return
			}
			st.loading = false
			st.listAt = a.cfg.Now()
			trouble := troubleOf(err)
			if trouble == troubleOlderHost && !a.following() {
				// This computer's Host is this Droi: a 404 is no older one.
				trouble = troubleOther
			}
			if zone != "" {
				st.zoneSig.Set(zone)
			}
			switch {
			case trouble == troubleOlderHost || trouble == troubleElsewhere:
				st.unavailableSig.Set(trouble)
				st.listErrSig.Set("")
			case err != nil:
				st.unavailableSig.Set(troubleNone)
				st.listErrSig.Set(L("Automations did not load: %s", err))
				// Soon again: the Host may only be starting.
				st.listAt = st.listAt.Add(5*time.Second - automationsRefresh)
			default:
				if list == nil {
					list = []gateway.Automation{}
				}
				st.unavailableSig.Set(troubleNone)
				st.listErrSig.Set("")
				st.listSig.Set(list)
				st.factorySig.Set(factory)
				if factoryErr != nil {
					st.factoryErrSig.Set(L("Automations did not load: %s", factoryErr))
				} else {
					st.factoryErrSig.Set("")
				}
			}
			if st.listAgain {
				st.listAgain = false
				a.loadAutomations(true)
			}
		})
	}()
}

// runsEvery is how often the runs of the Automation id are read again:
// more often while one is running.
func (a *App) runsEvery(id string) time.Duration {
	for _, r := range a.automations.runsSig.Peek()[id] {
		if r.Status == "running" {
			return runningRefresh
		}
	}
	return runsRefresh
}

func (a *App) loadRuns(id string, force bool) {
	st := &a.automations
	st.init()
	if st.runsAt == nil {
		st.runsAt, st.runsBusy, st.runsAgain, st.runsGen = map[string]time.Time{}, map[string]bool{}, map[string]bool{}, map[string]uint64{}
	}
	every := a.runsEvery(id)
	if st.runsBusy[id] {
		st.runsAgain[id] = st.runsAgain[id] || force
		return
	}
	gw := a.cfg.Gateway
	if gw == nil || !force && !st.runsAt[id].IsZero() && a.cfg.Now().Sub(st.runsAt[id]) < every {
		return
	}
	st.runsBusy[id] = true
	st.runsGen[id]++
	gen := st.runsGen[id]
	go func() {
		runs, err := gw.AutomationRuns(a.ctx, id)
		a.post(func() {
			if gw != a.cfg.Gateway || gen != st.runsGen[id] {
				return
			}
			st.runsBusy[id] = false
			st.runsAt[id] = a.cfg.Now()
			if err != nil {
				errs := maps.Clone(st.runsErrSig.Peek())
				if errs == nil {
					errs = map[string]string{}
				}
				errs[id] = err.Error()
				st.runsErrSig.Set(errs)
			} else {
				if runs == nil {
					runs = []gateway.AutomationRun{}
				}
				errs := maps.Clone(st.runsErrSig.Peek())
				if errs == nil {
					errs = map[string]string{}
				}
				errs[id] = ""
				st.runsErrSig.Set(errs)
				all := maps.Clone(st.runsSig.Peek())
				if all == nil {
					all = map[string][]gateway.AutomationRun{}
				}
				all[id] = runs
				st.runsSig.Set(all)
			}
			if st.runsAgain[id] {
				st.runsAgain[id] = false
				a.loadRuns(id, true)
			}
		})
	}()
}

// loadDeliveries reads an Automation's delivery records from the Gateway,
// off the UI thread.
func (a *App) loadDeliveries(id string, force bool) {
	st := &a.automations
	st.init()
	if st.deliveriesAt == nil {
		st.deliveriesAt, st.deliveriesBusy, st.deliveriesAgain, st.deliveriesGen = map[string]time.Time{}, map[string]bool{}, map[string]bool{}, map[string]uint64{}
	}
	if st.deliveriesBusy[id] {
		st.deliveriesAgain[id] = st.deliveriesAgain[id] || force
		return
	}
	gw := a.cfg.Gateway
	if gw == nil || !force && !st.deliveriesAt[id].IsZero() && a.cfg.Now().Sub(st.deliveriesAt[id]) < runsRefresh {
		return
	}
	st.deliveriesBusy[id] = true
	st.deliveriesGen[id]++
	gen := st.deliveriesGen[id]
	go func() {
		list, err := gw.AutomationDeliveries(a.ctx, id, automations.MaxDeliveries)
		a.post(func() {
			if gw != a.cfg.Gateway || gen != st.deliveriesGen[id] {
				return
			}
			st.deliveriesBusy[id] = false
			st.deliveriesAt[id] = a.cfg.Now()
			errs := maps.Clone(st.deliveriesErrSig.Peek())
			if errs == nil {
				errs = map[string]string{}
			}
			if err != nil {
				errs[id] = err.Error()
				st.deliveriesErrSig.Set(errs)
			} else {
				errs[id] = ""
				st.deliveriesErrSig.Set(errs)
				if list == nil {
					list = []gateway.AutomationDelivery{}
				}
				all := maps.Clone(st.deliveriesSig.Peek())
				if all == nil {
					all = map[string][]gateway.AutomationDelivery{}
				}
				all[id] = list
				st.deliveriesSig.Set(all)
			}
			if st.deliveriesAgain[id] {
				st.deliveriesAgain[id] = false
				a.loadDeliveries(id, true)
			}
		})
	}()
}

// loadTargetSessions reads this computer's Workstreams, so a bound
// Automation shows a readable delivery target. A failure falls back to the
// session title or a short id.
func (a *App) loadTargetSessions() {
	st := &a.automations
	st.init()
	gw := a.cfg.Gateway
	if gw == nil {
		return
	}
	go func() {
		list, err := gw.Workstreams(a.ctx)
		a.post(func() {
			if gw != a.cfg.Gateway {
				return
			}
			if err != nil {
				st.targetsSig.Set(nil)
				st.targetsErrSig.Set(err.Error())
				return
			}
			st.targetsErrSig.Set("")
			st.targetsSig.Set(list)
		})
	}()
}

// targetInfo is a delivery target's readable name and the current Session
// to open for it: the Workstream and the orchestrator or agent (including
// Previous IDs), else the Session's title, else a short id with no link.
func (a *App) targetInfo(id string) (label, current string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", ""
	}
	for _, w := range a.automations.targetsSig.Get() {
		title := trimOr(w.Title, w.ID)
		if w.OrchestratorID == id || slices.Contains(w.PreviousOrchestratorIDs, id) {
			current = w.OrchestratorID
			if current == "" {
				current = id
			}
			return title + " · " + L("Orchestrator"), current
		}
		for _, ag := range w.Agents {
			if ag.SessionID == id || slices.Contains(ag.PreviousSessionIDs, id) {
				current = ag.SessionID
				if current == "" {
					current = id
				}
				return title + " · " + trimOr(ag.Title, ag.SessionID), current
			}
		}
	}
	if s := findSummary(a.allListed(), id); s != nil {
		if title := strings.TrimSpace(s.Title); title != "" {
			return title, id
		}
	}
	if len(id) <= 12 {
		return id, ""
	}
	return id[:8] + "…", ""
}

// targetLabel is targetInfo's readable name alone.
func (a *App) targetLabel(id string) string {
	label, _ := a.targetInfo(id)
	return label
}

// automationTrouble is what went wrong with a request of the Automation
// endpoints, as the page tells it.
type automationTrouble int

const (
	troubleNone automationTrouble = iota
	troubleOther
	// troubleOlderHost is a Host without the endpoints: an older Droi.
	troubleOlderHost
	// troubleElsewhere is a Host whose Automations another Droi on its
	// computer runs.
	troubleElsewhere
	// troubleRunning is a run asked for while one works.
	troubleRunning
	// troubleGone is an Automation the Host no longer has.
	troubleGone
	// troubleRefused is a request the Host refused with a reason, already
	// in the user's language.
	troubleRefused
)

// troubleOf reads a Gateway error of the Automation endpoints; the one
// place that knows how the Host answers them.
func troubleOf(err error) automationTrouble {
	var st *gateway.StatusError
	switch {
	case err == nil:
		return troubleNone
	case errors.Is(err, gateway.ErrNotFound):
		return troubleOlderHost
	case errors.Is(err, gateway.ErrAutomationNotFound):
		return troubleGone
	case errors.Is(err, gateway.ErrAutomationsElsewhere):
		return troubleElsewhere
	case errors.Is(err, gateway.ErrAutomationRunning):
		return troubleRunning
	case errors.As(err, &st) && st.Status == http.StatusBadRequest && st.Message != "":
		return troubleRefused
	}
	return troubleOther
}

// failure is what the page says of an action on the Automation called name
// that the Host did not carry out.
func (a *App) failure(action, name string, err error) string {
	switch troubleOf(err) {
	case troubleElsewhere:
		return a.elsewhereText()
	case troubleGone:
		return L("It may have been deleted.")
	case troubleRunning:
		return L("A run of “%s” is already working.", name)
	case troubleRefused:
		return err.Error()
	}
	return L("Could not %s: %s", l10n.T(action), err)
}

// act runs one action on an Automation off the UI thread, then reads the list
// and the runs again and says how it went.
func (a *App) act(id, action, done string, fn func() error, then func()) {
	name := id
	if e := a.findAutomationNow(id); e != nil {
		name = trimOr(e.Name, e.ID)
	}
	a.actWith(id, action, func() (string, bool) {
		if err := fn(); err != nil {
			return a.failure(action, name, err), true
		}
		return done, false
	}, then)
}

// actWith is act with fn saying how it went: the notice, and whether it
// failed.
func (a *App) actWith(id, action string, fn func() (notice string, failed bool), then func()) {
	st := &a.automations
	st.init()
	if st.actingSig.Peek() != "" {
		return
	}
	st.actingSig.Set(action)
	st.actingOnSig.Set(id)
	st.noticeSig.Set(automationNoticeState{})
	go func() {
		notice, failed := fn()
		a.post(func() {
			st.actingSig.Set("")
			st.actingOnSig.Set("")
			if !failed && then != nil {
				// then may go to another page, which drops the notice.
				then()
			}
			st.noticeSig.Set(automationNoticeState{text: notice, err: failed, at: a.cfg.Now()})
			a.loadAutomations(true)
			if id != "" {
				a.loadRuns(id, true)
			}
		})
	}()
}

// automationsPage lists the Automations, shows one, or edits one.
func (a *App) automationsPage() {
	k := a.kit
	st := &a.automations
	st.init()

	c := ui.Current()
	c.Post(func() { a.loadAutomations(false) })
	var cancelRefresh func()
	ui.OnCleanup(func() {
		if cancelRefresh != nil {
			cancelRefresh()
		}
	})
	ui.Effect(func() {
		_ = st.listSig.Get()
		_ = st.listErrSig.Get()
		_ = st.unavailableSig.Get()
		now := a.now()
		if cancelRefresh != nil {
			cancelRefresh()
			cancelRefresh = nil
		}
		if st.listAt.IsZero() {
			return
		}
		left := automationsRefresh - now.Sub(st.listAt)
		if left <= 0 {
			c.Post(func() { a.loadAutomations(false) })
			return
		}
		cancelRefresh = c.After(left, func() { a.loadAutomations(false) })
	})

	ui.Column().Role(ui.RoleGroup).Label(L("Automations")).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().DragWindow().Style(
			s.Height(k.Px(44)), s.NoShrink(true), s.PaddingX(k.Px(8)), s.Align(s.Center),
		).Children(func() {
			ui.Show(a.narrowSig, func() {
				a.openSessionsButton()
			})
		})
		ui.ScrollView().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill), s.MaxWidth(k.Px(720)), s.AlignSelf(s.Center),
				s.Gap(k.Px(24)), s.Padding(k.Px(4), k.Px(32), k.Px(48), k.Px(32)),
			).Children(func() {
				type pageKey struct {
					kind string
					id   string
				}
				ui.DynamicOn(func() pageKey {
					r := a.routeSig.Get()
					if st.unavailableSig.Get() != troubleNone {
						return pageKey{kind: "unavailable"}
					}
					switch {
					case r.Tab == newRouterTab:
						return pageKey{kind: "router-new"}
					case r.Tab == newAutomationTab:
						return pageKey{kind: "new"}
					case r.Factory != "":
						return pageKey{kind: "factory", id: r.Factory}
					case r.Automation == "":
						return pageKey{kind: "list"}
					case a.findAutomation(r.Automation) == nil:
						return pageKey{kind: "missing", id: r.Automation}
					case r.Tab == editAutomationTab:
						if e := a.findAutomation(r.Automation); e != nil && isRouteAutomation(*e) {
							return pageKey{kind: "router-edit", id: r.Automation}
						}
						return pageKey{kind: "edit", id: r.Automation}
					default:
						if e := a.findAutomation(r.Automation); e != nil && isRouteAutomation(*e) {
							return pageKey{kind: "router-detail", id: r.Automation}
						}
						return pageKey{kind: "detail", id: r.Automation}
					}
				}, func(pk pageKey) {
					switch pk.kind {
					case "unavailable":
						a.unavailableAutomations()
					case "router-new":
						a.routerEditor("")
					case "new":
						a.automationEditor("")
					case "factory":
						a.factoryView(pk.id)
					case "list":
						a.automationList()
					case "missing":
						a.missingAutomation()
					case "router-edit":
						a.routerEditor(pk.id)
					case "edit":
						a.automationEditor(pk.id)
					case "router-detail":
						a.routerDetailView(pk.id)
					case "detail":
						a.automationView(pk.id)
					}
				})
			})
		})
		a.deleteDialog()
		a.moveDialog()
	})
}

// unavailableAutomations says why the Host shows no Automations. On this
// computer a Host without them is one whose Automations another Droi runs.
func (a *App) unavailableAutomations() {
	k, t := a.kit, a.kit.T
	st := &a.automations
	a.automationHeader(nil, func() string { return L("Automations") }, nil, nil)
	kit.TextOf(k, func() string {
		if a.following() && st.unavailableSig.Get() == troubleOlderHost {
			return L("%s runs an older Droi that cannot show its automations here. Update Droi there.", a.computerName())
		}
		return a.elsewhereText()
	}, 13, 20).Role(ui.RoleStatus).Style(s.TextColor(t.MutedForeground), s.MarginTop(-k.Px(16)))
}

// elsewhereText says another Droi on the Host's computer runs its
// Automations.
func (a *App) elsewhereText() string {
	if a.following() {
		return L("Another Droi on %s runs these automations. Quit it to manage them there.", a.computerName())
	}
	return L("Another Droi on this computer runs these automations. Quit it to manage them here.")
}

// crumb is a step of the page's breadcrumb; the last is the page itself.
type crumb struct {
	label func() string
	name  func() string
	to    Route
}

func staticCrumb(label, name string, to Route) crumb {
	return crumb{
		label: func() string { return label },
		name:  func() string { return name },
		to:    to,
	}
}

// automationHeader is the page's breadcrumb, then its title with what
// goes beside it and its actions on the right.
func (a *App) automationHeader(crumbs []crumb, title func() string, beside, actions func()) {
	k, t := a.kit, a.kit.T
	ui.Column().Style(s.Gap(k.Px(6))).Children(func() {
		if len(crumbs) > 0 {
			ui.Row().Role(ui.RoleGroup).Label(L("Breadcrumb")).Style(
				s.Gap(k.Px(2)), s.Align(s.Center), s.MarginLeft(-k.Px(6)),
			).Children(func() {
				for i, cr := range crumbs {
					c := cr
					if i > 0 {
						k.Icon("chevron-right", 12, t.MutedForeground.Alpha(0.6))
					}
					if i == len(crumbs)-1 {
						kit.TextOf(k, c.label, 13, 20).Style(
							s.TextColor(t.MutedForeground), s.SingleLine(true),
							s.Shrink(1), s.MinWidth(0), s.PaddingX(k.Px(6)),
						)
						continue
					}
					b := ui.ButtonBase().Label(c.name).OnClick(func() {
						a.Go(c.to)
					}).Style(
						s.Direction(s.Horizontal), s.Align(s.Center),
						s.Height(k.Px(24)), s.PaddingX(k.Px(6)), s.Radius(k.Px(6)),
						s.Shrink(1), s.MinWidth(0), s.Cursor(s.CursorPointer),
						s.TextColor(t.MutedForeground),
						s.Hover(s.Background(t.Muted), s.TextColor(t.Foreground)),
					)
					b.Children(func() {
						kit.TextOf(k, c.label, 13, 20).Style(s.SingleLine(true))
					})
				}
			})
		}
		ui.Row().Style(s.Gap(k.Px(10)), s.Align(s.Center), s.MinHeight(k.Px(32))).Children(func() {
			kit.TextOf(k, title, 20, 28).Role(ui.RoleHeading).Style(
				s.FontWeight(s.Medium), s.LetterSpacing(-k.Px(0.3)),
				s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
			)
			if beside != nil {
				beside()
			}
			ui.Spacer()
			if actions != nil {
				ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Center), s.NoShrink(true)).Children(actions)
			}
		})
	})
}

func allAutomations() crumb {
	return staticCrumb(L("Automations"), L("All automations"), Route{Name: "automations"})
}

// automationNotice is what the last action said: an error until the next
// action, a success for a few seconds.
func (a *App) automationNotice() {
	k, t := a.kit, a.kit.T
	st := &a.automations
	c := ui.Current()

	expiredTick := ui.NewSignal(0)
	var cancelTimer func()
	ui.OnCleanup(func() {
		if cancelTimer != nil {
			cancelTimer()
		}
	})
	ui.Effect(func() {
		n := st.noticeSig.Get()
		now := a.now()
		if cancelTimer != nil {
			cancelTimer()
			cancelTimer = nil
		}
		if n.text == "" || n.err {
			return
		}
		if left := noticeFor - now.Sub(n.at); left > 0 {
			cancelTimer = c.After(left, func() {
				expiredTick.Update(func(v int) int { return v + 1 })
			})
		}
	})

	shown := ui.NewMemo(func() bool {
		expiredTick.Get()
		n := st.noticeSig.Get()
		if n.text == "" {
			return false
		}
		return n.err || a.now().Sub(n.at) < noticeFor
	})

	ui.Show(shown, func() {
		ui.Row().Key("notice").Role(ui.RoleStatus).
			Label(func() string { return st.noticeSig.Get().text }).
			Style(
				s.Gap(k.Px(8)), s.Align(s.Start),
				s.Enter(s.Opacity(0), s.Y(-4)),
				s.Exit(s.Opacity(0)),
				ui.Animate(&ui.Transition{
					Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut},
					Opacity:   true,
					Pose:      true,
				}),
			).Children(func() {
			k.DynamicIcon(func() string {
				if st.noticeSig.Get().err {
					return "circle-alert"
				}
				return "circle-check"
			}, 14, s.Color{}).Style(
				s.MarginTop(k.Px(3)),
				s.TextColor(func() s.Color {
					if st.noticeSig.Get().err {
						return t.DestructiveForeground
					}
					return t.Success
				}),
			)
			kit.TextOf(k, func() string { return st.noticeSig.Get().text }, 13, 20).Style(
				s.TextColor(t.Foreground), s.Grow(1), s.MinWidth(0),
			)
		})
	})
}

func (a *App) automationList() {
	k, t := a.kit, a.kit.T
	st := &a.automations
	hasList := ui.NewMemo(func() bool { return len(st.listSig.Get()) > 0 })
	ui.Column().Style(s.Gap(k.Px(4))).Children(func() {
		a.automationHeader(nil, func() string { return L("Automations") }, func() {
			ui.Show(hasList, func() {
				kit.TextOf(k, func() string { return strconv.Itoa(len(st.listSig.Get())) }, 13, 20).Style(
					s.TextColor(t.MutedForeground), s.FontFeatures("tnum"),
				)
			})
		}, func() {
			ui.Show(hasList, func() {
				ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Center)).Children(func() {
					k.SmallButton(kit.Primary, L("New automation"), "plus").OnClick(func() {
						a.Go(Route{Name: "automations", Tab: newAutomationTab})
					})
					k.SmallButton(kit.Outline, L("New repository router"), "git-branch").OnClick(func() {
						a.Go(Route{Name: "automations", Tab: newRouterTab})
					})
				})
			})
		})
		k.Text(L("Prompts Droid runs on a schedule, on this computer, while Droi is open."), 13, 20).Style(s.TextColor(t.MutedForeground))
	})
	a.automationNotice()
	ui.DynamicOn(func() string {
		list := st.listSig.Get()
		listErr := st.listErrSig.Get()
		switch {
		case list == nil && listErr != "":
			return "failed"
		case list == nil:
			return "loading"
		case len(list) == 0:
			return "empty"
		default:
			return "list"
		}
	}, func(state string) {
		switch state {
		case "failed":
			a.loadFailed(st.listErrSig.Get, func() { a.loadAutomations(true) })
		case "loading":
			a.skeletonRows(L("Loading automations"), 3, 56)
		case "empty":
			a.noAutomations()
		case "list":
			ui.Show(func() bool { return st.listErrSig.Get() != "" }, func() {
				kit.TextOf(k, st.listErrSig, 13, 20).Role(ui.RoleStatus).Style(s.TextColor(t.DestructiveForeground))
			})
			ui.Column().Role(ui.RoleList).Label(L("Automations")).Children(func() {
				a.listHeading(L("Automation"), L("Next run"))
				ui.For(st.listSig, func(e gateway.Automation) string { return e.ID }, func(initial gateway.Automation) {
					a.automationRow(initial.ID, initial)
				})
			})
		}
	})
	a.factorySection()
}

// listHeading names the columns of a list: the item, and the time on its
// right.
func (a *App) listHeading(left, right string) {
	k, t := a.kit, a.kit.T
	ui.Row().Style(
		s.Height(k.Px(28)), s.PaddingX(k.Px(12)), s.Align(s.Center),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border),
	).Children(func() {
		k.Text(left, 12, 16).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground), s.Grow(1))
		k.Text(right, 12, 16).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground), s.MarginRight(k.Px(36)))
	})
}

// skeletonRows stand in for the rows of a list until it loads, pulsing
// softly unless the desktop asks for less motion.
func (a *App) skeletonRows(label string, n int, height float32) {
	k, t := a.kit, a.kit.T
	pulse := func(alpha float32) func(float32) s.Color {
		return func(wave float32) s.Color {
			return t.Muted.Alpha(alpha * (0.6 + 0.4*wave))
		}
	}
	ui.Column().Role(ui.RoleStatus).Label(label).Children(func() {
		for i := range n {
			ui.Row().Style(
				s.Height(k.Px(height)), s.PaddingX(k.Px(12)), s.Gap(k.Px(12)), s.Align(s.Center),
				s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border.Alpha(0.6)),
			).Children(func() {
				kit.PulseDot(k.Px(8), pulse(1))
				ui.Column().Style(s.Grow(1), s.Gap(k.Px(6))).Children(func() {
					kit.Pulse(ui.Box().Style(s.Width(k.Px(float32(180-i*28))), s.Height(k.Px(10))), k.Px(4), pulse(1))
					if height > 44 {
						kit.Pulse(ui.Box().Style(s.Width(k.Px(float32(260-i*36))), s.Height(k.Px(8))), k.Px(4), pulse(0.6))
					}
				})
				kit.Pulse(ui.Box().Style(s.Width(k.Px(72)), s.Height(k.Px(8)), s.MarginRight(k.Px(36))), k.Px(4), pulse(1))
			})
		}
	})
}

// loadFailed says a list did not load, with a way to try again.
func (a *App) loadFailed(msg func() string, retry func()) {
	k, t := a.kit, a.kit.T
	ui.Row().Role(ui.RoleStatus).Label(msg).Style(
		s.Gap(k.Px(10)), s.Align(s.Center), s.Padding(k.Px(10), k.Px(12)),
		s.Radius(k.Px(8)), s.Background(t.Destructive.Alpha(0.06)),
	).Children(func() {
		k.Icon("circle-alert", 14, t.DestructiveForeground)
		kit.TextOf(k, msg, 13, 20).Style(s.TextColor(t.Foreground), s.Grow(1), s.MinWidth(0))
		k.SmallButton(kit.Outline, L("Try again"), "refresh-cw").OnClick(retry)
	})
}

// noAutomations is the list before the first Automation: what one is for,
// and the way to make one.
func (a *App) noAutomations() {
	k, t := a.kit, a.kit.T
	ui.Column().Role(ui.RoleGroup).Label(L("No automations yet")).Style(
		s.Align(s.Center), s.Gap(k.Px(6)), s.Padding(k.Px(40), k.Px(24)),
		s.Radius(k.Px(12)), theme.Border(t.Border),
	).Children(func() {
		ui.Box().Style(
			s.Width(k.Px(36)), s.Height(k.Px(36)), s.Radius(k.Px(10)),
			s.Background(t.Muted), s.Align(s.Center), s.Justify(s.Center), s.MarginBottom(k.Px(6)),
		).Children(func() {
			k.Icon("calendar-clock", 18, t.MutedForeground)
		})
		k.Text(L("No automations yet"), 14, 20).Style(s.FontWeight(s.Medium))
		k.Text(L("Run a prompt on a schedule, for example a summary of yesterday’s commits every morning."), 13, 20).Style(
			s.TextColor(t.MutedForeground), s.MaxWidth(k.Px(360)), s.TextAlign(s.Center),
		)
		ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Center), s.MarginTop(k.Px(10))).Children(func() {
			k.SmallButton(kit.Primary, L("New automation"), "plus").OnClick(func() {
				a.Go(Route{Name: "automations", Tab: newAutomationTab})
			})
			k.SmallButton(kit.Outline, L("New repository router"), "git-branch").OnClick(func() {
				a.Go(Route{Name: "automations", Tab: newRouterTab})
			})
		})
	})
}

// automationStatus is "active", "paused" or "invalid".
func automationStatus(e gateway.Automation) string {
	switch {
	case e.Invalid != "":
		return "invalid"
	case e.Paused:
		return "paused"
	}
	return "active"
}

// lastRunStatus is the status of the Automation's last run, "" for none.
func lastRunStatus(e gateway.Automation) string {
	if e.LastRun == nil {
		return ""
	}
	return e.LastRun.Status
}

// scheduleWords is a schedule in words, with the zone of its own when it
// has one.
func scheduleWords(expr, ownZone string) string {
	words := automations.Describe(expr, 0)
	if ownZone != "" {
		words = strings.TrimRight(L("%s, in the %s time zone.", words, ownZone), ".。")
	}
	return words
}

func webhookProviderLabel(provider string) string {
	if provider == "" {
		provider = automations.WebhookProviderGit
	}
	if l, ok := automations.WebhookProviderLabel(provider); ok && l != "" {
		return l10n.T(l)
	}
	return provider
}

// summary is an Automation's trigger/schedule and its last run, in words.
func (a *App) summary(e gateway.Automation) string {
	if isRouteAutomation(e) {
		if e.Route != nil {
			return L("Repository router · %s", routeRepoText(e.Route.Repo))
		}
		return L("Repository router")
	}
	var head string
	if e.TriggerMode == automations.TriggerModeWebhook {
		head = L("Webhook (%s)", webhookProviderLabel(e.WebhookProvider))
	} else {
		head = scheduleWords(e.Schedule, e.Timezone)
	}
	parts := []string{head}
	if e.LastRun != nil {
		if w := automations.When(e.LastRun.StartedAt, a.now()); w != "" {
			parts = append(parts, listName(L("last run %s", w), strings.ToLower(l10n.T(automations.RunLabel(e.LastRun.Status)))))
		}
	}
	return strings.Join(parts, " · ")
}

// nextRun is when an Automation runs next, or why it does not.
func (a *App) nextRun(e gateway.Automation) string {
	if st := automationStatus(e); st != "active" {
		return automations.StatusLabel(st)
	}
	if e.TriggerMode == automations.TriggerModeWebhook {
		return L("On webhook")
	}
	if w := automations.When(e.NextRunAt, a.now()); w != "" {
		return w
	}
	return L("Not scheduled")
}

// automationMark is an Automation's state at a glance: running, active,
// paused, invalid, or with a failed last run.
func (a *App) automationMark(get func() gateway.Automation) {
	k, t := a.kit, a.kit.T
	ui.Box().Style(
		s.Width(k.Px(16)), s.Height(k.Px(16)), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	).Children(func() {
		ui.DynamicOn(func() string {
			e := get()
			switch {
			case e.Running || a.liveRuns(e.ID) > 0:
				return "running"
			case e.Invalid != "":
				return "invalid"
			case e.Paused:
				return "paused"
			case automations.RunLabel(lastRunStatus(e)) == "Failed":
				return "failed"
			default:
				return "ok"
			}
		}, func(kind string) {
			switch kind {
			case "running":
				k.Spinner(14, t.Info).Role(ui.RoleImage).Label(L("Running"))
			case "invalid":
				k.Icon("circle-alert", 14, t.DestructiveForeground)
			case "paused":
				k.Icon("circle-pause", 14, t.MutedForeground)
			case "failed":
				kit.Dot(k.Px(8), t.Destructive)
			default:
				kit.Dot(k.Px(8), t.Success)
			}
		})
	})
}

// testAutomation sends one test webhook event for the Automation id through
// the Host's delivery pipeline.
func (a *App) testAutomation(id string) {
	gw := a.cfg.Gateway
	if gw == nil {
		return
	}
	name := id
	if e := a.findAutomationNow(id); e != nil {
		name = trimOr(e.Name, e.ID)
	}
	action := l10n.N("send test event")
	a.actWith(id, action, func() (string, bool) {
		d, err := gw.TestDelivery(a.ctx, id)
		if err != nil {
			return a.failure(action, name, err), true
		}
		if e := a.findAutomationNow(id); e != nil && isRouteAutomation(*e) && d.RouteOutcome != "" {
			return L("Test event: %s", deliveryDetail(d)), false
		}
		return testDeliveryNotice(d.Status), d.Status == "skipped" || d.Status == "failed"
	}, func() { a.loadDeliveries(id, true) })
}

// testDeliveryNotice says how a test delivery ended.
func testDeliveryNotice(status string) string {
	switch status {
	case "dispatched":
		return L("Test event delivered.")
	case "queued":
		return L("Test event queued for the session.")
	case "filtered":
		return L("Test event was filtered by the payload filter.")
	case "deduped":
		return L("Test event was deduplicated.")
	case "rate-capped":
		return L("Test event was rate-capped.")
	case "skipped":
		return L("Test event was skipped.")
	default:
		return L("Test event failed.")
	}
}

// webhookCurlExample is a copyable curl example and its help text for a
// webhook Automation, always with placeholders and never the real secret.
func webhookCurlExample(e gateway.Automation) (snippet, help string) {
	endpoint := cmp.Or(e.WebhookURL, e.WebhookPath)
	provider := strings.ToLower(strings.TrimSpace(e.WebhookProvider))
	if provider == "" {
		provider = automations.WebhookProviderGit
	}
	secretHelp := L("Replace <secret> with the webhook secret. The real secret is never shown here.")
	if endpoint == "" {
		return "", secretHelp
	}
	header := "curl -X POST '" + endpoint + "' \\\n  -H 'Content-Type: application/json' \\\n"
	switch provider {
	case automations.WebhookProviderGeneric:
		return header + "  -H 'X-Webhook-Secret: <secret>' \\\n  -d '{\"event\":\"test\",\"message\":\"hello\"}'", secretHelp
	case automations.WebhookProviderCodeup:
		return header + "  -H 'X-Codeup-Token: <secret>' \\\n  -H 'Codeup-Event: Merge Request Hook' \\\n  -d '{\"object_kind\":\"merge_request\",\"object_attributes\":{\"action\":\"open\",\"local_id\":1,\"project_id\":1}}'", secretHelp
	case automations.WebhookProviderGitHub:
		return header + "  -H 'X-GitHub-Event: ping' \\\n  -H 'X-Hub-Signature-256: sha256=<hmac>' \\\n  -d '{\"zen\":\"ping\"}'",
			L("X-Hub-Signature-256 is the HMAC-SHA256 of the request body using the webhook secret. Use Send test event to test without signing.")
	case automations.WebhookProviderGit:
		return header + "  -H 'X-GitHub-Event: ping' \\\n  -H 'X-Hub-Signature-256: sha256=<hmac>' \\\n  -d '{\"zen\":\"ping\"}'",
			L("GitHub uses X-Hub-Signature-256 (HMAC-SHA256 of the request body with the webhook secret); Codeup uses X-Codeup-Token. Use Send test event to test without signing.")
	default:
		return "", L("This provider requires its own signature headers. Use Send test event to test without signing.")
	}
}

// automationNextRun is an Automation's next scheduled run in words, or "".
func (a *App) automationNextRun(e gateway.Automation) string {
	return automationNextRunLabel(e, a.now())
}

func automationNextRunLabel(e gateway.Automation, now time.Time) string {
	if e.Paused || e.TriggerMode == automations.TriggerModeWebhook || e.NextRunAt == "" {
		return ""
	}
	if w := automations.When(e.NextRunAt, now); w != "" {
		return L("Next run %s", w)
	}
	return ""
}

// pausedReasonLabel says why an Automation was paused automatically.
func pausedReasonLabel(reason string) string {
	switch reason {
	case "Paused automatically after repeated failures.":
		return L("Paused automatically after repeated failures.")
	case "The session it delivers to was archived.":
		return L("The session it delivers to was archived.")
	case "Its Workstream was archived.":
		return L("Its Workstream was archived.")
	case "Paused because its listener Agent failed repeatedly.":
		return L("Paused because its listener Agent failed repeatedly.")
	}
	if reason == "" {
		return L("Paused automatically.")
	}
	return reason
}

// runNow starts a run of the Automation id at once; the Host refuses one
// while another works, and says so.
func (a *App) runNow(id string) {
	gw := a.cfg.Gateway
	if e := a.findAutomationNow(id); e != nil && e.TargetSessionID != "" {
		name := trimOr(e.Name, e.ID)
		a.actWith(id, l10n.N("run"), func() (string, bool) {
			d, err := gw.DeliverAutomation(a.ctx, id)
			if err != nil {
				return a.failure(l10n.N("run"), name, err), true
			}
			switch d.Status {
			case "dispatched":
				return L("Delivered to the session."), false
			case "queued":
				return L("Queued for the session."), false
			case "skipped":
				return L("Skipped: the session is not available."), true
			default:
				return L("Delivery failed."), true
			}
		}, func() {
			a.loadDeliveries(id, true)
		})
		return
	}
	a.act(id, l10n.N("run"), L("Started a run."), func() error {
		_, err := gw.RunAutomation(a.ctx, id)
		return err
	}, nil)
}

// automationRow opens the Automation, and shows a Run now button while the
// pointer is over it.
func (a *App) automationRow(id string, initial gateway.Automation) {
	k, t := a.kit, a.kit.T
	st := &a.automations
	cur := func() gateway.Automation {
		if e := a.findAutomation(id); e != nil {
			return *e
		}
		return initial
	}
	name := func() string {
		e := cur()
		return trimOr(e.Name, e.ID)
	}
	row := ui.Row().Key(id).Group().Style(
		rowMotion, s.Height(k.Px(56)), s.PaddingX(k.Px(12)), s.Gap(k.Px(8)), s.Align(s.Center),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border.Alpha(0.6)),
		s.Hover(s.Background(t.Muted.Alpha(0.5))),
	)
	row.Children(func() {
		open := ui.ButtonBase().Role(ui.RoleListItem).Label(name).OnClick(func() {
			a.Go(Route{Name: "automations", Automation: id})
		}).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start),
			s.Grow(1), s.MinWidth(0), s.AlignSelf(s.Stretch), s.Gap(k.Px(12)),
			s.Cursor(s.CursorPointer),
		)
		open.Children(func() {
			a.automationMark(cur)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(k.Px(2))).Children(func() {
				ui.Row().Style(s.MinWidth(0), s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
					kit.TextOf(k, name, 14, 20).Style(
						s.FontWeight(s.Medium), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
					)
					ui.Show(func() bool { return a.automationHasUnreadRun(id) }, func() {
						kit.Dot(k.Px(6), t.Info).Role(ui.RoleImage).Label(L("Unread")).Style(s.NoShrink(true))
					})
				})
				kit.TextOf(k, func() string { return a.summary(cur()) }, 12, 16).Style(
					s.TextColor(t.MutedForeground), s.SingleLine(true),
				)
			})
			kit.TextOf(k, func() string { return a.nextRun(cur()) }, 12, 16).Style(
				s.TextColor(t.MutedForeground), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
			)
		})
		starting := ui.NewMemo(func() bool {
			return st.actingSig.Get() == "run" && st.actingOnSig.Get() == id
		})
		ui.Show(func() bool { return !isRouteAutomation(cur()) }, func() {
			ui.Box().Style(
				s.Width(k.Px(28)), s.Height(k.Px(28)), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			).Children(func() {
				ui.Show(starting, func() {
					k.Spinner(14, t.MutedForeground).Role(ui.RoleImage).Label(L("Starting…"))
				}, func() {
					k.IconButton("play", "", 28).
						Label(func() string { return L("Run %s now", name()) }).
						Disabled(func() bool { return st.actingSig.Get() != "" }).
						OnClick(func() { a.runNow(id) }).
						Style(s.Opacity(0), s.GroupHover(s.Opacity(1)), s.Focused(s.Opacity(1)))
				})
			})
		})
	})
}

// factorySection lists the Factory automations on the Host's computer,
// each opening its page, with a way to move it to Droi; nothing when there
// are none.
func (a *App) factorySection() {
	k, t := a.kit, a.kit.T
	st := &a.automations
	hasFactory := ui.NewMemo(func() bool { return len(st.factorySig.Get()) > 0 })
	ui.Show(hasFactory, func() {
		title := L("Factory automations on this computer")
		if a.following() {
			title = L("Factory automations on %s", a.computerName())
		}
		ui.Column().Role(ui.RoleGroup).Label(title).Style(s.Gap(k.Px(4))).Children(func() {
			a.sectionTitle(title, func() string { return strconv.Itoa(len(st.factorySig.Get())) })
			k.Text(L("The Daemon runs these and syncs them to Factory, which can pause one it counts as missed. Move one to Droi to run it here without the sync."), 13, 20).Style(
				s.TextColor(t.MutedForeground),
			)
			ui.Column().Role(ui.RoleList).Label(title).Style(s.MarginTop(k.Px(4))).Children(func() {
				ui.For(st.factorySig, func(f gateway.FactoryAutomation) string { return f.ID }, func(initial gateway.FactoryAutomation) {
					a.factoryRow(initial.ID, initial)
				})
			})
		})
	})
}

// factorySchedule is a Factory automation's schedule as Droi keeps it once
// moved, which the Host gives: the expression and its own zone, "" for the
// Host's. One Droi cannot keep is as the Daemon has it.
func factorySchedule(f gateway.FactoryAutomation) (expr, ownZone string) {
	if f.LocalSchedule == "" {
		return f.Schedule, ""
	}
	return f.LocalSchedule, f.LocalTimezone
}

// factoryMark is a Factory automation's state at a glance: paused or not.
func (a *App) factoryMark(get func() gateway.FactoryAutomation) {
	k, t := a.kit, a.kit.T
	paused := ui.NewMemo(func() bool { return get().Paused })
	ui.Box().Style(
		s.Width(k.Px(16)), s.Height(k.Px(16)), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	).Children(func() {
		ui.Show(paused, func() {
			k.Icon("circle-pause", 14, t.MutedForeground).Role(ui.RoleImage).Label(L("Paused"))
		}, func() {
			kit.Dot(k.Px(8), t.MutedForeground.Alpha(0.6))
		})
	})
}

// factoryMove is a Factory automation's Move to Droi button, a spinner
// while it moves, or why it cannot move.
func (a *App) factoryMove(get func() gateway.FactoryAutomation, v kit.Variant) {
	k, t := a.kit, a.kit.T
	st := &a.automations
	ui.DynamicOn(func() string {
		f := get()
		switch {
		case f.TargetsSession:
			return "targets"
		case f.NotMovable != "":
			return "not-movable"
		case st.actingSig.Get() == "move" && st.movingSig.Get().ID == f.ID:
			return "moving"
		default:
			return "button"
		}
	}, func(mode string) {
		switch mode {
		case "targets":
			k.Text(L("Posts into an existing session, so it can’t move to Droi yet"), 12, 16).Style(
				s.TextColor(t.MutedForeground), s.MaxWidth(k.Px(220)), s.Shrink(1),
			)
		case "not-movable":
			k.Text(L("Its schedule never ran in Factory, so it can’t move to Droi"), 12, 16).Style(
				s.TextColor(t.MutedForeground), s.MaxWidth(k.Px(220)), s.Shrink(1),
			)
		case "moving":
			k.Spinner(14, t.MutedForeground).Role(ui.RoleImage).Label(L("Moving…"))
		default:
			k.SmallButton(v, L("Move to Droi"), "").
				Label(func() string {
					f := get()
					return L("Move %s to Droi", trimOr(f.Name, f.ID))
				}).
				Disabled(func() bool { return st.actingSig.Get() != "" }).
				OnClick(func() {
					st.movingSig.Set(ui.Untrack(get))
					st.confirmMoveSig.Set(true)
				})
		}
	})
}

// factoryRow opens the Factory automation's page, with its Move to Droi
// button beside.
func (a *App) factoryRow(id string, initial gateway.FactoryAutomation) {
	k, t := a.kit, a.kit.T
	cur := func() gateway.FactoryAutomation {
		if f := a.findFactory(id); f != nil {
			return *f
		}
		return initial
	}
	name := func() string {
		f := cur()
		return trimOr(f.Name, f.ID)
	}
	ui.Row().Key(id).Style(
		rowMotion, s.Height(k.Px(56)), s.PaddingX(k.Px(12)), s.Gap(k.Px(12)), s.Align(s.Center),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border.Alpha(0.6)),
		s.Hover(s.Background(t.Muted.Alpha(0.5))),
	).Children(func() {
		open := ui.ButtonBase().Role(ui.RoleListItem).Label(name).OnClick(func() {
			a.Go(Route{Name: "automations", Factory: id})
		}).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start),
			s.Grow(1), s.MinWidth(0), s.AlignSelf(s.Stretch), s.Gap(k.Px(12)),
			s.Cursor(s.CursorPointer),
		)
		open.Children(func() {
			a.factoryMark(cur)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(k.Px(2))).Children(func() {
				kit.TextOf(k, name, 14, 20).Style(s.FontWeight(s.Medium), s.SingleLine(true))
				kit.TextOf(k, func() string { return scheduleWords(factorySchedule(cur())) }, 12, 16).Style(
					s.TextColor(t.MutedForeground), s.SingleLine(true),
				)
			})
		})
		a.factoryMove(cur, kit.Outline)
	})
}

func (a *App) findFactory(id string) *gateway.FactoryAutomation {
	list := a.automations.factorySig.Get()
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}

// factoryView is a Factory automation's page: what it is, Move to Droi,
// and its runs, which the Daemon tagged.
func (a *App) factoryView(id string) {
	k, t := a.kit, a.kit.T
	st := &a.automations
	failedMsg := func() string {
		failed := st.listErrSig.Get()
		if st.listSig.Get() != nil && failed == "" {
			failed = st.factoryErrSig.Get()
		}
		return failed
	}
	ui.DynamicOn(func() string {
		if a.findFactory(id) != nil {
			return "loaded"
		}
		// The list or the Factory automations did not load: say so, not
		// that it is gone.
		if failedMsg() != "" {
			return "failed"
		}
		return "missing"
	}, func(state string) {
		switch state {
		case "missing":
			a.missingAutomation()
		case "failed":
			a.automationHeader(
				[]crumb{allAutomations(), staticCrumb(L("Factory automation"), "", Route{})},
				func() string { return L("Factory automation") }, nil, nil,
			)
			a.loadFailed(failedMsg, func() { a.loadAutomations(true) })
		case "loaded":
			cur := func() gateway.FactoryAutomation {
				if f := a.findFactory(id); f != nil {
					return *f
				}
				return gateway.FactoryAutomation{ID: id}
			}
			name := func() string {
				f := cur()
				return trimOr(f.Name, f.ID)
			}
			a.automationHeader([]crumb{allAutomations(), {label: name}}, name, func() {
				k.Text(L("Factory automation"), 12, 16).Style(
					s.FontWeight(s.Medium), s.TextColor(t.MutedForeground), s.PaddingX(k.Px(7)),
					s.Radius(k.Px(10)), s.Background(t.Muted), s.SingleLine(true), s.NoShrink(true),
				)
				ui.Show(func() bool { return cur().Paused }, func() {
					k.StatusPill(false, L("Paused"))
				})
			}, func() {
				ui.Show(func() bool { return cur().NotMovable == "" }, func() {
					a.factoryMove(cur, kit.Primary)
				})
			})
			a.automationNotice()
			ui.Show(func() bool {
				f := cur()
				return f.NotMovable != "" && !f.TargetsSession
			}, func() {
				// The Host's reason is English: it is the tooltip, not the line.
				msg := L("Its schedule never ran in Factory, so it can’t move to Droi")
				ui.Row().Role(ui.RoleStatus).Label(msg).Style(s.Gap(k.Px(8)), s.Align(s.Start)).Children(func() {
					k.Icon("circle-alert", 14, t.MutedForeground).Style(s.MarginTop(k.Px(3)))
					k.Text(msg, 13, 20).Tooltip(func() string { return cur().NotMovable }).Style(
						s.TextColor(t.Foreground), s.Grow(1), s.MinWidth(0),
					)
				})
			})
			ui.Column().Role(ui.RoleGroup).Label(L("Details")).Style(s.Gap(k.Px(8))).Children(func() {
				a.scheduleFact(func() (string, string) {
					f := cur()
					expr, zone := factorySchedule(f)
					if zone == "" && f.LocalSchedule != "" {
						zone = st.zoneSig.Get()
					}
					return expr, zone
				})
				workspace := func() string {
					f := cur()
					return trimOr(f.WorkingDirectory, f.Path)
				}
				ui.Show(func() bool { return workspace() != "" }, func() {
					a.fact(L("Workspace"), func() {
						kit.TextOf(k, workspace, 12, 20).Style(
							s.Font(k.Mono), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
						)
					})
				})
			})
			a.promptSection(func() string { return cur().Prompt })
			runs := func() []sessions.Summary { return a.daemonRunsOf(id) }
			ui.Column().Style(s.Gap(k.Px(4))).Children(func() {
				a.sectionTitle(L("Runs"), func() string {
					if n := len(runs()); n > 0 {
						return strconv.Itoa(n)
					}
					return ""
				})
				ui.Show(func() bool { return len(runs()) > 0 }, func() {
					a.daemonRunList(L("Runs"), runs)
				}, func() {
					k.Text(L("No runs yet."), 13, 20).Style(s.TextColor(t.MutedForeground), s.Padding(k.Px(8), 0))
				})
			})
		}
	})
}

// daemonRunList lists runs the Daemon made, each opening its Session.
func (a *App) daemonRunList(label string, runs func() []sessions.Summary) {
	ui.Column().Role(ui.RoleList).Label(label).Children(func() {
		ui.For(runs, func(x sessions.Summary) string { return x.SessionID }, func(initial sessions.Summary) {
			a.daemonRunRow(runs, initial.SessionID, initial)
		})
	})
}

// daemonRunRow is one of the Daemon's runs: its Session's title, what it
// is doing, and when it was last at work.
func (a *App) daemonRunRow(runs func() []sessions.Summary, sessionID string, initial sessions.Summary) {
	k, t := a.kit, a.kit.T
	st := &a.automations
	cur := func() sessions.Summary {
		for _, x := range runs() {
			if x.SessionID == sessionID {
				return x
			}
		}
		return initial
	}
	when := func() string {
		return automations.When(time.Unix(cur().UpdatedAt, 0).UTC().Format(time.RFC3339), a.now())
	}
	doing := func() activity.Activity {
		return st.busySig.Get()[sessionID]
	}
	b := ui.ButtonBase().Key(sessionID).Group().Role(ui.RoleListItem).
		Label(func() string { return L("Open run from %s", when()) }).
		OnClick(func() { a.Go(Route{Name: "session", SessionID: sessionID}) }).
		Style(
			rowMotion, s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start),
			s.Height(k.Px(40)), s.Gap(k.Px(10)), s.PaddingX(k.Px(12)),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border.Alpha(0.6)),
			s.Cursor(s.CursorPointer), s.Hover(s.Background(t.Muted.Alpha(0.5))),
		)
	b.Children(func() {
		ui.Box().Style(
			s.Width(k.Px(16)), s.Height(k.Px(16)), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		).Children(func() {
			ui.DynamicOn(doing, func(d activity.Activity) {
				switch d {
				case activity.NeedsInput:
					k.Icon("circle-alert", 14, t.Attention)
				case "":
					k.Icon("circle", 14, t.MutedForeground)
				default:
					k.Spinner(14, t.Info)
				}
			})
		})
		kit.TextOf(k, func() string { return cur().Title }, 13, 20).Style(
			s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
		)
		ui.DynamicOn(doing, func(d activity.Activity) {
			switch d {
			case activity.NeedsInput:
				k.Text(L("Waiting for your approval"), 13, 20).Style(
					s.TextColor(t.MutedForeground), s.SingleLine(true), s.NoShrink(true),
				)
			case "":
			default:
				k.Text(L("Running"), 13, 20).Style(
					s.TextColor(t.MutedForeground), s.SingleLine(true), s.NoShrink(true),
				)
			}
		})
		ui.Spacer()
		kit.TextOf(k, when, 12, 16).Style(
			s.TextColor(t.MutedForeground), s.FontFeatures("tnum"), s.NoShrink(true),
		)
		k.Icon("chevron-right", 14, t.MutedForeground).Style(s.Opacity(0), s.GroupHover(s.Opacity(1)))
	})
}

// confirmDialogPanel populates a dialog's backdrop and panel: title, body,
// Cancel, and the confirming button whose click closes it and calls confirmed.
func (a *App) confirmDialogPanel(backdrop, panel ui.Element, open *ui.Signal[bool], title, body string, button func(onConfirm func()), confirmed func()) {
	k, t := a.kit, a.kit.T
	sz := ui.Current().Size()
	backdrop.Style(s.Background(t.Scrim))
	panel.Role(ui.RoleAlertDialog).Label(title).Style(
		s.Width(func() s.Length { return s.Px(min(k.Px(420), sz.Get().Width-k.Px(32))) }),
		s.Padding(k.Px(20)), theme.Surface(t.Popover, t.Border, k.Px(12)),
		s.TextColor(t.PopoverForeground),
		s.Shadow(s.BoxShadow{Y: k.Px(20), Blur: k.Px(25), Spread: -k.Px(5), Color: t.Shadow}),
	)
	ui.Column().Style(s.Width(s.Fill), s.Gap(k.Px(6))).Children(func() {
		k.Text(title, 15, 22).Role(ui.RoleHeading).Style(s.FontWeight(s.Semibold))
		k.Text(body, 13, 20).Style(s.TextColor(t.MutedForeground))
		ui.Row().Style(s.Gap(k.Px(8)), s.Justify(s.End), s.MarginTop(k.Px(14))).Children(func() {
			k.SmallButton(kit.Outline, L("Cancel"), "").OnClick(func() { open.Set(false) })
			button(func() {
				open.Set(false)
				confirmed()
			})
		})
	})
}

// moveDialog asks before the Factory automation movingSig moves to Droi.
func (a *App) moveDialog() {
	st := &a.automations
	ui.DialogBase(st.confirmMoveSig, func(backdrop, panel ui.Element) {
		f := st.movingSig.Peek()
		body := L("Droi copies it, with its schedule in this computer’s time, and deletes it from Factory’s automations. The sessions of its past runs stay.")
		if a.following() {
			body = L("Droi copies it, with its schedule in %s’s time, and deletes it from Factory’s automations. The sessions of its past runs stay.", a.computerName())
		}
		a.confirmDialogPanel(backdrop, panel, st.confirmMoveSig, L("Move “%s” to Droi?", trimOr(f.Name, f.ID)), body,
			func(onConfirm func()) {
				a.kit.SmallButton(kit.Primary, L("Move to Droi"), "").
					Disabled(func() bool { return st.actingSig.Get() != "" }).
					OnClick(onConfirm)
			},
			func() { a.moveFactory(f) })
	})
}

// moveFactory has the Host copy the Factory automation f into Droi's and
// delete it from Factory's, then reads both lists again; moved from its
// page, the copy's page opens.
func (a *App) moveFactory(f gateway.FactoryAutomation) {
	gw := a.cfg.Gateway
	name := trimOr(f.Name, f.ID)
	var moved gateway.AutomationMoved
	a.actWith("", "move", func() (string, bool) {
		var err error
		moved, err = gw.MoveFactoryAutomation(a.ctx, f.ID)
		switch {
		case err != nil:
			if tr := troubleOf(err); tr == troubleElsewhere || tr == troubleGone {
				return a.failure("", name, err), true
			}
			return L("Could not move “%s”: %s", name, err), true
		case moved.DeleteError != "":
			return L("Copied “%s” to Droi, but it is still in Factory’s automations: %s. Delete it there so it does not run twice.", name, strings.TrimRight(moved.DeleteError, ".")), true
		case moved.Automation.Paused:
			return L("Moved “%s” to Droi. It stays paused.", name), false
		}
		return L("Moved “%s” to Droi.", name), false
	}, func() {
		if a.routeSig.Peek().Factory == f.ID && moved.Automation.ID != "" {
			a.putAutomation(moved.Automation)
			a.Go(Route{Name: "automations", Automation: moved.Automation.ID})
		}
	})
}

// findAutomation is the listed Automation id, nil when the list has none. Reactive.
func (a *App) findAutomation(id string) *gateway.Automation {
	list := a.automations.listSig.Get()
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}

// findAutomationNow is the non-tracking lookup of Automation id for handlers.
func (a *App) findAutomationNow(id string) *gateway.Automation {
	st := &a.automations
	st.init()
	list := st.listSig.Peek()
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}

// putAutomation puts e, as the Host saved it, in the list, until the list
// is read again.
func (a *App) putAutomation(e gateway.Automation) {
	st := &a.automations
	st.init()
	if sec := e.WebhookSecret; sec != "" {
		// The list never holds a secret: a create or rotate answer shows it
		// once, here, and the page reads it from freshSecretSig.
		secrets := maps.Clone(st.freshSecretSig.Peek())
		if secrets == nil {
			secrets = map[string]string{}
		}
		secrets[e.ID] = sec
		st.freshSecretSig.Set(secrets)
		e.WebhookSecret = ""
	}
	cur := st.listSig.Peek()
	next := make([]gateway.Automation, len(cur), len(cur)+1)
	copy(next, cur)
	for i := range next {
		if next[i].ID == e.ID {
			next[i] = e
			st.listSig.Set(next)
			return
		}
	}
	next = append(next, e)
	st.listSig.Set(next)
}

// missingAutomation is the page of an Automation the list does not have:
// not loaded yet, or gone.
func (a *App) missingAutomation() {
	k, t := a.kit, a.kit.T
	st := &a.automations
	loading := ui.NewMemo(func() bool {
		return st.listSig.Get() == nil && st.listErrSig.Get() == ""
	})
	ui.Show(loading, func() {
		a.automationHeader(
			[]crumb{allAutomations(), staticCrumb("…", "", Route{})},
			func() string { return "" }, nil, nil,
		)
		a.skeletonRows(L("Loading automation"), 2, 40)
	}, func() {
		a.automationHeader(
			[]crumb{allAutomations(), staticCrumb(L("Not found"), "", Route{})},
			func() string { return L("Automation not found") }, nil, nil,
		)
		k.Text(L("It may have been deleted."), 13, 20).Style(
			s.TextColor(t.MutedForeground), s.MarginTop(-k.Px(16)),
		)
	})
}

// fact is a line of an Automation's facts: a label and its value.
func (a *App) fact(label string, value func()) {
	k, t := a.kit, a.kit.T
	ui.Row().Style(s.Gap(k.Px(16)), s.Align(s.Start), s.MinHeight(k.Px(20))).Children(func() {
		k.Text(label, 13, 20).Style(
			s.TextColor(t.MutedForeground), s.Width(k.Px(96)), s.NoShrink(true), s.SingleLine(true),
		)
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(k.Px(8)), s.Align(s.Center)).Children(value)
	})
}

// sectionTitle heads a part of a page, with an optional reactive count beside it.
func (a *App) sectionTitle(title string, count func() string) {
	k, t := a.kit, a.kit.T
	ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
		k.Text(title, 13, 20).Role(ui.RoleHeading).Style(s.FontWeight(s.Semibold))
		if count != nil {
			ui.Show(func() bool { return count() != "" }, func() {
				kit.TextOf(k, count, 13, 20).Style(s.TextColor(t.MutedForeground), s.FontFeatures("tnum"))
			})
		}
	})
}

// modelName is the name of the model an Automation's runs use. Reactive.
func (a *App) modelName(id string) string {
	if id == "" {
		return L("Your default model")
	}
	if dv := a.sessionDefaults(); dv != nil {
		for _, m := range dv.Models {
			if m.ID == id {
				return m.Label
			}
		}
	}
	return id
}

// scheduleFact is a page's Schedule: the schedule in words, unless the
// words are the expression itself, then the expression and the zone it is
// read in.
func (a *App) scheduleFact(get func() (expr, zone string)) {
	k, t := a.kit, a.kit.T
	a.fact(L("Schedule"), func() {
		words := func() string {
			expr, _ := get()
			expr = strings.TrimSpace(expr)
			w := automations.Describe(expr, 0)
			if w == expr {
				return ""
			}
			return w
		}
		ui.Show(func() bool { return words() != "" }, func() {
			kit.TextOf(k, words, 13, 20).Style(s.SingleLine(true), s.NoShrink(true))
		})
		kit.TextOf(k, func() string {
			expr, zone := get()
			shown := strings.TrimSpace(expr)
			if zone != "" {
				shown += "  " + zone
			}
			return shown
		}, 12, 20).Style(
			s.Font(k.Mono), s.TextColor(t.MutedForeground), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
		)
	})
}

// permissionsLabel is what an Automation's runs may do without asking.
func permissionsLabel(autonomy string) string {
	if autonomy == "" {
		return L("Don’t ask")
	}
	if l, ok := models.AutonomyLabels[autonomy]; ok {
		return l10n.T(l)
	}
	return autonomy
}

func (a *App) automationView(id string) {
	k, t := a.kit, a.kit.T
	st := &a.automations
	c := ui.Current()
	c.Post(func() {
		a.loadRuns(id, false)
		a.loadDeliveries(id, false)
		if e := a.findAutomationNow(id); e != nil && e.TargetSessionID != "" {
			a.loadTargetSessions()
		}
	})
	if a.following() {
		// Another computer's Host tells of no change: read the runs again
		// when due, often while one is running.
		var cancelRuns func()
		ui.OnCleanup(func() {
			if cancelRuns != nil {
				cancelRuns()
			}
		})
		ui.Effect(func() {
			_ = st.runsSig.Get()
			_ = st.runsErrSig.Get()
			now := a.now()
			if cancelRuns != nil {
				cancelRuns()
				cancelRuns = nil
			}
			at := st.runsAt[id]
			if at.IsZero() {
				return
			}
			left := a.runsEvery(id) - now.Sub(at)
			if left <= 0 {
				c.Post(func() { a.loadRuns(id, false) })
				return
			}
			cancelRuns = c.After(left, func() { a.loadRuns(id, false) })
		})
	}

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
		starting := ui.NewMemo(func() bool { return st.actingSig.Get() == "run" })
		ui.Show(starting, func() {
			k.SmallButton(kit.Primary, L("Starting…"), "play").Label(L("Run now")).Disabled(busy).OnClick(func() {
				a.runNow(id)
			})
		}, func() {
			k.SmallButton(kit.Primary, L("Run now"), "play").Label(L("Run now")).Disabled(busy).OnClick(func() {
				a.runNow(id)
			})
		})
		ui.Show(func() bool { return cur().TriggerMode == automations.TriggerModeWebhook }, func() {
			k.SmallButton(kit.Outline, L("Send test event"), "send").Label(L("Send test event")).Disabled(busy).OnClick(func() {
				a.testAutomation(id)
			})
		})
		k.SmallButton(kit.Outline, L("Edit"), "pencil").Label(L("Edit automation")).Disabled(busy).OnClick(func() {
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
		ui.Row().Role(ui.RoleStatus).Label(func() string { return cur().Invalid }).Style(
			s.Gap(k.Px(8)), s.Align(s.Start),
		).Children(func() {
			k.Icon("circle-alert", 14, t.DestructiveForeground).Style(s.MarginTop(k.Px(3)))
			kit.TextOf(k, func() string { return cur().Invalid }, 13, 20).Style(
				s.TextColor(t.DestructiveForeground), s.Grow(1), s.MinWidth(0),
			)
		})
	})
	ui.Show(func() bool { e := cur(); return e.Paused && e.PausedReason != "" }, func() {
		ui.Row().Role(ui.RoleStatus).Label(func() string { return pausedReasonLabel(cur().PausedReason) }).Style(
			s.Gap(k.Px(8)), s.Align(s.Start), s.Padding(k.Px(6), k.Px(8)),
			s.Radius(k.Px(8)), s.Background(t.Muted.Alpha(0.5)),
		).Children(func() {
			k.Icon("circle-pause", 14, t.MutedForeground).Style(s.MarginTop(k.Px(3)))
			kit.TextOf(k, func() string { return pausedReasonLabel(cur().PausedReason) }, 12, 18).Style(
				s.TextColor(t.MutedForeground), s.Grow(1), s.MinWidth(0),
			)
		})
	})
	ui.Column().Role(ui.RoleGroup).Label(L("Details")).Style(s.Gap(k.Px(8))).Children(func() {
		isWebhook := ui.NewMemo(func() bool { return cur().TriggerMode == automations.TriggerModeWebhook })
		ui.Show(isWebhook, func() {
			a.fact(L("Trigger"), func() {
				kit.TextOf(k, func() string {
					e := cur()
					if e.TargetSessionID != "" {
						return L("Webhook · %s", webhookProviderLabel(e.WebhookProvider))
					}
					conc := e.MaxConcurrency
					if conc <= 0 {
						conc = automations.DefaultWebhookConcurrency
					}
					return L("Webhook · %s · up to %d parallel", webhookProviderLabel(e.WebhookProvider), conc)
				}, 13, 20).Style(s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
			})
			ui.Show(func() bool { return cur().PayloadRegex != "" }, func() {
				a.fact(L("Payload filter"), func() {
					kit.TextOf(k, func() string { return cur().PayloadRegex }, 12, 20).Style(
						s.Font(k.Mono), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
					)
				})
			})
			ui.Show(func() bool { return cur().MaxRunsPerHour > 0 }, func() {
				a.fact(L("Hourly limit"), func() {
					kit.TextOf(k, func() string { return strconv.Itoa(cur().MaxRunsPerHour) }, 13, 20).Style(
						s.SingleLine(true), s.FontFeatures("tnum"),
					)
				})
			})
			ui.Show(func() bool { return cur().MaxRunsPerDay > 0 }, func() {
				a.fact(L("Daily limit"), func() {
					kit.TextOf(k, func() string { return strconv.Itoa(cur().MaxRunsPerDay) }, 13, 20).Style(
						s.SingleLine(true), s.FontFeatures("tnum"),
					)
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
				kit.TextOf(k, endpoint, 12, 20).Style(
					s.Font(k.Mono), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				)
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
			a.fact(L("curl example"), func() {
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
							kit.TextOf(k, snippet, 11, 17).Style(
								s.Font(k.Mono), s.TextColor(t.Foreground),
							)
						})
						kit.TextOf(k, help, 11, 16).Style(s.TextColor(t.MutedForeground))
					})
					ui.Show(func() bool { return snippet() != "" }, func() {
						k.IconButton("copy", L("Copy curl example"), 24).OnClick(func() {
							if s := snippet(); s != "" {
								a.copyToClipboard(s)
								st.noticeSig.Set(automationNoticeState{text: L("Copied curl example."), at: a.cfg.Now()})
							}
						})
					})
				})
			})
			a.fact(L("Secret"), func() {
				ui.Show(func() bool { return freshSecret() != "" }, func() {
					ui.Column().Style(s.Gap(k.Px(4)), s.Grow(1), s.MinWidth(0)).Children(func() {
						k.Text(L("Copy this secret now. It will not be shown again."), 12, 18).Style(
							s.TextColor(t.MutedForeground), s.Shrink(1), s.MinWidth(0),
						)
						ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Center)).Children(func() {
							kit.TextOf(k, freshSecret, 12, 20).Style(
								s.Font(k.Mono), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
							)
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
				k.SmallButton(kit.Outline, L("Rotate"), "refresh-cw").
					Label(L("Rotate webhook secret")).
					Disabled(busy).
					OnClick(func() { a.rotateWebhookSecret(id) })
			})
		}, func() {
			a.scheduleFact(func() (string, string) {
				e := cur()
				return e.Schedule, trimOr(e.Zone, e.Timezone)
			})
			a.fact(L("Next run"), func() {
				kit.TextOf(k, func() string { return a.nextRun(cur()) }, 13, 20).Style(
					s.FontFeatures("tnum"), s.SingleLine(true),
				)
			})
		})
		lastRunWhen := func() string {
			e := cur()
			if e.LastRun == nil {
				return ""
			}
			return automations.When(e.LastRun.StartedAt, a.now())
		}
		ui.Show(func() bool { return lastRunWhen() != "" }, func() {
			a.fact(L("Last run"), func() {
				kit.TextOf(k, lastRunWhen, 13, 20).Style(s.FontFeatures("tnum"), s.SingleLine(true))
				kit.TextOf(k, func() string {
					if lr := cur().LastRun; lr != nil {
						return l10n.T(automations.RunLabel(lr.Status))
					}
					return ""
				}, 13, 20).Style(s.TextColor(t.MutedForeground), s.SingleLine(true))
			})
		})
		ui.Show(func() bool { return cur().TargetSessionID == "" }, func() {
			a.fact(L("Model"), func() {
				kit.TextOf(k, func() string { return a.modelName(cur().Model) }, 13, 20).Style(
					s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				)
				ui.Show(func() bool { return cur().ReasoningEffort != "" }, func() {
					kit.TextOf(k, func() string { return settingsview.EffortLabel(cur().ReasoningEffort) }, 13, 20).Style(
						s.TextColor(t.MutedForeground), s.SingleLine(true), s.NoShrink(true),
					)
				})
			})
			a.fact(L("Permissions"), func() {
				kit.TextOf(k, func() string { return permissionsLabel(cur().Autonomy) }, 13, 20).Style(s.SingleLine(true))
			})
			a.fact(L("Workspace"), func() {
				ui.Show(func() bool { return cur().WorkingDirectory != "" }, func() {
					kit.TextOf(k, func() string { return cur().WorkingDirectory }, 12, 20).Style(
						s.Font(k.Mono), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
					)
				}, func() {
					k.Text(L("Its own folder in Droi’s data"), 13, 20).Tooltip(func() string { return cur().Folder }).Style(
						s.TextColor(t.MutedForeground), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
					)
				})
			})
		})
	})
	a.promptSection(func() string { return cur().Prompt })
	a.runsList(id)
	earlier := func() []sessions.Summary {
		e := cur()
		if e.ForkedFrom == "" {
			return nil
		}
		return a.daemonRunsOfMoved(e)
	}
	ui.Show(func() bool { return len(earlier()) > 0 }, func() {
		ui.Column().Style(s.Gap(k.Px(4))).Children(func() {
			a.sectionTitle(L("Earlier runs in Factory"), func() string { return strconv.Itoa(len(earlier())) })
			a.daemonRunList(L("Earlier runs in Factory"), earlier)
		})
	})
	ui.Show(func() bool { return cur().TargetSessionID != "" }, func() {
		a.fact(L("Deliver to"), func() {
			ui.DynamicOn(func() string {
				label, current := a.targetInfo(cur().TargetSessionID)
				return label + "\x00" + current
			}, func(encoded string) {
				label, current, _ := strings.Cut(encoded, "\x00")
				if current == "" {
					k.Text(label, 13, 20).Style(s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
					return
				}
				b := ui.ButtonBase().Role(ui.RoleLink).Label(label).
					OnClick(func() { a.Go(Route{Name: "session", SessionID: current}) }).
					Style(s.Padding(0), s.Height(k.Px(20)), s.AlignSelf(s.Start), s.Cursor(s.CursorPointer))
				b.Children(func() {
					k.Text(label, 13, 20).Style(s.TextColor(t.Tint), s.SingleLine(true))
				})
			})
		})
		a.fact(L("Delivery"), func() {
			kit.TextOf(k, func() string { return deliveryModeLabel(cur().DeliveryMode) }, 13, 20).Style(s.SingleLine(true))
		})
		ui.Show(func() bool { return cur().OwnedOnly }, func() {
			a.fact(L("Ownership"), func() {
				kit.TextOf(k, func() string { return L("Only this Workstream's PRs and branches") }, 13, 20).Style(s.SingleLine(true))
			})
		})
	})
	a.deliveriesList(id)
}

// promptSection is a page's prompt, its first lines while it is long and
// folded.
func (a *App) promptSection(prompt func() string) {
	k, t := a.kit, a.kit.T
	st := &a.automations
	long := ui.NewMemo(func() bool { return longPrompt(prompt()) })
	folded := ui.NewMemo(func() bool { return long.Get() && !st.promptOpenSig.Get() })
	ui.Column().Style(s.Gap(k.Px(8))).Children(func() {
		a.sectionTitle(L("Prompt"), nil)
		ui.Column().Style(
			s.Padding(k.Px(10), k.Px(12)), s.Radius(k.Px(8)), s.Background(t.Muted.Alpha(0.5)),
		).Children(func() {
			kit.TextOf(k, prompt, 13, 20).Style(
				s.TextColor(t.Foreground),
				s.When(folded, s.MaxLines(promptLines)),
			)
		})
		ui.Show(long, func() {
			a.promptToggle()
		})
	})
}

// promptLines is how much of a long prompt an Automation's page shows
// until it is opened, so that its runs stay in view.
const promptLines = 4

// longPrompt is whether the prompt may need more than promptLines. Text
// reports no lines it cut, so this counts: 160 characters of Chinese fill
// four lines down to a 520px column.
func longPrompt(p string) bool {
	return strings.Count(p, "\n") >= promptLines || utf8.RuneCountInString(p) > 160
}

// promptToggle shows the whole prompt of the Automation, or its first lines.
func (a *App) promptToggle() {
	k, t := a.kit, a.kit.T
	st := &a.automations
	label := func() string {
		if st.promptOpenSig.Get() {
			return L("Show less")
		}
		return L("Show full prompt")
	}
	b := ui.ButtonBase().Label(label).Expanded(st.promptOpenSig).OnClick(func() {
		st.promptOpenSig.Set(!st.promptOpenSig.Peek())
	}).Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.AlignSelf(s.Start),
		s.Height(k.Px(24)), s.Gap(k.Px(4)), s.PaddingX(k.Px(6)),
		s.Margin(-k.Px(4), 0, 0, -k.Px(6)), s.Radius(k.Px(8)), s.Cursor(s.CursorPointer),
		s.TextColor(t.MutedForeground), s.Hover(s.TextColor(t.Foreground)),
	)
	b.Children(func() {
		kit.TextOf(k, label, 12, 16)
		k.Icon("chevron-right", 12, s.Color{}).Style(
			s.Rotate(func() float32 {
				if st.promptOpenSig.Get() {
					return -90
				}
				return 90
			}),
		)
	})
}

// rotateWebhookSecret generates a new webhook secret for Automation id and
// updates the cached Automation immediately so a stale list read cannot serve
// the old secret to Copy.
func (a *App) rotateWebhookSecret(id string) {
	gw := a.cfg.Gateway
	st := &a.automations
	var nextSecret string
	a.act(id, l10n.N("rotate secret"), L("Rotated webhook secret. Update it in GitHub or Codeup."), func() error {
		var err error
		nextSecret, err = gw.RotateAutomationWebhookSecret(a.ctx, id)
		return err
	}, func() {
		st.loadGen++
		if nextSecret != "" {
			secrets := maps.Clone(st.freshSecretSig.Peek())
			if secrets == nil {
				secrets = map[string]string{}
			}
			secrets[id] = nextSecret
			st.freshSecretSig.Set(secrets)
		}
	})
}

// setPaused pauses the Automation id, or resumes it.
func (a *App) setPaused(id string, pause bool) {
	action, done := l10n.N("resume"), L("Resumed. It runs on its schedule again.")
	if pause {
		action, done = l10n.N("pause"), L("Paused. Run now still starts a run.")
	}
	if e := a.findAutomationNow(id); e != nil && isRouteAutomation(*e) {
		done = L("Resumed. The router receives events again.")
		if pause {
			done = L("Paused. The router skips events until resumed.")
		}
	}
	gw := a.cfg.Gateway
	a.act(id, action, done, func() error { return gw.PauseAutomation(a.ctx, id, pause) }, nil)
}

// deleteDialog asks before the Automation shown goes.
func (a *App) deleteDialog() {
	st := &a.automations
	ui.DialogBase(st.confirmDeleteSig, func(backdrop, panel ui.Element) {
		e := a.findAutomationNow(a.routeSig.Peek().Automation)
		if e == nil {
			return
		}
		id, name := e.ID, trimOr(e.Name, e.ID)
		gw := a.cfg.Gateway
		a.confirmDialogPanel(backdrop, panel, st.confirmDeleteSig, L("Delete “%s”?", name),
			L("It stops running and its folder in Droi’s data is removed. The sessions of its past runs stay."),
			func(onConfirm func()) {
				a.dangerButton(L("Delete"), func() bool { return st.actingSig.Get() != "" }, onConfirm)
			},
			func() {
				a.act("", l10n.N("delete"), L("Deleted “%s”.", name), func() error { return gw.DeleteAutomation(a.ctx, id) },
					func() { a.Go(Route{Name: "automations"}) })
			})
	})
}

func deliveryModeLabel(mode string) string {
	if mode == automations.DeliveryModeNotice {
		return L("Notice only")
	}
	return L("Wake the session")
}

// deliveryStatusLabel is a delivery's status in the window's language.
func deliveryStatusLabel(status string) string {
	switch status {
	case "queued":
		return L("Queued")
	case "dispatched":
		return L("Dispatched")
	case "filtered":
		return L("Filtered")
	case "deduped":
		return L("Deduped")
	case "rate-capped":
		return L("Rate-capped")
	case "skipped":
		return L("Skipped")
	case "failed":
		return L("Failed")
	}
	return status
}

func deliveryFilterOptions() []kit.Option {
	return []kit.Option{
		{Value: "", Label: L("All statuses")},
		{Value: "queued", Label: L("Queued")},
		{Value: "dispatched", Label: L("Dispatched")},
		{Value: "filtered", Label: L("Filtered")},
		{Value: "deduped", Label: L("Deduped")},
		{Value: "rate-capped", Label: L("Rate-capped")},
		{Value: "skipped", Label: L("Skipped")},
		{Value: "failed", Label: L("Failed")},
	}
}

// deliveriesList is an Automation's delivery records: when, how they ended
// and what they carried, with a status filter.
func (a *App) deliveriesList(id string) {
	k, t := a.kit, a.kit.T
	st := &a.automations
	deliveriesOf := func() ([]gateway.AutomationDelivery, bool) {
		list, loaded := st.deliveriesSig.Get()[id]
		return list, loaded
	}
	filter := func() string { return st.deliveryStatusSig.Get() }
	shownOf := func() []gateway.AutomationDelivery {
		list, _ := deliveriesOf()
		want := filter()
		if want == "" {
			return list
		}
		var out []gateway.AutomationDelivery
		for _, d := range list {
			if d.Status == want {
				out = append(out, d)
			}
		}
		return out
	}
	ui.Column().Style(s.Gap(k.Px(4))).Children(func() {
		a.sectionTitle(L("Events"), func() string {
			list, _ := deliveriesOf()
			if len(list) > 0 {
				return strconv.Itoa(len(list))
			}
			return ""
		})
		ui.Show(func() bool {
			list, loaded := deliveriesOf()
			return loaded && len(list) > 0
		}, func() {
			ui.Row().Style(s.PaddingX(k.Px(8)), s.Gap(k.Px(8)), s.Align(s.Center)).Children(func() {
				k.FieldSelect(L("Event status"), st.deliveryStatusSig, deliveryFilterOptions())
			})
		})
		ui.DynamicOn(func() string {
			list, loaded := deliveriesOf()
			errMsg := st.deliveriesErrSig.Get()[id]
			switch {
			case errMsg != "" && !loaded:
				return "failed"
			case !loaded:
				return "loading"
			case len(list) == 0:
				return "empty"
			case len(shownOf()) == 0:
				return "nomatch"
			default:
				return "list"
			}
		}, func(state string) {
			switch state {
			case "failed":
				a.loadFailed(func() string { return L("Events did not load: %s", st.deliveriesErrSig.Get()[id]) }, func() { a.loadDeliveries(id, true) })
			case "loading":
				a.skeletonRows(L("Loading events"), 2, 40)
			case "empty":
				k.Text(L("No events yet."), 13, 20).Style(
					s.TextColor(t.MutedForeground), s.Padding(k.Px(8), 0),
				)
			case "nomatch":
				k.Text(L("No events with this status."), 13, 20).Style(
					s.TextColor(t.MutedForeground), s.Padding(k.Px(8), 0),
				)
			case "list":
				ui.Column().Role(ui.RoleList).Label(L("Events")).Children(func() {
					ui.For(shownOf, func(d gateway.AutomationDelivery) string { return d.ID }, func(initial gateway.AutomationDelivery) {
						a.deliveryRow(id, initial)
					})
				})
			}
		})
	})
}

// deliveryDetail shows the event summary, or the ownership route/filter audit
// when a delivery was filtered or routed by the Ownership Index.
func deliveryDetail(d gateway.AutomationDelivery) string {
	if d.RouteOutcome == "filtered" && d.RouteReason != "" {
		return "filtered (" + d.RouteReason + ")"
	}
	if d.RouteOutcome == "routed" && d.RouteReason != "" {
		audit := "routed -> " + cmp.Or(d.RouteTarget, "workstream") + " (" + d.RouteReason + ")"
		if d.Summary != "" {
			return audit + " · " + d.Summary
		}
		return audit
	}
	return cmp.Or(d.Summary, d.Reason, d.EventKey)
}

func (a *App) deliveryRow(automationID string, initial gateway.AutomationDelivery) {
	k, t := a.kit, a.kit.T
	st := &a.automations
	cur := func() gateway.AutomationDelivery {
		for _, d := range st.deliveriesSig.Get()[automationID] {
			if d.ID == initial.ID {
				return d
			}
		}
		return initial
	}
	detail := func() string {
		return deliveryDetail(cur())
	}
	statusText := func() string {
		d := cur()
		if d.RouteOutcome == "filtered" && d.RouteReason != "" {
			return ""
		}
		return deliveryStatusLabel(d.Status)
	}
	ui.Row().Role(ui.RoleListItem).Label(func() string {
		d := cur()
		st := deliveryStatusLabel(d.Status)
		if d.RouteOutcome == "filtered" && d.RouteReason != "" {
			return detail()
		}
		return st + " " + detail()
	}).Style(s.Gap(k.Px(12)), s.Align(s.Center), s.Padding(k.Px(8), k.Px(8))).Children(func() {
		kit.TextOf(k, func() string {
			d := cur()
			if d.At == "" {
				return ""
			}
			return automations.When(d.At, a.now())
		}, 12, 18).Style(s.TextColor(t.MutedForeground), s.NoShrink(true), s.FontFeatures("tnum"))
		kit.TextOf(k, statusText, 12, 18).Style(
			s.NoShrink(true),
			s.TextColor(func() s.Color {
				if cur().Status == "failed" {
					return t.DestructiveForeground
				}
				return t.MutedForeground
			}),
		)
		kit.TextOf(k, detail, 12, 18).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true))
	})
}

func (a *App) runsList(id string) {
	k, t := a.kit, a.kit.T
	st := &a.automations
	runsOf := func() ([]gateway.AutomationRun, bool) {
		runs, loaded := st.runsSig.Get()[id]
		return runs, loaded
	}
	ui.Column().Style(s.Gap(k.Px(4))).Children(func() {
		a.sectionTitle(L("Runs"), func() string {
			runs, _ := runsOf()
			if len(runs) > 0 {
				return strconv.Itoa(len(runs))
			}
			return ""
		})
		ui.DynamicOn(func() string {
			runs, loaded := runsOf()
			errMsg := st.runsErrSig.Get()[id]
			switch {
			case errMsg != "" && !loaded:
				return "failed"
			case !loaded:
				return "loading"
			case len(runs) == 0:
				return "empty"
			default:
				return "list"
			}
		}, func(state string) {
			switch state {
			case "failed":
				a.loadFailed(func() string { return L("Runs did not load: %s", st.runsErrSig.Get()[id]) }, func() { a.loadRuns(id, true) })
			case "loading":
				a.skeletonRows(L("Loading runs"), 2, 40)
			case "empty":
				k.Text(L("No runs yet. Run it now, or wait for its schedule."), 13, 20).Style(
					s.TextColor(t.MutedForeground), s.Padding(k.Px(8), 0),
				)
			case "list":
				ui.Column().Role(ui.RoleList).Label(L("Runs")).Children(func() {
					ui.For(func() []gateway.AutomationRun {
						runs, _ := runsOf()
						return runs
					}, func(r gateway.AutomationRun) string { return r.RunID }, func(initial gateway.AutomationRun) {
						a.runRow(id, initial.RunID, initial)
					})
				})
			}
		})
	})
}

func (a *App) runRow(automationID, runID string, initial gateway.AutomationRun) {
	k, t := a.kit, a.kit.T
	st := &a.automations
	cur := func() gateway.AutomationRun {
		for _, r := range st.runsSig.Get()[automationID] {
			if r.RunID == runID {
				return r
			}
		}
		return initial
	}
	started := func() string { return automations.When(cur().StartedAt, a.now()) }
	status := func() string {
		r := cur()
		if a.runLive(r.SessionID) {
			return "Running"
		}
		return automations.RunLabel(r.Status)
	}
	waiting := func() bool { return st.waitingSig.Get()[cur().SessionID] }
	label := func() string {
		if waiting() {
			return L("Waiting for your approval")
		}
		return l10n.T(status())
	}
	unread := func() bool {
		r := cur()
		sid := r.SessionID
		if sid == "" || a.runLive(sid) {
			return false
		}
		return a.unreadSessions()[sid]
	}
	b := ui.ButtonBase().Key(runID).Group().Role(ui.RoleListItem).
		Label(func() string { return L("Open run from %s", started()) }).
		Disabled(func() bool { return cur().SessionID == "" }).
		OnClick(func() {
			if sid := ui.Untrack(cur).SessionID; sid != "" {
				a.Go(Route{Name: "session", SessionID: sid})
			}
		}).
		Style(
			rowMotion, s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start),
			s.Height(k.Px(40)), s.Gap(k.Px(10)), s.PaddingX(k.Px(12)),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border.Alpha(0.6)),
			s.Cursor(s.CursorPointer), s.Hover(s.Background(t.Muted.Alpha(0.5))),
		)
	b.Children(func() {
		ui.Box().Style(
			s.Width(k.Px(16)), s.Height(k.Px(16)), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		).Children(func() {
			ui.DynamicOn(func() string {
				if waiting() {
					return "waiting"
				}
				return status()
			}, func(kind string) {
				switch kind {
				case "waiting":
					k.Icon("circle-alert", 14, t.Attention)
				case "Running":
					k.Spinner(14, t.Info)
				case "Succeeded":
					k.Icon("circle-check", 14, t.Success)
				case "Failed":
					k.Icon("circle-x", 14, t.DestructiveForeground)
				case "Interrupted":
					k.Icon("circle-slash", 14, t.MutedForeground)
				default:
					k.Icon("circle-dashed", 14, t.MutedForeground)
				}
			})
		})
		kit.TextOf(k, label, 13, 20).Style(
			s.SingleLine(true), s.NoShrink(true), s.When(unread, s.FontWeight(s.Medium)),
		)
		ui.Show(unread, func() {
			kit.Dot(k.Px(6), t.Info).Role(ui.RoleImage).Label(L("Unread"))
		})
		ui.Show(func() bool { return cur().Trigger == "catch-up" }, func() {
			k.Text(L("Catch-up"), 11, 16).Style(
				s.TextColor(t.MutedForeground), s.SingleLine(true), s.NoShrink(true),
				s.PaddingX(k.Px(6)), s.Radius(k.Px(4)), s.Background(t.Muted),
			)
		})
		ui.Show(func() bool { return cur().Trigger == "webhook" }, func() {
			k.Text(L("Webhook"), 11, 16).Style(
				s.TextColor(t.MutedForeground), s.SingleLine(true), s.NoShrink(true),
				s.PaddingX(k.Px(6)), s.Radius(k.Px(4)), s.Background(t.Muted),
			)
		})
		ui.Show(func() bool { return cur().EventSummary != "" }, func() {
			summaryText := func() string { return cur().EventSummary }
			kit.TextOf(k, summaryText, 12, 18).Tooltip(summaryText).Style(
				s.Font(k.Mono), s.TextColor(t.MutedForeground), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
			)
		})
		ui.Show(func() bool { return cur().Error != "" }, func() {
			errText := func() string { return l10n.T(cur().Error) }
			kit.TextOf(k, errText, 13, 20).Tooltip(errText).Style(
				s.TextColor(t.MutedForeground), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
			)
		})
		ui.Spacer()
		kit.TextOf(k, started, 12, 16).Style(
			s.TextColor(t.MutedForeground), s.FontFeatures("tnum"), s.NoShrink(true),
		)
		k.Icon("chevron-right", 14, t.MutedForeground).Style(s.Opacity(0), s.GroupHover(s.Opacity(1)))
	})
}

// zone is the time zone the form's schedule is saved with: the
// Automation's own for a Custom one, else "" for the Host's computer's. Reactive.
func (f *automationForm) zone() string {
	if f.repeatSig.Get() == automations.Custom {
		return f.timezoneSig.Get()
	}
	return ""
}

// schedule is the form's schedule as five cron fields, read in its zone. Reactive.
func (f *automationForm) schedule() (string, error) {
	rep := f.repeatSig.Get()
	sc := automations.Schedule{Repeat: rep, Weekday: f.weekdaySig.Get(), Custom: f.customSig.Get()}
	switch rep {
	case automations.Hourly:
		m, err := strconv.Atoi(strings.TrimSpace(f.minuteSig.Get()))
		if err != nil || m < 0 || m > 59 {
			return "", errors.New(L("Enter a minute between 0 and 59."))
		}
		sc.Minute = m
	case automations.Daily, automations.Weekdays, automations.Weekly:
		h, m, ok := automations.ParseClock(f.clockSig.Get())
		if !ok {
			return "", errors.New(L("Enter the time as hours and minutes, for example 09:30."))
		}
		sc.Hour, sc.Minute = h, m
	default:
		expr := strings.TrimSpace(sc.Custom)
		if expr == "" {
			return "", errors.New(L("Enter five cron fields, such as 0 9 * * 1-5."))
		}
		if _, err := automations.ParseCron(expr); err != nil {
			return "", errors.New(L("Cron expression not understood: %s. Use five fields, such as 0 9 * * 1-5.", err))
		}
	}
	return sc.Expression(0), nil
}

// formField is a field of the editor: its label above it, and under it
// what is wrong with it, or else help.
func (a *App) formField(label string, help, problem func() string, body func()) {
	k, t := a.kit, a.kit.T
	ui.Column().Style(s.Gap(k.Px(6))).Children(func() {
		k.Text(label, 13, 20).Style(s.FontWeight(s.Medium))
		body()
		ui.DynamicOn(func() string {
			if problem != nil && problem() != "" {
				return "problem"
			}
			if help != nil && help() != "" {
				return "help"
			}
			return ""
		}, func(kind string) {
			switch kind {
			case "problem":
				ui.Row().Role(ui.RoleStatus).Label(problem).Style(s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
					k.Icon("circle-alert", 12, t.DestructiveForeground)
					kit.TextOf(k, problem, 12, 18).Style(
						s.TextColor(t.DestructiveForeground), s.Grow(1), s.MinWidth(0),
					)
				})
			case "help":
				kit.TextOf(k, help, 12, 18).Style(s.TextColor(t.MutedForeground))
			}
		})
	})
}

// hostZone is the time zone of the Host's computer, which a schedule
// without one of its own is read in: as the Host answered it, else as it
// gave it with e; "" until known. Reactive.
func (a *App) hostZone(e *gateway.Automation) string {
	if z := a.automations.zoneSig.Get(); z != "" {
		return z
	}
	if e != nil && e.Timezone == "" {
		return e.Zone
	}
	return ""
}

func repeatSelectOptions() []kit.Option {
	opts := make([]kit.Option, len(automations.Repeats))
	for i, r := range automations.Repeats {
		opts[i] = kit.Option{Value: string(r), Label: l10n.T(automations.RepeatLabels[r])}
	}
	return opts
}

func weekdaySelectOptions() []kit.Option {
	opts := make([]kit.Option, 7)
	for i := range 7 {
		d := time.Weekday((i + 1) % 7)
		opts[i] = kit.Option{Value: strconv.Itoa(int(d)), Label: automations.WeekdayShort(d)}
	}
	return opts
}

// scheduleEditorField is the Schedule field shared by the Automations page
// and a Workstream's New automation form.
func (a *App) scheduleEditorField(f *automationForm, initial *gateway.Automation) {
	k, t := a.kit, a.kit.T
	problem := func() string {
		if f.errOnSig.Get() == "schedule" {
			return f.errSig.Get()
		}
		return ""
	}
	a.formField(L("Schedule"), func() string { return a.schedulePreview(f, a.hostZone(initial)) }, problem, func() {
		ui.Row().Children(func() {
			k.SegmentedWith(L("Repeat"), func() string { return string(f.repeatSig.Get()) }, repeatSelectOptions, func(next string) {
				f.repeatSig.Set(automations.Repeat(next))
				f.errSig.Set("")
				f.errOnSig.Set("")
			})
		})
		ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Center), s.MarginTop(k.Px(2))).Children(func() {
			ui.DynamicOn(f.repeatSig.Get, func(rep automations.Repeat) {
				switch rep {
				case automations.Hourly:
					k.Text(L("At minute"), 13, 20).Style(s.TextColor(t.MutedForeground), s.NoShrink(true))
					k.Field(f.minuteSig, L("Minute past the hour"), "00", true, false).Style(
						s.Grow(0), s.Basis(k.Px(64)), s.NoShrink(true),
					)
					k.Text(L("past each hour"), 13, 20).Style(s.TextColor(t.MutedForeground), s.NoShrink(true))
				case automations.Custom:
					k.Field(f.customSig, L("Cron expression"), "0 9 * * 1-5", true, false)
					ui.Show(func() bool { return f.timezoneSig.Get() != "" }, func() {
						label := L("Use this computer’s time")
						if a.following() {
							label = L("Use %s’s time", a.computerName())
						}
						k.SmallButton(kit.Ghost, label, "").OnClick(func() {
							f.timezoneSig.Set("")
						}).Style(s.Height(k.Px(36)), s.NoShrink(true))
					})
				default:
					if rep == automations.Weekly {
						k.SegmentedWith(L("Day of the week"), func() string { return strconv.Itoa(int(f.weekdaySig.Get())) }, weekdaySelectOptions, func(next string) {
							d, _ := strconv.Atoi(next)
							f.weekdaySig.Set(time.Weekday(d))
						})
					}
					k.Text(L("At"), 13, 20).Style(s.TextColor(t.MutedForeground), s.NoShrink(true))
					k.Field(f.clockSig, L("Time of day"), "09:00", true, false).Style(
						s.Grow(0), s.Basis(k.Px(88)), s.NoShrink(true),
					)
				}
			})
		})
	})
}

// schedulePreview is the form's schedule in words, with the zone it is
// read in, or the help of a Custom one not yet understood. Reactive.
func (a *App) schedulePreview(f *automationForm, hostZone string) string {
	own := f.zone()
	expr, err := f.schedule()
	if err != nil {
		switch {
		case f.repeatSig.Get() != automations.Custom:
			return ""
		case own != "":
			return L("Five cron fields, in the %s time zone, such as 0 9 * * 1-5.", own)
		case a.following():
			return L("Five cron fields, in %s’s time, such as 0 9 * * 1-5.", a.computerName())
		}
		return L("Five cron fields, in this computer’s time, such as 0 9 * * 1-5.")
	}
	words := automations.Describe(expr, 0)
	switch {
	case own != "":
		return L("%s, in the %s time zone.", words, own)
	case hostZone == "":
		return ""
	case a.following():
		return L("%s, in %s’s time (%s).", words, a.computerName(), hostZone)
	}
	return L("%s, in this computer’s time (%s).", words, hostZone)
}

// permissionOptions are the choices of what a run may do without asking.
func permissionOptions() []kit.Option {
	opts := []kit.Option{{Value: "", Label: L("Don’t ask")}}
	for _, l := range []string{"low", "medium", "high"} {
		opts = append(opts, kit.Option{Value: l, Label: l10n.T(models.AutonomyLabels[l])})
	}
	return opts
}

// automationEditor is the form of a new Automation (id == "") or of id.
func (a *App) automationEditor(id string) {
	k, t := a.kit, a.kit.T
	st := &a.automations
	st.formGen++
	var initial *gateway.Automation
	if id != "" {
		if found := a.findAutomationNow(id); found != nil {
			cp := *found
			initial = &cp
		}
	}
	f := newAutomationForm(initial)
	if initial != nil && initial.TargetSessionID != "" {
		ui.Current().Post(func() { a.loadTargetSessions() })
	}

	choices := func() []models.Choice {
		if dv := a.sessionDefaults(); dv != nil {
			return dv.Models
		}
		return nil
	}
	problem := func(field string) func() string {
		return func() string {
			if f.errOnSig.Get() == field {
				return f.errSig.Get()
			}
			return ""
		}
	}
	crumbs, title := []crumb{allAutomations(), staticCrumb(L("New automation"), "", Route{})}, L("New automation")
	back := Route{Name: "automations"}
	if initial != nil {
		back = Route{Name: "automations", Automation: initial.ID}
		name := trimOr(initial.Name, initial.ID)
		crumbs = []crumb{allAutomations(), staticCrumb(name, name, back), staticCrumb(L("Edit"), "", Route{})}
		title = L("Edit automation")
	}
	busy := func() bool { return st.actingSig.Get() != "" }
	a.automationHeader(crumbs, func() string { return title }, nil, func() {
		k.SmallButton(kit.Ghost, L("Cancel"), "").OnClick(func() { a.Go(back) })
		label, busyLabel, action := L("Save changes"), L("Saving…"), "save"
		if initial == nil {
			label, busyLabel, action = L("Create automation"), L("Creating…"), "create"
		}
		saving := ui.NewMemo(func() bool { return st.actingSig.Get() == action })
		ui.Show(saving, func() {
			k.SmallButton(kit.Primary, busyLabel, "").Label(label).Disabled(busy).OnClick(func() {
				a.saveAutomation(initial, f)
			})
		}, func() {
			k.SmallButton(kit.Primary, label, "").Label(label).Disabled(busy).OnClick(func() {
				a.saveAutomation(initial, f)
			})
		})
	})
	a.automationNotice()
	permissionsHelp := func() string {
		if f.autonomySig.Get() != "" {
			return L("A run asks before tools above this level and waits until you answer in its session.")
		}
		return L("Runs use every tool without asking.")
	}
	triggerModes := []kit.Option{
		{Value: automations.TriggerModeSchedule, Label: L("Schedule")},
		{Value: automations.TriggerModeWebhook, Label: L("Webhook")},
	}
	providerOptions := func() []kit.Option {
		names := automations.WebhookProviderNames()
		opts := make([]kit.Option, 0, len(names)+1)
		for _, p := range names {
			label := p
			if l, ok := automations.WebhookProviderLabel(p); ok && l != "" {
				label = l10n.T(l)
			}
			opts = append(opts, kit.Option{Value: p, Label: label})
		}
		if current := f.providerSig.Get(); current != "" && !slices.Contains(names, current) {
			opts = append(opts, kit.Option{Value: current, Label: current})
		}
		return opts
	}
	concurrencyOpts := []kit.Option{
		{Value: "1", Label: "1"},
		{Value: "2", Label: "2"},
		{Value: "4", Label: "4"},
	}
	ui.Column().Role(ui.RoleGroup).Label(title).Style(s.Gap(k.Px(20))).Children(func() {
		if initial == nil {
			ui.Row().Style(s.Gap(k.Px(8)), s.Align(s.Center)).Children(func() {
				k.SmallButton(kit.Outline, L("Use PR Auto-Review template"), "sparkles").OnClick(func() {
					f.nameSig.Set(automations.PRReviewPresetName)
					f.triggerModeSig.Set(automations.TriggerModeWebhook)
					f.providerSig.Set(automations.WebhookProviderGit)
					f.concurrencySig.Set(strconv.Itoa(automations.DefaultWebhookConcurrency))
					f.autonomySig.Set("")
					f.promptSig.Set(automations.PRReviewPresetPrompt)
					f.errSig.Set("")
					f.errOnSig.Set("")
				})
			})
		}
		a.formField(L("Name"), nil, problem("name"), func() {
			ui.Row().Children(func() {
				k.Field(f.nameSig, L("Automation name"), L("Daily summary"), false, false).Style(
					s.When(func() bool { return f.errOnSig.Get() == "name" }, s.BorderColor(t.Destructive.Alpha(0.6))),
				)
			})
		})
		a.formField(L("Prompt"), func() string {
			if f.targetModeSig.Get() == "existing" {
				return L("This prompt is sent with each event delivered to the session.")
			}
			return L("Each run starts a new session with this prompt.")
		}, problem("prompt"), func() {
			ui.Row().Style(
				s.Radius(k.Px(10)), s.BorderWidth(1),
				s.BorderColor(func() s.Color {
					if f.errOnSig.Get() == "prompt" {
						return t.Destructive.Alpha(0.6)
					}
					return t.Border
				}),
				s.Background(t.Background),
			).Children(func() {
				k.TextArea(f.promptSig, L("Automation prompt"), L("Summarize yesterday’s commits in this repository and list anything that looks risky."),
					kit.AreaStyle{Pad: [4]float32{8, 12, 8, 12}, Size: 14, Line: 20, MinLines: 5, Color: t.Foreground})
			})
		})
		ui.Show(func() bool { return f.targetModeSig.Get() == "existing" }, func() {
			a.formField(L("Deliver to"), nil, nil, func() {
				ui.Row().Style(
					s.Padding(k.Px(8), k.Px(12)), s.Radius(k.Px(8)),
					s.Background(t.Muted.Alpha(0.5)), s.BorderWidth(1), s.BorderColor(t.Border),
				).Children(func() {
					kit.TextOf(k, func() string { return a.targetLabel(f.targetSig.Get()) }, 13, 20).Style(
						s.SingleLine(true), s.Shrink(1), s.MinWidth(0), s.FontWeight(s.Medium),
					)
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
		})
		a.formField(L("Trigger"), nil, nil, func() {
			ui.Row().Children(func() {
				k.SegmentedWith(L("Trigger"), f.triggerModeSig.Get, func() []kit.Option { return triggerModes }, func(next string) {
					f.triggerModeSig.Set(next)
					f.errSig.Set("")
					f.errOnSig.Set("")
				})
			})
		})
		ui.Show(func() bool { return f.triggerModeSig.Get() == automations.TriggerModeWebhook }, func() {
			a.formField(L("Webhook provider"), func() string {
				return L("The provider verifies each request's signature or token before parsing its event.")
			}, nil, func() {
				ui.Row().Children(func() {
					k.FieldSelectWith(L("Webhook provider"), f.providerSig.Get, providerOptions, nil, func(next string) {
						f.providerSig.Set(next)
					})
				})
			})
			a.formField(L("Payload filter (regex)"), func() string {
				return L("Optional RE2 regular expression matched against the first 1 MiB of the webhook body; empty runs every delivery.")
			}, problem("payloadRegex"), func() {
				k.Field(f.payloadRegexSig, L("Payload filter (regex)"), `{"status":"firing"}`, false, false).Style(
					s.When(func() bool { return f.errOnSig.Get() == "payloadRegex" }, s.BorderColor(t.Destructive.Alpha(0.6))),
				)
			})
			a.formField(L("Max runs per hour"), func() string {
				return L("Enter 1 to 60, or leave empty for no limit. New webhook automations default to 10.")
			}, problem("maxRunsPerHour"), func() {
				k.Field(f.maxRunsSig, L("Max runs per hour"), L("No limit"), true, false).Style(
					s.When(func() bool { return f.errOnSig.Get() == "maxRunsPerHour" }, s.BorderColor(t.Destructive.Alpha(0.6))),
				)
			})
			a.formField(L("Max runs per day"), func() string {
				return L("Optional limit counted per local natural day: enter 1 to 1000, or leave empty for no limit.")
			}, problem("maxRunsPerDay"), func() {
				k.Field(f.maxRunsDaySig, L("Max runs per day"), L("No limit"), true, false).Style(
					s.When(func() bool { return f.errOnSig.Get() == "maxRunsPerDay" }, s.BorderColor(t.Destructive.Alpha(0.6))),
				)
			})
			ui.Show(func() bool { return f.targetModeSig.Get() != "existing" }, func() {
				a.formField(L("Max parallel runs"), func() string {
					return L("Different pull requests run in parallel up to this limit; new pushes on the same pull request wait and coalesce to the latest commit.")
				}, nil, func() {
					ui.Row().Children(func() {
						k.SegmentedWith(L("Max parallel runs"), f.concurrencySig.Get, func() []kit.Option { return concurrencyOpts }, func(next string) {
							f.concurrencySig.Set(next)
						})
					})
				})
			})
		}, func() {
			a.scheduleEditorField(f, initial)
		})
		ui.Show(func() bool {
			return f.triggerModeSig.Get() == automations.TriggerModeWebhook && f.targetModeSig.Get() == "existing"
		}, func() {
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
		})
		ui.Show(func() bool { return f.targetModeSig.Get() != "existing" }, func() {
			a.formField(L("Model and reasoning effort"), func() string { return L("Runs use your default model and reasoning effort unless you pick others.") }, nil, func() {
				ui.Row().Children(func() {
					settingsview.ModelEffortField(k, a.prefs, L("Automation model"), func() string { return L("Your default model") }, nil, f.modelOpenSig, &f.picker, choices, f.modelSig.Get, f.effortSig.Get,
						func(mid string) {
							f.modelSig.Set(mid)
							if !modelHasEffort(ui.Untrack(choices), mid, f.effortSig.Peek()) {
								f.effortSig.Set("")
							}
						}, f.effortSig.Set)
				})
			})
			a.formField(L("Permissions"), permissionsHelp, nil, func() {
				ui.Row().Children(func() {
					k.FieldSelect(L("Permissions"), f.autonomySig, permissionOptions())
				})
			})
			a.formField(L("Workspace"), func() string {
				return L("Runs work in this folder, with its skills and settings. Leave it empty for the automation’s own folder in Droi’s data.")
			}, nil, func() {
				ui.Row().Style(s.Gap(k.Px(8))).Children(func() {
					k.Field(f.workdirSig, L("Automation workspace"), "/Users/you/project", true, false)
					if !a.following() {
						k.SmallButton(kit.Outline, L("Choose…"), "folder-open").Label(L("Choose a workspace")).OnClick(func() {
							formGen := st.formGen
							go func() {
								if dir := a.pickFolder(L("Choose a workspace")); dir != "" {
									a.post(func() {
										if st.formGen == formGen {
											f.workdirSig.Set(dir)
										}
									})
								}
							}()
						}).Style(s.Height(k.Px(36)))
					}
				})
			})
		})
	})
}

// modelHasEffort is whether the model id offers the reasoning effort.
func modelHasEffort(choices []models.Choice, id, effort string) bool {
	for _, m := range choices {
		if m.ID == id {
			return contains(m.ReasoningEfforts, effort)
		}
	}
	return false
}

// saveAutomation creates one from the form (e nil) or changes e, through
// the Gateway; the Host names a new one from its name.
func (a *App) saveAutomation(e *gateway.Automation, f *automationForm) {
	f.errSig.Set("")
	f.errOnSig.Set("")
	name := strings.TrimSpace(f.nameSig.Peek())
	prompt := strings.TrimSpace(f.promptSig.Peek())
	workdir := strings.TrimSpace(f.workdirSig.Peek())
	triggerMode := f.triggerModeSig.Peek()
	isWebhook := triggerMode == automations.TriggerModeWebhook
	target, delivery := "", ""
	if f.targetModeSig.Peek() == "existing" {
		target = strings.TrimSpace(f.targetSig.Peek())
		delivery = cmp.Or(f.deliveryModeSig.Peek(), automations.DeliveryModeWake)
	}
	var expr string
	var err error
	if !isWebhook {
		ui.Untrack(func() struct{} {
			expr, err = f.schedule()
			return struct{}{}
		})
	}
	payloadRegex := f.payloadRegexSig.Peek()
	maxRunsRaw := strings.TrimSpace(f.maxRunsSig.Peek())
	maxRuns := 0
	maxRunsDayRaw := strings.TrimSpace(f.maxRunsDaySig.Peek())
	maxRunsDay := 0
	var regexErr, maxErr, maxDayErr error
	if isWebhook {
		if payloadRegex != "" {
			_, regexErr = regexp.Compile(payloadRegex)
		}
		if maxRunsRaw != "" {
			n, perr := strconv.Atoi(maxRunsRaw)
			if perr != nil || n < 1 || n > automations.MaxAllowedRunsPerHour {
				maxErr = errors.New(L("Enter a number between 1 and 60, or leave empty for no limit."))
			} else {
				maxRuns = n
			}
		}
		if maxRunsDayRaw != "" {
			n, perr := strconv.Atoi(maxRunsDayRaw)
			if perr != nil || n < 1 || n > automations.MaxAllowedRunsPerDay {
				maxDayErr = errors.New(L("Enter a number between 1 and 1000, or leave empty for no limit."))
			} else {
				maxRunsDay = n
			}
		}
	}
	switch {
	case name == "":
		f.errSig.Set(L("Enter an automation name."))
		f.errOnSig.Set("name")
	case prompt == "":
		f.errSig.Set(L("Enter a prompt for the automation to run."))
		f.errOnSig.Set("prompt")
	case !isWebhook && err != nil:
		f.errSig.Set(err.Error())
		f.errOnSig.Set("schedule")
	case isWebhook && regexErr != nil:
		f.errSig.Set(L("Payload filter is not a valid regular expression: %s", regexErr))
		f.errOnSig.Set("payloadRegex")
	case isWebhook && maxErr != nil:
		f.errSig.Set(maxErr.Error())
		f.errOnSig.Set("maxRunsPerHour")
	case isWebhook && maxDayErr != nil:
		f.errSig.Set(maxDayErr.Error())
		f.errOnSig.Set("maxRunsPerDay")
	}
	if f.errSig.Peek() != "" {
		return
	}
	in := gateway.Automation{
		Name: name, Prompt: prompt, Schedule: expr,
		Model:            f.modelSig.Peek(),
		ReasoningEffort:  f.effortSig.Peek(),
		Autonomy:         f.autonomySig.Peek(),
		WorkingDirectory: workdir,
		TargetSessionID:  target,
		DeliveryMode:     delivery,
		OwnedOnly:        isWebhook && target != "" && f.ownedOnlySig.Peek(),
	}
	if target != "" {
		// A delivery uses the target session's own settings.
		in.Model, in.ReasoningEffort, in.Autonomy, in.WorkingDirectory = "", "", "", ""
	}
	if isWebhook {
		in.TriggerMode = automations.TriggerModeWebhook
		in.WebhookProvider = f.providerSig.Peek()
		if target == "" {
			conc, _ := strconv.Atoi(f.concurrencySig.Peek())
			if conc <= 0 {
				conc = automations.DefaultWebhookConcurrency
			}
			in.MaxConcurrency = conc
		}
		in.PayloadRegex = payloadRegex
		// An empty field means no limit; a new form is prefilled with 10.
		in.MaxRunsPerHour = maxRuns
		in.MaxRunsPerDay = maxRunsDay
	} else {
		in.Timezone = ui.Untrack(f.zone)
	}
	gw := a.cfg.Gateway
	st := &a.automations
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
	if e != nil {
		in.ID, in.Paused = e.ID, e.Paused
		a.act(e.ID, l10n.N("save"), L("Saved."), save, opened)
		return
	}
	createdNotice := L("Created. It runs on its schedule, and Run now starts one at once.")
	if isWebhook {
		createdNotice = L("Created. Copy the webhook URL and secret below to connect your webhook source.")
	}
	a.act("", l10n.N("create"), createdNotice, save, opened)
}

package gateway

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// The Host's own Automations (ADR 0035), which every Client lists, edits and
// runs through its Gateway, and the Factory automations the Daemon still
// runs on its computer, which a Client moves to Droi.
const (
	// AutomationsPath answers the Automations, as Automation, to a GET.
	AutomationsPath = "/automations"
	// AutomationRunsPath answers the runs of the Automation
	// AutomationIDQuery names, newest first, to a GET.
	AutomationRunsPath = "/automations/runs"
	// AutomationSavePath creates (an empty ID) or changes an Automation, to
	// a POST of an Automation; it answers the Automation saved.
	AutomationSavePath = "/automations/save"
	// AutomationPausePath pauses or resumes an Automation, to a POST with
	// AutomationIDQuery and AutomationPausedQuery ("true" or "false"); it
	// answers 204.
	AutomationPausePath = "/automations/pause"
	// AutomationRunPath starts a run of an Automation now, to a POST; it
	// answers the AutomationRun.
	AutomationRunPath = "/automations/run"
	// AutomationDeletePath deletes an Automation, to a POST; it answers 204.
	AutomationDeletePath = "/automations/delete"
	// FactoryAutomationsPath answers the Factory automations on the Host's
	// computer, as FactoryAutomation, to a GET.
	FactoryAutomationsPath = "/automations/factory"
	// FactoryAutomationMovePath copies the Factory automation
	// AutomationIDQuery names into Droi's and deletes it from Factory's, to
	// a POST; it answers an AutomationMoved.
	FactoryAutomationMovePath = "/automations/factory/move"
	// AutomationZonePath answers the time zone of the Host's computer, which
	// a schedule without one of its own is read in, as AutomationZone, to a
	// GET.
	AutomationZonePath = "/automations/zone"

	AutomationIDQuery     = "id"
	AutomationPausedQuery = "paused"
)

// ErrAutomationNotFound is an Automation the Host does not have (any
// more). The Host answers it 410.
var ErrAutomationNotFound = errors.New("no such automation")

// ErrAutomationRunning is a run asked for while one of the Automation
// works. The Host answers it 409.
var ErrAutomationRunning = errors.New("a run of the automation is already working")

// ErrAutomationsElsewhere is a Host whose Automations another Droi on its
// computer runs, from the same data folder. The Host answers it 503.
var ErrAutomationsElsewhere = errors.New("another Droi on this computer runs its automations")

// Automation is one of the Host's Automations. Times are RFC 3339.
type Automation struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Prompt string `json:"prompt"`
	// TriggerMode is "" or "schedule" for scheduled runs, or "webhook" for
	// inbound webhook runs.
	TriggerMode string `json:"triggerMode,omitempty"`
	// WebhookProvider is "git", "github", "codeup" or "generic" when
	// TriggerMode is "webhook".
	WebhookProvider string `json:"webhookProvider,omitempty"`
	// MaxConcurrency is the parallel run cap for webhook automations.
	MaxConcurrency int `json:"maxConcurrency,omitempty"`
	// Schedule is five cron fields, read in Timezone; "" is the Host's
	// computer's zone (optional for webhook automations).
	Schedule        string `json:"schedule"`
	Timezone        string `json:"timezone,omitempty"`
	Model           string `json:"model,omitempty"`
	ReasoningEffort string `json:"reasoningEffort,omitempty"`
	// Autonomy is "" to run every tool without asking, or low, medium or
	// high.
	Autonomy string `json:"autonomy,omitempty"`
	// WorkingDirectory is the Workspace its runs work in; "" is Folder.
	WorkingDirectory string `json:"workingDirectory,omitempty"`
	// TargetMode is "" or "session" for an ordinary automation, or "route"
	// for a repository router whose configuration is Route.
	TargetMode string `json:"targetMode,omitempty"`
	// Route is a repository router's configuration; only present when
	// TargetMode is "route".
	Route *RouteConfig `json:"route,omitempty"`
	// TargetSessionID, when non-empty, delivers into that existing Workstream
	// Session instead of starting a run: its current or previous session id.
	TargetSessionID string `json:"targetSessionId,omitempty"`
	// DeliveryMode is "wake" (the default) or "notice", only with a
	// TargetSessionID; notice is shown in the Session's transcript and never
	// reaches the model.
	DeliveryMode string `json:"deliveryMode,omitempty"`
	// OwnedOnly filters webhook events to PRs and source branches owned by
	// the target's Workstream.
	OwnedOnly bool `json:"ownedOnly,omitempty"`
	// PayloadRegex filters webhook deliveries by the first 1 MiB of the body.
	PayloadRegex string `json:"payloadRegex,omitempty"`
	// MaxRunsPerHour bounds webhook admissions an hour; 0 is no limit.
	MaxRunsPerHour int `json:"maxRunsPerHour,omitempty"`
	// MaxRunsPerDay bounds webhook admissions a local natural day; 0 is no
	// limit.
	MaxRunsPerDay int  `json:"maxRunsPerDay,omitempty"`
	Paused        bool `json:"paused"`
	// PausedReason says why Droi paused it automatically; it stays until
	// the user resumes the Automation.
	PausedReason string `json:"pausedReason,omitempty"`
	// The rest is the Host's to answer; a save ignores it.
	CreatedAt string `json:"createdAt,omitempty"`
	// WebhookSecret, WebhookPath and WebhookURL are populated by the Host and
	// Gateway for webhook automations. WebhookSecret is returned once, when a
	// webhook automation is created or its secret rotated; lists and updates
	// leave it empty.
	WebhookSecret string `json:"webhookSecret,omitempty"`
	WebhookPath   string `json:"webhookPath,omitempty"`
	WebhookURL    string `json:"webhookUrl,omitempty"`
	// ForkedFrom is the Factory automation it was moved from: its uuid,
	// else (one without) its folder name; ForkedFromName is its folder
	// name. The Daemon tags its runs with both (automationUuid,
	// automationId).
	ForkedFrom     string `json:"forkedFrom,omitempty"`
	ForkedFromName string `json:"forkedFromName,omitempty"`
	// Zone is the time zone its Schedule is read in: Timezone, else the
	// Host's computer's.
	Zone string `json:"zone,omitempty"`
	// Folder is the Automation's own folder on the Host's computer.
	Folder string `json:"folder,omitempty"`
	// NextRunAt is its next scheduled time, "" when paused or Invalid.
	NextRunAt    string              `json:"nextRunAt,omitempty"`
	LastRun      *AutomationRun      `json:"lastRun,omitempty"`
	LastDelivery *AutomationDelivery `json:"lastDelivery,omitempty"`
	Running      bool                `json:"running"`
	// Invalid is why its HEARTBEAT.md, schedule or time zone cannot be read.
	Invalid string `json:"invalid,omitempty"`
}

// RepoRefView is a read-only repository identity: a provider-native key
// and/or normalized host/path URL slug. It never holds a local path or a
// secret.
type RepoRefView struct {
	Platform  string `json:"platform,omitempty"`
	NativeKey string `json:"nativeKey,omitempty"`
	URLSlug   string `json:"urlSlug,omitempty"`
	Host      string `json:"host,omitempty"`
}

// RouteConfig is a repository router's configuration.
type RouteConfig struct {
	Repo             RepoRefView         `json:"repo"`
	LifecycleMode    string              `json:"lifecycleMode,omitempty"`
	MissingOwnerMode string              `json:"missingOwnerMode,omitempty"`
	Fallback         []RouteFallbackRule `json:"fallback,omitempty"`
}

// RouteFallbackRule routes otherwise unowned events to an active Workstream
// orchestrator or read-only listener.
type RouteFallbackRule struct {
	ID             string   `json:"id"`
	BranchPrefix   string   `json:"branchPrefix,omitempty"`
	Labels         []string `json:"labels,omitempty"`
	TitleRegex     string   `json:"titleRegex,omitempty"`
	PathPrefixes   []string `json:"pathPrefixes,omitempty"`
	WorkstreamID   string   `json:"workstreamId"`
	AgentSessionID string   `json:"agentSessionId,omitempty"`
	Mode           string   `json:"mode,omitempty"`
}

// AutomationRun is one run of an Automation.
type AutomationRun struct {
	RunID     string `json:"runId"`
	SessionID string `json:"sessionId,omitempty"`
	// Trigger is "schedule", "manual", "catch-up" or "webhook".
	Trigger string `json:"trigger"`
	// Status is "running", "succeeded", "failed" or "interrupted".
	Status       string `json:"status"`
	StartedAt    string `json:"startedAt,omitempty"`
	EndedAt      string `json:"endedAt,omitempty"`
	Error        string `json:"error,omitempty"`
	EventKey     string `json:"eventKey,omitempty"`
	EventSummary string `json:"eventSummary,omitempty"`
}

// FactoryAutomation is an automation in Factory's folder that the Daemon
// runs (and syncs to Factory).
type FactoryAutomation struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Prompt string `json:"prompt,omitempty"`
	// Schedule is as the Daemon has it: in UTC, or daily, weekly or
	// monthly.
	Schedule         string `json:"schedule"`
	Model            string `json:"model,omitempty"`
	ReasoningEffort  string `json:"reasoningEffort,omitempty"`
	WorkingDirectory string `json:"workingDirectory,omitempty"`
	Paused           bool   `json:"paused"`
	// Path is its folder on the Host's computer.
	Path string `json:"path,omitempty"`
	// TargetsSession is set for one that posts into an existing Session,
	// which Droi's cannot: it does not move.
	TargetsSession bool `json:"targetsSession,omitempty"`
	// LocalSchedule and LocalTimezone are its schedule as Droi keeps it
	// once moved (an Automation's Schedule and Timezone); LocalSchedule is
	// "" for one that cannot move for its schedule.
	LocalSchedule string `json:"localSchedule,omitempty"`
	LocalTimezone string `json:"localTimezone,omitempty"`
	// NotMovable is why it cannot move for its schedule, in English, as a
	// move would refuse it; "" for one that can.
	NotMovable string `json:"notMovable,omitempty"`
}

// AutomationZone is AutomationZonePath's answer.
type AutomationZone struct {
	Zone string `json:"zone"`
}

// AutomationMoved is a Factory automation copied into the Host's: the copy,
// and DeleteError when the Daemon did not delete the original, which then
// still runs as well.
type AutomationMoved struct {
	Automation  Automation `json:"automation"`
	DeleteError string     `json:"deleteError,omitempty"`
}

// Automations is the Host's side of the Automation endpoints. A
// *RefusedRequest answers 400 with its reason, ErrAutomationRunning 409,
// ErrAutomationNotFound 410, ErrAutomationsElsewhere 503; any other error
// 500.
type Automations interface {
	List(ctx context.Context) ([]Automation, error)
	Runs(ctx context.Context, id string, limit int) ([]AutomationRun, error)
	Save(ctx context.Context, a Automation) (Automation, error)
	SetPaused(ctx context.Context, id string, paused bool) error
	Run(ctx context.Context, id string) (AutomationRun, error)
	Delete(ctx context.Context, id string) error
	Factory(ctx context.Context) ([]FactoryAutomation, error)
	MoveFactory(ctx context.Context, id string) (AutomationMoved, error)
	// Zone is the time zone of the Host's computer.
	Zone(ctx context.Context) (string, error)
	// Deliveries are an Automation's delivery records, newest first.
	Deliveries(ctx context.Context, id string, limit int) ([]AutomationDelivery, error)
	// Deliver delivers a target Automation once now.
	Deliver(ctx context.Context, id string) (AutomationDelivery, error)
	// TestDelivery sends one test webhook event through the filter and
	// delivery pipeline, skipping signature, deduplication and rate limits.
	TestDelivery(ctx context.Context, id string) (AutomationDelivery, error)
}

// automationTimeout bounds what an Automation request does on the Host
// (starting a run waits for its Session to open), under the Relay's two
// minutes for an answer.
const automationTimeout = 100 * time.Second

// runsLimit is how many runs AutomationRunsPath answers.
const runsLimit = 50

func (g *Gateway) answerAutomations(w http.ResponseWriter, r *http.Request, endpoint string, q url.Values) (int, any) {
	if g.classify(q.Get(TokenQuery)) == "" {
		return http.StatusUnauthorized, nil
	}
	au := g.opts.Automations
	if au == nil {
		return http.StatusNotFound, nil
	}
	want := http.MethodPost
	if endpoint == AutomationsPath || endpoint == AutomationRunsPath || endpoint == FactoryAutomationsPath ||
		endpoint == AutomationZonePath || endpoint == AutomationDeliveriesPath {
		want = http.MethodGet
	}
	if r.Method != want {
		return http.StatusMethodNotAllowed, nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), automationTimeout)
	defer cancel()
	id := q.Get(AutomationIDQuery)
	if id == "" && endpoint != AutomationsPath && endpoint != FactoryAutomationsPath && endpoint != AutomationSavePath && endpoint != AutomationZonePath {
		return http.StatusBadRequest, errorBody{Error: "No automation given"}
	}
	var err error
	switch endpoint {
	case AutomationsPath:
		var list []Automation
		if list, err = au.List(ctx); err == nil {
			relayBase := g.RelayAddress()
			for i := range list {
				if list[i].WebhookPath != "" && relayBase != "" {
					list[i].WebhookURL = relayBase + list[i].WebhookPath
				}
			}
			return http.StatusOK, emptyIfNil(list)
		}
	case AutomationRunsPath:
		var runs []AutomationRun
		if runs, err = au.Runs(ctx, id, runsLimit); err == nil {
			return http.StatusOK, emptyIfNil(runs)
		}
	case AutomationSavePath:
		var in Automation
		if status, err := readJSON(w, r, &in, 1<<20); err != nil {
			return status, errorBody{Error: err.Error()}
		}
		var saved Automation
		if saved, err = au.Save(ctx, in); err == nil {
			if saved.WebhookPath != "" {
				if relayBase := g.RelayAddress(); relayBase != "" {
					saved.WebhookURL = relayBase + saved.WebhookPath
				}
			}
			return http.StatusOK, saved
		}
	case AutomationPausePath:
		paused, perr := strconv.ParseBool(q.Get(AutomationPausedQuery))
		if perr != nil {
			return http.StatusBadRequest, errorBody{Error: "paused is not true or false"}
		}
		if err = au.SetPaused(ctx, id, paused); err == nil {
			return http.StatusNoContent, nil
		}
	case AutomationRunPath:
		var run AutomationRun
		if run, err = au.Run(ctx, id); err == nil {
			return http.StatusOK, run
		}
	case AutomationDeletePath:
		if err = au.Delete(ctx, id); err == nil {
			return http.StatusNoContent, nil
		}
	case FactoryAutomationsPath:
		var list []FactoryAutomation
		if list, err = au.Factory(ctx); err == nil {
			return http.StatusOK, emptyIfNil(list)
		}
	case FactoryAutomationMovePath:
		var moved AutomationMoved
		if moved, err = au.MoveFactory(ctx, id); err == nil {
			return http.StatusOK, moved
		}
	case AutomationZonePath:
		var zone string
		if zone, err = au.Zone(ctx); err == nil {
			return http.StatusOK, AutomationZone{Zone: zone}
		}
	case AutomationDeliveriesPath:
		limit := 0
		if raw := q.Get(AutomationLimitQuery); raw != "" {
			var perr error
			if limit, perr = strconv.Atoi(raw); perr != nil || limit < 0 {
				return http.StatusBadRequest, errorBody{Error: "limit is not a number"}
			}
		}
		var list []AutomationDelivery
		if list, err = au.Deliveries(ctx, id, limit); err == nil {
			return http.StatusOK, emptyIfNil(list)
		}
	case AutomationDeliverPath:
		var d AutomationDelivery
		if d, err = au.Deliver(ctx, id); err == nil {
			return http.StatusOK, d
		}
	case AutomationTestDeliveryPath:
		var d AutomationDelivery
		if d, err = au.TestDelivery(ctx, id); err == nil {
			return http.StatusOK, d
		}
	}
	var refused *RefusedRequest
	switch {
	case errors.As(err, &refused):
		return http.StatusBadRequest, errorBody{Error: err.Error()}
	case errors.Is(err, ErrAutomationRunning):
		return http.StatusConflict, errorBody{Error: err.Error()}
	case errors.Is(err, ErrAutomationNotFound):
		return http.StatusGone, errorBody{Error: err.Error()}
	case errors.Is(err, ErrAutomationsElsewhere):
		return http.StatusServiceUnavailable, errorBody{Error: err.Error()}
	}
	return http.StatusInternalServerError, errorBody{Error: err.Error()}
}

func emptyIfNil[T any](list []T) []T {
	if list == nil {
		return []T{}
	}
	return list
}

// Automations are the Gateway's computer's Automations. ErrNotFound is an
// older Host, without them.
func (c *Client) Automations(ctx context.Context) ([]Automation, error) {
	var list []Automation
	err := c.automationCall(ctx, http.MethodGet, AutomationsPath, nil, nil, &list)
	return list, err
}

// AutomationRuns are an Automation's runs, newest first.
func (c *Client) AutomationRuns(ctx context.Context, id string) ([]AutomationRun, error) {
	var runs []AutomationRun
	err := c.automationCall(ctx, http.MethodGet, AutomationRunsPath, url.Values{AutomationIDQuery: {id}}, nil, &runs)
	return runs, err
}

// SaveAutomation creates an Automation (a.ID "") or changes one, and returns
// it as the Host keeps it.
func (c *Client) SaveAutomation(ctx context.Context, a Automation) (Automation, error) {
	var saved Automation
	err := c.automationCall(ctx, http.MethodPost, AutomationSavePath, nil, a, &saved)
	return saved, err
}

// PauseAutomation pauses or resumes an Automation.
func (c *Client) PauseAutomation(ctx context.Context, id string, paused bool) error {
	q := url.Values{AutomationIDQuery: {id}, AutomationPausedQuery: {strconv.FormatBool(paused)}}
	return c.automationCall(ctx, http.MethodPost, AutomationPausePath, q, nil, nil)
}

// RunAutomation starts a run of an Automation now; ErrAutomationRunning
// while one of it works.
func (c *Client) RunAutomation(ctx context.Context, id string) (AutomationRun, error) {
	var run AutomationRun
	err := c.automationCall(ctx, http.MethodPost, AutomationRunPath, url.Values{AutomationIDQuery: {id}}, nil, &run)
	return run, err
}

// DeleteAutomation deletes an Automation; the Sessions of its runs stay.
func (c *Client) DeleteAutomation(ctx context.Context, id string) error {
	return c.automationCall(ctx, http.MethodPost, AutomationDeletePath, url.Values{AutomationIDQuery: {id}}, nil, nil)
}

// FactoryAutomations are the Factory automations on the Gateway's computer.
func (c *Client) FactoryAutomations(ctx context.Context) ([]FactoryAutomation, error) {
	var list []FactoryAutomation
	err := c.automationCall(ctx, http.MethodGet, FactoryAutomationsPath, nil, nil, &list)
	return list, err
}

// MoveFactoryAutomation copies a Factory automation into the Host's and
// deletes it from Factory's.
func (c *Client) MoveFactoryAutomation(ctx context.Context, id string) (AutomationMoved, error) {
	var moved AutomationMoved
	err := c.automationCall(ctx, http.MethodPost, FactoryAutomationMovePath, url.Values{AutomationIDQuery: {id}}, nil, &moved)
	return moved, err
}

// AutomationZone is the time zone of the Gateway's computer, which a
// schedule without one of its own is read in.
func (c *Client) AutomationZone(ctx context.Context) (string, error) {
	var z AutomationZone
	err := c.automationCall(ctx, http.MethodGet, AutomationZonePath, nil, nil, &z)
	return z.Zone, err
}

// AutomationDeliveries are an Automation's delivery records, newest first.
// limit 0 asks for the Host's default.
func (c *Client) AutomationDeliveries(ctx context.Context, id string, limit int) ([]AutomationDelivery, error) {
	q := url.Values{AutomationIDQuery: {id}}
	if limit > 0 {
		q.Set(AutomationLimitQuery, strconv.Itoa(limit))
	}
	var list []AutomationDelivery
	err := c.automationCall(ctx, http.MethodGet, AutomationDeliveriesPath, q, nil, &list)
	return list, err
}

// DeliverAutomation delivers a target Automation once now.
func (c *Client) DeliverAutomation(ctx context.Context, id string) (AutomationDelivery, error) {
	var d AutomationDelivery
	err := c.automationCall(ctx, http.MethodPost, AutomationDeliverPath, url.Values{AutomationIDQuery: {id}}, nil, &d)
	return d, err
}

// TestDelivery sends one test webhook event for an Automation.
func (c *Client) TestDelivery(ctx context.Context, id string) (AutomationDelivery, error) {
	var d AutomationDelivery
	err := c.automationCall(ctx, http.MethodPost, AutomationTestDeliveryPath, url.Values{AutomationIDQuery: {id}}, nil, &d)
	return d, err
}

// automationCall is an Automation request, which the Host may take up to
// automationTimeout to carry out: a 409 is ErrAutomationRunning, a 410
// ErrAutomationNotFound, a 503 ErrAutomationsElsewhere.
func (c *Client) automationCall(ctx context.Context, method, path string, query url.Values, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, automationTimeout+requestTimeout)
	defer cancel()
	err := c.sendBody(ctx, c.poll, 4<<20, method, path, query, in, out)
	var status *StatusError
	if errors.As(err, &status) {
		switch status.Status {
		case http.StatusConflict:
			return ErrAutomationRunning
		case http.StatusGone:
			return ErrAutomationNotFound
		case http.StatusServiceUnavailable:
			return ErrAutomationsElsewhere
		}
	}
	return err
}

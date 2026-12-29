package automations

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Automation is one of Droi's Automations, a folder with a HEARTBEAT.md in
// the Daemon's layout (ADR 0035): the front matter keeps Factory's key
// names, so a file moved from ~/.factory/automations reads the same.
// TriggerMode is how an Automation is started.
const (
	TriggerModeSchedule = "schedule"
	TriggerModeWebhook  = "webhook"
)

// WebhookProvider is the payload/signature format a webhook Automation accepts.
const (
	WebhookProviderGit     = "git" // auto-detect GitHub or Codeup
	WebhookProviderGitHub  = "github"
	WebhookProviderCodeup  = "codeup"
	WebhookProviderGeneric = "generic"
)

// DefaultWebhookConcurrency is how many webhook runs one Automation may run in
// parallel when MaxConcurrency is 0.
const DefaultWebhookConcurrency = 2

// DeliveryMode is how an Automation delivers to an existing Session.
const (
	DeliveryModeWake   = "wake"
	DeliveryModeNotice = "notice"
)

// DefaultMaxRunsPerHour is the hourly webhook limit of a new Automation.
// Zero means no limit, which is what an Automation without the field has.
const DefaultMaxRunsPerHour = 10

// MaxAllowedRunsPerHour bounds MaxRunsPerHour.
const MaxAllowedRunsPerHour = 60

// MaxAllowedRunsPerDay bounds MaxRunsPerDay; zero means no daily limit.
const MaxAllowedRunsPerDay = 1000

// MaxAllowedConcurrency bounds an Automation's MaxConcurrency.
const MaxAllowedConcurrency = 8

// MaxFallbackRules bounds a repository router's fallback rules.
const MaxFallbackRules = 20

type Automation struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Prompt   string `json:"prompt"`
	Schedule string `json:"schedule"`
	// TriggerMode is "" or "schedule" for cron-scheduled runs, or "webhook"
	// for inbound HTTP webhook deliveries.
	TriggerMode string `json:"triggerMode,omitempty"`
	// WebhookProvider is "git", "github", "codeup" or "generic" when
	// TriggerMode is "webhook".
	WebhookProvider string `json:"webhookProvider,omitempty"`
	// MaxConcurrency is the maximum parallel webhook runs (0 defaults to
	// DefaultWebhookConcurrency for webhook automations).
	MaxConcurrency int `json:"maxConcurrency,omitempty"`
	// TargetMode is "" or "session" for an ordinary automation, or "route"
	// for a repository router (Route holds its configuration).
	TargetMode string `json:"targetMode,omitempty"`
	// Route is the repository router configuration when TargetMode is
	// "route"; it is stored in route.json beside HEARTBEAT.md.
	Route *RouteConfig `json:"route,omitempty"`
	// TargetSessionID is the Workstream Session a run is delivered into
	// instead of starting a new one; "" starts a new Session each time.
	TargetSessionID string `json:"targetSessionId,omitempty"`
	// DeliveryMode is "wake" (the default) or "notice" when TargetSessionID
	// is set; "notice" only comes from the Automations page.
	DeliveryMode string `json:"deliveryMode,omitempty"`
	// OwnedOnly filters webhook events to PRs and source branches owned by
	// this Workstream; other events are recorded filtered before dedupe.
	OwnedOnly bool `json:"ownedOnly,omitempty"`
	// PayloadRegex is a RE2 expression matched against the first MiB of a
	// webhook body; "" runs every delivery.
	PayloadRegex string `json:"payloadRegex,omitempty"`
	// MaxRunsPerHour limits webhook admissions per UTC hour; 0 is no limit.
	MaxRunsPerHour int `json:"maxRunsPerHour,omitempty"`
	// MaxRunsPerDay limits webhook admissions per local natural day;
	// 0 is no limit.
	MaxRunsPerDay int `json:"maxRunsPerDay,omitempty"`
	// Timezone is an IANA name; "" is this computer's zone.
	Timezone        string `json:"timezone,omitempty"`
	Model           string `json:"model,omitempty"`
	ReasoningEffort string `json:"reasoningEffort,omitempty"`
	// Autonomy is "" to run without asking (as the Daemon's runs did), or
	// low, medium or high.
	Autonomy string `json:"autonomy,omitempty"`
	// WorkingDirectory is the Workspace runs work in; "" is the
	// Automation's own folder.
	WorkingDirectory string    `json:"workingDirectory,omitempty"`
	Paused           bool      `json:"paused"`
	CreatedAt        time.Time `json:"createdAt,omitzero"`
	// ForkedFrom is the Factory automation it was moved from: its uuid,
	// else its folder name; ForkedFromName is its folder name. An edit that
	// leaves them empty keeps them.
	ForkedFrom     string `json:"forkedFrom,omitempty"`
	ForkedFromName string `json:"forkedFromName,omitempty"`
	// Invalid is why its HEARTBEAT.md, schedule or time zone cannot be
	// read; it is never written. List keeps such a folder, so it can be
	// seen and deleted.
	Invalid string `json:"invalid,omitempty"`
}

// IsWebhook reports whether a is triggered by inbound webhooks.
func (a Automation) IsWebhook() bool { return a.TriggerMode == TriggerModeWebhook }

// EffectiveConcurrency is the max parallel runs allowed for a.
func (a Automation) EffectiveConcurrency() int {
	if !a.IsWebhook() {
		return 1
	}
	if a.MaxConcurrency <= 0 {
		return DefaultWebhookConcurrency
	}
	if a.MaxConcurrency > MaxAllowedConcurrency {
		return MaxAllowedConcurrency
	}
	return a.MaxConcurrency
}

// TargetsSession reports whether a delivers into an existing Session.
func (a Automation) TargetsSession() bool { return strings.TrimSpace(a.TargetSessionID) != "" }

// EffectiveDeliveryMode is how a delivers to its target Session: "wake" by
// default, "notice" when set; "" without a target.
func (a Automation) EffectiveDeliveryMode() string {
	if !a.TargetsSession() {
		return ""
	}
	if a.DeliveryMode == DeliveryModeNotice {
		return DeliveryModeNotice
	}
	return DeliveryModeWake
}

// Trigger is what started a run.
type Trigger string

const (
	TriggerSchedule Trigger = "schedule"
	TriggerManual   Trigger = "manual"
	// TriggerCatchUp is a scheduled run that starts more than two minutes
	// late, after the Host was down or the computer asleep.
	TriggerCatchUp Trigger = "catch-up"
	// TriggerWebhook is a run started by an inbound HTTP webhook.
	TriggerWebhook Trigger = "webhook"
	// TriggerTest is a one-off test delivery started from the Automations
	// UI; it skips signature, deduplication and rate limits.
	TriggerTest Trigger = "test"
)

// RunStatus is where a run stands.
type RunStatus string

const (
	RunRunning     RunStatus = "running"
	RunSucceeded   RunStatus = "succeeded"
	RunFailed      RunStatus = "failed"
	RunInterrupted RunStatus = "interrupted"
)

// Run is the record of one run, a line of the Automation's runs.jsonl.
type Run struct {
	RunID string `json:"runId"`
	// AutomationID is the Automation's; Runs fills it in.
	AutomationID string    `json:"automationId,omitempty"`
	SessionID    string    `json:"sessionId,omitempty"`
	Trigger      Trigger   `json:"trigger"`
	Status       RunStatus `json:"status"`
	StartedAt    time.Time `json:"startedAt,omitzero"`
	EndedAt      time.Time `json:"endedAt,omitzero"`
	Error        string    `json:"error,omitempty"`
	// EventKey and EventSummary describe the webhook event that started a
	// TriggerWebhook run (e.g. "github:owner/repo#42@deadbeef").
	EventKey     string `json:"eventKey,omitempty"`
	EventSummary string `json:"eventSummary,omitempty"`
}

// DeliveryStatus is where one delivery stands. A delivery is written for
// every webhook admission and every delivery into an existing Session.
type DeliveryStatus string

const (
	DeliveryQueued     DeliveryStatus = "queued"
	DeliveryDispatched DeliveryStatus = "dispatched"
	DeliveryFiltered   DeliveryStatus = "filtered"
	DeliveryDeduped    DeliveryStatus = "deduped"
	DeliveryRateCapped DeliveryStatus = "rate-capped"
	DeliverySkipped    DeliveryStatus = "skipped"
	DeliveryFailed     DeliveryStatus = "failed"
)

// Delivery is the record of one delivery, a line of deliveries.jsonl. It
// never holds the raw body, a comment or a secret.
type Delivery struct {
	ID                  string         `json:"id"`
	At                  time.Time      `json:"at,omitzero"`
	Trigger             Trigger        `json:"trigger"`
	Status              DeliveryStatus `json:"status"`
	Reason              string         `json:"reason,omitempty"`
	EventKey            string         `json:"eventKey,omitempty"`
	Summary             string         `json:"summary,omitempty"`
	TargetSessionID     string         `json:"targetSessionId,omitempty"`
	Mode                string         `json:"mode,omitempty"`
	RunID               string         `json:"runId,omitempty"`
	SessionID           string         `json:"sessionId,omitempty"`
	RouteOutcome        string         `json:"routeOutcome,omitempty"`
	RouteReason         string         `json:"routeReason,omitempty"`
	RouteTarget         string         `json:"routeTarget,omitempty"`
	RouteWorkstreamID   string         `json:"routeWorkstreamId,omitempty"`
	RouteAgentSessionID string         `json:"routeAgentSessionId,omitempty"`
}

// State is what the scheduler keeps between starts, in state.json.
type State struct {
	// LastScheduled is, per Automation, the time up to which its scheduled
	// times are handled.
	LastScheduled map[string]time.Time `json:"lastScheduled"`
	// PausedReason is, per Automation, why Droi paused it automatically.
	// Only the user's explicit resume or deleting the Automation clears it.
	PausedReason map[string]string `json:"pausedReason,omitempty"`
}

// MaxRuns is how many records runs.jsonl keeps.
const MaxRuns = 200

// maxError is how much of a run's error its record keeps, in bytes.
const maxError = 4 << 10

// MaxSeenEvents is how many recent webhook event keys are retained per
// Automation for delivery deduplication across restarts.
const MaxSeenEvents = 500

// RecentBody is one body hash remembered for events without an EventKey.
type RecentBody struct {
	Hash string    `json:"hash"`
	At   time.Time `json:"at"`
}

// MaxRecentBodies bounds recent-bodies.json per Automation.
const MaxRecentBodies = 1000

// RecentBodyWindow is how long a body hash suppresses a duplicate event.
const RecentBodyWindow = 10 * time.Minute

// WebhookRegexLimit is how much of a webhook body payloadRegex matches.
const WebhookRegexLimit = 1 << 20

// MaxPRSessions is how many PRKey -> SessionID mappings are retained per
// Automation so follow-up pushes and comments reuse the same Session for
// prompt caching.
const MaxPRSessions = 200

// PRSession remembers the Session opened for a pull request so follow-up
// webhook events on the same PR continue in that Session when the Automation's
// execution settings still match.
type PRSession struct {
	SessionID string    `json:"sessionId"`
	Model     string    `json:"model,omitempty"`
	Cwd       string    `json:"cwd,omitempty"`
	Autonomy  string    `json:"autonomy,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

const (
	heartbeatFile     = "HEARTBEAT.md"
	runsFile          = "runs.jsonl"
	deliveriesFile    = "deliveries.jsonl"
	stateFile         = "state.json"
	webhookSecretFile = ".webhook-secret"
	seenEventsFile    = "seen-events.json"
	recentBodiesFile  = "recent-bodies.json"
	prSessionsFile    = "pr-sessions.json"
	routeFile         = "route.json"
)

// MaxDeliveries is how many delivery records deliveries.jsonl keeps.
const MaxDeliveries = 1000

// DeliveryRetention is how long a delivery record is kept.
const DeliveryRetention = 30 * 24 * time.Hour

// ErrNotFound is an Automation that has no folder.
var ErrNotFound = errors.New("automation not found")

// ErrUnreadable is an Automation whose HEARTBEAT.md cannot be read; saving
// over it repairs it.
var ErrUnreadable = errors.New("the automation's HEARTBEAT.md cannot be read")

// InvalidError is an Automation or an id that cannot be saved as given.
type InvalidError struct{ Reason string }

func (e *InvalidError) Error() string { return e.Reason }

func invalid(format string, args ...any) error {
	return &InvalidError{Reason: fmt.Sprintf(format, args...)}
}

// Store keeps Droi's Automations in Dir, one folder each. It does not lock:
// its caller serialises writes.
type Store struct {
	Dir string
}

// Folder is an Automation's folder, its runs' Workspace when it has no
// working directory.
func (s Store) Folder(id string) string { return filepath.Join(s.Dir, id) }

func checkID(id string) error {
	if id == "" || strings.HasPrefix(id, ".") || strings.HasSuffix(id, ".") || strings.HasSuffix(id, " ") ||
		strings.ContainsAny(id, `/\:`) || !filepath.IsLocal(id) {
		return invalid("%q is not an automation id", id)
	}
	return nil
}

// List is every Automation, by name. A folder whose HEARTBEAT.md is
// missing or cannot be read is one with only its ID and Invalid.
func (s Store) List() ([]Automation, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Automation
	for _, e := range entries {
		if !e.IsDir() || checkID(e.Name()) != nil {
			continue
		}
		a, err := s.read(e.Name())
		if errors.Is(err, fs.ErrNotExist) {
			a, err = Automation{}, errors.New("HEARTBEAT.md is missing")
		}
		if err != nil {
			if a.TargetMode == TargetModeRoute {
				a.Invalid = err.Error()
			} else {
				a = Automation{Invalid: err.Error()}
			}
		}
		a.ID = e.Name()
		out = append(out, a)
	}
	name := func(a Automation) string {
		if a.Name == "" {
			return strings.ToLower(a.ID)
		}
		return strings.ToLower(a.Name)
	}
	slices.SortStableFunc(out, func(a, b Automation) int {
		if c := strings.Compare(name(a), name(b)); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

// Get reads one Automation.
func (s Store) Get(id string) (Automation, error) {
	if err := checkID(id); err != nil {
		return Automation{}, err
	}
	a, err := s.read(id)
	if errors.Is(err, fs.ErrNotExist) {
		return Automation{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	if err != nil {
		return Automation{}, fmt.Errorf("%w (%s): %v", ErrUnreadable, id, err)
	}
	return a, nil
}

func (s Store) read(id string) (Automation, error) {
	b, err := os.ReadFile(filepath.Join(s.Folder(id), heartbeatFile))
	if err != nil {
		return Automation{}, err
	}
	a, err := parseHeartbeat(string(b))
	a.ID = id
	if err != nil {
		return a, err
	}
	if a.TargetMode != "" && a.TargetMode != TargetModeSession && !a.IsRoute() {
		return Automation{}, errors.New("HEARTBEAT.md has an unknown targetMode")
	}
	if a.TargetMode == TargetModeRoute {
		if !a.IsWebhook() {
			return a, errors.New("route automation must be a webhook automation")
		}
		rb, rerr := os.ReadFile(filepath.Join(s.Folder(id), routeFile))
		if rerr != nil {
			if errors.Is(rerr, fs.ErrNotExist) {
				return a, fmt.Errorf("%s is missing", routeFile)
			}
			return a, fmt.Errorf("%s: %w", routeFile, rerr)
		}
		var rc RouteConfig
		if uerr := json.Unmarshal(rb, &rc); uerr != nil {
			return a, fmt.Errorf("%s cannot be read: %w", routeFile, uerr)
		}
		a.Route = CleanRouteConfig(&rc)
		if verr := Validate(a); verr != nil {
			return a, fmt.Errorf("%s: %w", routeFile, verr)
		}
	}
	return a, nil
}

// writeRouteSidecar writes a's route.json, or removes it for a non-route
// automation.
func (s Store) writeRouteSidecar(a Automation) error {
	path := filepath.Join(s.Folder(a.ID), routeFile)
	if !a.IsRoute() {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.MarshalIndent(a.Route, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(b, '\n'))
}

// checkUniqueRouteRepo refuses a second router for the same normalized
// repository on this Host.
func (s Store) checkUniqueRouteRepo(a Automation) error {
	if !a.IsRoute() || a.Route == nil {
		return nil
	}
	list, err := s.List()
	if err != nil {
		return err
	}
	for _, other := range list {
		if other.ID == a.ID || !other.IsRoute() || other.Route == nil {
			continue
		}
		if RepoRefsMatch(other.Route.Repo, a.Route.Repo) {
			name := other.Name
			if name == "" {
				name = other.ID
			}
			return invalid("a repository router for this repository already exists: %s", name)
		}
	}
	return nil
}

// Validate is why a cannot be saved, an *InvalidError, or nil.
func Validate(a Automation) error {
	if strings.TrimSpace(a.Name) == "" {
		return invalid("an automation needs a name")
	}
	switch a.TargetMode {
	case "", TargetModeSession, TargetModeRoute:
	default:
		return invalid("target mode %q is not session or route", a.TargetMode)
	}
	if a.IsRoute() {
		if a.TriggerMode != TriggerModeWebhook {
			return invalid("a repository router must be a webhook automation")
		}
		if strings.TrimSpace(a.TargetSessionID) != "" {
			return invalid("a repository router cannot target a session")
		}
		if a.DeliveryMode != "" {
			return invalid("a repository router cannot set deliveryMode")
		}
		if a.OwnedOnly {
			return invalid("ownedOnly cannot be used on a repository router")
		}
		if strings.TrimSpace(a.Schedule) != "" {
			return invalid("a repository router cannot also have a cron schedule")
		}
		if a.Route == nil {
			return invalid("a repository router needs its route configuration")
		}
		if err := ValidateRouteConfig(*a.Route); err != nil {
			return err
		}
	} else if a.Route != nil {
		return invalid("route configuration is only for repository routers")
	}
	if strings.TrimSpace(a.Prompt) == "" && !a.IsRoute() {
		return invalid("an automation needs a prompt")
	}
	switch a.TriggerMode {
	case "", TriggerModeSchedule:
		if _, err := ParseCron(a.Schedule); err != nil {
			return invalid("%s", err.Error())
		}
	case TriggerModeWebhook:
		if strings.TrimSpace(a.Schedule) != "" {
			return invalid("a webhook automation cannot also have a cron schedule")
		}
		if a.WebhookProvider != "" && !ValidWebhookProvider(a.WebhookProvider) {
			return invalid("webhook provider %q is not available; choose one of %s", a.WebhookProvider, strings.Join(WebhookProviderNames(), ", "))
		}
		if a.MaxConcurrency < 0 || a.MaxConcurrency > MaxAllowedConcurrency {
			return invalid("max concurrency %d must be between 1 and %d", a.MaxConcurrency, MaxAllowedConcurrency)
		}
	default:
		return invalid("trigger mode %q is not schedule or webhook", a.TriggerMode)
	}
	if t := strings.TrimSpace(a.TargetSessionID); t == "" {
		if a.DeliveryMode != "" {
			return invalid("deliveryMode needs targetSessionId")
		}
	} else if strings.EqualFold(t, "current") {
		return invalid("targetSessionId must be a session id, not %q", "current")
	}
	switch a.DeliveryMode {
	case "", DeliveryModeWake, DeliveryModeNotice:
	default:
		return invalid("delivery mode %q is not wake or notice", a.DeliveryMode)
	}
	if a.OwnedOnly {
		if !a.IsWebhook() {
			return invalid("ownedOnly is only for webhook automations")
		}
		if !a.TargetsSession() {
			return invalid("ownedOnly needs targetSessionId")
		}
	}
	if a.IsWebhook() {
		if a.PayloadRegex != "" {
			if _, err := regexp.Compile(a.PayloadRegex); err != nil {
				return invalid("payloadRegex is not a valid regular expression: %v", err)
			}
		}
		if a.MaxRunsPerHour < 0 || a.MaxRunsPerHour > MaxAllowedRunsPerHour {
			return invalid("maxRunsPerHour %d must be between 1 and %d, or 0 for no limit", a.MaxRunsPerHour, MaxAllowedRunsPerHour)
		}
		if a.MaxRunsPerDay < 0 || a.MaxRunsPerDay > MaxAllowedRunsPerDay {
			return invalid("maxRunsPerDay %d must be between 1 and %d, or 0 for no limit", a.MaxRunsPerDay, MaxAllowedRunsPerDay)
		}
	} else {
		if a.PayloadRegex != "" {
			return invalid("payloadRegex is only for webhook automations")
		}
		if a.MaxRunsPerHour != 0 {
			return invalid("maxRunsPerHour is only for webhook automations")
		}
		if a.MaxRunsPerDay != 0 {
			return invalid("maxRunsPerDay is only for webhook automations")
		}
	}
	if a.Timezone != "" {
		if _, err := time.LoadLocation(a.Timezone); err != nil {
			return invalid("unknown time zone %q", a.Timezone)
		}
	}
	switch a.Autonomy {
	case "", "low", "medium", "high":
	default:
		return invalid("autonomy %q is not low, medium or high", a.Autonomy)
	}
	if w := strings.TrimSpace(a.WorkingDirectory); w != "" && !filepath.IsAbs(w) {
		return invalid("the working directory %q is not a full path", a.WorkingDirectory)
	}
	return nil
}

// Clean is a as Save writes it: two that Clean makes equal run the same.
func Clean(a Automation) Automation {
	a.Name = strings.TrimSpace(a.Name)
	a.TargetMode = strings.ToLower(strings.TrimSpace(a.TargetMode))
	if a.TargetMode == TargetModeSession {
		a.TargetMode = ""
	}
	a.TriggerMode = strings.ToLower(strings.TrimSpace(a.TriggerMode))
	if a.TriggerMode == TriggerModeSchedule {
		a.TriggerMode = ""
	}
	a.WebhookProvider = strings.ToLower(strings.TrimSpace(a.WebhookProvider))
	if a.IsRoute() {
		// Keep conflicting fields so Validate rejects them instead of
		// silently rewriting a router into another automation.
		a.Route = CleanRouteConfig(a.Route)
		if a.IsWebhook() && a.WebhookProvider == "" {
			a.WebhookProvider = WebhookProviderGit
		}
		a.MaxConcurrency = 0
		a.Model = ""
		a.ReasoningEffort = ""
		a.Autonomy = ""
		a.WorkingDirectory = ""
		a.Timezone = ""
	} else {
		a.TargetSessionID = strings.TrimSpace(a.TargetSessionID)
		a.DeliveryMode = strings.ToLower(strings.TrimSpace(a.DeliveryMode))
		if a.TargetSessionID == "" {
			a.DeliveryMode = ""
		} else if a.DeliveryMode == DeliveryModeWake {
			a.DeliveryMode = ""
		}
		if a.IsWebhook() {
			a.Schedule = ""
			a.Timezone = ""
			if a.WebhookProvider == "" {
				a.WebhookProvider = WebhookProviderGit
			}
			if a.MaxConcurrency == 0 {
				a.MaxConcurrency = DefaultWebhookConcurrency
			}
		} else {
			a.WebhookProvider = ""
			a.MaxConcurrency = 0
			a.PayloadRegex = ""
			a.MaxRunsPerHour = 0
			a.MaxRunsPerDay = 0
		}
		a.Schedule = strings.Join(strings.Fields(a.Schedule), " ")
		a.Timezone = strings.TrimSpace(a.Timezone)
		a.Prompt = strings.TrimSpace(strings.ReplaceAll(a.Prompt, "\r\n", "\n"))
		a.Model = strings.TrimSpace(a.Model)
		a.ReasoningEffort = strings.TrimSpace(a.ReasoningEffort)
		a.Autonomy = strings.TrimSpace(a.Autonomy)
		if w := strings.TrimSpace(a.WorkingDirectory); w != "" {
			a.WorkingDirectory = filepath.Clean(w)
		} else {
			a.WorkingDirectory = ""
		}
		if a.TargetsSession() {
			// A Session that receives the delivery keeps its own settings.
			a.WorkingDirectory = ""
			a.Model = ""
			a.ReasoningEffort = ""
			a.Autonomy = ""
			a.MaxConcurrency = 0
		}
	}
	if a.IsRoute() {
		a.Prompt = strings.TrimSpace(strings.ReplaceAll(a.Prompt, "\r\n", "\n"))
	}
	a.ForkedFrom = strings.TrimSpace(a.ForkedFrom)
	a.ForkedFromName = strings.TrimSpace(a.ForkedFromName)
	a.Invalid = ""
	return a
}

// newID is the id of a new Automation called name.
func (s Store) newID(name string) (string, error) {
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return "", err
	}
	taken := map[string]bool{}
	for _, e := range entries {
		taken[e.Name()] = true
	}
	return ID(name, taken), nil
}

// Adopt creates an Automation in folder, a folder of Dir prepared with its
// files, which becomes the Automation's own; CreatedAt is now when zero.
func (s Store) Adopt(a Automation, folder string) (Automation, error) {
	a = Clean(a)
	if err := Validate(a); err != nil {
		return Automation{}, err
	}
	if err := s.checkUniqueRouteRepo(a); err != nil {
		return Automation{}, err
	}
	id, err := s.newID(a.Name)
	if err != nil {
		return Automation{}, err
	}
	a.ID = id
	if a.CreatedAt.IsZero() {
		a.CreatedAt = time.Now()
	}
	a.CreatedAt = a.CreatedAt.Truncate(time.Second)
	if err := writeAtomic(filepath.Join(folder, heartbeatFile), []byte(formatHeartbeat(a))); err != nil {
		return Automation{}, err
	}
	if a.IsRoute() {
		rb, jerr := json.MarshalIndent(a.Route, "", "  ")
		if jerr != nil {
			return Automation{}, jerr
		}
		if err := writeAtomic(filepath.Join(folder, routeFile), append(rb, '\n')); err != nil {
			return Automation{}, err
		}
	}
	if err := rename(folder, s.Folder(id)); err != nil {
		return Automation{}, err
	}
	return a, nil
}

// Save writes a, creating it when its ID is empty (the ID then comes from
// its name, and CreatedAt is now when zero). An edit keeps the creation
// time when a has none.
func (s Store) Save(a Automation) (Automation, error) {
	a = Clean(a)
	created := a.ID == ""
	if err := Validate(a); err != nil {
		return Automation{}, err
	}
	if err := s.checkUniqueRouteRepo(a); err != nil {
		return Automation{}, err
	}
	if a.ID == "" {
		if err := os.MkdirAll(s.Dir, 0o755); err != nil {
			return Automation{}, err
		}
		id, err := s.newID(a.Name)
		if err != nil {
			return Automation{}, err
		}
		a.ID = id
		if a.CreatedAt.IsZero() {
			a.CreatedAt = time.Now()
		}
		a.CreatedAt = a.CreatedAt.Truncate(time.Second)
		tmp, err := os.MkdirTemp(s.Dir, ".new-*")
		if err != nil {
			return Automation{}, err
		}
		if err := writeAtomic(filepath.Join(tmp, heartbeatFile), []byte(formatHeartbeat(a))); err != nil {
			_ = os.RemoveAll(tmp)
			return Automation{}, err
		}
		if a.IsRoute() {
			rb, jerr := json.MarshalIndent(a.Route, "", "  ")
			if jerr != nil {
				_ = os.RemoveAll(tmp)
				return Automation{}, jerr
			}
			if err := writeAtomic(filepath.Join(tmp, routeFile), append(rb, '\n')); err != nil {
				_ = os.RemoveAll(tmp)
				return Automation{}, err
			}
		}
		if a.IsWebhook() {
			if _, err := writeNewWebhookSecret(filepath.Join(tmp, webhookSecretFile)); err != nil {
				_ = os.RemoveAll(tmp)
				return Automation{}, err
			}
		}
		if err := rename(tmp, s.Folder(a.ID)); err != nil {
			_ = os.RemoveAll(tmp)
			return Automation{}, err
		}
		return a, nil
	} else {
		// Saving over an unreadable HEARTBEAT.md repairs it.
		old, err := s.Get(a.ID)
		if err != nil && !errors.Is(err, ErrUnreadable) {
			return Automation{}, err
		}
		if a.CreatedAt.IsZero() {
			a.CreatedAt = old.CreatedAt
		}
		if a.ForkedFrom == "" {
			a.ForkedFrom, a.ForkedFromName = old.ForkedFrom, old.ForkedFromName
		}
	}
	a.CreatedAt = a.CreatedAt.Truncate(time.Second)
	if a.IsRoute() {
		if err := s.writeRouteSidecar(a); err != nil {
			if created {
				_ = os.RemoveAll(s.Folder(a.ID))
			}
			return Automation{}, err
		}
	}
	if err := writeAtomic(filepath.Join(s.Folder(a.ID), heartbeatFile), []byte(formatHeartbeat(a))); err != nil {
		if created {
			_ = os.RemoveAll(s.Folder(a.ID))
		}
		return Automation{}, err
	}
	if !a.IsRoute() {
		if err := s.writeRouteSidecar(a); err != nil {
			return Automation{}, err
		}
	}
	return a, nil
}

// SetPaused pauses or resumes an Automation.
func (s Store) SetPaused(id string, paused bool) error {
	a, err := s.Get(id)
	if err != nil {
		return err
	}
	a.Paused = paused
	return writeAtomic(filepath.Join(s.Folder(id), heartbeatFile), []byte(formatHeartbeat(a)))
}

// Delete removes an Automation's folder, its runs' records with it, also
// when its HEARTBEAT.md cannot be read.
func (s Store) Delete(id string) error {
	if err := checkID(id); err != nil {
		return err
	}
	if info, err := os.Stat(s.Folder(id)); errors.Is(err, fs.ErrNotExist) || err == nil && !info.IsDir() {
		return fmt.Errorf("%w: %s", ErrNotFound, id)
	} else if err != nil {
		return err
	}
	return os.RemoveAll(s.Folder(id))
}

// Runs are an Automation's run records, oldest first.
func (s Store) Runs(id string) ([]Run, error) {
	if err := checkID(id); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(s.Folder(id), runsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Run
	for line := range bytes.Lines(b) {
		var r Run
		if json.Unmarshal(line, &r) == nil && r.RunID != "" {
			r.AutomationID = id
			out = append(out, r)
		}
	}
	return out, nil
}

// SaveRun adds r to the Automation's records, or replaces the one with its
// RunID, keeping the last MaxRuns. It fails when the Automation's folder is
// gone, rather than bring it back. An error longer than 4 KiB is cut.
func (s Store) SaveRun(id string, r Run) error {
	r.Error = cut(r.Error, maxError)
	runs, err := s.Runs(id)
	if err != nil {
		return err
	}
	if i := slices.IndexFunc(runs, func(x Run) bool { return x.RunID == r.RunID }); i >= 0 {
		runs[i] = r
	} else {
		runs = append(runs, r)
	}
	if len(runs) > MaxRuns {
		runs = runs[len(runs)-MaxRuns:]
	}
	var b bytes.Buffer
	for _, x := range runs {
		// The folder says whose run it is.
		x.AutomationID = ""
		line, err := json.Marshal(x)
		if err != nil {
			return err
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	return writeAtomic(filepath.Join(s.Folder(id), runsFile), b.Bytes())
}

// Deliveries are an Automation's delivery records, oldest first.
func (s Store) Deliveries(id string) ([]Delivery, error) {
	if err := checkID(id); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(s.Folder(id), deliveriesFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Delivery
	for line := range bytes.Lines(b) {
		var d Delivery
		if json.Unmarshal(line, &d) == nil && d.ID != "" {
			out = append(out, d)
		}
	}
	return out, nil
}

// SaveDelivery adds d to the Automation's delivery records, or replaces the
// one with its ID, keeping the last MaxDeliveries and those no older than
// DeliveryRetention before now. It fails when the folder is gone.
func (s Store) SaveDelivery(id string, d Delivery, now time.Time) error {
	d.Reason = cut(d.Reason, maxError)
	d.Summary = cut(d.Summary, 400)
	list, err := s.Deliveries(id)
	if err != nil {
		return err
	}
	if i := slices.IndexFunc(list, func(x Delivery) bool { return x.ID == d.ID }); i >= 0 {
		list[i] = d
	} else {
		list = append(list, d)
	}
	if !now.IsZero() {
		kept := list[:0]
		for _, x := range list {
			if x.At.IsZero() || now.Sub(x.At) <= DeliveryRetention {
				kept = append(kept, x)
			}
		}
		list = kept
	}
	if len(list) > MaxDeliveries {
		list = list[len(list)-MaxDeliveries:]
	}
	var b bytes.Buffer
	for _, x := range list {
		line, err := json.Marshal(x)
		if err != nil {
			return err
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	return writeAtomic(filepath.Join(s.Folder(id), deliveriesFile), b.Bytes())
}

// State reads state.json; an empty State when there is none.
func (s Store) State() (State, error) {
	st := State{LastScheduled: map[string]time.Time{}}
	b, err := os.ReadFile(filepath.Join(s.Dir, stateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return State{LastScheduled: map[string]time.Time{}}, fmt.Errorf("%s: %w", stateFile, err)
	}
	if st.LastScheduled == nil {
		st.LastScheduled = map[string]time.Time{}
	}
	if st.PausedReason == nil {
		st.PausedReason = map[string]string{}
	}
	return st, nil
}

// SaveState writes state.json.
func (s Store) SaveState(st State) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.Dir, stateFile), append(b, '\n'))
}

func generateWebhookSecret() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "whsec_" + hex.EncodeToString(raw[:]), nil
}

func writeNewWebhookSecret(file string) (string, error) {
	secret, err := generateWebhookSecret()
	if err != nil {
		return "", err
	}
	if err := writeAtomicMode(file, []byte(secret+"\n"), 0o600); err != nil {
		return "", err
	}
	return secret, nil
}

// WebhookSecret reads an Automation's webhook secret, or "" when none exists.
func (s Store) WebhookSecret(id string) (string, error) {
	if err := checkID(id); err != nil {
		return "", err
	}
	b, err := os.ReadFile(filepath.Join(s.Folder(id), webhookSecretFile))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// EnsureWebhookSecret returns the Automation's webhook secret, generating and
// persisting one with 0600 permissions if absent.
func (s Store) EnsureWebhookSecret(id string) (string, error) {
	secret, err := s.WebhookSecret(id)
	if err != nil || secret != "" {
		return secret, err
	}
	return writeNewWebhookSecret(filepath.Join(s.Folder(id), webhookSecretFile))
}

// RotateWebhookSecret replaces the Automation's webhook secret with a new random one.
func (s Store) RotateWebhookSecret(id string) (string, error) {
	if err := checkID(id); err != nil {
		return "", err
	}
	if _, err := os.Stat(s.Folder(id)); errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%w: %s", ErrNotFound, id)
	} else if err != nil {
		return "", err
	}
	return writeNewWebhookSecret(filepath.Join(s.Folder(id), webhookSecretFile))
}

// SeenEvents reads the bounded list of recently processed webhook event keys.
func (s Store) SeenEvents(id string) ([]string, error) {
	if err := checkID(id); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(s.Folder(id), seenEventsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var keys []string
	if err := json.Unmarshal(b, &keys); err != nil {
		return nil, nil
	}
	return keys, nil
}

// SaveSeenEvents persists the most recent MaxSeenEvents webhook event keys.
func (s Store) SaveSeenEvents(id string, keys []string) error {
	if err := checkID(id); err != nil {
		return err
	}
	if len(keys) > MaxSeenEvents {
		keys = keys[len(keys)-MaxSeenEvents:]
	}
	b, err := json.Marshal(keys)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.Folder(id), seenEventsFile), append(b, '\n'))
}

// RecentBodies reads the recent webhook body hashes of Automation id.
func (s Store) RecentBodies(id string) ([]RecentBody, error) {
	if err := checkID(id); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(s.Folder(id), recentBodiesFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list []RecentBody
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, nil
	}
	return list, nil
}

// SaveRecentBodies writes the recent webhook body hashes of id, keeping at
// most MaxRecentBodies newest entries.
func (s Store) SaveRecentBodies(id string, list []RecentBody) error {
	if err := checkID(id); err != nil {
		return err
	}
	if len(list) > MaxRecentBodies {
		list = list[len(list)-MaxRecentBodies:]
	}
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.Folder(id), recentBodiesFile), append(b, '\n'))
}

// PRSessions reads the PRKey -> PRSession map recorded for Automation id.
func (s Store) PRSessions(id string) (map[string]PRSession, error) {
	if err := checkID(id); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(s.Folder(id), prSessionsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]PRSession{}, nil
	}
	if err != nil {
		return nil, err
	}
	var m map[string]PRSession
	if err := json.Unmarshal(b, &m); err != nil {
		return map[string]PRSession{}, fmt.Errorf("%s: %w", prSessionsFile, err)
	}
	if m == nil {
		m = map[string]PRSession{}
	}
	return m, nil
}

// SavePRSessions writes the PRKey -> PRSession map for Automation id, keeping
// at most the MaxPRSessions most recently updated entries.
func (s Store) SavePRSessions(id string, sessions map[string]PRSession) error {
	if err := checkID(id); err != nil {
		return err
	}
	trimmed := make(map[string]PRSession, len(sessions))
	for k, v := range sessions {
		if k != "" && v.SessionID != "" {
			trimmed[k] = v
		}
	}
	if len(trimmed) > MaxPRSessions {
		type entry struct {
			key string
			val PRSession
		}
		all := make([]entry, 0, len(trimmed))
		for k, v := range trimmed {
			all = append(all, entry{k, v})
		}
		slices.SortFunc(all, func(a, b entry) int {
			if c := b.val.UpdatedAt.Compare(a.val.UpdatedAt); c != 0 {
				return c
			}
			return strings.Compare(b.key, a.key)
		})
		trimmed = make(map[string]PRSession, MaxPRSessions)
		for _, e := range all[:MaxPRSessions] {
			trimmed[e.key] = e.val
		}
	}
	b, err := json.MarshalIndent(trimmed, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.Folder(id), prSessionsFile), append(b, '\n'))
}

// cut is s cut to at most n bytes, at the start of a character.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// writeAtomic replaces file whole, so a reader never sees half of it. It
// does not make the folder.
func writeAtomic(file string, data []byte) error {
	return writeAtomicMode(file, data, 0)
}

func writeAtomicMode(file string, data []byte, mode fs.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(file), "."+filepath.Base(file)+".tmp*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if mode != 0 {
		err = f.Chmod(mode)
	}
	if err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = rename(tmp, file)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

func formatHeartbeat(a Automation) string {
	var b strings.Builder
	b.WriteString("---\n")
	field := func(key, value string) {
		if value != "" {
			b.WriteString(key + ": " + yamlString(value) + "\n")
		}
	}
	field("name", a.Name)
	if a.IsWebhook() {
		field("trigger", TriggerModeWebhook)
		if a.IsRoute() {
			b.WriteString("targetMode: " + TargetModeRoute + "\n")
		}
		field("webhookProvider", a.WebhookProvider)
		if a.MaxConcurrency > 0 {
			b.WriteString("maxConcurrency: " + strconv.Itoa(a.MaxConcurrency) + "\n")
		}
		field("payloadRegex", a.PayloadRegex)
		if a.OwnedOnly {
			b.WriteString("ownedOnly: true\n")
		}
		if a.MaxRunsPerHour > 0 {
			b.WriteString("maxRunsPerHour: " + strconv.Itoa(a.MaxRunsPerHour) + "\n")
		}
		if a.MaxRunsPerDay > 0 {
			b.WriteString("maxRunsPerDay: " + strconv.Itoa(a.MaxRunsPerDay) + "\n")
		}
	}
	field("schedule", a.Schedule)
	field("timezone", a.Timezone)
	field("targetSessionId", a.TargetSessionID)
	field("deliveryMode", a.DeliveryMode)
	field("model", a.Model)
	field("reasoningEffort", a.ReasoningEffort)
	field("autonomy", a.Autonomy)
	field("workingDirectory", a.WorkingDirectory)
	if a.Paused {
		b.WriteString("paused: true\n")
	}
	if !a.CreatedAt.IsZero() {
		field("createdAt", a.CreatedAt.Format(time.RFC3339))
	}
	field("forkedFrom", a.ForkedFrom)
	field("forkedFromName", a.ForkedFromName)
	b.WriteString("---\n\n")
	b.WriteString(strings.TrimSpace(a.Prompt))
	b.WriteString("\n")
	return b.String()
}

// yamlString is value as a YAML scalar: plain when YAML reads it back as the
// same string, else double-quoted (a JSON string is a YAML one).
func yamlString(value string) string {
	plain := value == strings.TrimSpace(value) &&
		!strings.ContainsAny(value[:1], "-?:,[]{}#&*!|>'\"%@`") &&
		!strings.Contains(value, ": ") && !strings.Contains(value, " #") && !strings.HasSuffix(value, ":") &&
		!strings.ContainsFunc(value, func(r rune) bool { return r < ' ' || r == 0x7f })
	if plain {
		switch strings.ToLower(value) {
		case "true", "false", "yes", "no", "on", "off", "null", "~", "y", "n":
			plain = false
		}
		if _, err := strconv.ParseFloat(value, 64); err == nil {
			plain = false
		}
	}
	if plain {
		return value
	}
	b, _ := json.Marshal(value)
	return string(b)
}

// parseHeartbeat reads the front matter's top-level "key: value" lines that
// Droi uses, leaving other keys and nested values alone, and the prompt
// below it.
func parseHeartbeat(text string) (Automation, error) {
	text = strings.TrimPrefix(strings.ReplaceAll(text, "\r\n", "\n"), "\ufeff")
	lines := strings.Split(text, "\n")
	fence := func(l string) bool { return strings.TrimRight(l, " \t") == "---" }
	if !fence(lines[0]) {
		return Automation{}, errors.New("HEARTBEAT.md has no front matter")
	}
	end := slices.IndexFunc(lines[1:], fence) + 1
	if end == 0 {
		return Automation{}, errors.New("HEARTBEAT.md's front matter has no end")
	}
	var a Automation
	for _, line := range lines[1:end] {
		if line == "" || line[0] == ' ' || line[0] == '\t' || line[0] == '#' || line[0] == '-' {
			continue
		}
		key, raw, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v := yamlValue(raw)
		switch strings.TrimSpace(key) {
		case "name":
			a.Name = v
		case "trigger":
			a.TriggerMode = strings.ToLower(v)
		case "targetMode":
			a.TargetMode = strings.ToLower(strings.TrimSpace(v))
		case "webhookProvider":
			a.WebhookProvider = strings.ToLower(v)
		case "maxConcurrency":
			if n, err := strconv.Atoi(v); err == nil {
				a.MaxConcurrency = n
			}
		case "targetSessionId":
			a.TargetSessionID = v
		case "deliveryMode":
			a.DeliveryMode = strings.ToLower(v)
		case "ownedOnly":
			a.OwnedOnly = strings.EqualFold(v, "true")
		case "payloadRegex":
			a.PayloadRegex = v
		case "maxRunsPerHour":
			n, err := strconv.Atoi(v)
			if err != nil {
				return Automation{}, fmt.Errorf("maxRunsPerHour %q is not a number", v)
			}
			a.MaxRunsPerHour = n
		case "maxRunsPerDay":
			n, err := strconv.Atoi(v)
			if err != nil {
				return Automation{}, fmt.Errorf("maxRunsPerDay %q is not a number", v)
			}
			a.MaxRunsPerDay = n
		case "schedule":
			a.Schedule = v
		case "timezone":
			a.Timezone = v
		case "model":
			a.Model = v
		case "reasoningEffort":
			a.ReasoningEffort = v
		case "autonomy":
			a.Autonomy = v
		case "workingDirectory":
			a.WorkingDirectory = v
		case "paused":
			a.Paused = strings.EqualFold(v, "true")
		case "createdAt":
			a.CreatedAt, _ = time.Parse(time.RFC3339, v)
		case "forkedFrom":
			a.ForkedFrom = v
		case "forkedFromName":
			a.ForkedFromName = v
		}
	}
	if a.Name == "" || (!a.IsWebhook() && a.Schedule == "") {
		return Automation{}, errors.New("HEARTBEAT.md needs a name and a schedule")
	}
	a.Prompt = strings.TrimSpace(strings.Join(lines[end+1:], "\n"))
	return a, nil
}

// yamlValue reads a scalar: double- or single-quoted, or plain up to a
// comment. A block scalar ("|", ">") reads as "".
func yamlValue(raw string) string {
	v := strings.TrimSpace(raw)
	switch {
	case v == "":
		return ""
	case v[0] == '"':
		for i := 1; i < len(v); i++ {
			switch v[i] {
			case '\\':
				i++
			case '"':
				if s, err := strconv.Unquote(v[:i+1]); err == nil {
					return s
				}
				return v[1:i]
			}
		}
		return strings.Trim(v, `"`)
	case v[0] == '\'':
		var b strings.Builder
		for i := 1; i < len(v); i++ {
			if v[i] == '\'' {
				if i+1 < len(v) && v[i+1] == '\'' {
					b.WriteByte('\'')
					i++
					continue
				}
				break
			}
			b.WriteByte(v[i])
		}
		return b.String()
	case v[0] == '|' || v[0] == '>':
		return ""
	}
	if i := strings.Index(v, " #"); i >= 0 {
		v = strings.TrimSpace(v[:i])
	}
	return v
}

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/kkkk2323/droid-sdk-go/protocol"
)

// The Host's Workstreams (ADR 0036), which every Client lists and starts
// through its Gateway.
const (
	// WorkstreamsPath answers the Workstreams, active and archived, to a GET.
	WorkstreamsPath = "/workstreams"
	// WorkstreamCreatePath starts a Workstream, to a POST of a
	// NewWorkstream; it answers 201 with a WorkstreamCreated.
	WorkstreamCreatePath = "/workstreams/create"
	// WorkstreamSettingsPath changes a Workstream's agent model settings, to
	// a POST of a WorkstreamSettings; it answers 204.
	WorkstreamSettingsPath = "/workstreams/settings"
	// WorkstreamArchivePath archives the Workstream WorkstreamIDQuery
	// names, to a POST; it answers a WorkstreamArchived.
	WorkstreamArchivePath = "/workstreams/archive"
	// WorkstreamEditPath renames a Workstream or changes its symbol, to a POST
	// of a WorkstreamEdit; it answers 204. A Host whose Workstreams do not
	// implement WorkstreamEditor answers 404.
	WorkstreamEditPath = "/workstreams/edit"
	// WorkstreamAgentInterruptPath stops a single agent's turn (POST).
	WorkstreamAgentInterruptPath = "/workstreams/agent/interrupt"
	// WorkstreamAgentRenamePath renames a single agent (POST).
	WorkstreamAgentRenamePath = "/workstreams/agent/rename"
	// WorkstreamAgentArchivePath archives a single agent (POST).
	WorkstreamAgentArchivePath = "/workstreams/agent/archive"
	// WorkstreamListenerCreatePath creates a read-only listener Agent in a
	// Workstream, to a POST of a NewWorkstreamListener; it answers 201 with a
	// WorkstreamAgent.
	WorkstreamListenerCreatePath = "/workstreams/listener/create"
	// WorkstreamTasksPath lists a Workstream's structured tasks (GET).
	WorkstreamTasksPath = "/workstreams/tasks"
	// WorkstreamTaskPath updates one task's title, notes, status or stage (POST).
	WorkstreamTaskPath = "/workstreams/task"
	// WorkstreamExperimentsPath answers the Experiments (ADR 0043) the task
	// WorkstreamTaskQuery names links, as a WorkstreamExperiments (GET). A
	// Host without them answers 404.
	WorkstreamExperimentsPath = "/workstreams/experiments"
	// WorkstreamLedgersPath reads a Workstream's progress ledgers (GET).
	WorkstreamLedgersPath = "/workstreams/ledgers"
	// WorkstreamFilesPath lists entries in a Workstream's Shared Folder (GET).
	WorkstreamFilesPath = "/workstreams/files"
	// WorkstreamFilePath reads (GET), writes (POST), or deletes (DELETE) one
	// file in a Workstream's Shared Folder.
	WorkstreamFilePath = "/workstreams/file"
	// WorkstreamEventsPath is the WebSocket push stream for Workstream changes.
	WorkstreamEventsPath = "/workstreams/events"

	WorkstreamIDQuery     = "id"
	WorkstreamPrefixQuery = "prefix"
	WorkstreamPathQuery   = "path"
	WorkstreamStatusQuery = "status"
	WorkstreamTaskQuery   = "task"
)

// WorkstreamStarterResearch is the NewWorkstream.Starter of an autoresearch
// run.
const WorkstreamStarterResearch = "research"

// MaxWorkstreamTitle is the longest name a Workstream may have, in
// characters.
const MaxWorkstreamTitle = 120

// maxWorkstreamSymbol is the longest symbol name a Workstream may have.
const maxWorkstreamSymbol = 32

// maxModelIDCharacters caps a Workstream model name, in characters.
const maxModelIDCharacters = 120

var workstreamReasoningEfforts = []string{
	string(protocol.ReasoningEffortNone), string(protocol.ReasoningEffortOff),
	string(protocol.ReasoningEffortMinimal), string(protocol.ReasoningEffortLow),
	string(protocol.ReasoningEffortMedium), string(protocol.ReasoningEffortHigh),
	string(protocol.ReasoningEffortXhigh), string(protocol.ReasoningEffortMax),
	string(protocol.ReasoningEffortDynamic),
}

// ValidModelID reports that s can name a Workstream's model: "" or a name of
// at most maxModelIDCharacters characters with no control characters.
func ValidModelID(s string) bool {
	if strings.ContainsFunc(s, unicode.IsControl) {
		return false
	}
	return utf8.RuneCountInString(strings.TrimSpace(s)) <= maxModelIDCharacters
}

// ValidReasoningEffort reports that s can be a Workstream's reasoning effort:
// "" or one of the reasoning efforts the Daemon defines, with no control
// characters.
func ValidReasoningEffort(s string) bool {
	if strings.ContainsFunc(s, unicode.IsControl) {
		return false
	}
	s = strings.TrimSpace(s)
	return s == "" || slices.Contains(workstreamReasoningEfforts, s)
}

func invalidModelSettings(model, effort string) string {
	switch {
	case !ValidModelID(model):
		return "The model name is invalid or too long."
	case !ValidReasoningEffort(effort):
		return "Unknown reasoning effort."
	}
	return ""
}

// ValidWorkstreamSymbol reports that s can be a Workstream's symbol: the name
// of an icon, lowercase letters, digits and dashes; "" is the Client's own.
func ValidWorkstreamSymbol(s string) bool {
	if len(s) > maxWorkstreamSymbol {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

// Workstream is a Workstream as the Host keeps it.
type Workstream struct {
	ID string `json:"id"`
	// Title is its name: its orchestrator's Session title as it stands now.
	Title     string `json:"title"`
	Workspace string `json:"workspace"`
	// Symbol is the name of its icon, also on its orchestrator's tag; ""
	// leaves the icon to the Client.
	Symbol string `json:"symbol,omitempty"`
	// SharedFolder is the folder its Sessions share, on the Host's computer.
	SharedFolder   string `json:"sharedFolder"`
	OrchestratorID string `json:"orchestratorId"`
	// PreviousOrchestratorIDs are Sessions the orchestrator was handed off
	// from; automations targeting them still belong to this Workstream.
	PreviousOrchestratorIDs []string `json:"previousOrchestratorIds,omitempty"`
	// OrchestratorToolMode and OrchestratorScriptCapable are ToolMode and
	// ScriptCapable of its orchestrator.
	OrchestratorToolMode      string `json:"orchestratorToolMode,omitempty"`
	OrchestratorScriptCapable *bool  `json:"orchestratorScriptCapable,omitempty"`
	// Starting are the agents being started: their Sessions are not there
	// yet. They are not kept across a restart of Droi.
	Starting []WorkstreamStarting `json:"starting,omitempty"`
	// AgentModel and AgentReasoningEffort are its agents' settings; "" is
	// the orchestrator's.
	AgentModel           string            `json:"agentModel"`
	AgentReasoningEffort string            `json:"agentReasoningEffort"`
	CreatedAt            string            `json:"createdAt"`
	ArchivedAt           string            `json:"archivedAt,omitempty"`
	Agents               []WorkstreamAgent `json:"agents"`
	// Repositories are the normalized repositories this Workstream's
	// workspace and agent worktrees point at, for matching repository
	// routers; no local paths or secrets.
	Repositories []RepoRefView `json:"repositories,omitempty"`
}

// WorkstreamAgent is one of a Workstream's agents. Whether it works or waits
// on the user, a Client reads from the Daemon.
type WorkstreamAgent struct {
	SessionID string `json:"sessionId"`
	// PreviousSessionIDs are Sessions the agent was handed off from.
	PreviousSessionIDs []string `json:"previousSessionIds,omitempty"`
	Title              string   `json:"title"`
	// WorktreePath and Branch are its worktree, "" when the Workspace is no
	// git repository; BaseBranch is what its branch was cut from.
	WorktreePath string `json:"worktreePath,omitempty"`
	Branch       string `json:"branch,omitempty"`
	BaseBranch   string `json:"baseBranch,omitempty"`
	// Model and ReasoningEffort are the agent model settings it last took
	// up; a model the user picked in its own Session differs from them.
	Model           string `json:"model,omitempty"`
	ReasoningEffort string `json:"reasoningEffort,omitempty"`
	CreatedAt       string `json:"createdAt"`
	ArchivedAt      string `json:"archivedAt,omitempty"`
	// Awaiting is set while the orchestrator waits on its report.
	Awaiting   bool              `json:"awaiting"`
	LastReport *WorkstreamReport `json:"lastReport,omitempty"`
	// Unattended is true for a read-only listener Agent: no worktree or
	// branch, and a valid repository router fallback target.
	Unattended bool `json:"unattended,omitempty"`
	// ToolMode is the tool execution mode the Daemon resolved for the agent,
	// "direct_only" or "script_only"; "" when the Host does not know. droid
	// decides again only at the first turn after the agent's model changes,
	// so it may be the mode of ToolModeModel rather than of Model.
	ToolMode      string `json:"toolMode,omitempty"`
	ToolModeModel string `json:"toolModeModel,omitempty"`
	// ScriptCapable is whether the model the agent has now may use Script;
	// nil when that is not known.
	ScriptCapable *bool `json:"scriptCapable,omitempty"`
	// LastActivityAt is when the Host last saw the agent's Session do
	// something, "" when it has not.
	LastActivityAt string `json:"lastActivityAt,omitempty"`
}

// WorkstreamStarting is an agent the orchestrator asked for, whose Session
// the Host is still making.
type WorkstreamStarting struct {
	Title     string `json:"title"`
	StartedAt string `json:"startedAt"`
}

// WorkstreamReport is what an agent last reported.
type WorkstreamReport struct {
	// Kind is "done", "blocked" or "update".
	Kind string `json:"kind"`
	Text string `json:"text"`
	At   string `json:"at"`
}

// NewWorkstream is a Workstream to start: Title is at most
// MaxWorkstreamTitle characters; Goal is the orchestrator's first message,
// "" leaving it to the user; Symbol the name of its icon; Model and
// ReasoningEffort are the orchestrator's, "" the Daemon's defaults.
type NewWorkstream struct {
	Title     string `json:"title"`
	Workspace string `json:"workspace"`
	Goal      string `json:"goal"`
	// Starter, optional, is how the Workstream sets out:
	// WorkstreamStarterResearch has its orchestrator run autoresearch
	// (ADR 0043) on the user's first message. A Host that does not know it
	// refuses the request.
	Starter              string `json:"starter,omitempty"`
	Symbol               string `json:"symbol,omitempty"`
	Model                string `json:"model"`
	ReasoningEffort      string `json:"reasoningEffort"`
	AgentModel           string `json:"agentModel"`
	AgentReasoningEffort string `json:"agentReasoningEffort"`
}

// NewWorkstreamListener is a read-only listener Agent to create from a Client
// rather than the orchestrator. Prompt holds optional filtering instructions;
// Model and ReasoningEffort are optional and, when given, stay fixed to this
// listener while the Workstream's agent settings change.
type NewWorkstreamListener struct {
	WorkstreamID    string `json:"workstreamId"`
	Title           string `json:"title"`
	Prompt          string `json:"prompt,omitempty"`
	Model           string `json:"model,omitempty"`
	ReasoningEffort string `json:"reasoningEffort,omitempty"`
}

// WorkstreamCreated is a started Workstream.
type WorkstreamCreated struct {
	WorkstreamID   string `json:"workstreamId"`
	OrchestratorID string `json:"orchestratorId"`
	// Starter is the NewWorkstream.Starter it set out with. A Host from
	// before starters takes the request and answers none, which is how a
	// Client that asked for one learns it was left out.
	Starter string `json:"starter,omitempty"`
}

// WorkstreamSettings are a Workstream's new agent model settings.
type WorkstreamSettings struct {
	ID                   string `json:"id"`
	AgentModel           string `json:"agentModel"`
	AgentReasoningEffort string `json:"agentReasoningEffort"`
}

// WorkstreamEdit is a change of a Workstream's name or symbol; a nil field
// stays as it is, and a Symbol of "" clears it.
type WorkstreamEdit struct {
	ID     string  `json:"id"`
	Title  *string `json:"title,omitempty"`
	Symbol *string `json:"symbol,omitempty"`
}

// WorkstreamEditor is the part of a Host's Workstreams that edits one; it
// is separate from Workstreams so that an older implementation still fits.
type WorkstreamEditor interface {
	Edit(ctx context.Context, e WorkstreamEdit) error
}

// WorkstreamArchived is an archived Workstream: the worktrees kept because
// they hold changes.
type WorkstreamArchived struct {
	KeptWorktrees []string `json:"keptWorktrees"`
}

// ConflictError is a state conflict (HTTP 409), such as archiving a busy
// agent without force or writing a shared file against a stale fingerprint.
type ConflictError struct {
	Code   string `json:"code,omitempty"`
	Reason string `json:"reason"`
}

func (e *ConflictError) Error() string { return e.Reason }

// ErrWorkstreamsElsewhere is a Host whose Workstreams another Droi on its
// computer runs, from the same data folder. The Host answers it 503.
var ErrWorkstreamsElsewhere = errors.New("another Droi on this computer runs its workstreams")

// WorkstreamAgentAction names a Workstream and one of its agents.
type WorkstreamAgentAction struct {
	WorkstreamID string `json:"workstreamId"`
	AgentID      string `json:"agentId"`
	Title        string `json:"title,omitempty"`
	Force        bool   `json:"force,omitempty"`
}

// WorkstreamAgentArchived is the result of archiving a single agent.
type WorkstreamAgentArchived struct {
	Removed      bool   `json:"removed"`
	KeptWorktree string `json:"keptWorktree,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

// WorkstreamTaskLink attaches a session, PR, document, URL or Experiment to a
// task: Type is "session_id", "pr_url", "document", "url" or "experiment",
// and an Experiment's Value is its file's path in the Shared Folder.
type WorkstreamTaskLink struct {
	Type  string `json:"type"`
	Value string `json:"value"`
	Label string `json:"label,omitempty"`
}

// WorkstreamTask is a structured task stored in a Workstream's Shared Folder.
type WorkstreamTask struct {
	ID        string               `json:"id"`
	Title     string               `json:"title"`
	Notes     string               `json:"notes,omitempty"`
	Status    string               `json:"status"`
	Stage     string               `json:"stage,omitempty"`
	Fields    map[string]any       `json:"fields,omitempty"`
	Links     []WorkstreamTaskLink `json:"links,omitempty"`
	Version   int                  `json:"version"`
	CreatedAt string               `json:"createdAt"`
	UpdatedAt string               `json:"updatedAt"`
}

// WorkstreamExperimentMetric is one measure of an Experiment. Every
// Experiment carries its own copy of the definition (label, unit, direction,
// goal, limit); the baseline's copy is the run's.
type WorkstreamExperimentMetric struct {
	// Name is the metric's key in the Experiment's file.
	Name  string `json:"name"`
	Label string `json:"label"`
	// Unit "usd" and "percent" read as money and percent; any other shows
	// after the value.
	Unit string `json:"unit,omitempty"`
	// Direction is "min" or "max", which way the metric improves; any other
	// value is one a Client cannot judge.
	Direction string   `json:"direction,omitempty"`
	Baseline  *float64 `json:"baseline,omitempty"`
	Value     *float64 `json:"value,omitempty"`
	// Delta is the change against the baseline: percentage points for a
	// "percent" metric, percent change for any other.
	Delta *float64 `json:"delta,omitempty"`
	// Noise is how far the value moves between repeats, in the metric's unit.
	Noise *float64 `json:"noise,omitempty"`
	Goal  *float64 `json:"goal,omitempty"`
	// Limit is a bound every ranked result must hold: at most for "min", at
	// least for "max".
	Limit    *float64 `json:"limit,omitempty"`
	Decimals *int     `json:"decimals,omitempty"`
	// Key metrics are the ones a list shows as columns.
	Key bool `json:"key,omitempty"`
}

// WorkstreamExperiment is one attempt of an autoresearch run (ADR 0043), read
// from the file Path in the Workstream's Shared Folder. Status is "queued",
// "running", "kept", "discarded" or "baseline" (the unchanged code every
// other Experiment is measured against), or a value a newer skill writes.
type WorkstreamExperiment struct {
	ID         string                       `json:"id"`
	Path       string                       `json:"path"`
	Title      string                       `json:"title"`
	Status     string                       `json:"status"`
	Hypothesis string                       `json:"hypothesis,omitempty"`
	Change     string                       `json:"change,omitempty"`
	Metrics    []WorkstreamExperimentMetric `json:"metrics"`
	CostUSD    *float64                     `json:"costUsd,omitempty"`
	// Rank is its place among the results that hold every limit.
	Rank         *int                 `json:"rank,omitempty"`
	Notes        string               `json:"notes,omitempty"`
	Links        []WorkstreamTaskLink `json:"links,omitempty"`
	CreatedAt    string               `json:"createdAt,omitempty"`
	ModifiedAtMs int64                `json:"modifiedAtMs,omitempty"`
}

// WorkstreamExperimentUnreadable is a file a task links as an Experiment that
// is not one, with why.
type WorkstreamExperimentUnreadable struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// WorkstreamExperiments are the Experiments a task links, in the order of its
// links.
type WorkstreamExperiments struct {
	Experiments []WorkstreamExperiment           `json:"experiments"`
	Unreadable  []WorkstreamExperimentUnreadable `json:"unreadable"`
}

// SharedFileEntry is one entry in a Workstream's Shared Folder.
type SharedFileEntry struct {
	Path         string `json:"path"`
	IsDir        bool   `json:"isDir"`
	Size         int64  `json:"size,omitempty"`
	ModifiedAtMs int64  `json:"modifiedAtMs,omitempty"`
}

// SharedFileContent is one Shared Folder file's contents and metadata.
type SharedFileContent struct {
	Path         string `json:"path"`
	Content      string `json:"content"`
	Encoding     string `json:"encoding"`
	Size         int64  `json:"size"`
	Fingerprint  string `json:"fingerprint"`
	ModifiedAtMs int64  `json:"modifiedAtMs"`
}

// WriteSharedFileRequest writes a Shared Folder file with optional optimistic
// concurrency checks.
type WriteSharedFileRequest struct {
	ID              string `json:"id"`
	Path            string `json:"path"`
	Content         string `json:"content"`
	Encoding        string `json:"encoding,omitempty"`
	BaseFingerprint string `json:"baseFingerprint,omitempty"`
	CreateOnly      bool   `json:"createOnly,omitempty"`
}

// SharedFileMeta is returned after writing a Shared Folder file.
type SharedFileMeta struct {
	Path         string `json:"path"`
	ByteLength   int64  `json:"byteLength"`
	Fingerprint  string `json:"fingerprint"`
	ModifiedAtMs int64  `json:"modifiedAtMs"`
}

// WorkstreamAgentController handles single-agent control requests.
type WorkstreamAgentController interface {
	InterruptAgent(ctx context.Context, workstreamID, agentID string) error
	RenameAgent(ctx context.Context, workstreamID, agentID, title string) error
	ArchiveAgent(ctx context.Context, workstreamID, agentID string, force bool) (WorkstreamAgentArchived, error)
}

// WorkstreamListenerCreator creates a read-only listener Agent directly from
// a Client. A Host without it answers 404.
type WorkstreamListenerCreator interface {
	CreateListener(ctx context.Context, in NewWorkstreamListener) (WorkstreamAgent, error)
}

// WorkstreamTaskStore lists structured tasks for a Workstream.
type WorkstreamTaskStore interface {
	ListTasks(ctx context.Context, workstreamID string, statuses []string) ([]WorkstreamTask, error)
}

// UpdateWorkstreamTaskRequest changes a task's title, notes, status or stage
// from a Client. Version must match the task's current version; a stale
// version answers 409 with Code "revision_conflict".
type UpdateWorkstreamTaskRequest struct {
	WorkstreamID string  `json:"workstreamId"`
	TaskID       string  `json:"taskId"`
	Version      int     `json:"version"`
	Title        *string `json:"title,omitempty"`
	Notes        *string `json:"notes,omitempty"`
	Status       *string `json:"status,omitempty"`
	Stage        *string `json:"stage,omitempty"`
}

// WorkstreamTaskEditor updates structured tasks for a Workstream on behalf of
// the user. A Host without it answers 404.
type WorkstreamTaskEditor interface {
	UpdateTask(ctx context.Context, req UpdateWorkstreamTaskRequest) (WorkstreamTask, error)
}

// WorkstreamExperimentStore reads the Experiments a task links.
type WorkstreamExperimentStore interface {
	ListExperiments(ctx context.Context, workstreamID, taskID string) (WorkstreamExperiments, error)
}

// WorkstreamLedgerDocument is a Shared Folder file pinned by a ledger.
type WorkstreamLedgerDocument struct {
	Path  string `json:"path"`
	Label string `json:"label,omitempty"`
}

// WorkstreamLedgerAgent is an agent assigned to an effort in a ledger.
type WorkstreamLedgerAgent struct {
	SessionID  string `json:"sessionId"`
	Assignment string `json:"assignment,omitempty"`
}

// WorkstreamLedgerEffort is one active area of work in a ledger.
type WorkstreamLedgerEffort struct {
	ID          string                  `json:"id"`
	Title       string                  `json:"title"`
	Description string                  `json:"description,omitempty"`
	Agents      []WorkstreamLedgerAgent `json:"agents"`
	TaskIDs     []string                `json:"taskIds,omitempty"`
}

// WorkstreamLedgerHistory is one recorded milestone or user decision in a ledger.
type WorkstreamLedgerHistory struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	RecordedAt  string   `json:"recordedAt,omitempty"`
	Kind        string   `json:"kind,omitempty"`
	TaskIDs     []string `json:"taskIds,omitempty"`
}

// WorkstreamLedger is one progress ledger read from ledgers/<id>.json or
// ledger/progress.json in the Workstream's Shared Folder.
type WorkstreamLedger struct {
	ID               string                     `json:"id"`
	Path             string                     `json:"path"`
	Title            string                     `json:"title,omitempty"`
	About            string                     `json:"about,omitempty"`
	Promised         bool                       `json:"promised,omitempty"`
	State            string                     `json:"state,omitempty"`
	ProgressEstimate *float64                   `json:"progressEstimate,omitempty"`
	TaskIDs          []string                   `json:"taskIds,omitempty"`
	Documents        []WorkstreamLedgerDocument `json:"documents"`
	SkippedDocuments int                        `json:"skippedDocuments,omitempty"`
	Status           string                     `json:"status,omitempty"`
	Summary          string                     `json:"summary,omitempty"`
	RemainingWork    string                     `json:"remainingWork,omitempty"`
	Efforts          []WorkstreamLedgerEffort   `json:"efforts"`
	History          []WorkstreamLedgerHistory  `json:"history"`
	ModifiedAtMs     int64                      `json:"modifiedAtMs,omitempty"`
}

// WorkstreamLedgerUnreadable is a ledger file that could not be parsed or read.
type WorkstreamLedgerUnreadable struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// WorkstreamLedgers are the ledgers of a Workstream.
type WorkstreamLedgers struct {
	Ledgers    []WorkstreamLedger           `json:"ledgers"`
	Unreadable []WorkstreamLedgerUnreadable `json:"unreadable"`
}

// WorkstreamLedgerStore reads a Workstream's progress ledgers.
type WorkstreamLedgerStore interface {
	ListLedgers(ctx context.Context, workstreamID string) (WorkstreamLedgers, error)
}

// WorkstreamSharedFolder serves safe Shared Folder file operations.
type WorkstreamSharedFolder interface {
	ListSharedFiles(ctx context.Context, workstreamID, prefix string) ([]SharedFileEntry, error)
	ReadSharedFile(ctx context.Context, workstreamID, relPath string) (SharedFileContent, error)
	WriteSharedFile(ctx context.Context, req WriteSharedFileRequest) (SharedFileMeta, error)
	DeleteSharedEntry(ctx context.Context, workstreamID, relPath string) error
}

// WorkstreamNotifier notifies subscribers when Workstreams change.
type WorkstreamNotifier interface {
	OnChange(fn func()) (unsubscribe func())
}

// Workstreams is the Host's side of the Workstream endpoints. A
// *RefusedRequest answers 400 with its reason; any other error 500.
type Workstreams interface {
	List(ctx context.Context) ([]Workstream, error)
	Create(ctx context.Context, w NewWorkstream) (WorkstreamCreated, error)
	SetAgentSettings(ctx context.Context, s WorkstreamSettings) error
	Archive(ctx context.Context, id string) (keptWorktrees []string, err error)
}

// workstreamTimeout bounds what a Workstream request does on the Host:
// starting Sessions, or archiving every agent. With a request's own time on
// top, a Client's wait stays inside the Relay's 120 s for a Host to answer.
// A var for the tests.
var workstreamTimeout = 100 * time.Second

// ErrWorkstreamArchiveUnfinished is an archive the Host's bound cut short,
// which WorkstreamArchivePath answers with 504: archiving the Workstream
// again goes on where it stopped.
var ErrWorkstreamArchiveUnfinished = errors.New("Archiving took too long, and some agents are not archived yet. Archive the workstream again to finish.")

// maxWorkstreamBody bounds a request's JSON.
const maxWorkstreamBody = 1 << 20

// maxSharedFileBody bounds a Shared Folder file write/read payload (15 MiB raw + base64/JSON overhead).
const maxSharedFileBody = 24 << 20

func (g *Gateway) answerWorkstreams(w http.ResponseWriter, r *http.Request, endpoint string, q url.Values) (int, any) {
	if g.classify(q.Get(TokenQuery)) == "" {
		return http.StatusUnauthorized, nil
	}
	ws := g.opts.Workstreams
	if ws == nil {
		return http.StatusNotFound, nil
	}
	switch endpoint {
	case WorkstreamsPath, WorkstreamTasksPath, WorkstreamExperimentsPath, WorkstreamLedgersPath, WorkstreamFilesPath:
		if r.Method != http.MethodGet {
			return http.StatusMethodNotAllowed, nil
		}
	case WorkstreamFilePath:
		if r.Method != http.MethodGet && r.Method != http.MethodPost && r.Method != http.MethodDelete {
			return http.StatusMethodNotAllowed, nil
		}
	default:
		if r.Method != http.MethodPost {
			return http.StatusMethodNotAllowed, nil
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), workstreamTimeout)
	defer cancel()
	var err error
	switch endpoint {
	case WorkstreamsPath:
		var list []Workstream
		if list, err = ws.List(ctx); err == nil {
			if list == nil {
				list = []Workstream{}
			}
			for i := range list {
				if list[i].Agents == nil {
					list[i].Agents = []WorkstreamAgent{}
				}
			}
			return http.StatusOK, list
		}
	case WorkstreamCreatePath:
		var in NewWorkstream
		if status, err := readJSON(w, r, &in, maxWorkstreamBody); err != nil {
			return status, errorBody{Error: err.Error()}
		}
		if msg := invalidModelSettings(in.Model, in.ReasoningEffort); msg != "" {
			return http.StatusBadRequest, errorBody{Error: msg}
		}
		if msg := invalidModelSettings(in.AgentModel, in.AgentReasoningEffort); msg != "" {
			return http.StatusBadRequest, errorBody{Error: msg}
		}
		var made WorkstreamCreated
		if made, err = ws.Create(ctx, in); err == nil {
			return http.StatusCreated, made
		}
	case WorkstreamSettingsPath:
		var in WorkstreamSettings
		if status, err := readJSON(w, r, &in, maxWorkstreamBody); err != nil {
			return status, errorBody{Error: err.Error()}
		}
		if in.ID == "" {
			return http.StatusBadRequest, errorBody{Error: "No workstream given"}
		}
		if msg := invalidModelSettings(in.AgentModel, in.AgentReasoningEffort); msg != "" {
			return http.StatusBadRequest, errorBody{Error: msg}
		}
		if err = ws.SetAgentSettings(ctx, in); err == nil {
			return http.StatusNoContent, nil
		}
	case WorkstreamEditPath:
		editor, ok := ws.(WorkstreamEditor)
		if !ok {
			return http.StatusNotFound, nil
		}
		var in WorkstreamEdit
		if status, err := readJSON(w, r, &in, maxWorkstreamBody); err != nil {
			return status, errorBody{Error: err.Error()}
		}
		if in.ID == "" {
			return http.StatusBadRequest, errorBody{Error: "No workstream given"}
		}
		if err = editor.Edit(ctx, in); err == nil {
			return http.StatusNoContent, nil
		}
	case WorkstreamArchivePath:
		id := q.Get(WorkstreamIDQuery)
		if id == "" {
			return http.StatusBadRequest, errorBody{Error: "No workstream given"}
		}
		var kept []string
		if kept, err = ws.Archive(ctx, id); err == nil {
			if kept == nil {
				kept = []string{}
			}
			return http.StatusOK, WorkstreamArchived{KeptWorktrees: kept}
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) && r.Context().Err() == nil {
			return http.StatusGatewayTimeout, errorBody{Error: ErrWorkstreamArchiveUnfinished.Error()}
		}
	case WorkstreamAgentInterruptPath, WorkstreamAgentRenamePath, WorkstreamAgentArchivePath:
		ctrl, ok := ws.(WorkstreamAgentController)
		if !ok {
			return http.StatusNotFound, nil
		}
		var in WorkstreamAgentAction
		if status, err := readJSON(w, r, &in, maxWorkstreamBody); err != nil {
			return status, errorBody{Error: err.Error()}
		}
		if in.WorkstreamID == "" || in.AgentID == "" {
			return http.StatusBadRequest, errorBody{Error: "Workstream and agent IDs are required"}
		}
		switch endpoint {
		case WorkstreamAgentInterruptPath:
			if err = ctrl.InterruptAgent(ctx, in.WorkstreamID, in.AgentID); err == nil {
				return http.StatusNoContent, nil
			}
		case WorkstreamAgentRenamePath:
			if err = ctrl.RenameAgent(ctx, in.WorkstreamID, in.AgentID, in.Title); err == nil {
				return http.StatusNoContent, nil
			}
		case WorkstreamAgentArchivePath:
			var res WorkstreamAgentArchived
			if res, err = ctrl.ArchiveAgent(ctx, in.WorkstreamID, in.AgentID, in.Force); err == nil {
				return http.StatusOK, res
			}
		}
	case WorkstreamListenerCreatePath:
		creator, ok := ws.(WorkstreamListenerCreator)
		if !ok {
			return http.StatusNotFound, nil
		}
		var in NewWorkstreamListener
		if status, err := readJSON(w, r, &in, maxWorkstreamBody); err != nil {
			return status, errorBody{Error: err.Error()}
		}
		if in.WorkstreamID == "" {
			return http.StatusBadRequest, errorBody{Error: "No workstream given"}
		}
		if msg := invalidModelSettings(in.Model, in.ReasoningEffort); msg != "" {
			return http.StatusBadRequest, errorBody{Error: msg}
		}
		var agent WorkstreamAgent
		if agent, err = creator.CreateListener(ctx, in); err == nil {
			return http.StatusCreated, agent
		}
	case WorkstreamTasksPath:
		store, ok := ws.(WorkstreamTaskStore)
		if !ok {
			return http.StatusNotFound, nil
		}
		id := q.Get(WorkstreamIDQuery)
		if id == "" {
			return http.StatusBadRequest, errorBody{Error: "No workstream given"}
		}
		var statuses []string
		for _, s := range q[WorkstreamStatusQuery] {
			for part := range strings.SplitSeq(s, ",") {
				if part = strings.TrimSpace(part); part != "" {
					statuses = append(statuses, part)
				}
			}
		}
		var tasks []WorkstreamTask
		if tasks, err = store.ListTasks(ctx, id, statuses); err == nil {
			if tasks == nil {
				tasks = []WorkstreamTask{}
			}
			return http.StatusOK, tasks
		}
	case WorkstreamTaskPath:
		editor, ok := ws.(WorkstreamTaskEditor)
		if !ok {
			return http.StatusNotFound, nil
		}
		var in UpdateWorkstreamTaskRequest
		if status, err := readJSON(w, r, &in, maxWorkstreamBody); err != nil {
			return status, errorBody{Error: err.Error()}
		}
		if in.WorkstreamID == "" || in.TaskID == "" || in.Version <= 0 {
			return http.StatusBadRequest, errorBody{Error: "Workstream ID, task ID and version are required"}
		}
		var updated WorkstreamTask
		if updated, err = editor.UpdateTask(ctx, in); err == nil {
			return http.StatusOK, updated
		}
	case WorkstreamExperimentsPath:
		store, ok := ws.(WorkstreamExperimentStore)
		if !ok {
			return http.StatusNotFound, nil
		}
		id, task := q.Get(WorkstreamIDQuery), q.Get(WorkstreamTaskQuery)
		if id == "" || task == "" {
			return http.StatusBadRequest, errorBody{Error: "Workstream ID and task are required"}
		}
		var found WorkstreamExperiments
		if found, err = store.ListExperiments(ctx, id, task); err == nil {
			if found.Experiments == nil {
				found.Experiments = []WorkstreamExperiment{}
			}
			if found.Unreadable == nil {
				found.Unreadable = []WorkstreamExperimentUnreadable{}
			}
			for i := range found.Experiments {
				if found.Experiments[i].Metrics == nil {
					found.Experiments[i].Metrics = []WorkstreamExperimentMetric{}
				}
			}
			return http.StatusOK, found
		}
	case WorkstreamLedgersPath:
		store, ok := ws.(WorkstreamLedgerStore)
		if !ok {
			return http.StatusNotFound, nil
		}
		id := q.Get(WorkstreamIDQuery)
		if id == "" {
			return http.StatusBadRequest, errorBody{Error: "No workstream given"}
		}
		var found WorkstreamLedgers
		if found, err = store.ListLedgers(ctx, id); err == nil {
			if found.Ledgers == nil {
				found.Ledgers = []WorkstreamLedger{}
			}
			if found.Unreadable == nil {
				found.Unreadable = []WorkstreamLedgerUnreadable{}
			}
			for i := range found.Ledgers {
				if found.Ledgers[i].Documents == nil {
					found.Ledgers[i].Documents = []WorkstreamLedgerDocument{}
				}
				if found.Ledgers[i].Efforts == nil {
					found.Ledgers[i].Efforts = []WorkstreamLedgerEffort{}
				}
				if found.Ledgers[i].History == nil {
					found.Ledgers[i].History = []WorkstreamLedgerHistory{}
				}
			}
			return http.StatusOK, found
		}
	case WorkstreamFilesPath:
		sf, ok := ws.(WorkstreamSharedFolder)
		if !ok {
			return http.StatusNotFound, nil
		}
		id := q.Get(WorkstreamIDQuery)
		if id == "" {
			return http.StatusBadRequest, errorBody{Error: "No workstream given"}
		}
		var entries []SharedFileEntry
		if entries, err = sf.ListSharedFiles(ctx, id, q.Get(WorkstreamPrefixQuery)); err == nil {
			if entries == nil {
				entries = []SharedFileEntry{}
			}
			return http.StatusOK, entries
		}
	case WorkstreamFilePath:
		sf, ok := ws.(WorkstreamSharedFolder)
		if !ok {
			return http.StatusNotFound, nil
		}
		switch r.Method {
		case http.MethodGet:
			id, p := q.Get(WorkstreamIDQuery), q.Get(WorkstreamPathQuery)
			if id == "" || p == "" {
				return http.StatusBadRequest, errorBody{Error: "Workstream ID and path are required"}
			}
			var content SharedFileContent
			if content, err = sf.ReadSharedFile(ctx, id, p); err == nil {
				return http.StatusOK, content
			}
		case http.MethodPost:
			var in WriteSharedFileRequest
			if status, err := readJSON(w, r, &in, maxSharedFileBody); err != nil {
				return status, errorBody{Error: err.Error()}
			}
			if in.ID == "" || in.Path == "" {
				return http.StatusBadRequest, errorBody{Error: "Workstream ID and path are required"}
			}
			var meta SharedFileMeta
			if meta, err = sf.WriteSharedFile(ctx, in); err == nil {
				return http.StatusOK, meta
			}
		case http.MethodDelete:
			id, p := q.Get(WorkstreamIDQuery), q.Get(WorkstreamPathQuery)
			if id == "" || p == "" {
				return http.StatusBadRequest, errorBody{Error: "Workstream ID and path are required"}
			}
			if err = sf.DeleteSharedEntry(ctx, id, p); err == nil {
				return http.StatusNoContent, nil
			}
		}
	}
	var refused *RefusedRequest
	var conflict *ConflictError
	switch {
	case errors.As(err, &conflict):
		return http.StatusConflict, errorBody{Error: err.Error()}
	case errors.As(err, &refused):
		return http.StatusBadRequest, errorBody{Error: err.Error()}
	case errors.Is(err, ErrWorkstreamsElsewhere):
		return http.StatusServiceUnavailable, errorBody{Error: err.Error()}
	}
	return http.StatusInternalServerError, errorBody{Error: err.Error()}
}

func (g *Gateway) upgradeWorkstreamEvents(w http.ResponseWriter, r *http.Request) {
	if g.classify(r.URL.Query().Get(TokenQuery)) == "" {
		rejectUpgrade(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	notifier, ok := g.opts.Workstreams.(WorkstreamNotifier)
	if !ok {
		rejectUpgrade(w, http.StatusNotFound, "Not Found")
		return
	}
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer c.CloseNow()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	notifyCh := make(chan struct{}, 1)
	unsub := notifier.OnChange(func() {
		select {
		case notifyCh <- struct{}{}:
		default:
		}
	})
	defer unsub()

	go func() {
		defer cancel()
		for {
			if _, _, err := c.Read(ctx); err != nil {
				return
			}
		}
	}()

	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-notifyCh:
			if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"changed"}`)); err != nil {
				return
			}
		case <-ping.C:
			if err := c.Ping(ctx); err != nil {
				return
			}
		}
	}
}

// Workstreams are the Gateway's computer's Workstreams. ErrNotFound is an
// older Host, without them.
func (c *Client) Workstreams(ctx context.Context) ([]Workstream, error) {
	var list []Workstream
	err := c.workstreamCall(ctx, requestTimeout, 1<<20, http.MethodGet, WorkstreamsPath, nil, nil, &list)
	return list, err
}

// CreateWorkstream starts a Workstream on the Gateway's computer: its
// orchestrator gets the goal as its first message.
func (c *Client) CreateWorkstream(ctx context.Context, w NewWorkstream) (WorkstreamCreated, error) {
	var made WorkstreamCreated
	err := c.long(ctx, http.MethodPost, WorkstreamCreatePath, nil, w, &made)
	return made, err
}

// CreateWorkstreamListener creates a read-only listener Agent in a Workstream,
// optionally with its own model and reasoning effort.
func (c *Client) CreateWorkstreamListener(ctx context.Context, in NewWorkstreamListener) (WorkstreamAgent, error) {
	var out WorkstreamAgent
	err := c.long(ctx, http.MethodPost, WorkstreamListenerCreatePath, nil, in, &out)
	return out, err
}

// SetWorkstreamAgentSettings changes a Workstream's agent model and
// reasoning effort; agents switch before their next turn.
func (c *Client) SetWorkstreamAgentSettings(ctx context.Context, s WorkstreamSettings) error {
	return c.long(ctx, http.MethodPost, WorkstreamSettingsPath, nil, s, nil)
}

// EditWorkstream renames a Workstream or changes its symbol. ErrNotFound is
// an older Host.
func (c *Client) EditWorkstream(ctx context.Context, e WorkstreamEdit) error {
	return c.long(ctx, http.MethodPost, WorkstreamEditPath, nil, e, nil)
}

// ArchiveWorkstream archives a Workstream's agents and orchestrator; it
// returns the worktrees kept because they hold changes.
// ErrWorkstreamArchiveUnfinished is an archive that took too long.
func (c *Client) ArchiveWorkstream(ctx context.Context, id string) ([]string, error) {
	var done WorkstreamArchived
	err := c.long(ctx, http.MethodPost, WorkstreamArchivePath, url.Values{WorkstreamIDQuery: {id}}, nil, &done)
	if status := (*StatusError)(nil); errors.As(err, &status) && status.Status == http.StatusGatewayTimeout {
		return nil, ErrWorkstreamArchiveUnfinished
	}
	return done.KeptWorktrees, err
}

// InterruptWorkstreamAgent ends one agent's turn.
func (c *Client) InterruptWorkstreamAgent(ctx context.Context, workstreamID, agentID string) error {
	return c.long(ctx, http.MethodPost, WorkstreamAgentInterruptPath, nil, WorkstreamAgentAction{WorkstreamID: workstreamID, AgentID: agentID}, nil)
}

// RenameWorkstreamAgent renames one agent.
func (c *Client) RenameWorkstreamAgent(ctx context.Context, workstreamID, agentID, title string) error {
	return c.long(ctx, http.MethodPost, WorkstreamAgentRenamePath, nil, WorkstreamAgentAction{WorkstreamID: workstreamID, AgentID: agentID, Title: title}, nil)
}

// ArchiveWorkstreamAgent archives one agent (HTTP 409 when busy and !force).
func (c *Client) ArchiveWorkstreamAgent(ctx context.Context, workstreamID, agentID string, force bool) (WorkstreamAgentArchived, error) {
	var out WorkstreamAgentArchived
	err := c.long(ctx, http.MethodPost, WorkstreamAgentArchivePath, nil, WorkstreamAgentAction{WorkstreamID: workstreamID, AgentID: agentID, Force: force}, &out)
	return out, err
}

// WorkstreamTasks lists structured tasks for workstreamID.
func (c *Client) WorkstreamTasks(ctx context.Context, workstreamID string, statuses ...string) ([]WorkstreamTask, error) {
	q := url.Values{WorkstreamIDQuery: {workstreamID}}
	if len(statuses) > 0 {
		q.Set(WorkstreamStatusQuery, strings.Join(statuses, ","))
	}
	var tasks []WorkstreamTask
	err := c.workstreamCall(ctx, requestTimeout, 4<<20, http.MethodGet, WorkstreamTasksPath, q, nil, &tasks)
	return tasks, err
}

// UpdateWorkstreamTask changes one task's title, notes, status or stage.
// ErrNotFound is an older Host without task editing; *ConflictError is a stale version.
func (c *Client) UpdateWorkstreamTask(ctx context.Context, req UpdateWorkstreamTaskRequest) (WorkstreamTask, error) {
	var out WorkstreamTask
	err := c.workstreamCall(ctx, requestTimeout, maxWorkstreamBody, http.MethodPost, WorkstreamTaskPath, nil, req, &out)
	return out, err
}

// WorkstreamExperiments are the Experiments the task taskID of workstreamID
// links. ErrNotFound is an older Host, without them.
func (c *Client) WorkstreamExperiments(ctx context.Context, workstreamID, taskID string) (WorkstreamExperiments, error) {
	var out WorkstreamExperiments
	err := c.workstreamCall(ctx, requestTimeout, 16<<20, http.MethodGet, WorkstreamExperimentsPath, url.Values{WorkstreamIDQuery: {workstreamID}, WorkstreamTaskQuery: {taskID}}, nil, &out)
	return out, err
}

// WorkstreamLedgers reads the progress ledgers of workstreamID. ErrNotFound is
// an older Host without ledgers.
func (c *Client) WorkstreamLedgers(ctx context.Context, workstreamID string) (WorkstreamLedgers, error) {
	var out WorkstreamLedgers
	err := c.workstreamCall(ctx, requestTimeout, 16<<20, http.MethodGet, WorkstreamLedgersPath, url.Values{WorkstreamIDQuery: {workstreamID}}, nil, &out)
	return out, err
}

// WorkstreamFiles lists entries in workstreamID's Shared Folder.
func (c *Client) WorkstreamFiles(ctx context.Context, workstreamID, prefix string) ([]SharedFileEntry, error) {
	q := url.Values{WorkstreamIDQuery: {workstreamID}}
	if prefix != "" {
		q.Set(WorkstreamPrefixQuery, prefix)
	}
	var files []SharedFileEntry
	err := c.workstreamCall(ctx, requestTimeout, 4<<20, http.MethodGet, WorkstreamFilesPath, q, nil, &files)
	return files, err
}

// ReadWorkstreamFile reads one file in workstreamID's Shared Folder.
func (c *Client) ReadWorkstreamFile(ctx context.Context, workstreamID, relPath string) (SharedFileContent, error) {
	var out SharedFileContent
	err := c.workstreamCall(ctx, workstreamTimeout+requestTimeout, maxSharedFileBody, http.MethodGet, WorkstreamFilePath, url.Values{WorkstreamIDQuery: {workstreamID}, WorkstreamPathQuery: {relPath}}, nil, &out)
	return out, err
}

// WriteWorkstreamFile writes one file in workstreamID's Shared Folder.
func (c *Client) WriteWorkstreamFile(ctx context.Context, req WriteSharedFileRequest) (SharedFileMeta, error) {
	var out SharedFileMeta
	err := c.workstreamCall(ctx, workstreamTimeout+requestTimeout, 1<<20, http.MethodPost, WorkstreamFilePath, nil, req, &out)
	return out, err
}

// DeleteWorkstreamFile deletes an entry in workstreamID's Shared Folder.
func (c *Client) DeleteWorkstreamFile(ctx context.Context, workstreamID, relPath string) error {
	return c.workstreamCall(ctx, requestTimeout, 1<<20, http.MethodDelete, WorkstreamFilePath, url.Values{WorkstreamIDQuery: {workstreamID}, WorkstreamPathQuery: {relPath}}, nil, nil)
}

// WatchWorkstreams connects to the Gateway's /workstreams/events WebSocket and
// calls onChanged whenever the Host signals a workstream update until ctx ends.
// Returns ErrNotFound if the Host does not serve WorkstreamEventsPath.
func (c *Client) WatchWorkstreams(ctx context.Context, onChanged func()) error {
	u, token, err := splitSocketURL(c.socket())
	if err != nil {
		return err
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	default:
		u.Scheme = "ws"
	}
	u.Path += WorkstreamEventsPath
	u.RawQuery = url.Values{TokenQuery: {token}}.Encode()
	conn, resp, err := websocket.Dial(ctx, u.String(), nil)
	if err != nil {
		if resp != nil {
			if resp.StatusCode == http.StatusNotFound {
				return ErrNotFound
			}
			return &StatusError{Status: resp.StatusCode}
		}
		return err
	}
	defer conn.CloseNow()
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		if typ != websocket.MessageText {
			continue
		}
		var msg struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(data, &msg) == nil && msg.Type == "changed" && onChanged != nil {
			onChanged()
		}
	}
}

// long is call for a request the Host may take longer than requestTimeout
// to carry out, with a JSON body in when it is not nil.
func (c *Client) long(ctx context.Context, method, path string, query url.Values, in, out any) error {
	return c.workstreamCall(ctx, workstreamTimeout+requestTimeout, 1<<20, method, path, query, in, out)
}

func (c *Client) workstreamCall(ctx context.Context, timeout time.Duration, limit int64, method, path string, query url.Values, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err := c.sendBody(ctx, c.poll, limit, method, path, query, in, out)
	var status *StatusError
	if errors.As(err, &status) && status.Status == http.StatusServiceUnavailable {
		return ErrWorkstreamsElsewhere
	}
	return err
}

package workstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/internal/hosttools"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/mcpserver"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
)

// ServerName is the tool server of Workstream Sessions, carried through the
// Host tool bridge.
const ServerName = "droi-workstream"

// The tools: the orchestrator's, the ones every participant has (reading
// tasks and writing in the Shared Folder), and an agent's report.
const (
	ToolSpawnAgent      = "spawn_agent"
	ToolSendMessage     = "send_message"
	ToolListAgents      = "list_agents"
	ToolInterruptAgent  = "interrupt_agent"
	ToolRenameAgent     = "rename_agent"
	ToolArchiveAgent    = "archive_agent"
	ToolReport          = "report"
	ToolCreateTask      = "create_task"
	ToolReadTask        = "read_task"
	ToolListTasks       = "list_tasks"
	ToolUpdateTask      = "update_task"
	ToolDeleteTask      = "delete_task"
	ToolWriteSharedFile = "write_shared_file"
)

const maxAgentTitle = 120

// OrchestratorDisabledBuiltinTools are disabled on Workstream orchestrator
// sessions so coordination happens only via workstream tools and safe shared
// files instead of direct code edits, shell commands, or subagent spawning.
// TaskOutput and TaskStop are not listed: droid 1.40 maps both to WaitFor,
// which the orchestrator needs to wait on a background Script; disabling Task
// already prevents the orchestrator from creating subagents.
var OrchestratorDisabledBuiltinTools = []string{
	"Task", "ExitSpecMode",
	"Edit", "MultiEdit", "Create", "ApplyPatch", "Execute",
}

var orchestratorOnlyTools = []string{
	ToolSpawnAgent, ToolSendMessage, ToolListAgents, ToolInterruptAgent, ToolRenameAgent, ToolArchiveAgent,
	ToolCreateTask, ToolUpdateTask, ToolDeleteTask,
}

var orchestratorTools = []string{
	ToolSpawnAgent, ToolSendMessage, ToolListAgents, ToolInterruptAgent, ToolRenameAgent, ToolArchiveAgent,
	ToolCreateTask, ToolReadTask, ToolListTasks, ToolUpdateTask, ToolDeleteTask, ToolWriteSharedFile,
}

func hostToolsSelector(tools ...string) []string { return hosttools.Selector(ServerName, tools...) }

var agentID = map[string]any{"type": "string", "description": "The agent's session id, from spawn_agent or list_agents."}

var taskLinkSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"type":  map[string]any{"type": "string", "enum": []string{"session_id", "pr_url", "document", "url", experimentLinkType}},
		"value": map[string]any{"type": "string", "description": "An agent's session id, a pull request's URL, a file's path in the shared folder, any other page's URL, or, for an experiment, the path of the experiment's file in the shared folder (experiments/<task id>/<id>.json)."},
		"label": map[string]any{"type": "string"},
	},
	"required":             []string{"type", "value"},
	"additionalProperties": false,
}

var taskStatusesSchema = []string{TaskTodo, TaskInProgress, TaskInReview, TaskDone, TaskCanceled}

func object(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

// toolList is the tools/list answer's "tools".
var toolList = []map[string]any{
	{
		"name":        ToolSpawnAgent,
		"description": "Start an agent: a session of its own, in its own git worktree when the workspace is a git repository. With unattended: true it is a read-only listener working directly in the workspace, with no worktree, branch, edits, shell commands, shared-folder writes, questions or automation tools; it reports filtered new items only. It gets the prompt as its first message. Its report arrives later as a message in this session.",
		"inputSchema": object(map[string]any{
			"title":      map[string]any{"type": "string", "description": "A short title naming the agent's area of work."},
			"prompt":     map[string]any{"type": "string", "description": "The area, the first task, the constraints and what done means. For a listener: the source, how events arrive, the filter criteria and the report format."},
			"task_id":    map[string]any{"type": "string", "description": "Optional TASK-<n> id to prepend to the prompt and link to this agent."},
			"unattended": map[string]any{"type": "boolean", "description": "Start a read-only listener Agent: no worktree or branch, read-only tools, no questions, and no no-report notice. Defaults to false."},
		}, "title", "prompt"),
	},
	{
		"name":        ToolSendMessage,
		"description": "Send an agent more work or an answer. Restores an archived agent automatically if its worktree remains. Its report arrives later as a message in this session.",
		"inputSchema": object(map[string]any{
			"agent_id": agentID,
			"message":  map[string]any{"type": "string", "description": "The work or the answer."},
			"task_id":  map[string]any{"type": "string", "description": "Optional TASK-<n> id to prepend to the message and link to this agent."},
		}, "agent_id", "message"),
	},
	{
		"name":        ToolListAgents,
		"description": "List this workstream's agents: state, last activity, worktree, branch, unattended, transcript_path and last report.",
		"inputSchema": object(map[string]any{
			"include_archived": map[string]any{"type": "boolean", "description": "Also list archived agents."},
		}),
	},
	{
		"name":        ToolInterruptAgent,
		"description": "End the agent's turn; it keeps its session and can get more work.",
		"inputSchema": object(map[string]any{"agent_id": agentID}, "agent_id"),
	},
	{
		"name":        ToolRenameAgent,
		"description": "Change an agent's title when its area of responsibility changes, never to show progress or status. Refused if the user already renamed the agent.",
		"inputSchema": object(map[string]any{
			"agent_id": agentID,
			"title":    map[string]any{"type": "string", "description": "The agent's new short title naming its area of responsibility."},
		}, "agent_id", "title"),
	},
	{
		"name":        ToolArchiveAgent,
		"description": "Archive an agent whose work is merged or no longer needed. Refuses if the agent is working or waiting on the user unless force is true. Droi removes its worktree when it holds nothing unmerged.",
		"inputSchema": object(map[string]any{
			"agent_id": agentID,
			"force":    map[string]any{"type": "boolean", "description": "Interrupt active work and remove the worktree even if commits appear unmerged."},
		}, "agent_id"),
	},
	{
		"name":        ToolReport,
		"description": "Report to the orchestrator that leads you: when a task is done, when you open a pull request, when you are blocked, or when you find something that changes the plan.",
		"inputSchema": object(map[string]any{
			"kind":    map[string]any{"type": "string", "enum": []string{"done", "blocked", "update"}, "description": "done, blocked or update."},
			"message": map[string]any{"type": "string", "description": "What you did or found, where (files, commits, branch, pull request URL), how you checked it, what the user decided in your session, and what is left or what you need."},
		}, "kind", "message"),
	},
	{
		"name":        ToolCreateTask,
		"description": "Create a structured task under tasks/<id>/task.json in the workstream shared folder. Links may point to an agent session, a pull request, a shared file, a page or an experiment.",
		"inputSchema": object(map[string]any{
			"title":  map[string]any{"type": "string", "description": "Task title (1..300 characters)."},
			"notes":  map[string]any{"type": "string", "description": "Optional detailed task notes."},
			"status": map[string]any{"type": "string", "enum": taskStatusesSchema, "description": "Initial status (default todo)."},
			"stage":  map[string]any{"type": "string", "description": "Optional stage label."},
			"fields": map[string]any{"type": "object", "description": "Optional key-value metadata (at most 24 keys)."},
			"links":  map[string]any{"type": "array", "items": taskLinkSchema, "description": "Optional attached links."},
		}, "title"),
	},
	{
		"name":        ToolReadTask,
		"description": "Read one structured task by id (e.g. TASK-1).",
		"inputSchema": object(map[string]any{
			"task_id": map[string]any{"type": "string", "description": "Task id such as TASK-1."},
		}, "task_id"),
	},
	{
		"name":        ToolListTasks,
		"description": "List structured tasks in this workstream, optionally filtered by status.",
		"inputSchema": object(map[string]any{
			"statuses": map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": taskStatusesSchema}},
		}),
	},
	{
		"name":        ToolUpdateTask,
		"description": "Update a structured task: set its title, notes, status, stage or fields, and add or remove links. Use in_review while the task waits on the user (a question, a spec or plan to approve, a pull request to review or merge); set in_progress when work resumes, done when it is delivered, and canceled when it is dropped. notes replaces the whole text, so read the task first and keep what still applies. remove_links matches a link by type and value; to change a label, remove the old link and add the new one in the same call.",
		"inputSchema": object(map[string]any{
			"task_id":          map[string]any{"type": "string", "description": "Task id such as TASK-1."},
			"title":            map[string]any{"type": "string"},
			"notes":            map[string]any{"type": "string"},
			"status":           map[string]any{"type": "string", "enum": taskStatusesSchema},
			"stage":            map[string]any{"type": []string{"string", "null"}},
			"fields":           map[string]any{"type": "object", "description": "Keys to set, or null to remove."},
			"add_links":        map[string]any{"type": "array", "items": taskLinkSchema},
			"remove_links":     map[string]any{"type": "array", "items": taskLinkSchema},
			"expected_version": map[string]any{"type": "integer", "description": "Optional optimistic concurrency version check."},
		}, "task_id"),
	},
	{
		"name":        ToolDeleteTask,
		"description": "Delete a task folder by id. Use it only for a task created by mistake or a duplicate; mark finished or dropped work with update_task instead.",
		"inputSchema": object(map[string]any{
			"task_id": map[string]any{"type": "string", "description": "Task id such as TASK-1."},
		}, "task_id"),
	},
	{
		"name":        ToolWriteSharedFile,
		"description": "Safely write a UTF-8 file (such as plan.md) inside this workstream's shared folder.",
		"inputSchema": object(map[string]any{
			"path":             map[string]any{"type": "string", "description": "Relative path inside the shared folder, e.g. plan.md or notes/api.md."},
			"content":          map[string]any{"type": "string", "description": "UTF-8 file content."},
			"base_fingerprint": map[string]any{"type": "string", "description": "Optional SHA-256 fingerprint for optimistic concurrency."},
			"create_only":      map[string]any{"type": "boolean", "description": "Fail if the file already exists."},
		}, "path", "content"),
	},
}

// Server is the droi-workstream tool server for the Host tool bridge. Its
// tools run without asking: they only reach the Workstream's own Sessions.
func (c *Coordinator) Server() hosttools.Server {
	tools, _ := json.Marshal(toolList)
	return hosttools.Server{
		Tools:    func() json.RawMessage { return tools },
		Call:     c.Call,
		Autonomy: string(protocol.AutonomyLevelLow),
	}
}

// Call runs one tool for the Session sessionID, refusing a Session the
// tool is not for.
func (c *Coordinator) Call(ctx context.Context, tool string, args map[string]any, sessionID string) (mcpserver.Result, error) {
	switch tool {
	case ToolReport:
		w, a := c.agentOf(sessionID)
		if a == nil && c.adopt(ctx, sessionID, sessions.WorkstreamAgent) {
			w, a = c.agentOf(sessionID)
		}
		if a == nil {
			return mcpserver.Result{}, fmt.Errorf("Only an agent of a Droi workstream can call %s.", tool)
		}
		kind, text := str(args, "kind"), str(args, "message")
		if kind != "done" && kind != "blocked" && kind != "update" {
			return mcpserver.Result{}, errors.New("kind must be done, blocked or update.")
		}
		if text == "" {
			return mcpserver.Result{}, errors.New("message is empty.")
		}
		if err := c.inOrder(ctx, a, func(ctx context.Context) error { return c.report(ctx, w, a, kind, text) }); err != nil {
			return mcpserver.Result{}, fmt.Errorf("The report did not reach the orchestrator: %v", err)
		}
		return mcpserver.Text("The orchestrator has your report.", false), nil
	case ToolReadTask, ToolListTasks:
		w := c.participantWorkstream(ctx, sessionID)
		if w == nil {
			if title := c.archivedTitle(sessionID); title != "" {
				return mcpserver.Result{}, fmt.Errorf("The workstream %q is archived.", title)
			}
			return mcpserver.Result{}, fmt.Errorf("Only a participant of a Droi workstream can call %s.", tool)
		}
		if tool == ToolReadTask {
			task, err := c.readTask(w.ID, str(args, "task_id"))
			if err != nil {
				return mcpserver.Result{}, err
			}
			return jsonResult(map[string]any{"task": task})
		}
		statuses := stringSlice(args["statuses"])
		for _, s := range statuses {
			if !validTaskStatus(s) {
				return mcpserver.Result{}, fmt.Errorf("invalid task status %q", s)
			}
		}
		tasks, unreadable, err := c.listTasks(w.ID, statuses)
		if err != nil {
			return mcpserver.Result{}, err
		}
		payload := map[string]any{"tasks": tasks}
		if len(unreadable) > 0 {
			payload["unreadable"] = unreadable
		}
		return jsonResult(payload)
	case ToolWriteSharedFile:
		w := c.participantWorkstream(ctx, sessionID)
		if w == nil {
			if title := c.archivedTitle(sessionID); title != "" {
				return mcpserver.Result{}, fmt.Errorf("The workstream %q is archived.", title)
			}
			return mcpserver.Result{}, fmt.Errorf("Only a participant of a Droi workstream can call %s.", tool)
		}
		createOnly, _ := args["create_only"].(bool)
		meta, err := c.WriteSharedFile(ctx, gateway.WriteSharedFileRequest{
			ID:              w.ID,
			Path:            str(args, "path"),
			Content:         strRaw(args, "content"),
			Encoding:        "utf8",
			BaseFingerprint: str(args, "base_fingerprint"),
			CreateOnly:      createOnly,
		})
		if err != nil {
			return mcpserver.Result{}, err
		}
		return jsonResult(meta)
	}

	known := false
	for _, t := range orchestratorTools {
		known = known || t == tool
	}
	if !known {
		return mcpserver.Result{}, fmt.Errorf("No tool named %s.", tool)
	}
	w := c.orchestratorOf(sessionID)
	if w == nil && c.adopt(ctx, sessionID, sessions.WorkstreamOrchestrator) {
		w = c.orchestratorOf(sessionID)
	}
	if w == nil {
		if title := c.archivedTitle(sessionID); title != "" {
			return mcpserver.Result{}, fmt.Errorf("The workstream %q is archived.", title)
		}
		return mcpserver.Result{}, fmt.Errorf("Only the orchestrator of a Droi workstream can call %s.", tool)
	}

	switch tool {
	case ToolSpawnAgent:
		title, prompt, taskID := cleanTitle(str(args, "title")), str(args, "prompt"), str(args, "task_id")
		if title == "" || prompt == "" {
			return mcpserver.Result{}, errors.New("spawn_agent needs a title and a prompt.")
		}
		if utf8.RuneCountInString(title) > maxAgentTitle {
			return mcpserver.Result{}, fmt.Errorf("spawn_agent title is longer than %d characters.", maxAgentTitle)
		}
		if taskID != "" {
			block, err := c.prepareTaskHandOff(w.ID, taskID)
			if err != nil {
				return mcpserver.Result{}, err
			}
			prompt = block + "\n\n" + prompt
		}
		unattended, _ := args["unattended"].(bool)
		a, err := c.spawn(ctx, w, title, prompt, unattended)
		if err != nil && a != nil {
			return mcpserver.Result{}, fmt.Errorf("Started agent %q (%s), but it did not get its task: %v. Send it with send_message.", a.Title, c.sessionOf(a), err)
		}
		if err != nil {
			return mcpserver.Result{}, fmt.Errorf("The agent was not started: %v", err)
		}
		if taskID != "" {
			c.recordTaskHandOff(w.ID, taskID, c.sessionOf(a))
		}
		where := "It works in the workspace " + w.Workspace + "."
		if a.WorktreePath != "" {
			where = "It works in the worktree " + a.WorktreePath + " on the branch " + a.Branch + "."
		}
		return mcpserver.Text(fmt.Sprintf("Started agent %q (%s). %s Its report arrives as a message in this session; end your turn now.", a.Title, c.sessionOf(a), where), false), nil
	case ToolListAgents:
		all, _ := args["include_archived"].(bool)
		return c.listAgents(ctx, w, all)
	case ToolCreateTask:
		fields, _ := args["fields"].(map[string]any)
		links, err := parseTaskLinksArg(args["links"])
		if err != nil {
			return mcpserver.Result{}, err
		}
		task, err := c.createTask(w.ID, taskCreateInput{
			Title:  str(args, "title"),
			Notes:  strRaw(args, "notes"),
			Status: str(args, "status"),
			Stage:  str(args, "stage"),
			Fields: fields,
			Links:  links,
		})
		if err != nil {
			return mcpserver.Result{}, err
		}
		return jsonResult(map[string]any{"task": task})
	case ToolUpdateTask:
		in := taskUpdateInput{TaskID: str(args, "task_id")}
		if v, ok := args["title"]; ok {
			s, _ := v.(string)
			in.Title = &s
		}
		if v, ok := args["notes"]; ok {
			s, _ := v.(string)
			in.Notes = &s
		}
		if v, ok := args["status"]; ok {
			s, _ := v.(string)
			in.Status = &s
		}
		if v, ok := args["stage"]; ok {
			if v == nil {
				in.ClearStage = true
			} else if s, ok := v.(string); ok {
				in.Stage = &s
			}
		}
		if v, ok := args["fields"].(map[string]any); ok {
			in.Fields = v
		}
		if v, ok := args["add_links"]; ok {
			links, err := parseTaskLinksArg(v)
			if err != nil {
				return mcpserver.Result{}, err
			}
			in.AddLinks = links
		}
		if v, ok := args["remove_links"]; ok {
			links, err := parseTaskLinksArg(v)
			if err != nil {
				return mcpserver.Result{}, err
			}
			in.RemoveLinks = links
		}
		if v, ok := args["expected_version"]; ok {
			if f, ok := v.(float64); ok {
				iv := int(f)
				in.ExpectedVersion = &iv
			}
		}
		task, err := c.updateTask(w.ID, in)
		if err != nil {
			return mcpserver.Result{}, err
		}
		return jsonResult(map[string]any{"task": task})
	case ToolDeleteTask:
		taskID := str(args, "task_id")
		if err := c.deleteTask(w.ID, taskID); err != nil {
			return mcpserver.Result{}, err
		}
		return jsonResult(map[string]any{"task_id": taskID, "deleted": true})
	}

	if tool == ToolSendMessage {
		a, err := c.agentOfWorkstreamAllowArchived(w, str(args, "agent_id"))
		if err != nil {
			return mcpserver.Result{}, err
		}
		text, taskID := str(args, "message"), str(args, "task_id")
		if text == "" {
			return mcpserver.Result{}, errors.New("message is empty.")
		}
		if taskID != "" {
			c.mu.Lock()
			sessions := append([]string{a.SessionID}, a.PreviousSessionIDs...)
			c.mu.Unlock()
			block, err := c.prepareTaskHandOff(w.ID, taskID, sessions...)
			if err != nil {
				return mcpserver.Result{}, err
			}
			text = block + "\n\n" + text
		}
		if err := c.inOrder(ctx, a, func(ctx context.Context) error { return c.message(ctx, w, a, text) }); err != nil {
			return mcpserver.Result{}, fmt.Errorf("The message did not reach the agent: %v", err)
		}
		if taskID != "" {
			c.recordTaskHandOff(w.ID, taskID, c.sessionOf(a))
		}
		return mcpserver.Text(fmt.Sprintf("Sent to agent %q (%s). Its report arrives as a message in this session; end your turn now.", a.Title, c.sessionOf(a)), false), nil
	}

	a, err := c.agentOfWorkstream(w, str(args, "agent_id"))
	if err != nil {
		return mcpserver.Result{}, err
	}
	switch tool {
	case ToolInterruptAgent:
		if err := c.inOrder(ctx, a, func(ctx context.Context) error { return c.interrupt(ctx, w, a) }); err != nil {
			return mcpserver.Result{}, fmt.Errorf("The agent was not interrupted: %v", err)
		}
		return mcpserver.Text(fmt.Sprintf("Interrupted agent %q (%s).", a.Title, c.sessionOf(a)), false), nil
	case ToolRenameAgent:
		title := cleanTitle(str(args, "title"))
		if title == "" {
			return mcpserver.Result{}, errors.New("rename_agent needs a non-empty title.")
		}
		if utf8.RuneCountInString(title) > maxAgentTitle {
			return mcpserver.Result{}, fmt.Errorf("rename_agent title is longer than %d characters.", maxAgentTitle)
		}
		var msg string
		err := c.inOrder(ctx, a, func(ctx context.Context) (err error) {
			msg, err = c.renameAgent(ctx, w, a, title)
			return err
		})
		if err != nil {
			return mcpserver.Result{}, err
		}
		return mcpserver.Text(msg, false), nil
	default:
		force, _ := args["force"].(bool)
		var (
			removed bool
			kept    string
		)
		err := c.inOrder(ctx, a, func(ctx context.Context) (err error) {
			removed, kept, err = c.archiveAgentWithOptions(ctx, w, a, force)
			return err
		})
		if err != nil {
			return mcpserver.Result{}, fmt.Errorf("The agent was not archived: %v", err)
		}
		msg := fmt.Sprintf("Archived agent %q (%s).", a.Title, c.sessionOf(a))
		switch {
		case removed:
			msg += " Removed its worktree " + a.WorktreePath + "."
		case kept != "":
			msg += fmt.Sprintf(" Kept its worktree %s on the branch %s: %s. Tell the user.", a.WorktreePath, a.Branch, kept)
		}
		return mcpserver.Text(msg, false), nil
	}
}

func (c *Coordinator) participantWorkstream(ctx context.Context, sessionID string) *Workstream {
	if w := c.orchestratorOf(sessionID); w != nil {
		return w
	}
	if w, _ := c.agentOf(sessionID); w != nil {
		return w
	}
	if c.adopt(ctx, sessionID, sessions.WorkstreamOrchestrator) {
		return c.orchestratorOf(sessionID)
	}
	if c.adopt(ctx, sessionID, sessions.WorkstreamAgent) {
		w, _ := c.agentOf(sessionID)
		return w
	}
	return nil
}

func jsonResult(v any) (mcpserver.Result, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return mcpserver.Result{}, err
	}
	return mcpserver.Text(string(b), false), nil
}

func str(args map[string]any, key string) string {
	s, _ := args[key].(string)
	return strings.TrimSpace(s)
}

func strRaw(args map[string]any, key string) string {
	s, _ := args[key].(string)
	return s
}

func stringSlice(v any) []string {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, x := range raw {
		if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}

func parseTaskLinksArg(v any) ([]gateway.WorkstreamTaskLink, error) {
	if v == nil {
		return nil, nil
	}
	raw, ok := v.([]any)
	if !ok {
		return nil, errors.New("links must be an array")
	}
	out := make([]gateway.WorkstreamTaskLink, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, errors.New("each link must be an object")
		}
		l := gateway.WorkstreamTaskLink{
			Type:  str(m, "type"),
			Value: str(m, "value"),
			Label: str(m, "label"),
		}
		out = append(out, l)
	}
	return out, nil
}

// agentOfWorkstream is w's active agent id names.
func (c *Coordinator) agentOfWorkstream(w *Workstream, id string) (*Agent, error) {
	a, err := c.agentOfWorkstreamAllowArchived(w, id)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	archived := a.ArchivedAt != ""
	c.mu.Unlock()
	if archived {
		return nil, fmt.Errorf("Agent %q (%s) is archived.", a.Title, id)
	}
	return a, nil
}

func (c *Coordinator) agentOfWorkstreamAllowArchived(w *Workstream, id string) (*Agent, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := agentIn(w, id)
	if a == nil && id != "" {
		for _, b := range w.Agents {
			if slices.Contains(b.PreviousSessionIDs, id) {
				a = b
				break
			}
		}
	}
	switch {
	case id == "":
		return nil, errors.New("agent_id is empty.")
	case a == nil:
		return nil, fmt.Errorf("This workstream has no agent %s.", id)
	}
	return a, nil
}

type listedReport struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
	At      string `json:"at"`
}

type listedAgent struct {
	AgentID        string        `json:"agent_id"`
	Title          string        `json:"title"`
	Status         string        `json:"status"`
	LastActivity   string        `json:"last_activity"`
	Worktree       string        `json:"worktree,omitempty"`
	Branch         string        `json:"branch,omitempty"`
	Unattended     bool          `json:"unattended"`
	TranscriptPath string        `json:"transcript_path,omitempty"`
	LastReport     *listedReport `json:"last_report,omitempty"`
}

// listAgents answers w's agents as JSON: their states from the Runner's
// store for the ones it follows, else from the Daemon's opened Sessions,
// rolling up any active child Task subagent sessions.
func (c *Coordinator) listAgents(ctx context.Context, w *Workstream, archived bool) (mcpserver.Result, error) {
	c.mu.Lock()
	var agents []Agent
	for _, a := range w.Agents {
		if archived || a.ArchivedAt == "" {
			agents = append(agents, *a)
		}
	}
	activity := map[string]time.Time{}
	for _, a := range agents {
		activity[a.SessionID] = c.activity[a.SessionID]
	}
	c.mu.Unlock()
	var opened map[string]protocol.DaemonOpenedSessionInfo
	if slices.ContainsFunc(agents, func(a Agent) bool { return a.ArchivedAt == "" }) {
		opened = c.openedSessions(ctx)
	}
	out := make([]listedAgent, 0, len(agents))
	for _, a := range agents {
		var (
			state              protocol.DroidWorkingState
			permissions, asked int
		)
		last := activity[a.SessionID]
		if a.ArchivedAt == "" {
			if s := c.cfg.Sessions.Session(a.SessionID); s != nil && c.cfg.Sessions.Following(a.SessionID) {
				state = s.WorkingState()
				permissions, asked = c.cfg.Sessions.Pending(a.SessionID)
				if t := s.WorkingStateChangedAt(); t.After(last) {
					last = t
				}
			} else if o, ok := opened[a.SessionID]; ok {
				state = o.WorkingState
				if o.PendingPermissionRequestCount != nil {
					permissions = int(*o.PendingPermissionRequestCount)
				}
				if o.PendingAskUserRequestCount != nil {
					asked = int(*o.PendingAskUserRequestCount)
				}
			}
			for _, o := range opened {
				if o.CallingSessionID != a.SessionID || o.SessionID == a.SessionID {
					continue
				}
				if (o.PendingPermissionRequestCount != nil && *o.PendingPermissionRequestCount > 0) ||
					o.WorkingState == protocol.DroidWorkingStateWaitingForToolConfirmation {
					permissions++
				}
				if o.PendingAskUserRequestCount != nil && *o.PendingAskUserRequestCount > 0 {
					asked++
				}
				if (state == "" || state == protocol.DroidWorkingStateIdle) &&
					o.WorkingState != "" && o.WorkingState != protocol.DroidWorkingStateIdle {
					state = o.WorkingState
				}
			}
		}
		status := "idle"
		switch {
		case a.ArchivedAt != "":
			status = "archived"
		case permissions > 0 || state == protocol.DroidWorkingStateWaitingForToolConfirmation:
			status = "waiting on you: approval"
		case asked > 0:
			status = "waiting on you: question"
		case state != "" && state != protocol.DroidWorkingStateIdle:
			status = "working"
		}
		for _, at := range []string{a.CreatedAt, reportAt(a.LastReport)} {
			if t, err := time.Parse(time.RFC3339, at); err == nil && t.After(last) {
				last = t
			}
		}
		l := listedAgent{AgentID: a.SessionID, Title: a.Title, Status: status, Worktree: a.WorktreePath, Branch: a.Branch, Unattended: a.Unattended}
		if file := c.links.transcript(a.SessionID); file != "" {
			if _, err := os.Stat(file); err == nil {
				l.TranscriptPath = file
			}
		}
		if !last.IsZero() {
			l.LastActivity = last.UTC().Format(time.RFC3339)
		}
		if r := a.LastReport; r != nil {
			l.LastReport = &listedReport{Kind: r.Kind, Message: clip(r.Text, 300), At: r.At}
		}
		out = append(out, l)
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return mcpserver.Result{}, err
	}
	return mcpserver.Text(string(b), false), nil
}

func reportAt(r *Report) string {
	if r == nil {
		return ""
	}
	return r.At
}

// openedSessions are the Sessions the Daemon has open, by id; none when it
// does not answer.
func (c *Coordinator) openedSessions(ctx context.Context) map[string]protocol.DaemonOpenedSessionInfo {
	out := map[string]protocol.DaemonOpenedSessionInfo{}
	cl, err := c.cfg.Sessions.Client()
	if err != nil {
		return out
	}
	res, err := cl.ListOpenedSessions(ctx, protocol.ListOpenedSessionsParams{})
	if err != nil {
		c.cfg.Log("listing the opened sessions: " + err.Error())
		return out
	}
	for _, s := range res.Sessions {
		out[s.SessionID] = s
	}
	return out
}

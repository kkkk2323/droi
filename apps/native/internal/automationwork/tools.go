package automationwork

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/internal/hosttools"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/mcpserver"
)

// ServerName is the tool server through which Droid manages Droi's
// Automations, carried through the Host tool bridge.
const ServerName = "droi-automations"

// The tools; there is no delete, which only the Automations page does.
const (
	ToolList   = "list_automations"
	ToolCreate = "create_automation"
	ToolUpdate = "update_automation"
	ToolPause  = "pause_automation"
	ToolRun    = "run_automation"
)

// defaultAutonomy is a tool-made Automation's: its runs ask before what is
// above high. Only the Automations page sets one to run without asking.
const defaultAutonomy = "high"

// askFree refuses a tool's change to what an Automation that runs without
// asking does: through it, a Session could have such a run do anything.
const askFree = "This automation runs without asking for approval, so its prompt, folder and model can only be changed in Droi's Automations page."

const (
	askFreeTarget       = "This automation runs without asking for approval, so its target, delivery, trigger and provider can only be changed in Droi's Automations page."
	lockedPrompt        = "This automation's prompt, folder, model and reasoning effort can only be changed in Droi's Automations page."
	orchestratorLocked  = "A Workstream orchestrator cannot change this automation's prompt, folder, model, reasoning effort, target, delivery, trigger or provider."
	noticeOnlyUI        = "delivery_mode can only be wake; notice can only be set in Droi's Automations page."
	orchestratorOwned   = "A Workstream orchestrator can only manage automations that deliver to its own Workstream."
	clientOwned         = "This session can only manage global automations or automations that deliver to itself."
	agentsCannotManage  = "Workstream agents cannot manage automations."
	orchestratorTarget  = "A Workstream orchestrator can only target its own Workstream and cannot create a global automation."
	noCurrentSession    = "There is no current session to target."
	clientTargetLimited = `target_session_id must be "current" or empty.`
	clientTargetLive    = "This session is not a Workstream session, so target_session_id can only be \"current\" or empty for a new-session automation."
	targetUnavailable   = "Workstream sessions are not available yet."
	orchestratorMissing = "No live Workstream session has that id; choose a current or previous session of this Workstream."
	routerLocked        = "Repository routers can only be managed in Droi's Automations page."
)

func allowedToolArgs(tool string) map[string]bool {
	base := map[string]bool{
		"name": true, "prompt": true, "trigger": true, "schedule": true,
		"webhook_provider": true, "target_session_id": true, "delivery_mode": true,
		"payload_filter": true, "owned_only": true, "max_runs_per_hour": true,
		"max_runs_per_day": true, "workingDirectory": true, "model": true,
		"reasoningEffort": true, "autonomy": true,
	}
	switch tool {
	case ToolList:
		return map[string]bool{}
	case ToolCreate:
		return base
	case ToolUpdate:
		base["id"] = true
		return base
	case ToolPause:
		return map[string]bool{"id": true, "paused": true}
	case ToolRun:
		return map[string]bool{"id": true}
	}
	return nil
}

func checkToolArgs(tool string, args map[string]any) error {
	allowed := allowedToolArgs(tool)
	for key := range args {
		if allowed == nil || !allowed[key] {
			return fmt.Errorf("unknown field %q: repository routers and routing fields are not available through droi-automations. Use Droi's Automations page.", key)
		}
	}
	return nil
}

const (
	unavailableCaller = "Workstream session roles are not available; automation tools are unavailable until the Workstreams start."
	missingCaller     = "This call has no session id, so automation tools are unavailable."
)

func object(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

// toolList is the tools/list answer's "tools", with zone, this computer's
// time zone, in what reads a schedule.
func toolList(zone string) []map[string]any {
	schedule := str(fmt.Sprintf("Five cron fields (minute hour day-of-month month day-of-week) in this computer's time zone, %s, such as 0 9 * * 1-5 for 09:00 on weekdays. Numbers, *, lists, ranges and steps; no names.", zone))
	id := str("The automation's id, from list_automations.")
	providerNames := automations.WebhookProviderNames()
	fields := func(required ...string) map[string]any {
		return object(map[string]any{
			"name":     str("A short name."),
			"prompt":   str("What each run does: the first message of the new session every run starts, or the instructions added to each event delivered to a session."),
			"trigger":  map[string]any{"type": "string", "enum": []string{automations.TriggerModeSchedule, automations.TriggerModeWebhook}, "description": "What starts the automation: schedule (default) or webhook."},
			"schedule": schedule,
			"webhook_provider": map[string]any{
				"type": "string", "enum": providerNames,
				"description": fmt.Sprintf("The webhook provider; one of %s. Defaults to git.", strings.Join(providerNames, ", ")),
			},
			"target_session_id": str(`Deliver events into an existing Workstream session: "current" for the calling session, or a member session id of the calling Workstream. Leave empty for a new session each run; a Workstream orchestrator must target its own Workstream and cannot create a global automation.`),
			"delivery_mode": map[string]any{
				"type": "string", "enum": []string{automations.DeliveryModeWake},
				"description": "Only wake is allowed through tools; notice can only be set in Droi's Automations page.",
			},
			"payload_filter": str("Optional RE2 regular expression matched against the first 1 MiB of the webhook body; empty runs every delivery. Webhook automations only."),
			"owned_only": map[string]any{
				"type":        "boolean",
				"description": "Deliver only webhook events owned by this Workstream (matching repository and PR number or source branch). Other events are filtered without waking the session. Only for webhook automations targeting a Workstream session.",
			},
			"max_runs_per_hour": map[string]any{
				"type": "integer", "minimum": 0, "maximum": automations.MaxAllowedRunsPerHour,
				"description": "Maximum webhook admissions per UTC hour (1-60; 0 means no limit). New webhook automations default to 10.",
			},
			"max_runs_per_day": map[string]any{
				"type": "integer", "minimum": 0, "maximum": automations.MaxAllowedRunsPerDay,
				"description": "Maximum webhook admissions per local natural day (1-1000; 0 means no limit). Webhook automations only.",
			},
			"workingDirectory": str("The folder runs work in, with its skills and settings. Leave it out for the automation's own folder in Droi's data."),
			"model":            str("The model runs use; leave it out for the default."),
			"reasoningEffort":  str("The reasoning effort runs use; leave it out for the default."),
			"autonomy": map[string]any{"type": "string", "enum": []string{"low", "medium", "high"},
				"description": "How much a run does without asking; it waits for the user's approval of anything above. Defaults to high."},
		}, required...)
	}
	update := fields()
	update["properties"].(map[string]any)["id"] = id
	update["required"] = []string{"id"}
	return []map[string]any{
		{
			"name":        ToolList,
			"description": fmt.Sprintf("List Droi's automations on this computer that the caller can manage: id, name, trigger, schedule (in %s unless a time zone is given), target, provider, limits, whether paused or running, next run and last run.", zone),
			"inputSchema": object(map[string]any{}),
		},
		{
			"name":        ToolCreate,
			"description": "Create one of Droi's automations: either a schedule starting a new session, or a webhook delivered to a new session or to a Workstream session. Workstream orchestrators must target their own Workstream. Secrets are never returned; copy or rotate them on Droi's Automations page.",
			"inputSchema": fields("name", "prompt"),
		},
		{
			"name":        ToolUpdate,
			"description": "Change an automation; the fields left out stay as they are. Webhook and session-delivery prompts, folders, models and reasoning effort, Orchestrator-owned automations and automations that run without asking have extra restrictions; secrets are never changed or returned here.",
			"inputSchema": update,
		},
		{
			"name":        ToolPause,
			"description": "Pause an automation, or resume it with paused false. A resumed one does not catch up the times it missed.",
			"inputSchema": object(map[string]any{"id": id, "paused": map[string]any{"type": "boolean", "description": "true to pause, false to resume."}}, "id", "paused"),
		},
		{
			"name":        ToolRun,
			"description": "Start a run of an automation now in a new session, or deliver a target automation into its session; refused while a new-session run of it works.",
			"inputSchema": object(map[string]any{"id": id}, "id"),
		},
	}
}

// ToolServer is the droi-automations server for the Host tool bridge, over
// s. zone names this computer's time zone in the tools' descriptions; they
// are read when the Daemon starts the server. Listing runs without asking
// from autonomy low, the others from medium.
func ToolServer(s *Scheduler, zone func() string) hosttools.Server {
	return ToolServerOf(func() *Scheduler { return s }, zone)
}

// notHeld answers a tool while this Droi does not run the Automations.
const notHeld = "Another Droi on this computer runs the automations."

// ToolServerOf is ToolServer over the Scheduler current gives, nil while
// another Droi runs the Automations, whose tools then say so.
func ToolServerOf(current func() *Scheduler, zone func() string) hosttools.Server {
	return hosttools.Server{
		Tools: func() json.RawMessage {
			b, _ := json.Marshal(toolList(zone()))
			return b
		},
		Call: func(ctx context.Context, tool string, args map[string]any, sessionID string) (mcpserver.Result, error) {
			s := current()
			if s == nil {
				return mcpserver.Result{}, errors.New(notHeld)
			}
			return callTool(ctx, s, zone(), tool, args, sessionID)
		},
		Autonomy:     string(protocol.AutonomyLevelMedium),
		ToolAutonomy: map[string]string{ToolList: string(protocol.AutonomyLevelLow)},
	}
}

// listed is an Automation as list_automations answers it.
type listed struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Schedule         string `json:"schedule"`
	Timezone         string `json:"timezone,omitempty"`
	TriggerMode      string `json:"triggerMode,omitempty"`
	TargetSessionID  string `json:"targetSessionId,omitempty"`
	DeliveryMode     string `json:"deliveryMode,omitempty"`
	OwnedOnly        bool   `json:"ownedOnly,omitempty"`
	WebhookProvider  string `json:"webhookProvider,omitempty"`
	PayloadRegex     string `json:"payloadRegex,omitempty"`
	MaxRunsPerHour   int    `json:"maxRunsPerHour"`
	MaxRunsPerDay    int    `json:"maxRunsPerDay"`
	Paused           bool   `json:"paused"`
	PausedReason     string `json:"pausedReason,omitempty"`
	Running          bool   `json:"running"`
	Autonomy         string `json:"autonomy"`
	Model            string `json:"model,omitempty"`
	ReasoningEffort  string `json:"reasoningEffort,omitempty"`
	WorkingDirectory string `json:"workingDirectory,omitempty"`
	NextRunAt        string `json:"nextRunAt,omitempty"`
	LastRun          string `json:"lastRun,omitempty"`
	Invalid          string `json:"invalid,omitempty"`
	Prompt           string `json:"prompt"`
}

func callTool(ctx context.Context, s *Scheduler, zone, tool string, args map[string]any, sessionID string) (mcpserver.Result, error) {
	c := s.toolCaller(sessionID)
	if c.Role == CallerUnavailable {
		if sessionID == "" {
			return mcpserver.Result{}, errors.New(missingCaller)
		}
		return mcpserver.Result{}, errors.New(unavailableCaller)
	}
	if c.Role == CallerAgent {
		return mcpserver.Result{}, errors.New(agentsCannotManage)
	}
	if _, ok := args["rotate_webhook_secret"]; ok {
		return mcpserver.Result{}, errors.New("rotate_webhook_secret is not available; rotate secrets in Droi's Automations page.")
	}
	if err := checkToolArgs(tool, args); err != nil {
		return mcpserver.Result{}, err
	}
	switch tool {
	case ToolList:
		items, err := s.List()
		if err != nil {
			return mcpserver.Result{}, err
		}
		out := make([]listed, 0, len(items))
		for _, it := range items {
			if it.IsRoute() {
				continue
			}
			if !s.canManageToolAutomation(c, it.Automation) {
				continue
			}
			trigger := it.TriggerMode
			if trigger == "" {
				trigger = automations.TriggerModeSchedule
			}
			l := listed{
				ID: it.ID, Name: it.Name, Schedule: it.Schedule, Timezone: it.Timezone, Paused: it.Paused, Running: it.Running,
				TriggerMode: trigger, TargetSessionID: it.TargetSessionID, DeliveryMode: it.EffectiveDeliveryMode(),
				OwnedOnly:       it.OwnedOnly,
				WebhookProvider: it.WebhookProvider, PayloadRegex: it.PayloadRegex, MaxRunsPerHour: it.MaxRunsPerHour,
				MaxRunsPerDay: it.MaxRunsPerDay, PausedReason: it.PausedReason,
				Autonomy: it.Autonomy, Model: it.Model, ReasoningEffort: it.ReasoningEffort, WorkingDirectory: it.WorkingDirectory,
				NextRunAt: rfc3339(it.NextRunAt), Invalid: it.Invalid, Prompt: it.Prompt,
			}
			if l.Autonomy == "" {
				l.Autonomy = "runs without asking"
			}
			if r := it.LastRun; r != nil {
				l.LastRun = fmt.Sprintf("%s, %s at %s", r.Status, r.Trigger, rfc3339(r.StartedAt))
				if r.Error != "" {
					l.LastRun += ": " + r.Error
				}
			}
			out = append(out, l)
		}
		if len(out) == 0 {
			return mcpserver.Text("Droi has no automations on this computer.", false), nil
		}
		b, _ := json.MarshalIndent(out, "", "  ")
		return mcpserver.Text(string(b), false), nil
	case ToolCreate:
		a, err := s.prepareToolAutomation(c, args, automations.Automation{Autonomy: defaultAutonomy}, false, zone)
		if err != nil {
			return mcpserver.Result{}, err
		}
		saved, err := s.Save(a)
		if err != nil {
			return mcpserver.Result{}, toolError(a.ID, err)
		}
		return s.automationToolResult("Created", saved.ID, zone)
	case ToolUpdate:
		id := text(args, "id")
		saved, err := s.Update(id, func(old automations.Automation) (automations.Automation, error) {
			if old.IsRoute() {
				return automations.Automation{}, errors.New(routerLocked)
			}
			if !s.canManageToolAutomation(c, old) {
				return automations.Automation{}, s.toolOwnershipError(c)
			}
			next, err := s.prepareToolAutomation(c, args, old, true, zone)
			if err != nil {
				return automations.Automation{}, err
			}
			if err := s.checkToolUpdatePolicy(c, old, next); err != nil {
				return automations.Automation{}, err
			}
			return next, nil
		})
		if err != nil {
			return mcpserver.Result{}, toolError(id, err)
		}
		return s.automationToolResult("Updated", saved.ID, zone)
	case ToolPause:
		id := text(args, "id")
		paused, ok := args["paused"].(bool)
		if !ok {
			return mcpserver.Result{}, errors.New("paused is true or false.")
		}
		it, err := s.Get(id)
		if err != nil {
			return mcpserver.Result{}, toolError(id, err)
		}
		if it.IsRoute() {
			return mcpserver.Result{}, errors.New(routerLocked)
		}
		if !s.canManageToolAutomation(c, it.Automation) {
			return mcpserver.Result{}, s.toolOwnershipError(c)
		}
		if err := s.SetPaused(id, paused); err != nil {
			return mcpserver.Result{}, toolError(id, err)
		}
		if paused {
			return mcpserver.Text("Paused "+id+".", false), nil
		}
		return mcpserver.Text("Resumed "+id+".", false), nil
	case ToolRun:
		id := text(args, "id")
		it, err := s.Get(id)
		if err != nil {
			return mcpserver.Result{}, toolError(id, err)
		}
		if it.IsRoute() {
			return mcpserver.Result{}, errors.New(routerLocked)
		}
		if !s.canManageToolAutomation(c, it.Automation) {
			return mcpserver.Result{}, s.toolOwnershipError(c)
		}
		if it.TargetsSession() {
			d, err := s.DeliverNow(ctx, id)
			if err != nil {
				return mcpserver.Result{}, toolError(id, err)
			}
			verb := "Delivered"
			switch d.Status {
			case automations.DeliveryQueued:
				verb = "Queued"
			case automations.DeliveryDispatched:
				verb = "Dispatched"
			case automations.DeliverySkipped:
				verb = "Skipped"
			case automations.DeliveryFailed:
				verb = "Failed"
			}
			msg := fmt.Sprintf("%s delivery %s of %s to session %s.", verb, d.ID, id, d.TargetSessionID)
			if (d.Status == automations.DeliverySkipped || d.Status == automations.DeliveryFailed) && d.Reason != "" {
				msg += " Reason: " + d.Reason + "."
			}
			return mcpserver.Text(msg, false), nil
		}
		run, err := s.RunNow(ctx, id)
		if err != nil {
			return mcpserver.Result{}, toolError(id, err)
		}
		return mcpserver.Text(fmt.Sprintf("Started run %s of %s in session %s.", run.RunID, id, run.SessionID), false), nil
	}
	return mcpserver.Result{}, fmt.Errorf("droi-automations has no tool %s.", tool)
}

func (s *Scheduler) canManageToolAutomation(c ToolCaller, a automations.Automation) bool {
	if a.IsRoute() {
		return false
	}
	switch c.Role {
	case CallerOrchestrator:
		return c.WorkstreamID != "" && a.TargetsSession() && s.targetInWorkstream(c.WorkstreamID, a.TargetSessionID)
	case CallerAgent:
		return false
	default:
		if !a.TargetsSession() {
			return true
		}
		return c.CurrentSessionID != "" && a.TargetSessionID == c.CurrentSessionID
	}
}

func (s *Scheduler) toolOwnershipError(c ToolCaller) error {
	if c.Role == CallerOrchestrator {
		return errors.New(orchestratorOwned)
	}
	return errors.New(clientOwned)
}

func argString(args map[string]any, key string) (string, bool, error) {
	v, ok := args[key]
	if !ok {
		return "", false, nil
	}
	s, ok := v.(string)
	if !ok {
		return "", true, fmt.Errorf("%s must be a string.", key)
	}
	return s, true, nil
}

func argInt(args map[string]any, key string) (int, bool, error) {
	v, ok := args[key]
	if !ok {
		return 0, false, nil
	}
	switch n := v.(type) {
	case int:
		return n, true, nil
	case int64:
		return int(n), true, nil
	case float64:
		if n != float64(int(n)) {
			return 0, true, fmt.Errorf("%s must be a whole number.", key)
		}
		return int(n), true, nil
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0, true, fmt.Errorf("%s must be a whole number.", key)
		}
		return int(i), true, nil
	}
	return 0, true, fmt.Errorf("%s must be a number.", key)
}

// prepareToolAutomation applies args over base, validates target, trigger
// and provider choices for caller c. Security policy is checked separately.
func (s *Scheduler) prepareToolAutomation(c ToolCaller, args map[string]any, base automations.Automation, isUpdate bool, zone string) (automations.Automation, error) {
	if base.IsRoute() {
		return automations.Automation{}, errors.New(routerLocked)
	}
	next := base
	var scheduleSet, providerSet, targetSet, deliverySet, payloadSet, ownedOnlySet, ownedOnlyVal, maxSet, maxDaySet bool
	var scheduleVal, providerVal, targetVal, deliveryVal, payloadVal string
	var maxVal, maxDayVal int
	var err error
	for _, key := range []string{"name", "prompt", "workingDirectory", "model", "reasoningEffort", "autonomy"} {
		v, ok, err := argString(args, key)
		if err != nil {
			return automations.Automation{}, err
		}
		if !ok {
			continue
		}
		switch key {
		case "name":
			next.Name = v
		case "prompt":
			next.Prompt = v
		case "workingDirectory":
			next.WorkingDirectory = v
		case "model":
			next.Model = v
		case "reasoningEffort":
			next.ReasoningEffort = v
		case "autonomy":
			next.Autonomy = v
		}
	}
	if v, ok, err := argString(args, "schedule"); err != nil {
		return automations.Automation{}, err
	} else if ok {
		scheduleSet, scheduleVal = true, v
	}
	if v, ok, err := argString(args, "trigger"); err != nil {
		return automations.Automation{}, err
	} else if ok {
		next.TriggerMode = v
	}
	if v, ok, err := argString(args, "webhook_provider"); err != nil {
		return automations.Automation{}, err
	} else if ok {
		providerSet, providerVal = true, v
	}
	if v, ok, err := argString(args, "target_session_id"); err != nil {
		return automations.Automation{}, err
	} else if ok {
		targetSet, targetVal = true, v
	}
	if v, ok, err := argString(args, "delivery_mode"); err != nil {
		return automations.Automation{}, err
	} else if ok {
		deliverySet, deliveryVal = true, v
	}
	if v, ok, err := argString(args, "payload_filter"); err != nil {
		return automations.Automation{}, err
	} else if ok {
		payloadSet, payloadVal = true, v
	}
	if v, present := args["owned_only"]; present {
		b, ok := v.(bool)
		if !ok {
			return automations.Automation{}, errors.New("owned_only must be true or false.")
		}
		ownedOnlySet, ownedOnlyVal = true, b
	}
	if maxVal, maxSet, err = argInt(args, "max_runs_per_hour"); err != nil {
		return automations.Automation{}, err
	}
	if maxSet && (maxVal < 0 || maxVal > automations.MaxAllowedRunsPerHour) {
		return automations.Automation{}, fmt.Errorf("max_runs_per_hour must be between 0 and %d.", automations.MaxAllowedRunsPerHour)
	}
	if maxDayVal, maxDaySet, err = argInt(args, "max_runs_per_day"); err != nil {
		return automations.Automation{}, err
	}
	if maxDaySet && (maxDayVal < 0 || maxDayVal > automations.MaxAllowedRunsPerDay) {
		return automations.Automation{}, fmt.Errorf("max_runs_per_day must be between 0 and %d.", automations.MaxAllowedRunsPerDay)
	}
	if v, ok := args["autonomy"].(string); ok && v != "low" && v != "medium" && v != "high" {
		if _, present := args["autonomy"]; present {
			return automations.Automation{}, errors.New("autonomy is low, medium or high.")
		}
	}
	if deliverySet {
		if !strings.EqualFold(strings.TrimSpace(deliveryVal), automations.DeliveryModeWake) {
			return automations.Automation{}, errors.New(noticeOnlyUI)
		}
		next.DeliveryMode = ""
	}
	trigger := strings.ToLower(strings.TrimSpace(next.TriggerMode))
	if trigger == "" {
		trigger = automations.TriggerModeSchedule
	}
	if trigger != automations.TriggerModeSchedule && trigger != automations.TriggerModeWebhook {
		return automations.Automation{}, errors.New("trigger is schedule or webhook.")
	}
	next.TriggerMode = trigger
	if providerSet {
		next.WebhookProvider = strings.TrimSpace(providerVal)
	}
	if targetSet {
		target, err := s.resolveToolTarget(c, targetVal)
		if err != nil {
			return automations.Automation{}, err
		}
		next.TargetSessionID = target
	} else if isUpdate && next.TargetsSession() {
		// The saved target must still resolve like GatewayHost.Save's; keep a
		// previous id as stored instead of rewriting an unrelated edit.
		if _, err := s.resolveToolLiveTarget(next.TargetSessionID, c.Role == CallerClient); err != nil {
			return automations.Automation{}, err
		}
	} else if !isUpdate && c.Role == CallerOrchestrator {
		return automations.Automation{}, errors.New(orchestratorTarget)
	}
	if c.Role == CallerOrchestrator && !isUpdate && next.TargetSessionID == "" {
		return automations.Automation{}, errors.New(orchestratorTarget)
	}
	if trigger == automations.TriggerModeWebhook {
		provider := strings.ToLower(strings.TrimSpace(next.WebhookProvider))
		if provider == "" {
			provider = automations.WebhookProviderGit
		}
		if !automations.ValidWebhookProvider(provider) {
			return automations.Automation{}, fmt.Errorf("webhook_provider %q is not available; choose one of %s.", provider, strings.Join(automations.WebhookProviderNames(), ", "))
		}
		next.WebhookProvider = provider
		if scheduleSet {
			next.Schedule = scheduleVal
		}
		if payloadSet {
			next.PayloadRegex = payloadVal
		}
		if maxSet {
			next.MaxRunsPerHour = maxVal
		} else if !isUpdate {
			next.MaxRunsPerHour = automations.DefaultMaxRunsPerHour
		}
		if maxDaySet {
			next.MaxRunsPerDay = maxDayVal
		}
		if ownedOnlySet {
			next.OwnedOnly = ownedOnlyVal
		}
		if next.OwnedOnly && !next.TargetsSession() {
			return automations.Automation{}, errors.New("owned_only needs a Workstream session target_session_id.")
		}
	} else {
		next.WebhookProvider = ""
		if ownedOnlySet && ownedOnlyVal {
			return automations.Automation{}, errors.New("owned_only is only for webhook automations.")
		}
		next.OwnedOnly = false
		if payloadSet && payloadVal != "" {
			return automations.Automation{}, errors.New("payload_filter is only for webhook automations.")
		}
		if maxSet && maxVal != 0 {
			return automations.Automation{}, errors.New("max_runs_per_hour is only for webhook automations.")
		}
		if maxDaySet && maxDayVal != 0 {
			return automations.Automation{}, errors.New("max_runs_per_day is only for webhook automations.")
		}
		if providerSet && strings.TrimSpace(providerVal) != "" {
			return automations.Automation{}, errors.New("webhook_provider is only for webhook automations.")
		}
		if scheduleSet {
			next.Schedule = scheduleVal
		}
		if scheduleSet || !isUpdate {
			next.Timezone = ""
			if _, err := automations.ParseCron(next.Schedule); err != nil {
				return automations.Automation{}, fmt.Errorf("The schedule %q is not understood (%v). Write five cron fields in this computer's time zone, %s, such as 0 9 * * 1-5.", next.Schedule, err, zone)
			}
		}
		next.PayloadRegex = ""
		next.MaxRunsPerHour = 0
		next.MaxRunsPerDay = 0
	}
	return next, nil
}

func (s *Scheduler) resolveToolTarget(c ToolCaller, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if c.Role == CallerOrchestrator {
		if raw == "" {
			return "", errors.New(orchestratorTarget)
		}
		target := raw
		if strings.EqualFold(raw, "current") {
			target = c.CurrentSessionID
			if target == "" {
				return "", errors.New(noCurrentSession)
			}
		} else if !s.targetInWorkstream(c.WorkstreamID, raw) {
			return "", errors.New(orchestratorTarget)
		}
		return s.resolveToolLiveTarget(target, false)
	}
	if raw == "" {
		return "", nil
	}
	if strings.EqualFold(raw, "current") {
		if c.CurrentSessionID == "" {
			return "", errors.New(noCurrentSession)
		}
		return s.resolveToolLiveTarget(c.CurrentSessionID, true)
	}
	return "", errors.New(clientTargetLimited)
}

// resolveToolLiveTarget checks a target through the same ResolveSession
// path the Gateway uses; Phase 1 accepts only live Workstream sessions.
func (s *Scheduler) resolveToolLiveTarget(target string, clientCurrent bool) (string, error) {
	if s.cfg.Access.Resolve == nil {
		return "", errors.New(targetUnavailable)
	}
	current, state := s.resolveTarget(target)
	if state == "" && current != "" {
		return current, nil
	}
	switch state {
	case "target_archived", "workstream_archived", "unavailable":
		return "", errors.New(targetRefusal(state))
	}
	if clientCurrent {
		return "", errors.New(clientTargetLive)
	}
	return "", errors.New(orchestratorMissing)
}

// policyFields are the run-affecting fields a tool update must compare as
// requested, before Clean clears fields that are ineffective for a target.
type policyFields struct {
	prompt, cwd, model, effort, autonomy string
}

func policyFieldsOf(a automations.Automation) policyFields {
	cwd := strings.TrimSpace(a.WorkingDirectory)
	if cwd != "" {
		cwd = filepath.Clean(cwd)
	}
	return policyFields{
		prompt:   strings.TrimSpace(strings.ReplaceAll(a.Prompt, "\r\n", "\n")),
		cwd:      cwd,
		model:    strings.TrimSpace(a.Model),
		effort:   strings.TrimSpace(a.ReasoningEffort),
		autonomy: strings.TrimSpace(a.Autonomy),
	}
}

func (s *Scheduler) checkToolUpdatePolicy(c ToolCaller, old, next automations.Automation) error {
	was, now := automations.Clean(old), automations.Clean(next)
	oldFields, newFields := policyFieldsOf(old), policyFieldsOf(next)
	if was.Autonomy == "" {
		if newFields.prompt != oldFields.prompt || newFields.cwd != oldFields.cwd || newFields.model != oldFields.model {
			return errors.New(askFree)
		}
		if now.TargetSessionID != was.TargetSessionID || now.DeliveryMode != was.DeliveryMode ||
			now.TriggerMode != was.TriggerMode || now.WebhookProvider != was.WebhookProvider ||
			newFields.autonomy != oldFields.autonomy {
			return errors.New(askFreeTarget)
		}
	}
	if was.DeliveryMode == automations.DeliveryModeNotice && now.DeliveryMode != was.DeliveryMode {
		return errors.New("notice can only be changed in Droi's Automations page.")
	}
	if was.IsWebhook() || was.TargetsSession() || now.IsWebhook() || now.TargetsSession() {
		if newFields.prompt != oldFields.prompt || newFields.cwd != oldFields.cwd || newFields.model != oldFields.model || newFields.effort != oldFields.effort {
			return errors.New(lockedPrompt)
		}
	}
	if c.Role == CallerOrchestrator {
		if newFields.prompt != oldFields.prompt || newFields.cwd != oldFields.cwd || newFields.model != oldFields.model || newFields.effort != oldFields.effort ||
			now.TargetSessionID != was.TargetSessionID || now.DeliveryMode != was.DeliveryMode ||
			now.TriggerMode != was.TriggerMode || now.WebhookProvider != was.WebhookProvider {
			return errors.New(orchestratorLocked)
		}
	}
	if oldFields.autonomy != "" && newFields.autonomy == "" {
		return errors.New("autonomy cannot be empty; use low, medium or high.")
	}
	return nil
}

func (s *Scheduler) automationToolResult(verb, id, zone string) (mcpserver.Result, error) {
	it, err := s.Get(id)
	if err != nil {
		return mcpserver.Result{}, err
	}
	msg := fmt.Sprintf("%s automation %q (automationId %s)", verb, it.Name, it.ID)
	if it.IsWebhook() {
		msg += ", webhook"
	} else {
		msg += fmt.Sprintf(", schedule %s in %s", it.Schedule, zoneOf(it.Automation, zone))
	}
	if !it.NextRunAt.IsZero() {
		msg += ". Next run: " + rfc3339(it.NextRunAt)
	}
	if it.Paused {
		msg += ". It is paused"
	}
	out := map[string]any{
		"automationId": it.ID,
		"name":         it.Name,
		"message":      msg + ".",
	}
	if it.IsWebhook() {
		path := gateway.WebhookPrefix + url.PathEscape(it.ID)
		out["webhookPath"] = path
		base := ""
		if s.cfg.RelayAddress != nil {
			base = strings.TrimSpace(s.cfg.RelayAddress())
		}
		if base != "" {
			out["webhookUrl"] = base + path
			out["message"] = msg + ". Copy the webhook URL below or on Droi's Automations page; view or rotate the secret on Droi's Automations page. Tools never return the secret."
		} else {
			out["message"] = msg + ". Turn on Remote Access with a Relay to get a public URL, then copy the webhook URL and view or rotate the secret on Droi's Automations page. Tools never return the secret."
		}
	}
	b, _ := json.MarshalIndent(out, "", "  ")
	return mcpserver.Text(string(b), false), nil
}

func text(args map[string]any, key string) string {
	v, _ := args[key].(string)
	return strings.TrimSpace(v)
}

func zoneOf(a automations.Automation, local string) string {
	if a.Timezone != "" {
		return a.Timezone
	}
	return local
}

// toolError is err of the Automation id as the tools answer it.
func toolError(id string, err error) error {
	switch {
	case errors.Is(err, automations.ErrNotFound):
		return fmt.Errorf("Droi has no automation %q; list_automations lists them.", id)
	case errors.Is(err, ErrRunning):
		return fmt.Errorf("A run of %s is already working.", id)
	}
	return err
}

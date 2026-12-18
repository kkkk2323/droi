package app

import (
	"encoding/base64"
	"errors"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
	"github.com/kkkk2323/droi/apps/native/pkg/sessionview"
)

var workstreamTaskCodeRe = regexp.MustCompile(`^TASK-[0-9]+$`)

// workstreamCodeLink turns an inline-code task reference (`TASK-12`) into an
// internal task:// link when the Session belongs to a Workstream.
func workstreamCodeLink(code string) (string, bool) {
	code = strings.TrimSpace(code)
	if !workstreamTaskCodeRe.MatchString(code) {
		return "", false
	}
	return "task://" + code, true
}

// parseWorkstreamLink parses agent://<id>, document://<path>, and task://<id>
// links written by a Workstream's orchestrator or agents. Paths that escape
// the Shared Folder (empty segments, ".", "..") are rejected.
func parseWorkstreamLink(raw string) (kind, target string, ok bool) {
	raw = strings.TrimSpace(raw)
	switch {
	case strings.HasPrefix(raw, "agent://"):
		id := strings.TrimSpace(strings.TrimPrefix(raw, "agent://"))
		id = strings.Trim(id, "/")
		if id == "" || strings.ContainsAny(id, "/\\?# \t\r\n") {
			return "", "", false
		}
		return "agent", id, true
	case strings.HasPrefix(raw, "document://"):
		rest := strings.TrimPrefix(raw, "document://")
		if i := strings.IndexAny(rest, "?#"); i >= 0 {
			rest = rest[:i]
		}
		if decoded, err := url.PathUnescape(rest); err == nil {
			rest = decoded
		}
		rest = strings.TrimPrefix(rest, "./")
		rest = strings.TrimPrefix(rest, "/")
		if rest == "" || strings.Contains(rest, "\\") {
			return "", "", false
		}
		for seg := range strings.SplitSeq(rest, "/") {
			if seg == "" || seg == "." || seg == ".." {
				return "", "", false
			}
		}
		return "document", rest, true
	case strings.HasPrefix(raw, "task://"):
		id := strings.TrimSpace(strings.TrimPrefix(raw, "task://"))
		if !workstreamTaskCodeRe.MatchString(id) {
			return "", "", false
		}
		return "task", id, true
	}
	return "", "", false
}

func (a *App) workstreamIDForSession(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	a.mu.Lock()
	for _, s := range a.listed {
		if s.SessionID == sessionID {
			if wsID, _, _ := sessions.Workstream(s.Tags); wsID != "" {
				a.mu.Unlock()
				return wsID
			}
			break
		}
	}
	a.mu.Unlock()
	for _, w := range a.workstreams.listSnapshot() {
		if w.OrchestratorID == sessionID {
			return w.ID
		}
		for _, ag := range w.Agents {
			if ag.SessionID == sessionID {
				return w.ID
			}
		}
	}
	return ""
}

// workstreamTaskInfo is what a transcript's task:// links and TASK-n
// references say of task taskID in sessionID's Workstream, from the tasks
// loaded for it. It reads a non-tracking snapshot: link colors may call it
// outside a tracked scope.
func (a *App) workstreamTaskInfo(sessionID, taskID string) (sessionview.TaskInfo, bool) {
	wsID := a.workstreamIDForSession(sessionID)
	if wsID == "" || taskID == "" {
		return sessionview.TaskInfo{}, false
	}
	ws := &a.workstreams
	ws.ensure()
	snap := ws.tasksSig.Peek()
	if snap.wsID != wsID {
		return sessionview.TaskInfo{}, false
	}
	for _, tk := range snap.list {
		if tk.ID == taskID {
			return sessionview.TaskInfo{ID: tk.ID, Title: tk.Title, Status: tk.Status}, true
		}
	}
	return sessionview.TaskInfo{}, false
}

// workstreamRev returns a revision of the Workstream's agents and tasks that
// changes when either does. sessionview reads it inside the reactive effect
// behind link colors, so the dots of agent:// and task:// links follow state
// changes in place.
func (a *App) workstreamRev(sessionID string) uint64 {
	ws := &a.workstreams
	ws.ensure()
	rev := ws.activityVerSig.Get()
	_ = ws.listSig.Get()
	_ = ws.tasksSig.Get()
	if a.workstreamIDForSession(sessionID) == "" {
		return 0
	}
	return rev
}

func (a *App) handleWorkstreamLink(sessionID, raw string) bool {
	kind, target, ok := parseWorkstreamLink(raw)
	if !ok {
		return false
	}
	wsID := a.workstreamIDForSession(sessionID)
	if wsID == "" {
		return false
	}
	switch kind {
	case "agent":
		a.openAgent(wsID, target)
		return true
	case "document":
		a.openRemoteFilePreview(wsID, target)
		return true
	case "task":
		a.showPanel(wsID, panelTasks)
		ws := &a.workstreams
		ws.ensure()
		if ws.tasks.wsID == wsID {
			for _, tk := range ws.tasks.list {
				if tk.ID == target {
					ws.pendingEditTaskWS, ws.pendingEditTaskID = "", ""
					a.openEditTaskDialog(wsID, tk)
					return true
				}
			}
		}
		ws.pendingEditTaskWS, ws.pendingEditTaskID = wsID, target
		a.loadTasks(wsID, true)
		return true
	}
	return false
}

var errNotWorkstreamImage = errors.New("not a workstream shared image")

func isWorkstreamImagePath(rel string) bool {
	switch strings.ToLower(path.Ext(rel)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	}
	return false
}

// loadWorkstreamImage loads a document:// image from the Workstream's Shared
// Folder (e.g. ![Checkout](document://evidence/checkout.png)) through the
// Gateway so outcome evidence renders inline and enlarges on click.
func (a *App) loadWorkstreamImage(sessionID, rawURL string) (ui.ImageSource, error) {
	kind, rel, ok := parseWorkstreamLink(rawURL)
	if !ok || kind != "document" || !isWorkstreamImagePath(rel) {
		return nil, errNotWorkstreamImage
	}
	gw := a.cfg.Gateway
	wsID := a.workstreamIDForSession(sessionID)
	if gw == nil || wsID == "" {
		return nil, errNotWorkstreamImage
	}
	file, err := gw.ReadWorkstreamFile(a.ctx, wsID, rel)
	if err != nil {
		return nil, err
	}
	var data []byte
	if strings.EqualFold(file.Encoding, "base64") {
		data, err = base64.StdEncoding.DecodeString(file.Content)
		if err != nil {
			return nil, err
		}
	} else {
		data = []byte(file.Content)
	}
	return ui.DecodeBitmap(data)
}

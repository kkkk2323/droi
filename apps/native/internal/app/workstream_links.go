package app

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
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
	for _, w := range a.workstreams.list {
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
					a.openEditTaskDialog(wsID, tk)
					return true
				}
			}
		}
		a.loadTasks(wsID, true)
		return true
	}
	return false
}

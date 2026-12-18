package workstream

import (
	"net/url"
	"regexp"
	"strings"
)

// Link kinds for destinations written by a Workstream's orchestrator or agents.
const (
	LinkAgent    = "agent"
	LinkDocument = "document"
	LinkTask     = "task"
)

var taskCodeRe = regexp.MustCompile(`^TASK-[0-9]+$`)

// TaskCodeLink turns an inline-code task reference (TASK-12) into an internal
// task:// link. code may have surrounding whitespace.
func TaskCodeLink(code string) (string, bool) {
	code = strings.TrimSpace(code)
	if !taskCodeRe.MatchString(code) {
		return "", false
	}
	return "task://" + code, true
}

// ParseLink parses agent://<id>, document://<path>, and task://<id> links
// written by a Workstream's orchestrator or agents. Paths that escape the
// Shared Folder (empty segments, ".", "..") are rejected.
func ParseLink(raw string) (kind, target string, ok bool) {
	raw = strings.TrimSpace(raw)
	switch {
	case strings.HasPrefix(raw, "agent://"):
		id := strings.TrimSpace(strings.TrimPrefix(raw, "agent://"))
		id = strings.Trim(id, "/")
		if id == "" || strings.ContainsAny(id, "/\\?# \t\r\n") {
			return "", "", false
		}
		return LinkAgent, id, true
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
		return LinkDocument, rest, true
	case strings.HasPrefix(raw, "task://"):
		id := strings.TrimSpace(strings.TrimPrefix(raw, "task://"))
		if !taskCodeRe.MatchString(id) {
			return "", "", false
		}
		return LinkTask, id, true
	}
	return "", "", false
}

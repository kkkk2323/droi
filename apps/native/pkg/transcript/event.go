package transcript

import (
	"strconv"
	"strings"
)

// EventField is one webhook event field the UI does not know by name.
type EventField struct {
	Key, Value string
}

// EventData is the untrusted webhook event block inside a wake message.
type EventData struct {
	Platform, EventType, Action string
	Repo, RepoName              string
	PRNumber                    int
	Title, Author               string
	SourceBranch, TargetBranch  string
	HeadSHA, URL, RepoURL       string
	Labels, ChangedPaths        []string
	Summary, EventKey           string
	Comment, Payload            string
	Extra                       []EventField
}

// EventMessage is one webhook wake message: its [Event ...] header, the
// parsed data block when one is present, and the instructions after it.
type EventMessage struct {
	Name, ID     string
	Data         EventData
	HasData      bool
	Instructions string
}

// EventNoticeKind says which header a one-line notice carries.
type EventNoticeKind uint8

const (
	EventNoticeEvent EventNoticeKind = iota
	EventNoticeAutomation
)

// EventNotice is a one-line user-only notice from an automation.
type EventNotice struct {
	Kind    EventNoticeKind
	Name    string
	Summary string
}

const (
	eventHeadPrefix   = `[Event "`
	eventDataOpenTag  = "<droi-event-data>"
	eventDataCloseTag = "</droi-event-data>"
	eventNoticeEvent  = `[Event "`
	eventNoticeAuto   = `[Automation "`
	eventDataNotice   = "### Triggering Comment"
	eventPayloadHead  = "### Payload"
)

// ReadEventMessages reads one or more webhook wake messages from a user
// message text. It returns nil when the text is not a complete, well-formed
// event message, so the transcript keeps showing it as ordinary text instead
// of dropping anything.
func ReadEventMessages(text string) []EventMessage {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.HasPrefix(text, eventHeadPrefix) {
		return nil
	}
	var out []EventMessage
	pos := 0
	for pos < len(text) {
		msg, next, ok := parseEventAt(text, pos)
		if !ok {
			return nil
		}
		out = append(out, msg)
		if next <= pos || next >= len(text) {
			break
		}
		pos = next
	}
	return out
}

// ReadEventMessage reads the first webhook wake message in text.
func ReadEventMessage(text string) (EventMessage, bool) {
	msgs := ReadEventMessages(text)
	if len(msgs) == 0 {
		return EventMessage{}, false
	}
	return msgs[0], true
}

func cutEventHead(text string) (name, id, rest string, ok bool) {
	after, ok := strings.CutPrefix(text, eventHeadPrefix)
	if !ok {
		return "", "", "", false
	}
	name, rest, ok = strings.Cut(after, `" (`)
	if !ok || strings.ContainsAny(name, "\n\r") {
		return "", "", "", false
	}
	id, tail, ok := strings.Cut(rest, ")]")
	if !ok || id == "" || strings.ContainsAny(id, "\n\r") {
		return "", "", "", false
	}
	if tail != "" {
		if tail[0] != '\n' {
			return "", "", "", false
		}
		tail = tail[1:]
	}
	if name == "" {
		name = "automation"
	}
	return name, id, tail, true
}

func parseEventAt(text string, pos int) (EventMessage, int, bool) {
	name, id, rest, ok := cutEventHead(text[pos:])
	if !ok {
		return EventMessage{}, 0, false
	}
	bodyStart := len(text) - len(rest)
	msg := EventMessage{Name: name, ID: id}
	openStart, openEnd, hasOpen := findEventLine(rest, eventDataOpenTag)
	nextRel, hasNext := findNextEventHeader(rest)
	if hasNext && (!hasOpen || nextRel < openStart) {
		msg.Instructions = strings.TrimSpace(rest[:nextRel])
		return msg, bodyStart + nextRel, true
	}
	if !hasOpen {
		msg.Instructions = strings.TrimSpace(rest)
		return msg, len(text), true
	}
	contentStart := openEnd
	if contentStart < len(rest) && rest[contentStart] == '\n' {
		contentStart++
	}
	closeStart, closeEnd, hasClose := findEventLine(rest[contentStart:], eventDataCloseTag)
	if !hasClose {
		return EventMessage{}, 0, false
	}
	parseEventData(rest[contentStart:contentStart+closeStart], &msg.Data)
	msg.HasData = true
	afterClose := contentStart + closeEnd
	remaining := rest[afterClose:]
	if nextRel, hasNext = findNextEventHeader(remaining); hasNext {
		msg.Instructions = strings.TrimSpace(remaining[:nextRel])
		return msg, bodyStart + afterClose + nextRel, true
	}
	msg.Instructions = strings.TrimSpace(remaining)
	return msg, len(text), true
}

// findEventLine finds the first line equal to tag and returns its start and
// end offsets (without the newline).
func findEventLine(text, tag string) (start, end int, ok bool) {
	for i := 0; i <= len(text); {
		j := strings.IndexByte(text[i:], '\n')
		lineEnd := len(text)
		if j >= 0 {
			lineEnd = i + j
		}
		if strings.TrimSuffix(text[i:lineEnd], "\r") == tag {
			return i, lineEnd, true
		}
		if j < 0 {
			break
		}
		i = lineEnd + 1
	}
	return 0, 0, false
}

// findNextEventHeader finds a valid [Event "..." (...)] line that starts a
// following message after a blank line.
func findNextEventHeader(text string) (int, bool) {
	for i := 0; i < len(text); {
		j := strings.IndexByte(text[i:], '\n')
		lineEnd := len(text)
		if j >= 0 {
			lineEnd = i + j
		}
		if ((i >= 2 && text[i-1] == '\n' && text[i-2] == '\n') || (i == 1 && text[0] == '\n')) &&
			strings.HasPrefix(text[i:], eventHeadPrefix) {
			if _, _, _, ok := cutEventHead(text[i:]); ok {
				return i, true
			}
		}
		if j < 0 {
			break
		}
		i = lineEnd + 1
	}
	return 0, false
}

// splitEventPayload cuts the Host's optional payload section off the end of a
// <droi-event-data> block. PromptHeader always writes "### Payload" followed
// by a ```json fence whose closing fence is the last line before
// </droi-event-data>, so the last matching tail is the Host's own section even
// when an untrusted comment quotes "### Payload".
func splitEventPayload(block string) (head, payload string, ok bool) {
	lines := strings.Split(block, "\n")
	end := len(lines) - 1
	for end >= 0 && strings.TrimSuffix(lines[end], "\r") == "" {
		end--
	}
	if end < 0 || strings.TrimSuffix(lines[end], "\r") != "```" {
		return block, "", false
	}
	for i := end - 2; i >= 0; i-- {
		if strings.TrimSuffix(lines[i], "\r") != eventPayloadHead ||
			strings.TrimSuffix(lines[i+1], "\r") != "```json" {
			continue
		}
		if i > 0 && strings.TrimSuffix(lines[i-1], "\r") != "" {
			continue
		}
		return strings.Join(lines[:i], "\n"), strings.Join(lines[i+2:end], "\n"), true
	}
	return block, "", false
}

func parseEventData(block string, d *EventData) {
	if head, payload, ok := splitEventPayload(block); ok {
		d.Payload = unescapeEventData(strings.TrimSpace(payload))
		block = head
	}
	lines := strings.Split(block, "\n")
	marker := -1
	for i, line := range lines {
		if strings.TrimSpace(strings.TrimSuffix(line, "\r")) == eventDataNotice {
			marker = i
			break
		}
	}
	fieldLines := lines
	var comment []string
	if marker >= 0 {
		fieldLines = lines[:marker]
		comment = lines[marker+1:]
	}
	seen := make(map[string]bool)
	for _, raw := range fieldLines {
		line := strings.TrimSuffix(raw, "\r")
		if strings.HasPrefix(strings.TrimSpace(line), "### ") {
			break
		}
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		key, value, ok := strings.Cut(line[2:], ": ")
		if !ok {
			continue
		}
		setEventField(d, seen, key, unescapeEventData(value))
	}
	if len(comment) > 0 {
		d.Comment = unescapeEventData(strings.TrimSpace(strings.Join(comment, "\n")))
	}
}

func setEventField(d *EventData, seen map[string]bool, key, value string) {
	if seen[key] {
		return
	}
	seen[key] = true
	switch key {
	case "platform":
		d.Platform = value
	case "event":
		d.EventType = value
	case "action":
		d.Action = value
	case "repo":
		d.Repo = value
	case "repo_name":
		d.RepoName = value
	case "pr_number":
		if n, err := strconv.Atoi(value); err == nil {
			d.PRNumber = n
		}
	case "title":
		d.Title = value
	case "author":
		d.Author = value
	case "source_branch":
		d.SourceBranch = value
	case "target_branch":
		d.TargetBranch = value
	case "head_sha":
		d.HeadSHA = value
	case "url":
		d.URL = value
	case "repo_url":
		d.RepoURL = value
	case "labels":
		d.Labels = splitEventList(value)
	case "changed_paths":
		d.ChangedPaths = splitEventList(value)
	case "summary":
		d.Summary = value
	case "event_key":
		d.EventKey = value
	default:
		d.Extra = append(d.Extra, EventField{Key: key, Value: value})
	}
}

func splitEventList(value string) []string {
	var out []string
	for _, part := range strings.Split(value, ", ") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func unescapeEventData(value string) string {
	value = strings.ReplaceAll(value, `<\/droi-event-data`, `</droi-event-data`)
	value = strings.ReplaceAll(value, "``\\`", "```")
	return value
}

// ReadEventNotice reads a one-line user-only notice headed [Event "<name>"]
// or [Automation "<name>"]. Other notices return false.
func ReadEventNotice(text string) (EventNotice, bool) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	kind := EventNoticeEvent
	rest, ok := strings.CutPrefix(text, eventNoticeEvent)
	if !ok {
		rest, ok = strings.CutPrefix(text, eventNoticeAuto)
		if !ok {
			return EventNotice{}, false
		}
		kind = EventNoticeAutomation
	}
	name, tail, ok := strings.Cut(rest, `"]`)
	if !ok || strings.ContainsAny(name, "\n\r") {
		return EventNotice{}, false
	}
	if tail != "" && tail[0] != ' ' && tail[0] != '\n' && tail[0] != '\t' {
		return EventNotice{}, false
	}
	if name == "" {
		name = "automation"
	}
	return EventNotice{Kind: kind, Name: name, Summary: strings.TrimSpace(tail)}, true
}

// ParseEventSummary reads a webhook summary such as
// "codeup: acme-monorepo !29 (merged)" or "github: org/repo #12 (opened)".
func ParseEventSummary(summary string) (platform, repo string, pr int, action string, ok bool) {
	summary = strings.TrimSpace(summary)
	var rest string
	switch {
	case strings.HasPrefix(summary, "github: "):
		platform, rest = "github", summary[len("github: "):]
	case strings.HasPrefix(summary, "codeup: "):
		platform, rest = "codeup", summary[len("codeup: "):]
	default:
		return "", "", 0, "", false
	}
	if !strings.HasSuffix(rest, ")") {
		return "", "", 0, "", false
	}
	rest = strings.TrimSuffix(rest, ")")
	at := strings.LastIndex(rest, " (")
	if at <= 0 {
		return "", "", 0, "", false
	}
	action = rest[at+2:]
	if action == "" || strings.Contains(action, ")") {
		return "", "", 0, "", false
	}
	before := rest[:at]
	space := strings.LastIndexByte(before, ' ')
	if space <= 0 || space >= len(before)-1 {
		return "", "", 0, "", false
	}
	repo, token := before[:space], before[space+1:]
	if repo == "" || len(token) < 2 || (token[0] != '#' && token[0] != '!') {
		return "", "", 0, "", false
	}
	digits := token[1:]
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return "", "", 0, "", false
		}
	}
	n, err := strconv.Atoi(digits)
	if err != nil || n <= 0 {
		return "", "", 0, "", false
	}
	return platform, repo, n, action, true
}

package transcript

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droid-sdk-go/protocol"
)

// AskUserTool asks the user questions. A queued call (droid 1.1's blocking
// false; from 1.23 the session's choice) returns at once, the agent keeps
// working, and the user's answers, or their dismissal, come back as two
// messages named after the call. The receipt is user-only and saved as they arrive; no transcript
// shows it. The record is the user message the agent reads.
const (
	AskUserTool          = "AskUser"
	askUserAnswerPrefix  = "ask-user-answer:"
	askUserReceiptPrefix = "ask-user-receipt:"
)

// QueuedState is where a queued AskUser call stands.
type QueuedState uint8

const (
	NotQueued QueuedState = iota
	QueuedWaiting
	QueuedAnswered
	QueuedDismissed
	QueuedWithdrawn
	QueuedSuperseded
)

// QueuedAnswer is a question of a queued set and the user's answer to it,
// "" when the set was dismissed, withdrawn, or superseded.
type QueuedAnswer struct{ Question, Answer string }

// QueuedRecord is the record of a queued set resolved by the user or agent.
type QueuedRecord struct {
	ToolCallID string
	State      QueuedState
	Dismissed  bool
	Answers    []QueuedAnswer
}

// Resolution returns the record's resolved state. When State is zero (for
// callers constructing QueuedRecord literals with only Dismissed), it falls
// back to QueuedDismissed if Dismissed is true, otherwise QueuedAnswered.
func (r QueuedRecord) Resolution() QueuedState {
	if r.State != NotQueued {
		return r.State
	}
	if r.Dismissed {
		return QueuedDismissed
	}
	return QueuedAnswered
}

var recordHeader = regexp.MustCompile(`^(Answered|Dismissed|Superseded|Withdrawn) queued questions \(AskUser call ([^)]+)\):`)

var recordStateByHeader = map[string]QueuedState{
	"Answered":   QueuedAnswered,
	"Dismissed":  QueuedDismissed,
	"Withdrawn":  QueuedWithdrawn,
	"Superseded": QueuedSuperseded,
}

// ParseQueuedRecords reads the records in a record message's text as droid
// writes them: a header naming the call, then a `Q: ` line per question,
// each followed by an `A: ` line when answered, both JSON strings. A line
// that does not parse is skipped, as the text can come from other writers.
func ParseQueuedRecords(text string) []QueuedRecord {
	var out []QueuedRecord
	var question *string
	for _, line := range strings.Split(text, "\n") {
		if m := recordHeader.FindStringSubmatch(line); m != nil {
			st := recordStateByHeader[m[1]]
			out = append(out, QueuedRecord{ToolCallID: m[2], State: st, Dismissed: st == QueuedDismissed})
			question = nil
			continue
		}
		if len(out) == 0 {
			continue
		}
		r := &out[len(out)-1]
		switch {
		case strings.HasPrefix(line, "Q: "):
			question = nil
			if q, ok := quotedLine(line[3:]); ok {
				question = &q
				if r.Resolution() != QueuedAnswered {
					r.Answers = append(r.Answers, QueuedAnswer{Question: q})
				}
			}
		case strings.HasPrefix(line, "A: ") && r.Resolution() == QueuedAnswered && question != nil:
			if a, ok := quotedLine(line[3:]); ok {
				r.Answers = append(r.Answers, QueuedAnswer{Question: *question, Answer: a})
			}
		}
	}
	return out
}

func quotedLine(s string) (string, bool) {
	var v string
	return v, json.Unmarshal([]byte(s), &v) == nil
}

// QueuedSummary is a record block on one line, for a list of messages.
func QueuedSummary(records []QueuedRecord) string {
	var parts []string
	for _, r := range records {
		answered := r.Resolution() == QueuedAnswered
		for _, a := range r.Answers {
			if !answered {
				parts = append(parts, a.Question)
			} else {
				parts = append(parts, a.Question+" → "+a.Answer)
			}
		}
	}
	if len(parts) == 0 {
		return QueuedTitle(records)
	}
	return QueuedTitle(records) + ": " + strings.Join(parts, "; ")
}

// QueuedTitle is a record block's title: answered when any set in it was,
// otherwise matching the highest-priority terminal resolution present.
func QueuedTitle(records []QueuedRecord) string {
	has := func(target QueuedState) bool {
		for _, r := range records {
			if r.Resolution() == target {
				return true
			}
		}
		return false
	}
	switch {
	case has(QueuedAnswered):
		return l10n.L("Answered queued questions")
	case has(QueuedDismissed):
		return l10n.L("Dismissed queued questions")
	case has(QueuedWithdrawn):
		return l10n.L("Withdrawn queued questions")
	case has(QueuedSuperseded):
		return l10n.L("Superseded queued questions")
	default:
		return l10n.L("Dismissed queued questions")
	}
}

// queuedMessageKind classifies a message's role in queued AskUser resolution.
type queuedMessageKind uint8

const (
	queuedMsgNone queuedMessageKind = iota
	queuedMsgRecord
	queuedMsgReceipt
)

// parseQueuedMessage inspects a single message for queued AskUser record or
// receipt state. It returns kind == queuedMsgNone for normal messages.
func parseQueuedMessage(m *protocol.FactoryDroidMessage) (kind queuedMessageKind, call string, recs []QueuedRecord, state QueuedState) {
	if c, ok := strings.CutPrefix(m.ID, askUserAnswerPrefix); ok {
		kind, call = queuedMsgRecord, c
	} else if c, ok := strings.CutPrefix(m.ID, askUserReceiptPrefix); ok {
		kind, call = queuedMsgReceipt, c
	} else {
		return queuedMsgNone, "", nil, NotQueued
	}
	recs = ParseQueuedRecords(plainText(*m))
	state = QueuedAnswered
	if len(recs) > 0 {
		state = recs[0].Resolution()
	}
	return kind, call, recs, state
}

// queuedRecords are the record messages' records by message id, and how each
// queued call they or a receipt name was resolved, by tool use id. A receipt
// resolves its call before the record follows.
func queuedRecords(messages []protocol.FactoryDroidMessage) (map[string][]QueuedRecord, map[string]QueuedState) {
	var records map[string][]QueuedRecord
	var states map[string]QueuedState
	for i := range messages {
		m := &messages[i]
		kind, call, recs, state := parseQueuedMessage(m)
		if kind == queuedMsgNone {
			continue
		}
		if states == nil {
			records, states = map[string][]QueuedRecord{}, map[string]QueuedState{}
		}
		if len(recs) > 0 {
			for _, rec := range recs {
				if rec.ToolCallID != "" {
					states[rec.ToolCallID] = rec.Resolution()
				}
			}
			if _, ok := states[call]; !ok {
				states[call] = state
			}
		} else {
			states[call] = state
		}
		if kind == queuedMsgRecord && len(recs) > 0 {
			records[m.ID] = recs
		}
	}
	return records, states
}

func isReceipt(m protocol.FactoryDroidMessage) bool {
	return strings.HasPrefix(m.ID, askUserReceiptPrefix)
}

func plainText(m protocol.FactoryDroidMessage) string {
	var parts []string
	for _, b := range m.Content {
		if b.Type != protocol.ContentBlockTypeText {
			continue
		}
		if t, ok := decode[protocol.TextBlock](b); ok {
			parts = append(parts, t.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// queuedResultLine begins the result of an AskUser call that queued its
// questions; alreadyPendingLine, of one that repeated a pending set and names
// it. From droid 1.23 the session decides which calls queue and the result is
// the one record of it: the call's input no longer says `blocking: false`.
const queuedResultLine = "Queued. The user's answers will arrive later as a user message naming this AskUser call; keep working."

var alreadyPendingLine = regexp.MustCompile(`^Not queued again: these questions are already pending as AskUser call (\S+)\. The user's answers will arrive later as a user message; keep working\.$`)

// pendingTargetOf returns the original AskUser toolCallId referenced by a
// repeat-question tool result, or "" if the result is not an already-pending reply.
func pendingTargetOf(r *protocol.ToolResult) string {
	if r == nil || r.IsError != nil && *r.IsError {
		return ""
	}
	first, _, _ := strings.Cut(ResultText(r), "\n")
	if m := alreadyPendingLine.FindStringSubmatch(first); m != nil {
		return m[1]
	}
	return ""
}

// queuedStateOf is where call stands when it queued questions; NotQueued
// for any other call, and while a queued one has no result yet. A record or
// receipt names only a queued call, so one settles the call before its
// result arrives; a repeat stands where the set it repeats does.
func queuedStateOf(call *ToolCall, resolved map[string]QueuedState) QueuedState {
	if call.Use.Name != AskUserTool {
		return NotQueued
	}
	if s := resolved[call.Use.ID]; s != NotQueued {
		return s
	}
	if call.Result == nil || call.Result.IsError != nil && *call.Result.IsError {
		return NotQueued
	}
	first, _, _ := strings.Cut(ResultText(call.Result), "\n")
	if m := alreadyPendingLine.FindStringSubmatch(first); m != nil {
		if s := resolved[m[1]]; s != NotQueued {
			return s
		}
		return QueuedWaiting
	}
	blocking, ok := call.Input["blocking"].(bool)
	if first == queuedResultLine || ok && !blocking {
		return QueuedWaiting
	}
	return NotQueued
}

var queuedLabels = map[QueuedState]string{
	QueuedWaiting:    l10n.N("waiting for your answer"),
	QueuedAnswered:   l10n.N("answered"),
	QueuedDismissed:  l10n.N("dismissed"),
	QueuedWithdrawn:  l10n.N("withdrawn"),
	QueuedSuperseded: l10n.N("superseded"),
}

// QueuedStateLabel returns the localized label for a queued AskUser state.
func QueuedStateLabel(s QueuedState) string { return l10n.T(queuedLabels[s]) }

// queuedParts is what a queued AskUser call's row says after its name:
// where it stands, then its context.
func queuedParts(c *ToolCall) []SummaryPart {
	parts := []SummaryPart{{Value: l10n.T(queuedLabels[c.Queued])}}
	if ctx := queuedContext(c.Input); ctx != "" {
		parts = append(parts, SummaryPart{Value: firstLine(ctx, 120)})
	}
	return parts
}

// queuedContext is a queued set's explanation: the call's top-level
// `context` (droid 1.1), else its first question's, from a `[context]` line
// of the questionnaire or the `questions` shape.
func queuedContext(input map[string]any) string {
	if ctx, _ := input["context"].(string); strings.TrimSpace(ctx) != "" {
		return strings.TrimSpace(ctx)
	}
	if q, _ := input["questionnaire"].(string); q != "" {
		for _, line := range strings.Split(q, "\n") {
			if ctx, ok := strings.CutPrefix(strings.TrimSpace(line), "[context]"); ok && strings.TrimSpace(ctx) != "" {
				return strings.TrimSpace(ctx)
			}
		}
	}
	if qs, _ := input["questions"].([]any); len(qs) > 0 {
		if q, _ := qs[0].(map[string]any); q != nil {
			ctx, _ := q["context"].(string)
			return strings.TrimSpace(ctx)
		}
	}
	return ""
}

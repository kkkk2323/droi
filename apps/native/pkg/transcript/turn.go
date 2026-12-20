package transcript

import (
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"
)

// IsUserTurnStart reports whether m opens a visible user turn in the
// transcript: the user's question, a queued AskUser record, and the other
// user messages the Builder turns into a visible user Entry. User messages
// that carry only tool results, hidden or model-only messages, system
// notices, and the like do not open a turn.
func IsUserTurnStart(m protocol.FactoryDroidMessage) bool {
	if kind, _, recs, _ := parseQueuedMessage(&m); kind == queuedMsgRecord && len(recs) > 0 {
		return true
	}
	filtered := session.FilterMessagesForUI([]protocol.FactoryDroidMessage{m})
	if len(filtered) == 0 {
		return false
	}
	f := filtered[0]
	role := f.Role
	if f.Visibility == protocol.MessageVisibilityUserOnly && (role == protocol.MessageRoleSystem || role == protocol.MessageRoleUser) {
		role = protocol.MessageRoleAssistant
	}
	if role != protocol.MessageRoleUser {
		return false
	}
	if f.IsUserVisible != nil && !*f.IsUserVisible {
		return false
	}
	for _, b := range f.Content {
		switch b.Type {
		case protocol.ContentBlockTypeText:
			if t, ok := decode[protocol.TextBlock](b); ok && t.Text != "" {
				return true
			}
		case protocol.ContentBlockTypeImage:
			if im, ok := decode[protocol.ImageBlock](b); ok && im.Source.Type == "base64" {
				return true
			}
		case protocol.ContentBlockTypeThinking:
			if t, ok := decode[protocol.ThinkingBlock](b); ok && t.Thinking != "" {
				return true
			}
		case protocol.ContentBlockTypeToolUse:
			return true
		}
	}
	return false
}

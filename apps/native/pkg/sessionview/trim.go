package sessionview

import (
	"slices"

	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

// safeTrimKeep returns how many of msgs' latest messages to keep so that
// trimming never cuts a user turn: the last turn is always kept whole, at
// least recentTurns visible turns are kept, and the window extends back to
// LoadedMessageLimit messages when earlier turns allow it. A Session with no
// visible user turn is not trimmed at all.
func safeTrimKeep(msgs []protocol.FactoryDroidMessage) int {
	n := len(msgs)
	var starts []int
	for i := range msgs {
		if transcript.IsUserTurnStart(msgs[i]) {
			starts = append(starts, i)
		}
	}
	if len(starts) == 0 {
		return n
	}
	keepFrom := starts[len(starts)-1]
	turns := 1
	for j := len(starts) - 2; j >= 0; j-- {
		keepFrom = starts[j]
		turns++
		if n-keepFrom >= LoadedMessageLimit && turns >= recentTurns {
			break
		}
	}
	return n - keepFrom
}

// countUserTurns counts the visible user turns among msgs.
func countUserTurns(msgs []protocol.FactoryDroidMessage) int {
	n := 0
	for i := range msgs {
		if transcript.IsUserTurnStart(msgs[i]) {
			n++
		}
	}
	return n
}

// transcriptContextReady reports whether the loaded window already starts at
// a visible user turn and holds at least recentTurns of them.
func transcriptContextReady(msgs []protocol.FactoryDroidMessage) bool {
	if len(msgs) == 0 {
		return true
	}
	return transcript.IsUserTurnStart(msgs[0]) && countUserTurns(msgs) >= recentTurns
}

// lastUserEntryID is the id of the last visible user entry, for noticing a
// new user message that should reset the trim debounce.
func lastUserEntryID(entries []*transcript.Entry) string {
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].User {
			return entries[i].ID
		}
	}
	return ""
}

func (v *View) isLoadingNow() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.loading
}

func (v *View) autoTopUpNow() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.autoTopping
}

// topUpNeeded reports whether the loaded window starts inside a turn or has
// fewer than recentTurns visible user turns while older messages remain.
func (v *View) topUpNeeded(sess *session.Session) bool {
	if sess == nil || !sess.HasOlderMessages() {
		return false
	}
	need := false
	sess.ReadMessages(func(msgs []protocol.FactoryDroidMessage) {
		need = !transcriptContextReady(msgs)
	})
	return need
}

// maybeStartTopUp starts the top-up for this load cycle on the UI thread when
// the loaded window needs one, holding transcript building while it runs. It
// reports whether building should be held.
func (v *View) maybeStartTopUp(sess *session.Session) bool {
	v.mu.Lock()
	if v.autoTopping {
		v.mu.Unlock()
		return true
	}
	if v.contextChecked {
		v.mu.Unlock()
		return false
	}
	v.contextChecked = true
	v.mu.Unlock()
	if !v.topUpNeeded(sess) {
		return false
	}
	ctl := v.env.Controller
	if ctl == nil {
		return false
	}
	v.mu.Lock()
	v.autoTopping = true
	v.olderLoading = true
	v.olderErr = ""
	v.mu.Unlock()
	v.syncLoad()
	go v.topUpContext(ctl, sess)
	return true
}

// startTopUpIfNeeded starts a top-up from Open when the Session is already
// loaded, as after returning to a view whose Store Session stayed loaded.
func (v *View) startTopUpIfNeeded(ctl *controller.Controller, sess *session.Session) {
	if ctl == nil || !v.topUpNeeded(sess) {
		return
	}
	v.mu.Lock()
	if v.autoTopping {
		v.mu.Unlock()
		return
	}
	v.autoTopping = true
	v.olderLoading = true
	v.olderErr = ""
	v.mu.Unlock()
	v.postUI(func() {
		v.syncLoad()
		v.syncSession(false)
	})
	go v.topUpContext(ctl, sess)
}

func (v *View) topUpContext(ctl *controller.Controller, sess *session.Session) {
	v.fetchOlderContext(ctl, sess)
	v.mu.Lock()
	v.autoTopping = false
	v.olderLoading = false
	v.mu.Unlock()
	v.postUI(func() {
		v.syncLoad()
		v.syncSession(true)
	})
}

// fetchOlderContext pulls older pages until the window starts at a user turn
// with at least recentTurns turns and LoadedMessageLimit messages (or no
// older messages remain, or the page cap is reached), then prepends them in
// one Store update, trimmed to the safe turn boundary.
func (v *View) fetchOlderContext(ctl *controller.Controller, sess *session.Session) {
	cl, err := ctl.Client()
	if err != nil {
		v.setOlderErr(err)
		return
	}
	cursor, ok := sess.OlderMessagesCursor()
	if !ok {
		return
	}
	var initial []protocol.FactoryDroidMessage
	sess.ReadMessages(func(msgs []protocol.FactoryDroidMessage) {
		initial = slices.Clone(msgs)
	})
	turns := countUserTurns(initial)
	total := len(initial)
	var newest []protocol.FactoryDroidMessage // newest first, as the Daemon pages
	more := true
	pages := 0
	for pages < autoTopUpMaxPages && more && err == nil {
		pages++
		limit := float64(olderPage)
		var res *protocol.GetSessionMessagesResult
		res, err = cl.GetSessionMessages(v.env.Ctx, protocol.GetSessionMessagesParams{SessionID: v.id, Cursor: cursor, Limit: &limit})
		if err != nil {
			break
		}
		if len(res.Messages) == 0 {
			more = false
			break
		}
		newest = append(newest, res.Messages...)
		for i := range res.Messages {
			if transcript.IsUserTurnStart(res.Messages[i]) {
				turns++
			}
		}
		total += len(res.Messages)
		more = res.HasMore
		cursor = res.NextCursor
		if cursor == "" {
			cursor = res.Messages[len(res.Messages)-1].ID
		}
		if cursor == "" {
			more = false
		}
		if turns >= recentTurns && total >= LoadedMessageLimit {
			break
		}
	}
	if err != nil && len(newest) == 0 {
		v.setOlderErr(err)
		return
	}
	if err != nil {
		// What came is kept, and the next load asks again from there.
		more = true
	}
	combined := make([]protocol.FactoryDroidMessage, 0, total)
	for i := len(newest) - 1; i >= 0; i-- {
		combined = append(combined, newest[i])
	}
	combined = append(combined, initial...)
	keep := safeTrimKeep(combined)
	keepFrom := len(combined) - keep
	switch {
	case keepFrom < len(newest):
		page := combined[keepFrom:len(newest)]
		hasOlder := keepFrom > 0 || more
		ctl.Store().PrependOlderMessages(v.id, page, hasOlder)
	case keepFrom > len(newest):
		keepCount := len(combined) - keepFrom
		ctl.Store().TrimOlderMessages(v.id, keepCount)
	}
}

func (v *View) setOlderErr(err error) {
	v.mu.Lock()
	v.olderErr = err.Error()
	v.mu.Unlock()
}

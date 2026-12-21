package sessionview

import (
	"slices"
	"strings"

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
	keepFrom, turns := n, 0
	for i := n - 1; i >= 0; i-- {
		if !couldBeUserTurnStart(&msgs[i]) || !transcript.IsUserTurnStartAt(msgs, i) {
			continue
		}
		keepFrom = i
		turns++
		if n-keepFrom >= LoadedMessageLimit && turns >= recentTurns {
			break
		}
	}
	if turns == 0 {
		return n
	}
	return n - keepFrom
}

// countUserTurns counts the visible user turns among msgs.
func countUserTurns(msgs []protocol.FactoryDroidMessage) int {
	n := 0
	for i := range msgs {
		if couldBeUserTurnStart(&msgs[i]) && transcript.IsUserTurnStartAt(msgs, i) {
			n++
		}
	}
	return n
}

// couldBeUserTurnStart filters out messages that cannot open a visible user
// turn without calling transcript.IsUserTurnStartAt, whose UI filtering
// copies each message. A queued AskUser record also opens a turn; the Daemon
// writes it as a user message, and its ID is checked here for any other role.
func couldBeUserTurnStart(m *protocol.FactoryDroidMessage) bool {
	return m.Role == protocol.MessageRoleUser || strings.HasPrefix(m.ID, "ask-user-answer:")
}

// transcriptContextReady reports whether the loaded window already starts at
// a visible user turn and holds at least recentTurns of them.
func transcriptContextReady(msgs []protocol.FactoryDroidMessage) bool {
	if len(msgs) == 0 {
		return true
	}
	return transcript.IsUserTurnStartAt(msgs, 0) && countUserTurns(msgs) >= recentTurns
}

// trimWindowReady reports whether the window safeTrimKeep would keep from
// msgs starts at a real user turn, holds at least recentTurns turns and
// LoadedMessageLimit messages. Auto top-up stops on this retained window, not
// on the length of everything fetched so far.
func trimWindowReady(msgs []protocol.FactoryDroidMessage) bool {
	if len(msgs) == 0 {
		return true
	}
	keep := safeTrimKeep(msgs)
	keepFrom := len(msgs) - keep
	if keepFrom < 0 || keepFrom >= len(msgs) || keep < LoadedMessageLimit || !transcript.IsUserTurnStartAt(msgs, keepFrom) {
		return false
	}
	return countUserTurns(msgs[keepFrom:]) >= recentTurns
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
		v.releaseIfPending()
	})
}

type fetchOlderPage func(cursor string) (*protocol.GetSessionMessagesResult, error)

// fetchOlderContext pulls older pages until the retained window starts at a
// user turn with at least recentTurns turns and LoadedMessageLimit messages
// (or no older messages remain, or the page cap is reached), then prepends
// them in one Store update, trimmed to the safe turn boundary.
func (v *View) fetchOlderContext(ctl *controller.Controller, sess *session.Session) {
	if v.fetchOlderPage != nil {
		v.fetchOlderContextWith(ctl.Store(), sess, v.topUpPages, v.fetchOlderPage)
		return
	}
	cl, err := ctl.Client()
	if err != nil {
		v.setOlderErr(err)
		return
	}
	fetch := func(cursor string) (*protocol.GetSessionMessagesResult, error) {
		limit := float64(olderPage)
		return cl.GetSessionMessages(v.env.Ctx, protocol.GetSessionMessagesParams{SessionID: v.id, Cursor: cursor, Limit: &limit})
	}
	v.fetchOlderContextWith(ctl.Store(), sess, v.topUpPages, fetch)
}

func olderFirst(newest, initial []protocol.FactoryDroidMessage) []protocol.FactoryDroidMessage {
	combined := make([]protocol.FactoryDroidMessage, 0, len(newest)+len(initial))
	for i := len(newest) - 1; i >= 0; i-- {
		combined = append(combined, newest[i])
	}
	return append(combined, initial...)
}

func (v *View) fetchOlderContextWith(store *session.Store, sess *session.Session, maxPages int, fetch fetchOlderPage) {
	if store == nil || sess == nil || fetch == nil {
		return
	}
	if maxPages <= 0 {
		maxPages = autoTopUpMaxPages
	}
	cursor, ok := sess.OlderMessagesCursor()
	if !ok {
		return
	}
	var initial []protocol.FactoryDroidMessage
	sess.ReadMessages(func(msgs []protocol.FactoryDroidMessage) {
		initial = slices.Clone(msgs)
	})
	var newest []protocol.FactoryDroidMessage // newest first, as the Daemon pages
	more := true
	pages := 0
	var combined []protocol.FactoryDroidMessage
	var err error
	for pages < maxPages && more {
		pages++
		var res *protocol.GetSessionMessagesResult
		res, err = fetch(cursor)
		if err != nil {
			break
		}
		if len(res.Messages) == 0 {
			more = false
			break
		}
		newest = append(newest, res.Messages...)
		more = res.HasMore
		cursor = res.NextCursor
		if cursor == "" {
			cursor = res.Messages[len(res.Messages)-1].ID
		}
		if cursor == "" {
			more = false
		}
		combined = olderFirst(newest, initial)
		if trimWindowReady(combined) {
			break
		}
	}
	if combined == nil {
		combined = olderFirst(newest, initial)
	}
	if err != nil && len(newest) == 0 {
		v.setOlderErr(err)
		return
	}
	if err != nil {
		// What came is kept, and the next load asks again from there.
		more = true
	}
	ready := trimWindowReady(combined)
	if !ready && more {
		if err != nil {
			// Keep the partial pages without trimming below the boundary;
			// the next load continues from them.
			page := combined[:len(newest)]
			if len(page) > 0 {
				store.PrependOlderMessages(v.id, page, true)
			}
			return
		}
		// Reached the page cap without finding a turn boundary: leave the
		// current window alone so older messages and the Load previous
		// messages entry stay available instead of loading 10,000 rows.
		return
	}
	keep := safeTrimKeep(combined)
	keepFrom := len(combined) - keep
	if keepFrom < len(newest) {
		page := combined[keepFrom:len(newest)]
		hasOlder := keepFrom > 0 || more
		store.PrependOlderMessages(v.id, page, hasOlder)
	}
	// The Store may have gained streamed messages while the pages were in
	// flight: trim only against the Store's current snapshot, never against
	// the pre-fetch window's count.
	v.trimTopUpStore(store)
}

func (v *View) trimTopUpStore(store *session.Store) {
	sess := store.Session(v.id)
	if sess == nil {
		return
	}
	var current []protocol.FactoryDroidMessage
	sess.ReadMessages(func(msgs []protocol.FactoryDroidMessage) {
		current = slices.Clone(msgs)
	})
	if len(current) == 0 {
		return
	}
	keep := safeTrimKeep(current)
	if keep < len(current) {
		store.TrimOlderMessages(v.id, keep)
	}
}

func (v *View) setOlderErr(err error) {
	v.mu.Lock()
	v.olderErr = err.Error()
	v.mu.Unlock()
}

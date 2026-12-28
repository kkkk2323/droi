package sessionview

import (
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/kkkk2323/droi/apps/native/pkg/jsonrender"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/pasted"
	"github.com/kkkk2323/droi/apps/native/pkg/subagents"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

// The transcript's list mounts only the rows in view, so an entry is cut
// into rows of its own: a turn of dozens of tool calls would otherwise be
// one row. Each row keeps the room the entry's flow would put above it,
// so the cut does not show.

type rowKind uint8

const (
	rowUser rowKind = iota
	rowBlock
	rowCall
	// rowActivitySummary is a folded turn's Thinking State.
	rowActivitySummary
	rowTurnEnd
	// rowLead and rowActivity are the list's fixed leading and trailing rows.
	rowLead
	rowActivity
)

// rowSlot is the stable identity handed to ui.List for one transcript row.
// Unchanged rows keep the exact same *rowSlot pointer across updates so
// ui.List never remounts or remeasures them; changing rows update data in place.
type rowSlot struct {
	key       string
	kind      rowKind
	blockKind transcript.BlockKind
	data      *ui.Signal[transcriptRow]
}

const noBlockKind transcript.BlockKind = 255

func rowBlockKind(r transcriptRow) transcript.BlockKind {
	if r.kind == rowBlock && r.block >= 0 && r.e != nil && r.block < len(r.e.Blocks) {
		return r.e.Blocks[r.block].Kind
	}
	return noBlockKind
}

type transcriptRow struct {
	kind  rowKind
	key   string
	e     *transcript.Entry
	block int
	call  *transcript.ToolCall
	// top and bottom are the room above and below the row, in px.
	top, bottom float32
	// activity holds a rowActivitySummary's data.
	activity *activityGroup
	// streaming: the entry streams and this is its last text.
	streaming bool
	end       transcript.TurnEnd
	// turn: a turn end's entries, from the user's message on, for Copy.
	turn []*transcript.Entry
	// reply: a turn end's visible final reply, the only text Copy reply copies.
	reply string
}

func entryIsError(e *transcript.Entry) bool { return e != nil && e.IsError }

// isRealUser is a user entry that starts a turn, not a background wake that
// joins the turn already under way.
func isRealUser(e *transcript.Entry) bool {
	return e != nil && e.User && !transcript.IsWake(e)
}

func toolCallActiveEnd(c *transcript.ToolCall) float64 {
	if c == nil {
		return 0
	}
	end := max(c.StartedAt, c.EndedAt)
	for _, nested := range c.Nested {
		if t := toolCallActiveEnd(nested); t > end {
			end = t
		}
	}
	return end
}

// entryActiveEnd is the last moment an entry's work was active, for measuring
// the idle gap a Wake leaves before the turn resumes.
func entryActiveEnd(e *transcript.Entry) float64 {
	if e == nil {
		return 0
	}
	end := e.CreatedAt
	for _, b := range e.Blocks {
		if b.CreatedAt > end {
			end = b.CreatedAt
		}
		if b.DurationMs != nil && *b.DurationMs > 0 && b.CreatedAt > 0 {
			if t := b.CreatedAt + *b.DurationMs; t > end {
				end = t
			}
		}
		if t := toolCallActiveEnd(b.Call); t > end {
			end = t
		}
		for _, c := range b.Calls {
			if t := toolCallActiveEnd(c); t > end {
				end = t
			}
		}
	}
	return end
}

func sameBlockData(a, b transcript.Block) bool {
	if a.Kind != b.Kind || a.ID != b.ID || a.Text != b.Text || a.Streaming != b.Streaming || a.Notice != b.Notice || a.CreatedAt != b.CreatedAt ||
		a.DurationMs != b.DurationMs || a.Call != b.Call || a.Image != b.Image {
		return false
	}
	if a.Kind == transcript.Wake || b.Kind == transcript.Wake {
		return a.Kind == b.Kind && sameWakeBlockData(a, b)
	}
	if !slices.Equal(a.Calls, b.Calls) {
		return false
	}
	if len(a.Records) != len(b.Records) || len(a.Notices) != len(b.Notices) {
		return false
	}
	return len(a.Records) == 0 && len(a.Notices) == 0
}

func sameTranscriptRow(a, b transcriptRow) bool {
	if a.kind != b.kind || a.key != b.key || a.block != b.block || a.call != b.call ||
		a.top != b.top || a.bottom != b.bottom || a.reply != b.reply ||
		!sameActivityGroup(a.activity, b.activity) ||
		a.streaming != b.streaming || a.end != b.end {
		return false
	}
	if a.e != b.e {
		switch a.kind {
		case rowActivitySummary:
			// A summary row draws from its activity group; its entry is only
			// the anchor rowOf and ReadingEntry read from the row cache.
		case rowCall:
			// Call rows render from r.call and only read r.e.IsError for
			// text color.
			if entryIsError(a.e) != entryIsError(b.e) {
				return false
			}
		case rowBlock:
			if a.e == nil || b.e == nil || a.e.ID != b.e.ID || a.e.IsError != b.e.IsError {
				return false
			}
			if a.block >= 0 {
				if a.block >= len(a.e.Blocks) || a.block >= len(b.e.Blocks) ||
					!sameBlockData(a.e.Blocks[a.block], b.e.Blocks[b.block]) {
					return false
				}
			}
		default:
			return false
		}
	}
	if len(a.turn) != len(b.turn) {
		return false
	}
	if len(a.turn) > 0 && (a.turn[0] != b.turn[0] || a.turn[len(a.turn)-1] != b.turn[len(b.turn)-1]) {
		return false
	}
	return true
}

// rowCache keeps the transcript's rows across updates. An entry's rows depend
// only on it, the next entry (whether its turn ends there), the turn before it,
// whether the Session runs and which entry streams, so a change cuts again only
// from the entry before the first one that changed.
type rowCache struct {
	entries     []*transcript.Entry
	streamingID string
	// streamingAt is the index of the entry that streamed, -1 for none.
	streamingAt int
	running     bool
	// waiting is whether the Daemon waited on the user when the rows were cut.
	waiting bool
	// gen is View.rowsGen the rows were cut at: a fold opened or closed.
	gen  uint64
	rows []transcriptRow
	// starts[i] is the first row of entries[i] and turns[i] the turn's
	// state before it, to go on cutting from there.
	starts []int
	turns  []turnState
}

// turnState is where the entries cut so far left the turn.
type turnState struct {
	// first is the index of the turn's user entry, for a turn end's Copy.
	first int
	// startedAt is when the turn's first user entry since the last turn
	// end came, as TurnEnds reads it.
	startedAt float64
	hasStart  bool
	// lastActiveEnd is the last moment before a Wake when work was active.
	lastActiveEnd float64
}

// cachedRows are the transcript's rows for entries, cut again only from
// where they changed since the last call.
func (v *View) cachedRows(entries []*transcript.Entry, streamingID string, running bool) []transcriptRow {
	return v.cutRows(&v.rowCache, entries, streamingID, running)
}

// cutRows brings rc's rows up to date with entries and returns them, in px
// before Kit.Px. A zero rowCache cuts every entry.
func (v *View) cutRows(rc *rowCache, entries []*transcript.Entry, streamingID string, running bool) []transcriptRow {
	rows, _, _, _ := v.cutRowsIncremental(rc, entries, -1, true, streamingID, running)
	return rows
}

// cutRowsIncremental updates rc's rows in O(len(entries)-dirtyFrom) time when
// dirtyFrom >= 0 is supplied by transcript.Builder.BuildWithNoticesDelta. The
// last result is whether only the streaming tail text was updated.
func (v *View) cutRowsIncremental(rc *rowCache, entries []*transcript.Entry, dirtyFrom int, entriesChanged bool, streamingID string, running bool) ([]transcriptRow, int, bool, bool) {
	waiting := v.promptsWaiting()
	if rows, rowDirtyFrom, ok := v.cutTailText(rc, entries, dirtyFrom, entriesChanged, streamingID, running, waiting); ok {
		return rows, rowDirtyFrom, true, true
	}
	from := 0
	if rc.gen == v.rowsGen && len(rc.starts) == len(rc.entries) {
		n := min(len(rc.entries), len(entries))
		switch {
		case !entriesChanged && len(rc.entries) == len(entries):
			from = n
		case dirtyFrom >= 0:
			from = min(dirtyFrom, n)
		default:
			from = n
			for i := range n {
				if rc.entries[i] != entries[i] {
					from = i
					break
				}
			}
		}
		if from < len(rc.entries) || len(entries) != len(rc.entries) || streamingID != rc.streamingID || running != rc.running || waiting != rc.waiting {
			// The entry before a change may end its turn there or no longer,
			// and the last one ends it while nothing runs.
			from = max(0, min(from, len(rc.entries))-1)
		}
		if streamingID != rc.streamingID && rc.streamingAt >= 0 {
			from = min(from, rc.streamingAt)
		}
		if from == len(entries) && from == len(rc.entries) {
			rc.waiting = waiting
			return rc.rows, len(rc.rows), false, false
		}
		if from > 0 && from < len(rc.turns) && (from >= len(entries) || !isRealUser(entries[from])) {
			from = rc.turns[from].first
		}
	}
	var st turnState
	rowDirtyFrom := 0
	prevRows := rc.rows
	if from < len(rc.starts) {
		st = rc.turns[from]
		rowDirtyFrom = rc.starts[from]
		rc.rows = rc.rows[:rowDirtyFrom]
		rc.starts, rc.turns = rc.starts[:from], rc.turns[:from]
	} else {
		from = 0
		rowDirtyFrom = 0
		rc.rows, rc.starts, rc.turns = rc.rows[:0], rc.starts[:0], rc.turns[:0]
		rc.streamingAt = -1
	}
	if rc.streamingAt >= from {
		rc.streamingAt = -1
	}
	rows := rc.rows
	if cap(rows) == len(rows) && len(entries) > from {
		rows = slices.Grow(rows, 64)
	}
	failedJobs := v.failedBackgroundJobs()
	var bgFailed map[string]bool
	if len(failedJobs) > 0 {
		bgFailed = map[string]bool{}
		v.collectFailedBackgroundIDs(rows, failedJobs, bgFailed)
	}
	turnRowStart := len(rows)
	for i := from; i < len(entries); i++ {
		e := entries[i]
		if e.ID == streamingID {
			rc.streamingAt = i
		}
		if isRealUser(e) {
			if turnRowStart < len(rows) {
				rows = v.foldActivityTurn(rows, turnRowStart, streamingID, st.startedAt, false, false, waiting, failedJobs, bgFailed)
			}
			rc.starts = append(rc.starts, len(rows))
			rc.turns = append(rc.turns, st)
			st.startedAt, st.hasStart = e.CreatedAt, true
			st.lastActiveEnd = entryActiveEnd(e)
			st.first = i
			rows = append(rows, transcriptRow{kind: rowUser, key: e.ID, e: e})
			turnRowStart = len(rows)
			continue
		}
		rc.starts = append(rc.starts, len(rows))
		rc.turns = append(rc.turns, st)
		wake := transcript.IsWake(e)
		if wake {
			if st.hasStart {
				if gap := e.CreatedAt - st.lastActiveEnd; st.lastActiveEnd > 0 && gap > 0 {
					st.startedAt += gap
				}
			} else {
				st.startedAt, st.hasStart = e.CreatedAt, true
			}
			if e.CreatedAt > st.lastActiveEnd {
				st.lastActiveEnd = e.CreatedAt
			}
		}
		replied := len(e.Blocks) > 0 && e.Blocks[len(e.Blocks)-1].Kind == transcript.Text
		closes := !running
		if i+1 < len(entries) {
			closes = entries[i+1].User && replied
		}
		var end transcript.TurnEnd
		if closes {
			end = transcript.TurnEnd{EndedAt: e.CreatedAt, StartedAt: st.startedAt, HasStart: st.hasStart}
			st.hasStart = false
		}
		rows = v.cutEntry(rows, prevRows, entries, i, st.first, streamingID, end, closes)
		if !wake {
			if activeEnd := entryActiveEnd(e); activeEnd > st.lastActiveEnd {
				st.lastActiveEnd = activeEnd
			}
		}
	}
	if turnRowStart < len(rows) {
		rows = v.foldActivityTurn(rows, turnRowStart, streamingID, st.startedAt, running, true, waiting, failedJobs, bgFailed)
	}
	rc.rows, rc.entries, rc.streamingID, rc.running, rc.waiting, rc.gen = rows, entries, streamingID, running, waiting, v.rowsGen
	return rows, rowDirtyFrom, true, false
}

// cutTailText updates only the streaming final text row when a delta grew
// the last text block of the last entry and nothing else in the turn
// changed, so the fold of the turn's process and its Thinking State stay
// untouched. It reports whether it handled the update.
func (v *View) cutTailText(rc *rowCache, entries []*transcript.Entry, dirtyFrom int, entriesChanged bool, streamingID string, running, waiting bool) ([]transcriptRow, int, bool) {
	if !entriesChanged || streamingID == "" || !running || waiting ||
		rc.gen != v.rowsGen || rc.streamingID != streamingID || rc.running != running || rc.waiting != waiting ||
		len(rc.starts) != len(rc.entries) || len(rc.entries) != len(entries) || len(entries) == 0 {
		return nil, 0, false
	}
	last := len(entries) - 1
	old, cur := rc.entries[last], entries[last]
	if old == cur || old == nil || cur == nil || old.ID == "" || old.ID != cur.ID || old.ID != streamingID ||
		old.User || cur.User || old.IsError != cur.IsError {
		return nil, 0, false
	}
	if dirtyFrom != last {
		for i := 0; i < last; i++ {
			if rc.entries[i] != entries[i] {
				return nil, 0, false
			}
		}
	}
	nb := len(cur.Blocks)
	if nb == 0 || len(old.Blocks) != nb {
		return nil, 0, false
	}
	lastB := nb - 1
	ob, cb := old.Blocks[lastB], cur.Blocks[lastB]
	if ob.Kind != transcript.Text || cb.Kind != transcript.Text || ob.Notice || cb.Notice ||
		ob.ID != cb.ID || ob.CreatedAt != cb.CreatedAt || ob.DurationMs != cb.DurationMs ||
		ob.Call != cb.Call || !slices.Equal(ob.Calls, cb.Calls) || ob.Image != cb.Image {
		return nil, 0, false
	}
	if strings.TrimSpace(cb.Text) == "" {
		return nil, 0, false
	}
	for i := 0; i < lastB; i++ {
		if !sameBlockData(old.Blocks[i], cur.Blocks[i]) {
			return nil, 0, false
		}
	}
	start := rc.starts[last]
	if start < 0 || start > len(rc.rows) {
		return nil, 0, false
	}
	idx := -1
	for i := start; i < len(rc.rows); i++ {
		r := &rc.rows[i]
		if r.kind == rowBlock && r.e != nil && r.e.ID == old.ID && r.block == lastB {
			if idx >= 0 {
				return nil, 0, false
			}
			idx = i
		}
	}
	if idx < 0 {
		return nil, 0, false
	}
	for i := idx + 1; i < len(rc.rows); i++ {
		if r := &rc.rows[i]; r.e != nil && r.e.ID == old.ID {
			return nil, 0, false
		}
	}
	// Earlier blocks of the streaming entry may be body rows or rows folded
	// into a Thinking State; every row of the entry follows the new entry
	// pointer so rowOf and ReadingEntry still name its first row.
	for i := start; i < len(rc.rows); i++ {
		r := &rc.rows[i]
		if r.e == old {
			r.e = cur
		} else if r.e != nil && r.e.ID == old.ID {
			return nil, 0, false
		}
	}
	for i := range rc.rows {
		if g := rc.rows[i].activity; g != nil {
			replaceActivityEntry(g, old, cur)
		}
	}
	rc.rows[idx].streaming = true
	rc.entries = entries
	rc.waiting = waiting
	return rc.rows, start, true
}

// cutEntry appends the rows of the assistant's entries[i] to rows; turnStart
// is the index of its turn's user entry, end its turn's end if it closes one.
// prevRows holds the previous cut's rows (possibly aliasing rows' backing array
// at indices >= len(rows)) so unchanged row keys are reused without allocating.
func (v *View) cutEntry(rows, prevRows []transcriptRow, entries []*transcript.Entry, i, turnStart int, streamingID string, end transcript.TurnEnd, closes bool) []transcriptRow {
	e := entries[i]
	start := len(rows)
	pending, started := float32(0), false
	add := func(r transcriptRow, top, bottom float32) {
		if started {
			r.top = max(pending, top)
		} else {
			r.top = top
		}
		r.e = e
		rows = append(rows, r)
		started, pending = true, bottom
	}
	for bi, b := range e.Blocks {
		var key string
		blockKey := func() string {
			if key == "" {
				key = e.ID + "/" + strconv.Itoa(bi)
			}
			return key
		}
		if pos := len(rows); pos < len(prevRows) {
			old := &prevRows[pos]
			if old.block == bi && old.e != nil && old.e.ID == e.ID && b.Kind != transcript.Tools && old.kind == rowBlock {
				key = old.key
			}
		}
		switch b.Kind {
		case transcript.Text:
			last := e.ID == streamingID && bi == len(e.Blocks)-1
			add(transcriptRow{kind: rowBlock, key: blockKey(), block: bi, streaming: last}, 8, 8)
		case transcript.Wake:
			add(transcriptRow{kind: rowBlock, key: e.ID, block: bi}, 8, 8)
		case transcript.Tools:
			// Every call becomes a row for foldActivityTurn to collect into the
			// turn's one Thinking State; a Script's nested calls render from the
			// call itself, so no nested rows are built for them.
			for j, call := range b.Calls {
				callKey := ""
				if pos := len(rows); pos < len(prevRows) {
					old := &prevRows[pos]
					if old.kind == rowCall && old.block == bi && old.e != nil && old.e.ID == e.ID && old.call != nil && old.call.Use.ID == call.Use.ID {
						callKey = old.key
					}
				}
				if callKey == "" {
					callKey = blockKey() + "/" + call.Use.ID
				}
				r := transcriptRow{kind: rowCall, key: callKey, e: e, block: bi, call: call}
				if j == 0 {
					add(r, 8, 8)
				} else {
					rows = append(rows, r)
				}
			}
		default:
			add(transcriptRow{kind: rowBlock, key: blockKey(), block: bi}, 8, 8)
		}
	}
	if closes && end.EndedAt > 0 {
		endKey := ""
		if pos := len(rows); pos < len(prevRows) {
			old := &prevRows[pos]
			if old.kind == rowTurnEnd && old.e != nil && old.e.ID == e.ID {
				endKey = old.key
			}
		}
		if endKey == "" {
			endKey = e.ID + "/end"
		}
		add(transcriptRow{kind: rowTurnEnd, key: endKey, end: end, turn: entries[turnStart : i+1]}, 8, 0)
	}
	if len(rows) == start {
		rows = append(rows, transcriptRow{kind: rowBlock, key: e.ID, e: e, block: -1})
		pending = 0
	}
	rows[start].top += 12
	rows[len(rows)-1].bottom = pending + 12
	return rows
}

// row mounts one retained transcript row for slot. It runs ONCE per mounted
// row; subsequent updates to the row flow through slot.data.
func (v *View) row(slot *rowSlot) {
	k, t := v.look()
	if slot.kind == rowUser {
		v.userEntry(slot)
		return
	}
	col := v.column().Style(
		s.Padding(func() s.Edges {
			r := slot.data.Get()
			return s.Edges{Top: k.Px(r.top), Right: k.Px(24), Bottom: k.Px(r.bottom), Left: k.Px(24)}
		}),
		s.TextColor(func() s.Color {
			r := slot.data.Get()
			if r.e != nil && r.e.IsError {
				return t.DestructiveForeground
			}
			return t.Foreground
		}),
	)
	if slot.kind != rowCall && slot.kind != rowActivitySummary {
		col.Role(ui.RoleGroup).Label(l10n.L("Assistant"))
	}
	prNotice, isPRNotice := transcript.PRNotice{}, false
	if slot.kind == rowBlock && slot.blockKind == transcript.Text {
		if r := slot.data.Peek(); r.block >= 0 && r.e != nil && r.block < len(r.e.Blocks) {
			if b := r.e.Blocks[r.block]; b.Notice {
				prNotice, isPRNotice = transcript.ReadPRNotice(b.Text)
			}
		}
	}
	if slot.kind == rowBlock && slot.blockKind == transcript.Text && !isPRNotice {
		c := ui.Current()
		col.ContextMenu(func(m *ui.Menu) {
			r := slot.data.Peek()
			if r.block < 0 || r.e == nil || r.block >= len(r.e.Blocks) {
				return
			}
			text := r.e.Blocks[r.block].Text
			selected := func() string {
				if parts := col.SelectedTexts(); len(parts) > 0 {
					if md := markdown.CopyMarkdown(parts); md != "" {
						return md
					}
				}
				return jsonrender.StripVisualizationTags(text)
			}
			m.EditItems()
			m.Separator()
			m.Item(l10n.L("Copy as Markdown")).OnClick(func() {
				c.WriteClipboard(selected())
				c.Toast(l10n.L("Copied as Markdown"))
			})
			m.Item(l10n.L("Quote in message")).OnClick(func() {
				v.quote(selected())
			})
		}).Selectable().CopyData(markdown.CopyData)
	}
	draw := func() {
		switch slot.kind {
		case rowActivitySummary:
			v.activitySummaryRow(slot)
		case rowTurnEnd:
			v.turnEndRow(slot)
		case rowCall:
			v.callSlotRow(slot)
		case rowBlock:
			switch slot.blockKind {
			case transcript.Text:
				if isPRNotice {
					v.prNoticeRow(prNotice)
					return
				}
				init := slot.data.Peek()
				mdStyle := mdReply
				if init.e != nil && init.e.IsError {
					mdStyle = mdError
				}
				v.replyRow(slot, mdStyle)
				ui.Show(func() bool { return slot.data.Get().streaming }, func() {
					cursor := ui.Box().Label(l10n.L("Assistant is typing")).Style(
						s.Width(k.Px(8)), s.Height(k.Px(16)), s.MarginLeft(k.Px(2)),
					)
					kit.Pulse(cursor, k.Px(2), func(w float32) s.Color { return t.Foreground.Alpha(0.6 * (0.5 + 0.5*w)) })
				})
			case transcript.Picture:
				init := slot.data.Peek()
				if init.block >= 0 && init.e != nil && init.block < len(init.e.Blocks) {
					b := init.e.Blocks[init.block]
					v.picture(b.ID, b.Image, 288, l10n.L("Image from Droid"))
				}
			case transcript.Thinking:
				v.thinking(slot)
			case transcript.Subagent:
				v.subagentCard(slot)
			case transcript.Spec:
				v.specCard(slot)
			}
		}
	}
	col.Children(draw)
}

// prNoticeRow draws a pull request merged or closed notice as a muted
// system line: an icon, the pull request and its title as plain text, and a
// click that opens the pull request in the browser.
func (v *View) prNoticeRow(n transcript.PRNotice) {
	k, t := v.look()
	prefix := "!"
	icon := "cloud"
	switch n.Provider {
	case "github":
		prefix, icon = "#", "git-branch"
	case "gitlab":
		prefix, icon = "!", "git-fork"
	case "codeup":
		prefix, icon = "!", "cloud"
	default:
		icon = "globe"
	}
	num := prefix + strconv.Itoa(n.Number)
	state := l10n.L("Closed")
	if n.State == "merged" {
		state = l10n.L("Merged")
	}
	text := num + " " + state
	if n.Title != "" {
		text += " · " + n.Title
	}
	label := l10n.L("Pull request %s, %s", num, state)
	if n.Title != "" {
		label += ", " + n.Title
	}
	b := ui.ButtonBase().Role(ui.RoleLink).Label(label).Tooltip(label).Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.AlignSelf(s.Start),
		s.Gap(k.Px(6)), s.Padding(k.Px(2), k.Px(4)), s.Radius(k.Px(6)),
		s.Cursor(s.CursorPointer), s.TextColor(t.MutedForeground),
		s.Hover(s.TextColor(t.Foreground), s.Background(t.Muted)),
	).OnClick(func() {
		if n.URL != "" {
			v.md.OnLink(n.URL)
		}
	})
	b.Children(func() {
		k.Icon(icon, 14, t.MutedForeground)
		kit.TextOf(k, func() string { return text }, 12, 16)
	})
}

func (v *View) turnEndRow(slot *rowSlot) {
	k, t := v.look()
	c := ui.Current()
	replyText := ui.NewMemo(func() string {
		r := slot.data.Get()
		if r.reply != "" {
			return r.reply
		}
		return transcript.ReplyText(r.turn)
	})
	ui.Row().Style(s.Gap(k.Px(4)), s.Align(s.Center)).Children(func() {
		ui.Show(func() bool { return replyText.Get() != "" }, func() {
			// The negative margins keep the row as tall as its text and
			// the icon in line with the reply's left edge.
			b := ui.ButtonBase().Label(l10n.L("Copy reply")).Tooltip(l10n.L("Copy reply")).Style(
				s.Width(k.Px(24)), s.Height(k.Px(24)),
				s.Margin(-k.Px(4), 0, -k.Px(4), -k.Px(5)),
				s.Radius(k.Px(6)), s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.TextColor(t.MutedForeground),
				s.Hover(s.Background(t.Muted), s.TextColor(t.Foreground)),
			).OnClick(func() {
				if txt := replyText.Peek(); txt != "" {
					c.WriteClipboard(txt)
					c.Toast(l10n.L("Copied the reply"))
				}
			})
			b.Children(func() { k.Icon("copy", 14, s.Color{}) })
		})
		kit.TextOf(k, func() string {
			return transcript.FormatTurnEnd(slot.data.Get().end, v.env.Now())
		}, 12, 16).Style(s.TextColor(t.MutedForeground))
	})
}

func (v *View) callSlotRow(slot *rowSlot) {
	init := slot.data.Peek()
	if init.call != nil && init.call.Nested != nil {
		v.scriptGroup(slot)
		return
	}
	v.toolRow(slot)
}

// foldActivityTurn folds the execution process of one turn into a single
// Thinking State row: thinking, intermediate commentary, tools, Scripts,
// Script wait polls, Workstream actions, background wakes and metadata all
// become steps of one flat timeline. Only the final reply text, rich cards
// (Task, Spec, pictures), notices and the turn end stay outside.
func (v *View) foldActivityTurn(rows []transcriptRow, start int, streamingID string, turnStartedAt float64, running, lastTurn, waiting bool, failedJobs map[string]transcript.Job, bgFailed map[string]bool) []transcriptRow {
	turn := slices.Clone(rows[start:])
	out := rows[:start]
	knownRuns := activityKnownScriptRuns(rows)
	doneRuns := map[string]bool{}
	if len(failedJobs) > 0 {
		v.collectFailedBackgroundIDs(turn, failedJobs, bgFailed)
	}
	for _, r := range turn {
		if r.kind == rowCall && r.call != nil && transcript.IsWaitTool(r.call.Use.Name) && r.call.Result != nil {
			if runID, nested, ok := activityScriptWaitTarget(r.call, knownRuns); ok && !nested {
				if run := v.scriptRun(r.call); activityWaitTerminal(r.call, run) && runID != "" {
					doneRuns[runID] = true
				}
			}
		}
	}
	type segment struct {
		items  []activityItem
		anchor string
	}
	type piece struct {
		seg *segment
		row *transcriptRow
		// body: a visible non-notice assistant text block.
		body bool
		text string
	}
	var pieces []piece
	var segments []*segment
	var cur *segment
	flush := func() { cur = nil }
	addItem := func(kind activityItemKind, r transcriptRow, call *transcript.ToolCall) {
		if cur == nil {
			cur = &segment{anchor: r.key}
			segments = append(segments, cur)
			pieces = append(pieces, piece{seg: cur})
		}
		it := activityItem{kind: kind, e: r.e, block: r.block, call: call, key: r.key}
		it.startedAt, it.endedAt = activityItemSpan(&it)
		cur.items = append(cur.items, it)
	}
	for i := range turn {
		r := turn[i]
		switch {
		case r.kind == rowBlock && r.block >= 0 && r.e != nil && r.block < len(r.e.Blocks) && r.e.Blocks[r.block].Kind == transcript.Thinking:
			addItem(actThinking, r, nil)
		case r.kind == rowBlock && r.block >= 0 && r.e != nil && r.block < len(r.e.Blocks) && r.e.Blocks[r.block].Kind == transcript.Wake:
			addItem(actWake, r, nil)
		case r.kind == rowBlock && r.block >= 0 && r.e != nil && r.block < len(r.e.Blocks) && r.e.Blocks[r.block].Kind == transcript.Text:
			b := r.e.Blocks[r.block]
			text := strings.TrimSpace(b.Text)
			switch {
			case b.Notice:
				// A user-only system notice (model change, compaction record)
				// stays outside the process and never stretches its duration.
				flush()
				rr := r
				pieces = append(pieces, piece{row: &rr})
			case text == "":
				// A blank text block is skipped: it neither renders nor
				// splits the process around it.
			default:
				flush()
				rr := r
				pieces = append(pieces, piece{row: &rr, body: true, text: text})
			}
		case r.kind == rowCall && r.call != nil && subagents.TaskTarget(r.call) != "" && !activityWaitScriptCall(r.call, knownRuns):
			// A non-Script WaitFor or TaskOutput/TaskStop about a subagent
			// stays a row of its own: it opens the subagent's Session.
			flush()
			rr := r
			pieces = append(pieces, piece{row: &rr})
		case r.kind == rowCall && r.call != nil:
			addItem(activityItemKindOf(r.call, knownRuns), r, r.call)
		default:
			flush()
			rr := r
			pieces = append(pieces, piece{row: &rr})
		}
	}
	flush()

	lastSeg := -1
	if len(segments) > 0 {
		lastSeg = len(segments) - 1
	}
	segIndex := func(s *segment) int {
		for i, seg := range segments {
			if seg == s {
				return i
			}
		}
		return -1
	}
	bodyAfter := func(at int) bool {
		for i := at + 1; i < len(pieces); i++ {
			if pieces[i].body {
				return true
			}
		}
		return false
	}
	lastSummary := -1
	var turnBodies []string
	for pi := range pieces {
		p := &pieces[pi]
		if p.seg != nil {
			items := p.seg.items
			idx := segIndex(p.seg)
			state := activityRunState{active: running, atTail: lastTurn, waiting: waiting, doneRuns: doneRuns, bgFailed: bgFailed}
			if idx != lastSeg {
				state.active, state.atTail = false, false
			} else {
				state.replyOutside = bodyAfter(pi)
			}
			gkey := "think:" + p.seg.anchor
			g := v.buildActivityGroup(gkey, items, streamingID, 0, turnStartedAt, state)
			top := float32(8)
			if n := len(out); n > 0 {
				prev := out[n-1]
				switch {
				case prev.kind == rowUser && prev.e != nil:
					top = activitySummaryTopAfterUser(prev.e)
				case prev.kind == rowBlock:
					top = 8
				}
			}
			out = append(out, transcriptRow{kind: rowActivitySummary, key: gkey, e: items[0].e, top: top, bottom: 8, activity: g})
			lastSummary = len(out) - 1
			continue
		}
		r := *p.row
		switch {
		case r.kind == rowTurnEnd:
			if len(turnBodies) == 0 {
				// No visible reply outside the Thinking State since the last
				// turn end: a lone footer with a copy button would be empty
				// and repeat the duration.
				continue
			}
			if lastSummary == len(out)-1 && lastSummary >= 0 {
				out[lastSummary].bottom = 0
			}
			r.top = 4
			r.reply = strings.Join(turnBodies, "\n\n")
			turnBodies = nil
		case p.body:
			turnBodies = append(turnBodies, p.text)
			if lastSummary == len(out)-1 && lastSummary >= 0 {
				out[lastSummary].bottom = 0
				r.top = 6
			} else if n := len(out); n > 0 && out[n-1].kind == rowUser && out[n-1].e != nil {
				r.top = activitySummaryTopAfterUser(out[n-1].e)
			} else if n := len(out); n > 0 && out[n-1].kind == rowBlock {
				r.top = 8
			}
			r.bottom = 8
		case r.kind == rowBlock && r.e != nil && r.block >= 0 && r.block < len(r.e.Blocks) && r.e.Blocks[r.block].Kind == transcript.Text:
			if lastSummary == len(out)-1 && lastSummary >= 0 {
				out[lastSummary].bottom = 0
				r.top = 6
			} else if r.top == 0 && r.bottom == 0 {
				r.top = 8
			}
			r.bottom = 8
		default:
			if lastSummary == len(out)-1 && lastSummary >= 0 {
				out[lastSummary].bottom = 0
				// A standalone row directly after a Thinking State keeps the
				// same 6 DIP gap as a body or notice, whatever entry it leads.
				r.top = 6
			} else if r.top == 0 && r.bottom == 0 {
				r.top = 2
			}
		}
		out = append(out, r)
	}
	return out
}

// activitySummaryTopAfterUser is the room above a Thinking State that follows
// a user entry: tight under the host's message cards, and a small gap under
// the user's own bubble.
func activitySummaryTopAfterUser(e *transcript.Entry) float32 {
	if e == nil {
		return 8
	}
	var parts []string
	for _, b := range e.Blocks {
		if b.Kind == transcript.Text {
			parts = append(parts, b.Text)
		}
	}
	joined := strings.Join(parts, "\n")
	if _, ok := transcript.ReadAgentMessage(joined); ok {
		return 4
	}
	if _, ok := transcript.ReadOrchestratorMessage(joined); ok {
		return 4
	}
	if _, ok := transcript.ReadSpecHandoff(joined); ok {
		return 4
	}
	return 8
}

// userEntry mounts the user's bubble (or queued / handoff / agent card).
func (v *View) userEntry(slot *rowSlot) {
	ui.DynamicOn(func() *transcript.Entry { return slot.data.Get().e }, func(e *transcript.Entry) {
		if e == nil {
			return
		}
		k, t := v.look()
		if len(e.Blocks) == 1 && e.Blocks[0].Kind == transcript.QueuedAnswers {
			v.queuedRecord(e.Blocks[0].Records)
			return
		}
		var parts []string
		var images []transcript.Block
		for _, b := range e.Blocks {
			switch b.Kind {
			case transcript.Text:
				parts = append(parts, b.Text)
			case transcript.Picture:
				images = append(images, b)
			}
		}
		joined := strings.Join(parts, "\n")
		if h, ok := transcript.ReadSpecHandoff(joined); ok && len(images) == 0 {
			v.handoffCard(e.ID, h)
			return
		}
		if m, ok := transcript.ReadAgentMessage(joined); ok && len(images) == 0 {
			v.agentMessageCard(e.ID, m)
			return
		}
		if body, ok := transcript.ReadOrchestratorMessage(joined); ok && len(images) == 0 {
			v.orchestratorMessageCard(e.ID, body)
			return
		}
		text, texts := pasted.Split(joined)
		v.column().Role(ui.RoleGroup).Label(l10n.L("You")).Style(
			s.Align(s.End), s.Gap(k.Px(6)), s.PaddingY(k.Px(12)),
		).Children(func() {
			if len(images) > 0 {
				ui.Row().Style(
					s.Wrap(true), s.Justify(s.End), s.Gap(k.Px(6)), s.MaxWidth(s.Percent(85)),
				).Children(func() {
					for _, b := range images {
						v.picture(b.ID, b.Image, 192, l10n.L("Attached image"))
					}
				})
			}
			for i, p := range texts {
				p := p
				open := v.flag("paste:"+e.ID+":"+strconv.Itoa(i), false)
				action := func() string {
					if open.Get() {
						return l10n.L("Hide text")
					}
					return l10n.L("Show text")
				}
				ui.Column().Key("paste"+strconv.Itoa(i)).Style(
					s.Align(s.End), s.Gap(k.Px(6)), s.MaxWidth(s.Percent(85)),
				).Children(func() {
					PastedCard(k, PastedCardOptions{
						Text:     p,
						Action:   action,
						Expanded: open,
						OnAction: func() { open.Set(!open.Peek()) },
					})
					ui.Show(open, func() {
						k.Text(p, 12.5, 20).Selectable().Style(
							s.Font(k.Mono), s.Padding(k.Px(8), k.Px(12)),
							theme.Surface(t.Muted, t.Border, k.Px(8)), s.TextColor(t.Foreground),
						)
					})
				})
			}
			if text != "" {
				// The reference's user bubble: rounded-2xl, the faint secondary
				// fill, at the transcript's reading size.
				k.Text(text, k.Dense(13, 15), k.Dense(21, 24)).Selectable().Style(
					s.MaxWidth(s.Percent(85)), s.Padding(k.Px(10), k.Px(14)), s.Radius(k.Px(12)),
					s.Background(t.Secondary), s.TextColor(t.SecondaryForeground),
				)
			}
		})
	})
}

// queuedRecord is the user's answers to queued question sets, or their
// dismissal, as the agent got them: a compact card in the bubble's place,
// each question over its answer.
func (v *View) queuedRecord(records []transcript.QueuedRecord) {
	k, t := v.look()
	title := transcript.QueuedTitle(records)
	sameState := len(records) > 0 && !slices.ContainsFunc(records, func(r transcript.QueuedRecord) bool {
		return r.Resolution() != records[0].Resolution()
	})
	v.column().Role(ui.RoleGroup).Label(l10n.L("You")).Style(s.Align(s.End), s.PaddingY(k.Px(12))).Children(func() {
		ui.Column().Role(ui.RoleGroup).Label(title).Style(
			s.Gap(k.Px(6)), s.MaxWidth(s.Percent(85)),
			s.Padding(k.Px(8), k.Px(14), k.Px(10), k.Px(14)),
			s.Radius(k.Px(12)), s.Background(t.Secondary),
		).Children(func() {
			ui.Row().Style(s.Gap(k.Px(6))).Children(func() {
				k.Icon("message-circle-question-mark", 12, t.MutedForeground)
				k.Text(title, 11, 16.5).Style(s.FontWeight(s.Semibold), s.TextColor(t.MutedForeground))
			})
			for _, r := range records {
				res := r.Resolution()
				for _, a := range r.Answers {
					ui.Column().Style(s.Gap(k.Px(2))).Children(func() {
						k.Text(a.Question, k.Dense(12, 13), k.Dense(18, 19.5)).Selectable().Style(s.TextColor(t.MutedForeground))
						// A non-answered set among mixed resolutions says so; alone, the title does.
						if res != transcript.QueuedAnswered && sameState {
							return
						}
						answer, color := a.Answer, t.SecondaryForeground
						if res != transcript.QueuedAnswered {
							answer, color = transcript.QueuedStateLabel(res), t.MutedForeground
						}
						ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Start)).Children(func() {
							k.Text("↳", k.Dense(12, 13), k.Dense(18, 19.5)).Style(s.TextColor(t.MutedForeground), s.NoShrink(true))
							k.Text(answer, k.Dense(12, 13), k.Dense(18, 19.5)).Selectable().Style(
								s.FontWeight(s.Medium), s.TextColor(color), s.Grow(1), s.MinWidth(0),
							)
						})
					})
				}
			}
		})
	})
}

// rowOf is the list row where entry starts: row 0 is the lead.
func rowOf(rows []transcriptRow, e *transcript.Entry) int {
	match := -1
	for i, r := range rows {
		if r.e == e {
			return i + 1
		}
		if match < 0 && e != nil && e.ID != "" && r.e != nil && r.e.ID == e.ID {
			match = i + 1
		}
	}
	return match
}

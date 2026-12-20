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
	rowNested
	// rowGroup is the header of a run of calls done to several agents.
	rowGroup
	// rowActivitySummary is a folded run of low-noise exploration and thinking.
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
	// first: the first call of its tool block, or the first nested call of
	// its Script. last: the last nested call of its Script.
	first, last bool
	// hasNested: true on a rowCall whose Script has nested calls.
	hasNested bool
	// grouped: the call is under a group's header; lifted: the row stands at
	// the top, not under a cluster; standalone: a call drawn at the top
	// without the cluster's rail.
	grouped, lifted, standalone bool
	// label is a group header's text; groupKey identifies its fold state.
	label, groupKey string
	// activity holds a rowActivitySummary's data.
	activity *activityGroup
	// streaming: the entry streams and this is its last text.
	streaming bool
	end       transcript.TurnEnd
	// turn: a turn end's entries, from the user's message on, for Copy.
	turn []*transcript.Entry
}

func entryIsError(e *transcript.Entry) bool { return e != nil && e.IsError }

func sameBlockData(a, b transcript.Block) bool {
	if a.Kind != b.Kind || a.ID != b.ID || a.Text != b.Text || a.Streaming != b.Streaming || a.CreatedAt != b.CreatedAt ||
		a.DurationMs != b.DurationMs || a.Call != b.Call || a.Image != b.Image {
		return false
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
		a.top != b.top || a.bottom != b.bottom || a.first != b.first || a.last != b.last ||
		a.hasNested != b.hasNested || a.grouped != b.grouped || a.standalone != b.standalone ||
		a.lifted != b.lifted || a.label != b.label || a.groupKey != b.groupKey ||
		!sameActivityGroup(a.activity, b.activity) ||
		a.streaming != b.streaming || a.end != b.end {
		return false
	}
	if a.e != b.e {
		switch a.kind {
		case rowCall, rowNested, rowGroup:
			// Call/nested/group rows render from r.call / r.label and only read
			// r.e.IsError for text color.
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
}

// cachedRows are the transcript's rows for entries, cut again only from
// where they changed since the last call.
func (v *View) cachedRows(entries []*transcript.Entry, streamingID string, running bool) []transcriptRow {
	return v.cutRows(&v.rowCache, entries, streamingID, running)
}

// cutRows brings rc's rows up to date with entries and returns them, in px
// before Kit.Px. A zero rowCache cuts every entry.
func (v *View) cutRows(rc *rowCache, entries []*transcript.Entry, streamingID string, running bool) []transcriptRow {
	rows, _, _ := v.cutRowsIncremental(rc, entries, -1, true, streamingID, running)
	return rows
}

// cutRowsIncremental updates rc's rows in O(len(entries)-dirtyFrom) time when
// dirtyFrom >= 0 is supplied by transcript.Builder.BuildWithNoticesDelta.
func (v *View) cutRowsIncremental(rc *rowCache, entries []*transcript.Entry, dirtyFrom int, entriesChanged bool, streamingID string, running bool) ([]transcriptRow, int, bool) {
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
		if from < len(rc.entries) || len(entries) != len(rc.entries) || streamingID != rc.streamingID || running != rc.running {
			// The entry before a change may end its turn there or no longer,
			// and the last one ends it while nothing runs.
			from = max(0, min(from, len(rc.entries))-1)
		}
		if streamingID != rc.streamingID && rc.streamingAt >= 0 {
			from = min(from, rc.streamingAt)
		}
		if from == len(entries) && from == len(rc.entries) {
			return rc.rows, len(rc.rows), false
		}
		if from > 0 && from < len(rc.turns) && (from >= len(entries) || !entries[from].User) {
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
	turnRowStart := len(rows)
	for i := from; i < len(entries); i++ {
		e := entries[i]
		if e.ID == streamingID {
			rc.streamingAt = i
		}
		if e.User {
			if turnRowStart < len(rows) {
				rows = v.foldActivityTurn(rows, turnRowStart, streamingID, st.startedAt, false, false)
			}
			rc.starts = append(rc.starts, len(rows))
			rc.turns = append(rc.turns, st)
			if !st.hasStart {
				st.startedAt, st.hasStart = e.CreatedAt, true
			}
			st.first = i
			rows = append(rows, transcriptRow{kind: rowUser, key: e.ID, e: e})
			turnRowStart = len(rows)
			continue
		}
		rc.starts = append(rc.starts, len(rows))
		rc.turns = append(rc.turns, st)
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
	}
	if turnRowStart < len(rows) {
		rows = v.foldActivityTurn(rows, turnRowStart, streamingID, st.startedAt, running, true)
	}
	rc.rows, rc.entries, rc.streamingID, rc.running, rc.gen = rows, entries, streamingID, running, v.rowsGen
	return rows, rowDirtyFrom, true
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
	var splitScratch [1]toolBlockPart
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
		case transcript.Tools:
			for _, part := range v.splitToolsBlock(b, &splitScratch) {
				if part.lifted {
					// Only the Workstream's own calls: their rows stand at the
					// top, without a "Used N tools" over them.
					bk := blockKey()
					first := true
					for _, run := range transcript.WorkstreamRuns(transcript.LeafCalls(part.block.Calls)) {
						label, grouped := transcript.WorkstreamGroup(run)
						groupKey := ""
						groupOpen := true
						if grouped {
							groupKey = part.block.ID + "/" + run[0].Use.ID
							groupOpen = v.flagPeek("wsgroup:", groupKey, true)
							r := transcriptRow{kind: rowGroup, lifted: true, key: bk + "/" + run[0].Use.ID + "/group", block: bi, call: run[0], label: label, groupKey: groupKey, first: first}
							if first {
								add(r, 8, 8)
							} else {
								r.e = e
								rows = append(rows, r)
							}
							first = false
						}
						if !groupOpen {
							continue
						}
						for _, call := range run {
							callKey := ""
							if pos := len(rows); pos < len(prevRows) {
								old := &prevRows[pos]
								if old.kind == rowCall && old.lifted && old.block == bi && old.e != nil && old.e.ID == e.ID && old.call != nil && old.call.Use.ID == call.Use.ID {
									callKey = old.key
								}
							}
							if callKey == "" {
								callKey = bk + "/" + call.Use.ID
							}
							r := transcriptRow{kind: rowCall, lifted: true, key: callKey, block: bi, call: call, first: first, grouped: grouped}
							if first {
								add(r, 8, 8)
							} else {
								r.e = e
								rows = append(rows, r)
							}
							first = false
						}
					}
					continue
				}
				// Regular calls are rows of their own; folding groups the
				// low-noise ones into an Activity Summary and leaves the rest
				// standing at the top.
				j := 0
				for _, call := range part.block.Calls {
					callKey := ""
					if pos := len(rows); pos < len(prevRows) {
						old := &prevRows[pos]
						if old.kind == rowCall && !old.lifted && old.block == bi && old.e != nil && old.e.ID == e.ID && old.call != nil && old.call.Use.ID == call.Use.ID {
							callKey = old.key
						}
					}
					if callKey == "" {
						callKey = blockKey() + "/" + call.Use.ID
					}
					// A pure exploration Script folds into its Activity Summary,
					// which renders its calls from the Script itself: nested
					// rows for it would only be built and thrown away on every
					// streamed call.
					foldedScript := v.classifyActivityCall(call) == actClassScript
					r := transcriptRow{kind: rowCall, key: callKey, e: e, block: bi, call: call, first: j == 0, hasNested: len(call.Nested) > 0 && !foldedScript}
					if j == 0 {
						add(r, 8, 8)
					} else {
						rows = append(rows, r)
					}
					j++
					if foldedScript {
						continue
					}
					for ci, inner := range call.Nested {
						nestedKey := ""
						if pos := len(rows); pos < len(prevRows) {
							old := &prevRows[pos]
							if old.kind == rowNested && old.block == bi && old.e != nil && old.e.ID == e.ID && old.call != nil && old.call.Use.ID == inner.Use.ID &&
								len(old.key) == len(callKey)+1+len(inner.Use.ID) && strings.HasPrefix(old.key, callKey) {
								nestedKey = old.key
							}
						}
						if nestedKey == "" {
							nestedKey = callKey + "/" + inner.Use.ID
						}
						rows = append(rows, transcriptRow{kind: rowNested, key: nestedKey, e: e, block: bi, call: inner, first: ci == 0, last: ci == len(call.Nested)-1})
					}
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
	// A wake row is a 28px line rather than a user bubble, so the entries
	// around it sit at a tool row's 2px gap instead of a full turn's gap.
	if i > 0 && transcript.IsWake(entries[i-1]) {
		rows[start].top = 2
	} else {
		rows[start].top += 12
	}
	if i+1 < len(entries) && transcript.IsWake(entries[i+1]) {
		rows[len(rows)-1].bottom = 2
	} else {
		rows[len(rows)-1].bottom = pending + 12
	}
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
	if slot.kind != rowCall && slot.kind != rowNested && slot.kind != rowGroup && slot.kind != rowActivitySummary {
		col.Role(ui.RoleGroup).Label(l10n.L("Assistant"))
	}
	if slot.kind == rowBlock && slot.blockKind == transcript.Text {
		c := ui.Current()
		col.Selectable().CopyData(markdown.CopyData).ContextMenu(func(m *ui.Menu) {
			r := slot.data.Peek()
			if r.block < 0 || r.e == nil || r.block >= len(r.e.Blocks) {
				return
			}
			text := r.e.Blocks[r.block].Text
			m.EditItems()
			m.Separator()
			m.Item(l10n.L("Copy as Markdown")).OnClick(func() {
				md := ""
				if parts := col.SelectedTexts(); len(parts) > 0 {
					md = markdown.CopyMarkdown(parts)
				}
				if md == "" {
					md = jsonrender.StripVisualizationTags(text)
				}
				c.WriteClipboard(md)
				c.Toast(l10n.L("Copied as Markdown"))
			})
			m.Item(l10n.L("Quote in message")).OnClick(func() {
				v.quote(text)
			})
		})
	}
	draw := func() {
		switch slot.kind {
		case rowActivitySummary:
			v.activitySummaryRow(slot)
		case rowTurnEnd:
			v.turnEndRow(slot)
		case rowGroup:
			ui.Column().Style(s.PaddingTop(func() float32 {
				if slot.data.Get().first {
					return 0
				}
				return k.Px(4)
			})).Children(func() { v.groupHeader(slot) })
		case rowCall, rowNested:
			v.callSlotRow(slot)
		case rowBlock:
			switch slot.blockKind {
			case transcript.Text:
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

func (v *View) turnEndRow(slot *rowSlot) {
	k, t := v.look()
	c := ui.Current()
	replyText := ui.NewMemo(func() string {
		return transcript.ReplyText(slot.data.Get().turn)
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
	k, t := v.look()
	init := slot.data.Peek()
	if init.lifted {
		ui.Column().Style(s.PaddingTop(func() float32 {
			if slot.data.Get().first {
				return 0
			}
			return k.Px(2)
		})).Children(func() {
			if !init.grouped {
				v.toolRow(slot)
				return
			}
			// Under its group's header, a step in.
			ui.Column().Style(
				s.MarginLeft(k.Px(7)), s.BorderWidth(0, 0, 0, 1), s.BorderColor(t.Border),
				s.BorderStyle(s.Dashed), s.PaddingLeft(k.Px(12)),
			).Children(func() { v.toolRow(slot) })
		})
		return
	}
	if init.standalone {
		if slot.kind == rowCall && init.call != nil && init.call.Nested != nil {
			v.scriptGroup(slot)
		} else {
			v.toolRow(slot)
		}
		return
	}
	// The cluster's calls column: 4px under its trigger and 2px
	// between calls; a Script's calls hang right under its row.
	ui.Column().Style(
		s.Margin(func() s.Edges {
			r := slot.data.Get()
			top := k.Px(4)
			if r.kind == rowNested || !r.first {
				top = 0
			}
			return s.Edges{Top: top, Left: k.Px(6)}
		}),
		s.BorderWidth(0, 0, 0, 1), s.BorderColor(t.Border),
		s.Padding(func() s.Edges {
			r := slot.data.Get()
			gap := float32(0)
			if r.kind != rowNested && !r.first {
				gap = k.Px(2)
			}
			return s.Edges{Top: gap, Left: k.Px(12)}
		}),
	).Children(func() {
		if slot.kind == rowCall {
			isScript := ui.NewMemo(func() bool {
				c := slot.data.Get().call
				return c != nil && c.Nested != nil
			})
			ui.Show(isScript, func() {
				v.scriptGroup(slot)
			}, func() {
				v.toolRow(slot)
			})
			return
		}
		v.scriptNestedRow(slot)
	})
}

// foldActivityTurn folds the execution process of one turn into Activity
// Summary rows: high-signal calls, text, Workstream write rows and turn ends
// end the current group and stay rows of their own.
func (v *View) foldActivityTurn(rows []transcriptRow, start int, streamingID string, turnStartedAt float64, running, lastTurn bool) []transcriptRow {
	turn := slices.Clone(rows[start:])
	out := rows[:start]
	var items []activityItem
	var metadataRows []transcriptRow
	var failedRows []transcriptRow
	var groupTop, groupBottom float32
	groupFailed := 0
	hasGroup := false
	doneRuns := map[string]bool{}
	for _, r := range turn {
		if (r.kind == rowCall || r.kind == rowNested) && r.call != nil && r.call.Use.Name == transcript.WaitForScriptTool && r.call.Result != nil {
			if run := v.scriptRun(r.call); activityWaitTerminal(r.call, run) {
				if id := activityRunID(r.call); id != "" {
					doneRuns[id] = true
				}
			}
		}
	}
	newItem := func(kind activityItemKind, r transcriptRow, call *transcript.ToolCall) activityItem {
		it := activityItem{kind: kind, e: r.e, block: r.block, call: call, key: r.key}
		it.startedAt, it.endedAt = activityItemSpan(&it)
		return it
	}

	addItem := func(it activityItem, r transcriptRow) {
		if !hasGroup {
			groupTop = r.top
			if groupTop == 0 {
				groupTop = 2
			}
			hasGroup = true
		}
		groupBottom = r.bottom
		items = append(items, it)
	}
	noteFailed := func(r transcriptRow) {
		if !hasGroup {
			groupTop = r.top
			if groupTop == 0 {
				groupTop = 2
			}
			hasGroup = true
		}
		groupBottom = r.bottom
		groupFailed++
		failedRows = append(failedRows, r)
	}
	emitStandalone := func(r transcriptRow, top, bottom float32) {
		r.standalone = true
		r.top, r.bottom = top, bottom
		out = append(out, r)
	}
	flush := func(activeTail bool) {
		if !hasGroup {
			return
		}
		nonMetadata := 0
		for _, it := range items {
			if it.kind != actMetadata {
				nonMetadata++
			}
		}
		if nonMetadata == 0 {
			first := true
			last := -1
			for _, mr := range metadataRows {
				top := float32(2)
				if first {
					top = groupTop
					first = false
				}
				emitStandalone(mr, top, 0)
				last = len(out) - 1
			}
			for _, fr := range failedRows {
				top := float32(2)
				if first {
					top = groupTop
					first = false
				}
				emitStandalone(fr, top, 0)
				last = len(out) - 1
			}
			if last >= 0 {
				out[last].bottom = groupBottom
			}
		} else {
			if len(metadataRows) > 0 {
				filtered := items[:0]
				for _, it := range items {
					if it.kind != actMetadata {
						filtered = append(filtered, it)
					}
				}
				items = filtered
			}
			if len(items) == 1 && groupFailed == 0 && items[0].kind == actThinking {
				it := items[0]
				emitStandalone(transcriptRow{kind: rowBlock, key: it.key, e: it.e, block: it.block}, groupTop, groupBottom)
			} else if len(items) == 1 && groupFailed == 0 && (items[0].kind == actTool || items[0].kind == actWait) {
				it := items[0]
				emitStandalone(transcriptRow{kind: rowCall, key: it.key, e: it.e, block: it.block, call: it.call, first: true, hasNested: len(it.call.Nested) > 0}, groupTop, groupBottom)
			} else {
				gkey := "actsum:" + items[0].key
				g := v.buildActivityGroup(gkey, items, streamingID, groupFailed, turnStartedAt, activityRunState{active: running, atTail: activeTail, doneRuns: doneRuns})
				hdr := transcriptRow{kind: rowActivitySummary, key: gkey, e: items[0].e, top: groupTop, bottom: 0, activity: g}
				out = append(out, hdr)
				last := len(out) - 1
				for _, fr := range failedRows {
					emitStandalone(fr, 2, 0)
					last = len(out) - 1
				}
				out[last].bottom = groupBottom
			}
		}
		items, metadataRows, failedRows = nil, nil, nil
		groupFailed = 0
		hasGroup = false
	}

	for i := 0; i < len(turn); {
		r := turn[i]
		switch {
		case r.kind == rowBlock && r.block >= 0 && r.e != nil && r.block < len(r.e.Blocks) && r.e.Blocks[r.block].Kind == transcript.Thinking:
			addItem(newItem(actThinking, r, nil), r)
			i++
		case r.kind == rowCall && !r.lifted && r.call != nil:
			j := i + 1
			for j < len(turn) && turn[j].kind == rowNested && !turn[j].lifted {
				j++
			}
			nested := turn[i+1 : j]
			nestedBottom := r.bottom
			if len(nested) > 0 {
				nestedBottom = nested[len(nested)-1].bottom
			}
			cls := v.classifyActivityCall(r.call)
			switch cls {
			case actClassLow:
				if transcript.IsMetadataTool(r.call.Use.Name) {
					// Quiet metadata joins the group silently; a group of only
					// metadata keeps its standalone rows.
					addItem(newItem(actMetadata, r, r.call), r)
					metadataRows = append(metadataRows, r)
				} else {
					addItem(newItem(actTool, r, r.call), r)
				}
				groupBottom = nestedBottom
				i = j
			case actClassScript:
				addItem(newItem(actScript, r, r.call), r)
				groupBottom = nestedBottom
				i = j
			case actClassWait:
				addItem(newItem(actWait, r, r.call), r)
				groupBottom = nestedBottom
				i = j
			case actClassFailedLow:
				noteFailed(r)
				groupBottom = nestedBottom
				i = j
			default:
				flush(false)
				top := r.top
				if top == 0 {
					top = 2
				}
				emitStandalone(r, top, 0)
				if len(nested) > 0 {
					for k := range nested {
						nr := nested[k]
						nr.top, nr.bottom = 0, 0
						out = append(out, nr)
					}
					out[len(out)-1].bottom = nestedBottom
				} else {
					out[len(out)-1].bottom = r.bottom
				}
				i = j
			}
		case r.kind == rowCall && r.lifted, r.kind == rowGroup:
			flush(false)
			out = append(out, r)
			i++
		case r.kind == rowNested:
			flush(false)
			out = append(out, r)
			i++
		default:
			if r.kind == rowTurnEnd && lastTurn {
				flush(true)
			} else {
				flush(false)
			}
			if r.top == 0 && r.bottom == 0 {
				r.top = 2
			}
			out = append(out, r)
			i++
		}
	}
	flush(lastTurn)
	return out
}

type toolBlockPart struct {
	block  transcript.Block
	lifted bool
	split  bool
}

// splitToolsBlock separates top-level liftable Workstream tool calls from
// regular tool calls, so that a Read followed by spawn_agent in consecutive
// turns never swallows spawn_agent into an Activity Summary.
func (v *View) splitToolsBlock(b transcript.Block, scratch *[1]toolBlockPart) []toolBlockPart {
	if len(b.Calls) <= 1 {
		scratch[0] = toolBlockPart{block: b, lifted: v.lifted(b)}
		return scratch[:1]
	}
	isCallLifted := func(call *transcript.ToolCall) bool {
		ok, leaf := v.liftedCall(call)
		return ok && leaf
	}
	firstLifted := isCallLifted(b.Calls[0])
	mixed := false
	for _, call := range b.Calls[1:] {
		if isCallLifted(call) != firstLifted {
			mixed = true
			break
		}
	}
	if !mixed {
		scratch[0] = toolBlockPart{block: b, lifted: firstLifted}
		return scratch[:1]
	}
	var parts []toolBlockPart
	for i := 0; i < len(b.Calls); {
		l := isCallLifted(b.Calls[i])
		j := i + 1
		for j < len(b.Calls) && isCallLifted(b.Calls[j]) == l {
			j++
		}
		calls := b.Calls[i:j]
		sub := transcript.Block{Kind: transcript.Tools, ID: b.ID + "#" + calls[0].Use.ID, Calls: calls, CreatedAt: b.CreatedAt}
		parts = append(parts, toolBlockPart{block: sub, lifted: l, split: true})
		i = j
	}
	return parts
}

// userEntry mounts the user's bubble (or wake / queued / handoff / agent card).
func (v *View) userEntry(slot *rowSlot) {
	ui.DynamicOn(func() *transcript.Entry { return slot.data.Get().e }, func(e *transcript.Entry) {
		if e == nil {
			return
		}
		if transcript.IsWake(e) {
			v.wakeEntry(e)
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
	for i, r := range rows {
		if r.e == e {
			return i + 1
		}
	}
	return -1
}

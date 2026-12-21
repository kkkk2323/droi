package app

import (
	"slices"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/pasted"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

// railItem is one message the user sent, as the TurnRail shows it.
type railItem struct {
	id string
	// entry is the user's entry in the transcript, -1 for a message from
	// before the loaded ones: jumping there loads it first.
	entry    int
	prompt   string
	response string
}

// olderPage is how many messages one daemon.get_session_messages brings.
const olderPage = 100

const (
	// railPitch is the height of one mark; the rail scrolls once marks
	// outgrow it.
	railPitch = 10
	// railInset is the room above the first mark and below the last.
	railInset         = 6
	railResponseChars = 300
	// railMinWidth is the transcript's width the rail needs
	// (@min-[53rem]): below it the reading column has no room beside it.
	railMinWidth = 848
)

func entryText(e *transcript.Entry) string {
	var parts []string
	for _, b := range e.Blocks {
		switch b.Kind {
		case transcript.Text:
			parts = append(parts, b.Text)
		case transcript.QueuedAnswers:
			parts = append(parts, transcript.QueuedSummary(b.Records))
		}
	}
	text, texts := pasted.Split(strings.Join(parts, "\n"))
	if strings.TrimSpace(text) == "" && len(texts) > 0 {
		text = pasted.Title(texts[0])
	}
	return strings.Join(strings.Fields(text), " ")
}

// railItems are the rail's items: the user's messages from before the
// loaded ones (unloaded, oldest first), then the loaded ones, each with the
// start of the reply that follows it.
func railItems(entries []*transcript.Entry, unloaded []*transcript.Entry) []railItem {
	var r railState
	return r.itemsIncremental(entries, unloaded)
}

// activeRailItem is the message whose turn holds entry; the last one when
// unknown (-1).
func activeRailItem(items []railItem, entry int) int {
	if entry < 0 {
		return len(items) - 1
	}
	active := 0
	for i, it := range items {
		if it.entry >= 0 && it.entry <= entry {
			active = i
		}
	}
	return active
}

// unloadedUserMessages are the user's messages from before the first one
// the transcript holds; all of them when it holds none, since a Session
// loads its latest messages.
func unloadedUserMessages(all, entries []*transcript.Entry) []*transcript.Entry {
	if len(all) == 0 {
		return nil
	}
	if len(entries) == 0 {
		return all
	}
	// Find the first user entry in entries; all holds only user messages in
	// chronological order, so anything before that ID is unloaded.
	loaded := make(map[string]struct{})
	for _, e := range entries {
		if e.User {
			loaded[e.ID] = struct{}{}
		}
	}
	for i, e := range all {
		if _, ok := loaded[e.ID]; ok {
			return all[:i]
		}
	}
	return all
}

// railState is the rail's: the user's messages read from the Daemon, the
// mark previewed, and a jump to a message still loading.
type railState struct {
	mu      sync.Mutex
	read    bool
	reading bool

	allSig       *ui.Signal[[]*transcript.Entry]
	previewSig   *ui.Signal[int]
	jumpingToSig *ui.Signal[string]

	// Incremental cache for railItems: avoids O(N) entryText parsing across
	// thousands of entries on every live assistant tool call or streaming chunk.
	cachedEntries  []*transcript.Entry
	cachedUnloaded []*transcript.Entry
	cachedItems    []railItem
	cachedRespAt   []int
}

func (r *railState) itemsIncremental(entries, unloaded []*transcript.Entry) []railItem {
	sameUnloaded := len(unloaded) == len(r.cachedUnloaded)
	if sameUnloaded && len(unloaded) > 0 {
		sameUnloaded = unloaded[0] == r.cachedUnloaded[0] && unloaded[len(unloaded)-1] == r.cachedUnloaded[len(unloaded)-1]
	}
	if sameUnloaded && len(r.cachedEntries) > 0 {
		prefix := min(len(entries), len(r.cachedEntries))
		p := 0
		for p < prefix && entries[p] == r.cachedEntries[p] {
			p++
		}
		if p > 0 {
			// Roll back cached items produced or given a response at index >= p.
			keep := len(r.cachedItems)
			for keep > len(unloaded) && r.cachedItems[keep-1].entry >= p {
				keep--
			}
			clearLastResp := keep > len(unloaded) && r.cachedRespAt[keep-1] >= p
			// Fast path: appended/modified suffix contains no user message and
			// does not affect the last turn's response snippet.
			if keep == len(r.cachedItems) && !clearLastResp {
				needUpdate := false
				hasLast := len(r.cachedItems) > 0 && r.cachedItems[len(r.cachedItems)-1].entry >= 0
				needResp := hasLast && r.cachedItems[len(r.cachedItems)-1].response == ""
				for i := p; i < len(entries); i++ {
					e := entries[i]
					if transcript.IsWake(e) {
						continue
					}
					if e.User || needResp {
						needUpdate = true
						break
					}
				}
				if !needUpdate {
					r.cachedEntries = entries
					return r.cachedItems
				}
			}
			items := make([]railItem, keep)
			copy(items, r.cachedItems[:keep])
			respAt := make([]int, keep)
			copy(respAt, r.cachedRespAt[:keep])
			if clearLastResp {
				items[keep-1].response = ""
				respAt[keep-1] = -1
			}
			prompt := func(e *transcript.Entry) string {
				if t := entryText(e); t != "" {
					return t
				}
				return L("Attached image")
			}
			for i := p; i < len(entries); i++ {
				e := entries[i]
				if transcript.IsWake(e) {
					continue
				}
				if e.User {
					items = append(items, railItem{id: e.ID, entry: i, prompt: prompt(e)})
					respAt = append(respAt, -1)
					continue
				}
				if n := len(items); n > 0 && items[n-1].entry >= 0 && items[n-1].response == "" {
					if txt := entryText(e); txt != "" {
						rn := []rune(txt)
						items[n-1].response = string(rn[:min(len(rn), railResponseChars)])
						respAt[n-1] = i
					}
				}
			}
			r.cachedEntries = entries
			r.cachedUnloaded = unloaded
			r.cachedItems = items
			r.cachedRespAt = respAt
			return items
		}
	}

	// Cold / full build.
	prompt := func(e *transcript.Entry) string {
		if t := entryText(e); t != "" {
			return t
		}
		return L("Attached image")
	}
	items := make([]railItem, 0, len(unloaded)+8)
	respAt := make([]int, 0, len(unloaded)+8)
	for _, e := range unloaded {
		items = append(items, railItem{id: e.ID, entry: -1, prompt: prompt(e)})
		respAt = append(respAt, -1)
	}
	for i, e := range entries {
		if transcript.IsWake(e) {
			continue
		}
		if e.User {
			items = append(items, railItem{id: e.ID, entry: i, prompt: prompt(e)})
			respAt = append(respAt, -1)
			continue
		}
		if n := len(items); n > 0 && items[n-1].entry >= 0 && items[n-1].response == "" {
			if txt := entryText(e); txt != "" {
				rn := []rune(txt)
				items[n-1].response = string(rn[:min(len(rn), railResponseChars)])
				respAt[n-1] = i
			}
		}
	}
	r.cachedEntries = entries
	r.cachedUnloaded = unloaded
	r.cachedItems = items
	r.cachedRespAt = respAt
	return items
}

func (r *railState) init() {
	if r.allSig == nil {
		r.allSig = ui.NewSignalFunc[[]*transcript.Entry](nil, nil)
	}
	if r.previewSig == nil {
		r.previewSig = ui.NewSignal(-1)
	}
	if r.jumpingToSig == nil {
		r.jumpingToSig = ui.NewSignal("")
	}
}

// fetchUserMessages reads every message the user sent, once: the Daemon filters
// a page by role, so it costs a request or two even in a long Session.
func (v *sessionView) fetchUserMessages(sess *session.Session) {
	r := &v.rail
	r.init()
	r.mu.Lock()
	if sess == nil || !sess.HasOlderMessages() || r.read || r.reading || v.a.ctl == nil {
		r.mu.Unlock()
		return
	}
	r.reading = true
	r.mu.Unlock()
	go func() {
		var pages [][]protocol.FactoryDroidMessage
		cl, err := v.a.ctl.Client()
		cursor := ""
		for err == nil {
			limit := float64(olderPage)
			var res *protocol.GetSessionMessagesResult
			res, err = cl.GetSessionMessages(v.a.ctx, protocol.GetSessionMessagesParams{
				SessionID: v.id,
				Role:      protocol.MessageRoleNoSystemUser,
				Cursor:    cursor,
				Limit:     &limit,
			})
			if err != nil {
				break
			}
			pages = append(pages, res.Messages)
			if !res.HasMore || len(res.Messages) == 0 {
				break
			}
			cursor = res.Messages[len(res.Messages)-1].ID
			if res.NextCursor != "" {
				cursor = res.NextCursor
			}
		}
		var msgs []protocol.FactoryDroidMessage
		for _, p := range pages {
			msgs = append(msgs, p...)
		}
		// Pages come newest first.
		for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
			msgs[i], msgs[j] = msgs[j], msgs[i]
		}
		all := transcript.Build(session.FilterMessagesForUI(msgs))
		r.mu.Lock()
		r.reading, r.read = false, err == nil
		r.mu.Unlock()
		if err == nil {
			v.a.post(func() { r.allSig.Set(all) })
		}
	}()
}

// loadUntil pages older messages in until messageID is loaded or none are
// left, then calls done on the main thread with whether the target is reachable.
func (v *sessionView) loadUntil(messageID string, done func(ok bool)) {
	ctl := v.a.ctl
	go func() {
		reached := false
		defer func() {
			ok := reached
			v.a.post(func() { done(ok) })
		}()
		cl, err := ctl.Client()
		if err != nil {
			return
		}
		for v.a.ctx.Err() == nil {
			st := ctl.Store().Session(v.id)
			if st == nil || !st.HasOlderMessages() {
				reached = st != nil
				return
			}
			cursor, ok := st.OlderMessagesCursor()
			if !ok {
				return
			}
			limit := float64(olderPage)
			res, err := cl.GetSessionMessages(v.a.ctx, protocol.GetSessionMessagesParams{
				SessionID: v.id,
				Cursor:    cursor,
				Limit:     &limit,
			})
			if err != nil {
				return
			}
			page := make([]protocol.FactoryDroidMessage, len(res.Messages))
			found := false
			for i, m := range res.Messages {
				page[len(page)-1-i] = m
				found = found || m.ID == messageID
			}
			ctl.Store().PrependOlderMessages(v.id, page, res.HasMore)
			if found || !res.HasMore {
				reached = true
				return
			}
		}
	}()
}

// turnRail is the TurnRail: a ladder of marks along the transcript's right
// edge, one per message the user sent. Hovering a mark previews the message
// and the start of its reply; clicking it jumps there, loading the way
// first for a message from before the loaded ones.
func (v *sessionView) turnRail(sessR ui.Reader[*session.Session], widthR ui.Reader[float32]) {
	r := &v.rail
	r.init()
	k, t := v.a.kit, v.a.kit.T

	// Fetch older user messages once the session reports HasOlderMessages.
	ui.Watch(func() bool {
		_ = v.Entries()
		sess := sessR.Get()
		return sess != nil && sess.HasOlderMessages()
	}, func(hasOlder, _ bool) {
		if hasOlder {
			v.fetchUserMessages(sessR.Peek())
		}
	})

	itemsMemo := ui.NewMemoFunc(func() []railItem {
		entries := v.Entries()
		return r.itemsIncremental(entries, unloadedUserMessages(r.allSig.Get(), entries))
	}, slices.Equal)

	indexByIDMemo := ui.NewMemoFunc(func() map[string]int {
		items := itemsMemo.Get()
		m := make(map[string]int, len(items))
		for i, it := range items {
			m[it.id] = i
		}
		return m
	}, nil)

	activeMemo := ui.NewMemo(func() int {
		items := itemsMemo.Get()
		reading := -1
		if e := v.ReadingEntry(); e != nil {
			reading = v.entryIndex(e)
		}
		return activeRailItem(items, reading)
	})

	sizeR := ui.Current().Size()
	pitch, inset := k.Px(railPitch), k.Px(railInset)

	ui.Show(func() bool {
		return widthR.Get() >= k.Px(railMinWidth) && len(itemsMemo.Get()) >= 2
	}, func() {
		scroll := ui.NewScrollState()
		hoveredSig := ui.NewSignal(false)
		maxH := func() float32 { return min(k.Px(420), sizeR.Get().Height*0.6) }

		// Keep the active mark in view while no pointer is working the rail.
		ui.Effect(func() {
			active := activeMemo.Get()
			mh := maxH()
			if hoveredSig.Get() {
				return
			}
			center := inset + float32(active)*pitch + pitch/2
			sy := scroll.Y()
			if center < sy+k.Px(24) || center > sy+mh-k.Px(24) {
				scroll.ScrollTo(0, max(0, center-mh/2))
			}
		})

		ui.Column().Role(ui.RoleGroup).Label(L("Your messages")).Style(
			s.Position(s.Absolute),
			s.Top(0),
			s.Bottom(0),
			s.Right(k.Px(8)),
			s.Width(k.Px(28)),
			s.Justify(s.Center),
		).Children(func() {
			ui.Box().
				OnHover(func(in bool) {
					hoveredSig.Set(in)
					if !in {
						r.previewSig.Set(-1)
					}
				}).
				Style(
					s.Width(s.Fill),
					s.MaxHeight(func() s.Length { return s.Px(maxH()) }),
					s.Position(s.Relative),
				).
				Children(func() {
					ui.ScrollView().TrackScroll(scroll).Style(
						s.Width(s.Fill),
						s.MaxHeight(func() s.Length { return s.Px(maxH()) }),
					).Children(func() {
						ui.Column().Style(s.Width(s.Fill), s.PaddingY(inset)).Children(func() {
							// Mount keyed marks; index lookups read itemsMemo reactively.
							type indexedItem struct {
								index int
								item  railItem
							}
							indexedMemo := ui.NewMemoFunc(func() []indexedItem {
								list := itemsMemo.Get()
								out := make([]indexedItem, len(list))
								for i, it := range list {
									out[i] = indexedItem{index: i, item: it}
								}
								return out
							}, nil)
							ui.For(indexedMemo.Get, func(x indexedItem) string { return x.item.id }, func(x indexedItem) {
								id := x.item.id
								curIndex := func() int {
									if idx, ok := indexByIDMemo.Get()[id]; ok {
										return idx
									}
									return x.index
								}
								isCurrent := func() bool { return curIndex() == activeMemo.Get() }
								isPreview := func() bool { return curIndex() == r.previewSig.Get() }
								isJumping := func() bool { return r.jumpingToSig.Get() == id }
								label := func() string {
									idx := curIndex()
									if isCurrent() {
										return L("Jump to message %d, current", idx+1)
									}
									return L("Jump to message %d", idx+1)
								}
								b := ui.ButtonBase().Key(id).Label(label).
									OnHover(func(in bool) {
										if in {
											r.previewSig.Set(ui.Untrack(curIndex))
										}
									}).
									OnFocus(func(focused bool) {
										if focused {
											r.previewSig.Set(ui.Untrack(curIndex))
										}
									}).
									OnClick(func() {
										for _, it := range itemsMemo.Peek() {
											if it.id == id {
												v.jumpTo(it)
												return
											}
										}
									}).
									BaseStyle(
										s.Direction(s.Horizontal),
										s.Width(s.Fill),
										s.Height(pitch),
										s.NoShrink(true),
										s.Justify(s.End),
										s.Align(s.Center),
										s.Cursor(s.CursorPointer),
									)
								b.Children(func() {
									ui.Show(isJumping, func() {
										kit.Pulse(ui.Box().Style(s.Width(k.Px(20)), s.Height(k.Px(2))), k.Px(1), func(wave float32) s.Color {
											return t.Info.Alpha(0.6 + 0.4*wave)
										})
									}, func() {
										ui.Box().Style(
											s.Height(k.Px(2)),
											s.Radius(k.Px(1)),
											s.Width(func() s.Length {
												switch {
												case isCurrent():
													return s.Px(k.Px(20))
												case isPreview():
													return s.Px(k.Px(18))
												default:
													return s.Px(k.Px(12))
												}
											}),
											s.Background(func() s.Color {
												switch {
												case isCurrent():
													return t.Foreground
												case isPreview():
													return t.MutedForeground
												default:
													return t.MutedForeground.Alpha(0.4)
												}
											}),
										)
									})
								})
							})
						})
					})

					// Preview tooltip beside the hovered/focused mark.
					ui.Show(func() bool {
						idx := r.previewSig.Get()
						return idx >= 0 && idx < len(itemsMemo.Get())
					}, func() {
						topFn := func() s.Length {
							return s.Px(inset + float32(r.previewSig.Get())*pitch + pitch/2 - scroll.Y())
						}
						previewItem := func() railItem {
							items := itemsMemo.Get()
							idx := r.previewSig.Get()
							if idx < 0 || idx >= len(items) {
								return railItem{}
							}
							return items[idx]
						}
						ui.Column().Role(ui.RoleTooltip).PassThrough(true).Style(
							s.Position(s.Absolute),
							s.Right(k.Px(38)),
							s.Top(topFn),
							s.Width(k.Px(288)),
							s.MarginTop(-k.Px(20)),
							s.Padding(k.Px(10), k.Px(12)),
							theme.Surface(t.Popover, t.Border, k.Px(12)),
							s.Shadow(s.BoxShadow{Y: k.Px(4), Blur: k.Px(12), Color: t.ShadowSoft}),
						).Children(func() {
							kit.TextOf(k, func() string { return previewItem().prompt }, 13, 19.5).Style(
								s.FontWeight(s.Medium),
								s.TextColor(t.PopoverForeground),
								s.MaxLines(2),
							)
							ui.Show(func() bool { return r.jumpingToSig.Get() == previewItem().id && previewItem().id != "" }, func() {
								k.Text(L("Loading earlier messages…"), 12, 20).Style(
									s.TextColor(t.MutedForeground),
									s.MarginTop(k.Px(4)),
								)
							}, func() {
								ui.Show(func() bool { return previewItem().response != "" }, func() {
									kit.TextOf(k, func() string { return previewItem().response }, 12, 20).Style(
										s.TextColor(t.MutedForeground),
										s.MaxLines(3),
										s.MarginTop(k.Px(4)),
									)
								})
							})
						})
					})
				})
		})
	})
}

func (v *sessionView) entryIndex(e *transcript.Entry) int {
	if e == nil {
		return -1
	}
	match := -1
	for i, x := range v.Entries() {
		if x == e {
			return i
		}
		if match < 0 && e.ID != "" && x != nil && x.ID == e.ID {
			match = i
		}
	}
	return match
}

func (v *sessionView) jumpTo(it railItem) {
	r := &v.rail
	r.init()
	if it.entry >= 0 {
		entries := v.Entries()
		if it.entry < len(entries) {
			v.ScrollToEntry(entries[it.entry])
		}
		return
	}
	if r.jumpingToSig.Peek() != "" {
		return
	}
	r.jumpingToSig.Set(it.id)
	v.SetRailBusy(true)
	v.loadUntil(it.id, func(ok bool) {
		r.jumpingToSig.Set("")
		v.SetRailBusy(false)
		if ok {
			// The loaded messages reach the transcript at its next build.
			v.JumpTo(it.id)
		}
	})
}

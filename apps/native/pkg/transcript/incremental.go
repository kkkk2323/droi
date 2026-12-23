package transcript

import (
	"bytes"
	"slices"
	"strconv"
	"strings"
	"unsafe"

	"github.com/kkkk2323/droid-sdk-go/protocol"
)

// BuildDelta is the result of an incremental build. Entries is the full
// immutable transcript (reusing unchanged *Entry pointers from the previous
// build). DirtyFrom is the lowest index in Entries that changed, was added,
// or was removed (len(Entries) when !Changed).
type BuildDelta struct {
	Entries   []*Entry
	DirtyFrom int
	Changed   bool
}

const (
	flagUserOnly uint8 = 1 << 0
	flagHidden   uint8 = 1 << 1
	flagIsError  uint8 = 1 << 2
	// bits 3..5: role code (0=other, 1=user, 2=assistant, 3=tool, 4=system)
	flagMsgMask uint8 = 0x3F
	// bit 6: stored on msgStamp.flags only (not compared against msgFlags)
	flagOwnsSeen uint8 = 1 << 6
)

func msgFlags(m *protocol.FactoryDroidMessage) uint8 {
	var f uint8
	switch m.Role {
	case protocol.MessageRoleUser:
		f = 1 << 3
	case protocol.MessageRoleAssistant:
		f = 2 << 3
	case protocol.MessageRoleTool:
		f = 3 << 3
	case protocol.MessageRoleSystem:
		f = 4 << 3
	}
	if m.Visibility == protocol.MessageVisibilityUserOnly {
		f |= flagUserOnly
	}
	if m.IsUserVisible != nil && !*m.IsUserVisible {
		f |= flagHidden
	}
	if m.IsError != nil && *m.IsError {
		f |= flagIsError
	}
	return f
}

func blockTypeCode(t string) uint8 {
	switch t {
	case protocol.ContentBlockTypeText:
		return 1
	case protocol.ContentBlockTypeToolUse:
		return 2
	case protocol.ContentBlockTypeToolResult:
		return 3
	case protocol.ContentBlockTypeThinking:
		return 4
	case protocol.ContentBlockTypeImage:
		return 5
	default:
		return 0
	}
}

// msgStamp is a compact, cache-friendly fingerprint of one input message's
// transcript-relevant fields. For messages with <= 2 standard content blocks
// (the common case), prefix verification needs zero pointer chasing and zero
// byte comparisons.
type msgStamp struct {
	id        string
	createdAt float64
	data0     *byte
	data1     *byte
	type0     *byte
	type1     *byte
	len0      int32
	len1      int32
	typeLen0  int32
	typeLen1  int32
	nBlocks   int32
	flags     uint8
	typ0      uint8
	typ1      uint8
}

func makeMsgStamp(m *protocol.FactoryDroidMessage) msgStamp {
	st := msgStamp{
		id:        m.ID,
		createdAt: m.CreatedAt,
		nBlocks:   int32(len(m.Content)),
		flags:     msgFlags(m),
	}
	if len(m.Content) >= 1 {
		b := &m.Content[0]
		st.data0 = unsafe.SliceData(b.Raw)
		st.len0 = int32(len(b.Raw))
		st.type0 = unsafe.StringData(b.Type)
		st.typeLen0 = int32(len(b.Type))
		st.typ0 = blockTypeCode(b.Type)
	}
	if len(m.Content) >= 2 {
		b := &m.Content[1]
		st.data1 = unsafe.SliceData(b.Raw)
		st.len1 = int32(len(b.Raw))
		st.type1 = unsafe.StringData(b.Type)
		st.typeLen1 = int32(len(b.Type))
		st.typ1 = blockTypeCode(b.Type)
	}
	return st
}

func sameStrFast(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return unsafe.StringData(a) == unsafe.StringData(b) || a == b
}

func stampMatchesFast(st *msgStamp, m *protocol.FactoryDroidMessage) bool {
	if !sameStrFast(m.ID, st.id) || m.CreatedAt != st.createdAt || int32(len(m.Content)) != st.nBlocks || msgFlags(m) != (st.flags&flagMsgMask) {
		return false
	}
	switch st.nBlocks {
	case 0:
		return true
	case 1:
		b0 := &m.Content[0]
		return unsafe.SliceData(b0.Raw) == st.data0 && int32(len(b0.Raw)) == st.len0 &&
			unsafe.StringData(b0.Type) == st.type0 && int32(len(b0.Type)) == st.typeLen0
	case 2:
		b0, b1 := &m.Content[0], &m.Content[1]
		return unsafe.SliceData(b0.Raw) == st.data0 && int32(len(b0.Raw)) == st.len0 &&
			unsafe.StringData(b0.Type) == st.type0 && int32(len(b0.Type)) == st.typeLen0 &&
			unsafe.SliceData(b1.Raw) == st.data1 && int32(len(b1.Raw)) == st.len1 &&
			unsafe.StringData(b1.Type) == st.type1 && int32(len(b1.Type)) == st.typeLen1
	default:
		return false
	}
}

func (bl *Builder) stampMatchesSlow(idx int, st *msgStamp, m *protocol.FactoryDroidMessage) bool {
	if m.ID != st.id || m.CreatedAt != st.createdAt || int32(len(m.Content)) != st.nBlocks || msgFlags(m) != (st.flags&flagMsgMask) {
		return false
	}
	if blocks := bl.msgBlocks[idx]; blocks != nil {
		if len(blocks) != len(m.Content) {
			return false
		}
		for k := range m.Content {
			b := &m.Content[k]
			d := blocks[k]
			if d.typ != b.Type || len(d.raw) != len(b.Raw) {
				return false
			}
			if unsafe.SliceData(d.raw) != unsafe.SliceData(b.Raw) && !bytes.Equal(d.raw, b.Raw) {
				return false
			}
		}
		return true
	}
	raws := bl.extraRaws[idx]
	if len(raws) != len(m.Content) {
		return false
	}
	for k := range m.Content {
		b := &m.Content[k]
		r := &raws[k]
		if r.Type != b.Type || len(r.Raw) != len(b.Raw) {
			return false
		}
		if unsafe.SliceData(r.Raw) != unsafe.SliceData(b.Raw) && !bytes.Equal(r.Raw, b.Raw) {
			return false
		}
	}
	return true
}

func sameNotice(a, b Notice) bool {
	if a.ID != b.ID || a.Kind != b.Kind || a.Run != b.Run || a.Text != b.Text ||
		a.Status != b.Status || a.CreatedAt != b.CreatedAt || a.Summary != b.Summary || a.after != b.after {
		return false
	}
	if (a.ExitCode == nil) != (b.ExitCode == nil) {
		return false
	}
	return a.ExitCode == nil || *a.ExitCode == *b.ExitCode
}

type resultRecord struct {
	res       *protocol.ToolResult
	at        int
	createdAt float64
}

type callLoc struct {
	entryIdx  int
	blockIdx  int
	callIdx   int // -1 for Block.Call (Subagent/Spec); >= 0 for Block.Calls[callIdx]
	nestedIdx int // -1 for top-level call; >= 0 for Calls[callIdx].Nested[nestedIdx]
	msgIdx    int
	block     *decodedBlock
	isWatcher bool
	isAskUser bool
}

type watchLoc struct {
	entryIdx int
	blockIdx int
	callIdx  int
	useID    string
}

type entryUndo struct {
	idx       int
	prevEntry *Entry
}

type resultUndo struct {
	id      string
	hadPrev bool
	prev    resultRecord
}

type watchUndo struct {
	run     string
	hadPrev bool
	prev    watchLoc
}

type starterUndo struct {
	id      string
	hadPrev bool
	prev    *decodedBlock
}

type askTargetUndo struct {
	target string
	loc    callLoc
}

type resolvedUndo struct {
	callID  string
	hadPrev bool
	prev    QueuedState
}

type recordUndo struct {
	msgID         string
	resolved      []resolvedUndo
	addedAnswerID bool
}

// msgUndo holds LIFO rollback data for one live tail message (i >= undoFloor).
type msgUndo struct {
	prevEntriesLen int
	prevSpoke      bool
	entryPatches   []entryUndo
	resultUndos    []resultUndo
	watchUndos     []watchUndo
	starterUndos   []starterUndo
	locIDs         []string
	askAdds        []askTargetUndo
	recordUndo     *recordUndo
	shownNotices   []int
}

// Builder makes a Session's transcript incrementally as its messages and
// notices change. Unchanged message prefixes are verified without allocation
// and their immutable Entry, Block, and ToolCall pointers are reused directly,
// so streaming chunks, appended tool calls, tool results, and tail notices
// touch only the affected tail or single patched entry.
//
// A zero Builder is ready to use.
type Builder struct {
	// Per-ID decoded block cache (kept across prefix shifts such as prepending
	// an older page, with O(removed) eviction via refCount + maybeEvict).
	seenMsgs   map[string]*seenMessage
	maybeEvict []string

	// Committed prefix state for stamps[0:len(stamps)] and non-orphan notices
	// emitted before messages[len(stamps)-1].
	canResume bool
	// undoFloor is the lowest message index with LIFO per-message undo logs
	// (tailUndos[i-undoFloor]). Messages [0:undoFloor] were built in batch mode
	// without per-message undo overhead, so rolling back below undoFloor
	// rebuilds via batch mode while keeping seenMsgs and last caches warm.
	undoFloor         int
	stamps            []msgStamp
	msgBlocks         [][]*decodedBlock
	extraRaws         map[int][]protocol.ContentBlock // only undecoded messages with content
	tailUndos         []msgUndo
	entries           []*Entry
	sharedPrefix      int // prefix of entries aliased by a previously returned slice
	tipCallsCapEntry  *Entry
	tipBlocksCapEntry *Entry
	spoke             bool

	results        map[string]resultRecord
	watching       map[string]watchLoc
	starters       map[string]*decodedBlock
	firstCallLoc   map[string]callLoc
	extraCallLocs  map[string][]callLoc // nil unless a duplicate toolUseID occurs
	askByTarget    map[string][]callLoc
	queuedResolved map[string]QueuedState
	answerIDSeen   map[string]bool

	// Notice tracking for the committed prefix.
	prevNotices     []Notice
	byAfter         map[string][]int
	shownNotices    []bool
	noticeEmittedAt []int // -1 if not emitted in committed prefix; 0 for after==""; i for before msg i
	leadingNotices  []int

	// Last returned slice (may include ephemeral tail notices) for pointer reuse
	// and BuildDelta diffing.
	last         []*Entry
	prevTailFrom int

	// Per-build scratch state (kept across builds, tiny: only dirty items).
	newCallSrc   map[*ToolCall]*decodedBlock
	dirtyEntries []int
	dirtyAll     bool
	gen          uint64
}

// Reset drops all cached state and releases references to prior entries and blocks.
func (bl *Builder) Reset() {
	*bl = Builder{}
}

func (bl *Builder) ensureInit() {
	if bl.seenMsgs != nil {
		return
	}
	bl.seenMsgs = map[string]*seenMessage{}
	bl.results = map[string]resultRecord{}
	bl.watching = map[string]watchLoc{}
	bl.starters = map[string]*decodedBlock{}
	bl.firstCallLoc = map[string]callLoc{}
	bl.askByTarget = map[string][]callLoc{}
	bl.queuedResolved = map[string]QueuedState{}
	bl.answerIDSeen = map[string]bool{}
	bl.newCallSrc = map[*ToolCall]*decodedBlock{}
}

// detachEntries ensures writing to index touchLimit or shrinking below it
// will never mutate a slice previously returned to callers.
func (bl *Builder) detachEntries(touchLimit int) {
	if touchLimit >= bl.sharedPrefix {
		return
	}
	fresh := make([]*Entry, len(bl.entries), max(len(bl.entries)+16, touchLimit+16))
	copy(fresh, bl.entries)
	bl.entries = fresh
	bl.sharedPrefix = 0
}

func (bl *Builder) setEntry(idx int, e *Entry, u *msgUndo) {
	old := bl.entries[idx]
	if old == e {
		return
	}
	bl.tipCallsCapEntry = nil
	bl.tipBlocksCapEntry = nil
	bl.detachEntries(idx)
	if u != nil {
		u.entryPatches = append(u.entryPatches, entryUndo{idx: idx, prevEntry: old})
	}
	bl.entries[idx] = e
	bl.dirtyEntries = append(bl.dirtyEntries, idx)
}

func (bl *Builder) appendEntry(e *Entry) int {
	bl.tipCallsCapEntry = nil
	bl.tipBlocksCapEntry = nil
	idx := len(bl.entries)
	bl.entries = append(bl.entries, e)
	bl.dirtyEntries = append(bl.dirtyEntries, idx)
	return idx
}

func (bl *Builder) addCallLoc(id string, loc callLoc) {
	if _, exists := bl.firstCallLoc[id]; !exists {
		bl.firstCallLoc[id] = loc
		return
	}
	if bl.extraCallLocs == nil {
		bl.extraCallLocs = map[string][]callLoc{}
	}
	bl.extraCallLocs[id] = append(bl.extraCallLocs[id], loc)
}

func (bl *Builder) popCallLoc(id string) {
	if extra := bl.extraCallLocs[id]; len(extra) > 0 {
		if len(extra) == 1 {
			delete(bl.extraCallLocs, id)
		} else {
			extra[len(extra)-1] = callLoc{}
			bl.extraCallLocs[id] = extra[:len(extra)-1]
		}
		return
	}
	delete(bl.firstCallLoc, id)
}

func (bl *Builder) recordCallLoc(id string, loc callLoc, u *msgUndo) {
	bl.addCallLoc(id, loc)
	if u != nil {
		u.locIDs = append(u.locIDs, id)
	}
}

func (bl *Builder) recordAskTarget(target string, loc callLoc, u *msgUndo) {
	bl.askByTarget[target] = append(bl.askByTarget[target], loc)
	if u != nil {
		u.askAdds = append(u.askAdds, askTargetUndo{target: target, loc: loc})
	}
}

func (bl *Builder) setExtraRaw(idx int, content []protocol.ContentBlock) {
	if len(content) == 0 {
		return
	}
	if bl.extraRaws == nil {
		bl.extraRaws = map[int][]protocol.ContentBlock{}
	}
	bl.extraRaws[idx] = slices.Clone(content)
}

// popMessage rolls back the last committed tail message in strict LIFO order.
func (bl *Builder) popMessage() {
	bl.tipCallsCapEntry = nil
	bl.tipBlocksCapEntry = nil
	last := len(bl.stamps) - 1
	uIdx := len(bl.tailUndos) - 1
	u := &bl.tailUndos[uIdx]
	st := &bl.stamps[last]

	// Unmark notices emitted immediately before this message.
	for _, ni := range u.shownNotices {
		if ni < len(bl.shownNotices) {
			bl.shownNotices[ni] = false
			bl.noticeEmittedAt[ni] = -1
		}
	}

	// Restore bl.entries (reverse order of patches, then truncate).
	minTouch := u.prevEntriesLen
	for _, p := range u.entryPatches {
		if p.idx < minTouch {
			minTouch = p.idx
		}
	}
	if minTouch < bl.sharedPrefix {
		bl.detachEntries(minTouch)
	}
	for k := len(u.entryPatches) - 1; k >= 0; k-- {
		p := u.entryPatches[k]
		if p.idx < u.prevEntriesLen {
			bl.entries[p.idx] = p.prevEntry
			bl.dirtyEntries = append(bl.dirtyEntries, p.idx)
		}
	}
	if u.prevEntriesLen < len(bl.entries) {
		clear(bl.entries[u.prevEntriesLen:])
		bl.entries = bl.entries[:u.prevEntriesLen]
	}

	bl.spoke = u.prevSpoke

	for k := len(u.watchUndos) - 1; k >= 0; k-- {
		wu := u.watchUndos[k]
		if wu.hadPrev {
			bl.watching[wu.run] = wu.prev
		} else {
			delete(bl.watching, wu.run)
		}
	}
	for k := len(u.starterUndos) - 1; k >= 0; k-- {
		su := u.starterUndos[k]
		if su.hadPrev {
			bl.starters[su.id] = su.prev
		} else {
			delete(bl.starters, su.id)
		}
	}
	for k := len(u.resultUndos) - 1; k >= 0; k-- {
		ru := u.resultUndos[k]
		if ru.hadPrev {
			bl.results[ru.id] = ru.prev
		} else {
			delete(bl.results, ru.id)
		}
	}
	for k := len(u.locIDs) - 1; k >= 0; k-- {
		bl.popCallLoc(u.locIDs[k])
	}
	for k := len(u.askAdds) - 1; k >= 0; k-- {
		a := u.askAdds[k]
		locs := bl.askByTarget[a.target]
		if len(locs) <= 1 {
			delete(bl.askByTarget, a.target)
		} else {
			locs[len(locs)-1] = callLoc{}
			bl.askByTarget[a.target] = locs[:len(locs)-1]
		}
	}
	if ru := u.recordUndo; ru != nil {
		for k := len(ru.resolved) - 1; k >= 0; k-- {
			r := ru.resolved[k]
			if r.hadPrev {
				bl.queuedResolved[r.callID] = r.prev
			} else {
				delete(bl.queuedResolved, r.callID)
			}
		}
		if ru.addedAnswerID {
			delete(bl.answerIDSeen, ru.msgID)
		}
	}

	if st.flags&flagOwnsSeen != 0 {
		if s := bl.seenMsgs[st.id]; s != nil {
			s.refCount--
			if s.refCount <= 0 {
				s.refCount = 0
				s.ownerIdx = -1
				bl.maybeEvict = append(bl.maybeEvict, st.id)
			}
		}
	}
	if bl.extraRaws != nil {
		delete(bl.extraRaws, last)
	}

	*u = msgUndo{}
	bl.tailUndos = bl.tailUndos[:uIdx]
	bl.msgBlocks[last] = nil
	bl.msgBlocks = bl.msgBlocks[:last]
	*st = msgStamp{}
	bl.stamps = bl.stamps[:last]
}

// clearCommitted resets committed prefix state while preserving seenMsgs
// (with refCounts zeroed for lazy eviction after the build) and last.
func (bl *Builder) clearCommitted() {
	for i := range bl.stamps {
		if bl.stamps[i].flags&flagOwnsSeen != 0 {
			id := bl.stamps[i].id
			if s := bl.seenMsgs[id]; s != nil {
				s.refCount = 0
				s.ownerIdx = -1
				bl.maybeEvict = append(bl.maybeEvict, id)
			}
		}
	}
	clear(bl.stamps)
	bl.stamps = bl.stamps[:0]
	clear(bl.msgBlocks)
	bl.msgBlocks = bl.msgBlocks[:0]
	clear(bl.extraRaws)
	clear(bl.tailUndos)
	bl.tailUndos = bl.tailUndos[:0]
	bl.detachEntries(0)
	clear(bl.entries)
	bl.entries = bl.entries[:0]
	bl.tipCallsCapEntry = nil
	bl.tipBlocksCapEntry = nil
	bl.spoke = false
	bl.undoFloor = 0
	clear(bl.results)
	clear(bl.watching)
	clear(bl.starters)
	clear(bl.firstCallLoc)
	clear(bl.extraCallLocs)
	clear(bl.askByTarget)
	clear(bl.queuedResolved)
	clear(bl.answerIDSeen)
	bl.leadingNotices = bl.leadingNotices[:0]
	for i := range bl.shownNotices {
		bl.shownNotices[i] = false
		bl.noticeEmittedAt[i] = -1
	}
}

func (bl *Builder) flushEvictions() {
	for _, id := range bl.maybeEvict {
		if s := bl.seenMsgs[id]; s != nil && s.refCount == 0 {
			delete(bl.seenMsgs, id)
		}
	}
	clear(bl.maybeEvict)
	bl.maybeEvict = bl.maybeEvict[:0]
}

// decodeMessage decodes m's blocks, reusing cached decodedBlocks from seenMsgs
// when m.ID is unique and the raw JSON bytes match.
func (bl *Builder) decodeMessage(m *protocol.FactoryDroidMessage, msgIdx int) ([]*decodedBlock, bool) {
	if m.ID == "" {
		out := make([]*decodedBlock, len(m.Content))
		for i := range m.Content {
			out[i] = decodeBlock(m.Content[i], ":"+strconv.Itoa(i))
		}
		return out, false
	}
	seen := bl.seenMsgs[m.ID]
	if seen != nil && seen.refCount > 0 {
		out := make([]*decodedBlock, len(m.Content))
		for i := range m.Content {
			out[i] = decodeBlock(m.Content[i], m.ID+":"+strconv.Itoa(i))
		}
		return out, false
	}
	if seen == nil {
		seen = &seenMessage{}
		bl.seenMsgs[m.ID] = seen
	}
	seen.refCount = 1
	seen.ownerIdx = msgIdx
	if len(seen.blocks) > len(m.Content) {
		clear(seen.blocks[len(m.Content):])
		seen.blocks = seen.blocks[:len(m.Content)]
	}
	for len(seen.blocks) < len(m.Content) {
		seen.blocks = append(seen.blocks, nil)
	}
	for i := range m.Content {
		b := &m.Content[i]
		d := seen.blocks[i]
		if d == nil || d.typ != b.Type || len(d.raw) != len(b.Raw) ||
			(unsafe.SliceData(d.raw) != unsafe.SliceData(b.Raw) && !bytes.Equal(d.raw, b.Raw)) {
			seen.blocks[i] = decodeBlock(*b, m.ID+":"+strconv.Itoa(i))
		}
	}
	return seen.blocks, true
}

func (bl *Builder) reserveSeenID(m *protocol.FactoryDroidMessage, msgIdx int) bool {
	if m.ID == "" {
		return false
	}
	seen := bl.seenMsgs[m.ID]
	if seen != nil && seen.refCount > 0 {
		return false
	}
	if seen == nil {
		seen = &seenMessage{}
		bl.seenMsgs[m.ID] = seen
	}
	seen.refCount = 1
	seen.ownerIdx = msgIdx
	return true
}

// Build makes the transcript of the messages a Session shows, as the
// package's Build does.
func (bl *Builder) Build(messages []protocol.FactoryDroidMessage) []*Entry {
	return bl.BuildWithNoticesDelta(messages, nil).Entries
}

// BuildDelta is Build, also returning the lowest entry index that changed.
func (bl *Builder) BuildDelta(messages []protocol.FactoryDroidMessage) BuildDelta {
	return bl.BuildWithNoticesDelta(messages, nil)
}

// BuildWithNotices is Build with the Session's Notices (NoticeReader), each
// shown where it came, as what woke the Session.
func (bl *Builder) BuildWithNotices(messages []protocol.FactoryDroidMessage, notices []Notice) []*Entry {
	return bl.BuildWithNoticesDelta(messages, notices).Entries
}

// BuildWithNoticesDelta incrementally updates the transcript for messages and
// notices, returning the immutable Entry slice along with DirtyFrom and Changed.
func (bl *Builder) BuildWithNoticesDelta(messages []protocol.FactoryDroidMessage, notices []Notice) BuildDelta {
	if len(messages) == 0 && len(notices) == 0 {
		changed := len(bl.last) > 0
		bl.Reset()
		return BuildDelta{Entries: nil, DirtyFrom: 0, Changed: changed}
	}
	bl.ensureInit()
	defer clear(bl.newCallSrc)
	defer func() { bl.dirtyEntries = bl.dirtyEntries[:0] }()
	bl.dirtyAll = false

	// Step 1: Detect unchanged message prefix (zero allocations).
	prefixLen := 0
	if bl.canResume {
		n := min(len(messages), len(bl.stamps))
		for prefixLen < n {
			m := &messages[prefixLen]
			st := &bl.stamps[prefixLen]
			if !stampMatchesFast(st, m) && !bl.stampMatchesSlow(prefixLen, st, m) {
				break
			}
			prefixLen++
		}
	}

	// Step 2: Detect notice changes and determine earliest dirty message index.
	dirtyMsg := prefixLen
	noticesSame := len(notices) == len(bl.prevNotices)
	noticePrefix := 0
	{
		n := min(len(notices), len(bl.prevNotices))
		for noticePrefix < n && sameNotice(notices[noticePrefix], bl.prevNotices[noticePrefix]) {
			noticePrefix++
		}
		if noticePrefix != len(notices) || noticePrefix != len(bl.prevNotices) {
			noticesSame = false
		}
	}

	// Fast no-op path: exact same messages and exact same notices.
	if bl.canResume && prefixLen == len(messages) && len(bl.stamps) == len(messages) && noticesSame {
		return BuildDelta{Entries: bl.last, DirtyFrom: len(bl.last), Changed: false}
	}

	if !bl.canResume {
		dirtyMsg = 0
	} else if !noticesSame {
		for j := noticePrefix; j < len(bl.prevNotices); j++ {
			if at := bl.noticeEmittedAt[j]; at >= 0 && at < dirtyMsg {
				dirtyMsg = at
			}
		}
		for j := noticePrefix; j < len(notices); j++ {
			after := notices[j].after
			if after == "" {
				dirtyMsg = 0
				break
			}
			if s := bl.seenMsgs[after]; s != nil && s.refCount > 0 && s.ownerIdx >= 0 && s.ownerIdx < prefixLen {
				if target := s.ownerIdx + 1; target < dirtyMsg {
					dirtyMsg = target
				}
			}
		}
	}

	// Step 3: Roll back committed prefix to dirtyMsg (or batch-build from 0).
	if !bl.canResume || dirtyMsg == 0 || dirtyMsg < bl.undoFloor {
		if len(messages) > 8 {
			return bl.buildBatchAndCommit(messages, notices, false)
		}
		bl.clearCommitted()
		bl.dirtyAll = true
		dirtyMsg = 0
	} else {
		for len(bl.stamps) > dirtyMsg {
			bl.popMessage()
		}
	}

	// Step 4: Sync notice index tables if notices changed or we reset to 0.
	if !noticesSame || dirtyMsg == 0 {
		bl.syncNotices(notices, noticePrefix, dirtyMsg == 0)
	}

	if dirtyMsg == 0 && len(bl.byAfter) > 0 {
		bl.emitNoticesCommitted("", 0, nil)
	}

	// Step 5: Process dirty suffix messages[dirtyMsg:] one by one.
	needFallback := false
	for i := dirtyMsg; i < len(messages); i++ {
		if !bl.pushMessage(&messages[i], i) {
			needFallback = true
			break
		}
	}
	if needFallback {
		return bl.buildBatchAndCommit(messages, notices, true)
	}

	bl.canResume = true
	bl.flushEvictions()

	out, tailFrom := bl.finalizeWithTailNotices(messages, notices)
	return bl.commitResult(out, tailFrom)
}

func (bl *Builder) syncNotices(notices []Notice, noticePrefix int, resetAll bool) {
	if len(notices) == 0 {
		bl.prevNotices = bl.prevNotices[:0]
		clear(bl.byAfter)
		bl.shownNotices = bl.shownNotices[:0]
		bl.noticeEmittedAt = bl.noticeEmittedAt[:0]
		bl.leadingNotices = bl.leadingNotices[:0]
		return
	}
	bl.prevNotices = append(bl.prevNotices[:0], notices...)
	if bl.byAfter == nil {
		bl.byAfter = make(map[string][]int, len(notices))
	} else {
		clear(bl.byAfter)
	}
	for i, n := range notices {
		bl.byAfter[n.after] = append(bl.byAfter[n.after], i)
	}
	oldLen := len(bl.shownNotices)
	if cap(bl.shownNotices) < len(notices) {
		newShown := make([]bool, len(notices))
		newAt := make([]int, len(notices))
		if !resetAll {
			keep := min(noticePrefix, oldLen)
			copy(newShown[:keep], bl.shownNotices[:keep])
			copy(newAt[:keep], bl.noticeEmittedAt[:keep])
			for i := keep; i < len(notices); i++ {
				newAt[i] = -1
			}
		} else {
			for i := range newAt {
				newAt[i] = -1
			}
		}
		bl.shownNotices = newShown
		bl.noticeEmittedAt = newAt
	} else {
		bl.shownNotices = bl.shownNotices[:len(notices)]
		bl.noticeEmittedAt = bl.noticeEmittedAt[:len(notices)]
		start := 0
		if !resetAll {
			start = min(noticePrefix, oldLen)
		}
		for i := start; i < len(notices); i++ {
			bl.shownNotices[i] = false
			bl.noticeEmittedAt[i] = -1
		}
	}
	if resetAll {
		bl.leadingNotices = bl.leadingNotices[:0]
	}
}

func (bl *Builder) emitNoticesCommitted(afterID string, msgIdx int, u *msgUndo) {
	idxs := bl.byAfter[afterID]
	for _, ni := range idxs {
		if bl.shownNotices[ni] {
			continue
		}
		bl.shownNotices[ni] = true
		bl.noticeEmittedAt[ni] = msgIdx
		if u != nil {
			u.shownNotices = append(u.shownNotices, ni)
		} else {
			bl.leadingNotices = append(bl.leadingNotices, ni)
		}
		n := bl.resolveNotice(bl.prevNotices[ni])
		bl.appendWakeNoticeCommitted(n, u)
		bl.spoke = true
	}
}

func (bl *Builder) resolveNotice(n Notice) Notice {
	if n.Summary == "" || n.Kind != CommandEnded {
		if s := bl.starterSummary(n); s != "" {
			n.Summary = s
		}
	}
	return n
}

func (bl *Builder) appendWakeNoticeCommitted(n Notice, u *msgUndo) {
	if k := len(bl.entries); k > 0 && IsWake(bl.entries[k-1]) {
		old := bl.entries[k-1]
		e := *old
		e.CreatedAt = n.CreatedAt
		e.Blocks = slices.Clone(old.Blocks)
		e.Blocks[0].Notices = append(slices.Clone(old.Blocks[0].Notices), n)
		bl.setEntry(k-1, &e, u)
		return
	}
	id := "wake:" + n.ID
	bl.appendEntry(&Entry{
		ID:        id,
		User:      true,
		CreatedAt: n.CreatedAt,
		Blocks:    []Block{{Kind: Wake, ID: id, Notices: []Notice{n}}},
	})
}

// pushMessage advances committed state by one message m at index i.
// Returns false only when a rare lookahead-changing duplicate (duplicate
// tool_result overwriting an earlier Script/WaitForScript watcher's resultAt,
// or duplicate ask-user-answer:<call> ID) requires buildBatchAndCommit.
func (bl *Builder) pushMessage(m *protocol.FactoryDroidMessage, i int) bool {
	u := msgUndo{
		prevEntriesLen: len(bl.entries),
		prevSpoke:      bl.spoke,
	}
	const maxTailUndos = 128
	if len(bl.tailUndos) >= 2*maxTailUndos {
		drop := len(bl.tailUndos) - maxTailUndos
		copy(bl.tailUndos, bl.tailUndos[drop:])
		clear(bl.tailUndos[maxTailUndos:])
		bl.tailUndos = bl.tailUndos[:maxTailUndos]
		bl.undoFloor += drop
	}
	bl.stamps = append(bl.stamps, makeMsgStamp(m))
	bl.msgBlocks = append(bl.msgBlocks, nil)
	bl.tailUndos = append(bl.tailUndos, u)
	st := &bl.stamps[i]
	up := &bl.tailUndos[len(bl.tailUndos)-1]

	if len(bl.byAfter) > 0 && i > 0 {
		if prevID := bl.stamps[i-1].id; prevID != "" {
			bl.emitNoticesCommitted(prevID, i, up)
		}
	}

	// 1. Handle tool_result messages (Role == MessageRoleTool).
	if m.Role == protocol.MessageRoleTool {
		blocks, owns := bl.decodeMessage(m, i)
		bl.msgBlocks[i] = blocks
		if owns {
			st.flags |= flagOwnsSeen
		}
		for _, d := range blocks {
			if d.typ != protocol.ContentBlockTypeToolResult || !d.ok {
				continue
			}
			id := d.result.ToolUseID
			prev, hadPrev := bl.results[id]
			if hadPrev && bl.hasWatcherLoc(id) {
				return false
			}
			up.resultUndos = append(up.resultUndos, resultUndo{id: id, hadPrev: hadPrev, prev: prev})
			bl.results[id] = resultRecord{res: d.result, at: i, createdAt: m.CreatedAt}
			bl.patchToolResultByID(id, d.result, m.CreatedAt, up)
		}
	}

	// 2. Handle queued AskUser records and receipts.
	if qKind, callID, recs, state := parseQueuedMessage(m); qKind != queuedMsgNone {
		if st.flags&flagOwnsSeen == 0 && bl.msgBlocks[i] == nil {
			if bl.reserveSeenID(m, i) {
				st.flags |= flagOwnsSeen
			}
			bl.setExtraRaw(i, m.Content)
		}
		if qKind == queuedMsgRecord {
			if bl.answerIDSeen[m.ID] {
				return false
			}
			bl.answerIDSeen[m.ID] = true
		}
		ru := &recordUndo{
			msgID:         m.ID,
			addedAnswerID: qKind == queuedMsgRecord,
		}
		up.recordUndo = ru
		setResolved := func(cid string, st QueuedState) {
			prev, had := bl.queuedResolved[cid]
			ru.resolved = append(ru.resolved, resolvedUndo{
				callID:  cid,
				hadPrev: had,
				prev:    prev,
			})
			bl.queuedResolved[cid] = st
			if !had || prev != st {
				if askLocs := bl.askByTarget[cid]; len(askLocs) > 0 {
					bl.patchAskQueued(askLocs, up)
				}
			}
		}
		if len(recs) > 0 {
			for _, rec := range recs {
				if rec.ToolCallID != "" {
					setResolved(rec.ToolCallID, rec.Resolution())
				}
			}
			if _, ok := bl.queuedResolved[callID]; !ok {
				setResolved(callID, state)
			}
		} else {
			setResolved(callID, state)
		}
		if qKind == queuedMsgReceipt {
			return true
		}
		if len(recs) > 0 {
			if k := len(bl.entries); k > 0 && isRecordEntry(bl.entries[k-1]) {
				old := bl.entries[k-1]
				e := *old
				e.CreatedAt = m.CreatedAt
				e.Blocks = slices.Clone(old.Blocks)
				e.Blocks[0].Records = append(slices.Clone(old.Blocks[0].Records), recs...)
				bl.setEntry(k-1, &e, up)
				return true
			}
			bl.appendEntry(&Entry{
				ID:        m.ID,
				User:      true,
				CreatedAt: m.CreatedAt,
				Blocks:    []Block{{Kind: QueuedAnswers, ID: m.ID + ":0", Records: recs}},
			})
			return true
		}
	}

	role := m.Role
	notice := m.Visibility == protocol.MessageVisibilityUserOnly && (role == protocol.MessageRoleSystem || role == protocol.MessageRoleUser)
	if notice {
		role = protocol.MessageRoleAssistant
	}
	if role != protocol.MessageRoleUser && role != protocol.MessageRoleAssistant {
		if st.flags&flagOwnsSeen == 0 && bl.msgBlocks[i] == nil {
			if bl.reserveSeenID(m, i) {
				st.flags |= flagOwnsSeen
			}
			bl.setExtraRaw(i, m.Content)
		}
		return true
	}
	if m.IsUserVisible != nil && !*m.IsUserVisible {
		if st.flags&flagOwnsSeen == 0 && bl.msgBlocks[i] == nil {
			if bl.reserveSeenID(m, i) {
				st.flags |= flagOwnsSeen
			}
			bl.setExtraRaw(i, m.Content)
		}
		return true
	}

	if st.flags&flagOwnsSeen != 0 && bl.msgBlocks[i] == nil {
		if s := bl.seenMsgs[m.ID]; s != nil {
			s.refCount = 0
		}
		st.flags &^= flagOwnsSeen
		if bl.extraRaws != nil {
			delete(bl.extraRaws, i)
		}
	}
	blocks, owns := bl.decodeMessage(m, i)
	bl.msgBlocks[i] = blocks
	if owns {
		st.flags |= flagOwnsSeen
	}
	bl.processMessageBlocks(m, i, role, blocks, up, notice)
	return true
}

// processMessageBlocks turns a decoded user or assistant message's blocks into
// transcript entries, nested Script calls, or Wake entries. When u is non-nil
// (live tail mode), mutations to prior entries are copy-on-write and recorded
// in u for LIFO rollback; when u is nil (cold batch mode), batch-owned entries
// are mutated in place to avoid quadratic cloning.
func (bl *Builder) processMessageBlocks(m *protocol.FactoryDroidMessage, i int, role protocol.MessageRole, blocks []*decodedBlock, u *msgUndo, notice bool) {
	type localCallRec struct {
		useID          string
		localBlockIdx  int
		localCallIdx   int
		localNestedIdx int
		block          *decodedBlock
		isWatcher      bool
		isAskUser      bool
		run            string
		pendingTarget  string
	}
	type localWatch struct {
		call          *ToolCall
		localBlockIdx int
		localCallIdx  int
		useID         string
	}
	type pendingOwner struct {
		local     *localWatch
		committed watchLoc
		isLocal   bool
	}
	type committedNested struct {
		owner watchLoc
		call  *ToolCall
		block *decodedBlock
	}

	var newBlocks []Block
	var localCalls []localCallRec
	var localWatches map[string]*localWatch
	var committedNesteds []committedNested
	var bg []*ToolCall
	var bgBlocks []*decodedBlock
	var bgOwners []pendingOwner

	for _, d := range blocks {
		if !d.ok {
			continue
		}
		switch d.typ {
		case protocol.ContentBlockTypeText:
			text := d.text
			if role == protocol.MessageRoleAssistant {
				if d.leaked != "" {
					newBlocks = append(newBlocks, Block{Kind: Thinking, ID: d.id + ":thinking", Text: d.leaked, Streaming: d.streaming && d.reply == "", CreatedAt: m.CreatedAt})
				}
				text = d.reply
			}
			if text != "" {
				newBlocks = append(newBlocks, Block{Kind: Text, ID: d.id, Text: text, Streaming: d.streaming, CreatedAt: m.CreatedAt})
			}
		case protocol.ContentBlockTypeImage:
			newBlocks = append(newBlocks, Block{Kind: Picture, ID: d.id, Image: d.image, CreatedAt: m.CreatedAt})
		case protocol.ContentBlockTypeThinking:
			newBlocks = append(newBlocks, Block{Kind: Thinking, ID: d.id, Text: d.text, DurationMs: d.durationMs, Streaming: d.streaming, CreatedAt: m.CreatedAt})
		case protocol.ContentBlockTypeToolUse:
			use := d.use
			rr := bl.results[use.ID]
			res := rr.res
			call, run := bl.makeCall(d, res, m.CreatedAt, rr.createdAt)
			if use.Name == ScriptTool && use.ScriptExecution == nil || call.Input["fireAndForget"] == true {
				if u != nil {
					prevStarter, hadPrev := bl.starters[use.ID]
					u.starterUndos = append(u.starterUndos, starterUndo{id: use.ID, hadPrev: hadPrev, prev: prevStarter})
				}
				bl.starters[use.ID] = d
			}
			if use.ScriptExecution != nil {
				outerID := use.ScriptExecution.OuterToolUseID
				if lw := localWatches[outerID]; lw != nil {
					if rr, ok := bl.results[lw.useID]; bl.spoke && ok && rr.at < i {
						bg = append(bg, call)
						bgBlocks = append(bgBlocks, d)
						bgOwners = append(bgOwners, pendingOwner{local: lw, isLocal: true})
						continue
					}
					nestedIdx := len(lw.call.Nested)
					lw.call.Nested = append(lw.call.Nested, call)
					if call.EndedAt > lw.call.EndedAt {
						lw.call.EndedAt = call.EndedAt
					}
					localCalls = append(localCalls, localCallRec{
						useID:          use.ID,
						localBlockIdx:  lw.localBlockIdx,
						localCallIdx:   lw.localCallIdx,
						localNestedIdx: nestedIdx,
						block:          d,
						isAskUser:      use.Name == AskUserTool,
						pendingTarget:  askPendingTarget(use.Name, res),
					})
					continue
				}
				if w, ok := bl.watching[outerID]; ok {
					if rr, hasRes := bl.results[w.useID]; bl.spoke && hasRes && rr.at < i {
						bg = append(bg, call)
						bgBlocks = append(bgBlocks, d)
						bgOwners = append(bgOwners, pendingOwner{committed: w, isLocal: false})
						continue
					}
					committedNesteds = append(committedNesteds, committedNested{owner: w, call: call, block: d})
					continue
				}
			}
			if use.Name == TaskTool {
				bIdx := len(newBlocks)
				newBlocks = append(newBlocks, Block{Kind: Subagent, ID: d.id, Call: call, CreatedAt: m.CreatedAt})
				localCalls = append(localCalls, localCallRec{useID: use.ID, localBlockIdx: bIdx, localCallIdx: -1, localNestedIdx: -1, block: d})
				continue
			}
			if use.Name == SpecTool {
				bIdx := len(newBlocks)
				newBlocks = append(newBlocks, Block{Kind: Spec, ID: d.id, Call: call, CreatedAt: m.CreatedAt})
				localCalls = append(localCalls, localCallRec{useID: use.ID, localBlockIdx: bIdx, localCallIdx: -1, localNestedIdx: -1, block: d})
				continue
			}
			var bIdx, cIdx int
			if n := len(newBlocks); n > 0 && newBlocks[n-1].Kind == Tools {
				bIdx = n - 1
				cIdx = len(newBlocks[bIdx].Calls)
				newBlocks[bIdx].Calls = append(newBlocks[bIdx].Calls, call)
			} else {
				bIdx = n
				cIdx = 0
				newBlocks = append(newBlocks, Block{Kind: Tools, ID: d.id, Calls: []*ToolCall{call}, CreatedAt: m.CreatedAt})
			}
			localCalls = append(localCalls, localCallRec{
				useID:          use.ID,
				localBlockIdx:  bIdx,
				localCallIdx:   cIdx,
				localNestedIdx: -1,
				block:          d,
				isWatcher:      run != "",
				isAskUser:      use.Name == AskUserTool,
				run:            run,
				pendingTarget:  askPendingTarget(use.Name, res),
			})
			if run != "" {
				if localWatches == nil {
					localWatches = map[string]*localWatch{}
				}
				localWatches[run] = &localWatch{call: call, localBlockIdx: bIdx, localCallIdx: cIdx, useID: use.ID}
			}
		}
	}

	if notice {
		for k := range newBlocks {
			newBlocks[k].Notice = true
		}
	}

	if len(bg) > 0 {
		if len(newBlocks) == 0 {
			for _, cn := range committedNesteds {
				bl.appendNestedCommitted(cn.owner, cn.call, cn.block, i, u)
			}
			var wakeIdx, callOffset int
			if k := len(bl.entries); k > 0 && IsWake(bl.entries[k-1]) {
				wakeIdx = k - 1
				old := bl.entries[wakeIdx]
				callOffset = len(old.Blocks[0].Calls)
				if u != nil {
					e := *old
					e.CreatedAt = m.CreatedAt
					e.Blocks = slices.Clone(old.Blocks)
					e.Blocks[0].Calls = append(slices.Clone(old.Blocks[0].Calls), bg...)
					bl.setEntry(wakeIdx, &e, u)
				} else {
					old.Blocks[0].Calls = append(old.Blocks[0].Calls, bg...)
					old.CreatedAt = m.CreatedAt
				}
			} else {
				id := "wake:" + bg[0].Use.ID
				e := &Entry{
					ID:        id,
					User:      true,
					CreatedAt: m.CreatedAt,
					Blocks:    []Block{{Kind: Wake, ID: id, Calls: bg}},
				}
				if u != nil {
					wakeIdx = bl.appendEntry(e)
				} else {
					wakeIdx = len(bl.entries)
					bl.entries = append(bl.entries, e)
				}
			}
			for k, c := range bg {
				loc := callLoc{
					entryIdx:  wakeIdx,
					blockIdx:  0,
					callIdx:   callOffset + k,
					nestedIdx: -1,
					msgIdx:    i,
					block:     bgBlocks[k],
					isAskUser: c.Use.Name == AskUserTool,
				}
				bl.recordCallLoc(c.Use.ID, loc, u)
				if loc.isAskUser {
					bl.recordAskTarget(c.Use.ID, loc, u)
					if pt := askPendingTarget(c.Use.Name, c.Result); pt != "" {
						bl.recordAskTarget(pt, loc, u)
					}
				}
			}
			return
		}
		for k, c := range bg {
			d := bgBlocks[k]
			o := bgOwners[k]
			if o.isLocal {
				nestedIdx := len(o.local.call.Nested)
				o.local.call.Nested = append(o.local.call.Nested, c)
				if c.EndedAt > o.local.call.EndedAt {
					o.local.call.EndedAt = c.EndedAt
				}
				localCalls = append(localCalls, localCallRec{
					useID:          c.Use.ID,
					localBlockIdx:  o.local.localBlockIdx,
					localCallIdx:   o.local.localCallIdx,
					localNestedIdx: nestedIdx,
					block:          d,
					isAskUser:      c.Use.Name == AskUserTool,
					pendingTarget:  askPendingTarget(c.Use.Name, c.Result),
				})
			} else {
				committedNesteds = append(committedNesteds, committedNested{owner: o.committed, call: c, block: d})
			}
		}
	}

	for _, cn := range committedNesteds {
		bl.appendNestedCommitted(cn.owner, cn.call, cn.block, i, u)
	}

	if len(newBlocks) == 0 {
		return
	}

	isError := m.IsError != nil && *m.IsError
	user := role == protocol.MessageRoleUser
	bl.spoke = user || newBlocks[len(newBlocks)-1].Kind == Text

	var entryIdx, blockOffset, firstToolsCallOffset int
	mergedFirstTools := false

	if k := len(bl.entries); !user && k > 0 && !bl.entries[k-1].User {
		entryIdx = k - 1
		old := bl.entries[entryIdx]
		lastOld := len(old.Blocks) - 1
		if newBlocks[0].Kind == Tools && old.Blocks[lastOld].Kind == Tools {
			mergedFirstTools = true
			blockOffset = lastOld
			firstToolsCallOffset = len(old.Blocks[lastOld].Calls)
			if u != nil {
				e := *old
				if !notice {
					e.CreatedAt = m.CreatedAt
				}
				e.IsError = e.IsError || isError
				needCalls := firstToolsCallOffset + len(newBlocks[0].Calls)
				var mergedCalls []*ToolCall
				if old == bl.tipCallsCapEntry && cap(old.Blocks[lastOld].Calls) >= needCalls {
					mergedCalls = append(old.Blocks[lastOld].Calls, newBlocks[0].Calls...)
				} else {
					newCap := max(needCalls, firstToolsCallOffset*2, 8)
					mergedCalls = make([]*ToolCall, needCalls, newCap)
					copy(mergedCalls, old.Blocks[lastOld].Calls)
					copy(mergedCalls[firstToolsCallOffset:], newBlocks[0].Calls)
				}
				needBlocks := len(old.Blocks) + len(newBlocks) - 1
				var mergedBlocks []Block
				if len(newBlocks) == 1 && len(old.Blocks) == 1 {
					mergedBlocks = []Block{old.Blocks[0]}
				} else {
					newCap := needBlocks
					if newCap > len(old.Blocks) {
						newCap = max(needBlocks, len(old.Blocks)*2, 4)
					}
					mergedBlocks = make([]Block, needBlocks, newCap)
					copy(mergedBlocks, old.Blocks)
					copy(mergedBlocks[len(old.Blocks):], newBlocks[1:])
				}
				mergedBlocks[lastOld].Calls = mergedCalls
				e.Blocks = mergedBlocks
				bl.setEntry(entryIdx, &e, u)
				if entryIdx == len(bl.entries)-1 {
					bl.tipCallsCapEntry = &e
					if len(newBlocks) > 1 {
						bl.tipBlocksCapEntry = &e
					}
				}
			} else {
				old.Blocks[lastOld].Calls = append(old.Blocks[lastOld].Calls, newBlocks[0].Calls...)
				old.Blocks = append(old.Blocks, newBlocks[1:]...)
				if !notice {
					old.CreatedAt = m.CreatedAt
				}
				old.IsError = old.IsError || isError
			}
		} else {
			blockOffset = len(old.Blocks)
			if u != nil {
				e := *old
				if !notice {
					e.CreatedAt = m.CreatedAt
				}
				e.IsError = e.IsError || isError
				needBlocks := len(old.Blocks) + len(newBlocks)
				var mergedBlocks []Block
				if old == bl.tipBlocksCapEntry && cap(old.Blocks) >= needBlocks {
					mergedBlocks = append(old.Blocks, newBlocks...)
				} else {
					newCap := max(needBlocks, len(old.Blocks)*2, 4)
					mergedBlocks = make([]Block, needBlocks, newCap)
					copy(mergedBlocks, old.Blocks)
					copy(mergedBlocks[len(old.Blocks):], newBlocks)
				}
				e.Blocks = mergedBlocks
				bl.setEntry(entryIdx, &e, u)
				if entryIdx == len(bl.entries)-1 {
					bl.tipBlocksCapEntry = &e
				}
			} else {
				old.Blocks = append(old.Blocks, newBlocks...)
				if !notice {
					old.CreatedAt = m.CreatedAt
				}
				old.IsError = old.IsError || isError
			}
		}
	} else {
		e := &Entry{
			ID:        m.ID,
			User:      user,
			Blocks:    newBlocks,
			CreatedAt: m.CreatedAt,
			IsError:   isError,
		}
		if u != nil {
			entryIdx = bl.appendEntry(e)
		} else {
			entryIdx = len(bl.entries)
			bl.entries = append(bl.entries, e)
		}
	}

	for _, rc := range localCalls {
		bIdx := blockOffset + rc.localBlockIdx
		cIdx := rc.localCallIdx
		if mergedFirstTools && rc.localBlockIdx == 0 {
			cIdx += firstToolsCallOffset
		}
		loc := callLoc{
			entryIdx:  entryIdx,
			blockIdx:  bIdx,
			callIdx:   cIdx,
			nestedIdx: rc.localNestedIdx,
			msgIdx:    i,
			block:     rc.block,
			isWatcher: rc.isWatcher,
			isAskUser: rc.isAskUser,
		}
		bl.recordCallLoc(rc.useID, loc, u)
		if rc.isWatcher {
			if u != nil {
				prevW, hadPrev := bl.watching[rc.run]
				u.watchUndos = append(u.watchUndos, watchUndo{run: rc.run, hadPrev: hadPrev, prev: prevW})
			}
			bl.watching[rc.run] = watchLoc{entryIdx: entryIdx, blockIdx: bIdx, callIdx: cIdx, useID: rc.useID}
		}
		if rc.isAskUser {
			bl.recordAskTarget(rc.useID, loc, u)
			if rc.pendingTarget != "" {
				bl.recordAskTarget(rc.pendingTarget, loc, u)
			}
		}
	}
}

func askPendingTarget(toolName string, res *protocol.ToolResult) string {
	if toolName != AskUserTool || res == nil {
		return ""
	}
	return pendingTargetOf(res)
}

func (bl *Builder) makeCall(d *decodedBlock, result *protocol.ToolResult, startedAt, resultAt float64) (*ToolCall, string) {
	c := ToolCall{Use: d.use, Input: d.input, RawInput: d.rawInput, Keys: d.keys, Result: result, StartedAt: startedAt}
	if result != nil && resultAt > 0 {
		c.EndedAt = resultAt
	}
	c.Queued = queuedStateOf(&c, bl.queuedResolved)
	run, nested := ScriptWatchOf(d.use, c.Input, bl.knownScriptRun)
	if p := d.call; run == "" && p != nil && p.Result == c.Result && p.Queued == c.Queued && !p.Lifecycle && !p.WaitNested && p.Nested == nil && p.StartedAt == c.StartedAt && p.EndedAt == c.EndedAt {
		return p, ""
	}
	c.Lifecycle = run != ""
	c.WaitNested = nested
	call := new(ToolCall)
	*call = c
	bl.newCallSrc[call] = d
	return call, run
}

func (bl *Builder) knownScriptRun(id string) bool {
	d := bl.starters[id]
	return d != nil && d.use.Name == ScriptTool && d.use.ScriptExecution == nil
}

func (bl *Builder) hasWatcherLoc(useID string) bool {
	if loc, ok := bl.firstCallLoc[useID]; ok && loc.isWatcher {
		return true
	}
	for _, loc := range bl.extraCallLocs[useID] {
		if loc.isWatcher {
			return true
		}
	}
	return false
}

func (bl *Builder) findOwnerBlock(useID string, entryIdx, blockIdx, callIdx int) *decodedBlock {
	if loc, ok := bl.firstCallLoc[useID]; ok && loc.entryIdx == entryIdx && loc.blockIdx == blockIdx && loc.callIdx == callIdx && loc.nestedIdx < 0 {
		return loc.block
	}
	for _, loc := range bl.extraCallLocs[useID] {
		if loc.entryIdx == entryIdx && loc.blockIdx == blockIdx && loc.callIdx == callIdx && loc.nestedIdx < 0 {
			return loc.block
		}
	}
	return nil
}

// patchCall replaces the single ToolCall at loc with the value returned by fn,
// copy-on-writing only the path from its Entry down to the call.
func (bl *Builder) patchCall(loc callLoc, fn func(*ToolCall) *ToolCall, u *msgUndo) {
	oldEntry := bl.entries[loc.entryIdx]
	var oldCall *ToolCall
	if loc.callIdx < 0 {
		oldCall = oldEntry.Blocks[loc.blockIdx].Call
	} else if loc.nestedIdx < 0 {
		oldCall = oldEntry.Blocks[loc.blockIdx].Calls[loc.callIdx]
	} else {
		oldCall = oldEntry.Blocks[loc.blockIdx].Calls[loc.callIdx].Nested[loc.nestedIdx]
	}
	newCall := fn(oldCall)
	if newCall == oldCall {
		return
	}
	if loc.block != nil {
		bl.newCallSrc[newCall] = loc.block
	}
	e := *oldEntry
	e.Blocks = slices.Clone(oldEntry.Blocks)
	if loc.callIdx < 0 {
		e.Blocks[loc.blockIdx].Call = newCall
	} else if loc.nestedIdx < 0 {
		calls := slices.Clone(oldEntry.Blocks[loc.blockIdx].Calls)
		calls[loc.callIdx] = newCall
		e.Blocks[loc.blockIdx].Calls = calls
	} else {
		oldOwner := oldEntry.Blocks[loc.blockIdx].Calls[loc.callIdx]
		newOwner := new(ToolCall)
		*newOwner = *oldOwner
		newOwner.Nested = slices.Clone(oldOwner.Nested)
		newOwner.Nested[loc.nestedIdx] = newCall
		if ownerBlock := bl.findOwnerBlock(oldOwner.Use.ID, loc.entryIdx, loc.blockIdx, loc.callIdx); ownerBlock != nil {
			bl.newCallSrc[newOwner] = ownerBlock
		}
		calls := slices.Clone(oldEntry.Blocks[loc.blockIdx].Calls)
		calls[loc.callIdx] = newOwner
		e.Blocks[loc.blockIdx].Calls = calls
	}
	bl.setEntry(loc.entryIdx, &e, u)
}

func maxNestedEndedAt(nested []*ToolCall) float64 {
	var end float64
	for _, n := range nested {
		if n != nil && n.EndedAt > end {
			end = n.EndedAt
		}
	}
	return end
}

func (bl *Builder) callAtLoc(loc callLoc) *ToolCall {
	if loc.entryIdx < 0 || loc.entryIdx >= len(bl.entries) {
		return nil
	}
	e := bl.entries[loc.entryIdx]
	if loc.blockIdx < 0 || loc.blockIdx >= len(e.Blocks) {
		return nil
	}
	b := &e.Blocks[loc.blockIdx]
	if loc.callIdx < 0 {
		return b.Call
	}
	if loc.callIdx >= len(b.Calls) {
		return nil
	}
	c := b.Calls[loc.callIdx]
	if loc.nestedIdx >= 0 {
		if loc.nestedIdx >= len(c.Nested) {
			return nil
		}
		return c.Nested[loc.nestedIdx]
	}
	return c
}

func (bl *Builder) callEndedAt(call *ToolCall, id string) float64 {
	end := maxNestedEndedAt(call.Nested)
	if call.Result != nil {
		if rec, ok := bl.results[id]; ok && rec.createdAt > end {
			end = rec.createdAt
		}
	}
	return end
}

func (bl *Builder) patchToolResultLoc(loc callLoc, res *protocol.ToolResult, resultAt float64, u *msgUndo) {
	bl.patchCall(loc, func(old *ToolCall) *ToolCall {
		next := *old
		next.Result = res
		if resultAt > 0 {
			next.EndedAt = resultAt
		}
		if end := maxNestedEndedAt(next.Nested); end > next.EndedAt {
			next.EndedAt = end
		}
		if loc.isAskUser {
			next.Queued = queuedStateOf(&next, bl.queuedResolved)
		}
		if next.Result == old.Result && next.Queued == old.Queued && next.EndedAt == old.EndedAt {
			return old
		}
		c := new(ToolCall)
		*c = next
		return c
	}, u)
	if loc.nestedIdx >= 0 {
		if child := bl.callAtLoc(loc); child != nil {
			ownerID := ""
			if e := bl.entries[loc.entryIdx]; loc.blockIdx >= 0 && loc.blockIdx < len(e.Blocks) {
				b := &e.Blocks[loc.blockIdx]
				if loc.callIdx >= 0 && loc.callIdx < len(b.Calls) {
					ownerID = b.Calls[loc.callIdx].Use.ID
				}
			}
			ownerLoc := callLoc{entryIdx: loc.entryIdx, blockIdx: loc.blockIdx, callIdx: loc.callIdx, nestedIdx: -1}
			if ownerID != "" {
				ownerLoc.block = bl.findOwnerBlock(ownerID, loc.entryIdx, loc.blockIdx, loc.callIdx)
			}
			bl.patchCall(ownerLoc, func(old *ToolCall) *ToolCall {
				end := bl.callEndedAt(old, ownerID)
				if end == old.EndedAt {
					return old
				}
				c := new(ToolCall)
				*c = *old
				c.EndedAt = end
				return c
			}, u)
		}
	}
	if loc.isAskUser {
		if pt := pendingTargetOf(res); pt != "" {
			bl.recordAskTarget(pt, loc, u)
		}
	}
}

func (bl *Builder) patchToolResultByID(id string, res *protocol.ToolResult, resultAt float64, u *msgUndo) {
	if loc, ok := bl.firstCallLoc[id]; ok {
		bl.patchToolResultLoc(loc, res, resultAt, u)
	}
	for _, loc := range bl.extraCallLocs[id] {
		bl.patchToolResultLoc(loc, res, resultAt, u)
	}
}

func (bl *Builder) patchAskQueued(locs []callLoc, u *msgUndo) {
	for _, loc := range locs {
		bl.patchCall(loc, func(old *ToolCall) *ToolCall {
			q := queuedStateOf(old, bl.queuedResolved)
			if q == old.Queued {
				return old
			}
			c := new(ToolCall)
			*c = *old
			c.Queued = q
			return c
		}, u)
	}
}

func (bl *Builder) appendNestedCommitted(owner watchLoc, call *ToolCall, d *decodedBlock, msgIdx int, u *msgUndo) {
	oldEntry := bl.entries[owner.entryIdx]
	oldOwner := oldEntry.Blocks[owner.blockIdx].Calls[owner.callIdx]
	nestedIdx := len(oldOwner.Nested)

	if u != nil {
		newOwner := new(ToolCall)
		*newOwner = *oldOwner
		newOwner.Nested = append(slices.Clone(oldOwner.Nested), call)
		if call.EndedAt > newOwner.EndedAt {
			newOwner.EndedAt = call.EndedAt
		}
		if ownerBlock := bl.findOwnerBlock(owner.useID, owner.entryIdx, owner.blockIdx, owner.callIdx); ownerBlock != nil {
			bl.newCallSrc[newOwner] = ownerBlock
		}
		e := *oldEntry
		e.Blocks = slices.Clone(oldEntry.Blocks)
		calls := slices.Clone(oldEntry.Blocks[owner.blockIdx].Calls)
		calls[owner.callIdx] = newOwner
		e.Blocks[owner.blockIdx].Calls = calls
		bl.setEntry(owner.entryIdx, &e, u)
	} else {
		oldOwner.Nested = append(oldOwner.Nested, call)
		if call.EndedAt > oldOwner.EndedAt {
			oldOwner.EndedAt = call.EndedAt
		}
	}

	loc := callLoc{
		entryIdx:  owner.entryIdx,
		blockIdx:  owner.blockIdx,
		callIdx:   owner.callIdx,
		nestedIdx: nestedIdx,
		msgIdx:    msgIdx,
		block:     d,
		isAskUser: call.Use.Name == AskUserTool,
	}
	bl.recordCallLoc(call.Use.ID, loc, u)
	if loc.isAskUser {
		bl.recordAskTarget(call.Use.ID, loc, u)
		if pt := askPendingTarget(call.Use.Name, call.Result); pt != "" {
			bl.recordAskTarget(pt, loc, u)
		}
	}
}

// finalizeWithTailNotices applies notices anchored to the last message ID and
// any orphan notices on an ephemeral overlay so committed bl.entries stays clean.
func (bl *Builder) finalizeWithTailNotices(messages []protocol.FactoryDroidMessage, notices []Notice) ([]*Entry, int) {
	if len(notices) == 0 {
		return bl.entries[:len(bl.entries):len(bl.entries)], len(bl.entries)
	}
	var tail []int
	var tailSeen []bool
	addTail := func(ni int) {
		if bl.shownNotices[ni] {
			return
		}
		if tailSeen == nil {
			tailSeen = make([]bool, len(notices))
		}
		if tailSeen[ni] {
			return
		}
		tailSeen[ni] = true
		tail = append(tail, ni)
	}
	if len(messages) > 0 {
		if lastID := messages[len(messages)-1].ID; lastID != "" {
			for _, ni := range bl.byAfter[lastID] {
				addTail(ni)
			}
		}
	}
	for i := range notices {
		addTail(i)
	}
	if len(tail) == 0 {
		return bl.entries[:len(bl.entries):len(bl.entries)], len(bl.entries)
	}

	out := make([]*Entry, len(bl.entries), len(bl.entries)+1)
	copy(out, bl.entries)
	tailFrom := len(bl.entries)

	var wakeEntry *Entry
	var wakeIdx int
	if k := len(out); k > 0 && IsWake(out[k-1]) {
		wakeIdx = k - 1
		old := out[wakeIdx]
		e := *old
		e.Blocks = slices.Clone(old.Blocks)
		buf := make([]Notice, len(old.Blocks[0].Notices), len(old.Blocks[0].Notices)+len(tail))
		copy(buf, old.Blocks[0].Notices)
		e.Blocks[0].Notices = buf
		wakeEntry = &e
		out[wakeIdx] = wakeEntry
		tailFrom = wakeIdx
	} else {
		first := bl.resolveNotice(notices[tail[0]])
		id := "wake:" + first.ID
		wakeIdx = len(out)
		wakeEntry = &Entry{
			ID:        id,
			User:      true,
			CreatedAt: first.CreatedAt,
			Blocks:    []Block{{Kind: Wake, ID: id, Notices: make([]Notice, 0, len(tail))}},
		}
		out = append(out, wakeEntry)
	}
	for _, ni := range tail {
		n := bl.resolveNotice(notices[ni])
		wakeEntry.CreatedAt = n.CreatedAt
		wakeEntry.Blocks[0].Notices = append(wakeEntry.Blocks[0].Notices, n)
	}
	bl.dirtyEntries = append(bl.dirtyEntries, wakeIdx)
	return out[:len(out):len(out)], tailFrom
}

// commitResult canonicalizes dirty ToolCall and Entry pointers against bl.last
// and computes the exact BuildDelta.
func (bl *Builder) commitResult(out []*Entry, tailFrom int) BuildDelta {
	prevLast := bl.last
	sharesCommitted := len(out) > 0 && len(bl.entries) > 0 && &out[0] == &bl.entries[0]

	var byID map[string]*Entry
	previous := func(i int, id string) *Entry {
		if i < len(prevLast) && prevLast[i].ID == id {
			return prevLast[i]
		}
		if byID == nil {
			byID = make(map[string]*Entry, len(prevLast))
			for _, e := range prevLast {
				byID[e.ID] = e
			}
		}
		return byID[id]
	}

	canonicalizeEntry := func(idx int) {
		e := out[idx]
		if len(bl.newCallSrc) > 0 {
			for j := range e.Blocks {
				b := &e.Blocks[j]
				if b.Kind == Tools || b.Kind == Wake {
					for k, c := range b.Calls {
						if bl.newCallSrc[c] != nil {
							b.Calls[k] = bl.canonical(c)
						}
					}
				}
				if b.Call != nil && bl.newCallSrc[b.Call] != nil {
					b.Call = bl.canonical(b.Call)
				}
			}
		}
		if old := previous(idx, e.ID); old != nil && old != e && sameEntry(old, e) {
			out[idx] = old
			if idx < tailFrom && idx < len(bl.entries) && bl.entries[idx] != old {
				bl.detachEntries(idx)
				bl.entries[idx] = old
			}
		}
	}

	if bl.dirtyAll {
		for idx := range out {
			canonicalizeEntry(idx)
		}
	} else {
		if len(bl.dirtyEntries) > 1 {
			slices.Sort(bl.dirtyEntries)
			bl.dirtyEntries = slices.Compact(bl.dirtyEntries)
		}
		for _, idx := range bl.dirtyEntries {
			if idx >= 0 && idx < len(out) {
				canonicalizeEntry(idx)
			}
		}
	}

	minCommon := min(len(out), len(prevLast))
	changed := len(out) != len(prevLast)
	dirtyFrom := minCommon

	if bl.dirtyAll {
		for i := range minCommon {
			if out[i] != prevLast[i] {
				changed = true
				dirtyFrom = i
				break
			}
		}
	} else {
		for _, idx := range bl.dirtyEntries {
			if idx >= 0 && idx < len(out) {
				if idx >= len(prevLast) || out[idx] != prevLast[idx] {
					changed = true
					if idx < dirtyFrom {
						dirtyFrom = idx
					}
				}
			}
		}
		for idx := bl.prevTailFrom; idx < minCommon; idx++ {
			if out[idx] != prevLast[idx] {
				changed = true
				if idx < dirtyFrom {
					dirtyFrom = idx
				}
				break
			}
		}
	}

	bl.prevTailFrom = tailFrom
	if !changed {
		if sharesCommitted && len(prevLast) > 0 && len(bl.entries) > 0 && &prevLast[0] == &bl.entries[0] {
			bl.sharedPrefix = max(bl.sharedPrefix, len(prevLast))
		}
		return BuildDelta{Entries: prevLast, DirtyFrom: len(prevLast), Changed: false}
	}

	if len(out) == 0 {
		out = nil
	} else if sharesCommitted {
		bl.sharedPrefix = len(out)
	}
	bl.last = out
	return BuildDelta{Entries: out, DirtyFrom: dirtyFrom, Changed: true}
}

// buildBatchAndCommit builds messages[0:batchEnd] in place (linear O(N) with
// zero per-message undo logs and zero quadratic Block cloning), then runs
// incremental pushMessage on any remaining tail messages[batchEnd:] so both
// immediate tail streaming updates and future appends run in O(1).
func (bl *Builder) buildBatchAndCommit(messages []protocol.FactoryDroidMessage, notices []Notice, fullTwoPass bool) BuildDelta {
	bl.clearCommitted()
	bl.dirtyAll = true
	clear(bl.newCallSrc)
	bl.dirtyEntries = bl.dirtyEntries[:0]
	bl.gen++

	batchEnd := len(messages)
	if !fullTwoPass && len(messages) > 2 {
		batchEnd = len(messages) - 2
	}

	// Reserve headroom (+64) so live appends right after a cold load do not
	// immediately trigger a 2x slice doubling of stamps/msgBlocks.
	wantCap := len(messages) + 64
	if cap(bl.stamps) < len(messages) {
		bl.stamps = make([]msgStamp, 0, wantCap)
	}
	if cap(bl.msgBlocks) < len(messages) {
		bl.msgBlocks = make([][]*decodedBlock, 0, wantCap)
	}

	// Pass 1 over messages[0:batchEnd]: collect tool results and queued records.
	for i := range batchEnd {
		m := &messages[i]
		if m.Role != protocol.MessageRoleTool {
			continue
		}
		seen := bl.seenMsgs[m.ID]
		var blocks []*decodedBlock
		if m.ID == "" || seen != nil && seen.gen == bl.gen {
			blocks = make([]*decodedBlock, len(m.Content))
			for j := range m.Content {
				blocks[j] = decodeBlock(m.Content[j], m.ID+":"+strconv.Itoa(j))
			}
		} else {
			if seen == nil {
				seen = &seenMessage{}
				bl.seenMsgs[m.ID] = seen
			}
			seen.gen = bl.gen
			if len(seen.blocks) > len(m.Content) {
				clear(seen.blocks[len(m.Content):])
				seen.blocks = seen.blocks[:len(m.Content)]
			}
			for len(seen.blocks) < len(m.Content) {
				seen.blocks = append(seen.blocks, nil)
			}
			for j := range m.Content {
				b := &m.Content[j]
				d := seen.blocks[j]
				if d == nil || d.typ != b.Type || len(d.raw) != len(b.Raw) ||
					(unsafe.SliceData(d.raw) != unsafe.SliceData(b.Raw) && !bytes.Equal(d.raw, b.Raw)) {
					seen.blocks[j] = decodeBlock(*b, m.ID+":"+strconv.Itoa(j))
				}
			}
			blocks = seen.blocks
		}
		for _, d := range blocks {
			if d.typ == protocol.ContentBlockTypeToolResult && d.ok {
				bl.results[d.result.ToolUseID] = resultRecord{res: d.result, at: i, createdAt: m.CreatedAt}
			}
		}
	}

	records, resolved := queuedRecords(messages[:batchEnd])
	for k, v := range resolved {
		bl.queuedResolved[k] = v
	}

	bl.syncNotices(notices, 0, true)
	emitBatchNotices := func(afterID string, msgIdx int) {
		for _, ni := range bl.byAfter[afterID] {
			if bl.shownNotices[ni] {
				continue
			}
			bl.shownNotices[ni] = true
			bl.noticeEmittedAt[ni] = msgIdx
			n := bl.resolveNotice(bl.prevNotices[ni])
			if k := len(bl.entries); k > 0 && IsWake(bl.entries[k-1]) {
				e := bl.entries[k-1]
				e.CreatedAt = n.CreatedAt
				e.Blocks[0].Notices = append(e.Blocks[0].Notices, n)
			} else {
				id := "wake:" + n.ID
				bl.entries = append(bl.entries, &Entry{
					ID:        id,
					User:      true,
					CreatedAt: n.CreatedAt,
					Blocks:    []Block{{Kind: Wake, ID: id, Notices: []Notice{n}}},
				})
			}
			bl.spoke = true
		}
	}
	if len(bl.byAfter) > 0 {
		emitBatchNotices("", 0)
	}

	// Pass 2 over messages[0:batchEnd]: build entries in place without cloning.
	for i := range batchEnd {
		m := &messages[i]
		bl.stamps = append(bl.stamps, makeMsgStamp(m))
		bl.msgBlocks = append(bl.msgBlocks, nil)
		st := &bl.stamps[i]

		if len(bl.byAfter) > 0 && i > 0 {
			if prevID := bl.stamps[i-1].id; prevID != "" {
				emitBatchNotices(prevID, i)
			}
		}

		if m.Role == protocol.MessageRoleTool {
			blocks, owns := bl.decodeMessage(m, i)
			bl.msgBlocks[i] = blocks
			if owns {
				st.flags |= flagOwnsSeen
			}
		}

		if isReceipt(*m) {
			if st.flags&flagOwnsSeen == 0 && bl.msgBlocks[i] == nil {
				if bl.reserveSeenID(m, i) {
					st.flags |= flagOwnsSeen
				}
				bl.setExtraRaw(i, m.Content)
			}
			continue
		}
		if strings.HasPrefix(m.ID, askUserAnswerPrefix) {
			bl.answerIDSeen[m.ID] = true
		}
		if recs := records[m.ID]; recs != nil {
			if st.flags&flagOwnsSeen == 0 && bl.msgBlocks[i] == nil {
				if bl.reserveSeenID(m, i) {
					st.flags |= flagOwnsSeen
				}
				bl.setExtraRaw(i, m.Content)
			}
			if k := len(bl.entries); k > 0 && isRecordEntry(bl.entries[k-1]) {
				prev := bl.entries[k-1]
				prev.Blocks[0].Records = append(prev.Blocks[0].Records, recs...)
				prev.CreatedAt = m.CreatedAt
			} else {
				bl.entries = append(bl.entries, &Entry{
					ID:        m.ID,
					User:      true,
					CreatedAt: m.CreatedAt,
					Blocks:    []Block{{Kind: QueuedAnswers, ID: m.ID + ":0", Records: slices.Clone(recs)}},
				})
			}
			continue
		}

		role := m.Role
		notice := m.Visibility == protocol.MessageVisibilityUserOnly && (role == protocol.MessageRoleSystem || role == protocol.MessageRoleUser)
		if notice {
			role = protocol.MessageRoleAssistant
		}
		if role != protocol.MessageRoleUser && role != protocol.MessageRoleAssistant {
			if st.flags&flagOwnsSeen == 0 && bl.msgBlocks[i] == nil {
				if bl.reserveSeenID(m, i) {
					st.flags |= flagOwnsSeen
				}
				bl.setExtraRaw(i, m.Content)
			}
			continue
		}
		if m.IsUserVisible != nil && !*m.IsUserVisible {
			if st.flags&flagOwnsSeen == 0 && bl.msgBlocks[i] == nil {
				if bl.reserveSeenID(m, i) {
					st.flags |= flagOwnsSeen
				}
				bl.setExtraRaw(i, m.Content)
			}
			continue
		}

		blocks, owns := bl.decodeMessage(m, i)
		bl.msgBlocks[i] = blocks
		if owns {
			st.flags |= flagOwnsSeen
		}
		bl.processMessageBlocks(m, i, role, blocks, nil, notice)
	}

	// Freeze capacity of batch-built slices so future incremental steps never
	// append into any batch entry's backing arrays.
	for _, e := range bl.entries {
		e.Blocks = e.Blocks[:len(e.Blocks):len(e.Blocks)]
		for j := range e.Blocks {
			if c := e.Blocks[j].Calls; c != nil {
				e.Blocks[j].Calls = c[:len(c):len(c)]
			}
			if r := e.Blocks[j].Records; r != nil {
				e.Blocks[j].Records = r[:len(r):len(r)]
			}
			if n := e.Blocks[j].Notices; n != nil {
				e.Blocks[j].Notices = n[:len(n):len(n)]
			}
		}
	}

	bl.undoFloor = batchEnd

	for i := batchEnd; i < len(messages); i++ {
		if !bl.pushMessage(&messages[i], i) {
			return bl.buildBatchAndCommit(messages, notices, true)
		}
	}

	bl.canResume = true
	bl.flushEvictions()

	out, tailFrom := bl.finalizeWithTailNotices(messages, notices)
	return bl.commitResult(out, tailFrom)
}

func (bl *Builder) starterSummary(n Notice) string {
	return starterSummaryOf(bl.starters[n.Run], n)
}

func starterSummaryOf(d *decodedBlock, n Notice) string {
	if d == nil {
		return ""
	}
	if n.Kind == CommandEnded {
		if s, _ := d.input["summary"].(string); strings.TrimSpace(s) != "" {
			return firstLine(s, 120)
		}
		s, _ := d.input["command"].(string)
		return firstLine(s, 120)
	}
	if !d.runToolsDone {
		d.runTools = scriptTools(d.use)
		d.runToolsDone = true
	}
	return d.runTools
}

// canonical returns the previous build's *ToolCall when nothing about c
// changed, updating d.call otherwise.
func (bl *Builder) canonical(c *ToolCall) *ToolCall {
	for i, n := range c.Nested {
		if bl.newCallSrc[n] != nil {
			c.Nested[i] = bl.canonical(n)
		}
	}
	d := bl.newCallSrc[c]
	if d == nil {
		return c
	}
	if p := d.call; p != nil && p.Result == c.Result && p.Queued == c.Queued && p.Lifecycle == c.Lifecycle && p.WaitNested == c.WaitNested && p.StartedAt == c.StartedAt && p.EndedAt == c.EndedAt && slices.Equal(p.Nested, c.Nested) {
		return p
	}
	d.call = c
	return c
}

package transcript

import (
	"slices"
	"strconv"
	"strings"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"
)

// Notice is the Daemon telling the model, on its own, that work it left
// running moved on: a background Script called notify(), or a Script or a
// command ended. Droid wakes to it and answers, though no one spoke: the
// message is for the model only, so a transcript that shows only the
// user's view has nothing where the answer starts.
type Notice struct {
	// ID is the id of the Daemon's message.
	ID   string
	Kind NoticeKind
	// Run is the Script's run, or the command's tool use.
	Run string
	// Text is what the Daemon told: the notification, or the end of the
	// command's output. "" when the message came without it, as a
	// command's end does live.
	Text      string
	ExitCode  *int
	Status    string
	CreatedAt float64
	// Summary is the tools the Script calls, or what the command said it
	// does; "" when the call that started it is not loaded.
	Summary string
	// after is the id of the last message before it that a transcript
	// shows, "" for none.
	after string
}

type NoticeKind uint8

const (
	ScriptNotified NoticeKind = iota
	ScriptEnded
	CommandEnded
)

const (
	scriptNotify     = "script:notify:"
	notificationHead = "Script notification:"
)

// noticeOf is the kind of Notice a message id names and the run it is
// about. The ids: script:notify:<session>:<run>:<tool use>,
// script-completion:<session>:<run>:<tool use>, execute-completion:<tool use>.
func noticeOf(id string) (NoticeKind, string, bool) {
	switch {
	case strings.HasPrefix(id, scriptNotify):
		return ScriptNotified, idPart(id[len(scriptNotify):], 1), true
	case strings.HasPrefix(id, scriptCompletion):
		return ScriptEnded, idPart(id[len(scriptCompletion):], 1), true
	case strings.HasPrefix(id, executeCompletion):
		return CommandEnded, id[len(executeCompletion):], true
	}
	return 0, "", false
}

func idPart(s string, i int) string {
	parts := strings.Split(s, ":")
	if i < len(parts) {
		return parts[i]
	}
	return ""
}

func readNotice(m protocol.FactoryDroidMessage, kind NoticeKind, run string) Notice {
	n := Notice{ID: m.ID, Kind: kind, Run: run, CreatedAt: m.CreatedAt}
	text := messageText(m)
	switch kind {
	case ScriptNotified:
		n.Text = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), notificationHead))
	case ScriptEnded:
		n.Status = terminalStatus(text)
	case CommandEnded:
		if c := exitCode.FindStringSubmatch(text); c != nil {
			code, _ := strconv.Atoi(c[1])
			n.ExitCode = &code
		}
		text = strings.TrimSuffix(strings.TrimSpace(text), "</system-reminder>")
		for _, line := range strings.Split(text, "\n") {
			if s, ok := strings.CutPrefix(line, "summary: "); ok {
				n.Summary = firstLine(s, 120)
				break
			}
		}
		if _, out, ok := strings.Cut(text, "\noutput: "); ok {
			n.Text = commandOutput(out)
		}
	}
	return n
}

// droid ends a command's record with what it tells the model to do of it.
var outputEnds = []string{"\n\nThis is a new asynchronous", "\n\nThis background process was intentionally stopped"}

// commandOutput is the output a command's end record quotes, without what
// droid tells the model after it, each line as a terminal leaves it after
// its carriage returns (a progress bar's last state).
func commandOutput(out string) string {
	for _, end := range outputEnds {
		if i := strings.Index(out, end); i >= 0 {
			out = out[:i]
		}
	}
	lines := strings.Split(out, "\n")
	for i, l := range lines {
		l = strings.TrimRight(l, "\r")
		if j := strings.LastIndexByte(l, '\r'); j >= 0 {
			l = l[j+1:]
		}
		lines[i] = l
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// NoticeReader reads a Session's Notices again and again as its messages
// change, reading each Notice once and scanning only the changed suffix.
type NoticeReader struct {
	seen      map[string]*seenNotice
	out       []Notice
	stamps    []msgStamp
	extraRaws map[int][]protocol.ContentBlock
	noticeAt  []int // message index in stamps for each entry in out
}

type seenNotice struct {
	createdAt float64
	blocks    []rawRef
	afterIdx  int
	n         Notice
}

func (nr *NoticeReader) stampMatchesSlow(idx int, st *msgStamp, m *protocol.FactoryDroidMessage) bool {
	if m.ID != st.id || m.CreatedAt != st.createdAt || int32(len(m.Content)) != st.nBlocks || msgFlags(m) != (st.flags&flagMsgMask) {
		return false
	}
	raws := nr.extraRaws[idx]
	if len(raws) != len(m.Content) {
		return false
	}
	for k := range m.Content {
		b := &m.Content[k]
		r := &raws[k]
		if r.Type != b.Type || len(r.Raw) != len(b.Raw) {
			return false
		}
		if r.Raw != nil && b.Raw != nil && refOf(*r) != refOf(*b) {
			return false
		}
	}
	return true
}

// Read is the Notices among messages, in their order. messages are the
// Session's stored ones, unfiltered (Session.ReadMessages): a transcript's
// own leave the Notices out. What it returns is good until the next Read.
func (nr *NoticeReader) Read(messages []protocol.FactoryDroidMessage) []Notice {
	out, _ := nr.ReadPrefix(messages)
	return out
}

// ReadPrefix is Read and also returns the length of the unchanged message
// prefix verified against the previous call.
func (nr *NoticeReader) ReadPrefix(messages []protocol.FactoryDroidMessage) ([]Notice, int) {
	if len(messages) == 0 {
		clear(nr.seen)
		nr.out = nr.out[:0]
		clear(nr.stamps)
		nr.stamps = nr.stamps[:0]
		clear(nr.extraRaws)
		nr.noticeAt = nr.noticeAt[:0]
		return nil, 0
	}

	// Find unchanged prefix (matching ID, visibility/role flags, and block refs)
	// so shownBefore anchors for all prefix notices stay provably exact.
	n := min(len(messages), len(nr.stamps))
	p := 0
	for p < n {
		m := &messages[p]
		st := &nr.stamps[p]
		if !stampMatchesFast(st, m) && !nr.stampMatchesSlow(p, st, m) {
			break
		}
		p++
	}

	// Fast no-op path: prefix covers all messages and nothing was truncated.
	if p == len(messages) && p == len(nr.stamps) {
		if len(nr.out) == 0 {
			return nil, p
		}
		return nr.out, p
	}

	// Roll back any cached suffix from p onward.
	var dropped []string
	if p < len(nr.stamps) {
		keep := 0
		for keep < len(nr.noticeAt) && nr.noticeAt[keep] < p {
			keep++
		}
		for k := keep; k < len(nr.out); k++ {
			dropped = append(dropped, nr.out[k].ID)
		}
		nr.out = nr.out[:keep]
		nr.noticeAt = nr.noticeAt[:keep]
		if nr.extraRaws != nil {
			for i := p; i < len(nr.stamps); i++ {
				delete(nr.extraRaws, i)
			}
		}
		clear(nr.stamps[p:])
		nr.stamps = nr.stamps[:p]
	}

	// Scan only the dirty/appended suffix messages[p:].
	if cap(nr.stamps) < len(messages) {
		nr.stamps = slices.Grow(nr.stamps, len(messages)-len(nr.stamps)+64)
	}
	for i := p; i < len(messages); i++ {
		m := &messages[i]
		st := makeMsgStamp(m)
		nr.stamps = append(nr.stamps, st)
		if st.nBlocks > 2 || (st.nBlocks >= 1 && st.typ0 == 0) || (st.nBlocks >= 2 && st.typ1 == 0) {
			if nr.extraRaws == nil {
				nr.extraRaws = map[int][]protocol.ContentBlock{}
			}
			nr.extraRaws[i] = slices.Clone(m.Content)
		}
		kind, run, ok := noticeOf(m.ID)
		if !ok {
			continue
		}
		if nr.seen == nil {
			nr.seen = map[string]*seenNotice{}
		}
		s := nr.seen[m.ID]
		if s == nil || s.createdAt != m.CreatedAt || !sameBlocks(s.blocks, m.Content) {
			s = &seenNotice{createdAt: m.CreatedAt, blocks: make([]rawRef, len(m.Content)), n: readNotice(*m, kind, run)}
			for j, b := range m.Content {
				s.blocks[j] = refOf(b)
			}
			s.n.after, s.afterIdx = shownBeforeIdx(messages, i)
			nr.seen[m.ID] = s
		} else if s.n.after != "" && (s.afterIdx < 0 || s.afterIdx >= i || messages[s.afterIdx].ID != s.n.after) {
			found := -1
			for j := i - 1; j >= 0; j-- {
				if messages[j].ID == s.n.after {
					found = j
					break
				}
			}
			if found >= 0 {
				s.afterIdx = found
			} else {
				s.n.after, s.afterIdx = shownBeforeIdx(messages, i)
			}
		}
		n := s.n
		n.after = shownBefore(messages, i)
		s.n.after = n.after
		nr.out = append(nr.out, n)
		nr.noticeAt = append(nr.noticeAt, i)
	}

	// Evict any dropped notice IDs no longer present in nr.out.
	for _, id := range dropped {
		stillPresent := false
		for _, n := range nr.out {
			if n.ID == id {
				stillPresent = true
				break
			}
		}
		if !stillPresent {
			delete(nr.seen, id)
		}
	}
	if len(nr.out) == 0 {
		return nil, p
	}
	return nr.out, p
}

// shownBefore is the id of the last message before messages[i] that a
// transcript shows.
func shownBefore(messages []protocol.FactoryDroidMessage, i int) string {
	id, _ := shownBeforeIdx(messages, i)
	return id
}

func shownBeforeIdx(messages []protocol.FactoryDroidMessage, i int) (string, int) {
	for j := i - 1; j >= 0; j-- {
		if _, _, ok := noticeOf(messages[j].ID); ok {
			continue
		}
		if len(session.FilterMessagesForUI(messages[j:j+1])) > 0 {
			return messages[j].ID, j
		}
	}
	return "", -1
}

// IsWake is whether e is what woke the Session while no one spoke to it:
// a user entry of one Wake block.
func IsWake(e *Entry) bool {
	return e.User && len(e.Blocks) == 1 && e.Blocks[0].Kind == Wake
}

// WakeLabel is what a wake's row says woke the Session, and what the work
// does: the tools a Script calls, or a command's summary.
func WakeLabel(b Block) (label, detail string) {
	if len(b.Notices) == 0 {
		return l10n.L("Background Script ran"), callNames(b.Calls)
	}
	n := b.Notices[len(b.Notices)-1]
	detail = n.Summary
	if detail == "" && n.Kind != CommandEnded {
		detail = callNames(b.Calls)
	}
	// Notices that came one after another without a word between share a row.
	if more := len(b.Notices) - 1; more > 0 {
		if detail == "" {
			detail = l10n.L("%d more", more)
		} else {
			detail = l10n.L("%s · %d more", detail, more)
		}
	}
	switch n.Kind {
	case ScriptNotified:
		return l10n.L("Background Script sent a notification"), detail
	case ScriptEnded:
		switch n.Status {
		case "failed":
			return l10n.L("Background Script failed"), detail
		case "cancelled":
			return l10n.L("Background Script was cancelled"), detail
		}
		return l10n.L("Background Script finished"), detail
	}
	if n.ExitCode != nil && *n.ExitCode != 0 {
		if *n.ExitCode == 143 {
			return l10n.L("Terminated"), detail
		}
		return l10n.L("Background command exited with code %d", *n.ExitCode), detail
	}
	return l10n.L("Background command finished"), detail
}

// WakeFailed is whether the work that woke the Session ended badly.
func WakeFailed(b Block) bool {
	if len(b.Notices) == 0 {
		return false
	}
	n := b.Notices[len(b.Notices)-1]
	if n.ExitCode != nil && *n.ExitCode == 143 {
		return false
	}
	return n.ExitCode != nil && *n.ExitCode != 0 || n.Status == "failed" || n.Status == "cancelled"
}

func callNames(calls []*ToolCall) string {
	var names []string
	for _, c := range calls {
		if !slices.Contains(names, c.Use.Name) {
			names = append(names, c.Use.Name)
		}
	}
	return strings.Join(names, " · ")
}

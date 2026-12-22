package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/session"
)

const (
	todoStateChunkBytes  = 128 << 10
	todoStateMaxLineSize = 2 << 20
)

var todoStateMarker = []byte("todo_state")

// todoFallbackState is main-thread state for the local transcript fallback.
// gen invalidates a result that arrives after the session has moved on.
type todoFallbackState struct {
	attempted bool
	gen       uint64
}

type todoFallbackKey struct {
	sess     *session.Session
	loaded   bool
	hasTodos bool
	hasOlder bool
}

func (v *sessionView) watchTodoFallback() {
	ui.Watch(func() todoFallbackKey {
		_ = v.metaRevSig.Get()
		_ = v.todosRevSig.Get()
		sess := v.Session()
		key := todoFallbackKey{sess: sess}
		if sess != nil && sess.LoadState() == session.Loaded {
			key.loaded = true
			key.hasTodos = len(sess.Todos()) > 0
			key.hasOlder = sess.HasOlderMessages()
		}
		return key
	}, func(key, _ todoFallbackKey) {
		v.syncTodoFallback(key)
	})
}

func (v *sessionView) syncTodoFallback(key todoFallbackKey) {
	if key.sess == nil || !key.loaded {
		v.clearTodoFallback()
		v.todoFallback.attempted = false
		return
	}
	if key.hasTodos {
		v.clearTodoFallback()
		v.todoFallback.attempted = true
		return
	}
	if !key.hasOlder {
		v.clearTodoFallback()
		return
	}
	if v.todoFallback.attempted {
		return
	}
	if v.a.following() || v.a.cfg.Gateway == nil {
		v.clearTodoFallback()
		return
	}
	v.todoFallback.attempted = true
	v.requestTodoFallback()
}

func (v *sessionView) clearTodoFallback() {
	v.todoFallback.gen++
	if v.fallbackTodosSig.Peek() != nil {
		v.fallbackTodosSig.Set(nil)
	}
}

func (v *sessionView) requestTodoFallback() {
	a := v.a
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	v.clearTodoFallback()
	gen := v.todoFallback.gen
	id := v.id
	clearStale := func() {
		a.post(func() {
			if ctx.Err() == nil && v.todoFallback.gen == gen {
				v.fallbackTodosSig.Set(nil)
			}
		})
	}
	go func() {
		path, err := a.cfg.Gateway.SessionFile(ctx, id)
		if err != nil || path == "" || ctx.Err() != nil {
			clearStale()
			return
		}
		todos, err := readLatestTodoStateContext(ctx, path)
		if err != nil || ctx.Err() != nil {
			clearStale()
			return
		}
		a.post(func() {
			if ctx.Err() != nil || v.todoFallback.gen != gen {
				return
			}
			sess := v.Session()
			if sess == nil || sess.LoadState() != session.Loaded || len(sess.Todos()) > 0 || !sess.HasOlderMessages() {
				v.clearTodoFallback()
				return
			}
			v.fallbackTodosSig.Set(todos)
		})
	}()
}

func readLatestTodoState(path string) ([]session.TodoItem, error) {
	return readLatestTodoStateContext(context.Background(), path)
}

func readLatestTodoStateContext(ctx context.Context, path string) ([]session.TodoItem, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, nil
	}
	return readLatestTodoStateFrom(ctx, f, info.Size())
}

type reverseTodoStateScanner struct {
	suffix    []byte
	suffixLen int64
	tooLong   bool
	marker    bool
}

func (s *reverseTodoStateScanner) reset() {
	s.suffix = nil
	s.suffixLen = 0
	s.tooLong = false
	s.marker = false
}

func (s *reverseTodoStateScanner) prepend(seg []byte) {
	if len(seg) == 0 {
		return
	}
	if !s.marker && hasTodoStateMarker(seg, s.suffix) {
		s.marker = true
	}
	if !s.tooLong {
		if int64(len(seg))+s.suffixLen > todoStateMaxLineSize {
			s.tooLong = true
			s.suffix = nil
		} else {
			next := make([]byte, len(seg)+len(s.suffix))
			copy(next, seg)
			copy(next[len(seg):], s.suffix)
			s.suffix = next
		}
	}
	if s.suffixLen < todoStateMaxLineSize {
		s.suffixLen += int64(len(seg))
	}
}

func (s *reverseTodoStateScanner) finish(seg []byte) ([]session.TodoItem, bool) {
	marker := s.marker || hasTodoStateMarker(seg, s.suffix)
	tooLong := s.tooLong || int64(len(seg))+s.suffixLen > todoStateMaxLineSize
	var line []byte
	if marker && !tooLong {
		line = make([]byte, len(seg)+len(s.suffix))
		copy(line, seg)
		copy(line[len(seg):], s.suffix)
	}
	s.reset()
	if line == nil {
		return nil, false
	}
	return parseTodoStateLine(line)
}

func hasTodoStateMarker(seg, suffix []byte) bool {
	if bytes.Contains(seg, todoStateMarker) {
		return true
	}
	for k := 1; k < len(todoStateMarker); k++ {
		if len(seg) < k || len(suffix) < len(todoStateMarker)-k {
			continue
		}
		if bytes.Equal(seg[len(seg)-k:], todoStateMarker[:k]) &&
			bytes.Equal(suffix[:len(todoStateMarker)-k], todoStateMarker[k:]) {
			return true
		}
	}
	return false
}

func readLatestTodoStateFrom(ctx context.Context, f *os.File, size int64) ([]session.TodoItem, error) {
	if size <= 0 {
		return nil, nil
	}
	buf := make([]byte, todoStateChunkBytes)
	var scan reverseTodoStateScanner
	pos := size
	for pos > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n := int64(len(buf))
		if n > pos {
			n = pos
		}
		pos -= n
		nr, err := f.ReadAt(buf[:n], pos)
		if err != nil && err != io.EOF {
			return nil, err
		}
		chunk := buf[:nr]
		end := nr
		for i := nr - 1; i >= 0; i-- {
			if chunk[i] != '\n' {
				continue
			}
			if todos, found := scan.finish(chunk[i+1 : end]); found {
				return todos, nil
			}
			end = i
		}
		scan.prepend(chunk[:end])
	}
	if todos, found := scan.finish(nil); found {
		return todos, nil
	}
	return nil, nil
}

func parseTodoStateLine(line []byte) ([]session.TodoItem, bool) {
	var rec struct {
		Type  string          `json:"type"`
		Todos json.RawMessage `json:"todos"`
	}
	if err := json.Unmarshal(line, &rec); err != nil || rec.Type != "todo_state" || len(rec.Todos) == 0 {
		return nil, false
	}
	raw, ok := unwrapTodoItems(rec.Todos, 0)
	if !ok {
		return nil, false
	}
	items := make([]session.TodoItem, 0, len(raw))
	for _, r := range raw {
		var obj struct {
			ID       *string `json:"id"`
			Content  *string `json:"content"`
			Status   string  `json:"status"`
			Priority string  `json:"priority"`
		}
		if json.Unmarshal(r, &obj) != nil || obj.Content == nil {
			continue
		}
		status := session.TodoStatus(obj.Status)
		if status != session.TodoPending && status != session.TodoInProgress && status != session.TodoCompleted {
			continue
		}
		id := ""
		if obj.ID != nil {
			id = *obj.ID
		}
		if id == "" {
			id = strconv.Itoa(len(items) + 1)
		}
		priority := obj.Priority
		if priority != "high" && priority != "medium" && priority != "low" {
			priority = "high"
		}
		items = append(items, session.TodoItem{ID: id, Content: *obj.Content, Status: status, Priority: priority})
	}
	if len(items) == 0 {
		return nil, true
	}
	return items, true
}

func unwrapTodoItems(raw json.RawMessage, depth int) ([]json.RawMessage, bool) {
	if depth > 3 {
		return nil, false
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, false
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, true
	}
	switch trimmed[0] {
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil, false
		}
		return items, true
	case '{':
		var wrap struct {
			Todos json.RawMessage `json:"todos"`
		}
		if err := json.Unmarshal(trimmed, &wrap); err != nil || len(bytes.TrimSpace(wrap.Todos)) == 0 {
			return nil, false
		}
		return unwrapTodoItems(wrap.Todos, depth+1)
	default:
		return nil, false
	}
}

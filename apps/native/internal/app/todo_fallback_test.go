package app

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/session"
)

func writeTodoStateTestFile(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTodoStateReverseReaderFindsLatestRecord(t *testing.T) {
	path := writeTodoStateTestFile(t,
		`{"type":"todo_state","todos":{"todos":[{"id":"1","status":"pending","content":"旧任务","priority":"low"}]}}`,
		`{"type":"message","id":"m1","message":{"role":"assistant","content":[{"type":"text","text":"普通消息"}]}}`,
		`{"type":"todo_state","todos":{"todos":[{"id":"1","status":"completed","content":"核对需求","priority":"high"},{"id":"2","status":"in_progress","content":"实现倒序读取","priority":"medium"},{"id":"3","status":"pending","content":"补充测试","priority":"high"}]}}`,
		`{"type":"message","id":"m2","message":{"role":"assistant","content":[{"type":"text","text":"最新消息"}]}}`,
	)
	got, err := readLatestTodoState(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []session.TodoItem{
		{ID: "1", Content: "核对需求", Status: session.TodoCompleted, Priority: "high"},
		{ID: "2", Content: "实现倒序读取", Status: session.TodoInProgress, Priority: "medium"},
		{ID: "3", Content: "补充测试", Status: session.TodoPending, Priority: "high"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("todos = %+v, want %+v", got, want)
	}
}

func TestTodoStateReverseReaderEmptyLatestStops(t *testing.T) {
	path := writeTodoStateTestFile(t,
		`{"type":"todo_state","todos":{"todos":[{"id":"1","status":"pending","content":"不应回退的旧任务"}]}}`,
		`{"type":"todo_state","todos":{"todos":[]}}`,
		`{"type":"message","message":{"role":"assistant","content":[{"type":"text","text":"之后的消息"}]}}`,
	)
	got, err := readLatestTodoState(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("latest empty todo_state fell back to older items: %+v", got)
	}
}

func TestTodoStateReverseReaderNullLatestStops(t *testing.T) {
	for _, tc := range []struct {
		name   string
		latest string
	}{
		{name: "top-level null", latest: `{"type":"todo_state","todos":null}`},
		{name: "nested null", latest: `{"type":"todo_state","todos":{"todos":null}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeTodoStateTestFile(t,
				`{"type":"todo_state","todos":{"todos":[{"id":"1","status":"pending","content":"不应回退的旧任务"}]}}`,
				tc.latest,
				`{"type":"message","message":{"role":"assistant","content":[{"type":"text","text":"之后的消息"}]}}`,
			)
			got, err := readLatestTodoState(path)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 0 {
				t.Fatalf("latest null todo_state fell back to older items: %+v", got)
			}
		})
	}
}

func TestTodoStateReverseReaderSkipsHugeAndBrokenLines(t *testing.T) {
	huge := strings.Repeat("A", 3<<20)
	longButUnderCap := strings.Repeat("B", 1<<20+4096)
	path := writeTodoStateTestFile(t,
		`{"type":"todo_state","todos":{"todos":[{"id":"1","status":"in_progress","content":"越过超大行"}]}}`,
		`{"type":"todo_state","todos":[{"id":"1","status":"pending"}`,
		`{"type":"message","message":{"role":"user","content":[{"type":"image","source":{"type":"base64","data":"`+longButUnderCap+`"}}]}}`,
		`{"type":"message","message":{"role":"user","content":[{"type":"image","source":{"type":"base64","data":"`+huge+`"}}]}}`,
	)
	got, err := readLatestTodoState(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []session.TodoItem{{ID: "1", Content: "越过超大行", Status: session.TodoInProgress, Priority: "high"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("todos = %+v, want %+v", got, want)
	}
}

func TestTodoStateReverseReaderMissingOrNoRecord(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "empty.jsonl")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		path string
	}{
		{name: "empty file", path: empty},
		{name: "no todo_state", path: writeTodoStateTestFile(t, `{"type":"message","message":{"role":"user","content":[]}}`)},
		{name: "broken only", path: writeTodoStateTestFile(t, `{"type":"todo_state","todos":[`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := readLatestTodoState(tc.path)
			if err != nil {
				t.Fatal(err)
			}
			if got != nil {
				t.Fatalf("todos = %+v, want nil", got)
			}
		})
	}
}

func TestTodoStateReverseReaderMarkerAcrossChunkBoundary(t *testing.T) {
	todoLine := `{"type":"todo_state","todos":{"todos":[{"id":"1","status":"pending","content":"跨块标记","priority":"high"}]}}`
	markerPos := strings.Index(todoLine, "todo_state")
	if markerPos < 0 {
		t.Fatal("test line has no marker")
	}
	padLen := todoStateChunkBytes - len(todoLine) - 2 + markerPos + 4
	content := todoLine + "\n" + strings.Repeat("x", padLen) + "\n"
	path := filepath.Join(t.TempDir(), "boundary.jsonl")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readLatestTodoState(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []session.TodoItem{{ID: "1", Content: "跨块标记", Status: session.TodoPending, Priority: "high"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("todos = %+v, want %+v", got, want)
	}
}

func TestTodoStateReverseReaderArrayAndItemDefaults(t *testing.T) {
	path := writeTodoStateTestFile(t,
		`{"type":"todo_state","todos":[{"status":"in_progress","content":"缺省编号与优先级"},{"id":"","status":"pending","content":"空编号"},{"id":"9","status":"bogus","content":"无效状态"},{"id":"10","status":"completed"},{"id":"11","status":"completed","content":"保留优先级","priority":"low"}]}`,
	)
	got, err := readLatestTodoState(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []session.TodoItem{
		{ID: "1", Content: "缺省编号与优先级", Status: session.TodoInProgress, Priority: "high"},
		{ID: "2", Content: "空编号", Status: session.TodoPending, Priority: "high"},
		{ID: "11", Content: "保留优先级", Status: session.TodoCompleted, Priority: "low"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("todos = %+v, want %+v", got, want)
	}
}

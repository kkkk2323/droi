package sessionview

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

func subStats(a, b ui.Stats) ui.Stats {
	return ui.Stats{
		Frames:   a.Frames - b.Frames,
		Made:     a.Made - b.Made,
		Measured: a.Measured - b.Measured,
		Arranged: a.Arranged - b.Arranged,
		Shaped:   a.Shaped - b.Shaped,
		Painted:  a.Painted - b.Painted,
		Reused:   a.Reused - b.Reused,
		Moved:    a.Moved - b.Moved,
		Bindings: a.Bindings - b.Bindings,
		Restyled: a.Restyled - b.Restyled,
		Layers:   a.Layers - b.Layers,
	}
}

func makeTurnMessages(t *testing.T, turns int) []protocol.FactoryDroidMessage {
	t.Helper()
	msgs := make([]protocol.FactoryDroidMessage, 0, turns*4)
	var parent string
	ts := float64(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli())
	add := func(id string, role protocol.MessageRole, blocks []map[string]any) {
		cb := make([]protocol.ContentBlock, len(blocks))
		for i, m := range blocks {
			b, err := protocol.NewContentBlock(m)
			if err != nil {
				t.Fatal(err)
			}
			cb[i] = b
		}
		msgs = append(msgs, protocol.FactoryDroidMessage{
			ID:         id,
			ParentID:   parent,
			Role:       role,
			Visibility: protocol.MessageVisibilityBoth,
			Content:    cb,
			CreatedAt:  ts,
			UpdatedAt:  ts,
		})
		parent = id
		ts += 1000
	}
	for i := range turns {
		callID := fmt.Sprintf("call_%d", i)
		add(fmt.Sprintf("u_%d", i), protocol.MessageRoleUser, []map[string]any{
			{"type": "text", "text": fmt.Sprintf("Inspect file %d", i)},
		})
		add(fmt.Sprintf("at_%d", i), protocol.MessageRoleAssistant, []map[string]any{
			{"type": "tool_use", "id": callID, "name": "Read", "input": map[string]any{"file_path": fmt.Sprintf("pkg/mod_%d.go", i)}},
		})
		add(fmt.Sprintf("tr_%d", i), protocol.MessageRoleTool, []map[string]any{
			{"type": "tool_result", "toolUseId": callID, "content": fmt.Sprintf("package mod_%d\n", i)},
		})
		add(fmt.Sprintf("ar_%d", i), protocol.MessageRoleAssistant, []map[string]any{
			{"type": "text", "text": fmt.Sprintf("Checked `pkg/mod_%d.go` and found no issues.", i)},
		})
	}
	return msgs
}

func notifyStore(t *testing.T, store *session.Store, sessionID string, payload any) {
	t.Helper()
	n, err := protocol.NewSessionNotificationParamsNotification(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.HandleNotification(protocol.SessionNotificationParams{
		SessionID:    sessionID,
		Notification: n,
	}, session.HandleOptions{}); err != nil {
		t.Fatal(err)
	}
}

type incrementalResult struct {
	entries    int
	rowSlots   int
	chunkMax   ui.Stats
	chunkLast  ui.Stats
	toolUse    ui.Stats
	toolResult ui.Stats
}

func runIncrementalSession(t *testing.T, turns int) incrementalResult {
	t.Helper()
	theme.RegisterFonts()

	sessionID := fmt.Sprintf("sess-budget-%d", turns*4)
	msgs := makeTurnMessages(t, turns)
	lastID := msgs[len(msgs)-1].ID
	lastTS := msgs[len(msgs)-1].CreatedAt

	ctl := controller.New(controller.Config{})
	defer ctl.Close()
	store := ctl.Store()
	store.LoadSession(sessionID, msgs, session.LoadOptions{
		WorkingState: protocol.DroidWorkingStateIdle,
	})

	k := kit.New(theme.Parse("light"), theme.FontChoice(""), theme.TextSize(""), 1)
	v := New(sessionID, Env{
		Controller: ctl,
		Ctx:        context.Background(),
		Kit:        func() *kit.Kit { return k },
	})
	v.disableAutoTrim = true

	start := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	tt := ui.NewTesterWith(func() {
		k.BindTheme()
		v.Build(nil)
	}, 900, 640, ui.TesterOptions{Now: start})
	defer assertCleanReactive(t, tt)

	for range 3 {
		tt.Frame()
	}
	wantFile := fmt.Sprintf("pkg/mod_%d.go", turns-1)
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), wantFile) {
		t.Fatalf("turns=%d: latest message %q not shown: %q", turns, wantFile, tt.Texts())
	}

	res := incrementalResult{
		entries:  len(v.entries),
		rowSlots: len(v.rowSlots),
	}

	// --- Scenario 1: Streaming chunks appended to a new assistant reply ---
	notifyStore(t, store, sessionID, protocol.DroidWorkingStateChangedNotification{
		Type:     "droid_working_state_changed",
		NewState: protocol.DroidWorkingStateStreamingAssistantMessage,
	})
	streamMsgID := "ar_stream_live"
	textBlock, _ := protocol.NewContentBlock(map[string]any{"type": "text", "text": "Streaming reply:"})
	notifyStore(t, store, sessionID, protocol.CreateMessageNotification{
		Type: "create_message",
		Message: protocol.FactoryDroidMessage{
			ID:         streamMsgID,
			ParentID:   lastID,
			Role:       protocol.MessageRoleAssistant,
			Visibility: protocol.MessageVisibilityBoth,
			Content:    []protocol.ContentBlock{textBlock},
			CreatedAt:  lastTS + 1000,
			UpdatedAt:  lastTS + 1000,
		},
	})
	lastID = streamMsgID
	lastTS += 1000
	tt.Frame()
	tt.Frame()

	unchangedPrefix := slices.Clone(v.rowSlots[:len(v.rowSlots)-2])
	slotCountBefore := len(v.rowSlots)
	for i := range 10 {
		before := tt.Stats()
		notifyStore(t, store, sessionID, protocol.AssistantTextDeltaNotification{
			Type:       "assistant_text_delta",
			MessageID:  streamMsgID,
			BlockIndex: 0,
			TextDelta:  fmt.Sprintf(" word%d", i),
		})
		tt.Frame()
		d := subStats(tt.Stats(), before)
		res.chunkLast = d
		res.chunkMax.Made = max(res.chunkMax.Made, d.Made)
		res.chunkMax.Measured = max(res.chunkMax.Measured, d.Measured)
		res.chunkMax.Arranged = max(res.chunkMax.Arranged, d.Arranged)
		res.chunkMax.Shaped = max(res.chunkMax.Shaped, d.Shaped)
		res.chunkMax.Bindings = max(res.chunkMax.Bindings, d.Bindings)
		res.chunkMax.Restyled = max(res.chunkMax.Restyled, d.Restyled)
	}
	if len(v.rowSlots) != slotCountBefore {
		t.Fatalf("turns=%d: streaming chunk changed rowSlots len: %d -> %d", turns, slotCountBefore, len(v.rowSlots))
	}
	for i, prev := range unchangedPrefix {
		if v.rowSlots[i] != prev {
			t.Fatalf("turns=%d: unchanged row %d slot pointer replaced during streaming", turns, i)
		}
	}
	// Advance reveal animation so the last streamed word finishes fading in.
	tt.Advance(300 * time.Millisecond)
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "word9") {
		t.Fatalf("turns=%d: streamed text missing: %q", turns, tt.Texts())
	}

	// --- Scenario 2: Append a new tool call + tool result ---
	prefixBeforeTool := slices.Clone(v.rowSlots[:len(v.rowSlots)-2])
	beforeToolUse := tt.Stats()
	notifyStore(t, store, sessionID, protocol.DroidWorkingStateChangedNotification{
		Type:     "droid_working_state_changed",
		NewState: protocol.DroidWorkingStateExecutingTool,
	})
	toolUseBlock, _ := protocol.NewContentBlock(map[string]any{
		"type":  "tool_use",
		"id":    "call_live",
		"name":  "Read",
		"input": map[string]any{"file_path": "src/incremental_budget.go"},
	})
	toolMsgID := "at_live"
	notifyStore(t, store, sessionID, protocol.CreateMessageNotification{
		Type: "create_message",
		Message: protocol.FactoryDroidMessage{
			ID:         toolMsgID,
			ParentID:   lastID,
			Role:       protocol.MessageRoleAssistant,
			Visibility: protocol.MessageVisibilityBoth,
			Content:    []protocol.ContentBlock{toolUseBlock},
			CreatedAt:  lastTS + 1000,
			UpdatedAt:  lastTS + 1000,
		},
	})
	lastID = toolMsgID
	lastTS += 1000
	tt.Frame()
	res.toolUse = subStats(tt.Stats(), beforeToolUse)

	for i, prev := range prefixBeforeTool {
		if v.rowSlots[i] != prev {
			t.Fatalf("turns=%d: unchanged row %d slot pointer replaced on tool_use append", turns, i)
		}
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "src/incremental_budget.go") {
		t.Fatalf("turns=%d: appended tool_use missing: %q", turns, tt.Texts())
	}

	prefixBeforeRes := slices.Clone(v.rowSlots[:len(v.rowSlots)-3])
	beforeToolRes := tt.Stats()
	toolResBlock, _ := protocol.NewContentBlock(map[string]any{
		"type":      "tool_result",
		"toolUseId": "call_live",
		"content":   "package incremental\n",
	})
	notifyStore(t, store, sessionID, protocol.CreateMessageNotification{
		Type: "create_message",
		Message: protocol.FactoryDroidMessage{
			ID:         "tr_live",
			ParentID:   lastID,
			Role:       protocol.MessageRoleTool,
			Visibility: protocol.MessageVisibilityBoth,
			Content:    []protocol.ContentBlock{toolResBlock},
			CreatedAt:  lastTS + 1000,
			UpdatedAt:  lastTS + 1000,
		},
	})
	tt.Frame()
	res.toolResult = subStats(tt.Stats(), beforeToolRes)

	for i, prev := range prefixBeforeRes {
		if v.rowSlots[i] != prev {
			t.Fatalf("turns=%d: unchanged row %d slot pointer replaced on tool_result", turns, i)
		}
	}
	return res
}

// TestBigScriptStreamingStaysCheap streams 993 nested Read calls into a
// running exploration Script. The folded Script renders from the call itself,
// so each new call must cost O(1) rather than recutting every nested row.
func TestBigScriptStreamingStaysCheap(t *testing.T) {
	theme.RegisterFonts()
	const sessionID = "sess-big-script-stream"
	script := "// Read every theme surface\nfor (const f of files) await tools.Read({ file_path: f });"
	userBlock, _ := protocol.NewContentBlock(map[string]any{"type": "text", "text": "audit the theme"})
	scriptBlock, _ := protocol.NewContentBlock(map[string]any{
		"type": "tool_use", "id": "s1", "name": "Script", "input": map[string]any{"script": script},
	})
	start := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	ts := float64(start.UnixMilli())
	msgs := []protocol.FactoryDroidMessage{
		{ID: "u1", Role: protocol.MessageRoleUser, Visibility: protocol.MessageVisibilityBoth, Content: []protocol.ContentBlock{userBlock}, CreatedAt: ts, UpdatedAt: ts},
		{ID: "a1", ParentID: "u1", Role: protocol.MessageRoleAssistant, Visibility: protocol.MessageVisibilityBoth, Content: []protocol.ContentBlock{scriptBlock}, CreatedAt: ts + 1, UpdatedAt: ts + 1},
	}
	ctl := controller.New(controller.Config{})
	defer ctl.Close()
	store := ctl.Store()
	store.LoadSession(sessionID, msgs, session.LoadOptions{WorkingState: protocol.DroidWorkingStateExecutingTool})
	k := kit.New(theme.Parse("light"), theme.FontChoice(""), theme.TextSize(""), 1)
	v := New(sessionID, Env{Controller: ctl, Ctx: context.Background(), Kit: func() *kit.Kit { return k }})
	v.disableAutoTrim = true
	tt := ui.NewTesterWith(func() {
		k.BindTheme()
		v.Build(nil)
	}, 900, 640, ui.TesterOptions{Now: start})
	defer assertCleanReactive(t, tt)
	for range 3 {
		tt.Frame()
	}

	const calls = 993
	lastID := "a1"
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	started := time.Now()
	for i := range calls {
		id := fmt.Sprintf("n%d", i)
		useBlock, _ := protocol.NewContentBlock(map[string]any{
			"type": "tool_use", "id": id, "name": "Read",
			"input":           map[string]any{"file_path": fmt.Sprintf("apps/native/pkg/theme/file%03d.go", i)},
			"scriptExecution": map[string]any{"runId": "s1", "outerToolUseId": "s1"},
		})
		use := protocol.FactoryDroidMessage{
			ID: fmt.Sprintf("a-%d", i), ParentID: lastID, Role: protocol.MessageRoleAssistant,
			Visibility: protocol.MessageVisibilityBoth, Content: []protocol.ContentBlock{useBlock},
			CreatedAt: ts + float64(2*i+2), UpdatedAt: ts + float64(2*i+2),
		}
		notifyStore(t, store, sessionID, protocol.CreateMessageNotification{Type: "create_message", Message: use})
		lastID = use.ID
		resBlock, _ := protocol.NewContentBlock(map[string]any{"type": "tool_result", "toolUseId": id, "content": "package theme"})
		res := protocol.FactoryDroidMessage{
			ID: fmt.Sprintf("r-%d", i), ParentID: lastID, Role: protocol.MessageRoleTool,
			Visibility: protocol.MessageVisibilityBoth, Content: []protocol.ContentBlock{resBlock},
			CreatedAt: ts + float64(2*i+3), UpdatedAt: ts + float64(2*i+3),
		}
		notifyStore(t, store, sessionID, protocol.CreateMessageNotification{Type: "create_message", Message: res})
		lastID = res.ID
		tt.Frame()
	}
	runtime.ReadMemStats(&after)
	totalKB := (after.TotalAlloc - before.TotalAlloc) >> 10
	t.Logf("%d streamed nested calls: %v, %d KB allocated total, %d KB per call", calls, time.Since(started), totalKB, totalKB/calls)
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "Read 993 files") {
		t.Fatalf("summary does not show the 993 files: %q", tt.Texts())
	}
	if totalKB > 256*1024 {
		t.Errorf("streaming %d nested calls allocated %d KB, more than 256 MB", calls, totalKB)
	}
}

// TestIncrementalBudget8000Messages proves that on an 8,000-message session
// (4,000 entries, about 8,000 virtual rows with Activity Summary folding),
// appending a streaming text chunk or a tool call + result touches O(1)
// elements (identical cost to a 40-message session, 0 unchanged rows
// rebuilt/remeasured, 0 reactive invariant errors).
func TestIncrementalBudget8000Messages(t *testing.T) {
	ui.TakeTurn(t)
	small := runIncrementalSession(t, 10)   // 40 messages
	large := runIncrementalSession(t, 2000) // 8,000 messages

	if large.entries < 4000 || large.rowSlots < 8000 {
		t.Fatalf("expected >=4000 entries & >=8000 rows, got entries=%d rows=%d", large.entries, large.rowSlots)
	}
	t.Logf("40-msg  (entries=%d rows=%d): stream=%+v tool_use=%+v tool_result=%+v",
		small.entries, small.rowSlots, small.chunkLast, small.toolUse, small.toolResult)
	t.Logf("8k-msg  (entries=%d rows=%d): stream=%+v tool_use=%+v tool_result=%+v",
		large.entries, large.rowSlots, large.chunkLast, large.toolUse, large.toolResult)

	// Streaming into an existing paragraph must make 0 new elements and match N=40.
	if large.chunkMax.Made != 0 {
		t.Errorf("8k streaming chunk Made = %d, want 0", large.chunkMax.Made)
	}
	if large.chunkMax.Restyled != 0 {
		t.Errorf("8k streaming chunk Restyled = %d, want 0", large.chunkMax.Restyled)
	}
	if large.chunkLast.Measured != small.chunkLast.Measured || large.chunkLast.Bindings != small.chunkLast.Bindings || large.chunkLast.Shaped != small.chunkLast.Shaped {
		t.Errorf("8k streaming chunk diverged from 40-msg baseline: 8k=%+v vs 40=%+v", large.chunkLast, small.chunkLast)
	}
	// Appending tool_use & tool_result must match the 40-message baseline (true O(1)).
	if large.toolUse.Made != small.toolUse.Made || large.toolUse.Measured != small.toolUse.Measured || large.toolUse.Bindings != small.toolUse.Bindings {
		t.Errorf("8k tool_use diverged from 40-msg baseline: 8k=%+v vs 40=%+v", large.toolUse, small.toolUse)
	}
	if large.toolResult.Made != small.toolResult.Made || large.toolResult.Measured != small.toolResult.Measured || large.toolResult.Bindings != small.toolResult.Bindings {
		t.Errorf("8k tool_result diverged from 40-msg baseline: 8k=%+v vs 40=%+v", large.toolResult, small.toolResult)
	}
}

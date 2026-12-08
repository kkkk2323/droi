package app

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"
)

func reportFrameStats(b *testing.B, before, after ui.Stats, n int) {
	b.Helper()
	if n <= 0 {
		return
	}
	f := float64(n)
	b.ReportMetric(float64(after.Made-before.Made)/f, "made/op")
	b.ReportMetric(float64(after.Measured-before.Measured)/f, "measured/op")
	b.ReportMetric(float64(after.Arranged-before.Arranged)/f, "arranged/op")
	b.ReportMetric(float64(after.Shaped-before.Shaped)/f, "shaped/op")
	b.ReportMetric(float64(after.Painted-before.Painted)/f, "painted/op")
	b.ReportMetric(float64(after.Bindings-before.Bindings)/f, "bindings/op")
	b.ReportMetric(float64(after.Restyled-before.Restyled)/f, "restyled/op")
}

func (h *harness) drainAndFrame() {
	h.mu.Lock()
	q := h.queue
	h.queue = nil
	h.mu.Unlock()
	for _, fn := range q {
		fn()
	}
	h.tt.Frame()
}

// BenchmarkRetainedFrames measures MyGo 1.0 retained-frame cost across the
// primary idle and live-update workloads: long session history (4,379 sessions
// + 372 subagents) and an 8,000-message loaded transcript receiving live tool
// calls and streaming chunks.
func BenchmarkRetainedFrames(b *testing.B) {
	b.Run("NewSessionPage_LongHistory", func(b *testing.B) {
		const sessionCount, subagentCount = 4379, 372
		sc, store := longHistory(sessionCount, subagentCount)
		h := newHarnessWith(b, sc, "", func(cfg *Config) { cfg.Prefs = store })
		h.until("the list", func() bool { return h.hasText("Task 0") })
		for range 20 {
			h.tt.Frame()
		}
		b.ReportAllocs()
		st0 := h.tt.Stats()
		b.ResetTimer()
		for range b.N {
			h.tt.Frame()
		}
		b.StopTimer()
		reportFrameStats(b, st0, h.tt.Stats(), b.N)
		h.assertClean()
	})

	b.Run("SessionWithSubagents_LongHistory", func(b *testing.B) {
		const sessionCount, subagentCount = 4379, 372
		sc, store := longHistory(sessionCount, subagentCount)
		h := newHarnessWith(b, sc, "", func(cfg *Config) { cfg.Prefs = store })
		h.until("the list", func() bool { return h.hasText("Task 0") })
		h.a.Go(Route{Name: "session", SessionID: historyID(0)})
		h.until("the transcript", func() bool { return h.hasText("hi") })
		for range 20 {
			h.tt.Frame()
		}
		b.ReportAllocs()
		st0 := h.tt.Stats()
		b.ResetTimer()
		for range b.N {
			h.tt.Frame()
		}
		b.StopTimer()
		reportFrameStats(b, st0, h.tt.Stats(), b.N)
		h.assertClean()
	})

	b.Run("LongTranscript8000_Idle", func(b *testing.B) {
		const messages = 8000
		h, id := longTranscriptHarness(b, workingSession(messages))
		_ = h.openLoaded(id, messages)
		for range 10 {
			h.tt.Frame()
		}
		b.ReportAllocs()
		st0 := h.tt.Stats()
		b.ResetTimer()
		for range b.N {
			h.tt.Frame()
		}
		b.StopTimer()
		reportFrameStats(b, st0, h.tt.Stats(), b.N)
		h.assertClean()
	})

	b.Run("LongTranscript8000_LiveToolCall_InProcess", func(b *testing.B) {
		const messages = 8000
		h, id := longTranscriptHarness(b, workingSession(messages))
		s := h.openLoaded(id, messages)
		store := h.a.ctl.Store()
		now := float64(time.Now().UnixMilli())
		parent := lastMessageID(s.Messages())

		b.ReportAllocs()
		st0 := h.tt.Stats()
		b.ResetTimer()
		for i := range b.N {
			use := fmt.Sprintf("toolu_inproc_%d", i)
			for _, m := range []map[string]any{
				{"id": "inproc-a-" + use, "parentId": parent, "role": "assistant", "createdAt": now, "updatedAt": now, "visibility": "both",
					"content": []any{map[string]any{"type": "tool_use", "id": use, "name": "Read", "input": map[string]any{"file_path": "/repo/main.go"}}}},
				{"id": "inproc-u-" + use, "parentId": "inproc-a-" + use, "role": "user", "createdAt": now, "updatedAt": now, "visibility": "both",
					"content": []any{map[string]any{"type": "tool_result", "toolUseId": use, "content": "package main\n"}}},
			} {
				raw, err := json.Marshal(map[string]any{"type": "create_message", "message": m})
				if err != nil {
					b.Fatal(err)
				}
				if err := store.HandleNotification(protocol.SessionNotificationParams{
					SessionID:    id,
					Notification: protocol.SessionNotificationParamsNotification{Type: protocol.SessionNotificationParamsNotificationTypeCreateMessage, Raw: raw},
				}, session.HandleOptions{}); err != nil {
					b.Fatal(err)
				}
				parent = m["id"].(string)
			}
			h.drainAndFrame()
		}
		b.StopTimer()
		reportFrameStats(b, st0, h.tt.Stats(), b.N)
		h.assertClean()
	})

	b.Run("LongTranscript8000_StreamingChunk_InProcess", func(b *testing.B) {
		const messages = 8000
		h, id := longTranscriptHarness(b, workingSession(messages))
		s := h.openLoaded(id, messages)
		store := h.a.ctl.Store()
		now := float64(time.Now().UnixMilli())
		parent := lastMessageID(s.Messages())
		streamID := "inproc-stream-msg"
		seedRaw, err := json.Marshal(map[string]any{
			"type": "create_message",
			"message": map[string]any{
				"id": streamID, "parentId": parent, "role": "assistant", "createdAt": now, "updatedAt": now, "visibility": "both",
				"content": []any{map[string]any{"type": "text", "text": "Start"}},
			},
		})
		if err != nil {
			b.Fatal(err)
		}
		if err := store.HandleNotification(protocol.SessionNotificationParams{
			SessionID:    id,
			Notification: protocol.SessionNotificationParamsNotification{Type: protocol.SessionNotificationParamsNotificationTypeCreateMessage, Raw: seedRaw},
		}, session.HandleOptions{}); err != nil {
			b.Fatal(err)
		}
		h.drainAndFrame()

		b.ReportAllocs()
		st0 := h.tt.Stats()
		b.ResetTimer()
		for i := range b.N {
			raw, err := json.Marshal(map[string]any{
				"type":       "assistant_text_delta",
				"messageId":  streamID,
				"blockIndex": 0,
				"textDelta":  fmt.Sprintf(" chunk-%d", i),
			})
			if err != nil {
				b.Fatal(err)
			}
			if err := store.HandleNotification(protocol.SessionNotificationParams{
				SessionID:    id,
				Notification: protocol.SessionNotificationParamsNotification{Type: protocol.SessionNotificationParamsNotificationTypeAssistantTextDelta, Raw: raw},
			}, session.HandleOptions{}); err != nil {
				b.Fatal(err)
			}
			h.drainAndFrame()
		}
		b.StopTimer()
		reportFrameStats(b, st0, h.tt.Stats(), b.N)
		h.assertClean()
	})

	b.Run("LongTranscript8000_LiveToolCall_FakeDaemon", func(b *testing.B) {
		const messages = 8000
		h, id := longTranscriptHarness(b, workingSession(messages))
		s := h.openLoaded(id, messages)
		now := time.Now().UnixMilli()
		parent := lastMessageID(s.Messages())
		expected := messages

		b.ReportAllocs()
		st0 := h.tt.Stats()
		b.ResetTimer()
		for i := range b.N {
			use := fmt.Sprintf("toolu_bench_%d", i)
			for _, m := range []map[string]any{
				{"id": "bench-a-" + use, "parentId": parent, "role": "assistant", "createdAt": now, "updatedAt": now, "visibility": "both",
					"content": []any{map[string]any{"type": "tool_use", "id": use, "name": "Read", "input": map[string]any{"file_path": "/repo/main.go"}}}},
				{"id": "bench-u-" + use, "parentId": "bench-a-" + use, "role": "user", "createdAt": now, "updatedAt": now, "visibility": "both",
					"content": []any{map[string]any{"type": "tool_result", "toolUseId": use, "content": "package main\n"}}},
			} {
				if err := h.d.Notify(id, map[string]any{"type": "create_message", "message": m}); err != nil {
					b.Fatal(err)
				}
				parent = m["id"].(string)
			}
			expected += 2
			h.until("the call", func() bool { return s.MessageCount() == expected })
			h.frame()
		}
		b.StopTimer()
		reportFrameStats(b, st0, h.tt.Stats(), b.N)
		h.assertClean()
	})
}

package transcript

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/protocol"
)

// makeWorkingTranscript builds an n-message display transcript shaped like
// a long working agent session (user turns, thinking + tool_use, KB-sized
// tool_result, markdown replies, plus periodic background Scripts).
func makeWorkingTranscript(n int) []protocol.FactoryDroidMessage {
	resultBody := strings.Repeat("func example() error {\n\treturn nil\n}\n", 60)
	msgs := make([]protocol.FactoryDroidMessage, 0, n)
	idSeq := 0
	turn, call := 0, 0
	mk := func(role protocol.MessageRole, content []map[string]any) protocol.FactoryDroidMessage {
		idSeq++
		raw, err := json.Marshal(content)
		if err != nil {
			panic(err)
		}
		var blocks []protocol.ContentBlock
		if err := json.Unmarshal(raw, &blocks); err != nil {
			panic(err)
		}
		return protocol.FactoryDroidMessage{
			ID:        fmt.Sprintf("m_%06d", idSeq),
			Role:      role,
			Content:   blocks,
			CreatedAt: float64(1_700_000_000_000 + idSeq*100),
			UpdatedAt: float64(1_700_000_000_000 + idSeq*100),
		}
	}
	for len(msgs) < n {
		turn++
		msgs = append(msgs, mk(protocol.MessageRoleUser, []map[string]any{
			{"type": "text", "text": fmt.Sprintf("Step %d: go on with the plan.", turn)},
		}))
		for k := 0; k < 1+turn%37 && len(msgs) < n-2; k++ {
			call++
			useID := fmt.Sprintf("toolu_%06d", call)
			msgs = append(msgs,
				mk(protocol.MessageRoleAssistant, []map[string]any{
					{"type": "thinking", "thinking": "I should read the next file to see how it is wired.", "signature": "sig"},
					{"type": "tool_use", "id": useID, "name": "Read", "input": map[string]any{"file_path": fmt.Sprintf("/repo/pkg/file%d.go", call)}},
				}),
				mk(protocol.MessageRoleTool, []map[string]any{
					{"type": "tool_result", "toolUseId": useID, "content": resultBody},
				}),
			)
		}
		if len(msgs) < n {
			msgs = append(msgs, mk(protocol.MessageRoleAssistant, []map[string]any{
				{"type": "text", "text": fmt.Sprintf("## Step %d\n\nDone. The files are wired as planned:\n\n- `main.go` starts it\n- `run.go` does the work\n", turn)},
			}))
		}
	}
	return msgs[:n]
}

func makeLiveToolCallMsgs(seq int) (useMsg, resMsg protocol.FactoryDroidMessage) {
	useID := fmt.Sprintf("toolu_live_%d", seq)
	mk := func(id string, role protocol.MessageRole, content []map[string]any) protocol.FactoryDroidMessage {
		raw, _ := json.Marshal(content)
		var blocks []protocol.ContentBlock
		_ = json.Unmarshal(raw, &blocks)
		return protocol.FactoryDroidMessage{
			ID:        id,
			Role:      role,
			Content:   blocks,
			CreatedAt: float64(1_800_000_000_000 + seq*100),
			UpdatedAt: float64(1_800_000_000_000 + seq*100),
		}
	}
	useMsg = mk(fmt.Sprintf("live_a_%d", seq), protocol.MessageRoleAssistant, []map[string]any{
		{"type": "thinking", "thinking": "Checking the next file.", "signature": "sig"},
		{"type": "tool_use", "id": useID, "name": "Read", "input": map[string]any{"file_path": "/repo/main.go"}},
	})
	resMsg = mk(fmt.Sprintf("live_t_%d", seq), protocol.MessageRoleTool, []map[string]any{
		{"type": "tool_result", "toolUseId": useID, "content": "package main\nfunc main() {}\n"},
	})
	return useMsg, resMsg
}

func makeStreamingChunkMsg(id string, seq int) protocol.FactoryDroidMessage {
	body := strings.Repeat("streaming output chunk ", 1+(seq%64))
	raw, _ := json.Marshal([]map[string]any{
		{"type": "text", "text": body, "isStreaming": true},
	})
	var blocks []protocol.ContentBlock
	_ = json.Unmarshal(raw, &blocks)
	return protocol.FactoryDroidMessage{
		ID:        id,
		Role:      protocol.MessageRoleAssistant,
		Content:   blocks,
		CreatedAt: 1_800_000_000_000,
		UpdatedAt: float64(1_800_000_000_000 + seq),
	}
}

func BenchmarkIncrementalAppend8000(b *testing.B) {
	const baseN = 8000
	base := makeWorkingTranscript(baseN)

	b.Run("FullRebuild", func(b *testing.B) {
		useMsg, _ := makeLiveToolCallMsgs(1)
		msgs := append(slices.Clone(base), useMsg)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var fresh Builder
			_ = fresh.BuildWithNotices(msgs, nil)
		}
	})

	b.Run("IncrementalAppendToolCall", func(b *testing.B) {
		const batch = 256
		prebuilt := make([]protocol.FactoryDroidMessage, batch)
		for i := range batch {
			useMsg, resMsg := makeLiveToolCallMsgs(i / 2)
			if i%2 == 0 {
				prebuilt[i] = useMsg
			} else {
				prebuilt[i] = resMsg
			}
		}
		msgs := make([]protocol.FactoryDroidMessage, baseN, baseN+batch)
		copy(msgs, base)
		var bl Builder
		_ = bl.BuildWithNotices(msgs, nil)
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			step := i % batch
			if step == 0 && i > 0 {
				b.StopTimer()
				msgs = msgs[:baseN]
				_ = bl.BuildWithNotices(msgs, nil)
				b.StartTimer()
			}
			msgs = append(msgs, prebuilt[step])
			_ = bl.BuildWithNotices(msgs, nil)
		}
	})

	b.Run("IncrementalStreamingChunk", func(b *testing.B) {
		const variants = 128
		chunks := make([]protocol.FactoryDroidMessage, variants)
		for i := range variants {
			chunks[i] = makeStreamingChunkMsg("stream_tail", i)
		}
		msgs := append(slices.Clone(base), chunks[0])
		var bl Builder
		_ = bl.BuildWithNotices(msgs, nil)
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			msgs[baseN] = chunks[(i+1)%variants]
			_ = bl.BuildWithNotices(msgs, nil)
		}
	})

	b.Run("IncrementalNoticeAndBuild", func(b *testing.B) {
		const batch = 64
		tailNotices := make([]protocol.FactoryDroidMessage, batch)
		for i := range batch {
			raw, _ := json.Marshal([]map[string]any{{"type": "text", "text": fmt.Sprintf("Script notification:\ntick %d", i)}})
			var blocks []protocol.ContentBlock
			_ = json.Unmarshal(raw, &blocks)
			tailNotices[i] = protocol.FactoryDroidMessage{
				ID:         fmt.Sprintf("script:notify:s:run1:u%d", i),
				Role:       protocol.MessageRoleUser,
				Visibility: protocol.MessageVisibilityLLMOnly,
				Content:    blocks,
				CreatedAt:  float64(1_800_000_000_000 + i*100),
			}
		}
		rawMsgs := make([]protocol.FactoryDroidMessage, baseN, baseN+batch)
		copy(rawMsgs, base)
		displayMsgs := slices.Clone(base)
		var nr NoticeReader
		var bl Builder
		notices := nr.Read(rawMsgs)
		_ = bl.BuildWithNotices(displayMsgs, notices)
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			step := i % batch
			if step == 0 && i > 0 {
				b.StopTimer()
				rawMsgs = rawMsgs[:baseN]
				notices = nr.Read(rawMsgs)
				_ = bl.BuildWithNotices(displayMsgs, notices)
				b.StartTimer()
			}
			rawMsgs = append(rawMsgs, tailNotices[step])
			notices = nr.Read(rawMsgs)
			_ = bl.BuildWithNotices(displayMsgs, notices)
		}
	})

	b.Run("IncrementalJobReader", func(b *testing.B) {
		const batch = 256
		prebuilt := make([]protocol.FactoryDroidMessage, batch)
		for i := range batch {
			useMsg, resMsg := makeLiveToolCallMsgs(i / 2)
			if i%2 == 0 {
				prebuilt[i] = useMsg
			} else {
				prebuilt[i] = resMsg
			}
		}
		msgs := make([]protocol.FactoryDroidMessage, baseN, baseN+batch)
		copy(msgs, base)
		var jr JobReader
		_ = jr.Read(msgs)
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			step := i % batch
			if step == 0 && i > 0 {
				b.StopTimer()
				msgs = msgs[:baseN]
				_ = jr.Read(msgs)
				b.StartTimer()
			}
			msgs = append(msgs, prebuilt[step])
			_ = jr.Read(msgs)
		}
	})
}

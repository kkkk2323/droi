package transcript

import (
	"encoding/json"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/protocol"
)

func TestIsUserTurnStart(t *testing.T) {
	t.Parallel()
	hidden := false
	userOnly := func(m *protocol.FactoryDroidMessage) { m.Visibility = protocol.MessageVisibilityUserOnly }
	llmOnly := func(m *protocol.FactoryDroidMessage) { m.Visibility = protocol.MessageVisibilityLLMOnly }
	notVisible := func(m *protocol.FactoryDroidMessage) { m.IsUserVisible = &hidden }

	cases := []struct {
		name string
		m    protocol.FactoryDroidMessage
		want bool
	}{
		{"question", msg("user", `[{"type":"text","text":"Why does login fail?"}]`), true},
		{"question with reminder", msg("user", `[{"type":"text","text":"<system-reminder>note</system-reminder>Fix it"}]`), true},
		{"picture only", msg("user", `[{"type":"image","source":{"type":"base64","mediaType":"image/png","data":"AA=="}}]`), true},
		{"tool result only", msg("user", `[{"type":"tool_result","toolUseId":"c1","content":"ok"}]`), false},
		{"tool role", msg("tool", `[{"type":"tool_result","toolUseId":"c1","content":"ok"}]`), false},
		{"system", msg("system", `[{"type":"text","text":"usage limit"}]`), false},
		{"user only system", msg("system", `[{"type":"text","text":"usage limit"}]`, userOnly), false},
		{"user only user", msg("user", `[{"type":"text","text":"receipt"}]`, userOnly), false},
		{"model only", msg("user", `[{"type":"text","text":"[From orchestrator]"}]`, llmOnly), false},
		{"hidden", msg("user", `[{"type":"text","text":"hidden"}]`, notVisible), false},
		{"reminder only", msg("user", `[{"type":"text","text":"<system-reminder>note</system-reminder>"}]`), false},
		{"notification only", msg("user", `[{"type":"text","text":"<system-notification>done</system-notification>"}]`), false},
		{"empty text", msg("user", `[{"type":"text","text":""}]`), false},
		{"assistant", msg("assistant", `[{"type":"text","text":"hi"}]`), false},
		{"queued record", msg("user", `[{"type":"text","text":"Answered queued questions (AskUser call q1):\nQ: \"Now?\"\nA: \"yes\""}]`, func(m *protocol.FactoryDroidMessage) { m.ID = "ask-user-answer:q1" }), true},
		{"queued receipt", msg("user", `[{"type":"text","text":"Answered queued questions (AskUser call q1)"}]`, userOnly, func(m *protocol.FactoryDroidMessage) { m.ID = "ask-user-receipt:q1" }), false},
	}
	malformed := msg("user", `[{"type":"text","text":"x"}]`)
	malformed.Content = []protocol.ContentBlock{{Type: protocol.ContentBlockTypeToolUse, Raw: json.RawMessage(`{"type":"tool_use","id":123}`)}}
	cases = append(cases, struct {
		name string
		m    protocol.FactoryDroidMessage
		want bool
	}{"malformed tool use", malformed, false})
	for _, c := range cases {
		if got := IsUserTurnStart(c.m); got != c.want {
			t.Errorf("%s: IsUserTurnStart = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestIsUserTurnStartMergesConsecutiveQueuedRecords(t *testing.T) {
	t.Parallel()
	record := func(call string) protocol.FactoryDroidMessage {
		return msg("user", `[{"type":"text","text":"Answered queued questions (AskUser call `+call+`):\nQ: \"Now?\"\nA: \"yes\""}]`, func(m *protocol.FactoryDroidMessage) { m.ID = "ask-user-answer:" + call })
	}
	receipt := func(call string) protocol.FactoryDroidMessage {
		m := msg("system", `[{"type":"text","text":"Answered queued questions (AskUser call `+call+`)"}]`, func(m *protocol.FactoryDroidMessage) { m.ID = "ask-user-receipt:" + call })
		m.Visibility = protocol.MessageVisibilityUserOnly
		return m
	}
	msgs := []protocol.FactoryDroidMessage{record("q1"), receipt("q1"), record("q2")}
	var b Builder
	entries := b.Build(msgs)
	if len(entries) != 1 || len(entries[0].Blocks) != 1 || len(entries[0].Blocks[0].Records) != 2 {
		t.Fatalf("builder entries = %#v", entries)
	}
	if !IsUserTurnStartAt(msgs, 0) {
		t.Fatal("the first queued record is a turn start")
	}
	if IsUserTurnStartAt(msgs, 1) {
		t.Fatal("a queued receipt is not a turn start")
	}
	if IsUserTurnStartAt(msgs, 2) {
		t.Fatal("a queued record after a receipt continues the merged entry, not a new turn")
	}
	afterReceipt := []protocol.FactoryDroidMessage{receipt("q0"), record("q3")}
	if !IsUserTurnStartAt(afterReceipt, 1) {
		t.Fatal("a queued record with no earlier record is a turn start")
	}
}

// A user message the Builder ignores opens no turn either.
func TestIsUserTurnStartMatchesTheBuilder(t *testing.T) {
	t.Parallel()
	hidden := false
	llmOnly := func(m *protocol.FactoryDroidMessage) { m.Visibility = protocol.MessageVisibilityLLMOnly }
	msgs := []protocol.FactoryDroidMessage{
		msg("user", `[{"type":"text","text":"first"}]`),
		msg("assistant", `[{"type":"text","text":"ok"}]`),
		msg("user", `[{"type":"tool_result","toolUseId":"c1","content":"ok"}]`),
		msg("user", `[{"type":"text","text":"hidden"}]`, func(m *protocol.FactoryDroidMessage) { m.IsUserVisible = &hidden }),
		msg("user", `[{"type":"text","text":"model"}]`, llmOnly),
		msg("user", `[{"type":"text","text":"second"}]`),
	}
	var entries []*Entry
	var b Builder
	entries = b.Build(msgs)
	var got []bool
	for _, m := range msgs {
		got = append(got, IsUserTurnStart(m))
	}
	want := []bool{true, false, false, false, false, true}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("message %d: IsUserTurnStart = %v, want %v", i, got[i], want[i])
		}
	}
	if len(entries) == 0 || !entries[0].User {
		t.Fatalf("builder entries = %#v", entries)
	}
}

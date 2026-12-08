package transcript

import (
	"encoding/json"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/protocol"
)

func userOnly(m *protocol.FactoryDroidMessage) { m.Visibility = protocol.MessageVisibilityUserOnly }

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestParseQueuedRecords(t *testing.T) {
	t.Parallel()
	got := ParseQueuedRecords("Answered queued questions (AskUser call call_1):\n" +
		`Q: "Which environment?"` + "\n" + `A: "staging"` + "\n" +
		`Q: "Two\nlines?"` + "\n" + `A: "yes, \"quoted\""` + "\n" +
		"Q: not json\nA: \"lost\"\n" +
		"Dismissed queued questions (AskUser call call_2): the user closed them without answering; their answers will not arrive.\n" +
		`Q: "Ship on Friday?"` + "\n" +
		"Withdrawn queued questions (AskUser call call_3): the agent withdrew them; no answer will arrive.\n" +
		`Q: "Still need logs?"` + "\n" +
		"Superseded queued questions (AskUser call call_4): the agent asked them again.")
	eq(t, got, []QueuedRecord{
		{ToolCallID: "call_1", State: QueuedAnswered, Answers: []QueuedAnswer{{"Which environment?", "staging"}, {"Two\nlines?", `yes, "quoted"`}}},
		{ToolCallID: "call_2", State: QueuedDismissed, Dismissed: true, Answers: []QueuedAnswer{{Question: "Ship on Friday?"}}},
		{ToolCallID: "call_3", State: QueuedWithdrawn, Answers: []QueuedAnswer{{Question: "Still need logs?"}}},
		{ToolCallID: "call_4", State: QueuedSuperseded},
	})
	if got := ParseQueuedRecords("Q: \"orphan\"\nA: \"answer\""); got != nil {
		t.Fatalf("lines before a header: %#v", got)
	}
}

// The receipt is not shown; the records that follow each other are one block
// of a user entry; a record that does not parse reads as the text it is.
func TestQueuedAskUserRecordsInTheTranscript(t *testing.T) {
	t.Parallel()
	answered := "Answered queued questions (AskUser call call_1):\nQ: \"Which environment?\"\nA: \"staging\""
	dismissed := "Dismissed queued questions (AskUser call call_2): the user closed them without answering; their answers will not arrive.\nQ: \"Ship on Friday?\""
	entries := Build([]protocol.FactoryDroidMessage{
		msg("user", `[{"type":"text","text":"Deploy it"}]`),
		msg("assistant", `[{"type":"tool_use","id":"call_1","name":"AskUser","input":{"questionnaire":"1. [question] Which environment?","blocking":false,"context":"The deploy needs a target.\nIt can wait."}},{"type":"tool_use","id":"call_2","name":"AskUser","input":{"blocking":false}},{"type":"tool_use","id":"call_3","name":"AskUser","input":{"blocking":false}},{"type":"tool_use","id":"call_4","name":"AskUser","input":{"questionnaire":"1. [question] Now?"}}]`),
		msg("tool", `[{"type":"tool_result","toolUseId":"call_1","content":"Queued."},{"type":"tool_result","toolUseId":"call_2","content":"Queued."},{"type":"tool_result","toolUseId":"call_3","content":"Queued."},{"type":"tool_result","toolUseId":"call_4","content":"1. Now? → yes"}]`),
		msg("system", `[{"type":"text","text":`+quote(answered)+`}]`, withID("ask-user-receipt:call_1"), userOnly),
		msg("user", `[{"type":"text","text":`+quote(answered)+`}]`, withID("ask-user-answer:call_1"), at(5)),
		msg("user", `[{"type":"text","text":`+quote(dismissed)+`}]`, withID("ask-user-answer:call_2"), at(6)),
		msg("assistant", `[{"type":"text","text":"Noted."}]`),
		msg("user", `[{"type":"text","text":"not a record"}]`, withID("ask-user-answer:call_9")),
	})
	eq(t, roles(entries), []string{"user", "assistant", "user", "assistant", "user"})
	rec := entries[2]
	if rec.ID != "ask-user-answer:call_1" || rec.CreatedAt != 6 || len(rec.Blocks) != 1 || rec.Blocks[0].Kind != QueuedAnswers {
		t.Fatalf("record entry %#v", rec)
	}
	eq(t, rec.Blocks[0].Records, []QueuedRecord{
		{ToolCallID: "call_1", State: QueuedAnswered, Answers: []QueuedAnswer{{"Which environment?", "staging"}}},
		{ToolCallID: "call_2", State: QueuedDismissed, Dismissed: true, Answers: []QueuedAnswer{{Question: "Ship on Friday?"}}},
	})
	if b := entries[4].Blocks; len(b) != 1 || b[0].Kind != Text || b[0].Text != "not a record" {
		t.Fatalf("an unreadable record: %#v", b)
	}
	calls := entries[1].Blocks[0].Calls
	states := []QueuedState{}
	for _, c := range calls {
		states = append(states, c.Queued)
	}
	eq(t, states, []QueuedState{QueuedAnswered, QueuedDismissed, QueuedWaiting, NotQueued})
	eq(t, Summary(calls[0]), "answered · The deploy needs a target.")
	eq(t, Summary(calls[2]), "waiting for your answer")
}

// A receipt marks its call answered before the record arrives.
func TestAReceiptResolvesItsCall(t *testing.T) {
	t.Parallel()
	answered := "Answered queued questions (AskUser call call_1):\nQ: \"Which?\"\nA: \"this\""
	entries := Build([]protocol.FactoryDroidMessage{
		msg("assistant", `[{"type":"tool_use","id":"call_1","name":"AskUser","input":{"blocking":false}}]`),
		msg("tool", `[{"type":"tool_result","toolUseId":"call_1","content":"Queued."}]`),
		msg("system", `[{"type":"text","text":`+quote(answered)+`}]`, withID("ask-user-receipt:call_1"), userOnly),
	})
	eq(t, roles(entries), []string{"assistant"})
	if got := entries[0].Blocks[0].Calls[0].Queued; got != QueuedAnswered {
		t.Fatalf("state %v", got)
	}
}

// From droid 1.23 a queued call's input has no `blocking`; its result's first
// line says it queued, or that it repeats a pending set, which it stands with.
func TestQueuedAskUserFromDroid123(t *testing.T) {
	t.Parallel()
	queued := quote("Queued. The user's answers will arrive later as a user message naming this AskUser call; keep working.\nPending queued questions:\n1. Which region?")
	repeat := quote("Not queued again: these questions are already pending as AskUser call call_1. The user's answers will arrive later as a user message; keep working.")
	answered := "Answered queued questions (AskUser call call_1):\nQ: \"Which region?\"\nA: \"eu-west\""
	calls := func(msgs ...protocol.FactoryDroidMessage) []*ToolCall {
		return Build(msgs)[0].Blocks[0].Calls
	}
	uses := msg("assistant", `[{"type":"tool_use","id":"call_1","name":"AskUser","input":{"questionnaire":"1. [question] Which region?\n[topic] Region\n[context] The region decides the CDN.\n[option] eu-west\n[option] us-east"}},`+
		`{"type":"tool_use","id":"call_2","name":"AskUser","input":{"questions":[{"question":"Which region?","context":"Asked again."}]}},`+
		`{"type":"tool_use","id":"call_3","name":"AskUser","input":{"questionnaire":"1. [question] Now?"}},`+
		`{"type":"tool_use","id":"call_4","name":"AskUser","input":{"questionnaire":"1. [question] Later?"}}]`)
	results := msg("tool", `[{"type":"tool_result","toolUseId":"call_1","content":`+queued+`},{"type":"tool_result","toolUseId":"call_2","content":`+repeat+`},`+
		`{"type":"tool_result","toolUseId":"call_3","content":"1. [question] Now?\n[answer] yes"},{"type":"tool_result","toolUseId":"call_4","content":`+queued+`,"isError":true}]`)
	states := func(cs []*ToolCall) []QueuedState {
		out := []QueuedState{}
		for _, c := range cs {
			out = append(out, c.Queued)
		}
		return out
	}

	waiting := calls(uses, results)
	eq(t, states(waiting), []QueuedState{QueuedWaiting, QueuedWaiting, NotQueued, NotQueued})
	eq(t, Summary(waiting[0]), "waiting for your answer · The region decides the CDN.")
	eq(t, Summary(waiting[1]), "waiting for your answer · Asked again.")

	done := calls(uses, results, msg("user", `[{"type":"text","text":`+quote(answered)+`}]`, withID("ask-user-answer:call_1")))
	eq(t, states(done), []QueuedState{QueuedAnswered, QueuedAnswered, NotQueued, NotQueued})

	// Before its result, a call with no input to say so is not known to queue.
	eq(t, states(calls(uses)), []QueuedState{NotQueued, NotQueued, NotQueued, NotQueued})
}
func TestQueuedSummary(t *testing.T) {
	t.Parallel()
	recs := []QueuedRecord{{Answers: []QueuedAnswer{{"Which?", "this"}}}, {Dismissed: true, Answers: []QueuedAnswer{{Question: "Now?"}}}}
	eq(t, QueuedSummary(recs), "Answered queued questions: Which? → this; Now?")
	eq(t, QueuedTitle(recs[1:]), "Dismissed queued questions")
	withdrawn := []QueuedRecord{{State: QueuedWithdrawn, Answers: []QueuedAnswer{{Question: "Still need logs?"}}}}
	eq(t, QueuedTitle(withdrawn), "Withdrawn queued questions")
	eq(t, QueuedSummary(withdrawn), "Withdrawn queued questions: Still need logs?")
	superseded := []QueuedRecord{{State: QueuedSuperseded}}
	eq(t, QueuedTitle(superseded), "Superseded queued questions")
	eq(t, QueuedSummary(superseded), "Superseded queued questions")
}

func TestWithdrawnAndSupersededQueuedAskUserBuildAndIncremental(t *testing.T) {
	t.Parallel()
	queued := quote("Queued. The user's answers will arrive later as a user message naming this AskUser call; keep working.")
	withdrawn := "Withdrawn queued questions (AskUser call call_w): the agent withdrew them; no answer will arrive.\nQ: \"Which port?\""
	superseded := "Superseded queued questions (AskUser call call_s): the agent asked them again."
	msgs := []protocol.FactoryDroidMessage{
		msg("assistant", `[{"type":"tool_use","id":"call_w","name":"AskUser","input":{"questions":[{"question":"Which port?"}]}},{"type":"tool_use","id":"call_s","name":"AskUser","input":{"questions":[{"question":"Which host?"}]}}]`),
		msg("tool", `[{"type":"tool_result","toolUseId":"call_w","content":`+queued+`},{"type":"tool_result","toolUseId":"call_s","content":`+queued+`}]`),
		msg("user", `[{"type":"text","text":`+quote(withdrawn)+`}]`, withID("ask-user-answer:call_w"), at(3)),
		msg("user", `[{"type":"text","text":`+quote(superseded)+`}]`, withID("ask-user-answer:call_s"), at(4)),
	}
	check := func(label string, entries []*Entry) {
		t.Helper()
		calls := entries[0].Blocks[0].Calls
		eq(t, []QueuedState{calls[0].Queued, calls[1].Queued}, []QueuedState{QueuedWithdrawn, QueuedSuperseded})
		eq(t, Summary(calls[0]), "withdrawn")
		eq(t, Summary(calls[1]), "superseded")
		eq(t, roles(entries), []string{"assistant", "user"})
		eq(t, entries[1].Blocks[0].Records, []QueuedRecord{
			{ToolCallID: "call_w", State: QueuedWithdrawn, Answers: []QueuedAnswer{{Question: "Which port?"}}},
			{ToolCallID: "call_s", State: QueuedSuperseded},
		})
	}
	check("Build", Build(msgs))
	var bl Builder
	var inc []*Entry
	for i := range msgs {
		inc = bl.Build(msgs[:i+1])
	}
	check("Builder", inc)
}

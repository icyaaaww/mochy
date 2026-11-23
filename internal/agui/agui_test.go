package agui

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

var update = flag.Bool("update", false, "rewrite golden files")

func mustCustom(t *testing.T, name string, v any) Event {
	t.Helper()
	e, err := NewCustom(name, v)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func mustActivity(t *testing.T, message, kind string, v any) Event {
	t.Helper()
	e, err := NewActivitySnapshot(message, kind, v)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// TestEncodeGolden pins the wire shape clients parse: a change here is a
// protocol change.
func TestEncodeGolden(t *testing.T) {
	events := []struct {
		name string
		ev   Event
	}{
		{"run_started", NewRunStarted("t1", "r1")},
		{"run_finished", NewRunFinished("t1", "r1")},
		{"run_error", NewRunError(FailureOutputTruncated, "cut")},
		{"step_started", NewStepStarted("round")},
		{"step_finished", NewStepFinished("round")},
		{"text_start", NewTextMessageStart("m1")},
		{"text_content", NewTextMessageContent("m1", "hi")},
		{"text_end", NewTextMessageEnd("m1")},
		{"reasoning_start", NewReasoningStart("m1")},
		{"reasoning_msg_start", NewReasoningMessageStart("m1r")},
		{"reasoning_msg_content", NewReasoningMessageContent("m1r", "think")},
		{"reasoning_msg_end", NewReasoningMessageEnd("m1r")},
		{"reasoning_end", NewReasoningEnd("m1")},
		{"tool_start", NewToolCallStart("c1", "Read", "m1")},
		{"tool_args", NewToolCallArgs("c1", `{"p":1}`)},
		{"tool_end", NewToolCallEnd("c1")},
		{"tool_result", NewToolCallResult("m2", "c1", "ok")},
		{"custom", mustCustom(t, "tool_progress", map[string]int{"done": 1})},
		{"custom_empty", mustCustom(t, "replay_end", nil)},
		{"round_reset_0", RoundReset(0)},
		{"round_reset_3", RoundReset(3)},
		{"run_error_empty", NewRunError(FailureInternal, "")},
		{"tool_result_empty", NewToolCallResult("m2", "c1", "")},
		{"run_error_new_kind", NewRunError(FailureCreditsExhausted, "余额不足")},
		{"message_usage", mustCustom(t, MessageUsageName, MessageUsage{MessageID: "m1", Usage: Usage{Input: 10, CacheRead: 4, Output: 3, Total: 13}})},
		{"inbox_withdrawn", mustCustom(t, InboxWithdrawnName, []InboxEntry{{Item: "it_1", Seq: 2, Kind: InboxUserMessage, Key: "k"}})},
		{"activity_snapshot", mustActivity(t, "context_compaction", "context_compaction", map[string]any{"message_id": 42, "message_uid": "msg_keep"})},
	}
	var buf bytes.Buffer
	for _, c := range events {
		b, err := json.Marshal(c.ev)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		buf.WriteString(c.name + "\t" + string(b) + "\n")
		var back Event
		if err := json.Unmarshal(b, &back); err != nil {
			t.Fatalf("%s: decode: %v", c.name, err)
		}
		if !reflect.DeepEqual(back, c.ev) {
			t.Errorf("%s: decode = %+v, want %+v", c.name, back, c.ev)
		}
	}
	golden := filepath.Join("testdata", "events.golden")
	if *update {
		if err := os.WriteFile(golden, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf.Bytes(), want) {
		t.Errorf("encoding differs from %s:\ngot:\n%s\nwant:\n%s", golden, buf.Bytes(), want)
	}
}

func TestResetRound(t *testing.T) {
	cases := []struct {
		name  string
		ev    Event
		round int
		reset bool
	}{
		{"zero", RoundReset(0), 0, true},
		{"five", RoundReset(5), 5, true},
		{"other custom", mustCustom(t, "round_discard", map[string]int{"round": 1}), 0, false},
		{"not custom", NewTextMessageEnd("m"), 0, false},
		{"missing round", Event{Type: Custom, Name: RoundResetName, Value: json.RawMessage(`{}`)}, 0, false},
		{"bad value", Event{Type: Custom, Name: RoundResetName, Value: json.RawMessage(`1`)}, 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, ok := ResetRound(c.ev)
			if r != c.round || ok != c.reset {
				t.Errorf("ResetRound = (%d, %v), want (%d, %v)", r, ok, c.round, c.reset)
			}
		})
	}
}

func TestNewCustomRejectsUnencodable(t *testing.T) {
	if _, err := NewCustom("x", make(chan int)); err == nil {
		t.Fatal("NewCustom(chan) succeeded")
	}
}

func TestAskUserQuestionJSON(t *testing.T) {
	exp := int64(30000)
	in := AskUserQuestion{
		QuestionID:  "q-123",
		ToolCallID:  "call-1",
		Status:      QuestionPending,
		Engaged:     true,
		ExpiresInMS: &exp,
		TimeoutMS:   60000,
		Prompt:      json.RawMessage(`{"kind":"mount"}`),
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte(`"question_id":"q-123"`)) {
		t.Fatalf("missing question_id in %s", b)
	}
	var got AskUserQuestion
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("round-trip = %+v, want %+v", got, in)
	}
	// Empty QuestionID is omitted on the wire.
	empty := AskUserQuestion{ToolCallID: "call-1", Status: QuestionCancelled}
	b, err = json.Marshal(empty)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("question_id")) {
		t.Fatalf("empty question_id was not omitted: %s", b)
	}
}

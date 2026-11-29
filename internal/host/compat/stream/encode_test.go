package stream

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/runevent"
)

var completed = domain.Outcome{Status: domain.Completed}

// priming is the old primingScript as native chunks: a round of reasoning,
// text and one tool call with its result, then a round of text.
func priming(t *testing.T) *log {
	return newLog(t).genStart(1, 0).openRound(1, "n0").
		ev(runevent.NewReasoningStart("m1"), runevent.NewReasoningMessageStart("m1:reasoning"),
			runevent.NewReasoningMessageContent("m1:reasoning", "think"),
			runevent.NewReasoningMessageEnd("m1:reasoning"), runevent.NewReasoningEnd("m1"),
			runevent.NewTextMessageStart("m1"), runevent.NewTextMessageContent("m1", "Hello"),
			runevent.NewToolCallStart("tc1", "search", "m1"), runevent.NewToolCallArgs("tc1", `{"q":"x"}`),
			runevent.NewToolCallEnd("tc1"), runevent.NewTextMessageEnd("m1"),
			runevent.NewToolCallResult("n2", "tc1", "found")).
		openRound(2, "n2").
		ev(runevent.NewTextMessageStart("m3"), runevent.NewTextMessageContent("m3", "Done"), runevent.NewTextMessageEnd("m3"))
}

// Ports TestAGUIStreamEncoder_EventIDOnChunks/_NoEventIDOnLifecycle with one
// event per native chunk: RUN_STARTED and the terminal event carry no id, data
// ids follow seq-1 strictly, silent chunks leave a gap of their own seq.
func TestEventIDsFollowSeq(t *testing.T) {
	l := priming(t).seal(completed)
	fs, aborted := serve(t, Fresh(), &follower{l: l})
	if aborted {
		t.Fatal("aborted")
	}
	if fs[0].typ() != "RUN_STARTED" || fs[0].id != noID {
		t.Fatalf("first frame %v id %d, want RUN_STARTED without id", fs[0].ev, fs[0].id)
	}
	if last := fs[len(fs)-1]; last.typ() != "RUN_FINISHED" || last.id != noID {
		t.Fatalf("last frame %v id %d, want RUN_FINISHED without id", last.ev, last.id)
	}
	if _, ok := fs[0].ev["resumeOffset"]; ok {
		t.Fatal("a fresh stream carries resumeOffset")
	}
	var ids []int64
	for _, f := range fs[1 : len(fs)-1] {
		ids = append(ids, f.id)
	}
	want := []int64{2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 15, 16, 17}
	if len(ids) != len(want) {
		t.Fatalf("ids %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("ids %v, want %v", ids, want)
		}
	}
}

func TestLiveChunkIDCarriesGen(t *testing.T) {
	l := newLog(t).genStart(3, 0).ev(runevent.NewTextMessageStart("m"), runevent.NewTextMessageContent("m", "x")).seal(completed)
	fs, _ := serve(t, Fresh(), &follower{l: l, liveFrom: 3})
	if got := types(fs); got != "RUN_STARTED TEXT_MESSAGE_START#1 TEXT_MESSAGE_CONTENT#3000000002 TEXT_MESSAGE_END RUN_FINISHED" {
		t.Fatalf("frames %s", got)
	}
}

// Ports the TC_END-before-TC_RESULT guard and the close order before a
// terminal event (code:chat#34): reasoning, tool calls by id, then text.
func TestClosesOpenStreams(t *testing.T) {
	l := newLog(t).genStart(1, 0).openRound(1, "").
		ev(runevent.NewTextMessageStart("m"), runevent.NewToolCallStart("c", "x", "m"), runevent.NewToolCallStart("a", "x", "m"), runevent.NewToolCallStart("b", "x", "m"),
			runevent.NewToolCallResult("n", "b", "r"), runevent.NewReasoningStart("m"), runevent.NewReasoningMessageStart("m:reasoning")).
		seal(domain.Outcome{Status: domain.Failed, FailureKind: runevent.FailureRateLimited, Reason: "slow down"})
	fs, _ := serve(t, Fresh(), &follower{l: l})
	want := "RUN_STARTED TEXT_MESSAGE_START#2 TOOL_CALL_START#3 TOOL_CALL_START#4 TOOL_CALL_START#5 TOOL_CALL_END#6 TOOL_CALL_RESULT#6 " +
		"REASONING_START#7 REASONING_MESSAGE_START#8 REASONING_MESSAGE_END REASONING_END TOOL_CALL_END TOOL_CALL_END " +
		"TEXT_MESSAGE_END RUN_ERROR"
	if got := types(fs); got != want {
		t.Fatalf("frames\n %s\nwant\n %s", got, want)
	}
	if fs[11].ev["toolCallId"] != "a" || fs[12].ev["toolCallId"] != "c" {
		t.Fatalf("open calls closed out of order: %v %v", fs[11].ev, fs[12].ev)
	}
	last := fs[len(fs)-1].ev
	if last["code"] != "upstream_error" || last["message"] != "slow down" {
		t.Fatalf("RUN_ERROR %v", last)
	}
}

// START and RESULT carry the same tool call id through compat.
func TestToolCallIDsPassThrough(t *testing.T) {
	fs, _ := serve(t, Fresh(), &follower{l: priming(t).seal(completed)})
	var start, result string
	for _, f := range fs {
		switch f.typ() {
		case "TOOL_CALL_START":
			start, _ = f.ev["toolCallId"].(string)
		case "TOOL_CALL_RESULT":
			result, _ = f.ev["toolCallId"].(string)
		}
	}
	if start == "" || start != result {
		t.Fatalf("START %q, RESULT %q", start, result)
	}
}

// Old TestAGUIStreamEncoder_ContextCompaction: a compaction reaches the old
// client as STEP_STARTED, the context_compaction ACTIVITY_SNAPSHOT naming
// the first message the model still sees raw, then STEP_FINISHED; a failed
// one as the step alone. Each frame is the old encoder's JSON, its
// timestamp aside, under the id of its chunk.
func TestContextCompactionFrames(t *testing.T) {
	snap, err := runevent.NewActivitySnapshot("context_compaction", "context_compaction",
		map[string]any{"message_id": 42, "message_uid": "msg_keep"})
	if err != nil {
		t.Fatal(err)
	}
	l := newLog(t).genStart(1, 0).
		ev(runevent.NewStepStarted("context_compaction"), snap, runevent.NewStepFinished("context_compaction"),
			runevent.NewStepStarted("context_compaction"), runevent.NewStepFinished("context_compaction")).
		seal(completed)
	fs, _ := serve(t, Fresh(), &follower{l: l})
	old := []string{
		`{"type":"STEP_STARTED","stepName":"context_compaction"}`,
		`{"type":"ACTIVITY_SNAPSHOT","messageId":"context_compaction","activityType":"context_compaction","content":{"message_id":42,"message_uid":"msg_keep"},"replace":true}`,
		`{"type":"STEP_FINISHED","stepName":"context_compaction"}`,
		`{"type":"STEP_STARTED","stepName":"context_compaction"}`,
		`{"type":"STEP_FINISHED","stepName":"context_compaction"}`,
	}
	got := fs[1 : len(fs)-1]
	if len(got) != len(old) {
		t.Fatalf("frames %s", types(fs))
	}
	for i, w := range old {
		var want map[string]any
		if err := json.Unmarshal([]byte(w), &want); err != nil {
			t.Fatal(err)
		}
		ev := got[i].ev
		if _, ok := ev["timestamp"].(float64); !ok {
			t.Fatalf("frame %d has no timestamp: %v", i, ev)
		}
		delete(ev, "timestamp")
		if !reflect.DeepEqual(ev, want) || got[i].id != int64(i+1) {
			t.Fatalf("frame %d: %v id %d\nwant %v", i, got[i].ev, got[i].id, want)
		}
	}
}

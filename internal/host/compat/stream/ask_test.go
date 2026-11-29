package stream

import (
	"testing"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/runevent"
)

func ask(status string, expires bool) runevent.AskUserQuestion {
	q := runevent.AskUserQuestion{QuestionID: "q1", ToolCallID: "tc1", Status: status}
	if expires {
		left := int64(5000)
		q.ExpiresInMS, q.TimeoutMS = &left, 600000
	}
	return q
}

// asked is s8 in native chunks: gen 1 asks and parks; gen 2, after the
// answer, settles the call and replies.
func asked(t *testing.T, settleFirst bool) *log {
	l := newLog(t).genStart(1, 0).openRound(1, "n0").
		ev(runevent.NewToolCallStart("tc1", "AskUserQuestion", "m1"), runevent.NewToolCallArgs("tc1", "{}"),
			runevent.NewToolCallEnd("tc1")).
		custom(runevent.AskUserQuestionName, ask(runevent.QuestionPending, true))
	if settleFirst {
		l.custom(runevent.AskUserQuestionName, ask(runevent.QuestionCancelled, false))
	}
	return l.genStart(2, 2).
		custom(runevent.AskUserQuestionName, ask(runevent.QuestionAnswered, false)).
		ev(runevent.NewToolCallResult("n2", "tc1", "answered")).
		openRound(2, "n1").ev(runevent.NewTextMessageStart("m3"), runevent.NewTextMessageEnd("m3")).
		seal(completed)
}

// s8 (code:inbox#22): when the answered run resumes in a new gen, the old
// stream shows the parked question pending again under that chunk's id,
// without a countdown and without round_discard, then the answer.
func TestResumedGenReshowsPendingQuestion(t *testing.T) {
	fs, _ := serve(t, Fresh(), &follower{l: asked(t, false)})
	want := "RUN_STARTED TOOL_CALL_START#2 TOOL_CALL_ARGS#3 TOOL_CALL_END#4 ask_user_question#5 " +
		"ask_user_question#6 ask_user_question#7 TOOL_CALL_RESULT#8 TEXT_MESSAGE_START#10 TEXT_MESSAGE_END#11 RUN_FINISHED"
	if got := types(fs); got != want {
		t.Fatalf("frames\n %s\nwant\n %s", got, want)
	}
	again, _ := fs[5].ev["value"].(map[string]any)
	if len(again) != 2 || again["status"] != runevent.QuestionPending || again["tool_call_id"] != "tc1" {
		t.Fatalf("re-shown question %v, want {status:pending tool_call_id:tc1}", again)
	}
	if v, _ := fs[6].ev["value"].(map[string]any); v["status"] != runevent.QuestionAnswered {
		t.Fatalf("after the re-show %v, want answered", v)
	}
}

// The old stream names a question by its call: no ask_user_question it
// writes, live or shown again in a new gen, carries the native question id.
func TestQuestionShownWithoutItsID(t *testing.T) {
	fs, _ := serve(t, Fresh(), &follower{l: asked(t, false)})
	n := 0
	for _, f := range fs {
		if !f.is(runevent.AskUserQuestionName) {
			continue
		}
		n++
		v, _ := f.ev["value"].(map[string]any)
		if _, has := v["question_id"]; has || v["tool_call_id"] != "tc1" {
			t.Fatalf("ask_user_question %v, want tool_call_id tc1 and no question_id", v)
		}
	}
	if n != 3 {
		t.Fatalf("%d ask_user_question frames, want 3: %s", n, types(fs))
	}
}

// A question settled before the new gen is not shown again.
func TestSettledQuestionNotReshown(t *testing.T) {
	fs, _ := serve(t, Fresh(), &follower{l: asked(t, true)})
	n := 0
	for _, f := range fs {
		if v, _ := f.ev["value"].(map[string]any); f.is(runevent.AskUserQuestionName) && v["status"] == runevent.QuestionPending {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("pending shown %d times, want once: %s", n, types(fs))
	}
}

// A takeover in an open round withdraws it, then re-shows a pending
// question of an earlier round.
func TestTakeoverDiscardsThenReshows(t *testing.T) {
	l := newLog(t).genStart(1, 0).openRound(1, "n0").
		custom(runevent.AskUserQuestionName, ask(runevent.QuestionPending, true)).
		openRound(2, "n1").ev(runevent.NewTextMessageStart("m2")).
		genStart(2, 2).seal(completed)
	fs, _ := serve(t, Fresh(), &follower{l: l})
	if got := types(fs); got != "RUN_STARTED ask_user_question#2 TEXT_MESSAGE_START#4 round_discard#5 ask_user_question#5 RUN_FINISHED" {
		t.Fatalf("frames %s", got)
	}
}

// s5 (commits-3#29): a run ended by a user stop ends every reader's stream
// with RUN_ERROR cancelled "run was cancelled", after closing what is open:
// the live POST stream and a reconnect, also one before any chunk.
func TestUserStopEndsWithCancelled(t *testing.T) {
	stop := domain.Outcome{Status: domain.Cancelled}
	l := script(t, 3).seal(stop)
	held := newLog(t).genStart(1, 0).seal(stop)
	for name, run := range map[string]func() []frame{
		"live":             func() []frame { fs, _ := serve(t, Fresh(), &follower{l: l}); return fs },
		"reconnect":        func() []frame { fs, _ := serve(t, Resume(l.head(), 2), &follower{l: l}); return fs },
		"before any chunk": func() []frame { fs, _ := serve(t, Fresh(), &follower{l: held}); return fs },
	} {
		fs := run()
		last := fs[len(fs)-1].ev
		if last["type"] != "RUN_ERROR" || last["code"] != "cancelled" || last["message"] != "run was cancelled" {
			t.Fatalf("%s: terminal %v (%s)", name, last, types(fs))
		}
	}
}

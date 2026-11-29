package stream

import (
	"testing"

	"github.com/mochyai/mochy/internal/runevent"
)

// todoRun is the s9 second run in native chunks: a TodoWrite round committed
// (its calls closed), its result, then the gated text round.
// Seqs: 1 GenStart, 2 Round1, 3 TC_START, 4 TC_ARGS, 5 TC_END, 6 TC_RESULT,
// 7 Round2, 8 TMS, 9 "second".
func todoRun(t *testing.T) *log {
	return newLog(t).genStart(1, 0).openRound(1, "n0").
		ev(runevent.NewToolCallStart("tc1", "TodoWrite", "m1"), runevent.NewToolCallArgs("tc1", "{}"),
			runevent.NewToolCallEnd("tc1"), runevent.NewToolCallResult("n2", "tc1", "Todos have been modified")).
		openRound(2, "n1").
		ev(runevent.NewTextMessageStart("m3"), runevent.NewTextMessageContent("m3", "second"))
}

// s9 (commits-4#50, code:chat#22): from=round starts where the old round
// began, at the previous round's commit, so the TodoWrite result comes
// first; resumeOffset names the chunk before it, roundAfter the committed
// node, and replay_end follows the backlog.
func TestResumeRoundBeginsAfterPreviousCommit(t *testing.T) {
	l := todoRun(t)
	p := ResumeRound(l.head())
	l.ev(runevent.NewTextMessageContent("m3", " round"), runevent.NewTextMessageEnd("m3")).seal(completed)
	fs, _ := serve(t, p, &follower{l: l})
	if fs[0].ev["resumeOffset"] != float64(5) || fs[0].ev["roundAfter"] != "n1" || fs[0].ev["liveOffset"] != float64(9) {
		t.Fatalf("RUN_STARTED %v, want resumeOffset 5 liveOffset 9 roundAfter n1", fs[0].ev)
	}
	want := "RUN_STARTED TOOL_CALL_RESULT#5 TEXT_MESSAGE_START#7 TEXT_MESSAGE_CONTENT#8 replay_end " +
		"TEXT_MESSAGE_CONTENT#9 TEXT_MESSAGE_END#10 RUN_FINISHED"
	if got := types(fs); got != want {
		t.Fatalf("frames\n %s\nwant\n %s", got, want)
	}
}

// A first round has no earlier commit: from=round starts after the GenStart.
func TestResumeFirstRoundStartsAfterGenStart(t *testing.T) {
	l := newLog(t).genStart(1, 0).openRound(1, "n0").ev(runevent.NewTextMessageStart("m1"))
	p := ResumeRound(l.head())
	l.seal(completed)
	fs, _ := serve(t, p, &follower{l: l})
	if got := types(fs); got != "RUN_STARTED TEXT_MESSAGE_START#2 replay_end TEXT_MESSAGE_END RUN_FINISHED" {
		t.Fatalf("frames %s", got)
	}
}

// s9 (code:chat#15): a resume at a live id the stream has not persisted
// yet resends that chunk before replay_end, then the live tail.
func TestResumeLiveIDSendsChunkBeforeReplayEnd(t *testing.T) {
	l := script(t, 1)
	h := l.head() // durable up to seq 4
	l.ev(runevent.NewTextMessageContent("m", "a"), runevent.NewTextMessageContent("m", "b")).seal(completed)
	p := Resume(h, 1*GenBase+4) // the live chunk at seq 5 the client applied
	fs, _ := serve(t, p, &follower{l: l, liveFrom: 5})
	want := "RUN_STARTED TEXT_MESSAGE_CONTENT#1000000004 replay_end TEXT_MESSAGE_CONTENT#1000000005 TEXT_MESSAGE_END RUN_FINISHED"
	if got := types(fs); got != want {
		t.Fatalf("frames\n %s\nwant\n %s", got, want)
	}
}

// s9 (rows 42/58, docs-3#12): the old cursor names the next chunk, so an
// offset one past the last id an ended run showed has nothing after it and
// is Done (404 run not found); the last id itself resends that chunk.
func TestResumeAtHeadOfEndedRunIsDone(t *testing.T) {
	l := todoRun(t).seal(completed)
	all, _ := serve(t, Fresh(), &follower{l: l})
	last := int64(-1)
	for _, f := range all {
		last = max(last, f.id)
	}
	if p := Resume(l.head(), last+1); !p.Done {
		t.Fatalf("Resume(%d) past the end = %+v, want Done", last+1, p)
	}
	if p := Resume(l.head(), last); p.Done || p.Lost {
		t.Fatalf("Resume(%d) at the last id = %+v, want it resent", last, p)
	}
}

package stream

import (
	"encoding/json"
	"testing"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/runevent"
)

// takeover: gen 1 writes round 1 and opens round 2; gen 2 restarts round 2.
// Seqs: 1 GenStart, 2 Round1, 3-5 text m1, 6 Round2, 7 TMS m2, 8 delta,
// 9 GenStart g2 r2, 10 Round2, 11 TMS m3, 12 delta, 13 Seal.
func takeover(t *testing.T) *log {
	return newLog(t).genStart(1, 0).openRound(1, "n0").
		ev(runevent.NewTextMessageStart("m1"), runevent.NewTextMessageContent("m1", "a"), runevent.NewTextMessageEnd("m1")).
		openRound(2, "n1").ev(runevent.NewTextMessageStart("m2"), runevent.NewTextMessageContent("m2", "dead")).
		genStart(2, 2).openRound(2, "n1").
		ev(runevent.NewTextMessageStart("m3"), runevent.NewTextMessageContent("m3", "live")).
		seal(completed)
}

// A reader crossing a takeover GenStart gets round_discard naming the open
// round's assistant message, then the new gen's round from a clean state.
func TestTakeoverDiscardsOpenRound(t *testing.T) {
	fs, _ := serve(t, Fresh(), &follower{l: takeover(t)})
	want := "RUN_STARTED TEXT_MESSAGE_START#2 TEXT_MESSAGE_CONTENT#3 TEXT_MESSAGE_END#4 TEXT_MESSAGE_START#6 " +
		"TEXT_MESSAGE_CONTENT#7 round_discard#8 TEXT_MESSAGE_START#10 TEXT_MESSAGE_CONTENT#11 TEXT_MESSAGE_END RUN_FINISHED"
	if got := types(fs); got != want {
		t.Fatalf("frames\n %s\nwant\n %s", got, want)
	}
	v, _ := fs[6].ev["value"].(map[string]any)
	if v["message_id"] != "m2" {
		t.Fatalf("round_discard value %v, want message_id m2", fs[6].ev["value"])
	}
	if n := len(fs) - 2; fs[n].ev["messageId"] != "m3" {
		t.Fatalf("closing TEXT_MESSAGE_END %v, want m3", fs[n].ev)
	}
}

// A new gen after a committed round (every stream closed) withdraws
// nothing: no round_discard with an empty message id (s8).
func TestNoDiscardAfterCommittedRound(t *testing.T) {
	l := newLog(t).genStart(1, 0).openRound(1, "").
		ev(runevent.NewTextMessageStart("m1"), runevent.NewTextMessageEnd("m1")).
		genStart(2, 2).seal(completed)
	fs, _ := serve(t, Fresh(), &follower{l: l})
	if got := types(fs); got != "RUN_STARTED TEXT_MESSAGE_START#2 TEXT_MESSAGE_END#3 RUN_FINISHED" {
		t.Fatalf("frames %s", got)
	}
}

// A takeover GenStart hidden before ShowFrom invalidates the cursor.  If it
// were replayed silently, the first visible delta would have no message start.
func TestResumeRejectsSilentTakeoverStart(t *testing.T) {
	l := takeover(t)
	p := Plan{Resumed: true, ResumeOffset: 11, LiveOffset: 13, ShowFrom: 12}
	fs, aborted := serve(t, p, &follower{l: l})
	if !aborted {
		t.Fatalf("resume did not abort: %s", types(fs))
	}
	if len(fs) != 1 || !fs[0].is(string(runevent.RunStarted)) {
		t.Fatalf("frames after invalidated cursor: %s", types(fs))
	}
}

// A resume whose cursor sits in a voided range resyncs: resumeOffset is
// N+1, no liveOffset, and the connection drops after RUN_STARTED.
func TestResumeAtVoidedCursorIsLost(t *testing.T) {
	h := takeover(t).head()
	for _, n := range []int64{7, 1*GenBase + 7, 2*GenBase + 7} {
		p := Resume(h, n)
		if !p.Lost || p.ResumeOffset != n+1 {
			t.Fatalf("Resume(%d) = %+v, want lost at %d", n, p, n+1)
		}
		fs, aborted := serve(t, p, &follower{l: takeover(t)})
		if !aborted || len(fs) != 1 || fs[0].ev["resumeOffset"] != float64(n+1) {
			t.Fatalf("Resume(%d): aborted %v frames %s %v", n, aborted, types(fs), fs[0].ev)
		}
		if _, ok := fs[0].ev["liveOffset"]; ok {
			t.Fatalf("lost resume carries liveOffset")
		}
	}
}

func TestResumeLiveCursor(t *testing.T) {
	l := takeover(t)
	h := l.head()
	// The gen 2 chunk at seq 11, shown live, as the client saw it.
	if p := Resume(h, 2*GenBase+10); p.Lost || p.ShowFrom != 11 {
		t.Fatalf("live cursor of gen 2: %+v", p)
	}
	// A live id of the current gen not yet durable is awaited.
	if p := Resume(newLog(t).genStart(2, 0).head(), 2*GenBase+5); p.Lost || p.ShowFrom != 6 {
		t.Fatalf("live cursor past the tail: %+v", p)
	}
}

// A stored run that ended with nothing after the offset is Done (404).
func TestResumeAfterEndIsDone(t *testing.T) {
	h := script(t, 2).seal(completed).head()
	for _, n := range []int64{5, 6, 9} {
		if p := Resume(h, n); !p.Done {
			t.Fatalf("Resume(%d) = %+v, want Done", n, p)
		}
	}
	if p := Resume(h, 4); p.Done || p.Lost {
		t.Fatalf("Resume(4) = %+v, want the last chunk resent", p)
	}
	if p := ResumeRound(newLog(t).seal(completed).head()); !p.Done {
		t.Fatalf("ResumeRound of an empty ended stream: %+v", p)
	}
}

func TestTerminalCodes(t *testing.T) {
	cases := []struct {
		o         domain.Outcome
		typ, code string
		msg       string
	}{
		{domain.Outcome{Status: domain.Completed}, "RUN_FINISHED", "", ""},
		{domain.Outcome{Status: domain.Cancelled}, "RUN_ERROR", "cancelled", "run was cancelled"},
		{domain.Outcome{Status: domain.Interrupted, FailureKind: runevent.FailureInterrupted}, "RUN_ERROR", "internal_error", ""},
		{domain.Outcome{Status: domain.Failed, FailureKind: runevent.FailureAuth, Reason: "r"}, "RUN_ERROR", "upstream_error", "r"},
		{domain.Outcome{Status: domain.Failed, FailureKind: runevent.FailureContextOverflow}, "RUN_ERROR", "upstream_error", ""},
		{domain.Outcome{Status: domain.Failed, FailureKind: runevent.FailureOutputTruncated}, "RUN_ERROR", "output_incomplete", ""},
		{domain.Outcome{Status: domain.Failed, FailureKind: runevent.FailureContentFiltered}, "RUN_ERROR", "output_incomplete", ""},
		{domain.Outcome{Status: domain.Failed, FailureKind: runevent.FailureCreditsExhausted, Reason: "c"}, "RUN_ERROR", "credits_exhausted", "c"},
		{domain.Outcome{Status: domain.Failed, FailureKind: runevent.FailureMachineUnavailable}, "RUN_ERROR", "machine_unavailable", ""},
		{domain.Outcome{Status: domain.Failed, FailureKind: runevent.FailureImageUndeliverable, Reason: "第 1 张图片无法发送给模型：图片内容损坏或格式无法解码"}, "RUN_ERROR", "image_undeliverable", "第 1 张图片无法发送给模型：图片内容损坏或格式无法解码"},
		{domain.Outcome{Status: domain.Failed, FailureKind: runevent.FailureBudgetExhausted}, "RUN_ERROR", "internal_error", ""},
		{domain.Outcome{Status: domain.TimedOut}, "RUN_ERROR", "internal_error", ""},
	}
	for _, c := range cases {
		b, _ := json.Marshal(Terminal(c.o, "t", "r"))
		var ev map[string]any
		_ = json.Unmarshal(b, &ev)
		if ev["type"] != c.typ || (c.typ == "RUN_ERROR" && (ev["code"] != c.code || ev["message"] != c.msg)) {
			t.Errorf("%+v: %v, want %s %s %q", c.o, ev, c.typ, c.code, c.msg)
		}
		if c.typ == "RUN_FINISHED" && (ev["threadId"] != "t" || ev["runId"] != "r") {
			t.Errorf("RUN_FINISHED %v", ev)
		}
	}
}

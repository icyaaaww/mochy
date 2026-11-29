package stream

import (
	"encoding/json"
	"maps"
	"testing"

	"github.com/mochyai/mochy/internal/runevent"
)

// propertyScript is a run with reasoning, arguments in several fragments,
// two parallel calls and their results, a round switch, a round taken
// over mid-way and an image reply. Gen 1 commits round 1 and opens round
// 2; gen 2 restarts round 2.
func propertyScript(t *testing.T) *log {
	return newLog(t).genStart(1, 0).openRound(1, "n0").
		ev(runevent.NewReasoningStart("m1"), runevent.NewReasoningMessageStart("r1"),
			runevent.NewReasoningMessageContent("r1", "think "), runevent.NewReasoningMessageContent("r1", "hard"),
			runevent.NewReasoningMessageEnd("r1"), runevent.NewReasoningEnd("m1"),
			runevent.NewTextMessageStart("m1"), runevent.NewTextMessageContent("m1", "calling"),
			runevent.NewToolCallStart("c1", "read", "m1"), runevent.NewToolCallArgs("c1", `{"pa`), runevent.NewToolCallArgs("c1", `th":"a"}`),
			runevent.NewToolCallStart("c2", "read", "m1"), runevent.NewToolCallArgs("c2", `{"path":"b"}`),
			runevent.NewToolCallEnd("c1"), runevent.NewToolCallEnd("c2"), runevent.NewTextMessageEnd("m1"),
			runevent.NewToolCallResult("c2", "t2", "B"), runevent.NewToolCallResult("c1", "t1", "A")).
		openRound(2, "t1").
		ev(runevent.NewTextMessageStart("m2"), runevent.NewTextMessageContent("m2", "doomed")).
		genStart(2, 2).openRound(2, "t1").
		ev(runevent.NewTextMessageStart("m3"), runevent.NewTextMessageContent("m3", "fine "), runevent.NewTextMessageContent("m3", "answer")).
		seal(completed)
}

// shown drops RUN_STARTED and replay_end: what is left is what the client
// renders.
func shown(fs []frame) []frame {
	var out []frame
	for _, f := range fs {
		if !f.is(string(runevent.RunStarted)) && !f.is(ReplayEndName) {
			out = append(out, f)
		}
	}
	return out
}

// Ports TestResumeSession_ExactResumeMatchesOriginalStream,
// TestAGUIResumeFromTheCursorsRoundEncodesAsFromTheStart,
// TestAGUIStableIdentityReplayIncludingParallelTools and
// TestAGUIStreamEncoder_RoundDiscardPrimed: resuming at every id the stream
// showed gives, frame for frame, what the original stream sent from that
// id on (reasoning, fragmented and parallel arguments, results, the round
// switch, the takeover's round_discard and the new gen's round). A resume
// past the round switch reads from its own round, not the run's start. The
// only cursors that do not resume are those inside the half round the
// takeover voided, which the server reports lost (TestResumeAtVoidedCursorIsLost).
func TestResumeAtEveryIDMatchesTheOriginal(t *testing.T) {
	l := propertyScript(t)
	fresh := shown(must(serve(t, Fresh(), &follower{l: l})))
	voided := map[int64]bool{21: true, 22: true}
	for i, f := range fresh {
		if f.id < 0 {
			continue
		}
		p := Resume(l.head(), f.id)
		if voided[f.id] {
			if !p.Lost {
				t.Errorf("Resume(%d) in the voided round = %+v, want lost", f.id, p)
			}
			continue
		}
		fl := &follower{l: l}
		fs, aborted := serve(t, p, fl)
		got := shown(fs)
		if aborted || len(got) != len(fresh[i:]) {
			t.Fatalf("Resume(%d): aborted %v\n got  %s\n want %s", f.id, aborted, types(got), types(fresh[i:]))
		}
		for j, w := range fresh[i:] {
			if got[j].id != w.id || !sameEvent(got[j].ev, w.ev) {
				t.Fatalf("Resume(%d) frame %d = #%d %v, want #%d %v", f.id, j, got[j].id, got[j].ev, w.id, w.ev)
			}
		}
		// The takeover's round_discard (23) is resent from the voided
		// round's state, which is read from the start.
		if f.id >= 24 && fl.from[0].Offset < 23 {
			t.Errorf("Resume(%d) read from seq %d, before its round", f.id, fl.from[0].Offset)
		}
	}
}

func must(fs []frame, _ bool) []frame { return fs }

// sameEvent compares two events but for the timestamp each encode stamps.
func sameEvent(a, b map[string]any) bool {
	strip := func(m map[string]any) string {
		c := maps.Clone(m)
		delete(c, "timestamp")
		j, _ := json.Marshal(c)
		return string(j)
	}
	return strip(a) == strip(b)
}

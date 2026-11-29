package stream

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/runevent"
)

// script is a stream of n text deltas after a GenStart and a Round, so old
// id k (k>=2) is delta k-1.
func script(t *testing.T, n int) *log {
	l := newLog(t).genStart(1, 0).openRound(1, "n0").ev(runevent.NewTextMessageStart("m"))
	for range n {
		l.ev(runevent.NewTextMessageContent("m", "x"))
	}
	return l
}

// replayEnd returns the id of the frame before replay_end (-1 right after
// RUN_STARTED) and the number of markers.
func replayEnd(t *testing.T, fs []frame) (before int64, n int) {
	t.Helper()
	before = -2
	for i, f := range fs {
		if !f.is(ReplayEndName) {
			continue
		}
		if f.id != noID {
			t.Fatalf("replay_end carries id %d", f.id)
		}
		if _, ok := f.ev["value"]; ok {
			t.Fatalf("replay_end carries value %v", f.ev["value"])
		}
		n++
		before = fs[i-1].id
	}
	return before, n
}

// Ports TestResumeSession_ReplayEndFollowsBacklog, _RunStartedCarriesResumeOffset
// and the row 15 table: the marker follows the last backlog chunk. The
// chunk the client asked for is always backlog: the old reconnect waited
// for it before it took the head (awaitCursor), so a cursor at or past the
// durable tail puts the marker right after that chunk.
func TestReplayEndFollowsBacklog(t *testing.T) {
	cases := []struct {
		name         string
		total        int   // chunks durable at open
		offset, want int64 // resume offset; id before the marker
		live         int64
	}{
		{"backlog then live", 7, 4, 6, 7},
		{"cursor at the tail", 4, 4, 4, 5},
		{"resume past the head", 4, 6, 6, 7},
		{"whole stream is backlog", 7, 0, 6, 7},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l := script(t, c.total-3)
			h := l.head()
			l.ev(runevent.NewTextMessageContent("m", "live"))
			for len(l.cs) < int(c.offset)+2 {
				l.ev(runevent.NewTextMessageContent("m", "later"))
			}
			l.seal(completed)
			p := Resume(h, c.offset)
			fs, aborted := serve(t, p, &follower{l: l})
			if aborted {
				t.Fatal("aborted")
			}
			if got := fs[0].ev["resumeOffset"]; got != float64(c.offset) {
				t.Fatalf("resumeOffset %v, want %d", got, c.offset)
			}
			if got := fs[0].ev["liveOffset"]; got != float64(c.live) {
				t.Fatalf("liveOffset %v, want %d", got, c.live)
			}
			before, n := replayEnd(t, fs)
			if n != 1 || before != c.want {
				t.Fatalf("replay_end %d times after id %d, want once after %d: %s", n, before, c.want, types(fs))
			}
			if c.offset > 0 && c.offset < int64(c.total) && fs[1].id != c.offset {
				t.Fatalf("first chunk id %d, want %d (no gap)", fs[1].id, c.offset)
			}
		})
	}
}

// Ports TestResumeSession_ReplayEndAfterSilentChunk: the last backlog
// chunk is a Round mark that encodes to nothing; the marker still follows it.
func TestReplayEndAfterSilentChunk(t *testing.T) {
	l := script(t, 4).openRound(2, "n1")
	h := l.head()
	l.ev(runevent.NewTextMessageStart("m2")).seal(completed)
	fs, _ := serve(t, Resume(h, 4), &follower{l: l})
	if before, n := replayEnd(t, fs); n != 1 || before != 6 {
		t.Fatalf("replay_end %d times after id %d, want once after 6: %s", n, before, types(fs))
	}
}

func TestFreshStreamHasNoReplayEnd(t *testing.T) {
	fs, _ := serve(t, Fresh(), &follower{l: script(t, 3).seal(completed)})
	if _, n := replayEnd(t, fs); n != 0 {
		t.Fatalf("replay_end on a fresh stream: %s", types(fs))
	}
}

// Backlog before the cursor re-encodes silently from the round start, so
// the open text message closes at the end as the original stream would.
func TestResumePrimesOpenStreams(t *testing.T) {
	l := script(t, 3)
	h := l.head()
	l.seal(domain.Outcome{Status: domain.Cancelled})
	fs, _ := serve(t, Resume(h, 4), &follower{l: l})
	want := "RUN_STARTED TEXT_MESSAGE_CONTENT#4 TEXT_MESSAGE_CONTENT#5 replay_end TEXT_MESSAGE_END RUN_ERROR"
	if got := types(fs); got != want {
		t.Fatalf("frames %s, want %s", got, want)
	}
	if last := fs[len(fs)-1].ev; last["code"] != "cancelled" || last["message"] != "run was cancelled" {
		t.Fatalf("terminal %v", last)
	}
}

// Ports TestHTTPE2E_ChatThenResume_IDContinuity: a resume at the last id a
// stream showed continues it, its first event resending that chunk.
func TestResumeContinuesIDs(t *testing.T) {
	l := script(t, 5).seal(completed)
	all, _ := serve(t, Fresh(), &follower{l: l})
	cut := all[3].id
	rest, _ := serve(t, Resume(l.head(), cut), &follower{l: l})
	var got []int64
	for _, f := range rest[1:] {
		if f.id >= 0 {
			got = append(got, f.id)
		}
	}
	if len(got) == 0 || got[0] != cut {
		t.Fatalf("resume at %d continues at %v", cut, got)
	}
	for i := 1; i < len(got); i++ {
		if got[i] != got[i-1]+1 {
			t.Fatalf("gap in %v", got)
		}
	}
}

func TestResumeRoundStart(t *testing.T) {
	l := script(t, 2).openRound(2, "n9").ev(runevent.NewTextMessageStart("m2"))
	p := ResumeRound(l.head())
	l.seal(completed)
	fs, _ := serve(t, p, &follower{l: l})
	if fs[0].ev["resumeOffset"] != float64(5) || fs[0].ev["roundAfter"] != "n9" {
		t.Fatalf("RUN_STARTED %v, want resumeOffset 5 roundAfter n9", fs[0].ev)
	}
	if got := types(fs); got != "RUN_STARTED TEXT_MESSAGE_START#6 replay_end TEXT_MESSAGE_END RUN_FINISHED" {
		t.Fatalf("frames %s", got)
	}
}

// Ports TestResumeRun_LostStreamSendsNoTerminalEvent: a read failure drops
// the connection after what was written, with no terminal event.
func TestReadFailureAbortsWithoutTerminal(t *testing.T) {
	l := script(t, 4).seal(completed)
	fs, aborted := serve(t, Fresh(), &follower{l: l, failAt: 5})
	if !aborted {
		t.Fatal("not aborted")
	}
	if last := fs[len(fs)-1]; last.is("RUN_FINISHED") || last.is("RUN_ERROR") {
		t.Fatalf("terminal event written: %s", types(fs))
	}
}

func TestServerShutdownAborts(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(http.ErrServerClosed)
	r := httptest.NewRequest(http.MethodGet, "/x", nil).WithContext(ctx)
	defer func() {
		if v := recover(); v != http.ErrAbortHandler {
			t.Fatalf("recovered %v, want ErrAbortHandler", v)
		}
	}()
	Serve(httptest.NewRecorder(), r, started, Fresh(), (&follower{l: script(t, 2)}).follow)
}

func TestResumeReadsIndependentOfRunLength(t *testing.T) {
	reads := make([]int, 0, 2)
	for _, rounds := range []int{10, 100} {
		l := newLog(t).genStart(1, 0)
		for round := 1; round <= rounds; round++ {
			l.openRound(round, "node").ev(runevent.NewTextMessageStart("m"), runevent.NewTextMessageContent("m", "reply"), runevent.NewTextMessageEnd("m"))
		}
		p := Resume(l.head(), int64(len(l.cs)-2))
		l.seal(completed)
		f := &follower{l: l}
		fs, aborted := serve(t, p, f)
		if aborted || fs[len(fs)-1].typ() != "RUN_FINISHED" {
			t.Fatalf("rounds %d: %s, aborted %v", rounds, types(fs), aborted)
		}
		reads = append(reads, f.read)
	}
	if reads[0] != reads[1] || reads[0] > 5 {
		t.Fatalf("resume read %v chunks for 10/100 rounds", reads)
	}
}

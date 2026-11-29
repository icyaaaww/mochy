package stream

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/runevent"
)

// feed is a stream the test releases chunk by chunk: Follow yields the
// released chunks after its cursor and waits for more; ended receives once
// per Follow that returned, heads once per head read.
type feed struct {
	all   []domain.Chunk
	mu    sync.Mutex
	n     int // chunks written: the head shows them
	woken int // chunks a follow reads: behind n while its wake lags
	more  chan struct{}
	ended chan struct{}
	heads chan struct{}
}

func newFeed(l *log) *feed {
	return &feed{all: l.cs, more: make(chan struct{}), ended: make(chan struct{}, 16), heads: make(chan struct{}, 16)}
}

// release makes the chunks through seq followable.
func (f *feed) release(seq int64) {
	f.publish(seq)
	f.wake()
}

// publish writes the chunks through seq: the head shows them, a follow
// reads them once woken.
func (f *feed) publish(seq int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n = int(seq)
}

// wake lets every follow read the chunks written.
func (f *feed) wake() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.woken = f.n
	close(f.more)
	f.more = make(chan struct{})
}

func (f *feed) head(context.Context, kernel.ExecID) (domain.StreamHead, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	select {
	case f.heads <- struct{}{}:
	default:
	}
	return domain.Fold(f.all[:f.n], nil), nil
}

func (f *feed) follow(ctx context.Context, cur kernel.Cursor) iter.Seq2[execapp.FollowItem, error] {
	return func(yield func(execapp.FollowItem, error) bool) {
		defer func() { f.ended <- struct{}{} }()
		next := cur.Offset + 1
		for {
			f.mu.Lock()
			cs, more := f.all[:f.woken], f.more
			f.mu.Unlock()
			for ; next <= int64(len(cs)); next++ {
				c := cs[next-1]
				if !yield(execapp.FollowItem{Reset: c.Kind == domain.ChunkGenStart, Round: c.Round, Chunk: &c}, nil) || c.Kind == domain.ChunkSeal {
					return
				}
			}
			select {
			case <-ctx.Done():
				yield(execapp.FollowItem{}, ctx.Err())
				return
			case <-more:
			}
		}
	}
}

// seqOf is the seq of the n-th chunk of l whose event has type typ (or is
// CUSTOM name typ).
func seqOf(t *testing.T, l *log, typ string, n int) int64 {
	t.Helper()
	for _, c := range l.cs {
		var ev runevent.Event
		if c.Kind != domain.ChunkData || json.Unmarshal(c.Payload, &ev) != nil {
			if string(c.Kind) == typ {
				if n--; n == 0 {
					return c.Seq
				}
			}
			continue
		}
		if string(ev.Type) == typ || ev.Type == runevent.Custom && ev.Name == typ {
			if n--; n == 0 {
				return c.Seq
			}
		}
	}
	t.Fatalf("no %s #%d", typ, n)
	return 0
}

// delegations is the run's delegation sets, as the test sends them.
type delegations struct {
	sets  chan []execapp.Delegation
	calls int
	mu    sync.Mutex
}

func (d *delegations) read(ctx context.Context) iter.Seq2[[]execapp.Delegation, error] {
	d.mu.Lock()
	d.calls++
	d.mu.Unlock()
	return func(yield func([]execapp.Delegation, error) bool) {
		for {
			select {
			case <-ctx.Done():
				return
			case ds := <-d.sets:
				if !yield(ds, nil) {
					return
				}
			}
		}
	}
}

// rawFrame is one SSE frame as written.
type rawFrame struct {
	id   string
	data string
}

func (r rawFrame) frame(t *testing.T) frame {
	t.Helper()
	f := frame{id: -1}
	if r.id != "" {
		f.id = 0
	}
	if err := json.Unmarshal([]byte(r.data), &f.ev); err != nil {
		t.Fatalf("frame %q: %v", r.data, err)
	}
	return f
}

// liveServe serves p of parent with sub on a real connection; frames
// receives each frame as written and closes at the end.
func liveServe(t *testing.T, p Plan, parent *feed, sub *Subagents) <-chan rawFrame {
	t.Helper()
	s := started
	s.Subagents = sub
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil && v != http.ErrAbortHandler {
				panic(v)
			}
		}()
		Serve(w, r, s, p, parent.follow)
	}))
	t.Cleanup(srv.Close)
	resp, err := testClient.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	ch := make(chan rawFrame, 64)
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(resp.Body)
		var cur rawFrame
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "id: "):
				cur.id = strings.TrimPrefix(line, "id: ")
			case strings.HasPrefix(line, "data: "):
				cur.data = strings.TrimPrefix(line, "data: ")
			case line == "" && cur.data != "":
				ch <- cur
				cur = rawFrame{}
			}
		}
	}()
	return ch
}

// until reads ch through the first frame ok accepts.
func until(t *testing.T, ch <-chan rawFrame, what string, ok func(f frame) bool) []rawFrame {
	t.Helper()
	var out []rawFrame
	for {
		select {
		case r, open := <-ch:
			if !open {
				t.Fatalf("stream ended before %s", what)
			}
			out = append(out, r)
			if ok(r.frame(t)) {
				return out
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("no %s", what)
		}
	}
}

func isProgress(round int) func(frame) bool {
	return func(f frame) bool {
		v, _ := f.ev["value"].(map[string]any)
		return f.is(toolProgressName) && v["round"] == float64(round)
	}
}

func waitEnded(t *testing.T, f *feed, what string) {
	t.Helper()
	select {
	case <-f.ended:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s still followed", what)
	}
}

// parentLog delegates by call call_agent and, after its park, reads the
// result and answers.
func parentLog(t *testing.T, tool string) *log {
	return newLog(t).genStart(1, 1).openRound(1, "u1").
		ev(runevent.NewToolCallStart("call_agent", tool, "m1"), runevent.NewToolCallArgs("call_agent", `{"prompt":"p"}`),
			runevent.NewToolCallEnd("call_agent")).
		genStart(2, 2).ev(runevent.NewToolCallResult("n2", "call_agent", "child report")).
		openRound(2, "n2").ev(runevent.NewTextMessageStart("m3"), runevent.NewTextMessageContent("m3", "done"), runevent.NewTextMessageEnd("m3")).
		seal(completed)
}

// childLog ends a round with a call, then a text round, then another.
func childLog(t *testing.T) *log {
	return newLog(t).genStart(1, 1).openRound(1, "u").
		ev(runevent.NewToolCallStart("sub_1", "Bash", "c1"), runevent.NewToolCallEnd("sub_1"), runevent.NewToolCallResult("r1", "sub_1", "ok")).
		openRound(2, "r1").ev(runevent.NewTextMessageStart("c2"), runevent.NewTextMessageContent("c2", "a�b"), runevent.NewTextMessageEnd("c2")).
		openRound(3, "c2").ev(runevent.NewTextMessageStart("c3"), runevent.NewTextMessageEnd("c3"))
}

func subagents(child *feed, d *delegations) *Subagents {
	return &Subagents{Children: Children{Head: child.head,
		Follow: func(ctx context.Context, _ kernel.ExecID, cur kernel.Cursor) iter.Seq2[execapp.FollowItem, error] {
			return child.follow(ctx, cur)
		}}, Delegations: d.read, Log: slog.Default()}
}

// Ports TestAGUIStreamEncoder_ToolProgressCarriesSubagentRound and
// TestRelayOnlyIntoAWaitingParent: a foreground sub-agent's ended rounds
// reach the parent stream as the old tool_progress (byte for byte, the
// transfer counts 0) after the call's start, one per round as it ends,
// with no id; once the call's result is shown the child is no longer
// followed and nothing more is written.
func TestSubagentRoundProgress(t *testing.T) {
	pl, cl := parentLog(t, "Agent"), childLog(t)
	parent, child := newFeed(pl), newFeed(cl)
	d := &delegations{sets: make(chan []execapp.Delegation, 4)}
	parent.release(seqOf(t, pl, string(runevent.ToolCallEnd), 1))
	child.release(seqOf(t, cl, string(runevent.ToolCallEnd), 1))
	d.sets <- []execapp.Delegation{{Exec: "child", Call: "call_agent"}}
	ch := liveServe(t, Fresh(), parent, subagents(child, d))

	fs := until(t, ch, "round 1", isProgress(1))
	last := fs[len(fs)-1]
	if want := `"type":"CUSTOM","name":"tool_progress","value":{"tool_call_id":"call_agent","done":0,"total":0,"bytes":0,"total_bytes":0,"round":1}}`; !strings.HasSuffix(last.data, want) || last.id != "" {
		t.Fatalf("frame id %q data %s\nwant no id and %s", last.id, last.data, want)
	}
	if !strings.Contains(fs[1].data, `"type":"TOOL_CALL_START","toolCallId":"call_agent"`) {
		t.Fatalf("progress not after the call's start: %v", fs)
	}

	child.release(seqOf(t, cl, string(runevent.TextMessageEnd), 1))
	until(t, ch, "round 2", isProgress(2))

	parent.release(seqOf(t, pl, string(runevent.ToolCallResult), 1))
	until(t, ch, "the result", func(f frame) bool { return f.typ() == "TOOL_CALL_RESULT" })
	waitEnded(t, child, "the child after the result")
	child.release(int64(len(cl.cs)))
	parent.release(int64(len(pl.cs)))
	rest := until(t, ch, "the end", func(f frame) bool { return f.typ() == "RUN_FINISHED" })
	for _, r := range rest {
		if r.frame(t).is(toolProgressName) {
			t.Fatalf("progress after the result: %v", rest)
		}
	}
}

// A reconnect at the parent's cursor while the child runs shows every
// round the child ended from its stream, in order and without ids, after
// the resent chunk: the parent's ids are its own.
func TestSubagentProgressOnReconnect(t *testing.T) {
	pl, cl := parentLog(t, "Agent"), childLog(t)
	parent, child := newFeed(pl), newFeed(cl)
	end := seqOf(t, pl, string(runevent.ToolCallEnd), 1)
	parent.release(end)
	child.release(seqOf(t, cl, string(domain.ChunkRound), 3)) // rounds 1 and 2 ended, 3 opened
	d := &delegations{sets: make(chan []execapp.Delegation, 1)}
	d.sets <- []execapp.Delegation{{Exec: "child", Call: "call_agent"}}
	h, _ := parent.head(t.Context(), "")
	ch := liveServe(t, Resume(h, end-1), parent, subagents(child, d))
	// The progress goes beside the resent chunks, in no fixed order with
	// them; the client applies it alike.
	fs := until(t, ch, "replay_end", func(f frame) bool { return f.is(ReplayEndName) })
	var rounds []float64
	var got []string
	for len(rounds) < 2 {
		for _, r := range fs {
			f := r.frame(t)
			if v, _ := f.ev["value"].(map[string]any); f.is(toolProgressName) {
				if r.id != "" {
					t.Fatalf("progress with id %s", r.id)
				}
				rounds = append(rounds, v["round"].(float64))
				continue
			}
			n := f.typ()
			if n == "CUSTOM" {
				n = f.name()
			}
			if r.id != "" {
				n += "#" + r.id
			}
			got = append(got, n)
		}
		if len(rounds) < 2 {
			fs = until(t, ch, "the rounds", func(f frame) bool { return f.is(toolProgressName) })
		}
	}
	if s := strings.Join(got, " "); s != "RUN_STARTED TOOL_CALL_END#"+itoa(end-1)+" replay_end" {
		t.Fatalf("frames %s", s)
	}
	if fmt.Sprint(rounds) != "[1 2]" {
		t.Fatalf("rounds %v, want [1 2]", rounds)
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

// Only an Agent call is followed: another tool's call never reads the
// delegations. A child that leaves the foreground (moved to the
// background) is no longer followed: the task view shows it.
func TestSubagentProgressFollowsForegroundAgentCallsOnly(t *testing.T) {
	t.Run("not an Agent call", func(t *testing.T) {
		pl := parentLog(t, "Bash")
		parent := newFeed(pl)
		parent.release(int64(len(pl.cs)))
		d := &delegations{sets: make(chan []execapp.Delegation)}
		until(t, liveServe(t, Fresh(), parent, subagents(newFeed(newLog(t)), d)), "the end",
			func(f frame) bool { return f.typ() == "RUN_FINISHED" })
		if d.calls != 0 {
			t.Fatalf("delegations read %d times", d.calls)
		}
	})
	t.Run("moved to the background", func(t *testing.T) {
		pl, cl := parentLog(t, "Agent"), childLog(t)
		parent, child := newFeed(pl), newFeed(cl)
		parent.release(seqOf(t, pl, string(runevent.ToolCallEnd), 1))
		child.release(seqOf(t, cl, string(runevent.ToolCallEnd), 1))
		d := &delegations{sets: make(chan []execapp.Delegation, 2)}
		d.sets <- []execapp.Delegation{{Exec: "child", Call: "call_agent"}}
		ch := liveServe(t, Fresh(), parent, subagents(child, d))
		until(t, ch, "round 1", isProgress(1))
		d.sets <- nil
		waitEnded(t, child, "a child in the background")
		child.release(int64(len(cl.cs)))
		parent.release(int64(len(pl.cs)))
		for _, r := range until(t, ch, "the end", func(f frame) bool { return f.typ() == "RUN_FINISHED" }) {
			if r.frame(t).is(toolProgressName) {
				t.Fatal("progress of a child in the background")
			}
		}
	})
}

// A round the child ended while in the foreground reaches the card even
// when the follow has not read it yet as the child leaves the foreground
// or the call's result comes: the follow reads on to the child's tail as
// it was then, and no further.
func TestSubagentLastRoundWhenTheFollowLags(t *testing.T) {
	for _, stop := range []string{"the child leaves the foreground", "the result"} {
		t.Run(stop, func(t *testing.T) {
			pl, cl := parentLog(t, "Agent"), childLog(t)
			parent, child := newFeed(pl), newFeed(cl)
			parent.release(seqOf(t, pl, string(runevent.ToolCallEnd), 1))
			child.release(seqOf(t, cl, string(runevent.ToolCallEnd), 1))
			d := &delegations{sets: make(chan []execapp.Delegation, 1)}
			d.sets <- []execapp.Delegation{{Exec: "child", Call: "call_agent"}}
			ch := liveServe(t, Fresh(), parent, subagents(child, d))
			fs := until(t, ch, "round 1", isProgress(1))
			for len(child.heads) > 0 {
				<-child.heads
			}

			// Round 2 ends in the child; the follow is not woken for it yet.
			child.publish(seqOf(t, cl, string(runevent.TextMessageEnd), 1))
			if stop == "the result" {
				parent.release(seqOf(t, pl, string(runevent.ToolCallResult), 1))
			} else {
				d.sets <- nil
			}
			select {
			case <-child.heads:
			case <-child.ended:
				t.Fatal("the follow stopped before the round the child ended")
			case <-time.After(10 * time.Second):
				t.Fatal("the child's tail was never read")
			}
			child.wake()
			waitEnded(t, child, "the child at its tail")
			child.release(int64(len(cl.cs)))
			parent.release(int64(len(pl.cs)))
			fs = append(fs, until(t, ch, "the end", func(f frame) bool { return f.typ() == "RUN_FINISHED" })...)
			var got []float64
			for _, r := range fs {
				f := r.frame(t)
				if v, _ := f.ev["value"].(map[string]any); f.is(toolProgressName) {
					got = append(got, v["round"].(float64))
				}
				if f.typ() == "TOOL_CALL_RESULT" && fmt.Sprint(got) != "[1 2]" {
					t.Fatalf("rounds %v before the result, want [1 2]", got)
				}
			}
			if fmt.Sprint(got) != "[1 2]" {
				t.Fatalf("rounds %v, want [1 2]", got)
			}
		})
	}
}

// The round rule (old RoundEnd per committed round): the closes a commit
// writes end their round, a round mark proves the rounds before it, and
// nothing else counts; the count never goes down. Ports TestRelayAcceptsNUL:
// a round whose text held NUL (stored as U+FFFD) counts like any other.
func TestRoundsRule(t *testing.T) {
	for _, c := range []struct {
		name string
		l    *log
		want int
	}{
		{"nothing ended", newLog(t).genStart(1, 1).openRound(1, "u").ev(runevent.NewTextMessageStart("m"), runevent.NewTextMessageContent("m", "a")), 0},
		{"text round committed", newLog(t).genStart(1, 1).openRound(1, "u").ev(runevent.NewTextMessageStart("m"), runevent.NewTextMessageEnd("m")), 1},
		{"NUL in the round", newLog(t).genStart(1, 1).openRound(1, "u").ev(runevent.NewTextMessageStart("m"), runevent.NewTextMessageContent("m", "a�b"), runevent.NewTextMessageEnd("m")), 1},
		{"reasoning closed before the text", newLog(t).genStart(1, 1).openRound(1, "u").
			ev(runevent.NewReasoningStart("m"), runevent.NewReasoningMessageEnd("m:r"), runevent.NewReasoningEnd("m"), runevent.NewTextMessageStart("m")), 0},
		{"a call committed", newLog(t).genStart(1, 1).openRound(1, "u").ev(runevent.NewToolCallStart("c", "Bash", "m"), runevent.NewToolCallEnd("c")), 1},
		{"the next round's mark", newLog(t).genStart(1, 1).openRound(1, "u").openRound(2, "m"), 1},
		{"a takeover's GenStart", newLog(t).genStart(1, 1).openRound(1, "u").genStart(2, 3), 2},
		{"a withdrawn try", newLog(t).genStart(1, 1).openRound(1, "u").ev(runevent.NewTextMessageStart("m")).custom(runevent.RoundResetName, map[string]int{"round": 1}), 0},
		{"an undecodable chunk", newLog(t).genStart(1, 1).openRound(1, "u").add(domain.Chunk{Kind: domain.ChunkData, Payload: []byte("{")}), 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			var r rounds
			for _, ch := range c.l.cs {
				r.apply(ch)
			}
			if r.n != c.want {
				t.Fatalf("rounds %d, want %d", r.n, c.want)
			}
			for _, ch := range c.l.cs[:1] { // a replay from the start
				r.apply(ch)
			}
			if r.n != c.want {
				t.Fatalf("a replay moved rounds to %d", r.n)
			}
		})
	}
}

// Children.Rounds counts up to the stream's tail from its latest round
// mark, and returns there while the round is still open.
func TestChildrenRounds(t *testing.T) {
	cl := childLog(t)
	child := newFeed(cl)
	var from []kernel.Cursor
	c := Children{Head: child.head, Follow: func(ctx context.Context, _ kernel.ExecID, cur kernel.Cursor) iter.Seq2[execapp.FollowItem, error] {
		from = append(from, cur)
		return child.follow(ctx, cur)
	}}
	if n, err := c.Rounds(t.Context(), "child"); err != nil || n != 0 || len(from) != 0 {
		t.Fatalf("empty stream: %d %v, read from %v", n, err, from)
	}
	mark := seqOf(t, cl, string(domain.ChunkRound), 3)
	for _, s := range []struct {
		upTo int64
		want int
	}{{seqOf(t, cl, string(runevent.TextMessageContent), 1), 1}, {mark + 1, 2}, {int64(len(cl.cs)), 3}} {
		child.release(s.upTo)
		if n, err := c.Rounds(t.Context(), "child"); err != nil || n != s.want {
			t.Fatalf("through %d: rounds %d %v, want %d", s.upTo, n, err, s.want)
		}
	}
	if last := from[len(from)-1]; last.Offset != mark-1 {
		t.Fatalf("read from %v, want the chunk before the latest round mark %d", last, mark)
	}
}

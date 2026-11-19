package app

import (
	"context"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// takenOver builds: gen 1 GenStart(r1) a(r1) b(r2) | gen 2 GenStart(r2) c Seal.
func takenOver(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	a := h.startRoot(t, "root")
	h.Emit(a, 1, payloads("a"))
	h.Emit(a, 2, payloads("b"))
	h.batch.flush()
	h.db.expire(kernel.WriterKey("b1"))
	b, err := h.OpenAttempt(ctx, "root", h.claim(t, kernel.WriterKey("b1")), 2, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	h.Emit(b, 2, payloads("c"))
	if err := h.End(ctx, b, domain.Outcome{Status: domain.Completed}, domain.ResultRef{}); err != nil {
		t.Fatal(err)
	}
	return h
}

type step struct {
	reset bool
	seq   int64 // 0 for a reset without a chunk
}

func follow(t *testing.T, h *harness, p kernel.Principal, cur kernel.Cursor) ([]step, error) {
	t.Helper()
	c, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var out []step
	for it, err := range h.Follow(c, p, "root", cur) {
		if err != nil {
			return out, err
		}
		st := step{reset: it.Reset}
		if it.Chunk != nil {
			st.seq = it.Chunk.Seq
		}
		out = append(out, st)
	}
	return out, nil
}

func TestFollowReplays(t *testing.T) {
	h := takenOver(t)
	tests := []struct {
		name string
		cur  kernel.Cursor
		want []step
	}{
		{"from zero", kernel.Cursor{}, []step{{true, 1}, {false, 2}, {false, 3}, {true, 4}, {false, 5}, {false, 6}}},
		// The reader saw seqs 4 and 5 of gen 1 live before it died; the
		// durable seq 4 is gen 2's GenStart, so it resets, then replays.
		{"zombie gen past the takeover", kernel.Cursor{Gen: 1, Offset: 5}, []step{{true, 4}, {false, 5}, {false, 6}}},
		{"same gen resumes", kernel.Cursor{Gen: 2, Offset: 4}, []step{{false, 5}, {false, 6}}},
		{"invalid cursor restarts from zero", kernel.Cursor{Gen: 2, Offset: 2},
			[]step{{true, 0}, {true, 1}, {false, 2}, {false, 3}, {true, 4}, {false, 5}, {false, 6}}},
		{"after the seal", kernel.Cursor{Gen: 2, Offset: 6}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := follow(t, h, owner, tc.cur)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("steps = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("steps = %v, want %v", got, tc.want)
				}
			}
		})
	}
	_, err := follow(t, h, kernel.Principal{Owner: "o2"}, kernel.Cursor{})
	wantErr(t, err, ErrNotFound)
}

func TestFollowReadsLiveChunksBeforeFlush(t *testing.T) {
	h := newHarness(t)
	a := h.startRoot(t, "root")
	h.batch.flush()
	got := make(chan step, 16)
	go func() {
		defer close(got)
		for it, err := range h.Follow(ctx, owner, "root", kernel.Cursor{}) {
			if err != nil {
				return
			}
			got <- step{it.Reset, it.Chunk.Seq}
		}
	}()
	if s := <-got; s != (step{true, 1}) {
		t.Fatalf("first = %v", s)
	}
	h.Emit(a, 1, payloads("live"))
	select {
	case s := <-got:
		if s.seq != 2 || len(h.chunks("root")) != 1 {
			t.Fatalf("live step %v, durable %d", s, len(h.chunks("root")))
		}
	case <-time.After(time.Second):
		t.Fatal("live chunk not delivered before flush")
	}
	if err := h.End(ctx, a, domain.Outcome{Status: domain.Completed}, domain.ResultRef{}); err != nil {
		t.Fatal(err)
	}
	var last step
	for s := range got {
		last = s
	}
	if last.seq != 3 {
		t.Fatalf("follow ended at %v, want the seal at 3", last)
	}
}

// Head names the chunks a follow reaches now: an unflushed Round mark and
// data count, so a reader's plan does not depend on the batch period; a
// stranger sees nothing.
func TestHeadIncludesUnflushedChunks(t *testing.T) {
	h := newHarness(t)
	a := h.startRoot(t, "root")
	h.batch.flush()
	if _, err := h.OpenRound(a.Lease(), 2, "n1"); err != nil {
		t.Fatal(err)
	}
	if err := h.Emit(a, 2, payloads("x", "y")); err != nil {
		t.Fatal(err)
	}
	head, err := h.Head(ctx, owner, "root")
	if err != nil {
		t.Fatal(err)
	}
	if head.Tail != 4 || head.LastRound.Seq != 2 || head.LastRound.After != "n1" || len(h.chunks("root")) != 1 {
		t.Fatalf("head %+v with %d durable chunks, want tail 4 and the round at 2", head, len(h.chunks("root")))
	}
	h.batch.flush()
	if again, err := h.Head(ctx, owner, "root"); err != nil || again.Tail != 4 || again.LastRound != head.LastRound {
		t.Fatalf("flushed head %+v, %v, want the same", again, err)
	}
	_, err = h.Head(ctx, kernel.Principal{Owner: "o2"}, "root")
	wantErr(t, err, ErrNotFound)
}

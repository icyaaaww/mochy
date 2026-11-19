package app_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/machine/domain"
)

// hookedReader runs after once, right after the first ReadBody that returns
// chunks, before the caller can read anything else.
type hookedReader struct {
	lockedReader
	once  sync.Once
	after func()
}

func (r *hookedReader) ReadBody(ctx context.Context, id domain.CallID, after kernel.Seq, limit int) ([]domain.BodyChunk, error) {
	chunks, err := r.lockedReader.ReadBody(ctx, id, after, limit)
	if len(chunks) > 0 {
		r.once.Do(r.after)
	}
	return chunks, err
}

// The call ends, with one more stored chunk, between the reader's first
// non-empty ReadBody and its GetCall; the stream must still yield that chunk.
func TestFollowKeepsChunkStoredBeforeEndSeen(t *testing.T) {
	w := newWorld(t)
	a := w.process("pa")
	id := w.local(a)
	c := &conn{}
	sent := make(chan sentCall, 1)
	c.onCall = func(sc sentCall) {
		sent <- sc
		_ = a.ReceiveFrame(context.Background(), c, frame(id, sc.Epoch, sc.ID, 1, "a", nil))
	}
	w.hold(a, id, w.connect(a, id, c))

	r := &hookedReader{lockedReader: lockedReader{w.store}}
	r.after = func() {
		sc := <-sent
		ctx := context.Background()
		if err := a.ReceiveFrame(ctx, c, frame(id, sc.Epoch, sc.ID, 2, "b", nil)); err != nil {
			t.Error(err)
		}
		if err := a.ReceiveFrame(ctx, c, frame(id, sc.Epoch, sc.ID, 3, "", completed())); err != nil {
			t.Error(err)
		}
	}
	b := w.service("pb", func(cfg *app.Config) { cfg.Reader = r })

	data, end, err := collect(b.Invoke(context.Background(), app.InvokeRequest{
		Owner: "alice", Machine: id, CallID: "c1", Op: domain.Op{Kind: "exec.run"},
		Deadline: t0.Add(time.Minute),
	}))
	if err != nil || data != "ab" || end == nil || *end != domain.Completed() {
		t.Fatalf("got %q %v %v, want \"ab\" Completed", data, end, err)
	}
}

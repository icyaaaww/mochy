package data_test

import (
	"testing"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// newStream creates a bare stream fenced by its exec key and takes gen 1.
func newStream(t *testing.T, e *env) (kernel.ExecID, kernel.LeaseRef) {
	t.Helper()
	id := newID("s")
	var l kernel.LeaseRef
	must(t, "create stream", do(t, e, func(u app.Unit) error {
		if err := u.Stream().Create(bg, id, kernel.ExecFenceKey(id)); err != nil {
			return err
		}
		var err error
		l, err = e.hold(t, kernel.ExecFenceKey(id), u)
		return err
	}))
	return id, l
}

func appendChunks(t *testing.T, e *env, id kernel.ExecID, expected int64, l kernel.LeaseRef, cs ...domain.Chunk) error {
	t.Helper()
	return do(t, e, func(u app.Unit) error { return u.Stream().Append(bg, id, expected, l, cs) })
}

func data(seq, gen int64, round int, p string) domain.Chunk {
	return domain.Chunk{Seq: seq, Gen: gen, Round: round, Kind: domain.ChunkData, Payload: []byte(p)}
}

func genStart(seq, gen int64, round int) domain.Chunk {
	return domain.Chunk{Seq: seq, Gen: gen, Round: round, Kind: domain.ChunkGenStart}
}

// takeover releases l and acquires the next gen of its key.
func takeover(t *testing.T, e *env, l kernel.LeaseRef) kernel.LeaseRef {
	t.Helper()
	var next kernel.LeaseRef
	must(t, "takeover", do(t, e, func(u app.Unit) error {
		if err := e.db.Leases().Release(u.Tx(), l); err != nil {
			return err
		}
		var err error
		next, err = e.hold(t, l.Key, u)
		return err
	}))
	return next
}

func testStreamFence(t *testing.T, e *env) {
	id, l := newStream(t, e)
	must(t, "first append", appendChunks(t, e, id, 0, l, genStart(1, l.Gen, 1)))
	cases := []struct {
		name     string
		expected int64
		lease    kernel.LeaseRef
		chunk    domain.Chunk
		want     []error
	}{
		{"wrong key", 1, kernel.LeaseRef{Key: "exec:other", Gen: l.Gen}, data(2, l.Gen, 1, "x"),
			[]error{domain.ErrFenceMismatch, store.ErrFenceMismatch}},
		{"stale seq", 0, l, data(1, l.Gen, 1, "x"), []error{store.ErrSeqConflict}},
		{"chunk seq off the tail", 1, l, data(3, l.Gen, 1, "x"), []error{store.ErrSeqConflict}},
	}
	for _, c := range cases {
		err := appendChunks(t, e, id, c.expected, c.lease, c.chunk)
		for _, w := range c.want {
			wantErr(t, c.name, err, w)
		}
	}
	next := takeover(t, e, l)
	wantErr(t, "zombie gen", appendChunks(t, e, id, 1, l, data(2, l.Gen, 1, "x")), store.ErrLeaseLost)
	must(t, "new gen", appendChunks(t, e, id, 1, next, genStart(2, next.Gen, 2)))
	err := do(t, e, func(u app.Unit) error {
		return u.Stream().Append(bg, "missing", 0, l, []domain.Chunk{genStart(1, 1, 1)})
	})
	wantErr(t, "missing stream", err, app.ErrNotFound)
}

func testStreamHead(t *testing.T, e *env) {
	id, l := newStream(t, e)
	mark := domain.Chunk{Seq: 4, Gen: l.Gen, Round: 2, Kind: domain.ChunkRound, After: "n1"}
	must(t, "gen 1", appendChunks(t, e, id, 0, l, genStart(1, l.Gen, 1), data(2, l.Gen, 1, "a"), data(3, l.Gen, 1, "b"), mark))
	next := takeover(t, e, l)
	must(t, "gen 2 restarts round 1", appendChunks(t, e, id, 4, next, genStart(5, next.Gen, 1), data(6, next.Gen, 1, "c")))
	var h domain.StreamHead
	var cs []domain.Chunk
	must(t, "head", do(t, e, func(u app.Unit) error {
		var err error
		if h, err = u.Stream().PlanHead(bg, id); err != nil {
			return err
		}
		cs, err = u.Stream().ReadRange(bg, id, 2, 3)
		return err
	}))
	if h.Tail != 6 || h.Next != 7 || h.Gen != next.Gen || len(h.GenStarts) != 2 || h.LastRound != (domain.RoundMark{}) || h.Sealed {
		t.Fatalf("head: %+v", h)
	}
	// The writer's head names the same continuation but keeps only the
	// latest GenStart, so its read does not follow the run's earlier gens.
	var wh domain.StreamHead
	must(t, "writer head", do(t, e, func(u app.Unit) error {
		var err error
		wh, err = u.Stream().Head(bg, id)
		return err
	}))
	if wh.Tail != h.Tail || wh.Next != h.Next || wh.Gen != h.Gen || wh.Round != h.Round ||
		wh.LastRound != h.LastRound || wh.Sealed != h.Sealed || len(wh.GenStarts) != 1 ||
		wh.GenStarts[0] != h.GenStarts[len(h.GenStarts)-1] {
		t.Fatalf("writer head %+v, plan head %+v", wh, h)
	}
	// A control chunk at the head folds once: the gen 1 head was the
	// Round chunk, read as both a control chunk and the last one.
	other, ol := newStream(t, e)
	must(t, "control at head", appendChunks(t, e, other, 0, ol, genStart(1, ol.Gen, 1), data(2, ol.Gen, 1, "a"),
		domain.Chunk{Seq: 3, Gen: ol.Gen, Round: 2, Kind: domain.ChunkRound, After: "n1"}))
	wantMark := domain.RoundMark{Seq: 3, Gen: ol.Gen, Round: 2, After: "n1"}
	var oh domain.StreamHead
	must(t, "head at control", do(t, e, func(u app.Unit) error {
		var err error
		oh, err = u.Stream().Head(bg, other)
		return err
	}))
	if oh.Tail != 3 || oh.Next != 4 || len(oh.GenStarts) != 1 || oh.LastRound != wantMark {
		t.Fatalf("head at a control chunk: %+v", oh)
	}
	// On PG the chunk read may see a control chunk committed after the head
	// read; a head row one behind stands for that race and folds the same.
	must(t, "stale head", do(t, e, func(u app.Unit) error {
		if _, err := query.Of(u.Tx()).Exec(`UPDATE execution_stream_heads SET head = 2 WHERE key = ?`, string(other)); err != nil {
			return err
		}
		var err error
		oh, err = u.Stream().Head(bg, other)
		return err
	}))
	if oh.Tail != 3 || len(oh.GenStarts) != 1 || oh.LastRound != wantMark {
		t.Fatalf("head behind a newer control chunk: %+v", oh)
	}
	if len(cs) != 3 || string(cs[0].Payload) != "a" || cs[2].Kind != domain.ChunkRound || cs[2].After != "n1" || cs[2].Round != 2 {
		t.Fatalf("range 2..4: %+v", cs)
	}
	if !domain.Voided(cs[0], h) || domain.Voided(domain.Chunk{Seq: 6, Gen: next.Gen, Round: 1, Kind: domain.ChunkData}, h) {
		t.Fatal("gen 2 at round 1 must void gen 1's round-1 data and nothing of its own")
	}
	seal := domain.Chunk{Seq: 7, Gen: next.Gen, Round: 1, Kind: domain.ChunkSeal,
		Outcome: domain.Outcome{Status: domain.Failed, FailureKind: "internal", Reason: "boom"}}
	must(t, "seal", appendChunks(t, e, id, 6, next, seal))
	must(t, "sealed head", do(t, e, func(u app.Unit) error {
		var err error
		h, err = u.Stream().Head(bg, id)
		return err
	}))
	if !h.Sealed || h.SealSeq != 7 {
		t.Fatalf("sealed head: %+v", h)
	}
	err := do(t, e, func(u app.Unit) error { _, err := u.Stream().Head(bg, "missing"); return err })
	wantErr(t, "missing head", err, app.ErrNotFound)
}

// A GenStart keeps the node that holds the output it replaced, and a plain
// one keeps none.
func testStreamKept(t *testing.T, e *env) {
	id, l := newStream(t, e)
	must(t, "gen 1", appendChunks(t, e, id, 0, l, genStart(1, l.Gen, 1), data(2, l.Gen, 1, "a")))
	next := takeover(t, e, l)
	kept := genStart(3, next.Gen, 1)
	kept.Kept = "old"
	must(t, "gen 2 keeps old", appendChunks(t, e, id, 2, next, kept, data(4, next.Gen, 1, "b")))
	var cs []domain.Chunk
	must(t, "read", do(t, e, func(u app.Unit) error {
		var err error
		cs, err = u.Stream().ReadRange(bg, id, 1, 10)
		return err
	}))
	if len(cs) != 4 || cs[0].Kept != "" || cs[2].Kept != "old" || len(cs[2].Payload) != 0 || string(cs[3].Payload) != "b" {
		t.Fatalf("chunks: %+v", cs)
	}
}

// A Round chunk is a control chunk: the head folds it from the kind index,
// it reads back with After, and a later gen voids only its round.
func testStreamRound(t *testing.T, e *env) {
	id, l := newStream(t, e)
	round := func(seq, gen int64, r int, after kernel.NodeID) domain.Chunk {
		return domain.Chunk{Seq: seq, Gen: gen, Round: r, Kind: domain.ChunkRound, After: after}
	}
	must(t, "gen 1", appendChunks(t, e, id, 0, l, genStart(1, l.Gen, 1), data(2, l.Gen, 1, "a"),
		round(3, l.Gen, 2, "n1"), data(4, l.Gen, 2, "b"), round(5, l.Gen, 3, "n2"), data(6, l.Gen, 3, "c"), data(7, l.Gen, 3, "d")))
	var h domain.StreamHead
	var cs []domain.Chunk
	read := func() {
		must(t, "head", do(t, e, func(u app.Unit) error {
			var err error
			if h, err = u.Stream().Head(bg, id); err != nil {
				return err
			}
			cs, err = u.Stream().ReadRange(bg, id, 1, 20)
			return err
		}))
	}
	read()
	if h.LastRound != (domain.RoundMark{Seq: 5, Gen: l.Gen, Round: 3, After: "n2"}) || h.Round != 3 || h.Tail != 7 {
		t.Fatalf("head: %+v", h)
	}
	if cs[2].Kind != domain.ChunkRound || cs[2].After != "n1" || cs[2].Round != 2 || len(cs[2].Payload) != 0 {
		t.Fatalf("round chunk read back as %+v", cs[2])
	}
	next := takeover(t, e, l)
	must(t, "gen 2 restarts round 3", appendChunks(t, e, id, 7, next, genStart(8, next.Gen, 3)))
	read()
	for _, c := range cs[:7] {
		if got, want := domain.Voided(c, h), c.Round >= 3; got != want {
			t.Errorf("Voided(seq %d round %d) = %v, want %v", c.Seq, c.Round, got, want)
		}
	}
}

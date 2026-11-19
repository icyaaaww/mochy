package app

import (
	"context"
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/domain"
)

const table = "t_log"

func evs(n int) []store.Event {
	out := make([]store.Event, n)
	for i := range out {
		out[i] = store.Event{Type: "e", Ver: 1}
	}
	return out
}

// TestAppend: a good append moves the head and publishes no Hint; every
// failure is the item's soft result and leaves the Tx usable.
func TestAppend(t *testing.T) {
	tests := []struct {
		name     string
		setup    func(f *fixture) *kernel.LeaseRef // the ref to declare, if any
		inTx     func(f *fixture, tx store.Tx) error
		expected kernel.Seq
		n        int
		wantErr  error
	}{
		{name: "unfenced", setup: func(f *fixture) *kernel.LeaseRef { f.logs.heads["s"] = stream("s", 1, ""); return nil }, expected: 1, n: 2},
		{name: "fenced", setup: func(f *fixture) *kernel.LeaseRef { return fencedT(f) }, expected: 1, n: 1},
		{name: "fenced by Check", setup: func(f *fixture) *kernel.LeaseRef { fencedT(f); return nil },
			inTx: func(f *fixture, tx store.Tx) error { return f.db.Leases().Check(tx, *fencedRef(f)) }, expected: 1, n: 1},
		{name: "empty", setup: func(f *fixture) *kernel.LeaseRef { return nil }, wantErr: store.ErrEmptyAppend},
		{name: "missing", setup: func(f *fixture) *kernel.LeaseRef { return nil }, n: 1, wantErr: store.ErrNotFound},
		{name: "seq ahead", setup: func(f *fixture) *kernel.LeaseRef { f.logs.heads["s"] = stream("s", 1, ""); return nil }, expected: 2, n: 1, wantErr: store.ErrSeqConflict},
		{name: "seq behind", setup: func(f *fixture) *kernel.LeaseRef { f.logs.heads["s"] = stream("s", 1, ""); return nil }, n: 1, wantErr: store.ErrSeqConflict},
		{name: "lost CAS", setup: func(f *fixture) *kernel.LeaseRef {
			f.logs.heads["s"] = stream("s", 1, "")
			f.logs.lose["s"] = true
			return nil
		}, expected: 1, n: 1, wantErr: store.ErrSeqConflict},
		{name: "fence not in the set", setup: func(f *fixture) *kernel.LeaseRef { fencedT(f); return nil }, expected: 1, n: 1, wantErr: store.ErrFenceMismatch},
		{name: "declared fence on an unfenced stream", setup: func(f *fixture) *kernel.LeaseRef {
			ref := fencedT(f)
			f.logs.heads["s"] = stream("s", 1, "")
			return ref
		}, expected: 1, n: 1},
		{name: "fence released in the Tx", setup: func(f *fixture) *kernel.LeaseRef { return fencedT(f) },
			inTx: func(f *fixture, tx store.Tx) error { return f.db.Leases().Release(tx, *fencedRef(f)) }, expected: 1, n: 1, wantErr: store.ErrLeaseLost},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, store.EngineSQLite)
			var opts []store.TxOption
			if ref := tt.setup(f); ref != nil {
				opts = append(opts, store.Fenced(*ref))
			}
			var head kernel.Seq
			err := f.db.InTx(context.Background(), func(_ context.Context, tx store.Tx) error {
				if tt.inTx != nil {
					if err := tt.inTx(f, tx); err != nil {
						return err
					}
				}
				r := f.db.Logs().Append(tx, table, []store.AppendItem{{Key: "s", ExpectedSeq: tt.expected, Events: evs(tt.n)}})[0]
				head = r.Head
				if !errors.Is(r.Err, tt.wantErr) {
					t.Errorf("Append = %v, want %v", r.Err, tt.wantErr)
				}
				return put(tx, "k", "v")
			}, opts...)
			if err != nil {
				t.Fatalf("InTx = %v", err)
			}
			if tt.wantErr != nil {
				return
			}
			if head != tt.expected+kernel.Seq(tt.n) || len(f.logs.rows) != tt.n || f.logs.rows[0].Seq != tt.expected+1 {
				t.Errorf("head %d, rows %+v", head, f.logs.rows)
			}
			if len(f.bus.published) != 0 {
				t.Errorf("published %v, want none (D-r1-2)", f.bus.published)
			}
		})
	}
}

func stream(key string, head kernel.Seq, fenceKey string) domain.StreamState {
	return domain.StreamState{Key: key, Head: head, FenceKey: fenceKey}
}

// fencedT creates stream s fenced by lease w, held by this process, and
// returns the ref.
func fencedT(f *fixture) *kernel.LeaseRef {
	ref, err := f.leases.Acquire(nil, "w", f.db.Process().Holder(), false)
	if err != nil {
		panic(err)
	}
	f.logs.heads["s"] = stream("s", 1, "w")
	return &ref
}

func TestCreate(t *testing.T) {
	f := newFixture(t, store.EngineSQLite)
	err := f.db.InTx(context.Background(), func(_ context.Context, tx store.Tx) error {
		head, err := f.db.Logs().Create(tx, table, "s", "w", evs(2))
		if err != nil || head != 2 {
			t.Errorf("Create = %d, %v", head, err)
		}
		if _, err := f.db.Logs().Create(tx, table, "s", "", nil); !errors.Is(err, store.ErrStreamExists) {
			t.Errorf("second Create = %v, want ErrStreamExists", err)
		}
		return put(tx, "k", "v")
	})
	if err != nil || f.logs.heads["s"].FenceKey != "w" || len(f.logs.rows) != 2 {
		t.Fatalf("InTx = %v, heads %+v, rows %d", err, f.logs.heads, len(f.logs.rows))
	}
	if len(f.bus.published) != 0 {
		t.Errorf("published %v, want none (D-r1-2)", f.bus.published)
	}
}

// TestAppendItems: each stream is judged on its own; rejected streams
// write nothing, the Tx stays usable, and no stream is hinted.
func TestAppendItems(t *testing.T) {
	f := newFixture(t, store.EngineSQLite)
	ref := fencedT(f) // s, fenced by w
	f.logs.heads["u"] = stream("u", 0, "")
	f.logs.heads["lost"] = stream("lost", 0, "")
	f.logs.lose["lost"] = true
	f.logs.heads["o"] = stream("o", 0, "w-other")
	items := []store.AppendItem{
		{Key: "s", ExpectedSeq: 1, Events: evs(2)},
		{Key: "u", ExpectedSeq: 5, Events: evs(1)},
		{Key: "u", ExpectedSeq: 0, Events: evs(1)},
		{Key: "u", ExpectedSeq: 0, Events: evs(1)},
		{Key: "o", ExpectedSeq: 0, Events: evs(1)},
		{Key: "missing", Events: evs(1)},
		{Key: "u", Events: nil},
		{Key: "lost", Events: evs(1)},
	}
	want := []struct {
		head kernel.Seq
		err  error
	}{{3, nil}, {0, store.ErrSeqConflict}, {1, nil}, {0, store.ErrSeqConflict}, {0, store.ErrFenceMismatch},
		{0, store.ErrNotFound}, {0, store.ErrEmptyAppend}, {0, store.ErrSeqConflict}}
	err := f.db.InTx(context.Background(), func(_ context.Context, tx store.Tx) error {
		res := f.db.Logs().Append(tx, table, items)
		for i, w := range want {
			if res[i].Head != w.head || !errors.Is(res[i].Err, w.err) {
				t.Errorf("item %d = %+v, want %d, %v", i, res[i], w.head, w.err)
			}
		}
		return put(tx, "k", "v")
	}, store.Fenced(*ref))
	if err != nil {
		t.Fatalf("InTx = %v", err)
	}
	if len(f.logs.rows) != 3 || f.logs.heads["s"].Head != 3 || f.logs.heads["u"].Head != 1 {
		t.Errorf("rows %d, heads %+v", len(f.logs.rows), f.logs.heads)
	}
	if len(f.leases.shared) != 1 || len(f.leases.shared[0]) != 1 {
		t.Errorf("Share calls %v, want one for w at open", f.leases.shared)
	}
	if hs := f.bus.published; len(hs) != 0 {
		t.Errorf("published %v, want none (D-r1-2)", hs)
	}
}

func TestHead(t *testing.T) {
	f := newFixture(t, store.EngineSQLite)
	f.logs.heads["s"] = stream("s", 4, "w")
	err := f.db.Read(context.Background(), func(_ context.Context, q store.Snapshot) error {
		if h, fk, err := f.db.Logs().Head(q, table, "s"); h != 4 || fk != "w" || err != nil {
			t.Errorf("Head = %d, %q, %v", h, fk, err)
		}
		if _, _, err := f.db.Logs().Head(q, table, "x"); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("Head missing = %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

package app

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

var _ store.DB = struct {
	*DB
	isolate
}{}

type isolate struct{}

func (isolate) Isolate(context.Context, store.IsolationID) (store.DB, func(), error) {
	return nil, nil, nil
}

var errBoom = errors.New("boom")

// TestOnCommit: callbacks and Hints run only after a confirmed commit, in
// registration order; every failed end drops them and writes nothing.
func TestOnCommit(t *testing.T) {
	tests := []struct {
		name      string
		commitErr error
		fn        func(ctx context.Context, cancel context.CancelFunc, tx store.Tx) error
		wantErr   error
		wantRan   []int
	}{
		{name: "commit", fn: func(context.Context, context.CancelFunc, store.Tx) error { return nil }, wantRan: []int{1, 2, 3}},
		{name: "fn error", fn: func(context.Context, context.CancelFunc, store.Tx) error { return errBoom }, wantErr: errBoom},
		{name: "sql error swallowed", fn: func(_ context.Context, _ context.CancelFunc, tx store.Tx) error {
			_, _ = query.Of(tx).Exec("FAIL")
			return nil
		}, wantErr: store.ErrTxAborted},
		{name: "ctx cancelled", fn: func(_ context.Context, cancel context.CancelFunc, _ store.Tx) error {
			cancel()
			return nil
		}, wantErr: context.Canceled},
		{name: "commit unknown", commitErr: store.ErrCommitUnknown, fn: func(context.Context, context.CancelFunc, store.Tx) error { return nil }, wantErr: store.ErrCommitUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, store.EngineSQLite)
			f.engine.commitErr = tt.commitErr
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var ran []int
			err := f.db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
				for i := 1; i <= 3; i++ {
					tx.OnCommit(func() { ran = append(ran, i) })
				}
				if err := f.db.Hints().Publish(tx, "t", []byte("p")); err != nil {
					return err
				}
				if err := put(tx, "k", "v"); err != nil {
					return err
				}
				return tt.fn(ctx, cancel, tx)
			})
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("InTx = %v, want %v", err, tt.wantErr)
			}
			if !slices.Equal(ran, tt.wantRan) {
				t.Errorf("callbacks ran %v, want %v", ran, tt.wantRan)
			}
			_, wrote := f.engine.get("k")
			business := len(f.bus.published) - f.bus.sentResyncs()
			if wrote != (tt.wantErr == nil) || (business == 1) != (tt.wantErr == nil) {
				t.Errorf("committed write %v, published %v", wrote, f.bus.published)
			}
			// An unknown outcome may have landed unseen: every process
			// re-reads instead of the dropped Hint.
			if got, want := f.bus.sentResyncs(), btoi(errors.Is(tt.wantErr, store.ErrCommitUnknown)); got != want {
				t.Errorf("Resyncs published %d, want %d", got, want)
			}
		})
	}
}

func TestPanicRollsBackAndRepanics(t *testing.T) {
	f := newFixture(t, store.EngineSQLite)
	ran := false
	func() {
		defer func() {
			if p := recover(); p != errBoom {
				t.Errorf("recovered %v, want the fn panic", p)
			}
		}()
		_ = f.db.InTx(context.Background(), func(_ context.Context, tx store.Tx) error {
			tx.OnCommit(func() { ran = true })
			_ = put(tx, "k", "v")
			panic(errBoom)
		})
	}()
	if _, ok := f.engine.get("k"); ok || ran || f.engine.rollbacks != 1 {
		t.Errorf("after panic: write %v, ran %v, rollbacks %d", ok, ran, f.engine.rollbacks)
	}
}

func TestCallbackPanicDoesNotStopOthers(t *testing.T) {
	f := newFixture(t, store.EngineSQLite)
	var ran []int
	err := f.db.InTx(context.Background(), func(_ context.Context, tx store.Tx) error {
		tx.OnCommit(func() { ran = append(ran, 1) })
		tx.OnCommit(func() { panic(errBoom) })
		tx.OnCommit(func() { ran = append(ran, 3) })
		return nil
	})
	if err != nil || !slices.Equal(ran, []int{1, 3}) {
		t.Fatalf("InTx = %v, ran %v; want nil, [1 3]", err, ran)
	}
}

// TestNested: a ctx inside InTx or Read makes both refuse at once.
func TestNested(t *testing.T) {
	f := newFixture(t, store.EngineSQLite)
	inner := func(ctx context.Context) (txErr, readErr error) {
		txErr = f.db.InTx(ctx, func(context.Context, store.Tx) error { return nil })
		readErr = f.db.Read(ctx, func(context.Context, store.Snapshot) error { return nil })
		return
	}
	outers := map[string]func(fn func(ctx context.Context) error) error{
		"InTx": func(fn func(context.Context) error) error {
			return f.db.InTx(context.Background(), func(ctx context.Context, _ store.Tx) error { return fn(ctx) })
		},
		"Read": func(fn func(context.Context) error) error {
			return f.db.Read(context.Background(), func(ctx context.Context, _ store.Snapshot) error { return fn(ctx) })
		},
	}
	for name, outer := range outers {
		t.Run(name, func(t *testing.T) {
			err := outer(func(ctx context.Context) error {
				txErr, readErr := inner(ctx)
				if !errors.Is(txErr, store.ErrNestedTx) || !errors.Is(readErr, store.ErrNestedTx) {
					t.Errorf("nested InTx = %v, Read = %v; want ErrNestedTx", txErr, readErr)
				}
				return nil
			})
			if err != nil {
				t.Fatalf("outer %s = %v", name, err)
			}
		})
	}
}

// TestAbortedTx: after a hard error every statement returns ErrTxAborted;
// ErrNotFound from QueryRow is soft.
func TestAbortedTx(t *testing.T) {
	steps := map[string]func(tx store.Tx) error{
		"Exec":  func(tx store.Tx) error { _, err := query.Of(tx).Exec("FAIL"); return err },
		"Query": func(tx store.Tx) error { _, err := query.Of(tx).Query("FAIL"); return err },
		"Rows.Err": func(tx store.Tx) error {
			rs, err := query.Of(tx).Query("ROWSFAIL")
			if err != nil {
				return err
			}
			defer rs.Close()
			return rs.Err()
		},
	}
	for name, step := range steps {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, store.EngineSQLite)
			before := f.engine.commits
			err := f.db.InTx(context.Background(), func(_ context.Context, tx store.Tx) error {
				if err := step(tx); !errors.Is(err, errSQL) {
					t.Errorf("first error = %v, want the SQL error", err)
				}
				if err := put(tx, "k", "v"); !errors.Is(err, store.ErrTxAborted) || !errors.Is(err, errSQL) {
					t.Errorf("after error: %v, want ErrTxAborted wrapping the cause", err)
				}
				var v string
				if err := query.Of(tx).QueryRow("GET", "k").Scan(&v); !errors.Is(err, store.ErrTxAborted) {
					t.Errorf("QueryRow after error: %v", err)
				}
				return nil
			})
			if !errors.Is(err, store.ErrTxAborted) || f.engine.commits != before {
				t.Fatalf("InTx = %v, commits %d; want ErrTxAborted, none", err, f.engine.commits-before)
			}
		})
	}
}

func TestNotFoundRowIsSoft(t *testing.T) {
	f := newFixture(t, store.EngineSQLite)
	err := f.db.InTx(context.Background(), func(_ context.Context, tx store.Tx) error {
		var v string
		if err := query.Of(tx).QueryRow("GET", "missing").Scan(&v); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("missing row: %v", err)
		}
		return put(tx, "k", "v")
	})
	if v, _ := f.engine.get("k"); err != nil || v != "v" {
		t.Fatalf("InTx = %v, k = %q", err, v)
	}
}

// TestTxDeadline: every Tx gets the earlier of the ctx deadline and
// MaxTxDuration; past it statements return ErrTxAborted.
func TestTxDeadline(t *testing.T) {
	f := newFixture(t, store.EngineSQLite)
	_ = f.db.InTx(context.Background(), func(ctx context.Context, _ store.Tx) error {
		d, ok := ctx.Deadline()
		if !ok || d.After(time.Now().Add(testConfig.MaxTxDuration)) {
			t.Errorf("deadline %v (set %v), want within MaxTxDuration", d, ok)
		}
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	err := f.db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		<-ctx.Done()
		if err := put(tx, "k", "v"); !errors.Is(err, store.ErrTxAborted) {
			t.Errorf("statement past deadline: %v", err)
		}
		return nil
	})
	if !errors.Is(err, store.ErrTxAborted) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("InTx past deadline = %v", err)
	}
	if f.engine.lastBegin == nil || f.engine.lastBegin.Err() == nil {
		t.Error("engine Tx ctx did not end with InTx")
	}
}

func TestReadAlwaysRollsBack(t *testing.T) {
	f := newFixture(t, store.EngineSQLite)
	before := f.engine.commits
	err := f.db.Read(context.Background(), func(context.Context, store.Snapshot) error { return errBoom })
	if !errors.Is(err, errBoom) || f.engine.rollbacks != 1 || f.engine.commits != before {
		t.Fatalf("Read = %v, rollbacks %d, commits %d", err, f.engine.rollbacks, f.engine.commits)
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

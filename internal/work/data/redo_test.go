package data_test

import (
	"context"
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/work/app"
	workdata "github.com/mochyai/mochy/internal/work/data"
	"github.com/mochyai/mochy/internal/work/domain"
)

var errNotApplied = errors.New("test: rolled back")

// redoDB runs every Fenced InTx's fn a second time, the way InTx redoes
// after ErrCommitUnknown: after a first run that committed (written) or
// one that rolled back (not written).
type redoDB struct {
	store.DB
	written bool
}

func (d redoDB) InTx(ctx context.Context, fn func(context.Context, store.Tx) error, opts ...store.TxOption) error {
	if len(store.FencesOf(opts)) == 0 {
		return d.DB.InTx(ctx, fn, opts...)
	}
	err := d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := fn(ctx, tx); err != nil || d.written {
			return err
		}
		return errNotApplied
	}, opts...)
	if err != nil && !errors.Is(err, errNotApplied) {
		return err
	}
	return d.DB.InTx(ctx, fn, opts...)
}

// testEndRedo: an attempt end whose commit outcome was unknown is redone;
// written, the redo finds it ended and succeeds without doing it again;
// not written, the redo ends it. Either way the attempt ends once.
func testEndRedo(t *testing.T, f *fx) {
	for _, written := range []bool{true, false} {
		st := workdata.New(redoDB{DB: f.db, written: written}, f.opts)
		id := f.enqueue(t, "job", "p")
		a := f.acquire(t, id, "")
		state, err := st.End(t.Context(), a.No, a.Lease, succeeded(), f.clock.Now(), specs["job"])
		if err != nil || state != domain.Succeeded {
			t.Fatalf("End redone (written %v) = %v, %v; want Succeeded", written, state, err)
		}
		if _, recs, err := f.st.Get(t.Context(), app.RefID(id)); err != nil || len(recs) != 1 {
			t.Fatalf("attempt log (written %v) = %+v, %v; want one record", written, recs, err)
		}
	}
}

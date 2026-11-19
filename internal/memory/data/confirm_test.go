package data_test

import (
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/memory/app"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// When the check that the consolidation still holds its lease cannot be
// made (the store fails the confirming transaction), the attempt fails with
// the confirm reason, pushes nothing to the memory root, and is retried: the
// next attempt consolidates as usual.
func TestConsolidationConfirmFailure(t *testing.T) {
	fault := &storetest.CommitFault{}
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		f.userRun("a", "r1", "x")
		f.run(app.KindGenerate)

		var before map[string]string
		var beforeWrites int
		f.models.consolidate = func(ctx context.Context, w *domain.Workspace, _ string) error {
			before, beforeWrites = f.cloud.rootState()
			fault.Arm(errors.New("store down"), false, nil) // the next commit: the confirming transaction
			return w.Write(ctx, domain.SummaryFile, []byte(summaryBy("first")))
		}
		out, ok := f.run(app.KindConsolidate)
		if !ok || out.Kind != workdomain.OutcomeFailed || out.Class != app.ReasonConfirm {
			t.Fatalf("outcome %+v (ran %v); want failed with %s", out, ok, app.ReasonConfirm)
		}
		if fault.Failed() == 0 {
			t.Fatal("the confirming transaction never reached its commit")
		}
		after, afterWrites := f.cloud.rootState()
		if !maps.Equal(after, before) || afterWrites != beforeWrites {
			t.Fatalf("a failed confirmation changed the memory root: %v (%d writes) -> %v (%d writes)", before, beforeWrites, after, afterWrites)
		}
		if _, has := f.cloud.get(domain.SummaryFile); has {
			t.Fatal("a summary was published without the lease being confirmed")
		}

		f.models.consolidate = func(ctx context.Context, w *domain.Workspace, _ string) error {
			return w.Write(ctx, domain.SummaryFile, []byte(summaryBy("second")))
		}
		f.advance(2 * time.Hour)
		if out, ok := f.run(app.KindConsolidate); !ok || out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("the retry: %+v, ran %v", out, ok)
		}
		if got, _ := f.cloud.get(domain.SummaryFile); got != summaryBy("second") {
			t.Fatalf("the retry published %q", got)
		}
	}, matrix.Fault(fault))
}

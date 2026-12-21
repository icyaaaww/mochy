package worker_test

import (
	"context"
	"testing"

	"github.com/mochyai/mochy/internal/obs"
	"github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/run/worker"
)

type corrRecorder struct {
	got obs.Correlation
}

func (r *corrRecorder) RunAttempt(ctx context.Context, _ app.Attempt) (app.AttemptResult, error) {
	r.got = obs.CorrelationOf(ctx)
	return app.AttemptResult{Kind: app.ResultDone}, nil
}

func (r *corrRecorder) FailAbandonedRunIn(context.Context, app.EndScope, app.GiveUp) error {
	return nil
}

func TestAttemptHandlerPropagatesRunCorrelation(t *testing.T) {
	payload, err := app.EncodeAttempt(app.AttemptPayload{Run: "run-42", Exec: "exec-1", Branch: "br-1"})
	if err != nil {
		t.Fatalf("EncodeAttempt: %v", err)
	}
	rec := &corrRecorder{}
	ctx := obs.WithWorkItem(t.Context(), "item-9")
	if _, err := worker.AttemptHandler(rec)(ctx, worker.Claim{Payload: payload, Lease: lease}); err != nil {
		t.Fatalf("AttemptHandler: %v", err)
	}
	if rec.got.RunID != "run-42" {
		t.Fatalf("RunID = %q, want %q", rec.got.RunID, "run-42")
	}
	if rec.got.WorkItem != "item-9" {
		t.Fatalf("WorkItem = %q, want %q", rec.got.WorkItem, "item-9")
	}
}

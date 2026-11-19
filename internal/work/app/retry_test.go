package app

import (
	"context"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/work/domain"
)

// Port of TestBackgroundRecoveryOnlyExpiresAbandonedOwner (execution row
// 64): the attempt whose process died is taken over; the one whose process
// lives is never offered and keeps running.
func TestRecoveryOnlyExpiresAbandonedOwner(t *testing.T) {
	h := newBlocking(domain.Outcome{Kind: domain.OutcomeYielded})
	e := newEnv(t, h, 2)
	p := e.process("healthy")
	healthy := e.enqueue(t, "")
	expired := e.enqueue(t, "")
	_, done := e.start(t, p, healthy)
	<-h.started
	e.claimAs(t, "gone", expired)
	e.items.kill("gone")
	r, _ := e.items.Candidates(context.Background(), []domain.KindName{"k"}, e.clock.Now(), 10)
	if len(r.Takeovers) != 1 || r.Takeovers[0].ID != expired || len(r.Due) != 0 {
		t.Fatalf("candidates %+v; want only the abandoned %s", r, expired)
	}
	thief, _ := newFakeLive("thief").Hold(context.Background(), "")
	if _, err := e.items.Acquire(thief, healthy, e.clock.Now(), testKindSpec()); err == nil {
		t.Fatal("took over an owner that lives")
	}
	if in := e.claimAs(t, "rescuer", expired); in.No != 2 {
		t.Fatalf("takeover = %+v", in)
	}
	if s := e.items.item(healthy); s.State != domain.Running || s.No != 1 || s.Failures != 0 {
		t.Fatalf("healthy %+v", s)
	}
	p.live.(*fakeLive).stop()
	<-h.cause
	<-done
}

// A spec change after enqueue (a new registry) does not reach the queued
// item: its End uses the MaxAttempts it was enqueued with.
func TestSpecSnapshotOutlivesRegistry(t *testing.T) {
	h := handlerFunc(func(context.Context, AttemptInput) domain.Outcome {
		return domain.Outcome{Kind: domain.OutcomeFailed, Retryable: true}
	})
	e := newEnv(t, h, 1)
	id := e.enqueue(t, "")
	changed := NewRegistry()
	spec := testKindSpec()
	spec.MaxAttempts = 1
	if err := changed.Register(KindReg{Name: "k", Spec: spec, Handler: h, MaxConcurrent: 1}); err != nil {
		t.Fatal(err)
	}
	e.kinds, e.items.spec = changed, changed.Spec
	for range 2 {
		_, done := e.start(t, e.process("h1"), id)
		<-done
		if s := e.items.item(id); s.State != domain.Scheduled {
			t.Fatalf("after %d failures: state %v; the snapshot allows 3 retries", s.Failures, s.State)
		}
		e.clock.AdvanceTo(e.clock.Now().Add(time.Hour))
	}
}

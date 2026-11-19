package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/work/domain"
)

func TestWakeRescheduleVoid(t *testing.T) {
	e := newEnv(t, noop, 1)
	ctx := context.Background()
	id := e.enqueue(t, "dk")
	q := e.queue()

	if err := q.RescheduleTx(ctx, nil, RefKey("k", "dk"), testStart.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if s := e.items.item(id); !s.Due.Equal(testStart.Add(time.Hour)) {
		t.Fatalf("reschedule: due %v", s.Due)
	}
	e.clock.AdvanceTo(testStart.Add(time.Minute))
	if err := q.WakeTx(ctx, nil, RefID(id), time.Time{}); err != nil {
		t.Fatal(err)
	}
	if s := e.items.item(id); !s.Due.Equal(testStart.Add(time.Minute)) {
		t.Fatalf("zero at is now: due %v", s.Due)
	}
	if err := q.VoidTx(ctx, nil, RefID(id)); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		err  error
		want error
	}{
		{"wake terminal", q.WakeTx(ctx, nil, RefID(id), time.Time{}), domain.ErrTerminal},
		{"reschedule terminal", q.RescheduleTx(ctx, nil, RefID(id), testStart), domain.ErrTerminal},
		{"void terminal", q.VoidTx(ctx, nil, RefID(id)), domain.ErrTerminal},
		{"void no live key", q.VoidTx(ctx, nil, RefKey("k", "dk")), ErrNotFound},
		{"wake bad ref", q.WakeTx(ctx, nil, ItemRef{}, time.Time{}), ErrInvalidRef},
		{"reschedule bad ref", q.RescheduleTx(ctx, nil, ItemRef{Kind: "k"}, time.Time{}), ErrInvalidRef},
		{"void bad ref", q.VoidTx(ctx, nil, ItemRef{ID: "i", Key: "dk"}), ErrInvalidRef},
	}
	for _, c := range cases {
		if !errors.Is(c.err, c.want) {
			t.Fatalf("%s: %v, want %v", c.name, c.err, c.want)
		}
	}
}

// TestZeroTimeOnRunningIsNow: a zero time is now on a Running item too.
// Passed through, it would clear RerunAt, so the attempt's end would not
// see the wake: a park would stay Parked and a success would end the item.
func TestZeroTimeOnRunningIsNow(t *testing.T) {
	for _, c := range []struct {
		name string
		cmd  func(q *Queue, ref ItemRef) error
		out  domain.OutcomeKind
	}{
		{"wake then park", func(q *Queue, ref ItemRef) error {
			return q.WakeTx(context.Background(), nil, ref, time.Time{})
		}, domain.OutcomeParked},
		{"reschedule then succeed", func(q *Queue, ref ItemRef) error {
			return q.RescheduleTx(context.Background(), nil, ref, time.Time{})
		}, domain.OutcomeSucceeded},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, noop, 1)
			ctx := context.Background()
			id := e.enqueue(t, "")
			in, err := e.items.Acquire(ctx, id, e.clock.Now(), testKindSpec())
			if err != nil {
				t.Fatal(err)
			}
			e.clock.AdvanceTo(testStart.Add(time.Minute))
			if err := c.cmd(e.queue(), RefID(id)); err != nil {
				t.Fatal(err)
			}
			st, err := e.items.End(ctx, in.No, in.Lease, domain.Outcome{Kind: c.out}, e.clock.Now(), testKindSpec())
			if err != nil || st != domain.Scheduled {
				t.Fatalf("End = %v, %v; want Scheduled", st, err)
			}
			if s := e.items.item(id); !s.Due.Equal(testStart.Add(time.Minute)) {
				t.Fatalf("due %v, want the command's now %v", s.Due, testStart.Add(time.Minute))
			}
		})
	}
}

// TestEndTx: the in-Tx end ends the attempt under its lease at now; a
// lease no item runs under is a no-op.
func TestEndTx(t *testing.T) {
	e := newEnv(t, noop, 1)
	ctx := context.Background()
	id := e.enqueue(t, "")
	in, err := e.items.Acquire(ctx, id, e.clock.Now(), testKindSpec())
	if err != nil {
		t.Fatal(err)
	}
	q := e.queue()
	if err := q.EndTx(ctx, nil, in.Lease, domain.Outcome{Kind: domain.OutcomeSucceeded}); err != nil {
		t.Fatal(err)
	}
	if s := e.items.item(id); s.State != domain.Succeeded {
		t.Fatalf("state %v, want Succeeded", s.State)
	}
	if err := q.EndTx(ctx, nil, in.Lease, domain.Outcome{Kind: domain.OutcomeSucceeded}); err != nil {
		t.Fatalf("second EndTx: %v, want a no-op", err)
	}
}

func TestPurgeHandler(t *testing.T) {
	e := newEnv(t, noop, 1)
	id := e.enqueue(t, "")
	if err := e.queue().VoidTx(context.Background(), nil, RefID(id)); err != nil {
		t.Fatal(err)
	}
	e.clock.AdvanceTo(testStart.Add(48 * time.Hour))
	u := Purge{Items: e.items, Kinds: e.kinds, Clock: e.clock, Interval: time.Hour, Limit: 10}
	out := u.Handle(context.Background(), AttemptInput{})
	if out.Kind != domain.OutcomeSucceeded || out.Next == nil || !out.Next.Equal(testStart.Add(49*time.Hour)) {
		t.Fatalf("outcome %+v", out)
	}
	if _, _, err := e.items.Get(context.Background(), RefID(id)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("not purged: %v", err)
	}
	e.items.purgeErr = errors.New("db down")
	if out := u.Handle(context.Background(), AttemptInput{}); out.Kind != domain.OutcomeFailed || !out.Retryable {
		t.Fatalf("failure outcome %+v", out)
	}
}

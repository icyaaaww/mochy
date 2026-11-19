package app_test

import (
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/machine/domain"
)

func TestClockJumps(t *testing.T) {
	w := newWorld(t)
	a := w.process("holder")
	id := w.local(a)
	c := &conn{}
	epoch := w.connect(a, id, c)
	req := execReq("clock-jumps", id)
	req.Deadline = t0.Add(4 * time.Hour)
	done := streamAsync(t, a, req)
	waitSent(t, c, 1)
	for _, now := range []time.Time{t0.Add(-time.Hour), t0.Add(2 * time.Hour)} {
		w.clock.Set(now)
		if err := a.Sweep(t.Context()); err != nil {
			t.Fatal(err)
		}
		if w.call(req.CallID).Ended() {
			t.Fatalf("live call ended at %v", now)
		}
	}
	endedAt := w.clock.Now()
	if err := a.Disconnect(t.Context(), id, epoch); err != nil {
		t.Fatal(err)
	}
	until := endedAt.Add(grace)
	for _, now := range []time.Time{endedAt.Add(-time.Hour), until.Add(-time.Nanosecond)} {
		w.clock.Set(now)
		if err := a.Sweep(t.Context()); err != nil {
			t.Fatal(err)
		}
		st, err := a.GetStatus(t.Context(), "alice", id)
		if err != nil || st.Presence != domain.PresenceReconnecting || !st.GraceUntil.Equal(until) {
			t.Fatalf("grace after jump: %+v %v", st, err)
		}
		if w.call(req.CallID).Ended() {
			t.Fatal("call ended before grace")
		}
	}
	w.clock.Set(until)
	if err := a.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	requireOneEnd(t, done)
	if got := w.call(req.CallID).Outcome(); got != domain.Lost() {
		t.Fatalf("after grace: %+v", got)
	}
	cutoff := req.Deadline.Add(domain.CallRetention)
	w.clock.Set(cutoff.Add(-time.Nanosecond))
	if err := a.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.reader().GetCall(t.Context(), req.CallID); err != nil {
		t.Fatalf("purged early: %v", err)
	}
	w.clock.Set(cutoff)
	if err := a.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.reader().GetCall(t.Context(), req.CallID); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("retained past cutoff: %v", err)
	}
}

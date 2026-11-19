package domain

import (
	"errors"
	"testing"
	"time"
)

func TestWake(t *testing.T) {
	it := newScheduled(t)
	it.Reschedule(at(time.Hour))
	if ev, _ := it.Wake(at(2 * time.Hour)); !ev.At.Equal(at(time.Hour)) || ev.WaitGen != 1 {
		t.Fatalf("later wake moved due: %+v", ev)
	}
	if ev, _ := it.Wake(at(time.Minute)); !ev.At.Equal(at(time.Minute)) || ev.WaitGen != 2 {
		t.Fatalf("earlier wake: %+v", ev)
	}

	r := newRunning(t)
	r.Wake(at(time.Hour))
	r.Wake(at(2 * time.Hour))
	if !r.s.RerunAt.Equal(at(time.Hour)) || r.s.WaitGen != 2 {
		t.Fatalf("running rerun %v gen %d", r.s.RerunAt, r.s.WaitGen)
	}

	p := newParked(t)
	p.Wake(at(time.Minute))
	if p.State() != Scheduled || !p.Due().Equal(at(time.Minute)) || p.s.WaitGen != 1 {
		t.Fatalf("parked wake: %v %v %d", p.State(), p.Due(), p.s.WaitGen)
	}
}

// TestKeeps: an Enqueue under a held key wakes the holder, except under
// KeepKey, where another payload is a conflict and an ended holder is
// returned as it is.
func TestKeeps(t *testing.T) {
	keep := testSpec()
	keep.KeepKey = true
	keyed := func(t *testing.T) *Item {
		it, _, err := NewItem("i1", "k", "dk", []byte("p"), t0, keep)
		if err != nil {
			t.Fatal(err)
		}
		return it
	}
	ended := keyed(t)
	if _, err := ended.Void(t0); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name    string
		it      *Item
		payload string
		kept    bool
		err     error
	}{
		{"plain kind, other payload", newScheduled(t), "other", false, nil},
		{"KeepKey, same payload, live", keyed(t), "p", false, nil},
		{"KeepKey, same payload, ended", ended, "p", true, nil},
		{"KeepKey, other payload, live", keyed(t), "other", false, ErrConflict},
		{"KeepKey, other payload, ended", ended, "other", false, ErrConflict},
	} {
		kept, err := c.it.Keeps([]byte(c.payload))
		if kept != c.kept || !errors.Is(err, c.err) || (c.err == nil && err != nil) {
			t.Errorf("%s: Keeps = %v, %v; want %v, %v", c.name, kept, err, c.kept, c.err)
		}
	}
}

func TestReschedule(t *testing.T) {
	it := newScheduled(t)
	it.Reschedule(at(time.Minute))
	it.Reschedule(at(time.Hour))
	if !it.Due().Equal(at(time.Hour)) || it.s.WaitGen != 0 {
		t.Fatalf("scheduled: due %v gen %d", it.Due(), it.s.WaitGen)
	}

	r := newRunning(t)
	r.Reschedule(at(time.Minute))
	r.Reschedule(at(time.Hour))
	if !r.s.RerunAt.Equal(at(time.Hour)) || r.s.WaitGen != 2 {
		t.Fatalf("running: rerun %v gen %d", r.s.RerunAt, r.s.WaitGen)
	}

	p := newParked(t)
	p.Reschedule(at(time.Hour))
	if p.State() != Scheduled || !p.Due().Equal(at(time.Hour)) || p.s.WaitGen != 0 {
		t.Fatalf("parked: %v %v %d", p.State(), p.Due(), p.s.WaitGen)
	}
}

// TestVoid: only a never-started Scheduled item is voided, at once; every
// other live item is refused and keeps its state, a terminal one is
// ErrTerminal.
func TestVoid(t *testing.T) {
	fresh := newScheduled(t)
	ev, err := fresh.Void(at(time.Second))
	if err != nil || fresh.State() != Cancelled || !fresh.EndedAt().Equal(at(time.Second)) || ev.State != Cancelled {
		t.Fatalf("fresh: %v %v ended %v ev %+v", err, fresh.State(), fresh.EndedAt(), ev)
	}
}

func TestVoidStartedItemRefused(t *testing.T) {
	cases := []struct {
		name  string
		build func(*testing.T) *Item
		want  ItemState
		err   error
	}{
		{"running", newRunning, Running, ErrNotVoidable},
		{"started scheduled", func(t *testing.T) *Item {
			return endWith(t, newRunning(t), Outcome{Kind: OutcomeFailed, Retryable: true})
		}, Scheduled, ErrNotVoidable},
		{"parked", newParked, Parked, ErrNotVoidable},
		{"succeeded", newSucceeded, Succeeded, ErrTerminal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			it := tc.build(t)
			before := it.Snapshot()
			if _, err := it.Void(at(time.Second)); !errors.Is(err, tc.err) {
				t.Fatalf("err = %v, want %v", err, tc.err)
			}
			if it.State() != tc.want || it.Due() != before.Due || it.No() != before.No {
				t.Fatalf("refused void changed the item: %v due %v no %d", it.State(), it.Due(), it.No())
			}
		})
	}
}

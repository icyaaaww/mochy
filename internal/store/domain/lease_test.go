package domain

import (
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

func ref(gen int64) kernel.LeaseRef { return kernel.LeaseRef{Key: "k", Gen: gen} }

func held(gen int64) *Lease { return RestoreLease(LeaseState{Key: "k", Holder: "a", Gen: gen}) }

func released(gen int64) *Lease { return RestoreLease(LeaseState{Key: "k", Gen: gen}) }

func TestLeaseAcquire(t *testing.T) {
	cases := []struct {
		name    string
		lease   *Lease
		live    bool
		want    error
		wantGen int64
	}{
		{"absent", NewLease("k"), false, nil, 1},
		{"held live", held(3), true, ErrLeaseHeld, 3},
		{"held dead", held(3), false, nil, 4},
		{"released", released(3), false, nil, 4},
		{"released, stale live flag", released(3), true, nil, 4},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := c.lease.Acquire("b", c.live)
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if c.lease.Snapshot().Gen != c.wantGen {
				t.Fatalf("gen = %d, want %d", c.lease.Snapshot().Gen, c.wantGen)
			}
			if err == nil && (got != ref(c.wantGen) || c.lease.Snapshot().Holder != "b") {
				t.Fatalf("acquired %+v, row %+v", got, c.lease.Snapshot())
			}
		})
	}
}

func TestLeaseGenMonotonic(t *testing.T) {
	l := NewLease("k")
	var last int64
	for i := 0; i < 5; i++ {
		r, err := l.Acquire("a", false)
		if err != nil || r.Gen <= last {
			t.Fatalf("round %d: %+v, %v after gen %d", i, r, err, last)
		}
		last = r.Gen
		if i%2 == 0 {
			if err := l.Release(r); err != nil {
				t.Fatal(err)
			}
		}
	}
	if r := l.Steal("b"); r.Gen != last+1 {
		t.Fatalf("steal gen = %d, want %d", r.Gen, last+1)
	}
}

func TestLeaseCheck(t *testing.T) {
	cases := []struct {
		name  string
		lease *Lease
		ref   kernel.LeaseRef
		want  error
	}{
		{"current", held(2), ref(2), nil},
		{"old gen", held(2), ref(1), ErrLeaseLost},
		{"other key", held(2), kernel.LeaseRef{Key: "x", Gen: 2}, ErrLeaseLost},
		{"released", released(2), ref(2), ErrLeaseLost},
		{"absent", NewLease("k"), ref(0), ErrLeaseLost},
	}
	for _, c := range cases {
		if err := c.lease.Check(c.ref); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
	}
}

func TestLeaseRelease(t *testing.T) {
	l := held(2)
	if err := l.Release(ref(1)); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("old gen release: %v", err)
	}
	if err := l.Release(ref(2)); err != nil {
		t.Fatal(err)
	}
	if s := l.Snapshot(); s.Gen != 2 || s.Holder != "" {
		t.Fatalf("after release %+v", s)
	}
	if err := l.Release(ref(2)); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("second release: %v", err)
	}
}

func TestLeaseForget(t *testing.T) {
	cases := []struct {
		name  string
		lease *Lease
		live  bool
		want  error
	}{
		{"held live", held(2), true, ErrLeaseHeld},
		{"held dead", held(2), false, nil},
		{"released", released(2), false, nil},
		{"absent", NewLease("k"), false, nil},
	}
	for _, c := range cases {
		err := c.lease.Forget(c.live)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
		if err == nil && c.lease.Snapshot().Gen != 0 {
			t.Errorf("%s: row kept %+v", c.name, c.lease.Snapshot())
		}
	}
}

func TestLeaseInfo(t *testing.T) {
	cases := []struct {
		name  string
		lease *Lease
		live  bool
		want  LeaseInfo
		err   error
	}{
		{"live", held(2), true, LeaseInfo{Holder: "a", Ref: ref(2), Live: true}, nil},
		{"dead", held(2), false, LeaseInfo{Holder: "a", Ref: ref(2)}, nil},
		{"released", released(2), true, LeaseInfo{Ref: ref(2)}, nil},
		{"absent", NewLease("k"), false, LeaseInfo{}, ErrNotFound},
	}
	for _, c := range cases {
		got, err := c.lease.Info(c.live)
		if !errors.Is(err, c.err) || got != c.want {
			t.Errorf("%s: %+v, %v; want %+v, %v", c.name, got, err, c.want, c.err)
		}
	}
}

package domain

import (
	"errors"
	"testing"
	"time"
)

func TestValidateSpec(t *testing.T) {
	cases := []struct {
		name string
		mod  func(*KindSpec)
		want error
	}{
		{"ok", func(*KindSpec) {}, nil},
		{"no retry", func(s *KindSpec) { s.MaxAttempts = 0 }, nil},
		{"negative attempts", func(s *KindSpec) { s.MaxAttempts = -1 }, ErrInvalidSpec},
		{"zero base", func(s *KindSpec) { s.Backoff.Base = 0 }, ErrInvalidSpec},
		{"base above cap", func(s *KindSpec) { s.Backoff.Base = 2 * time.Minute }, ErrInvalidSpec},
		{"zero cap", func(s *KindSpec) { s.Backoff.Cap = 0 }, ErrInvalidSpec},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := testSpec()
			c.mod(&s)
			if err := ValidateSpec(s); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
		})
	}
}

func TestFenceKeyFor(t *testing.T) {
	cases := []struct {
		name string
		fk   func(ItemID, []byte) string
		want string
		err  error
	}{
		{"default", nil, "work:i1", nil},
		{"declared", func(_ ItemID, p []byte) string { return "branch:" + string(p) }, "branch:b1", nil},
		{"empty", func(ItemID, []byte) string { return "" }, "", ErrInvalidFenceKey},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := testSpec()
			s.FenceKey = c.fk
			got, err := FenceKeyFor(s, "i1", []byte("b1"))
			if got != c.want || !errors.Is(err, c.err) {
				t.Fatalf("got %q %v, want %q %v", got, err, c.want, c.err)
			}
		})
	}
}

func TestBackoff(t *testing.T) {
	p := BackoffPolicy{Base: 4 * time.Second, Cap: time.Minute}
	cases := []struct {
		failures int
		lo, hi   time.Duration
	}{
		{1, 4 * time.Second, 8 * time.Second}, {2, 8 * time.Second, 16 * time.Second},
		{3, 16 * time.Second, 32 * time.Second}, {4, 32 * time.Second, time.Minute},
		{5, time.Minute, time.Minute}, {500, time.Minute, time.Minute},
	}
	for _, c := range cases {
		got := Backoff(p, c.failures, "i1")
		if got < c.lo || got > c.hi {
			t.Fatalf("failures %d: %v outside [%v, %v]", c.failures, got, c.lo, c.hi)
		}
		if got != Backoff(p, c.failures, "i1") {
			t.Fatalf("failures %d: not deterministic", c.failures)
		}
	}
	if Backoff(p, 2, "a") == Backoff(p, 2, "b") && Backoff(p, 2, "c") == Backoff(p, 2, "d") {
		t.Fatal("jitter does not depend on the item id")
	}
}

func TestNewItemRejects(t *testing.T) {
	if _, _, err := NewItem("", "k", "", []byte("p"), t0, testSpec()); !errors.Is(err, ErrInvalidItem) {
		t.Fatalf("empty id: %v", err)
	}
	if _, _, err := NewItem("i1", "k", "", nil, t0, testSpec()); !errors.Is(err, ErrInvalidItem) {
		t.Fatalf("empty payload: %v", err)
	}
	s := testSpec()
	s.FenceKey = func(ItemID, []byte) string { return "" }
	if _, _, err := NewItem("i1", "k", "", []byte("p"), t0, s); !errors.Is(err, ErrInvalidFenceKey) {
		t.Fatalf("empty fence key: %v", err)
	}
}

func TestPurgeableAndDeadline(t *testing.T) {
	done := newSucceeded(t)
	if done.Purgeable(at(time.Hour-time.Second)) || !done.Purgeable(at(time.Hour)) {
		t.Fatal("retention boundary")
	}
	if newParked(t).Purgeable(at(48 * time.Hour)) {
		t.Fatal("parked item purgeable")
	}
	a, _ := newRunning(t).Attempt()
	if OverDeadline(a, at(time.Minute-time.Second)) || !OverDeadline(a, at(time.Minute)) {
		t.Fatal("deadline boundary")
	}
}

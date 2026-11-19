package domain

import (
	"errors"
	"testing"
	"time"
)

func TestValidateSpecZeroMeansUnbounded(t *testing.T) {
	cases := []struct {
		name string
		mod  func(*KindSpec)
		want error
	}{
		{"timeout 0", func(s *KindSpec) { s.Timeout = 0 }, nil},
		{"retention 0", func(s *KindSpec) { s.Retention = 0 }, nil},
		{"negative timeout", func(s *KindSpec) { s.Timeout = -1 }, ErrInvalidSpec},
		{"negative retention", func(s *KindSpec) { s.Retention = -1 }, ErrInvalidSpec},
	}
	for _, c := range cases {
		s := testSpec()
		c.mod(&s)
		if err := ValidateSpec(s); !errors.Is(err, c.want) || (c.want == nil && err != nil) {
			t.Errorf("%s: err %v, want %v", c.name, err, c.want)
		}
	}
}

// Timeout 0: the attempt has no deadline.
func TestNoTimeoutNoDeadline(t *testing.T) {
	s := testSpec()
	s.Timeout = 0
	it, _, _ := NewItem("i1", "k", "", []byte("p"), t0, s)
	ev, err := it.Claim(lease(1), "h", t0)
	if err != nil || !ev.Deadline.IsZero() {
		t.Fatalf("deadline %v err %v; want none", ev.Deadline, err)
	}
	a, _ := it.Attempt()
	if OverDeadline(a, t0.Add(1000*time.Hour)) {
		t.Fatal("an attempt without timeout is over its deadline")
	}
}

// Retention 0 keeps a terminal item forever.
func TestRetentionZeroNeverPurgeable(t *testing.T) {
	s := testSpec()
	s.Retention = 0
	it, _, _ := NewItem("i1", "k", "", []byte("p"), t0, s)
	if _, err := it.Void(t0); err != nil {
		t.Fatal(err)
	}
	if it.Purgeable(t0.Add(100 * 365 * 24 * time.Hour)) {
		t.Fatal("Retention 0 item is purgeable")
	}
	if _, ok := it.PurgeAt(); ok {
		t.Fatal("Retention 0 item has a purge time")
	}
}

// The spec is copied onto the item at NewItem; a later spec change (a new
// registry entry) does not reach it, and RestoreItem keeps it.
func TestSpecSnapshot(t *testing.T) {
	s := testSpec()
	s.FenceKey = func(id ItemID, _ []byte) string { return "f:" + string(id) }
	it, _, _ := NewItem("i1", "k", "", []byte("p"), t0, s)
	s.MaxAttempts = 1 // the caller's copy changes; the item's must not
	sn := it.Snapshot()
	if sn.Spec.MaxAttempts != 3 || sn.Spec.FenceKey != nil {
		t.Fatalf("snapshot spec %+v; want MaxAttempts 3 without FenceKey", sn.Spec)
	}
	back, err := RestoreItem(sn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := back.Claim(kernelLease("f:i1", 1), "h", t0); err != nil {
		t.Fatal(err)
	}
	a, _ := back.Attempt()
	back.End(a.Lease, Outcome{Kind: OutcomeFailed, Retryable: true}, t0)
	if back.State() != Scheduled {
		t.Fatalf("state %v; the snapshot's MaxAttempts 3 allows a retry", back.State())
	}
}

func TestRestoreRejectsInvalidSpec(t *testing.T) {
	it := newScheduled(t)
	sn := it.Snapshot()
	sn.Spec.MaxAttempts = -1
	if _, err := RestoreItem(sn); !errors.Is(err, ErrInvalidItem) {
		t.Fatalf("err %v, want ErrInvalidItem", err)
	}
}

func TestPayloadLimit(t *testing.T) {
	if _, _, err := NewItem("i1", "k", "", make([]byte, MaxPayload+1), t0, testSpec()); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("1 MiB + 1: err %v, want ErrPayloadTooLarge", err)
	}
	if _, _, err := NewItem("i1", "k", "", make([]byte, MaxPayload), t0, testSpec()); err != nil {
		t.Fatalf("1 MiB: %v", err)
	}
}

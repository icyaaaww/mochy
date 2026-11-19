package domain

import (
	"errors"
	"testing"
)

func TestAttemptLog(t *testing.T) {
	it := newRunning(t)
	a, _ := it.Attempt()
	evs, _ := it.TakeOver(lease(4), "h2", t0)
	r1 := NewAttemptRecord(a, evs[0].(AttemptEnded))
	if r1.No != 1 || r1.LeaseGen != 1 || r1.Holder != "h1" || r1.ExpectedSeq() != 0 {
		t.Fatalf("record %+v", r1)
	}
	l, err := FoldAttemptLog("i1", []AttemptRecord{r1})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.AppendEnded(r1); !errors.Is(err, ErrStaleAttempt) {
		t.Fatalf("duplicate: %v", err)
	}
	if err := l.AppendEnded(AttemptRecord{No: 3}); !errors.Is(err, ErrStaleAttempt) {
		t.Fatalf("gap: %v", err)
	}
	if err := l.AppendEnded(AttemptRecord{No: 2, LeaseGen: 4}); err != nil {
		t.Fatal(err)
	}
	if got := l.Records(); len(got) != 2 || got[1].LeaseGen != 4 {
		t.Fatalf("records %+v", got)
	}
	if _, err := FoldAttemptLog("i1", []AttemptRecord{{No: 2}}); !errors.Is(err, ErrStaleAttempt) {
		t.Fatalf("fold from 2: %v", err)
	}
}

func TestSnapshotRoundTrip(t *testing.T) {
	it := newRunning(t)
	back, err := RestoreItem(it.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	a, ok := back.Attempt()
	if !ok || a.Lease != lease(1) || back.FenceKey() != "work:i1" {
		t.Fatalf("restored %+v", a)
	}
	bad := it.Snapshot()
	bad.Attempt = nil
	if _, err := RestoreItem(bad); !errors.Is(err, ErrInvalidItem) {
		t.Fatalf("running without attempt: %v", err)
	}
	if v, ok := ClaimableOf(back); !ok || !v.TakeOver() || v.FenceKey != "work:i1" {
		t.Fatalf("claimable %+v", v)
	}
	if _, ok := ClaimableOf(newParked(t)); ok {
		t.Fatal("parked is claimable")
	}
}

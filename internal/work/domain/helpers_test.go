package domain

import (
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

var t0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func testSpec() KindSpec {
	return KindSpec{
		MaxAttempts: 3,
		Backoff:     BackoffPolicy{Base: time.Second, Cap: time.Minute},
		Timeout:     time.Minute,
		Retention:   time.Hour,
	}
}

func lease(gen int64) kernel.LeaseRef { return kernel.LeaseRef{Key: "work:i1", Gen: gen} }

func newScheduled(t *testing.T) *Item {
	t.Helper()
	it, _, err := NewItem("i1", "k", "dk", []byte("p"), t0, testSpec())
	if err != nil {
		t.Fatal(err)
	}
	return it
}

func newRunning(t *testing.T) *Item {
	t.Helper()
	it := newScheduled(t)
	if _, err := it.Claim(lease(1), "h1", t0); err != nil {
		t.Fatal(err)
	}
	return it
}

func endWith(t *testing.T, it *Item, out Outcome) *Item {
	t.Helper()
	a, _ := it.Attempt()
	if _, err := it.End(a.Lease, out, t0); err != nil {
		t.Fatal(err)
	}
	return it
}

func newParked(t *testing.T) *Item { return endWith(t, newRunning(t), Outcome{Kind: OutcomeParked}) }
func newSucceeded(t *testing.T) *Item {
	return endWith(t, newRunning(t), Outcome{Kind: OutcomeSucceeded})
}
func newDead(t *testing.T) *Item {
	return endWith(t, newRunning(t), Outcome{Kind: OutcomeFailed})
}
func newCancelled(t *testing.T) *Item {
	it := newScheduled(t)
	if _, err := it.Void(t0); err != nil {
		t.Fatal(err)
	}
	return it
}

func at(d time.Duration) time.Time { return t0.Add(d) }
func ptr(t time.Time) *time.Time   { return &t }

func kernelLease(key string, gen int64) kernel.LeaseRef { return kernel.LeaseRef{Key: key, Gen: gen} }

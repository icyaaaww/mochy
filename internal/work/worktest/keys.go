package worktest

import (
	"errors"
	"sync"
	"time"

	"github.com/mochyai/mochy/internal/work/app"
	"github.com/mochyai/mochy/internal/work/domain"
)

var keyCases = []testCase{
	{"PayloadLimit", testPayloadLimit},
	{"KeptKeyConcurrentSubmit", testKeptKeyConcurrent},
	{"KeptKeyAfterEnd", testKeptKeyAfterEnd},
	{"SpecSnapshotOutlivesRegistry", testSpecSnapshot},
	{"RetentionZeroKeptByPurge", testRetentionZero},
}

func (f *fixture) submit(kind domain.KindName, k domain.DedupeKey, payload []byte) (domain.ItemID, bool, error) {
	req := app.EnqueueReq{Kind: kind, Key: k, Payload: payload, Due: f.clock.Now()}
	return f.submitReq(req)
}

// Old task.go MaxPayload: an input over 1 MiB belongs in business storage.
func testPayloadLimit(f *fixture) {
	for _, kind := range []domain.KindName{"job", "keyed"} {
		if _, _, err := f.submit(kind, key("big"), make([]byte, domain.MaxPayload+1)); !errors.Is(err, domain.ErrPayloadTooLarge) {
			f.Errorf("%s: 1 MiB + 1 err = %v, want ErrPayloadTooLarge", kind, err)
		}
		if _, created, err := f.submit(kind, key("max"), make([]byte, domain.MaxPayload)); err != nil || !created {
			f.Errorf("%s: 1 MiB = %v, %v; want created", kind, created, err)
		}
	}
}

// Port of the old 12-way concurrent submit: one item.
func testKeptKeyConcurrent(f *fixture) {
	k := key("kc")
	const n = 12
	ids, created, errs := make([]domain.ItemID, n), make([]bool, n), make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { ids[i], created[i], errs[i] = f.submit("keyed", k, []byte("p")) })
	}
	wg.Wait()
	made := 0
	for i := range n {
		if errs[i] != nil || ids[i] != ids[0] {
			f.Fatalf("submit %d = %s, %v; others %s", i, ids[i], errs[i], ids[0])
		}
		if created[i] {
			made++
		}
	}
	if made != 1 {
		f.Fatalf("%d submits created an item, want 1", made)
	}
}

// Old task_store.go insertTx: the key stays taken after the item ends; the
// same payload returns it, another payload is a conflict, live or ended.
func testKeptKeyAfterEnd(f *fixture) {
	k := key("ke")
	id, _, err := f.submit("keyed", k, []byte("p"))
	if err != nil {
		f.Fatal(err)
	}
	if _, _, err := f.submit("keyed", k, []byte("other")); !errors.Is(err, domain.ErrConflict) {
		f.Fatalf("live, other payload: err = %v, want ErrConflict", err)
	}
	a := f.acquire(id, "")
	if _, err := f.end(a, succeeded()); err != nil {
		f.Fatal(err)
	}
	again, created, err := f.submit("keyed", k, []byte("p"))
	if err != nil || created || again != id {
		f.Fatalf("ended, same payload = %s, %v, %v; want the ended %s", again, created, err, id)
	}
	if st := f.state(id); st != domain.Succeeded {
		f.Fatalf("resubmit moved the ended item to %v", st)
	}
	if _, _, err := f.submit("keyed", k, []byte("other")); !errors.Is(err, domain.ErrConflict) {
		f.Fatalf("ended, other payload: err = %v, want ErrConflict", err)
	}
}

// The policy is the one the item was enqueued with: a registry change after
// enqueue does not reach it, whatever spec Acquire and End are passed.
func testSpecSnapshot(f *fixture) {
	k := f.kind("job")
	orig := f.spec(k)
	id := f.enqueue(k, "p")
	changed := orig
	changed.MaxAttempts, changed.Retention = 1, time.Nanosecond
	f.specs.set(k, changed)
	failed := domain.Outcome{Kind: domain.OutcomeFailed, Retryable: true}
	for i := range 3 {
		f.clock.AdvanceTo(f.clock.Now().Add(time.Hour))
		in := f.acquire(id, "")
		if st, err := f.end(in, failed); err != nil || st != domain.Scheduled {
			f.Fatalf("failure %d = %v, %v; the snapshot (MaxAttempts 3) retries", i+1, st, err)
		}
	}
	it, _ := f.get(id)
	if got := it.Spec(); got.MaxAttempts != orig.MaxAttempts || got.Retention != orig.Retention ||
		got.Timeout != orig.Timeout || got.Backoff != orig.Backoff {
		f.Fatalf("stored spec %+v; want the one at enqueue", got)
	}
}

// Old Policy.Retention 0 keeps a terminal item forever; Timeout 0 gives an
// attempt no deadline.
func testRetentionZero(f *fixture) {
	k := f.kind("keyed")
	id := f.enqueue(k, "p")
	a := f.acquire(id, "")
	if !a.Deadline.IsZero() {
		f.Fatalf("Timeout 0 attempt has deadline %v", a.Deadline)
	}
	if _, err := f.end(a, succeeded()); err != nil {
		f.Fatal(err)
	}
	f.clock.AdvanceTo(f.clock.Now().Add(100 * 365 * 24 * time.Hour))
	if _, err := f.items.Purge(f.Context(), f.clock.Now(), map[domain.KindName]domain.KindSpec{k: f.spec(k)}, 1000); err != nil {
		f.Fatal(err)
	}
	if _, _, err := f.items.Get(f.Context(), app.RefID(id)); err != nil {
		f.Fatalf("Retention 0 item purged: %v", err)
	}
}

package data_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/work/app"
	"github.com/mochyai/mochy/internal/work/domain"
)

// commandCases are what only the store shows of a command: its Hints,
// its Terminal hooks and its lease table; the rules run in worktest.
var commandCases = []testCase{
	{"MergedEnqueueHintsReady", testDedupeHint},
	{"VoidNeverStartedFenced", testVoidUnstarted},
	{"VoidUnstartedWhileKeyHeld", testVoidKeyHeld},
	{"PurgeForgetsLease", testPurge},
	{"LaterDueHintsItsTime", testLaterDueHints},
	{"LiveByKeyPrefix", testLiveByPrefix},
}

// testLiveByPrefix: LiveTx reads the live items of a kind under a key
// prefix, running and started as they are, and leaves out ended items,
// other kinds and other prefixes.
func testLiveByPrefix(t *testing.T, f *fx) {
	p := string(key("owner"))
	enq := func(kind domain.KindName, k string) domain.ItemID {
		var id domain.ItemID
		if err := f.db.InTx(t.Context(), func(ctx context.Context, tx store.Tx) (err error) {
			id, _, err = f.st.EnqueueTx(ctx, tx, app.EnqueueReq{Kind: kind, Key: domain.DedupeKey(k), Payload: []byte(k), Due: f.clock.Now()},
				app.NewItemID(), f.clock.Now())
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	queued := enq("job", p+"/a")
	running := enq("job", p+"/b")
	ended := enq("job", p+"/c")
	enq("once", p+"/d")
	enq("job", p+"x/e")
	a := f.acquire(t, running, "")
	e := f.acquire(t, ended, "")
	if _, err := f.st.End(t.Context(), e.No, e.Lease, succeeded(), f.clock.Now(), specs["job"]); err != nil {
		t.Fatal(err)
	}
	var got []app.LiveItem
	if err := f.db.InTx(t.Context(), func(ctx context.Context, tx store.Tx) (err error) {
		got, err = f.st.LiveTx(ctx, tx, "job", p+"/")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	byID := map[domain.ItemID]app.LiveItem{}
	for _, it := range got {
		byID[it.ID] = it
	}
	if len(got) != 2 || byID[queued].Running || byID[queued].Started || !byID[running].Running || !byID[running].Started ||
		string(byID[queued].Payload) != p+"/a" || byID[running].Key != domain.DedupeKey(p+"/b") {
		t.Fatalf("live %+v", got)
	}
	_ = a
}

// testDedupeHint: an Enqueue that wakes the live item under its key to
// now hints ready.
func testDedupeHint(t *testing.T, f *fx) {
	k := key("dd")
	ready := f.db.Hints().Subscribe(t.Context(), app.TopicReady)
	now := f.clock.Now()
	req := app.EnqueueReq{Kind: "job", Key: k, Payload: []byte("first"), Due: now.Add(time.Hour)}
	if _, _, err := submit(t, f.db, f.st, f.clock, req); err != nil {
		t.Fatalf("first Enqueue: %v", err)
	}
	waitHint(t, ready, "ready for the first enqueue")
	req.Due = now
	if _, created, err := submit(t, f.db, f.st, f.clock, req); err != nil || created {
		t.Fatalf("second Enqueue = %v, %v; want the live item", created, err)
	}
	h := waitHint(t, ready, "ready after a wake to now")
	if at, err := app.DecodeReady(h.Payload); err != nil || !at.Equal(now) {
		t.Fatalf("ready Hint due %v, %v; want %v", at, err, now)
	}
}

func waitHint(t *testing.T, ch <-chan store.Hint, what string) store.Hint {
	t.Helper()
	select {
	case h := <-ch:
		return h
	case <-time.After(5 * time.Second):
		t.Fatalf("no Hint: %s", what)
	}
	return store.Hint{}
}

// testVoidUnstarted: a void runs the Terminal hook once, fenced by a
// lease it releases in the same Tx.
func testVoidUnstarted(t *testing.T, f *fx) {
	id := f.enqueue(t, "job", "p")
	if err := f.void(t, app.RefID(id)); err != nil {
		t.Fatalf("Void: %v", err)
	}
	if st := f.state(t, id); st != domain.Cancelled {
		t.Fatalf("state %v, want Cancelled", st)
	}
	terms := f.termsFor(id)
	if len(terms) != 1 || terms[0].check != nil || terms[0].ev.State != domain.Cancelled {
		t.Fatalf("Terminal hooks = %+v; want one fenced Cancelled call", terms)
	}
	err := f.db.Read(t.Context(), func(_ context.Context, rh store.Snapshot) error {
		got, err := f.db.Leases().Get(rh, terms[0].lease.Key)
		if err == nil && (len(got) != 1 || got[0].Holder != "") {
			t.Errorf("void lease %+v left held", got)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// testVoidKeyHeld: a never-started item whose FenceKey another item holds
// is refused and stays Scheduled; its first attempt runs as any other.
func testVoidKeyHeld(t *testing.T, f *fx) {
	br := string(key("br"))
	first := f.enqueue(t, "branch", br)
	queued := f.enqueue(t, "branch", br)
	a := f.acquire(t, first, "")
	if err := f.void(t, app.RefID(queued)); !errors.Is(err, domain.ErrNotVoidable) {
		t.Fatalf("Void queued err = %v, want ErrNotVoidable while the key is held", err)
	}
	if st := f.state(t, queued); st != domain.Scheduled || len(f.termsFor(queued)) != 0 {
		t.Fatalf("queued item %v with %d terminal calls; want Scheduled, none", st, len(f.termsFor(queued)))
	}
	if _, err := f.st.End(t.Context(), a.No, a.Lease, succeeded(), f.clock.Now(), specs["branch"]); err != nil {
		t.Fatalf("End first: %v", err)
	}
	b := f.acquire(t, queued, "")
	if st, err := f.st.End(t.Context(), b.No, b.Lease, succeeded(), f.clock.Now(), specs["branch"]); err != nil || st != domain.Succeeded {
		t.Fatalf("End queued = %v, %v; want Succeeded", st, err)
	}
}

func testPurge(t *testing.T, f *fx) {
	done := f.enqueue(t, "job", "p")
	a := f.acquire(t, done, "")
	if _, err := f.st.End(t.Context(), a.No, a.Lease, succeeded(), f.clock.Now(), specs["job"]); err != nil {
		t.Fatalf("End: %v", err)
	}
	held := f.enqueue(t, "job", "p")
	b := f.acquire(t, held, "")
	if _, err := f.st.End(t.Context(), b.No, b.Lease, succeeded(), f.clock.Now(), specs["job"]); err != nil {
		t.Fatalf("End: %v", err)
	}
	f.ghostHolds(t, b.Lease.Key, "someone")
	n, err := f.st.Purge(t.Context(), f.clock.Now(), specs, 1000)
	if err != nil || n != 0 {
		t.Fatalf("Purge within retention = %d, %v; want 0", n, err)
	}
	f.clock.AdvanceTo(f.clock.Now().Add(2 * time.Hour))
	if _, err := f.st.Purge(t.Context(), f.clock.Now(), specs, 1000); err != nil {
		t.Fatalf("Purge: %v", err)
	}
	if _, _, err := f.st.Get(t.Context(), app.RefID(done)); !errors.Is(err, app.ErrNotFound) {
		t.Errorf("purged item: Get err = %v, want ErrNotFound", err)
	}
	err = f.db.Read(t.Context(), func(_ context.Context, rh store.Snapshot) error {
		got, err := f.db.Leases().Get(rh, a.Lease.Key)
		if err == nil && len(got) != 0 {
			t.Errorf("purged item's lease: Get = %+v, want it forgotten", got)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, recs, err := f.st.Get(t.Context(), app.RefID(held)); err != nil || len(recs) != 1 {
		t.Errorf("item with a held key: Get = %d records, %v; want kept", len(recs), err)
	}
}

// An enqueue due later and a retry backoff each publish the ready Hint
// with their due time, so a claim loop on any process arms its timer for
// them instead of waiting for the fallback poll.
func testLaterDueHints(t *testing.T, f *fx) {
	ready := f.db.Hints().Subscribe(t.Context(), app.TopicReady)
	due := f.clock.Now().Add(time.Minute).UTC().Truncate(time.Microsecond)
	_, created, err := submit(t, f.db, f.st, f.clock, app.EnqueueReq{Kind: "job", Key: key("later"), Payload: []byte("p"), Due: due})
	if err != nil || !created {
		t.Fatalf("Enqueue = %v, %v", created, err)
	}
	h := waitHint(t, ready, "ready for an enqueue due later")
	if at, err := app.DecodeReady(h.Payload); err != nil || !at.Equal(due) {
		t.Fatalf("ready Hint due %v, %v; want %v", at, err, due)
	}
	id := f.enqueue(t, "job", "retry")
	waitHint(t, ready, "ready for an enqueue due now")
	a := f.acquire(t, id, "")
	st, err := f.st.End(t.Context(), a.No, a.Lease, domain.Outcome{Kind: domain.OutcomeFailed, Retryable: true},
		f.clock.Now(), specs["job"])
	if err != nil || st != domain.Scheduled {
		t.Fatalf("End(retryable) = %v, %v; want Scheduled", st, err)
	}
	h = waitHint(t, ready, "ready for a retry backoff")
	it, _, _ := f.st.Get(t.Context(), app.RefID(id))
	if at, err := app.DecodeReady(h.Payload); err != nil || !at.Equal(it.Due()) || !it.Due().After(f.clock.Now()) {
		t.Fatalf("retry Hint due %v, %v; item due %v", at, err, it.Due())
	}
}

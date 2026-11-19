package storetest

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

var logCases = []testCase{
	{"CreateWithEvents", withDB(createWithEvents)},
	{"CreateRace", withDB(createRace)},
	{"AppendSeq", withDB(appendSeq)},
	{"AppendGap", withDB(appendGap)},
	{"EventTime", withDB(eventTime)},
	{"AppendMissingStream", withDB(appendMissingStream)},
	{"AppendEmpty", withDB(appendEmpty)},
	{"FenceRequired", withDB(fenceRequired)},
	{"UnfencedTakesAnyTx", withDB(unfencedTakesAnyTx)},
	{"BatchStaleByOne", withDB(batchStaleByOne)},
	{"AppendItemsPartial", withDB(appendItemsPartial)},
	{"RangeBounds", withDB(rangeBounds)},
	{"LogShape", withDB(func(t *testing.T, db store.DB) { CheckLogShape(t, db, logTable) })},
}

// createWithEvents: Create with three events reads back seq 1..3 and the
// bound FenceKey; a second Create of the key writes nothing.
func createWithEvents(t *testing.T, db store.DB) {
	key, fk := uniq("s"), uniq("fk")
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		h, err := db.Logs().Create(tx, logTable, key, fk, events(3))
		if err == nil && h != 3 {
			t.Errorf("Create head = %d, want 3", h)
		}
		return err
	})
	h, gotFK, err := head(t, db, key)
	if err != nil || h != 3 || gotFK != fk {
		t.Fatalf("Head = %d, %q, %v; want 3, %q", h, gotFK, err, fk)
	}
	recs := readRange(t, db, key, 0, 0)
	wantSeqs(t, recs, 1, 3)
	for i, r := range recs {
		want := events(3)[i]
		if r.Type != want.Type || r.Ver != want.Ver || !bytes.Equal(r.Data, want.Data) || r.At.IsZero() {
			t.Fatalf("record %d = %+v, want %+v", i, r, want)
		}
	}
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		if _, err := db.Logs().Create(tx, logTable, key, "", events(2)); !errors.Is(err, store.ErrStreamExists) {
			t.Errorf("second Create: err = %v, want ErrStreamExists", err)
		}
		return nil
	})
	wantSeqs(t, readRange(t, db, key, 0, 0), 1, 3)
	if _, fk2, _ := head(t, db, key); fk2 != fk {
		t.Fatalf("FenceKey changed to %q", fk2)
	}
}

// race runs n copies of f at once and returns their errors.
func race(t *testing.T, n int, f func(ctx context.Context) error) []error {
	t.Helper()
	var wg sync.WaitGroup
	errs := make([]error, n)
	start := make(chan struct{})
	ctx := testCtx(t)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = f(ctx)
		}()
	}
	close(start)
	wg.Wait()
	return errs
}

// exactlyOne fails unless one error is nil and every other matches want.
func exactlyOne(t *testing.T, errs []error, want error) {
	t.Helper()
	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, want):
			t.Fatalf("unexpected err %v (want nil or %v)", err, want)
		}
	}
	if ok != 1 {
		t.Fatalf("%d winners, want exactly 1: %v", ok, errs)
	}
}

// createRace: concurrent Creates of one key, exactly one wins.
func createRace(t *testing.T, db store.DB) {
	key := uniq("s")
	errs := race(t, 4, func(ctx context.Context) error {
		return db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			_, err := db.Logs().Create(tx, logTable, key, "", events(1))
			return err
		})
	})
	exactlyOne(t, errs, store.ErrStreamExists)
	wantSeqs(t, readRange(t, db, key, 0, 0), 1, 1)
}

// appendSeq: sequential appends keep seqs contiguous; concurrent appends
// with one expectedSeq let exactly one through.
func appendSeq(t *testing.T, db store.DB) {
	key := uniq("s")
	create(t, db, key, "", 0)
	for i := range 3 {
		if err := appendTx(t, db, key, kernel.Seq(i*2), nil, 2); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}
	wantSeqs(t, readRange(t, db, key, 0, 0), 1, 6)
	errs := race(t, 4, func(ctx context.Context) error {
		return db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			return appendIn(db, tx, key, 6, events(1))
		})
	})
	exactlyOne(t, errs, store.ErrSeqConflict)
	wantSeqs(t, readRange(t, db, key, 0, 0), 1, 7)
}

// eventTime: an event that names its time reads back with it, to the
// microsecond, in Create and Append alike; one that names none in the same
// statement takes the DB time.
func eventTime(t *testing.T, db store.DB) {
	key := uniq("s")
	at := time.Date(2024, 3, 4, 5, 6, 7, 891011000, time.UTC)
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		_, err := db.Logs().Create(tx, logTable, key, "", []store.Event{{Type: "e", Ver: 1, At: at}})
		return err
	})
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		return appendIn(db, tx, key, 1, []store.Event{{Type: "e", Ver: 1, At: at.Add(time.Microsecond)}, {Type: "e", Ver: 1}})
	})
	recs := readRange(t, db, key, 0, 0)
	wantSeqs(t, recs, 1, 3)
	if !recs[0].At.Equal(at) || !recs[1].At.Equal(at.Add(time.Microsecond)) {
		t.Fatalf("times = %v, %v; want %v and 1µs later", recs[0].At, recs[1].At, at)
	}
	if !recs[2].At.After(at.Add(time.Hour)) {
		t.Fatalf("unnamed time = %v, want the DB time", recs[2].At)
	}
}

// appendGap: expectedSeq above the head writes nothing.
func appendGap(t *testing.T, db store.DB) {
	key := uniq("s")
	create(t, db, key, "", 2)
	if err := appendTx(t, db, key, 3, nil, 1); !errors.Is(err, store.ErrSeqConflict) {
		t.Fatalf("err = %v, want ErrSeqConflict", err)
	}
	wantSeqs(t, readRange(t, db, key, 0, 0), 1, 2)
}

// appendMissingStream: appending to a key never created is ErrNotFound.
func appendMissingStream(t *testing.T, db store.DB) {
	if err := appendTx(t, db, uniq("none"), 0, nil, 1); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// appendEmpty: an append without events is refused.
func appendEmpty(t *testing.T, db store.DB) {
	key := uniq("s")
	create(t, db, key, "", 1)
	if err := appendTx(t, db, key, 1, nil, 0); !errors.Is(err, store.ErrEmptyAppend) {
		t.Fatalf("err = %v, want ErrEmptyAppend", err)
	}
}

// fenceRequired: a fenced stream refuses a Tx that declared no fence or a
// fence of another key and writes nothing; a Tx declared under its own key
// appends.
func fenceRequired(t *testing.T, db store.DB) {
	key, fk, other := uniq("s"), uniq("fk"), uniq("fk")
	create(t, db, key, fk, 1)
	ref := acquire(t, db, fk)
	otherRef := acquire(t, db, other)
	for name, fence := range map[string]*kernel.LeaseRef{"nil": nil, "other key": &otherRef} {
		if err := appendTx(t, db, key, 1, fence, 1); !errors.Is(err, store.ErrFenceMismatch) {
			t.Fatalf("%s fence: err = %v, want ErrFenceMismatch", name, err)
		}
	}
	wantSeqs(t, readRange(t, db, key, 0, 0), 1, 1)
	if err := appendTx(t, db, key, 1, &ref, 1); err != nil {
		t.Fatalf("valid fence: %v", err)
	}
	wantSeqs(t, readRange(t, db, key, 0, 0), 1, 2)
}

// unfencedTakesAnyTx: an unfenced stream takes an append from any Tx,
// whatever fences it declared (guarantee 8).
func unfencedTakesAnyTx(t *testing.T, db store.DB) {
	key, fk := uniq("s"), uniq("fk")
	create(t, db, key, "", 0)
	ref := acquire(t, db, fk)
	if err := appendTx(t, db, key, 0, &ref, 1); err != nil {
		t.Fatalf("declared fence: %v", err)
	}
	if err := appendTx(t, db, key, 1, nil, 1); err != nil {
		t.Fatalf("no fence: %v", err)
	}
	wantSeqs(t, readRange(t, db, key, 0, 0), 1, 2)
}

func batch(t *testing.T, db store.DB, items []store.AppendItem, opts ...store.TxOption) []store.AppendResult {
	t.Helper()
	var res []store.AppendResult
	mustTxOpts(t, db, opts, func(_ context.Context, tx store.Tx) error {
		res = db.Logs().Append(tx, logTable, items)
		if len(res) != len(items) {
			t.Fatalf("%d results for %d items", len(res), len(items))
		}
		return nil
	})
	return res
}

// batchStaleByOne: head 5, expectedSeq 4, three events: that stream writes
// nothing while the rest of the batch commits.
func batchStaleByOne(t *testing.T, db store.DB) {
	stale, ok := uniq("s"), uniq("s")
	create(t, db, stale, "", 5)
	create(t, db, ok, "", 0)
	res := batch(t, db, []store.AppendItem{
		{Key: stale, ExpectedSeq: 4, Events: events(3)},
		{Key: ok, ExpectedSeq: 0, Events: events(2)},
	})
	if !errors.Is(res[0].Err, store.ErrSeqConflict) || res[1].Err != nil || res[1].Head != 2 {
		t.Fatalf("results = %+v", res)
	}
	wantSeqs(t, readRange(t, db, stale, 0, 0), 1, 5)
	wantSeqs(t, readRange(t, db, ok, 0, 0), 1, 2)
}

// appendItemsPartial: a key released in the Tx, a seq conflict and a
// fence outside the Tx's set fail on their own stream; the unfenced and
// the declared streams commit.
func appendItemsPartial(t *testing.T, db store.DB) {
	lost, seq, outside, unfenced, ok := uniq("s"), uniq("s"), uniq("s"), uniq("s"), uniq("s")
	lostFK, outsideFK, okFK := uniq("fk"), uniq("fk"), uniq("fk")
	create(t, db, lost, lostFK, 1)
	create(t, db, seq, "", 2)
	create(t, db, outside, outsideFK, 0)
	create(t, db, unfenced, "", 0)
	create(t, db, ok, okFK, 0)
	lostRef := acquire(t, db, lostFK)
	acquire(t, db, outsideFK)
	okRef := acquire(t, db, okFK)
	var res []store.AppendResult
	mustTxOpts(t, db, []store.TxOption{store.Fenced(lostRef, okRef)}, func(_ context.Context, tx store.Tx) error {
		if err := db.Leases().Release(tx, lostRef); err != nil {
			return err
		}
		res = db.Logs().Append(tx, logTable, []store.AppendItem{
			{Key: lost, ExpectedSeq: 1, Events: events(1)},
			{Key: seq, ExpectedSeq: 1, Events: events(1)},
			{Key: outside, ExpectedSeq: 0, Events: events(1)},
			{Key: unfenced, ExpectedSeq: 0, Events: events(1)},
			{Key: ok, ExpectedSeq: 0, Events: events(2)},
		})
		return nil
	})
	want := []error{store.ErrLeaseLost, store.ErrSeqConflict, store.ErrFenceMismatch, nil, nil}
	for i, r := range res {
		if !errors.Is(r.Err, want[i]) {
			t.Errorf("item %d: err = %v, want %v", i, r.Err, want[i])
		}
	}
	if res[4].Head != 2 {
		t.Errorf("ok head = %d, want 2", res[4].Head)
	}
	wantSeqs(t, readRange(t, db, lost, 0, 0), 1, 1)
	wantSeqs(t, readRange(t, db, seq, 0, 0), 1, 2)
	wantSeqs(t, readRange(t, db, outside, 0, 0), 1, 0)
	wantSeqs(t, readRange(t, db, unfenced, 0, 0), 1, 1)
	wantSeqs(t, readRange(t, db, ok, 0, 0), 1, 2)
}

// rangeBounds: Range reads (after, upTo]; upTo 0 reads to the end.
func rangeBounds(t *testing.T, db store.DB) {
	key := uniq("s")
	create(t, db, key, "", 5)
	cases := []struct{ after, upTo, from, to kernel.Seq }{
		{0, 0, 1, 5}, {2, 0, 3, 5}, {1, 3, 2, 3}, {5, 0, 6, 5}, {0, 9, 1, 5},
	}
	for _, c := range cases {
		wantSeqs(t, readRange(t, db, key, c.after, c.upTo), c.from, c.to)
	}
}

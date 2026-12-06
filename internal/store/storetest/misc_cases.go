package storetest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

var miscCases = []testCase{
	{"TypeRoundTrip", withDB(typeRoundTrip)},
	{"TypeOrderByTime", withDB(typeOrderByTime)},
	{"TypeZeroTime", withDB(typeZeroTime)},
	{"TypeNUL", withDB(typeNUL)},
	{"Isolation", withDB(isolation)},
	{"IsolateReattach", isolateReattach},
}

const insertTypes = "INSERT INTO st_types (id, t, b, i, s, bs, j) VALUES (?, ?, ?, ?, ?, ?, ?)"

// typeRoundTrip: every Value type reads back as written; time comes back
// in UTC at microsecond precision; NULL scans into nil pointers.
func typeRoundTrip(t *testing.T, db store.DB) {
	in := time.Date(2026, 3, 4, 5, 6, 7, 123456789, time.FixedZone("UTC+8", 8*3600))
	bs, js := []byte{0, 1, 2, 255}, `{"a": [1, "x", null], "b": true}`
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		if _, err := query.Of(tx).Exec(insertTypes, int64(1), in, true, int64(-1<<62), "héllo", bs, js); err != nil {
			return err
		}
		_, err := query.Of(tx).Exec(insertTypes, int64(2), nil, nil, nil, nil, nil, nil)
		return err
	})
	mustRead(t, db, func(q store.Snapshot) error {
		var (
			gt  time.Time
			gb  bool
			gi  int64
			gs  string
			gbs []byte
			gj  string
		)
		err := query.Of(q).QueryRow("SELECT t, b, i, s, bs, j FROM st_types WHERE id = 1").Scan(&gt, &gb, &gi, &gs, &gbs, &gj)
		if err != nil {
			return err
		}
		if want := in.Truncate(time.Microsecond).UTC(); !gt.Equal(want) || gt.Location() != time.UTC {
			t.Errorf("time = %v (%v), want %v in UTC", gt, gt.Location(), want)
		}
		if !gb || gi != -1<<62 || gs != "héllo" || !bytes.Equal(gbs, bs) {
			t.Errorf("scalars = %v %v %q %v", gb, gi, gs, gbs)
		}
		var wantJ, gotJ any
		_ = json.Unmarshal([]byte(js), &wantJ)
		if err := json.Unmarshal([]byte(gj), &gotJ); err != nil || !reflect.DeepEqual(gotJ, wantJ) {
			t.Errorf("json = %q, want %q", gj, js)
		}
		var (
			nt  *time.Time
			nb  *bool
			ni  *int64
			ns  *string
			nbs []byte
			nj  *string
		)
		if err := query.Of(q).QueryRow("SELECT t, b, i, s, bs, j FROM st_types WHERE id = 2").Scan(&nt, &nb, &ni, &ns, &nbs, &nj); err != nil {
			return err
		}
		if nt != nil || nb != nil || ni != nil || ns != nil || nbs != nil || nj != nil {
			t.Errorf("NULLs scanned as values: %v %v %v %v %v %v", nt, nb, ni, ns, nbs, nj)
		}
		return nil
	})
}

// typeZeroTime: the zero time.Time is a value, not NULL: it reads back as
// the zero time, so a NOT NULL column can hold "unset" as it, and equality
// on it matches.
func typeZeroTime(t *testing.T, db store.DB) {
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		_, err := query.Of(tx).Exec(insertTypes, int64(1), time.Time{}, nil, nil, nil, nil, nil)
		return err
	})
	mustRead(t, db, func(q store.Snapshot) error {
		var got time.Time
		if err := query.Of(q).QueryRow("SELECT t FROM st_types WHERE t = ?", time.Time{}).Scan(&got); err != nil {
			return err
		}
		if !got.IsZero() {
			t.Errorf("zero time read back as %v", got)
		}
		return nil
	})
}

// typeOrderByTime: ORDER BY a time column follows the instants.
func typeOrderByTime(t *testing.T, db store.DB) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	times := map[int64]time.Time{
		10: base.Add(time.Microsecond),
		11: base.AddDate(-30, 0, 0),
		12: base.AddDate(40, 0, 0).In(time.FixedZone("UTC-5", -5*3600)),
		13: base,
	}
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		for id, ts := range times {
			if _, err := query.Of(tx).Exec(insertTypes, id, ts, nil, nil, nil, nil, nil); err != nil {
				return err
			}
		}
		return nil
	})
	var got []int64
	mustRead(t, db, func(q store.Snapshot) error {
		rows, err := query.Of(q).Query("SELECT id FROM st_types WHERE id >= 10 ORDER BY t")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return err
			}
			got = append(got, id)
		}
		return rows.Err()
	})
	if want := []int64{11, 13, 10, 12}; !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

// typeNUL: a string holding NUL, and JSON text whose strings decode to NUL,
// are stored with U+FFFD in its place on both engines; JSON text that only
// mentions the escape is kept. A type outside the Value types is an error.
func typeNUL(t *testing.T, db store.DB) {
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		if _, err := query.Of(tx).Exec(insertTypes, int64(20), nil, nil, nil, "a\x00b", nil, `{"a":"\u0000"}`); err != nil {
			return err
		}
		_, err := query.Of(tx).Exec(insertTypes, int64(21), nil, nil, nil, `x \u0000`, nil, `{"a":"\\u0000"}`)
		return err
	})
	want := map[int64][2]string{20: {"a\uFFFDb", "\uFFFD"}, 21: {`x \u0000`, `\u0000`}}
	mustRead(t, db, func(q store.Snapshot) error {
		for id, w := range want {
			var s, j string
			if err := query.Of(q).QueryRow("SELECT s, j FROM st_types WHERE id = ?", id).Scan(&s, &j); err != nil {
				return err
			}
			var v map[string]string
			if err := json.Unmarshal([]byte(j), &v); err != nil || s != w[0] || v["a"] != w[1] {
				t.Errorf("row %d: s %q, j %q (%v); want %q, a=%q", id, s, j, err, w[0], w[1])
			}
		}
		return nil
	})
	err := db.InTx(testCtx(t), func(_ context.Context, tx store.Tx) error {
		_, err := query.Of(tx).Exec(insertTypes, int64(22), nil, nil, nil, struct{ X int }{1}, nil, nil)
		return err
	})
	if err == nil {
		t.Error("unsupported type accepted")
	}
}

func isolate(t *testing.T, db store.DB, id store.IsolationID) (store.DB, func()) {
	t.Helper()
	iso, cleanup, err := db.Isolate(testCtx(t), id)
	if err != nil {
		t.Fatalf("Isolate(%s): %v", id, err)
	}
	return iso, cleanup
}

func isolationID() store.IsolationID { return store.IsolationID(uniq("iso")) }

// isolation: two isolated instances of one DB and the DB itself see none of
// each other's data, leases or Hints; nested Isolate is refused;
// cleanup leaves an empty instance behind the same id.
func isolation(t *testing.T, db store.DB) {
	id := isolationID()
	i1, cleanup1 := isolate(t, db, id)
	i2, cleanup2 := isolate(t, db, isolationID())
	defer cleanup2()
	k, lease, topic := uniq("kv"), uniq("lease"), uniq("iso")
	parentHints := subscribe(t, db, topic)
	mustTx(t, i1, func(_ context.Context, tx store.Tx) error {
		if err := putKV(tx, k, "i1"); err != nil {
			return err
		}
		return i1.Hints().Publish(tx, topic, []byte("from-i1"))
	})
	kvIs(t, i1, k, "i1")
	kvMissing(t, db, k)
	kvMissing(t, i2, k)
	for _, d := range []store.DB{i1, i2, db} {
		if ref := acquire(t, d, lease); ref.Gen != 1 {
			t.Fatalf("lease gen %d in a separate instance, want 1", ref.Gen)
		}
	}
	if hasHint(AwaitMarker(t, db, parentHints, topic), topic, "from-i1") {
		t.Fatal("parent received an isolated Hint")
	}
	if _, _, err := i1.Isolate(testCtx(t), isolationID()); !errors.Is(err, store.ErrNestedIsolation) {
		t.Fatalf("nested Isolate: err = %v, want ErrNestedIsolation", err)
	}
	cleanup1()
	again, cleanupAgain := isolate(t, db, id)
	defer cleanupAgain()
	kvMissing(t, again, k)
}

// isolateReattach: an isolated instance survives closing its parent; the
// same id attaches to it after reopening, and cleanup empties it.
func isolateReattach(t *testing.T, open Open) {
	db := open(t, 0)
	id, k := isolationID(), uniq("kv")
	iso, _ := isolate(t, db, id)
	mustTx(t, iso, func(_ context.Context, tx store.Tx) error { return putKV(tx, k, "kept") })
	if err := iso.Close(); err != nil {
		t.Fatalf("close isolated: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close parent: %v", err)
	}
	db = open(t, 0)
	iso, cleanup := isolate(t, db, id)
	kvIs(t, iso, k, "kept")
	cleanup()
	iso, cleanup = isolate(t, db, id)
	defer cleanup()
	kvMissing(t, iso, k)
}

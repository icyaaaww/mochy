package data_test

import (
	"context"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mochyai/mochy/internal/blob/blobtest"
	"github.com/mochyai/mochy/internal/files/app"
	filesdata "github.com/mochyai/mochy/internal/files/data"
	"github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// jobsTable stands in for work's queue: the fake Work writes in the
// caller's tx, so a rollback drops the item with the rest.
const jobsTable = `CREATE TABLE files_test_jobs (kind TEXT NOT NULL, k TEXT NOT NULL, payload TEXT NOT NULL,
	PRIMARY KEY (kind, k));`

var testMigrations = store.Migrations{Component: "files_test",
	PG:     fstest.MapFS{"0001_jobs.sql": {Data: []byte(jobsTable)}},
	SQLite: fstest.MapFS{"0001_jobs.sql": {Data: []byte(jobsTable)}},
}

type txWork struct{}

func (txWork) EnqueueTx(_ context.Context, tx store.Tx, req workapp.EnqueueReq) (workdomain.ItemID, bool, error) {
	_, err := query.Of(tx).Exec(`INSERT INTO files_test_jobs (kind, k, payload) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`,
		string(req.Kind), string(req.Key), string(req.Payload))
	return "", false, err
}

func runMatrix(t *testing.T, fn func(t *testing.T, db store.DB)) {
	matrix.Run(t, []store.Migrations{filesdata.Migrations(), testMigrations}, fn)
}

func jobs(t *testing.T, db store.DB) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := db.Read(t.Context(), func(_ context.Context, rh store.Snapshot) error {
		q := query.Of(rh)

		rows, err := q.Query(`SELECT k, payload FROM files_test_jobs WHERE kind = ?`, app.KindReclaim)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var k, p string
			if err := rows.Scan(&k, &p); err != nil {
				return err
			}
			out[k] = p
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// fx is files/app over the real store and an in-memory blob store.
type fx struct {
	t     *testing.T
	db    store.DB
	bind  app.Binder
	blobs *blobtest.Mem
	clock *clock
	cfg   app.Config
}

func newFx(t *testing.T, db store.DB) *fx {
	t.Helper()
	lim, err := domain.NewLimits(map[domain.Use]int64{domain.UseAttachment: 1 << 20, domain.UseEntry: 1 << 20}, 30*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	g, err := domain.NewGrantTable(domain.Grant{Prefix: ".memory/", Consumer: domain.ConsumerMemory})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := app.NewConfig(lim, g, app.ReclaimPolicy{SignTTL: 10 * time.Minute, SignGetTTL: time.Hour,
		ReadDeadline: time.Minute, UploadGrace: time.Minute, ReadGrace: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	// Whole seconds: a signed URL expires at a whole second, and the cache
	// reuses one for 80% of the life it really has.
	c := &clock{now: time.Now().UTC().Truncate(time.Second)}
	blobs := blobtest.NewMem(t)
	blobs.Now = c.Now // signed URLs expire by the test's clock
	return &fx{t: t, db: db, bind: bind, blobs: blobs, clock: c, cfg: cfg}
}

func must(t *testing.T, what string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

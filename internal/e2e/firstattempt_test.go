//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/pg"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdata "github.com/mochyai/mochy/internal/work/data"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// TestFirstAttemptRunsWhereAdmitted: two servers over one PostgreSQL.
// Each new run's first attempt runs on the instance that admitted it
// (as in the old system), not on whichever instance's
// claim loop wins: the runs admitted on A all ran under one holder, the
// runs admitted on B under another one.
func TestFirstAttemptRunsWhereAdmitted(t *testing.T) {
	t.Parallel()
	dsn := pgEngine.dsn(t)
	const perServer = 4
	var replies []fakeoai.Reply
	for i := range 2 * perServer {
		replies = append(replies, fakeoai.Text(fmt.Sprintf("answer %d", i)))
	}
	up := fakeoai.New(t, replies...)
	dir := t.TempDir()
	a := startServer(t, "A", dsn, filepath.Join(dir, "a"))
	b := startServer(t, "B", dsn, filepath.Join(dir, "b"))
	preset := a.configure(up)
	db, err := pg.Open(t.Context(), dsn, []store.Migrations{workdata.Migrations()})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	items := workdata.New(db, workdata.Options{})
	ran := map[string]map[string]bool{"A": {}, "B": {}}
	for i := range 2 * perServer {
		s, name := a, "A"
		if i%2 == 1 {
			s, name = b, "B"
		}
		adm := s.newTree(preset, fmt.Sprintf("q%d", i))
		if end := s.follow(adm, "").toEnd(t); end[len(end)-1].Type != "RUN_FINISHED" {
			t.Fatalf("run %d ended with %s", i, end[len(end)-1].Raw)
		}
		ran[name][firstHolder(t, db, items, adm.Run)] = true
	}
	for name, holders := range ran {
		if len(holders) != 1 {
			t.Fatalf("runs admitted on %s ran under %d holders %v, want one", name, len(holders), holders)
		}
	}
	for h := range ran["A"] {
		if ran["B"][h] {
			t.Fatalf("runs admitted on A and on B both ran under %s", h)
		}
	}
}

// firstHolder is the holder of run's first run.attempt attempt, from
// work's attempt log, which the attempt's end writes once its stream ended.
func firstHolder(t *testing.T, db store.DB, items *workdata.Store, run string) string {
	t.Helper()
	var id string
	err := db.Read(t.Context(), func(_ context.Context, s store.Snapshot) error {
		return query.Of(s).QueryRow(`SELECT id FROM work_items WHERE kind = 'run.attempt' AND dedupe_key = ?`, run).Scan(&id)
	})
	if err != nil {
		t.Fatalf("run.attempt of %s: %v", run, err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		_, recs, err := items.Get(t.Context(), workapp.RefID(workdomain.ItemID(id)))
		if err != nil {
			t.Fatalf("run.attempt %s: %v", id, err)
		}
		if len(recs) > 0 {
			return string(recs[0].Holder)
		}
		if time.Now().After(deadline) {
			t.Fatalf("run.attempt %s has no ended attempt", id)
		}
	}
}

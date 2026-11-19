package pg_test

import (
	"context"
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/pg"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// TestSourceIsReadOnly: a Source on another program's database creates no
// table of the store's, writes nothing, and reads one snapshot per Read;
// a Read inside a Read is refused.
func TestSourceIsReadOnly(t *testing.T) {
	dsn := matrix.PGDatabase(t)
	owner := open(t, dsn)
	mustTx(t, owner, func(tx store.Tx) error {
		_, err := query.Of(tx).Exec(`CREATE TABLE old_rows (id bigint)`)
		if err == nil {
			_, err = query.Of(tx).Exec(`INSERT INTO old_rows VALUES (1), (2)`)
		}
		return err
	})
	src, err := pg.OpenSource(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	var n int64
	err = src.Read(t.Context(), func(ctx context.Context, s store.Snapshot) error {
		if err := query.Of(s).QueryRow(`SELECT count(*) FROM old_rows`).Scan(&n); err != nil {
			return err
		}
		if err := src.Read(ctx, func(context.Context, store.Snapshot) error { return nil }); !errors.Is(err, store.ErrNestedTx) {
			t.Errorf("nested Read: %v", err)
		}
		_, err := query.Of(s).Exec(`INSERT INTO old_rows VALUES (3)`)
		if err == nil {
			t.Error("a Source wrote")
		}
		return nil
	})
	if err != nil || n != 2 || src.Engine() != store.EnginePG {
		t.Fatalf("read %d, %v", n, err)
	}
	// The store's own tables are the owner's; a database never opened as a
	// store has none of them after a Source read it.
	fresh := matrix.PGDatabase(t)
	s2, err := pg.OpenSource(t.Context(), fresh)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	var tables int64
	if err := s2.Read(t.Context(), func(_ context.Context, s store.Snapshot) error {
		return query.Of(s).QueryRow(`SELECT count(*) FROM information_schema.tables WHERE table_schema = current_schema()`).Scan(&tables)
	}); err != nil || tables != 0 {
		t.Fatalf("a Source left %d tables, %v", tables, err)
	}
	if _, err := pg.OpenSource(t.Context(), "postgres://127.0.0.1:1/none?sslmode=disable&connect_timeout=1"); err == nil {
		t.Fatal("an unreachable database opened")
	}
}

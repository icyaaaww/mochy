package pg

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"

	"github.com/mochyai/mochy/internal/store"
)

// Isolate creates or attaches the schema named id and opens an instance
// whose search_path is only that schema, with its own pool, bus channel and
// migration lock. Any process attaches the same schema by the same id.
// cleanup closes it and drops the schema.
func (d *DB) Isolate(ctx context.Context, id store.IsolationID) (store.DB, func(), error) {
	if d.parent != nil {
		return nil, nil, store.ErrNestedIsolation
	}
	if err := id.Validate(); err != nil {
		return nil, nil, err
	}
	if string(id) == d.schema {
		return nil, nil, fmt.Errorf("%w: isolation id %q is the parent's own schema", store.ErrInvalidName, id)
	}
	schema := pgx.Identifier{string(id)}.Sanitize()
	if err := d.createSchema(ctx, string(id), schema); err != nil {
		return nil, nil, err
	}
	pc := d.pc.Copy()
	pc.RuntimeParams["search_path"] = schema
	iso, err := openInstance(ctx, pc, d.cfg, d.migs, d)
	if err != nil {
		return nil, nil, err
	}
	return iso, func() { d.drop(iso, schema) }, nil
}

// createSchema serializes concurrent creation of one schema, which could
// otherwise race on the catalog's unique index.
func (d *DB) createSchema(ctx context.Context, id, schema string) error {
	tx, err := d.pool.BeginTx(ctx, nil)
	if err != nil {
		return classify(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1)", lockKey(id)); err != nil {
		return classify(err)
	}
	if _, err := tx.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS "+schema); err != nil {
		return classify(err)
	}
	return classifyCommit(tx.Commit())
}

func (d *DB) drop(iso *DB, schema string) {
	if err := iso.Close(); err != nil {
		slog.Warn("store/pg: isolate close", "schema", schema, "err", err)
	}
	if _, err := d.pool.ExecContext(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE"); err != nil {
		slog.Warn("store/pg: isolate drop", "schema", schema, "err", err)
	}
}

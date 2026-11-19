// Package data reads the old system's PostgreSQL database read-only, in
// every shape its migrations left: a column added by a later release reads
// as the default that release added it with, so a database the backfills
// never ran on reads as one they did.
package data

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/mochyai/mochy/internal/legacy/app"
	"github.com/mochyai/mochy/internal/legacy/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// V0 implements app.V0 over a store.Source on the old database.
type V0 struct {
	src  store.Source
	cols map[string]bool // "table.column", and "table." for each table
}

var _ app.V0 = (*V0)(nil)

// Open reads which tables and columns the old database has.
func Open(ctx context.Context, src store.Source) (*V0, error) {
	v := &V0{src: src, cols: map[string]bool{}}
	err := v.read(ctx, func(q query.Q) error {
		rs, err := q.Query(`SELECT table_name, column_name FROM information_schema.columns WHERE table_schema = current_schema()`)
		if err != nil {
			return err
		}
		defer rs.Close()
		for rs.Next() {
			var t, c string
			if err := rs.Scan(&t, &c); err != nil {
				return err
			}
			v.cols[t+"."+c], v.cols[t+"."] = true, true
		}
		return rs.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("legacy: read the old schema: %w", err)
	}
	if !v.cols["messages."] || !v.cols["session_trees."] {
		return nil, fmt.Errorf("legacy: %w", errNotV0)
	}
	return v, nil
}

var errNotV0 = fmt.Errorf("the database has no session_trees and messages tables; is it the old system's?")

func (v *V0) read(ctx context.Context, fn func(q query.Q) error) error {
	return v.src.Read(ctx, func(_ context.Context, s store.Snapshot) error { return fn(query.Of(s)) })
}

// col is table.column as an expression, or def when the column came after
// this database's release.
func (v *V0) col(table, column, def string) string {
	if v.cols[table+"."+column] {
		return fmt.Sprintf("COALESCE(%s.%s, %s)", table, column, def)
	}
	return def
}

func (v *V0) has(table string) bool { return v.cols[table+"."] }

// rows runs stmt and scans each row with scan.
func (v *V0) rows(ctx context.Context, scan func(func(...any) error) error, stmt string, args ...any) error {
	return v.read(ctx, func(q query.Q) error {
		rs, err := q.Query(stmt, args...)
		if err != nil {
			return err
		}
		defer rs.Close()
		for rs.Next() {
			if err := scan(rs.Scan); err != nil {
				return err
			}
		}
		return rs.Err()
	})
}

func (v *V0) Users(ctx context.Context) ([]string, error) {
	parts := []string{fmt.Sprintf(`SELECT CASE WHEN user_id = '%s' THEN '' ELSE user_id END FROM session_trees`, domain.AnonymousUser)}
	for table, column := range map[string]string{"agents": "created_by", "providers": "user_id", "user_model_catalogs": "user_id",
		"user_preferences": "user_id", "usage_events": "user_id", "channel_credits": "user_id",
		"memory_stage1_outputs": "user_id", "conversation_import_receipts": "user_id"} {
		if v.cols[table+"."+column] {
			parts = append(parts, fmt.Sprintf("SELECT %s FROM %s", column, table))
		}
	}
	stmt := "SELECT DISTINCT u FROM ("
	for i, p := range parts {
		if i > 0 {
			stmt += " UNION "
		}
		stmt += p
	}
	var out []string
	err := v.rows(ctx, func(scan func(...any) error) error {
		var u string
		err := scan(&u)
		out = append(out, u)
		return err
	}, stmt+") AS x(u) ORDER BY u")
	return out, err
}

func (v *V0) MaxMessageID(ctx context.Context) (int64, error) {
	var n int64
	err := v.read(ctx, func(q query.Q) error { return q.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM messages`).Scan(&n) })
	return n, err
}

// stringList decodes a JSONB list of strings; NULL and null are nil.
func stringList(raw *string) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	var out []string
	return out, json.Unmarshal([]byte(*raw), &out)
}

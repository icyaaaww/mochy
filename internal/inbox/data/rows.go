package data

import (
	"encoding/json"
	"strings"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// scanner is a query.Row or query.Rows.
type scanner interface{ Scan(...any) error }

func jsonText(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

// nonNil stores a missing hash as the empty bytes the column holds.
func nonNil(b []byte) []byte {
	if b == nil {
		return []byte{}
	}
	return b
}

// nowSQL is the DB clock; ended_at is stamped with it, since a terminal
// transition carries no time of its own.
func nowSQL(e store.Engine) string {
	return query.Pick(e, "clock_timestamp()", "CAST(unixepoch('subsec') * 1000000 AS INTEGER)")
}

// inBranches is "col IN (?, ...)" with its arguments.
func inBranches(col string, bs []kernel.BranchID) (string, []any) {
	args := make([]any, len(bs))
	for i, b := range bs {
		args[i] = string(b)
	}
	return col + " IN (?" + strings.Repeat(", ?", len(bs)-1) + ")", args
}

// affected is the row count of an Exec.
func affected(res query.Result, err error) (int, error) {
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// collect scans every row of a query with scan.
func collect[T any](rows query.Rows, err error, scan func(scanner) (T, error)) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// purgeBatch bounds the rows one Purge call deletes from a table, so each
// call is a short Tx; a full batch means more may remain.
const purgeBatch = 500

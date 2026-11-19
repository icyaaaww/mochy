package data

import (
	"encoding/json"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// nowSQL is the DB realtime clock of one statement: clock_timestamp() on
// PG, not now(), so a long Tx still sees time pass.
func nowSQL(e store.Engine) string {
	return query.Pick(e, "clock_timestamp()", "CAST(unixepoch('subsec') * 1000000 AS INTEGER)")
}

// plusSQL is nowSQL plus the microseconds of the next argument.
func plusSQL(e store.Engine) string {
	return query.Pick(e,
		"(clock_timestamp() + CAST(? AS bigint) * interval '1 microsecond')",
		"(CAST(unixepoch('subsec') * 1000000 AS INTEGER) + ?)")
}

func micros(d time.Duration) int64 { return d.Microseconds() }

// keyInSQL tests col against the keys in the next argument, a JSON array.
// On PG it is = ANY(ARRAY(...)): the planner estimates a set-returning IN
// subquery at 100 rows and scans the whole table, while an array from an
// InitPlan is an index lookup.
func keyInSQL(e store.Engine, col string) string {
	return query.Pick(e,
		col+" = ANY(ARRAY(SELECT jsonb_array_elements_text(CAST(? AS jsonb))))",
		col+" IN (SELECT value FROM json_each(?))")
}

func jsonKeys(keys []string) string {
	b, _ := json.Marshal(keys) // a []string always marshals
	return string(b)
}

package load

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// DBStats are the pg_stat_database counters of one database.
type DBStats struct {
	Commits  int64 `json:"xact_commit"`
	Rollback int64 `json:"xact_rollback"`
	Inserted int64 `json:"tup_inserted"`
	Updated  int64 `json:"tup_updated"`
	Deleted  int64 `json:"tup_deleted"`
	Blocks   int64 `json:"blks"` // blks_hit + blks_read
}

// Sub is s - o, the counters of the time between two reads.
func (s DBStats) Sub(o DBStats) DBStats {
	return DBStats{s.Commits - o.Commits, s.Rollback - o.Rollback, s.Inserted - o.Inserted,
		s.Updated - o.Updated, s.Deleted - o.Deleted, s.Blocks - o.Blocks}
}

// dbStats reads the counters of the database dsn names through the admin
// connection. A backend reports its counters when it goes idle, at most
// once a second (PostgreSQL 15 and later), so a read sees work that ended
// more than a second ago.
func dbStats(ctx context.Context, admin, dsn string) (DBStats, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return DBStats{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		return DBStats{}, fmt.Errorf("load: connect admin: %w", err)
	}
	defer conn.Close(ctx)
	var s DBStats
	err = conn.QueryRow(ctx, `SELECT xact_commit, xact_rollback, tup_inserted, tup_updated, tup_deleted,
		blks_hit + blks_read FROM pg_stat_database WHERE datname = $1`, strings.TrimPrefix(u.Path, "/")).
		Scan(&s.Commits, &s.Rollback, &s.Inserted, &s.Updated, &s.Deleted, &s.Blocks)
	if err != nil {
		return DBStats{}, fmt.Errorf("load: pg_stat_database: %w", err)
	}
	return s, nil
}

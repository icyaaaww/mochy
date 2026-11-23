package data

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store/query"
)

const (
	defaultSnapshotCacheSize = 1024
	snapshotQueryChunk       = 500
)

// snapshotCache is a bounded, thread-safe, per-Store cache of immutable
// content-addressed ToolSnapshots. Because entries are keyed by canonical
// sha256 hash and rows in conv_tool_snapshots are never mutated or deleted,
// cached entries never go stale across processes.
type snapshotCache struct {
	mu    sync.RWMutex
	cap   int
	items map[string]wire.ToolSnapshot
	order []string
}

func newSnapshotCache(capacity int) *snapshotCache {
	if capacity <= 0 {
		capacity = defaultSnapshotCacheSize
	}
	return &snapshotCache{
		cap:   capacity,
		items: make(map[string]wire.ToolSnapshot, min(capacity, 64)),
	}
}

func (c *snapshotCache) has(hash string) bool {
	if c == nil || hash == "" {
		return false
	}
	c.mu.RLock()
	_, ok := c.items[hash]
	c.mu.RUnlock()
	return ok
}

func (c *snapshotCache) get(hashes []string) (found map[string]wire.ToolSnapshot, missing []string) {
	seen := make(map[string]struct{}, len(hashes))
	if c != nil {
		c.mu.RLock()
		defer c.mu.RUnlock()
	}
	for _, h := range hashes {
		if h == "" {
			continue
		}
		if _, dup := seen[h]; dup {
			continue
		}
		seen[h] = struct{}{}
		if c != nil {
			if s, ok := c.items[h]; ok {
				if found == nil {
					found = make(map[string]wire.ToolSnapshot, len(hashes))
				}
				found[h] = cloneSnapshot(s)
				continue
			}
		}
		missing = append(missing, h)
	}
	slices.Sort(missing)
	return found, missing
}

func (c *snapshotCache) put(snaps []wire.ToolSnapshot) {
	if c == nil || len(snaps) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range snaps {
		if s.Hash == "" {
			continue
		}
		if _, exists := c.items[s.Hash]; exists {
			continue
		}
		if len(c.items) >= c.cap && len(c.order) > 0 {
			evict := c.order[0]
			c.order = c.order[1:]
			delete(c.items, evict)
		}
		c.items[s.Hash] = cloneSnapshot(s)
		c.order = append(c.order, s.Hash)
	}
}

func cloneSnapshot(s wire.ToolSnapshot) wire.ToolSnapshot {
	if s.ParamsJSON != nil {
		s.ParamsJSON = json.RawMessage(bytes.Clone(s.ParamsJSON))
	}
	return s
}

// snapshots implements app.SnapshotRepo over conv_tool_snapshots with the
// Store's bounded immutable cache.
type snapshots struct{ *repos }

// Put writes every snapshot not already confirmed in this Store's cache using
// INSERT ... ON CONFLICT (hash) DO NOTHING, sorted by hash for deadlock-free
// PG concurrency, and populates the cache strictly via tx.OnCommit so rolled-back
// transactions never pollute it.
func (r snapshots) Put(_ context.Context, snaps []wire.ToolSnapshot, now time.Time) error {
	tx, err := r.writeTx()
	if err != nil {
		return err
	}
	if len(snaps) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(snaps))
	pending := make([]wire.ToolSnapshot, 0, len(snaps))
	for i, s := range snaps {
		if s.Hash == "" || s.Name == "" {
			return fmt.Errorf("conversation/sqlstore: tool snapshot %d missing hash or name", i)
		}
		if _, dup := seen[s.Hash]; dup {
			continue
		}
		seen[s.Hash] = struct{}{}
		if r.snaps.has(s.Hash) {
			continue
		}
		pending = append(pending, cloneSnapshot(s))
	}
	if len(pending) == 0 {
		return nil
	}
	slices.SortFunc(pending, func(a, b wire.ToolSnapshot) int {
		return cmp.Compare(a.Hash, b.Hash)
	})
	q := query.Of(tx)
	inserted := make([]wire.ToolSnapshot, 0, len(pending))
	for _, s := range pending {
		res, err := q.Exec(
			`INSERT INTO conv_tool_snapshots (hash, name, description, params_json, compat_version, created_at)
			 VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (hash) DO NOTHING`,
			s.Hash, s.Name, s.Desc, string(s.ParamsJSON), s.CompatVersion, now,
		)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n > 0 {
			inserted = append(inserted, s)
		}
	}
	if len(inserted) > 0 {
		cache := r.snaps
		tx.OnCommit(func() {
			cache.put(inserted)
		})
	}
	return nil
}

// Get returns all requested snapshots present in the cache or DB. Hashes already
// cached incur zero SQL; misses are fetched in batched IN queries on the bound
// snapshot. Inside a write Tx, cache population is deferred to tx.OnCommit so an
// aborted Tx cannot cache uncommitted rows it wrote itself.
func (r snapshots) Get(_ context.Context, hashes []string) (map[string]wire.ToolSnapshot, error) {
	if len(hashes) == 0 {
		return nil, nil
	}
	found, missing := r.snaps.get(hashes)
	if len(missing) == 0 {
		return found, nil
	}
	var fetched []wire.ToolSnapshot
	for start := 0; start < len(missing); start += snapshotQueryChunk {
		end := min(start+snapshotQueryChunk, len(missing))
		rows, err := r.queryChunk(missing[start:end])
		if err != nil {
			return nil, err
		}
		for _, s := range rows {
			if found == nil {
				found = make(map[string]wire.ToolSnapshot, len(hashes))
			}
			found[s.Hash] = cloneSnapshot(s)
			fetched = append(fetched, s)
		}
	}
	if len(fetched) > 0 {
		cache := r.snaps
		if r.tx != nil {
			r.tx.OnCommit(func() {
				cache.put(fetched)
			})
		} else {
			cache.put(fetched)
		}
	}
	return found, nil
}

func (r snapshots) queryChunk(chunk []string) ([]wire.ToolSnapshot, error) {
	args := make([]any, len(chunk))
	for i, h := range chunk {
		args[i] = h
	}
	stmt := `SELECT hash, name, description, params_json, compat_version FROM conv_tool_snapshots WHERE hash IN (?` +
		strings.Repeat(", ?", len(chunk)-1) + `)`
	rows, err := r.q.Query(stmt, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []wire.ToolSnapshot
	for rows.Next() {
		var s wire.ToolSnapshot
		var params string
		if err := rows.Scan(&s.Hash, &s.Name, &s.Desc, &params, &s.CompatVersion); err != nil {
			return nil, err
		}
		if params != "" {
			s.ParamsJSON = json.RawMessage(params)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

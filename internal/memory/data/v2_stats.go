package data

import (
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
)

// RecordCardRead records a successful card read idempotently by (run_id, call_id).
// Returns applied=true when this (run_id, call_id) was newly counted and false
// on duplicate replays. Concurrency-safe on PostgreSQL via ON CONFLICT DO NOTHING.
func (s *V2Store) RecordCardRead(o kernel.OwnerID, scopeID, relPath string, runID kernel.RunID, callID string, at time.Time) (bool, error) {
	if err := domain.ValidateRelPath(relPath); err != nil {
		return false, fmt.Errorf("memory: record card read %q: %w", relPath, err)
	}
	if runID == "" || callID == "" {
		return false, fmt.Errorf("memory: record card read: run_id and call_id are required")
	}
	sc := domain.NormalizeScopeID(scopeID)
	res, err := s.q().Exec(`INSERT INTO memory_card_read_dedup (owner, scope_id, run_id, call_id, rel_path, recorded_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (owner, scope_id, run_id, call_id) DO NOTHING`,
		string(o), sc, string(runID), callID, relPath, at)
	if err != nil {
		return false, wrap("dedup card read", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, wrap("dedup card read rows", err)
	}
	if n == 0 {
		return false, nil
	}
	if _, err := s.q().Exec(`INSERT INTO memory_card_stats
(owner, scope_id, rel_path, read_count, cited_count, frontpage_hidden, last_used_at, created_at)
VALUES (?, ?, ?, 1, 0, ?, ?, ?)
ON CONFLICT (owner, scope_id, rel_path) DO UPDATE SET
	read_count = memory_card_stats.read_count + 1,
	last_used_at = CASE
		WHEN memory_card_stats.last_used_at IS NULL OR excluded.last_used_at > memory_card_stats.last_used_at
		THEN excluded.last_used_at
		ELSE memory_card_stats.last_used_at
	END`,
		string(o), sc, relPath, false, at, at); err != nil {
		return false, wrap("increment card read count", err)
	}
	return true, nil
}

// RecordCardCitation atomically increments cited_count and advances last_used_at.
// When runID is non-empty, citations are deduplicated per (owner, scope_id,
// run_id, rel_path) by reusing memory_card_read_dedup with call_id="cite:"+relPath
// (the "cite:" namespace is disjoint from provider tool call IDs and shares the
// same 30-day pruning window, avoiding a separate dedup table) so PostRun
// retries never double-count.
func (s *V2Store) RecordCardCitation(o kernel.OwnerID, scopeID, relPath string, runID kernel.RunID, at time.Time) error {
	if err := domain.ValidateRelPath(relPath); err != nil {
		return fmt.Errorf("memory: record card citation %q: %w", relPath, err)
	}
	sc := domain.NormalizeScopeID(scopeID)
	if runID != "" {
		res, err := s.q().Exec(`INSERT INTO memory_card_read_dedup (owner, scope_id, run_id, call_id, rel_path, recorded_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (owner, scope_id, run_id, call_id) DO NOTHING`,
			string(o), sc, string(runID), "cite:"+relPath, relPath, at)
		if err != nil {
			return wrap("dedup card citation", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return wrap("dedup card citation rows", err)
		}
		if n == 0 {
			return nil
		}
	}
	_, err := s.q().Exec(`INSERT INTO memory_card_stats
(owner, scope_id, rel_path, read_count, cited_count, frontpage_hidden, last_used_at, created_at)
VALUES (?, ?, ?, 0, 1, ?, ?, ?)
ON CONFLICT (owner, scope_id, rel_path) DO UPDATE SET
	cited_count = memory_card_stats.cited_count + 1,
	last_used_at = CASE
		WHEN memory_card_stats.last_used_at IS NULL OR excluded.last_used_at > memory_card_stats.last_used_at
		THEN excluded.last_used_at
		ELSE memory_card_stats.last_used_at
	END`,
		string(o), sc, relPath, false, at, at)
	return wrap("increment card citation count", err)
}

// ListCardStats returns all card stats rows for (owner, scope_id) ordered by rel_path.
func (s *V2Store) ListCardStats(o kernel.OwnerID, scopeID string) ([]domain.CardStats, error) {
	sc := domain.NormalizeScopeID(scopeID)
	rows, err := s.q().Query(`SELECT rel_path, read_count, cited_count, frontpage_hidden, last_used_at, created_at
FROM memory_card_stats WHERE owner = ? AND scope_id = ? ORDER BY rel_path ASC`,
		string(o), sc)
	if err != nil {
		return nil, wrap("list card stats", err)
	}
	defer rows.Close()
	var out []domain.CardStats
	for rows.Next() {
		st := domain.CardStats{Owner: o, ScopeID: sc}
		if err := rows.Scan(&st.RelPath, &st.ReadCount, &st.CitedCount, &st.FrontpageHidden, &st.LastUsedAt, &st.CreatedAt); err != nil {
			return nil, wrap("scan card stats", err)
		}
		out = append(out, st)
	}
	return out, wrap("list card stats", rows.Err())
}

// PruneReadDedup deletes card read deduplication records older than before.
func (s *V2Store) PruneReadDedup(o kernel.OwnerID, scopeID string, before time.Time) (int64, error) {
	sc := domain.NormalizeScopeID(scopeID)
	res, err := s.q().Exec(
		`DELETE FROM memory_card_read_dedup WHERE owner = ? AND scope_id = ? AND recorded_at < ?`,
		string(o), sc, before,
	)
	if err != nil {
		return 0, wrap("prune read dedup", err)
	}
	n, err := res.RowsAffected()
	return n, wrap("prune read dedup rows", err)
}

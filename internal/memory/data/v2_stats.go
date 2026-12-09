package data

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
)

// TouchCardUsed monotonically advances memory_card_stats.last_used_at for
// (owner, scope_id, rel_path). On insert, created_at is seeded with createdAt
// and retired columns rely on their schema defaults.
func (s *V2Store) TouchCardUsed(o kernel.OwnerID, scopeID, relPath string, usedAt, createdAt time.Time) error {
	if err := domain.ValidateRelPath(relPath); err != nil {
		return fmt.Errorf("memory: touch card used %q: %w", relPath, err)
	}
	sc := domain.NormalizeScopeID(scopeID)
	_, err := s.q().Exec(`INSERT INTO memory_card_stats
(owner, scope_id, rel_path, last_used_at, created_at)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT (owner, scope_id, rel_path) DO UPDATE SET
	last_used_at = CASE
		WHEN memory_card_stats.last_used_at IS NULL OR excluded.last_used_at > memory_card_stats.last_used_at
		THEN excluded.last_used_at
		ELSE memory_card_stats.last_used_at
	END`,
		string(o), sc, relPath, usedAt, createdAt)
	return wrap("touch card last_used_at", err)
}

const statsBatchChunk = 100

// SeedCardCreatedAt batch-inserts missing memory_card_stats rows with grounded
// created_at timestamps and NULL last_used_at without touching existing rows.
func (s *V2Store) SeedCardCreatedAt(o kernel.OwnerID, scopeID string, seeds map[string]time.Time) error {
	if len(seeds) == 0 {
		return nil
	}
	sc := domain.NormalizeScopeID(scopeID)
	paths := slices.Sorted(maps.Keys(seeds))
	for _, relPath := range paths {
		if err := domain.ValidateRelPath(relPath); err != nil {
			return fmt.Errorf("memory: seed card created_at %q: %w", relPath, err)
		}
	}
	for i := 0; i < len(paths); i += statsBatchChunk {
		chunk := paths[i:min(i+statsBatchChunk, len(paths))]
		var b strings.Builder
		b.WriteString(`INSERT INTO memory_card_stats (owner, scope_id, rel_path, last_used_at, created_at) VALUES `)
		args := make([]any, 0, len(chunk)*4)
		for j, relPath := range chunk {
			if j > 0 {
				b.WriteString(", ")
			}
			b.WriteString("(?, ?, ?, NULL, ?)")
			args = append(args, string(o), sc, relPath, seeds[relPath])
		}
		b.WriteString(` ON CONFLICT (owner, scope_id, rel_path) DO NOTHING`)
		if _, err := s.q().Exec(b.String(), args...); err != nil {
			return wrap("seed card created_at", err)
		}
	}
	return nil
}

// DeleteCardStatsForPaths deletes memory_card_stats rows only for the
// specified rel_paths within (owner, scope_id).
func (s *V2Store) DeleteCardStatsForPaths(o kernel.OwnerID, scopeID string, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	sc := domain.NormalizeScopeID(scopeID)
	sorted := slices.Clone(paths)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	for i := 0; i < len(sorted); i += statsBatchChunk {
		chunk := sorted[i:min(i+statsBatchChunk, len(sorted))]
		args := make([]any, 0, len(chunk)+2)
		args = append(args, string(o), sc)
		for _, p := range chunk {
			args = append(args, p)
		}
		stmt := `DELETE FROM memory_card_stats WHERE owner = ? AND scope_id = ? AND rel_path IN (` +
			strings.Repeat("?,", len(chunk)-1) + `?)`
		if _, err := s.q().Exec(stmt, args...); err != nil {
			return wrap("delete card stats path", err)
		}
	}
	return nil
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

// SettingsEnabled reports whether memory is currently enabled for o in
// memory_settings (default true when absent, matching domain.NewSettings).
func (s *V2Store) SettingsEnabled(_ context.Context, o kernel.OwnerID) (bool, error) {
	var enabled bool
	err := s.q().QueryRow(`SELECT enabled FROM memory_settings WHERE owner = ?`, string(o)).Scan(&enabled)
	if errors.Is(err, store.ErrNotFound) {
		return domain.NewSettings(o).Enabled(), nil
	}
	return enabled, wrap("read memory_settings enabled", err)
}

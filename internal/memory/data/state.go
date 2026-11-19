package data

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// state implements app.StateRepo inside one Tx. Each statement is one of
// upstream's state queries, translated to portable SQL with its semantics
// kept and keyed by owner.
type state struct {
	tx     store.Tx
	engine store.Engine
}

var _ app.StateRepo = state{}

func (r state) q() query.Q { return query.Of(r.tx) }

func wrap(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("memory: %s: %w", what, err)
}

// LockUser seeds and locks the owner's progress row: the owner's writes run
// one at a time, as upstream's begin_immediate runs them on its own
// database. SQLite has one writer.
func (r state) LockUser(o kernel.OwnerID) error {
	if _, err := r.q().Exec(`INSERT INTO memory_consolidation_progress (owner) VALUES (?) ON CONFLICT DO NOTHING`, string(o)); err != nil {
		return wrap("seed progress", err)
	}
	var one int64
	err := r.q().QueryRow(`SELECT 1 FROM memory_consolidation_progress WHERE owner = ?`+query.Pick(r.engine, " FOR UPDATE", ""), string(o)).Scan(&one)
	return wrap("lock owner", err)
}

// progress reads one column of the owner's progress row, zero without one.
func (r state) progress(o kernel.OwnerID, col string) (int64, error) {
	var v int64
	err := r.q().QueryRow(`SELECT `+col+` FROM memory_consolidation_progress WHERE owner = ?`, string(o)).Scan(&v)
	if errors.Is(err, store.ErrNotFound) {
		return 0, nil
	}
	return v, wrap("read progress", err)
}

func (r state) Epoch(o kernel.OwnerID) (int64, error)     { return r.progress(o, "epoch") }
func (r state) NotBefore(o kernel.OwnerID) (int64, error) { return r.progress(o, "phase2_not_before") }
func (r state) MaxThreadCount(o kernel.OwnerID) (int, error) {
	n, err := r.progress(o, "max_thread_count")
	return int(n), err
}

func (r state) Watermark(o kernel.OwnerID, thread string) (int64, bool, error) {
	var w int64
	err := r.q().QueryRow(`SELECT watermark FROM memory_stage1_progress WHERE thread_id = ? AND owner = ?`, thread, string(o)).Scan(&w)
	if errors.Is(err, store.ErrNotFound) {
		return 0, false, nil
	}
	return w, err == nil, wrap("read watermark", err)
}

// noNUL stores model text that may carry NUL, which PostgreSQL text
// refuses, with U+FFFD.
func noNUL(s string) string { return strings.ReplaceAll(s, "\x00", "�") }

// CompleteStage1 commits a successful stage-1 job: its output, or for a nil
// out the removal of the session's earlier output, and the watermark.
func (r state) CompleteStage1(o kernel.OwnerID, thread string, watermark int64, out *domain.Stage1Result, now int64) error {
	var err error
	if out == nil {
		_, err = r.q().Exec(`DELETE FROM memory_stage1_outputs WHERE thread_id = ? AND owner = ?`, thread, string(o))
	} else {
		_, err = r.q().Exec(`INSERT INTO memory_stage1_outputs (thread_id, source_updated_at, raw_memory, rollout_summary, rollout_slug, generated_at, owner)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (owner, thread_id) DO UPDATE SET
    source_updated_at = excluded.source_updated_at,
    raw_memory = excluded.raw_memory,
    rollout_summary = excluded.rollout_summary,
    rollout_slug = excluded.rollout_slug,
    generated_at = excluded.generated_at
WHERE excluded.source_updated_at >= memory_stage1_outputs.source_updated_at`,
			thread, watermark, "", noNUL(out.Summary), noNUL(out.Slug), now, string(o))
	}
	if err != nil {
		return wrap("write stage-1 output", err)
	}
	return r.MarkStage1(o, thread, watermark)
}

// MarkStage1 records that a stage-1 job of thread ended at watermark; the
// recorded watermark never goes back.
func (r state) MarkStage1(o kernel.OwnerID, thread string, watermark int64) error {
	_, err := r.q().Exec(`INSERT INTO memory_stage1_progress (thread_id, watermark, owner) VALUES (?, ?, ?)
ON CONFLICT (owner, thread_id) DO UPDATE SET
    watermark = CASE WHEN excluded.watermark > memory_stage1_progress.watermark THEN excluded.watermark ELSE memory_stage1_progress.watermark END`,
		thread, watermark, string(o))
	return wrap("mark stage 1", err)
}

// CompletePhase2 commits a consolidation: the selection marks of the keys
// it consolidated, the readiness count (the largest selection so far) and
// the pacing before the next one.
func (r state) CompletePhase2(o kernel.OwnerID, selected []domain.Stage1Key, cooldown time.Duration, now int64) error {
	if _, err := r.q().Exec(`UPDATE memory_stage1_outputs SET selected_for_phase2 = 0, selected_for_phase2_source_updated_at = NULL
WHERE (selected_for_phase2 != 0 OR selected_for_phase2_source_updated_at IS NOT NULL) AND owner = ?`, string(o)); err != nil {
		return wrap("clear selection", err)
	}
	for _, k := range selected {
		if _, err := r.q().Exec(`UPDATE memory_stage1_outputs SET selected_for_phase2 = 1, selected_for_phase2_source_updated_at = ?
WHERE thread_id = ? AND source_updated_at = ? AND owner = ?`, k.SourceUpdatedAt, k.ThreadID, k.SourceUpdatedAt, string(o)); err != nil {
			return wrap("mark selection", err)
		}
	}
	n := int64(len(selected))
	if _, err := r.q().Exec(`UPDATE memory_consolidation_progress SET max_thread_count = CASE WHEN max_thread_count > ? THEN max_thread_count ELSE ? END WHERE owner = ?`,
		n, n, string(o)); err != nil {
		return wrap("count consolidation", err)
	}
	return r.DelayPhase2(o, cooldown, now)
}

// DelayPhase2 keeps the next consolidation from running for d.
func (r state) DelayPhase2(o kernel.OwnerID, d time.Duration, now int64) error {
	_, err := r.q().Exec(`UPDATE memory_consolidation_progress SET phase2_not_before = ? WHERE owner = ?`, now+int64(d/time.Second), string(o))
	return wrap("pace consolidation", err)
}

func (r state) Selected(o kernel.OwnerID, thread string) (bool, error) {
	var sel int64
	err := r.q().QueryRow(`SELECT selected_for_phase2 FROM memory_stage1_outputs WHERE thread_id = ? AND owner = ?`, thread, string(o)).Scan(&sel)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return sel != 0, wrap("read selection", err)
}

func (r state) SelectKeys(o kernel.OwnerID, cutoff int64, limit, offset int) ([]domain.Stage1Key, error) {
	rows, err := r.q().Query(`SELECT so.thread_id, so.source_updated_at
FROM memory_stage1_outputs AS so
WHERE (length(trim(so.raw_memory)) > 0 OR length(trim(so.rollout_summary)) > 0)
  AND ((so.last_usage IS NOT NULL AND so.last_usage >= ?) OR (so.last_usage IS NULL AND so.source_updated_at >= ?))
  AND so.owner = ?
ORDER BY COALESCE(so.usage_count, 0) DESC, COALESCE(so.last_usage, so.source_updated_at) DESC, so.source_updated_at DESC, so.thread_id DESC
LIMIT ? OFFSET ?`, cutoff, cutoff, string(o), int64(limit), int64(offset))
	if err != nil {
		return nil, wrap("select outputs", err)
	}
	defer rows.Close()
	var out []domain.Stage1Key
	for rows.Next() {
		var k domain.Stage1Key
		if err := rows.Scan(&k.ThreadID, &k.SourceUpdatedAt); err != nil {
			return nil, wrap("select outputs", err)
		}
		out = append(out, k)
	}
	return out, wrap("select outputs", rows.Err())
}

func (r state) Output(o kernel.OwnerID, k domain.Stage1Key) (domain.Stage1Output, bool, error) {
	out := domain.Stage1Output{ThreadID: k.ThreadID, SourceUpdatedAt: k.SourceUpdatedAt}
	var slug *string
	err := r.q().QueryRow(`SELECT rollout_summary, rollout_slug, generated_at FROM memory_stage1_outputs
WHERE thread_id = ? AND source_updated_at = ? AND owner = ?`, k.ThreadID, k.SourceUpdatedAt, string(o)).Scan(&out.Summary, &slug, &out.GeneratedAt)
	if errors.Is(err, store.ErrNotFound) {
		return out, false, nil
	}
	if slug != nil {
		out.Slug = *slug
	}
	return out, err == nil, wrap("read output", err)
}

// Prune removes at most limit outputs unused since cutoff and not part of
// the last consolidation, the oldest first.
func (r state) Prune(o kernel.OwnerID, cutoff int64, limit int) (int64, error) {
	if limit <= 0 {
		return 0, nil
	}
	res, err := r.q().Exec(`DELETE FROM memory_stage1_outputs
WHERE owner = ? AND thread_id IN (
    SELECT thread_id FROM memory_stage1_outputs
    WHERE selected_for_phase2 = 0 AND COALESCE(last_usage, source_updated_at) < ? AND owner = ?
    ORDER BY COALESCE(last_usage, source_updated_at) ASC, source_updated_at ASC, thread_id ASC
    LIMIT ?)`, string(o), cutoff, string(o), int64(limit))
	if err != nil {
		return 0, wrap("prune outputs", err)
	}
	return res.RowsAffected()
}

func (r state) RecordUsage(o kernel.OwnerID, threads []string, now int64) error {
	for _, id := range threads {
		if _, err := r.q().Exec(`UPDATE memory_stage1_outputs SET usage_count = COALESCE(usage_count, 0) + 1, last_usage = ? WHERE thread_id = ? AND owner = ?`,
			now, id, string(o)); err != nil {
			return wrap("record usage", err)
		}
	}
	return nil
}

// Clear removes the owner's outputs, watermarks, readiness count, pacing
// and baseline, and advances the epoch, so every source can be learned
// again at once and work queued before it ends without writing.
func (r state) Clear(o kernel.OwnerID) error {
	for _, q := range []string{
		`UPDATE memory_consolidation_progress SET max_thread_count = 0, phase2_not_before = 0, baseline = NULL, epoch = epoch + 1 WHERE owner = ?`,
		`DELETE FROM memory_stage1_outputs WHERE owner = ?`,
		`DELETE FROM memory_stage1_progress WHERE owner = ?`,
	} {
		if _, err := r.q().Exec(q, string(o)); err != nil {
			return wrap("clear state", err)
		}
	}
	return nil
}

func (r state) Baseline(o kernel.OwnerID) (map[string][]byte, error) {
	var raw *string
	err := r.q().QueryRow(`SELECT baseline FROM memory_consolidation_progress WHERE owner = ?`, string(o)).Scan(&raw)
	if errors.Is(err, store.ErrNotFound) || err == nil && raw == nil {
		return nil, nil
	}
	if err != nil {
		return nil, wrap("read baseline", err)
	}
	files := map[string][]byte{}
	return files, wrap("decode baseline", json.Unmarshal([]byte(*raw), &files))
}

// SaveBaseline stores the files as JSON, whose encoding of bytes is ASCII,
// so any content survives both engines' text columns.
func (r state) SaveBaseline(o kernel.OwnerID, files map[string][]byte) error {
	b, err := json.Marshal(files)
	if err != nil {
		return wrap("encode baseline", err)
	}
	_, err = r.q().Exec(`UPDATE memory_consolidation_progress SET baseline = ? WHERE owner = ?`, string(b), string(o))
	return wrap("save baseline", err)
}

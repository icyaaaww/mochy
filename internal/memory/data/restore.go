package data

import (
	"sort"

	"github.com/mochyai/mochy/internal/memory/app"
)

// Restore inserts the rows of s as they were kept, after LockUser seeded
// the progress row.
func (r state) Restore(s app.RestoredState) error {
	o := string(s.Owner)
	for _, t := range s.Threads {
		c, err := contextJSON(t.Context)
		if err != nil {
			return err
		}
		if _, err := r.q().Exec(`INSERT INTO memory_threads (`+threadCols+`) VALUES (?, ?, ?, ?, ?, ?)`,
			o, string(t.Branch), t.Source, t.Mode, t.Delegate, c); err != nil {
			return wrap("restore thread", err)
		}
	}
	for _, x := range s.Outputs {
		if _, err := r.q().Exec(`INSERT INTO memory_stage1_outputs (owner, thread_id, source_updated_at, raw_memory, rollout_summary,
	rollout_slug, generated_at, usage_count, last_usage, selected_for_phase2, selected_for_phase2_source_updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, o, x.ThreadID, x.SourceUpdatedAt, noNUL(x.RawMemory), noNUL(x.Summary),
			x.Slug, x.GeneratedAt, x.UsageCount, x.LastUsage, x.Selected, x.SelectedSourceUpdatedAt); err != nil {
			return wrap("restore stage-1 output", err)
		}
	}
	threads := make([]string, 0, len(s.Watermarks))
	for t := range s.Watermarks {
		threads = append(threads, t)
	}
	sort.Strings(threads)
	for _, t := range threads {
		if err := r.markStage1(s.Owner, t, s.Watermarks[t]); err != nil {
			return err
		}
	}
	_, err := r.q().Exec(`UPDATE memory_consolidation_progress SET max_thread_count = ?, phase2_not_before = ? WHERE owner = ?`,
		s.MaxThreadCount, s.NotBefore, o)
	return wrap("restore consolidation progress", err)
}

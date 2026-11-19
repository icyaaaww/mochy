package data

import (
	"context"
	"encoding/json"

	"github.com/mochyai/mochy/internal/legacy/app"
)

func (v *V0) Usage(ctx context.Context, user string) ([]app.UsageEvent, error) {
	if !v.has("usage_events") {
		return nil, nil
	}
	var out []app.UsageEvent
	err := v.rows(ctx, func(scan func(...any) error) error {
		var e app.UsageEvent
		err := scan(&e.ID, &e.UserName, &e.Model, &e.Source, &e.Provider, &e.Prompt, &e.Completion, &e.Cached, &e.CacheWrite,
			&e.Total, &e.Success, &e.Agent, &e.CreatedAt)
		out = append(out, e)
		return err
	}, `SELECT usage_events.id, `+v.col("usage_events", "user_name", "''")+`, usage_events.model, usage_events.source,
	COALESCE(usage_events.provider_id, ''), usage_events.prompt_tokens, usage_events.completion_tokens, usage_events.cached_tokens, `+
		v.col("usage_events", "cache_write_tokens", "0")+`, usage_events.total_tokens, usage_events.success,
	COALESCE(usage_events.agent_name, ''), usage_events.created_at
FROM usage_events WHERE usage_events.user_id = ? ORDER BY usage_events.id`, user)
	return out, err
}

func (v *V0) Credits(ctx context.Context, user string) ([]app.Credit, error) {
	if !v.has("channel_credits") {
		return nil, nil
	}
	var out []app.Credit
	err := v.rows(ctx, func(scan func(...any) error) error {
		var c app.Credit
		err := scan(&c.Provider, &c.Balance)
		out = append(out, c)
		return err
	}, `SELECT provider_id, balance FROM channel_credits WHERE user_id = ? ORDER BY provider_id`, user)
	return out, err
}

func (v *V0) Memory(ctx context.Context, user string) (app.MemoryRows, error) {
	m := app.MemoryRows{Watermarks: map[string]int64{}}
	if !v.has("memory_stage1_outputs") {
		return m, nil
	}
	err := v.rows(ctx, func(scan func(...any) error) error {
		var o app.Stage1Output
		err := scan(&o.ThreadID, &o.SourceUpdatedAt, &o.RawMemory, &o.Summary, &o.Slug, &o.GeneratedAt, &o.UsageCount,
			&o.LastUsage, &o.Selected, &o.SelectedSourceUpdatedAt)
		m.Outputs = append(m.Outputs, o)
		return err
	}, `SELECT thread_id, source_updated_at, raw_memory, rollout_summary, rollout_slug, generated_at, usage_count, last_usage,
	selected_for_phase2, selected_for_phase2_source_updated_at FROM memory_stage1_outputs WHERE user_id = ? ORDER BY thread_id`, user)
	if err != nil {
		return m, err
	}
	err = v.rows(ctx, func(scan func(...any) error) error {
		var t string
		var w int64
		err := scan(&t, &w)
		m.Watermarks[t] = w
		return err
	}, `SELECT thread_id, watermark FROM memory_stage1_progress WHERE user_id = ?`, user)
	if err != nil {
		return m, err
	}
	err = v.rows(ctx, func(scan func(...any) error) error {
		return scan(&m.MaxThreadCount, &m.NotBefore)
	}, `SELECT max_thread_count, phase2_not_before FROM memory_consolidation_progress WHERE user_id = ?`, user)
	return m, err
}

func (v *V0) Receipts(ctx context.Context, user string) ([]app.Receipt, error) {
	if !v.has("conversation_import_receipts") {
		return nil, nil
	}
	var out []app.Receipt
	err := v.rows(ctx, func(scan func(...any) error) error {
		var r app.Receipt
		var ids string
		if err := scan(&r.Source, &r.Key, &r.Hash, &r.Tree, &r.Session, &ids); err != nil {
			return err
		}
		out = append(out, r)
		return json.Unmarshal([]byte(ids), &out[len(out)-1].MessageIDs)
	}, `SELECT source, idempotency_key, payload_hash, tree_id, session_id, message_ids::text
FROM conversation_import_receipts WHERE user_id = ? ORDER BY id`, user)
	return out, err
}

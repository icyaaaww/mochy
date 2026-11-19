package data

import (
	"cmp"
	"context"
	"fmt"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/usage/domain"
	"slices"
)

type rollups struct{ q query.Q }

// The counter columns shared by the three view tables, in the order of
// counterArgs.
const counterCols = `n_open, n_interrupted, n_completed, n_failed, n_cancelled,
	input, cached_input, cache_write, output, reasoning`

// counterSet adds the excluded row to the stored row of table, column by
// column, naming the stored side explicitly.
func counterSet(table string) string {
	set := ""
	for i, c := range []string{"n_open", "n_interrupted", "n_completed", "n_failed", "n_cancelled",
		"input", "cached_input", "cache_write", "output", "reasoning"} {
		if i > 0 {
			set += ", "
		}
		set += c + " = " + table + "." + c + " + excluded." + c
	}
	return set
}

var upsertSQL = map[domain.View]string{
	domain.ViewOwnerHourly: `INSERT INTO usage_owner_hourly (owner, hour, catalog_model_id, channel_id, ` + counterCols + `)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (owner, hour, catalog_model_id, channel_id) DO UPDATE SET ` + counterSet("usage_owner_hourly"),
	domain.ViewTree: `INSERT INTO usage_tree (owner, tree_id, catalog_model_id, ` + counterCols + `)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (owner, tree_id, catalog_model_id) DO UPDATE SET ` + counterSet("usage_tree"),
	domain.ViewRun: `INSERT INTO usage_run (owner, run_id, scope, parent_run_id, ` + counterCols + `)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (owner, run_id, scope) DO UPDATE SET ` + counterSet("usage_run"),
}

// Apply merges ds by key, drops keys that net to zero, and upserts the rest
// in key order, so concurrent Txs lock view rows in one global order.
func (r rollups) Apply(_ context.Context, ds []domain.RollupDelta) error {
	merged := map[domain.RollupKey]domain.RollupDelta{}
	for _, d := range ds {
		k := d.Key
		k.Hour = k.Hour.UTC()
		m := merged[k]
		merged[k] = domain.RollupDelta{Key: k, Counts: m.Counts.Add(d.Counts), Tokens: m.Tokens.Add(d.Tokens)}
	}
	keys := make([]domain.RollupKey, 0, len(merged))
	for k, d := range merged {
		if d.Counts != (domain.Counts{}) || d.Tokens != (domain.Tokens{}) {
			keys = append(keys, k)
		}
	}
	slices.SortFunc(keys, compareKeys)
	for _, k := range keys {
		if err := r.upsert(merged[k]); err != nil {
			return err
		}
	}
	return nil
}

func (r rollups) upsert(d domain.RollupDelta) error {
	k := d.Key
	var keyArgs []any
	switch k.View {
	case domain.ViewOwnerHourly:
		keyArgs = []any{string(k.Owner), k.Hour, k.CatalogModelID, k.ChannelID}
	case domain.ViewTree:
		keyArgs = []any{string(k.Owner), string(k.TreeID), k.CatalogModelID}
	case domain.ViewRun:
		keyArgs = []any{string(k.Owner), string(k.RunID), string(k.Scope), string(k.ParentRunID)}
	default:
		panic(fmt.Sprintf("usage: rollup key of unknown view %q", k.View)) // RollupKeys makes only these
	}
	c, t := d.Counts, d.Tokens
	args := append(keyArgs, c.Open, c.Interrupted, c.Completed, c.Failed, c.Cancelled,
		t.Input, t.CachedInput, t.CacheWrite, t.Output, t.Reasoning)
	if _, err := r.q.Exec(upsertSQL[k.View], args...); err != nil {
		return fmt.Errorf("usage: apply %s rollup: %w", k.View, err)
	}
	return nil
}

func compareKeys(a, b domain.RollupKey) int {
	return cmp.Or(
		cmp.Compare(a.View, b.View),
		cmp.Compare(a.Owner, b.Owner),
		a.Hour.Compare(b.Hour),
		cmp.Compare(a.CatalogModelID, b.CatalogModelID),
		cmp.Compare(a.ChannelID, b.ChannelID),
		cmp.Compare(a.TreeID, b.TreeID),
		cmp.Compare(a.RunID, b.RunID),
		cmp.Compare(a.Scope, b.Scope),
	)
}

package app

import (
	"iter"
	"maps"
	"slices"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/domain"
	"github.com/mochyai/mochy/internal/store/query"
)

// logs implements store.Logs on the owner's tables.
type logs struct {
	repo LogRepo
}

func (l logs) Create(st store.Tx, table, key, fenceKey string, evs []store.Event) (kernel.Seq, error) {
	t := txOf(st)
	s, rows := domain.CreateStream(key, fenceKey, evs)
	created, err := l.repo.CreateHead(t, table, key, fenceKey, s.Head)
	if err != nil {
		return 0, err
	}
	if !created {
		return 0, store.ErrStreamExists
	}
	if len(rows) > 0 {
		if err := l.repo.Insert(t, table, rows); err != nil {
			return 0, err
		}
	}
	return s.Head, nil
}

// Append judges every item on its own: a rejected item writes nothing and
// leaves the Tx usable. A hard error fails every item and the Tx, since
// part of the call may already be written. One item costs the statements
// the single append always did: heads read, head CAS, insert.
func (l logs) Append(st store.Tx, table string, items []store.AppendItem) []store.AppendResult {
	t := txOf(st)
	res, err := l.append(t, table, items)
	if err != nil {
		t.abort(err)
		res = make([]store.AppendResult, len(items))
		for i := range res {
			res[i].Err = err
		}
	}
	return res
}

func (l logs) append(t *tx, table string, items []store.AppendItem) ([]store.AppendResult, error) {
	if len(items) == 0 {
		return nil, nil
	}
	heads, err := l.repo.Heads(t, table, sortedSet(items, func(it store.AppendItem) string { return it.Key }))
	if err != nil {
		return nil, err
	}
	b := domain.SplitBatch(heads, t.fenceSet(heads), items)
	if len(b.Advances) == 0 {
		return b.Results, nil
	}
	moved, err := l.repo.Advance(t, table, b.Advances)
	if err != nil {
		return nil, err
	}
	// A head that did not move lost its CAS to a concurrent writer.
	for i, it := range items {
		if b.Results[i].Err == nil && !moved[it.Key] {
			b.Results[i] = store.AppendResult{Err: store.ErrSeqConflict}
		}
	}
	rows := slices.DeleteFunc(b.Rows, func(r domain.KeyedEvent) bool { return !moved[r.Key] })
	if len(rows) == 0 {
		return b.Results, nil
	}
	if err := l.repo.Insert(t, table, rows); err != nil {
		return nil, err
	}
	if t.fencedWrite == nil {
		for _, a := range b.Advances {
			if fk := heads[a.Key].FenceKey; moved[a.Key] && fk != "" && t.declared[fk] {
				t.fencedWrite = &fencedHead{table: table, key: a.Key, from: a.From}
				break
			}
		}
	}
	return b.Results, nil
}

// sortedSet returns the distinct keys of xs in order, so row locks are
// always taken in the same order.
func sortedSet[T any](xs []T, key func(T) string) []string {
	set := make(map[string]bool, len(xs))
	for _, x := range xs {
		set[key(x)] = true
	}
	return slices.Sorted(maps.Keys(set))
}

func (l logs) Head(h store.Snapshot, table, key string) (kernel.Seq, string, error) {
	heads, err := l.repo.Heads(query.Of(h), table, []string{key})
	if err != nil {
		return 0, "", err
	}
	s, ok := heads[key]
	if !ok {
		return 0, "", store.ErrNotFound
	}
	return s.Head, s.FenceKey, nil
}

func (l logs) Range(h store.Snapshot, table, key string, after, upTo kernel.Seq) iter.Seq2[store.Record, error] {
	return l.repo.Range(query.Of(h), table, key, after, upTo)
}

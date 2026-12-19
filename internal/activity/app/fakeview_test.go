package app

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// ListView over the fake's committed state.

func (s *fakeStore) view(o kernel.OwnerID, t kernel.TreeID) domain.TreeView {
	v := domain.TreeView{Tree: t, Version: s.version(o, t), Items: []domain.ListItem{}}
	for _, b := range slices.Sorted(maps.Keys(s.entries)) {
		e := s.entries[b]
		if e.Owner != o || e.Tree != t || !e.Listed {
			continue
		}
		rc := domain.NewReadReceipt(o, b)
		if r, ok := s.receipts[receiptKey{o, b}]; ok {
			rc, _ = domain.RestoreReadReceipt(r.snap)
		}
		v.Items = append(v.Items, domain.NewListItem(e, rc))
	}
	slices.SortFunc(v.Items, domain.CompareItems)
	return v
}

func (s *fakeStore) read(call string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, call)
	return s.readErr
}

func (s *fakeStore) All(_ context.Context, o kernel.OwnerID) (domain.Snapshot, error) {
	if err := s.read("all"); err != nil {
		return domain.Snapshot{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var snap domain.Snapshot
	for k := range s.trees {
		if v := s.view(o, k.t); k.o == o && len(v.Items) > 0 {
			snap.Trees = append(snap.Trees, v)
		}
	}
	domain.SortTrees(snap.Trees)
	return snap, nil
}

func (s *fakeStore) Page(_ context.Context, o kernel.OwnerID, after *domain.TreeCursor, limit int) (domain.Snapshot, error) {
	if err := s.read("page"); err != nil {
		return domain.Snapshot{}, err
	}
	if limit <= 0 {
		return domain.Snapshot{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	type keyed struct {
		v domain.TreeView
		k domain.TreeCursor
	}
	var all []keyed
	for k := range s.trees {
		if k.o != o {
			continue
		}
		v := s.view(o, k.t)
		if len(v.Items) == 0 {
			continue
		}
		tk := treeKeyOf(v)
		if after != nil && compareTreeCursors(tk, *after) <= 0 {
			continue
		}
		all = append(all, keyed{v: v, k: tk})
	}
	slices.SortFunc(all, func(a, b keyed) int { return compareTreeCursors(a.k, b.k) })
	var next *domain.TreeCursor
	if len(all) > limit {
		c := all[limit-1].k
		next = &c
		all = all[:limit]
	}
	out := make([]domain.TreeView, len(all))
	for i, a := range all {
		out[i] = a.v
	}
	return domain.Snapshot{Trees: out, NextCursor: next}, nil
}

func treeKeyOf(v domain.TreeView) domain.TreeCursor {
	k := domain.TreeCursor{Tree: v.Tree}
	for i, it := range v.Items {
		if it.Pinned {
			k.Pinned = true
		}
		at := it.LastActivityAt.UTC()
		if i == 0 || at.After(k.LastActivityAt) {
			k.LastActivityAt = at
		}
	}
	return k
}

func compareTreeCursors(a, b domain.TreeCursor) int {
	if a.Pinned != b.Pinned {
		if a.Pinned {
			return -1
		}
		return 1
	}
	if !a.LastActivityAt.Equal(b.LastActivityAt) {
		if a.LastActivityAt.After(b.LastActivityAt) {
			return -1
		}
		return 1
	}
	return cmp.Compare(b.Tree, a.Tree)
}

func (s *fakeStore) Trees(_ context.Context, o kernel.OwnerID, ts []kernel.TreeID) ([]domain.TreeView, error) {
	if err := s.read("trees"); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.TreeView
	for _, t := range ts {
		if _, ok := s.trees[treeKey{o, t}]; ok {
			out = append(out, s.view(o, t))
		}
	}
	return out, nil
}

func (s *fakeStore) Stamps(_ context.Context, o kernel.OwnerID) ([]domain.TreeStamp, error) {
	if err := s.read("stamps"); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.TreeStamp
	for k, v := range s.trees {
		if k.o == o {
			out = append(out, domain.TreeStamp{Tree: k.t, Version: v})
		}
	}
	return out, nil
}

func (s *fakeStore) Search(_ context.Context, o kernel.OwnerID, q string, limit int) ([]domain.ListItem, error) {
	if limit <= 0 {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	q = strings.ToLower(q)
	var out []domain.ListItem
	for k := range s.trees {
		if k.o != o {
			continue
		}
		for _, it := range s.view(o, k.t).Items {
			prevMatch := slices.ContainsFunc(it.PreviousTitles, func(pt string) bool {
				return strings.Contains(strings.ToLower(pt), q)
			})
			if strings.Contains(strings.ToLower(it.Title), q) ||
				strings.Contains(strings.ToLower(it.Preview.Text), q) ||
				strings.Contains(strings.ToLower(it.LineTitle), q) ||
				prevMatch {
				out = append(out, it)
			}
		}
	}
	slices.SortFunc(out, domain.CompareItems)
	return out[:min(limit, len(out))], nil
}

// FeedSubscriber: tests send on s.sigs; the channel is never closed here,
// so the stream ends through ctx.
func (s *fakeStore) Subscribe(_ context.Context, _ kernel.OwnerID) <-chan Signal {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "subscribe")
	return s.sigs
}

// count is how many times call ran.
func (s *fakeStore) count(call string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.calls {
		if c == call {
			n++
		}
	}
	return n
}

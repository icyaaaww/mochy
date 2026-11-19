package app

import (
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
	s.mu.Lock()
	defer s.mu.Unlock()
	q = strings.ToLower(q)
	var out []domain.ListItem
	for k := range s.trees {
		if k.o != o {
			continue
		}
		for _, it := range s.view(o, k.t).Items {
			if strings.Contains(strings.ToLower(it.Title), q) || strings.Contains(strings.ToLower(it.Preview.Text), q) {
				out = append(out, it)
			}
		}
	}
	// The SQL read orders by branch before it cuts at limit, so which rows a
	// small limit keeps must not depend on map order.
	slices.SortFunc(out, func(a, b domain.ListItem) int { return strings.Compare(string(a.Branch), string(b.Branch)) })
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

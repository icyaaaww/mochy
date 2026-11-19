package app

import (
	"context"
	"maps"
	"slices"

	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// wake is a gathered burst: the trees named, or a Resync.
type wake struct {
	trees  map[kernel.TreeID]bool
	resync bool
}

func (w *wake) add(sig Signal) {
	switch sig.Kind {
	case SignalResync:
		w.resync = true
	case SignalChanged:
		for _, t := range sig.Trees {
			w.trees[t] = true
		}
	}
}

// run is the feed's reader: subscribe, then read the snapshot, so a wake
// during the read is queued, not lost; then one read per burst of wakes.
// A failed read ends the feed and closes its clients.
func (s *FollowFeed) run(ctx context.Context, o kernel.OwnerID, f *ownerFeed) {
	sigs := s.subs.Subscribe(ctx, o)
	ok := s.first(ctx, f)
	for ok {
		select {
		case <-ctx.Done():
			return
		case sig, open := <-sigs:
			if !open {
				s.fail(f)
				return
			}
			if sig.Kind == SignalPref {
				s.broadcast(f, Frame{PrefChanged: &domain.PrefChanged{Owner: o, Topic: sig.Topic}})
				continue
			}
			w := wake{trees: map[kernel.TreeID]bool{}}
			w.add(sig)
			if !s.gather(ctx, sigs, f, &w) {
				s.fail(f)
				return
			}
			if w.resync {
				s.broadcast(f, prefAll(o))
			}
			ok = s.reread(ctx, f, w)
		}
	}
}

// gather waits the coalescing window for more wakes, forwarding prefs as
// they come; it is false when the subscription closed.
func (s *FollowFeed) gather(ctx context.Context, sigs <-chan Signal, f *ownerFeed, w *wake) bool {
	t := s.clock.NewTimer(s.coalesce)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return true
		case <-t.C():
			return true
		case sig, open := <-sigs:
			switch {
			case !open:
				return false
			case sig.Kind == SignalPref:
				s.broadcast(f, Frame{PrefChanged: &domain.PrefChanged{Owner: f.owner, Topic: sig.Topic}})
			default:
				w.add(sig)
			}
		}
	}
}

// first reads the snapshot and greets the clients waiting for it. The
// feed has seen exactly the snapshot's trees: a tree with no listed entry
// is read on its next wake or Resync.
func (s *FollowFeed) first(ctx context.Context, f *ownerFeed) bool {
	snap, err := s.view.All(ctx, f.owner)
	if err != nil {
		s.fail(f)
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return false
	}
	f.seen = map[kernel.TreeID]kernel.Seq{}
	for _, t := range snap.Trees {
		f.seen[t.Tree] = t.Version
	}
	f.latest = &snap
	for ch := range f.clients {
		s.greet(f, ch)
	}
	return true
}

// reread reads the woken trees, or on Resync every tree whose version
// moved and every seen tree that is gone, and sends what changed. ok is
// false when the read failed and the feed ended.
func (s *FollowFeed) reread(ctx context.Context, f *ownerFeed, w wake) bool {
	s.mu.Lock()
	seen := maps.Clone(f.seen)
	s.mu.Unlock()
	names := slices.Sorted(maps.Keys(w.trees))
	if w.resync {
		stamps, err := s.view.Stamps(ctx, f.owner)
		if err != nil {
			s.fail(f)
			return false
		}
		changed, removed := domain.Diff(seen, stamps)
		names = slices.Compact(slices.Sorted(slices.Values(append(changed, removed...))))
	}
	if len(names) == 0 {
		return true
	}
	views, err := s.view.Trees(ctx, f.owner, names)
	if err != nil {
		s.fail(f)
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return false
	}
	if out := f.fold(names, views); len(out) > 0 {
		s.send(f, Frame{Trees: out})
	}
	return true
}

// fold records the trees read for names into the feed and returns the
// ones to send: a tree at a version the feed has seen is not resent; a
// tree with no listed entry is sent only when the list held it; a seen
// tree that is gone is sent Deleted, one version past what the feed sent,
// since a client takes only a newer version of a tree. Callers hold mu.
func (f *ownerFeed) fold(names []kernel.TreeID, views []domain.TreeView) []domain.TreeView {
	read := make(map[kernel.TreeID]domain.TreeView, len(views))
	for _, v := range views {
		read[v.Tree] = v
	}
	var out []domain.TreeView
	for _, t := range names {
		v, ok := read[t]
		old, seen := f.seen[t]
		switch {
		case !ok && seen:
			delete(f.seen, t)
			out = append(out, domain.TreeView{Tree: t, Version: old + 1, Deleted: true, Items: []domain.ListItem{}})
		case !ok, seen && old == v.Version:
		default:
			f.seen[t] = v.Version
			if f.put(v) || len(v.Items) > 0 {
				out = append(out, v)
			}
		}
	}
	for _, v := range out {
		if v.Deleted {
			f.put(domain.TreeView{Tree: v.Tree})
		}
	}
	return out
}

// put replaces tree v in the latest snapshot, dropping it when it lists
// nothing; it reports whether the snapshot held the tree before.
func (f *ownerFeed) put(v domain.TreeView) bool {
	trees := f.latest.Trees
	i := slices.IndexFunc(trees, func(t domain.TreeView) bool { return t.Tree == v.Tree })
	had := i >= 0
	if had {
		trees = slices.Delete(slices.Clone(trees), i, i+1)
	}
	if len(v.Items) > 0 && !v.Deleted {
		trees = append(slices.Clone(trees), v)
		domain.SortTrees(trees)
	}
	f.latest = &domain.Snapshot{Trees: trees}
	return had
}

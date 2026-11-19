package data

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// Subscribe turns the tree and pref Hints of owner o into Signals. One
// signal waits at a time; later ones merge into it: Changed ones into one
// set of trees, equal prefs collapse, and any other mix becomes Resync. The channel closes when ctx ends or
// the store subscription does. activity/app's FollowFeed calls it once per
// owner, so every client of an owner shares this subscription.
func (s *Store) Subscribe(ctx context.Context, o kernel.OwnerID) <-chan app.Signal {
	hints := s.db.Hints().Subscribe(ctx, TreeTopic, domain.PrefTopic)
	out := make(chan app.Signal)
	go func() {
		defer close(out)
		var (
			next app.Signal
			has  bool
		)
		for {
			send := out
			if !has {
				send = nil
			}
			select {
			case <-ctx.Done():
				return
			case h, ok := <-hints:
				if !ok {
					return
				}
				if sig, mine := signalOf(h, o); mine {
					next, has = merge(next, has, sig), true
				}
			case send <- next:
				has = false
			}
		}
	}()
	return out
}

func signalOf(h store.Hint, o kernel.OwnerID) (app.Signal, bool) {
	switch {
	case h.IsResync():
		return app.Signal{Kind: app.SignalResync}, true
	case h.Topic == TreeTopic:
		var th treeHint
		ok := json.Unmarshal(h.Payload, &th) == nil && th.Owner == o
		return app.Signal{Kind: app.SignalChanged, Trees: []kernel.TreeID{th.Tree}}, ok
	case h.Topic == domain.PrefTopic:
		ph, err := domain.DecodePrefHint(h.Payload)
		return app.Signal{Kind: app.SignalPref, Topic: ph.Topic}, err == nil && ph.Owner == o
	}
	return app.Signal{}, false
}

func merge(cur app.Signal, has bool, sig app.Signal) app.Signal {
	switch {
	case !has:
		return sig
	case cur.Kind == app.SignalChanged && sig.Kind == app.SignalChanged:
		for _, t := range sig.Trees {
			if !slices.Contains(cur.Trees, t) {
				cur.Trees = append(cur.Trees, t)
			}
		}
		return cur
	case cur.Kind == app.SignalPref && sig.Kind == app.SignalPref && cur.Topic == sig.Topic:
		return cur
	}
	return app.Signal{Kind: app.SignalResync}
}

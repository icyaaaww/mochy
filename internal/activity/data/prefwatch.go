package data

import (
	"context"
	"slices"

	"github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// PrefWatch turns the account-pref-changed hints of the preference owners
// named in Topics into per-owner wakes; a hint of any other topic is not
// forwarded.
type PrefWatch struct {
	Hints  store.Hints
	Topics []string
}

// Watch yields after a hint of one of Topics for owner, and after a resync
// (hints may have been lost), merging wakes the reader has not taken yet.
// It closes when ctx ends.
func (w PrefWatch) Watch(ctx context.Context, owner kernel.OwnerID) <-chan struct{} {
	hints := w.Hints.Subscribe(ctx, domain.PrefTopic)
	out := make(chan struct{}, 1)
	go func() {
		defer close(out)
		for h := range hints {
			if !w.wakes(h, owner) {
				continue
			}
			select {
			case out <- struct{}{}:
			default:
			}
		}
	}()
	return out
}

func (w PrefWatch) wakes(h store.Hint, owner kernel.OwnerID) bool {
	sig, mine := signalOf(h, owner)
	return mine && (sig.Kind == app.SignalResync || sig.Kind == app.SignalPref && slices.Contains(w.Topics, sig.Topic))
}

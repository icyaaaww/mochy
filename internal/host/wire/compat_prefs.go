package wire

import (
	"context"

	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	capturedata "github.com/mochyai/mochy/internal/capture/data"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
	memoryapp "github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	modelsql "github.com/mochyai/mochy/internal/model/data/sql"
	"github.com/mochyai/mochy/internal/store"
)

// compatPrefs are the owners of the old preferences: memory's settings
// alone (extraction is not wired), capture's consent, and the watch over
// their hints.
func (s *stack) compatPrefs() kit.Prefs {
	return kit.Prefs{
		Memory:  memoryapp.NewSettingsService(s.DB, memorydata.Binder(s.DB)),
		Consent: s.Capture.Consent,
		Watch:   PrefWatch{Hints: s.DB.Hints()}.Watch,
		Tx:      s.DB,
	}
}

// prefOwners are the pref hint topics of the three switches; the old
// frontend knows no other, so any other topic (identity, agent) is not
// forwarded.
var prefOwners = map[string]bool{memorydata.HintTopic: true, capturedata.HintTopic: true, modelsql.HintTopic: true}

// PrefWatch turns the account-pref-changed hints into per-owner wakes.
type PrefWatch struct{ Hints store.Hints }

// Watch yields after a hint of one of the three switches for owner, and
// after a resync (hints may have been lost), merging wakes the reader has
// not taken yet. It closes when ctx ends.
func (w PrefWatch) Watch(ctx context.Context, owner kernel.OwnerID) <-chan struct{} {
	hints := w.Hints.Subscribe(ctx, actdomain.PrefTopic)
	out := make(chan struct{}, 1)
	go func() {
		defer close(out)
		for h := range hints {
			if !forOwner(h, owner) {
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

func forOwner(h store.Hint, owner kernel.OwnerID) bool {
	if h.Topic == store.ResyncTopic {
		return true
	}
	if h.Topic != actdomain.PrefTopic {
		return false
	}
	ph, err := actdomain.DecodePrefHint(h.Payload)
	return err == nil && ph.Owner == owner && prefOwners[ph.Topic]
}

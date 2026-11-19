package app

import (
	"context"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/usage/domain"
)

// Restore writes records another system kept, each with the rollups it
// counts toward as if it had begun and ended here, and balances as they
// stood. It charges nothing: a restored balance already holds what its
// records took.
type Restore struct {
	tx   Transactor
	bind Binder
}

func NewRestore(t Transactor, b Binder) *Restore { return &Restore{tx: t, bind: b} }

// RestoredBalance is an owner's balance on a metered channel.
type RestoredBalance struct {
	Owner   kernel.OwnerID
	Channel string
	Micro   int64
}

// Do writes rs and bs in one Tx. A record already stored is ErrExists.
func (u *Restore) Do(ctx context.Context, rs []domain.Snapshot, bs []RestoredBalance) error {
	recs := make([]*domain.UsageRecord, len(rs))
	for i, s := range rs {
		rec, err := domain.Restore(s)
		if err != nil {
			return err
		}
		recs[i] = rec
	}
	return inTx(ctx, u.tx, u.bind, func(ctx context.Context, r Repos) error {
		var ds []domain.RollupDelta
		for i, rec := range recs {
			if err := r.Records().Insert(ctx, rec); err != nil {
				return err
			}
			s := rs[i]
			ds = append(ds, domain.RollupDeltas(domain.Transition{To: domain.State{Status: s.Status, Usage: s.Usage},
				Attribution: s.Attribution, StartedAt: s.StartedAt})...)
		}
		if len(ds) > 0 {
			if err := r.Rollups().Apply(ctx, ds); err != nil {
				return err
			}
		}
		for _, b := range bs {
			if _, err := r.Balances().Admit(ctx, b.Owner, b.Channel, b.Micro); err != nil {
				return err
			}
		}
		return nil
	})
}

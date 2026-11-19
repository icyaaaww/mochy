package app

import (
	"context"

	"github.com/mochyai/mochy/internal/kernel"
)

// Balance reads an owner's balance on a metered channel the way the
// owner's first request there would: the first read grants it.
type Balance struct {
	tx   Transactor
	bind Binder
}

func NewBalance(t Transactor, b Binder) *Balance { return &Balance{tx: t, bind: b} }

// Do returns the balance in micro-credits; grant is the channel's grant in
// micro-credits.
func (b *Balance) Do(ctx context.Context, owner kernel.OwnerID, channel string, grant int64) (int64, error) {
	var out int64
	err := inTx(ctx, b.tx, b.bind, func(ctx context.Context, r Repos) error {
		var err error
		out, err = r.Balances().Admit(ctx, owner, channel, grant)
		return err
	})
	return out, err
}

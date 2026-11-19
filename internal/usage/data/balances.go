package data

import (
	"context"
	"fmt"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store/query"
)

type balances struct{ q query.Q }

// Admit is one round trip that writes the grant on first use and otherwise
// rewrites the row unchanged, so it returns the row either way and holds
// its lock: two concurrent first uses cannot both miss it.
func (b balances) Admit(_ context.Context, owner kernel.OwnerID, channel string, grant int64) (int64, error) {
	var balance int64
	err := b.q.QueryRow(`INSERT INTO usage_balances (owner, channel_id, balance) VALUES (?, ?, ?)
		ON CONFLICT (owner, channel_id) DO UPDATE SET balance = usage_balances.balance
		RETURNING balance`, string(owner), channel, grant).Scan(&balance)
	if err != nil {
		return 0, fmt.Errorf("usage: balance %s/%s: %w", owner, channel, err)
	}
	return balance, nil
}

func (b balances) Charge(_ context.Context, owner kernel.OwnerID, channel string, micro int64) error {
	if _, err := b.q.Exec(`UPDATE usage_balances SET balance = balance - ? WHERE owner = ? AND channel_id = ?`,
		micro, string(owner), channel); err != nil {
		return fmt.Errorf("usage: charge %s/%s: %w", owner, channel, err)
	}
	return nil
}

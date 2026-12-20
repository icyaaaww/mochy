package data

import (
	"context"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// ProviderStateRepo persists the single-row daemon binding per sandbox
// provider to prevent split-brain across distinct container daemons.
type ProviderStateRepo struct {
	db store.DB
}

// NewProviderStateRepo constructs a ProviderStateRepo backed by db.
func NewProviderStateRepo(db store.DB) *ProviderStateRepo {
	return &ProviderStateRepo{db: db}
}

// BindOrCheck atomically binds provider to daemonID on first connect or
// verifies that the already-bound daemon ID matches daemonID.
func (r *ProviderStateRepo) BindOrCheck(ctx context.Context, provider, daemonID string, now time.Time) (string, error) {
	var stored string
	err := r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		got, err := r.BindOrCheckIn(tx, provider, daemonID, now)
		if err != nil {
			// Return the stored daemon ID alongside mismatch errors via OnCommit
			// is skipped on error, so caller reads err directly.
			return err
		}
		tx.OnCommit(func() { stored = got })
		return nil
	})
	return stored, err
}

// BindOrCheckIn performs atomic ON CONFLICT DO NOTHING binding + read-back
// verification inside an existing transaction.
func (r *ProviderStateRepo) BindOrCheckIn(tx store.Tx, provider, daemonID string, now time.Time) (string, error) {
	if provider == "" || daemonID == "" {
		return "", fmt.Errorf("environment: provider_state requires non-empty provider and daemon_id")
	}
	q := query.Of(tx)
	if _, err := q.Exec(
		`INSERT INTO environment_provider_state (provider, daemon_id, updated_at) VALUES (?, ?, ?) ON CONFLICT (provider) DO NOTHING`,
		provider, daemonID, now.UTC(),
	); err != nil {
		return "", fmt.Errorf("environment: bind provider state %s: %w", provider, err)
	}
	var stored string
	if err := q.QueryRow(
		`SELECT daemon_id FROM environment_provider_state WHERE provider = ?`,
		provider,
	).Scan(&stored); err != nil {
		return "", fmt.Errorf("environment: verify provider state %s: %w", provider, err)
	}
	if stored != daemonID {
		return stored, fmt.Errorf("%w: provider %s bound to %s, got %s", domain.ErrProviderDaemonMismatch, provider, stored, daemonID)
	}
	return stored, nil
}

// Get reads the daemon ID currently bound to provider, or store.ErrNotFound.
func (r *ProviderStateRepo) Get(ctx context.Context, provider string) (string, error) {
	var stored string
	err := r.db.Read(ctx, func(_ context.Context, h store.Snapshot) error {
		var err error
		stored, err = r.GetIn(h, provider)
		return err
	})
	return stored, err
}

// GetIn reads the daemon ID currently bound to provider on snapshot h.
func (r *ProviderStateRepo) GetIn(h store.Snapshot, provider string) (string, error) {
	var stored string
	err := query.Of(h).QueryRow(
		`SELECT daemon_id FROM environment_provider_state WHERE provider = ?`,
		provider,
	).Scan(&stored)
	if err != nil {
		return "", fmt.Errorf("environment: get provider state %s: %w", provider, err)
	}
	return stored, nil
}

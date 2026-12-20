package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// AdoptDescription adopts one pre-existing sandbox container into
// environment_worlds as a protected persistent personal world without a
// dedicated volume (volume_name = ” so it is never auto-reclaimed or rebuilt
// destructively), and backfills environment_branches.focus_world_id when
// BackfillBranch is wired. It never touches other contexts' tables.
func (l *Lifecycle) AdoptDescription(ctx context.Context, d execenv.Description) (domain.World, error) {
	if d.Ref.Handle == "" {
		return domain.World{}, fmt.Errorf("%w: empty handle for adoption", domain.ErrInvalidWorld)
	}
	key := string(d.Key)
	if key == "" {
		key = "legacy/" + d.Ref.Handle
	}
	if existing, err := l.worlds.GetByKey(ctx, l.plan.Provider, key); err == nil {
		return existing, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return domain.World{}, err
	}

	now := l.clock.Now()
	created := d.Created
	if created.IsZero() {
		created = now
	}
	var stoppedAt time.Time
	if d.State != "" && d.State != "running" {
		stoppedAt = now
	}
	w := domain.World{
		ID:             "w_leg_" + randomHex(10),
		Owner:          d.Owner,
		Provider:       l.plan.Provider,
		WorldKey:       key,
		Handle:         d.Ref.Handle,
		Trust:          domain.TrustPersonal,
		BoundaryID:     "",
		Persistent:     true,
		IsDefault:      false,
		CapabilityTier: domain.TierStandard,
		Profile:        domain.ProfileDefault,
		NetworkMode:    d.Network,
		Image:          d.Image,
		HomeDir:        d.WorkDir,
		VolumeName:     "", // legacy overlay: forbids auto-reclaim and destructive spec upgrades
		LegacyNoVolume: true,
		LastActiveAt:   now,
		StoppedAt:      stoppedAt,
		CreatedAt:      created,
		UpdatedAt:      now,
	}

	var adopted domain.World
	err := l.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		row, _, err := l.worlds.CreateOrGetIn(tx, w)
		if err != nil {
			return err
		}
		if l.backfillBranch != nil && d.Key != "" {
			if _, err := l.backfillBranch(tx, string(d.Key), row.ID); err != nil {
				return err
			}
		}
		tx.OnCommit(func() { adopted = row })
		return nil
	})
	return adopted, err
}

// AdoptLegacyForOwner discovers and adopts all pre-existing labeled containers
// belonging to owner. Returns how many worlds were ensured in storage.
func (l *Lifecycle) AdoptLegacyForOwner(ctx context.Context, owner kernel.OwnerID) (int, error) {
	if l.inv == nil {
		return 0, nil
	}
	descs, err := l.inv.Owned(ctx, owner)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, d := range descs {
		if _, err := l.AdoptDescription(ctx, d); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// AdoptLegacyAll discovers and adopts all pre-existing labeled containers
// across all owners before monitor backfill and periodic sweep run.
func (l *Lifecycle) AdoptLegacyAll(ctx context.Context) (int, error) {
	if l.provider == nil || l.inv == nil {
		return 0, nil
	}
	refs, err := l.provider.List(ctx, "")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, ref := range refs {
		desc, err := l.inv.Describe(ctx, ref)
		if err != nil {
			if errors.Is(err, execenv.ErrNotFound) {
				continue
			}
			return n, err
		}
		if desc.Owner == "" {
			continue
		}
		if _, err := l.AdoptDescription(ctx, desc); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// adoptByKey checks if the sandbox inventory already holds a legacy container
// with world key key for owner and adopts it before creating a new world row.
func (l *Lifecycle) adoptByKey(ctx context.Context, owner kernel.OwnerID, key string) (domain.World, bool, error) {
	if l.inv == nil || owner == "" || key == "" {
		return domain.World{}, false, nil
	}
	descs, err := l.inv.Owned(ctx, owner)
	if err != nil {
		return domain.World{}, false, err
	}
	for _, d := range descs {
		if string(d.Key) == key {
			w, err := l.AdoptDescription(ctx, d)
			if err != nil {
				return domain.World{}, false, err
			}
			return w, true, nil
		}
	}
	return domain.World{}, false, nil
}

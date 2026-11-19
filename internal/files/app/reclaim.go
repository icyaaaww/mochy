package app

import (
	"context"
	"errors"
	"time"

	"github.com/mochyai/mochy/internal/blob"
	"github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// ReclaimObject runs one files.reclaim item: CAS the object to Expired if
// it just expired, delete its blob, then its row. Every step is safe to
// repeat, so a crashed run is simply run again.
type ReclaimObject struct {
	tx    txRepos
	blobs Blobs
	clock Clock
	cfg   Config
}

func NewReclaimObject(t Transactor, bind Binder, b Blobs, c Clock, cfg Config) *ReclaimObject {
	return &ReclaimObject{tx: txRepos{t, bind}, blobs: b, clock: c, cfg: cfg}
}

// Do returns a zero time when the item is done, else when to run it again.
func (u *ReclaimObject) Do(ctx context.Context, owner kernel.OwnerID, id domain.ObjectID, stage Stage) (time.Time, error) {
	var o domain.Object
	var v Version
	var act domain.ReclaimAction
	err := u.tx.do(ctx, func(s Store) (err error) {
		o, v, err = s.Object(owner, id)
		if errors.Is(err, domain.ErrNotFound) {
			act = domain.ReclaimAction{Kind: domain.Keep}
			return nil
		}
		if err != nil {
			return err
		}
		// A released object belongs to its released item, which waits out
		// ReadGrace; the pending item leaves it alone.
		if stage == StagePending && o.State() == domain.Released {
			act = domain.ReclaimAction{Kind: domain.Keep}
			return nil
		}
		act = o.ReclaimStep(u.clock.Now())
		if act.Kind != domain.PersistExpired {
			return nil
		}
		if err := s.Apply(Changes{Objects: []ObjectWrite{{Obj: o, Expected: v}}}); err != nil {
			return err
		}
		v++
		return nil
	})
	if err != nil {
		return time.Time{}, err
	}
	// A named attachment may have a staging copy, also after its commit
	// froze the bytes at the final key: it goes once the signed PUT is spent.
	if stage == StagePending && o.Use() == domain.UseAttachment && !o.Target().IsRoot() {
		cleanup := o.ExpiresAt().Add(u.cfg.policy.UploadGrace)
		if u.clock.Now().Before(cleanup) {
			return cleanup, nil
		}
		if err := u.blobs.Delete(ctx, blob.StagingKey(o.Key())); err != nil {
			return time.Time{}, err
		}
	}
	switch act.Kind {
	case domain.Keep:
		return time.Time{}, nil
	case domain.RetryAt:
		return act.At.Add(u.cfg.policy.UploadGrace), nil
	}
	if err := u.blobs.Delete(ctx, o.Key()); err != nil {
		return time.Time{}, err
	}
	err = u.tx.do(ctx, func(s Store) error {
		return s.Apply(Changes{DropObjects: []ObjectRef{{Owner: owner, ID: id, Expected: v}}})
	})
	return time.Time{}, err
}

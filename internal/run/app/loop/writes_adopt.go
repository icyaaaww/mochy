package loop

import (
	"context"
	"errors"
	"fmt"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// AdoptExecs starts each call's tool execution under the run's root, takes
// its exec-key lease and opens its stream as a child of the root attempt.
// A call this gen already adopted returns its lease unchanged. One lease
// held elsewhere rolls the whole call back with ErrLeaseHeld.
func (c *Writes) AdoptExecs(ctx context.Context, w Write, starts []ExecStart) (map[kernel.ExecID]kernel.LeaseRef, error) {
	// A durable lease without its OnCommit registration would block the
	// stop itself when it tries to close outstanding calls.
	var leases map[kernel.ExecID]kernel.LeaseRef
	err := c.commit(ctx, w, false, func(ctx context.Context, r *roundTx) error {
		taken := make(map[kernel.ExecID]kernel.LeaseRef, len(starts))
		parent, err := c.root(w)
		if err != nil {
			return err
		}
		u := c.s.Exec.Unit(r.tx)
		for _, s := range starts {
			lease, ok, err := c.held(r.tx, parent, s.Exec)
			if err != nil {
				return err
			}
			if ok {
				taken[s.Exec] = lease
				continue
			}
			lease, err = c.adopt(ctx, u, w, s)
			if errors.Is(err, store.ErrLeaseHeld) {
				return fmt.Errorf("%w: exec %s: %w", ErrLeaseHeld, s.Exec, err)
			}
			if err != nil {
				return err
			}
			if _, err := c.s.Exec.OpenAttemptIn(ctx, u, s.Exec, lease, 0, false, parent, ""); err != nil {
				return err
			}
			taken[s.Exec] = lease
		}
		r.tx.OnCommit(func() { leases = taken })
		return nil
	}, store.ConfirmCommit())
	if err != nil {
		return nil, err
	}
	return leases, nil
}

// adopt starts exec unless it exists and returns its exec-key lease: the
// one Start acquired, else a fresh Acquire.
func (c *Writes) adopt(ctx context.Context, u execapp.Unit, w Write, s ExecStart) (kernel.LeaseRef, error) {
	exec := s.Exec
	_, err := c.s.Exec.GetIn(ctx, u, exec)
	if errors.Is(err, execapp.ErrNotFound) {
		_, lease, err := c.s.Exec.StartIn(ctx, u, execapp.StartCmd{ID: exec, Kind: execdomain.KindTool,
			Parent: w.Exec, Delivery: execdomain.Foreground, Owner: w.Owner, Branch: w.Branch, RootRun: w.RootRun,
			Label: execdomain.Label{Tool: s.Name, Call: s.Call}})
		if err != nil {
			return kernel.LeaseRef{}, err
		}
		if lease != nil {
			return *lease, nil
		}
	} else if err != nil {
		return kernel.LeaseRef{}, err
	}
	return c.s.Exec.AcquireExecIn(u, exec)
}

// held is the lease of exec's attempt adopted under parent in this gen,
// so AdoptExecs repeated in one gen returns it unchanged. An attempt whose
// lease has lapsed is not held.
func (c *Writes) held(tx store.Tx, parent *execapp.Attempt, exec kernel.ExecID) (kernel.LeaseRef, bool, error) {
	a, ok := parent.Child(exec)
	if !ok {
		return kernel.LeaseRef{}, false, nil
	}
	err := c.s.Leases.Check(tx, a.Lease())
	if errors.Is(err, store.ErrLeaseLost) {
		return kernel.LeaseRef{}, false, nil
	}
	if err != nil {
		return kernel.LeaseRef{}, false, err
	}
	return a.Lease(), true, nil
}

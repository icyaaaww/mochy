package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/domain"
)

// nonceTTL bounds how long a daemon may take to answer its challenge.
const nonceTTL = 30 * time.Second

// Challenge returns a fresh nonce for one connection and the version range
// this process speaks; the nonce lives in the connection's memory only
// (D-machine-app-5).
func (s *Service) Challenge() (domain.Nonce, domain.Supported, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return domain.Nonce{}, domain.Supported{}, err
	}
	return domain.Nonce{Value: b, ExpiresAt: s.clock.Now().Add(nonceTTL)}, s.support, nil
}

// Connect admits a daemon connection and makes this process its holder by
// taking the holder key with Steal(), Held for as long as the connection
// stays in the table. t comes from the entry, never from the peer. hello
// must carry the version the daemon chose from the Challenge range. The
// connection is subscribed to its machine topic before the key is taken,
// so every hint after the entry's first scan reaches it. After Connect the
// entry calls Reconcile and DispatchQueued and runs KeepHolding.
func (s *Service) Connect(ctx context.Context, c Conn, t domain.Transport, n domain.Nonce, hello domain.HelloFrame, sig []byte) (domain.Epoch, error) {
	v, err := domain.Negotiate(hello.Version, s.support)
	if err != nil {
		return 0, err
	}
	if v != hello.Version {
		return 0, fmt.Errorf("%w: hello %d.%d not in range", domain.ErrProtocolUnsupported, hello.Version.Major, hello.Version.Minor)
	}
	bg := context.WithoutCancel(ctx)
	wake, unsubscribe := s.wake.Subscribe(bg, MachineTopic(hello.Machine))
	held, release := s.holds.Hold(bg, domain.LeaseKey(hello.Machine))
	done := func() { unsubscribe(); release() }
	epoch, err := s.connect(ctx, t, n, hello, sig)
	if err != nil {
		done()
		return 0, err
	}
	if old := s.conns.put(hello.Machine, epoch, c, held, wake, done); old != nil {
		_ = old.Close(CloseSuperseded)
	}
	return epoch, nil
}

// Reconcile compares the calls a daemon that connected at epoch reports
// (HelloFrame.Open) with the server's: a call dispatched under an earlier
// epoch that the daemon no longer has ends Lost at once, and one the daemon
// still has that the server ended or never knew is dropped on the daemon,
// which stops it; one cancelled while the daemon was away gets its cancel.
// The entry calls it once the connection takes frames; a
// failure leaves those calls to settle by their deadlines.
func (s *Service) Reconcile(ctx context.Context, id kernel.MachineID, epoch domain.Epoch, open []domain.CallID) error {
	c, cur, ok := s.conns.Get(id)
	if !ok || cur != epoch {
		return nil
	}
	has := make(map[domain.CallID]bool, len(open))
	for _, cid := range open {
		has[cid] = true
	}
	calls, err := s.read.ListCalls(ctx, CallFilter{Machine: id,
		States: []domain.CallState{domain.CallDispatchedState, domain.CallCancelRequestedState}})
	if err != nil {
		return err
	}
	var errs []error
	for _, call := range calls {
		if has[call.ID()] || call.DispatchEpoch() >= epoch {
			continue
		}
		errs = append(errs, s.do(ctx, func(tx Tx) error {
			cur, ver, err := tx.GetCall(ctx, call.ID())
			if err != nil {
				return err
			}
			if _, ok := cur.Forget(epoch, s.clock.Now()); !ok {
				return nil
			}
			tx.Emit(CallTopic(cur.ID()))
			return tx.SaveCall(cur, ver)
		}))
	}
	for _, cid := range open {
		call, _, err := s.read.GetCall(ctx, cid)
		switch {
		case errors.Is(err, ErrNotFound) || err == nil && call.MachineID() != id:
		case err != nil:
			errs = append(errs, err)
			continue
		case call.State() == domain.CallCancelRequestedState:
			// Cancelled while the daemon was away: the frame never left.
			errs = append(errs, c.SendCancel(ctx, cid))
			continue
		case !call.Ended():
			continue
		}
		errs = append(errs, c.Ack(ctx, cid, 0, true))
	}
	return errors.Join(errs...)
}

func (s *Service) connect(ctx context.Context, t domain.Transport, n domain.Nonce, hello domain.HelloFrame, sig []byte) (domain.Epoch, error) {
	var epoch domain.Epoch
	err := s.do(ctx, func(tx Tx) error {
		m, mver, err := tx.GetMachine(ctx, hello.Machine)
		if errors.Is(err, ErrNotFound) {
			return domain.ErrBadSignature // do not reveal which IDs exist
		}
		if err != nil {
			return err
		}
		vh, err := domain.VerifyHello(m, t, n, sig, hello, s.clock.Now())
		if err != nil {
			return err
		}
		m.ApplyHello(vh)
		// Saved at the version the hello was verified on, changed or not: a
		// Revoke that committed meanwhile fails this commit, so a revoked
		// machine is never held again.
		if err := tx.SaveMachine(m, mver); err != nil {
			return err
		}
		ref, err := tx.AcquireLease(domain.LeaseKey(m.ID()))
		if err != nil {
			return err
		}
		tx.Emit(MachineTopic(m.ID())) // a previous holder closes its stale connection
		epoch = domain.Epoch(ref.Gen)
		return nil
	})
	return epoch, err
}

// KeepHolding serves the connection of epoch while it is held: there is no
// renewal (D-r2-1), the holder key follows this process's liveness row.
// Each hint on the machine topic, and every hintResync besides since a
// hint may be lost, runs OnMachineHint. When the process stops itself, or
// the entry leaves the table (another holder superseded epoch, a
// revocation, Disconnect), it drops and closes the connection and returns
// ErrLeaseLost; when ctx ends, ctx.Err().
func (s *Service) KeepHolding(ctx context.Context, id kernel.MachineID, epoch domain.Epoch) error {
	held, wake, ok := s.conns.heldCtx(id, epoch)
	if !ok {
		return ErrLeaseLost
	}
	for {
		t := s.clock.NewTimer(hintResync)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-held.Done():
			t.Stop()
			return s.letGo(id, epoch, held)
		case <-wake:
		case <-t.C():
		}
		t.Stop()
		if err := s.OnMachineHint(ctx, id, epoch); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "machine: machine hint", "machine_id", id, "err", err)
		}
	}
}

// hintResync bounds how long a lost hint delays a dispatch, a cancel or a
// close.
const hintResync = 30 * time.Second

// letGo ends KeepHolding once held is done. Still in the table: this
// process stopped itself, so the daemon goes to another one. Superseded
// entries were closed by whoever replaced them.
func (s *Service) letGo(id kernel.MachineID, epoch domain.Epoch, held context.Context) error {
	if c, ok := s.conns.drop(id, epoch); ok {
		_ = c.Close(CloseReconnect)
	}
	if cause := context.Cause(held); !errors.Is(cause, ErrLeaseLost) {
		return fmt.Errorf("%w: %w", ErrLeaseLost, cause)
	}
	return ErrLeaseLost
}

// Disconnect lets go of the holder key of epoch when its connection ends
// and records the moment, from which Grace runs. A disconnect of a
// superseded or revoked epoch changes nothing.
func (s *Service) Disconnect(ctx context.Context, id kernel.MachineID, epoch domain.Epoch) error {
	err := s.do(ctx, func(tx Tx) error {
		if err := tx.ReleaseLease(leaseRef(id, epoch)); err != nil {
			return err
		}
		tx.Emit(MachineTopic(id))
		return tx.EndHolding(id, domain.HoldingEnd{Epoch: epoch, At: s.clock.Now()})
	})
	s.conns.drop(id, epoch)
	if errors.Is(err, ErrLeaseLost) {
		return nil
	}
	return err
}

// ConnectedCount returns the number of daemon connections currently held by
// this process.
func (s *Service) ConnectedCount() int {
	if s == nil || s.conns == nil {
		return 0
	}
	return s.conns.Count()
}

// Drain gives up every held connection at once: each key is let go, so the
// connection enters Grace, and it is closed with the reconnect code, so its daemon moves to another process
// (D-machine-app-12).
func (s *Service) Drain(ctx context.Context) error {
	var errs []error
	for id, epoch := range s.conns.Held() {
		c, _, ok := s.conns.Get(id)
		errs = append(errs, s.Disconnect(ctx, id, epoch))
		if ok {
			errs = append(errs, c.Close(CloseReconnect))
		}
	}
	return errors.Join(errs...)
}

package app

import (
	"context"
	"errors"
	"fmt"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/run/domain"
)

// ExecCanceller is execution's Service: an execution that does not exist
// yet gets an EarlyStop under the owner, unless an admission claimed it
// and only queued its message, which is execapp.ErrStartClaimed.
type ExecCanceller interface {
	Cancel(ctx context.Context, c execapp.CancelCmd) (execapp.CancelResult, error)
}

// WithdrawItem is inbox's WithdrawItem.Do.
type WithdrawItem func(ctx context.Context, p kernel.Principal, id inboxdomain.ItemID) error

// StopByKey stops what the client admitted under its own key: the run
// when it exists, otherwise the turn it queued on a busy branch, otherwise
// the run not admitted yet, by an EarlyStop on its derived root execution.
// Admission claims that root id in its Tx, so the stop of the derived root
// decides which case holds: it cancels the run, records the EarlyStop that
// refuses the admission, or reports ErrTurnQueued once a queue-only
// admission has committed. Only then is the turn withdrawn. A run's own
// first message is never in the inbox: its admission wrote it into
// history.
type StopByKey struct {
	runs     RunStore
	withdraw WithdrawItem
	exec     ExecCanceller
}

func NewStopByKey(runs RunStore, withdraw WithdrawItem, exec ExecCanceller) *StopByKey {
	return &StopByKey{runs: runs, withdraw: withdraw, exec: exec}
}

func (u *StopByKey) Do(ctx context.Context, p kernel.Principal, key domain.AdmitKey) error {
	r, err := u.runs.ByAdmitKey(ctx, p.Owner, key)
	if err != nil {
		// A client's run is its key's derived root, so its public stop is tried
		// all the same: execution stops only locally watched attempts already
		// confirmed public for this owner, never hidden runs.
		return errors.Join(err, u.stopExec(ctx, p.Owner, domain.UserRootExec(p.Owner, key)))
	}
	if r != nil {
		if RecordProps(ctx, nil, *r).Hidden {
			return domain.ErrRunNotFound
		}
		return u.stopExec(ctx, p.Owner, r.Exec())
	}
	err = u.stopExec(ctx, p.Owner, domain.UserRootExec(p.Owner, key))
	if !errors.Is(err, ErrTurnQueued) {
		return err
	}
	return u.withdrawTurn(ctx, p.Owner, key)
}

// stopExec cancels exec as a public user stop; a root an admission claimed
// only to queue its message is ErrTurnQueued. PublicOnly guarantees hidden runs
// (including legacy ones whose execution ID was derived from an admit key) are
// rejected on DB hit; on DB outage, cancellation falls back to the owner's
// local stop path.
func (u *StopByKey) stopExec(ctx context.Context, owner kernel.OwnerID, exec kernel.ExecID) error {
	_, err := u.exec.Cancel(ctx, execapp.CancelCmd{Owner: owner, ID: exec, Reason: execdomain.UserStop, PublicOnly: true})
	if errors.Is(err, execapp.ErrStartClaimed) {
		return fmt.Errorf("%w: %w", ErrTurnQueued, err)
	}
	return err
}

// withdrawTurn withdraws the turn owner queued under key, whose item ID
// inbox derives from it. No such turn is not an error; one already
// delivered into a run is domain.ErrReceiptDelivered.
func (u *StopByKey) withdrawTurn(ctx context.Context, owner kernel.OwnerID, key domain.AdmitKey) error {
	id := inboxdomain.ItemIDFor(owner, inboxdomain.IdempotencyKey(key))
	err := u.withdraw(ctx, kernel.Principal{Owner: owner}, id)
	switch {
	case errors.Is(err, inboxapp.ErrNotFound):
		return nil
	case errors.Is(err, inboxdomain.ErrItemClaimed):
		return fmt.Errorf("%w: %w", domain.ErrReceiptDelivered, err)
	}
	return err
}

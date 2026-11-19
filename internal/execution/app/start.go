package app

import (
	"context"
	"errors"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// StartCmd starts an execution. Work, when set, names the work item the
// caller enqueued earlier in the same Tx. RootRun of a child must equal
// its parent's.
type StartCmd struct {
	ID       kernel.ExecID
	Kind     domain.Kind
	Parent   kernel.ExecID
	Delivery domain.Delivery
	Work     workdomain.ItemID
	Owner    kernel.OwnerID
	Branch   kernel.BranchID
	RootRun  kernel.RunID
	// Label is a tool execution's tool and call id.
	Label domain.Label
}

// Start runs StartIn in its own Tx.
func (s *Service) Start(ctx context.Context, c StartCmd) (e *domain.Execution, lease *kernel.LeaseRef, err error) {
	err = s.do(ctx, func(u Unit) error {
		e, lease, err = s.StartIn(ctx, u, c)
		return err
	})
	return e, lease, err
}

// StartIn creates the execution row and its stream. A root consumes its
// EarlyStop; a child bumps its parent's version so a concurrent cascade
// cannot miss it. A cancelling start with a work item cancels the item in
// the same Tx. Without a work item it acquires the exec-key lease and
// returns it for the driving attempt to open the stream with. A question
// gets neither a stream nor a lease.
func (s *Service) StartIn(ctx context.Context, u Unit, c StartCmd) (*domain.Execution, *kernel.LeaseRef, error) {
	repo := u.Executions()
	var parent *domain.Execution
	var parentV Version
	var stop *domain.EarlyStop
	var err error
	if c.Parent != "" {
		if parent, parentV, err = repo.Get(ctx, c.Parent); err != nil {
			return nil, nil, err
		}
	} else if stop, _, err = u.EarlyStops().ClaimStart(ctx, c.Owner, c.ID); err != nil {
		return nil, nil, err
	}
	at := domain.Placement{Owner: c.Owner, Branch: c.Branch, RootRun: c.RootRun}
	drv := domain.Driver{Work: c.Work, FenceKey: domain.FenceKeyOf(c.Kind, c.Branch, c.ID)}
	e, ev, err := domain.Start(c.ID, c.Kind, parent, at, c.Delivery, drv, stop, c.Label)
	if err != nil {
		return nil, nil, err
	}
	if err := repo.Create(ctx, e, ev); err != nil {
		return nil, nil, err
	}
	if e.Streamed() {
		if err := u.Stream().Create(ctx, e.ID(), e.FenceKey()); err != nil {
			return nil, nil, err
		}
	}
	if parent != nil {
		if err := repo.Save(ctx, parent, parentV); err != nil {
			return nil, nil, err
		}
	}
	if !e.Streamed() {
		return e, nil, nil
	}
	if e.Work() != "" {
		if ev.CancelRequested {
			return e, nil, s.stopWork(ctx, u, e.Work())
		}
		return e, nil, nil
	}
	l, err := s.acquire(u, e.FenceKey())
	if err != nil {
		return nil, nil, err
	}
	return e, &l, nil
}

// ErrDrivenByWork: AcquireDriver on an execution its work item drives.
var ErrDrivenByWork = errors.New("execution: driven by its work item")

// AcquireDriverIn takes the exec-key lease of an execution without a work
// item in u, so a takeover attempt opened in the same Tx can drive it. It
// never steals: a key whose holder lives is ErrLeaseHeld.
func (s *Service) AcquireDriverIn(ctx context.Context, u Unit, id kernel.ExecID) (kernel.LeaseRef, error) {
	e, _, err := u.Executions().Get(ctx, id)
	switch {
	case err != nil:
		return kernel.LeaseRef{}, err
	case e.IsEnded():
		return kernel.LeaseRef{}, domain.ErrAlreadyEnded
	case e.Work() != "":
		return kernel.LeaseRef{}, ErrDrivenByWork
	}
	return s.acquire(u, e.FenceKey())
}

// LiveQuestions lists, in u, the question executions not yet ended,
// for a starting process to restart their away clocks.
func (s *Service) LiveQuestions(ctx context.Context, u Unit) ([]kernel.ExecID, error) {
	return u.Executions().LiveQuestions(ctx)
}

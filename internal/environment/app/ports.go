// Package app holds the environment use cases, the ports they call and the
// one-to-one conversion between domain values and the execenv seam.
package app

import (
	"context"
	"errors"
	"fmt"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	machinedomain "github.com/mochyai/mochy/internal/machine/domain"

	"github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// ErrAwaitingApproval reports that the mount the branch needs has no
// approval result yet. environment never writes the question; run's loop
// asks Intent for the calls that need the environment.
type ErrAwaitingApproval struct {
	Subject domain.ApprovalSubject
	// Ask is the approval with the server's card; nil asks by subject only.
	Ask *inboxdomain.AskIntent
}

func (e *ErrAwaitingApproval) Error() string {
	return fmt.Sprintf("environment: awaiting approval to mount machine %s on branch %s", e.Subject.Machine, e.Subject.Branch)
}

// Intent is the approval to ask.
func (e *ErrAwaitingApproval) Intent() inboxdomain.AskIntent {
	if e.Ask != nil {
		return *e.Ask
	}
	return inboxdomain.AskIntent{Kind: inboxdomain.KindApproval,
		Subject: &inboxdomain.ApprovalSubject{Kind: inboxdomain.MountMachine, Target: string(e.Subject.Machine)}}
}

// ErrAlreadyApplied: the approval was already applied once.
var ErrAlreadyApplied = errors.New("environment: approval already applied")

// BranchEnvRepo stores one row per branch. Rows are created only by
// admission (Save with expectedVersion 0, which fails with
// store.ErrVersionConflict when the row exists); owner and tree never change.
// Get on a missing row returns an error matching store.ErrNotFound. Save and
// ApplyApproval are version CAS and return store.ErrVersionConflict on a
// conflict. ApplyApproval also registers ref, unique, and returns
// ErrAlreadyApplied when ref is registered.
type BranchEnvRepo interface {
	Get(ctx context.Context, b kernel.BranchID) (*domain.BranchEnv, int64, error)
	Save(ctx context.Context, e *domain.BranchEnv, expectedVersion int64) (int64, error)
	ApplyApproval(ctx context.Context, e *domain.BranchEnv, expectedVersion int64, ref domain.ApprovalRef) (int64, error)
}

// CrossSessionRepo keeps which trees the agent granted the owner's other
// conversations: it listed all of them (the old cross_session_auth). A
// grant is never withdrawn.
type CrossSessionRepo interface {
	CrossSession(ctx context.Context, t kernel.TreeID) (bool, error)
	GrantCrossSession(ctx context.Context, t kernel.TreeID) error
}

// Repos is either bound to one store.Tx (environment/data.Bind) or runs
// each call in its own transaction (environment/data.New).
type Repos struct {
	Branches BranchEnvRepo
	Trees    CrossSessionRepo
}

// Transactor opens a use case's own short transaction; store.DB is one. It
// fails with store.ErrNestedTx on a ctx that already carries one (D-r3-3).
type Transactor interface {
	InTx(ctx context.Context, fn func(ctx context.Context, tx store.Tx) error, opts ...store.TxOption) error
}

// Binder returns the Repos bound to tx; environment/data.Bind is one.
type Binder func(tx store.Tx) Repos

// Worlds is keyed by provider id; the values are the providers' own
// execenv.Provisioner, used directly: MachineProvider, and the deployment's
// sandbox provider when it has one.
type Worlds map[string]execenv.Provisioner

// Provisioner is the part of execenv.Provisioner world resolution uses.
type Provisioner interface {
	Ensure(ctx context.Context, key execenv.WorldKey, spec execenv.Spec) (execenv.Ref, error)
	Open(ctx context.Context, ref execenv.Ref) (execenv.World, error)
}

var _ Provisioner = execenv.Provisioner(nil)

// MachineProvider is the Worlds key of the paired-machine provider. For a
// machine, Ensure(MachineKey(m), Spec{Owner}) returns ErrNotFound when the
// owner does not match or the pairing was revoked.
const MachineProvider = "machine"

// Machines is machine's pairing reads, machine/app.Service's, narrowed for
// this package's fakes. Machine returns an error matching
// store.ErrNotFound for an unknown machine.
type Machines interface {
	Machine(ctx context.Context, id kernel.MachineID) (*machinedomain.Machine, error)
	OwnedMachines(ctx context.Context, o kernel.OwnerID) ([]*machinedomain.Machine, error)
}

// machineInfo is what a mount reads of machine id.
func machineInfo(ctx context.Context, ms Machines, id kernel.MachineID) (domain.MachineInfo, error) {
	m, err := ms.Machine(ctx, id)
	if err != nil {
		return domain.MachineInfo{}, err
	}
	return infoOf(m), nil
}

// paired is the owner's machines that are not revoked.
func paired(ctx context.Context, ms Machines, o kernel.OwnerID) ([]domain.MachineInfo, error) {
	all, err := ms.OwnedMachines(ctx, o)
	if err != nil {
		return nil, err
	}
	var out []domain.MachineInfo
	for _, m := range all {
		if !m.Revoked() {
			out = append(out, infoOf(m))
		}
	}
	return out, nil
}

func infoOf(m *machinedomain.Machine) domain.MachineInfo {
	return domain.MachineInfo{Machine: m.ID(), Owner: m.Owner(), Revoked: m.Revoked()}
}

// Approvals reads inbox's latest mount approval for a subject. No approval
// at all is ApprovalNone with a nil error. inbox's Questions is one.
type Approvals interface {
	LatestApproval(ctx context.Context, o kernel.OwnerID, b kernel.BranchID, subject string) (inboxdomain.ApprovalRef, inboxdomain.ApprovalState, error)
}

// MountSettle is one approved mount to apply: applying once rests on
// ApplyApproval's unique ref.
type MountSettle struct {
	Ref     domain.ApprovalRef
	Owner   kernel.OwnerID
	Branch  kernel.BranchID
	Machine kernel.MachineID
}

// retries bounds the re-read-and-redo loop on a version conflict.
const retries = 3

// retryCAS runs fn until it does not fail with store.ErrVersionConflict.
func retryCAS(fn func() error) error {
	var err error
	for range retries {
		if err = fn(); !errors.Is(err, store.ErrVersionConflict) {
			return err
		}
	}
	return err
}

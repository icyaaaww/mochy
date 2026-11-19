package app

import (
	"context"
	"errors"

	envapp "github.com/mochyai/mochy/internal/environment/app"
	envdomain "github.com/mochyai/mochy/internal/environment/domain"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/run/domain"
)

type WakeKind string

// WakeBranch: inbox items may wait on an idle branch. A parked run is
// woken by the Tx that settles what it waits for, on its own work item,
// not by a run.wake.
const WakeBranch WakeKind = "branch"

// WakeJob is the payload of a run.wake item: the branch it admits on.
type WakeJob struct {
	Kind   WakeKind
	Owner  kernel.OwnerID
	Branch kernel.BranchID
}

// DedupeKey merges wake jobs per branch.
func (j WakeJob) DedupeKey() string { return "wake:branch:" + string(j.Branch) }

// Wakes holds the run.wake job handlers.
type Wakes struct {
	admission *Admission
	inbox     *inboxapp.Service
}

// NewWakes admits through a and wakes on a's stores.
func NewWakes(a *Admission, inbox *inboxapp.Service) *Wakes {
	return &Wakes{admission: a, inbox: inbox}
}

// WakeOnFacts admits a wake run when the branch is idle and inbox items
// wait, as domain.DecideWake decides; its admission moves them into
// history. The run starts with the config of the earliest pending
// Turn that carries one, else the last run's; a branch with neither is
// left alone and its items stay pending. item is the run.wake item's ID,
// stable across retries, so a retried admission replays instead of
// opening a second run. A writer key the last run still holds is
// ErrBranchHeld, which the run.wake item retries after its backoff.
func (u *Wakes) WakeOnFacts(ctx context.Context, j WakeJob, item string) error {
	// Nothing pending decides WakeNone whatever the runs are, so they are
	// not read. Otherwise the inbox is read again after the runs: a run
	// that claimed the items in between then leaves nothing to wake for.
	if newest, _, err := u.inbox.PendingWake(ctx, j.Branch); err != nil || newest == 0 {
		return err
	}
	a := u.admission
	active, err := a.runs.Active(ctx, j.Branch)
	if err != nil {
		return err
	}
	last, err := a.runs.Last(ctx, j.Branch)
	if err != nil {
		return err
	}
	newest, config, err := u.inbox.PendingWake(ctx, j.Branch)
	if err != nil {
		return err
	}
	s := domain.WakeState{Active: active, Last: last, Newest: int64(newest), HasConfig: config != nil}
	if last != nil && last.Kind == domain.KindWake {
		claimed, err := u.inbox.ClaimedMax(ctx, last.ID)
		if err != nil {
			return err
		}
		s.LastClaimed = int64(claimed)
	}
	if domain.DecideWake(s) != domain.WakeAdmit {
		return nil
	}
	cfg, sendMount, err := wakeConfig(j.Owner, config, last)
	if err != nil {
		return err
	}
	_, err = a.admit(ctx, admission{owner: j.Owner, target: domain.ExistingBranch(j.Branch),
		kind: domain.KindWake, key: domain.AdmitKey("wake:" + item), config: &cfg, wokenFor: int64(newest),
		sendMount: sendMount})
	// A run admitted meanwhile absorbs the items; a deleted branch has no
	// one left to wake.
	if errors.Is(err, domain.ErrSlotBusy) || errors.Is(err, wire.ErrBranchDeleted) {
		return nil
	}
	return err
}

// wakeConfig is the earliest pending Turn's config and prepared mount intent,
// else last's config; DecideWake admitted only when one of them exists.
func wakeConfig(owner kernel.OwnerID, config []byte, last *domain.Record) (domain.ConfigSnapshot, *envapp.SendMount, error) {
	if config != nil {
		cfg, mount, err := domain.DecodeTurnConfig(config)
		if err != nil || mount == nil {
			return cfg, nil, err
		}
		if *mount == "" {
			return cfg, &envapp.SendMount{Detach: true}, nil
		}
		return cfg, &envapp.SendMount{Info: envdomain.MachineInfo{Machine: *mount, Owner: owner}}, nil
	}
	return last.Config, nil, nil
}

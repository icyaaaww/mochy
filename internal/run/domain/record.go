package domain

import (
	"time"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// Record is a run as execution's rows hold it: its root execution's side
// row and that execution's state and outcome. It is a value read
// for the rules below; nothing writes it back.
type Record struct {
	// ID is the RunID and the root ExecID at once.
	ID          kernel.RunID
	Owner       kernel.OwnerID
	Tree        kernel.TreeID
	Branch      kernel.BranchID
	Kind        RunKind
	AdmitKey    AdmitKey
	RequestHash []byte
	SentHash    []byte
	Config      ConfigSnapshot
	Lineage     Lineage
	AdmittedAt  time.Time
	// WokenFor is the Seq of the newest pending inbox item a wake run was
	// admitted for, 0 for other kinds.
	WokenFor int64
	State    execdomain.State
	// Outcome is the root's, zero until it ends.
	Outcome execdomain.Outcome
	// ForegroundSince is when the earliest of the run's child runs still
	// in the foreground started, zero when there is none.
	ForegroundSince time.Time
}

// BackgroundAt is when the run's foreground children start moving to the
// background: the earliest one's start plus the run's window;
// zero without one.
func (r Record) BackgroundAt() time.Time {
	if r.ForegroundSince.IsZero() {
		return time.Time{}
	}
	return r.ForegroundSince.Add(r.Config.FgWindow)
}

// Exec is the run's root execution.
func (r Record) Exec() kernel.ExecID { return kernel.ExecOf(r.ID) }

// Ended reports a run whose root execution has ended.
func (r Record) Ended() bool {
	return r.State == execdomain.StateEnded || r.State == execdomain.StateDelivered
}

// Stopping reports a run whose root has been asked to stop.
func (r Record) Stopping() bool { return r.State == execdomain.StateStopping }

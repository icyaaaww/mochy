// Package domain holds the run context's rules and the values they read.
// It has no aggregate: a run's state is its root execution's.
package domain

import (
	"time"

	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/runevent"
)

type (
	// AdmitKey is the client's idempotency key, unique within an owner.
	AdmitKey   string
	ToolCallID string
)

type RunKind string

const (
	KindUser      RunKind = "user"
	KindContinue  RunKind = "continue"
	KindWake      RunKind = "wake"
	KindDelegated RunKind = "delegated"
	// KindRegenerate reruns a branch from a user node on a fork of its own,
	// appending no message.
	KindRegenerate RunKind = "regenerate"
	// KindMemoryMaintenance is an internal background run that maintains
	// memory files on a temporary hidden branch.
	KindMemoryMaintenance RunKind = "memory_maintenance"
	// KindCompact manually compacts a branch's conversation history without
	// adding a user message or running a model reply turn.
	KindCompact RunKind = "compact"
)

// ConfigSnapshot is the frozen agent configuration of a run. Body is opaque
// to run; Mode and FgWindow are the only parts run itself reads.
type ConfigSnapshot struct {
	Body     []byte
	Hash     []byte
	Mode     agentdomain.Mode
	FgWindow time.Duration
}

// Lineage places a run in its delegation tree. A root run is its own Root.
type Lineage struct {
	Root       kernel.RunID
	Parent     *kernel.RunID
	RootBranch kernel.BranchID
}

type TargetKind string

const (
	TargetExisting   TargetKind = "existing"
	TargetFork       TargetKind = "fork"
	TargetNewTree    TargetKind = "new_tree"
	TargetRegenerate TargetKind = "regenerate"
)

// AdmitTarget is ExistingBranch(Branch), a fork of Tree (Fork at FromNode,
// ForkAtNo at message number AtNo, ForkFromRoot before the first node),
// NewTree, or Regenerate(Branch) with an optional Tree and AtNo.
type AdmitTarget struct {
	Kind     TargetKind
	Branch   kernel.BranchID
	Tree     kernel.TreeID
	FromNode kernel.NodeID
	AtNo     int64 `json:",omitempty"`
	FromRoot bool  `json:",omitempty"`
}

func ExistingBranch(b kernel.BranchID) AdmitTarget {
	return AdmitTarget{Kind: TargetExisting, Branch: b}
}

func Fork(t kernel.TreeID, from kernel.NodeID) AdmitTarget {
	return AdmitTarget{Kind: TargetFork, Tree: t, FromNode: from}
}

// ForkAtNo forks t at the node whose message number is no.
func ForkAtNo(t kernel.TreeID, no int64) AdmitTarget {
	return AdmitTarget{Kind: TargetFork, Tree: t, AtNo: no}
}

// ForkFromRoot forks t before its first node: a root edit.
func ForkFromRoot(t kernel.TreeID) AdmitTarget {
	return AdmitTarget{Kind: TargetFork, Tree: t, FromRoot: true}
}

func NewTree() AdmitTarget { return AdmitTarget{Kind: TargetNewTree} }

// Regenerate reruns b on a new branch of its tree, forked at the user node
// numbered atNo, or at b's last visible user node when atNo is 0. A
// non-empty tree must be b's.
func Regenerate(b kernel.BranchID, tree kernel.TreeID, atNo int64) AdmitTarget {
	return AdmitTarget{Kind: TargetRegenerate, Branch: b, Tree: tree, AtNo: atNo}
}

// Forks reports a target whose run writes a branch forked in its admission.
func (t AdmitTarget) Forks() bool { return t.Kind == TargetFork || t.Kind == TargetRegenerate }

// AdmitRequest is the only input of Admit. RequestHash covers the stored
// client input (kind, target, message, agent selection), never the snapshot;
// SentHash, when set, covers the message before inline images were stored.
type AdmitRequest struct {
	Owner       kernel.OwnerID
	Target      AdmitTarget
	AdmitKey    AdmitKey
	RequestHash []byte
	SentHash    []byte
	Kind        RunKind
	Config      ConfigSnapshot
	// Lineage is zero for a root run; Admit then makes the run its own root.
	Lineage Lineage
	// WokenFor is a wake run's newest pending inbox Seq at admission.
	WokenFor int64
}

// Placement is the identity a use case minted for the new run: its root
// execution, whose id is the RunID as well, and the tree and
// branch it writes (new ones for Fork and NewTree).
type Placement struct {
	Exec   kernel.ExecID
	Tree   kernel.TreeID
	Branch kernel.BranchID
}

// Outcomes of a run are its root execution's. A failed outcome's
// text is filled in by run/app; an exhausted budget is a failure of its
// own kind.
func Completed() execdomain.Outcome { return execdomain.Outcome{Status: execdomain.Completed} }
func Stopped() execdomain.Outcome   { return execdomain.Outcome{Status: execdomain.Cancelled} }
func BudgetExhausted() execdomain.Outcome {
	return Failed(runevent.FailureBudgetExhausted)
}

// TimedOut is a run given up on after its last attempt ran out of time:
// the root's timed_out (old biz/execution.go:233), shown as the internal
// failure.
func TimedOut() execdomain.Outcome {
	return execdomain.Outcome{Status: execdomain.TimedOut, FailureKind: runevent.FailureInternal}
}
func Failed(k runevent.FailureKind) execdomain.Outcome {
	return execdomain.Outcome{Status: execdomain.Failed, FailureKind: k}
}

// IsFailure reports an outcome a run's rules treat as failed: a failure
// of any kind, an exhausted budget included, and a root interrupted or
// timed out (the old RunStatusOf mapped both to failed).
func IsFailure(o execdomain.Outcome) bool {
	switch o.Status {
	case execdomain.Failed, execdomain.Interrupted, execdomain.TimedOut:
		return true
	}
	return false
}

// IsBudgetExhausted reports an outcome that ran out of budget.
func IsBudgetExhausted(o execdomain.Outcome) bool {
	return o.Status == execdomain.Failed && o.FailureKind == runevent.FailureBudgetExhausted
}

// RunEnded is what run's "run ended" registration point hands on: the
// identities a context above run needs, the run's kind, whether it completed
// successfully, its derived generic properties (Hidden, Source), and whether
// the frozen config snapshot failed to decode (ConfigUnreadable).
type RunEnded struct {
	Run              kernel.RunID
	Owner            kernel.OwnerID
	Branch           kernel.BranchID
	Kind             RunKind
	Succeeded        bool
	Hidden           bool
	Source           agentdomain.PresetRef
	ConfigUnreadable bool
}

// RunStarted is what run's "run started" registration point hands on.
type RunStarted struct {
	Run    kernel.RunID
	Owner  kernel.OwnerID
	Branch kernel.BranchID
	Kind   RunKind
	Hidden bool
	Target TargetKind
}

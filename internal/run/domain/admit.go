package domain

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"slices"
	"time"

	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// Admit is the run req admits at at: its root is live from the start.
// active is the branch's run that has not ended, if any; branch is the
// status of the branch the run will write (for Fork and NewTree, of the
// branch about to be created). AdmitKey conflicts are decided beforehand
// by MatchAdmitKey.
func Admit(req AdmitRequest, at Placement, active *Record, branch convdomain.BranchStatus, now time.Time) (Record, error) {
	if err := CheckSlot(active, branch); err != nil {
		return Record{}, err
	}
	if req.Owner == "" || req.AdmitKey == "" || at.Exec == "" || at.Tree == "" || at.Branch == "" {
		return Record{}, fmt.Errorf("%w: admission missing identity", ErrInvalidRun)
	}
	if req.Config.Mode != agentdomain.ModeChat && req.Config.Mode != agentdomain.ModeAgent {
		return Record{}, fmt.Errorf("%w: mode %q", ErrInvalidRun, req.Config.Mode)
	}
	if (req.Kind == KindDelegated) != (req.Lineage.Parent != nil) {
		return Record{}, fmt.Errorf("%w: kind %s with parent=%t", ErrInvalidRun, req.Kind, req.Lineage.Parent != nil)
	}
	id := kernel.RunOf(at.Exec)
	lin := cloneLineage(req.Lineage)
	if lin.Root == "" {
		lin = Lineage{Root: id, RootBranch: at.Branch}
	}
	return Record{ID: id, Owner: req.Owner, Tree: at.Tree, Branch: at.Branch, Kind: req.Kind,
		AdmitKey: req.AdmitKey, RequestHash: cloneHash(req.RequestHash), SentHash: cloneHash(req.SentHash),
		Config: cloneConfig(req.Config), Lineage: lin, AdmittedAt: now, WokenFor: req.WokenFor, State: execdomain.StateLive}, nil
}

// UserRootExec is the root ExecID of the run a client admits under k:
// derived from (owner, k), so the client can stop the run by its own key
// before it exists (an EarlyStop on this ID refuses the admission).
func UserRootExec(owner kernel.OwnerID, k AdmitKey) kernel.ExecID {
	h := sha256.New()
	for _, f := range []string{string(owner), string(k)} {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(f)))
		h.Write(n[:])
		h.Write([]byte(f))
	}
	return kernel.ExecID("x" + hex.EncodeToString(h.Sum(nil)[:16]))
}

// ClientKeyed reports whether a run of kind k is admitted under a key its
// admitter chose (a client, or memory for its maintenance runs), and so has
// a UserRootExec its admitter knows before the run exists.
func ClientKeyed(k RunKind) bool {
	return k == KindUser || k == KindContinue || k == KindRegenerate || k == KindMemoryMaintenance || k == KindCompact
}

// CheckOwner is the admission's ownership rule: a caller admits only on
// a branch or tree it owns; another owner's is ErrForbidden (old
// prepareRun).
func CheckOwner(caller, owner kernel.OwnerID) error {
	if caller != owner {
		return fmt.Errorf("%w: not the caller's", ErrForbidden)
	}
	return nil
}

// CheckSlot is the writer-slot rule: at most one run that has not ended
// per branch, and never on a deleted branch.
func CheckSlot(active *Record, branch convdomain.BranchStatus) error {
	if branch.Deleted {
		return wire.ErrBranchDeleted
	}
	if active != nil && !active.Ended() {
		return ErrSlotBusy
	}
	return nil
}

// MatchAdmitKey returns the run already admitted under the request's key
// when the request is the same, nil when there is none.
func MatchAdmitKey(existing *Record, req AdmitRequest) (*Record, error) {
	if existing == nil {
		return nil, nil
	}
	if !sameRequestHash(existing.RequestHash, existing.SentHash, req.RequestHash, req.SentHash) {
		return nil, ErrIdempotencyConflict
	}
	return existing, nil
}

func sameRequestHash(a1, a2, b1, b2 []byte) bool {
	if len(a1) == 0 && len(a2) == 0 {
		return len(b1) == 0 && len(b2) == 0
	}
	for _, a := range [2][]byte{a1, a2} {
		if len(a) == 0 {
			continue
		}
		for _, b := range [2][]byte{b1, b2} {
			if len(b) > 0 && bytes.Equal(a, b) {
				return true
			}
		}
	}
	return false
}

func cloneHash(b []byte) []byte {
	if len(b) == 0 {
		return nil
	}
	return slices.Clone(b)
}

// ChildLineage is the lineage of a run delegated by parent.
func ChildLineage(parent Record) Lineage {
	id := parent.ID
	return Lineage{Root: parent.Lineage.Root, Parent: &id, RootBranch: parent.Lineage.RootBranch}
}

func cloneConfig(c ConfigSnapshot) ConfigSnapshot {
	c.Body, c.Hash = slices.Clone(c.Body), slices.Clone(c.Hash)
	return c
}

func cloneLineage(l Lineage) Lineage {
	if l.Parent != nil {
		p := *l.Parent
		l.Parent = &p
	}
	return l
}

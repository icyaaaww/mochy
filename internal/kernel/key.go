package kernel

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"strconv"
)

// WriterKey is the fence key of a branch: the FenceKey of its stream and of
// its run.attempt work item, so one lease fences both the claim and the writes.
func WriterKey(b BranchID) string { return "branch:" + string(b) }

// ExecFenceKey is the fence key of an execution started without a work item.
func ExecFenceKey(e ExecID) string { return "exec:" + string(e) }

// Pos is the identity of a call position, shared by ExecID derivation, replay
// matching and dangling-call detection. tool.Pos aliases it.
type Pos struct {
	Path  string
	Round int
	Index int
}

// CallID is the tool-call id of the call at p in run and inbox terms: the
// assistant node and the call's ordinal in it. A question of a call is
// keyed by it.
func (p Pos) CallID() string { return p.Path + "#" + strconv.Itoa(p.Index) }

// DeriveExecID returns the same ExecID for the same scope and position in
// every process, so the committer, tool continuation and replay agree.
// Fields are length-prefixed before hashing, so no two inputs collide by
// concatenation.
func DeriveExecID(scope string, p Pos) ExecID {
	h := sha256.New()
	writeField(h, []byte(scope))
	writeField(h, []byte(p.Path))
	var n [16]byte
	binary.BigEndian.PutUint64(n[:8], uint64(p.Round))
	binary.BigEndian.PutUint64(n[8:], uint64(p.Index))
	h.Write(n[:])
	sum := h.Sum(nil)
	return ExecID("x" + hex.EncodeToString(sum[:16]))
}

func writeField(h hash.Hash, b []byte) {
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(len(b)))
	h.Write(n[:])
	h.Write(b)
}

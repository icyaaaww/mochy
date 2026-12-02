package wire

import (
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// Fact is a conversation fact other contexts tail. Delivery is at least
// once; consumers dedupe by (branch, seq) or run.
type Fact interface{ Type() EntryType }

// ForkOrigin is why a branch exists.
type ForkOrigin string

const (
	ForkUser              ForkOrigin = "user"
	ForkDelegation        ForkOrigin = "delegation"
	ForkImport            ForkOrigin = "import"
	ForkMemoryMaintenance ForkOrigin = "memory_maintenance"
)

// BranchForked is published for every new branch, the root included (it
// has no Parent). At names the message node the branch grows from; the
// log's Forked.At may be a context entry after it.
type BranchForked struct {
	Owner  kernel.OwnerID  `json:"owner"`
	Tree   kernel.TreeID   `json:"tree"`
	Branch kernel.BranchID `json:"branch"`
	Parent kernel.BranchID `json:"parent,omitempty"`
	At     NodeRef         `json:"at,omitzero"`
	// AtNo is the No of the node at At, 0 for a fork at the genesis.
	AtNo   int64        `json:"at_no,omitempty"`
	Kind   BranchKind   `json:"kind"`
	Origin ForkOrigin   `json:"origin"`
	Run    kernel.RunID `json:"run,omitempty"`
}

// CommittedNode is one node of a MessageCommitted. No is its global
// message number. Preview is a bounded prefix of its visible text; Visible
// is false for nodes a client does not show as a message (tool results,
// injections). Responder is set on a visible assistant node that names one;
// Turn marks a visible user turn (not an injection or a notice).
type CommittedNode struct {
	Node      kernel.NodeID `json:"node"`
	No        int64         `json:"no,omitempty"`
	Role      Role          `json:"role"`
	Run       kernel.RunID  `json:"run,omitempty"`
	Visible   bool          `json:"visible,omitempty"`
	Preview   string        `json:"preview,omitempty"`
	Responder *Responder    `json:"responder,omitempty"`
	Turn      bool          `json:"turn,omitempty"`
}

// Responder is who answered: the preset, mode and catalog model of the
// run, and the upstream model that served the reply (Origin.Upstream).
type Responder struct {
	Agent    string `json:"agent,omitempty"`
	Mode     string `json:"mode,omitempty"`
	Model    string `json:"model,omitempty"`
	Upstream string `json:"upstream,omitempty"`
}

// MessageCommitted is published for a batch of nodes committed to a branch,
// seqs From..To inclusive.
type MessageCommitted struct {
	Tree    kernel.TreeID   `json:"tree"`
	Branch  kernel.BranchID `json:"branch"`
	From    kernel.Seq      `json:"from"`
	To      kernel.Seq      `json:"to"`
	Nodes   []CommittedNode `json:"nodes"`
	Sources []SourceID      `json:"sources,omitempty"`
}

// SegmentCommitted is published for a segment committed at Seq of Branch,
// covering the path through UpTo.
type SegmentCommitted struct {
	Tree   kernel.TreeID   `json:"tree"`
	Branch kernel.BranchID `json:"branch"`
	Seq    kernel.Seq      `json:"seq"`
	UpTo   NodeRef         `json:"up_to"`
}

type TitleSet struct {
	Branch kernel.BranchID `json:"branch"`
	Text   string          `json:"text"`
	Source TitleSource     `json:"source"`
}

type PinSet struct {
	Branch kernel.BranchID `json:"branch"`
	Pinned bool            `json:"pinned"`
	At     time.Time       `json:"at"`
}

// BranchDeleted lists the branches that can now be purged, delegate
// descendants included.
type BranchDeleted struct {
	Tree      kernel.TreeID     `json:"tree"`
	Branch    kernel.BranchID   `json:"branch"`
	Purgeable []kernel.BranchID `json:"purgeable,omitempty"`
}

// TreeDeleted lists every branch the tree had, delegates included, so a
// consumer can settle what it keeps per branch; facts written before the
// field existed decode with none.
type TreeDeleted struct {
	Tree     kernel.TreeID     `json:"tree"`
	Owner    kernel.OwnerID    `json:"owner"`
	Branches []kernel.BranchID `json:"branches,omitempty"`
}

const (
	KindBranchForked     = "branch_forked"
	KindMessageCommitted = "message_committed"
	KindSegmentCommitted = "segment_committed"
	KindTitleSet         = "title_set"
	KindPinSet           = "pin_set"
	KindBranchDeleted    = "branch_deleted"
	KindTreeDeleted      = "tree_deleted"
)

func (BranchForked) Type() EntryType     { return EntryType{KindBranchForked, 1} }
func (MessageCommitted) Type() EntryType { return EntryType{KindMessageCommitted, 1} }
func (SegmentCommitted) Type() EntryType { return EntryType{KindSegmentCommitted, 1} }
func (TitleSet) Type() EntryType         { return EntryType{KindTitleSet, 1} }
func (PinSet) Type() EntryType           { return EntryType{KindPinSet, 1} }
func (BranchDeleted) Type() EntryType    { return EntryType{KindBranchDeleted, 1} }
func (TreeDeleted) Type() EntryType      { return EntryType{KindTreeDeleted, 1} }

func factAs[V Fact](v V) Fact { return v }

var facts = codecTable[Fact]{
	KindBranchForked:     {current: 1, decode: decodeAs[BranchForked](factAs[BranchForked])},
	KindMessageCommitted: {current: 1, decode: decodeAs[MessageCommitted](factAs[MessageCommitted])},
	KindSegmentCommitted: {current: 1, decode: decodeAs[SegmentCommitted](factAs[SegmentCommitted])},
	KindTitleSet:         {current: 1, decode: decodeAs[TitleSet](factAs[TitleSet])},
	KindPinSet:           {current: 1, decode: decodeAs[PinSet](factAs[PinSet])},
	KindBranchDeleted:    {current: 1, decode: decodeAs[BranchDeleted](factAs[BranchDeleted])},
	KindTreeDeleted:      {current: 1, decode: decodeAs[TreeDeleted](factAs[TreeDeleted])},
}

// EncodeFact stores f in the current version of its kind.
func EncodeFact(f Fact) (RawEntry, error) { return facts.encode(f.Type().Kind, f) }

// UpcastFact reads a stored fact of any known version, like Upcast.
func UpcastFact(raw RawEntry) (Fact, error) { return facts.upcast(raw) }

package domain

import (
	"cmp"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// NodeRef is the physical position of a log entry.
type NodeRef = wire.NodeRef

// BranchKind is user or delegate.
type BranchKind = wire.BranchKind

// PrefixRef is one ancestor prefix of a path: Branch up to and including
// UpTo. The last prefix of a path is the branch itself, UpTo its head.
type PrefixRef struct {
	Branch kernel.BranchID
	UpTo   kernel.Seq
}

// PathOrd is a total order of positions on one path: the prefix index, then
// the seq inside that prefix.
type PathOrd struct {
	Prefix int
	Seq    kernel.Seq
}

func (o PathOrd) Compare(p PathOrd) int {
	if o.Prefix != p.Prefix {
		return cmp.Compare(o.Prefix, p.Prefix)
	}
	return cmp.Compare(o.Seq, p.Seq)
}

// PathPoint is what the caller resolved about a segment endpoint from the
// node index: where it is and whether no tool call is open after it.
type PathPoint struct {
	Ref    NodeRef
	Closed bool
}

// Path is the ordered prefixes from the root branch to a branch.
type Path []PrefixRef

// Ord places r on the path; ok is false when r is not on it.
func (p Path) Ord(r NodeRef) (PathOrd, bool) {
	for i, pr := range p {
		if pr.Branch == r.Branch {
			if r.Seq < 1 || r.Seq > pr.UpTo {
				return PathOrd{}, false
			}
			return PathOrd{Prefix: i, Seq: r.Seq}, true
		}
	}
	return PathOrd{}, false
}

// clone copies p so a derived view never shares the backing array.
func (p Path) clone() Path { return append(Path(nil), p...) }

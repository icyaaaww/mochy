// Package domain holds the conversation rules: the Tree and BranchMeta
// aggregates, the branch log (WriteView for appends, PathState for reads),
// compaction segments, the TreeMap and the import and delete services. It
// speaks only msg/wire types.
package domain

import (
	"errors"

	"github.com/mochyai/mochy/internal/msg/wire"
)

// Errors other contexts tell apart; defined in msg/wire.
var (
	ErrTreeNotFound        = wire.ErrTreeNotFound
	ErrBranchDeleted       = wire.ErrBranchDeleted
	ErrSeqConflict         = wire.ErrSeqConflict
	ErrForkPointInvalid    = wire.ErrForkPointInvalid
	ErrUnknownEntryVersion = wire.ErrUnknownEntryVersion
)

var (
	ErrTreeDeleted = errors.New("conversation: tree deleted")
	// ErrBranchNotFound: an id that names no live branch, a tree id included.
	ErrBranchNotFound = errors.New("conversation: branch not found")
	// ErrForbidden: the branch belongs to another owner (old 403).
	ErrForbidden        = errors.New("conversation: branch of another owner")
	ErrLeaseRequired    = errors.New("conversation: append needs a lease")
	ErrLeaseMismatch    = errors.New("conversation: lease is not the branch writer key")
	ErrToolResultOrphan = errors.New("conversation: tool result has no open call")
	ErrToolCallOpen     = errors.New("conversation: tool calls are open")
	// ErrToolNodeShape: a tool node that is not one result followed by the
	// tool's other content, or a result on another kind of node.
	ErrToolNodeShape     = errors.New("conversation: tool node is not one result and its content")
	ErrSegmentRange      = errors.New("conversation: segment range invalid")
	ErrInlineBlob        = errors.New("conversation: image or file without a blob key")
	ErrImportKeyConflict = errors.New("conversation: import key used for other content")
	ErrImportMalformed   = errors.New("conversation: import malformed")
	// ErrMetaVersionConflict is returned by MetaRepo.Save on a lost CAS.
	ErrMetaVersionConflict = errors.New("conversation: branch meta version conflict")
	// ErrNoClosedForkPoint: a delegate fork of a branch closed nowhere past
	// its genesis.
	ErrNoClosedForkPoint = errors.New("conversation: branch has no closed point to fork")
	// ErrEntryMisplaced: a genesis entry outside seq 1, or a non-genesis at seq 1.
	ErrEntryMisplaced = errors.New("conversation: entry misplaced in log")
)

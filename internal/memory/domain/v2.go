package domain

import (
	"errors"
	"path"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// Memory v2 root prefix and layout constants. Owned by memory/domain and wired
// across deployment forms by host/wire.
const (
	// DefaultScopeID identifies the primary memory scope when no narrower
	// scope is specified.
	DefaultScopeID       = "default"
	GlobalDir            = "global"
	SectionsDir          = "sections"
	CardsSubdir          = "cards"
	V2SummaryFilename    = "summary.md"
	GlobalSummaryRelPath = GlobalDir + "/" + V2SummaryFilename
	GlobalCardsPrefix    = GlobalDir + "/" + CardsSubdir + "/"
	SectionsPrefix       = SectionsDir + "/"

	// GlobalSectionID is the global part's section identity, kept apart
	// from its directory: vectors store it as their section value, so it
	// does not change when the directory does.
	GlobalSectionID = "_global"
	// LegacyGlobalDir is where the global part lived before it moved to
	// GlobalDir; maintenance moves whatever is still there.
	LegacyGlobalDir = "_global"

	// MaxCardBytes is the hard size ceiling for a single topic card file.
	MaxCardBytes = 16 * 1024
)

var (
	// ErrEpochMismatch indicates a fenced state or cursor write whose expected
	// reset_epoch no longer matches memory_state.reset_epoch.
	ErrEpochMismatch = errors.New("memory: reset epoch mismatch")
	// ErrInvalidRelPath indicates a path that is empty, escapes the memory root,
	// or carries a URI scheme instead of a clean relative path.
	ErrInvalidRelPath = errors.New("memory: invalid relative path")
)

// NormalizeScopeID returns DefaultScopeID when scopeID is empty.
func NormalizeScopeID(scopeID string) string {
	if scopeID == "" {
		return DefaultScopeID
	}
	return scopeID
}

// ValidateRelPath verifies that relPath is a clean, forward-slash relative path
// under the memory root, with no URI scheme.
func ValidateRelPath(relPath string) error {
	if relPath == "" ||
		strings.HasPrefix(relPath, "/") ||
		strings.HasSuffix(relPath, "/") ||
		strings.ContainsAny(relPath, "\\\x00:") {
		return ErrInvalidRelPath
	}
	cleaned := path.Clean(relPath)
	if cleaned != relPath || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return ErrInvalidRelPath
	}
	return nil
}

// Cursor is the dual-segment extraction progress of one conversation branch.
// Child branch sequences restart at 1 (genesis), so inherited ancestor coverage
// is tracked separately from this branch's own physical sequence progress.
type Cursor struct {
	Owner                 kernel.OwnerID
	ScopeID               string
	BranchID              kernel.BranchID
	InheritedParentBranch kernel.BranchID
	InheritedUpToSeq      kernel.Seq
	BranchUpToSeq         kernel.Seq
	LastRunModel          string
	DueAt                 *time.Time
	Closed                bool
	ResetEpoch            int64
}

// ForkCursor derives a child branch's initial dual-segment cursor from its fork
// branch's cursor (which may be nil when the fork branch has never been tracked).
// The child's own BranchUpToSeq always starts at 0 because child seqs restart at
// 1. Inherited extraction coverage propagates only within the same resetEpoch
// and is clamped to forkSeq.
func ForkCursor(parent *Cursor, owner kernel.OwnerID, scopeID string, child, forkBranch kernel.BranchID, forkSeq kernel.Seq, resetEpoch int64) Cursor {
	c := Cursor{
		Owner:                 owner,
		ScopeID:               NormalizeScopeID(scopeID),
		BranchID:              child,
		InheritedParentBranch: forkBranch,
		BranchUpToSeq:         0,
		ResetEpoch:            resetEpoch,
	}
	if parent == nil {
		return c
	}
	if parent.ResetEpoch == resetEpoch && forkSeq > 0 {
		c.InheritedUpToSeq = min(parent.BranchUpToSeq, forkSeq)
	}
	return c
}

// CardStats tracks rebuildable usage counters and persisted frontpage visibility
// for one card relative to the memory root (zero pseudo-URIs).
type CardStats struct {
	Owner           kernel.OwnerID
	ScopeID         string
	RelPath         string
	ReadCount       int64
	CitedCount      int64
	FrontpageHidden bool
	LastUsedAt      *time.Time
	CreatedAt       time.Time
}

// ActiveTarget is what the active librarian run was dispatched to cover: the
// source branch and the last sequence of its slice. An empty Branch is a
// summary-only pass. It is stored with active_run_id so any instance that sees
// the run end commits the same progress.
type ActiveTarget struct {
	Branch kernel.BranchID
	ToSeq  kernel.Seq
}

// HandedEdit records an owner manual summary edit handed to the active
// librarian run, pinned to the baseline token, handed content, and run ID
// observed at handoff time so stale N-1 or cross-run records are never adopted.
// After a succeeded run adopts the edit, Adopted is set until Refresh publishes
// the replacement card-only summary.
type HandedEdit struct {
	Base    string       `json:"base,omitempty"`
	Token   string       `json:"token"`
	Text    string       `json:"text,omitempty"`
	RunID   kernel.RunID `json:"run_id,omitempty"`
	Adopted bool         `json:"adopted,omitempty"`
}

// MemoryState is the per-(owner, scope_id) runtime baseline stored in
// memory_state: single-writer active_run_id lock with its target, reset_epoch
// fence, last text+tool model fallback, generated summary baselines, handed
// manual edits, dispatch deadline, and failure backoff.
type MemoryState struct {
	Owner                  kernel.OwnerID
	ScopeID                string
	EnabledAt              *time.Time
	ResetEpoch             int64
	ActiveRunID            kernel.RunID
	Active                 ActiveTarget
	LastToolModel          string
	LastTokens             map[string]string
	LastGeneratedSummaries map[string]string
	HandedEdits            map[string]HandedEdit
	DispatchDeadline       *time.Time
	BackoffUntil           *time.Time
	FailCount              int64
	LastRunAt              *time.Time
}

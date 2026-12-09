package domain

import (
	"crypto/sha256"
	"encoding/hex"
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

	// MaxManualDiffPageBytes is the maximum byte length of a manual summary
	// edit diff delivered in a single maintenance pass.
	MaxManualDiffPageBytes = 24_000

	// MaxInlineObservedSummaryBytes is the maximum byte length of an observed
	// manual summary stored inline in memory_state.handed_edits_json. Larger
	// summaries are stored as immutable content-addressed snapshots referenced
	// via HandedEdit.ObservedRef so no user edit is ever skipped or truncated.
	MaxInlineObservedSummaryBytes = 256 * 1024

	// ManualEditSnapshotPrefix holds immutable content-addressed snapshots of
	// oversized (>256 KiB) manual summary edits until Refresh retires them.
	// Uses a non-dot prefix so local rootfs path validation and WalkDir treat it
	// identically to cloud space while remaining outside global/ and sections/.
	ManualEditSnapshotPrefix = "_internal/manual-edits/"

	// AdoptedRefBaselineMarker is the non-empty fallback marker stored in
	// last_generated_summaries_json if an oversized (>256 KiB) manual summary
	// has no inline prefix available. Normal oversized handoffs populate
	// HandedEdit.ObservedPrefix (up to MaxRollbackBaselinePrefixBytes) so older
	// binaries still see real user text on rollback.
	AdoptedRefBaselineMarker = "- [adopted external manual summary baseline]\n"

	// MaxRollbackBaselinePrefixBytes is the UTF-8 prefix length stored in
	// last_generated_summaries_json when adopting an oversized (>256 KiB)
	// manual edit via AdoptedRef, preserving readable user text for rollback
	// while current binaries read the full AdoptedRef snapshot first.
	MaxRollbackBaselinePrefixBytes = 16 * 1024
)

// RollbackBaselinePrefix returns up to MaxRollbackBaselinePrefixBytes of
// content on a valid UTF-8 boundary (falling back to AdoptedRefBaselineMarker
// only if empty) for rollback-safe storage in last_generated_summaries_json.
func RollbackBaselinePrefix(content string) string {
	if content == "" {
		return AdoptedRefBaselineMarker
	}
	if len(content) <= MaxRollbackBaselinePrefixBytes {
		return content
	}
	chunk, _ := SliceUTF8Page(content, 0, MaxRollbackBaselinePrefixBytes)
	if chunk == "" {
		return AdoptedRefBaselineMarker
	}
	return chunk
}

// ManualEditSectionSnapshotPrefix returns the per-section snapshot directory
// prefix under ManualEditSnapshotPrefix. Global uses global/ and named sections
// use sections/<name>/ so identical bodies across sections never collide even
// if a section is named "global".
func ManualEditSectionSnapshotPrefix(section string) string {
	if section == "" || section == GlobalSectionID {
		return ManualEditSnapshotPrefix + GlobalDir + "/"
	}
	return ManualEditSnapshotPrefix + SectionsPrefix + section + "/"
}

// ManualEditSnapshotPath returns a unique snapshot relative path under
// ManualEditSectionSnapshotPrefix(section) for an oversized manual summary
// body. Passing a non-empty uniqueID ensures a newly prepared snapshot never
// shares a path with an earlier retired snapshot for identical bytes.
func ManualEditSnapshotPath(section, content, uniqueID string) string {
	sum := sha256.Sum256([]byte(content))
	base := ManualEditSectionSnapshotPrefix(section) + hex.EncodeToString(sum[:])
	if uniqueID == "" {
		return base + ".md"
	}
	return base + "-" + uniqueID + ".md"
}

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

// ListedFile is one entry returned by Cloud.List: its content/entry token and
// last modification time (zero when unavailable).
type ListedFile struct {
	Token   string
	ModTime time.Time
}

// InitCreatedAt chooses a grounded initial created_at timestamp for a card
// stats row without writing year 0001 on zero ModTime or allowing future file
// modification times to exceed fallback.
func InitCreatedAt(fallback, mtime time.Time) time.Time {
	if !mtime.IsZero() && mtime.Before(fallback) {
		return mtime
	}
	return fallback
}

// CardStats tracks rebuildable usage timestamps for one card relative to the
// memory root (zero pseudo-URIs). ReadCount, CitedCount, and FrontpageHidden
// remain readable during rolling upgrade from the previous release and are no
// longer written.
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

// PendingSummaryPublish records an in-flight desktop summary write between Tx1
// (intent registration) and Tx2 (baseline commit) so a crash after disk rename
// self-heals cleanly and Reset fences any stale writer before rename.
type PendingSummaryPublish struct {
	ResetEpoch   int64  `json:"reset_epoch,omitempty"`
	BaseToken    string `json:"base_token,omitempty"`
	FileExpected string `json:"file_expected,omitempty"`
	TargetToken  string `json:"target_token"`
	TargetText   string `json:"target_text"`
}

// HandedEdit records an owner manual summary edit handed to the active
// librarian run, pinned to the baseline token, observed content, delivery
// progress, and run ID observed at handoff time so stale or incomplete records
// are never blindly adopted. After a succeeded run completes full delivery,
// Adopted/AdoptedToken preserve the adopted baseline marker until Refresh
// publishes the replacement card-only summary.
type HandedEdit struct {
	RunID                 kernel.RunID `json:"run_id,omitempty"`
	BaseToken             string       `json:"base,omitempty"`
	ObservedToken         string       `json:"token"`
	ObservedText          string       `json:"text,omitempty"`
	ObservedRef           string       `json:"observed_ref,omitempty"`
	ObservedPrefix        string       `json:"observed_prefix,omitempty"`
	DeliveredBytes        int          `json:"delivered_bytes,omitempty"`
	PendingDeliveredBytes int          `json:"pending_delivered_bytes,omitempty"`
	TotalBytes            int          `json:"total_bytes,omitempty"`
	Adopted               bool         `json:"adopted,omitempty"`
	AdoptedToken          string       `json:"adopted_token,omitempty"`
	AdoptedRef            string       `json:"adopted_ref,omitempty"`
	HasRevertBase         bool         `json:"has_revert_base,omitempty"`
	RevertFromText        string       `json:"revert_from_text,omitempty"`
	RevertFromRef         string       `json:"revert_from_ref,omitempty"`
	RetiredRefs           []string     `json:"retired_refs,omitempty"`
}

// Complete reports whether this handed edit proves the entire diff was
// delivered (TotalBytes > 0 and DeliveredBytes == TotalBytes). Legacy records
// lacking TotalBytes return false and are never adopted without re-delivery.
func (h HandedEdit) Complete() bool {
	return h.TotalBytes > 0 && h.DeliveredBytes == h.TotalBytes
}

// EffectiveAdoptedToken returns the adopted summary token represented by h,
// whether stored directly on an idle Adopted marker or carried forward across a
// subsequent run handoff.
func (h HandedEdit) EffectiveAdoptedToken() string {
	if h.AdoptedToken != "" {
		return h.AdoptedToken
	}
	if h.Adopted {
		return h.ObservedToken
	}
	return ""
}

// EffectiveAdoptedRef returns the immutable snapshot path of the adopted
// baseline when the adopted summary exceeded MaxInlineObservedSummaryBytes.
func (h HandedEdit) EffectiveAdoptedRef() string {
	if h.AdoptedRef != "" {
		return h.AdoptedRef
	}
	if h.Adopted {
		return h.ObservedRef
	}
	return ""
}

// MemoryState is the per-(owner, scope_id) runtime baseline stored in
// memory_state: single-writer active_run_id lock with its target, reset_epoch
// fence, generated summary baselines, handed manual edits, in-flight desktop
// pending publishes, and failure backoff.
type MemoryState struct {
	Owner                  kernel.OwnerID
	ScopeID                string
	EnabledAt              *time.Time
	ResetEpoch             int64
	ActiveRunID            kernel.RunID
	Active                 ActiveTarget
	LastTokens             map[string]string
	LastGeneratedSummaries map[string]string
	HandedEdits            map[string]HandedEdit
	PendingPublish         map[string]PendingSummaryPublish
	BackoffUntil           *time.Time
	FailCount              int64
	LastRunAt              *time.Time
}

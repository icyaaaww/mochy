package data

import (
	"errors"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
)

const cursorCols = `owner, scope_id, branch_id, inherited_parent_branch, inherited_up_to_seq,
	branch_up_to_seq, last_run_model, due_at, tainted, closed, reset_epoch`

func scanCursor(sc interface{ Scan(...any) error }) (domain.Cursor, error) {
	var (
		c      domain.Cursor
		owner  string
		branch string
		parent string
	)
	err := sc.Scan(
		&owner, &c.ScopeID, &branch, &parent, &c.InheritedUpToSeq,
		&c.BranchUpToSeq, &c.LastRunModel, &c.DueAt, &c.Tainted, &c.Closed, &c.ResetEpoch,
	)
	if err != nil {
		return domain.Cursor{}, err
	}
	c.Owner = kernel.OwnerID(owner)
	c.BranchID = kernel.BranchID(branch)
	c.InheritedParentBranch = kernel.BranchID(parent)
	return c, nil
}

// GetCursor reads the dual-segment extraction cursor for (owner, scope_id, branch_id).
func (s *V2Store) GetCursor(o kernel.OwnerID, scopeID string, branchID kernel.BranchID) (domain.Cursor, bool, error) {
	sc := domain.NormalizeScopeID(scopeID)
	c, err := scanCursor(s.q().QueryRow(
		`SELECT `+cursorCols+` FROM memory_cursors WHERE owner = ? AND scope_id = ? AND branch_id = ?`,
		string(o), sc, string(branchID),
	))
	if errors.Is(err, store.ErrNotFound) {
		return domain.Cursor{}, false, nil
	}
	return c, err == nil, wrap("read cursor", err)
}

// InitForkCursor creates a child branch's dual-segment cursor from its fork
// branch's cursor inside the scope lock. Child BranchUpToSeq always starts at 0
// while InheritedParentBranch + InheritedUpToSeq track ancestor coverage up to
// forkSeq. Idempotent on replay (returns the stored cursor if already present).
func (s *V2Store) InitForkCursor(o kernel.OwnerID, scopeID string, childBranch, forkBranch kernel.BranchID, forkSeq kernel.Seq) (domain.Cursor, error) {
	sc := domain.NormalizeScopeID(scopeID)
	if err := s.LockScope(o, sc); err != nil {
		return domain.Cursor{}, err
	}
	epoch, err := s.currentEpoch(o, sc)
	if err != nil {
		return domain.Cursor{}, err
	}
	var parentPtr *domain.Cursor
	if forkBranch != "" {
		parent, found, err := s.GetCursor(o, sc, forkBranch)
		if err != nil {
			return domain.Cursor{}, err
		}
		if found {
			parentPtr = &parent
		}
	}
	child := domain.ForkCursor(parentPtr, o, sc, childBranch, forkBranch, forkSeq, epoch)
	if _, err := s.q().Exec(`INSERT INTO memory_cursors
(owner, scope_id, branch_id, inherited_parent_branch, inherited_up_to_seq, branch_up_to_seq,
 last_run_model, due_at, tainted, closed, reset_epoch)
VALUES (?, ?, ?, ?, ?, ?, '', NULL, ?, ?, ?)
ON CONFLICT (owner, scope_id, branch_id) DO NOTHING`,
		string(child.Owner), child.ScopeID, string(child.BranchID),
		string(child.InheritedParentBranch), child.InheritedUpToSeq, child.BranchUpToSeq,
		child.Tainted, child.Closed, child.ResetEpoch,
	); err != nil {
		return domain.Cursor{}, wrap("init fork cursor", err)
	}
	stored, _, err := s.GetCursor(o, sc, childBranch)
	return stored, err
}

// ScheduleBranchDue serializes on (owner, scope_id) via LockScope, sets the
// branch's due_at (the latest activity decides how long the branch idles;
// tainted and closed branches stay unscheduled), updates last_run_model when
// non-empty, and computes the scope-wide min(due_at) under the same lock.
func (s *V2Store) ScheduleBranchDue(o kernel.OwnerID, scopeID string, branchID kernel.BranchID, dueAt time.Time, lastRunModel string) (*time.Time, error) {
	sc := domain.NormalizeScopeID(scopeID)
	if err := s.LockScope(o, sc); err != nil {
		return nil, err
	}
	epoch, err := s.currentEpoch(o, sc)
	if err != nil {
		return nil, err
	}
	if _, err := s.q().Exec(`INSERT INTO memory_cursors
(owner, scope_id, branch_id, last_run_model, due_at, tainted, closed, reset_epoch)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (owner, scope_id, branch_id) DO UPDATE SET
	last_run_model = CASE WHEN excluded.last_run_model <> '' THEN excluded.last_run_model ELSE memory_cursors.last_run_model END,
	due_at = CASE
		WHEN memory_cursors.closed = ? AND memory_cursors.tainted = ? THEN excluded.due_at
		ELSE NULL
	END,
	reset_epoch = excluded.reset_epoch`,
		string(o), sc, string(branchID), lastRunModel, dueAt, false, false, epoch,
		false, false,
	); err != nil {
		return nil, wrap("schedule branch due", err)
	}
	return s.MinDueAt(o, sc)
}

// AdvanceCursor commits librarian extraction progress for branchID fenced by
// expectedEpoch, under LockScope. branch_up_to_seq advances monotonically,
// due_at is updated to nextDueAt (nil when caught up; forced nil if tainted or
// closed), and the remaining scope-wide min(due_at) is returned.
func (s *V2Store) AdvanceCursor(o kernel.OwnerID, scopeID string, branchID kernel.BranchID, newBranchUpToSeq kernel.Seq, nextDueAt *time.Time, expectedEpoch int64) (*time.Time, error) {
	sc := domain.NormalizeScopeID(scopeID)
	if err := s.LockScope(o, sc); err != nil {
		return nil, err
	}
	epoch, err := s.currentEpoch(o, sc)
	if err != nil {
		return nil, err
	}
	if epoch != expectedEpoch {
		return nil, domain.ErrEpochMismatch
	}
	if _, err := s.q().Exec(`INSERT INTO memory_cursors
(owner, scope_id, branch_id, branch_up_to_seq, due_at, tainted, closed, reset_epoch)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (owner, scope_id, branch_id) DO UPDATE SET
	branch_up_to_seq = CASE
		WHEN excluded.branch_up_to_seq > memory_cursors.branch_up_to_seq THEN excluded.branch_up_to_seq
		ELSE memory_cursors.branch_up_to_seq
	END,
	due_at = CASE
		WHEN memory_cursors.closed = ? AND memory_cursors.tainted = ? THEN excluded.due_at
		ELSE NULL
	END,
	reset_epoch = excluded.reset_epoch`,
		string(o), sc, string(branchID), newBranchUpToSeq, nextDueAt, false, false, expectedEpoch,
		false, false,
	); err != nil {
		return nil, wrap("advance cursor", err)
	}
	return s.MinDueAt(o, sc)
}

// MarkCursorTainted freezes automatic extraction on branchID, clears its due_at,
// and returns the remaining scope-wide min(due_at).
func (s *V2Store) MarkCursorTainted(o kernel.OwnerID, scopeID string, branchID kernel.BranchID) (*time.Time, error) {
	sc := domain.NormalizeScopeID(scopeID)
	if err := s.LockScope(o, sc); err != nil {
		return nil, err
	}
	epoch, err := s.currentEpoch(o, sc)
	if err != nil {
		return nil, err
	}
	if _, err := s.q().Exec(`INSERT INTO memory_cursors
(owner, scope_id, branch_id, due_at, tainted, closed, reset_epoch)
VALUES (?, ?, ?, NULL, ?, ?, ?)
ON CONFLICT (owner, scope_id, branch_id) DO UPDATE SET
	tainted = ?,
	due_at = NULL`,
		string(o), sc, string(branchID), true, false, epoch, true,
	); err != nil {
		return nil, wrap("mark cursor tainted", err)
	}
	return s.MinDueAt(o, sc)
}

// MarkCursorClosed marks branchID closed, clears its due_at, and returns the
// remaining scope-wide min(due_at).
func (s *V2Store) MarkCursorClosed(o kernel.OwnerID, scopeID string, branchID kernel.BranchID) (*time.Time, error) {
	sc := domain.NormalizeScopeID(scopeID)
	if err := s.LockScope(o, sc); err != nil {
		return nil, err
	}
	epoch, err := s.currentEpoch(o, sc)
	if err != nil {
		return nil, err
	}
	if _, err := s.q().Exec(`INSERT INTO memory_cursors
(owner, scope_id, branch_id, due_at, tainted, closed, reset_epoch)
VALUES (?, ?, ?, NULL, ?, ?, ?)
ON CONFLICT (owner, scope_id, branch_id) DO UPDATE SET
	closed = ?,
	due_at = NULL`,
		string(o), sc, string(branchID), false, true, epoch, true,
	); err != nil {
		return nil, wrap("mark cursor closed", err)
	}
	return s.MinDueAt(o, sc)
}

// MinDueAt returns the earliest due_at among active (non-closed, non-tainted)
// cursors in (owner, scope_id), or nil when none are scheduled.
func (s *V2Store) MinDueAt(o kernel.OwnerID, scopeID string) (*time.Time, error) {
	sc := domain.NormalizeScopeID(scopeID)
	var minDue *time.Time
	err := s.q().QueryRow(
		`SELECT MIN(due_at) FROM memory_cursors WHERE owner = ? AND scope_id = ? AND due_at IS NOT NULL AND closed = ? AND tainted = ?`,
		string(o), sc, false, false,
	).Scan(&minDue)
	if err != nil {
		return nil, wrap("min due_at", err)
	}
	return minDue, nil
}

// ListDueCursors lists at most limit active cursors due at or before asOf.
// Set oldestFirst=true to serve the oldest backlog first (anti-starvation), or
// false to serve the newest active branches first.
func (s *V2Store) ListDueCursors(o kernel.OwnerID, scopeID string, asOf time.Time, oldestFirst bool, limit int) ([]domain.Cursor, error) {
	if limit <= 0 {
		return nil, nil
	}
	sc := domain.NormalizeScopeID(scopeID)
	order := `ORDER BY due_at DESC, branch_id DESC`
	if oldestFirst {
		order = `ORDER BY due_at ASC, branch_id ASC`
	}
	rows, err := s.q().Query(
		`SELECT `+cursorCols+` FROM memory_cursors
WHERE owner = ? AND scope_id = ? AND due_at IS NOT NULL AND due_at <= ? AND closed = ? AND tainted = ?
`+order+` LIMIT ?`,
		string(o), sc, asOf, false, false, int64(limit),
	)
	if err != nil {
		return nil, wrap("list due cursors", err)
	}
	defer rows.Close()
	var out []domain.Cursor
	for rows.Next() {
		c, err := scanCursor(rows)
		if err != nil {
			return nil, wrap("scan due cursor", err)
		}
		out = append(out, c)
	}
	return out, wrap("list due cursors", rows.Err())
}

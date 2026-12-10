// Package domain holds the activity projection rules: the Entry fold over
// the changes writers hand over in their own transaction, ReadReceipt, the
// per-tree list views and the pure rules shared by list and stream reads.
package domain

import "errors"

var (
	// ErrEntryNotFound is a read mark on a missing, deleted or foreign
	// branch or tree.
	ErrEntryNotFound = errors.New("activity: entry not found")
	// ErrVersionConflict is a failed rev CAS on a ReadReceipt.
	ErrVersionConflict = errors.New("activity: version conflict")
	// ErrInvalidSnapshot is a stored shape no command produces.
	ErrInvalidSnapshot = errors.New("activity: invalid snapshot")
	// ErrInvalidCursor is a malformed keyset pagination cursor.
	ErrInvalidCursor = errors.New("activity: invalid cursor")
)

// Package app holds the capture use cases and the ports they call.
package app

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/mochyai/mochy/internal/capture/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// Version is a row version for CAS; 0 means the row does not exist.
type Version int64

var ErrVersionConflict = errors.New("capture: version conflict")

// ConsentRepo stores ledgers with version CAS. Get of a missing ledger is
// the zero ledger at version 0. Save writes evs and the account-pref-changed
// Hint in its transaction and fails with ErrVersionConflict.
type ConsentRepo interface {
	Get(ctx context.Context, owner kernel.OwnerID) (domain.ConsentLedger, Version, error)
	Save(ctx context.Context, l domain.ConsentLedger, expected Version, evs []domain.ConsentEvent) error
}

// PrefHints yields owners whose consent may have changed, and "" after a
// reconnect, when any may have; hints may be lost or repeated and only
// invalidate caches. Subscribe is live once it returns; the channel closes
// when ctx ends.
type PrefHints interface {
	Subscribe(ctx context.Context) <-chan kernel.OwnerID
}

// RecordingStore keeps one bundle and one index row per recording.
type RecordingStore interface {
	// Put writes the bundle, then the whole row by id. A repeated Put
	// replaces the recording but keeps its name, notes and regression. It
	// sorts events by (At, Sequence).
	Put(ctx context.Context, c domain.Capture, events []domain.Event) error
	// List returns one page and the cursor of the next; nil on the last page.
	List(ctx context.Context, q domain.CaptureQuery) ([]domain.Capture, *domain.CaptureCursor, error)
	// Bundle opens the stored gzip bundle as it is.
	Bundle(ctx context.Context, id string) (io.ReadCloser, error)
	Annotate(ctx context.Context, id, name, notes string, regression bool) error
	// Sweep deletes rows started before cutoff, then every bundle of a UTC
	// day before cutoff's, rows or not. Both steps are idempotent; nothing
	// is locked.
	Sweep(ctx context.Context, cutoff time.Time) error
}

// TreeOwner is conversation's tree owner read; an upload asks it which
// trees are the caller's. A missing or deleted tree is
// conversation/domain.ErrTreeNotFound.
type TreeOwner interface {
	TreeOwner(ctx context.Context, tree kernel.TreeID) (kernel.OwnerID, error)
}

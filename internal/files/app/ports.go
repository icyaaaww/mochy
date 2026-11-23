// Package app holds the files use cases, one type each, and the ports they
// need: Transactor, Binder and Store for state, Blobs for bytes, Clock for
// time. Blob I/O never happens inside a transaction.
package app

import (
	"context"
	"io"
	"time"

	"github.com/mochyai/mochy/internal/blob"
	"github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// Transactor opens a use case's own transaction; store.DB is one. An error
// from fn rolls everything back. fn does no blob or other external I/O.
// Calls do not nest. A commit-unknown error is passed up as is; callers
// retry, and every use case is idempotent under retry (D-r3-3).
type Transactor interface {
	InTx(ctx context.Context, fn func(ctx context.Context, tx store.Tx) error, opts ...store.TxOption) error
}

// txRepos runs fn in one Tx of t with the Store b binds to it.
type txRepos struct {
	t Transactor
	b Binder
}

func (a txRepos) do(ctx context.Context, fn func(s Store) error) error {
	return a.t.InTx(ctx, func(ctx context.Context, tx store.Tx) error { return fn(a.b.Bind(ctx, tx)) })
}

// Version is the CAS version of an object row. A new row is written with
// Expected 0 and starts at 1; each write adds 1.
type Version int64

// firstVersion is the version of a row just inserted.
const firstVersion Version = 1

// Store is bound to one transaction and takes no ctx. Another owner's rows
// read as domain.ErrNotFound. Every Apply write is a CAS: objects by
// Version, entries by EntryToken; a failed CAS or a unique clash is
// domain.ErrVersionConflict.
type Store interface {
	Object(owner kernel.OwnerID, id domain.ObjectID) (domain.Object, Version, error)
	ObjectByIdem(owner kernel.OwnerID, idemKey string) (domain.Object, Version, error)
	// ObjectByKey reads the named attachment stored under key; an
	// (owner, key) pair holds at most one, and an insert that clashes is
	// domain.ErrVersionConflict.
	ObjectByKey(owner kernel.OwnerID, key string) (domain.Object, Version, error)
	// Objects returns the rows found, in no order; missing IDs are skipped.
	Objects(owner kernel.OwnerID, ids []domain.ObjectID) ([]domain.Object, error)
	Entry(owner kernel.OwnerID, p domain.Path) (domain.SpaceEntry, error)
	// Entries returns the entries found among ps.
	Entries(owner kernel.OwnerID, ps []domain.Path) (map[domain.Path]domain.EntryView, error)
	// ListEntries pages the entries below dir in path order, and the direct
	// subdirectories of dir that hold entries.
	ListEntries(owner kernel.OwnerID, dir domain.Path, cursor string, limit int) ([]domain.EntryView, []domain.Path, string, error)
	// Level reads the entries directly in dir in path order, and dir's
	// direct subdirectories: those holding entries and those of a folder
	// made below dir.
	Level(owner kernel.OwnerID, dir domain.Path) ([]domain.EntryView, []domain.Path, error)
	// Folders reads the folders made below dir, in path order.
	Folders(owner kernel.OwnerID, dir domain.Path) ([]domain.Path, error)
	// PutFolder records an empty folder, idempotently; DropFolders forgets
	// dir and every folder below it.
	PutFolder(owner kernel.OwnerID, p domain.Path) error
	DropFolders(owner kernel.OwnerID, dir domain.Path) error
	// EnsureSpaceID returns owner's cloud space ID, creating it with
	// candidate at now when owner does not have one yet.
	EnsureSpaceID(owner kernel.OwnerID, candidate string, now time.Time) (string, error)
	Apply(ch Changes) error
}

// Changes is one atomic write set.
type Changes struct {
	Objects     []ObjectWrite
	Entries     []EntryWrite
	DropObjects []ObjectRef
	// Reclaim is queued by the Binder's Store after the rows, not written
	// by Rows; it is idempotent per (ID, Stage).
	Reclaim []ReclaimAt
}

// ObjectWrite inserts (Expected 0) or updates an object row. IdemKey is
// stored on insert only.
type ObjectWrite struct {
	Obj      domain.Object
	Expected Version
	IdemKey  string
}

// EntryWrite upserts Entry, or deletes the entry at (Owner, Path) when
// Delete is set, on condition that the entry is at Expected ("" = absent).
type EntryWrite struct {
	Owner    kernel.OwnerID
	Entry    domain.EntryView
	Path     domain.Path
	Expected domain.EntryToken
	Delete   bool
}

// ObjectRef deletes an object row at Expected.
type ObjectRef struct {
	Owner    kernel.OwnerID
	ID       domain.ObjectID
	Expected Version
}

// Stage is which reclaim item a job runs.
type Stage string

const (
	StagePending  Stage = "pending"
	StageReleased Stage = "released"
)

// ReclaimAt schedules the reclaim job of (ID, Stage) at At.
type ReclaimAt struct {
	Owner kernel.OwnerID
	ID    domain.ObjectID
	Stage Stage
	At    time.Time
}

// Blobs is the subset of blob.Store files calls, method for method, so
// providers satisfy it directly.
type Blobs interface {
	Put(ctx context.Context, key string, r io.Reader, o blob.PutOpts) (blob.Info, error)
	Get(ctx context.Context, key string, o blob.GetOpts) (io.ReadCloser, blob.Info, error)
	Stat(ctx context.Context, key string) (blob.Info, error)
	Delete(ctx context.Context, key string) error
	SignedURL(ctx context.Context, key string, o blob.SignOpts) (blob.Signed, error)
}

var _ Blobs = blob.Store(nil)

// Clock is the part of kernel.Clock the use cases call.
type Clock interface{ Now() time.Time }

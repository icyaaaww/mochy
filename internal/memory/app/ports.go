// Package app is memory's use cases: the switch, the per-run snapshot and
// its context injection, the pipeline's four work kinds (generate, stage 1,
// consolidate, reset) and their scheduling on work, the memory tools'
// backend, citations, readiness and reset.
package app

import (
	"context"
	"errors"
	"iter"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
)

var (
	// ErrVersionConflict is a lost switch CAS.
	ErrVersionConflict = errors.New("memory: version conflict")
	// ErrBusy is a reset refused while a consolidation or another reset of
	// the owner runs.
	ErrBusy = errors.New("memory consolidation is running")
	// ErrOff is a memory tool called by a run that does not use memory.
	ErrOff = errors.New("memory is off for this run")
)

// Repos are memory's tables bound to one Tx.
type Repos struct {
	Settings SettingsRepo
	State    StateRepo
}

// Binder returns the Repos bound to tx; memory/data's Binder is one.
type Binder func(tx store.Tx) Repos

type txRepos struct {
	db store.DB
	b  Binder
}

func (a txRepos) do(ctx context.Context, fn func(Repos) error) error {
	return a.db.InTx(ctx, func(ctx context.Context, tx store.Tx) error { return fn(a.b(tx)) })
}

// SettingsRepo reads a missing row as domain.NewSettings. Save is a
// version CAS (ErrVersionConflict) and emits the account-pref-changed
// Hint in the same Tx.
type SettingsRepo interface {
	Get(ctx context.Context, o kernel.OwnerID) (domain.MemorySettings, uint64, error)
	Save(ctx context.Context, s domain.MemorySettings, base uint64) error
}

// Thread is the memory state of one session (branch): its source id, the
// mode fixed when memory first meets it ("enabled", "disabled" or
// "polluted"), its kind and its pinned context, nil until pinned.
type Thread struct {
	Owner    kernel.OwnerID
	Branch   kernel.BranchID
	Source   string
	Mode     string
	Delegate bool
	Context  []string
}

// The thread modes.
const (
	ModeEnabled  = "enabled"
	ModeDisabled = "disabled"
	ModePolluted = "polluted"
)

// RunUse is how one run uses memory, fixed at its first attempt and kept
// for every later one. Fragments is the context it was shown. It is
// stored as JSON; the keys are the Go field names it was first stored
// under.
type RunUse struct {
	Context   bool     `json:"Context"`
	Generate  bool     `json:"Generate"`
	Tools     bool     `json:"Tools"`
	Fragments []string `json:"Fragments"`
}

// StateRepo is the pipeline state in one Tx. Times are unix seconds of the
// caller's clock. Every write of an owner's pipeline state holds LockUser
// first, so they run one at a time per owner on both engines.
type StateRepo interface {
	LockUser(o kernel.OwnerID) error
	// Epoch is the owner's reset count: work queued under an older one
	// ends without writing.
	Epoch(o kernel.OwnerID) (int64, error)
	Watermark(o kernel.OwnerID, thread string) (int64, bool, error)
	CompleteStage1(o kernel.OwnerID, thread string, watermark int64, out *domain.Stage1Result, now int64) error
	MarkStage1(o kernel.OwnerID, thread string, watermark int64) error
	CompletePhase2(o kernel.OwnerID, selected []domain.Stage1Key, cooldown time.Duration, now int64) error
	DelayPhase2(o kernel.OwnerID, d time.Duration, now int64) error
	NotBefore(o kernel.OwnerID) (int64, error)
	Selected(o kernel.OwnerID, thread string) (bool, error)
	// SelectKeys are the keys of at most limit eligible outputs used or
	// updated since cutoff, by usage, from offset; Output reads one exact
	// version, false when it changed.
	SelectKeys(o kernel.OwnerID, cutoff int64, limit, offset int) ([]domain.Stage1Key, error)
	Output(o kernel.OwnerID, k domain.Stage1Key) (domain.Stage1Output, bool, error)
	Prune(o kernel.OwnerID, cutoff int64, limit int) (int64, error)
	RecordUsage(o kernel.OwnerID, threads []string, now int64) error
	MaxThreadCount(o kernel.OwnerID) (int, error)
	// Clear removes the owner's outputs, watermarks, count, pacing and
	// baseline and advances the epoch.
	Clear(o kernel.OwnerID) error
	// Baseline is the memory root as the last consolidation published it,
	// nil before any.
	Baseline(o kernel.OwnerID) (map[string][]byte, error)
	SaveBaseline(o kernel.OwnerID, files map[string][]byte) error
	Thread(o kernel.OwnerID, b kernel.BranchID) (Thread, bool, error)
	ThreadBySource(o kernel.OwnerID, source string) (Thread, bool, error)
	// AddThread inserts t unless the branch has a row; PinContext fixes the
	// context unless one is pinned. Both return the row as stored.
	AddThread(t Thread) (Thread, error)
	PinContext(o kernel.OwnerID, b kernel.BranchID, fragments []string) (Thread, error)
	Pollute(o kernel.OwnerID, b kernel.BranchID) error
	// SaveRun records a run's use unless one is recorded and returns the
	// recorded one.
	SaveRun(run kernel.RunID, o kernel.OwnerID, u RunUse) (RunUse, error)
	Run(run kernel.RunID) (RunUse, bool, error)
	// Restore inserts s's rows as given; a row already stored is an error.
	Restore(s RestoredState) error
}

// Cloud is the owner's memory root in the cloud space: whole-file reads,
// conditional writes and deletes by entry token ("" is absent), and a
// recursive listing of every entry with its token. Read and Delete report
// a missing file as fs.ErrNotExist; a lost condition is ErrConflict.
// CloudWrite publishes prepared bytes in the caller's transaction.
type CloudWrite func(context.Context, store.Tx) error

type Cloud interface {
	PrepareWrite(ctx context.Context, o kernel.OwnerID, p string, data []byte, expected string) (CloudWrite, error)
	List(ctx context.Context, o kernel.OwnerID) (map[string]string, error)
	Read(ctx context.Context, o kernel.OwnerID, p string) ([]byte, string, error)
	Write(ctx context.Context, o kernel.OwnerID, p string, data []byte, expected string) error
	Delete(ctx context.Context, o kernel.OwnerID, p string, expected string) error
}

// ErrConflict is a cloud write whose expected token no longer holds.
var ErrConflict = errors.New("memory: cloud entry changed")

// Sources is the conversation store as memory reads it.
type Sources interface {
	// Records yields b's stored nodes along its path newest first,
	// omitting any larger than domain.MaxRecordBytes; the caller stops
	// the walk once it has enough. A deleted branch yields
	// ErrSourceGone.
	Records(ctx context.Context, o kernel.OwnerID, b kernel.BranchID) iter.Seq2[wire.Node, error]
	// Lineage is b's tree row: its kind, the branch it forked from ("" for
	// none), and whether it is gone.
	Lineage(ctx context.Context, o kernel.OwnerID, tree kernel.TreeID, b kernel.BranchID) (Lineage, error)
	// Alive reports whether b exists and is not deleted.
	Alive(ctx context.Context, o kernel.OwnerID, b kernel.BranchID) (bool, error)
	// Recent are o's live user sessions but except whose last activity
	// is within [from, to], newest first, at most limit.
	Recent(ctx context.Context, o kernel.OwnerID, except kernel.BranchID, from, to time.Time, limit int) ([]Activity, error)
}

// Activity is a session and the time of its last activity.
type Activity struct {
	Branch kernel.BranchID
	At     time.Time
}

// Lineage is a branch's place in its tree.
type Lineage struct {
	Delegate bool
	Parent   kernel.BranchID
}

// ErrSourceGone is a source branch that was deleted.
var ErrSourceGone = errors.New("memory: source deleted")

// Models runs the pipeline's model calls on the owner's model route, each
// fenced by lease. Consolidate returns only once its agent and tools have
// stopped writing w.
type Models interface {
	// ContextWindow is the model's window in tokens, 0 when unknown.
	ContextWindow(ctx context.Context, o kernel.OwnerID, model string) int
	// Extract makes one stage-1 call and returns the reply text.
	Extract(ctx context.Context, c Call, instruction string, inputs []string) (string, error)
	Consolidate(ctx context.Context, c Call, w *domain.Workspace, prompt string) error
}

// Call is who a pipeline model call is for and under which lease.
type Call struct {
	Owner kernel.OwnerID
	Model string
	Lease kernel.LeaseRef
}

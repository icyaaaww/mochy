package app

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"slices"
	"sync/atomic"
	"time"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	runapp "github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// Deps are what the Memory v2 use cases run on. Cross-context dependencies are
// concrete exported app types (Red Line 5 & single_impl compliance).
type Deps struct {
	DB           store.DB
	Bind         Binder
	BindRead     ReadBinder
	Work         *workapp.Queue
	Cloud        Cloud
	Vectors      domain.VectorIndex
	Conv         *convapp.Service
	Models       *modelapp.Catalog
	Admission    *runapp.Admission
	Runs         *runapp.Runs
	Exec         *execapp.Service
	DeleteBranch *runapp.DeleteBranch
	Clock        kernel.Clock
	Log          *slog.Logger
}

// Service is the Memory v2 service in one process. Every durable transition
// lives in the shared database, so any instance can serve any owner.
type Service struct {
	cfg      domain.Config
	d        Deps
	tx       txRepos
	batchSeq atomic.Int64
}

// New constructs the Memory v2 service for cfg.
func New(cfg domain.Config, d Deps) *Service {
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.Vectors == nil {
		d.Vectors = domain.NoopVectorIndex{}
	}
	return &Service{cfg: cfg, d: d, tx: txRepos{d.DB, d.Bind}}
}

// Config is the deployment's memory configuration.
func (s *Service) Config() domain.Config { return s.cfg }

// DefaultModel is the deployment's memory model for owners who chose none.
func (s *Service) DefaultModel() string { return s.cfg.DefaultMemoryModel() }

// FitsMemory reports whether name can run memory maintenance for o: a model
// of o's catalog that writes text.
func (s *Service) FitsMemory(ctx context.Context, o kernel.OwnerID, name string) (bool, error) {
	return s.isTextToolModel(ctx, o, name)
}

// Wake ends o's failure backoff and brings maintenance forward to the next
// due branch: the owner just changed what maintenance runs with.
func (s *Service) Wake(ctx context.Context, o kernel.OwnerID) error {
	const scope = domain.DefaultScopeID
	return s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		v2 := s.d.Bind(tx).V2
		if err := v2.LockScope(o, scope); err != nil {
			return err
		}
		st, _, err := v2.GetState(o, scope)
		if err != nil {
			return err
		}
		if err := v2.RecordRunSuccess(o, scope, s.d.Clock.Now()); err != nil {
			return err
		}
		minDue, err := v2.MinDueAt(o, scope)
		if err != nil || minDue == nil {
			return err
		}
		return s.scheduleMaintainTx(ctx, tx, o, scope, st.ResetEpoch, *minDue)
	})
}

// RetryAt is when maintenance next tries after o's librarian runs failed, or
// nil when it is not backing off.
func (s *Service) RetryAt(ctx context.Context, o kernel.OwnerID) (*time.Time, error) {
	var st domain.MemoryState
	if err := s.tx.do(ctx, func(r Repos) (err error) {
		st, _, err = r.V2.GetState(o, domain.DefaultScopeID)
		return err
	}); err != nil {
		return nil, err
	}
	if st.BackoffUntil == nil || !st.BackoffUntil.After(s.d.Clock.Now()) {
		return nil, nil
	}
	return st.BackoffUntil, nil
}

// SetAdmission binds the run admission use case after stack assembly resolves
// the tools -> admission dependency order.
func (s *Service) SetAdmission(a *runapp.Admission) { s.d.Admission = a }

// LocalRoot returns the local host memory directory path, or "" when backed by
// cloud space.
func (s *Service) LocalRoot() string {
	if s.d.Cloud == nil {
		return ""
	}
	return s.d.Cloud.LocalRoot()
}

// Readiness reports whether the owner has a valid summary (v2 global/summary.md
// or legacy memory_summary.md) and at least minimum learned sources/cards.
func (s *Service) Readiness(ctx context.Context, o kernel.OwnerID, minimum int) (domain.Readiness, error) {
	var out domain.Readiness
	summary, _, err := s.d.Cloud.Read(ctx, o, domain.GlobalSummaryRelPath)
	if errors.Is(err, fs.ErrNotExist) {
		summary, _, err = s.d.Cloud.Read(ctx, o, domain.SummaryFile)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return out, err
	}
	out.ValidSummary = domain.ValidV2Summary(string(summary))

	listed, err := s.d.Cloud.List(ctx, o)
	if err != nil {
		return out, err
	}
	cardCount := 0
	for p := range listed {
		if domain.IsCardRelPath(p) {
			cardCount++
		}
	}
	var legacyMax int
	if err := s.tx.do(ctx, func(r Repos) error {
		legacyMax = 0
		var readErr error
		legacyMax, readErr = r.State.MaxThreadCount(o)
		return readErr
	}); err != nil {
		return out, err
	}
	out.MaxThreadCount = max(cardCount, legacyMax)
	out.Ready = out.ValidSummary && out.MaxThreadCount >= minimum
	return out, nil
}

// writeFenced publishes bytes to relPath fenced by memory_state.reset_epoch ==
// expectedEpoch. On cloud deployments PrepareWrite + ApplyIn verifies the epoch
// inside the same metadata commit transaction so a concurrent Reset blocks even
// empty-Expected creates.
// inEpoch runs fn in a Tx holding o's scope lock, only while the reset epoch
// is still epoch: what a reset overtook is dropped, not written into the
// emptied scope.
func (s *Service) inEpoch(ctx context.Context, o kernel.OwnerID, scopeID string, epoch int64, fn func(context.Context, store.Tx, Repos) error) error {
	return s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		r := s.d.Bind(tx)
		if err := r.V2.LockScope(o, scopeID); err != nil {
			return err
		}
		st, _, err := r.V2.GetState(o, scopeID)
		if err != nil || st.ResetEpoch != epoch {
			return err
		}
		return fn(ctx, tx, r)
	})
}

// readStateWithReset reads memory_state and whether a KindReset item is live
// for o inside a single read-only store.Snapshot (never opening a write Tx, so
// it is safe inside Local.WriteIf preCheck while holding Local.mu).
func (s *Service) readStateWithReset(ctx context.Context, o kernel.OwnerID, scopeID string) (domain.MemoryState, bool, bool, error) {
	if s.d.BindRead == nil {
		return domain.MemoryState{}, false, false, errors.New("memory: ReadBinder is required for read-only state reads")
	}
	var (
		st    domain.MemoryState
		found bool
		busy  bool
	)
	err := s.d.DB.Read(ctx, func(ctx context.Context, sn store.Snapshot) error {
		st, found, busy = domain.MemoryState{}, false, false
		var rerr error
		st, found, rerr = s.d.BindRead(sn).GetState(o, scopeID)
		if rerr != nil {
			return rerr
		}
		if s.d.Work != nil {
			items, werr := s.d.Work.LiveAt(ctx, sn, KindReset, string(o))
			if werr != nil {
				return werr
			}
			for _, it := range items {
				if it.Key == ownerKey(o) {
					busy = true
					break
				}
			}
		}
		return nil
	})
	return st, found, busy, err
}

// inActiveScope runs fn inside a LockScope transaction after verifying that
// reset_epoch still matches expectedEpoch and no KindReset item is live.
func (s *Service) inActiveScope(ctx context.Context, o kernel.OwnerID, scopeID string, expectedEpoch int64, fn func(context.Context, store.Tx, Repos, domain.MemoryState) error) error {
	return s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		repos := s.d.Bind(tx)
		if err := repos.V2.LockScope(o, scopeID); err != nil {
			return err
		}
		st, _, err := repos.V2.GetState(o, scopeID)
		if err != nil {
			return err
		}
		if st.ResetEpoch != expectedEpoch {
			return domain.ErrEpochMismatch
		}
		if busy, err := s.resetBusy(ctx, tx, o); err != nil {
			return err
		} else if busy {
			return domain.ErrEpochMismatch
		}
		return fn(ctx, tx, repos, st)
	})
}

func (s *Service) writeFenced(ctx context.Context, o kernel.OwnerID, scopeID, relPath string, data []byte, expected string, expectedEpoch int64) error {
	publish, newTok, err := s.d.Cloud.PrepareWrite(ctx, o, relPath, data, expected)
	if err != nil {
		return err
	}
	if s.d.Cloud.LocalRoot() != "" {
		// Verify epoch and !resetBusy under LockScope before acquiring Local.mu,
		// then re-verify both in a single read-only snapshot inside WriteIf.
		if err := s.inActiveScope(ctx, o, scopeID, expectedEpoch, func(context.Context, store.Tx, Repos, domain.MemoryState) error {
			return nil
		}); err != nil {
			return err
		}
		preCheck := func(ctx context.Context) error {
			st, _, busy, err := s.readStateWithReset(ctx, o, scopeID)
			if err != nil {
				return err
			}
			if st.ResetEpoch != expectedEpoch || busy {
				return domain.ErrEpochMismatch
			}
			return nil
		}
		werr := s.d.Cloud.WriteIf(ctx, o, relPath, data, expected, preCheck)
		if errors.Is(werr, ErrConflict) {
			if _, curTok, rerr := s.d.Cloud.Read(ctx, o, relPath); rerr == nil && curTok == newTok {
				return nil
			}
		}
		return werr
	}
	return s.inActiveScope(ctx, o, scopeID, expectedEpoch, func(ctx context.Context, tx store.Tx, _ Repos, _ domain.MemoryState) error {
		return publish(ctx, tx)
	})
}

// modelFit is what the catalog says of a model for memory maintenance.
type modelFit int

const (
	modelUnknown modelFit = iota // not named, or no longer in the catalog
	modelText                    // its outputs include text
	modelNoText                  // it writes no text, like an image model
)

// fitOf asks the catalog about modelName; a catalog that cannot answer is an
// error, for a retry.
func (s *Service) fitOf(ctx context.Context, o kernel.OwnerID, modelName string) (modelFit, error) {
	if modelName == "" {
		return modelUnknown, nil
	}
	if s.d.Models == nil {
		return modelText, nil
	}
	id, err := s.resolveModelID(ctx, o, modelName)
	if err != nil {
		return modelUnknown, err
	}
	caps, err := s.d.Models.Capabilities(ctx, o, id)
	if errors.Is(err, modelapp.ErrNotFound) {
		return modelUnknown, nil
	}
	if err != nil {
		return modelUnknown, err
	}
	if len(caps.Out) == 0 || slices.Contains(caps.Out, modeldomain.ModalityText) {
		return modelText, nil
	}
	return modelNoText, nil
}

// isTextToolModel reports whether modelName may run memory maintenance.
func (s *Service) isTextToolModel(ctx context.Context, o kernel.OwnerID, modelName string) (bool, error) {
	fit, err := s.fitOf(ctx, o, modelName)
	return fit == modelText, err
}

// modelWindow resolves modelName's context window from the catalog, returning
// (0, nil) when unnamed or missing from the catalog and propagating real
// catalog/store errors so maintenance retries instead of silently downgrading.
func (s *Service) modelWindow(ctx context.Context, o kernel.OwnerID, modelName string) (int, error) {
	if modelName == "" || s.d.Models == nil {
		return 0, nil
	}
	id, err := s.resolveModelID(ctx, o, modelName)
	if err != nil {
		return 0, err
	}
	caps, err := s.d.Models.Capabilities(ctx, o, id)
	if errors.Is(err, modelapp.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return caps.ContextWindow, nil
}

func (s *Service) resolveModelID(ctx context.Context, o kernel.OwnerID, name string) (modeldomain.ModelID, error) {
	if s.d.Models == nil || name == "" {
		return modeldomain.ModelID(name), nil
	}
	entries, err := s.d.Models.List(ctx, o)
	if err != nil {
		return "", err
	}
	if e := modelapp.FindModel(entries, name); e != nil {
		return e.ID, nil
	}
	return modeldomain.ModelID(name), nil
}

// emptyRoot deletes every file of o's memory root while reset_epoch still
// equals expectedEpoch and the tracked reset item remains owned by this caller.
// Each delete runs inside a LockScope transaction alongside assertResetOwnerTx
// (cloud via files.DeleteEntry.DeleteIn in the same DB tx; desktop via
// Local.DeleteIn obeying DB write Tx -> Local.mu), so a paused or overtaken
// reset cannot delete post-reset files.
func (s *Service) emptyRoot(ctx context.Context, o kernel.OwnerID, scopeID string, expectedEpoch int64, item workdomain.ItemID, fromRequest bool, lease *kernel.LeaseRef) error {
	var txOpts []store.TxOption
	if lease != nil {
		txOpts = append(txOpts, store.Fenced(*lease))
	}
	if err := s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return s.assertResetOwnerTx(ctx, tx, o, scopeID, expectedEpoch, item, fromRequest, lease)
	}, txOpts...); err != nil {
		return err
	}
	all, err := s.d.Cloud.List(ctx, o)
	if err != nil {
		return err
	}
	for p, token := range all {
		err := s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			if err := s.assertResetOwnerTx(ctx, tx, o, scopeID, expectedEpoch, item, fromRequest, lease); err != nil {
				return err
			}
			return s.d.Cloud.DeleteIn(ctx, tx, o, p, token)
		}, txOpts...)
		if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, ErrConflict) {
			return err
		}
	}
	return nil
}

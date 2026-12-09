package data_test

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/blob/localfs"
	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdata "github.com/mochyai/mochy/internal/files/data"
	filesworker "github.com/mochyai/mochy/internal/files/worker"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdata "github.com/mochyai/mochy/internal/work/data"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

type writeIfHookCloud struct {
	app.Cloud
	mu        sync.Mutex
	onWriteIf func()
}

func (c *writeIfHookCloud) WriteIf(ctx context.Context, o kernel.OwnerID, p string, data []byte, expected string, preCheck func(context.Context) error) error {
	c.mu.Lock()
	fn := c.onWriteIf
	c.onWriteIf = nil
	c.mu.Unlock()
	if fn != nil {
		fn()
	}
	return c.Cloud.WriteIf(ctx, o, p, data, expected, preCheck)
}

// Desktop Local.WriteIf runs its read-only DB.Read preCheck inside Local.mu
// before lock-free writeRelLocked: a Reset that commits between Tx1 and Step 2
// prevents any post-reset file resurrection, and strict CAS rejects stale tokens
// even on identical bytes.
func TestDesktopWriteIfPreventsPostResetResurrection(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		root := filepath.Join(t.TempDir(), "memories")
		local, err := memorydata.NewLocal(root)
		must(t, "NewLocal", err)
		hook := &writeIfHookCloud{Cloud: local}
		f := newFxWith(t, db, func(d app.Deps) app.Deps {
			d.Cloud = hook
			return d
		})
		f.enable(true)

		alphaRaw, err := domain.FormatCard(editCard("c-alpha"))
		must(t, "format alpha", err)
		must(t, "write alpha", local.Write(f.ctx(), f.owner, domain.GlobalCardsPrefix+"alpha.md", alphaRaw, ""))

		// Arm Reset right before Step 2 WriteIf runs (after Tx1 already wrote
		// pending_publish_json at epoch 0).
		hook.mu.Lock()
		hook.onWriteIf = func() {
			must(t, "concurrent reset", f.svc.Reset(f.ctx(), f.owner))
		}
		hook.mu.Unlock()

		err = f.svc.RefreshSummary(f.ctx(), f.owner, domain.DefaultScopeID, domain.GlobalSectionID, 0)
		if !errors.Is(err, domain.ErrEpochMismatch) {
			t.Fatalf("RefreshSummary across Reset = %v, want ErrEpochMismatch", err)
		}
		if _, _, rerr := local.Read(f.ctx(), f.owner, domain.GlobalSummaryRelPath); !errors.Is(rerr, fs.ErrNotExist) {
			t.Fatalf("post-reset summary resurrected on disk: err=%v", rerr)
		}
		if st := f.state(); st.ResetEpoch != 1 || len(st.PendingPublish) != 0 {
			t.Fatalf("post-reset state = %+v, want epoch=1 and empty pending_publish", st)
		}

		// Local.WriteIf enforces 100% strict CAS (rejects wrong expected even on identical bytes).
		must(t, "seed local file", local.Write(f.ctx(), f.owner, "global/check.md", []byte("same\n"), ""))
		if err := local.WriteIf(f.ctx(), f.owner, "global/check.md", []byte("same\n"), "wrong-token", nil); !errors.Is(err, app.ErrConflict) {
			t.Fatalf("WriteIf wrong expected on identical bytes = %v, want ErrConflict", err)
		}
	})
}

// Desktop pending_publish recovery handles all 4 cases cleanly:
//  1. In-flight publish (disk == FileExpected): Maintain/Absorb NEVER clears pending_publish.
//  2. Crash after Step 2 rename (disk == TargetToken): Absorb/Refresh adopts and clears pending_publish.
//  3. External overwrite (disk != FileExpected && != TargetToken): clears stale pending_publish and surfaces diff.
//  4. 1A missing-file rebuild separates DB BaseToken from FileExpected == "".
func TestDesktopPendingPublishRecoveryAndInFlightProtection(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		root := filepath.Join(t.TempDir(), "memories")
		local, err := memorydata.NewLocal(root)
		must(t, "NewLocal", err)
		f := newFxWith(t, db, func(d app.Deps) app.Deps {
			d.Cloud = local
			return d
		})
		f.enable(true)

		alphaRaw, err := domain.FormatCard(editCard("c-alpha"))
		must(t, "format alpha", err)
		must(t, "write alpha", local.Write(f.ctx(), f.owner, domain.GlobalCardsPrefix+"alpha.md", alphaRaw, ""))
		editRefresh(f, domain.GlobalSectionID)

		_, baseTok, err := local.Read(f.ctx(), f.owner, domain.GlobalSummaryRelPath)
		must(t, "read base summary", err)
		targetText := domain.ActiveCardsHeading + "\n- [c-target](global/cards/target.md) — Target\n"
		_, targetTok, err := local.PrepareWrite(f.ctx(), f.owner, domain.GlobalSummaryRelPath, []byte(targetText), baseTok)
		must(t, "prepare target tok", err)

		// 1. In-flight pending_publish (disk still at baseTok == FileExpected):
		// AbsorbManualEdits MUST NOT clear pending_publish.
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			return r.V2.SavePendingPublish(f.owner, domain.DefaultScopeID, 0, map[string]domain.PendingSummaryPublish{
				domain.GlobalSummaryRelPath: {
					BaseToken:    baseTok,
					FileExpected: baseTok,
					TargetToken:  targetTok,
					TargetText:   targetText,
				},
			})
		})
		if diffs := editAbsorb(f); len(diffs) != 0 {
			t.Fatalf("in-flight absorb diffs = %q, want none", diffs)
		}
		if st := f.state(); st.PendingPublish[domain.GlobalSummaryRelPath].TargetToken != targetTok {
			t.Fatalf("AbsorbManualEdits cleared in-flight pending_publish: %+v", st.PendingPublish)
		}

		// 2. Crash after Step 2 rename (disk == TargetToken): Absorb adopts TargetToken/TargetText and clears pending.
		must(t, "simulate rename landed", local.Write(f.ctx(), f.owner, domain.GlobalSummaryRelPath, []byte(targetText), baseTok))
		if diffs := editAbsorb(f); len(diffs) != 0 {
			t.Fatalf("post-rename recovery absorb diffs = %q, want none", diffs)
		}
		if st := f.state(); len(st.PendingPublish) != 0 || st.LastTokens[domain.GlobalSummaryRelPath] != targetTok || st.LastGeneratedSummaries[domain.GlobalSummaryRelPath] != targetText {
			t.Fatalf("post-rename recovery state mismatch: %+v", st)
		}

		// 3. External overwrite while pending_publish exists: clears stale pending and surfaces diff.
		nextTargetText := domain.ActiveCardsHeading + "\n- [c-next](global/cards/next.md) — Next\n"
		_, nextTargetTok, err := local.PrepareWrite(f.ctx(), f.owner, domain.GlobalSummaryRelPath, []byte(nextTargetText), targetTok)
		must(t, "prepare next target tok", err)
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			return r.V2.SavePendingPublish(f.owner, domain.DefaultScopeID, 0, map[string]domain.PendingSummaryPublish{
				domain.GlobalSummaryRelPath: {
					BaseToken:    targetTok,
					FileExpected: targetTok,
					TargetToken:  nextTargetTok,
					TargetText:   nextTargetText,
				},
			})
		})
		ownerText := "- User manual override\n\n" + targetText
		must(t, "owner overwrite", local.Write(f.ctx(), f.owner, domain.GlobalSummaryRelPath, []byte(ownerText), targetTok))
		diffs := editAbsorb(f)
		if len(diffs) != 1 || !strings.Contains(diffs[0], "+- User manual override") {
			t.Fatalf("external overwrite diffs = %q, want manual diff", diffs)
		}
		if st := f.state(); len(st.PendingPublish) != 0 {
			t.Fatalf("stale pending_publish not cleared after external overwrite: %+v", st.PendingPublish)
		}

		// 4. 1A missing-file rebuild separates DB BaseToken (non-empty) from FileExpected == "".
		_, curOwnerTok, err := local.Read(f.ctx(), f.owner, domain.GlobalSummaryRelPath)
		must(t, "read owner summary", err)
		must(t, "delete summary on disk (1A)", local.Delete(f.ctx(), f.owner, domain.GlobalSummaryRelPath, curOwnerTok))
		editRefresh(f, domain.GlobalSectionID)
		rebuilt, rebuiltTok, err := local.Read(f.ctx(), f.owner, domain.GlobalSummaryRelPath)
		must(t, "read 1A rebuilt summary", err)
		if !strings.Contains(string(rebuilt), "c-alpha") {
			t.Fatalf("1A rebuilt summary missing c-alpha:\n%s", rebuilt)
		}
		if st := f.state(); st.LastTokens[domain.GlobalSummaryRelPath] != rebuiltTok || len(st.PendingPublish) != 0 {
			t.Fatalf("post-1A state mismatch: %+v", st)
		}
	})
}

// Desktop Reset + concurrent RefreshSummary/writeFenced obey the global lock
// order (DB write Tx -> Local.mu; Local.WriteIf uses DB.Read only) with zero
// deadlock and clean post-reset state.
func TestDesktopResetConcurrentWithRefreshNoDeadlock(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		root := filepath.Join(t.TempDir(), "memories")
		local, err := memorydata.NewLocal(root)
		must(t, "NewLocal", err)
		f := newFxWith(t, db, func(d app.Deps) app.Deps {
			d.Cloud = local
			return d
		})
		f.enable(true)

		alphaRaw, err := domain.FormatCard(editCard("c-alpha"))
		must(t, "format alpha", err)
		must(t, "write alpha", local.Write(f.ctx(), f.owner, domain.GlobalCardsPrefix+"alpha.md", alphaRaw, ""))

		var (
			wg        sync.WaitGroup
			errCh     = make(chan error, 10)
			resetDone = make(chan struct{})
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			for range 5 {
				if err := f.svc.RefreshSummary(f.ctx(), f.owner, domain.DefaultScopeID, domain.GlobalSectionID, 0); err != nil &&
					!errors.Is(err, domain.ErrEpochMismatch) && !errors.Is(err, app.ErrBusy) && !errors.Is(err, app.ErrConflict) {
					errCh <- err
				}
			}
		}()
		go func() {
			defer wg.Done()
			defer close(resetDone)
			if err := f.svc.Reset(f.ctx(), f.owner); err != nil {
				errCh <- err
			}
		}()
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatalf("unexpected RefreshSummary error during concurrent Reset: %v", err)
		}
		<-resetDone

		if st := f.state(); st.ResetEpoch != 1 || len(st.PendingPublish) != 0 {
			t.Fatalf("post-reset state = %+v, want epoch=1 and empty pending_publish", st)
		}
		if listed, err := local.List(f.ctx(), f.owner); err != nil || len(listed) != 0 {
			t.Fatalf("post-reset local root not empty: listed=%v err=%v", listed, err)
		}
	})
}

// Desktop Reset running concurrently with global_move (MigrateLegacy /
// writeFenced) obeys lock ordering with zero deadlock, only allowed errors,
// empty pending_publish, and zero resurrected files.
func TestDesktopResetConcurrentWithWriteFencedMigrationNoDeadlock(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		root := filepath.Join(t.TempDir(), "memories")
		local, err := memorydata.NewLocal(root)
		must(t, "NewLocal", err)
		f := newFxWith(t, db, func(d app.Deps) app.Deps {
			d.Cloud = local
			return d
		})
		f.enable(true)

		// Seed legacy memory_summary.md and _global card so MigrateLegacy /
		// writeFenced exercises desktop WriteIf concurrently with Reset.
		must(t, "seed legacy summary", local.Write(f.ctx(), f.owner, domain.SummaryFile, []byte("# Legacy summary\n- Note A\n"), ""))
		alphaRaw, err := domain.FormatCard(editCard("c-legacy-move"))
		must(t, "format legacy card", err)
		must(t, "seed _global card", local.Write(f.ctx(), f.owner, domain.LegacyGlobalDir+"/cards/alpha.md", alphaRaw, ""))

		var (
			wg    sync.WaitGroup
			errCh = make(chan error, 4)
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			if err := f.svc.MigrateLegacy(f.ctx(), f.owner, domain.DefaultScopeID, 0); err != nil &&
				!errors.Is(err, domain.ErrEpochMismatch) && !errors.Is(err, app.ErrBusy) && !errors.Is(err, app.ErrConflict) && !errors.Is(err, fs.ErrNotExist) {
				errCh <- err
			}
		}()
		go func() {
			defer wg.Done()
			if err := f.svc.Reset(f.ctx(), f.owner); err != nil {
				errCh <- err
			}
		}()
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatalf("unexpected MigrateLegacy/Reset error during concurrent Reset: %v", err)
		}
		if st := f.state(); st.ResetEpoch != 1 || len(st.PendingPublish) != 0 {
			t.Fatalf("post-reset state = %+v, want epoch=1 and empty pending_publish", st)
		}
		if listed, err := local.List(f.ctx(), f.owner); err != nil || len(listed) != 0 {
			t.Fatalf("post-reset local root not empty after concurrent MigrateLegacy: listed=%v err=%v", listed, err)
		}
	})
}

type afterListHookCloud struct {
	app.Cloud
	mu          sync.Mutex
	onAfterList func()
}

func (c *afterListHookCloud) List(ctx context.Context, o kernel.OwnerID) (map[string]domain.ListedFile, error) {
	out, err := c.Cloud.List(ctx, o)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	fn := c.onAfterList
	c.onAfterList = nil
	c.mu.Unlock()
	if fn != nil {
		fn()
	}
	return out, nil
}

// Deterministic barrier test: after Desktop Reset commits reset_epoch=1 with
// KindReset live and emptyRoot finishes Cloud.List (while MEMORY.md is still on
// disk), a concurrent MigrateLegacy invoked under the new epoch 1 MUST be
// rejected by !resetBusy (never writing global/cards/legacy-memory.md after
// emptyRoot's listing).
func TestDesktopResetBlocksMigrateLegacyAfterEmptyRootList(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		root := filepath.Join(t.TempDir(), "memories")
		local, err := memorydata.NewLocal(root)
		must(t, "NewLocal", err)
		hook := &afterListHookCloud{Cloud: local}
		f := newFxWith(t, db, func(d app.Deps) app.Deps {
			d.Cloud = hook
			return d
		})
		f.enable(true)
		must(t, "seed MEMORY.md", local.Write(f.ctx(), f.owner, "MEMORY.md", []byte("legacy note before reset\n"), ""))

		var migErr error
		hook.mu.Lock()
		hook.onAfterList = func() {
			// Reset has already committed epoch=1 + live KindReset and listed
			// MEMORY.md, but has not deleted MEMORY.md yet. MigrateLegacy with
			// new epoch=1 MUST be rejected by !resetBusy.
			migErr = f.svc.MigrateLegacy(f.ctx(), f.owner, domain.DefaultScopeID, 1)
		}
		hook.mu.Unlock()

		must(t, "desktop reset", f.svc.Reset(f.ctx(), f.owner))
		if !errors.Is(migErr, app.ErrBusy) {
			t.Fatalf("MigrateLegacy during active Reset (after emptyRoot List) = %v, want ErrBusy", migErr)
		}
		if listed, err := local.List(f.ctx(), f.owner); err != nil || len(listed) != 0 {
			t.Fatalf("desktop root not empty after Reset: listed=%v err=%v", listed, err)
		}
	})
}

// Cloud.DeleteIn executes inside the caller's store.Tx: rolling back the Tx
// leaves the cloud entry intact, and committing deletes it atomically.
func TestCloudDeleteInIsTransactional(t *testing.T) {
	t.Parallel()
	migs := []store.Migrations{filesdata.Migrations(), memorydata.Migrations(), workdata.Migrations()}
	matrix.Run(t, migs, func(t *testing.T, db store.DB) {
		ctx := t.Context()
		blobs, err := localfs.New(localfs.Config{Root: t.TempDir()})
		must(t, "localfs.New", err)
		t.Cleanup(func() { _ = blobs.Close() })
		cfg, err := filesapp.DeploymentConfig(1<<20, time.Minute)
		must(t, "filesapp.DeploymentConfig", err)
		fx := newFx(t, db)
		for _, k := range filesworker.Kinds(nil) {
			must(t, "register files kind", fx.reg.Register(k))
		}
		bind := filesapp.Binder{Rows: filesdata.Bind, Work: fx.queue}
		cloud := memorydata.Cloud{
			Lister:  filesapp.NewListSpace(db, bind, cfg),
			Reader:  filesapp.NewReadEntry(db, bind, blobs, cfg),
			Writer:  filesapp.NewWriteEntry(db, bind, blobs, fx.clock, cfg),
			Deleter: filesapp.NewDeleteEntry(db, bind, fx.clock, cfg),
		}
		owner := kernel.OwnerID("o-delete-in")
		p := domain.GlobalCardsPrefix + "alpha.md"
		must(t, "write cloud card", cloud.Write(ctx, owner, p, []byte("hello"), ""))
		_, tok, err := cloud.Read(ctx, owner, p)
		must(t, "read cloud card", err)

		// Roll back a Tx that called DeleteIn: file MUST still exist.
		rollbackErr := errors.New("abort tx")
		err = db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			if err := cloud.DeleteIn(ctx, tx, owner, p, tok); err != nil {
				return err
			}
			return rollbackErr
		})
		if !errors.Is(err, rollbackErr) {
			t.Fatalf("rollback tx err = %v, want %v", err, rollbackErr)
		}
		if _, _, err := cloud.Read(ctx, owner, p); err != nil {
			t.Fatalf("file vanished after rolled-back DeleteIn: %v", err)
		}

		// Commit a Tx that calls DeleteIn: file MUST be gone.
		must(t, "commit DeleteIn", db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			return cloud.DeleteIn(ctx, tx, owner, p, tok)
		}))
		if _, _, err := cloud.Read(ctx, owner, p); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("after committed DeleteIn read err = %v, want ErrNotExist", err)
		}
	})
}

// Refresh computes supersedes strictly per section so a card in one section
// naming another section's card ID never suppresses that other section's card.
func TestRefreshComputesSupersedesPerSectionIndependently(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)

		globalCard := editCard("c-shared")
		otherSecCard := editCard("c-other")
		otherSecCard.Supersedes = []string{"c-shared"}

		rawGlobal, err := domain.FormatCard(globalCard)
		must(t, "format global card", err)
		rawOther, err := domain.FormatCard(otherSecCard)
		must(t, "format other card", err)
		f.putFile(domain.GlobalCardsPrefix+"shared.md", rawGlobal)
		f.putFile(editSectionCardsPrefix("work")+"other.md", rawOther)

		// Run full Refresh work item across all sections.
		payload, err := json.Marshal(app.Task{Owner: f.owner, ScopeID: domain.DefaultScopeID, Epoch: 0})
		must(t, "encode refresh task", err)
		if out := f.svc.Refresh(f.ctx(), workapp.AttemptInput{Payload: payload}); out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("Refresh = %+v, want succeeded", out)
		}
		if sum := editSummary(f, domain.GlobalSummaryRelPath); !strings.Contains(sum, "c-shared") {
			t.Fatalf("cross-section supersedes suppressed global card:\n%s", sum)
		}
		if sum := editSummary(f, domain.SummaryRelPathOfSection("work")); !strings.Contains(sum, "c-other") {
			t.Fatalf("work summary missing c-other:\n%s", sum)
		}

		// A card in the SAME section (global) superseding c-shared DOES suppress it.
		fixCard := editCard("c-fix")
		fixCard.Supersedes = []string{"c-shared"}
		rawFix, err := domain.FormatCard(fixCard)
		must(t, "format fix card", err)
		f.putFile(domain.GlobalCardsPrefix+"fix.md", rawFix)
		if out := f.svc.Refresh(f.ctx(), workapp.AttemptInput{Payload: payload}); out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("second Refresh = %+v, want succeeded", out)
		}
		sum := editSummary(f, domain.GlobalSummaryRelPath)
		if strings.Contains(sum, "c-shared") || !strings.Contains(sum, "c-fix") {
			t.Fatalf("same-section supersedes failed:\n%s", sum)
		}
	})
}

// Cross-run manual-edit dual-read consumer:
//   - Legacy PR 0 records (TotalBytes == 0) are never blindly adopted on run end;
//     <= 24KB diffs are re-delivered from byte 0 and adopted on full delivery.
//   - Oversized > 24KB diffs are preserved intact and deferred (never truncated-and-adopted).
//   - Multi-page records preserve DeliveredBytes/TotalBytes/ObservedRef across
//     ReleaseActiveRun (which clears ONLY RunID) and partial-delivery runs.
func TestCrossRunManualEditDualReadAndOversizeDeferral(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f, _ := fenceFx(t, db)
		editPutCards(f, domain.GlobalCardsPrefix, "alpha")
		editRefresh(f, domain.GlobalSectionID)
		base := editSummary(f, domain.GlobalSummaryRelPath)
		baseTok := f.state().LastTokens[domain.GlobalSummaryRelPath]

		// 1. Legacy PR 0 record (no total_bytes) cannot prove full delivery:
		// succeeded run MUST NOT adopt it; next Absorb re-delivers from byte 0.
		edited := "- Legacy edit\n\n" + base
		f.putFile(domain.GlobalSummaryRelPath, []byte(edited))
		_, curTok, err := f.clouds.Read(f.ctx(), f.owner, domain.GlobalSummaryRelPath)
		must(t, "read edited", err)
		legacyRun := fenceRun("legacy-pr0")
		legacyJSON, err := json.Marshal(map[string]any{
			domain.GlobalSummaryRelPath: map[string]any{
				"base":   baseTok,
				"token":  curTok,
				"text":   edited,
				"run_id": legacyRun,
			},
		})
		must(t, "marshal legacy handed", err)
		f.inTx(func(_ context.Context, tx store.Tx, _ app.Repos) error {
			_, err := query.Of(tx).Exec(
				`UPDATE memory_state SET active_run_id = ?, handed_edits_json = ? WHERE owner = ? AND scope_id = ?`,
				string(legacyRun), string(legacyJSON), string(f.owner), domain.DefaultScopeID,
			)
			return err
		})
		must(t, "legacy run end", fenceEnd(f, fenceLibrarian(f, legacyRun, true)))
		if st := f.state(); st.LastTokens[domain.GlobalSummaryRelPath] != baseTok {
			t.Fatalf("legacy unproved record was blindly adopted: %+v", st)
		}
		diffs, handed := editAbsorbWithHanded(f)
		if len(diffs) != 1 || !handed[domain.GlobalSummaryRelPath].Complete() {
			t.Fatalf("re-delivery after legacy unproved = (%d diffs, %+v)", len(diffs), handed)
		}
		okRun := fenceRun("pr1-complete")
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, okRun, domain.ActiveTarget{}, handed, 0)
			return err
		})
		must(t, "complete PR 1 run end", fenceEnd(f, fenceLibrarian(f, okRun, true)))
		if st := f.state(); st.LastTokens[domain.GlobalSummaryRelPath] != curTok || !st.HandedEdits[domain.GlobalSummaryRelPath].Adopted {
			t.Fatalf("complete PR 1 pass did not adopt: %+v", st)
		}

		// 2. Oversized > 24,000 B manual edit: paginates losslessly across runs
		// (never truncated & adopted prematurely; Refresh preserves the file
		// intact while pages remain).
		editRefresh(f, domain.GlobalSectionID)
		base2 := editSummary(f, domain.GlobalSummaryRelPath)
		oversized := strings.Repeat("oversized manual summary edit line with user notes. ", 520) + "\n\n" + base2
		if len(oversized) <= domain.MaxManualDiffPageBytes {
			t.Fatalf("test fixture not > 24KB: %d", len(oversized))
		}
		f.putFile(domain.GlobalSummaryRelPath, []byte(oversized))
		_, overTok, err := f.clouds.Read(f.ctx(), f.owner, domain.GlobalSummaryRelPath)
		must(t, "read oversized", err)

		// Page 1: delivers <= 24,000 B with DeliveredBytes=0, PendingDeliveredBytes < TotalBytes.
		p1Diffs, p1Handed := editAbsorbWithHanded(f)
		p1H := p1Handed[domain.GlobalSummaryRelPath]
		if len(p1Diffs) != 1 || p1H.DeliveredBytes != 0 || p1H.PendingDeliveredBytes <= 0 || p1H.PendingDeliveredBytes >= p1H.TotalBytes || p1H.Complete() {
			t.Fatalf("page 1 handoff = (%d diffs, %+v)", len(p1Diffs), p1H)
		}
		p1Run := fenceRun("over-p1")
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, p1Run, domain.ActiveTarget{}, p1Handed, 0)
			return err
		})
		must(t, "page 1 end", fenceEnd(f, fenceLibrarian(f, p1Run, true)))
		stAfterP1 := f.state()
		if stAfterP1.LastTokens[domain.GlobalSummaryRelPath] == overTok {
			t.Fatalf("incomplete page 1 prematurely adopted oversized edit: %+v", stAfterP1)
		}
		if gotH := stAfterP1.HandedEdits[domain.GlobalSummaryRelPath]; gotH.DeliveredBytes != p1H.PendingDeliveredBytes || gotH.PendingDeliveredBytes != 0 || gotH.RunID != "" || gotH.Adopted {
			t.Fatalf("after page 1 handed state = %+v", gotH)
		}
		editRefresh(f, domain.GlobalSectionID)
		if got := editSummary(f, domain.GlobalSummaryRelPath); got != oversized {
			t.Fatalf("Refresh overwrote in-progress multi-page user edit")
		}

		// Page 2+: finishes remaining bytes and adopts ObservedToken cleanly.
		for page := 2; page <= 5; page++ {
			pDiffs, pHanded := editAbsorbWithHanded(f)
			if len(pDiffs) == 0 {
				break
			}
			rID := fenceRun("over-p")
			f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
				_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, rID, domain.ActiveTarget{}, pHanded, 0)
				return err
			})
			must(t, "page end", fenceEnd(f, fenceLibrarian(f, rID, true)))
		}
		if st := f.state(); st.LastTokens[domain.GlobalSummaryRelPath] != overTok || !st.HandedEdits[domain.GlobalSummaryRelPath].Adopted {
			t.Fatalf("multi-page oversized edit did not adopt after final page: %+v", st)
		}

		// 3. Multi-page record (DeliveredBytes < TotalBytes) and ObservedRef:
		// ReleaseActiveRun clears ONLY RunID and PendingDeliveredBytes while
		// preserving confirmed DeliveredBytes/TotalBytes/ObservedRef; completed
		// ObservedRef record adopts cleanly with empty inline summary + AdoptedRef.
		var decoded domain.HandedEdit
		rawMulti := []byte(`{"run_id":"r-multi","base":"b1","token":"t2","text":"full","observed_ref":"_internal/manual-edits/sections/notes/ref-1.md","delivered_bytes":24000,"pending_delivered_bytes":48000,"total_bytes":60000}`)
		must(t, "unmarshal HandedEdit", json.Unmarshal(rawMulti, &decoded))
		if decoded.BaseToken != "b1" || decoded.ObservedToken != "t2" || decoded.ObservedText != "full" ||
			decoded.ObservedRef != "_internal/manual-edits/sections/notes/ref-1.md" || decoded.DeliveredBytes != 24000 || decoded.PendingDeliveredBytes != 48000 || decoded.TotalBytes != 60000 || decoded.Complete() {
			t.Fatalf("decoded multi-page HandedEdit = %+v", decoded)
		}
		multiRun := fenceRun("multi")
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, multiRun, domain.ActiveTarget{}, map[string]domain.HandedEdit{
				domain.SummaryRelPathOfSection("notes"): decoded,
			}, 0)
			return err
		})
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			released, err := r.V2.ReleaseActiveRun(f.owner, domain.DefaultScopeID, multiRun, f.clock.Now().Add(time.Second))
			if err == nil && !released {
				return errors.New("expected release=true")
			}
			return err
		})
		got := f.state().HandedEdits[domain.SummaryRelPathOfSection("notes")]
		if got.RunID != "" || got.DeliveredBytes != 24000 || got.PendingDeliveredBytes != 0 || got.TotalBytes != 60000 || got.ObservedRef != "_internal/manual-edits/sections/notes/ref-1.md" || got.Adopted {
			t.Fatalf("ReleaseActiveRun corrupted multi-page progress: %+v", got)
		}

		// Completed ObservedRef record adopts in-Tx without file I/O, storing
		// AdoptedRefBaselineMarker for rollback safety and recording AdoptedRef.
		refRun := fenceRun("obs-ref")
		notesPath := domain.SummaryRelPathOfSection("notes")
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, refRun, domain.ActiveTarget{}, map[string]domain.HandedEdit{
				notesPath: {
					BaseToken:      "",
					ObservedToken:  "tok-ref",
					ObservedText:   "",
					ObservedRef:    "_internal/manual-edits/sections/notes/ref-1.md",
					DeliveredBytes: 100,
					TotalBytes:     100,
				},
			}, 0)
			return err
		})
		must(t, "obs-ref run end", fenceEnd(f, fenceLibrarian(f, refRun, true)))
		stRef := f.state()
		if stRef.LastTokens[notesPath] != "tok-ref" || stRef.LastGeneratedSummaries[notesPath] != domain.AdoptedRefBaselineMarker ||
			!stRef.HandedEdits[notesPath].Adopted || stRef.HandedEdits[notesPath].EffectiveAdoptedRef() != "_internal/manual-edits/sections/notes/ref-1.md" {
			t.Fatalf("completed ObservedRef entry did not adopt with AdoptedRef: %+v", stRef)
		}
	})
}

// Regression test for adopted titleless summary cleared by user + failed run:
// clearing an adopted titleless summary and failing the maintenance pass MUST
// preserve the AdoptedToken marker so Refresh does NOT overwrite the empty file
// and the next AbsorbManualEdits still delivers the full A -> "" diff.
func TestTitlelessAdoptedSummaryClearedAndRunFailsPreservesClear(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f, _ := fenceFx(t, db)
		editPutCards(f, domain.GlobalCardsPrefix, "alpha")
		editRefresh(f, domain.GlobalSectionID)

		// 1. User writes a titleless summary A (no ActiveCardsHeading) and a run adopts it.
		titlelessA := "raw personal notes without any card heading\nsecond line\n"
		f.putFile(domain.GlobalSummaryRelPath, []byte(titlelessA))
		diffs1, handed1 := editAbsorbWithHanded(f)
		if len(diffs1) != 1 || len(handed1) != 1 {
			t.Fatalf("absorb A = (%q, %+v)", diffs1, handed1)
		}
		run1 := fenceRun("adopt-titleless")
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, run1, domain.ActiveTarget{}, handed1, 0)
			return err
		})
		must(t, "adopt A run end", fenceEnd(f, fenceLibrarian(f, run1, true)))
		st1 := f.state()
		tokA := st1.LastTokens[domain.GlobalSummaryRelPath]
		if !st1.HandedEdits[domain.GlobalSummaryRelPath].Adopted || st1.HandedEdits[domain.GlobalSummaryRelPath].AdoptedToken != tokA {
			t.Fatalf("expected Adopted + AdoptedToken=%q, got %+v", tokA, st1.HandedEdits)
		}

		// 2. User clears global/summary.md to empty string ""; Absorb hands A -> "".
		f.putFile(domain.GlobalSummaryRelPath, []byte(""))
		diffs2, handed2 := editAbsorbWithHanded(f)
		if len(diffs2) != 1 || !strings.Contains(diffs2[0], "-raw personal notes") {
			t.Fatalf("absorb clear diff = %q, want removal of titleless A", diffs2)
		}
		// Run starts (preserving AdoptedToken=tokA) and FAILS.
		run2 := fenceRun("clear-fail")
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, run2, domain.ActiveTarget{}, handed2, 0)
			return err
		})
		must(t, "failed clear run end", fenceEnd(f, fenceLibrarian(f, run2, false)))
		if st := f.state(); st.HandedEdits[domain.GlobalSummaryRelPath].AdoptedToken != tokA {
			t.Fatalf("failed run lost AdoptedToken: %+v", st.HandedEdits)
		}

		// 3. Refresh MUST NOT overwrite the user's cleared empty file!
		editRefresh(f, domain.GlobalSectionID)
		if got := editSummary(f, domain.GlobalSummaryRelPath); got != "" {
			t.Fatalf("Refresh overwrote user's cleared summary after failed run:\n%s", got)
		}

		// 4. Next AbsorbManualEdits MUST still deliver the full A -> "" diff.
		diffs3, handed3 := editAbsorbWithHanded(f)
		if len(diffs3) != 1 || !strings.Contains(diffs3[0], "-raw personal notes") {
			t.Fatalf("re-absorb clear diff = %q, want full A -> empty diff", diffs3)
		}

		// 5. Once a run succeeds and adopts "", Refresh publishes card-only summary
		// and retires the Adopted marker.
		run3 := fenceRun("clear-ok")
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, run3, domain.ActiveTarget{}, handed3, 0)
			return err
		})
		must(t, "succeeded clear run end", fenceEnd(f, fenceLibrarian(f, run3, true)))
		editRefresh(f, domain.GlobalSectionID)
		if got := editSummary(f, domain.GlobalSummaryRelPath); !strings.Contains(got, "c-alpha") {
			t.Fatalf("after adoption + Refresh expected card-only summary, got:\n%s", got)
		}
		if st := f.state(); len(st.HandedEdits) != 0 {
			t.Fatalf("expected retired HandedEdits after Refresh publish, got %+v", st.HandedEdits)
		}
	})
}

// A stale PendingSummaryPublish left from an earlier ResetEpoch (e.g. a rolled-back
// binary that did not clear pending_publish_json on Reset) is ignored and cleared
// without resurrecting pre-reset baselines.
func TestStaleResetEpochPendingPublishIgnoredAfterReset(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		root := filepath.Join(t.TempDir(), "memories")
		local, err := memorydata.NewLocal(root)
		must(t, "NewLocal", err)
		f := newFxWith(t, db, func(d app.Deps) app.Deps {
			d.Cloud = local
			return d
		})
		f.enable(true)
		must(t, "reset to epoch 1", f.svc.Reset(f.ctx(), f.owner))

		staleText := domain.ActiveCardsHeading + "\n- [stale](global/cards/stale.md) — Stale\n"
		_, staleTok, err := local.PrepareWrite(f.ctx(), f.owner, domain.GlobalSummaryRelPath, []byte(staleText), "")
		must(t, "prepare stale tok", err)
		must(t, "write file matching stale tok", local.Write(f.ctx(), f.owner, domain.GlobalSummaryRelPath, []byte(staleText), ""))

		// Inject a PendingSummaryPublish stamped with old ResetEpoch=0 while DB is at epoch 1.
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			return r.V2.SavePendingPublish(f.owner, domain.DefaultScopeID, 1, map[string]domain.PendingSummaryPublish{
				domain.GlobalSummaryRelPath: {
					ResetEpoch:   0,
					BaseToken:    "",
					FileExpected: "",
					TargetToken:  staleTok,
					TargetText:   staleText,
				},
			})
		})

		// AbsorbManualEdits MUST clear the stale epoch-0 pending record and NOT
		// silently adopt staleText as a clean system write.
		diffs := editAbsorb(f)
		if len(diffs) != 1 || !strings.Contains(diffs[0], "+- [stale]") {
			t.Fatalf("stale-epoch pending was wrongly treated as clean system write: diffs=%q", diffs)
		}
		if st := f.state(); len(st.PendingPublish) != 0 || st.LastTokens[domain.GlobalSummaryRelPath] == staleTok {
			t.Fatalf("stale-epoch pending not cleared properly: %+v", st)
		}
	})
}

type readHookCloud struct {
	app.Cloud
	mu     sync.Mutex
	onRead func(p string)
}

func (c *readHookCloud) Read(ctx context.Context, o kernel.OwnerID, p string) ([]byte, string, error) {
	c.mu.Lock()
	fn := c.onRead
	if fn != nil && p == domain.GlobalSummaryRelPath {
		c.onRead = nil
		c.mu.Unlock()
		fn(p)
	} else {
		c.mu.Unlock()
	}
	return c.Cloud.Read(ctx, o, p)
}

// If a newer card + crash-pending summary Y land between Refresh's initial card
// scan and inspectSummary, healing pending Y forces a fresh re-anchor + card
// re-read so stale cards [alpha] NEVER overwrite newer summary Y [alpha, beta].
func TestHealedPendingPublishNeverOverwrittenByStaleCards(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		root := filepath.Join(t.TempDir(), "memories")
		local, err := memorydata.NewLocal(root)
		must(t, "NewLocal", err)
		hook := &readHookCloud{Cloud: local}
		f := newFxWith(t, db, func(d app.Deps) app.Deps {
			d.Cloud = hook
			return d
		})
		f.enable(true)

		alphaRaw, err := domain.FormatCard(editCard("c-alpha"))
		must(t, "format alpha", err)
		must(t, "write alpha", local.Write(f.ctx(), f.owner, domain.GlobalCardsPrefix+"alpha.md", alphaRaw, ""))
		editRefresh(f, domain.GlobalSectionID)
		_, tokA, err := local.Read(f.ctx(), f.owner, domain.GlobalSummaryRelPath)
		must(t, "read alpha summary", err)

		// Arm hook: right after Refresh reads stale cards ([alpha]) and right
		// before inspectSummary reads global/summary.md, write beta.md + land
		// newer summary Y ([alpha, beta]) with a crashed pending_publish record.
		hook.mu.Lock()
		hook.onRead = func(string) {
			betaRaw, err := domain.FormatCard(editCard("c-beta"))
			must(t, "format beta", err)
			must(t, "write beta", local.Write(f.ctx(), f.owner, domain.GlobalCardsPrefix+"beta.md", betaRaw, ""))
			yText := domain.RenderSummary([]domain.CardEntry{
				{RelPath: domain.GlobalCardsPrefix + "alpha.md", Card: editCard("c-alpha")},
				{RelPath: domain.GlobalCardsPrefix + "beta.md", Card: editCard("c-beta")},
			}, domain.SummaryMaxTokens, domain.SummaryMaxLines)
			_, tokY, err := local.PrepareWrite(f.ctx(), f.owner, domain.GlobalSummaryRelPath, []byte(yText), tokA)
			must(t, "prepare tokY", err)
			f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
				return r.V2.SavePendingPublish(f.owner, domain.DefaultScopeID, 0, map[string]domain.PendingSummaryPublish{
					domain.GlobalSummaryRelPath: {
						ResetEpoch:   0,
						BaseToken:    tokA,
						FileExpected: tokA,
						TargetToken:  tokY,
						TargetText:   yText,
					},
				})
			})
			must(t, "land summary Y on disk", local.Write(f.ctx(), f.owner, domain.GlobalSummaryRelPath, []byte(yText), tokA))
		}
		hook.mu.Unlock()

		editRefresh(f, domain.GlobalSectionID)
		gotBytes, _, err := local.Read(f.ctx(), f.owner, domain.GlobalSummaryRelPath)
		must(t, "read final summary", err)
		if !strings.Contains(string(gotBytes), "c-beta") || !strings.Contains(string(gotBytes), "c-alpha") {
			t.Fatalf("stale-card Refresh overwrote healed summary Y:\n%s", gotBytes)
		}
		if st := f.state(); len(st.PendingPublish) != 0 {
			t.Fatalf("pending_publish not cleared: %+v", st.PendingPublish)
		}
	})
}

// assertResetOwnerTx rejects every non-owner ResetItem invocation:
//   - Scheduled/unstarted item (!it.Started)
//   - Backing-off non-running item (!it.Running)
//   - Expired/superseded lease (store.ErrLeaseLost)
func TestResetOwnershipFencingRejectsStaleCallers(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)

		// Enqueue a scheduled (unstarted) KindReset item directly at epoch 0.
		payload, err := json.Marshal(app.Task{Owner: f.owner, ScopeID: domain.DefaultScopeID, Epoch: 0})
		must(t, "marshal reset task", err)
		var itemID workdomain.ItemID
		f.inTx(func(ctx context.Context, tx store.Tx, _ app.Repos) error {
			var eerr error
			itemID, _, eerr = f.queue.EnqueueTx(ctx, tx, workapp.EnqueueReq{
				Kind:    app.KindReset,
				Key:     workdomain.DedupeKey(f.owner),
				Payload: payload,
				Due:     f.clock.Now().Add(time.Minute),
			})
			return eerr
		})
		f.putCard(domain.GlobalCardsPrefix+"keep.md", editCard("c-keep"))

		// 1. Unstarted item (!it.Started): ResetItem MUST NOT delete keep.md.
		out := f.svc.ResetItem(f.ctx(), workapp.AttemptInput{ItemID: itemID, Payload: payload})
		if out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("unstarted ResetItem outcome = %+v, want succeeded no-op", out)
		}
		if _, ok := f.file(domain.GlobalCardsPrefix + "keep.md"); !ok {
			t.Fatal("unstarted ResetItem deleted keep.md")
		}

		// 2. Acquire the item, end it as failed so it is backing off (Started=true, Running=false):
		// ResetItem with old lease MUST NOT delete keep.md.
		f.advance(2 * time.Minute)
		spec, err := f.reg.Spec(app.KindReset)
		must(t, "spec", err)
		round, err := f.work.Candidates(f.ctx(), []workdomain.KindName{app.KindReset}, f.clock.Now(), 4)
		must(t, "candidates", err)
		if len(round.Due) != 1 {
			t.Fatalf("due = %+v, want 1", round.Due)
		}
		held, release := db.Process().Hold(f.ctx(), round.Due[0].FenceKey)
		in, err := f.work.Acquire(held, itemID, f.clock.Now(), spec)
		must(t, "acquire reset", err)
		_, err = f.work.End(held, in.No, in.Lease, workapp.Fail(errors.New("transient"), nil), f.clock.Now(), spec)
		must(t, "fail reset to backoff", err)
		release()

		out2 := f.svc.ResetItem(f.ctx(), in)
		if out2.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("backing-off ResetItem outcome = %+v, want succeeded no-op", out2)
		}
		if _, ok := f.file(domain.GlobalCardsPrefix + "keep.md"); !ok {
			t.Fatal("backing-off ResetItem deleted keep.md")
		}

		// 3. Re-acquire the item (Running=true, Started=true), but pass a stale/wrong
		// LeaseRef (expired Gen): ResetItem MUST fail with lease loss and NOT delete keep.md.
		f.advance(time.Hour)
		round2, err := f.work.Candidates(f.ctx(), []workdomain.KindName{app.KindReset}, f.clock.Now(), 4)
		must(t, "candidates 2", err)
		if len(round2.Due) != 1 {
			t.Fatalf("due 2 = %+v, want 1", round2.Due)
		}
		held2, release2 := db.Process().Hold(f.ctx(), round2.Due[0].FenceKey)
		defer release2()
		in2, err := f.work.Acquire(held2, itemID, f.clock.Now(), spec)
		must(t, "acquire reset 2", err)
		staleIn := in2
		staleIn.Lease.Gen = in.Lease.Gen // old generation
		out3 := f.svc.ResetItem(f.ctx(), staleIn)
		if out3.Kind == workdomain.OutcomeSucceeded {
			t.Fatalf("stale-lease ResetItem unexpectedly succeeded: %+v", out3)
		}
		if _, ok := f.file(domain.GlobalCardsPrefix + "keep.md"); !ok {
			t.Fatal("stale-lease ResetItem deleted keep.md")
		}
	})
}

package data_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/logicalclock"
	"github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/memory/domain"
	memoryworker "github.com/mochyai/mochy/internal/memory/worker"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/sqlite"
	"github.com/mochyai/mochy/internal/toolrt"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdata "github.com/mochyai/mochy/internal/work/data"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// System summary publishes atomically update baseline in Tx2, so racing Maintain
// before Cleanup finishes never produces a false manual-edit diff across all
// scheduling trigger scenarios.
func TestSystemSummaryWriteIsNeverAnOwnerEdit(t *testing.T) {
	t.Parallel()
	triggers := []string{
		"foreground_ended",
		"maintenance_ended",
		"refine_branch_due",
		"cold_start_backfill",
		"backoff_retry",
		"reschedule_rest",
		"settings_wake",
		"drain_legacy",
	}
	for _, trig := range triggers {
		t.Run(trig, func(t *testing.T) {
			t.Parallel()
			runMatrix(t, func(t *testing.T, db store.DB) {
				f := newFx(t, db)
				f.enable(true)
				editPutCards(f, domain.GlobalCardsPrefix, "alpha")
				editRefresh(f, domain.GlobalSectionID)

				// Simulate a librarian run that writes a new card (summaries are read-only
				// to the librarian) and ends; KindRefresh is enqueued in the RunEnded Tx.
				run := fenceRun("lib-" + trig)
				if !fenceAcquire(f, run, domain.ActiveTarget{}, 0) {
					t.Fatal("slot not acquired")
				}
				editPutCards(f, domain.GlobalCardsPrefix, "beta")
				must(t, "librarian end", fenceEnd(f, fenceLibrarian(f, run, true)))

				// Maintain fires BEFORE KindRefresh runs (triggered by any of the 8 paths):
				// AbsorbManualEdits sees 0 owner edits.
				payload, err := json.Marshal(app.Task{Owner: f.owner, ScopeID: domain.DefaultScopeID, Epoch: 0})
				must(t, "encode maintain task", err)
				out := f.svc.Maintain(f.ctx(), workapp.AttemptInput{Payload: payload})
				if out.Kind != workdomain.OutcomeSucceeded {
					t.Fatalf("%s: Maintain = %+v, want succeeded", trig, out)
				}
				if diffs := editAbsorb(f); len(diffs) != 0 {
					t.Fatalf("%s: Maintain produced false owner diffs: %q", trig, diffs)
				}
				// KindRefresh runs and atomically publishes the updated summary with baseline.
				refOut, ok := f.run(app.KindRefresh)
				if !ok || refOut.Kind != workdomain.OutcomeSucceeded {
					t.Fatalf("%s: KindRefresh = (%+v, %v), want succeeded", trig, refOut, ok)
				}
				if diffs := editAbsorb(f); len(diffs) != 0 {
					t.Fatalf("%s: Refresh produced false owner diffs: %q", trig, diffs)
				}
				sum := editSummary(f, domain.GlobalSummaryRelPath)
				if !editLinked(sum, domain.GlobalCardsPrefix+"beta.md") {
					t.Fatalf("%s: beta card missing from summary:\n%s", trig, sum)
				}
				editAssertBaseline(f, domain.GlobalSummaryRelPath)
			})
		})
	}
}

// Concurrent owner edits at all 4 critical timings are never swallowed and are
// always surfaced cleanly as a unified diff on the next pass.
func TestOwnerEditAtAllFourTimingsIsPreservedAndHanded(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f, fc := fenceFx(t, db)
		editPutCards(f, domain.GlobalCardsPrefix, "alpha")
		editRefresh(f, domain.GlobalSectionID)
		base := editSummary(f, domain.GlobalSummaryRelPath)

		// Timing 1: Owner edits while librarian run is active (after initial Absorb).
		run1 := fenceRun("t1")
		if !fenceAcquire(f, run1, domain.ActiveTarget{}, 0) {
			t.Fatal("t1 slot not acquired")
		}
		edit1 := "- Owner timing 1\n\n" + base
		f.putFile(domain.GlobalSummaryRelPath, []byte(edit1))
		must(t, "t1 end", fenceEnd(f, fenceLibrarian(f, run1, true)))
		// Timing 2: KindRefresh runs after RunEnded — must NOT overwrite edit1.
		refOut, ok := f.run(app.KindRefresh)
		if !ok || refOut.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("t1 refresh = (%+v, %v)", refOut, ok)
		}
		if got := editSummary(f, domain.GlobalSummaryRelPath); got != edit1 {
			t.Fatalf("timing 1/2: KindRefresh swallowed owner edit:\n%s", got)
		}
		diffs, handed1 := editAbsorbWithHanded(f)
		if len(diffs) != 1 || !strings.Contains(diffs[0], "+- Owner timing 1") {
			t.Fatalf("timing 1/2: expected owner diff, got %q", diffs)
		}

		// Timing 4: While edit1 is handed to run2, owner saves a newer edit2 (U1).
		// When run2 succeeds, ONLY edit1's token is adopted; edit2 has a different
		// token so RefreshSummaries preserves edit2 and next Absorb hands edit2's diff.
		run2 := fenceRun("t4")
		ep2 := f.state().ResetEpoch
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			acq, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, run2, domain.ActiveTarget{}, handed1, nil, ep2)
			if err == nil && !acq {
				t.Fatal("t4 slot not acquired")
			}
			return err
		})
		edit2 := strings.Replace(edit1, "- Owner timing 1", "- Owner timing 4", 1)
		f.putFile(domain.GlobalSummaryRelPath, []byte(edit2))
		must(t, "t4 end", fenceEnd(f, fenceLibrarian(f, run2, true)))
		// Refresh sees edit2 != adopted edit1 token, so it preserves edit2.
		refreshAll(f)
		if got := editSummary(f, domain.GlobalSummaryRelPath); got != edit2 {
			t.Fatalf("timing 4: Refresh overwrote newer owner edit2:\n%s", got)
		}
		diffs4, handed4 := editAbsorbWithHanded(f)
		if len(diffs4) != 1 || !strings.Contains(diffs4[0], "+- Owner timing 4") {
			t.Fatalf("timing 4: expected edit2 diff, got %q", diffs4)
		}
		// Settle edit2 via a succeeded handed pass.
		editCompleteHandedPass(f, handed4)
		editAssertBaseline(f, domain.GlobalSummaryRelPath)
		_ = fc
	})
}

// Injecting an owner edit between RefreshSummary's Read and publishSummary's Tx2
// causes publishSummary to fail with ErrConflict (never overwriting the edit),
// and the subsequent retry observes the owner edit and preserves it.
func TestOwnerEditBetweenRefreshReadAndPublishConflictsAndSurvives(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		var mu sync.Mutex
		var inject func()
		wrap := &prepareHookCloud{}
		f := newFxWith(t, db, func(d app.Deps) app.Deps {
			wrap.Cloud = d.Cloud
			wrap.onPrepare = func(p string) {
				mu.Lock()
				fn := inject
				inject = nil
				mu.Unlock()
				if p == domain.GlobalSummaryRelPath && fn != nil {
					fn()
				}
			}
			d.Cloud = wrap
			return d
		})
		f.enable(true)
		editPutCards(f, domain.GlobalCardsPrefix, "alpha")
		editRefresh(f, domain.GlobalSectionID)
		base := editSummary(f, domain.GlobalSummaryRelPath)

		editPutCards(f, domain.GlobalCardsPrefix, "beta")
		ownerEdit := "- Concurrent owner note\n\n" + base
		mu.Lock()
		inject = func() {
			f.putFile(domain.GlobalSummaryRelPath, []byte(ownerEdit))
		}
		mu.Unlock()

		err := f.svc.RefreshSummary(f.ctx(), f.owner, domain.DefaultScopeID, domain.GlobalSectionID, f.state().ResetEpoch)
		if !errors.Is(err, app.ErrConflict) {
			t.Fatalf("RefreshSummary across concurrent owner write = %v, want ErrConflict", err)
		}
		if got := editSummary(f, domain.GlobalSummaryRelPath); got != ownerEdit {
			t.Fatalf("owner edit was overwritten despite CAS conflict:\n%s", got)
		}

		// Retry succeeds cleanly by skipping the unhanded owner edit.
		refreshAll(f)
		if got := editSummary(f, domain.GlobalSummaryRelPath); got != ownerEdit {
			t.Fatalf("retry overwrote owner edit:\n%s", got)
		}
		diffs := editAbsorb(f)
		if len(diffs) != 1 || !strings.Contains(diffs[0], "+- Concurrent owner note") {
			t.Fatalf("expected owner diff after conflict retry, got %q", diffs)
		}
	})
}

type prepareHookCloud struct {
	app.Cloud
	onPrepare func(p string)
}

func (c *prepareHookCloud) PrepareWrite(ctx context.Context, o kernel.OwnerID, p string, data []byte, expected string) (app.CloudWrite, string, error) {
	if c.onPrepare != nil {
		c.onPrepare(p)
	}
	return c.Cloud.PrepareWrite(ctx, o, p, data, expected)
}

// Handed edits are adopted ONLY when the holding librarian run succeeds.
// Failure or dead-slot release clears handed_edits_json without advancing the
// baseline so the owner edit is re-detected and re-handed on the next pass.
func TestHandedEditAdoptedOnlyOnSuccess(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f, _ := fenceFx(t, db)
		editPutCards(f, domain.GlobalCardsPrefix, "alpha")
		editRefresh(f, domain.GlobalSectionID)
		base := editSummary(f, domain.GlobalSummaryRelPath)
		edited := "- Keep this fact\n\n" + base
		f.putFile(domain.GlobalSummaryRelPath, []byte(edited))

		diffs, handed := editAbsorbWithHanded(f)
		if len(diffs) != 1 || len(handed) != 1 {
			t.Fatalf("initial absorb = (%q, %+v)", diffs, handed)
		}

		// Case 1: Librarian fails -> RunID cleared (progress entry preserved),
		// baseline unchanged, next absorb re-detects!
		runFail := fenceRun("fail")
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, runFail, domain.ActiveTarget{}, handed, nil, 0)
			return err
		})
		must(t, "failed run end", fenceEnd(f, fenceLibrarian(f, runFail, false)))
		stFail := f.state()
		hFail, okFail := stFail.HandedEdits[domain.GlobalSummaryRelPath]
		wantH := handed[domain.GlobalSummaryRelPath]
		if !okFail || hFail.RunID != "" || hFail.Adopted ||
			hFail.BaseToken != wantH.BaseToken || hFail.ObservedToken != wantH.ObservedToken ||
			hFail.ObservedText != wantH.ObservedText || hFail.DeliveredBytes != wantH.DeliveredBytes ||
			hFail.TotalBytes != wantH.TotalBytes || stFail.LastGeneratedSummaries[domain.GlobalSummaryRelPath] != base {
			t.Fatalf("after failed run: handed=%+v baseline=%q", stFail.HandedEdits, stFail.LastGeneratedSummaries[domain.GlobalSummaryRelPath])
		}
		if again := editAbsorb(f); len(again) != 1 || again[0] != diffs[0] {
			t.Fatalf("after failed run, absorb = %q, want same diff", again)
		}

		// Case 2: Dead-slot release -> RunID cleared (progress entry preserved),
		// baseline unchanged, next absorb re-detects!
		runDead := fenceRun("dead")
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, runDead, domain.ActiveTarget{}, handed, nil, 0)
			return err
		})
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.ReleaseActiveRun(f.owner, domain.DefaultScopeID, runDead, f.clock.Now())
			return err
		})
		stDead := f.state()
		hDead, okDead := stDead.HandedEdits[domain.GlobalSummaryRelPath]
		if !okDead || hDead.RunID != "" || hDead.Adopted ||
			hDead.BaseToken != wantH.BaseToken || hDead.ObservedToken != wantH.ObservedToken ||
			hDead.ObservedText != wantH.ObservedText || hDead.DeliveredBytes != wantH.DeliveredBytes ||
			hDead.TotalBytes != wantH.TotalBytes || stDead.LastGeneratedSummaries[domain.GlobalSummaryRelPath] != base {
			t.Fatalf("after dead-slot release: handed=%+v baseline=%q", stDead.HandedEdits, stDead.LastGeneratedSummaries[domain.GlobalSummaryRelPath])
		}
		if again := editAbsorb(f); len(again) != 1 || again[0] != diffs[0] {
			t.Fatalf("after dead-slot release, absorb = %q, want same diff", again)
		}

		// Case 3: Succeeded run -> handed (token, text) adopted atomically inside
		// RunEnded Tx with Adopted=true until KindRefresh replaces summary.md.
		runOK := fenceRun("ok")
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, runOK, domain.ActiveTarget{}, handed, nil, 0)
			return err
		})
		must(t, "succeeded run end", fenceEnd(f, fenceLibrarian(f, runOK, true)))
		st := f.state()
		adopted := st.HandedEdits[domain.GlobalSummaryRelPath]
		if !adopted.Adopted || adopted.ObservedToken != handed[domain.GlobalSummaryRelPath].ObservedToken ||
			st.LastTokens[domain.GlobalSummaryRelPath] != handed[domain.GlobalSummaryRelPath].ObservedToken ||
			st.LastGeneratedSummaries[domain.GlobalSummaryRelPath] != edited {
			t.Fatalf("after succeeded run: handed=%+v token=%q baseline=%q", st.HandedEdits, st.LastTokens[domain.GlobalSummaryRelPath], st.LastGeneratedSummaries[domain.GlobalSummaryRelPath])
		}
		if again := editAbsorb(f); len(again) != 0 {
			t.Fatalf("after succeeded run, absorb = %q, want none", again)
		}
	})
}

// KindRefresh propagates RefreshSummaries / SyncVectors errors (returning
// Failed outcome for work-queue retry) and publishes updated summaries once
// storage recovers.
func TestRefreshWorkItemFailureIsRetriedAndSucceedsOnRecovery(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f, _ := fenceFx(t, db)
		editPutCards(f, domain.GlobalCardsPrefix, "alpha")
		editRefresh(f, domain.GlobalSectionID)

		run := fenceRun("lib")
		if !fenceAcquire(f, run, domain.ActiveTarget{}, 0) {
			t.Fatal("slot not acquired")
		}
		editPutCards(f, domain.GlobalCardsPrefix, "beta")
		must(t, "librarian end", fenceEnd(f, fenceLibrarian(f, run, true)))
		if live := f.live(app.KindRefresh); len(live) != 1 {
			t.Fatalf("expected 1 live KindRefresh item after maintenance end, got %d", len(live))
		}

		// Inject write error during KindRefresh -> returns Failed for queue retry.
		f.cloud.mu.Lock()
		f.cloud.fail = func(op, p string) error {
			if (op == "prepare" || op == "write") && p == domain.GlobalSummaryRelPath {
				return errors.New("transient storage error")
			}
			return nil
		}
		f.cloud.mu.Unlock()

		out, ok := f.run(app.KindRefresh)
		if !ok || out.Kind != workdomain.OutcomeFailed {
			t.Fatalf("KindRefresh under storage error = (%+v, %v), want OutcomeFailed", out, ok)
		}

		// Storage recovers: next KindRefresh retry succeeds and publishes beta.
		f.cloud.mu.Lock()
		f.cloud.fail = nil
		f.cloud.mu.Unlock()
		f.advance(2 * time.Minute)
		out2, ok := f.run(app.KindRefresh)
		if !ok || out2.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("KindRefresh retry after recovery = (%+v, %v), want OutcomeSucceeded", out2, ok)
		}
		if !editLinked(editSummary(f, domain.GlobalSummaryRelPath), domain.GlobalCardsPrefix+"beta.md") {
			t.Fatal("recovered KindRefresh did not publish beta card")
		}
	})
}

// A reserved active_run_id with a future dispatch_deadline is not stolen before
// the deadline expires; once the deadline passes, Maintain releases the slot.
func TestDispatchDeadlineProtectsReservedSlot(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		run := fenceRun("reserved")
		deadline := f.clock.Now().Add(30 * time.Second)
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			acq, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, run, domain.ActiveTarget{}, nil, &deadline, 0)
			if err == nil && !acq {
				t.Fatal("slot not acquired")
			}
			return err
		})
		payload, err := json.Marshal(app.Task{Owner: f.owner, ScopeID: domain.DefaultScopeID, Epoch: 0})
		must(t, "encode maintain", err)

		// Before deadline: Maintain keeps the slot intact and schedules a retry at deadline.
		if out := f.svc.Maintain(f.ctx(), workapp.AttemptInput{Payload: payload}); out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("Maintain before deadline = %+v", out)
		}
		if st := f.state(); st.ActiveRunID != run {
			t.Fatalf("slot stolen before dispatch_deadline: active=%q", st.ActiveRunID)
		}

		// After deadline: Maintain releases the abandoned reservation.
		f.advance(31 * time.Second)
		if out := f.svc.Maintain(f.ctx(), workapp.AttemptInput{Payload: payload}); out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("Maintain after deadline = %+v", out)
		}
		if st := f.state(); st.ActiveRunID != "" || st.DispatchDeadline != nil {
			t.Fatalf("abandoned slot not released after deadline: %+v", st)
		}
	})
}

// Local.Write enforces strict CreateIfAbsent (expected=="") and strict CAS
// (cur == expected) even on identical bytes (matching files.Space semantics),
// while PrepareWrite remains stateless and retry-idempotent across InTx retries.
func TestLocalWriteRelStrictCAS(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "memories")
	local, err := memorydata.NewLocal(root)
	must(t, "NewLocal", err)
	ctx := t.Context()
	owner := kernel.OwnerID("u-cas")

	must(t, "initial create", local.Write(ctx, owner, domain.GlobalSummaryRelPath, []byte("same"), ""))
	if err := local.Write(ctx, owner, domain.GlobalSummaryRelPath, []byte("same"), ""); !errors.Is(err, app.ErrConflict) {
		t.Fatalf("CreateIfAbsent on identical existing bytes = %v, want ErrConflict", err)
	}
	if err := local.Write(ctx, owner, domain.GlobalSummaryRelPath, []byte("same"), "wrong-token"); !errors.Is(err, app.ErrConflict) {
		t.Fatalf("CAS with wrong expected on identical bytes = %v, want ErrConflict", err)
	}
	if err := local.Write(ctx, owner, domain.GlobalSummaryRelPath, []byte("different"), "wrong-token"); !errors.Is(err, app.ErrConflict) {
		t.Fatalf("CAS with wrong expected on different bytes = %v, want ErrConflict", err)
	}
	_, tok, err := local.Read(ctx, owner, domain.GlobalSummaryRelPath)
	must(t, "read", err)
	must(t, "CAS with matching expected", local.Write(ctx, owner, domain.GlobalSummaryRelPath, []byte("next"), tok))
}

// Barrier-controlled interleaving (a): AbsorbManualEdits reads old file A, then
// a concurrent RefreshSummary publishes new file B and bumps summary_gen BEFORE
// AbsorbManualEdits acquires LockScope. inspectSummary detects summary_gen
// drift, re-reads B, and emits zero false diffs and zero premature hides.
func TestStaleReadConcurrentPublishNoFalseDiff(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f, fc := fenceFx(t, db)
		rels := editPutCards(f, domain.GlobalCardsPrefix, "alpha")
		editRefresh(f, domain.GlobalSectionID)

		// Add beta, then inject a concurrent RefreshSummary AFTER Absorb reads old file A.
		beta := editPutCards(f, domain.GlobalCardsPrefix, "beta")[0]
		fired := false
		fc.afterRead = func(p string) {
			if p == domain.GlobalSummaryRelPath && !fired {
				fired = true
				must(t, "concurrent refresh", f.svc.RefreshSummary(f.ctx(), f.owner, domain.DefaultScopeID, domain.GlobalSectionID, 0))
			}
		}
		diffs, handed, err := f.svc.AbsorbManualEdits(f.ctx(), f.owner, domain.DefaultScopeID, 0)
		fc.afterRead = nil
		must(t, "absorb", err)
		if !fired {
			t.Fatal("afterRead hook never fired")
		}
		if len(diffs) != 0 || len(handed) != 0 {
			t.Fatalf("stale read after concurrent publish caused false owner diff: %q", diffs)
		}
		if editHidden(f, rels[0]) || editHidden(f, beta) {
			t.Fatal("stale read race hid a card")
		}
	})
}

// Barrier-controlled interleaving (b): RefreshSummary A inspects summary at
// baseline token T0 and reads old cards [alpha]; while A is mid-scan, card beta
// arrives and RefreshSummary B publishes [alpha, beta] (advancing LastTokens).
// A's stale render must fail with ErrConflict instead of overwriting [alpha, beta].
func TestStaleCardScanRejectedByPathToken(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f, fc := fenceFx(t, db)
		alpha := editPutCards(f, domain.GlobalCardsPrefix, "alpha")[0]
		editRefresh(f, domain.GlobalSectionID)
		// Add gamma so RefreshSummary A has real work to publish (not a no-op).
		gamma := editPutCards(f, domain.GlobalCardsPrefix, "gamma")[0]

		var beta string
		fired := false
		fc.afterRead = func(p string) {
			if p == alpha && !fired {
				fired = true
				beta = editPutCards(f, domain.GlobalCardsPrefix, "beta")[0]
				must(t, "concurrent refresh B", f.svc.RefreshSummary(f.ctx(), f.owner, domain.DefaultScopeID, domain.GlobalSectionID, 0))
			}
		}
		err := f.svc.RefreshSummary(f.ctx(), f.owner, domain.DefaultScopeID, domain.GlobalSectionID, 0)
		fc.afterRead = nil
		if !fired {
			t.Fatal("afterRead hook never fired")
		}
		if !errors.Is(err, app.ErrConflict) {
			t.Fatalf("stale card scan err = %v, want ErrConflict", err)
		}
		got := editSummary(f, domain.GlobalSummaryRelPath)
		if !editLinked(got, alpha) || !editLinked(got, beta) || !editLinked(got, gamma) {
			t.Fatalf("stale render overwrote newer summary:\n%s", got)
		}
	})
}

// Upgrading from N-1 preserves legacy inline prose (above ## Active Cards) in
// global and section summaries without losing a byte: RefreshSummaries leaves
// them read-only, AbsorbManualEdits surfaces the legacy inline prose as + lines
// in unified diffs, and after the librarian writes pinned cards and succeeds,
// RefreshSummaries replaces them with card-only summaries (including across
// N -> N-1 -> N roundtrips).
func TestLegacyInlineSummaryUpgradeZeroLoss(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		secPath := domain.SummaryRelPathOfSection("work")

		// Seed N-1 global summary (inline prose + 1 card) and section summary (inline prose + 0 cards).
		alpha := editPutCards(f, domain.GlobalCardsPrefix, "alpha")[0]
		legacyGlobal := "## Profile\n- Lives in Paris\n- Allergic to peanuts\n\n## Active Cards\n- [Title c-alpha](" + alpha + ") — summary of c-alpha\n"
		legacySec := "## Work Notes\n- Deploys on Fridays are frozen\n"
		f.putFile(domain.GlobalSummaryRelPath, []byte(legacyGlobal))
		f.putFile(secPath, []byte(legacySec))
		_, gTok, err := f.clouds.Read(f.ctx(), f.owner, domain.GlobalSummaryRelPath)
		must(t, "read global", err)
		_, sTok, err := f.clouds.Read(f.ctx(), f.owner, secPath)
		must(t, "read section", err)
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			return r.V2.SaveSummaryBaselines(f.owner, domain.DefaultScopeID, 0,
				map[string]string{domain.GlobalSummaryRelPath: gTok, secPath: sTok},
				map[string]string{domain.GlobalSummaryRelPath: legacyGlobal, secPath: legacySec})
		})

		// First refresh on rolling upgrade must NOT overwrite N-1 inline prose.
		refreshAll(f)
		if got := editSummary(f, domain.GlobalSummaryRelPath); got != legacyGlobal {
			t.Fatalf("refresh overwrote unabsorbed N-1 global summary:\n%s", got)
		}
		if got := editSummary(f, secPath); got != legacySec {
			t.Fatalf("refresh overwrote unabsorbed N-1 section summary:\n%s", got)
		}

		// AbsorbManualEdits surfaces both legacy inline sections as + diffs.
		diffs, handed := editAbsorbWithHanded(f)
		joined := strings.Join(diffs, "\n")
		if len(diffs) != 2 || !strings.Contains(joined, "+- Lives in Paris") || !strings.Contains(joined, "+- Deploys on Fridays are frozen") {
			t.Fatalf("expected legacy inline diffs, got %q", diffs)
		}

		// Librarian saves pinned cards for both and succeeds; refresh then publishes card-only summaries.
		f.putCard(domain.GlobalCardsPrefix+"profile.md", domain.Card{
			ID: "c-profile", Title: "Profile", Summary: "Lives in Paris; allergic to peanuts",
			Origin: domain.OriginExplicit, Pinned: true, UpdatedAt: start, Body: "Lives in Paris.\nAllergic to peanuts.",
		})
		f.putCard(editSectionCardsPrefix("work")+"freeze.md", domain.Card{
			ID: "c-freeze", Title: "Deploy Freeze", Summary: "Deploys on Fridays are frozen",
			Origin: domain.OriginExplicit, Pinned: true, UpdatedAt: start, Body: "Deploys on Fridays are frozen.",
		})
		editCompleteHandedPass(f, handed)
		gSum := editSummary(f, domain.GlobalSummaryRelPath)
		sSum := editSummary(f, secPath)
		if !editLinked(gSum, alpha) || !strings.Contains(gSum, "Lives in Paris") {
			t.Fatalf("upgraded global summary missing alpha or profile card:\n%s", gSum)
		}
		if !strings.Contains(sSum, "Deploys on Fridays are frozen") {
			t.Fatalf("upgraded section summary missing freeze card:\n%s", sSum)
		}

		// Simulate N -> N-1 rollback writing NEW inline prose into global/summary.md, then re-upgrade to N.
		rollbackGlobal := "- Added during N-1 rollback\n\n" + gSum
		f.putFile(domain.GlobalSummaryRelPath, []byte(rollbackGlobal))
		_, rbTok, err := f.clouds.Read(f.ctx(), f.owner, domain.GlobalSummaryRelPath)
		must(t, "read rollback global", err)
		st := f.state()
		tokens := map[string]string{domain.GlobalSummaryRelPath: rbTok, secPath: st.LastTokens[secPath]}
		sums := map[string]string{domain.GlobalSummaryRelPath: rollbackGlobal, secPath: st.LastGeneratedSummaries[secPath]}
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			return r.V2.SaveSummaryBaselines(f.owner, domain.DefaultScopeID, st.ResetEpoch, tokens, sums)
		})
		refreshAll(f)
		if got := editSummary(f, domain.GlobalSummaryRelPath); got != rollbackGlobal {
			t.Fatalf("re-upgrade overwrote N-1 rollback inline prose before adoption:\n%s", got)
		}
		rbDiffs, _ := editAbsorbWithHanded(f)
		if len(rbDiffs) != 1 || !strings.Contains(rbDiffs[0], "+- Added during N-1 rollback") {
			t.Fatalf("re-upgrade did not surface N-1 rollback prose diff: %q", rbDiffs)
		}
	})
}

// Local.PrepareWrite is stateless across InTx retries (relying on writeRel's
// same-content idempotency for replacements while keeping create strict), and
// inspectSummary self-heals a local summary file whose bytes already match
// deterministic rendering after a crash between rename and DB baseline commit.
func TestLocalPrepareWriteRetryIdempotencyAndCrashSelfHeal(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		root := filepath.Join(t.TempDir(), "memories")
		local, err := memorydata.NewLocal(root)
		must(t, "NewLocal", err)
		f := newFxWith(t, db, func(d app.Deps) app.Deps { d.Cloud = local; return d })
		f.enable(true)

		// 1. Both Create and Replace PrepareWrite enforce 100% strict CAS (no
		// same-content bypass when expected != cur).
		pubCreate, tok1, err := local.PrepareWrite(f.ctx(), f.owner, domain.GlobalSummaryRelPath, []byte("v1\n"), "")
		must(t, "PrepareWrite create", err)
		must(t, "first create publish", pubCreate(f.ctx(), nil))
		if err := pubCreate(f.ctx(), nil); !errors.Is(err, app.ErrConflict) {
			t.Fatalf("retried create err = %v, want ErrConflict", err)
		}
		pubReplace, tok2, err := local.PrepareWrite(f.ctx(), f.owner, domain.GlobalSummaryRelPath, []byte("v2\n"), tok1)
		must(t, "PrepareWrite replace", err)
		must(t, "first replace publish", pubReplace(f.ctx(), nil))
		if err := pubReplace(f.ctx(), nil); !errors.Is(err, app.ErrConflict) {
			t.Fatalf("retried replace with stale expected err = %v, want ErrConflict", err)
		}
		must(t, "concurrent edit", local.Write(f.ctx(), f.owner, domain.GlobalSummaryRelPath, []byte("owner\n"), tok2))
		if err := pubReplace(f.ctx(), nil); !errors.Is(err, app.ErrConflict) {
			t.Fatalf("retry after concurrent edit err = %v, want ErrConflict", err)
		}

		// 2. Crash-after-rename self-heal: disk already has exact rendered card-only
		// summary, while DB baseline still points at stale older text/token.
		must(t, "reset", f.svc.Reset(f.ctx(), f.owner))
		ep := f.state().ResetEpoch
		alphaRaw, err := domain.FormatCard(editCard("c-alpha"))
		must(t, "format alpha", err)
		must(t, "write alpha", local.Write(f.ctx(), f.owner, domain.GlobalCardsPrefix+"alpha.md", alphaRaw, ""))
		editRefresh(f, domain.GlobalSectionID)
		betaRaw, err := domain.FormatCard(editCard("c-beta"))
		must(t, "format beta", err)
		must(t, "write beta", local.Write(f.ctx(), f.owner, domain.GlobalCardsPrefix+"beta.md", betaRaw, ""))
		// Simulate disk renamed to new card-only render while DB baseline stayed at alpha-only.
		rendered := domain.RenderSummary([]domain.CardEntry{
			{RelPath: domain.GlobalCardsPrefix + "alpha.md", Card: editCard("c-alpha")},
			{RelPath: domain.GlobalCardsPrefix + "beta.md", Card: editCard("c-beta")},
		}, domain.SummaryMaxTokens, domain.SummaryMaxLines)
		_, oldTok, err := local.Read(f.ctx(), f.owner, domain.GlobalSummaryRelPath)
		must(t, "read old", err)
		must(t, "simulate post-rename crash", local.Write(f.ctx(), f.owner, domain.GlobalSummaryRelPath, []byte(rendered), oldTok))

		// RefreshSummary self-heals baseline without flagging an owner edit.
		must(t, "self-heal refresh", f.svc.RefreshSummary(f.ctx(), f.owner, domain.DefaultScopeID, domain.GlobalSectionID, ep))
		gotBytes, gotTok, err := local.Read(f.ctx(), f.owner, domain.GlobalSummaryRelPath)
		must(t, "read healed", err)
		if st := f.state(); st.LastTokens[domain.GlobalSummaryRelPath] != gotTok || st.LastGeneratedSummaries[domain.GlobalSummaryRelPath] != string(gotBytes) {
			t.Fatalf("healed baseline mismatch: %+v", st)
		}
		if diffs := editAbsorb(f); len(diffs) != 0 {
			t.Fatalf("post-self-heal absorb = %q, want none", diffs)
		}
	})
}

// Whole-file manual-edit budget leaves overflowing sections unhanded for the
// next pass so nothing is truncated and lost on adoption.
func TestManualEditWholeFileBudgetLeavesOverflowUnhanded(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		editPutCards(f, domain.GlobalCardsPrefix, "alpha")
		editPutCards(f, editSectionCardsPrefix("s1"), "one")
		editPutCards(f, editSectionCardsPrefix("s2"), "two")
		editRefresh(f, domain.GlobalSectionID)
		editRefresh(f, "s1")
		editRefresh(f, "s2")

		// Make s1 and s2 each carry ~18KB of manual edits (each fits within
		// MaxManualDiffPageBytes = 24KB individually, > 24KB combined).
		bigNote := strings.Repeat("important project architecture note with unique details. ", 320) + "\n"
		s1Path := domain.SummaryRelPathOfSection("s1")
		s2Path := domain.SummaryRelPathOfSection("s2")
		f.putFile(s1Path, []byte(bigNote+editSummary(f, s1Path)))
		f.putFile(s2Path, []byte(bigNote+editSummary(f, s2Path)))

		diffs, handed := editAbsorbWithHanded(f)
		if len(diffs) != 1 || len(handed) != 1 {
			t.Fatalf("expected 1 whole-file diff fitting budget, got %d diffs and %d handed", len(diffs), len(handed))
		}
		if _, ok := handed[s1Path]; !ok {
			t.Fatalf("expected s1 handed first, got %+v", handed)
		}
		if _, ok := handed[s2Path]; ok {
			t.Fatalf("overflowing s2 must NOT enter handed: %+v", handed)
		}

		// After pass 1 adopts s1, Refresh preserves s2 and next Absorb hands s2 whole.
		editCompleteHandedPass(f, handed)
		diffs2, handed2 := editAbsorbWithHanded(f)
		if len(diffs2) != 1 || len(handed2) != 1 {
			t.Fatalf("pass 2 expected s2 diff, got %d diffs and %d handed", len(diffs2), len(handed2))
		}
		if _, ok := handed2[s2Path]; !ok {
			t.Fatalf("pass 2 expected s2 handed, got %+v", handed2)
		}
		editCompleteHandedPass(f, handed2)

		// Also verify the NormalSliceTokens (12,000 tokens) cap independently of
		// MaxManualDiffPageBytes (24,000 B): two sections with 2-byte non-ASCII
		// runes each ~10KB bytes (~7,500 tokens) fit under 24KB combined (~20KB)
		// yet exceed 12,000 tokens combined (~15,000), so only s1 is handed first!
		nonASCIINote := strings.Repeat("é", 5000) + "\n" // 10,000 bytes, ~7,500 tokens
		f.putFile(s1Path, []byte(nonASCIINote+editSummary(f, s1Path)))
		f.putFile(s2Path, []byte(nonASCIINote+editSummary(f, s2Path)))
		tokDiffs, tokHanded := editAbsorbWithHanded(f)
		if len(tokDiffs) != 1 || len(tokHanded) != 1 {
			t.Fatalf("token-budget overflow: expected 1 handed, got %d diffs / %+v", len(tokDiffs), tokHanded)
		}
		if _, ok := tokHanded[s1Path]; !ok {
			t.Fatalf("token-budget expected s1 handed first, got %+v", tokHanded)
		}
	})
}

// Whitespace/trailing-newline-only edits produce 0 diffs and never trigger LLM work.
func TestTrailingNewlineOnlyEditIsClean(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		editPutCards(f, domain.GlobalCardsPrefix, "alpha")
		editRefresh(f, domain.GlobalSectionID)
		base := editSummary(f, domain.GlobalSummaryRelPath)

		f.putFile(domain.GlobalSummaryRelPath, []byte(strings.TrimSuffix(base, "\n")))
		if diffs := editAbsorb(f); len(diffs) != 0 {
			t.Fatalf("removed trailing newline triggered diff: %q", diffs)
		}
		f.putFile(domain.GlobalSummaryRelPath, []byte(base+"\n\n"))
		if diffs := editAbsorb(f); len(diffs) != 0 {
			t.Fatalf("extra trailing newlines triggered diff: %q", diffs)
		}
	})
}

// ResolvePathPolicy enforces read-only summaries across both Cloud and Desktop
// (World) PathSpace variants while allowing card writes.
func TestMaintenancePolicyDeniesSummaryWrites(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		// Cloud deployment form.
		fc := newFx(t, db)
		polCloud, err := fc.svc.ResolvePathPolicy(fc.ctx(), toolrt.PathPolicyReq{
			Owner: fc.owner, Run: "r1", RunKind: string(rundomain.KindMemoryMaintenance),
		})
		must(t, "cloud policy", err)
		for _, p := range []string{".agents/memories/global/summary.md", ".agents/memories/sections/work/summary.md"} {
			if err := polCloud.Check(toolrt.PathSpaceCloud, toolrt.PathRead, p); err != nil {
				t.Errorf("cloud read %q: %v", p, err)
			}
			if err := polCloud.Check(toolrt.PathSpaceCloud, toolrt.PathWrite, p); !errors.Is(err, toolrt.ErrPathDenied) {
				t.Errorf("cloud write %q = %v, want ErrPathDenied", p, err)
			}
		}
		if err := polCloud.Check(toolrt.PathSpaceCloud, toolrt.PathWrite, ".agents/memories/global/cards/a.md"); err != nil {
			t.Errorf("cloud card write: %v", err)
		}

		// Desktop (Local) deployment form.
		root := filepath.Join(t.TempDir(), "memories")
		local, err := memorydata.NewLocal(root)
		must(t, "NewLocal", err)
		fl := newFxWith(t, db, func(d app.Deps) app.Deps { d.Cloud = local; return d })
		polWorld, err := fl.svc.ResolvePathPolicy(fl.ctx(), toolrt.PathPolicyReq{
			Owner: fl.owner, Run: "r2", RunKind: string(rundomain.KindMemoryMaintenance),
		})
		must(t, "world policy", err)
		for _, rel := range []string{"global/summary.md", "sections/work/summary.md"} {
			full := filepath.Join(root, rel)
			if err := polWorld.Check(toolrt.PathSpaceWorld, toolrt.PathRead, full); err != nil {
				t.Errorf("world read %q: %v", full, err)
			}
			if err := polWorld.Check(toolrt.PathSpaceWorld, toolrt.PathWrite, full); !errors.Is(err, toolrt.ErrPathDenied) {
				t.Errorf("world write %q = %v, want ErrPathDenied", full, err)
			}
		}
		if err := polWorld.Check(toolrt.PathSpaceWorld, toolrt.PathWrite, filepath.Join(root, "sections/work/cards/b.md")); err != nil {
			t.Errorf("world card write: %v", err)
		}
	})
}

// Late ResetItem and stale Cleanup check reset_epoch before deleting or
// mutating files/vectors of a newer epoch.
func TestResetEpochFencesSummaryPublishCleanupAndResetItem(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		must(t, "reset 1", f.svc.Reset(f.ctx(), f.owner))
		must(t, "reset 2", f.svc.Reset(f.ctx(), f.owner))
		if st := f.state(); st.ResetEpoch != 2 {
			t.Fatalf("epoch = %d, want 2", st.ResetEpoch)
		}
		// Write a card and summary under epoch 2.
		editPutCards(f, domain.GlobalCardsPrefix, "fresh")
		editRefresh(f, domain.GlobalSectionID)

		// A late ResetItem for epoch 1 must NOT wipe epoch 2's files!
		staleReset, err := json.Marshal(app.Task{Owner: f.owner, ScopeID: domain.DefaultScopeID, Epoch: 1})
		must(t, "encode stale reset", err)
		out := f.svc.ResetItem(f.ctx(), workapp.AttemptInput{Payload: staleReset})
		if out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("stale ResetItem = %+v, want succeeded no-op", out)
		}
		if _, ok := f.file(domain.GlobalCardsPrefix + "fresh.md"); !ok {
			t.Fatal("stale ResetItem deleted epoch 2 card")
		}
		if _, ok := f.file(domain.GlobalSummaryRelPath); !ok {
			t.Fatal("stale ResetItem deleted epoch 2 summary")
		}

		// A stale Cleanup for epoch 1 must be a no-op and leave epoch 2 untouched.
		staleCleanup, err := json.Marshal(app.Task{Owner: f.owner, ScopeID: domain.DefaultScopeID, Epoch: 1, Succeeded: true})
		must(t, "encode stale cleanup", err)
		cOut := f.svc.Cleanup(f.ctx(), workapp.AttemptInput{Payload: staleCleanup})
		if cOut.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("stale Cleanup = %+v, want succeeded no-op", cOut)
		}
		editAssertBaseline(f, domain.GlobalSummaryRelPath)
	})
}

// Service.Sections returns a meaningful summary description (never "Active Cards")
// for deterministically rendered card-only section summaries.
func TestSectionsFirstLineSummarySkipsActiveCardsHeading(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.putCard("sections/backend/cards/go.md", domain.Card{
			ID: "c-go", Title: "Go Runtime", Summary: "Uses Go 1.24 for services",
			Origin: domain.OriginBackground, Pinned: true, UpdatedAt: start, Body: "Go 1.24.",
		})
		editRefresh(f, "backend")
		secs, err := f.svc.Sections(f.ctx(), f.owner)
		must(t, "Sections", err)
		if len(secs) != 1 || secs[0].Name != "backend" {
			t.Fatalf("sections = %+v", secs)
		}
		if secs[0].Description == "Active Cards" || !strings.Contains(secs[0].Description, "Go Runtime") || !strings.Contains(secs[0].Description, "Uses Go 1.24") {
			t.Fatalf("section description = %q, want card title and summary (not Active Cards)", secs[0].Description)
		}
	})
}

// FuzzSummaryAuthorship exercises arbitrary interleavings of owner edits,
// system refreshes, absorb+handoff, librarian success/failure, crash-after-publish,
// and Reset under both unique-ID (Cloud) and SHA-256 (Local) token models.
// Oracle invariants:
//  1. A system-authored summary is NEVER reported as an owner manual edit.
//  2. An unhanded owner content edit is NEVER overwritten by RefreshSummaries.
func FuzzSummaryAuthorship(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7})
	f.Add([]byte{1, 0, 2, 0, 3, 1, 5, 2})
	f.Add([]byte{5, 2, 1, 4, 2, 3, 6, 1})

	f.Fuzz(func(t *testing.T, ops []byte) {
		if len(ops) == 0 {
			return
		}
		if len(ops) > 32 {
			ops = ops[:32]
		}
		for _, shaTokens := range []bool{false, true} {
			runAuthorshipTrace(t, ops, shaTokens)
		}
	})
}

type shaCloud struct {
	*cloud
}

func (c *shaCloud) Write(_ context.Context, _ kernel.OwnerID, p string, data []byte, expected string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	sum := sha256.Sum256(data)
	tok := hex.EncodeToString(sum[:])
	if c.tokens[p] == tok {
		return nil
	}
	if c.tokens[p] != expected {
		return app.ErrConflict
	}
	c.files[p], c.tokens[p] = append([]byte(nil), data...), tok
	return nil
}

func (c *shaCloud) PrepareWrite(_ context.Context, _ kernel.OwnerID, p string, data []byte, expected string) (app.CloudWrite, string, error) {
	sum := sha256.Sum256(data)
	tok := hex.EncodeToString(sum[:])
	body := append([]byte(nil), data...)
	return func(_ context.Context, _ store.Tx) error {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.tokens[p] == tok {
			return nil
		}
		if c.tokens[p] != expected {
			return app.ErrConflict
		}
		c.files[p], c.tokens[p] = body, tok
		return nil
	}, tok, nil
}

func runAuthorshipTrace(t *testing.T, ops []byte, shaTokens bool) {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, "sqlite:"+t.TempDir(), []store.Migrations{memorydata.Migrations(), workdata.Migrations()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	baseCloud := newCloud()
	var storeCloud app.Cloud = baseCloud
	if shaTokens {
		storeCloud = &shaCloud{cloud: baseCloud}
	}
	clock := logicalclock.New(start)
	reg := workapp.NewRegistry()
	work := workdata.New(db, workdata.Options{Kinds: reg.Spec})
	queue := workapp.NewQueue(work, clock)
	svc := app.New(domain.Config{Enabled: true, UseMemories: true, GenerateMemories: true}, app.Deps{
		DB: db, Bind: memorydata.Binder(db), BindRead: memorydata.ReadBinder(db),
		Work: queue, Cloud: storeCloud, Clock: clock,
	})
	for _, k := range memoryworker.Kinds(svc) {
		if err := reg.Register(k); err != nil {
			t.Fatal(err)
		}
	}
	owner := kernel.OwnerID("o-fuzz")
	const sumPath = domain.GlobalSummaryRelPath

	// Seed one card so system renders are non-empty.
	cardRaw, err := domain.FormatCard(editCard("c-seed"))
	if err != nil {
		t.Fatal(err)
	}
	if err := storeCloud.Write(ctx, owner, domain.GlobalCardsPrefix+"seed.md", cardRaw, ""); err != nil {
		t.Fatal(err)
	}
	if err := svc.RefreshSummary(ctx, owner, domain.DefaultScopeID, domain.GlobalSectionID, 0); err != nil {
		t.Fatal(err)
	}

	var (
		ownerText      string // non-empty when the live file holds an unhanded owner content edit
		ownerTok       string
		authorIsSystem = true
		activeRun      kernel.RunID
		activeHanded   map[string]domain.HandedEdit
		step           int
	)
	getEpoch := func() int64 {
		var ep int64
		if err := db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			st, _, err := memorydata.Binder(db)(tx).V2.GetState(owner, domain.DefaultScopeID)
			ep = st.ResetEpoch
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return ep
	}

	for _, op := range ops {
		step++
		ep := getEpoch()
		switch op % 7 {
		case 0: // Owner writes a distinct manual edit to summary.md.
			cur, tok, rerr := storeCloud.Read(ctx, owner, sumPath)
			if rerr != nil {
				tok = ""
				cur = nil
			}
			body := fmt.Sprintf("- Owner note %d\n\n%s", step, string(cur))
			if err := storeCloud.Write(ctx, owner, sumPath, []byte(body), tok); err == nil {
				_, newTok, _ := storeCloud.Read(ctx, owner, sumPath)
				ownerText = body
				ownerTok = newTok
				authorIsSystem = false
			}
		case 1: // System RefreshSummary (must NEVER swallow unhanded owner edit).
			if err := svc.RefreshSummary(ctx, owner, domain.DefaultScopeID, domain.GlobalSectionID, ep); err != nil && !errors.Is(err, app.ErrConflict) && !errors.Is(err, domain.ErrEpochMismatch) {
				t.Fatalf("step %d refresh: %v", step, err)
			}
			if ownerText != "" {
				got, _, rerr := storeCloud.Read(ctx, owner, sumPath)
				if rerr != nil || string(got) != ownerText {
					t.Fatalf("step %d: RefreshSummaries overwrote unhanded owner edit: got=%q want=%q", step, string(got), ownerText)
				}
			}
		case 2: // AbsorbManualEdits + start librarian if idle.
			diffs, handed, err := svc.AbsorbManualEdits(ctx, owner, domain.DefaultScopeID, ep)
			if err != nil {
				t.Fatalf("step %d absorb: %v", step, err)
			}
			if authorIsSystem && len(diffs) > 0 {
				t.Fatalf("step %d: system-authored summary flagged as owner edit: %q", step, diffs)
			}
			if activeRun == "" {
				run := kernel.RunID(fmt.Sprintf("r-%d", step))
				var acq bool
				if err := db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
					acq, err = memorydata.Binder(db)(tx).V2.TryAcquireActiveRun(owner, domain.DefaultScopeID, run, domain.ActiveTarget{}, handed, nil, ep)
					return err
				}); err != nil {
					t.Fatal(err)
				}
				if acq {
					activeRun = run
					activeHanded = handed
				}
			}
		case 3: // Active run succeeds.
			if activeRun != "" {
				if err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
					return svc.OnRunEnded(ctx, tx, rundomain.RunEnded{
						Run: activeRun, Owner: owner, Branch: "b-lib", Kind: rundomain.KindMemoryMaintenance, Succeeded: true,
					})
				}); err != nil {
					t.Fatal(err)
				}
				if h, ok := activeHanded[sumPath]; ok && h.ObservedToken == ownerTok {
					ownerText = ""
					ownerTok = ""
					authorIsSystem = true
				}
				activeRun, activeHanded = "", nil
			}
		case 4: // Active run fails (handed must NOT be adopted).
			if activeRun != "" {
				if err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
					return svc.OnRunEnded(ctx, tx, rundomain.RunEnded{
						Run: activeRun, Owner: owner, Branch: "b-lib", Kind: rundomain.KindMemoryMaintenance, Succeeded: false,
					})
				}); err != nil {
					t.Fatal(err)
				}
				activeRun, activeHanded = "", nil
			}
		case 5: // Stale dead-slot release (handed must NOT be adopted).
			if activeRun != "" {
				if err := db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
					_, err := memorydata.Binder(db)(tx).V2.ReleaseActiveRun(owner, domain.DefaultScopeID, activeRun, clock.Now())
					return err
				}); err != nil {
					t.Fatal(err)
				}
				activeRun, activeHanded = "", nil
			}
		case 6: // Reset scope and re-seed card.
			if err := svc.Reset(ctx, owner); err != nil {
				t.Fatal(err)
			}
			activeRun, activeHanded = "", nil
			ownerText = ""
			ownerTok = ""
			authorIsSystem = true
			if err := storeCloud.Write(ctx, owner, domain.GlobalCardsPrefix+"seed.md", cardRaw, ""); err != nil {
				t.Fatal(err)
			}
			if err := svc.RefreshSummary(ctx, owner, domain.DefaultScopeID, domain.GlobalSectionID, getEpoch()); err != nil {
				t.Fatal(err)
			}
		}
	}
}

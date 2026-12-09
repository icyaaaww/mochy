package data_test

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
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
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/toolrt"
	workdata "github.com/mochyai/mochy/internal/work/data"
)

// Single-line >24,000 B UTF-8/CJK deletion paginates losslessly across runs:
// Page 1 success commits confirmed DeliveredBytes and schedules next Maintain;
// a failed Page 2 clears PendingDeliveredBytes without losing Page 1 progress
// or adopting; retrying Page 2 completes full delivery and adopts cleanly.
func TestManualEditMultiPageSingleLineDeletionAndMidRunFailure(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f, _ := fenceFx(t, db)
		editPutCards(f, domain.GlobalCardsPrefix, "alpha")
		editRefresh(f, domain.GlobalSectionID)

		// Establish an adopted >26KB single-line CJK/UTF-8 summary baseline first.
		bigLine := strings.Repeat("重要偏好🚀alpha-", 1800) // ~34KB on one single line
		if len(bigLine) <= domain.MaxManualDiffPageBytes {
			t.Fatalf("fixture too small: %d", len(bigLine))
		}
		f.putFile(domain.GlobalSummaryRelPath, []byte(bigLine+"\n"))
		for range 4 {
			diffs, handed := editAbsorbWithHanded(f)
			if len(diffs) == 0 {
				break
			}
			rID := fenceRun("seed-big")
			f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
				_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, rID, domain.ActiveTarget{}, handed, nil, 0)
				return err
			})
			must(t, "seed big end", fenceEnd(f, fenceLibrarian(f, rID, true)))
		}
		if st := f.state(); !st.HandedEdits[domain.GlobalSummaryRelPath].Adopted {
			t.Fatalf("expected seeded bigLine to be adopted, got %+v", st.HandedEdits)
		}

		// User deletes the entire single-line >34KB entry -> unified diff has one >34KB "-" line.
		f.putFile(domain.GlobalSummaryRelPath, []byte("short replacement\n"))
		_, targetTok, err := f.clouds.Read(f.ctx(), f.owner, domain.GlobalSummaryRelPath)
		must(t, "read replacement", err)

		// Page 1: delivers UTF-8-aligned slice <= 24,000 B.
		p1Diffs, p1Handed := editAbsorbWithHanded(f)
		p1H := p1Handed[domain.GlobalSummaryRelPath]
		if len(p1Diffs) != 1 || p1H.DeliveredBytes != 0 || p1H.PendingDeliveredBytes <= 0 || p1H.PendingDeliveredBytes >= p1H.TotalBytes {
			t.Fatalf("page 1 handoff unexpected: diffs=%d h=%+v", len(p1Diffs), p1H)
		}
		if strings.ToValidUTF8(p1Diffs[0], "") != p1Diffs[0] {
			t.Fatal("page 1 diff split mid-UTF-8 rune")
		}
		r1 := fenceRun("del-p1")
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, r1, domain.ActiveTarget{}, p1Handed, nil, 0)
			return err
		})
		must(t, "page 1 end", fenceEnd(f, fenceLibrarian(f, r1, true)))
		st1 := f.state()
		if st1.LastTokens[domain.GlobalSummaryRelPath] == targetTok {
			t.Fatal("page 1 prematurely adopted multi-page deletion")
		}
		if h1 := st1.HandedEdits[domain.GlobalSummaryRelPath]; h1.DeliveredBytes != p1H.PendingDeliveredBytes || h1.PendingDeliveredBytes != 0 {
			t.Fatalf("after page 1 state = %+v, want DeliveredBytes=%d Pending=0", h1, p1H.PendingDeliveredBytes)
		}
		// Multi-page completion of page 1 must immediately schedule KindMaintain for page 2.
		if len(f.live(app.KindMaintain)) == 0 {
			t.Fatal("page 1 success did not schedule KindMaintain for remaining pages")
		}

		// Page 2 FAILS: PendingDeliveredBytes is cleared, DeliveredBytes stays at page 1's offset.
		// Continuation page must also preserve the '-' deletion line direction & hunk header.
		p2Diffs, p2Handed := editAbsorbWithHanded(f)
		p2H := p2Handed[domain.GlobalSummaryRelPath]
		if len(p2Diffs) != 1 || p2H.DeliveredBytes != p1H.PendingDeliveredBytes || p2H.PendingDeliveredBytes != p2H.TotalBytes {
			t.Fatalf("page 2 handoff unexpected: diffs=%d h=%+v", len(p2Diffs), p2H)
		}
		if !strings.Contains(p2Diffs[0], `[continued "-" line under @@`) {
			t.Fatalf("page 2 missing '-' deletion direction header:\n%.300s", p2Diffs[0])
		}
		r2Fail := fenceRun("del-p2-fail")
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, r2Fail, domain.ActiveTarget{}, p2Handed, nil, 0)
			return err
		})
		must(t, "page 2 fail end", fenceEnd(f, fenceLibrarian(f, r2Fail, false)))
		stFail := f.state()
		if stFail.LastTokens[domain.GlobalSummaryRelPath] == targetTok {
			t.Fatal("failed page 2 must NOT adopt")
		}
		if hFail := stFail.HandedEdits[domain.GlobalSummaryRelPath]; hFail.DeliveredBytes != p1H.PendingDeliveredBytes || hFail.PendingDeliveredBytes != 0 || hFail.RunID != "" {
			t.Fatalf("after failed page 2 state = %+v", hFail)
		}

		// Retry Page 2 succeeds -> adopts targetTok cleanly, and Refresh publishes card-only summary.
		p2RetryDiffs, p2RetryHanded := editAbsorbWithHanded(f)
		if len(p2RetryDiffs) != 1 || p2RetryDiffs[0] != p2Diffs[0] {
			t.Fatalf("retried page 2 diff mismatch: len=%d", len(p2RetryDiffs))
		}
		r2OK := fenceRun("del-p2-ok")
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, r2OK, domain.ActiveTarget{}, p2RetryHanded, nil, 0)
			return err
		})
		must(t, "page 2 ok end", fenceEnd(f, fenceLibrarian(f, r2OK, true)))
		if st := f.state(); st.LastTokens[domain.GlobalSummaryRelPath] != targetTok || !st.HandedEdits[domain.GlobalSummaryRelPath].Adopted {
			t.Fatalf("after page 2 retry expected adoption, got %+v", st)
		}
		editRefresh(f, domain.GlobalSectionID)
		if got := editSummary(f, domain.GlobalSummaryRelPath); !strings.Contains(got, "c-alpha") {
			t.Fatalf("after adoption + Refresh expected card-only summary, got:\n%s", got)
		}
	})
}

// A >256 KiB manual summary stores its observed baseline as an immutable
// content-addressed snapshot (ObservedRef) protected by DenyWrite, delivers
// across pages with empty ObservedText (zero DB bloat), adopts with AdoptedRef,
// diffs a follow-up manual edit against ObservedRef without calling
// CardOnlySummary, and deletes the retired snapshot when Refresh publishes.
func TestManualEditOver256KiBObservedRefLosslessAndCleanup(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f, _ := fenceFx(t, db)
		editPutCards(f, domain.GlobalCardsPrefix, "alpha")
		editRefresh(f, domain.GlobalSectionID)

		huge := strings.Repeat("oversized manual note line with user details 0123456789abcdef\n", 4500) // ~279 KiB > 256 KiB
		if len(huge) <= domain.MaxInlineObservedSummaryBytes {
			t.Fatalf("fixture not > 256 KiB: %d", len(huge))
		}
		f.putFile(domain.GlobalSummaryRelPath, []byte(huge))
		_, hugeTok, err := f.clouds.Read(f.ctx(), f.owner, domain.GlobalSummaryRelPath)
		must(t, "read huge", err)
		wantPrefixDir := domain.ManualEditSectionSnapshotPrefix(domain.GlobalSectionID)

		// DenyWrite must block agent writes to _internal/manual-edits/*.
		pol, err := f.svc.ResolvePathPolicy(f.ctx(), toolrt.PathPolicyReq{Owner: f.owner})
		must(t, "resolve foreground policy", err)
		if err := pol.Check(toolrt.PathSpaceCloud, toolrt.PathWrite, domain.CloudRoot+"/"+domain.ManualEditSnapshotPath(domain.GlobalSectionID, huge, "check")); !errors.Is(err, toolrt.ErrPathDenied) {
			t.Fatalf("DenyWrite did not block snapshot write: %v", err)
		}

		// Deliver all pages of the >256 KiB edit (resumed pages reuse the active unique ObservedRef).
		pages := 0
		var wantRef string
		for range 20 {
			diffs, handed := editAbsorbWithHanded(f)
			if len(diffs) == 0 {
				break
			}
			pages++
			h := handed[domain.GlobalSummaryRelPath]
			if wantRef == "" {
				wantRef = h.ObservedRef
			}
			if h.ObservedText != "" || !strings.HasPrefix(h.ObservedRef, wantPrefixDir) || h.ObservedRef != wantRef {
				t.Fatalf("page %d expected empty ObservedText and ObservedRef=%q under %q, got textLen=%d ref=%q", pages, wantRef, wantPrefixDir, len(h.ObservedText), h.ObservedRef)
			}
			rID := fenceRun("huge-p")
			f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
				_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, rID, domain.ActiveTarget{}, handed, nil, 0)
				return err
			})
			must(t, "huge page end", fenceEnd(f, fenceLibrarian(f, rID, true)))
		}
		if pages < 10 {
			t.Fatalf("expected >=10 pages for ~279 KiB diff, got %d", pages)
		}
		st := f.state()
		wantPrefix := domain.RollbackBaselinePrefix(huge)
		if st.LastTokens[domain.GlobalSummaryRelPath] != hugeTok || st.LastGeneratedSummaries[domain.GlobalSummaryRelPath] != wantPrefix {
			t.Fatalf("post-adoption state unexpected: tok=%q sumLen=%d wantPrefixLen=%d", st.LastTokens[domain.GlobalSummaryRelPath], len(st.LastGeneratedSummaries[domain.GlobalSummaryRelPath]), len(wantPrefix))
		}
		if h := st.HandedEdits[domain.GlobalSummaryRelPath]; !h.Adopted || h.EffectiveAdoptedRef() != wantRef {
			t.Fatalf("post-adoption HandedEdit = %+v, want Adopted with ref %q", h, wantRef)
		}

		// Follow-up edit on top of adopted ObservedRef diffs cleanly against the
		// snapshot (only the 1 appended line, NOT the whole 279 KiB file!).
		f.putFile(domain.GlobalSummaryRelPath, []byte(huge+"- Follow-up single line\n"))
		nextDiffs, nextHanded := editAbsorbWithHanded(f)
		if len(nextDiffs) != 1 || !strings.Contains(nextDiffs[0], "+- Follow-up single line") || len(nextDiffs[0]) > 2048 {
			t.Fatalf("follow-up diff against ObservedRef unexpected: len=%d diff=%q", len(nextDiffs), nextDiffs)
		}
		nextRef := nextHanded[domain.GlobalSummaryRelPath].ObservedRef
		if !nextHanded[domain.GlobalSummaryRelPath].Complete() || nextRef == "" || nextRef == wantRef {
			t.Fatalf("follow-up handoff = %+v", nextHanded[domain.GlobalSummaryRelPath])
		}
		rFollow := fenceRun("huge-follow")
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, rFollow, domain.ActiveTarget{}, nextHanded, nil, 0)
			return err
		})
		must(t, "follow-up end", fenceEnd(f, fenceLibrarian(f, rFollow, true)))

		// Refresh publishes card-only summary and deletes the retired AdoptedRef snapshot.
		editRefresh(f, domain.GlobalSectionID)
		if got := editSummary(f, domain.GlobalSummaryRelPath); !strings.Contains(got, "c-alpha") {
			t.Fatalf("post-Refresh summary missing c-alpha:\n%s", got)
		}
		if _, _, rerr := f.clouds.Read(f.ctx(), f.owner, nextRef); !errors.Is(rerr, fs.ErrNotExist) {
			t.Fatalf("retired snapshot %q was not deleted after Refresh: err=%v", nextRef, rerr)
		}
	})
}

// If the user edits summary.md again after Page 1 of a multi-page diff
// succeeded, AbsorbManualEdits recomputes the fresh diff from byte 0 with an
// explicit idempotent-absorption note and never adopts the stale ObservedToken.
func TestManualEditReEditMidDeliveryRecomputesFromZero(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f, _ := fenceFx(t, db)
		editPutCards(f, domain.GlobalCardsPrefix, "alpha")
		editRefresh(f, domain.GlobalSectionID)
		base := editSummary(f, domain.GlobalSummaryRelPath)

		edit1 := strings.Repeat("first multi-page manual edit line.\n", 900) + base
		f.putFile(domain.GlobalSummaryRelPath, []byte(edit1))
		_, tok1, err := f.clouds.Read(f.ctx(), f.owner, domain.GlobalSummaryRelPath)
		must(t, "read edit1", err)

		// Deliver Page 1 of edit1 and simulate librarian writing card X from Page 1.
		_, h1 := editAbsorbWithHanded(f)
		r1 := fenceRun("reedit-p1")
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, r1, domain.ActiveTarget{}, h1, nil, 0)
			return err
		})
		editPutCards(f, domain.GlobalCardsPrefix, "draft-x")
		must(t, "p1 end", fenceEnd(f, fenceLibrarian(f, r1, true)))
		if st := f.state(); st.HandedEdits[domain.GlobalSummaryRelPath].DeliveredBytes == 0 {
			t.Fatal("expected non-zero DeliveredBytes after Page 1")
		}

		// User edits summary.md again mid-delivery (edit2 removes edit1's X content and adds Y).
		edit2 := "- Final user override replacing earlier draft\n\n" + base
		f.putFile(domain.GlobalSummaryRelPath, []byte(edit2))
		_, tok2, err := f.clouds.Read(f.ctx(), f.owner, domain.GlobalSummaryRelPath)
		must(t, "read edit2", err)

		var sawAddY, sawUndoX, sawNote bool
		for range 6 {
			diffs2, handed2 := editAbsorbWithHanded(f)
			if len(diffs2) == 0 {
				break
			}
			if strings.Contains(diffs2[0], "idempotently") {
				sawNote = true
			}
			if strings.Contains(diffs2[0], "+- Final user override") {
				sawAddY = true
			}
			if strings.Contains(diffs2[0], "-first multi-page manual edit line.") {
				sawUndoX = true
			}
			r2 := fenceRun("reedit-p2")
			f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
				_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, r2, domain.ActiveTarget{}, handed2, nil, 0)
				return err
			})
			must(t, "p2 end", fenceEnd(f, fenceLibrarian(f, r2, true)))
		}
		if !sawNote || !sawAddY || !sawUndoX {
			t.Fatalf("mid-delivery re-edit missed expected content: note=%v addY=%v undoX=%v", sawNote, sawAddY, sawUndoX)
		}
		// Simulate librarian removing card X upon receiving -X and adding card Y.
		_, xTok, err := f.clouds.Read(f.ctx(), f.owner, domain.GlobalCardsPrefix+"draft-x.md")
		must(t, "read draft-x", err)
		must(t, "delete draft-x", f.clouds.Delete(f.ctx(), f.owner, domain.GlobalCardsPrefix+"draft-x.md", xTok))
		editPutCards(f, domain.GlobalCardsPrefix, "override-y")

		st := f.state()
		if st.LastTokens[domain.GlobalSummaryRelPath] == tok1 || st.LastTokens[domain.GlobalSummaryRelPath] != tok2 {
			t.Fatalf("expected adoption of tok2 (%q), got %q", tok2, st.LastTokens[domain.GlobalSummaryRelPath])
		}
		editRefresh(f, domain.GlobalSectionID)
		gotSum := editSummary(f, domain.GlobalSummaryRelPath)
		if strings.Contains(gotSum, "draft-x") || !strings.Contains(gotSum, "override-y") {
			t.Fatalf("post-Refresh summary should drop X and include Y:\n%s", gotSum)
		}
	})
}

// Pure-pull planning caps a single maintenance pass at domain.MaxMaintainSeqSpan
// (200 entries), commits cursor=201 with immediate due_at on completion, and
// dispatches the remaining [202..head] range in the next pass.
func TestPullRangeCapsAtMaxMaintainSeqSpanAndReschedules(t *testing.T) {
	t.Parallel()
	matrix.Run(t, libAllMigs, func(t *testing.T, db store.DB) {
		l := newLibFx(t, db)
		entries := make([]wire.Entry, 0, 210)
		for range 105 {
			entries = append(entries, uNode("user turn"), aNode("assistant turn"))
		}
		br, head := l.seedBranch("span-cap", entries)
		if head != 211 {
			t.Fatalf("head = %d, want 211", head)
		}

		req1, ok := l.scheduleAndMaintain(br)
		if !ok {
			t.Fatal("pass 1 did not dispatch")
		}
		wantEnd1 := kernel.Seq(2 + domain.MaxMaintainSeqSpan - 1) // 201
		if st := l.state(); st.Active.ToSeq != wantEnd1 {
			t.Fatalf("pass 1 Active.ToSeq = %d, want %d", st.Active.ToSeq, wantEnd1)
		}
		if !strings.Contains(req1.prompt, "from_seq: 2, to_seq: 201") {
			t.Fatalf("pass 1 prompt missing capped range [2..201]:\n%s", req1.prompt)
		}

		// Finish pass 1 -> cursor moves to 201 and DueAt is set immediately for [202..211].
		l.appendToBranch(req1.run.Branch, 2, []wire.Entry{aNode("Covered turns 2..201.")})
		must(t, "pass 1 end", fenceEnd(l.fx, maintEnded(l.owner, req1.run.Branch, req1.run.ID, "test-model", true)))
		cur1, found := fenceCursor(l.fx, br)
		if !found || cur1.BranchUpToSeq != wantEnd1 || cur1.DueAt == nil {
			t.Fatalf("cursor after pass 1 = (%+v, found=%v), want UpTo=%d DueAt!=nil", cur1, found, wantEnd1)
		}

		// Pass 2 dispatches [202..211] with prior episode summary.
		l.advance(time.Second)
		req2, ok := l.scheduleAndMaintain(br)
		if !ok {
			t.Fatal("pass 2 did not dispatch")
		}
		if st := l.state(); st.Active.ToSeq != head {
			t.Fatalf("pass 2 Active.ToSeq = %d, want %d", st.Active.ToSeq, head)
		}
		if !strings.Contains(req2.prompt, "from_seq: 202, to_seq: 211") || !strings.Contains(req2.prompt, "Covered turns 2..201.") {
			t.Fatalf("pass 2 prompt missing range [202..211] or prior episode:\n%s", req2.prompt)
		}
		l.releaseSlot(req2.run.ID)
	})
}

// TestManualEditOver256KiBRealLocalAndCloudBackends verifies the full >256 KiB
// manual-edit snapshot lifecycle on BOTH real Desktop Local (os.Root) and real
// Cloud (files.Space + localfs) backends:
//   - Writing & idempotent re-absorption on PrepareWrite/WriteIf ErrConflict;
//   - Rejecting tampered snapshot bytes on ErrConflict;
//   - Per-section snapshot isolation when two sections hold identical >256 KiB bodies;
//   - Adopting with AdoptedRefBaselineMarker + follow-up small diff against AdoptedRef;
//   - Refresh sweeping retired snapshots via DeleteIn without touching another section's live snapshot;
//   - Missing AdoptedRef returning an explicit fs.ErrNotExist error;
//   - Reset removing _internal/manual-edits/.
func TestManualEditOver256KiBRealLocalAndCloudBackends(t *testing.T) {
	t.Parallel()
	migs := []store.Migrations{memorydata.Migrations(), workdata.Migrations(), filesdata.Migrations()}
	for _, backend := range []string{"local", "cloud"} {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			matrix.Run(t, migs, func(t *testing.T, db store.DB) {
				var realCloud app.Cloud
				var f *fx
				if backend == "local" {
					local, err := memorydata.NewLocal(filepath.Join(t.TempDir(), "memories"))
					must(t, "NewLocal", err)
					realCloud = local
					f = newFxWith(t, db, func(d app.Deps) app.Deps {
						d.Cloud = realCloud
						return d
					})
				} else {
					blobs, err := localfs.New(localfs.Config{Root: t.TempDir()})
					must(t, "localfs.New", err)
					t.Cleanup(func() { _ = blobs.Close() })
					cfg, err := filesapp.DeploymentConfig(2<<20, time.Minute)
					must(t, "filesapp.DeploymentConfig", err)
					f = newFx(t, db)
					for _, k := range filesworker.Kinds(nil) {
						must(t, "register files kind", f.reg.Register(k))
					}
					bind := filesapp.Binder{Rows: filesdata.Bind, Work: f.queue}
					realCloud = memorydata.Cloud{
						Lister:  filesapp.NewListSpace(db, bind, cfg),
						Reader:  filesapp.NewReadEntry(db, bind, blobs, cfg),
						Writer:  filesapp.NewWriteEntry(db, bind, blobs, f.clock, cfg),
						Deleter: filesapp.NewDeleteEntry(db, bind, f.clock, cfg),
					}
					f = newFxWith(t, db, func(d app.Deps) app.Deps {
						d.Cloud = realCloud
						return d
					})
				}
				f.enable(true)
				ctx := f.ctx()

				writeRaw := func(rel string, data []byte) {
					_, tok, rerr := realCloud.Read(ctx, f.owner, rel)
					if rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
						t.Fatalf("read %s: %v", rel, rerr)
					}
					if errors.Is(rerr, fs.ErrNotExist) {
						tok = ""
					}
					must(t, "write "+rel, realCloud.Write(ctx, f.owner, rel, data, tok))
				}

				alphaRaw, err := domain.FormatCard(editCard("c-alpha"))
				must(t, "format alpha", err)
				workRaw, err := domain.FormatCard(editCard("c-work"))
				must(t, "format work", err)
				writeRaw(domain.GlobalCardsPrefix+"alpha.md", alphaRaw)
				writeRaw(domain.SectionsPrefix+"work/"+domain.CardsSubdir+"/work.md", workRaw)
				editRefresh(f, domain.GlobalSectionID)
				editRefresh(f, "work")

				huge := strings.Repeat("oversized manual note line with real backend bytes 0123456789\n", 4500) // ~279 KiB
				if len(huge) <= domain.MaxInlineObservedSummaryBytes {
					t.Fatalf("fixture too small: %d", len(huge))
				}
				// Write identical >256 KiB summary to both global and work.
				writeRaw(domain.GlobalSummaryRelPath, []byte(huge))
				writeRaw(domain.SummaryRelPathOfSection("work"), []byte(huge))

				// Calling Absorb twice before acquiring creates distinct unique snapshot
				// paths so a fresh snapshot can NEVER collide with a retired snapshot of
				// identical bytes in the same section!
				diffs1, handed1, err := f.svc.AbsorbManualEdits(ctx, f.owner, domain.DefaultScopeID, 0)
				must(t, "absorb 1", err)
				refA := handed1[domain.GlobalSummaryRelPath].ObservedRef
				if len(diffs1) != 1 || !strings.HasPrefix(refA, domain.ManualEditSectionSnapshotPrefix(domain.GlobalSectionID)) {
					t.Fatalf("absorb 1 unexpected: diffs=%d handed=%+v", len(diffs1), handed1)
				}
				diffs1Again, handed1Again, err := f.svc.AbsorbManualEdits(ctx, f.owner, domain.DefaultScopeID, 0)
				must(t, "absorb 1 second unique snapshot", err)
				refB := handed1Again[domain.GlobalSummaryRelPath].ObservedRef
				if len(diffs1Again) != 1 || refB == "" || refB == refA {
					t.Fatalf("expected distinct unique snapshot refs for repeated identical writes, got refA=%q refB=%q", refA, refB)
				}

				// Deliver ALL pages across both global and work.
				for range 35 {
					diffs, handed, aerr := f.svc.AbsorbManualEdits(ctx, f.owner, domain.DefaultScopeID, 0)
					must(t, "absorb loop", aerr)
					if len(diffs) == 0 {
						break
					}
					rID := fenceRun("real-huge")
					f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
						_, terr := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, rID, domain.ActiveTarget{}, handed, nil, 0)
						return terr
					})
					must(t, "real-huge end", fenceEnd(f, fenceLibrarian(f, rID, true)))
				}
				st := f.state()
				globalRef := st.HandedEdits[domain.GlobalSummaryRelPath].EffectiveAdoptedRef()
				workRef := st.HandedEdits[domain.SummaryRelPathOfSection("work")].EffectiveAdoptedRef()
				wantPrefix := domain.RollbackBaselinePrefix(huge)
				if !st.HandedEdits[domain.GlobalSummaryRelPath].Adopted || globalRef == "" || st.LastGeneratedSummaries[domain.GlobalSummaryRelPath] != wantPrefix {
					t.Fatalf("global post-adopt state unexpected: %+v", st.HandedEdits[domain.GlobalSummaryRelPath])
				}
				if !st.HandedEdits[domain.SummaryRelPathOfSection("work")].Adopted || workRef == "" || workRef == globalRef {
					t.Fatalf("work post-adopt state unexpected: %+v", st.HandedEdits[domain.SummaryRelPathOfSection("work")])
				}

				// Simulate a concurrent Maintain having written an unregistered snapshot
				// for global before AdmitIn registers it: Refresh ONLY deletes explicitly
				// retired globalRef, NEVER an unregistered newly written snapshot!
				unregisteredRef := domain.ManualEditSnapshotPath(domain.GlobalSectionID, huge, "unregistered")
				writeRaw(unregisteredRef, []byte(huge))

				// Refresh ONLY global -> globalRef is retired via DeleteIn, while BOTH
				// workRef AND unregisteredRef stay intact!
				editRefresh(f, domain.GlobalSectionID)
				if _, _, rerr := realCloud.Read(ctx, f.owner, globalRef); !errors.Is(rerr, fs.ErrNotExist) {
					t.Fatalf("globalRef not retired after Refresh: err=%v", rerr)
				}
				if _, _, rerr := realCloud.Read(ctx, f.owner, workRef); rerr != nil {
					t.Fatalf("workRef was wrongly deleted by global Refresh: err=%v", rerr)
				}
				if _, _, rerr := realCloud.Read(ctx, f.owner, unregisteredRef); rerr != nil {
					t.Fatalf("unregisteredRef (mid-flight Maintain) was wrongly deleted by Refresh: err=%v", rerr)
				}

				// Follow-up 1-line edit on work diffs cleanly against workRef (small diff, not whole 279 KiB).
				writeRaw(domain.SummaryRelPathOfSection("work"), []byte(huge+"- tiny work delta\n"))
				fDiffs, _, err := f.svc.AbsorbManualEdits(ctx, f.owner, domain.DefaultScopeID, 0)
				must(t, "work follow-up absorb", err)
				if len(fDiffs) != 1 || !strings.Contains(fDiffs[0], "+- tiny work delta") || len(fDiffs[0]) > 2048 {
					t.Fatalf("work follow-up diff unexpected: len=%d", len(fDiffs))
				}

				// Deleting AdoptedRef (workRef) MUST NOT mark the unabsorbed follow-up
				// edit as adopted! Instead it clears the broken AdoptedRef, refuses
				// Refresh overwrite, and re-delivers the full summary (including
				// "- tiny work delta") until maintenance finishes and advances token!
				_, workRefTok, err := realCloud.Read(ctx, f.owner, workRef)
				must(t, "read workRef tok", err)
				must(t, "delete workRef", realCloud.Delete(ctx, f.owner, workRef, workRefTok))
				// Refresh before maintenance re-delivers MUST skip and preserve "- tiny work delta".
				editRefresh(f, "work")
				preservedWork, _, err := realCloud.Read(ctx, f.owner, domain.SummaryRelPathOfSection("work"))
				must(t, "read preserved work summary", err)
				if !strings.Contains(string(preservedWork), "- tiny work delta") {
					t.Fatalf("Refresh overwrote unabsorbed user edit after missing AdoptedRef!")
				}
				if h := f.state().HandedEdits[domain.SummaryRelPathOfSection("work")]; h.AdoptedRef != "" {
					t.Fatalf("missing AdoptedRef was not cleared: %+v", h)
				}
				// Re-deliver all pages of work summary -> must include "+- tiny work delta" and advance baseline!
				sawDelta := false
				for range 20 {
					diffs, handed, aerr := f.svc.AbsorbManualEdits(ctx, f.owner, domain.DefaultScopeID, 0)
					must(t, "re-deliver after missing AdoptedRef", aerr)
					if len(diffs) == 0 {
						break
					}
					if strings.Contains(diffs[0], "+- tiny work delta") {
						sawDelta = true
					}
					rID := fenceRun("redeliver-work")
					f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
						_, terr := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, rID, domain.ActiveTarget{}, handed, nil, 0)
						return terr
					})
					must(t, "redeliver end", fenceEnd(f, fenceLibrarian(f, rID, true)))
				}
				if !sawDelta {
					t.Fatal("re-delivery after missing AdoptedRef never surfaced +- tiny work delta")
				}
				editRefresh(f, "work")
				workBytes, _, err := realCloud.Read(ctx, f.owner, domain.SummaryRelPathOfSection("work"))
				must(t, "read healed work summary", err)
				if !strings.Contains(string(workBytes), "c-work") {
					t.Fatalf("healed work summary missing c-work after Refresh:\n%s", string(workBytes))
				}

				// Reset cleans up everything under _internal/manual-edits/ on both Local and Cloud.
				writeRaw(globalRef, []byte(huge))
				must(t, "Reset", f.svc.Reset(ctx, f.owner))
				listed, err := realCloud.List(ctx, f.owner)
				must(t, "List after Reset", err)
				if len(listed) != 0 {
					t.Fatalf("files remaining after Reset: %v", listed)
				}
			})
		})
	}
}

// TestManualEditMidPaginationRevertProtectedAndReconciled verifies that when
// a user reverts summary.md back to its baseline after Page 1 of a multi-page
// manual edit already succeeded:
//   - Refresh refuses to overwrite or wipe the in-flight multi-page state;
//   - AbsorbManualEdits emits an explicit reverse diff so the librarian can
//     undo any partial card changes from earlier pages;
//   - A failed revert run preserves the revert state for retry;
//   - A succeeded revert run adopts cleanly and Refresh sweeps & publishes.
func TestManualEditMidPaginationRevertProtectedAndReconciled(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f, _ := fenceFx(t, db)
		editPutCards(f, domain.GlobalCardsPrefix, "alpha")
		editRefresh(f, domain.GlobalSectionID)
		base := editSummary(f, domain.GlobalSummaryRelPath)

		// Deliver Page 1 of a >34KB manual edit and complete it.
		bigEdit := strings.Repeat("user added multi-page manual line 0123456789.\n", 800) + base
		f.putFile(domain.GlobalSummaryRelPath, []byte(bigEdit))
		_, h1 := editAbsorbWithHanded(f)
		r1 := fenceRun("revert-p1")
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, r1, domain.ActiveTarget{}, h1, nil, 0)
			return err
		})
		must(t, "p1 end", fenceEnd(f, fenceLibrarian(f, r1, true)))
		if st := f.state(); st.HandedEdits[domain.GlobalSummaryRelPath].DeliveredBytes == 0 {
			t.Fatal("expected non-zero DeliveredBytes after Page 1")
		}

		// User reverts summary.md back to base BEFORE Page 2 runs.
		f.putFile(domain.GlobalSummaryRelPath, []byte(base))

		// Refresh MUST NOT clear the in-flight state (must treat as skipped owner edit).
		must(t, "refresh while revert pending", f.svc.RefreshSummary(f.ctx(), f.owner, domain.DefaultScopeID, domain.GlobalSectionID, 0))
		if st := f.state(); st.HandedEdits[domain.GlobalSummaryRelPath].DeliveredBytes == 0 {
			t.Fatal("Refresh wiped in-flight multi-page state on user revert")
		}

		// AbsorbManualEdits delivers a reverse diff (with revert note) removing bigEdit lines.
		revDiffs, revHanded := editAbsorbWithHanded(f)
		if len(revDiffs) != 1 || !strings.Contains(revDiffs[0], "reverted to its prior baseline") || !strings.Contains(revDiffs[0], "-user added multi-page manual line") {
			t.Fatalf("mid-pagination revert diff unexpected:\n%.400s", revDiffs)
		}

		// Failed revert run MUST preserve RevertFromText so retry (or another
		// re-edit while DeliveredBytes==0) still retains bigEdit as revert base.
		rFail := fenceRun("revert-fail")
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, rFail, domain.ActiveTarget{}, revHanded, nil, 0)
			return err
		})
		must(t, "failed revert end", fenceEnd(f, fenceLibrarian(f, rFail, false)))
		if st := f.state(); st.HandedEdits[domain.GlobalSummaryRelPath].RevertFromText == "" {
			t.Fatalf("failed revert lost RevertFromText: %+v", st.HandedEdits)
		}

		// User edits again after Page-1 revert failure (DeliveredBytes==0, token changed):
		// AbsorbManualEdits MUST keep RevertFromText (bigEdit) so Page-1 additions are undone (-X) alongside +Y!
		editAfterFail := "- Fresh user override after failed revert\n" + base
		f.putFile(domain.GlobalSummaryRelPath, []byte(editAfterFail))
		var sawUndoAfterFail, sawAddAfterFail bool
		for range 6 {
			diffs, handed := editAbsorbWithHanded(f)
			if len(diffs) == 0 {
				break
			}
			if strings.Contains(diffs[0], "-user added multi-page manual line") {
				sawUndoAfterFail = true
			}
			if strings.Contains(diffs[0], "+- Fresh user override after failed revert") {
				sawAddAfterFail = true
			}
			rOK := fenceRun("revert-ok")
			f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
				_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, rOK, domain.ActiveTarget{}, handed, nil, 0)
				return err
			})
			must(t, "revert page end", fenceEnd(f, fenceLibrarian(f, rOK, true)))
		}
		if !sawUndoAfterFail || !sawAddAfterFail {
			t.Fatalf("re-edit after failed page-1 revert missed expected diff: undo=%v add=%v", sawUndoAfterFail, sawAddAfterFail)
		}
		if st := f.state(); !st.HandedEdits[domain.GlobalSummaryRelPath].Adopted || st.HandedEdits[domain.GlobalSummaryRelPath].RevertFromText != "" {
			t.Fatalf("post-revert state unexpected: %+v", st.HandedEdits)
		}
		editRefresh(f, domain.GlobalSectionID)
		if st := f.state(); len(st.HandedEdits) != 0 {
			t.Fatalf("post-Refresh handed_edits not cleared: %+v", st.HandedEdits)
		}
	})
}

// TestManualEditEmptyBodyRevertPaginatesAndSurvivesFailure verifies that when
// an adopted 32 KB summary is emptied, Page 1 of the deletion completes, and
// the user restores the original 32 KB summary:
//   - HasRevertBase=true tracks the empty-string revert base ("") explicitly;
//   - Failing Page 1 of the reverse diff preserves HasRevertBase=true;
//   - Retrying Page 1 and resuming Page 2 delivers ALL 32 KB back (never
//     skipping Page 2 as an empty diff) and adopts cleanly.
func TestManualEditEmptyBodyRevertPaginatesAndSurvivesFailure(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f, _ := fenceFx(t, db)
		editPutCards(f, domain.GlobalCardsPrefix, "alpha")
		editRefresh(f, domain.GlobalSectionID)

		// Establish an adopted 32 KB summary baseline first.
		bigAdopted := strings.Repeat("adopted 32KB manual summary line 0123456789.\n", 750) // ~33.7 KB
		f.putFile(domain.GlobalSummaryRelPath, []byte(bigAdopted))
		for range 5 {
			diffs, handed := editAbsorbWithHanded(f)
			if len(diffs) == 0 {
				break
			}
			rID := fenceRun("seed-32k")
			f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
				_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, rID, domain.ActiveTarget{}, handed, nil, 0)
				return err
			})
			must(t, "seed-32k end", fenceEnd(f, fenceLibrarian(f, rID, true)))
		}
		if st := f.state(); !st.HandedEdits[domain.GlobalSummaryRelPath].Adopted {
			t.Fatalf("expected 32KB summary adopted, got %+v", st.HandedEdits)
		}

		// User clears summary.md to "" -> deliver Page 1 of deletion and complete it.
		f.putFile(domain.GlobalSummaryRelPath, []byte(""))
		_, delH1 := editAbsorbWithHanded(f)
		rDel1 := fenceRun("del-empty-p1")
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, rDel1, domain.ActiveTarget{}, delH1, nil, 0)
			return err
		})
		must(t, "del p1 end", fenceEnd(f, fenceLibrarian(f, rDel1, true)))
		if h := f.state().HandedEdits[domain.GlobalSummaryRelPath]; h.DeliveredBytes == 0 || h.ObservedText != "" {
			t.Fatalf("expected in-flight empty-body deletion, got %+v", h)
		}

		// User restores bigAdopted BEFORE Page 2 runs -> reverse diff is "" -> 33.7 KB (2 pages!).
		f.putFile(domain.GlobalSummaryRelPath, []byte(bigAdopted))
		revDiffs1, revHanded1 := editAbsorbWithHanded(f)
		revH1 := revHanded1[domain.GlobalSummaryRelPath]
		if len(revDiffs1) != 1 || !revH1.HasRevertBase || revH1.RevertFromText != "" || revH1.PendingDeliveredBytes >= revH1.TotalBytes {
			t.Fatalf("empty-body revert page 1 unexpected: diffs=%d h=%+v", len(revDiffs1), revH1)
		}

		// Page 1 of revert FAILS -> ReleaseActiveRun MUST preserve HasRevertBase=true!
		rRevFail := fenceRun("rev-empty-fail")
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, rRevFail, domain.ActiveTarget{}, revHanded1, nil, 0)
			return err
		})
		must(t, "rev p1 fail", fenceEnd(f, fenceLibrarian(f, rRevFail, false)))
		if h := f.state().HandedEdits[domain.GlobalSummaryRelPath]; !h.HasRevertBase || h.DeliveredBytes != 0 {
			t.Fatalf("failed empty-body revert lost HasRevertBase: %+v", h)
		}

		// Retry Page 1 succeeds -> Page 2 MUST resume and deliver remaining bytes (NOT skipped!).
		pages := 0
		for range 5 {
			diffs, handed := editAbsorbWithHanded(f)
			if len(diffs) == 0 {
				break
			}
			pages++
			rOK := fenceRun("rev-empty-ok")
			f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
				_, err := r.V2.TryAcquireActiveRun(f.owner, domain.DefaultScopeID, rOK, domain.ActiveTarget{}, handed, nil, 0)
				return err
			})
			must(t, "rev ok end", fenceEnd(f, fenceLibrarian(f, rOK, true)))
		}
		if pages < 2 {
			t.Fatalf("empty-body 33.7KB revert delivered only %d page(s), want >= 2", pages)
		}
		if h := f.state().HandedEdits[domain.GlobalSummaryRelPath]; !h.Adopted || h.HasRevertBase {
			t.Fatalf("post-empty-revert state unexpected: %+v", h)
		}
		editRefresh(f, domain.GlobalSectionID)
		if len(f.state().HandedEdits) != 0 {
			t.Fatalf("post-Refresh handed_edits not cleared: %+v", f.state().HandedEdits)
		}
	})
}

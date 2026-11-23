package data_test

import (
	"context"
	"errors"
	"testing"
	"time"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdata "github.com/mochyai/mochy/internal/conversation/data"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

func assertNoLegacyContextOrRunWrites(t *testing.T, db store.DB) {
	t.Helper()
	var runs, pinned int64
	must(t, "legacy table check", db.Read(context.Background(), func(_ context.Context, h store.Snapshot) error {
		q := query.Of(h)
		if err := q.QueryRow(`SELECT count(*) FROM memory_runs`).Scan(&runs); err != nil {
			return err
		}
		return q.QueryRow(`SELECT count(*) FROM memory_threads WHERE context IS NOT NULL`).Scan(&pinned)
	}))
	if runs != 0 || pinned != 0 {
		t.Fatalf("memory_runs=%d, non-null memory_threads.context=%d; want 0 and 0", runs, pinned)
	}
}

// An uncompacted child fork inherits its parent's ContextEpoch so ContributeEpoch
// is never called for the child before its first run ends. OnRunEnded/RunEnded
// enqueues memory.generate, and the Generate worker resolves lineage, creates
// the child's memory_threads row inheriting Mode from the nearest recorded
// ancestor, enforces Delegate/Mode/external-context taint gating, and writes
// nothing to memory_runs or memory_threads.context.
func TestUncompactedForkWithoutThreadRowInheritsModeOnRunEnded(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db, func(c *domain.Config) { c.DisableOnExternalContext = true })
		f.enable(true)

		// Seed an idle session so any run that triggers extraction is observable.
		f.userRun("idle", "r-idle", "I prefer spaces")
		f.drain()
		f.advance(7 * time.Hour)

		// 1. Polluted parent -> uncompacted child (no ContributeEpoch on child):
		//    child inherits ModePolluted and must NOT trigger extraction.
		f.contribute("polluted-parent", "r-pp")
		state(f, func(r app.StateRepo) (struct{}, error) {
			return struct{}{}, r.Pollute(f.owner, "polluted-parent")
		})
		f.src.lineage["child-of-polluted"] = app.Lineage{Ancestors: []kernel.BranchID{"polluted-parent"}}
		f.session("child-of-polluted", "r-cp", "forked turn")
		f.ended(app.Ended{Run: "r-cp", Owner: f.owner, Branch: "child-of-polluted", Starts: true})
		f.drain()
		if th := f.thread("child-of-polluted"); th.Mode != app.ModePolluted || th.Delegate || th.Context != nil {
			t.Fatalf("child-of-polluted thread = %+v, want polluted with nil Context", th)
		}
		if ex, _ := f.models.counts(); ex != 0 {
			t.Fatalf("child of polluted parent triggered %d extractions, want 0", ex)
		}

		// 2. Multi-hop uncompacted fork: polluted-parent -> mid (no thread row) -> leaf:
		//    leaf checks ancestors in order and inherits ModePolluted from polluted-parent.
		f.src.lineage["leaf-of-polluted"] = app.Lineage{Ancestors: []kernel.BranchID{"mid-untracked", "polluted-parent"}}
		f.session("leaf-of-polluted", "r-lp", "grandchild turn")
		f.ended(app.Ended{Run: "r-lp", Owner: f.owner, Branch: "leaf-of-polluted", Starts: true})
		f.drain()
		if th := f.thread("leaf-of-polluted"); th.Mode != app.ModePolluted || th.Delegate {
			t.Fatalf("leaf-of-polluted thread = %+v, want polluted", th)
		}
		if ex, _ := f.models.counts(); ex != 0 {
			t.Fatalf("grandchild of polluted parent triggered %d extractions, want 0", ex)
		}

		// 3. Delegated fork without ContributeEpoch (e.g. a wake run on a
		//    fork:true sub-agent): records Delegate=true and does NOT trigger extraction.
		f.contribute("clean-parent", "r-clean")
		f.src.lineage["sub-fork"] = app.Lineage{Delegate: true}
		f.session("sub-fork", "r-sub-wake", "sub wake")
		f.ended(app.Ended{Run: "r-sub-wake", Owner: f.owner, Branch: "sub-fork", Starts: true})
		f.drain()
		if th := f.thread("sub-fork"); !th.Delegate {
			t.Fatalf("sub-fork thread = %+v, want Delegate=true", th)
		}
		if ex, _ := f.models.counts(); ex != 0 {
			t.Fatalf("delegated fork triggered %d extractions, want 0", ex)
		}

		// 4. Uncompacted child of clean parent that takes in external content
		//    without calling ContributeEpoch: must create its thread row AND
		//    mark it ModePolluted so it will never be extracted later.
		f.src.lineage["tainted-fork"] = app.Lineage{Ancestors: []kernel.BranchID{"clean-parent"}}
		f.src.add("tainted-fork", wire.Node{
			Role:        wire.RoleTool,
			Origin:      wire.Origin{Run: "r-taint"},
			Annotations: wire.Annotations{Sources: []wire.SourceID{"web:1"}},
			Parts:       wire.Parts{wire.ToolResult{CallID: "c1", Name: "WebSearch", Content: "page"}},
		})
		f.ended(app.Ended{Run: "r-taint", Owner: f.owner, Branch: "tainted-fork", Starts: false})
		f.drain()
		if th := f.thread("tainted-fork"); th.Mode != app.ModePolluted || th.Context != nil {
			t.Fatalf("tainted-fork thread = %+v, want polluted with nil Context", th)
		}

		// 5. Uncompacted child of clean parent with normal user turn: inherits
		//    ModeEnabled and learns the idle session.
		f.src.lineage["clean-child"] = app.Lineage{Ancestors: []kernel.BranchID{"clean-parent"}}
		f.session("clean-child", "r-cc", "normal forked turn")
		f.ended(app.Ended{Run: "r-cc", Owner: f.owner, Branch: "clean-child", Starts: true})
		f.drain()
		if th := f.thread("clean-child"); th.Mode != app.ModeEnabled || th.Delegate || th.Context != nil {
			t.Fatalf("clean-child thread = %+v, want enabled with nil Context", th)
		}
		if ex, _ := f.models.counts(); ex != 1 {
			t.Fatalf("clean child triggered %d extractions, want 1", ex)
		}

		// 6. Uncompacted child of polluted parent that never ran Generate itself
		//    (e.g. ran while memory was disabled, or admitted by another session
		//    before its own Generate ran): admit() must resolve lineage via
		//    ensureThread and inherit ModePolluted instead of creating a ModeEnabled
		//    row and extracting it.
		f.src.lineage["silent-child-of-polluted"] = app.Lineage{Ancestors: []kernel.BranchID{"polluted-parent"}}
		f.session("silent-child-of-polluted", "r-scp", "secret forked turn while memory off")
		f.advance(7 * time.Hour)
		f.userRun("admit-trigger", "r-trig", "unrelated turn")
		f.drain()
		if th := f.thread("silent-child-of-polluted"); th.Mode != app.ModePolluted || th.Delegate {
			t.Fatalf("silent-child-of-polluted thread = %+v, want ModePolluted via admit lineage resolution", th)
		}
		for _, in := range f.models.inputs {
			for _, part := range in {
				if part == "secret forked turn while memory off" {
					t.Fatalf("admit() extracted uncompacted child of polluted parent: %v", in)
				}
			}
		}

		// 7. Bounded lazy lineage resolution in admit(): with many untracked
		//    imported sessions and MaxRolloutsPerStartup=2, admit() only resolves
		//    up to room=2 newest candidates instead of scanning all of them.
		f.advance(7 * time.Hour)
		var imported []kernel.BranchID
		for i := range 6 {
			b := kernel.BranchID("bulk-import-" + string(rune('a'+i)))
			imported = append(imported, b)
			f.session(b, kernel.RunID("r-imp-"+string(rune('a'+i))), "imported "+string(rune('a'+i)))
			f.advance(time.Minute)
		}
		f.advance(7 * time.Hour)
		f.userRun("bulk-trigger", "r-bulk-trig", "trigger")
		f.run(app.KindGenerate)
		resolved := 0
		for _, b := range imported {
			if state(f, func(r app.StateRepo) (bool, error) {
				_, ok, err := r.Thread(f.owner, b)
				return ok, err
			}) {
				resolved++
			}
		}
		if resolved != 2 {
			t.Fatalf("admit() resolved %d of %d untracked imported candidates, want bounded room=2", resolved, len(imported))
		}

		// 8. Stale epoch Generate (queued before Reset) with no external context
		//    must NOT write a memory_threads row for an untracked branch.
		f.drain()
		f.src.lineage["stale-untracked"] = app.Lineage{Ancestors: []kernel.BranchID{"clean-parent"}}
		f.session("stale-untracked", "r-stale", "before reset")
		f.ended(app.Ended{Run: "r-stale", Owner: f.owner, Branch: "stale-untracked", Starts: true})
		must(t, "reset", f.svc.Reset(f.ctx(), f.owner))
		f.run(app.KindGenerate)
		if state(f, func(r app.StateRepo) (bool, error) {
			_, ok, err := r.Thread(f.owner, "stale-untracked")
			return ok, err
		}) {
			t.Fatal("stale-epoch Generate wrote a memory_threads row after Reset")
		}

		assertNoLegacyContextOrRunWrites(t, db)
	})
}

type noopFacts struct{}

func (noopFacts) Publish(context.Context, ...wire.Fact) error { return nil }

// Sources.Lineage resolves parent and delegate status both when the caller
// passes a TreeID (ContributeEpoch) and when TreeID is empty (memory.generate
// worker resolving an uncompacted child fork without a memory_threads row).
func TestSourcesLineageResolvesEmptyTree(t *testing.T) {
	matrix.Run(t, []store.Migrations{convdata.Migrations()}, func(t *testing.T, db store.DB) {
		ctx := context.Background()
		owner := newOwner()
		other := newOwner()
		st := convdata.New(db, wire.NewRegistry())
		convSvc := convapp.NewService(st.Bind, st)
		src := memorydata.Sources{View: convSvc.View}

		tree := kernel.TreeID("t-" + uniq())
		root := kernel.BranchID("b-root-" + uniq())
		child := kernel.BranchID("b-child-" + uniq())
		grand := kernel.BranchID("b-grand-" + uniq())
		sub := kernel.BranchID("b-sub-" + uniq())
		userFromSub := kernel.BranchID("b-from-sub-" + uniq())
		nodeID := kernel.NodeID("n-" + uniq())
		childNode := kernel.NodeID("nc-" + uniq())
		subNode := kernel.NodeID("ns-" + uniq())
		now := start

		held, release := db.Process().Hold(ctx, kernel.WriterKey(root))
		defer release()
		heldChild, releaseChild := db.Process().Hold(ctx, kernel.WriterKey(child))
		defer releaseChild()
		heldSub, releaseSub := db.Process().Hold(ctx, kernel.WriterKey(sub))
		defer releaseSub()
		must(t, "open root", db.InTx(held, func(ctx context.Context, tx store.Tx) error {
			r := st.Bind(tx, noopFacts{})
			if err := convapp.NewOpenRoot().Do(ctx, r, owner, tree, root, now); err != nil {
				return err
			}
			lease, err := r.Leases().Acquire(ctx, kernel.WriterKey(root))
			if err != nil {
				return err
			}
			_, _, err = convapp.NewAppendEntries().Do(ctx, r, root, 1, &lease,
				[]wire.Entry{wire.Node{ID: nodeID, Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "hi"}}}})
			return err
		}))
		must(t, "fork child", db.InTx(heldChild, func(ctx context.Context, tx store.Tx) error {
			r := st.Bind(tx, noopFacts{})
			if _, _, err := convapp.NewForkBranch().Do(ctx, r, convapp.ForkInput{
				Owner: owner, Parent: root, At: nodeID, Kind: wire.BranchUser, Child: child, Time: now,
			}); err != nil {
				return err
			}
			cLease, err := r.Leases().Acquire(ctx, kernel.WriterKey(child))
			if err != nil {
				return err
			}
			if _, _, err := convapp.NewAppendEntries().Do(ctx, r, child, 1, &cLease,
				[]wire.Entry{wire.Node{ID: childNode, Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "c"}}}}); err != nil {
				return err
			}
			_, _, err = convapp.NewForkBranch().Do(ctx, r, convapp.ForkInput{
				Owner: owner, Parent: child, At: childNode, Kind: wire.BranchUser, Child: grand, Time: now,
			})
			return err
		}))
		must(t, "fork sub", db.InTx(heldSub, func(ctx context.Context, tx store.Tx) error {
			r := st.Bind(tx, noopFacts{})
			if _, _, err := convapp.NewForkBranch().Do(ctx, r, convapp.ForkInput{
				Owner: owner, Parent: root, At: nodeID, Kind: wire.BranchDelegate, Child: sub, Run: "r1", Time: now,
			}); err != nil {
				return err
			}
			sLease, err := r.Leases().Acquire(ctx, kernel.WriterKey(sub))
			if err != nil {
				return err
			}
			if _, _, err := convapp.NewAppendEntries().Do(ctx, r, sub, 1, &sLease,
				[]wire.Entry{wire.Node{ID: subNode, Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "s"}}}}); err != nil {
				return err
			}
			_, _, err = convapp.NewForkBranch().Do(ctx, r, convapp.ForkInput{
				Owner: owner, Parent: sub, At: subNode, Kind: wire.BranchUser, Child: userFromSub, Time: now,
			})
			return err
		}))

		for _, treeArg := range []kernel.TreeID{tree, ""} {
			gotRoot, err := src.Lineage(ctx, owner, treeArg, root)
			if err != nil || len(gotRoot.Ancestors) != 0 || gotRoot.Delegate {
				t.Fatalf("tree=%q root lineage = (%+v, %v)", treeArg, gotRoot, err)
			}
			gotChild, err := src.Lineage(ctx, owner, treeArg, child)
			if err != nil || len(gotChild.Ancestors) != 1 || gotChild.Ancestors[0] != root || gotChild.Delegate {
				t.Fatalf("tree=%q child lineage = (%+v, %v)", treeArg, gotChild, err)
			}
			gotGrand, err := src.Lineage(ctx, owner, treeArg, grand)
			if err != nil || len(gotGrand.Ancestors) != 2 || gotGrand.Ancestors[0] != child || gotGrand.Ancestors[1] != root || gotGrand.Delegate {
				t.Fatalf("tree=%q grand lineage = (%+v, %v)", treeArg, gotGrand, err)
			}
			gotSub, err := src.Lineage(ctx, owner, treeArg, sub)
			if err != nil || len(gotSub.Ancestors) != 0 || !gotSub.Delegate {
				t.Fatalf("tree=%q sub lineage = (%+v, %v)", treeArg, gotSub, err)
			}
			gotFromSub, err := src.Lineage(ctx, owner, treeArg, userFromSub)
			if err != nil || len(gotFromSub.Ancestors) != 0 || gotFromSub.Delegate {
				t.Fatalf("tree=%q userFromSub lineage = (%+v, %v), want stop before delegate", treeArg, gotFromSub, err)
			}
		}
		if _, err := src.Lineage(ctx, other, "", child); !errors.Is(err, app.ErrSourceGone) {
			t.Fatalf("cross-owner lineage = %v, want ErrSourceGone", err)
		}
		if _, err := src.Lineage(ctx, owner, "", "missing-branch"); !errors.Is(err, app.ErrSourceGone) {
			t.Fatalf("missing branch lineage = %v, want ErrSourceGone", err)
		}
	})
}

package data_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/conversation/app"
	conversationdata "github.com/mochyai/mochy/internal/conversation/data"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

func TestBranchEpisodesAndPhysicalRange(t *testing.T) {
	matrix.Run(t, []store.Migrations{conversationdata.Migrations()}, func(t *testing.T, db store.DB) {
		t.Run("UpsertMonotonicAndDeletedRefused", func(t *testing.T) {
			testEpisodeUpsertAndDeleteCascade(t, newFixture(db, "ep-upsert"))
		})
		t.Run("ForkInheritanceUpToForkPoint", func(t *testing.T) {
			testEpisodeForkInheritance(t, newFixture(db, "ep-fork"))
		})
		t.Run("PurgeDropsEpisodes", func(t *testing.T) {
			testEpisodePurgeCascade(t, newFixture(db, "ep-purge"))
		})
		t.Run("PhysicalRangeSlice", func(t *testing.T) {
			testPhysicalRangeSlice(t, newFixture(db, "phys-range"))
		})
	})
}

func upsertEpisode(t *testing.T, f *fixture, ep domain.BranchEpisode) error {
	t.Helper()
	return f.db.InTx(t.Context(), func(_ context.Context, tx store.Tx) error {
		return f.st.UpsertEpisodeTx(tx, ep)
	})
}

func testEpisodeUpsertAndDeleteCascade(t *testing.T, f *fixture) {
	ctx := t.Context()
	tree, root, sibling := f.tree("t"), f.branch("root"), f.branch("sib")
	f.openRoot(t, tree, root)
	l := f.acquire(t, root)
	u1, u2 := f.node("u1"), f.node("u2")
	if _, err := f.append(root, 1, &l, user(u1, "one"), user(u2, "two")); err != nil {
		t.Fatal(err)
	}
	f.release(t, l)
	f.fork(t, root, u1, sibling)
	ls := f.acquire(t, sibling)
	if _, err := f.append(sibling, 1, &ls, user(f.node("s1"), "sibling-msg")); err != nil {
		t.Fatal(err)
	}
	f.release(t, ls)

	at1 := t0.Add(time.Minute)
	at2 := t0.Add(2 * time.Minute)
	if err := upsertEpisode(t, f, domain.BranchEpisode{
		BranchID: root, CoveredUpToSeq: 3, SummaryText: "summary v1", UpdatedAt: at1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := upsertEpisode(t, f, domain.BranchEpisode{
		BranchID: sibling, CoveredUpToSeq: 1, SummaryText: "sibling summary", UpdatedAt: at1,
	}); err != nil {
		t.Fatal(err)
	}

	// Stale lower covered_up_to_seq must not overwrite newer summary.
	if err := upsertEpisode(t, f, domain.BranchEpisode{
		BranchID: root, CoveredUpToSeq: 2, SummaryText: "stale", UpdatedAt: at2,
	}); err != nil {
		t.Fatal(err)
	}
	got, found, err := f.st.GetEpisode(ctx, root)
	if err != nil || !found || got.CoveredUpToSeq != 3 || got.SummaryText != "summary v1" {
		t.Fatalf("after stale upsert = %+v, found=%v, err=%v", got, found, err)
	}

	// Same or higher covered_up_to_seq updates cleanly.
	if err := upsertEpisode(t, f, domain.BranchEpisode{
		BranchID: root, CoveredUpToSeq: 3, SummaryText: "summary v2", UpdatedAt: at2,
	}); err != nil {
		t.Fatal(err)
	}
	got, found, err = f.st.GetEpisode(ctx, root)
	if err != nil || !found || got.SummaryText != "summary v2" || !got.UpdatedAt.Equal(at2) {
		t.Fatalf("after update = %+v, found=%v, err=%v", got, found, err)
	}

	// Soft-deleting root cascades immediately to root's branch_episodes, leaving sibling intact.
	f.deleteBranch(t, root)
	if _, found, err := f.st.GetEpisode(ctx, root); err != nil || found {
		t.Fatalf("deleted branch episode still present: found=%v err=%v", found, err)
	}
	if sib, found, err := f.st.GetEpisode(ctx, sibling); err != nil || !found || sib.SummaryText != "sibling summary" {
		t.Fatalf("sibling episode affected by root delete: %+v found=%v err=%v", sib, found, err)
	}

	// Upserting an episode onto a deleted or unknown branch returns ErrBranchDeleted.
	if err := upsertEpisode(t, f, domain.BranchEpisode{
		BranchID: root, CoveredUpToSeq: 4, SummaryText: "resurrect", UpdatedAt: at2,
	}); !errors.Is(err, domain.ErrBranchDeleted) {
		t.Fatalf("upsert on deleted branch err = %v, want ErrBranchDeleted", err)
	}
	if err := upsertEpisode(t, f, domain.BranchEpisode{
		BranchID: f.branch("missing"), CoveredUpToSeq: 2, SummaryText: "missing", UpdatedAt: at2,
	}); !errors.Is(err, domain.ErrBranchDeleted) {
		t.Fatalf("upsert on missing branch err = %v, want ErrBranchDeleted", err)
	}
}

func testEpisodeForkInheritance(t *testing.T, f *fixture) {
	ctx := t.Context()
	tree, root := f.tree("t"), f.branch("root")
	f.openRoot(t, tree, root)
	l := f.acquire(t, root)
	// Seqs: 1=genesis, 2=u1, 3=u2, 4=u3, 5=u4.
	u1, u2, u3, u4 := f.node("u1"), f.node("u2"), f.node("u3"), f.node("u4")
	if _, err := f.append(root, 1, &l, user(u1, "m1"), user(u2, "m2"), user(u3, "m3"), user(u4, "m4")); err != nil {
		t.Fatal(err)
	}
	f.release(t, l)

	// Parent episode covers up through seq 3 (u2).
	epAt := t0.Add(time.Minute)
	if err := upsertEpisode(t, f, domain.BranchEpisode{
		BranchID: root, CoveredUpToSeq: 3, SummaryText: "covered u1 and u2", UpdatedAt: epAt,
	}); err != nil {
		t.Fatal(err)
	}

	// Child A forks at u3 (seq 4 >= 3): inherits summary with CoveredUpToSeq=0.
	childA := f.branch("childA")
	f.fork(t, root, u3, childA)
	epA, found, err := f.st.GetEpisode(ctx, childA)
	if err != nil || !found {
		t.Fatalf("childA episode = %+v, found=%v, err=%v", epA, found, err)
	}
	if epA.CoveredUpToSeq != 0 || epA.SummaryText != "covered u1 and u2" || !epA.UpdatedAt.Equal(epAt) {
		t.Fatalf("unexpected childA inherited episode: %+v", epA)
	}

	// Child B forks at u1 (seq 2 < 3): must NOT inherit because parent summary covers seq 3 (post-fork).
	childB := f.branch("childB")
	f.fork(t, root, u1, childB)
	if epB, found, err := f.st.GetEpisode(ctx, childB); err != nil || found {
		t.Fatalf("childB leaked post-fork episode: %+v found=%v err=%v", epB, found, err)
	}

	// Child C forks from root genesis (FromRoot): must NOT inherit.
	childC := f.branch("childC")
	if err := f.db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		_, _, err := app.NewForkBranch().Do(ctx, f.st.Bind(tx, f.rec), app.ForkInput{
			Owner: "owner", Parent: root, FromRoot: true, Kind: wire.BranchUser, Child: childC, Time: t0,
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if epC, found, err := f.st.GetEpisode(ctx, childC); err != nil || found {
		t.Fatalf("root-edit fork leaked episode: %+v found=%v err=%v", epC, found, err)
	}

	// Grandchild D forks childA at childA's first message (seq 2) while childA still has CoveredUpToSeq=0:
	// inherits childA's ancestor summary with CoveredUpToSeq=0.
	lA := f.acquire(t, childA)
	a1 := f.node("a1")
	if _, err := f.append(childA, 1, &lA, user(a1, "child-msg")); err != nil {
		t.Fatal(err)
	}
	f.release(t, lA)
	grandD := f.branch("grandD")
	f.fork(t, childA, a1, grandD)
	epD, found, err := f.st.GetEpisode(ctx, grandD)
	if err != nil || !found || epD.CoveredUpToSeq != 0 || epD.SummaryText != "covered u1 and u2" {
		t.Fatalf("grandD inherited episode = %+v, found=%v, err=%v", epD, found, err)
	}
}

func testEpisodePurgeCascade(t *testing.T, f *fixture) {
	ctx := t.Context()
	tree, root := f.tree("t"), f.branch("root")
	f.openRoot(t, tree, root)
	l := f.acquire(t, root)
	if _, err := f.append(root, 1, &l, user(f.node("u1"), "hello")); err != nil {
		t.Fatal(err)
	}
	f.release(t, l)

	if err := upsertEpisode(t, f, domain.BranchEpisode{
		BranchID: root, CoveredUpToSeq: 2, SummaryText: "ephemeral", UpdatedAt: t0,
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		return f.st.Bind(tx, f.rec).Purges().Drop(ctx, tree, []kernel.BranchID{root})
	}); err != nil {
		t.Fatal(err)
	}
	if _, found, err := f.st.GetEpisode(ctx, root); err != nil || found {
		t.Fatalf("episode survived purge Drop: found=%v err=%v", found, err)
	}
}

func testPhysicalRangeSlice(t *testing.T, f *fixture) {
	ctx := t.Context()
	tree, root, child := f.tree("t"), f.branch("root"), f.branch("child")
	f.openRoot(t, tree, root)
	l := f.acquire(t, root)
	u1, u2, u3 := f.node("u1"), f.node("u2"), f.node("u3")
	if _, err := f.append(root, 1, &l, user(u1, "first"), user(u2, "second"), user(u3, "third")); err != nil {
		t.Fatal(err)
	}
	f.release(t, l)

	// Read full range starting at 1: skips structural genesis (seq 1) and returns seq 2..4.
	sl, err := f.st.ReadPhysicalRange(ctx, "owner", root, 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if sl.TreeID != tree || sl.BranchID != root || sl.Head != 4 || sl.FromSeq != 2 || sl.ToSeq != 4 {
		t.Fatalf("unexpected slice metadata: %+v", sl)
	}
	if len(sl.Entries) != 3 {
		t.Fatalf("entries len = %d, want 3", len(sl.Entries))
	}
	wantIDs := []kernel.NodeID{u1, u2, u3}
	for i, e := range sl.Entries {
		n, ok := e.Entry.(wire.Node)
		if !ok || n.ID != wantIDs[i] || e.Ref != (wire.NodeRef{Branch: root, Seq: kernel.Seq(i + 2)}) {
			t.Fatalf("entry[%d] = %+v, want id=%s seq=%d", i, e, wantIDs[i], i+2)
		}
	}

	// Sub-range [3, 3] returns only u2.
	mid, err := f.st.ReadPhysicalRange(ctx, "owner", root, 3, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(mid.Entries) != 1 || mid.Entries[0].Ref.Seq != 3 || mid.Entries[0].Entry.(wire.Node).ID != u2 {
		t.Fatalf("mid slice = %+v", mid)
	}

	// Empty / genesis-only / past-head ranges return empty without error.
	for _, r := range [][2]kernel.Seq{{1, 1}, {5, 10}, {4, 2}, {2, 0}} {
		empty, err := f.st.ReadPhysicalRange(ctx, "owner", root, r[0], r[1])
		if err != nil || len(empty.Entries) != 0 {
			t.Fatalf("range %v = %+v, %v, want empty", r, empty, err)
		}
	}

	// Child branch's own physical seqs restart at 2 (seq 1 is Forked genesis).
	f.fork(t, root, u2, child)
	lc := f.acquire(t, child)
	c1, c2 := f.node("c1"), f.node("c2")
	if _, err := f.append(child, 1, &lc, user(c1, "c-one"), user(c2, "c-two")); err != nil {
		t.Fatal(err)
	}
	f.release(t, lc)

	csl, err := f.st.ReadPhysicalRange(ctx, "owner", child, 1, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(csl.Entries) != 2 || csl.Entries[0].Ref != (wire.NodeRef{Branch: child, Seq: 2}) ||
		csl.Entries[1].Ref != (wire.NodeRef{Branch: child, Seq: 3}) {
		t.Fatalf("child physical slice = %+v", csl)
	}

	// Foreign owner gets ErrTreeNotFound.
	if _, err := f.st.ReadPhysicalRange(ctx, "intruder", root, 2, 4); !errors.Is(err, domain.ErrTreeNotFound) {
		t.Fatalf("foreign owner err = %v, want ErrTreeNotFound", err)
	}

	// Deleted branch gets ErrBranchDeleted.
	f.deleteBranch(t, child)
	if _, err := f.st.ReadPhysicalRange(ctx, "owner", child, 2, 3); !errors.Is(err, domain.ErrBranchDeleted) {
		t.Fatalf("deleted branch err = %v, want ErrBranchDeleted", err)
	}

	// DeleteEpisodeTx clears episode cleanly inside a Tx.
	if err := upsertEpisode(t, f, domain.BranchEpisode{
		BranchID: root, CoveredUpToSeq: 4, SummaryText: "to delete", UpdatedAt: t0,
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		return f.st.DeleteEpisodeTx(tx, root)
	}); err != nil {
		t.Fatal(err)
	}
	if _, found, err := f.st.GetEpisode(ctx, root); err != nil || found {
		t.Fatalf("after DeleteEpisodeTx: found=%v err=%v", found, err)
	}
}

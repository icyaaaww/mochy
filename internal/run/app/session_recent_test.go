package app_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	activitydata "github.com/mochyai/mochy/internal/activity/data"
	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/kernel"
	runapp "github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

func TestRecentVisibleBranches(t *testing.T) {
	t.Parallel()
	matrix.Run(t, []store.Migrations{activitydata.Migrations()}, func(t *testing.T, db store.DB) {
		ctx := t.Context()
		act := activitydata.New(db)
		reads := runapp.SessionReads{
			DB:       db,
			Activity: actapp.NewGetSessions(act.SessionEntries),
		}
		owner := kernel.OwnerID("o-recent")
		other := kernel.OwnerID("o-other")
		t0 := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)

		putEntry := func(e actdomain.Entry) {
			t.Helper()
			if err := db.InTx(ctx, func(txCtx context.Context, tx store.Tx) error {
				return act.Bind(tx).Entries.Put(txCtx, e)
			}); err != nil {
				t.Fatalf("put activity entry %s: %v", e.Branch, err)
			}
		}

		// 1. Time window boundary, owner isolation, deleted exclusion, and
		// delegated exclusion BEFORE LIMIT.
		putEntry(actdomain.Entry{
			Owner: owner, Tree: "t-old", Branch: "b-too-old", Title: "old", Listed: true,
			Origin: actdomain.OriginUser, LastActivityAt: t0.Add(-time.Second),
		})
		putEntry(actdomain.Entry{
			Owner: owner, Tree: "t-edge", Branch: "b-edge", Title: "edge", Listed: true,
			Origin: actdomain.OriginUser, LastActivityAt: t0,
		})
		putEntry(actdomain.Entry{
			Owner: owner, Tree: "t-mid", Branch: "b-mid", Title: "mid", Listed: true,
			Origin: actdomain.OriginUser, LastActivityAt: t0.Add(2 * time.Minute),
		})
		putEntry(actdomain.Entry{
			Owner: owner, Tree: "t-del", Branch: "b-deleted", Title: "deleted", Listed: true,
			Origin: actdomain.OriginUser, LastActivityAt: t0.Add(3 * time.Minute),
		})
		if err := db.InTx(ctx, func(txCtx context.Context, tx store.Tx) error {
			return act.Bind(tx).Entries.Remove(txCtx, owner, "b-deleted")
		}); err != nil {
			t.Fatalf("delete activity entry: %v", err)
		}
		putEntry(actdomain.Entry{
			Owner: other, Tree: "t-other", Branch: "b-other", Title: "other", Listed: true,
			Origin: actdomain.OriginUser, LastActivityAt: t0.Add(4 * time.Minute),
		})
		// Three newer delegated branches must NOT crowd out b-mid / b-edge when limit=1 or 2.
		for i := range 3 {
			putEntry(actdomain.Entry{
				Owner: owner, Tree: "t-mid", Branch: kernel.BranchID(fmt.Sprintf("b-del-%d", i)),
				Title: "delegated", Listed: true, Origin: actdomain.OriginDelegation,
				LastActivityAt: t0.Add(time.Duration(10+i) * time.Minute),
			})
		}

		got1, err := reads.RecentVisibleBranches(ctx, owner, t0, 1)
		if err != nil {
			t.Fatalf("RecentVisibleBranches(limit=1): %v", err)
		}
		if !slices.Equal(got1, []kernel.BranchID{"b-mid"}) {
			t.Fatalf("limit=1 got %v, want [b-mid] (delegated branches must be filtered before LIMIT)", got1)
		}

		gotAll, err := reads.RecentVisibleBranches(ctx, owner, t0, 10)
		if err != nil {
			t.Fatalf("RecentVisibleBranches(limit=10): %v", err)
		}
		if !slices.Equal(gotAll, []kernel.BranchID{"b-mid", "b-edge"}) {
			t.Fatalf("limit=10 got %v, want [b-mid b-edge]", gotAll)
		}

		// 2. Multi-page pagination (>100 batch size) preserves descending order.
		ownerMany := kernel.OwnerID("o-many")
		const total = 105
		want := make([]kernel.BranchID, total)
		for i := range total {
			b := kernel.BranchID(fmt.Sprintf("b-%03d", i))
			putEntry(actdomain.Entry{
				Owner: ownerMany, Tree: kernel.TreeID(fmt.Sprintf("t-%03d", i)), Branch: b,
				Title: "many", Listed: true, Origin: actdomain.OriginUser,
				LastActivityAt: t0.Add(time.Duration(i+1) * time.Second),
			})
			want[total-1-i] = b
		}
		gotMany, err := reads.RecentVisibleBranches(ctx, ownerMany, t0, total)
		if err != nil {
			t.Fatalf("RecentVisibleBranches(105): %v", err)
		}
		if !slices.Equal(gotMany, want) {
			t.Fatalf("paginated count=%d first=%v last=%v, want count=%d first=%v last=%v",
				len(gotMany), gotMany[:min(3, len(gotMany))], gotMany[max(0, len(gotMany)-3):],
				len(want), want[:3], want[len(want)-3:])
		}
	})
}

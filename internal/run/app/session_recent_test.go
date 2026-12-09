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
	"github.com/mochyai/mochy/internal/store/query"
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

func TestSessionLastModelProjectionAndRecentVisibleModels(t *testing.T) {
	t.Parallel()
	matrix.Run(t, []store.Migrations{activitydata.Migrations()}, func(t *testing.T, db store.DB) {
		ctx := t.Context()
		act := activitydata.New(db)
		sessions := actapp.NewGetSessions(act.SessionEntries)
		reads := runapp.SessionReads{DB: db, Activity: sessions}
		owner := kernel.OwnerID("o-models")
		t0 := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)

		putEntry := func(e actdomain.Entry) {
			t.Helper()
			if err := db.InTx(ctx, func(txCtx context.Context, tx store.Tx) error {
				return act.Bind(tx).Entries.Put(txCtx, e)
			}); err != nil {
				t.Fatalf("put activity entry %s: %v", e.Branch, err)
			}
		}

		// 1. Branch with Marks ending in an empty-model mark falls back to earlier Mark.
		putEntry(actdomain.Entry{
			Owner: owner, Tree: "t1", Branch: "b-marks-fallback", Title: "m1", Listed: true,
			Origin: actdomain.OriginUser, LastActivityAt: t0.Add(3 * time.Minute),
			Inherited: []actdomain.ResponderMark{{No: 1, Responder: actdomain.Responder{Model: "inherited-model"}}},
			Marks: []actdomain.ResponderMark{
				{No: 2, Responder: actdomain.Responder{Model: "earlier-mark-model"}},
				{No: 3, Responder: actdomain.Responder{Agent: "writer", Mode: actdomain.ModeAgent}},
			},
		})
		// 2. Branch with only Inherited marks falls back to latest non-empty Inherited model.
		putEntry(actdomain.Entry{
			Owner: owner, Tree: "t1", Branch: "b-inherited-only", Title: "m2", Listed: true,
			Origin: actdomain.OriginUser, LastActivityAt: t0.Add(2 * time.Minute),
			Inherited: []actdomain.ResponderMark{
				{No: 1, Responder: actdomain.Responder{Model: "inherited-a"}},
				{No: 2, Responder: actdomain.Responder{Model: "inherited-b"}},
				{No: 3, Responder: actdomain.Responder{Agent: "writer", Mode: actdomain.ModeAgent}},
			},
		})
		// 3. Branch with direct last Mark model.
		putEntry(actdomain.Entry{
			Owner: owner, Tree: "t2", Branch: "b-direct", Title: "m3", Listed: true,
			Origin: actdomain.OriginUser, LastActivityAt: t0.Add(4 * time.Minute),
			Marks: []actdomain.ResponderMark{{No: 1, Responder: actdomain.Responder{Model: "direct-model"}}},
		})
		// 4. Delegated branch newer than all user branches must be excluded from RecentVisibleModels.
		putEntry(actdomain.Entry{
			Owner: owner, Tree: "t2", Branch: "b-delegated", Title: "del", Listed: true,
			Origin: actdomain.OriginDelegation, LastActivityAt: t0.Add(10 * time.Minute),
			Marks: []actdomain.ResponderMark{{No: 1, Responder: actdomain.Responder{Model: "delegated-model"}}},
		})

		checkBranch := func(b kernel.BranchID, want string) {
			t.Helper()
			var got string
			if err := db.Read(ctx, func(_ context.Context, sn store.Snapshot) error {
				e, err := sessions.Branch(sn, owner, b)
				if err != nil {
					return err
				}
				if e == nil {
					t.Fatalf("branch %s not found", b)
				}
				got = e.LastModel
				return nil
			}); err != nil {
				t.Fatalf("read branch %s: %v", b, err)
			}
			if got != want {
				t.Fatalf("branch %s LastModel = %q, want %q", b, got, want)
			}
		}
		checkBranch("b-marks-fallback", "earlier-mark-model")
		checkBranch("b-inherited-only", "inherited-b")
		checkBranch("b-direct", "direct-model")

		gotModels, err := reads.RecentVisibleModels(ctx, owner, 10)
		if err != nil {
			t.Fatalf("RecentVisibleModels: %v", err)
		}
		wantModels := []string{"direct-model", "earlier-mark-model", "inherited-b"}
		if !slices.Equal(gotModels, wantModels) {
			t.Fatalf("RecentVisibleModels = %v, want %v", gotModels, wantModels)
		}

		// 5. Malformed / non-array marks & inherited JSON rows must never fail
		// SessionEntries on either SQLite or PostgreSQL.
		malformed := []struct {
			branch string
			body   string
			want   string
		}{
			{"b-mal-str", `{"last_activity_at":"2026-11-10T12:00:00Z","marks":"not-an-array"}`, ""},
			{"b-mal-empty", `{"last_activity_at":"2026-11-10T12:00:01Z","marks":""}`, ""},
			{"b-mal-obj", `{"last_activity_at":"2026-11-10T12:00:02Z","marks":{"model":"x"},"inherited":{"model":"y"}}`, ""},
			{"b-mal-mixed", `{"last_activity_at":"2026-11-10T12:00:03Z","marks":[{"model":"good-fallback"},123,"bad",{"model":42}]}`, "good-fallback"},
		}
		for _, tc := range malformed {
			putEntry(actdomain.Entry{
				Owner: owner, Tree: "t-mal", Branch: kernel.BranchID(tc.branch),
				Title: "mal", Listed: true, Origin: actdomain.OriginUser, LastActivityAt: t0,
			})
			if err := db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
				_, err := query.Of(tx).Exec(
					`UPDATE activity_entries SET body = ? WHERE owner = ? AND branch = ?`,
					tc.body, string(owner), tc.branch,
				)
				return err
			}); err != nil {
				t.Fatalf("update malformed %s: %v", tc.branch, err)
			}
			checkBranch(kernel.BranchID(tc.branch), tc.want)
		}
	})
}

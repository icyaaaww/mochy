package app

import (
	"context"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// fakeSnapshot reads the fake DB's pending items; the claim reads are not
// used here.
type fakeSnapshot struct{ db *fakeDB }

func (s fakeSnapshot) SessionNotices(store.Snapshot, kernel.OwnerID, []kernel.BranchID, []kernel.RunID) ([]NoticeState, error) {
	return nil, nil
}

func (s fakeSnapshot) Pending(ctx context.Context, b kernel.BranchID) ([]domain.Item, error) {
	vs, err := s.db.repos().Items.Pending(ctx, b)
	return itemsOf(vs), err
}

func (fakeSnapshot) Claimed(context.Context, kernel.RunID) ([]domain.Item, error) { return nil, nil }
func (fakeSnapshot) ClaimedMax(context.Context, kernel.RunID) (domain.Seq, error) { return 0, nil }
func (fakeSnapshot) CallQuestions(context.Context, kernel.RunID, []string) ([]domain.Question, error) {
	return nil, nil
}

// TestServiceClaimReads: Claimable takes what a claim at the boundary
// would, in Seq order; PendingWake is the newest pending Seq and the
// earliest pending Turn's config.
func TestServiceClaimReads(t *testing.T) {
	db := newFakeDB()
	s := NewService(nil, fakeSnapshot{db})
	if newest, cfg, err := s.PendingWake(ctx, "b1"); err != nil || newest != 0 || cfg != nil {
		t.Fatalf("empty branch PendingWake = %d %q, %v", newest, cfg, err)
	}
	queued, _ := enqueue(t, db, "b1", domain.Turn, domain.Queued, "k1")
	now, _ := enqueue(t, db, "b1", domain.Turn, domain.Queued, "k2")
	notice, _ := enqueue(t, db, "b1", domain.TaskNotice, domain.Queued, "e1")
	if err := db.Do(ctx, func(r Repos) error { return PromoteIn(ctx, r, now.ID()) }); err != nil {
		t.Fatal(err)
	}
	ids := func(at domain.Boundary) []domain.ItemID {
		got, err := s.Claimable(ctx, "b1", at)
		if err != nil {
			t.Fatal(err)
		}
		var out []domain.ItemID
		for _, it := range got {
			out = append(out, it.ID())
		}
		return out
	}
	if got := ids(domain.Admission); !slices.Equal(got, []domain.ItemID{queued.ID(), now.ID(), notice.ID()}) {
		t.Errorf("Claimable at admission = %v", got)
	}
	if got := ids(domain.RoundBoundary); !slices.Equal(got, []domain.ItemID{now.ID(), notice.ID()}) {
		t.Errorf("Claimable at a round boundary = %v", got)
	}
	newest, cfg, err := s.PendingWake(ctx, "b1")
	if err != nil || newest != notice.Seq() || cfg != nil {
		t.Errorf("PendingWake = %d %q, %v; want the notice's seq %d and no config", newest, cfg, err, notice.Seq())
	}
}

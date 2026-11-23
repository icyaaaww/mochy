package app

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// fakeSnapshot reads the fake DB's pending items; the claim reads are not
// used here.
type fakeSnapshot struct {
	db     *fakeDB
	lastSn store.Snapshot
	errAt  error
}

func (s *fakeSnapshot) SessionNotices(store.Snapshot, kernel.OwnerID, []kernel.BranchID, []kernel.RunID) ([]NoticeState, error) {
	return nil, nil
}

func (s *fakeSnapshot) Pending(ctx context.Context, b kernel.BranchID) ([]domain.Item, error) {
	vs, err := s.db.repos().Items.Pending(ctx, b)
	return itemsOf(vs), err
}

func (s *fakeSnapshot) PendingAt(sn store.Snapshot, b kernel.BranchID) ([]domain.Item, error) {
	s.lastSn = sn
	if s.errAt != nil {
		return nil, s.errAt
	}
	return s.Pending(ctx, b)
}

func (*fakeSnapshot) Claimed(context.Context, kernel.RunID) ([]domain.Item, error) { return nil, nil }
func (*fakeSnapshot) ClaimedMax(context.Context, kernel.RunID) (domain.Seq, error) { return 0, nil }
func (*fakeSnapshot) CallQuestions(context.Context, kernel.RunID, []string) ([]domain.Question, error) {
	return nil, nil
}

// TestServiceClaimReads: Claimable and ClaimableAt take what a claim at the
// boundary would, in Seq order; PendingWake is the newest pending Seq and the
// earliest pending Turn's config.
func TestServiceClaimReads(t *testing.T) {
	db := newFakeDB()
	snap := &fakeSnapshot{db: db}
	s := NewService(nil, snap)
	if newest, cfg, err := s.PendingWake(ctx, "b1"); err != nil || newest != 0 || cfg != nil {
		t.Fatalf("empty branch PendingWake = %d %q, %v", newest, cfg, err)
	}
	queued, _ := enqueue(t, db, "b1", domain.Turn, domain.Queued, "k1")
	now, _ := enqueue(t, db, "b1", domain.Turn, domain.Queued, "k2")
	notice, _ := enqueue(t, db, "b1", domain.TaskNotice, domain.Queued, "e1")
	if err := db.Do(ctx, func(r Repos) error { return PromoteIn(ctx, r, now.ID()) }); err != nil {
		t.Fatal(err)
	}
	idsOf := func(items []domain.Item) []domain.ItemID {
		var out []domain.ItemID
		for _, it := range items {
			out = append(out, it.ID())
		}
		return out
	}
	sn := &fakeTx{}
	for _, tc := range []struct {
		at   domain.Boundary
		want []domain.ItemID
	}{
		{domain.Admission, []domain.ItemID{queued.ID(), now.ID(), notice.ID()}},
		{domain.RoundBoundary, []domain.ItemID{now.ID(), notice.ID()}},
	} {
		got, err := s.Claimable(ctx, "b1", tc.at)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(idsOf(got), tc.want) {
			t.Errorf("Claimable(%s) = %v, want %v", tc.at, idsOf(got), tc.want)
		}
		snap.lastSn = nil
		gotAt, err := s.ClaimableAt(sn, "b1", tc.at)
		if err != nil {
			t.Fatal(err)
		}
		if snap.lastSn != sn {
			t.Errorf("ClaimableAt(%s) did not pass caller snapshot through", tc.at)
		}
		if !slices.Equal(idsOf(gotAt), tc.want) {
			t.Errorf("ClaimableAt(%s) = %v, want %v", tc.at, idsOf(gotAt), tc.want)
		}
	}
	snap.errAt = errors.New("snapshot read failed")
	if _, err := s.ClaimableAt(sn, "b1", domain.RoundBoundary); !errors.Is(err, snap.errAt) {
		t.Errorf("ClaimableAt error = %v, want %v", err, snap.errAt)
	}
	snap.errAt = nil
	newest, cfg, err := s.PendingWake(ctx, "b1")
	if err != nil || newest != notice.Seq() || cfg != nil {
		t.Errorf("PendingWake = %d %q, %v; want the notice's seq %d and no config", newest, cfg, err, notice.Seq())
	}
}

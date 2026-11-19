package app

import (
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/inbox/domain"
)

// A deleted branch's pending turns and notices are all withdrawn, one
// ItemWithdrawnV1 each; another branch's stay (TestInboxDeleteSessionDropsPending).
func TestWithdrawBranchIn(t *testing.T) {
	db := newFakeDB()
	turn, _ := enqueue(t, db, "b1", domain.Turn, domain.Queued, "k1")
	notice, _ := enqueue(t, db, "b1", domain.TaskNotice, domain.Queued, "e1")
	other, _ := enqueue(t, db, "b2", domain.Turn, domain.Queued, "k2")
	facts := len(db.facts)
	var got []domain.Item
	if err := db.Do(ctx, func(r Repos) (err error) { got, err = WithdrawBranchIn(ctx, r, "b1"); return err }); err != nil {
		t.Fatal(err)
	}
	ids := make([]domain.ItemID, len(got))
	for i, it := range got {
		ids[i] = it.ID()
		if it.State() != domain.StateWithdrawn {
			t.Errorf("%s: %s", it.ID(), it.State())
		}
	}
	if !slices.Equal(ids, []domain.ItemID{turn.ID(), notice.ID()}) {
		t.Errorf("withdrawn %v", ids)
	}
	if n := len(db.facts) - facts; n != 2 {
		t.Errorf("%d facts, want 2", n)
	}
	for _, f := range db.facts[facts:] {
		if w, ok := f.(ItemWithdrawnV1); !ok || w.Branch != "b1" {
			t.Errorf("fact %+v", f)
		}
	}
	err := db.Do(ctx, func(r Repos) error {
		left, err := r.Items.Pending(ctx, "b2")
		if err != nil || len(left) != 1 || left[0].Item.ID() != other.ID() {
			t.Errorf("b2 pending %v, %v", left, err)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Do(ctx, func(r Repos) (err error) { got, err = WithdrawBranchIn(ctx, r, "b1"); return err }); err != nil || len(got) != 0 {
		t.Errorf("again: %v, %v", got, err)
	}
}

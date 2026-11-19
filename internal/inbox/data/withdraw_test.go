package data_test

import (
	"context"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/inbox/domain"
)

// A user stop withdraws every Pending Turn of its branch once, in Seq
// order, with one ItemWithdrawn each; TaskNotices, claimed turns and
// other branches are left as they are (TestInboxWithdraw).
func testWithdrawPendingTurns(t *testing.T, h *harness) {
	t1, _ := h.enqueue(turn("o1", "b1", "k1"))
	n1, _ := h.enqueue(taskNotice("o1", "b1", "x1"))
	t2, _ := h.enqueue(turn("o1", "b1", "k2"))
	claimed, _ := h.enqueue(turn("o1", "b1", "k3"))
	other, _ := h.enqueue(turn("o1", "b2", "k4"))
	must(t, "claim", h.tx(func(r app.Repos) error {
		it, ver, err := r.Items.Get(context.Background(), claimed.ID())
		if err != nil {
			return err
		}
		if err := it.Claim("r1", domain.Admission); err != nil {
			return err
		}
		return r.Items.Save(context.Background(), it, ver)
	}))
	h.facts()
	withdraw := func() []domain.ItemID {
		var ids []domain.ItemID
		must(t, "withdraw", h.tx(func(r app.Repos) error {
			items, err := app.WithdrawPendingTurnsIn(context.Background(), r, "b1")
			for _, it := range items {
				if it.State() != domain.StateWithdrawn {
					t.Errorf("returned %s %s, want withdrawn", it.ID(), it.State())
				}
				ids = append(ids, it.ID())
			}
			return err
		}))
		return ids
	}
	if got := withdraw(); !slices.Equal(got, []domain.ItemID{t1.ID(), t2.ID()}) {
		t.Fatalf("withdrawn %v, want %v", got, []domain.ItemID{t1.ID(), t2.ID()})
	}
	fs := h.facts()
	if !slices.Equal(types(fs), []string{app.TypeItemWithdrawn, app.TypeItemWithdrawn}) {
		t.Fatalf("facts = %v, want two ItemWithdrawn", types(fs))
	}
	if f := fs[0].(app.ItemWithdrawnV1); f.Item != t1.ID() || f.Owner != "o1" || f.Branch != "b1" {
		t.Fatalf("ItemWithdrawn = %+v", f)
	}
	if got := withdraw(); len(got) != 0 {
		t.Fatalf("second withdraw = %v, want none", got)
	}
	states := map[domain.ItemID]domain.ItemState{t1.ID(): domain.StateWithdrawn, t2.ID(): domain.StateWithdrawn,
		n1.ID(): domain.StatePending, claimed.ID(): domain.StateClaimed, other.ID(): domain.StatePending}
	must(t, "read", h.tx(func(r app.Repos) error {
		for id, want := range states {
			it, _, err := r.Items.Get(context.Background(), id)
			if err != nil {
				return err
			}
			if it.State() != want {
				t.Errorf("item %s %s, want %s", id, it.State(), want)
			}
		}
		return nil
	}))
	if len(h.facts()) != 0 {
		t.Fatal("a repeated withdraw published facts")
	}
}

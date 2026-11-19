package domain

import (
	"errors"
	"strings"
	"testing"
)

func TestSetDelivery(t *testing.T) {
	tests := []struct {
		name     string
		prep     func(*Item)
		d        Delivery
		mode     Mode
		changed  bool
		err      error
		delivery Delivery
	}{
		{"run_end", nil, DeliverRunEnd, Queued, true, nil, DeliverRunEnd},
		{"next_call again", nil, DeliverNextCall, NextCall, false, nil, DeliverNextCall},
		{"now reads next_call", nil, DeliverNow, SendNow, true, nil, DeliverNextCall},
		{"bad", nil, "later", NextCall, false, ErrInvalidDelivery, DeliverNextCall},
		{"claimed", func(i *Item) { _ = i.Claim("r1", Admission) }, DeliverRunEnd, NextCall, false, ErrNotPending, DeliverNextCall},
		{"withdrawn", func(i *Item) { i.Withdraw() }, DeliverRunEnd, NextCall, false, ErrNotPending, DeliverNextCall},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			it := newItem(t, Turn, NextCall)
			if tt.prep != nil {
				tt.prep(&it)
			}
			changed, err := it.SetDelivery(tt.d)
			if !errors.Is(err, tt.err) || changed != tt.changed || it.Mode() != tt.mode || it.Delivery() != tt.delivery {
				t.Fatalf("SetDelivery(%s) = %t, %v; mode %s delivery %s", tt.d, changed, err, it.Mode(), it.Delivery())
			}
		})
	}
	notice := newItem(t, TaskNotice, Queued)
	if _, err := notice.SetDelivery(DeliverNow); !errors.Is(err, ErrNotPromotable) {
		t.Errorf("notice SetDelivery = %v", err)
	}
}

func pendingOf(t *testing.T, n int, text string) []Item {
	t.Helper()
	items := make([]Item, n)
	for i := range items {
		it, _, err := NewItem("i", "b", "o", Turn, NextCall, Content{Text: text}, "k", t0)
		if err != nil {
			t.Fatal(err)
		}
		items[i] = it
	}
	return items
}

// Port of TestInboxCapacityAndBoundedClaim and TestInboxPendingPayloadBudget
// (capacity half): the 33rd item, a third 11 MiB one and a 17 MiB one are
// refused.
//
// 钉待定行为：F:inbox#10 — the capacity is counted per branch today; the
// checklist marks that as undecided.
func TestCheckCapacity(t *testing.T) {
	big := strings.Repeat("x", 11<<20)
	tests := []struct {
		name    string
		pending []Item
		text    string
		err     error
	}{
		{"empty", nil, "hi", nil},
		{"31 pending", pendingOf(t, 31, "q"), "hi", nil},
		{"32 pending", pendingOf(t, 32, "q"), "hi", ErrInboxFull},
		{"pending bytes", pendingOf(t, 2, big), big, ErrInboxFull},
		{"item bytes", nil, strings.Repeat("x", 17<<20), ErrItemTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			it := pendingOf(t, 1, tt.text)[0]
			if err := CheckCapacity(it, tt.pending); !errors.Is(err, tt.err) {
				t.Fatalf("CheckCapacity = %v, want %v", err, tt.err)
			}
		})
	}
	cfg := pendingOf(t, 1, "hi")[0].WithConfig(make([]byte, MaxItemBytes))
	if err := CheckCapacity(cfg, nil); !errors.Is(err, ErrItemTooLarge) {
		t.Errorf("config counts toward size: %v", err)
	}
}

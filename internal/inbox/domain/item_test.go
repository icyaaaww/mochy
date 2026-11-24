package domain

import (
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

var t0 = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

func newItem(t *testing.T, k ItemKind, m Mode) Item {
	t.Helper()
	it, ev, err := NewItem(ItemIDFor("o1", "k1"), "b1", "o1", k, m, contentOf(k, "hi"), "k1", t0)
	if err != nil {
		t.Fatal(err)
	}
	if ev.Mode != m || ev.Kind != k || ev.Owner != "o1" {
		t.Fatalf("ItemQueued = %+v", ev)
	}
	return it
}

// contentOf is text content valid for kind k.
func contentOf(k ItemKind, text string) Content {
	c := Content{Text: text}
	if k == TaskNotice {
		c.Notice = Notice{Source: "background_task:e1", Status: "completed"}
	}
	return c
}

func TestNewItemRejects(t *testing.T) {
	tests := []struct {
		name  string
		owner kernel.OwnerID
		kind  ItemKind
		mode  Mode
		c     Content
		key   IdempotencyKey
		err   error
	}{
		{"no owner", "", Turn, Queued, Content{Text: "x"}, "k", ErrNoOwner},
		{"bad kind", "o", "other", Queued, Content{Text: "x"}, "k", ErrInvalidItem},
		{"bad mode", "o", Turn, "later", Content{Text: "x"}, "k", ErrInvalidItem},
		{"no key", "o", Turn, Queued, Content{Text: "x"}, "", ErrInvalidItem},
	}
	for _, tt := range tests {
		_, _, err := NewItem("i", "b", tt.owner, tt.kind, tt.mode, tt.c, tt.key, t0)
		if !errors.Is(err, tt.err) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.err)
		}
	}
}

func TestItemTransitions(t *testing.T) {
	tests := []struct {
		name string
		run  func(*Item) error
		err  error
		want ItemState
	}{
		{"promote", func(i *Item) error { _, ch, err := i.Promote(); return want(ch, true, err) }, nil, StatePending},
		{"promote twice", func(i *Item) error {
			i.Promote()
			_, ch, err := i.Promote()
			return want(ch, false, err)
		}, nil, StatePending},
		{"withdraw", func(i *Item) error { _, ch, err := i.Withdraw(); return want(ch, true, err) }, nil, StateWithdrawn},
		{"withdraw twice", func(i *Item) error {
			i.Withdraw()
			_, ch, err := i.Withdraw()
			return want(ch, false, err)
		}, nil, StateWithdrawn},
		{"claim", func(i *Item) error { return i.Claim("r1", Admission) }, nil, StateClaimed},
		{"claim twice", func(i *Item) error { i.Claim("r1", Admission); return i.Claim("r2", Admission) }, ErrItemClaimed, StateClaimed},
		{"withdraw claimed", func(i *Item) error {
			i.Claim("r1", Admission)
			_, _, err := i.Withdraw()
			return err
		}, ErrItemClaimed, StateClaimed},
		{"claim withdrawn", func(i *Item) error { i.Withdraw(); return i.Claim("r1", Admission) }, ErrItemWithdrawn, StateWithdrawn},
		{"promote withdrawn", func(i *Item) error { i.Withdraw(); _, _, err := i.Promote(); return err }, ErrItemWithdrawn, StateWithdrawn},
		{"queued at round", func(i *Item) error { return i.Claim("r1", RoundBoundary) }, ErrNotClaimable, StatePending},
		{"claim without run", func(i *Item) error { return i.Claim("", Admission) }, ErrNotClaimable, StatePending},
	}
	for _, tt := range tests {
		it := newItem(t, Turn, Queued)
		if err := tt.run(&it); !errors.Is(err, tt.err) || (tt.err == nil && err != nil) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.err)
		}
		if it.State() != tt.want {
			t.Errorf("%s: state = %s, want %s", tt.name, it.State(), tt.want)
		}
	}
	notice := newItem(t, TaskNotice, Queued)
	if _, _, err := notice.Promote(); !errors.Is(err, ErrNotPromotable) {
		t.Errorf("promote notice: %v", err)
	}
}

func want(changed, wantChanged bool, err error) error {
	if err == nil && changed != wantChanged {
		return errors.New("changed mismatch")
	}
	return err
}

func TestRestoreItem(t *testing.T) {
	it := newItem(t, Turn, SendNow)
	it.Claim("r1", RoundBoundary)
	got, err := RestoreItem(it.Snapshot())
	if err != nil || got.ClaimedBy() != "r1" || got.State() != StateClaimed {
		t.Fatalf("RestoreItem = %+v, %v", got, err)
	}
	bad := it.Snapshot()
	bad.State = StatePending
	if _, err := RestoreItem(bad); !errors.Is(err, ErrInvalidSnapshot) {
		t.Errorf("pending with claimer: %v", err)
	}
}

// A retry under the key of a stored Item is the same request only with
// the same hash; the hash survives a snapshot, and no hash is no hash.
func TestItemSameRequest(t *testing.T) {
	hashed := newItem(t, Turn, Queued).WithRequest([]byte("h1"), nil)
	dual := newItem(t, Turn, Queued).WithRequest([]byte("blob-a"), []byte("sent-a"))
	restored, err := RestoreItem(hashed.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	restoredDual, err := RestoreItem(dual.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	unhashed, err := RestoreItem(func() ItemSnapshot { s := hashed.Snapshot(); s.RequestHash = []byte{}; return s }())
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		it     Item
		hashes [][]byte
		want   bool
	}{
		{"same hash", hashed, [][]byte{[]byte("h1")}, true},
		{"other hash", hashed, [][]byte{[]byte("h2")}, false},
		{"no hash on retry", hashed, [][]byte{nil}, false},
		{"restored", restored, [][]byte{[]byte("h1")}, true},
		{"stored without hash", unhashed, [][]byte{nil}, true},
		{"empty is none", unhashed, [][]byte{[]byte{}}, true},
		{"stored without hash rejects non-empty", unhashed, [][]byte{nil, []byte("h1")}, false},
		{"legacy stored matches dual retry by stored hash", newItem(t, Turn, Queued).WithRequest([]byte("blob-a"), nil), [][]byte{[]byte("blob-a"), []byte("sent-a")}, true},
		{"legacy stored inline matches dual retry by sent hash", newItem(t, Turn, Queued).WithRequest([]byte("sent-a"), nil), [][]byte{[]byte("blob-a"), []byte("sent-a")}, true},
		{"dual stored matches rollback single stored hash", restoredDual, [][]byte{[]byte("blob-a")}, true},
		{"dual stored matches flaky retry by sent hash", restoredDual, [][]byte{[]byte("inline-a"), []byte("sent-a")}, true},
		{"dual stored rejects different request", restoredDual, [][]byte{[]byte("blob-b"), []byte("sent-b")}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.it.SameRequest(tt.hashes...); got != tt.want {
				t.Fatalf("SameRequest(%q) = %t, want %t", tt.hashes, got, tt.want)
			}
		})
	}
	if s := unhashed.Snapshot(); s.RequestHash != nil || s.SentHash != nil {
		t.Fatalf("empty hash restored as %#v / %#v, want nil", s.RequestHash, s.SentHash)
	}
}

func TestEmptyTurnCanBeQueued(t *testing.T) {
	item, _, err := NewItem("empty", "b", "o", Turn, Queued, Content{}, "empty", t0)
	if err != nil {
		t.Fatal(err)
	}
	if item.Content().Text != "" || item.State() != StatePending {
		t.Fatalf("item %+v", item)
	}
	if _, err := RestoreItem(item.Snapshot()); err != nil {
		t.Fatal(err)
	}
}

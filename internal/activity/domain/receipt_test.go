package domain

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

func receipt(t *testing.T, readSeq kernel.Seq, manual bool) ReadReceipt {
	t.Helper()
	r, err := RestoreReadReceipt(ReceiptSnapshot{Owner: "o", Branch: "b", ReadSeq: readSeq, ManualUnread: manual})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestMarkRead(t *testing.T) {
	tests := []struct {
		name    string
		r       ReadReceipt
		upTo    kernel.Seq
		wantSeq kernel.Seq
		changed bool
	}{
		{"advance", receipt(t, 3, false), 5, 5, true},
		{"same seq", receipt(t, 5, false), 5, 5, false},
		{"smaller seq keeps max", receipt(t, 5, false), 2, 5, false},
		{"clears manual unread", receipt(t, 5, true), 5, 5, true},
		{"smaller seq still clears manual", receipt(t, 5, true), 1, 5, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, changed := tt.r.MarkRead(tt.upTo)
			if changed != tt.changed || got.ReadSeq() != tt.wantSeq || got.ManualUnread() {
				t.Fatalf("MarkRead(%d) = %+v, %v", tt.upTo, got.Snapshot(), changed)
			}
			if again, changed := got.MarkRead(tt.upTo); changed || again != got {
				t.Fatalf("second MarkRead changed: %+v", again.Snapshot())
			}
		})
	}
}

// Ack moves the read mark and never clears a manual unread mark (row 10).
func TestAck(t *testing.T) {
	r, changed := receipt(t, 3, true).Ack(5)
	if !changed || r.ReadSeq() != 5 || !r.ManualUnread() {
		t.Fatalf("Ack = %+v, %v", r.Snapshot(), changed)
	}
	if _, changed := r.Ack(4); changed {
		t.Fatal("a smaller Ack changed the receipt")
	}
}

func idle() Entry {
	return Entry{Owner: "o", Tree: "t", Branch: "b", Origin: OriginUser, LastActivityAt: t0, LastEndedSeq: 4}
}

func running() Entry {
	e := idle()
	e.ActiveRunID = "r1"
	return e
}

func TestMarkUnread(t *testing.T) {
	r := NewReadReceipt("o", "b")
	r, changed := r.MarkUnread()
	if !changed || !r.ManualUnread() {
		t.Fatalf("first MarkUnread = %+v, %v", r.Snapshot(), changed)
	}
	if _, changed := r.MarkUnread(); changed {
		t.Fatal("second MarkUnread changed")
	}
}

func TestRestoreReadReceiptRejectsInvalid(t *testing.T) {
	for _, s := range []ReceiptSnapshot{{Branch: "b"}, {Owner: "o"}, {Owner: "o", Branch: "b", ReadSeq: -1}} {
		if _, err := RestoreReadReceipt(s); !errors.Is(err, ErrInvalidSnapshot) {
			t.Errorf("RestoreReadReceipt(%+v) err = %v", s, err)
		}
	}
}

func TestUnread(t *testing.T) {
	tests := []struct {
		name string
		e    Entry
		r    ReadReceipt
		want bool
	}{
		{"ended past read", idle(), receipt(t, 3, false), true},
		{"read up to end", idle(), receipt(t, 4, false), false},
		{"no receipt", idle(), ReadReceipt{}, true},
		{"an open run does not hide an older result", running(), receipt(t, 0, false), true},
		{"running, older results read", running(), receipt(t, 4, false), false},
		{"manual unread", idle(), receipt(t, 9, true), true},
		{"manual unread while running", running(), receipt(t, 9, true), true},
		{"never ended", Entry{Branch: "b"}, ReadReceipt{}, false},
	}
	for _, tt := range tests {
		if got := Unread(tt.e, tt.r); got != tt.want {
			t.Errorf("%s: Unread = %v; want %v", tt.name, got, tt.want)
		}
	}
}

func TestOrder(t *testing.T) {
	at := func(b string, pinned bool, d time.Duration) ListItem {
		return ListItem{Entry: Entry{Branch: kernel.BranchID(b), Pinned: pinned, LastActivityAt: t0.Add(d)}}
	}
	items := []ListItem{at("c", false, 0), at("a", false, time.Hour), at("p2", true, 0), at("b", false, 0), at("p1", true, -time.Hour)}
	slices.SortFunc(items, CompareItems)
	var got []kernel.BranchID
	for _, it := range items {
		got = append(got, it.Branch)
	}
	if want := []kernel.BranchID{"p2", "p1", "a", "b", "c"}; !slices.Equal(got, want) {
		t.Fatalf("order = %v; want %v", got, want)
	}
}

func TestRouteFact(t *testing.T) {
	tests := []struct {
		f    Fact
		want kernel.BranchID
	}{
		{BranchForked{Branch: "b"}, "b"},
		{MessageCommitted{Branch: "b"}, "b"},
		{RunEnded{Branch: "b"}, "b"},
		{InboxPending{Branch: "b"}, "b"},
		{InboxSettled{Branch: "b"}, "b"},
		{QuestionAsked{RootBranch: "root"}, "root"},
		{QuestionSettled{RootBranch: "root"}, "root"},
		{TreeDeleted{Tree: "t", Owner: "alice"}, ""},
	}
	for _, tt := range tests {
		if got := RouteFact(tt.f); got != tt.want {
			t.Errorf("RouteFact(%T) = %q; want %q", tt.f, got, tt.want)
		}
	}
}

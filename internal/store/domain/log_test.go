package domain

import (
	"errors"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

func evs(n int) []Event {
	out := make([]Event, n)
	for i := range out {
		out[i] = Event{Type: "t", Ver: 1, Data: []byte{byte(i)}}
	}
	return out
}

func TestCreateStream(t *testing.T) {
	s, rows := CreateStream("s", "fk", evs(3))
	if s != (StreamState{Key: "s", Head: 3, FenceKey: "fk"}) {
		t.Fatalf("state = %+v", s)
	}
	for i, r := range rows {
		if r.Key != "s" || r.Seq != kernel.Seq(i+1) {
			t.Fatalf("row %d = %+v", i, r)
		}
	}
	if s, rows := CreateStream("e", "", nil); s.Head != 0 || len(rows) != 0 {
		t.Fatalf("empty create = %+v, %d rows", s, len(rows))
	}
}

func TestPlanAppend(t *testing.T) {
	open := &StreamState{Key: "s", Head: 5}
	cases := []struct {
		name     string
		s        *StreamState
		expected kernel.Seq
		n        int
		want     error
	}{
		{"at head", open, 5, 3, nil},
		{"behind head", open, 4, 3, ErrSeqConflict},
		{"ahead of head", open, 6, 1, ErrSeqConflict},
		{"empty", open, 5, 0, ErrEmptyAppend},
		{"missing stream", nil, 0, 1, ErrNotFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			adv, err := PlanAppend(c.s, c.expected, evs(c.n))
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if err == nil && adv != (Advance{Key: "s", From: 5, To: 8}) {
				t.Fatalf("advance = %+v", adv)
			}
		})
	}
}

func TestCheckFence(t *testing.T) {
	fenced := StreamState{Key: "s", FenceKey: "fk"}
	unfenced := StreamState{Key: "s"}
	held := RestoreLease(LeaseState{Key: "fk", Holder: "a", Gen: 2})
	cases := []struct {
		name   string
		stream StreamState
		lease  *Lease
		want   error
	}{
		{"fenced in the set", fenced, held, nil},
		{"fenced outside the set", fenced, nil, ErrFenceMismatch},
		{"fenced released in the Tx", fenced, RestoreLease(LeaseState{Key: "fk", Gen: 2}), ErrLeaseLost},
		{"unfenced", unfenced, nil, nil},
		{"unfenced with a set", unfenced, held, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := CheckFence(c.stream, c.lease); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
		})
	}
}

func TestSplitBatch(t *testing.T) {
	streams := map[string]StreamState{
		"lost":     {Key: "lost", Head: 2, FenceKey: "fk-lost"},
		"seq":      {Key: "seq", Head: 5},
		"outside":  {Key: "outside", Head: 0, FenceKey: "fk-other"},
		"ok":       {Key: "ok", Head: 1, FenceKey: "fk-ok"},
		"unfenced": {Key: "unfenced", Head: 0},
	}
	fences := map[string]*Lease{
		"fk-lost": RestoreLease(LeaseState{Key: "fk-lost", Gen: 3}),
		"fk-ok":   RestoreLease(LeaseState{Key: "fk-ok", Holder: "a", Gen: 1}),
	}
	items := []AppendItem{
		{Key: "lost", ExpectedSeq: 2, Events: evs(1)},
		{Key: "seq", ExpectedSeq: 4, Events: evs(3)},
		{Key: "outside", ExpectedSeq: 0, Events: evs(1)},
		{Key: "ok", ExpectedSeq: 1, Events: evs(2)},
		{Key: "missing", ExpectedSeq: 0, Events: evs(1)},
		{Key: "seq", ExpectedSeq: 5, Events: nil},
		{Key: "ok", ExpectedSeq: 3, Events: evs(1)},
		{Key: "unfenced", ExpectedSeq: 0, Events: evs(1)},
	}
	b := SplitBatch(streams, fences, items)
	wantErr := []error{ErrLeaseLost, ErrSeqConflict, ErrFenceMismatch, nil, ErrNotFound, ErrEmptyAppend, ErrSeqConflict, nil}
	for i, r := range b.Results {
		if !errors.Is(r.Err, wantErr[i]) {
			t.Errorf("item %d: err = %v, want %v", i, r.Err, wantErr[i])
		}
	}
	if b.Results[3].Head != 3 {
		t.Errorf("ok head = %d, want 3", b.Results[3].Head)
	}
	if want := []Advance{{Key: "ok", From: 1, To: 3}, {Key: "unfenced", From: 0, To: 1}}; !reflect.DeepEqual(b.Advances, want) {
		t.Errorf("advances = %+v, want %+v", b.Advances, want)
	}
	if len(b.Rows) != 3 || b.Rows[0].Seq != 2 || b.Rows[1].Seq != 3 || b.Rows[0].Key != "ok" {
		t.Errorf("rows = %+v", b.Rows)
	}
}

func TestSplitBatchStaleByOneWritesNothing(t *testing.T) {
	streams := map[string]StreamState{"s": {Key: "s", Head: 5}, "o": {Key: "o", Head: 0}}
	b := SplitBatch(streams, nil, []AppendItem{
		{Key: "s", ExpectedSeq: 4, Events: evs(3)},
		{Key: "o", ExpectedSeq: 0, Events: evs(1)},
	})
	if !errors.Is(b.Results[0].Err, ErrSeqConflict) || b.Results[1].Err != nil {
		t.Fatalf("results = %+v", b.Results)
	}
	for _, r := range b.Rows {
		if r.Key == "s" {
			t.Fatalf("stale stream wrote row %+v", r)
		}
	}
}

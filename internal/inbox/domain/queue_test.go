package domain

import (
	"slices"
	"testing"
)

func queueOf(t *testing.T, specs ...spec) []Item {
	t.Helper()
	var items []Item
	for i, s := range specs {
		key := IdempotencyKey(string(rune('a' + i)))
		it, _, err := NewItem(ItemIDFor("o1", key), "b1", "o1", s.k, s.m, contentOf(s.k, "x"), key, t0)
		if err != nil {
			t.Fatal(err)
		}
		it.seq = s.seq
		items = append(items, it)
	}
	return items
}

type spec = struct {
	k   ItemKind
	m   Mode
	seq Seq
}

func TestSelectClaimable(t *testing.T) {
	items := queueOf(t, spec{Turn, Queued, 3}, spec{TaskNotice, Queued, 2}, spec{Turn, SendNow, 1},
		spec{Turn, NextCall, 4})
	tests := []struct {
		at   Boundary
		want []Seq
	}{
		{Admission, []Seq{1, 2, 3, 4}},
		{RoundBoundary, []Seq{1, 2, 4}},
		{"unknown", nil},
	}
	for _, tt := range tests {
		var got []Seq
		for _, i := range SelectClaimable(items, tt.at) {
			got = append(got, items[i].Seq())
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: seqs = %v, want %v", tt.at, got, tt.want)
		}
	}
}

func TestSupersededBy(t *testing.T) {
	root := askQ(t, "r1", "c1", func(s *AskSpec) {})
	child := askQ(t, "r2", "c2", func(s *AskSpec) { s.Branch, s.Run = "child", "r2" })
	other := askQ(t, "r3", "c3", func(s *AskSpec) { s.Owner = "o2" })
	grand := askQ(t, "r4", "c4", func(s *AskSpec) { s.Branch, s.RootBranch = "grand", "child" })
	pending := []Question{root, child, other, grand}

	turn := queueOf(t, spec{Turn, SendNow, 1})[0]
	if idx := SupersededBy(turn, pending); !slices.Equal(idx, []int{0, 1}) {
		t.Errorf("send-now turn on root: idx %v", idx)
	}
	for _, m := range []Mode{NextCall, Queued} {
		plain := queueOf(t, spec{Turn, m, 1})[0]
		if idx := SupersededBy(plain, pending); idx != nil || Supersedes(plain) {
			t.Errorf("%s turn: idx %v, want it to wait behind the question", m, idx)
		}
	}
	notice := queueOf(t, spec{TaskNotice, Queued, 1})[0]
	if idx := SupersededBy(notice, pending); idx != nil || Supersedes(notice) {
		t.Errorf("notice: idx %v", idx)
	}
	if idx := SupersededBy(turn, []Question{other}); idx != nil {
		t.Errorf("no match: idx %v", idx)
	}
}

// Port of TestInboxCapacityAndBoundedClaim (claim half): one boundary
// takes at most eight items, the lowest seqs.
func TestSelectClaimableBounded(t *testing.T) {
	var specs []spec
	for i := range 10 {
		specs = append(specs, spec{Turn, NextCall, Seq(10 - i)})
	}
	items := queueOf(t, specs...)
	for _, at := range []Boundary{Admission, RoundBoundary} {
		var got []Seq
		for _, i := range SelectClaimable(items, at) {
			got = append(got, items[i].Seq())
		}
		if !slices.Equal(got, []Seq{1, 2, 3, 4, 5, 6, 7, 8}) {
			t.Errorf("%s: seqs = %v, want the first 8", at, got)
		}
	}
}

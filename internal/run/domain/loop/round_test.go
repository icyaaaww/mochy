package loop

import (
	"errors"
	"slices"
	"testing"
)

func TestAnnounce(t *testing.T) {
	r := Open("n1")
	in := []struct {
		index    int
		provider string
	}{{0, "a"}, {1, ""}, {2, "a"}, {3, DerivedIDPrefix + "x"}, {4, "b"}, {0, "other"}, {1, "late"}}
	var got []string
	for _, c := range in {
		got = append(got, r.Announce(c.index, c.provider))
	}
	d := func(i int) string { return DerivedID(CallKey{"n1", i}) }
	want := []string{"a", d(1), d(2), d(3), "b", "a", d(1)}
	if !slices.Equal(got, want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
}

// Seal commits each call under the id its stream index was announced
// under, the cut call of a truncated round included.
func TestSealKeepsAnnouncedIDs(t *testing.T) {
	r := Open("n1")
	first := r.Announce(0, "")
	second := r.Announce(1, "prov")
	shape := RoundShape{Stop: StopLength, Calls: []CallShape{
		{Index: 0, Name: "write"},
		{Index: 1, WireID: "prov", Name: "read", Complete: true},
		{Index: 2, Name: "grep", Complete: true},
	}}
	f, err := r.Seal(shape, TokenUsage{})
	if err != nil {
		t.Fatal(err)
	}
	if first != DerivedID(CallKey{"n1", 0}) || second != "prov" {
		t.Fatalf("announced %q %q", first, second)
	}
	want := []CommittedCall{
		{Key: CallKey{"n1", 0}, WireID: first, Name: "write"},
		{Key: CallKey{"n1", 1}, WireID: "prov", Name: "read"},
		{Key: CallKey{"n1", 2}, WireID: DerivedID(CallKey{"n1", 2}), Name: "grep"},
	}
	if !slices.Equal(f.Calls, want) {
		t.Fatalf("calls = %+v, want %+v", f.Calls, want)
	}
}

func TestSeal(t *testing.T) {
	complete := CallShape{Index: 1, WireID: "c", Name: "read", Complete: true}
	broken := CallShape{Index: 0, WireID: "d", Name: "write"}
	tests := []struct {
		name           string
		shape          RoundShape
		wantErr        error
		wantStop       StopReason
		wantCalls      int
		wantIncomplete bool
	}{
		{"text only", RoundShape{Stop: StopEndTurn}, nil, StopEndTurn, 0, false},
		{"calls make tool_use", RoundShape{Calls: []CallShape{complete}, Stop: StopEndTurn}, nil, StopToolUse, 1, false},
		{"length keeps every call", RoundShape{Calls: []CallShape{broken, complete}, Stop: StopLength}, nil, StopLength, 2, true},
		{"filtered keeps every call", RoundShape{Calls: []CallShape{complete}, Stop: StopFiltered}, nil, StopFiltered, 1, true},
		{"incomplete otherwise fails", RoundShape{Calls: []CallShape{broken}, Stop: StopToolUse}, ErrIncompleteToolCall, "", 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, err := Open("n").Seal(tc.shape, TokenUsage{Prompt: 7})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if err != nil {
				return
			}
			if f.Stop != tc.wantStop || len(f.Calls) != tc.wantCalls || f.Incomplete != tc.wantIncomplete {
				t.Fatalf("facts = %+v", f)
			}
			for i, c := range f.Calls {
				if c.Key != (CallKey{"n", i}) {
					t.Fatalf("call %d key = %v", i, c.Key)
				}
			}
			if f.Usage.Prompt != 7 {
				t.Fatalf("usage lost: %+v", f.Usage)
			}
		})
	}
}

func TestSealTwice(t *testing.T) {
	r := Open("n")
	if _, err := r.Seal(RoundShape{Stop: StopEndTurn}, TokenUsage{}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Seal(RoundShape{Stop: StopEndTurn}, TokenUsage{}); !errors.Is(err, ErrRoundSealed) {
		t.Fatalf("second seal err = %v", err)
	}
}

// A cut round keeps the calls it showed, a call with incomplete arguments
// included, and is incomplete.
func TestSealPartialKeepsShownCalls(t *testing.T) {
	shape := RoundShape{Calls: []CallShape{{Index: 0, WireID: "a", Name: "read"}}}
	f := Open("n").SealPartial(shape, StopCancelled)
	if f.Stop != StopCancelled || !f.Incomplete || len(f.Calls) != 1 || f.Calls[0].WireID != "a" || f.Node != "n" {
		t.Fatalf("partial = %+v", f)
	}
}

// A round Seal closed whose commit failed is still uncommitted: a later
// stop seals it partial under its own node and announced ids.
func TestSealPartialAfterSeal(t *testing.T) {
	r := Open("n")
	shape := RoundShape{Stop: StopEndTurn, Calls: []CallShape{{Index: 0, Name: "read", Complete: true}}}
	sealed, err := r.Seal(shape, TokenUsage{})
	if err != nil {
		t.Fatal(err)
	}
	f := r.SealPartial(shape, StopCancelled)
	if f.Node != "n" || !f.Incomplete || f.Stop != StopCancelled || len(f.Calls) != 1 || f.Calls[0] != sealed.Calls[0] {
		t.Fatalf("partial = %+v, sealed = %+v", f, sealed)
	}
	if _, err := r.Seal(shape, TokenUsage{}); !errors.Is(err, ErrRoundSealed) {
		t.Fatalf("second Seal = %v, want ErrRoundSealed", err)
	}
}

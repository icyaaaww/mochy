package loop

import (
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

func user(id kernel.NodeID) wire.Node {
	return wire.Node{ID: id, Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "hi"}}}
}

func asst(id kernel.NodeID, run kernel.RunID, calls ...string) wire.Node {
	n := wire.Node{ID: id, Role: wire.RoleAssistant, Origin: wire.Origin{Run: run}}
	for _, c := range calls {
		n.Parts = append(n.Parts, wire.ToolCall{CallID: c, Name: "t", Args: "{}"})
	}
	return n
}

func result(id kernel.NodeID, call string) wire.Node {
	return wire.Node{ID: id, Role: wire.RoleTool, Parts: wire.Parts{wire.ToolResult{CallID: call, Status: wire.ToolOK}}}
}

func TestFold(t *testing.T) {
	tests := []struct {
		name          string
		entries       []wire.Entry
		wantErr       error
		wantCommitted int
		wantOpen      []CallKey
	}{
		{"empty", nil, nil, 0, nil},
		{"counts only own rounds", []wire.Entry{wire.Root{}, user("u"), asst("a0", "other"), user("u2"), asst("a1", "r"), user("u3"), asst("a2", "r")}, nil, 2, nil},
		{"open calls keyed by node and ordinal", []wire.Entry{user("u"), asst("a", "r", "x", "y")}, nil, 1, []CallKey{{"a", 0}, {"a", 1}}},
		{"result closes its call", []wire.Entry{user("u"), asst("a", "r", "x", "y"), result("t", "x")}, nil, 1, []CallKey{{"a", 1}}},
		{"same wire id across rounds", []wire.Entry{user("u"), asst("a", "r", "x"), result("t", "x"), asst("b", "r", "x")}, nil, 2, []CallKey{{"b", 0}}},
		{"orphan result", []wire.Entry{user("u"), result("t", "x")}, ErrMalformedHistory, 0, nil},
		{"node after open call", []wire.Entry{user("u"), asst("a", "r", "x"), user("u2")}, ErrMalformedHistory, 0, nil},
		{"segments ignored", []wire.Entry{user("u"), wire.Segment{Summary: "s"}, asst("a", "r")}, nil, 1, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v, err := Fold("r", tc.entries)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if err != nil {
				return
			}
			if v.Committed != tc.wantCommitted {
				t.Fatalf("committed = %d, want %d", v.Committed, tc.wantCommitted)
			}
			if len(v.Open) != len(tc.wantOpen) {
				t.Fatalf("open = %+v, want %v", v.Open, tc.wantOpen)
			}
			for i, k := range tc.wantOpen {
				if v.Open[i].Key != k {
					t.Fatalf("open[%d] = %v, want %v", i, v.Open[i].Key, k)
				}
			}
		})
	}
}

// First holds until a node of the run other than its admitted user input
// is on the path.
func TestFoldFirst(t *testing.T) {
	own := func(n wire.Node) wire.Node { n.Origin.Run = "r"; return n }
	inj := wire.Node{ID: "i", Role: wire.RoleInjection, Parts: wire.Parts{wire.Text{Text: "note"}}}
	tests := []struct {
		name    string
		entries []wire.Entry
		want    bool
	}{
		{"empty", nil, true},
		{"other runs only", []wire.Entry{user("u"), asst("a", "other")}, true},
		{"own user input", []wire.Entry{user("u"), asst("a", "other"), own(user("u2"))}, true},
		{"own injection", []wire.Entry{own(user("u2")), own(inj)}, false},
		{"own round", []wire.Entry{user("u"), asst("a", "r")}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v, err := Fold("r", tc.entries)
			if err != nil || v.First() != tc.want {
				t.Fatalf("First = %v (err %v), want %v", v.First(), err, tc.want)
			}
		})
	}
}

func TestApplyDoesNotAlias(t *testing.T) {
	v, err := Fold("r", []wire.Entry{user("u"), asst("a", "r", "x", "y")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.Apply(result("t", "x")); err != nil {
		t.Fatal(err)
	}
	if len(v.Open) != 2 || v.Open[0].WireID != "x" {
		t.Fatalf("Apply changed the original view: %+v", v.Open)
	}
}

// The incomplete mark lasts through the results closing the cut round's
// calls and ends at the next user turn or injection.
func TestFoldIncomplete(t *testing.T) {
	cut := asst("a", "r", "x")
	cut.Incomplete = true
	inj := wire.Node{ID: "i", Role: wire.RoleInjection, Parts: wire.Parts{wire.Text{Text: "note"}}}
	tests := []struct {
		name    string
		entries []wire.Entry
		cutOf   kernel.RunID
	}{
		{"cut round", []wire.Entry{user("u"), cut}, "r"},
		{"after its results", []wire.Entry{user("u"), cut, result("t", "x")}, "r"},
		{"after a user turn", []wire.Entry{user("u"), cut, result("t", "x"), user("u2")}, ""},
		{"after an injection", []wire.Entry{user("u"), cut, result("t", "x"), inj}, ""},
		{"after a complete round", []wire.Entry{user("u"), cut, result("t", "x"), asst("b", "r")}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, run := range []kernel.RunID{"r", "r2"} {
				v, err := Fold(run, tc.entries)
				if err != nil {
					t.Fatal(err)
				}
				if v.CutRun != tc.cutOf || v.CutShort() != (run == tc.cutOf) {
					t.Fatalf("run %s: cut run %q cut short %v", run, v.CutRun, v.CutShort())
				}
			}
		})
	}
}

func TestFoldContextMetadataNodesAreNeutral(t *testing.T) {
	ep := wire.Node{
		ID:           "e1",
		Role:         wire.RoleInjection,
		Origin:       wire.Origin{Run: "r"},
		ContextEpoch: &wire.ContextEpoch{InstructionsHash: wire.InstructionsHash("")},
	}
	dl := wire.Node{
		ID:           "d1",
		Role:         wire.RoleInjection,
		Origin:       wire.Origin{Run: "r"},
		ContextDelta: &wire.ContextDelta{DisableTools: []string{"Bash"}},
	}
	v, err := Fold("r", []wire.Entry{user("u"), ep, dl})
	if err != nil {
		t.Fatalf("Fold: %v", err)
	}
	if v.LastNode != "u" || v.LastRole != wire.RoleUser || !v.First() {
		t.Fatalf("context metadata mutated view: %+v", v)
	}
	if _, err := Fold("r", []wire.Entry{user("u"), asst("a", "r", "x"), ep}); !errors.Is(err, ErrMalformedHistory) {
		t.Fatalf("epoch after open call = %v, want ErrMalformedHistory", err)
	}
}

func TestRemainingRounds(t *testing.T) {
	v := AttemptView{Run: "r"}
	if rem, bounded := v.RemainingRounds(); bounded || rem != 0 {
		t.Fatalf("unbounded RemainingRounds = (%d, %v), want (0, false)", rem, bounded)
	}
	v, err := v.Apply(asst("a1", "r"))
	if err != nil {
		t.Fatal(err)
	}
	if rem, bounded := v.RemainingRounds(); bounded || rem != 0 {
		t.Fatalf("unbounded after Apply = (%d, %v), want (0, false)", rem, bounded)
	}

	capped := AttemptView{Run: "r", MaxRounds: 2}
	if rem, bounded := capped.RemainingRounds(); !bounded || rem != 2 {
		t.Fatalf("initial capped = (%d, %v), want (2, true)", rem, bounded)
	}
	for i, want := range []int{1, 0, 0} {
		capped, err = capped.Apply(asst(kernel.NodeID("c"+string(rune('0'+i))), "r"))
		if err != nil {
			t.Fatal(err)
		}
		if rem, bounded := capped.RemainingRounds(); !bounded || rem != want {
			t.Fatalf("round %d RemainingRounds = (%d, %v), want (%d, true)", i+1, rem, bounded, want)
		}
	}
}

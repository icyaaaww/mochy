package kernel

import "testing"

func TestFenceKeys(t *testing.T) {
	tests := []struct {
		name string
		got  string
		want string
	}{
		{"writer key", WriterKey("b1"), "branch:b1"},
		{"exec fence key", ExecFenceKey("e1"), "exec:e1"},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s = %q, want %q", tt.name, tt.got, tt.want)
		}
	}
	if WriterKey("x") == ExecFenceKey("x") {
		t.Error("WriterKey and ExecFenceKey of the same id collide")
	}
}

// A call's id is its node and ordinal: stored questions are keyed by it,
// and the round a position carries is not part of it.
func TestPosCallID(t *testing.T) {
	if got := (Pos{Path: "n-1", Round: 3, Index: 2}).CallID(); got != "n-1#2" {
		t.Fatalf("CallID = %q, want n-1#2", got)
	}
	if (Pos{Path: "n", Index: 12}).CallID() == (Pos{Path: "n1", Index: 2}).CallID() {
		t.Fatal("distinct positions share a call id")
	}
}

func TestDeriveExecIDDeterministic(t *testing.T) {
	p := Pos{Path: "n1", Round: 2, Index: 3}
	a, b := DeriveExecID("work:w1/4", p), DeriveExecID("work:w1/4", p)
	if a != b {
		t.Fatalf("same input gave %q and %q", a, b)
	}
	if _, err := ParseID[ExecID](string(a)); err != nil {
		t.Fatalf("derived id %q does not parse: %v", a, err)
	}
	if got := DeriveExecID("", Pos{}); got != DeriveExecID("", Pos{}) {
		t.Fatalf("zero input not deterministic: %q", got)
	}
}

func TestDeriveExecIDDistinct(t *testing.T) {
	tests := []struct {
		name   string
		scopeA string
		a      Pos
		scopeB string
		b      Pos
	}{
		{"scope differs", "s", Pos{"p", 1, 1}, "t", Pos{"p", 1, 1}},
		{"path differs", "s", Pos{"p", 1, 1}, "s", Pos{"q", 1, 1}},
		{"round differs", "s", Pos{"p", 1, 1}, "s", Pos{"p", 2, 1}},
		{"index differs", "s", Pos{"p", 1, 1}, "s", Pos{"p", 1, 2}},
		{"round and index swapped", "s", Pos{"p", 1, 2}, "s", Pos{"p", 2, 1}},
		{"scope and path boundary moved", "s", Pos{"p", 1, 1}, "sp", Pos{"", 1, 1}},
	}
	for _, tt := range tests {
		if a, b := DeriveExecID(tt.scopeA, tt.a), DeriveExecID(tt.scopeB, tt.b); a == b {
			t.Errorf("%s: both inputs derive %q", tt.name, a)
		}
	}
}

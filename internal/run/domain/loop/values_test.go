package loop

import (
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

// TestExecOfDanglingPos: the Pos conversation reports for a dangling call
// (Path the node, Index the ordinal) derives the same exec id as ExecOf.
func TestExecOfDanglingPos(t *testing.T) {
	k := CallKey{Node: "a1", Ordinal: 1}
	if got, want := kernel.DeriveExecID("r", kernel.Pos{Path: "a1", Index: 1}), ExecOf("r", k); got != want {
		t.Fatalf("DeriveExecID(dangling pos) = %s, ExecOf = %s", got, want)
	}
}

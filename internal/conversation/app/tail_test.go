package app

import (
	"context"
	"fmt"
	"testing"

	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

func answer(id, s string, incomplete bool, calls ...string) wire.Node {
	n := wire.Node{ID: kernel.NodeID(id), Role: wire.RoleAssistant, Incomplete: incomplete, Parts: wire.Parts{wire.Text{Text: s}}}
	for _, c := range calls {
		n.Parts = append(n.Parts, wire.ToolCall{CallID: c, Name: "t", Args: "{}"})
	}
	return n
}

func toolResult(id, call string) wire.Node {
	return wire.Node{ID: kernel.NodeID(id), Role: wire.RoleTool, Parts: wire.Parts{wire.ToolResult{CallID: call, Name: "t", Status: wire.ToolOK}}}
}

func hidden(id string) wire.Node {
	return wire.Node{ID: kernel.NodeID(id), Role: wire.RoleInjection, Parts: wire.Parts{wire.Text{Text: "reminder"}}}
}

// The tails behind CanContinue (chat rows 32, 37): injections and failures
// are skipped; an empty branch has none.
func TestTailOf(t *testing.T) {
	tests := []struct {
		name    string
		entries []wire.Entry
		want    domain.Tail
	}{
		{"empty branch", nil, domain.Tail{Empty: true}},
		{"only hidden", []wire.Entry{hidden("h")}, domain.Tail{Empty: true}},
		{"complete text", []wire.Entry{user("u", "q"), answer("a", "done", false)}, domain.Tail{Role: wire.RoleAssistant}},
		{"hidden after a complete answer", []wire.Entry{user("u", "q"), answer("a", "done", false), hidden("h")}, domain.Tail{Role: wire.RoleAssistant}},
		{"incomplete", []wire.Entry{user("u", "q"), answer("a", "ha", true)}, domain.Tail{Role: wire.RoleAssistant, Incomplete: true}},
		{"tool result", []wire.Entry{user("u", "q"), answer("a", "", false, "c"), toolResult("t", "c")}, domain.Tail{Role: wire.RoleTool}},
		{"user turn", []wire.Entry{user("u", "q")}, domain.Tail{Role: wire.RoleUser}},
		{"failure after a result", []wire.Entry{user("u", "q"), answer("a", "", false, "c"), toolResult("t", "c"),
			wire.Failure{Run: "r", OnNode: "t", Kind: "internal"}}, domain.Tail{Role: wire.RoleTool}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake()
			openRoot(t, f, "t1", "b")
			l := acquire(t, f, "b")
			if len(tt.entries) > 0 {
				if _, err := appendAs(f, "b", 1, &l, tt.entries...); err != nil {
					t.Fatal(err)
				}
			}
			got, err := TailOf(context.Background(), f.read(), "b")
			if err != nil || got != tt.want {
				t.Fatalf("TailOf = %+v, %v; want %+v", got, err, tt.want)
			}
		})
	}
}

// A tail behind more than one page and behind a fork point is found.
func TestTailOfReadsBackAcrossPagesAndForks(t *testing.T) {
	f := newFake()
	openRoot(t, f, "t1", "a")
	l := acquire(t, f, "a")
	es := []wire.Entry{user("u", "q"), answer("a1", "half", true)}
	for i := range tailPage + 3 {
		es = append(es, hidden(fmt.Sprintf("h%d", i)))
	}
	if _, err := appendAs(f, "a", 1, &l, es...); err != nil {
		t.Fatal(err)
	}
	if got, err := TailOf(context.Background(), f.read(), "a"); err != nil || got != (domain.Tail{Role: wire.RoleAssistant, Incomplete: true}) {
		t.Fatalf("paged tail = %+v, %v", got, err)
	}
	if _, _, err := fork(f, ForkInput{Owner: "o", Parent: "a", At: "h0", Kind: wire.BranchUser, Child: "b", Time: t0}); err != nil {
		t.Fatal(err)
	}
	if got, err := TailOf(context.Background(), f.read(), "b"); err != nil || got != (domain.Tail{Role: wire.RoleAssistant, Incomplete: true}) {
		t.Fatalf("forked tail = %+v, %v", got, err)
	}
}

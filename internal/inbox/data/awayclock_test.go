package data_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// A question is found by the model's call id on its branch and from its
// root branch; someone else's reads as not found.
func testQuestionByWireCall(t *testing.T, h *harness) {
	ctx := context.Background()
	root := spec("o1", "b1", "r1", "c1")
	root.WireCall = "call_a"
	child := spec("o1", "b2", "r2", "c1")
	child.RootBranch, child.RootRun, child.WireCall = "b1", "r1", "call_b"
	rq, cq := h.ask(root), h.ask(child)
	h.clock.now = t0.Add(time.Second)
	reused := spec("o1", "b1", "r3", "c1")
	reused.WireCall = "call_a"
	rq2 := h.ask(reused)
	find := func(b kernel.BranchID, wire string) []domain.QuestionID {
		var out []domain.QuestionID
		must(t, "by wire call", h.tx(func(r app.Repos) error {
			vs, err := r.Questions.ByWireCall(ctx, b, wire)
			for _, v := range vs {
				out = append(out, v.Question.ID())
			}
			return err
		}))
		return out
	}
	for _, c := range []struct {
		branch, wire string
		want         []domain.QuestionID
	}{
		{"b1", "call_a", []domain.QuestionID{rq2.ID(), rq.ID()}},
		{"b1", "call_b", []domain.QuestionID{cq.ID()}},
		{"b2", "call_b", []domain.QuestionID{cq.ID()}},
		{"b2", "call_a", nil},
		{"b1", "missing", nil},
	} {
		if got := find(kernel.BranchID(c.branch), c.wire); !slices.Equal(got, c.want) {
			t.Errorf("%s/%s: %v, want %v (newest first)", c.branch, c.wire, got, c.want)
		}
	}
}

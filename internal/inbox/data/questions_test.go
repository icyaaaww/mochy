package data_test

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/store"
)

// A rerun after takeover gets the stored question: same away clock, one
// row.
func testAskIsIdempotent(t *testing.T, h *harness) {
	q := h.ask(spec("o1", "b1", "r1", "c1"))
	h.clock.now = t0.Add(5 * time.Second)
	again := h.ask(spec("o1", "b1", "r1", "c1"))
	if !reflect.DeepEqual(again.Snapshot(), q.Snapshot()) {
		t.Fatalf("rerun Ask = %+v, want %+v", again.Snapshot(), q.Snapshot())
	}
	stored, ver := h.question(q.ID())
	if !reflect.DeepEqual(stored.Snapshot(), q.Snapshot()) || ver != 1 {
		t.Fatalf("stored = %+v v%d", stored.Snapshot(), ver)
	}
}

// Someone else's question reads as not found; Save is a
// version CAS on the away clock and engaged.
func testForeignOwner(t *testing.T, h *harness) {
	ctx := context.Background()
	q := h.ask(spec("o1", "b1", "r1", "c1"))
	err := h.tx(func(r app.Repos) error { _, err := app.QuestionOf(ctx, r, principal("o2"), q.ID()); return err })
	wantErr(t, "foreign question", err, app.ErrNotFound)
	must(t, "own question", h.tx(func(r app.Repos) error {
		v, err := app.QuestionOf(ctx, r, principal("o1"), q.ID())
		if err != nil {
			return err
		}
		v.Question.Engage()
		if err := r.Questions.Save(ctx, v.Question, v.Version); err != nil {
			return err
		}
		wantErr(t, "stale save", r.Questions.Save(ctx, v.Question, v.Version), store.ErrVersionConflict)
		return nil
	}))
	if got, ver := h.question(q.ID()); !got.Engaged() || ver != 2 {
		t.Fatalf("after save: engaged %v v%d", got.Engaged(), ver)
	}
}

// The listings return every question asked, settled or not: whether one
// is pending is its question execution's. ByBranch also matches
// the root branch; Approvals is newest first, ties to the
// larger id.
func testQuestionListings(t *testing.T, h *harness) {
	ctx := context.Background()
	root := h.ask(spec("o1", "b1", "r1", "c1"))
	child := spec("o1", "b2", "r2", "c1")
	child.RootBranch, child.RootRun = "b1", "r1"
	h.clock.now = t0.Add(time.Millisecond)
	sub := h.ask(child)
	h.clock.now = t0.Add(time.Second)
	a1 := h.ask(approvalSpec("o1", "b1", "r1", "c2", "m1"))
	h.clock.now = t0.Add(2 * time.Second)
	a2, a3 := h.ask(approvalSpec("o1", "b1", "r3", "c1", "m1")), h.ask(approvalSpec("o1", "b1", "r3", "c2", "m1"))
	h.ask(approvalSpec("o1", "b1", "r3", "c3", "m2"))
	h.ask(spec("o2", "b1", "r4", "c1"))
	ids := func(fn func(r app.Repos) ([]app.VersionedQuestion, error)) []domain.QuestionID {
		var out []domain.QuestionID
		must(t, "list", h.tx(func(r app.Repos) error {
			vs, err := fn(r)
			for _, v := range vs {
				out = append(out, v.Question.ID())
			}
			return err
		}))
		return out
	}
	newer, older := a2.ID(), a3.ID()
	if older > newer {
		newer, older = older, newer
	}
	for _, c := range []struct {
		name string
		fn   func(r app.Repos) ([]app.VersionedQuestion, error)
		want []domain.QuestionID
	}{
		{"by run", func(r app.Repos) ([]app.VersionedQuestion, error) { return r.Questions.ByRun(ctx, "r1") },
			[]domain.QuestionID{root.ID(), a1.ID()}},
		{"by root run", func(r app.Repos) ([]app.VersionedQuestion, error) { return r.Questions.ByRootRun(ctx, "o1", "r1") },
			[]domain.QuestionID{root.ID(), sub.ID(), a1.ID()}},
		{"by branch on the root", func(r app.Repos) ([]app.VersionedQuestion, error) { return r.Questions.ByBranch(ctx, "b2") },
			[]domain.QuestionID{sub.ID()}},
		{"approvals", func(r app.Repos) ([]app.VersionedQuestion, error) {
			return r.Questions.Approvals(ctx, "o1", "b1", "m1")
		},
			[]domain.QuestionID{newer, older, a1.ID()}},
		{"no approvals elsewhere", func(r app.Repos) ([]app.VersionedQuestion, error) {
			return r.Questions.Approvals(ctx, "o2", "b1", "m1")
		},
			nil},
		{"by ids", func(r app.Repos) ([]app.VersionedQuestion, error) {
			return r.Questions.ByIDs(ctx, []domain.QuestionID{sub.ID(), root.ID(), "q_missing"})
		}, []domain.QuestionID{root.ID(), sub.ID()}},
	} {
		if got := ids(c.fn); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	if got := ids(func(r app.Repos) ([]app.VersionedQuestion, error) { return r.Questions.ByBranch(ctx, "b1") }); len(got) != 7 {
		t.Errorf("by branch b1: %d questions, want all 7 asked there or under it", len(got))
	}
}

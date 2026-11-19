package data_test

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

func itemIDs(its []domain.Item) []domain.ItemID {
	out := []domain.ItemID{}
	for _, it := range its {
		out = append(out, it.ID())
	}
	return out
}

func testClaimableSnapshot(t *testing.T, h *harness) {
	ctx := context.Background()
	queued, _ := h.enqueue(turn("o1", "b1", "k1"))
	now, _ := h.enqueue(turn("o1", "b1", "k2"))
	n, _ := h.enqueue(taskNotice("o1", "b1", "exec-1"))
	gone, _ := h.enqueue(turn("o1", "b1", "k3"))
	other, _ := h.enqueue(turn("o2", "b2", "k1"))
	must(t, "promote", h.tx(func(r app.Repos) error { return app.PromoteIn(ctx, r, now.ID()) }))
	must(t, "withdraw", app.NewWithdrawItem(h.atomic()).Do(ctx, principal("o1"), gone.ID()))

	for _, c := range []struct {
		b    string
		at   domain.Boundary
		want []domain.ItemID
	}{
		{"b1", domain.Admission, []domain.ItemID{queued.ID(), now.ID(), n.ID()}},
		{"b1", domain.RoundBoundary, []domain.ItemID{now.ID(), n.ID()}},
		{"b2", domain.Admission, []domain.ItemID{other.ID()}},
		{"b2", domain.RoundBoundary, []domain.ItemID{}},
		{"b9", domain.Admission, []domain.ItemID{}},
	} {
		got, err := h.svc.Claimable(ctx, kernel.BranchID(c.b), c.at)
		must(t, "claimable", err)
		if !slices.Equal(itemIDs(got), c.want) {
			t.Fatalf("Claimable(%s, %s) = %v, want %v", c.b, c.at, itemIDs(got), c.want)
		}
	}

	must(t, "claim", h.tx(func(r app.Repos) error {
		_, err := app.ClaimIn(ctx, r, "b1", "run-1", domain.RoundBoundary)
		return err
	}))
	got, err := h.svc.Claimable(ctx, "b1", domain.Admission)
	must(t, "claimable after claim", err)
	if !slices.Equal(itemIDs(got), []domain.ItemID{queued.ID()}) {
		t.Fatalf("Claimable after claim = %v, want only %s", itemIDs(got), queued.ID())
	}
}

// wakeable is what a wake asks: whether b has a pending item.
func (h *harness) wakeable(b kernel.BranchID) (bool, error) {
	newest, _, err := h.svc.PendingWake(context.Background(), b)
	return newest != 0, err
}

func testWakeableSnapshot(t *testing.T, h *harness) {
	ctx := context.Background()
	if w, err := h.wakeable("b1"); err != nil || w {
		t.Fatalf("empty branch Wakeable = %v, %v", w, err)
	}
	h.enqueue(turn("o1", "b1", "k1"))
	if w, err := h.wakeable("b1"); err != nil || !w {
		t.Fatalf("Wakeable with a queued turn = %v, %v", w, err)
	}
	must(t, "claim", h.tx(func(r app.Repos) error {
		_, err := app.ClaimIn(ctx, r, "b1", "run-1", domain.Admission)
		return err
	}))
	if w, err := h.wakeable("b1"); err != nil || w {
		t.Fatalf("Wakeable after ClaimIn = %v, %v", w, err)
	}
	if seq, cfg, err := h.svc.PendingWake(ctx, "b1"); err != nil || seq != 0 || cfg != nil {
		t.Fatalf("PendingWake after ClaimIn = %d %q, %v", seq, cfg, err)
	}
	first, _ := h.enqueue(turn("o1", "b1", "k0"))
	if m, err := h.st.ClaimedMax(ctx, "run-1"); err != nil || m >= first.Seq() {
		t.Fatalf("ClaimedMax(run-1) = %d, %v; want below %d", m, err, first.Seq())
	}
	if m, err := h.st.ClaimedMax(ctx, "run-x"); err != nil || m != 0 {
		t.Fatalf("ClaimedMax of a run that claimed nothing = %d, %v", m, err)
	}
	c1, c2 := turn("o1", "b1", "k2"), turn("o1", "b1", "k3")
	c1.Config, c2.Config = []byte(`{"model":"q1"}`), []byte(`{"model":"q2"}`)
	h.enqueue(c1)
	h.enqueue(c2)
	n, _ := h.enqueue(taskNotice("o1", "b1", "x1"))
	seq, cfg, err := h.svc.PendingWake(ctx, "b1")
	if err != nil || seq != n.Seq() || string(cfg) != `{"model":"q1"}` {
		t.Fatalf("PendingWake = %d %s, %v; want the notice's seq %d and the earliest receipt's config", seq, cfg, err, n.Seq())
	}
}

func testQuestionSnapshot(t *testing.T, h *harness) {
	ctx := context.Background()
	_, err := h.st.Question(ctx, "q_missing")
	wantErr(t, "unknown question", err, app.ErrNotFound)
	q := h.ask(spec("o1", "b1", "r1", "c1"))
	got, err := h.st.Question(ctx, q.ID())
	must(t, "question", err)
	if !reflect.DeepEqual(got.Snapshot(), q.Snapshot()) {
		t.Fatalf("Question = %+v, want %+v", got.Snapshot(), q.Snapshot())
	}
}

func testCallQuestionsSnapshot(t *testing.T, h *harness) {
	ctx := context.Background()
	q1 := h.ask(spec("o1", "b1", "r1", "c1"))
	h.ask(spec("o1", "b1", "r1", "c2"))
	q3 := h.ask(spec("o1", "b1", "r1", "c3"))
	h.ask(spec("o1", "b2", "r2", "c1"))
	for _, c := range []struct {
		run   string
		calls []string
		want  []domain.QuestionID
	}{
		{"r1", []string{"c1", "c3", "c9"}, []domain.QuestionID{q1.ID(), q3.ID()}},
		{"r1", nil, nil},
		{"r1", []string{"c9"}, nil},
		{"r3", []string{"c1"}, nil},
	} {
		got, err := h.st.CallQuestions(ctx, kernel.RunID(c.run), c.calls)
		must(t, "call questions", err)
		var ids []domain.QuestionID
		for _, q := range got {
			ids = append(ids, q.ID())
		}
		// All were asked at the same instant, so the order is by id.
		slices.Sort(ids)
		slices.Sort(c.want)
		if !slices.Equal(ids, c.want) {
			t.Fatalf("CallQuestions(%s, %v) = %v, want %v", c.run, c.calls, ids, c.want)
		}
	}
}

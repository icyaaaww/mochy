package data_test

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

func itemIDs(its []domain.Item) []domain.ItemID {
	out := []domain.ItemID{}
	for _, it := range its {
		out = append(out, it.ID())
	}
	return out
}

func itemSnapshots(its []domain.Item) []domain.ItemSnapshot {
	if len(its) == 0 {
		return nil
	}
	out := make([]domain.ItemSnapshot, len(its))
	for i, it := range its {
		out[i] = it.Snapshot()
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

	checkParity := func(b kernel.BranchID, at domain.Boundary, want []domain.ItemID) {
		t.Helper()
		got, err := h.svc.Claimable(ctx, b, at)
		must(t, "claimable", err)
		if !slices.Equal(itemIDs(got), want) {
			t.Fatalf("Claimable(%s, %s) = %v, want %v", b, at, itemIDs(got), want)
		}
		var gotAt []domain.Item
		must(t, "read snapshot", h.db.Read(ctx, func(_ context.Context, sn store.Snapshot) error {
			var err error
			gotAt, err = h.svc.ClaimableAt(sn, b, at)
			return err
		}))
		if !reflect.DeepEqual(itemSnapshots(gotAt), itemSnapshots(got)) {
			t.Fatalf("ClaimableAt(%s, %s) = %+v, want parity with Claimable %+v", b, at, itemSnapshots(gotAt), itemSnapshots(got))
		}
	}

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
		checkParity(kernel.BranchID(c.b), c.at, c.want)
	}

	must(t, "claim", h.tx(func(r app.Repos) error {
		_, err := app.ClaimIn(ctx, r, "b1", "run-1", domain.RoundBoundary)
		return err
	}))
	checkParity("b1", domain.Admission, []domain.ItemID{queued.ID()})
	checkParity("b1", domain.RoundBoundary, []domain.ItemID{})
}

// testClaimableAtSharedSnapshot checks that ClaimableAt and PendingAt reuse a
// caller-supplied store.Snapshot alongside NoticeStatesAt, honor ClaimBatch
// ordering identically to Claimable, and see in-flight writes when passed a Tx.
func testClaimableAtSharedSnapshot(t *testing.T, h *harness) {
	ctx := context.Background()
	var wantBatch []domain.ItemID
	for i := range domain.ClaimBatch + 3 {
		it, _ := h.enqueue(taskNotice("o1", "b1", fmt.Sprintf("exec-%02d", i)))
		if i < domain.ClaimBatch {
			wantBatch = append(wantBatch, it.ID())
		}
	}

	// Shared db.Read snapshot serves PendingAt, ClaimableAt, and NoticeStatesAt together.
	var (
		pendingAt   []domain.Item
		claimableAt []domain.Item
		notices     []app.NoticeState
	)
	must(t, "shared read", h.db.Read(ctx, func(_ context.Context, sn store.Snapshot) error {
		var err error
		if pendingAt, err = h.st.PendingAt(sn, "b1"); err != nil {
			return err
		}
		if claimableAt, err = h.svc.ClaimableAt(sn, "b1", domain.RoundBoundary); err != nil {
			return err
		}
		notices, err = h.svc.NoticeStatesAt(sn, "o1", []kernel.BranchID{"b1"}, nil)
		return err
	}))

	pending, err := h.st.Pending(ctx, "b1")
	must(t, "pending", err)
	if !reflect.DeepEqual(itemSnapshots(pendingAt), itemSnapshots(pending)) {
		t.Fatalf("PendingAt != Pending: %d vs %d", len(pendingAt), len(pending))
	}
	claimable, err := h.svc.Claimable(ctx, "b1", domain.RoundBoundary)
	must(t, "claimable", err)
	if !slices.Equal(itemIDs(claimableAt), wantBatch) || !reflect.DeepEqual(itemSnapshots(claimableAt), itemSnapshots(claimable)) {
		t.Fatalf("ClaimableAt = %v, want %v (parity with Claimable %v)", itemIDs(claimableAt), wantBatch, itemIDs(claimable))
	}
	if len(notices) != 1 || notices[0].Branch != "b1" || !notices[0].Pending {
		t.Fatalf("NoticeStatesAt on shared snapshot = %+v", notices)
	}

	// A store.Tx embeds store.Snapshot, so ClaimableAt observes writes made in that Tx.
	must(t, "tx snapshot", h.db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		r := h.st.Bind(tx, &txFacts{})
		it, _, err := app.EnqueueIn(ctx, r, h.clock.now, taskNotice("o1", "b-tx", "exec-tx"))
		if err != nil {
			return err
		}
		inTx, err := h.svc.ClaimableAt(tx, "b-tx", domain.RoundBoundary)
		if err != nil {
			return err
		}
		if !slices.Equal(itemIDs(inTx), []domain.ItemID{it.ID()}) {
			return fmt.Errorf("ClaimableAt(tx) = %v, want [%s]", itemIDs(inTx), it.ID())
		}
		return nil
	}))
}

// wakeable is what a wake asks: whether b has a pending item.
func (h *harness) wakeable(b kernel.BranchID) (bool, error) {
	items, err := h.svc.Pending(context.Background(), b)
	return len(items) > 0, err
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
	if items, err := h.svc.Pending(ctx, "b1"); err != nil || len(items) != 0 {
		t.Fatalf("Pending after ClaimIn = %v, %v", items, err)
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
	items, err := h.svc.Pending(ctx, "b1")
	var seq domain.Seq
	var cfg []byte
	for _, it := range items {
		seq = max(seq, it.Seq())
		if cfg == nil && it.Kind() == domain.Turn && len(it.Config()) > 0 {
			cfg = it.Config()
		}
	}
	if err != nil || seq != n.Seq() || string(cfg) != `{"model":"q1"}` {
		t.Fatalf("Pending = %d %s, %v; want the notice's seq %d and the earliest receipt's config", seq, cfg, err, n.Seq())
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

// testUnclaimedByKey: an item queued under a key waits until a run claims
// it or it is withdrawn; another owner's key, or none, never waits.
func testUnclaimedByKey(t *testing.T, h *harness) {
	ctx := context.Background()
	unclaimed := func(owner, key string) bool {
		t.Helper()
		ok, err := h.svc.Unclaimed(ctx, kernel.OwnerID(owner), domain.IdempotencyKey(key))
		must(t, "unclaimed", err)
		return ok
	}
	h.enqueue(taskNotice("o1", "b1", "n1"))
	gone, _ := h.enqueue(taskNotice("o1", "b1", "n2"))
	if !unclaimed("o1", "n1") || !unclaimed("o1", "n2") {
		t.Fatal("a queued notice does not wait")
	}
	if unclaimed("o2", "n1") || unclaimed("o1", "none") {
		t.Fatal("another owner's key, or a key never queued, waits")
	}
	must(t, "withdraw", app.NewWithdrawItem(h.atomic()).Do(ctx, principal("o1"), gone.ID()))
	if unclaimed("o1", "n2") {
		t.Fatal("a withdrawn notice still waits")
	}
	must(t, "claim", h.tx(func(r app.Repos) error {
		_, err := app.ClaimIn(ctx, r, "b1", "run-1", domain.RoundBoundary)
		return err
	}))
	if unclaimed("o1", "n1") {
		t.Fatal("a claimed notice still waits")
	}
}

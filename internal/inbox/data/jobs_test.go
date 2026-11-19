package data_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// Put keeps a lease written by a newer report of the same client; seq 0
// always applies, and each client has its own row.
func testPresenceSeqGuard(t *testing.T, h *harness) {
	ctx := context.Background()
	k := domain.PresenceKey{Owner: "o1", RootRun: "r1"}
	put := func(l domain.Lease) {
		t.Helper()
		must(t, "put", h.tx(func(r app.Repos) error { return r.Presence.Put(ctx, k, l) }))
	}
	get := func() domain.Presence {
		t.Helper()
		var p domain.Presence
		must(t, "get", h.tx(func(r app.Repos) error {
			var err error
			p, err = r.Presence.Get(ctx, "o1", "r1")
			return err
		}))
		return p
	}
	if p := get(); !p.WatchedUntil().IsZero() || p.Key() != k {
		t.Fatalf("absent presence = %+v", p)
	}
	put(domain.Lease{Client: "a", Seq: 5, Until: t0.Add(30 * time.Second)})
	put(domain.Lease{Client: "a", Seq: 4, Until: t0})
	put(domain.Lease{Client: "b", Seq: 1, Until: t0.Add(10 * time.Second)})
	if l := get().Lease("a"); l.Seq != 5 || !l.Until.Equal(t0.Add(30*time.Second)) {
		t.Fatalf("older seq overwrote: %+v", l)
	}
	put(domain.Lease{Client: "a", Seq: 0, Until: t0})
	p := get()
	if !p.Lease("a").Until.Equal(t0) || !p.WatchedUntil().Equal(t0.Add(10*time.Second)) {
		t.Fatalf("seq 0 or client b: %+v %+v", p.Lease("a"), p.Lease("b"))
	}
}

func testForgetBranches(t *testing.T, h *harness) {
	ctx := context.Background()
	gone, _ := h.enqueue(turn("o1", "b1", "k1"))
	kept, _ := h.enqueue(turn("o1", "b2", "k2"))
	root := h.ask(spec("o1", "b1", "r1", "c1"))
	child := spec("o1", "b1-child", "r2", "c1")
	child.RootBranch, child.RootRun = "b1", "r1"
	sub := h.ask(child)
	other := h.ask(spec("o1", "b2", "r3", "c1"))
	must(t, "forget", h.tx(func(r app.Repos) error {
		return app.ForgetBranches(ctx, r, []kernel.BranchID{"b1", "b9"})
	}))
	must(t, "forget none", h.tx(func(r app.Repos) error { return app.ForgetBranches(ctx, r, nil) }))
	must(t, "check", h.tx(func(r app.Repos) error {
		if _, _, err := r.Items.Get(ctx, gone.ID()); !errors.Is(err, app.ErrNotFound) {
			t.Errorf("item on b1: %v", err)
		}
		if _, _, err := r.Items.Get(ctx, kept.ID()); err != nil {
			t.Errorf("item on b2: %v", err)
		}
		for _, id := range []domain.QuestionID{root.ID(), sub.ID()} {
			if _, _, err := r.Questions.Get(ctx, id); !errors.Is(err, app.ErrNotFound) {
				t.Errorf("question %s under b1: %v", id, err)
			}
		}
		_, _, err := r.Questions.Get(ctx, other.ID())
		return err
	}))
}

// Purge removes terminal items past retention and expired presence,
// never pending items; question rows are kept, whether one is pending is
// its question execution's state.
func testPurge(t *testing.T, h *harness) {
	ctx := context.Background()
	pendingItem, _ := h.enqueue(turn("o1", "b1", "k1"))
	done, _ := h.enqueue(turn("o1", "b1", "k2"))
	must(t, "withdraw", app.NewWithdrawItem(h.atomic()).Do(ctx, principal("o1"), done.ID()))
	asked := h.ask(spec("o1", "b1", "r1", "c1"))
	must(t, "presence", h.tx(func(r app.Repos) error {
		return r.Presence.Put(ctx, domain.PresenceKey{Owner: "o1", RootRun: "r1"}, domain.Lease{Client: "tab", Until: t0})
	}))
	purge := app.NewPurge(h.atomic(), h.clock)
	h.clock.now = time.Now().Add(-time.Hour)
	must(t, "purge within retention", purge.Do(ctx, app.DefaultRetention))
	must(t, "check fresh", h.tx(func(r app.Repos) error {
		_, _, err := r.Items.Get(ctx, done.ID())
		return err
	}))
	h.clock.now = time.Now().Add(app.DefaultRetention + time.Hour)
	must(t, "purge", purge.Do(ctx, app.DefaultRetention))
	must(t, "check", h.tx(func(r app.Repos) error {
		if _, _, err := r.Items.Get(ctx, done.ID()); !errors.Is(err, app.ErrNotFound) {
			t.Errorf("withdrawn item kept: %v", err)
		}
		if p, _ := r.Presence.Get(ctx, "o1", "r1"); !p.WatchedUntil().IsZero() {
			t.Errorf("expired presence kept: %v", p.WatchedUntil())
		}
		if _, _, err := r.Items.Get(ctx, pendingItem.ID()); err != nil {
			t.Errorf("pending item: %v", err)
		}
		_, _, err := r.Questions.Get(ctx, asked.ID())
		return err
	}))
}

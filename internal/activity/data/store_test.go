package data_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/activity/app"
	activitydata "github.com/mochyai/mochy/internal/activity/data"
	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

var t0 = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

var alice = kernel.Principal{Owner: "alice"}

// harness is the projection over a real store: changes go through Apply
// in one Tx each, as a writer's Tx runs it last.
type harness struct {
	t   *testing.T
	db  store.DB
	s   *activitydata.Store
	no  int64
	seq map[kernel.BranchID]kernel.Seq
}

func engines(t *testing.T, fn func(t *testing.T, h *harness), opts ...matrix.Option) {
	matrix.Run(t, []store.Migrations{activitydata.Migrations()}, func(t *testing.T, db store.DB) {
		fn(t, &harness{t: t, db: db, s: activitydata.New(db), seq: map[kernel.BranchID]kernel.Seq{}})
	}, opts...)
}

func (h *harness) project(fs ...domain.Fact) {
	h.t.Helper()
	h.projectCtx(h.t.Context(), fs...)
}

// projectCtx is project under ctx, which a test marks to watch the Tx.
func (h *harness) projectCtx(ctx context.Context, fs ...domain.Fact) {
	h.t.Helper()
	p := app.NewApply()
	err := h.db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return p.Do(ctx, h.s.Bind(tx), fs)
	})
	if err != nil {
		h.t.Fatalf("project: %v", err)
	}
}

func (h *harness) fork(b, parent kernel.BranchID, at kernel.Seq, atNo int64) {
	f := domain.BranchForked{Branch: b, Owner: "alice", Tree: "t", Parent: parent, AtNo: atNo, Origin: domain.OriginUser, At: t0}
	if parent != "" {
		f.ForkAt = wire.NodeRef{Branch: parent, Seq: at}
	}
	h.project(f)
}

// say appends one visible node; it returns the node's seq.
func (h *harness) say(b kernel.BranchID, role, text string, who *domain.Responder) kernel.Seq {
	h.no++
	h.seq[b]++
	h.project(domain.MessageCommitted{Branch: b, Head: h.seq[b], At: t0.Add(time.Duration(h.no) * time.Second),
		Nodes: []wire.CommittedNode{{No: h.no, Role: wire.Role(role), Visible: true, Preview: text, Responder: published(who)}}})
	return h.seq[b]
}

func (h *harness) snapshot() *domain.Snapshot {
	h.t.Helper()
	res, err := app.NewGetList(h.s).Do(h.t.Context(), alice)
	if err != nil {
		h.t.Fatal(err)
	}
	return &res
}

func (h *harness) items() map[kernel.BranchID]domain.ListItem {
	h.t.Helper()
	out := map[kernel.BranchID]domain.ListItem{}
	for _, tr := range h.snapshot().Trees {
		for _, it := range tr.Items {
			out[it.Branch] = it
		}
	}
	return out
}

func (h *harness) want(bs ...kernel.BranchID) {
	h.t.Helper()
	var got []kernel.BranchID
	for b := range h.items() {
		got = append(got, b)
	}
	slices.Sort(got)
	slices.Sort(bs)
	if !slices.Equal(got, bs) {
		h.t.Fatalf("entries = %v, want %v", got, bs)
	}
}

// branchTree is the old fixture (main u1 a1 u2 a2; edit from a1; retry
// from u2) with responders on the replies.
func (h *harness) branchTree() {
	h.fork("main", "", 0, 0)
	h.say("main", "user", "u1", nil)
	h.say("main", "assistant", "a1", chat("model-a"))
	h.say("main", "user", "u2", nil)
	h.say("main", "assistant", "a2", chat("model-b"))
	h.fork("edit", "main", 2, 2)
	h.say("edit", "user", "u2'", nil)
	h.say("edit", "assistant", "a2'", &domain.Responder{Mode: domain.ModeAgent, Model: "model-x", Agent: "writer"})
	h.fork("retry", "main", 3, 3)
	h.say("retry", "assistant", "a2''", chat("model-c"))
}

// realClock is the wall clock; data tests may not import kernel/wallclock.
type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

func (realClock) NewTimer(d time.Duration) kernel.Timer { return timer{time.NewTimer(d)} }

type timer struct{ t *time.Timer }

func (t timer) C() <-chan time.Time { return t.t.C }
func (t timer) Stop() bool          { return t.t.Stop() }

func chat(m string) *domain.Responder { return &domain.Responder{Mode: "chat", Model: m} }

// published is r as conversation publishes it on a committed node.
func published(r *domain.Responder) *wire.Responder {
	if r == nil {
		return nil
	}
	return &wire.Responder{Agent: r.Agent, Mode: r.Mode, Model: r.Model, Upstream: r.Upstream}
}

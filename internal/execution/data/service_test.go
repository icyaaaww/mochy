package data_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

var owner = kernel.Principal{Owner: "o1"}

// follow reads id from cur to the Seal and returns the items.
func follow(t *testing.T, e *env, id kernel.ExecID, cur kernel.Cursor) []app.FollowItem {
	t.Helper()
	ctx, cancel := context.WithTimeout(bg, 5*time.Second)
	defer cancel()
	var out []app.FollowItem
	for it, err := range e.svc.Follow(ctx, owner, id, cur) {
		must(t, "follow", err)
		out = append(out, it)
	}
	return out
}

func kinds(items []app.FollowItem) []domain.ChunkKind {
	var ks []domain.ChunkKind
	for _, it := range items {
		if it.Chunk != nil {
			ks = append(ks, it.Chunk.Kind)
		}
	}
	return ks
}

func payloads(ps ...string) [][]byte {
	out := make([][]byte, len(ps))
	for i, p := range ps {
		out[i] = []byte(p)
	}
	return out
}

// startRun starts a root run with a work item and takes its writer key,
// as the work claim would.
func startRun(t *testing.T, e *env) (kernel.ExecID, kernel.LeaseRef) {
	t.Helper()
	id, _ := startRoot(t, e, domain.KindRun, workdomain.ItemID(newID("w")))
	x, _ := get(t, e, id)
	var l kernel.LeaseRef
	must(t, "claim", do(t, e, func(u app.Unit) error {
		var err error
		l, err = e.hold(t, x.FenceKey(), u)
		return err
	}))
	return id, l
}

func testServiceToolLifecycle(t *testing.T, e *env) {
	id, lease := startRoot(t, e, domain.KindTool, "")
	a, err := e.svc.OpenAttempt(bg, id, *lease, 0, false, nil)
	must(t, "open", err)
	must(t, "emit", e.svc.Emit(a, 1, payloads("a", "b")))
	must(t, "flush", e.st.Batcher().Flush(bg))
	must(t, "emit 2", e.svc.Emit(a, 1, payloads("c")))
	must(t, "end", e.svc.End(bg, a, domain.Outcome{Status: domain.Completed}, domain.ResultRef{}))
	items := follow(t, e, id, kernel.Cursor{})
	want := []domain.ChunkKind{domain.ChunkGenStart, domain.ChunkData, domain.ChunkData, domain.ChunkData, domain.ChunkSeal}
	if got := kinds(items); len(got) != len(want) {
		t.Fatalf("follow kinds %v, want %v", got, want)
	}
	if !items[0].Reset || string(items[3].Chunk.Payload) != "c" {
		t.Fatalf("follow: %+v", items)
	}
	// A reader resuming after the second chunk gets exactly the rest.
	rest := follow(t, e, id, kernel.Cursor{Gen: lease.Gen, Offset: 2})
	if len(rest) != 3 || rest[0].Chunk.Seq != 3 {
		t.Fatalf("resume from 2: %+v", rest)
	}
	err = do(t, e, func(u app.Unit) error {
		_, err := e.svc.AcquireDriverIn(bg, u, id)
		return err
	})
	wantErr(t, "driver of an ended execution", err, domain.ErrAlreadyEnded)
}

func testServiceHandover(t *testing.T, e *env) {
	root, rl := startRun(t, e)
	ra, err := e.svc.OpenAttempt(bg, root, rl, 1, false, nil)
	must(t, "open root", err)
	rx, _ := get(t, e, root)
	child := newID("tool")
	_, cl, err := e.svc.Start(bg, app.StartCmd{ID: child, Kind: domain.KindTool, Parent: root, Delivery: domain.Foreground,
		Owner: "o1", Branch: rx.Placement().Branch, RootRun: rx.Placement().RootRun})
	must(t, "start child", err)
	ca, err := e.svc.OpenAttempt(bg, child, *cl, 0, false, ra)
	must(t, "open child", err)
	must(t, "child emit", e.svc.Emit(ca, 1, payloads("out")))
	item := workdomain.ItemID(newID("cont"))
	must(t, "background", e.svc.SetDelivery(bg, app.SetDeliveryCmd{ID: child, D: domain.Background, Item: item, Attempt: ca, Handle: []byte("h")}))
	if n := tail(t, e, child); n != 2 {
		t.Fatalf("handover did not write the queued chunk: tail %d", n)
	}
	select {
	case <-ca.Done():
	case <-time.After(time.Second):
		t.Fatal("old attempt still open after handover")
	}
	err = appendChunks(t, e, child, 2, *cl, data(3, cl.Gen, 1, "late"))
	wantErr(t, "old lease after handover", err, store.ErrLeaseLost)
	var next kernel.LeaseRef
	must(t, "continuation claim", do(t, e, func(u app.Unit) error {
		var err error
		next, err = e.hold(t, kernel.ExecFenceKey(child), u)
		return err
	}))
	cont, err := e.svc.OpenAttempt(bg, child, next, 0, false, nil)
	must(t, "continuation", err)
	if h := cont.Head(); h.Gen != cl.Gen+1 || h.Round != 2 {
		t.Fatalf("continuation head %+v", h)
	}
	st, err := e.svc.ReadResult(bg, child)
	must(t, "result", err)
	if st.Delivery != domain.Background || string(st.Handle) != "h" {
		t.Fatalf("settlement %+v", st)
	}
}

func testServiceRollbackResume(t *testing.T, e *env) {
	id, l := startRun(t, e)
	a, err := e.svc.OpenAttempt(bg, id, l, 1, false, nil)
	must(t, "open", err)
	must(t, "emit", e.svc.Emit(a, 1, payloads("a", "b")))
	err = e.db.InTx(bg, func(_ context.Context, tx store.Tx) error {
		if err := e.svc.CutRoundIn(bg, e.st.Bind(tx), a); err != nil {
			return err
		}
		return errRollback
	})
	wantErr(t, "composite Tx", err, errRollback)
	must(t, "emit after rollback", e.svc.Emit(a, 1, payloads("c")))
	must(t, "flush", e.st.Batcher().Flush(bg))
	must(t, "end", e.svc.End(bg, a, domain.Outcome{Status: domain.Completed}, domain.ResultRef{}))
	var got []string
	for _, it := range follow(t, e, id, kernel.Cursor{}) {
		if it.Chunk.Kind == domain.ChunkData {
			got = append(got, string(it.Chunk.Payload))
		}
	}
	if len(got) != 3 || got[0] != "a" || got[1] != "b" || got[2] != "c" {
		t.Fatalf("data after rollback: %v", got)
	}
}

var errRollback = errors.New("rollback")

// testServiceCancelVsStart: a cancel racing the start of the same root is
// never lost, whichever wins the early_stops row.
func testServiceCancelVsStart(t *testing.T, e *env) {
	for range 10 {
		id := newID("race")
		var wg sync.WaitGroup
		var cerr, serr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, cerr = e.svc.Cancel(bg, app.CancelCmd{Owner: "o1", ID: id, Reason: domain.UserStop})
		}()
		go func() {
			defer wg.Done()
			_, _, serr = e.svc.Start(bg, app.StartCmd{ID: id, Kind: domain.KindRun, Delivery: domain.Foreground,
				Work: workdomain.ItemID(newID("w")), Owner: "o1", Branch: "b-" + kernel.BranchID(id), RootRun: kernel.RunID(id)})
		}()
		wg.Wait()
		must(t, "cancel", cerr)
		must(t, "start", serr)
		if x, _ := get(t, e, id); x.State() != domain.StateStopping {
			t.Fatalf("%s: state %s after cancel and start", id, x.State())
		}
	}
}

func testServiceCrossOwner(t *testing.T, e *env) {
	id, _ := startRoot(t, e, domain.KindTool, "")
	other := kernel.Principal{Owner: "o2"}
	_, err := e.svc.GetStatus(bg, other, id)
	wantErr(t, "status", err, app.ErrNotFound)
	_, err = e.svc.Lineage(bg, other, id)
	wantErr(t, "lineage", err, app.ErrNotFound)
	_, err = e.svc.Cancel(bg, app.CancelCmd{Owner: "o2", ID: id, Reason: domain.UserStop})
	wantErr(t, "cancel", err, app.ErrNotFound)
	for _, err := range e.svc.Follow(bg, other, id, kernel.Cursor{}) {
		wantErr(t, "follow", err, app.ErrNotFound)
	}
	if x, _ := get(t, e, id); x.State() != domain.StateLive {
		t.Fatalf("another owner's cancel changed the state to %s", x.State())
	}
}

// testServiceRoundVoid: a takeover that restarts round 1 voids the old
// gen's round-1 output, and a round below the current one is refused.
func testServiceRoundVoid(t *testing.T, e *env) {
	id, l := startRun(t, e)
	a, err := e.svc.OpenAttempt(bg, id, l, 1, false, nil)
	must(t, "open", err)
	must(t, "emit", e.svc.Emit(a, 1, payloads("old")))
	must(t, "flush", e.st.Batcher().Flush(bg))
	must(t, "round 2", e.svc.Emit(a, 2, payloads("r2")))
	wantErr(t, "round regress", e.svc.Emit(a, 1, payloads("x")), domain.ErrRoundRegress)
	next := takeover(t, e, l)
	b, err := e.svc.OpenAttempt(bg, id, next, 1, false, nil)
	must(t, "takeover attempt", err)
	h := b.Head()
	if h.Gen != next.Gen || h.Round != 1 || h.Tail != 3 {
		t.Fatalf("takeover head %+v", h)
	}
	must(t, "new output", e.svc.Emit(b, 1, payloads("new")))
	must(t, "end", e.svc.End(bg, b, domain.Outcome{Status: domain.Completed}, domain.ResultRef{}))
	items := follow(t, e, id, kernel.Cursor{Gen: l.Gen, Offset: 2})
	if len(items) == 0 || !items[0].Reset || items[0].Round != 1 || items[0].Chunk.Gen != next.Gen {
		t.Fatalf("reader of the old gen: %+v", items)
	}
}

package data_test

import (
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execution/app"
	executiondata "github.com/mochyai/mochy/internal/execution/data"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// TestBackgroundToolLifecycle (03-context-10 SetDelivery's five steps and
// Purge): a foreground tool is handed to the background, another process
// claims its continuation at the next gen and ends it, the result is
// claimed for the inbox, and past the retention the stream is gone while
// the result still answers.
func TestBackgroundToolLifecycle(t *testing.T) {
	t.Parallel()
	matrix.Reopen(t, []store.Migrations{executiondata.Migrations()}, "", func(t *testing.T, open func(*testing.T) store.DB) {
		dbA := open(t)
		if dbA.Engine() != store.EnginePG {
			t.Skip("PG only: the continuation is claimed on another process")
		}
		a, b := newEnv(t, dbA), newEnv(t, open(t))

		root, rl := startRun(t, a)
		ra, err := a.svc.OpenAttempt(bg, root, rl, 1, false, nil)
		must(t, "open root", err)
		rx, _ := get(t, a, root)
		child := newID("tool")
		_, cl, err := a.svc.Start(bg, app.StartCmd{ID: child, Kind: domain.KindTool, Parent: root, Delivery: domain.Foreground,
			Owner: "o1", Branch: rx.Placement().Branch, RootRun: rx.Placement().RootRun})
		must(t, "start child", err)
		ca, err := a.svc.OpenAttempt(bg, child, *cl, 0, false, ra)
		must(t, "open child", err)
		must(t, "child emit", a.svc.Emit(ca, 1, payloads("out")))
		item := workdomain.ItemID(newID("cont"))
		must(t, "background", a.svc.SetDelivery(bg, app.SetDeliveryCmd{ID: child, D: domain.Background, Item: item, Attempt: ca, Handle: []byte("h")}))

		// The continuation item's claim Acquires the exec key at gen+1 on
		// the other process, and runs the tool to its end there.
		var next kernel.LeaseRef
		must(t, "continuation claim", do(t, b, func(u app.Unit) error {
			var err error
			next, err = b.hold(t, kernel.ExecFenceKey(child), u)
			return err
		}))
		cont, err := b.svc.OpenAttempt(bg, child, next, 0, false, nil)
		must(t, "continuation", err)
		if h := cont.Head(); h.Gen != cl.Gen+1 || h.Round != 2 {
			t.Fatalf("continuation head %+v, want gen %d round 2", h, cl.Gen+1)
		}
		must(t, "emit", b.svc.Emit(cont, cont.Head().Round, payloads("bg")))
		must(t, "end", b.svc.End(bg, cont, domain.Outcome{Status: domain.Completed}, domain.ResultRef{Inline: []byte("done")}))
		// The continuation item's own End is what releases the exec key in
		// production; without it the held key blocks the purge.
		must(t, "release the continuation's key", do(t, b, func(u app.Unit) error {
			return b.db.Leases().Release(u.Tx(), next)
		}))
		must(t, "claim delivery", b.svc.ClaimDelivery(bg, child, domain.ToInbox))

		st, err := b.svc.ReadResult(bg, child)
		must(t, "result", err)
		if st.Ended == nil || !st.Delivered || string(st.Result.Inline) != "done" || string(st.Handle) != "h" {
			t.Fatalf("settlement %+v, want delivered with the result and handle", st)
		}
		// Before the retention, a reader with the old cursor still gets the
		// whole stream: the hand-over's new gen starts the continuation's
		// stream with a reset, then its chunk and the seal.
		before := follow(t, b, child, kernel.Cursor{})
		want := []domain.ChunkKind{domain.ChunkGenStart, domain.ChunkData, domain.ChunkGenStart, domain.ChunkData, domain.ChunkSeal}
		if got := kinds(before); len(got) != len(want) {
			t.Fatalf("stream before the purge %v, want %v", got, want)
		}
		if !before[2].Reset || before[2].Chunk.Gen != cl.Gen+1 {
			t.Fatalf("the continuation's gen start %+v, want a reset to gen %d", before[2], cl.Gen+1)
		}

		// Past the retention the stream is purged; the result still answers
		// and a reconnect with the old cursor finds nothing.
		purge(t, b, t0.Add(domain.StreamTTL+time.Second))
		if n := chunkCount(t, b, child); n != 0 {
			t.Fatalf("%d chunks left after the purge", n)
		}
		st, err = b.svc.ReadResult(bg, child)
		must(t, "result after purge", err)
		if st.Ended == nil || string(st.Result.Inline) != "done" {
			t.Fatalf("result after the purge %+v", st)
		}
		for _, err := range b.svc.Follow(bg, owner, child, kernel.Cursor{Gen: cl.Gen, Offset: 2}) {
			wantErr(t, "reconnect after purge", err, app.ErrNotFound)
			break
		}
	})
}

package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	loopapp "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/testkit"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// progressAt is a progress value of the call's stream and the stream
// generation that holds it.
type progressAt struct {
	Gen  int64
	Done int
}

// progressOf lists the tool_progress values durable in exec's stream, in
// order.
func progressOf(t *testing.T, d fx, exec kernel.ExecID) []progressAt {
	t.Helper()
	var cs []execdomain.Chunk
	err := d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		cs, err = d.ExecStore.Bind(tx).Stream().ReadRange(ctx, exec, 1, 100)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var out []progressAt
	for _, c := range cs {
		var ev runevent.Event
		if c.Kind != execdomain.ChunkData || json.Unmarshal(c.Payload, &ev) != nil || ev.Name != execapp.ProgressEvent {
			continue
		}
		var p tool.Progress
		if err := json.Unmarshal(ev.Value, &p); err != nil {
			t.Fatal(err)
		}
		out = append(out, progressAt{Gen: c.Gen, Done: p.Done})
	}
	return out
}

// A call that moves to the background goes on in a stream generation of
// its own: progress it reported while it ran in the foreground stays in the
// generation it was reported in, the foreground attempt's emitter reports
// no more once the call moved, and the progress of the background
// continuation lands in the new generation, after it. The call runs once
// and its result is delivered once.
func TestMovedCallProgressOnlyInNewGeneration(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, d fx) {
		w, _ := claimed(t, d, "1", time.Minute)
		rs := adopted(t, d, &w, 1)
		r := &rs[0]
		streams := execapp.NewToolExecs(d.Exec)
		foreground := streams.Emitter(r.ExecLease, r.Exec)
		if err := foreground.Progress(r.Exec, tool.Progress{Done: 1, Total: 3}); err != nil {
			t.Fatalf("progress of the foreground call: %v", err)
		}

		r.Effect, r.Node = loopapp.EffectBackground, result(w, *r, "running in background", false)
		r.Deferred = &tool.Deferred{Kind: tool.DeferBackground, Exec: r.Exec, Pos: r.Key.Pos(), Handle: []byte("h1")}
		if _, err := writes(d).RecordResults(ctx, w, rs); err != nil {
			t.Fatal(err)
		}
		if err := foreground.Progress(r.Exec, tool.Progress{Done: 2, Total: 3}); !errors.Is(err, execdomain.ErrNoGenStart) {
			t.Fatalf("progress of the foreground attempt after the move: %v, want %v", err, execdomain.ErrNoGenStart)
		}

		it, _, err := d.Work.Get(ctx, workapp.RefKey(toolsapp.KindAwait, workdomain.DedupeKey(r.Exec)))
		if err != nil {
			t.Fatal(err)
		}
		s, _ := kinds(toolsapp.KindAwait)
		in, err := acquireItem(t, d.DB, d.Work, it, time.Now(), s)
		if err != nil {
			t.Fatal(err)
		}
		runs := 0
		await := func(_ context.Context, _ toolrt.AwaitScope, _ tool.Deferred, emit toolrt.Emitter) (toolrt.Outcome, error) {
			runs++
			if err := emit.Progress(r.Exec, tool.Progress{Done: 3, Total: 3}); err != nil {
				return toolrt.Outcome{}, err
			}
			return returns("finished", false)(ctx, toolrt.AwaitScope{}, tool.Deferred{}, nil)
		}
		if err := awaitJob(d.Stores, streams, await, d.Exec).Run(ctx, awaitPayloadOf(w, r.Exec), in.Lease, nil); err != nil {
			t.Fatal(err)
		}

		var got []progressAt
		testkit.Eventually(t, "the progress of both generations durable", 10*time.Second, func() bool {
			got = progressOf(t, d, r.Exec)
			return len(got) >= 2
		})
		if len(got) != 2 || got[0].Done != 1 || got[1].Done != 3 || got[1].Gen <= got[0].Gen {
			t.Fatalf("progress %+v, want done 1 in the foreground generation and done 3 in a later one", got)
		}
		if runs != 1 {
			t.Fatalf("the background call ran %d times, want once", runs)
		}
		if ns := notices(t, d, w.Branch); len(ns) != 1 || ns[0].Content().Text != "finished" {
			t.Fatalf("notices %+v, want the result once", ns)
		}
	})
}

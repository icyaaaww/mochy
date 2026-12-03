//go:build darwin || linux

package wiretest

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	executiondata "github.com/mochyai/mochy/internal/execution/data"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/host/wire"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/toolrt"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdata "github.com/mochyai/mochy/internal/work/data"
)

// TestBackgroundExecsShellOutput: a real background exec_command's
// stdout reaches the background attempt's stream (AwaitCall writes it
// there, where the client reads it live), while a foreground attempt's
// emitter drops output, since that call's result carries it.
func TestBackgroundExecsShellOutput(t *testing.T) {
	t.Parallel()
	matrix.Run(t, wire.Migrations(), func(t *testing.T, db store.DB) {
		ctx := t.Context()
		es, err := executiondata.New(db, executiondata.BatchOptions{})
		if err != nil {
			t.Fatal(err)
		}
		clock := wallclock.Clock{}
		queue := workapp.NewQueue(workdata.New(db, workdata.Options{}), clock)
		exec, err := execapp.New(execapp.Deps{Tx: db, Bind: es.Bind, Leases: db.Leases(), Holds: db.Process(), Batcher: es.Batcher(), Tail: es, Hints: db.Hints(), Work: queue, Clock: clock, Runs: es.Runs()})
		if err != nil {
			t.Fatal(err)
		}
		batchDone := make(chan struct{})
		batchCtx, cancelBatch := context.WithCancel(ctx)
		go func() { defer close(batchDone); es.Batcher().Run(batchCtx) }()
		defer func() { cancelBatch(); <-batchDone }()
		_, lease, err := exec.Start(ctx, execapp.StartCmd{ID: "x-sh", Kind: execdomain.KindTool,
			Delivery: execdomain.Foreground, Owner: "o", Branch: "b", RootRun: "root"})
		if err != nil {
			t.Fatal(err)
		}
		te := execapp.NewToolExecs(exec)
		if _, err := exec.OpenToolStream(ctx, "x-sh", *lease); err != nil {
			t.Fatal(err)
		}
		if err := te.Emitter(*lease, "x-sh").Output("x-sh", []byte("foreground\n")); err != nil {
			t.Fatal(err)
		}
		rig := newShellRig(t)
		o, err := rig.cat.Execute(ctx, rig.shell("sleep 0.3; echo one; sleep 0.1; echo two", true))
		if err != nil || o.Deferred == nil {
			t.Fatalf("background start = %+v, %v", o, err)
		}
		em, err := te.OpenAttempt(ctx, "x-sh", *lease)
		if err != nil {
			t.Fatal(err)
		}
		sc := toolrt.AwaitScope{Owner: "o1", Run: "r1", RunExec: "x1", Exec: "x-sh"}
		if res, err := rig.cat.AwaitCall(ctx, sc, *o.Deferred, em); err != nil || res.IsError {
			t.Fatalf("AwaitCall = %+v, %v", res, err)
		}
		var got []byte
		fctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		for it, err := range exec.Follow(fctx, kernel.Principal{Owner: "o"}, "x-sh", kernel.Cursor{}) {
			if err != nil || string(got) == "one\ntwo\n" {
				break
			}
			if it.Chunk == nil || it.Chunk.Kind != execdomain.ChunkData {
				continue
			}
			var ev runevent.Event
			var s string
			if json.Unmarshal(it.Chunk.Payload, &ev) == nil && ev.Name == execapp.OutputEvent && json.Unmarshal(ev.Value, &s) == nil {
				got = append(got, s...)
			}
		}
		if string(got) != "one\ntwo\n" {
			t.Fatalf("stream output %q; want the shell's stdout", got)
		}
	})
}

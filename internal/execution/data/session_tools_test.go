package data_test

import (
	"context"
	"encoding/json"
	"github.com/mochyai/mochy/internal/store/storetest"
	"testing"

	"github.com/mochyai/mochy/internal/execution/app"
	executiondata "github.com/mochyai/mochy/internal/execution/data"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

func TestRunningToolSessionOutput(t *testing.T) {
	t.Parallel()
	var meter storetest.Meter
	matrix.Run(t, []store.Migrations{executiondata.Migrations()}, func(t *testing.T, db store.DB) {
		e := newEnv(t, db)
		root, lease := startRun(t, e)
		run, err := e.svc.OpenAttempt(bg, root, lease, 1, false, nil)
		must(t, "open run", err)
		rx, _ := get(t, e, root)
		b := rx.Placement().Branch
		id := newID("tool")
		_, cl, err := e.svc.Start(bg, app.StartCmd{ID: id, Kind: domain.KindTool, Parent: root, Delivery: domain.Foreground, Owner: owner.Owner, Branch: b, RootRun: rx.Placement().RootRun, Label: domain.Label{Tool: "exec_command", Call: "cmd"}})
		must(t, "start tool", err)
		a, err := e.svc.OpenAttempt(bg, id, *cl, 0, false, run)
		must(t, "open tool", err)
		// Use the emitter's encoding, including progress whose value names output.
		event, err := runevent.NewCustom(app.ProgressEvent, map[string]string{"name": app.OutputEvent})
		must(t, "construct progress", err)
		raw, err := json.Marshal(event)
		must(t, "encode progress", err)
		progress := make([][]byte, 48)
		for i := range progress {
			progress[i] = raw
		}
		must(t, "write progress", e.svc.Emit(a, 1, progress))
		must(t, "flush progress", e.st.Batcher().Flush(bg))
		before := meter.Counts()
		err = db.Read(meter.Watch(t.Context()), func(_ context.Context, sn store.Snapshot) error {
			ts, err := e.svc.RunningSessionTools(sn, owner.Owner, b, kernel.RunOf(root), true, 0)
			if err != nil {
				return err
			}
			if len(ts) != 1 || ts[0].Length == nil || *ts[0].Length != 0 || ts[0].Truncated {
				t.Errorf("progress produced output: %+v", ts)
			}
			return nil
		})
		must(t, "read progress", err)
		if got := meter.Counts().Sub(before); got.Rows > 4 {
			t.Errorf("transferred progress as output: %+v", got)
		}
		must(t, "write saved output", e.svc.Emit(a, 1, payloads(`{ "type" : "CUSTOM", "name":"tool_output","value":"你好世界" }`)))
		must(t, "flush", e.st.Batcher().Flush(bg))
		for _, outputs := range []bool{false, true} {
			err = db.Read(t.Context(), func(_ context.Context, sn store.Snapshot) error {
				ts, err := e.svc.RunningSessionTools(sn, owner.Owner, b, kernel.RunOf(root), outputs, 2)
				if err != nil {
					return err
				}
				if len(ts) != 1 || ts[0].Call != "cmd" || (outputs && (ts[0].Length == nil || *ts[0].Length != 4 || ts[0].Output != "你好")) || !outputs && ts[0].Length != nil {
					t.Fatalf("outputs %t: %+v", outputs, ts)
				}
				return nil
			})
			must(t, "read session", err)
		}
		// A prefix read does not transfer the tail just to count it.
		const tailChunks = 256
		texts := make([][]byte, tailChunks)
		for i := range texts {
			texts[i] = []byte(`{"type":"CUSTOM","name":"tool_output","value":"追加"}`)
		}
		must(t, "append tail", e.svc.Emit(a, 1, texts))
		must(t, "flush tail", e.st.Batcher().Flush(bg))
		for _, budget := range []int{0, 2} {
			before := meter.Counts()
			err = db.Read(meter.Watch(t.Context()), func(_ context.Context, sn store.Snapshot) error {
				ts, err := e.svc.RunningSessionTools(sn, owner.Owner, b, kernel.RunOf(root), true, budget)
				if err != nil {
					return err
				}
				if len(ts) != 1 || ts[0].Length != nil || !ts[0].Truncated || ts[0].Output != string([]rune("你好")[:budget]) {
					t.Fatalf("budget %d: %+v", budget, ts)
				}
				return nil
			})
			must(t, "read prefix", err)
			if got := meter.Counts().Sub(before); got.Rows > 4 {
				t.Fatalf("budget %d transferred the tail: %+v", budget, got)
			}
		}
	}, matrix.Wrap(meter.Wrap))
}

package data_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/execution/app"
	executiondata "github.com/mochyai/mochy/internal/execution/data"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest"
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

// RunningSessionTools redacts secrets BEFORE truncating to budget, including
// secrets split across two streaming chunks right across the truncation boundary.
func TestRunningToolSessionOutputRedactsBeforeTruncation(t *testing.T) {
	t.Parallel()
	matrix.Run(t, []store.Migrations{executiondata.Migrations()}, func(t *testing.T, db store.DB) {
		e := newEnv(t, db)
		root, lease := startRun(t, e)
		run, err := e.svc.OpenAttempt(bg, root, lease, 1, false, nil)
		must(t, "open run", err)
		rx, _ := get(t, e, root)
		b := rx.Placement().Branch
		id := newID("tool-redact")
		_, cl, err := e.svc.Start(bg, app.StartCmd{ID: id, Kind: domain.KindTool, Parent: root, Delivery: domain.Foreground, Owner: owner.Owner, Branch: b, RootRun: rx.Placement().RootRun, Label: domain.Label{Tool: "exec_command", Call: "cmd"}})
		must(t, "start tool", err)
		a, err := e.svc.OpenAttempt(bg, id, *cl, 0, false, run)
		must(t, "open tool", err)

		// Split a synthetic key across two chunks and read with budget=20 so naive
		// post-truncation redaction would leak the key prefix.
		p1 := `{"type":"CUSTOM","name":"tool_output","value":"prefix ` + "sk-" + `Ab3dEf6hIj9k"}`
		p2 := `{"type":"CUSTOM","name":"tool_output","value":"LmNoPqRsTuVwXyZ0123456 suffix"}`
		must(t, "write split secret", e.svc.Emit(a, 1, payloads(p1, p2)))
		must(t, "flush", e.st.Batcher().Flush(bg))
		err = db.Read(t.Context(), func(_ context.Context, sn store.Snapshot) error {
			ts, err := e.svc.RunningSessionTools(sn, owner.Owner, b, kernel.RunOf(root), true, 20)
			if err != nil {
				return err
			}
			if len(ts) != 1 {
				t.Fatalf("tools = %+v, want 1", ts)
			}
			if strings.Contains(ts[0].Output, "sk-Ab3d") || !strings.Contains(ts[0].Output, "[REDACTED") {
				t.Fatalf("RunningSessionTools leaked secret before truncation: %+v", ts[0])
			}
			return nil
		})
		must(t, "read redacted session tool", err)
	})
}

// Trailing progress records after a secret-shaped prefix chunk past budget must
// never loop infinitely in lookahead, and multi-byte Unicode secrets split
// across the budget boundary must be redacted before truncation.
func TestRunningToolSessionOutputTrailingProgressAndUnicodeSecret(t *testing.T) {
	t.Parallel()
	var meter storetest.Meter
	matrix.Run(t, []store.Migrations{executiondata.Migrations()}, func(t *testing.T, db store.DB) {
		e := newEnv(t, db)
		root, lease := startRun(t, e)
		run, err := e.svc.OpenAttempt(bg, root, lease, 1, false, nil)
		must(t, "open run", err)
		rx, _ := get(t, e, root)
		b := rx.Placement().Branch

		// Case 1: secret-prefix chunk over budget followed by 48 progress rows.
		id1 := newID("tool-progress")
		_, cl1, err := e.svc.Start(bg, app.StartCmd{ID: id1, Kind: domain.KindTool, Parent: root, Delivery: domain.Foreground, Owner: owner.Owner, Branch: b, RootRun: rx.Placement().RootRun, Label: domain.Label{Tool: "exec_command", Call: "c1"}})
		must(t, "start tool 1", err)
		a1, err := e.svc.OpenAttempt(bg, id1, *cl1, 0, false, run)
		must(t, "open tool 1", err)
		ev, err := runevent.NewCustom(app.ProgressEvent, map[string]string{"step": "1"})
		must(t, "progress event", err)
		progBytes, err := json.Marshal(ev)
		must(t, "marshal progress", err)
		batch := make([][]byte, 0, 49)
		batch = append(batch, []byte(`{"type":"CUSTOM","name":"tool_output","value":"prefix `+`sk-`+`Ab3dEf6hIj9k"}`))
		for range 48 {
			batch = append(batch, progBytes)
		}
		must(t, "emit case 1", e.svc.Emit(a1, 1, batch))

		// Case 2: Unicode password split across two chunks at budget=12.
		id2 := newID("tool-unicode")
		_, cl2, err := e.svc.Start(bg, app.StartCmd{ID: id2, Kind: domain.KindTool, Parent: root, Delivery: domain.Foreground, Owner: owner.Owner, Branch: b, RootRun: rx.Placement().RootRun, Label: domain.Label{Tool: "exec_command", Call: "c2"}})
		must(t, "start tool 2", err)
		a2, err := e.svc.OpenAttempt(bg, id2, *cl2, 0, false, run)
		must(t, "open tool 2", err)
		must(t, "emit case 2", e.svc.Emit(a2, 1, payloads(
			`{"type":"CUSTOM","name":"tool_output","value":"password=甲乙丙丁"}`,
			`{"type":"CUSTOM","name":"tool_output","value":"戊己庚辛 suffix"}`,
		)))
		must(t, "flush", e.st.Batcher().Flush(bg))

		before := meter.Counts()
		err = db.Read(meter.Watch(t.Context()), func(_ context.Context, sn store.Snapshot) error {
			ts, err := e.svc.RunningSessionTools(sn, owner.Owner, b, kernel.RunOf(root), true, 12)
			if err != nil {
				return err
			}
			if len(ts) != 2 {
				t.Fatalf("tools = %+v, want 2", ts)
			}
			if strings.Contains(ts[1].Output, "甲乙") || !strings.Contains(ts[1].Output, "[RE") {
				t.Fatalf("unicode secret leaked before truncation: %+v", ts[1])
			}
			return nil
		})
		must(t, "read session tools", err)
		if got := meter.Counts().Sub(before); got.Statements > 12 {
			t.Fatalf("lookahead spun on trailing progress rows: %+v", got)
		}
	}, matrix.Wrap(meter.Wrap))
}

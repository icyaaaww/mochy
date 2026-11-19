package data_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// t0 is the env clock: every execution here ends at t0.
var t0 = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

// endedTool starts a tool, emits ps and ends it completed with result.
func endedTool(t *testing.T, e *env, result string, ps ...string) kernel.ExecID {
	t.Helper()
	id, lease := startRoot(t, e, domain.KindTool, "")
	a, err := e.svc.OpenAttempt(bg, id, *lease, 0, false, nil)
	must(t, "open", err)
	must(t, "emit", e.svc.Emit(a, 1, payloads(ps...)))
	must(t, "end", e.svc.End(bg, a, domain.Outcome{Status: domain.Completed}, domain.ResultRef{Inline: []byte(result)}))
	return id
}

func chunkCount(t *testing.T, e *env, id kernel.ExecID) int {
	t.Helper()
	var cs []domain.Chunk
	must(t, "read", do(t, e, func(u app.Unit) error {
		var err error
		cs, err = u.Stream().ReadRange(bg, id, 1, 1000)
		return err
	}))
	return len(cs)
}

func purge(t *testing.T, e *env, at time.Time) {
	t.Helper()
	_, err := e.svc.PurgeEnded(bg, at, app.PurgeBatch)
	must(t, "purge", err)
}

// testPurgeEnded (old TestExecutionEventsArePurgedAfterRetention, EX14;
// memory-1#10): within domain.StreamTTL after the end a reconnect replays
// every event; past it one round drops the logs, the result stays readable and a
// reconnect is ErrNotFound. A live execution, and an ended one whose exec
// lease is still held, keep theirs.
func testPurgeEnded(t *testing.T, e *env) {
	done := endedTool(t, e, "done", "a", "b")
	held := endedTool(t, e, "held", "x")
	_, err := func() (kernel.LeaseRef, error) {
		var l kernel.LeaseRef
		err := do(t, e, func(u app.Unit) error {
			var err error
			l, err = e.hold(t, kernel.ExecFenceKey(held), u)
			return err
		})
		return l, err
	}()
	must(t, "hold the ended tool's lease", err)
	live, liveLease := startRoot(t, e, domain.KindTool, "")
	a, err := e.svc.OpenAttempt(bg, live, *liveLease, 0, false, nil)
	must(t, "open live", err)
	must(t, "emit live", e.svc.Emit(a, 1, payloads("l")))
	must(t, "flush live", e.st.Batcher().Flush(bg))

	purge(t, e, t0.Add(domain.StreamTTL-time.Second))
	if got := kinds(follow(t, e, done, kernel.Cursor{})); len(got) != 4 {
		t.Fatalf("reconnect within the stream TTL replayed %v", got)
	}
	purge(t, e, t0.Add(domain.StreamTTL+time.Second))
	if n := chunkCount(t, e, done); n != 0 {
		t.Fatalf("%d chunks left after the purge", n)
	}
	st, err := e.svc.ReadResult(bg, done)
	if err != nil || st.Ended == nil || string(st.Result.Inline) != "done" {
		t.Fatalf("ReadResult after purge = %+v, %v", st, err)
	}
	for _, err := range e.svc.Follow(bg, owner, done, kernel.Cursor{}) {
		wantErr(t, "reconnect after purge", err, app.ErrNotFound)
		break
	}
	if n := chunkCount(t, e, held); n == 0 {
		t.Fatal("purged an ended execution whose exec lease is held")
	}
	if n := chunkCount(t, e, live); n == 0 {
		t.Fatal("purged a live execution's stream")
	}
	purge(t, e, t0.Add(2*time.Minute)) // a later round finds nothing more of done
	if _, err := e.svc.GetStatus(bg, owner, done); err != nil {
		t.Fatalf("status after purge: %v", err)
	}
}

// ago is the DB-clock expression for d before now, in the column type of
// each engine.
func ago(e *env, d time.Duration) string {
	return query.Pick(e.db.Engine(), fmt.Sprintf("now() - interval '%d seconds'", int64(d.Seconds())),
		fmt.Sprintf("CAST(unixepoch('subsec') * 1000000 AS INTEGER) - %d", d.Microseconds()))
}

// testPurgeStops (03-business-tests-execution row 104): an early stop is
// kept for app.StopTTL, past any retry of the run POST it got ahead of:
// one a minute younger than that stays, one a minute older is deleted.
func testPurgeStops(t *testing.T, e *env) {
	ids := map[string]kernel.ExecID{"fresh": newID("fresh"), "young": newID("young"), "old": newID("old")}
	age := map[string]time.Duration{"young": app.StopTTL - time.Minute, "old": app.StopTTL + time.Minute}
	must(t, "record", do(t, e, func(u app.Unit) error {
		for name, id := range ids {
			if _, err := u.EarlyStops().Record(bg, "o1", id, domain.UserStop); err != nil {
				return err
			}
			if d, ok := age[name]; ok {
				if _, err := query.Of(u.Tx()).Exec(`UPDATE execution_early_stops SET created_at = `+ago(e, d)+` WHERE exec_id = ?`, string(id)); err != nil {
					return err
				}
			}
		}
		return nil
	}))
	purge(t, e, t0)
	exists := func(id kernel.ExecID) bool {
		var n int64
		must(t, "count", do(t, e, func(u app.Unit) error {
			return query.Of(u.Tx()).QueryRow(`SELECT count(*) FROM execution_early_stops WHERE exec_id = ?`, string(id)).Scan(&n)
		}))
		return n == 1
	}
	if exists(ids["old"]) || !exists(ids["young"]) || !exists(ids["fresh"]) {
		t.Fatalf("kept old %v, young %v, fresh %v; want false, true, true", exists(ids["old"]), exists(ids["young"]), exists(ids["fresh"]))
	}
}

// insertEndedLogs writes n ended executions with one stream chunk each,
// all ended before the stream TTL, the way a backlog the purge did not
// keep up with looks.
func insertEndedLogs(t *testing.T, e *env, n int) []kernel.ExecID {
	t.Helper()
	ids := make([]kernel.ExecID, n)
	ended := t0.Add(-domain.StreamTTL - time.Minute)
	for i := range n {
		// The PG bulk insert names its rows by index; the ids must be the
		// same rows the assertions then read.
		ids[i] = kernel.ExecID(fmt.Sprintf("old-%d", i+1))
	}
	must(t, "insert", e.db.InTx(bg, func(_ context.Context, tx store.Tx) error {
		q := query.Of(tx)
		if e.db.Engine() == store.EnginePG {
			// One round trip per table: a thousand single inserts is
			// thousands of waits for the server, not a purge cost.
			if _, err := q.Exec(`INSERT INTO execution_executions (id, kind, root, owner, branch, root_run,
				fence_key, delivery, state, cancel_reason, outcome_status, failure_kind, outcome_reason,
				result_ref, ended_at, route, version)
				SELECT 'old-'||i, 'tool', 'old-'||i, 'o1', 'b1', 'old-'||i, 'exec:old-'||i,
				'foreground', 'ended', '', 'completed', '', '', '', ?, '', 1 FROM generate_series(1, ?) i`, ended, n); err != nil {
				return err
			}
			if _, err := q.Exec(`INSERT INTO execution_stream_heads (key, head, fence_key)
				SELECT 'old-'||i, 1, 'exec:old-'||i FROM generate_series(1, ?) i`, n); err != nil {
				return err
			}
			_, err := q.Exec(`INSERT INTO execution_stream (key, seq, type, ver, data, at)
				SELECT 'old-'||i, 1, 'data', 1, NULL, ? FROM generate_series(1, ?) i`, ended, n)
			return err
		}
		for _, id := range ids {
			fence := kernel.ExecFenceKey(id)
			if _, err := q.Exec(`INSERT INTO execution_executions (id, kind, root, owner, branch, root_run,
				fence_key, delivery, state, cancel_reason, outcome_status, failure_kind, outcome_reason,
				result_ref, ended_at, route, version)
				VALUES (?, 'tool', ?, 'o1', 'b1', ?, ?, 'foreground', 'ended', '', 'completed', '', '', '', ?, '', 1)`,
				string(id), string(id), string(id), fence, ended); err != nil {
				return err
			}
			if _, err := q.Exec(`INSERT INTO execution_stream_heads (key, head, fence_key) VALUES (?, 1, ?)`, string(id), fence); err != nil {
				return err
			}
			if _, err := q.Exec(`INSERT INTO execution_stream (key, seq, type, ver, data, at) VALUES (?, 1, 'data', 1, NULL, ?)`,
				string(id), ended); err != nil {
				return err
			}
		}
		return nil
	}))
	return ids
}

// testPurgeIsBatched (EX14, EXEC-C1-3): a backlog past PurgeBatch is
// cleared over more than one round. Each round drops at most PurgeBatch
// logs and the rounds after it take the rest; the execution rows stay, so
// status and result still answer.
func testPurgeIsBatched(t *testing.T, e *env) {
	const n = app.PurgeBatch + 7
	ids := insertEndedLogs(t, e, n)
	want := []struct{ streams int }{
		{app.PurgeBatch}, {7}, {0},
	}
	for i, w := range want {
		p, err := e.svc.PurgeEnded(bg, t0, app.PurgeBatch)
		must(t, fmt.Sprint("purge round ", i), err)
		if p.Streams != w.streams {
			t.Fatalf("round %d purged %d logs, want %d", i, p.Streams, w.streams)
		}
	}
	// Earlier cases share the instance: only this backlog's rows are
	// judged.
	var logs, rows int64
	must(t, "count", do(t, e, func(u app.Unit) error {
		q := query.Of(u.Tx())
		if err := q.QueryRow(`SELECT (SELECT count(*) FROM execution_stream WHERE key LIKE 'old-%')
			+ (SELECT count(*) FROM execution_stream_heads WHERE key LIKE 'old-%')`).Scan(&logs); err != nil {
			return err
		}
		return q.QueryRow(`SELECT count(*) FROM execution_executions WHERE id LIKE 'old-%'`).Scan(&rows)
	}))
	if logs != 0 || rows != int64(len(ids)) {
		t.Fatalf("%d log rows and %d executions left, want 0 and %d", logs, rows, len(ids))
	}
	for _, id := range []kernel.ExecID{ids[0], ids[len(ids)/2], ids[len(ids)-1]} {
		if _, err := e.svc.GetStatus(bg, owner, id); err != nil {
			t.Fatalf("status of a purged execution: %v", err)
		}
	}
}

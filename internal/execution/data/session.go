package data

import (
	"errors"
	"strings"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// Trace live background work through the original session relationship even after a child woke independently.
func (RunReader) SessionWorkAt(sn store.Snapshot, owner kernel.OwnerID, notices []kernel.BranchID) (map[kernel.BranchID]app.SessionWork, error) {
	q := query.Of(sn)
	// Seeds include the parent of independently woken background runs.
	seed := `SELECT branch FROM execution_executions WHERE owner=? AND state IN ('live','stopping') AND delivery='background' AND kind<>'run'
 UNION SELECT p.branch FROM execution_executions e
 JOIN execution_executions d ON d.id=(` + firstDelegation("e.branch") + `)
 JOIN execution_executions p ON p.id=d.parent
 WHERE e.owner=? AND e.kind='run' AND e.state IN ('live','stopping') AND e.delivery='background'`
	args := []any{string(owner), string(owner)}
	if len(notices) > 0 {
		seed += " UNION SELECT DISTINCT branch FROM execution_executions WHERE owner=? AND branch IN (?" + strings.Repeat(",?", len(notices)-1) + ")"
		args = append(args, string(owner))
		for _, b := range notices {
			args = append(args, string(b))
		}
	}
	args = append(args, string(owner))
	rows, err := q.Query(`WITH RECURSIVE bg(branch) AS (`+seed+`
 UNION SELECT p.branch FROM bg JOIN execution_executions d ON d.id=(`+firstDelegation("bg.branch")+`) JOIN execution_executions p ON p.id=d.parent
 ) SELECT branch,id FROM execution_executions WHERE owner=? AND state IN ('live','stopping') AND kind='run'
 UNION ALL SELECT branch,'' FROM bg`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[kernel.BranchID]app.SessionWork{}
	for rows.Next() {
		var b kernel.BranchID
		var id kernel.RunID
		if err := rows.Scan(&b, &id); err != nil {
			return nil, err
		}
		w := out[b]
		if id == "" {
			w.Background = true
		} else {
			w.Run = id
		}
		out[b] = w
	}
	return out, rows.Err()
}

func (RunReader) SessionTurnAt(sn store.Snapshot, owner kernel.OwnerID, b kernel.BranchID, id kernel.RunID, progress bool) (app.TurnState, error) {
	q := query.Of(sn)
	var out app.TurnState
	var state string
	err := q.QueryRow(`SELECT state,outcome_status,outcome_reason,started_at,ended_at FROM execution_executions WHERE owner=? AND branch=? AND id=? AND kind='run'`, string(owner), string(b), string(id)).Scan(&state, &out.Status, &out.Error, &out.StartedAt, &out.CompletedAt)
	if errors.Is(err, store.ErrNotFound) {
		out.Status = "unknown"
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if state == "live" {
		out.Status = "running"
	} else if state == "stopping" {
		out.Status = state
	}
	if !progress || out.CompletedAt != nil {
		return out, nil
	}
	// Only the tail beyond the last committed round or generation can supplement history.
	rows, err := q.Query(`SELECT seq,type,ver,data,at FROM execution_stream WHERE key=? AND seq >=
 (SELECT max(seq) FROM execution_stream WHERE key=? AND type IN (?,?)) ORDER BY seq`, string(id), string(id), string(domain.ChunkGenStart), string(domain.ChunkRound))
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var r store.Record
		if err := rows.Scan(&r.Seq, &r.Type, &r.Ver, &r.Data, &r.At); err != nil {
			return out, err
		}
		c, err := decodeChunk(r)
		if err != nil {
			return out, err
		}
		out.Progress = append(out.Progress, c)
	}
	return out, rows.Err()
}

func (RunReader) LatestRunsAt(sn store.Snapshot, bs []kernel.BranchID) ([]*app.RunRow, error) {
	return latestRuns(query.Of(sn), bs)
}

func (RunReader) SessionBranchAt(sn store.Snapshot, b kernel.BranchID) (app.SessionWork, []kernel.BranchID, error) {
	q := query.Of(sn)
	var w app.SessionWork
	err := q.QueryRow("SELECT e.id FROM execution_executions e "+activeWhere, string(b)).Scan(&w.Run)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return w, nil, err
	}
	branches, live, err := subagentWork(q, b, kernel.ExecOf(w.Run))
	w.Background = live
	return w, branches, err
}

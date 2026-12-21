package data

import (
	"context"
	"errors"
	"strings"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// Select the first delegation before joining its parent: deleting that parent
// must not reassign the child to a later caller. State oe.kind = 'run' so the
// partial index execution_executions_runs (WHERE kind = 'run') applies instead
// of scanning every tool execution on the branch.
func firstDelegation(branch string) string {
	return `SELECT oe.id FROM execution_executions oe
 JOIN execution_runs orun ON orun.id = oe.id
 WHERE oe.branch = ` + branch + ` AND oe.kind = 'run' AND orun.run_kind = 'delegated' ORDER BY orun.seq LIMIT 1`
}

func origin(q query.Q, b kernel.BranchID) (*app.SubagentOrigin, error) {
	var o app.SubagentOrigin
	err := q.QueryRow(`SELECT d.id, d.owner, p.id, p.branch, pr.tree
 FROM execution_executions d JOIN execution_executions p ON p.id = d.parent
 JOIN execution_runs pr ON pr.id = p.id WHERE d.id = (`+firstDelegation("?")+`)`, string(b)).Scan(
		&o.Run, &o.Owner, &o.Parent, &o.ParentBranch, &o.ParentTree)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	return &o, err
}

func (r runRepo) Origin(_ context.Context, b kernel.BranchID) (*app.SubagentOrigin, error) {
	return origin(query.Of(r.u.tx), b)
}

func (r RunReader) Origin(ctx context.Context, b kernel.BranchID) (o *app.SubagentOrigin, err error) {
	err = r.read(ctx, func(q query.Q) error { o, err = origin(q, b); return err })
	return o, err
}

// Follow durable branch sources, not execution roots, so an independently
// woken grandchild remains work of its original ancestors.
func (r runRepo) SubagentWork(_ context.Context, b kernel.BranchID, ending kernel.ExecID) ([]kernel.BranchID, bool, error) {
	return subagentWork(query.Of(r.u.tx), b, ending)
}

func subagentWork(q query.Q, b kernel.BranchID, ending kernel.ExecID) ([]kernel.BranchID, bool, error) {
	// Keep the child kind check inside CASE. A separate kind filter can
	// make the planner scan every run and look up its origin before joining
	// on parent, especially before the first statistics update.
	rows, err := q.Query(`WITH RECURSIVE branches(branch) AS (
 SELECT ? UNION
 SELECT d.branch FROM branches b
 JOIN execution_executions p ON p.branch = b.branch AND p.kind = 'run'
 JOIN execution_executions d ON d.parent = p.id
 WHERE d.id = CASE WHEN d.kind = 'run' THEN (`+firstDelegation("d.branch")+`) END
 ) SELECT b.branch, EXISTS(SELECT 1 FROM execution_executions e WHERE e.branch = b.branch
 AND e.id <> ? AND e.state IN ('live', 'stopping') AND e.delivery = 'background')
 FROM branches b`, string(b), string(ending))
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var bs []kernel.BranchID
	live := false
	for rows.Next() {
		var branch kernel.BranchID
		var running bool
		if err := rows.Scan(&branch, &running); err != nil {
			return nil, false, err
		}
		bs = append(bs, branch)
		live = live || running
	}
	return bs, live, rows.Err()
}

func (r runRepo) Latest(_ context.Context, bs []kernel.BranchID) ([]*app.RunRow, error) {
	return latestRuns(query.Of(r.u.tx), bs)
}

func latestRuns(q query.Q, bs []kernel.BranchID) ([]*app.RunRow, error) {
	if len(bs) == 0 {
		return nil, nil
	}
	args := make([]any, len(bs))
	for i, b := range bs {
		args[i] = string(b)
	}
	rows, err := q.Query(runSelect+` WHERE e.branch IN (?`+strings.Repeat(",?", len(bs)-1)+`)
 AND r.seq = (SELECT MAX(lr.seq) FROM execution_runs lr JOIN execution_executions le ON le.id = lr.id WHERE le.branch = e.branch)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*app.RunRow
	for rows.Next() {
		row, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

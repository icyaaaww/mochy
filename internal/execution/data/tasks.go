package data

import (
	"context"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// taskSelect uses the current caller for delegated tasks and the original
// parent tree for independently resumed sub-agents.
var taskSelect = `SELECT ` + prefixed("x.", readCols) + `, COALESCE(r.tree, pr.tree), COALESCE(r.run_kind, pr.run_kind, ''), COALESCE(r.config_body, pr.config_body)` + taskFrom

// Keep the root-run guard inside CASE: standard SQL does not short-circuit
// AND, and an unguarded equality lets the planner evaluate firstDelegation on
// every background execution before checking whether x is a root run.
var taskFrom = ` FROM execution_executions x
 LEFT JOIN execution_runs r ON r.id = x.parent
 LEFT JOIN execution_executions d ON d.id = CASE
 WHEN x.parent IS NULL AND x.kind = 'run' THEN (` + firstDelegation("x.branch") + `) END
 LEFT JOIN execution_runs pr ON pr.id = d.parent`

func (r runRepo) Tasks(_ context.Context, o kernel.OwnerID, tree kernel.TreeID) ([]app.Task, error) {
	return tasks(query.Of(r.u.tx), o, tree)
}

// ReadTasks reads the task view and the streams fn counts rounds on in one
// snapshot on the read side.
func (r RunReader) ReadTasks(ctx context.Context, o kernel.OwnerID, tree kernel.TreeID, withAgents bool, fn func([]app.Task, []app.TaskAgent, app.StreamReads) error) error {
	return r.db.Read(ctx, func(_ context.Context, sn store.Snapshot) error {
		ts, err := tasks(query.Of(sn), o, tree)
		if err != nil {
			return err
		}
		var agents []app.TaskAgent
		if withAgents {
			agents, err = taskAgents(query.Of(sn), o, tree)
			if err != nil {
				return err
			}
		}
		return fn(ts, agents, streamReads{r.db, sn})
	})
}

// Anchor membership at the first delegation, but read the writer slot
// independently: a resumed child need not have the same caller or delivery.
// Keep firstDelegation inside a CASE referencing r.id so the planner cannot
// push the correlated subquery down into a full scan of d before filtering r
// by owner and tree.
func taskAgents(q query.Q, o kernel.OwnerID, tree kernel.TreeID) ([]app.TaskAgent, error) {
	rows, err := q.Query(`SELECT p.branch, p.id, d.branch, d.call_id, d.started_at, COALESCE(a.id, ''), r.run_kind, r.config_body
 FROM execution_runs r
 JOIN execution_executions p ON p.id = r.id
 JOIN execution_executions d ON d.parent = p.id AND d.kind = 'run'
 LEFT JOIN execution_executions a ON a.branch = d.branch AND a.kind = 'run' AND a.state IN ('live', 'stopping')
 WHERE r.owner = ? AND r.tree = ? AND d.id = CASE WHEN d.parent = r.id THEN (`+firstDelegation("d.branch")+`) END
 ORDER BY d.started_at, d.id`, string(o), string(tree))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []app.TaskAgent
	for rows.Next() {
		var a app.TaskAgent
		if err := rows.Scan(&a.Parent, &a.ParentRun, &a.Session, &a.Call, &a.StartedAt, &a.Active, &a.ParentKind, &a.ParentConfig); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func tasks(q query.Q, o kernel.OwnerID, tree kernel.TreeID) ([]app.Task, error) {
	rows, err := q.Query(taskSelect+` WHERE x.owner = ? AND COALESCE(r.tree, pr.tree) = ? AND x.delivery = 'background'
		ORDER BY x.started_at, x.id`, string(o), string(tree))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []app.Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r runRepo) Task(_ context.Context, id kernel.ExecID) (app.Task, error) {
	return scanTask(query.Of(r.u.tx).QueryRow(taskSelect+` WHERE x.id = ? AND COALESCE(r.tree, pr.tree) IS NOT NULL`, string(id)))
}

func scanTask(s scanner) (app.Task, error) {
	var tree, kind string
	var cfg []byte
	e, err := scanExec(s, &tree, &kind, &cfg)
	if err != nil {
		return app.Task{}, err
	}
	return app.Task{Exec: e, Tree: kernel.TreeID(tree), ParentKind: kind, ParentConfig: cfg}, nil
}

// RunningTasks reads only matching live sessions. The handle belongs to
// the execution row, so a separate settlement query per task is unnecessary.
func (r RunReader) RunningTasks(ctx context.Context, sc app.ToolScope, tool string) (out []app.Session, err error) {
	err = r.read(ctx, func(q query.Q) error {
		out = nil
		var tree string
		if err := q.QueryRow(`SELECT tree FROM execution_runs WHERE id = ?`, string(sc.RunExec)).Scan(&tree); err != nil {
			return mapErr(err)
		}
		rows, err := q.Query(`SELECT `+prefixed("x.", readCols)+`, x.handle`+taskFrom+`
 WHERE x.owner = ? AND COALESCE(r.tree, pr.tree) = ? AND x.delivery = 'background'
 AND x.state IN ('live', 'stopping') AND x.tool = ? ORDER BY x.started_at, x.id`, string(sc.Owner), tree, tool)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var handle []byte
			e, err := scanExec(rows, &handle)
			if err != nil {
				return err
			}
			out = append(out, app.Task{Exec: e}.Session(handle))
		}
		return rows.Err()
	})
	return out, err
}

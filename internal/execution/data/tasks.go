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

var taskFrom = ` FROM execution_executions x
 LEFT JOIN execution_runs r ON r.id = x.parent
 LEFT JOIN execution_executions d ON x.parent IS NULL AND x.kind = 'run'
 AND d.id = (` + firstDelegation("x.branch") + `)
 LEFT JOIN execution_runs pr ON pr.id = d.parent`

func (r runRepo) Tasks(_ context.Context, o kernel.OwnerID, tree kernel.TreeID) ([]app.Task, error) {
	return tasks(query.Of(r.u.tx), o, tree)
}

// ReadTasks reads the task view and the streams fn counts rounds on in one
// snapshot on the read side.
func (r RunReader) ReadTasks(ctx context.Context, o kernel.OwnerID, tree kernel.TreeID, fn func([]app.Task, app.StreamReads) error) error {
	return r.db.Read(ctx, func(_ context.Context, sn store.Snapshot) error {
		ts, err := tasks(query.Of(sn), o, tree)
		if err != nil {
			return err
		}
		return fn(ts, streamReads{r.db, sn})
	})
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

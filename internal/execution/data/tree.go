package data

import (
	"context"
	"strings"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store/query"
)

// ForegroundTree is one recursive query over the foreground edges below
// root (root excluded), stopping at a background edge: the descendants
// with their versions, parents before children (by depth, then id).
func (r execRepo) ForegroundTree(_ context.Context, root kernel.ExecID) ([]app.TreeNode, error) {
	rows, err := query.Of(r.u.tx).Query(`WITH RECURSIVE d(id, depth) AS (
			SELECT id, 1 FROM execution_executions WHERE parent = ? AND delivery = 'foreground'
			UNION ALL SELECT x.id, d.depth + 1 FROM execution_executions x JOIN d ON x.parent = d.id
			WHERE x.delivery = 'foreground')
		SELECT `+prefixed("x.", readCols)+`, x.version FROM execution_executions x JOIN d ON x.id = d.id
		ORDER BY d.depth, x.id`, string(root))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []app.TreeNode
	for rows.Next() {
		var v int64
		e, err := scanExec(rows, &v)
		if err != nil {
			return nil, err
		}
		out = append(out, app.TreeNode{Exec: e, Version: app.Version(v)})
	}
	return out, rows.Err()
}

// LockRoots locks the root rows of ids FOR UPDATE in id order, in one
// statement. SQLite's one writer already serializes the Tx, so it writes
// nothing there.
func (r execRepo) LockRoots(_ context.Context, ids []kernel.ExecID) error {
	lock := query.Pick(r.u.s.db.Engine(), " FOR UPDATE", "")
	if len(ids) == 0 || lock == "" {
		return nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = string(id)
	}
	rows, err := query.Of(r.u.tx).Query(`SELECT id FROM execution_executions
		WHERE id IN (SELECT root FROM execution_executions WHERE id IN (?`+strings.Repeat(", ?", len(ids)-1)+`))
		ORDER BY id`+lock, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
	}
	return rows.Err()
}

// LiveBranchRuns returns owner's run executions on bs that have not ended or
// still keep a live descendant, climbing parent edges from owner's live or
// stopping executions, ordered by id.
func (r execRepo) LiveBranchRuns(_ context.Context, owner kernel.OwnerID, bs []kernel.BranchID) ([]kernel.ExecID, error) {
	return liveBranchRuns(query.Of(r.u.tx), owner, bs)
}

func liveBranchRuns(q query.Q, owner kernel.OwnerID, bs []kernel.BranchID) ([]kernel.ExecID, error) {
	if len(bs) == 0 {
		return nil, nil
	}
	args := make([]any, 0, 1+len(bs))
	args = append(args, string(owner))
	for _, b := range bs {
		args = append(args, string(b))
	}
	rows, err := q.Query(`WITH RECURSIVE a(id, parent, kind, branch) AS (
			SELECT id, parent, kind, branch FROM execution_executions
			WHERE owner = ? AND state IN ('live', 'stopping')
			UNION
			SELECT x.id, x.parent, x.kind, x.branch FROM execution_executions x
			JOIN a ON x.id = a.parent WHERE a.parent IS NOT NULL)
		SELECT id FROM a
		WHERE kind = 'run' AND branch IN (?`+strings.Repeat(", ?", len(bs)-1)+`)
		ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []kernel.ExecID
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, kernel.ExecID(id))
	}
	return out, rows.Err()
}

func prefixed(p, cols string) string {
	fs := strings.Split(cols, ",")
	for i, f := range fs {
		fs[i] = p + strings.TrimSpace(f)
	}
	return strings.Join(fs, ", ")
}

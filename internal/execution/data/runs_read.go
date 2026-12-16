package data

import (
	"context"
	"errors"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// RunReader reads committed runs, each call in its own snapshot so a read
// never waits for the writer. Lookups return nil when there is none; Get
// returns app.ErrNotFound.
type RunReader struct{ db store.DB }

// Runs is s's RunReader.
func (s *Store) Runs() RunReader { return RunReader{db: s.db} }

func (r RunReader) read(ctx context.Context, fn func(q query.Q) error) error {
	return r.db.Read(ctx, func(_ context.Context, sn store.Snapshot) error { return fn(query.Of(sn)) })
}

func (r RunReader) Get(ctx context.Context, id kernel.ExecID) (row *app.RunRow, err error) {
	err = r.read(ctx, func(q query.Q) error {
		row, err = scanRun(q.QueryRow(runSelect+` WHERE r.id = ?`, string(id)))
		return mapErr(err)
	})
	return row, err
}

func (r RunReader) Active(ctx context.Context, b kernel.BranchID) (row *app.RunRow, err error) {
	err = r.read(ctx, func(q query.Q) error { row, err = optRun(q, activeWhere, string(b)); return err })
	return row, err
}

// Last is the most recently admitted run of b.
func (r RunReader) Last(ctx context.Context, b kernel.BranchID) (row *app.RunRow, err error) {
	err = r.read(ctx, func(q query.Q) error {
		row, err = optRun(q, ` WHERE e.branch = ? AND e.kind = 'run' ORDER BY r.seq DESC LIMIT 1`, string(b))
		return err
	})
	return row, err
}

// LastAgent is the most recently admitted top-level agent-mode run of b,
// falling back to the tree's root branch when b is a fork with no agent run of
// its own yet.
func (r RunReader) LastAgent(ctx context.Context, tree kernel.TreeID, b kernel.BranchID) (row *app.RunRow, err error) {
	err = r.read(ctx, func(q query.Q) error {
		row, err = optRun(q, ` WHERE e.branch = ? AND e.kind = 'run' AND e.parent IS NULL AND r.mode = 'agent' ORDER BY r.seq DESC LIMIT 1`, string(b))
		if err != nil || row != nil || tree == "" {
			return err
		}
		row, err = optRun(q, ` WHERE r.tree = ? AND e.kind = 'run' AND e.parent IS NULL AND e.branch = r.root_branch AND r.mode = 'agent' ORDER BY r.seq DESC LIMIT 1`, string(tree))
		return err
	})
	return row, err
}

func (r RunReader) ByKey(ctx context.Context, o kernel.OwnerID, key string) (row *app.RunRow, err error) {
	err = r.read(ctx, func(q query.Q) error {
		row, err = optRun(q, ` WHERE r.owner = ? AND r.admit_key = ?`, string(o), key)
		return err
	})
	return row, err
}

// ListActive lists o's runs that have not ended, in admission order.
func (r RunReader) ListActive(ctx context.Context, o kernel.OwnerID) (rows []*app.RunRow, err error) {
	err = r.read(ctx, func(q query.Q) error {
		rs, qerr := q.Query(runSelect+` WHERE r.owner = ? AND e.state IN ('live', 'stopping') ORDER BY r.seq`, string(o))
		if qerr != nil {
			return qerr
		}
		for rs.Next() {
			row, err := scanRun(rs)
			if err != nil {
				return errors.Join(err, rs.Close())
			}
			rows = append(rows, row)
		}
		return errors.Join(rs.Err(), rs.Close())
	})
	return rows, err
}

// LiveBranchRuns lists o's run executions on bs that have not ended or still
// keep a live descendant, in id order.
func (r RunReader) LiveBranchRuns(ctx context.Context, o kernel.OwnerID, bs []kernel.BranchID) (ids []kernel.ExecID, err error) {
	err = r.read(ctx, func(q query.Q) error {
		ids, err = liveBranchRuns(q, o, bs)
		return err
	})
	return ids, err
}

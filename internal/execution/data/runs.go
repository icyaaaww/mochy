package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// runSelect reads a run's side row with its root execution's placement;
// the side row is written in the Tx that starts that execution. The last
// column is the earliest started_at of the run's child runs still in the
// foreground (on the parent index), which the run's attempt reads its
// foreground deadline from without a statement of its own.
const runSelect = `SELECT r.id, r.owner, r.tree, e.branch, e.parent, e.root, r.admit_key, r.request_hash,
	r.sent_request_hash, r.run_kind, r.mode, r.config_body, r.config_hash, r.fg_window_ms, r.root_branch,
	r.woken_for, r.admitted_at, e.state, e.outcome_status, e.failure_kind, e.outcome_reason,
	(SELECT MIN(c.started_at) FROM execution_executions c WHERE c.parent = e.id AND c.kind = 'run'
		AND c.delivery = 'foreground' AND c.state IN ('live', 'stopping'))
	FROM execution_runs r JOIN execution_executions e ON e.id = r.id`

// activeWhere is the writer slot: the branch's live or stopping run.
const activeWhere = ` WHERE e.branch = ? AND e.kind = 'run' AND e.state IN ('live', 'stopping')`

type runRepo struct{ u *unit }

func (u *unit) Runs() app.RunRepo { return runRepo{u} }

func (r runRepo) Get(_ context.Context, id kernel.ExecID) (*app.RunRow, error) {
	row, err := scanRun(query.Of(r.u.tx).QueryRow(runSelect+` WHERE r.id = ?`, string(id)))
	return row, mapErr(err)
}

func (r runRepo) Active(_ context.Context, b kernel.BranchID) (*app.RunRow, error) {
	return optRun(query.Of(r.u.tx), activeWhere, string(b))
}

func (r runRepo) ByKey(_ context.Context, o kernel.OwnerID, key string) (*app.RunRow, error) {
	return optRun(query.Of(r.u.tx), ` WHERE r.owner = ? AND r.admit_key = ?`, string(o), key)
}

// Insert writes a new side row. A conflict names the constraint it ran
// into; a conflicting writer has committed by the time ON CONFLICT reports.
// Nothing reads config_schema; it is written 1, the only value it ever
// held, while the previous release still reads it, and goes once none
// does.
func (r runRepo) Insert(_ context.Context, row app.RunRow) error {
	q := query.Of(r.u.tx)
	res, err := q.Exec(`INSERT INTO execution_runs (id, owner, tree, admit_key, request_hash, sent_request_hash, run_kind, mode,
		config_body, config_hash, config_schema, fg_window_ms, root_branch, woken_for, admitted_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
		string(row.ID), string(row.Owner), string(row.Tree), row.AdmitKey, nonNil(row.RequestHash), nonNil(row.SentHash), row.Kind,
		row.Mode, nonNil(row.ConfigBody), nonNil(row.ConfigHash), row.FgWindow.Milliseconds(), string(row.RootBranch), row.WokenFor, row.AdmittedAt.UTC())
	if err != nil {
		return err
	}
	if query.ExpectOne(res) == nil {
		return nil
	}
	taken, err := optRun(q, ` WHERE r.owner = ? AND r.admit_key = ?`, string(row.Owner), row.AdmitKey)
	switch {
	case err != nil:
		return err
	case taken != nil:
		return fmt.Errorf("%w: %s", app.ErrRunKeyTaken, row.AdmitKey)
	}
	return fmt.Errorf("%w: run %s", app.ErrExists, row.ID)
}

func optRun(q query.Q, where string, args ...any) (*app.RunRow, error) {
	row, err := scanRun(q.QueryRow(runSelect+where, args...))
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	return row, err
}

func scanRun(sc scanner) (*app.RunRow, error) {
	var (
		row                                  app.RunRow
		id, owner, tree, branch, root, rootB string
		parent                               *string
		fgMS                                 int64
		state, status, failure               string
		fgSince                              *time.Time
	)
	err := sc.Scan(&id, &owner, &tree, &branch, &parent, &root, &row.AdmitKey, &row.RequestHash,
		&row.SentHash, &row.Kind, &row.Mode, &row.ConfigBody, &row.ConfigHash, &fgMS, &rootB,
		&row.WokenFor, &row.AdmittedAt, &state, &status, &failure, &row.Outcome.Reason, &fgSince)
	if err != nil {
		return nil, err
	}
	if len(row.SentHash) == 0 {
		row.SentHash = nil
	}
	row.ID, row.Owner, row.Tree, row.Branch = kernel.ExecID(id), kernel.OwnerID(owner), kernel.TreeID(tree), kernel.BranchID(branch)
	row.Root, row.RootBranch = kernel.ExecID(root), kernel.BranchID(rootB)
	if parent != nil {
		row.Parent = kernel.ExecID(*parent)
	}
	row.FgWindow = time.Duration(fgMS) * time.Millisecond
	row.AdmittedAt = row.AdmittedAt.UTC()
	if fgSince != nil {
		row.ForegroundSince = fgSince.UTC()
	}
	row.State, row.Outcome.Status, row.Outcome.FailureKind = domain.State(state), domain.Status(status), runevent.FailureKind(failure)
	return &row, nil
}

func nonNil(b []byte) []byte {
	if b == nil {
		return []byte{}
	}
	return b
}

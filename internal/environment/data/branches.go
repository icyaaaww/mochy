package data

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/environment/app"
	"github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store/query"
)

// run gives fn the query surface of one transaction or snapshot.
type run func(ctx context.Context, fn func(query.Q) error) error

// branches implements app.BranchEnvRepo on environment_branches; applied
// approval refs are registered, unique, in environment_applied_approvals.
type branches struct{ read, write run }

var _ app.BranchEnvRepo = branches{}

func (r branches) Get(ctx context.Context, b kernel.BranchID) (*domain.BranchEnv, int64, error) {
	var (
		e   *domain.BranchEnv
		ver int64
	)
	err := r.read(ctx, func(q query.Q) error {
		var err error
		e, ver, err = getBranch(q, b)
		return err
	})
	return e, ver, err
}

func getBranch(q query.Q, b kernel.BranchID) (*domain.BranchEnv, int64, error) {
	var (
		owner, tree, focus, mounts string
		sbKey, sbHandle            string
		ver                        int64
	)
	err := q.QueryRow(`SELECT owner, tree_id, focus_machine, focus_sandbox_key, focus_sandbox_handle, mounts, version FROM environment_branches WHERE branch_id = ?`,
		string(b)).Scan(&owner, &tree, &focus, &sbKey, &sbHandle, &mounts, &ver)
	if err != nil {
		return nil, 0, fmt.Errorf("environment: branch %s: %w", b, err)
	}
	ms, err := decodeMounts(mounts)
	if err != nil {
		return nil, 0, fmt.Errorf("environment: branch %s: %w", b, err)
	}
	return domain.RestoreBranchEnv(domain.BranchEnvSnapshot{
		Branch: b, Owner: kernel.OwnerID(owner), Tree: kernel.TreeID(tree),
		Focus:  domain.Focus{Machine: kernel.MachineID(focus), Sandbox: domain.SandboxFocus{Key: sbKey, Handle: sbHandle}},
		Mounts: ms,
	}), ver, nil
}

// Save inserts the row at expectedVersion 0 and otherwise rewrites focus
// and mounts at that version; owner and tree are never rewritten.
func (r branches) Save(ctx context.Context, e *domain.BranchEnv, expectedVersion int64) (int64, error) {
	err := r.write(ctx, func(q query.Q) error { return saveBranch(q, e, expectedVersion) })
	if err != nil {
		return 0, err
	}
	return expectedVersion + 1, nil
}

func (r branches) ApplyApproval(ctx context.Context, e *domain.BranchEnv, expectedVersion int64, ref domain.ApprovalRef) (int64, error) {
	err := r.write(ctx, func(q query.Q) error {
		res, err := q.Exec(`INSERT INTO environment_applied_approvals (run_id, tool_call_id, branch_id) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`,
			string(ref.Run), ref.ToolCallID, string(e.Branch()))
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return app.ErrAlreadyApplied
		}
		// A conflict here fails the transaction, so the ref registered
		// above is rolled back with it.
		return saveBranch(q, e, expectedVersion)
	})
	if err != nil {
		return 0, err
	}
	return expectedVersion + 1, nil
}

func saveBranch(q query.Q, e *domain.BranchEnv, expectedVersion int64) error {
	s := e.Snapshot()
	mounts, err := encodeMounts(s.Mounts)
	if err != nil {
		return err
	}
	var res query.Result
	if expectedVersion == 0 {
		res, err = q.Exec(`INSERT INTO environment_branches (branch_id, owner, tree_id, focus_machine, focus_sandbox_key, focus_sandbox_handle, mounts, version) VALUES (?, ?, ?, ?, ?, ?, ?, 1) ON CONFLICT DO NOTHING`,
			string(s.Branch), string(s.Owner), string(s.Tree), string(s.Focus.Machine), s.Focus.Sandbox.Key, s.Focus.Sandbox.Handle, mounts)
	} else {
		res, err = q.Exec(`UPDATE environment_branches SET focus_machine = ?, focus_sandbox_key = ?, focus_sandbox_handle = ?, mounts = ?, version = ? WHERE branch_id = ? AND version = ?`,
			string(s.Focus.Machine), s.Focus.Sandbox.Key, s.Focus.Sandbox.Handle, mounts, expectedVersion+1, string(s.Branch), expectedVersion)
	}
	if err != nil {
		return err
	}
	return query.ExpectOne(res)
}

// mountWire is the persisted form of one mount; at is UTC microseconds.
type mountWire struct {
	Machine kernel.MachineID `json:"machine"`
	At      int64            `json:"at"`
}

func encodeMounts(ms []domain.Mount) (string, error) {
	w := make([]mountWire, 0, len(ms))
	for _, m := range ms {
		w = append(w, mountWire{Machine: m.Machine, At: m.AttachedAt.UnixMicro()})
	}
	b, err := json.Marshal(w)
	return string(b), err
}

func decodeMounts(s string) ([]domain.Mount, error) {
	var w []mountWire
	if err := json.Unmarshal([]byte(s), &w); err != nil {
		return nil, fmt.Errorf("mounts: %w", err)
	}
	var ms []domain.Mount
	for _, m := range w {
		ms = append(ms, domain.Mount{Machine: m.Machine, AttachedAt: time.UnixMicro(m.At).UTC()})
	}
	return ms, nil
}

// trees implements app.CrossSessionRepo on environment_cross_session_trees:
// a granted tree has a row.
type trees struct{ read, write run }

var _ app.CrossSessionRepo = trees{}

func (r trees) CrossSession(ctx context.Context, t kernel.TreeID) (bool, error) {
	var n int
	err := r.read(ctx, func(q query.Q) error {
		return q.QueryRow(`SELECT COUNT(*) FROM environment_cross_session_trees WHERE tree_id = ?`, string(t)).Scan(&n)
	})
	return n > 0, err
}

func (r trees) GrantCrossSession(ctx context.Context, t kernel.TreeID) error {
	return r.write(ctx, func(q query.Q) error {
		_, err := q.Exec(`INSERT INTO environment_cross_session_trees (tree_id) VALUES (?) ON CONFLICT DO NOTHING`, string(t))
		return err
	})
}

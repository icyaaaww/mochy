package data

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// purges implements app.PurgeRepo on the Repos Tx.
type purges struct{ *repos }

var _ app.PurgeRepo = purges{}

func (r *repos) Purges() app.PurgeRepo { return purges{r} }

func (r purges) Due(_ context.Context, now time.Time, limit int) ([]app.DueTree, error) {
	rs, err := r.q.Query(`SELECT b.tree, t.deleted_at IS NOT NULL FROM conv_branches b
		JOIN conv_trees t ON t.id = b.tree
		WHERE b.purge_at IS NOT NULL AND b.purge_at <= ? GROUP BY b.tree, t.deleted_at LIMIT ?`, now, limit)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var out []app.DueTree
	for rs.Next() {
		var d app.DueTree
		if err := rs.Scan(&d.Tree, &d.Deleted); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rs.Err()
}

// Cut deletes from the top, so what stays is always a prefix of the log
// with the heads at its end.
func (r purges) Cut(_ context.Context, b kernel.BranchID, keep kernel.Seq, n int) (int, kernel.Seq, error) {
	tx, err := r.writeTx()
	if err != nil {
		return 0, 0, err
	}
	q := query.Of(tx)
	var head kernel.Seq
	if err := q.QueryRow("SELECT head FROM conv_branches WHERE id = ?", b).Scan(&head); err != nil {
		return 0, 0, err
	}
	floor := max(keep, head-kernel.Seq(n))
	if floor >= head {
		return 0, head, nil
	}
	res, err := q.Exec("DELETE FROM "+logTable+" WHERE key = ? AND seq > ?", b, floor)
	if err != nil {
		return 0, 0, err
	}
	cut, err := res.RowsAffected()
	if err != nil {
		return 0, 0, err
	}
	if _, err := q.Exec("DELETE FROM conv_nodes WHERE branch = ? AND seq > ?", b, floor); err != nil {
		return 0, 0, err
	}
	if _, err := q.Exec("UPDATE conv_branches SET head = ? WHERE id = ?", floor, b); err != nil {
		return 0, 0, err
	}
	if _, err := q.Exec("UPDATE "+logTable+"_heads SET head = ? WHERE key = ?", floor, b); err != nil {
		return 0, 0, err
	}
	return int(cut), floor, nil
}

func (r purges) Drop(ctx context.Context, t kernel.TreeID, bs []kernel.BranchID) error {
	if len(bs) == 0 {
		return nil
	}
	tx, err := r.writeTx()
	if err != nil {
		return err
	}
	in := "(?" + strings.Repeat(", ?", len(bs)-1) + ")"
	args := make([]any, len(bs))
	for i, b := range bs {
		args[i] = b
	}
	q := query.Of(tx)
	for _, s := range []string{
		"DELETE FROM " + logTable + " WHERE key IN " + in,
		"DELETE FROM " + logTable + "_heads WHERE key IN " + in,
		"DELETE FROM conv_nodes WHERE branch IN " + in,
		"DELETE FROM conv_metas WHERE branch IN " + in,
		"DELETE FROM branch_episodes WHERE branch_id IN " + in,
		"DELETE FROM conv_branches WHERE id IN " + in,
	} {
		if _, err := q.Exec(s, args...); err != nil {
			return err
		}
	}
	if _, err := q.Exec("DELETE FROM conv_imports WHERE tree = ? AND branch IN "+in, append([]any{t}, args...)...); err != nil {
		return err
	}
	// A writer key still held stays: its holder's next append finds no
	// branch row, as after the delete it found a deleted one.
	for _, b := range bs {
		if err := r.db.Leases().Forget(tx, kernel.WriterKey(b)); err != nil && !errors.Is(err, store.ErrLeaseHeld) {
			return err
		}
	}
	return nil
}

func (r purges) DropTree(_ context.Context, t kernel.TreeID) error {
	tx, err := r.writeTx()
	if err != nil {
		return err
	}
	if _, err := query.Of(tx).Exec("DELETE FROM conv_imports WHERE tree = ?", t); err != nil {
		return err
	}
	_, err = query.Of(tx).Exec("DELETE FROM conv_trees WHERE id = ?", t)
	return err
}

func (r purges) Schedule(_ context.Context, ts []domain.PurgeTime) error {
	tx, err := r.writeTx()
	if err != nil {
		return err
	}
	for _, p := range ts {
		if _, err := query.Of(tx).Exec("UPDATE conv_branches SET deleted_at = ?, purge_at = ? WHERE id = ?",
			timeOrNil(p.DeletedAt), timeOrNil(p.PurgeAt), p.Branch); err != nil {
			return err
		}
	}
	return nil
}

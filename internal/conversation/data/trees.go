package data

import (
	"context"
	"errors"
	"time"

	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// trees implements app.TreeRepo. A deleted tree keeps its row with
// deleted_at set; every read here sees only live trees, so a read tree is
// always Active.
type trees struct{ *repos }

const treeCols = "SELECT id, owner, root, created_at FROM conv_trees WHERE deleted_at IS NULL AND "

func (r trees) Get(_ context.Context, id kernel.TreeID) (domain.Tree, error) {
	t, err := scanTree(r.q.QueryRow(treeCols+"id = ?", id))
	if errors.Is(err, store.ErrNotFound) {
		return domain.Tree{}, domain.ErrTreeNotFound
	}
	return t, err
}

// LockOf writes nothing on SQLite, whose one writer orders the Txs. Nothing
// else locks a tree row, so only the Txs that call it wait for each other.
func (r trees) LockOf(_ context.Context, b kernel.BranchID) error {
	lock := query.Pick(r.db.Engine(), " FOR UPDATE", "")
	if lock == "" {
		return nil
	}
	var id string
	err := r.q.QueryRow("SELECT id FROM conv_trees WHERE id = (SELECT tree FROM conv_branches WHERE id = ?)"+lock, b).Scan(&id)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return err
}

func scanTree(row query.Row) (domain.Tree, error) {
	var s domain.TreeSnapshot
	if err := row.Scan(&s.ID, &s.Owner, &s.Root, &s.CreatedAt); err != nil {
		return domain.Tree{}, err
	}
	return domain.RestoreTree(s), nil
}

// Insert does nothing on a conflict with the primary key; the Tx stays
// usable.
func (r trees) Insert(_ context.Context, t domain.Tree) (bool, error) {
	tx, err := r.writeTx()
	if err != nil {
		return false, err
	}
	res, err := query.Of(tx).Exec("INSERT INTO conv_trees (id, owner, root, created_at) "+
		"VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING", t.ID(), t.Owner(), t.Root(), t.CreatedAt())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (r trees) Count(_ context.Context) (n int64, err error) {
	err = r.q.QueryRow("SELECT COUNT(*) FROM conv_trees").Scan(&n)
	return n, err
}

// MarkDeleted sets deleted_at and drops the receipts of the imports into
// the tree, whose keys a later import of the same content may then take.
func (r trees) MarkDeleted(_ context.Context, id kernel.TreeID, at time.Time) error {
	tx, err := r.writeTx()
	if err != nil {
		return err
	}
	if _, err = query.Of(tx).Exec("UPDATE conv_trees SET deleted_at = ? WHERE id = ? AND deleted_at IS NULL", at, id); err != nil {
		return err
	}
	_, err = query.Of(tx).Exec("DELETE FROM conv_imports WHERE tree = ?", id)
	return err
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// timeOrNil stores the zero time as NULL.
func timeOrNil(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// Recent reads each branch's last log event through its head: one primary
// key lookup a branch.
func (r trees) Recent(_ context.Context, owner kernel.OwnerID, except kernel.BranchID, from, to time.Time, limit int) ([]domain.BranchActivity, error) {
	rs, err := r.q.Query(`SELECT b.id, l.at FROM conv_trees t
		JOIN conv_branches b ON b.tree = t.id
		JOIN conv_log l ON l.key = b.id AND l.seq = b.head
		WHERE t.owner = ? AND t.deleted_at IS NULL AND b.deleted = ? AND b.kind = ? AND b.id <> ? AND l.at >= ? AND l.at <= ?
		ORDER BY l.at DESC, b.id DESC LIMIT ?`,
		string(owner), false, string(wire.BranchUser), string(except), from, to, int64(limit))
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var out []domain.BranchActivity
	for rs.Next() {
		var a domain.BranchActivity
		if err := rs.Scan(&a.Branch, &a.At); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rs.Err()
}

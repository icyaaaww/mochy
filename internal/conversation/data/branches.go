package data

import (
	"context"
	"errors"
	"time"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// branches implements app.BranchRepo over conv_branches, conv_nodes and the
// conv_log streams.
type branches struct{ *repos }

// WriteView in a write Tx locks the row, so what the Tx decides from the
// view (an import resuming at Head, a fork from the parent) still holds at
// commit; PG writes at READ COMMITTED and SQLite already has one writer.
func (r branches) WriteView(_ context.Context, b kernel.BranchID) (domain.WriteView, error) {
	lock := ""
	if r.tx != nil {
		lock = query.Pick(r.db.Engine(), " FOR UPDATE", "")
	}
	return r.readView(b, lock)
}

// ReadView reads the branch view without taking a FOR UPDATE row lock, so
// callers holding another aggregate's lock in a write Tx (such as memory
// cursor settlement checking live head) never invert the conv_branches ->
// memory_state lock order on PostgreSQL.
func (r branches) ReadView(_ context.Context, b kernel.BranchID) (domain.WriteView, error) {
	return r.readView(b, "")
}

func (r branches) readView(b kernel.BranchID, lock string) (domain.WriteView, error) {
	v, err := scanView(r.q.QueryRow("SELECT "+branchCols+" FROM conv_branches WHERE id = ?"+lock, b).Scan)
	if errors.Is(err, store.ErrNotFound) {
		return domain.WriteView{}, domain.ErrBranchDeleted
	}
	return v, err
}

// LockBranch writes nothing on SQLite, whose one writer orders the Txs.
func (r branches) LockBranch(_ context.Context, b kernel.BranchID) error {
	lock := query.Pick(r.db.Engine(), " FOR UPDATE", "")
	if lock == "" {
		return nil
	}
	var id string
	err := r.q.QueryRow("SELECT id FROM conv_branches WHERE id = ?"+lock, b).Scan(&id)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return err
}

func (r branches) ForkPoint(_ context.Context, n kernel.NodeID) (wire.NodeRef, bool, error) {
	var ref wire.NodeRef
	var closed bool
	err := r.q.QueryRow("SELECT branch, seq, closed FROM conv_nodes WHERE id = ?", n).Scan(&ref.Branch, &ref.Seq, &closed)
	if errors.Is(err, store.ErrNotFound) {
		return wire.NodeRef{}, false, domain.ErrForkPointInvalid
	}
	return ref, closed, err
}

func (r branches) Map(_ context.Context, t kernel.TreeID) (domain.TreeMap, map[kernel.BranchID]int64, error) {
	rs, err := r.q.Query("SELECT b.id, b.parent, b.fork_branch, b.fork_seq, b.kind, b.created_at, b.head, b.leaf, b.deleted, "+
		"b.child_epoch, COALESCE(n.seq, 0), l.at, b.deleted_at, b.purge_at FROM conv_branches b "+
		"LEFT JOIN conv_nodes n ON n.id = b.leaf AND n.branch = b.id "+
		"LEFT JOIN conv_log l ON l.key = n.branch AND l.seq = n.seq WHERE b.tree = ?", t)
	if err != nil {
		return domain.TreeMap{}, nil, err
	}
	defer rs.Close()
	var rows []domain.MapRow
	epochs := map[kernel.BranchID]int64{}
	for rs.Next() {
		m := domain.MapRow{BranchRow: domain.BranchRow{Tree: t}}
		var epoch int64
		var leafAt, deletedAt, purgeAt *time.Time
		if err := rs.Scan(&m.Branch, &m.Parent, &m.ForkAt.Branch, &m.ForkAt.Seq, &m.Kind, &m.CreatedAt,
			&m.Head, &m.Leaf, &m.Deleted, &epoch, &m.LeafSeq, &leafAt, &deletedAt, &purgeAt); err != nil {
			return domain.TreeMap{}, nil, err
		}
		m.LeafAt, m.DeletedAt, m.PurgeAt = deref(leafAt), deref(deletedAt), deref(purgeAt)
		rows = append(rows, m)
		epochs[m.Branch] = epoch
	}
	if err := rs.Err(); err != nil {
		return domain.TreeMap{}, nil, err
	}
	return domain.NewTreeMap(t, rows), epochs, nil
}

// Genesis creates the branch stream first; an existing stream is a replay
// and writes nothing, leaving the Tx usable.
func (r branches) Genesis(_ context.Context, row domain.BranchRow, e wire.Entry, v domain.WriteView) (bool, error) {
	tx, err := r.writeTx()
	if err != nil {
		return false, err
	}
	ev, err := encodeEntry(e)
	if err != nil {
		return false, err
	}
	_, err = r.db.Logs().Create(tx, logTable, string(row.Branch), kernel.WriterKey(row.Branch), []store.Event{ev})
	if errors.Is(err, store.ErrStreamExists) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	view, err := encodeView(v)
	if err != nil {
		return false, err
	}
	_, err = query.Of(tx).Exec("INSERT INTO conv_branches (id, tree, parent, fork_branch, fork_seq, kind, created_at, "+
		"head, leaf, deleted, child_epoch, view) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?)",
		row.Branch, row.Tree, row.Parent, row.ForkAt.Branch, row.ForkAt.Seq, row.Kind, row.CreatedAt,
		v.Head, v.Leaf, v.Deleted, view)
	if err != nil {
		return false, err
	}
	if row.Parent != "" && row.ForkAt.Branch != "" && row.ForkAt.Seq > 1 {
		if err := inheritBranchEpisode(tx, row.Branch, row.ForkAt.Branch, row.ForkAt.Seq); err != nil {
			return false, err
		}
	}
	return false, nil
}

func (r branches) BumpChildEpoch(_ context.Context, parent kernel.BranchID) error {
	tx, err := r.writeTx()
	if err != nil {
		return err
	}
	res, err := query.Of(tx).Exec("UPDATE conv_branches SET child_epoch = child_epoch + 1 WHERE id = ? AND deleted = ?", parent, false)
	if err != nil {
		return err
	}
	return onlyRow(res, domain.ErrBranchDeleted)
}

// onlyRow maps an update that matched no row to miss.
func onlyRow(res query.Result, miss error) error {
	err := query.ExpectOne(res)
	if errors.Is(err, store.ErrVersionConflict) {
		return miss
	}
	return err
}

var _ app.BranchRepo = branches{}

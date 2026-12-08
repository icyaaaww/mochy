package data

import (
	"context"
	"fmt"

	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store/query"
)

// reader implements app.Reader on one consistent snapshot per call,
// filtered by the row Owner.
type reader struct {
	read func(ctx context.Context, fn func(query.Q) error) error
}

func (r reader) Queue(ctx context.Context, o kernel.OwnerID, b kernel.BranchID) ([]domain.Item, error) {
	var out []domain.Item
	err := r.read(ctx, func(q query.Q) error {
		rows, err := q.Query(`SELECT `+itemCols+` FROM inbox_items WHERE owner = ? AND branch = ? AND state = ? ORDER BY seq`,
			string(o), string(b), string(domain.StatePending))
		vs, err := collect(rows, err, scanItem)
		for _, v := range vs {
			out = append(out, v.Item)
		}
		return err
	})
	return out, err
}

// ItemByID returns o's item id by primary key, app.ErrNotFound when there is none.
func (r reader) ItemByID(ctx context.Context, o kernel.OwnerID, id domain.ItemID) (domain.Item, error) {
	var out domain.Item
	err := r.read(ctx, func(q query.Q) error {
		v, err := scanItem(q.QueryRow(`SELECT `+itemCols+` FROM inbox_items WHERE id = ? AND owner = ?`,
			string(id), string(o)))
		out = v.Item
		return notFound(err, fmt.Sprintf("item %s", id))
	})
	return out, err
}

// Item returns o's item seq on b, app.ErrNotFound when there is none.
func (r reader) Item(ctx context.Context, o kernel.OwnerID, b kernel.BranchID, seq domain.Seq) (domain.Item, error) {
	var out domain.Item
	err := r.read(ctx, func(q query.Q) error {
		v, err := scanItem(q.QueryRow(`SELECT `+itemCols+` FROM inbox_items WHERE owner = ? AND branch = ? AND seq = ?`,
			string(o), string(b), int64(seq)))
		out = v.Item
		return notFound(err, fmt.Sprintf("item %d", seq))
	})
	return out, err
}

// Turns returns o's Turns on b the client lists: with a key only the one
// queued under it; otherwise the pending ones in Seq order, then the
// latest recentTurns settled ones, newest first, while their sizes add
// up to at most domain.MaxItemBytes.
func (r reader) Turns(ctx context.Context, o kernel.OwnerID, b kernel.BranchID, key domain.IdempotencyKey) ([]domain.Item, error) {
	var out []domain.Item
	err := r.read(ctx, func(q query.Q) error {
		if key != "" {
			return r.appendRows(&out, q, `owner = ? AND branch = ? AND kind = ? AND idem_key = ?`, string(o), string(b), string(domain.Turn), string(key))
		}
		if err := r.appendRows(&out, q, `owner = ? AND branch = ? AND kind = ? AND state = ? ORDER BY seq`,
			string(o), string(b), string(domain.Turn), string(domain.StatePending)); err != nil {
			return err
		}
		var settled []domain.Item
		if err := r.appendRows(&settled, q, `owner = ? AND branch = ? AND kind = ? AND state <> ? ORDER BY seq DESC LIMIT ?`,
			string(o), string(b), string(domain.Turn), string(domain.StatePending), recentTurns); err != nil {
			return err
		}
		budget := domain.MaxItemBytes
		for _, it := range settled {
			if budget -= it.Size(); budget < 0 {
				break
			}
			out = append(out, it)
		}
		return nil
	})
	return out, err
}

// recentTurns is how many settled Turns a listing returns at most.
const recentTurns = 20

func (r reader) appendRows(out *[]domain.Item, q query.Q, where string, args ...any) error {
	rows, err := q.Query(`SELECT `+itemCols+` FROM inbox_items WHERE `+where, args...)
	vs, err := collect(rows, err, scanItem)
	for _, v := range vs {
		*out = append(*out, v.Item)
	}
	return err
}

package data

import (
	"context"
	"errors"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/work/app"
	"github.com/mochyai/mochy/internal/work/domain"
)

// Get reads the item ref names and its attempt history.
func (s *Store) Get(ctx context.Context, ref app.ItemRef) (domain.Item, []domain.AttemptRecord, error) {
	var it domain.Item
	var recs []domain.AttemptRecord
	err := s.read(ctx, func(h store.Snapshot) error {
		q := query.Of(h)
		r, err := s.load(q, ref, false)
		if err != nil {
			return err
		}
		it = *r.it
		recs, err = s.readRecords(h, r.it.ID())
		return err
	})
	return it, recs, err
}

// Purge deletes up to limit terminal items of the kinds in specs whose
// retention, as snapshotted on the item, has passed, with their attempt
// logs; a Retention-0 item is kept forever. It forgets only the default
// "work:"+ID lease keys; a key still held keeps its item for a later
// round. Other keys (WriterKey, ...) belong to their owners.
func (s *Store) Purge(ctx context.Context, now time.Time, specs map[domain.KindName]domain.KindSpec, limit int) (int, error) {
	total := 0
	for kind := range specs {
		if total >= limit {
			break
		}
		n := 0
		err := s.inTx(ctx, func(ctx context.Context, tx store.Tx) error {
			var err error
			n, err = s.purgeKind(tx, kind, now, limit-total)
			return err
		})
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

func (s *Store) purgeKind(tx store.Tx, kind domain.KindName, now time.Time, limit int) (int, error) {
	rs, err := query.Of(tx).Query(`SELECT `+itemCols+` FROM work_items WHERE kind = ? AND purge_at <= ?
		ORDER BY purge_at LIMIT ?`+s.forUpdate(), string(kind), now, int64(limit))
	if err != nil {
		return 0, err
	}
	var rows []row
	for rs.Next() {
		r, err := scanItem(rs)
		if err != nil {
			rs.Close()
			return 0, err
		}
		rows = append(rows, r)
	}
	if err := errors.Join(rs.Err(), rs.Close()); err != nil {
		return 0, err
	}
	n := 0
	for _, r := range rows {
		if !r.it.Purgeable(now) {
			continue
		}
		if ok, err := s.forget(tx, r.it); err != nil {
			return n, err
		} else if !ok {
			continue
		}
		for _, q := range []string{
			`DELETE FROM work_attempts WHERE key = ?`,
			`DELETE FROM work_attempts_heads WHERE key = ?`,
			`DELETE FROM work_items WHERE id = ?`,
		} {
			if _, err := query.Of(tx).Exec(q, string(r.it.ID())); err != nil {
				return n, err
			}
		}
		n++
	}
	return n, nil
}

// forget drops the item's default lease row; false means it is still held.
func (s *Store) forget(tx store.Tx, it *domain.Item) (bool, error) {
	def, err := domain.FenceKeyFor(domain.KindSpec{}, it.ID(), nil)
	if err != nil || it.FenceKey() != def {
		return true, err
	}
	err = s.db.Leases().Forget(tx, def)
	if errors.Is(err, store.ErrLeaseHeld) {
		return false, nil
	}
	return err == nil, err
}

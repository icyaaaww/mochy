package data

import (
	"context"
	"errors"
	"strings"

	"github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// The methods below read one snapshot with no owner filter: their callers
// hold the branch fence. They are app.Snapshot, not app.Reader, which
// serves display.

var _ app.Snapshot = (*Store)(nil)

// Pending returns b's Pending Items in Seq order.
func (s *Store) Pending(ctx context.Context, b kernel.BranchID) ([]domain.Item, error) {
	var out []domain.Item
	err := s.db.Read(ctx, func(_ context.Context, rh store.Snapshot) error {
		var err error
		out, err = s.PendingAt(rh, b)
		return err
	})
	return out, err
}

// PendingAt returns b's Pending Items in Seq order on the caller's snapshot.
func (s *Store) PendingAt(sn store.Snapshot, b kernel.BranchID) ([]domain.Item, error) {
	vs, err := pendingItems(query.Of(sn), b)
	if err != nil {
		return nil, err
	}
	var out []domain.Item
	for _, v := range vs {
		out = append(out, v.Item)
	}
	return out, nil
}

// KeyPending reports whether o's item under key is Pending; the unique
// (owner, idem_key) index finds the one row.
func (s *Store) KeyPending(ctx context.Context, o kernel.OwnerID, key domain.IdempotencyKey) (bool, error) {
	var pending bool
	err := s.db.Read(ctx, func(_ context.Context, rh store.Snapshot) error {
		var state string
		err := query.Of(rh).QueryRow(`SELECT state FROM inbox_items WHERE owner = ? AND idem_key = ?`, string(o), string(key)).Scan(&state)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		pending = domain.ItemState(state) == domain.StatePending
		return err
	})
	return pending, err
}

// Claimed returns the items run claimed, in Seq order.
func (s *Store) Claimed(ctx context.Context, run kernel.RunID) ([]domain.Item, error) {
	var out []domain.Item
	err := s.db.Read(ctx, func(_ context.Context, rh store.Snapshot) error {
		rows, err := query.Of(rh).Query(`SELECT `+itemCols+` FROM inbox_items WHERE claimed_by = ? ORDER BY seq`, string(run))
		vs, err := collect(rows, err, scanItem)
		for _, v := range vs {
			out = append(out, v.Item)
		}
		return err
	})
	return out, err
}

// ClaimedMax is the highest Seq run claimed, 0 when it claimed nothing.
func (s *Store) ClaimedMax(ctx context.Context, run kernel.RunID) (domain.Seq, error) {
	var seq int64
	err := s.db.Read(ctx, func(_ context.Context, rh store.Snapshot) error {
		q := query.Of(rh)

		return q.QueryRow(`SELECT coalesce(max(seq), 0) FROM inbox_items WHERE claimed_by = ?`, string(run)).Scan(&seq)
	})
	return domain.Seq(seq), err
}

// Question returns app.ErrNotFound when id is unknown.
func (s *Store) Question(ctx context.Context, id domain.QuestionID) (domain.Question, error) {
	var out domain.Question
	err := s.db.Read(ctx, func(_ context.Context, rh store.Snapshot) error {
		q := query.Of(rh)

		var err error
		out, _, err = oneQuestion(q, "id = ?", string(id))
		return err
	})
	return out, err
}

// CallQuestions returns the questions run asked from toolCalls; calls that
// asked nothing are omitted.
func (s *Store) CallQuestions(ctx context.Context, run kernel.RunID, toolCalls []string) ([]domain.Question, error) {
	if len(toolCalls) == 0 {
		return nil, nil
	}
	args := []any{string(run)}
	for _, c := range toolCalls {
		args = append(args, c)
	}
	var out []domain.Question
	err := s.db.Read(ctx, func(_ context.Context, rh store.Snapshot) error {
		q := query.Of(rh)

		rows, err := q.Query(`SELECT `+questionCols+` FROM inbox_questions WHERE run_id = ? AND tool_call_id IN (?`+
			strings.Repeat(", ?", len(toolCalls)-1)+`) ORDER BY asked_at, id`, args...)
		vs, err := collect(rows, err, scanQuestion)
		for _, v := range vs {
			out = append(out, v.Question)
		}
		return err
	})
	return out, err
}

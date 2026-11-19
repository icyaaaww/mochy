package data

import (
	"context"
	"errors"
	"fmt"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// stopRepo keeps one execution_early_stops row per (owner, id). Start,
// and an admission that may only queue, write a row with an empty reason
// as their claim, so Record and ClaimStart meet on the same unique key:
// whichever inserts first wins, and the other sees its row.
type stopRepo struct{ u *unit }

// claimed is the reason of the row ClaimStart writes.
const claimed = ""

func (r stopRepo) Record(_ context.Context, owner kernel.OwnerID, id kernel.ExecID, reason domain.CancelReason) (bool, error) {
	if started, err := r.exists(id); err != nil || started {
		return started, err
	}
	inserted, err := r.insert(owner, id, string(reason))
	if err != nil || inserted {
		return false, err
	}
	prev, err := r.reason(owner, id)
	if err != nil || prev != claimed {
		return false, err
	}
	// The insert waited for the claim's Tx, which commits the execution
	// row with it when it starts one.
	started, err := r.exists(id)
	if err == nil && !started {
		err = fmt.Errorf("%w: %s", app.ErrStartClaimed, id)
	}
	return started, err
}

func (r stopRepo) ClaimStart(_ context.Context, owner kernel.OwnerID, id kernel.ExecID) (*domain.EarlyStop, bool, error) {
	inserted, err := r.insert(owner, id, claimed)
	if err != nil || inserted {
		return nil, inserted, err
	}
	prev, err := r.reason(owner, id)
	if err != nil || prev == claimed {
		return nil, false, err
	}
	return &domain.EarlyStop{Owner: owner, ExecID: id, Reason: domain.CancelReason(prev)}, false, nil
}

func (r stopRepo) insert(owner kernel.OwnerID, id kernel.ExecID, reason string) (bool, error) {
	res, err := query.Of(r.u.tx).Exec(`INSERT INTO execution_early_stops (owner, exec_id, reason, created_at)
		VALUES (?, ?, ?, `+dbNow(r.u.s.db.Engine())+`) ON CONFLICT DO NOTHING`, string(owner), string(id), reason)
	if err != nil {
		return false, err
	}
	return query.ExpectOne(res) == nil, nil
}

func (r stopRepo) reason(owner kernel.OwnerID, id kernel.ExecID) (string, error) {
	var reason string
	err := query.Of(r.u.tx).QueryRow(`SELECT reason FROM execution_early_stops WHERE owner = ? AND exec_id = ?`,
		string(owner), string(id)).Scan(&reason)
	return reason, mapErr(err)
}

func (r stopRepo) exists(id kernel.ExecID) (bool, error) {
	var one int64
	err := query.Of(r.u.tx).QueryRow(`SELECT 1 FROM execution_executions WHERE id = ?`, string(id)).Scan(&one)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

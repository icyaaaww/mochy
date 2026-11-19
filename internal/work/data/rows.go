package data

import (
	"fmt"
	"slices"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/work/domain"
)

// itemCols are the columns read back into an ItemSnapshot, in scan order.
const itemCols = `id, kind, dedupe_key, fence_key, payload, state, due, rerun_at, wait_gen,
	failures, seq, lease_gen, holder, started_at,
	wait_gen_at_claim, deadline, ended_at, version, ` + specCols

// specCols are the KindSpec snapshot, written once by insertItem.
const specCols = `spec_max_attempts, spec_backoff_base, spec_backoff_cap, spec_timeout,
	spec_retention, spec_keep_key`

// row is one work_items row: the item and its CAS version.
type row struct {
	it      *domain.Item
	version int64
}

type scanner interface{ Scan(...any) error }

func scanItem(sc scanner) (row, error) {
	var (
		s                                     domain.ItemSnapshot
		key, holder                           *string
		rerun, started, deadline, ended       *time.Time
		state, waitGen, failures, no, atClaim int64
		version, attempts                     int64
		base, ceil, timeout, retention        int64
	)
	err := sc.Scan(&s.ID, &s.Kind, &key, &s.FenceKey, &s.Payload, &state, &s.Due, &rerun, &waitGen,
		&failures, &no, &s.LastGen, &holder, &started,
		&atClaim, &deadline, &ended, &version, &attempts, &base, &ceil, &timeout, &retention, &s.Spec.KeepKey)
	if err != nil {
		return row{}, err
	}
	s.Key, s.State, s.WaitGen = domain.DedupeKey(text(key)), domain.ItemState(state), domain.WaitGen(waitGen)
	s.Failures, s.No = int(failures), domain.AttemptNo(no)
	s.RerunAt, s.EndedAt = timeOf(rerun), timeOf(ended)
	s.Spec.MaxAttempts = int(attempts)
	s.Spec.Backoff = domain.BackoffPolicy{Base: time.Duration(base) * time.Microsecond, Cap: time.Duration(ceil) * time.Microsecond}
	s.Spec.Timeout, s.Spec.Retention = time.Duration(timeout)*time.Microsecond, time.Duration(retention)*time.Microsecond
	if s.State == domain.Running {
		s.Attempt = &domain.Attempt{
			No: s.No, Lease: kernel.LeaseRef{Key: s.FenceKey, Gen: s.LastGen},
			Holder: domain.HolderID(text(holder)), StartedAt: timeOf(started),
			WaitGenAtClaim: domain.WaitGen(atClaim), Deadline: timeOf(deadline),
		}
	}
	it, err := domain.RestoreItem(s)
	if err != nil {
		return row{}, fmt.Errorf("work: item %s: %w", s.ID, err)
	}
	return row{it: it, version: version}, nil
}

// mutableArgs are the values of the columns a save rewrites, in the order
// of mutableSet.
func mutableArgs(it *domain.Item) []any {
	s := it.Snapshot()
	var holder, started, deadline any
	var atClaim int64
	if a := s.Attempt; a != nil {
		holder, started, deadline = string(a.Holder), a.StartedAt, nullTime(a.Deadline)
		atClaim = int64(a.WaitGenAtClaim)
	}
	purgeAt, _ := it.PurgeAt()
	return []any{int64(s.State), s.Due, nullTime(s.RerunAt), int64(s.WaitGen),
		int64(s.Failures), int64(s.No), s.LastGen, holder, started, atClaim, deadline,
		nullTime(s.EndedAt), nullTime(purgeAt)}
}

const mutableSet = `state = ?, due = ?, rerun_at = ?, wait_gen = ?,
	failures = ?, seq = ?, lease_gen = ?, holder = ?, started_at = ?,
	wait_gen_at_claim = ?, deadline = ?, ended_at = ?, purge_at = ?`

func specArgs(p domain.KindSpec) []any {
	return []any{int64(p.MaxAttempts), p.Backoff.Base.Microseconds(), p.Backoff.Cap.Microseconds(),
		p.Timeout.Microseconds(), p.Retention.Microseconds(), p.KeepKey}
}

func (s *Store) insertItem(tx store.Tx, it *domain.Item) (bool, error) {
	sn := it.Snapshot()
	args := slices.Concat([]any{string(sn.ID), string(sn.Kind), nullText(string(sn.Key)), sn.FenceKey, sn.Payload},
		mutableArgs(it), specArgs(sn.Spec))
	res, err := query.Of(tx).Exec(`INSERT INTO work_items (id, kind, dedupe_key, fence_key, payload, state, due,
		rerun_at, wait_gen, failures, seq, lease_gen, holder,
		started_at, wait_gen_at_claim, deadline, ended_at, purge_at, `+specCols+`, version)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1)
		ON CONFLICT DO NOTHING`, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// saveItem CASes the row at version.
func (s *Store) saveItem(tx store.Tx, r row) error {
	sn := r.it.Snapshot()
	args := append(mutableArgs(r.it), string(sn.ID), r.version)
	res, err := query.Of(tx).Exec(`UPDATE work_items SET `+mutableSet+`,
		version = version + 1 WHERE id = ? AND version = ?`, args...)
	if err != nil {
		return err
	}
	return query.ExpectOne(res)
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

func timeOf(p *time.Time) time.Time {
	if p == nil {
		return time.Time{}
	}
	return *p
}

func nullText(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func text(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

package data

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// Append moves the branch row from expected to next first, so a deleted
// branch or a lost race is told apart before the log is touched; then the
// writer's lease joins the Tx's fence set, the log is appended under it
// and the node index written.
func (r branches) Append(ctx context.Context, b kernel.BranchID, expected kernel.Seq, lease *kernel.LeaseRef, next domain.WriteView, cs []wire.Committed) error {
	tx, err := r.writeTx()
	if err != nil {
		return err
	}
	view, err := encodeView(next)
	if err != nil {
		return err
	}
	res, err := query.Of(tx).Exec("UPDATE conv_branches SET head = ?, leaf = ?, view = ? WHERE id = ? AND head = ? AND deleted = ?",
		next.Head, next.Leaf, view, b, expected, false)
	if err != nil {
		return err
	}
	if err := onlyRow(res, errMissed); errors.Is(err, errMissed) {
		return r.missed(ctx, b)
	} else if err != nil {
		return err
	}
	evs := make([]store.Event, len(cs))
	for i, c := range cs {
		if evs[i], err = encodeEntry(c.Entry); err != nil {
			return err
		}
		evs[i].At = c.At
	}
	logs := r.db.Logs()
	if lease != nil {
		if err := r.db.Leases().Check(tx, *lease); err != nil {
			return lostVerdict(tx, logs, logTable, string(b), *lease, err)
		}
	}
	if err := logs.Append(tx, logTable, []store.AppendItem{{Key: string(b), ExpectedSeq: expected, Events: evs}})[0].Err; err != nil {
		return err
	}
	for _, c := range cs {
		n, ok := c.Entry.(wire.Node)
		if !ok {
			continue
		}
		if _, err := query.Of(tx).Exec("INSERT INTO conv_nodes (id, branch, seq, closed, num, role) VALUES (?, ?, ?, ?, ?, ?)",
			n.ID, c.Ref.Branch, c.Ref.Seq, c.Closed, c.No, n.Role); err != nil {
			return err
		}
	}
	return nil
}

// errMissed marks a conditional update that matched no row.
var errMissed = errors.New("conversation/sqlstore: no row matched")

// missed rereads a row a conditional update did not match.
func (r branches) missed(ctx context.Context, b kernel.BranchID) error {
	v, err := r.WriteView(ctx, b)
	if err != nil {
		return err
	}
	if v.Deleted {
		return domain.ErrBranchDeleted
	}
	return domain.ErrSeqConflict
}

// ReadRange reads seqs from..to inclusive; a missing stream reads empty.
func (r branches) ReadRange(_ context.Context, b kernel.BranchID, from, to kernel.Seq) ([]wire.RawEntry, error) {
	from = max(from, 1)
	if to < from {
		return nil, nil
	}
	var out []wire.RawEntry
	for rec, err := range r.db.Logs().Range(r.h, logTable, string(b), from-1, to) {
		if err != nil {
			return nil, err
		}
		out = append(out, wire.RawEntry{Type: wire.EntryType{Kind: rec.Type, Version: rec.Ver}, Body: json.RawMessage(rec.Data)})
	}
	return out, nil
}

func encodeEntry(e wire.Entry) (store.Event, error) {
	raw, err := wire.Encode(e)
	if err != nil {
		return store.Event{}, err
	}
	return store.Event{Type: raw.Type.Kind, Ver: raw.Type.Version, Data: raw.Body}, nil
}

// MarkDeleted fails with ErrForkRace when a fork moved child_epoch since
// ifEpoch was read.
func (r branches) MarkDeleted(ctx context.Context, b kernel.BranchID, ifEpoch int64, at time.Time) error {
	tx, err := r.writeTx()
	if err != nil {
		return err
	}
	res, err := query.Of(tx).Exec("UPDATE conv_branches SET deleted = ?, deleted_at = ?, purge_at = ? WHERE id = ? AND child_epoch = ?",
		true, at, domain.PurgeDue(at), b, ifEpoch)
	if err != nil {
		return err
	}
	if err := onlyRow(res, errMissed); !errors.Is(err, errMissed) {
		if err != nil {
			return err
		}
		_, err = query.Of(tx).Exec("DELETE FROM branch_episodes WHERE branch_id = ?", b)
		return err
	}
	if _, err := r.WriteView(ctx, b); err != nil {
		return err
	}
	return app.ErrForkRace
}

// lostVerdict names why lease failed its Check before an append to key, as
// the per-append fence did: a missing stream, then a stream of another
// fence key (ErrFenceMismatch), else the Check's own error. It reads the
// head only on this failure path.
func lostVerdict(tx store.Tx, logs store.Logs, table, key string, lease kernel.LeaseRef, checked error) error {
	_, fk, err := logs.Head(tx, table, key)
	switch {
	case err != nil:
		return err
	case fk != lease.Key:
		return fmt.Errorf("%w: stream fenced by %q, ref of %q", store.ErrFenceMismatch, fk, lease.Key)
	}
	return checked
}

package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	domain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/store"
)

// Writes are the attempt's own writes on the run's root execution
// (D-r4-17): each method is one Tx opened Fenced by the write's lease
// (D-r3-4) that checks Expected: ErrFenced when the fence is gone,
// ErrSeqConflict when the head moved. None writes run state. A commit whose
// result is unknown is not retried; the attempt ends and a new gen redoes
// it from history. A stop on the root execution row is read in the same
// Tx: RecordResults then writes nothing unless every result is Cancelled,
// and CommitRound commits the round and returns its head with
// execdomain.ErrStopped, so no call of it is dispatched and no model call
// follows.
type Writes struct{ s Stores }

func NewWrites(s Stores) *Writes { return &Writes{s: s} }

// fenced maps a lost lease to ErrFenced.
func fenced(err error) error {
	if errors.Is(err, store.ErrLeaseLost) && !errors.Is(err, ErrFenced) {
		return fmt.Errorf("%w: %w", ErrFenced, err)
	}
	return err
}

// StreamStart is the opened generation and any interrupted output recovered
// into history before that generation replaced the old stream.
type StreamStart struct {
	Ref         domain.AttemptRef
	Head        kernel.Seq
	Recovered   *wire.Node
	RecoveredAt wire.NodeRef
	RecoveredNo int64
}

// Resume is what recovering an old generation's output needs: the run's
// last committed round, which that output is not, and who answers for it.
type Resume struct {
	After kernel.NodeID
	By    wire.Origin
}

// OpenStream preserves durable partial output and opens the new generation in
// one fenced transaction. A crash can leave both facts or neither.
func (c *Writes) OpenStream(ctx context.Context, w Write, round int, r Resume) (StreamStart, error) {
	var out StreamStart
	err := c.s.InTx(ctx, func(ctx context.Context, tx store.Tx, l *actapp.Listing) error {
		u := c.s.Exec.Unit(tx)
		if err := c.s.Exec.LockRoots(ctx, u, w.Exec); err != nil {
			return err
		}
		n, err := recoverStream(ctx, u.Stream(), w, r)
		if err != nil {
			return err
		}
		start := StreamStart{Ref: w.Ref, Head: w.Expected, Recovered: n}
		var kept kernel.NodeID
		if n != nil {
			committed, head, err := c.appendNodes(ctx, l, w, []wire.Node{*n})
			if err != nil {
				return err
			}
			start.Head, start.RecoveredAt, start.RecoveredNo, kept = head, committed[0].Ref, committed[0].No, n.ID
		}
		if _, err := c.s.Exec.OpenAttemptIn(ctx, u, w.Exec, w.Ref.Lease, round, false, nil, kept); err != nil {
			return err
		}
		tx.OnCommit(func() { out = start })
		return nil
	}, store.Fenced(w.Ref.Lease))
	return out, fenced(err)
}

// Emit writes ev to the stream OpenStream opened. It never blocks or
// fails: a rejected write returns the gen's zero cursor.
func (c *Writes) Emit(ref domain.AttemptRef, ev runevent.Event) kernel.Cursor {
	b, err := json.Marshal(ev)
	if err != nil {
		return kernel.Cursor{Gen: ref.Lease.Gen}
	}
	cur, err := c.s.Exec.EmitEvent(ref.Lease, b)
	if err != nil {
		return kernel.Cursor{Gen: ref.Lease.Gen}
	}
	return cur
}

// OpenRound writes the mark that opens round after the run's last
// committed assistant node (empty before its first), and returns its
// cursor; chunks emitted from then on are numbered with round, so a new
// gen voids only the round it restarts. Like Emit it never fails: a
// rejected write surfaces at the round's commit.
func (c *Writes) OpenRound(ref domain.AttemptRef, round int, after kernel.NodeID) kernel.Cursor {
	cur, err := c.s.Exec.OpenRound(ref.Lease, round, after)
	if err != nil {
		return kernel.Cursor{Gen: ref.Lease.Gen}
	}
	return cur
}

// roundTx is one try of a write's Tx.
type roundTx struct {
	c  *Writes
	tx store.Tx
	l  *actapp.Listing
	w  Write
	// stopping is the run's root execution's stop mark, read under the
	// root's lock when the write asked for it (lockRoot), with the
	// execution as read.
	stopping bool
	exec     *execdomain.Execution
}

// emit stages b on the root attempt's stream ahead of the cut, scoped to
// this try's Tx so a retry replaces rolled-back holds without dropping or
// duplicating events. b announces a row this Tx writes, so it is held until
// the cut commits it and no reader sees it before that row.
func (r *roundTx) emit(b []byte) error {
	_, err := r.c.s.Exec.EmitHeldIn(r.c.s.Exec.Unit(r.tx), r.w.Ref.Lease, b)
	return err
}

// cut writes the root attempt's unflushed chunks in the Tx.
func (r *roundTx) cut(ctx context.Context) error {
	a, err := r.c.root(r.w)
	if err != nil {
		return err
	}
	return r.c.s.Exec.CutRoundIn(ctx, r.c.s.Exec.Unit(r.tx), a)
}

// root is the run's root attempt OpenStream opened under w's lease.
func (c *Writes) root(w Write) (*execapp.Attempt, error) {
	a, ok := c.s.Exec.Live(w.Ref.Lease)
	if !ok {
		return nil, fmt.Errorf("%w: lease %s/%d", execdomain.ErrNoGenStart, w.Ref.Lease.Key, w.Ref.Lease.Gen)
	}
	return a, nil
}

// SegmentWrite is one compaction: Summary stands in for the path through
// UpTo, and Keep, the node after it, is where the path stays raw.
type SegmentWrite struct {
	UpTo    wire.NodeRef
	Keep    kernel.NodeID
	Summary string
}

// CommitSegment appends s after w.Expected, the head the summary was
// planned over, so a write since makes it ErrSeqConflict and writes
// nothing. It returns the head and Keep's message number.
func (c *Writes) CommitSegment(ctx context.Context, w Write, s SegmentWrite) (kernel.Seq, int64, error) {
	var head kernel.Seq
	var keep int64
	err := c.s.InTx(ctx, func(ctx context.Context, _ store.Tx, l *actapp.Listing) error {
		lease := w.Ref.Lease
		var err error
		head, keep, err = convapp.AppendSegment(ctx, c.s.conv(l), w.Branch, w.Expected, &lease, s.UpTo, s.Keep, s.Summary)
		if errors.Is(err, wire.ErrSeqConflict) {
			return fmt.Errorf("%w: %w", ErrSeqConflict, err)
		}
		return err
	}, store.Fenced(w.Ref.Lease))
	return head, keep, fenced(err)
}

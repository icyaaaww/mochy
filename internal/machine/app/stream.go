package app

import (
	"context"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/domain"
)

const bodyPage = 128

// stream yields one call's body to an Invoke consumer, from the memory
// waiter and then from the log, always in daemon seqs.
type stream struct {
	s     *Service
	id    domain.CallID
	wake  <-chan struct{}
	yield func(domain.BodyChunk, error) bool
	// last is the daemon seq of the last chunk yielded.
	last kernel.Seq
	// until is the caller's deadline; at it the stream settles the call.
	until        time.Time
	deadline     <-chan time.Time
	timer        kernel.Timer
	wrote        chan<- bool
	checkedProto bool
}

// emit yields ch; done is true when the consumer stopped or ch was the End,
// ended when ch was the End: a consumer that stops at it has seen the call
// end, so nothing cancels it.
func (st *stream) emit(ch domain.BodyChunk) (done, ended bool) {
	st.last = ch.Seq
	more := st.yield(ch, nil)
	return !more || ch.End != nil, ch.End != nil
}

// fromMemory reads a Local body from its waiter until End, or until
// the body moves to the log, then follows the log.
func (st *stream) fromMemory(ctx context.Context, w *waiter) bool {
	for {
		chunks, closed := w.take()
		for _, ch := range chunks {
			if done, ended := st.emit(ch); done {
				return ended
			}
		}
		if closed {
			return st.follow(ctx)
		}
		changed, ok := st.wait(ctx, w.notify)
		if !ok {
			return false
		}
		if changed {
			c, _, err := st.s.read.GetCall(ctx, st.id)
			if err != nil {
				st.yield(domain.BodyChunk{}, err)
				return false
			}
			if c.Ended() || !c.InMemoryBody() {
				w.close()
			}
		}
	}
}

// follow tails the body log until End, synthesizing End from the call's
// outcome when the call ended without one (settled, aborted).
func (st *stream) follow(ctx context.Context) bool {
	var after kernel.Seq
	for {
		chunks, c, err := st.read(ctx, after)
		if err != nil {
			st.yield(domain.BodyChunk{}, err)
			return false
		}
		if !st.checkedProto && c.WasDispatched() {
			st.checkedProto = true
			if st.wrote != nil {
				if m, _, merr := st.s.read.GetMachine(ctx, c.MachineID()); merr == nil &&
					m.ProtocolVersion().Major > 0 && !m.ProtocolVersion().AtLeast(domain.ProtoRelayWrote) {
					select {
					case st.wrote <- false:
					default:
					}
				}
			}
		}
		for _, ch := range chunks {
			after = ch.Seq
			ch.Seq = domain.DaemonSeq(c.BaseOffset(), ch.Seq)
			if ch.Seq <= st.last && ch.End == nil {
				continue // already delivered from memory
			}
			if done, ended := st.emit(ch); done {
				return ended
			}
		}
		if len(chunks) == bodyPage {
			continue
		}
		if c.Ended() {
			o := c.Outcome()
			_, ended := st.emit(domain.BodyChunk{Seq: st.last + 1, End: &o})
			return ended
		}
		if _, ok := st.wait(ctx, nil); !ok {
			return false
		}
	}
}

// read reads the body page first and the call after it, so a non-empty page
// is always seen with the base and end state committed with it. When the call
// is ended it reads the page again: chunks may have landed between the two
// reads, and once ended the log is final, so a short page then is the tail.
func (st *stream) read(ctx context.Context, after kernel.Seq) ([]domain.BodyChunk, *domain.Call, error) {
	chunks, err := st.s.read.ReadBody(ctx, st.id, after, bodyPage)
	if err != nil {
		return nil, nil, err
	}
	c, _, err := st.s.read.GetCall(ctx, st.id)
	if err != nil || !c.Ended() || len(chunks) == bodyPage {
		return chunks, c, err
	}
	chunks, err = st.s.read.ReadBody(ctx, st.id, after, bodyPage)
	return chunks, c, err
}

// wait blocks for the call topic, extra, the deadline or ctx. changed is
// true when the call row may have changed; ok is false when the stream must
// stop (the error was yielded).
func (st *stream) wait(ctx context.Context, extra <-chan struct{}) (changed, ok bool) {
	if st.timer == nil {
		st.timer = st.s.clock.NewTimer(st.until.Sub(st.s.clock.Now()))
		st.deadline = st.timer.C()
	}
	select {
	case <-ctx.Done():
		st.yield(domain.BodyChunk{}, ctx.Err())
		return false, false
	case <-st.wake:
		return true, true
	case <-extra:
		return false, true
	case <-st.deadline:
		st.deadline = nil
		if err := st.s.doJudging(ctx, st.settle(ctx)); err != nil {
			st.yield(domain.BodyChunk{}, err)
			return false, false
		}
		return true, true
	}
}

// settle ends the call if its deadline passed, as Sweep would.
func (st *stream) settle(ctx context.Context) func(Tx) error {
	return func(tx Tx) error {
		c, _, err := tx.GetCall(ctx, st.id)
		if err != nil {
			return err
		}
		_, hv, err := st.s.viewOf(ctx, tx, c.MachineID())
		if err != nil {
			return err
		}
		return st.s.settleCall(ctx, tx, st.id, hv)
	}
}

func (st *stream) stop() {
	if st.timer != nil {
		st.timer.Stop()
	}
}

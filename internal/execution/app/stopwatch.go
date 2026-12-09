package app

import (
	"context"
	"sync"
	"time"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// StopTopic is the Hint every move to stopping publishes, with the
// execution id as payload.
const StopTopic = "execution.stopping"

// StopWatch is the process's one way a stop reaches a running attempt
// (D-r4-16). An attempt registers its execution with Watch before it reads
// the execution row, so a stop committed after that read is seen here and
// one committed before it is seen by the read. A stop this process commits
// cancels the attempt on commit; a peer's arrives as a StopTopic Hint
// naming the execution; a lost Hint comes back as a Resync, on which one
// query rereads every execution watched here. Nothing polls; only a reread
// that failed is tried again (Start).
type StopWatch struct {
	s       *Service
	mu      sync.Mutex
	watches map[kernel.ExecID]map[*watch]struct{}
}

// watch is one attempt; owner is the owner it runs for, which an
// unrecorded stop checks (Cancel). public is set only after the attempt has
// verified the run record is not hidden so PublicOnly unrecorded stops never
// interrupt a hidden run during a store outage.
type watch struct {
	owner  kernel.OwnerID
	public bool
	cancel context.CancelCauseFunc
}

func newStopWatch(s *Service) *StopWatch {
	return &StopWatch{s: s, watches: map[kernel.ExecID]map[*watch]struct{}{}}
}

// Watch derives the attempt ctx of exec, run for owner: it is cancelled
// with the stop's cause, domain.Stopped of its reason, once exec is
// stopping. release drops the watch and cancels the ctx with
// context.Canceled.
func (w *StopWatch) Watch(ctx context.Context, exec kernel.ExecID, owner kernel.OwnerID) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	e := &watch{owner: owner, cancel: cancel}
	w.mu.Lock()
	if w.watches[exec] == nil {
		w.watches[exec] = map[*watch]struct{}{}
	}
	w.watches[exec][e] = struct{}{}
	w.mu.Unlock()
	return ctx, func() {
		w.mu.Lock()
		delete(w.watches[exec], e)
		if len(w.watches[exec]) == 0 {
			delete(w.watches, exec)
		}
		w.mu.Unlock()
		cancel(context.Canceled)
	}
}

// MarkPublic records that exec's local attempt has loaded its run record and
// confirmed it is visible to public stop endpoints.
func (w *StopWatch) MarkPublic(exec kernel.ExecID) {
	w.mu.Lock()
	for e := range w.watches[exec] {
		e.public = true
	}
	w.mu.Unlock()
}

// Start subscribes to StopTopic before it returns, then serves it until
// ctx ends. A reread that failed is tried again after kernel.ReadRetryDelay,
// until one succeeds: the stop it missed has no Hint left to bring it.
func (w *StopWatch) Start(ctx context.Context) {
	hints := w.s.d.Hints.Subscribe(ctx, StopTopic)
	go w.serve(ctx, hints)
}

func (w *StopWatch) serve(ctx context.Context, hints <-chan store.Hint) {
	var retry kernel.Timer
	var retryC <-chan time.Time
	defer func() {
		if retry != nil {
			retry.Stop()
		}
	}()
	failures := 0
	reread := func() {
		if w.reread(ctx) {
			failures, retryC = 0, nil
			return
		}
		failures++
		if retry != nil {
			retry.Stop()
		}
		retry = w.s.d.Clock.NewTimer(kernel.ReadRetryDelay(failures))
		retryC = retry.C()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case h, ok := <-hints:
			if !ok {
				return
			}
			if h.IsResync() || w.watched(kernel.ExecID(h.Payload)) {
				reread()
			}
		case <-retryC:
			reread()
		}
	}
}

func (w *StopWatch) watched(id kernel.ExecID) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.watches[id]) > 0
}

// reread stops every watched execution the store has as stopping. It
// reports false when the read failed and has to be tried again.
func (w *StopWatch) reread(ctx context.Context) bool {
	w.mu.Lock()
	ids := make([]kernel.ExecID, 0, len(w.watches))
	for id := range w.watches {
		ids = append(ids, id)
	}
	w.mu.Unlock()
	if len(ids) == 0 {
		return true
	}
	var stopping map[kernel.ExecID]domain.CancelReason
	err := w.s.do(ctx, func(u Unit) error {
		var err error
		stopping, err = u.Executions().Stopping(ctx, ids)
		return err
	})
	if err != nil {
		return false
	}
	for id, r := range stopping {
		w.stopped(id, r)
	}
	return true
}

// stopped cancels the attempts watching id with r's cause.
func (w *StopWatch) stopped(id kernel.ExecID, r domain.CancelReason) {
	w.stop(id, r, func(*watch) bool { return true })
}

// stoppedFor cancels only the attempts watching id for owner: a stop the
// store did not record has not checked who owns id.
func (w *StopWatch) stoppedFor(id kernel.ExecID, owner kernel.OwnerID, r domain.CancelReason) {
	w.stop(id, r, func(e *watch) bool { return e.owner == owner })
}

// stoppedPublicFor cancels only locally watched attempts for owner that were
// already confirmed public when their attempt loaded the run record.
func (w *StopWatch) stoppedPublicFor(id kernel.ExecID, owner kernel.OwnerID, r domain.CancelReason) {
	w.stop(id, r, func(e *watch) bool { return e.owner == owner && e.public })
}

func (w *StopWatch) stop(id kernel.ExecID, r domain.CancelReason, match func(*watch) bool) {
	w.mu.Lock()
	es := make([]*watch, 0, len(w.watches[id]))
	for e := range w.watches[id] {
		if match(e) {
			es = append(es, e)
		}
	}
	w.mu.Unlock()
	for _, e := range es {
		e.cancel(r.Stop())
	}
}

// Watch is StopWatch().Watch.
func (s *Service) Watch(ctx context.Context, exec kernel.ExecID, owner kernel.OwnerID) (context.Context, func()) {
	return s.stops.Watch(ctx, exec, owner)
}

// MarkPublic is StopWatch().MarkPublic.
func (s *Service) MarkPublic(exec kernel.ExecID) {
	s.stops.MarkPublic(exec)
}

// Stopping reads exec's row once: its stop cause, domain.Stopped of its
// reason, when it is stopping, else nil; an absent exec is not stopping.
// An attempt calls it after Watch (D-r4-2).
func (s *Service) Stopping(ctx context.Context, exec kernel.ExecID) (stop error, err error) {
	err = s.do(ctx, func(u Unit) error {
		m, err := u.Executions().Stopping(ctx, []kernel.ExecID{exec})
		if r, ok := m[exec]; ok {
			stop = r.Stop()
		}
		return err
	})
	return stop, err
}

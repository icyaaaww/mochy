package storetest

import (
	"context"
	"fmt"
	"sync"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/app"
)

// CommitFault wraps a provider's Engine so a test can make a write COMMIT
// fail the way a real one does: with apply it commits and then reports
// the error (an acknowledgement lost after COMMIT), without it rolls back
// and reports the error. A provider's in-package test opens its DB over
// Wrap and hands the cases the CommitFault (RunRedo); any other test opens
// its stores over matrix.Fault(f) (or matrix.Wrap(f.Wrap)).
//
// Arm faults the next write COMMIT of the DB, whoever makes it. Once, At
// and Every fault only the Txs InTx runs under the ctx they return, so a
// batcher, a lease renewal or a worker committing in the background
// cannot take the fault meant for the use case under test:
//
//	f := &storetest.CommitFault{}
//	matrix.Run(t, migs, func(t *testing.T, db store.DB) {
//		svc := newService(db)
//		// every Tx of Send fails its first COMMIT retryably; InTx redoes it
//		if err := svc.Send(f.Every(ctx), cmd); err != nil { t.Fatal(err) }
//		if f.Failed() == 0 { t.Fatal("Send committed nothing") }
//		// ... assert each effect happened exactly once ...
//	}, matrix.Fault(f))
type CommitFault struct {
	mu     sync.Mutex
	next   armed // Arm's fault, taken by the next write COMMIT
	failed int
}

// armed is one fault: err, whether the writes land first, and then, run
// after the fault and before InTx decides.
type armed struct {
	err   error
	apply bool
	then  func()
}

// scope is the fault of the Txs under one ctx At, Once or Every returned.
type scope struct {
	f     *CommitFault
	fault armed
	// at is the position, among the scoped write COMMITs, of the one that
	// takes fault, and n how many there have been (not under Every).
	at, n int
	every bool
	// redo, under Every, marks that the last scoped COMMIT was faulted, so
	// the next one is its redo and passes.
	redo bool
}

// faultKey keys a ctx's scope; the CommitFault in it tells two faults
// apart.
type faultKey struct{ f *CommitFault }

// Wrap is the engine wrapper a provider applies when opening.
func (f *CommitFault) Wrap(e app.Engine) app.Engine { return faultEngine{e, f} }

// Arm makes the next write COMMIT of the DB fail with err; apply commits
// the writes first. then, when set, runs after the fault.
func (f *CommitFault) Arm(err error, apply bool, then func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next = armed{err, apply, then}
}

// Once returns ctx scoped to f: the first write COMMIT of a Tx run under
// it fails with err (apply commits the writes first; then, when set, runs
// after the fault) and later ones pass. An Arm pending at the same time
// is taken first.
func (f *CommitFault) Once(ctx context.Context, err error, apply bool, then func()) context.Context {
	return f.At(ctx, 1, err, apply, then)
}

// At is Once for the k-th write COMMIT (from 1) of the Txs run under the
// returned ctx, however many Txs make them: a use case that commits in
// two Txs where one was meant is faulted at its second, which Once never
// reaches. The COMMITs before it land. A COMMIT that fails retryably is
// redone, and the redo is the next position; a COMMIT an Arm takes is not
// counted. The Txs under ctx must run one after another, as one use case
// runs them: positions follow the order of the COMMITs.
func (f *CommitFault) At(ctx context.Context, k int, err error, apply bool, then func()) context.Context {
	return context.WithValue(ctx, faultKey{f}, &scope{f: f, fault: armed{err, apply, then}, at: k})
}

// EachCommit runs a use case once for each write COMMIT it makes, failing
// the k-th (At) in the k-th run, and once more past its last, which runs
// clean. It returns how many COMMITs the use case makes: 0 means it never
// reached one, and a test asserts that, or it passes without exercising
// what it means to fail. use gets the run's ctx, its k and reached, which
// tells whether the run made its k-th COMMIT, so use knows whether to
// expect the error. A failed run must leave the state the next one starts
// from as it found it, or use opens fresh state for each run.
func (f *CommitFault) EachCommit(ctx context.Context, err error, apply bool, use func(ctx context.Context, k int, reached func() bool)) int {
	for k := 1; ; k++ {
		kctx := f.At(ctx, k, err, apply, nil)
		s := kctx.Value(faultKey{f}).(*scope)
		use(kctx, k, s.reached)
		if !s.reached() {
			return k - 1
		}
	}
}

// Every returns ctx scoped to f: each Tx run under it fails its first
// write COMMIT with a rolled-back ErrRetryable, and its redo passes. So
// every Tx of a use case called with ctx runs twice and commits once,
// which is how a test shows its effects happen exactly once under InTx's
// redo. The Txs under ctx must run one after another, as one use case
// runs them; a ctx handed to concurrent goroutines needs one Every each.
func (f *CommitFault) Every(ctx context.Context) context.Context {
	busy := fmt.Errorf("%w: storetest.CommitFault.Every", store.ErrRetryable)
	return context.WithValue(ctx, faultKey{f}, &scope{f: f, fault: armed{err: busy}, every: true})
}

// Failed reports how many COMMITs f has faulted, Arm, Once, At and Every
// together. A test asserts it is non-zero, so a use case that never
// reached COMMIT cannot pass as having survived the fault.
func (f *CommitFault) Failed() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.failed
}

// take returns the fault of a COMMIT whose Tx was begun under s (nil when
// it was not scoped): Arm's first, else s's.
func (f *CommitFault) take(s *scope) armed {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.next
	f.next = armed{}
	if a.err == nil && s != nil {
		a = s.take()
	}
	if a.err != nil {
		f.failed++
	}
	return a
}

// reached reports whether the scope has seen its at-th COMMIT.
func (s *scope) reached() bool {
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	return s.n >= s.at
}

// take is called under f.mu.
func (s *scope) take() armed {
	if !s.every {
		if s.n++; s.n != s.at {
			return armed{}
		}
		return s.fault
	}
	if s.redo {
		s.redo = false
		return armed{}
	}
	s.redo = true
	return s.fault
}

type faultEngine struct {
	inner app.Engine
	f     *CommitFault
}

func (e faultEngine) BeginRead(ctx context.Context) (app.EngineTx, error) {
	return e.inner.BeginRead(ctx)
}
func (e faultEngine) Engine() store.Engine { return e.inner.Engine() }
func (e faultEngine) Close() error         { return e.inner.Close() }

func (e faultEngine) Begin(ctx context.Context) (app.EngineTx, error) {
	tx, err := e.inner.Begin(ctx)
	if err != nil {
		return nil, err
	}
	s, _ := ctx.Value(faultKey{e.f}).(*scope)
	return faultTx{tx, e.f, s}, nil
}

type faultTx struct {
	app.EngineTx
	f *CommitFault
	s *scope
}

func (t faultTx) Commit() error {
	a := t.f.take(t.s)
	if a.err == nil {
		return t.EngineTx.Commit()
	}
	if a.apply {
		if err := t.EngineTx.Commit(); err != nil {
			return err
		}
	} else if err := t.EngineTx.Rollback(); err != nil {
		return err
	}
	if a.then != nil {
		a.then()
	}
	return a.err
}

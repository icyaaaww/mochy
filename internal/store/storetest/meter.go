package storetest

import (
	"context"
	"sync/atomic"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/app"
	"github.com/mochyai/mochy/internal/store/query"
)

// Meter counts what the Txs run under a ctx from Watch ask of the engine:
// the Txs, their statements and the rows those statements return. A test
// asserts a cost the code must keep (a flush's statements do not grow with
// its rows, a takeover reads no more after ten rounds than after one)
// without a clock; unwatched Txs, a liveness renewal among them, are not
// counted, so the numbers are the workload's alone.
//
//	var m storetest.Meter
//	matrix.Run(t, migs, func(t *testing.T, db store.DB) {
//		before := m.Counts()
//		_ = svc.Read(m.Watch(ctx), id)
//		cost := m.Counts().Sub(before)
//	}, matrix.Wrap(m.Wrap))
//
// A statement is an Exec, Query or QueryRow call; BEGIN and COMMIT are
// not. A row is counted when the caller reads it: a Next that returned
// true, a QueryRow that found one.
type Meter struct{ txs, stmts, rows atomic.Int64 }

// MeterCounts is a snapshot of a Meter.
type MeterCounts struct{ Txs, Statements, Rows int64 }

// Sub is the counts after c's snapshot until o.
func (o MeterCounts) Sub(c MeterCounts) MeterCounts {
	return MeterCounts{o.Txs - c.Txs, o.Statements - c.Statements, o.Rows - c.Rows}
}

type meterKey struct{ m *Meter }

// Watch returns ctx marked so the Txs run under it count.
func (m *Meter) Watch(ctx context.Context) context.Context {
	return context.WithValue(ctx, meterKey{m}, true)
}

// Counts returns the counts so far.
func (m *Meter) Counts() MeterCounts {
	return MeterCounts{m.txs.Load(), m.stmts.Load(), m.rows.Load()}
}

// Wrap is the engine wrapper, for matrix.Wrap or a provider's OpenWrapped.
func (m *Meter) Wrap(e app.Engine) app.Engine { return meterEngine{e, m} }

type meterEngine struct {
	inner app.Engine
	m     *Meter
}

func (e meterEngine) Engine() store.Engine { return e.inner.Engine() }
func (e meterEngine) Close() error         { return e.inner.Close() }

func (e meterEngine) Begin(ctx context.Context) (app.EngineTx, error) {
	return e.begin(ctx, e.inner.Begin)
}

func (e meterEngine) BeginRead(ctx context.Context) (app.EngineTx, error) {
	return e.begin(ctx, e.inner.BeginRead)
}

func (e meterEngine) begin(ctx context.Context, begin func(context.Context) (app.EngineTx, error)) (app.EngineTx, error) {
	tx, err := begin(ctx)
	if err != nil || ctx.Value(meterKey{e.m}) == nil {
		return tx, err
	}
	e.m.txs.Add(1)
	return meterTx{tx, e.m}, nil
}

type meterTx struct {
	app.EngineTx
	m *Meter
}

func (t meterTx) Exec(sql string, args ...any) (query.Result, error) {
	t.m.stmts.Add(1)
	return t.EngineTx.Exec(sql, args...)
}

func (t meterTx) Query(sql string, args ...any) (query.Rows, error) {
	t.m.stmts.Add(1)
	rs, err := t.EngineTx.Query(sql, args...)
	if err != nil {
		return nil, err
	}
	return meterRows{rs, t.m}, nil
}

func (t meterTx) QueryRow(sql string, args ...any) query.Row {
	t.m.stmts.Add(1)
	return meterRow{t.EngineTx.QueryRow(sql, args...), t.m}
}

type meterRows struct {
	query.Rows
	m *Meter
}

func (r meterRows) Next() bool {
	ok := r.Rows.Next()
	if ok {
		r.m.rows.Add(1)
	}
	return ok
}

type meterRow struct {
	query.Row
	m *Meter
}

func (r meterRow) Scan(dest ...any) error {
	err := r.Row.Scan(dest...)
	if err == nil {
		r.m.rows.Add(1)
	}
	return err
}

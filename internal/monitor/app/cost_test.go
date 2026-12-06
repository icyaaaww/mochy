package app_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/monitor/domain"
	"github.com/mochyai/mochy/internal/store"
	storeapp "github.com/mochyai/mochy/internal/store/app"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// The columns of a cost: what one step asks of the store, its write Txs
// and read snapshots apart, and of the world it checks in.
const (
	cWrites = iota
	cWriteStmts
	cReads
	cReadStmts
	cRows
	cOpens
	cStarts
	cReadCalls
	cKills
	cReleases
	nCols
)

var costCols = [nCols]string{"write Tx", "write stmts", "read snapshots", "read stmts", "rows",
	"OpenTarget", "Start", "Read", "Kill", "Release"}

type cost [nCols]int64

func (c cost) sub(o cost) cost {
	for i := range c {
		c[i] -= o[i]
	}
	return c
}

func (c cost) add(o cost) cost {
	for i := range c {
		c[i] += o[i]
	}
	return c
}

// monitorBudget is the most each step may cost, per engine: a column
// that grows fails the test. Columns are in costCols order: write Txs,
// their statements, read snapshots, their statements, rows read, then the
// world's OpenTarget, Start, Read, Kill and Release calls (a Read that
// waits counts once per wake). The tick rows
// are steady state: the monitor's previous tick committed, so its Fire
// releases that tick's record again before it starts its own. The engines
// differ in create only: PG locks the user's conversation with a
// statement of its own.
var monitorBudget = map[store.Engine]map[string]cost{
	store.EngineSQLite: stepBudget(cost{1, 10, 1, 1, 6}),
	store.EnginePG:     stepBudget(cost{1, 11, 1, 1, 7}),
}

func stepBudget(create cost) map[string]cost {
	claim := cost{1, 5, 1, 4, 6}
	superseded := cost{1, 2, 0, 0, 1}
	return map[string]cost{
		"create":                      create,
		"quiet tick: claim":           claim,
		"quiet tick: Fire":            {1, 8, 2, 2, 6, 1, 1, 1, 0, 2},
		"quiet tick: end":             superseded,
		"quiet tick: total":           {3, 15, 3, 6, 13, 1, 1, 1, 0, 2},
		"delivering tick: claim":      claim,
		"delivering tick: Fire":       {1, 17, 2, 2, 13, 1, 1, 1, 0, 2},
		"delivering tick: end":        superseded,
		"delivering tick: total":      {3, 24, 3, 6, 20, 1, 1, 1, 0, 2},
		"stop, item voided":           {1, 12, 0, 0, 8},
		"stop, item woken":            {1, 9, 0, 0, 7},
		"close after the stop: claim": claim,
		"close after the stop: Fire":  {1, 8, 1, 1, 5, 1, 0, 0, 0, 2},
		"close after the stop: end":   superseded,
		"close after the stop: total": {3, 15, 2, 5, 12, 1, 0, 0, 0, 2},
		"stream delivery":             {1, 12, 1, 1, 9, 0, 0, 3, 0, 0},
		"stream idle check":           {0, 0, 2, 2, 2, 1},
	}
}

// TestMonitorCost measures a create, a quiet and a delivering tick of a
// monitor with a fast command, and a stop before and after its first tick,
// with the close that follows the latter, then a stream's first delivery
// of a line (the poll for its last notice, and the commit that clears the
// item's failures) and the check of its row and world a quiet minute
// makes; a tick is the claim loop's Candidates and Acquire, the Fire, and
// the runner's End after it. Each step runs on an instance of its own of
// each engine. The world is the fake one, so its columns count calls, and
// OpenTarget and Roots, faked here, add nothing to the store columns.
func TestMonitorCost(t *testing.T) {
	var m costMeter
	rows := map[store.Engine][]string{}
	step := func(name string, fn func(p *probe, check func(name string, got cost))) {
		t.Run(name, func(t *testing.T) {
			matrix.Run(t, migrations, func(t *testing.T, db store.DB) {
				e := db.Engine()
				fn(newProbe(t, db, &m), func(name string, got cost) {
					t.Helper()
					rows[e] = append(rows[e], row(name, got))
					want, ok := monitorBudget[e][name]
					if !ok {
						t.Errorf("%s: no budget", name)
						return
					}
					for i := range got {
						if got[i] > want[i] {
							t.Errorf("%s: %s %d, budget %d", name, costCols[i], got[i], want[i])
						}
					}
				})
			}, m.opts()...)
		})
	}
	tick := func(p *probe, check func(string, cost), name string) {
		p.f.t.Helper()
		claim, fire, end := p.tick()
		check(name+": claim", claim)
		check(name+": Fire", fire)
		check(name+": end", end)
		check(name+": total", claim.add(fire).add(end))
	}

	step("create", func(p *probe, check func(string, cost)) {
		check("create", p.measure(func(ctx context.Context) { p.create(ctx, "c1") }))
	})
	step("quiet tick", func(p *probe, check func(string, cost)) {
		mon := p.create(p.f.ctx(), "c1")
		p.f.fireAt(mon.ID)
		p.f.to(p.f.row(mon.ID).NextAt)
		tick(p, check, "quiet tick")
		if n := len(p.f.notices(branch)); n != 0 {
			p.f.t.Fatalf("a quiet tick left %d notices", n)
		}
	})
	step("delivering tick", func(p *probe, check func(string, cost)) {
		mon := p.create(p.f.ctx(), "c1")
		p.f.fireAt(mon.ID)
		p.f.world.script("check", run{out: "failed\n"})
		p.f.to(p.f.row(mon.ID).NextAt)
		tick(p, check, "delivering tick")
		if n := len(p.f.notices(branch)); n != 1 {
			p.f.t.Fatalf("a delivering tick left %d notices, want 1", n)
		}
	})
	step("stop before a tick", func(p *probe, check func(string, cost)) {
		mon := p.create(p.f.ctx(), "c1")
		check("stop, item voided", p.measure(func(ctx context.Context) { p.stop(ctx, mon.ID) }))
		if _, ok := p.f.claim(); ok {
			p.f.t.Fatal("a voided monitor left a claimable item")
		}
	})
	step("stop after a tick", func(p *probe, check func(string, cost)) {
		mon := p.create(p.f.ctx(), "c1")
		p.f.fireAt(mon.ID)
		p.f.to(mon.NextAt.Add(10 * time.Second))
		check("stop, item woken", p.measure(func(ctx context.Context) { p.stop(ctx, mon.ID) }))
		tick(p, check, "close after the stop")
		p.f.noLiveItem(mon.ID)
	})

	step("stream", func(p *probe, check func(string, cost)) {
		f := p.f
		f.world.script("follow", run{hang: true})
		mon := f.create(f.in("c1", streamOf("follow")))
		key := domain.StreamKey(mon.ID)
		in, _ := f.claim()
		ctx, cancel := context.WithCancel(p.m.watch(f.ctx()))
		out := make(chan workdomain.Outcome, 1)
		reg, _ := f.reg.Lookup(domain.KindStream)
		go func() { out <- reg.Handler.Handle(ctx, in) }()
		f.waitTimer(start.Add(domain.StreamRecheck))
		before := p.snap()
		f.world.emitRead(f.t, key, "news\n")
		f.waitTimer(start.Add(domain.StreamPoll))
		f.to(start.Add(domain.StreamPoll))
		f.waitTimer(start.Add(domain.StreamRecheck))
		check("stream delivery", p.snap().sub(before))
		if n := len(f.notices(branch)); n != 1 {
			f.t.Fatalf("the delivery left %d notices, want 1", n)
		}
		before = p.snap()
		f.to(start.Add(domain.StreamRecheck))
		f.waitTimer(start.Add(2 * domain.StreamRecheck))
		check("stream idle check", p.snap().sub(before))
		cancel()
		<-out
	})

	for _, e := range []store.Engine{store.EngineSQLite, store.EnginePG} {
		if len(rows[e]) > 0 {
			t.Logf("monitor cost on %s\n%s", e, table(rows[e]))
		}
	}
}

// probe measures the steps of one fixture whose monitors check "check",
// a command that prints nothing and exits 0 until it is scripted again.
type probe struct {
	f     *fx
	m     *costMeter
	reads atomic.Int64 // the world's Read calls
}

func newProbe(t *testing.T, db store.DB, m *costMeter) *probe {
	p := &probe{f: newFx(t, db), m: m}
	p.f.world.readHook = func(execenv.StartKey, int64) error { p.reads.Add(1); return nil }
	p.f.world.script("check", run{})
	return p
}

// measure is what fn asks of the store and the world on the ctx it is
// given.
func (p *probe) measure(fn func(ctx context.Context)) cost {
	p.f.t.Helper()
	before := p.snap()
	fn(p.m.watch(p.f.ctx()))
	return p.snap().sub(before)
}

func (p *probe) snap() cost {
	all, reads := p.m.store.Counts(), p.m.reads.counts()
	var c cost
	c[cWrites], c[cWriteStmts] = all.Txs-reads.Txs, all.Statements-reads.Statements
	c[cReads], c[cReadStmts], c[cRows] = reads.Txs, reads.Statements, all.Rows
	c[cReadCalls] = p.reads.Load()
	p.f.targets.mu.Lock()
	c[cOpens] = int64(p.f.targets.opens)
	p.f.targets.mu.Unlock()
	for _, call := range p.f.world.calls() {
		switch verb, _, _ := strings.Cut(call, " "); verb {
		case "start":
			c[cStarts]++
		case "kill":
			c[cKills]++
		case "release":
			c[cReleases]++
		}
	}
	return c
}

// create is a recurring monitor of "check" every minute, made by call
// exec on ctx.
func (p *probe) create(ctx context.Context, exec string) domain.Monitor {
	p.f.t.Helper()
	mon, err := p.f.svc.Create(ctx, p.f.in(exec, every(everyMinute, "check")))
	if err != nil {
		p.f.t.Fatalf("create: %v", err)
	}
	return mon
}

func (p *probe) stop(ctx context.Context, id domain.ID) {
	p.f.t.Helper()
	if _, err := p.f.svc.Stop(ctx, toolReach, id); err != nil {
		p.f.t.Fatalf("stop: %v", err)
	}
}

// tick measures one tick of the one due monitor.fire item as the work
// process runs it: the claim loop's Candidates and Acquire under the
// item's held fence key, the Fire on that ctx, and the runner's End after
// it, superseded when the Fire's commit ended the attempt itself.
func (p *probe) tick() (claim, fire, end cost) {
	f := p.f
	f.t.Helper()
	spec, _ := f.reg.Spec(domain.KindFire)
	var (
		held context.Context
		in   workapp.AttemptInput
	)
	claim = p.measure(func(ctx context.Context) {
		r, err := f.work.Candidates(ctx, []workdomain.KindName{domain.KindFire}, f.clock.Now(), 100)
		if err != nil {
			f.t.Fatal(err)
		}
		views := append(r.Takeovers, r.Due...)
		if len(views) != 1 {
			f.t.Fatalf("%d claimable items, want 1", len(views))
		}
		var done func()
		held, done = f.db.Process().Hold(ctx, views[0].FenceKey)
		f.t.Cleanup(done)
		if in, err = f.work.Acquire(held, views[0].ID, f.clock.Now(), spec); err != nil {
			f.t.Fatalf("acquire: %v", err)
		}
		in.Yield = make(chan struct{})
	})
	reg, _ := f.reg.Lookup(domain.KindFire)
	var out workdomain.Outcome
	fire = p.measure(func(context.Context) { out = reg.Handler.Handle(held, in) })
	if out.Kind != workdomain.OutcomeSucceeded {
		f.t.Fatalf("tick outcome %+v", out)
	}
	end = p.measure(func(context.Context) {
		_, err := f.work.End(context.WithoutCancel(held), in.No, in.Lease, out, f.clock.Now(), spec)
		if err != nil && !errors.Is(err, workdomain.ErrStaleAttempt) {
			f.t.Fatalf("end: %v", err)
		}
	})
	return claim, fire, end
}

func row(name string, c cost) string {
	var b strings.Builder
	b.WriteString("| " + name)
	for _, v := range c {
		fmt.Fprintf(&b, " | %d", v)
	}
	return b.String() + " |"
}

func table(rows []string) string {
	head := "| step | " + strings.Join(costCols[:], " | ") + " |"
	sep := "|---" + strings.Repeat("|---:", nCols) + "|"
	return strings.Join(append([]string{head, sep}, rows...), "\n")
}

// costMeter counts the Txs a probe watches: storetest.Meter all of them,
// snapshotMeter the read snapshots among them.
type costMeter struct {
	store storetest.Meter
	reads snapshotMeter
}

func (m *costMeter) opts() []matrix.Option {
	return []matrix.Option{matrix.Wrap(m.store.Wrap), matrix.Wrap(m.reads.wrap)}
}

func (m *costMeter) watch(ctx context.Context) context.Context {
	return m.reads.watch(m.store.Watch(ctx))
}

// snapshotMeter counts the read snapshots begun under a ctx from watch,
// and their statements, as storetest.Meter counts.
type snapshotMeter struct{ txs, stmts atomic.Int64 }

type snapshotKey struct{ m *snapshotMeter }

func (m *snapshotMeter) watch(ctx context.Context) context.Context {
	return context.WithValue(ctx, snapshotKey{m}, true)
}

func (m *snapshotMeter) counts() storetest.MeterCounts {
	return storetest.MeterCounts{Txs: m.txs.Load(), Statements: m.stmts.Load()}
}

func (m *snapshotMeter) wrap(e storeapp.Engine) storeapp.Engine { return snapshotEngine{e, m} }

type snapshotEngine struct {
	inner storeapp.Engine
	m     *snapshotMeter
}

func (e snapshotEngine) Engine() store.Engine { return e.inner.Engine() }
func (e snapshotEngine) Close() error         { return e.inner.Close() }

func (e snapshotEngine) Begin(ctx context.Context) (storeapp.EngineTx, error) {
	return e.inner.Begin(ctx)
}

func (e snapshotEngine) BeginRead(ctx context.Context) (storeapp.EngineTx, error) {
	tx, err := e.inner.BeginRead(ctx)
	if err != nil || ctx.Value(snapshotKey{e.m}) == nil {
		return tx, err
	}
	e.m.txs.Add(1)
	return snapshotTx{tx, e.m}, nil
}

type snapshotTx struct {
	storeapp.EngineTx
	m *snapshotMeter
}

func (t snapshotTx) Exec(sql string, args ...any) (query.Result, error) {
	t.m.stmts.Add(1)
	return t.EngineTx.Exec(sql, args...)
}

func (t snapshotTx) Query(sql string, args ...any) (query.Rows, error) {
	t.m.stmts.Add(1)
	return t.EngineTx.Query(sql, args...)
}

func (t snapshotTx) QueryRow(sql string, args ...any) query.Row {
	t.m.stmts.Add(1)
	return t.EngineTx.QueryRow(sql, args...)
}

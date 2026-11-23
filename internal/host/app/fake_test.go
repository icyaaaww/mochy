package app

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/hintbus"
)

// recorder keeps the call order across fakes.
type recorder struct {
	mu    sync.Mutex
	calls []string
}

func (r *recorder) add(c string) {
	r.mu.Lock()
	r.calls = append(r.calls, c)
	r.mu.Unlock()
}

func (r *recorder) list() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.calls...)
}

// fakeClock: Now is set by the test; timers fire at once, or once hold is
// closed when a test set one, and their durations are recorded.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []time.Duration
	hold   chan struct{}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) set(t time.Time) {
	c.mu.Lock()
	c.now = t
	c.mu.Unlock()
}

func (c *fakeClock) NewTimer(d time.Duration) kernel.Timer {
	c.mu.Lock()
	c.timers = append(c.timers, d)
	hold := c.hold
	c.mu.Unlock()
	ch := make(chan time.Time, 1)
	if hold == nil {
		ch <- c.Now()
		return firedTimer{ch}
	}
	go func() { <-hold; ch <- c.Now() }()
	return firedTimer{ch}
}

type firedTimer struct{ ch chan time.Time }

func (t firedTimer) C() <-chan time.Time { return t.ch }
func (t firedTimer) Stop() bool          { return false }

// fakeDB only records Close; Boot and Drain call nothing else. dead makes
// its process report not alive.
type fakeDB struct {
	store.DB
	rec       *recorder
	err       error
	dead      atomic.Bool
	ahead     []store.SchemaAhead
	retireErr error
}

func (d *fakeDB) Close() error { d.rec.add("db.Close"); return d.err }

func (d *fakeDB) Process() store.Process { return fakeProcess{d.rec, &d.dead, d.retireErr} }

func (d *fakeDB) SchemaAhead() []store.SchemaAhead { return d.ahead }

// fakeProcess records Retire and reports dead; the rest of store.Process
// is not called.
type fakeProcess struct {
	rec  *recorder
	dead *atomic.Bool
	err  error
}

func (p fakeProcess) Alive() bool { return !p.dead.Load() }

func (p fakeProcess) Retire(context.Context) error { p.rec.add("db.Retire"); return p.err }
func (fakeProcess) Holder() string                 { return "p" }
func (fakeProcess) Hold(ctx context.Context, _ string) (context.Context, func()) {
	return ctx, func() {}
}
func (fakeProcess) Live(store.Snapshot) ([]string, time.Time, error) { return nil, time.Time{}, nil }
func (fakeProcess) StartedAlone() bool                               { return true }

type fakeRuntime struct {
	rec      *recorder
	startErr error
	start    func(context.Context)
	// drain runs inside Drain, standing in for work yielding at its
	// committed boundary.
	drain func(ctx context.Context) error
	// close, when set, runs inside Close.
	close func()
	caps  domain.Capabilities
}

func (r *fakeRuntime) Start(ctx context.Context) error {
	r.rec.add("rt.Start")
	if r.start != nil {
		r.start(ctx)
	}
	return r.startErr
}
func (r *fakeRuntime) Drain(ctx context.Context) error {
	r.rec.add("rt.Drain")
	if r.drain != nil {
		return r.drain(ctx)
	}
	return nil
}
func (r *fakeRuntime) Close() error {
	r.rec.add("rt.Close")
	if r.close != nil {
		r.close()
	}
	return nil
}
func (r *fakeRuntime) Handler() http.Handler             { return http.NotFoundHandler() }
func (r *fakeRuntime) Addr() string                      { return "127.0.0.1:4242" }
func (r *fakeRuntime) Capabilities() domain.Capabilities { return r.caps }

type fakeAssembler struct {
	rec      *recorder
	rt       *fakeRuntime
	err      error
	assemble func(ctx context.Context) // runs before Assemble returns
	plan     domain.DeploymentPlan
}

func (a *fakeAssembler) Migrations() []store.Migrations {
	return []store.Migrations{{Component: "test"}}
}

func (a *fakeAssembler) Assemble(ctx context.Context, plan domain.DeploymentPlan, db store.DB, _ func() Readiness) (Runtime, error) {
	a.rec.add("Assemble")
	a.plan = plan
	a.rt.caps = domain.DeriveCapabilities(plan, domain.Optional{})
	if a.assemble != nil {
		a.assemble(ctx)
	}
	if a.err != nil {
		return nil, a.err
	}
	return a.rt, nil
}

// harness wires the fakes into a catalog with one sqlite store.
type harness struct {
	rec     *recorder
	clk     *fakeClock
	db      *fakeDB
	rt      *fakeRuntime
	asm     *fakeAssembler
	cat     ProviderCatalog
	storeEr error
	busEr   error
	gotDSN  string
	gotMigs int
	// gotBus is whether the store was handed a bus constructor.
	gotBus bool
}

// redisURL is the hint bus URL redisInput names.
const redisURL = "redis://h:6379/0"

func newHarness() *harness {
	// Drain's ctx deadline is wall time, so the fake clock starts at now.
	h := &harness{rec: &recorder{}, clk: &fakeClock{now: time.Now()}}
	h.db = &fakeDB{rec: h.rec}
	h.rt = &fakeRuntime{rec: h.rec}
	h.asm = &fakeAssembler{rec: h.rec, rt: h.rt}
	openStore := func(newBus hintbus.New) func(context.Context, string, []store.Migrations) (store.DB, error) {
		return func(_ context.Context, dsn string, migs []store.Migrations) (store.DB, error) {
			h.rec.add("Store")
			h.gotDSN, h.gotMigs, h.gotBus = dsn, len(migs), newBus != nil
			if h.storeEr != nil {
				return nil, h.storeEr
			}
			return h.db, nil
		}
	}
	h.cat = ProviderCatalog{
		Store: map[domain.EngineKind]func(hintbus.New) func(context.Context, string, []store.Migrations) (store.DB, error){
			domain.EngineSQLite: openStore, domain.EnginePG: openStore,
		},
		Bus: map[domain.HintTransport]func(domain.RawConfig) (hintbus.New, error){
			domain.HintRedis: func(cfg domain.RawConfig) (hintbus.New, error) {
				h.rec.add("Bus " + cfg.HintBusURL)
				if h.busEr != nil {
					return nil, h.busEr
				}
				return func(context.Context, hintbus.Instance) (hintbus.Bus, error) { return nil, nil }, nil
			},
		},
		Blob: map[domain.BlobKind]func(domain.RawConfig) (BlobProvider, error){
			domain.BlobLocalFS: func(domain.RawConfig) (BlobProvider, error) { return BlobProvider{}, nil },
		},
		Identity: map[domain.IdentityKind]func(domain.RawConfig, identity.BuiltinDeps) (IdentityProvider, error){
			domain.IdentityLocal: func(domain.RawConfig, identity.BuiltinDeps) (IdentityProvider, error) {
				return IdentityProvider{}, nil
			},
		},
	}
	return h
}

func (h *harness) boot() *Boot { return NewBoot(h.cat, h.asm, h.clk) }

func desktopInput() BootInput {
	return BootInput{
		Bin: domain.BinaryDesktop,
		Cfg: domain.RawConfig{DSN: "sqlite:///s/state.db", BlobDir: "/s/blob", Listen: "127.0.0.1:0",
			Timings: domain.DefaultTimings()},
		LaunchToken: kernel.NewSecret("tok"),
	}
}

func singleInput(dsn string) BootInput {
	return BootInput{
		Bin: domain.BinaryServer,
		Cfg: domain.RawConfig{Form: domain.FormSingle, DSN: dsn, BlobDir: "/s/blob", Listen: "127.0.0.1:0",
			Timings: domain.DefaultTimings()},
	}
}

// redisInput is single on dsn with the Redis hint bus.
func redisInput(dsn string) BootInput {
	in := singleInput(dsn)
	in.Cfg.HintBusURL = redisURL
	return in
}

// sandboxInput is single on SQLite with the Docker sandbox.
func sandboxInput() BootInput {
	in := singleInput("sqlite:///s/state.db")
	in.Cfg.Sandbox = domain.SandboxDocker
	return in
}

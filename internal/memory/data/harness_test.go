package data_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/logicalclock"
	"github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/memory/domain"
	memoryworker "github.com/mochyai/mochy/internal/memory/worker"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdata "github.com/mochyai/mochy/internal/work/data"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

const validSummary = "v1\n\n## User Profile\nA user.\n## User preferences\nConcise.\n## General Tips\nCheck sources.\n## What's in Memory\nNo history yet.\n"

var migrations = []store.Migrations{memorydata.Migrations(), workdata.Migrations()}

// cloud is app.Cloud in memory with the files' token rule: a token is the
// content's hash plus a write counter, "" is absent.
type cloud struct {
	mu      sync.Mutex
	files   map[string][]byte
	tokens  map[string]string
	n       int
	fail    func(op, p string) error
	written []string
}

func newCloud() *cloud { return &cloud{files: map[string][]byte{}, tokens: map[string]string{}} }

// clouds is app.Cloud over one cloud per owner, as the files service keeps
// each owner's space apart: a call for an owner reaches only that owner's
// files.
type clouds struct {
	mu     sync.Mutex
	owners map[kernel.OwnerID]*cloud
}

func newClouds() *clouds { return &clouds{owners: map[kernel.OwnerID]*cloud{}} }

func (c *clouds) of(o kernel.OwnerID) *cloud {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.owners[o] == nil {
		c.owners[o] = newCloud()
	}
	return c.owners[o]
}

func (c *clouds) LocalRoot() string { return "" }

func (c *clouds) List(ctx context.Context, o kernel.OwnerID) (map[string]string, error) {
	return c.of(o).List(ctx, o)
}

func (c *clouds) Read(ctx context.Context, o kernel.OwnerID, p string) ([]byte, string, error) {
	return c.of(o).Read(ctx, o, p)
}

func (c *clouds) PrepareWrite(ctx context.Context, o kernel.OwnerID, p string, data []byte, expected string) (app.CloudWrite, error) {
	return c.of(o).PrepareWrite(ctx, o, p, data, expected)
}

func (c *clouds) Write(ctx context.Context, o kernel.OwnerID, p string, data []byte, expected string) error {
	return c.of(o).Write(ctx, o, p, data, expected)
}

func (c *clouds) Delete(ctx context.Context, o kernel.OwnerID, p string, expected string) error {
	return c.of(o).Delete(ctx, o, p, expected)
}

func (c *cloud) check(op, p string) error {
	if c.fail != nil {
		return c.fail(op, p)
	}
	return nil
}

func (c *cloud) LocalRoot() string { return "" }

func (c *cloud) List(context.Context, kernel.OwnerID) (map[string]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.check("list", ""); err != nil {
		return nil, err
	}
	return maps.Clone(c.tokens), nil
}

func (c *cloud) Read(_ context.Context, _ kernel.OwnerID, p string) ([]byte, string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.check("read", p); err != nil {
		return nil, "", err
	}
	b, ok := c.files[p]
	if !ok {
		return nil, "", fs.ErrNotExist
	}
	return b, c.tokens[p], nil
}

func (c *cloud) PrepareWrite(ctx context.Context, o kernel.OwnerID, p string, data []byte, expected string) (app.CloudWrite, error) {
	return func(ctx context.Context, _ store.Tx) error { return c.Write(ctx, o, p, data, expected) }, nil
}

func (c *cloud) Write(_ context.Context, _ kernel.OwnerID, p string, data []byte, expected string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.check("write", p); err != nil {
		return err
	}
	if c.tokens[p] != expected {
		return app.ErrConflict
	}
	c.put(p, data)
	c.written = append(c.written, p)
	return nil
}

func (c *cloud) put(p string, data []byte) {
	c.n++
	sum := sha256.Sum256(data)
	c.files[p], c.tokens[p] = data, fmt.Sprintf("%s-%d", hex.EncodeToString(sum[:4]), c.n)
}

func (c *cloud) Delete(_ context.Context, _ kernel.OwnerID, p string, expected string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.check("delete", p); err != nil {
		return err
	}
	if _, ok := c.files[p]; !ok {
		return fs.ErrNotExist
	}
	if c.tokens[p] != expected {
		return app.ErrConflict
	}
	delete(c.files, p)
	delete(c.tokens, p)
	return nil
}

func (c *cloud) get(p string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.files[p]
	return string(b), ok
}

// sources is app.Sources over branches the test writes. A session written
// through session() belongs to its owner; asking for it as another owner is
// a crossing the service must never make, counted in crossed. Recent lists
// only the asking owner's sessions.
type sources struct {
	mu       sync.Mutex
	nodes    map[kernel.BranchID][]wire.Node
	lineage  map[kernel.BranchID]app.Lineage
	deleted  map[kernel.BranchID]bool
	failLine error
	// active is each session's last activity.
	active map[kernel.BranchID]time.Time
	owner  map[kernel.BranchID]kernel.OwnerID
	// crossed counts reads of a session by an owner other than its own.
	crossed int
}

func newSources() *sources {
	return &sources{nodes: map[kernel.BranchID][]wire.Node{}, lineage: map[kernel.BranchID]app.Lineage{}, deleted: map[kernel.BranchID]bool{},
		active: map[kernel.BranchID]time.Time{}, owner: map[kernel.BranchID]kernel.OwnerID{}}
}

func (s *sources) add(b kernel.BranchID, n ...wire.Node) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nodes[b] = append(s.nodes[b], n...)
}

// cross counts a read of b by o when b belongs to another owner; the
// caller holds mu.
func (s *sources) cross(o kernel.OwnerID, b kernel.BranchID) bool {
	if own, ok := s.owner[b]; ok && own != o {
		s.crossed++
		return true
	}
	return false
}

func (s *sources) crossings() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.crossed
}

func (s *sources) Records(_ context.Context, o kernel.OwnerID, b kernel.BranchID) iter.Seq2[wire.Node, error] {
	s.mu.Lock()
	nodes, gone := slices.Clone(s.nodes[b]), s.deleted[b] || s.cross(o, b)
	s.mu.Unlock()
	return func(yield func(wire.Node, error) bool) {
		if gone {
			yield(wire.Node{}, app.ErrSourceGone)
			return
		}
		for i := len(nodes) - 1; i >= 0; i-- {
			if !yield(nodes[i], nil) {
				return
			}
		}
	}
}

func (s *sources) Lineage(_ context.Context, o kernel.OwnerID, _ kernel.TreeID, b kernel.BranchID) (app.Lineage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cross(o, b) {
		return app.Lineage{}, app.ErrSourceGone
	}
	return s.lineage[b], s.failLine
}

// Recent is the conversation read: live user sessions of o by last activity.
func (s *sources) Recent(_ context.Context, o kernel.OwnerID, except kernel.BranchID, from, to time.Time, limit int) ([]app.Activity, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []app.Activity
	for b, at := range s.active {
		if b == except || s.deleted[b] || s.lineage[b].Delegate || at.Before(from) || at.After(to) {
			continue
		}
		if own, ok := s.owner[b]; ok && own != o {
			continue
		}
		out = append(out, app.Activity{Branch: b, At: at})
	}
	slices.SortFunc(out, func(a, b app.Activity) int { return b.At.Compare(a.At) })
	return out[:min(len(out), limit)], nil
}

func (s *sources) Alive(_ context.Context, o kernel.OwnerID, b kernel.BranchID) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.deleted[b] && !s.cross(o, b), nil
}

// models answers stage 1 from extract and runs consolidate on the
// workspace; each records its calls.
type models struct {
	mu          sync.Mutex
	window      int
	extract     func(inputs []string) (string, error)
	consolidate func(ctx context.Context, w *domain.Workspace, prompt string) error
	extracts    []app.Call
	inputs      [][]string
	agents      []app.Call
	prompts     []string
}

func (m *models) ContextWindow(context.Context, kernel.OwnerID, string) int { return m.window }

func (m *models) Extract(_ context.Context, c app.Call, _ string, inputs []string) (string, error) {
	m.mu.Lock()
	m.extracts, m.inputs = append(m.extracts, c), append(m.inputs, inputs)
	f := m.extract
	m.mu.Unlock()
	if f == nil {
		return `{"rollout_summary":"learned","rollout_slug":"slug"}`, nil
	}
	return f(inputs)
}

func (m *models) Consolidate(ctx context.Context, c app.Call, w *domain.Workspace, prompt string) error {
	m.mu.Lock()
	m.agents, m.prompts = append(m.agents, c), append(m.prompts, prompt)
	f := m.consolidate
	m.mu.Unlock()
	if f == nil {
		return w.Write(ctx, domain.SummaryFile, []byte(validSummary))
	}
	return f(ctx, w, prompt)
}

func (m *models) counts() (int, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.extracts), len(m.agents)
}

// fx is one memory service on db with its fakes, work store and clock.
type fx struct {
	t      *testing.T
	db     store.DB
	clock  *logicalclock.Clock
	cloud  *cloud // this owner's files in clouds
	clouds *clouds
	src    *sources
	models *models
	work   *workdata.Store
	queue  *workapp.Queue
	reg    *workapp.Registry
	svc    *app.Service
	cfg    domain.Config
	owner  kernel.OwnerID
}

var start = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

func newFx(t *testing.T, db store.DB, edit ...func(*domain.Config)) *fx {
	return newFxWithCloud(t, db, nil, edit...)
}

func newFxWithCloud(t *testing.T, db store.DB, custom app.Cloud, edit ...func(*domain.Config)) *fx {
	t.Helper()
	cfg := domain.DefaultConfig()
	cfg.Enabled = true
	for _, e := range edit {
		e(&cfg)
	}
	f := &fx{t: t, db: db, clock: logicalclock.New(start), clouds: newClouds(), src: newSources(), models: &models{},
		reg: workapp.NewRegistry(), cfg: cfg, owner: kernel.OwnerID("o-" + uniq())}
	f.cloud = f.clouds.of(f.owner)
	storeCloud := app.Cloud(f.clouds)
	if custom != nil {
		storeCloud = custom
	}
	terminal := map[workdomain.KindName]workapp.TerminalHook{}
	f.work = workdata.New(db, workdata.Options{Kinds: f.reg.Spec, Terminal: terminal})
	f.queue = workapp.NewQueue(f.work, f.clock)
	f.svc = app.New(cfg, app.Deps{DB: db, Bind: memorydata.Binder(db), Work: f.queue, Cloud: storeCloud, Sources: f.src,
		Models: f.models, Clock: f.clock})
	for _, k := range memoryworker.Kinds(f.svc) {
		if err := f.reg.Register(k); err != nil {
			t.Fatal(err)
		}
	}
	for k, h := range memoryworker.Terminal(f.svc) {
		terminal[k] = h
	}
	return f
}

// peer is another owner of the same deployment: it shares the store, work
// queue, service, models and conversation store with f, and has files of
// its own.
func (f *fx) peer() *fx {
	g := *f
	g.owner = kernel.OwnerID("o-" + uniq())
	g.cloud = f.clouds.of(g.owner)
	return &g
}

func (f *fx) ctx() context.Context { return context.Background() }

// advance moves the clock by d.
func (f *fx) advance(d time.Duration) { f.clock.AdvanceTo(f.clock.Now().Add(d)) }

// live are the owner's live items of kind.
func (f *fx) live(kind workdomain.KindName) []workapp.LiveItem {
	f.t.Helper()
	var out []workapp.LiveItem
	must(f.t, "live", f.db.InTx(f.ctx(), func(ctx context.Context, tx store.Tx) (err error) {
		out, err = f.queue.LiveTx(ctx, tx, kind, string(f.owner))
		return err
	}))
	return out
}

// due claims one due item of kind; ok is false when none is due.
func (f *fx) claim(kind workdomain.KindName) (workapp.AttemptInput, bool) {
	f.t.Helper()
	r, err := f.work.Candidates(f.ctx(), []workdomain.KindName{kind}, f.clock.Now(), 100)
	must(f.t, "candidates", err)
	for _, v := range append(r.Takeovers, r.Due...) {
		it, _, err := f.work.Get(f.ctx(), workapp.RefID(v.ID))
		must(f.t, "get", err)
		if in, _ := app.ParseTask(it.Payload()); in.Owner != f.owner {
			continue
		}
		spec, _ := f.reg.Spec(kind)
		held, done := f.db.Process().Hold(f.ctx(), it.FenceKey())
		in, err := f.work.Acquire(held, v.ID, f.clock.Now(), spec)
		if err != nil {
			done()
			f.t.Fatalf("acquire %s: %v", kind, err)
		}
		f.t.Cleanup(done)
		in.Yield = make(chan struct{})
		return in, true
	}
	return workapp.AttemptInput{}, false
}

// run claims and runs one due item of kind and ends it with its outcome.
func (f *fx) run(kind workdomain.KindName) (workdomain.Outcome, bool) {
	f.t.Helper()
	in, ok := f.claim(kind)
	if !ok {
		return workdomain.Outcome{}, false
	}
	reg, _ := f.reg.Lookup(kind)
	out := reg.Handler.Handle(f.ctx(), in)
	f.end(in, out)
	return out, true
}

func (f *fx) end(in workapp.AttemptInput, out workdomain.Outcome) {
	f.t.Helper()
	spec, _ := f.reg.Spec(in.Kind)
	if _, err := f.work.End(f.ctx(), in.No, in.Lease, out, f.clock.Now(), spec); err != nil && !errors.Is(err, store.ErrLeaseLost) {
		f.t.Fatalf("end %s: %v", in.Kind, err)
	}
}

// drain runs every due item of the pipeline until none is due.
func (f *fx) drain() {
	f.t.Helper()
	for range 50 {
		ran := false
		for _, k := range []workdomain.KindName{app.KindGenerate, app.KindStage1, app.KindConsolidate, app.KindReset} {
			if _, ok := f.run(k); ok {
				ran = true
			}
		}
		if !ran {
			return
		}
	}
	f.t.Fatal("pipeline did not settle")
}

// enable turns the owner's switch on.
func (f *fx) enable(on bool) {
	f.t.Helper()
	_, err := app.NewSettingsService(f.db, memorydata.Binder(f.db)).SetEnabled(f.ctx(), kernel.Principal{Owner: f.owner}, on)
	must(f.t, "enable", err)
}

// session writes a user session b with one exchange, ran by run at the
// clock's now, its last activity.
func (f *fx) session(b kernel.BranchID, run kernel.RunID, text string) {
	f.t.Helper()
	f.sessionAt(b, run, text, f.clock.Now())
}

// sessionAt is session with the last activity at the given time; it never
// fails the test, so goroutines may call it.
func (f *fx) sessionAt(b kernel.BranchID, run kernel.RunID, text string, at time.Time) {
	f.src.mu.Lock()
	f.src.active[b] = at
	f.src.owner[b] = f.owner
	f.src.mu.Unlock()
	f.src.add(b, wire.Node{Role: wire.RoleUser, Origin: wire.Origin{Run: run}, Parts: wire.Parts{wire.Text{Text: text}}},
		wire.Node{Role: wire.RoleAssistant, Origin: wire.Origin{Run: run}, Parts: wire.Parts{wire.Text{Text: "ok"}}})
}

// userRun is a user's run on b: its first attempt's contribution, then its
// end.
func (f *fx) userRun(b kernel.BranchID, run kernel.RunID, text string) {
	f.t.Helper()
	must(f.t, "user run", f.endRun(b, run, text, f.clock.Now()))
}

// endRun is userRun with the session last active at the given time. It
// returns its error, so a goroutine may call it.
func (f *fx) endRun(b kernel.BranchID, run kernel.RunID, text string, at time.Time) error {
	if _, err := f.svc.ContributeEpoch(f.ctx(), epochReq(f.owner, b, run, true)); err != nil {
		return err
	}
	f.sessionAt(b, run, text, at)
	return f.db.InTx(f.ctx(), func(ctx context.Context, tx store.Tx) error {
		return f.svc.RunEnded(ctx, tx, app.Ended{Run: run, Owner: f.owner, Branch: b, Starts: true})
	})
}

func (f *fx) contribute(b kernel.BranchID, run kernel.RunID) []string {
	f.t.Helper()
	fragments, err := f.svc.ContributeEpoch(f.ctx(), epochReq(f.owner, b, run, true))
	must(f.t, "contribute", err)
	return fragments
}

func (f *fx) contributeWithCloud(b kernel.BranchID, run kernel.RunID, hasCloud bool) ([]string, error) {
	return f.svc.ContributeEpoch(f.ctx(), epochReq(f.owner, b, run, hasCloud))
}

func (f *fx) ended(e app.Ended) {
	f.t.Helper()
	must(f.t, "run ended", f.db.InTx(f.ctx(), func(ctx context.Context, tx store.Tx) error { return f.svc.RunEnded(ctx, tx, e) }))
}

// state reads one value of the owner's pipeline state.
func state[T any](f *fx, read func(r app.StateRepo) (T, error)) T {
	f.t.Helper()
	var v T
	must(f.t, "state", f.db.InTx(f.ctx(), func(_ context.Context, tx store.Tx) (err error) {
		v, err = read(memorydata.Binder(f.db)(tx).State)
		return err
	}))
	return v
}

func (f *fx) thread(b kernel.BranchID) app.Thread {
	return state(f, func(r app.StateRepo) (app.Thread, error) {
		t, _, err := r.Thread(f.owner, b)
		return t, err
	})
}

// runMatrix runs fn on both engines, opened with opts.
func runMatrix(t *testing.T, fn func(t *testing.T, db store.DB), opts ...matrix.Option) {
	matrix.Run(t, migrations, fn, opts...)
}

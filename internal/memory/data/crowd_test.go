package data_test

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/testkit"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// The crowd: users with crowdSessions idle sessions each, whose runs all end
// together; crowdPGOwners of them on PG, crowdSQLiteOwners on SQLite. Every Tx,
// the wait for its connection included, is bounded by max_tx, and a round
// starts one attempt for every due item at once. SQLite has one writer, so a
// burst for every session of many users does not fit it. A PG pool has 25
// connections and database/sql hands a freed one to a random waiter, so how
// long an attempt waits is unbounded and its tail grows with the burst, faster
// than the burst on a host with few cores. A user's cap is its own lock and
// rows, so users meet only in the pool: the rule under test does not depend on
// the engine or on more users than show that they do not share a cap. Two
// users show it on SQLite, ten on PG, a burst the pool drains well within
// max_tx.
// crowdCap is the deployment's running cap (MaxRolloutsPerStartup), higher than
// the default so the fixed number of sessions needs fewer cycles; crowdCycle is
// the time between cycles, past both the idle floor and the consolidation
// cooldown.
const (
	crowdPGOwners     = 10
	crowdSQLiteOwners = 2
	crowdSessions     = 30
	crowdCap          = 6
	crowdTriggers     = 3
	crowdCycle        = 7 * time.Hour
	// crowdPatience is how long the test waits for a round's calls to
	// arrive; it only ends the wait of a pipeline that admitted fewer than
	// it should.
	crowdPatience = time.Minute
)

// crowdSession finds the session a stage-1 input is about.
var crowdSession = regexp.MustCompile(`/v1/sessions/((u\d+)-s\d+)`)

func crowdName(owner int) string { return fmt.Sprintf("u%02d", owner) }

func crowdBranch(owner, session int) kernel.BranchID {
	return kernel.BranchID(fmt.Sprintf("%s-s%02d", crowdName(owner), session))
}

// crowdLoad is the stage-1 model of the crowd: it counts how many of an
// owner's extractions are in flight, the most there were at once, and how
// often each session was read. While armed a call waits on the gate, so a
// round's calls pile up together.
type crowdLoad struct {
	mu       sync.Mutex
	gate     chan struct{}
	open     func()
	entered  int
	inflight map[string]int
	peak     map[string]int
	reads    map[string]int
}

func newCrowdLoad() *crowdLoad {
	return &crowdLoad{inflight: map[string]int{}, peak: map[string]int{}, reads: map[string]int{}}
}

func (l *crowdLoad) extract(inputs []string) (string, error) {
	m := crowdSession.FindStringSubmatch(strings.Join(inputs, ""))
	if m == nil {
		return "", errors.New("stage-1 input names no crowd session")
	}
	branch, owner := m[1], m[2]
	l.mu.Lock()
	l.reads[branch]++
	l.entered++
	l.inflight[owner]++
	l.peak[owner] = max(l.peak[owner], l.inflight[owner])
	gate := l.gate
	l.mu.Unlock()
	if gate != nil {
		<-gate
	}
	l.mu.Lock()
	l.inflight[owner]--
	l.mu.Unlock()
	return `{"rollout_summary":"learned","rollout_slug":"slug"}`, nil
}

// arm makes the calls of the next round wait until release, and starts
// counting them anew.
func (l *crowdLoad) arm() {
	gate := make(chan struct{})
	l.mu.Lock()
	defer l.mu.Unlock()
	l.gate, l.entered, l.open = gate, 0, sync.OnceFunc(func() { close(gate) })
	clear(l.peak)
}

// release lets the waiting calls go; releasing again does nothing.
func (l *crowdLoad) release() {
	l.mu.Lock()
	open := l.open
	l.mu.Unlock()
	if open != nil {
		open()
	}
}

func (l *crowdLoad) snapshot() (entered int, peak map[string]int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.entered, maps.Clone(l.peak)
}

// crowdBatch is a round of attempts running together.
type crowdBatch struct {
	wg   sync.WaitGroup
	mu   sync.Mutex
	errs []error
}

func (b *crowdBatch) fail(err error) {
	b.mu.Lock()
	b.errs = append(b.errs, err)
	b.mu.Unlock()
}

// wait ends the test with every error the attempts met.
func (b *crowdBatch) wait(t *testing.T) {
	t.Helper()
	b.wg.Wait()
	if err := errors.Join(b.errs...); err != nil {
		t.Fatal(err)
	}
}

// fanOut runs fn(0..n-1), limit at a time, and returns what they returned.
func fanOut(n, limit int, fn func(i int) error) error {
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
		pool = make(chan struct{}, limit)
	)
	for i := range n {
		pool <- struct{}{}
		wg.Go(func() {
			defer func() { <-pool }()
			if err := fn(i); err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// crowd is many owners of one deployment: one store, work queue, service and
// clock, a cloud space each.
type crowd struct {
	t      *testing.T
	owners []*fx
	load   *crowdLoad
}

func newCrowd(t *testing.T, db store.DB) *crowd {
	t.Helper()
	owners := crowdPGOwners
	if db.Engine() == store.EngineSQLite {
		owners = crowdSQLiteOwners
	}
	load := newCrowdLoad()
	base := newFx(t, db, func(c *domain.Config) { c.MaxRolloutsPerStartup = crowdCap })
	base.models.extract = load.extract
	c := &crowd{t: t, load: load, owners: []*fx{base}}
	for range owners - 1 {
		c.owners = append(c.owners, base.peer())
	}
	for _, f := range c.owners {
		f.enable(true)
	}
	return c
}

func (c *crowd) advance(d time.Duration) { c.owners[0].advance(d) }

// endSessions ends a run on each of every owner's sessions, session j last
// active crowdSessions-j seconds ago, with a pool's worth of them at a time.
func (c *crowd) endSessions() {
	c.t.Helper()
	now := c.owners[0].clock.Now()
	must(c.t, "end sessions", fanOut(len(c.owners)*crowdSessions, 32, func(k int) error {
		i, j := k/crowdSessions, k%crowdSessions
		b := crowdBranch(i, j)
		return c.owners[i].endRun(b, kernel.RunID("run-"+string(b)), "about "+string(b), now.Add(-time.Duration(crowdSessions-j)*time.Second))
	}))
}

// trigger ends crowdTriggers runs per owner on sessions the user is still in:
// each a new turn that asks for the owner's idle sessions to be learned.
func (c *crowd) trigger(cycle int) {
	c.t.Helper()
	must(c.t, "trigger runs", fanOut(len(c.owners)*crowdTriggers, 32, func(k int) error {
		i := k / crowdTriggers
		b := kernel.BranchID(fmt.Sprintf("%s-live-%d", crowdName(i), k%crowdTriggers))
		f := c.owners[i]
		return f.endRun(b, kernel.RunID(fmt.Sprintf("%s-c%d", b, cycle)), "still here", f.clock.Now())
	}))
}

// pass claims every due item of kinds, of all owners, and runs them all at
// once, as a worker with no concurrency limit does. It returns the round and
// how many items it holds.
func (c *crowd) pass(kinds ...workdomain.KindName) (*crowdBatch, int) {
	c.t.Helper()
	f := c.owners[0]
	r, err := f.work.Candidates(f.ctx(), kinds, f.clock.Now(), 5000)
	must(c.t, "candidates", err)
	if len(r.Takeovers) != 0 {
		c.t.Fatalf("%d items to take over, but no holder died", len(r.Takeovers))
	}
	b := &crowdBatch{}
	c.t.Cleanup(b.wg.Wait)
	for _, v := range r.Due {
		b.wg.Go(func() {
			if err := c.attempt(v); err != nil {
				b.fail(err)
			}
		})
	}
	return b, len(r.Due)
}

// attempt is one worker's claim of v: hold its fence, acquire it, run its
// kind's handler, and end it with the outcome. Anything but success is an
// error.
func (c *crowd) attempt(v workdomain.ClaimableView) error {
	f := c.owners[0]
	reg, err := f.reg.Lookup(v.Kind)
	if err != nil {
		return err
	}
	held, done := f.db.Process().Hold(f.ctx(), v.FenceKey)
	defer done()
	in, err := f.work.Acquire(held, v.ID, f.clock.Now(), reg.Spec)
	if err != nil {
		return fmt.Errorf("acquire %s %s: %w", v.Kind, v.ID, err)
	}
	in.Yield = make(chan struct{})
	out := reg.Handler.Handle(held, in)
	if out.Kind != workdomain.OutcomeSucceeded {
		return fmt.Errorf("%s %s ended %v (%s)", v.Kind, v.ID, out.Kind, out.Class)
	}
	if _, err := f.work.End(f.ctx(), in.No, in.Lease, out, f.clock.Now(), reg.Spec); err != nil {
		return fmt.Errorf("end %s %s: %w", v.Kind, v.ID, err)
	}
	return nil
}

// live are the live items of kind of owner i, decoded.
func (c *crowd) live(i int, kind workdomain.KindName) []app.Task {
	c.t.Helper()
	f := c.owners[i]
	var out []app.Task
	for _, it := range f.live(kind) {
		task, err := app.ParseTask(it.Payload)
		must(c.t, "task", err)
		if task.Owner != f.owner {
			c.t.Errorf("owner %d holds a %s item of %s", i, kind, task.Owner)
		}
		out = append(out, task)
	}
	return out
}

func (c *crowd) checkLive(kind workdomain.KindName, want int) {
	c.t.Helper()
	for i := range c.owners {
		if n := len(c.live(i, kind)); n != want {
			c.t.Errorf("owner %d has %d live %s items, want %d", i, n, kind, want)
		}
	}
}

// newestUnlearned are the n newest sessions not yet learned.
func newestUnlearned(learned []bool, n int) map[int]bool {
	pool := map[int]bool{}
	for j := len(learned) - 1; j >= 0 && len(pool) < n; j-- {
		if !learned[j] {
			pool[j] = true
		}
	}
	return pool
}

// checkAdmitted holds that every owner has exactly want stage-1 jobs, each
// for a session not learned yet and among the newest ones, and marks them
// learned. The Generate that wins the owner's lock fills the cap; it takes
// the newest sessions but its own, which in cycle 0, where the sessions are
// the triggers, makes the pool one deeper.
func (c *crowd) checkAdmitted(cycle, want int, learned [][]bool) {
	c.t.Helper()
	depth := want
	if cycle == 0 {
		depth++
	}
	for i := range c.owners {
		pool, got := newestUnlearned(learned[i], depth), map[int]bool{}
		for _, task := range c.live(i, app.KindStage1) {
			var j int
			if _, err := fmt.Sscanf(string(task.Branch), crowdName(i)+"-s%d", &j); err != nil {
				c.t.Fatalf("owner %d: stage-1 job for %q: %v", i, task.Branch, err)
			}
			if got[j] {
				c.t.Errorf("owner %d has two stage-1 jobs for session %d", i, j)
			}
			if !pool[j] {
				c.t.Errorf("owner %d admitted session %d, not among its %d newest unlearned %v", i, j, depth, slices.Sorted(maps.Keys(pool)))
			}
			got[j] = true
		}
		if len(got) != want {
			c.t.Errorf("owner %d has %d stage-1 jobs, want %d", i, len(got), want)
		}
		for j := range got {
			learned[i][j] = true
		}
	}
}

// extractRound runs the owners' admitted stage-1 jobs together, each
// extraction held at the model until all of them are in: no owner has more in
// flight at once than the cap, and the cap is reached.
func (c *crowd) extractRound(want int) {
	c.t.Helper()
	c.load.arm()
	b, n := c.pass(app.KindStage1)
	c.t.Cleanup(c.load.release)
	if n != len(c.owners)*want {
		c.t.Fatalf("%d stage-1 jobs due, want %d", n, len(c.owners)*want)
	}
	testkit.Eventually(c.t, "every admitted extraction to be in flight", crowdPatience, func() bool {
		entered, _ := c.load.snapshot()
		return entered >= n
	})
	entered, peak := c.load.snapshot()
	if entered != n {
		c.t.Errorf("%d extractions started for %d jobs", entered, n)
	}
	for i := range c.owners {
		if p := peak[crowdName(i)]; p != want {
			c.t.Errorf("owner %d had %d extractions in flight together, want the cap's %d", i, p, want)
		}
	}
	c.load.release()
	b.wait(c.t)
}

// checkMemory holds each owner's memory at learned sources: the consolidation
// pushed one rollout summary for each and a valid summary, and readiness
// follows its threshold.
func (c *crowd) checkMemory(learned int) {
	c.t.Helper()
	for i, f := range c.owners {
		r, err := f.svc.Readiness(f.ctx(), f.owner, domain.ReadinessThreshold)
		if err != nil || !r.ValidSummary || r.MaxThreadCount != learned || r.Ready != (learned >= domain.ReadinessThreshold) {
			c.t.Errorf("owner %d readiness = %+v, %v; want a valid summary of %d sources, ready from %d", i, r, err, learned, domain.ReadinessThreshold)
		}
		if got := len(rollouts(f.cloud)); got != learned {
			c.t.Errorf("owner %d has %d rollout summaries, want %d", i, got, learned)
		}
	}
}

// cycle is one pass of the pipeline over the whole crowd: the runs that ended
// ask to learn the owners' idle sessions, their stage-1 jobs run, the last of
// an owner's queues its consolidation, and the consolidations run. A cycle
// with nothing left to learn queues the consolidation from the trigger.
func (c *crowd) cycle(cycle int, learned [][]bool) {
	c.t.Helper()
	have := 0
	for _, done := range learned[0] {
		if done {
			have++
		}
	}
	want := min(crowdCap, crowdSessions-have)
	triggers := len(c.owners) * crowdTriggers
	if cycle == 0 {
		triggers = len(c.owners) * crowdSessions
	}
	b, n := c.pass(app.KindGenerate)
	if n != triggers {
		c.t.Fatalf("cycle %d: %d generate items due, want %d", cycle, n, triggers)
	}
	b.wait(c.t)
	c.checkAdmitted(cycle, want, learned)
	idle := 0
	if want == 0 {
		idle = 1
	}
	c.checkLive(app.KindConsolidate, idle)
	if want > 0 {
		c.extractRound(want)
	}
	c.checkLive(app.KindStage1, 0)
	c.checkLive(app.KindConsolidate, 1)
	cb, cn := c.pass(app.KindConsolidate)
	if cn != len(c.owners) {
		c.t.Fatalf("cycle %d: %d consolidations due, want %d", cycle, cn, len(c.owners))
	}
	cb.wait(c.t)
	c.checkLive(app.KindConsolidate, 0)
	c.checkMemory(have + want)
}

// finish holds what the whole run must have left: every session extracted
// once, none read by another owner, nothing scheduled or running.
func (c *crowd) finish() {
	c.t.Helper()
	c.load.mu.Lock()
	reads := maps.Clone(c.load.reads)
	c.load.mu.Unlock()
	if len(reads) != len(c.owners)*crowdSessions {
		c.t.Errorf("%d sessions were extracted, want %d", len(reads), len(c.owners)*crowdSessions)
	}
	for b, n := range reads {
		if n != 1 {
			c.t.Errorf("session %s was extracted %d times, want once", b, n)
		}
	}
	f := c.owners[0]
	if n := f.src.crossings(); n != 0 {
		c.t.Errorf("a session was read as an owner it does not belong to %d times", n)
	}
	kinds := []workdomain.KindName{app.KindGenerate, app.KindStage1, app.KindConsolidate, app.KindReset}
	r, err := f.work.Candidates(f.ctx(), kinds, f.clock.Now().Add(1000*time.Hour), 5000)
	must(c.t, "candidates", err)
	if n := len(r.Due) + len(r.Takeovers); n != 0 {
		c.t.Errorf("%d items are still scheduled or running", n)
	}
}

// Users never see each other's cap: with a crowd of users whose
// crowdSessions sessions all ended together, every user's learning starts with
// the newest sessions, no user has more than the running cap of stage-1 jobs
// at once however many runs ask at the same moment (the cap is reached, and
// never passed), each session is extracted once, every user's consolidation
// holds exactly what was learned, and no job fails, waits forever or is left
// behind.
func TestRunningCapHoldsForACrowd(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		c := newCrowd(t, db)
		c.endSessions()
		learned := make([][]bool, len(c.owners))
		for i := range learned {
			learned[i] = make([]bool, crowdSessions)
		}
		for cycle := range (crowdSessions+crowdCap-1)/crowdCap + 1 {
			c.advance(crowdCycle)
			if cycle > 0 {
				c.trigger(cycle)
			}
			c.cycle(cycle, learned)
		}
		c.finish()
	})
}

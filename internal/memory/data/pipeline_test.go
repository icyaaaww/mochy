package data_test

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/inject"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

func epochReq(o kernel.OwnerID, b kernel.BranchID, run kernel.RunID, hasCloud bool) inject.EpochReq {
	return inject.EpochReq{Owner: o, Tree: "t", Branch: b, Run: run, HasCloudSpace: hasCloud}
}

func rollouts(c *cloud) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for p := range c.files {
		if strings.HasPrefix(p, "rollout_summaries/") {
			out = append(out, p)
		}
	}
	return out
}

// A user's new turn learns the owner's idle sessions: memory.generate
// admits them to stage 1, the last stage-1 job queues the consolidation,
// and the consolidation publishes the summary and rollout summaries as
// real files of the memory root; the next session's first run is shown
// the summary.
func TestPipelineLearnsAndConsolidates(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		f.userRun("a", "r1", "I prefer tabs")
		f.drain()
		if got, ok := f.cloud.get(domain.InstructionsFile); !ok || got != domain.AdHocInstructions() {
			t.Fatal("instructions not seeded")
		}
		if _, ok := f.cloud.get(domain.SummaryFile); !ok {
			t.Fatal("first consolidation wrote no summary")
		}
		f.advance(7 * time.Hour)
		f.userRun("b", "r2", "hello")
		f.drain()
		ex, ag := f.models.counts()
		if ex != 1 || ag != 2 {
			t.Fatalf("extracts %d agents %d; want one extraction of the idle session and two consolidations", ex, ag)
		}
		if in := strings.Join(f.models.inputs[0], ""); !strings.Contains(in, "/v1/sessions/a") || !strings.Contains(in, "I prefer tabs") {
			t.Fatal("stage-1 input", in)
		}
		if f.models.extracts[0].Lease.Key == "" {
			t.Fatal("stage-1 call without the item's lease")
		}
		if r := rollouts(f.cloud); len(r) != 1 {
			t.Fatal("rollout summaries", r)
		}
		if !strings.Contains(f.models.prompts[1], domain.WorkspaceRoot) || !strings.Contains(f.models.prompts[1], "Memory extensions") {
			t.Fatal("consolidation prompt", f.models.prompts[1][:200])
		}
		ready, err := f.svc.Readiness(f.ctx(), f.owner, 1)
		if err != nil || !ready.Ready || ready.MaxThreadCount != 1 || !ready.ValidSummary {
			t.Fatal(ready, err)
		}
		if ready, _ := f.svc.Readiness(f.ctx(), f.owner, domain.ReadinessThreshold); ready.Ready {
			t.Fatal("ready below the threshold")
		}
		got := f.contribute("c", "r3")
		if len(got) != 2 || !strings.Contains(got[0], "No history yet.") || !strings.Contains(got[1], "cloud_pull") {
			t.Fatalf("context %q", got)
		}
	})
}

// The running cap counts live stage-1 jobs, queued ones too; a session
// with a live job or no newer watermark is skipped, and each watermark is
// extracted once.
func TestStage1RunningCapAndOnce(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		for _, b := range []kernel.BranchID{"a", "b", "c"} {
			f.userRun(b, kernel.RunID("r-"+b), "about "+string(b))
			f.advance(time.Minute)
		}
		f.drain()
		f.advance(7 * time.Hour)
		f.userRun("d", "r-d1", "x")
		f.run(app.KindGenerate)
		if n := len(f.live(app.KindStage1)); n != 2 {
			t.Fatalf("%d stage-1 jobs, want the cap of 2", n)
		}
		f.userRun("d", "r-d2", "y")
		f.run(app.KindGenerate)
		if n := len(f.live(app.KindStage1)); n != 2 {
			t.Fatalf("%d stage-1 jobs after a second trigger, want the cap of 2", n)
		}
		f.drain()
		f.userRun("d", "r-d3", "z")
		f.drain()
		f.userRun("d", "r-d4", "w")
		f.drain()
		if ex, _ := f.models.counts(); ex != 3 {
			t.Fatalf("%d extractions, want one per session", ex)
		}
	})
}

// A consolidation with nothing to consolidate does not hold the next one
// off: the first session learned after it consolidates at once. One that
// consolidated an output starts the 6-hour cooldown, and triggers within
// it share one queued consolidation.
func TestCooldownOnlyAfterContent(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		f.userRun("a", "r1", "first")
		f.drain()
		if nb := state(f, func(r app.StateRepo) (int64, error) { return r.NotBefore(f.owner) }); nb > f.clock.Now().Unix() {
			t.Fatal("an empty consolidation started the cooldown")
		}
		f.advance(7 * time.Hour)
		f.userRun("b", "r2", "second")
		f.drain()
		if _, ag := f.models.counts(); ag != 2 {
			t.Fatalf("%d consolidations; the second must not wait out a cooldown", ag)
		}
		nb := state(f, func(r app.StateRepo) (int64, error) { return r.NotBefore(f.owner) })
		if want := f.clock.Now().Add(domain.SuccessCooldown).Unix(); nb != want {
			t.Fatalf("not before %d, want %d", nb, want)
		}
		f.advance(7 * time.Hour)
		f.userRun("c", "r3", "third")
		f.drain()
		f.userRun("c", "r4", "fourth")
		f.drain()
		live := f.live(app.KindConsolidate)
		if len(live) != 1 {
			t.Fatalf("%d queued consolidations, want one waiting out the cooldown", len(live))
		}
		f.advance(domain.SuccessCooldown)
		f.drain()
		if _, ag := f.models.counts(); ag != 3 {
			t.Fatalf("%d consolidations after the cooldown", ag)
		}
	})
}

// Each failed step carries its reason; nothing is pushed. Out of retries
// the next consolidation waits RetryDelay.
func TestConsolidationFailures(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		for _, c := range []struct {
			name, reason string
			setup        func(f *fx)
		}{
			{"agent", app.ReasonAgent, func(f *fx) {
				f.models.consolidate = func(context.Context, *domain.Workspace, string) error { return errors.New("upstream down") }
			}},
			{"invalid", app.ReasonInvalid, func(f *fx) {
				f.models.consolidate = func(ctx context.Context, w *domain.Workspace, _ string) error {
					return w.Write(ctx, domain.SummaryFile, []byte("v2\n"))
				}
			}},
			{"prepare", app.ReasonPrepare, func(f *fx) {
				f.cloud.fail = func(op, _ string) error {
					if op == "list" {
						return errors.New("store down")
					}
					return nil
				}
			}},
			{"push", app.ReasonCommit, func(f *fx) {
				f.models.consolidate = func(ctx context.Context, w *domain.Workspace, _ string) error {
					f.cloud.mu.Lock()
					f.cloud.put(domain.SummaryFile, []byte("the user's own edit"))
					f.cloud.mu.Unlock()
					return w.Write(ctx, domain.SummaryFile, []byte(validSummary))
				}
			}},
		} {
			t.Run(c.name, func(t *testing.T) {
				f := newFx(t, db)
				f.enable(true)
				f.userRun("a", "r1", "x")
				f.run(app.KindGenerate)
				c.setup(f)
				for i := range 3 {
					out, ok := f.run(app.KindConsolidate)
					if !ok || out.Kind != workdomain.OutcomeFailed || out.Class != c.reason {
						t.Fatalf("attempt %d: %+v %v, want %s", i, out, ok, c.reason)
					}
					f.advance(2 * time.Hour)
				}
				if c.name == "push" {
					if got, _ := f.cloud.get(domain.SummaryFile); got != "the user's own edit" {
						t.Fatal("the push overwrote the user's edit")
					}
				} else if _, ok := f.cloud.get(domain.SummaryFile); ok {
					t.Fatal("a failed consolidation published a summary")
				}
				nb := state(f, func(r app.StateRepo) (int64, error) { return r.NotBefore(f.owner) })
				if want := f.clock.Now().Add(domain.RetryDelay - 2*time.Hour).Unix(); nb != want {
					t.Fatalf("not before %d, want %d after the last failure", nb, want)
				}
			})
		}
	})
}

// A drain before the push yields without spending a retry and pushes
// nothing; the next attempt starts over from the memory root.
func TestConsolidationYieldsBeforePush(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		f.userRun("a", "r1", "x")
		f.run(app.KindGenerate)
		in, ok := f.claim(app.KindConsolidate)
		if !ok {
			t.Fatal("no consolidation")
		}
		yield := make(chan struct{})
		in.Yield = yield
		f.models.consolidate = func(ctx context.Context, w *domain.Workspace, _ string) error {
			close(yield)
			return w.Write(ctx, domain.SummaryFile, []byte(validSummary))
		}
		out := f.svc.Consolidate(f.ctx(), in)
		if out.Kind != workdomain.OutcomeYielded {
			t.Fatalf("outcome %+v, want yielded", out)
		}
		f.end(in, out)
		if _, ok := f.cloud.get(domain.SummaryFile); ok {
			t.Fatal("a yielded consolidation pushed")
		}
		f.models.consolidate = nil
		f.drain()
		if _, ok := f.cloud.get(domain.SummaryFile); !ok {
			t.Fatal("the consolidation was not run again")
		}
	})
}

// Reset shares the lane: while a consolidation runs it is busy and the
// root is left alone; afterwards it empties the root and clears the
// state, and the same sessions are learned again. A stage-1 job queued
// before it ends without writing.
func TestResetLaneAndRelearn(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		f.userRun("a", "r1", "x")
		f.drain()
		f.advance(7 * time.Hour)
		f.userRun("b", "r2", "y")
		f.run(app.KindGenerate)
		f.run(app.KindStage1)
		in, ok := f.claim(app.KindConsolidate)
		if !ok {
			t.Fatal("no consolidation")
		}
		if err := f.svc.Reset(f.ctx(), f.owner); !errors.Is(err, app.ErrBusy) {
			t.Fatalf("reset during a consolidation: %v, want ErrBusy", err)
		}
		if _, ok := f.cloud.get(domain.SummaryFile); !ok {
			t.Fatal("a refused reset touched the root")
		}
		f.end(in, f.svc.Consolidate(f.ctx(), in))
		if len(rollouts(f.cloud)) != 1 {
			t.Fatal("consolidation did not publish")
		}
		if err := f.svc.Reset(f.ctx(), f.owner); err != nil {
			t.Fatal(err)
		}
		if all, _ := f.cloud.List(f.ctx(), f.owner); len(all) != 0 {
			t.Fatal("reset left files", all)
		}
		if n := len(f.live(app.KindReset)); n != 0 {
			t.Fatalf("%d reset items left after a finished reset", n)
		}
		if r, _ := f.svc.Readiness(f.ctx(), f.owner, 1); r.MaxThreadCount != 0 || r.ValidSummary {
			t.Fatal("reset kept the readiness", r)
		}
		f.userRun("c", "r3", "z")
		f.drain()
		if ex, _ := f.models.counts(); ex != 2 {
			t.Fatalf("%d extractions; reset must let the same session be learned again", ex)
		}
		f.userRun("e", "r4a", "w")
		f.advance(7 * time.Hour)
		f.userRun("d", "r4", "w")
		f.run(app.KindGenerate)
		before, _ := f.models.counts()
		if len(f.live(app.KindStage1)) == 0 {
			t.Fatal("no stage-1 job to strand")
		}
		if err := f.svc.Reset(f.ctx(), f.owner); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			f.run(app.KindStage1)
		}
		if ex, _ := f.models.counts(); ex != before {
			t.Fatalf("a job queued before the reset extracted (%d, was %d)", ex, before)
		}
	})
}

// A reset whose request stopped after its first step is completed by
// memory.reset once the request's grace has passed.
func TestResetCompletedByItem(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		f.userRun("a", "r1", "x")
		f.drain()
		fail := true
		f.cloud.fail = func(op, _ string) error {
			if op == "delete" && fail {
				return errors.New("store down")
			}
			return nil
		}
		if err := f.svc.Reset(f.ctx(), f.owner); err == nil {
			t.Fatal("reset hid the failed emptying")
		}
		if n := len(f.live(app.KindReset)); n != 1 {
			t.Fatalf("%d reset items, want the one to complete it", n)
		}
		if err := f.svc.Reset(f.ctx(), f.owner); !errors.Is(err, app.ErrBusy) {
			t.Fatalf("second reset: %v, want busy", err)
		}
		fail = false
		f.advance(time.Minute)
		f.drain()
		if all, _ := f.cloud.List(f.ctx(), f.owner); len(all) != 0 {
			t.Fatal("reset item left files", all)
		}
	})
}

// A reset that runs out of retries still leaves the state cleared: the end
// hook clears it in the Tx that ends the item, whatever its attempts did.
// Here no attempt gets as far as clearing, and a stage-1 result written
// after the request is gone once the item has ended, not before.
func TestResetEndedClearsStateOfADeadReset(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		f.cloud.put(domain.SummaryFile, []byte(validSummary))
		f.cloud.fail = func(op, _ string) error {
			if op == "delete" {
				return errors.New("store down")
			}
			return nil
		}
		if err := f.svc.Reset(f.ctx(), f.owner); err == nil {
			t.Fatal("reset hid the failed emptying")
		}
		locked(t, db, f.owner, func(r app.StateRepo) error {
			return r.CompleteStage1(f.owner, "late", 5, &domain.Stage1Result{Summary: "facts"}, 5)
		})
		held := func() bool {
			var found bool
			locked(t, db, f.owner, func(r app.StateRepo) (err error) {
				_, found, err = r.Watermark(f.owner, "late")
				return err
			})
			return found
		}
		for i := 0; ; i++ {
			f.advance(2 * time.Hour)
			in, ok := f.claim(app.KindReset)
			if !ok {
				break
			}
			if i == 10 {
				t.Fatal("the reset item never ended")
			}
			if !held() {
				t.Fatalf("the state was cleared after %d failed attempts, before the item ended", i)
			}
			f.end(in, workdomain.Outcome{Kind: workdomain.OutcomeFailed, Retryable: true})
		}
		if n := len(f.live(app.KindReset)); n != 0 {
			t.Fatalf("%d reset items still live", n)
		}
		if held() {
			t.Fatal("the reset ended out of retries and left the state it was asked to clear")
		}
	})
}

// ContributeEpoch reads the live memory summary whenever an Epoch is opened
// (first turn or post-compaction Re-bake), ensures the branch's memory_threads
// row exists (inheriting Mode from parent lineage on non-delegated forks),
// never writes memory_threads.context or memory_runs, and selects access
// guidance according to DedicatedTools and HasCloudSpace.
func TestEpochContributorContract(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		if got := f.contribute("a", "r1"); len(got) != 0 {
			t.Fatal("context without a summary", got)
		}
		if th := f.thread("a"); th.Mode != app.ModeEnabled || th.Context != nil {
			t.Fatalf("thread a = %+v, want enabled with nil Context", th)
		}
		// Publishing a summary makes the next Epoch (e.g. after compaction)
		// pick it up instead of staying stuck on an empty thread pin.
		f.cloud.put(domain.SummaryFile, []byte(validSummary))
		got := f.contribute("a", "r2")
		if len(got) != 2 || !strings.Contains(got[0], "No history yet.") || !strings.Contains(got[1], "cloud_pull") {
			t.Fatalf("fresh epoch context = %q", got)
		}
		if f.thread("a").Context != nil {
			t.Fatal("ContributeEpoch wrote memory_threads.context")
		}
		// A failed summary read propagates its error so the loop can log and
		// proceed, while still creating the branch's memory_threads row.
		f.cloud.fail = func(op, _ string) error {
			if op == "read" {
				return errors.New("store down")
			}
			return nil
		}
		if frags, err := f.contributeWithCloud("b", "r3", true); err == nil || len(frags) != 0 {
			t.Fatalf("failed read = (%q, %v), want error and no fragments", frags, err)
		}
		if th := f.thread("b"); th.Mode != app.ModeEnabled || th.Context != nil {
			t.Fatalf("thread b after read error = %+v", th)
		}
		f.cloud.fail = nil
		gotB := f.contribute("b", "r4")
		if len(gotB) == 0 || !strings.Contains(gotB[0], "No history yet.") {
			t.Fatalf("retry after read error = %q", gotB)
		}
		// A later Epoch on the same branch refreshes from the updated summary.
		f.cloud.put(domain.SummaryFile, []byte(strings.Replace(validSummary, "No history yet.", "Changed.", 1)))
		if refreshed := f.contribute("b", "r5"); !strings.Contains(strings.Join(refreshed, ""), "Changed.") {
			t.Fatalf("new epoch did not pick up updated summary: %q", refreshed)
		}
		// A non-delegated fork inherits its parent's Mode (e.g. ModePolluted).
		state(f, func(r app.StateRepo) (struct{}, error) { return struct{}{}, r.Pollute(f.owner, "b") })
		f.src.lineage["fork"] = app.Lineage{Ancestors: []kernel.BranchID{"b"}}
		if fork := f.contribute("fork", "r6"); !strings.Contains(strings.Join(fork, ""), "Changed.") {
			t.Fatalf("fork context = %q", fork)
		}
		if th := f.thread("fork"); th.Mode != app.ModePolluted || th.Delegate || th.Context != nil {
			t.Fatalf("fork thread = %+v, want polluted with nil Context", th)
		}
		// Turning the switch off disables fragments and dedicated tools immediately.
		f.enable(false)
		if off := f.contribute("c", "r7"); len(off) != 0 {
			t.Fatal("context with the switch off", off)
		}
		if th := f.thread("c"); th.Mode != app.ModeEnabled || th.Context != nil {
			t.Fatalf("thread c with switch off = %+v", th)
		}
		if allowed, err := f.svc.ToolsAllowed(f.ctx(), f.owner); err != nil || allowed {
			t.Fatalf("ToolsAllowed with switch off = (%v, %v)", allowed, err)
		}
		// Cloud-disabled deployment without DedicatedTools must omit cloud_pull/cloud_push.
		f.enable(true)
		noCloud, err := f.contributeWithCloud("d", "r8", false)
		if err != nil || len(noCloud) == 0 || !strings.Contains(noCloud[0], "Changed.") {
			t.Fatalf("no-cloud without dedicated tools = (%q, %v)", noCloud, err)
		}
		if joined := strings.Join(noCloud, "\n"); strings.Contains(joined, "cloud_pull") || strings.Contains(joined, "cloud_push") || strings.Contains(joined, "memory list, read and search tools") {
			t.Fatalf("no-cloud without dedicated tools leaked access guidance: %q", joined)
		}
		// DedicatedTools on a cloud-disabled deployment uses toolsMapping.
		ded := newFx(t, db, func(c *domain.Config) { c.DedicatedTools = true })
		ded.enable(true)
		ded.cloud.put(domain.SummaryFile, []byte(validSummary))
		dedNoCloud, err := ded.contributeWithCloud("e", "r9", false)
		if err != nil || len(dedNoCloud) != 2 || !strings.Contains(dedNoCloud[1], "memory list, read and search tools") || strings.Contains(strings.Join(dedNoCloud, "\n"), "cloud_pull") {
			t.Fatalf("no-cloud with dedicated tools = (%q, %v)", dedNoCloud, err)
		}
		// LocalRoot with DedicatedTools uses local base_path and local tools guidance (never mentions cloud).
		localStore, err := memorydata.NewLocal(t.TempDir())
		must(t, "NewLocal", err)
		locDed := newFxWithCloud(t, db, localStore, func(c *domain.Config) { c.DedicatedTools = true })
		locDed.enable(true)
		must(t, "write local summary", localStore.Write(locDed.ctx(), locDed.owner, domain.SummaryFile, []byte(validSummary), ""))
		locFrags, err := locDed.contributeWithCloud("ld", "r9b", true)
		if err != nil || len(locFrags) != 2 || !strings.Contains(locFrags[0], localStore.LocalRoot()+"/rollout_summaries/") ||
			!strings.Contains(locFrags[1], "local directory "+localStore.LocalRoot()) ||
			strings.Contains(strings.Join(locFrags, "\n"), "cloud") {
			t.Fatalf("local root with dedicated tools = (%q, %v)", locFrags, err)
		}
		// UseMemories off returns nil fragments and disallows tools, while recording the thread row.
		noUse := newFx(t, db, func(c *domain.Config) { c.UseMemories, c.DedicatedTools = false, true })
		noUse.enable(true)
		noUse.cloud.put(domain.SummaryFile, []byte(validSummary))
		if frags := noUse.contribute("u", "r10"); len(frags) != 0 {
			t.Fatalf("UseMemories=false returned %q", frags)
		}
		if allowed, err := noUse.svc.ToolsAllowed(noUse.ctx(), noUse.owner); err != nil || allowed {
			t.Fatalf("ToolsAllowed with UseMemories=false = (%v, %v)", allowed, err)
		}
		if th := noUse.thread("u"); th.Mode != app.ModeEnabled || th.Context != nil {
			t.Fatalf("thread u = %+v", th)
		}
		assertNoLegacyContextOrRunWrites(t, db)
	})
}

// Generation is the session's own eligibility; context and tools are the
// deployment's, so a session that may not be learned from still reads
// memory. A delegated sub-agent's session reads memory and is never
// learned from.
func TestGenerationEligibilityDoesNotDisableUse(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db, func(c *domain.Config) { c.GenerateMemories, c.DedicatedTools = false, true })
		f.enable(true)
		f.cloud.put(domain.SummaryFile, []byte(validSummary))
		got := f.contribute("a", "r1")
		allowed, err := f.svc.ToolsAllowed(f.ctx(), f.owner)
		if err != nil || len(got) == 0 || !allowed || !strings.Contains(got[len(got)-1], "memory list, read and search tools") {
			t.Fatalf("allowed %v err %v context %q", allowed, err, got)
		}
		if f.thread("a").Mode != app.ModeDisabled {
			t.Fatalf("thread mode = %q, want disabled", f.thread("a").Mode)
		}
		f.ended(app.Ended{Run: "r1", Owner: f.owner, Branch: "a", Starts: true})
		if n := len(f.live(app.KindGenerate)); n != 0 {
			t.Fatalf("disabled session queued %d generate items", n)
		}

		g := newFx(t, db)
		g.enable(true)
		g.cloud.put(domain.SummaryFile, []byte(validSummary))
		g.src.lineage["sub"] = app.Lineage{Delegate: true}
		subGot := g.contribute("sub", "r2")
		if len(subGot) == 0 || !g.thread("sub").Delegate {
			t.Fatalf("sub-agent context %q thread %+v", subGot, g.thread("sub"))
		}
		g.ended(app.Ended{Run: "r2", Owner: g.owner, Branch: "sub", Starts: true})
		if n := len(g.live(app.KindGenerate)); n != 0 {
			t.Fatalf("sub-agent session queued %d generate items", n)
		}
	})
}

// Only a run that starts a user's turn, with a use that generates, queues
// memory.generate; a wake run's turn is a user's only when queued user
// input was delivered before its first reply.
func TestRunEndedTriggers(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		f.contribute("a", "cont")
		f.ended(app.Ended{Run: "cont", Owner: f.owner, Branch: "a"})
		if n := len(f.live(app.KindGenerate)); n != 0 {
			t.Fatalf("a continue queued %d", n)
		}
		f.enable(false)
		f.contribute("a", "off")
		f.ended(app.Ended{Run: "off", Owner: f.owner, Branch: "a", Starts: true})
		if n := len(f.live(app.KindGenerate)); n != 0 {
			t.Fatalf("a run with memory off queued %d", n)
		}
		f.enable(true)
		f.userRun("idle", "r0", "remember me")
		f.drain()
		f.advance(7 * time.Hour)
		notice := wire.Node{Role: wire.RoleUser, ClientID: "c1", Origin: wire.Origin{Run: "wake1"}, Parts: wire.Parts{wire.Text{Text: "task done"}},
			Display: []byte(`{"system_reminder":true}`)}
		f.contribute("w", "wake1")
		f.src.add("w", notice)
		f.ended(app.Ended{Run: "wake1", Owner: f.owner, Branch: "w", Starts: true, Wake: true})
		f.drain()
		if ex, _ := f.models.counts(); ex != 0 {
			t.Fatal("a notification wake learned")
		}
		input := wire.Node{Role: wire.RoleUser, ClientID: "c2", Origin: wire.Origin{Run: "wake2"}, Parts: wire.Parts{wire.Text{Text: "next"}}}
		f.contribute("w", "wake2")
		f.src.add("w", input)
		f.ended(app.Ended{Run: "wake2", Owner: f.owner, Branch: "w", Starts: true, Wake: true})
		f.drain()
		if ex, _ := f.models.counts(); ex == 0 {
			t.Fatal("a wake with queued user input did not learn")
		}
	})
}

// With disable_on_external_context, a run that took in external content
// pollutes its session, which is no longer learned from, and a session
// already consolidated queues a consolidation that drops it.
func TestExternalContextPollutesAndQueues(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db, func(c *domain.Config) { c.DisableOnExternalContext = true })
		f.enable(true)
		f.userRun("a", "r1", "x")
		f.drain()
		f.advance(7 * time.Hour)
		f.userRun("b", "r2", "y")
		f.drain()
		f.advance(time.Minute)
		f.contribute("a", "r3")
		f.src.add("a", wire.Node{Role: wire.RoleTool, Origin: wire.Origin{Run: "r3"}, Annotations: wire.Annotations{Sources: []wire.SourceID{"web:1"}},
			Parts: wire.Parts{wire.ToolResult{CallID: "c", Name: "WebSearch", Content: "page"}}})
		f.ended(app.Ended{Run: "r3", Owner: f.owner, Branch: "a"})
		f.run(app.KindGenerate)
		if f.thread("a").Mode != app.ModePolluted {
			t.Fatal("session not polluted")
		}
		if len(f.live(app.KindConsolidate)) != 1 {
			t.Fatal("the consolidated source's pollution queued no consolidation")
		}
		f.advance(domain.SuccessCooldown)
		f.drain()
		if r := rollouts(f.cloud); len(r) != 0 {
			t.Fatal("the polluted source stayed in memory", r)
		}
	})
}

// A polluted session takes no slot of the running cap: with the cap
// reached by the newest session being polluted, the two before it are the
// ones learned.
func TestPollutedSessionTakesNoSlotOfTheCap(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db, func(c *domain.Config) { c.DisableOnExternalContext = true })
		f.enable(true)
		for i, b := range []kernel.BranchID{"a", "b", "c"} {
			f.userRun(b, kernel.RunID("r-"+b), "about "+string(b))
			f.advance(time.Duration(i+1) * time.Minute)
		}
		f.drain()
		f.contribute("c", "r-ext")
		f.src.add("c", wire.Node{Role: wire.RoleTool, Origin: wire.Origin{Run: "r-ext"}, Annotations: wire.Annotations{Sources: []wire.SourceID{"web:1"}},
			Parts: wire.Parts{wire.ToolResult{CallID: "x", Name: "WebSearch", Content: "page"}}})
		f.ended(app.Ended{Run: "r-ext", Owner: f.owner, Branch: "c"})
		f.drain()
		if f.thread("c").Mode != app.ModePolluted {
			t.Fatal("session c was not polluted")
		}
		f.advance(7 * time.Hour)
		f.userRun("d", "r-d", "now")
		f.drain()
		learned := map[string]bool{}
		for _, in := range f.models.inputs {
			if m := regexp.MustCompile(`/v1/sessions/([a-z])\b`).FindStringSubmatch(strings.Join(in, "")); m != nil {
				learned[m[1]] = true
			}
		}
		if !learned["a"] || !learned["b"] || learned["c"] {
			t.Fatalf("learned sessions %v, want a and b and not the polluted c", learned)
		}
	})
}

// A cited source counts a use, whatever the run's use of memory.
func TestCitationsRecordUsage(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		f.userRun("a", "r1", "x")
		f.drain()
		f.advance(7 * time.Hour)
		f.userRun("b", "r2", "y")
		f.drain()
		src := f.thread("a").Source
		if err := f.svc.RecordUsage(f.ctx(), f.owner, "<oai-mem-citation><rollout_ids>\n"+src+"\n</rollout_ids></oai-mem-citation>"); err != nil {
			t.Fatal(err)
		}
		keys := state(f, func(r app.StateRepo) ([]domain.Stage1Key, error) {
			return r.SelectKeys(f.owner, f.clock.Now().Unix(), 10, 0)
		})
		if len(keys) != 1 || keys[0].ThreadID != src {
			t.Fatal("use not recorded", keys)
		}
	})
}

// A stage-1 job whose watermark an earlier attempt recorded, the case of a
// job taken over after its holder died past the commit, ends without a
// call; a deleted session is never a candidate.
func TestStage1RerunAndDeletedSource(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		f.userRun("a", "r1", "x")
		f.drain()
		f.advance(7 * time.Hour)
		f.userRun("b", "r2", "y")
		f.run(app.KindGenerate)
		in, _ := f.claim(app.KindStage1)
		task, _ := app.ParseTask(in.Payload)
		state(f, func(r app.StateRepo) (struct{}, error) {
			return struct{}{}, r.MarkStage1(f.owner, task.Thread, task.Watermark)
		})
		if out := f.svc.Stage1(f.ctx(), in); out.Kind != workdomain.OutcomeSucceeded {
			t.Fatal(out)
		}
		if ex, _ := f.models.counts(); ex != 0 {
			t.Fatal("a recorded watermark was extracted again")
		}
		f.end(in, workdomain.Outcome{Kind: workdomain.OutcomeSucceeded})
		f.advance(time.Minute)
		f.userRun("a", "r3", "more")
		f.src.deleted["a"] = true
		f.advance(7 * time.Hour)
		f.userRun("c", "r4", "z")
		f.drain()
		for _, in := range f.models.inputs {
			if strings.Contains(strings.Join(in, ""), "/v1/sessions/a") {
				t.Fatal("a deleted session was extracted")
			}
		}
	})
}

// A session memory never saw run, an imported one, is a candidate by its
// last activity once it has been idle long enough, and is learned in the
// deployment's mode.
func TestImportedSessionIsLearned(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		f.session("imported", "", "I deploy on Fridays")
		f.advance(time.Hour)
		f.userRun("b", "r1", "hello")
		f.drain()
		if ex, _ := f.models.counts(); ex != 0 {
			t.Fatal("a session active an hour ago was learned")
		}
		f.advance(6 * time.Hour)
		f.userRun("c", "r2", "hello")
		f.drain()
		found := false
		for _, in := range f.models.inputs {
			found = found || strings.Contains(strings.Join(in, ""), "I deploy on Fridays")
		}
		if !found || f.thread("imported").Mode != app.ModeEnabled {
			t.Fatal("the imported session was not learned")
		}
	})
}

// run's "run ended" event reaches memory with the run's model: a user run
// queues its generate task with that model, a delegated run nothing.
func TestOnRunEndedTakesTheRunsModel(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		end := func(run kernel.RunID, kind rundomain.RunKind) {
			f.contribute("b", run)
			must(t, "run ended", f.db.InTx(f.ctx(), func(ctx context.Context, tx store.Tx) error {
				return f.svc.OnRunEnded(ctx, tx, rundomain.RunEnded{Run: run, Owner: f.owner, Branch: "b", Kind: kind, Model: "m1"})
			}))
		}
		generate := func(run kernel.RunID) (app.Task, error) {
			it, _, err := f.work.Get(f.ctx(), workapp.RefKey(app.KindGenerate, workdomain.DedupeKey(run)))
			if err != nil {
				return app.Task{}, err
			}
			return app.ParseTask(it.Payload())
		}
		end("r-sub", rundomain.KindDelegated)
		if _, err := generate("r-sub"); !errors.Is(err, workapp.ErrNotFound) {
			t.Fatalf("a delegated run's generate task: %v, want none", err)
		}
		end("r-user", rundomain.KindUser)
		if task, err := generate("r-user"); err != nil || task.Model != "m1" || !task.Generate {
			t.Fatalf("task %+v, %v; want r-user's with model m1", task, err)
		}
	})
}

// A memory.generate item queued before a reset does not seed instructions
// or admit stage-1 or consolidation work when drained after the reset,
// while still marking external-content pollution on its session; a new user
// run after the reset learns again under the new epoch.
func TestResetSkipsQueuedGenerate(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		f.userRun("a", "r1", "I prefer spaces")
		f.drain()
		f.advance(7 * time.Hour)
		f.userRun("b", "r2", "trigger before reset")
		if it, _, err := f.work.Get(f.ctx(), workapp.RefKey(app.KindGenerate, "r2")); err != nil || it.State().Terminal() {
			t.Fatalf("r2 generate item before reset: %+v %v", it, err)
		}
		ex0, ag0 := f.models.counts()
		if err := f.svc.Reset(f.ctx(), f.owner); err != nil {
			t.Fatal(err)
		}
		if all, err := f.cloud.List(f.ctx(), f.owner); err != nil || len(all) != 0 {
			t.Fatalf("reset left cloud files: %v %v", all, err)
		}
		f.drain()
		if all, err := f.cloud.List(f.ctx(), f.owner); err != nil || len(all) != 0 {
			t.Fatalf("pre-reset generate recreated %d memory files: %v (%v)", len(all), all, err)
		}
		if ex, ag := f.models.counts(); ex != ex0 || ag != ag0 {
			t.Fatalf("pre-reset generate ran models: extracts=%d (was %d), agents=%d (was %d)", ex, ex0, ag, ag0)
		}
		f.userRun("c", "r3", "trigger after reset")
		f.drain()
		if ex, ag := f.models.counts(); ex != ex0+1 || ag != ag0+1 {
			t.Fatalf("post-reset run did not relearn: extracts=%d (want %d), agents=%d (want %d)", ex, ex0+1, ag, ag0+1)
		}
		if _, ok := f.cloud.get(domain.SummaryFile); !ok {
			t.Fatal("post-reset consolidation wrote no summary")
		}
		if r := rollouts(f.cloud); len(r) != 1 {
			t.Fatalf("post-reset rollout summaries = %v, want 1", r)
		}

		g := newFx(t, db, func(c *domain.Config) { c.DisableOnExternalContext = true })
		g.enable(true)
		g.contribute("p", "rp")
		g.src.add("p", wire.Node{Role: wire.RoleTool, Origin: wire.Origin{Run: "rp"}, Annotations: wire.Annotations{Sources: []wire.SourceID{"web:1"}},
			Parts: wire.Parts{wire.ToolResult{CallID: "c", Name: "WebSearch", Content: "page"}}})
		g.ended(app.Ended{Run: "rp", Owner: g.owner, Branch: "p", Starts: true})
		if err := g.svc.Reset(g.ctx(), g.owner); err != nil {
			t.Fatal(err)
		}
		g.drain()
		if g.thread("p").Mode != app.ModePolluted {
			t.Fatal("pre-reset generate dropped external-content pollution")
		}
		if all, err := g.cloud.List(g.ctx(), g.owner); err != nil || len(all) != 0 {
			t.Fatalf("polluting pre-reset generate wrote cloud files: %v %v", all, err)
		}
	})
}

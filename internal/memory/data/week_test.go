package data_test

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
)

// A week of one user's memory. Turn k is a new session; turns 0 to 2 are a
// burst in the first two hours, then one comes every 7 hours (just past the
// 6-hour idle floor and the 6-hour consolidation cooldown), so turn k can
// learn the session of turn k-1 and the ones before it. The running cap is
// 8. Along the way: a session polluted by external content after it was
// consolidated (hour 68), a delegated sub-agent's session that reads the
// summary (hour 48), and a reset right after the memory first became ready
// (hour 137), after which the same sessions are learned again.
const (
	weekTurns      = 25
	weekPollution  = 68
	weekSubAgent   = 48
	weekReset      = 137
	weekFirstReady = 21
)

// weekSession finds the session a stage-1 input is about.
var weekSession = regexp.MustCompile(`/v1/sessions/(s\d\d|sub)\b`)

// weekHour is when turn k starts, in hours from the start of the week.
func weekHour(k int) int {
	if k < 3 {
		return k
	}
	return 7*k - 12
}

// weekSources is how many sources the memory holds once turn k has run. A
// burst turn has no session idle long enough; from turn 3 on every earlier
// session is, so the memory holds all of them. Turn 12's consolidation
// leaves out the polluted session; the reset empties the memory, and the
// three turns after it learn 8 sessions each, newest first, but for the
// polluted one.
func weekSources(k int) int {
	switch {
	case k < 3:
		return 0
	case k < 12:
		return k
	case k < weekFirstReady+1:
		return k - 1
	}
	return min(8*(k-weekFirstReady), 23)
}

type weekConsolidation struct{ hour, sources int }

// week is one user's memory over the week, with what its model saw.
type week struct {
	*fx
	// log is every consolidation that ran the agent, and idle how long each
	// extracted session had been idle by then.
	log        []weekConsolidation
	idle       map[string][]time.Duration
	firstReady int
}

func newWeek(t *testing.T, db store.DB) *week {
	t.Helper()
	w := &week{fx: newFx(t, db, func(c *domain.Config) {
		c.DisableOnExternalContext = true
		c.MaxRolloutsPerStartup = 8
	}), idle: map[string][]time.Duration{}, firstReady: -1}
	w.models.extract = func(inputs []string) (string, error) {
		m := weekSession.FindStringSubmatch(strings.Join(inputs, ""))
		if m == nil {
			return "", errors.New("stage-1 input names no session")
		}
		w.src.mu.Lock()
		active := w.src.active[kernel.BranchID(m[1])]
		w.src.mu.Unlock()
		w.idle[m[1]] = append(w.idle[m[1]], w.clock.Now().Sub(active))
		return `{"rollout_summary":"learned","rollout_slug":"slug"}`, nil
	}
	w.models.consolidate = func(ctx context.Context, ws *domain.Workspace, _ string) error {
		n := 0
		for p := range ws.Files() {
			if strings.HasPrefix(p, "rollout_summaries/") && strings.HasSuffix(p, ".md") {
				n++
			}
		}
		w.log = append(w.log, weekConsolidation{w.hour(), n})
		return ws.Write(ctx, domain.SummaryFile, []byte(summaryBy(fmt.Sprintf("[sources %d]", n))))
	}
	w.enable(true)
	return w
}

func (w *week) hour() int { return int(w.clock.Now().Sub(start) / time.Hour) }

func (w *week) at(h int) { w.clock.AdvanceTo(start.Add(time.Duration(h) * time.Hour)) }

// holds reports whether the memory root has a rollout summary of session b.
func (w *week) holds(b string) bool {
	files, _ := w.cloud.List(w.ctx(), w.owner)
	for p := range files {
		if body, _ := w.cloud.get(p); strings.HasPrefix(p, "rollout_summaries/") && strings.Contains(body, "rollout_path: /v1/sessions/"+b+"\n") {
			return true
		}
	}
	return false
}

// turn is the user's turn k: a new session reads the memory, runs and ends,
// and the pipeline runs what that makes due.
func (w *week) turn(k int) {
	w.t.Helper()
	w.at(weekHour(k))
	b, run := kernel.BranchID(fmt.Sprintf("s%02d", k)), kernel.RunID(fmt.Sprintf("run-s%02d", k))
	shown := strings.Join(w.contribute(b, run), "")
	// A session is shown the summary of the consolidation before its turn:
	// none at the start and after the reset.
	if k == 0 || k == weekFirstReady+1 {
		if shown != "" {
			w.t.Errorf("turn %d was shown memory from nothing: %q", k, shown)
		}
	} else if want := fmt.Sprintf("[sources %d]", weekSources(k-1)); !strings.Contains(shown, want) {
		w.t.Errorf("turn %d was shown %q, want the summary of %s", k, shown, want)
	}
	w.session(b, run, "about "+string(b))
	w.ended(app.Ended{Run: run, Owner: w.owner, Branch: b, Starts: true})
	w.drain()

	n := weekSources(k)
	r, err := w.svc.Readiness(w.ctx(), w.owner, domain.ReadinessThreshold)
	if err != nil || !r.ValidSummary || r.MaxThreadCount != n || r.Ready != (n >= domain.ReadinessThreshold) {
		w.t.Errorf("turn %d: readiness %+v, %v; want a valid summary of %d sources, ready from %d", k, r, err, n, domain.ReadinessThreshold)
	}
	if got := len(rollouts(w.cloud)); got != n {
		w.t.Errorf("turn %d: %d rollout summaries, want %d", k, got, n)
	}
	if r.Ready && w.firstReady < 0 {
		w.firstReady = k
	}
	// The session learned at turn 6 stays in the memory until the
	// consolidation after its pollution drops it, and is not learned again.
	if held := w.holds("s05"); k >= 6 && held != (k < 12) {
		w.t.Errorf("turn %d: session s05 in memory = %v, want %v", k, held, k < 12)
	}
}

// subAgent is a delegated sub-agent's run: it reads the memory like any
// session and is never learned from.
func (w *week) subAgent() {
	w.t.Helper()
	w.at(weekSubAgent)
	w.src.lineage["sub"] = app.Lineage{Delegate: true, Parent: "s08"}
	shown := strings.Join(w.contribute("sub", "run-sub"), "")
	w.session("sub", "run-sub", "delegated work")
	w.ended(app.Ended{Run: "run-sub", Owner: w.owner, Branch: "sub"})
	w.drain()
	if u, _ := w.svc.RunUse(w.ctx(), "run-sub"); !u.Context || u.Generate || !strings.Contains(shown, "[sources 8]") {
		w.t.Errorf("sub-agent run: use %+v, shown %q; want the summary of 8 sources and no generation", u, shown)
	}
	if !w.thread("sub").Delegate {
		w.t.Error("the sub-agent's session is not marked delegated")
	}
}

// pollute is a run of session s05, consolidated by now, that takes in
// external content. The session is no longer learned from and a
// consolidation that drops it is queued, but it waits out the cooldown of
// the consolidation before.
func (w *week) pollute() {
	w.t.Helper()
	w.at(weekPollution)
	before := len(w.log)
	w.contribute("s05", "run-pollute")
	w.src.add("s05", wire.Node{Role: wire.RoleTool, Origin: wire.Origin{Run: "run-pollute"}, Annotations: wire.Annotations{Sources: []wire.SourceID{"web:1"}},
		Parts: wire.Parts{wire.ToolResult{CallID: "c", Name: "WebSearch", Content: "page"}}})
	w.ended(app.Ended{Run: "run-pollute", Owner: w.owner, Branch: "s05"})
	w.drain()
	if w.thread("s05").Mode != app.ModePolluted {
		w.t.Error("the session was not marked polluted")
	}
	if n := len(w.live(app.KindConsolidate)); n != 1 {
		w.t.Errorf("%d queued consolidations, want the one that drops the polluted session", n)
	}
	if len(w.log) != before || !w.holds("s05") {
		w.t.Error("the polluted session was dropped inside the cooldown of the consolidation before")
	}
}

// resetAfterReady resets the memory right after it first became ready: the
// files and the readiness are gone, the sessions and their modes stay.
func (w *week) resetAfterReady() {
	w.t.Helper()
	w.at(weekReset)
	if r, _ := w.svc.Readiness(w.ctx(), w.owner, domain.ReadinessThreshold); !r.Ready {
		w.t.Fatalf("the memory is not ready before the reset: %+v", r)
	}
	epoch := state(w.fx, func(r app.StateRepo) (int64, error) { return r.Epoch(w.owner) })
	if err := w.svc.Reset(w.ctx(), w.owner); err != nil {
		w.t.Fatal(err)
	}
	if files, _ := w.cloud.List(w.ctx(), w.owner); len(files) != 0 {
		w.t.Errorf("the reset left %d files", len(files))
	}
	if r, _ := w.svc.Readiness(w.ctx(), w.owner, 1); r.Ready || r.ValidSummary || r.MaxThreadCount != 0 {
		w.t.Errorf("readiness after the reset: %+v", r)
	}
	if now := state(w.fx, func(r app.StateRepo) (int64, error) { return r.Epoch(w.owner) }); now <= epoch {
		w.t.Errorf("the epoch %d did not move past %d", now, epoch)
	}
	if w.thread("s05").Mode != app.ModePolluted || w.thread("s00").Mode != app.ModeEnabled {
		w.t.Error("the reset changed the sessions' modes")
	}
}

// finish checks what the whole week left: every session was learned as often
// as it should, after the idle floor and within the age window, consolidations
// ran when the turns made them due and not closer than the cooldown.
func (w *week) finish() {
	w.t.Helper()
	if w.firstReady != weekFirstReady {
		w.t.Errorf("the memory first became ready at turn %d, want %d", w.firstReady, weekFirstReady)
	}
	for k := range weekTurns {
		b, want := fmt.Sprintf("s%02d", k), 2
		switch {
		case k == 24:
			want = 0
		case k == 5 || k >= weekFirstReady:
			want = 1
		}
		if got := len(w.idle[b]); got != want {
			w.t.Errorf("session %s was extracted %d times, want %d", b, got, want)
		}
	}
	if n := len(w.idle["sub"]); n != 0 {
		w.t.Errorf("the sub-agent's session was extracted %d times", n)
	}
	floor, window := time.Duration(w.cfg.MinRolloutIdleHours)*time.Hour, time.Duration(w.cfg.MaxRolloutAgeDays)*24*time.Hour
	for b, idles := range w.idle {
		for _, d := range idles {
			if d < floor || d > window {
				w.t.Errorf("session %s was extracted after %v idle, outside [%v, %v]", b, d, floor, window)
			}
		}
	}
	var want []weekConsolidation
	for k := range weekTurns {
		if k == 1 || k == 2 {
			continue // nothing changed in the memory, so no agent runs
		}
		want = append(want, weekConsolidation{weekHour(k), weekSources(k)})
	}
	if fmt.Sprint(w.log) != fmt.Sprint(want) {
		w.t.Errorf("consolidations that ran the agent (hour, sources):\n got %v\nwant %v", w.log, want)
	}
	for i := 1; i < len(w.log); i++ {
		prev, cur := w.log[i-1], w.log[i]
		sameEpoch := (prev.hour < weekReset) == (cur.hour < weekReset)
		if sameEpoch && prev.sources > 0 && time.Duration(cur.hour-prev.hour)*time.Hour < domain.SuccessCooldown {
			w.t.Errorf("consolidations at hours %d and %d are closer than the cooldown", prev.hour, cur.hour)
		}
	}
	if n := w.src.crossings(); n != 0 {
		w.t.Errorf("a session was read as an owner it does not belong to %d times", n)
	}
}

// One user's memory over a week of sessions: sessions are learned only after
// they have been idle for 6 hours, a trigger learns at most the running cap
// of them, newest first, and none twice; the memory is ready once a
// consolidation covers 20 sources; consolidations keep the cooldown, a
// polluted session leaves the memory at the next one; a sub-agent reads the
// memory and is never learned from; after a reset the same sessions are
// learned again, but for the polluted one.
func TestMemoryOverAWeek(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		w := newWeek(t, db)
		for k := range weekTurns {
			w.turn(k)
			switch k {
			case 8:
				w.subAgent()
			case 11:
				w.pollute()
			case weekFirstReady:
				w.resetAfterReady()
			}
		}
		w.finish()
	})
}

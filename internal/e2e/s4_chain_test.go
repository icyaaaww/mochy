//go:build e2e

package e2e

import (
	"net/http"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/testkit"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// attemptHolders is how many holders of one run may die before work gives
// the run up: the first attempt and the three retries that lease expiries
// spend (work's run.attempt spec).
const attemptHolders = 4

// runningOrGivenUp reads p's list once and reports whether branch's run is
// still running. A list that does not show it running must show it given
// up (failed): reads never end a run, only work's give-up does. One read
// per poll, so the give-up committing between two reads is not a failure.
func runningOrGivenUp(t *testing.T, p *proc, branch string) bool {
	t.Helper()
	b, ok := p.activity()[branch]
	if ok && b.Running && b.ActiveRun != nil && b.ActiveRun.Status == "running" {
		return true
	}
	if !ok || b.Running || b.LatestRun == nil || b.LatestRun.Status != "failed" {
		t.Fatalf("%s lists the branch as %+v, want its run running or given up", p.name, b)
	}
	return false
}

// requireRunning fails t unless p's list shows branch's run as still
// running: before the last holder dies work has not given the run up.
func requireRunning(t *testing.T, p *proc, branch string) {
	t.Helper()
	if !runningOrGivenUp(t, p, branch) {
		t.Fatalf("%s lists the run given up before its last holder died", p.name)
	}
}

// S4, J08: a read never ends a run, even when its holder is dead and its
// lease has expired; only recovery does. Four holders of one run die one
// after the other, each taken over by the server started after it; all the
// while the live server's list shows the run running. When the fourth is
// gone work gives the run up: the list says failed, the stream ends with
// RUN_ERROR, and the branch takes the next message.
func TestReadsDoNotExpireRunsAndCrashRecovers(t *testing.T) {
	t.Parallel()
	const ttl = 5 * time.Second
	flags := []string{"--lease-ttl", ttl.String()}
	dsn, dir := pgEngine.dsn(t), t.TempDir()
	gates := make([]*fakeoai.Gate, attemptHolders)
	var replies []fakeoai.Reply
	for i := range gates {
		gates[i] = fakeoai.NewGate()
		replies = append(replies, held(gates[i], "par", "tial"))
	}
	up := fakeoai.New(t, replies...)

	cur := startServer(t, "P0", dsn, filepath.Join(dir, "0"), flags...)
	preset := cur.configure(up)
	adm := cur.newTree(preset, "hi")
	for k := range gates {
		// The attempt of holder k starts; until it does, cur reads the
		// list over a run whose last holder is dead.
		eventually(t, "attempt "+strconv.Itoa(k+1)+" to call the model", func() bool {
			requireRunning(t, cur, adm.Branch)
			select {
			case <-gates[k].Reached():
				return true
			default:
				return false
			}
		})
		cur.kill()
		cur = startServer(t, "P"+strconv.Itoa(k+1), dsn, filepath.Join(dir, strconv.Itoa(k+1)), flags...)
	}

	// cur is the fifth server and finds no holder left to take over.
	st := cur.follow(adm, "")
	eventually(t, "the run given up", func() bool {
		return !runningOrGivenUp(t, cur, adm.Branch)
	})
	if b := cur.activity()[adm.Branch]; b.Running || b.ActiveRun != nil || b.Status != "idle" {
		t.Fatalf("the list after the run was given up: %+v", b)
	}
	es := st.toEndBy(t, time.Now().Add(testkit.Patience))
	errs := 0
	for _, e := range es {
		if e.Type == "RUN_ERROR" {
			errs++
		}
	}
	if end := es[len(es)-1]; errs != 1 || end.Type != "RUN_ERROR" {
		t.Fatalf("the stream ended with %s (%d RUN_ERROR)", end.Raw, errs)
	}
	if n := chatCalls(up); n != attemptHolders {
		t.Fatalf("the model was called %d times, want once per holder (%d)", n, attemptHolders)
	}

	up.Enqueue(fakeoai.Text("recovered"))
	again := cur.send(adm.Branch, preset, "again")
	if again.Queued {
		t.Fatalf("the next message was queued behind the dead run: %+v", again)
	}
	if got := text(cur.follow(again, "").toEnd(t)); got != "recovered" {
		t.Fatalf("the next message got %q, want recovered", got)
	}
	if code, _ := cur.do(http.MethodGet, "/livez", nil); code != http.StatusOK {
		t.Fatalf("/livez = %d", code)
	}
}

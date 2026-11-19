package execenvtest

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/testkit"
)

// Port of TestProcess_CloseKillsAndForgets: releasing a key that still runs
// kills its process group and forgets the key.
func testReleaseRunning(t *testing.T, s Subject) {
	ctx := testCtx(t)
	w := ensure(t, s).w
	key := start(t, w, "echo $$ > pid; exec sleep 60")
	pid := waitFile(t, w, "pid")
	must(t, "Release", w.Process().Release(ctx, key))
	testkit.Eventually(t, "process "+pid+" to end", testkit.Patience, func() bool { return !alive(t, w, pid) })
	_, err := w.Process().Read(ctx, key, 0, 10)
	wantErr(t, "Read after Release", err, execenv.ErrNotFound)
}

// Port of TestProcess_PipeMergesOutputAndReportsExit: stdout and stderr are
// one output in write order, and the exit code is reported as is.
func testMergedOutput(t *testing.T, s Subject) {
	w := ensure(t, s).w
	out, e := run(t, w, "echo out; sleep 0.05; echo err >&2; sleep 0.05; echo out2; exit 7")
	if out != "out\nerr\nout2\n" || e != (execenv.Exit{Code: 7}) {
		t.Fatalf("output %q, exit %+v", out, e)
	}
}

// Port of TestProcess_KillEscalatesPastTrappedTerm: Kill sends TERM first,
// and a command that ignores TERM is killed with KILL once the grace has
// passed, not before. Whether TERM came is the exit status of a command
// TERM ends by default, which the kernel decides when TERM is sent; a trap
// that records it would have to run before the KILL, which a starved shell
// does not.
func testKillEscalates(t *testing.T, s Subject) {
	ctx := testCtx(t)
	w := ensure(t, s).w
	probe := start(t, w, "echo ready > ready-probe; exec sleep 60")
	waitFile(t, w, "ready-probe")
	// The grace only has to outlast the TERM; Kill returns at the exit.
	must(t, "Kill the probe", w.Process().Kill(ctx, probe, 10*time.Second))
	e := waitExit(t, w, probe)
	t.Logf("probe exit %+v", e)
	if !s.NotApplicable.Has(t, "Signals", e.Signal == "TERM") {
		return
	}
	key := start(t, w, `trap '' TERM; sh -c 'trap "" TERM; echo $$ > child; exec sleep 60' & echo ready > ready; wait`)
	waitFile(t, w, "ready")
	child := waitFile(t, w, "child")
	const grace = 300 * time.Millisecond
	began := time.Now()
	must(t, "Kill", w.Process().Kill(ctx, key, grace))
	e = waitExit(t, w, key)
	took := time.Since(began)
	t.Logf("exit %+v after %v", e, took)
	if e.Signal != "KILL" {
		t.Fatalf("Exit after Kill = %+v, want KILL", e)
	}
	testkit.Eventually(t, "child killed after escalation", testkit.Patience, func() bool { return !alive(t, w, child) })
	if took < grace {
		t.Fatalf("killed after %v, before the %v grace", took, grace)
	}
}

// Port of TestContract_ConcurrentCalls: distinct keys started and read
// concurrently in one world each get their own output.
func testConcurrentDistinctKeys(t *testing.T, s Subject) {
	w := ensure(t, s).w
	const n = 10
	outs := make([]string, n)
	exits := make([]execenv.Exit, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			key := execenv.StartKey(uniq("k-"))
			if err := w.Process().Start(testCtx(t), key, sh(fmt.Sprintf("sleep 0.0%d; echo call-%d", i, i))); err != nil {
				t.Errorf("Start %d: %v", i, err)
				return
			}
			b, e := readAll(t, w, key, 0)
			outs[i], exits[i] = string(b), e
		})
	}
	wg.Wait()
	for i := range n {
		if want := fmt.Sprintf("call-%d\n", i); outs[i] != want || exits[i].Code != 0 {
			t.Errorf("call %d: output %q exit %+v, want %q", i, outs[i], exits[i], want)
		}
	}
}

func testKillHonoursTermHandler(t *testing.T, s Subject) {
	w := ensure(t, s).w
	key := start(t, w, `trap 'echo cleaned; exit 0' TERM; echo ready > ready; while :; do sleep 0.1; done`)
	waitFile(t, w, "ready")
	const grace = 10 * time.Second
	began := time.Now()
	must(t, "Kill", w.Process().Kill(testCtx(t), key, grace))
	if took := time.Since(began); took >= grace {
		t.Fatalf("Kill took %v, it waited out the %v grace though the command ended at the TERM", took, grace)
	}
	out, exit := readAll(t, w, key, 0)
	if !s.NotApplicable.Has(t, "Signals", exit.Signal != "KILL") {
		return
	}
	if exit != (execenv.Exit{Code: 0}) || !strings.Contains(string(out), "cleaned") {
		t.Fatalf("TERM handler: %q %+v", out, exit)
	}
}

func testKillAfterExitIsNoop(t *testing.T, s Subject) {
	w := ensure(t, s).w
	key := start(t, w, "exit 4")
	if exit := waitExit(t, w, key); exit != (execenv.Exit{Code: 4}) {
		t.Fatalf("before Kill: %+v", exit)
	}
	must(t, "Kill exited process", w.Process().Kill(testCtx(t), key, time.Second))
	if exit := waitExit(t, w, key); exit != (execenv.Exit{Code: 4}) {
		t.Fatalf("after Kill: %+v", exit)
	}
}

// A Release from another instance races a Read blocked on a silent command
// and a Kill of it, whichever lands first. The Release returns nil; the
// Read returns the command's end or ErrNotFound (never data: it prints
// nothing); the Kill returns nil or ErrNotFound; none hangs, no command is
// left running, and the key afterwards is gone or ended. A Kill that lands
// after the Release fences the key like any Kill of an unknown key, so the
// Read is at offset 0, which every incarnation of the key can answer.
func testReleaseRacesReadAndKill(t *testing.T, s Subject) {
	wd := ensure(t, s)
	peer := open(t, s.NewPeer(), wd.ref)
	const rounds = 5
	for i := range rounds {
		pidFile := fmt.Sprintf("race-%d", i)
		key := start(t, wd.w, "echo $$ > "+pidFile+"; exec sleep 60")
		pid := waitFile(t, wd.w, pidFile)

		gate := make(chan struct{})
		var (
			wg                           sync.WaitGroup
			chunk                        execenv.Chunk
			readErr, killErr, releaseErr error
		)
		readCtx, killCtx, releaseCtx := testCtx(t), testCtx(t), testCtx(t)
		wg.Go(func() {
			<-gate
			chunk, readErr = wd.w.Process().Read(readCtx, key, 0, 4096)
		})
		wg.Go(func() {
			<-gate
			killErr = wd.w.Process().Kill(killCtx, key, 5*time.Second)
		})
		wg.Go(func() {
			<-gate
			releaseErr = peer.Process().Release(releaseCtx, key)
		})
		close(gate)
		wg.Wait()

		must(t, "Release", releaseErr)
		if killErr != nil && !errors.Is(killErr, execenv.ErrNotFound) {
			t.Fatalf("round %d: Kill raced by a Release: %v, want nil or ErrNotFound", i, killErr)
		}
		if readErr != nil {
			wantErr(t, "Read raced by a Release", readErr, execenv.ErrNotFound)
		} else if chunk.Exit == nil || len(chunk.Data) != 0 {
			t.Fatalf("round %d: Read raced by a Release returned %q with exit %v, want the end of the command", i, chunk.Data, chunk.Exit)
		}
		testkit.Eventually(t, "process "+pid+" to end", testkit.Patience, func() bool { return !alive(t, wd.w, pid) })
		if _, err := wd.w.Process().Wait(testCtx(t), key); err != nil {
			wantErr(t, "Wait on the raced key", err, execenv.ErrNotFound)
		}
	}
}

// Output larger than one reply is read in pieces whatever the reader asks
// for: each piece starts where the last ended, the pieces joined are the
// output once and in order, and the exit comes at the end of the output and
// not before (with the last bytes, or in an empty piece after them). The reader asks for far more than any provider returns at
// once, so the cut falls wherever the provider's own limit puts it.
func testLargeOutputReadsInPieces(t *testing.T, s Subject) {
	const size = 600 << 10
	want := strings.Repeat("0123456789abcdef\n", size/17+1)[:size]
	w := ensure(t, s).w
	key := start(t, w, "yes 0123456789abcdef | head -c "+strconv.Itoa(size))
	var got []byte
	pieces := 0
	for off := int64(0); ; pieces++ {
		c, err := w.Process().Read(testCtx(t), key, off, 8<<20)
		must(t, "Read", err)
		if c.Next != off+int64(len(c.Data)) {
			t.Fatalf("Read at %d: Next = %d with %d bytes", off, c.Next, len(c.Data))
		}
		if len(c.Data) == 0 && c.Exit == nil {
			t.Fatalf("Read at %d returned nothing and no exit", off)
		}
		got, off = append(got, c.Data...), c.Next
		if c.Exit != nil {
			if off != size || c.Exit.Code != 0 {
				t.Fatalf("exit %+v at %d of %d bytes", *c.Exit, off, size)
			}
			break
		}
	}
	if string(got) != want {
		t.Fatalf("the %d pieces joined differ from the output: %d bytes against %d", pieces+1, len(got), len(want))
	}
	if pieces == 0 {
		t.Logf("the provider returned the %d KiB in one piece", size>>10)
	}
}

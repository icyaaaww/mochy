//go:build darwin || linux

package toolrttest

import (
	"context"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
)

var resumableCases = []testCase{
	{"ResumableFinishes", testResumableFinishes},
	{"YieldNowBackgrounds", func(t *testing.T, c *env) { testBackgrounds(t, c, yieldNow) }},
	{"YieldAfterBackgrounds", func(t *testing.T, c *env) { testBackgrounds(t, c, yieldAfter) }},
	{"ZeroRefCannotBackground", testZeroRefCannotBackground},
}

// lateScript outlasts the 100ms YieldAfter by a wide margin: under a loaded
// full-suite run a 1s script once finished before the yield landed.
const lateScript = "sleep 3; echo done"

func yieldNow(inv *toolrt.Invocation) {
	ch := make(chan struct{})
	close(ch)
	inv.YieldNow = ch
}

func yieldAfter(inv *toolrt.Invocation) { inv.YieldAfter = 100 * time.Millisecond }

// Without YieldAfter or YieldNow a slow call never goes to the background.
func testResumableFinishes(t *testing.T, c *env) {
	for i, script := range []string{"echo hi", "sleep 0.5; echo hi"} {
		inv, rec := c.inv(Shell, i+1, args{Script: script})
		o, err := c.s.Exec(testCtx(t), inv)
		must(t, "Exec "+script, err)
		wantResult(t, o, false, "hi\n")
		rec.wantOnly(t, inv.Exec)
	}
	inv, _ := c.inv(Shell, 3, args{Script: "exit 3"})
	o, err := c.s.Exec(testCtx(t), inv)
	must(t, "Exec exit 3", err)
	wantResult(t, o, true, "")
}

// A backgrounded call outlives the attempt's ctx, carries a Handle whose Ref
// is the world's, and awaiting it from either process gives one result.
func testBackgrounds(t *testing.T, c *env, trigger func(*toolrt.Invocation)) {
	inv, _ := c.inv(Shell, 1, args{Script: lateScript})
	trigger(&inv)
	attempt, endAttempt := context.WithCancel(testCtx(t))
	o, err := c.s.Exec(attempt, inv)
	endAttempt()
	must(t, "Exec", err)
	d := wantBackground(t, inv, o)

	key := execenv.StartKey("rt-" + string(inv.Exec))
	c.f.st.mu.Lock()
	started := c.f.st.startRefs[string(key)]
	c.f.st.mu.Unlock()
	if started == "" || c.f.ref == (execenv.Ref{}) || started != refString(c.f.ref) {
		t.Fatalf("started in world %q, want %q", started, refString(c.f.ref))
	}
	// The world reopened from the Ref reads the same process by StartKey.
	w, err := c.f.Worlds().Open(testCtx(t), c.f.ref)
	must(t, "Open(Ref)", err)
	if _, err := w.Process().Read(testCtx(t), key, 0, 1); err != nil {
		t.Fatalf("reopened world cannot read the process: %v", err)
	}

	rec := &recorder{}
	first, err := c.peer.Await(testCtx(t), awaitScope(inv.Scope), d, rec)
	must(t, "Await from the peer", err)
	wantResult(t, first, false, "done\n")
	if len(rec.seen()) == 0 {
		t.Fatal("Await reported no progress through its Emitter")
	}
	rec.wantOnly(t, inv.Exec)
	again, err := c.s.Await(testCtx(t), awaitScope(inv.Scope), d, &recorder{})
	must(t, "Await again", err)
	if again.IsError != first.IsError || text(again) != text(first) {
		t.Fatalf("second Await gave %q (IsError %v), first %q", text(again), again.IsError, text(first))
	}
}

func wantBackground(t *testing.T, inv toolrt.Invocation, o toolrt.Outcome) tool.Deferred {
	t.Helper()
	if o.Deferred == nil {
		t.Fatalf("Exec gave result %q, want a background Deferred", text(o))
	}
	d := *o.Deferred
	if d.Kind != tool.DeferBackground || d.Exec != inv.Exec || d.Pos != inv.Pos || len(d.Handle) == 0 {
		t.Fatalf("Deferred = {%s %q %+v handle %dB}, want background for %q", d.Kind, d.Exec, d.Pos, len(d.Handle), inv.Exec)
	}
	return d
}

// A world that cannot be reopened cannot carry a background Handle.
func testZeroRefCannotBackground(t *testing.T, c *env) {
	inv, _ := c.inv(Shell, 1, args{Script: lateScript})
	inv.World = zeroRefWorld{c.f.world}
	yieldNow(&inv)
	o, err := c.s.Exec(testCtx(t), inv)
	must(t, "Exec", err)
	wantResult(t, o, true, "")
}

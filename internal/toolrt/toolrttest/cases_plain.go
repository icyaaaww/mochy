//go:build darwin || linux

package toolrttest

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
)

var plainCases = []testCase{
	{"PlainResult", testPlainResult},
	{"ToolErrorIsResult", testToolErrorIsResult},
	{"ToolPanicIsResult", testToolPanicIsResult},
	{"ScopeReachesTool", testScopeReachesTool},
	{"ConcurrentExec", testConcurrentExec},
	{"DoneCtxRunsNothing", testDoneCtxRunsNothing},
	{"NilWorldIsError", testNilWorldIsError},
	{"NilLeaseWritesNothing", testNilLeaseWritesNothing},
	{"LostLeaseWritesNothing", testLostLeaseWritesNothing},
}

func testPlainResult(t *testing.T, c *env) {
	inv, rec := c.inv(Echo, 1, args{Text: "hello"})
	o, err := c.s.Exec(testCtx(t), inv)
	must(t, "Exec", err)
	wantResult(t, o, false, "hello")
	rec.wantOnly(t, inv.Exec)
}

func testToolErrorIsResult(t *testing.T, c *env) {
	inv, _ := c.inv(Echo, 1, args{Text: "x", Fail: true})
	o, err := c.s.Exec(testCtx(t), inv)
	must(t, "Exec of a failing tool", err)
	wantResult(t, o, true, "")
}

// The Scope a plain tool reads through ScopeOf is the Invocation's Scope.
func testScopeReachesTool(t *testing.T, c *env) {
	inv, _ := c.inv(Echo, 1, args{Text: "scope"})
	_, err := c.s.Exec(testCtx(t), inv)
	must(t, "Exec", err)
	c.f.st.mu.Lock()
	got, ok := c.f.st.scopes["scope"]
	c.f.st.mu.Unlock()
	if !ok {
		t.Fatal("tool did not run")
	}
	want := inv.Scope
	if got.Owner != want.Owner || got.Run != want.Run || got.RunExec != want.RunExec ||
		got.Branch != want.Branch || got.Exec != want.Exec || got.Pos != want.Pos {
		t.Fatalf("tool saw identity %+v, want %+v", got, want)
	}
	if got.Lease == nil || *got.Lease != *want.Lease {
		t.Fatalf("tool saw Lease %v, want %v", got.Lease, *want.Lease)
	}
	if !reflect.DeepEqual(got.Selection, want.Selection) {
		t.Fatalf("tool saw Selection %+v, want %+v", got.Selection, want.Selection)
	}
	if got.World == nil || got.World.Ref() != want.World.Ref() {
		t.Fatal("tool did not see the Invocation's World")
	}
}

func testConcurrentExec(t *testing.T, c *env) {
	const n = 16
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			want := fmt.Sprintf("call-%d", i)
			inv, rec := c.inv(Echo, i+1, args{Text: want})
			o, err := c.s.Exec(testCtx(t), inv)
			switch {
			case err != nil:
				errs <- err
			case o.IsError || text(o) != want:
				errs <- fmt.Errorf("call %d got %q (IsError %v)", i, text(o), o.IsError)
			}
			for _, e := range rec.seen() {
				if e != inv.Exec {
					errs <- fmt.Errorf("call %d progress for %q", i, e)
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func testDoneCtxRunsNothing(t *testing.T, c *env) {
	ctx, cancel := context.WithCancel(testCtx(t))
	cancel()
	for _, name := range []string{Echo, Note, Shell} {
		inv, _ := c.inv(name, 1, args{Text: "x", Script: "echo ran"})
		_, err := c.s.Exec(ctx, inv)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Exec(%s) on a done ctx: err = %v, want context.Canceled", name, err)
		}
	}
	if n := c.f.st.runsOf(Echo) + c.f.st.runsOf(Note); n != 0 {
		t.Fatalf("tools ran %d times on a done ctx", n)
	}
	c.f.st.mu.Lock()
	defer c.f.st.mu.Unlock()
	if len(c.f.st.startRefs) != 0 || len(c.f.st.notes) != 0 {
		t.Fatal("a done ctx started a process or wrote state")
	}
}

func testNilWorldIsError(t *testing.T, c *env) {
	for _, name := range []string{NeedsWorld, Shell} {
		inv, _ := c.inv(name, 1, args{Script: "echo ran"})
		inv.World = nil
		o, err := c.s.Exec(testCtx(t), inv)
		must(t, "Exec "+name+" without a world", err)
		wantResult(t, o, true, "")
	}
	c.f.st.mu.Lock()
	defer c.f.st.mu.Unlock()
	if len(c.f.st.startRefs) != 0 {
		t.Fatal("a process started without a world")
	}
}

func (s *state) noteCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.notes)
}

func testNilLeaseWritesNothing(t *testing.T, c *env) {
	inv, _ := c.inv(Note, 1, args{Text: "n"})
	inv.Lease = nil
	o, err := c.s.Exec(testCtx(t), inv)
	must(t, "Exec without a lease", err)
	wantResult(t, o, true, "")
	if n := c.f.st.noteCount(); n != 0 {
		t.Fatalf("wrote %d notes without a lease", n)
	}
}

// A lease taken over between building the call and running it writes
// nothing; the current lease writes exactly once.
func testLostLeaseWritesNothing(t *testing.T, c *env) {
	stale, _ := c.inv(Note, 1, args{Text: "stale"})
	c.f.st.mu.Lock()
	c.f.st.noteGen++
	c.f.st.mu.Unlock()
	o, err := c.s.Exec(testCtx(t), stale)
	must(t, "Exec with a lost lease", err)
	wantResult(t, o, true, "")
	if n := c.f.st.noteCount(); n != 0 {
		t.Fatalf("wrote %d notes with a lost lease", n)
	}
	cur, _ := c.inv(Note, 2, args{Text: "current"})
	o, err = c.s.Exec(testCtx(t), cur)
	must(t, "Exec with the current lease", err)
	wantResult(t, o, false, "noted")
	if n := c.f.st.noteCount(); n != 1 {
		t.Fatalf("wrote %d notes with the current lease, want 1", n)
	}
}

func testToolPanicIsResult(t *testing.T, c *env) {
	inv, _ := c.inv(Movable, 1, args{Panic: true})
	inv.YieldNow = make(chan struct{})
	outcome, err := c.s.Exec(testCtx(t), inv)
	must(t, "Exec panicking tool", err)
	if !outcome.IsError || outcome.Deferred != nil {
		t.Fatalf("panic outcome: %+v", outcome)
	}
	next, _ := c.inv(Echo, 2, args{Text: "still running"})
	outcome, err = c.s.Exec(testCtx(t), next)
	must(t, "Exec after panic", err)
	wantResult(t, outcome, false, "still running")
}

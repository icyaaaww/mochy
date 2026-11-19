package testkit

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// tolerated are goroutines a process starts once and keeps by design, so
// they are not leaks of the test that happened to start them first.
var tolerated = []string{
	"os/signal.loop", // the reader signal.Notify starts for the process
}

// NoLeaks runs run, the test binary's tests (m.Run, or a wrapper such as
// matrix.Main), and returns its exit code. When run passed it then waits up
// to Patience for every goroutine started during run to end; any still
// running at the deadline are printed with their stacks to stderr and the
// result is 1. The process-wide goroutines the standard library keeps are
// not counted.
//
//	func TestMain(m *testing.M) { os.Exit(testkit.NoLeaks(m.Run)) }
//
// It checks the whole binary after its last test, so parallel tests cannot
// blame each other. A failing run is returned as it is: its goroutines are
// usually the failure's debris, not news.
func NoLeaks(run func() int) int {
	return noLeaks(os.Stderr, run, Patience)
}

func noLeaks(w io.Writer, run func() int, timeout time.Duration) int {
	base := goroutineIDs()
	if code := run(); code != 0 {
		return code
	}
	left := leaksAfter(base, timeout)
	if len(left) == 0 {
		return 0
	}
	fmt.Fprintf(w, "testkit: %d goroutine(s) started by the tests still running after %v:\n\n%s\n",
		len(left), timeout, strings.Join(left, "\n\n"))
	return 1
}

// leaksAfter polls until no goroutine outside base is left, or timeout, and
// returns the stacks of those still running then.
func leaksAfter(base map[uint64]bool, timeout time.Duration) []string {
	var left []string
	waitUntil(timeout, func() bool {
		left = newGoroutines(base)
		return len(left) == 0
	})
	return left
}

// newGoroutines returns the stacks of running goroutines outside base,
// leaving out the tolerated ones.
func newGoroutines(base map[uint64]bool) []string {
	var out []string
	for _, g := range stacks() {
		id, ok := goroutineID(g)
		if !ok || base[id] || isTolerated(g) {
			continue
		}
		out = append(out, g)
	}
	return out
}

func goroutineIDs() map[uint64]bool {
	ids := map[uint64]bool{}
	for _, g := range stacks() {
		if id, ok := goroutineID(g); ok {
			ids[id] = true
		}
	}
	return ids
}

// stacks returns one stack trace per user goroutine.
func stacks() []string {
	buf := make([]byte, 64<<10)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			return strings.Split(strings.TrimSpace(string(buf[:n])), "\n\n")
		}
		buf = make([]byte, 2*len(buf))
	}
}

// goroutineID parses the header line "goroutine 12 [chan receive]:". IDs
// are never reused within a process, so they identify a goroutine safely.
func goroutineID(stack string) (uint64, bool) {
	rest, ok := strings.CutPrefix(stack, "goroutine ")
	if !ok {
		return 0, false
	}
	num, _, ok := strings.Cut(rest, " ")
	if !ok {
		return 0, false
	}
	id, err := strconv.ParseUint(num, 10, 64)
	return id, err == nil
}

func isTolerated(stack string) bool {
	return slices.ContainsFunc(tolerated, func(s string) bool { return strings.Contains(stack, s) })
}

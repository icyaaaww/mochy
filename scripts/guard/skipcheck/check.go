package main

import (
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
)

// event is the part of a `go test -json` line the check reads.
type event struct {
	Action     string
	Package    string
	Test       string
	Output     string
	ImportPath string
}

type testKey struct{ pkg, test string }

// checker follows one `go test -json` stream. It prints what a reader
// needs, a failing test's output and every package's result, and drops
// the rest; it records every SKIP against the ledger.
type checker struct {
	l      *ledger
	facts  map[string]bool
	module string // module path, trimmed off package import paths
	out    io.Writer

	logs   map[testKey][]string // output of tests still running
	seen   map[*entry]bool
	passed map[string]bool // packages that ended in pass
	skips  []testKey       // allowed parent skips hide their children
	probs  []string
}

func newChecker(l *ledger, facts map[string]bool, module string, out io.Writer) *checker {
	return &checker{l: l, facts: facts, module: module, out: out,
		logs: map[testKey][]string{}, seen: map[*entry]bool{}, passed: map[string]bool{}}
}

// noise is package-level output a passing run repeats for every package.
var noise = regexp.MustCompile(`^(PASS|\?   \t.*\[no test files\])\n?$`)

func (c *checker) event(ev event) {
	switch ev.Action {
	case "build-output":
		fmt.Fprint(c.out, ev.Output)
		return
	case "output":
		if ev.Test == "" {
			if !noise.MatchString(ev.Output) {
				fmt.Fprint(c.out, ev.Output)
			}
			return
		}
		k := testKey{ev.Package, ev.Test}
		c.logs[k] = append(c.logs[k], ev.Output)
		return
	}
	if ev.Test == "" {
		if ev.Action == "pass" {
			c.passed[c.dir(ev.Package)] = true
		}
		return
	}
	k := testKey{ev.Package, ev.Test}
	switch ev.Action {
	case "fail":
		for _, s := range c.logs[k] {
			fmt.Fprint(c.out, s)
		}
	case "skip":
		c.skipped(ev.Package, ev.Test, c.logs[k])
	case "pass":
	default:
		return
	}
	delete(c.logs, k)
}

// dir is the package's directory relative to the module root.
func (c *checker) dir(pkg string) string {
	if pkg == c.module {
		return "."
	}
	return strings.TrimPrefix(pkg, c.module+"/")
}

// naSkip is the line contract.NotApplicable.Need logs when it skips.
var naSkip = regexp.MustCompile(`^\S+\.go:\d+: \S+ not applicable: \S`)

func (c *checker) skipped(pkg, test string, log []string) {
	dir := c.dir(pkg)
	var match []*entry
	for _, e := range c.l.entries {
		if e.covers(dir) && e.test.MatchString(test) {
			match = append(match, e)
		}
	}
	if len(match) == 0 {
		c.probs = append(c.probs, fmt.Sprintf("unregistered SKIP %s %s: %s\n    register it in %s, or make the test run:\n    skip %s %s <conditions> <reason>",
			dir, test, why(log), c.l.name, dir, regexp.QuoteMeta(test)))
		return
	}
	na := slices.ContainsFunc(log, func(s string) bool { return naSkip.MatchString(strings.TrimSpace(s)) })
	for _, e := range match {
		if e.applies(c.facts) && e.contract == na {
			c.seen[e] = true
			c.skips = append(c.skips, testKey{dir, test})
			return
		}
	}
	e := match[0]
	c.seen[e] = true
	switch {
	case e.contract:
		c.probs = append(c.probs, fmt.Sprintf("SKIP %s %s: %s\n    %s:%d takes only contract.NotApplicable's skips; register this one as a skip line",
			dir, test, why(log), c.l.name, e.line))
	default:
		c.probs = append(c.probs, fmt.Sprintf("SKIP %s %s: %s\n    %s:%d registers it for %s only, which this run does not have",
			dir, test, why(log), c.l.name, e.line, strings.Join(e.when, ",")))
	}
}

// why is the skip's reason: the test's last line of output that is not
// the framework's. The skip's own line is the last; logs before it are left out.
func why(log []string) string {
	for _, s := range slices.Backward(log) {
		if s = strings.TrimSpace(s); s != "" && !strings.HasPrefix(s, "=== ") && !strings.HasPrefix(s, "--- ") {
			return s
		}
	}
	return "(no reason printed)"
}

// finish prints the output of tests that never ended (a panic or a
// timeout took the binary down) and returns every problem: the SKIPs
// above, and each entry expected in this run whose package passed without
// that SKIP. A package that failed or did not run proves nothing about
// its entries.
func (c *checker) finish() []string {
	keys := make([]testKey, 0, len(c.logs))
	for k := range c.logs {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b testKey) int {
		return strings.Compare(a.pkg+"\x00"+a.test, b.pkg+"\x00"+b.test)
	})
	for _, k := range keys {
		for _, s := range c.logs[k] {
			fmt.Fprint(c.out, s)
		}
	}
	for _, e := range c.l.entries {
		if e.applies(c.facts) && !c.seen[e] && c.anyPassed(e) && !c.parentSkipped(e) {
			c.probs = append(c.probs, fmt.Sprintf("%s:%d: %s %s registered for %s did not skip in this run: delete the entry, or narrow its conditions",
				c.l.name, e.line, e.pkg, e.pattern, strings.Join(e.when, ",")))
		}
	}
	return c.probs
}

// anyPassed reports whether a package e covers ended in pass.
func (c *checker) anyPassed(e *entry) bool {
	for dir := range c.passed {
		if e.covers(dir) {
			return true
		}
	}
	return false
}

// A skipped suite never starts its subtests; their entries are checked when
// that suite runs, rather than reported stale because its dependency is absent.
func (c *checker) parentSkipped(e *entry) bool {
	return slices.ContainsFunc(c.skips, func(k testKey) bool {
		return e.covers(k.pkg) && e.test.MatchString(k.test+"/")
	})
}

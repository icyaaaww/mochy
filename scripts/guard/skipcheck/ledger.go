package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// builtin conditions need no declaration: always holds in every run, and
// the GOOS names hold where the tests run.
var builtin = []string{"always", "darwin", "linux", "windows"}

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// entry is one skip or contract line: the tests of pkg whose full name
// test matches may skip in a run that has any of the conditions in when.
// A contract entry takes only the skips contract.NotApplicable makes, in
// every run.
type entry struct {
	line     int
	contract bool
	pkg      string // directory relative to the module root; dir/... is dir and below
	pattern  string
	test     *regexp.Regexp
	when     []string
	reason   string
}

type ledger struct {
	name    string            // the file's name in messages
	conds   map[string]string // declared condition -> what it means
	entries []*entry
}

// parseLedger reads the ledger. root is the module root package
// directories are checked against. Every malformed line is a problem,
// reported all at once.
func parseLedger(name string, r io.Reader, root string) (*ledger, []string) {
	l := &ledger{name: name, conds: map[string]string{}}
	var probs []string
	bad := func(n int, format string, a ...any) {
		probs = append(probs, fmt.Sprintf("%s:%d: %s", name, n, fmt.Sprintf(format, a...)))
	}
	var lines [][]string
	var nums []int
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		f := strings.Fields(sc.Text())
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		lines, nums = append(lines, f), append(nums, n)
	}
	if err := sc.Err(); err != nil {
		return nil, []string{fmt.Sprintf("%s: %v", name, err)}
	}
	// Conditions first, so a line may use one declared further down.
	for i, f := range lines {
		if f[0] == "condition" {
			l.condition(nums[i], f, bad)
		}
	}
	for i, f := range lines {
		switch f[0] {
		case "condition":
		case "skip":
			l.skip(nums[i], f, root, bad)
		case "contract":
			// The same fields as skip, with "always" for conditions.
			if len(f) > 2 {
				f = append(f[:3:3], append([]string{"always"}, f[3:]...)...)
			}
			l.skip(nums[i], f, root, bad)
		default:
			bad(nums[i], "unknown line kind %q; want condition, skip or contract", f[0])
		}
	}
	return l, probs
}

type badFunc func(n int, format string, a ...any)

// condition <name> <meaning...>
func (l *ledger) condition(n int, f []string, bad badFunc) {
	switch {
	case len(f) < 3:
		bad(n, "condition needs a name and what it means")
	case !nameRE.MatchString(f[1]) || slices.Contains(builtin, f[1]):
		bad(n, "condition %q: not a free lower-case name (built in: %s)", f[1], strings.Join(builtin, ", "))
	case l.conds[f[1]] != "":
		bad(n, "condition %q is declared twice", f[1])
	default:
		l.conds[f[1]] = strings.Join(f[2:], " ")
	}
}

var usage = map[string]string{
	"skip":     "skip <package> <test> <conditions,...> <reason>",
	"contract": "contract <package> <test> <reason>",
}

// skip parses a skip line, or a contract line given "always" for its
// conditions.
func (l *ledger) skip(n int, f []string, root string, bad badFunc) {
	if len(f) < 5 {
		bad(n, "want: %s", usage[f[0]])
		return
	}
	e := &entry{line: n, contract: f[0] == "contract", pkg: f[1], pattern: f[2], when: strings.Split(f[3], ","),
		reason: strings.Join(f[4:], " ")}
	dir := strings.TrimSuffix(strings.TrimSuffix(e.pkg, "..."), "/")
	if dir == "" {
		dir = "."
	}
	if st, err := os.Stat(filepath.Join(root, filepath.FromSlash(dir))); err != nil || !st.IsDir() {
		bad(n, "package %s: no such directory under the module root", e.pkg)
		return
	}
	re, err := regexp.Compile(`^(?:` + e.pattern + `)$`)
	if err != nil {
		bad(n, "test pattern %q: %v", e.pattern, err)
		return
	}
	e.test = re
	for _, c := range e.when {
		if !l.isCondition(c) {
			bad(n, "condition %q is not declared", c)
			return
		}
	}
	for _, o := range l.entries {
		if o.pkg == e.pkg && o.pattern == e.pattern {
			bad(n, "%s %s is already registered on line %d", e.pkg, e.pattern, o.line)
			return
		}
	}
	l.entries = append(l.entries, e)
}

func (l *ledger) isCondition(c string) bool {
	return slices.Contains(builtin, c) || l.conds[c] != ""
}

// facts expands the run's -env value, a comma list of declared condition
// names, into the conditions that hold: those, always and goos. An empty
// env names none.
func (l *ledger) facts(env, goos string) (map[string]bool, error) {
	out := map[string]bool{"always": true, goos: true}
	if env == "" {
		return out, nil
	}
	for _, name := range strings.Split(env, ",") {
		if l.conds[name] == "" {
			return nil, fmt.Errorf("-env %q: %q is not a condition declared in %s", env, name, l.name)
		}
		out[name] = true
	}
	return out, nil
}

// covers reports whether package directory dir is e's package, or under
// it for dir/... (... alone is every package).
func (e *entry) covers(dir string) bool {
	base, tree := strings.CutSuffix(e.pkg, "...")
	if !tree {
		return dir == e.pkg
	}
	base = strings.TrimSuffix(base, "/")
	return base == "" || dir == base || strings.HasPrefix(dir, base+"/")
}

// applies reports whether e's skip is expected in a run with facts.
func (e *entry) applies(facts map[string]bool) bool {
	return slices.ContainsFunc(e.when, func(c string) bool { return facts[c] })
}

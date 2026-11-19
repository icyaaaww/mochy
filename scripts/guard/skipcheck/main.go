// Command skipcheck runs `go test` with -json and holds every SKIP to the
// ledger scripts/guard/skips.txt (docs/verification.md 1.1: a skip comes
// only from a list in the repository that gives its reason).
//
//	skipcheck [-root dir] [-ledger file] [-env names] go test <args...>
//
// root is the module root; go test runs there and package directories are
// relative to it. env is a comma list of the conditions the ledger declares
// that hold in this run, none if empty; it also has "always" and its GOOS.
//
// It fails when a test skips without a matching entry, or with an entry
// whose conditions this run lacks; when an entry this run should see did
// not skip although its package passed; when an entry is malformed; and when
// go test fails. Its output is each failing test's output and each
// package's result, then the ledger's problems.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func main() {
	root := flag.String("root", ".", "module root")
	ledgerPath := flag.String("ledger", "scripts/guard/skips.txt", "skip ledger; a relative path is under -root")
	env := flag.String("env", "", "conditions of this run, comma separated")
	flag.Parse()
	os.Exit(run(*root, *ledgerPath, *env, flag.Args(), os.Stdout, os.Stderr))
}

// run is main without the process: it returns the exit code.
func run(root, ledgerPath, env string, args []string, stdout, stderr io.Writer) int {
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "skipcheck: "+format+"\n", a...)
		return 2
	}
	if len(args) < 2 || args[0] != "go" || args[1] != "test" {
		return fail("usage: skipcheck [-root dir] [-ledger file] [-env names] go test <args...>")
	}
	module, err := modulePath(filepath.Join(root, "go.mod"))
	if err != nil {
		return fail("%v", err)
	}
	lp := ledgerPath
	if !filepath.IsAbs(lp) {
		lp = filepath.Join(root, lp)
	}
	f, err := os.Open(lp)
	if err != nil {
		return fail("%v", err)
	}
	l, probs := parseLedger(ledgerPath, f, root)
	f.Close()
	if len(probs) > 0 {
		return report(stderr, probs)
	}
	facts, err := l.facts(env, runtime.GOOS)
	if err != nil {
		return fail("%v", err)
	}

	cmd := exec.Command("go", append([]string{"test", "-json"}, args[2:]...)...)
	cmd.Dir, cmd.Stderr = root, stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return fail("%v", err)
	}
	if err := cmd.Start(); err != nil {
		return fail("%v", err)
	}
	c := newChecker(l, facts, module, stdout)
	readOK := follow(pipe, c, stdout)
	waitErr := cmd.Wait()
	probs = c.finish()
	code := report(stderr, probs)
	_, exited := errors.AsType[*exec.ExitError](waitErr)
	switch {
	case waitErr != nil && !exited:
		return fail("go test: %v", waitErr)
	case waitErr != nil || !readOK:
		return 1
	}
	return code
}

// follow feeds each event of the stream to c. A line that is not an event
// is printed as it is; it makes the run fail, since the stream is then not
// all go test said.
func follow(r io.Reader, c *checker, out io.Writer) bool {
	ok := true
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			var ev event
			if json.Unmarshal(line, &ev) != nil || ev.Action == "" {
				out.Write(line)
				ok = false
			} else {
				c.event(ev)
			}
		}
		if err != nil {
			return ok
		}
	}
}

func report(w io.Writer, probs []string) int {
	if len(probs) == 0 {
		return 0
	}
	fmt.Fprintf(w, "\nskipcheck: %d problem(s) with the skip ledger:\n", len(probs))
	for _, p := range probs {
		fmt.Fprintln(w, "  "+p)
	}
	return 1
}

func modulePath(gomod string) (string, error) {
	b, err := os.ReadFile(gomod)
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(string(b), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.Trim(strings.TrimSpace(rest), `"`), nil
		}
	}
	return "", fmt.Errorf("%s: no module line", gomod)
}

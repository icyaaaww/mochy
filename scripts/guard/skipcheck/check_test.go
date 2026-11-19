package main

import (
	"bytes"
	"strings"
	"testing"
)

const mod = "example.com/m"

// stream builds the events of package a: each test given runs and ends
// with its action ("skip", "pass", "fail"), then the package ends with pkg.
func stream(pkg string, tests ...[2]string) []event {
	p := mod + "/a"
	var evs []event
	for _, tt := range tests {
		evs = append(evs, event{Action: "run", Package: p, Test: tt[0]},
			event{Action: "output", Package: p, Test: tt[0], Output: "=== RUN   " + tt[0] + "\n"},
			event{Action: "output", Package: p, Test: tt[0], Output: "    x_test.go:9: why " + tt[0] + "\n"},
			event{Action: tt[1], Package: p, Test: tt[0]})
	}
	return append(evs, event{Action: pkg, Package: p})
}

// naStream is package a where test skips through contract.NotApplicable.
func naStream(test, msg string) []event {
	p := mod + "/a"
	return []event{{Action: "output", Package: p, Test: test, Output: "=== RUN   " + test + "\n"},
		{Action: "output", Package: p, Test: test, Output: "    suite.go:81: " + msg + "\n"},
		{Action: "skip", Package: p, Test: test}, {Action: "pass", Package: p}}
}

// The reason shown is the skip's own line, the last the test printed.
func TestWhyIsTheLastLine(t *testing.T) {
	log := []string{"=== RUN   T\n", "2026/11/10 INFO migration applied\n", "    x.go:3: PG only\n", "--- SKIP: T (0.00s)\n"}
	if got := why(log); got != "x.go:3: PG only" {
		t.Errorf("why = %q", got)
	}
	if got := why([]string{"=== RUN   T\n"}); got != "(no reason printed)" {
		t.Errorf("why with no line = %q", got)
	}
}

func check(t *testing.T, ledgerText, env, goos string, evs []event) ([]string, string) {
	t.Helper()
	l := mustParse(t, ledgerText)
	facts, err := l.facts(env, goos)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	c := newChecker(l, facts, mod, &out)
	for _, ev := range evs {
		c.event(ev)
	}
	return c.finish(), out.String()
}

func TestCheck(t *testing.T) {
	const pg = "skip a TestPG/pg no-pg needs PG\n"
	cases := []struct {
		name, ledger, env, goos string
		evs                     []event
		want                    []string // one problem containing each, in order; none if empty
	}{
		{name: "registered skip in its condition", ledger: pg, env: "no-pg",
			evs: stream("pass", [2]string{"TestPG/pg", "skip"})},
		{name: "unregistered skip", ledger: "", env: "",
			evs:  stream("pass", [2]string{"TestNew/sub.case", "skip"}),
			want: []string{"unregistered SKIP a TestNew/sub.case: x_test.go:9: why TestNew/sub.case\n    register it in skips.txt, or make the test run:\n    skip a TestNew/sub\\.case <conditions>"}},
		{name: "registered skip outside its condition", ledger: pg, env: "no-docker",
			evs:  stream("pass", [2]string{"TestPG/pg", "skip"}),
			want: []string{"skips.txt:3 registers it for no-pg only"}},
		{name: "registered skip that ran", ledger: pg, env: "no-pg",
			evs:  stream("pass", [2]string{"TestPG/pg", "pass"}),
			want: []string{"skips.txt:3: a TestPG/pg registered for no-pg did not skip in this run"}},
		{name: "not expected outside its condition", ledger: pg, env: "no-docker",
			evs: stream("pass", [2]string{"TestPG/pg", "pass"})},
		{name: "failed package proves nothing", ledger: pg, env: "no-pg",
			evs: stream("fail", [2]string{"TestPG/pg", "pass"})},
		{name: "package not in the run", ledger: pg, env: "no-pg", evs: nil},
		{name: "a GOOS condition", ledger: "skip a TestUnix windows no shell\n", env: "", goos: "windows",
			evs: stream("pass", [2]string{"TestUnix", "skip"})},
		{name: "a GOOS condition elsewhere", ledger: "skip a TestUnix windows no shell\n", env: "", goos: "darwin",
			evs: stream("pass", [2]string{"TestUnix", "pass"})},
		{name: "one entry, several subtests", ledger: "skip a TestP/.*/resp always no client\n", env: "",
			evs: stream("pass", [2]string{"TestP/x/resp", "skip"}, [2]string{"TestP/y/resp", "skip"}, [2]string{"TestP/y/chat", "pass"})},
		{name: "always holds everywhere", ledger: "skip a TestChild always child mode\n", env: "no-pg",
			evs:  stream("pass", [2]string{"TestChild", "pass"}),
			want: []string{"a TestChild registered for always did not skip"}},
		{name: "a contract entry takes a NotApplicable skip", ledger: "contract a TestC/.* suite\n", env: "",
			evs: naStream("TestC/Grant", "BrowserGrant not applicable: no grant")},
		{name: "a contract entry refuses any other skip", ledger: "contract a TestC/.* suite\n", env: "",
			evs:  stream("pass", [2]string{"TestC/Grant", "skip"}),
			want: []string{"SKIP a TestC/Grant: x_test.go:9: why TestC/Grant\n    skips.txt:3 takes only contract.NotApplicable's skips"}},
		{name: "a contract entry with no NotApplicable skip left", ledger: "contract a TestC/.* suite\n", env: "",
			evs:  stream("pass", [2]string{"TestC/Grant", "pass"}),
			want: []string{"a TestC/.* registered for always did not skip"}},
		{name: "a skip line beside a contract line", ledger: "contract a TestC/.* suite\nskip a TestC/Docker no-docker needs docker\n",
			env: "no-docker", evs: append(naStream("TestC/Grant", "Grant not applicable: x"), stream("pass", [2]string{"TestC/Docker", "skip"})...)},
		{name: "a skipped parent hides its contract cases", ledger: "contract a TestC/.* suite\nskip a TestC no-docker needs docker\n",
			env: "no-docker", evs: stream("pass", [2]string{"TestC", "skip"})},
		{name: "a skipped neighbor does not hide missing contract cases", ledger: "contract a TestC/.* suite\nskip a TestD no-docker needs docker\n",
			env: "no-docker", evs: stream("pass", [2]string{"TestD", "skip"}, [2]string{"TestC/Grant", "pass"}),
			want: []string{"a TestC/.* registered for always did not skip"}},
		{name: "a tree entry", ledger: "skip ... .*/pg no-pg PG side\n", env: "no-pg",
			evs: []event{{Action: "skip", Package: mod + "/x/y", Test: "TestS/pg"}, {Action: "pass", Package: mod + "/x/y"}}},
		{name: "a tree entry no package under it skipped", ledger: "skip ... .*/pg no-pg PG side\n", env: "no-pg",
			evs:  stream("pass", [2]string{"TestS/pg", "pass"}),
			want: []string{"... .*/pg registered for no-pg did not skip"}},
		{name: "the package path is the module's", ledger: "", env: "",
			evs: []event{{Action: "skip", Package: "example.com/m"}, {Action: "skip", Package: mod + "/a"}}},
		{name: "a test of the module's root package", ledger: "skip . TestRoot no-pg root\n", env: "no-pg",
			evs: []event{{Action: "skip", Package: mod, Test: "TestRoot"}, {Action: "pass", Package: mod}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			goos := c.goos
			if goos == "" {
				goos = "linux"
			}
			probs, _ := check(t, c.ledger, c.env, goos, c.evs)
			if len(probs) != len(c.want) {
				t.Fatalf("problems = %q, want %d", probs, len(c.want))
			}
			for i, w := range c.want {
				if !strings.Contains(probs[i], w) {
					t.Errorf("problem %d = %q, want it to contain %q", i, probs[i], w)
				}
			}
		})
	}
}

// A line of the stream that is not an event (go's own "go: downloading",
// say) is printed and fails the run: the stream is then not all go test said.
func TestFollowFailsOnALineThatIsNoEvent(t *testing.T) {
	ev := `{"Action":"output","Package":"example.com/m/a","Output":"ok\n"}` + "\n"
	for name, c := range map[string]struct {
		in   string
		ok   bool
		want string
	}{
		"events only":      {ev + ev, true, "ok\nok\n"},
		"a text line":      {ev + "go: downloading x v1\n" + ev, false, "ok\ngo: downloading x v1\nok\n"},
		"json, no Action":  {`{"Package":"p"}` + "\n", false, `{"Package":"p"}` + "\n"},
		"no final newline": {ev + "tail", false, "ok\ntail"},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			c2 := newChecker(mustParse(t, ""), map[string]bool{}, mod, &out)
			if got := follow(strings.NewReader(c.in), c2, &out); got != c.ok {
				t.Errorf("follow = %v, want %v", got, c.ok)
			}
			if out.String() != c.want {
				t.Errorf("output %q, want %q", out.String(), c.want)
			}
		})
	}
}

// A failing test's output is printed, with its subtests' before it; a
// passing or skipped one's is not; package results are; a test the binary
// never finished is printed at the end.
func TestCheckOutput(t *testing.T) {
	p := mod + "/a"
	evs := append(stream("fail", [2]string{"TestOK", "pass"}, [2]string{"TestBad/sub", "fail"}, [2]string{"TestBad", "fail"}),
		event{Action: "output", Package: p, Output: "PASS\n"},
		event{Action: "output", Package: p, Output: "FAIL\texample.com/m/a\t0.1s\n"},
		event{Action: "output", Package: mod + "/b", Output: "?   \texample.com/m/b\t[no test files]\n"},
		event{Action: "build-output", ImportPath: mod + "/c", Output: "c.go:1: syntax error\n"},
		event{Action: "output", Package: p, Test: "TestHung", Output: "panic: test timed out\n"})
	_, out := check(t, "", "", "linux", evs)
	want := "=== RUN   TestBad/sub\n    x_test.go:9: why TestBad/sub\n" +
		"=== RUN   TestBad\n    x_test.go:9: why TestBad\n" +
		"FAIL\texample.com/m/a\t0.1s\n" +
		"c.go:1: syntax error\n" +
		"panic: test timed out\n"
	if out != want {
		t.Errorf("output:\n%s\nwant:\n%s", out, want)
	}
}

package main

import (
	"strings"
	"testing"
)

const decls = "condition no-pg no DSN\ncondition no-docker no daemon\n"

// parse parses decls plus text against testdata/fixture, where package a
// exists.
func parse(t *testing.T, text string) (*ledger, []string) {
	t.Helper()
	return parseLedger("skips.txt", strings.NewReader(decls+text), "testdata/fixture")
}

func mustParse(t *testing.T, text string) *ledger {
	t.Helper()
	l, probs := parse(t, text)
	if len(probs) > 0 {
		t.Fatalf("ledger problems: %v", probs)
	}
	return l
}

// A contract line is a skip line for every run that takes only
// contract.NotApplicable's skips; dir/... covers dir and the packages below.
func TestLedgerContractAndTreeEntries(t *testing.T) {
	l := mustParse(t, "contract a/... TestC/.* declared in the suite\nskip ... .*/pg no-pg PG side\n")
	c, all := l.entries[0], l.entries[1]
	if !c.contract || strings.Join(c.when, ",") != "always" || c.reason != "declared in the suite" {
		t.Errorf("contract entry = %+v", c)
	}
	if all.contract {
		t.Errorf("skip entry read as a contract one")
	}
	for dir, want := range map[string]bool{"a": true, "a/b": true, "ab": false, "b/a": false, ".": false} {
		if got := c.covers(dir); got != want {
			t.Errorf("a/... covers %q = %v, want %v", dir, got, want)
		}
	}
	for _, dir := range []string{".", "a", "x/y"} {
		if !all.covers(dir) {
			t.Errorf("... does not cover %q", dir)
		}
	}
	if e := mustParse(t, "skip a TestX always r\n").entries[0]; e.covers("a/b") || !e.covers("a") {
		t.Errorf("a plain package covers only itself")
	}
}

func TestLedgerReadsEntries(t *testing.T) {
	l := mustParse(t, "# a comment\n\nskip a TestX/sub_[0-9]+ no-pg,darwin PG only:   two writers\n")
	if len(l.entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(l.entries))
	}
	e := l.entries[0]
	if e.pkg != "a" || e.reason != "PG only: two writers" || e.line != 5 {
		t.Errorf("entry = %+v", e)
	}
	if strings.Join(e.when, ",") != "no-pg,darwin" {
		t.Errorf("when = %v", e.when)
	}
	for name, want := range map[string]bool{"TestX/sub_1": true, "TestX/sub_12": true, "TestX/sub_x": false,
		"TestX/sub_1/deeper": false, "Other/TestX/sub_1": false} {
		if got := e.test.MatchString(name); got != want {
			t.Errorf("pattern matches %q = %v, want %v (the whole name must match)", name, got, want)
		}
	}
}

// Every way a line can be wrong is one problem naming its line.
func TestLedgerRejectsMalformedLines(t *testing.T) {
	cases := map[string]struct{ line, want string }{
		"unknown kind":         {"skp a TestX no-pg r", `unknown line kind "skp"`},
		"skip without reason":  {"skip a TestX no-pg", "want: skip <package> <test> <conditions,...> <reason>"},
		"contract short":       {"contract a TestX", "want: contract <package> <test> <reason>"},
		"tree under no dir":    {"skip nope/... TestX no-pg r", "package nope/...: no such directory"},
		"package not a dir":    {"skip nope TestX no-pg r", "package nope: no such directory"},
		"bad pattern":          {"skip a Test( no-pg r", `test pattern "Test("`},
		"undeclared condition": {"skip a TestX no-redis r", `condition "no-redis" is not declared`},
		"duplicate entry":      {"skip a TestX no-pg r\nskip a TestX always r", "already registered on line 3"},
		"condition no meaning": {"condition no-redis", "condition needs"},
		"condition built in":   {"condition linux the OS", `condition "linux": not a free`},
		"condition upper case": {"condition No-Redis x", `condition "No-Redis": not a free`},
		"condition twice":      {"condition no-pg again", `condition "no-pg" is declared twice`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, probs := parse(t, c.line+"\n")
			if len(probs) != 1 || !strings.Contains(probs[0], c.want) || !strings.HasPrefix(probs[0], "skips.txt:") {
				t.Errorf("problems = %q, want one on its line containing %q", probs, c.want)
			}
		})
	}
}

func TestLedgerFacts(t *testing.T) {
	l := mustParse(t, "")
	cases := []struct {
		env  string
		want []string
	}{
		{"", []string{"always", "linux"}},
		{"no-pg", []string{"always", "linux", "no-pg"}},
		{"no-docker", []string{"always", "linux", "no-docker"}},
		{"no-docker,no-pg", []string{"always", "linux", "no-docker", "no-pg"}},
	}
	for _, c := range cases {
		facts, err := l.facts(c.env, "linux")
		if err != nil {
			t.Fatalf("facts(%q): %v", c.env, err)
		}
		if len(facts) != len(c.want) {
			t.Errorf("facts(%q) = %v, want %v", c.env, facts, c.want)
		}
		for _, w := range c.want {
			if !facts[w] {
				t.Errorf("facts(%q) lacks %s", c.env, w)
			}
		}
	}
	for _, bad := range []string{"nowhere", "no-pg,nowhere", "no-pg,", "linux"} {
		if _, err := l.facts(bad, "linux"); err == nil {
			t.Errorf("facts(%q): no error for a name the ledger does not declare as a condition", bad)
		}
	}
}

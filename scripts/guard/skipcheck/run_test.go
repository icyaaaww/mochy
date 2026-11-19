package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRunOnRealGoTest runs a real go test -json over testdata/fixture: the
// checker reads the stream go test writes, not only the events the other
// tests make up.
func TestRunOnRealGoTest(t *testing.T) {
	const head = "condition no-widget the widget is missing\n"
	const both = head +
		"skip a TestSkips no-widget no widget\n" +
		"skip a TestParent/skipped_sub no-widget no widget\n"
	cases := []struct {
		name, ledger, fail string
		code               int
		want, not          []string
	}{
		{name: "every skip registered", ledger: both, code: 0,
			want: []string{"ok  \texample.com/fixture/a"}, not: []string{"skipcheck:", "passing output stays quiet", "=== RUN"}},
		{name: "a skip missing from the ledger", ledger: head + "skip a TestSkips no-widget no widget\n", code: 1,
			want: []string{"unregistered SKIP a TestParent/skipped_sub: a_test.go:15: sub has no widget either",
				"skip a TestParent/skipped_sub <conditions>"}},
		{name: "an entry that no longer skips", ledger: both + "skip a TestPasses no-widget stale\n", code: 1,
			want: []string{"a TestPasses registered for no-widget did not skip in this run"}},
		{name: "a failing package", ledger: both + "skip a TestPasses no-widget stale\n", fail: "1", code: 1,
			want: []string{"the failing test's own output", "--- FAIL: TestFails", "FAIL\texample.com/fixture/a"},
			not:  []string{"did not skip", "skipcheck:"}},
		{name: "a malformed ledger runs nothing", ledger: head + "skip a TestSkips no-gadget no gadget\n", code: 1,
			want: []string{`condition "no-gadget" is not declared`}, not: []string{"example.com/fixture/a"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("GOWORK", "off")
			t.Setenv("FIXTURE_FAIL", c.fail)
			ledger := filepath.Join(t.TempDir(), "skips.txt")
			if err := os.WriteFile(ledger, []byte(c.ledger), 0o644); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			code := run("testdata/fixture", ledger, "no-widget", []string{"go", "test", "-count=1", "./..."},
				&stdout, &stderr)
			out := stdout.String() + stderr.String()
			if code != c.code {
				t.Errorf("exit code %d, want %d\n%s", code, c.code, out)
			}
			for _, w := range c.want {
				if !strings.Contains(out, w) {
					t.Errorf("output lacks %q\n%s", w, out)
				}
			}
			for _, n := range c.not {
				if strings.Contains(out, n) {
					t.Errorf("output has %q\n%s", n, out)
				}
			}
		})
	}
}

func TestRunRefusesBadUsage(t *testing.T) {
	cases := map[string]struct {
		env  string
		args []string
	}{
		"not go test":          {"no-widget", []string{"go", "vet", "./..."}},
		"no command":           {"no-widget", nil},
		"undeclared condition": {"nowhere", []string{"go", "test", "./..."}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			ledger := filepath.Join(t.TempDir(), "skips.txt")
			if err := os.WriteFile(ledger, []byte("condition no-widget the widget is missing\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			if code := run("testdata/fixture", ledger, c.env, c.args, &bytes.Buffer{}, &stderr); code != 2 {
				t.Errorf("exit code %d, want 2\n%s", code, stderr.String())
			}
		})
	}
}

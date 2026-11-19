package report

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// rep is a report of mode with each flow's status.
func rep(mode string, status map[string]string, order ...string) Report {
	r := Report{Mode: mode}
	for _, name := range order {
		if s, ok := status[name]; ok {
			r.Flows = append(r.Flows, FlowReport{Name: name, Status: s})
		}
	}
	return r
}

// A new-server failure counts as a regression only when old passes the flow;
// failing on old too means a frontend or harness issue.
func TestCompareClasses(t *testing.T) {
	order := []string{"ok", "regressed", "flaky-new", "both", "both-flaky-old", "chaos", "old-only", "only-old-ran"}
	old := rep(OldMode, map[string]string{"ok": Pass, "regressed": Pass, "flaky-new": Pass, "both": Fail,
		"both-flaky-old": Flaky, "old-only": Fail, "only-old-ran": Pass}, order...)
	sqlite := rep("sqlite", map[string]string{"ok": Pass, "regressed": Fail, "flaky-new": Pass, "both": Fail,
		"both-flaky-old": Fail, "old-only": Pass}, order...)
	multi := rep("multi", map[string]string{"ok": Pass, "regressed": Pass, "flaky-new": Flaky, "both": Fail,
		"both-flaky-old": Pass, "chaos": Fail, "old-only": Pass}, order...)
	tab := Compare([]Report{sqlite, old, multi})
	want := map[string]string{"ok": OK, "regressed": Regression, "flaky-new": Regression, "both": Both,
		"both-flaky-old": Both, "chaos": NoBaseline, "old-only": OldOnly, "only-old-ran": OK}
	if !reflect.DeepEqual(tab.Modes, []string{"sqlite", OldMode, "multi"}) {
		t.Errorf("modes %v", tab.Modes)
	}
	var names []string
	for _, r := range tab.Rows {
		names = append(names, r.Flow)
		if r.Class != want[r.Flow] {
			t.Errorf("%s: class %q, want %q (status %v)", r.Flow, r.Class, want[r.Flow], r.Status)
		}
	}
	// First-seen order: sqlite's flows, then chaos from multi, then old's own.
	wantOrder := []string{"ok", "regressed", "flaky-new", "both", "both-flaky-old", "old-only", "only-old-ran", "chaos"}
	if !reflect.DeepEqual(names, wantOrder) {
		t.Errorf("rows %v, want %v", names, wantOrder)
	}
}

func TestCompareEmpty(t *testing.T) {
	tab := Compare(nil)
	if len(tab.Modes) != 0 || len(tab.Rows) != 0 {
		t.Fatalf("%+v", tab)
	}
	var b bytes.Buffer
	tab.Print(&b)
	if listed(b.String(), Regression) != "none" {
		t.Errorf("empty table:\n%s", b.String())
	}
}

// The printed table lists the regressions apart from the flows failing on
// both, and marks a mode that did not run a flow with "-".
func TestPrintSeparatesRegressions(t *testing.T) {
	old := rep(OldMode, map[string]string{"a": Pass, "b": Fail}, "a", "b")
	cur := rep("pg", map[string]string{"a": Fail, "b": Fail, "c": Fail}, "a", "b", "c")
	var b bytes.Buffer
	Compare([]Report{old, cur}).Print(&b)
	out := b.String()
	for class, names := range map[string]string{Regression: "a", Both: "b", NoBaseline: "c", OldOnly: "none"} {
		if got := listed(out, class); got != names {
			t.Errorf("%s lists %q, want %q in:\n%s", class, got, names, out)
		}
	}
	var row string
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "c ") {
			row = l
		}
	}
	if f := strings.Fields(row); len(f) < 3 || f[1] != "-" || f[2] != Fail {
		t.Errorf("row c = %q, want old '-' and pg fail", row)
	}
}

// listed is what the printed summary line of class names.
func listed(out, class string) string {
	for _, l := range strings.Split(out, "\n") {
		if rest, ok := strings.CutPrefix(l, class+":"); ok {
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

// Read loads what Write wrote; a missing or broken file is an error.
func TestReadWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "report.json")
	in := Report{Mode: OldMode, Server: Server{Name: "old", Commit: "910e189"}, Runs: 1,
		Flows: []FlowReport{{Name: "load", Status: Pass, Findings: []Finding{}}}}
	if err := Write(path, in); err != nil {
		t.Fatal(err)
	}
	got, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode != in.Mode || got.Server != in.Server || len(got.Flows) != 1 || got.Flows[0].Status != Pass {
		t.Errorf("read back %+v", got)
	}
	if _, err := Read(filepath.Join(dir, "missing.json")); err == nil {
		t.Error("missing file read without error")
	}
	if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(path); err == nil {
		t.Error("broken file read without error")
	}
}

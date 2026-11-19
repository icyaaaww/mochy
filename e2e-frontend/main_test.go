package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/e2efrontend/launch"
	"github.com/mochyai/e2efrontend/report"
)

// TestDryRunReportsLoadFailure runs the load flow against a server started
// without --frontend-dir: the run must complete and report load failing,
// owned by host/httpapi, so a failure is reported and not swallowed.
// Every mode runs it: pg, multi and old start their servers on a fresh
// database and drop it afterwards; old runs the old server behind Front.
func TestDryRunReportsLoadFailure(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the server and runs a browser")
	}
	for _, mode := range []string{modeSQLite, modePG, modeMulti, modeOld} {
		t.Run(mode, func(t *testing.T) { dryRun(t, mode) })
	}
}

func dryRun(t *testing.T, mode string) {
	cache := t.TempDir()
	o := options{UISrc: defaultUISrc, OldSrc: defaultOldSrc, Mochy: "../mochy", Cache: cache, UICache: filepath.Join(cache, "ui"),
		NodeModule: defaultNodeModules, Runs: 1, NoFrontend: true, Only: "load", Mode: mode, AdminDSN: launch.AdminDSN, Container: launch.PGContainer}
	if err := absPaths(&o); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(o.NodeModule, "@playwright", "test")); err != nil {
		t.Skipf("no @playwright/test at %s", o.NodeModule)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	code, err := run(ctx, o)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if code != 1 {
		t.Errorf("exit code %d, want 1 (a flow failed)", code)
	}
	raw, err := os.ReadFile(filepath.Join(o.Cache, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rep report.Report
	if err := json.Unmarshal(raw, &rep); err != nil {
		t.Fatal(err)
	}
	if len(rep.Flows) != 1 || rep.Flows[0].Name != "load" {
		t.Fatalf("flows %+v", rep.Flows)
	}
	f := rep.Flows[0]
	if f.Status != report.Fail || f.Owner == nil || f.Owner.Package != "host/httpapi" {
		t.Errorf("load: status %s owner %+v, want fail by host/httpapi", f.Status, f.Owner)
	}
	if f.Outcomes[0].FailedStep != "index 200" {
		t.Errorf("failed step %q", f.Outcomes[0].FailedStep)
	}
	if rep.Mode != mode || len(rep.Stacks) != 1 || len(rep.Stacks[0].Logs) != instancesOf[mode] {
		t.Errorf("mode %q stacks %+v, want %d instance logs", rep.Mode, rep.Stacks, instancesOf[mode])
	}
	wantServer := map[bool]string{false: "new", true: "old"}[mode == modeOld]
	if rep.Server.Name != wantServer || len(rep.Server.Commit) != 40 {
		t.Errorf("server %+v, want %s with its commit", rep.Server, wantServer)
	}
	if (mode == modePG || mode == modeMulti) && rep.Stacks[0].Hits["i1"]+rep.Stacks[0].Hits["i2"] == 0 {
		t.Errorf("hits %v: no request went through the proxy", rep.Stacks[0].Hits)
	}
}

// writeReports writes the three reports of a release acceptance (every flow
// passing, on clean checkouts of the pinned commits, the new server at newCommit) and
// returns their paths, old first.
func writeReports(t *testing.T, newCommit string, mutate func(*report.Report)) []string {
	t.Helper()
	return writeAllReports(t, newCommit, func(r *report.Report) {
		if mutate != nil && r.Mode == "multi" {
			mutate(r)
		}
	})
}

// writeAllReports is writeReports with mutate applied to the report of every mode.
func writeAllReports(t *testing.T, newCommit string, mutate func(*report.Report)) []string {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for _, mode := range []string{report.OldMode, "sqlite", "multi"} {
		r := report.Report{Mode: mode, Runs: 2, Server: report.Server{Name: "new", Commit: newCommit},
			Frontend: map[string]any{"commit": report.FrontendCommit, "unchanged": true, "served": true, "built": true, "before": map[string]any{"status": ""}},
			Flows:    []report.FlowReport{{Name: "load", Status: report.Pass}}}
		if mode == report.OldMode {
			r.Server = report.Server{Name: "old", Commit: report.OldCommit}
		}
		if mutate != nil {
			mutate(&r)
		}
		p := filepath.Join(dir, mode+".json")
		if err := report.Write(p, r); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	return paths
}

// The table is the release acceptance's report: green reports of the
// pinned commits exit 0; reports of another frontend commit or a reused
// build exit 2, a failing flow or a data race exits 1.
func TestTableGatesPinnedGreenReports(t *testing.T) {
	const head = "0123456789abcdef0123456789abcdef01234567"
	var out strings.Builder
	code, err := table(&out, writeReports(t, head, nil))
	if err != nil || code != report.GateOK {
		t.Fatalf("code %d err %v\n%s", code, err, &out)
	}

	for name, mutate := range map[string]func(*report.Report){
		"another frontend commit": func(r *report.Report) {
			r.Frontend = map[string]any{"commit": "6b99cef8", "unchanged": true, "served": true, "built": true}
		},
		"a reused build": func(r *report.Report) {
			r.Frontend = map[string]any{"commit": report.FrontendCommit, "unchanged": true, "served": true}
		},
		"a failing flow": func(r *report.Report) { r.Flows[0].Status = report.Fail },
		"a data race in a server log": func(r *report.Report) {
			r.Stacks = []report.Stack{{Races: map[string][]string{"i2": {"WARNING: DATA RACE\nWrite at 0x1 by goroutine 7:"}}}}
		},
	} {
		out.Reset()
		code, err := table(&out, writeReports(t, head, mutate))
		want := report.GateUnmatched
		if name == "a failing flow" || name == "a data race in a server log" {
			want = report.GateFinding
		}
		if err != nil || code != want {
			t.Errorf("%s: code %d (want %d) err %v\n%s", name, code, want, err, &out)
		}
		if name == "a data race in a server log" && !strings.Contains(out.String(), "multi run 1 i2: 1 data race report(s)") {
			t.Errorf("the race is not named in the table output:\n%s", &out)
		}
	}
}

// A flow that does not pass in every run of every mode is no regression when
// old fails it too: the table lists it and exits 0.
func TestTableDoesNotFailAFlowThatFailsOnOldToo(t *testing.T) {
	const head = "0123456789abcdef0123456789abcdef01234567"
	for name, fail := range map[string]func(*report.Report) bool{
		"on old and new": func(r *report.Report) bool { return true },
		"on old only":    func(r *report.Report) bool { return r.Mode == report.OldMode },
		"flaky everywhere": func(r *report.Report) bool {
			r.Flows[0].Status = report.Flaky
			return false
		},
	} {
		var out strings.Builder
		code, err := table(&out, writeAllReports(t, head, func(r *report.Report) {
			if fail(r) {
				r.Flows[0].Status = report.Fail
			}
		}))
		if err != nil || code != report.GateOK {
			t.Errorf("%s: code %d err %v, want 0\n%s", name, code, err, &out)
		}
	}
}

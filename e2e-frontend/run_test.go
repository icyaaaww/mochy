package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mochyai/e2efrontend/report"
	"github.com/mochyai/e2efrontend/uibuild"
)

// What the table gate reads comes from run(): the commits and cleanliness
// of both checkouts, whether the frontend was built by this run, and the
// race reports of the servers. These tests run it against a git checkout
// standing in for the mochy module (its server prints a race report on
// request), another for the frontend, a bun that only writes dist/index.html
// and the fake browser of driver_test.go, so a mistake in that wiring shows
// without Chrome.

// fakeServer is a server that answers /api/health and, where RACE is
// replaced by true, first prints the report the race runtime would write into
// its log.
const fakeServer = `package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
)

func main() {
	listen := flag.String("listen", "", "")
	for _, f := range []string{"form", "dsn", "state-dir", "deploy-config", "frontend-dir", "lease-ttl", "drain-grace", "drain-probe-delay"} {
		flag.String(f, "", "")
	}
	flag.Parse()
	if RACE {
		fmt.Fprintln(os.Stderr, "WARNING: DATA RACE\nWrite at 0x1 by goroutine 7:\n==================")
	}
	http.HandleFunc("/api/health", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "{\"version\":\"test\"}") })
	_ = http.ListenAndServe(*listen, nil)
}
`

// gitCheckout makes a git checkout of files with one commit and returns its HEAD.
func gitCheckout(t *testing.T, files map[string]string) (dir, head string) {
	t.Helper()
	dir = t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.email=e@x", "-c", "user.name=e", "commit", "-qm", "c"}, {"rev-parse", "HEAD"}} {
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		head = strings.TrimSpace(string(out))
	}
	return dir, head
}

// runLoad runs the load flow once in sqlite mode against the stand-ins and
// returns run's results and the written report. skipBuild reuses a cached
// dist; during, if not empty, is a file the fake browser writes while the
// flow runs.
func runLoad(t *testing.T, mochy, ui string, skipBuild bool, during string) (int, error, report.Report) {
	t.Helper()
	needNode(t)
	bin := t.TempDir()
	bun := "#!/bin/sh\nif [ \"$1\" = run ]; then mkdir -p dist && echo ok > dist/index.html; fi\n"
	if err := os.WriteFile(filepath.Join(bin, "bun"), []byte(bun), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if during != "" {
		t.Setenv("FAKE_TOUCH", during)
	}
	cache := t.TempDir()
	o := options{UISrc: ui, Mochy: mochy, Cache: cache, UICache: filepath.Join(cache, "ui"), NodeModule: fakeNodeModules(t),
		Runs: 1, Only: "load", Mode: modeSQLite, SkipBuild: skipBuild}
	if err := absPaths(&o); err != nil {
		t.Fatal(err)
	}
	code, err := run(context.Background(), o)
	var rep report.Report
	if raw, rerr := os.ReadFile(filepath.Join(cache, "report.json")); rerr == nil {
		if jerr := json.Unmarshal(raw, &rep); jerr != nil {
			t.Fatal(jerr)
		}
	}
	return code, err, rep
}

// frontendRecord decodes the frontend record the report holds.
func frontendRecord(t *testing.T, rep report.Report) frontendState {
	t.Helper()
	raw, err := json.Marshal(rep.Frontend)
	if err != nil {
		t.Fatal(err)
	}
	var fs frontendState
	if err := json.Unmarshal(raw, &fs); err != nil {
		t.Fatal(err)
	}
	return fs
}

var uiFiles = map[string]string{"package.json": "{}", "src/main.ts": "x"}

func serverFiles(race bool) map[string]string {
	src := strings.Replace(fakeServer, "RACE", map[bool]string{false: "false", true: "true"}[race], 1)
	return map[string]string{"go.mod": "module fake\n\ngo 1.26.0\n", "cmd/server/main.go": src}
}

// A run on clean checkouts that built the frontend records both commits,
// no dirt, a build of its own and an unchanged original, and exits 0.
func TestRunRecordsCleanCheckoutsAndABuild(t *testing.T) {
	mochy, mochyHead := gitCheckout(t, serverFiles(false))
	ui, uiHead := gitCheckout(t, uiFiles)
	code, err, rep := runLoad(t, mochy, ui, false, "")
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v", code, err)
	}
	fe := frontendRecord(t, rep)
	if rep.Server.Commit != mochyHead || rep.Server.Dirty || fe.Commit != uiHead || !fe.Built || !fe.Served || !fe.Unchanged || fe.Before.Status != "" {
		t.Errorf("server %+v frontend %+v, want the new server %s clean, frontend %s built, served and unchanged", rep.Server, fe, mochyHead, uiHead)
	}
	if len(rep.Stacks) != 1 || len(rep.Stacks[0].Races) != 0 {
		t.Errorf("stacks %+v, want no race", rep.Stacks)
	}
}

// A dirty server checkout, a reused frontend build and a data race in the
// server's log are what the gate refuses or fails on: the report records
// each, and the run exits 1 for the race although every flow passed.
func TestRunRecordsDirtDirtyReusedBuildAndARace(t *testing.T) {
	mochy, _ := gitCheckout(t, serverFiles(true))
	if err := os.WriteFile(filepath.Join(mochy, "untracked.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	ui, _ := gitCheckout(t, uiFiles)
	code, err, rep := runLoad(t, mochy, ui, true, "")
	if err != nil {
		t.Fatal(err)
	}
	if code != 1 {
		t.Errorf("exit code %d, want 1: the server wrote a race report", code)
	}
	if rep.Failed() != 0 {
		t.Errorf("flows failing: %d, the race alone fails the run", rep.Failed())
	}
	fe := frontendRecord(t, rep)
	if !rep.Server.Dirty || fe.Built {
		t.Errorf("server dirty %v, frontend built %v, want dirty and not built (-skip-build)", rep.Server.Dirty, fe.Built)
	}
	if len(rep.Stacks) != 1 || len(rep.Stacks[0].Races["i1"]) != 1 || len(rep.RaceFindings()) != 1 {
		t.Errorf("stacks %+v, want one race report of i1", rep.Stacks)
	}
}

// A frontend checkout that changed while the run was going is an error, and
// the report it leaves says the original did not stay unchanged.
func TestRunFailsWhenTheFrontendCheckoutChanges(t *testing.T) {
	mochy, _ := gitCheckout(t, serverFiles(false))
	ui, _ := gitCheckout(t, uiFiles)
	code, err, rep := runLoad(t, mochy, ui, false, filepath.Join(ui, "changed.txt"))
	if !errors.Is(err, uibuild.ErrOriginalChanged) {
		t.Fatalf("code %d err %v, want ErrOriginalChanged", code, err)
	}
	if fe := frontendRecord(t, rep); fe.Unchanged {
		t.Errorf("frontend %+v: changed during the run but recorded unchanged", fe)
	}
}

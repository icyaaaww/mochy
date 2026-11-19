// Command e2efrontend runs the frontend, unchanged, against the new server
// server in headless Chromium and reports each flow with the backend
// package that owns every failure.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/mochyai/e2efrontend/launch"
	"github.com/mochyai/e2efrontend/report"
)

// The default checkouts sit next to this worktree; the paths are relative
// to this directory, where make runs, and main makes them absolute.

// defaultNodeModules holds @playwright/test 1.60.0; its browsers are in
// ~/Library/Caches/ms-playwright.
var defaultNodeModules = filepath.Join("..", "..", "conversation-map-live-state", "node_modules")

// defaultUISrc is the frontend production runs: eino-flow-ui origin/main
// 41b42c99 (#273), a read-only checkout.
var defaultUISrc = filepath.Join("..", "..", "eino-flow-ui-41b42c99-ro")

// defaultOldSrc is the old backend, main 9fe5a2d (#160, #161, #163), a
// read-only checkout.
var defaultOldSrc = filepath.Join("..", "..", "devops-backend-9fe5a2d-ro")

type options struct {
	UISrc      string
	OldSrc     string // the old backend checkout, for -mode old
	Mochy      string
	Cache      string
	NodeModule string // the node_modules holding @playwright/test
	Runs       int
	SkipBuild  bool
	NoFrontend bool
	Serve      bool
	Only       string
	Mode       string // sqlite, pg, multi or old
	AdminDSN   string
	Container  string // the docker container running the AdminDSN server
	UICache    string // where the frontend is built; default <cache>/ui
	Table      string // comma-separated report.json paths to compare; nothing runs
}

func main() {
	var o options
	flag.StringVar(&o.UISrc, "ui-src", defaultUISrc, "the frontend checkout (only read)")
	flag.StringVar(&o.OldSrc, "old-src", defaultOldSrc, "the old backend checkout for -mode old (only read)")
	flag.StringVar(&o.Mochy, "mochy", "../mochy", "the mochy module")
	flag.StringVar(&o.Cache, "cache", ".cache", "build and run directory")
	flag.StringVar(&o.NodeModule, "node-modules", defaultNodeModules, "node_modules with @playwright/test 1.60.0")
	flag.IntVar(&o.Runs, "runs", 2, "full runs; a flow that differs between runs is flaky")
	flag.BoolVar(&o.SkipBuild, "skip-build", false, "reuse the cached frontend build")
	flag.BoolVar(&o.NoFrontend, "no-frontend", false, "dry run: start the server without --frontend-dir")
	flag.BoolVar(&o.Serve, "serve", false, "start upstream and server, print their URLs, wait for a signal")
	flag.StringVar(&o.Only, "only", "", "comma-separated flow names to run")
	flag.StringVar(&o.Mode, "mode", modeSQLite, "sqlite: one instance on SQLite; pg: one instance on PostgreSQL behind the proxy; multi: two instances on one PostgreSQL behind the round-robin proxy; old: the old server (main 9fe5a2d) on PostgreSQL")
	flag.StringVar(&o.AdminDSN, "admin-dsn", launch.AdminDSN, "admin DSN of the test PostgreSQL for -mode pg and multi (port 55449 refused)")
	flag.StringVar(&o.Container, "pg-container", launch.PGContainer, "the docker container running the -admin-dsn server; psql runs inside it")
	flag.StringVar(&o.UICache, "ui-cache", "", "frontend build directory; default <cache>/ui")
	flag.StringVar(&o.Table, "table", "", "comma-separated report.json files to set side by side, the old-mode one as baseline; runs nothing")
	flag.Parse()
	if o.Table != "" {
		code, err := table(os.Stdout, strings.Split(o.Table, ","))
		if err != nil {
			fail(err)
		}
		os.Exit(code)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if o.UICache == "" {
		o.UICache = filepath.Join(o.Cache, "ui")
	}
	if err := absPaths(&o); err != nil {
		fail(err)
	}
	if _, ok := instancesOf[o.Mode]; !ok {
		fail(fmt.Errorf("unknown -mode %q", o.Mode))
	}
	if o.Serve {
		fail(serve(ctx, o))
	}
	code, err := run(ctx, o)
	if err != nil {
		fail(err)
	}
	os.Exit(code)
}

// table prints the comparison of the reports at paths and returns the
// gate's exit code: 2 when the reports cannot be compared, 1 when a new-server flow
// fails where old passes or old never ran it, else 0. A flow failing on old
// too is listed in the table and does not fail the gate.
func table(w io.Writer, paths []string) (int, error) {
	var reps []report.Report
	for _, p := range paths {
		r, err := report.Read(p)
		if err != nil {
			return 0, err
		}
		reps = append(reps, r)
	}
	tab := report.Compare(reps)
	tab.Print(w)
	if bad := report.Unmatched(reps); len(bad) > 0 {
		fmt.Fprintln(w, "\nreports not comparable:")
		for _, b := range bad {
			fmt.Fprintln(w, "  "+b)
		}
		return report.GateUnmatched, nil
	}
	found := tab.Findings()
	for _, r := range reps {
		found = append(found, r.RaceFindings()...)
	}
	if len(found) > 0 {
		fmt.Fprintln(w, "\nfailing:")
		for _, f := range found {
			fmt.Fprintln(w, "  "+f)
		}
		return report.GateFinding, nil
	}
	return report.GateOK, nil
}

func fail(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2efrontend:", err)
		os.Exit(2)
	}
	os.Exit(0)
}

func absPaths(o *options) error {
	for _, p := range []*string{&o.UISrc, &o.OldSrc, &o.Mochy, &o.Cache, &o.NodeModule, &o.UICache} {
		a, err := filepath.Abs(*p)
		if err != nil {
			return err
		}
		*p = a
	}
	return nil
}

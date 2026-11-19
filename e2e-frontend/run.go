package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/mochyai/e2efrontend/launch"
	"github.com/mochyai/e2efrontend/report"
	"github.com/mochyai/e2efrontend/uibuild"
)

// frontendState is the report's record of the original checkout.
type frontendState struct {
	Commit    string           `json:"commit"` // the HEAD that was built
	Before    uibuild.Snapshot `json:"before"`
	After     uibuild.Snapshot `json:"after"`
	Unchanged bool             `json:"unchanged"`
	Served    bool             `json:"served"` // false on a -no-frontend dry run
	Built     bool             `json:"built"`  // false when -skip-build reused a cached dist
}

// run builds everything, drives every run and writes the report. The exit
// code is 0 when every flow passed in every run and no server logged a data
// race, 1 when some flow did not pass or a server raced; an error (exit 2)
// means the run itself could not complete or the original checkout changed.
func run(ctx context.Context, o options) (int, error) {
	before, err := uibuild.Take(o.UISrc)
	if err != nil {
		return 0, err
	}
	dist, err := frontend(ctx, o, before.Head)
	if err != nil {
		return 0, err
	}
	bin, server, err := backend(ctx, o)
	if err != nil {
		return 0, err
	}
	var runs []report.Run
	var stacks []report.Stack
	for i := 1; i <= o.Runs; i++ {
		r, st, err := driveOnce(ctx, o, bin, dist, i)
		if err != nil {
			return 0, err
		}
		runs, stacks = append(runs, r), append(stacks, st)
	}
	after, err := uibuild.Take(o.UISrc)
	if err != nil {
		return 0, err
	}
	same := uibuild.Same(before, after)
	rep := report.Build(frontendState{Commit: before.Head, Before: before, After: after, Unchanged: same == nil, Served: dist != "", Built: dist != "" && !o.SkipBuild}, runs)
	rep.Mode, rep.Only, rep.Server, rep.Stacks = o.Mode, o.Only, server, stacks
	if err := os.MkdirAll(o.Cache, 0o755); err != nil {
		return 0, err
	}
	path := filepath.Join(o.Cache, "report.json")
	if err := report.Write(path, rep); err != nil {
		return 0, err
	}
	report.Summary(os.Stdout, rep)
	races := rep.RaceFindings()
	for _, r := range races {
		fmt.Println("RACE", r)
	}
	fmt.Println("report:", path)
	if same != nil {
		return 0, same
	}
	if rep.Failed() > 0 || len(races) > 0 {
		return 1, nil
	}
	return 0, nil
}

// backend builds the mode's server: the new server from the mochy module, or the old
// server from its checkout in old mode.
func backend(ctx context.Context, o options) (string, report.Server, error) {
	if o.Mode == modeOld {
		b, err := launch.BuildOld(ctx, o.OldSrc, o.Cache)
		return b.Bin, report.Server{Name: "old", Source: o.OldSrc, Commit: b.SHA}, err
	}
	bin := filepath.Join(o.Cache, "bin", "server")
	if err := launch.BuildServer(ctx, o.Mochy, bin); err != nil {
		return "", report.Server{}, err
	}
	snap, err := uibuild.Take(o.Mochy)
	return bin, report.Server{Name: "new", Source: o.Mochy, Commit: snap.Head, Dirty: snap.Status != ""}, err
}

// frontend returns the dist directory to serve, building it unless asked
// not to; a dry run serves none.
func frontend(ctx context.Context, o options, commit string) (string, error) {
	if o.NoFrontend {
		return "", nil
	}
	dir := o.UICache
	if o.SkipBuild {
		return filepath.Join(dir, "dist"), nil
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return "", err
	}
	if err := uibuild.Clone(ctx, o.UISrc, dir); err != nil {
		return "", err
	}
	return uibuild.Build(ctx, dir, commit, filepath.Join(filepath.Dir(dir), "ui-build.log"))
}

// driveOnce starts a fresh stack, runs the browser driver against it, stops
// it and reads the data race reports its servers wrote.
func driveOnce(ctx context.Context, o options, bin, dist string, n int) (report.Run, report.Stack, error) {
	dir := filepath.Join(o.Cache, fmt.Sprintf("run-%d", n))
	if err := os.RemoveAll(dir); err != nil {
		return report.Run{}, report.Stack{}, err
	}
	st, err := startStack(ctx, o, bin, dir, dist)
	if err != nil {
		return report.Run{}, report.Stack{}, err
	}
	r, stack, err := drive(ctx, o, st, dir, n)
	st.close()
	if err != nil {
		return report.Run{}, stack, err
	}
	if stack.Races, err = launch.RaceReports(stack.Logs); err != nil {
		return report.Run{}, stack, fmt.Errorf("run %d: %w", n, err)
	}
	return r, stack, nil
}

// drive runs the browser driver against st.
func drive(ctx context.Context, o options, st *stack, dir string, n int) (report.Run, report.Stack, error) {
	out := filepath.Join(dir, "driver.json")
	driver, err := filepath.Abs("driver/run.cjs")
	if err != nil {
		return report.Run{}, report.Stack{}, err
	}
	logFiles, err := json.Marshal(st.logFiles())
	if err != nil {
		return report.Run{}, report.Stack{}, err
	}
	cmd := exec.CommandContext(ctx, "node", driver)
	cmd.Env = append(os.Environ(), "NODE_PATH="+o.NodeModule, "E2E_LOGS="+string(logFiles), "E2E_BASE="+st.url(), "E2E_MODE="+o.Mode,
		"E2E_CONTROL="+st.control.URL(), "E2E_OUT="+out, "E2E_ONLY="+o.Only, "E2E_ARTIFACTS="+dir)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	fmt.Printf("run %d (%s): %s logs %v\n", n, o.Mode, st.url(), st.logs())
	// Exit code 0 means every flow passed, 1 means at least one flow failed,
	// and anything else means the driver aborted abnormally.
	runErr := cmd.Run()
	// What the servers sent out through the egress, for a look at what else
	// they tried to reach.
	if raw, err := json.MarshalIndent(st.egress.Requests(), "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(dir, "egress.json"), raw, 0o644)
	}
	stack := report.Stack{Logs: st.logs(), Hits: st.hits(), Access: st.access()}
	r, err := checkDriverRun(out, runErr)
	if err != nil {
		return report.Run{}, stack, fmt.Errorf("run %d: %w", n, err)
	}
	return r, stack, nil
}

func checkDriverRun(out string, runErr error) (report.Run, error) {
	if runErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(runErr, &exitErr) {
			return report.Run{}, fmt.Errorf("driver failed: %w", runErr)
		}
		if code := exitErr.ExitCode(); code != 1 {
			return report.Run{}, fmt.Errorf("driver exited abnormally (code %d): %w", code, runErr)
		}
	}
	r, err := report.ReadRun(out)
	if err != nil {
		return report.Run{}, errors.Join(runErr, err)
	}
	return r, nil
}

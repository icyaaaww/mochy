//go:build darwin || linux

// Command desktop is the desktop form: one process over a locked state
// directory, with this host registered as the owner's local machine.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/mochyai/mochy/internal/host/app"
	hostdata "github.com/mochyai/mochy/internal/host/data"
	"github.com/mochyai/mochy/internal/host/signal"
	"github.com/mochyai/mochy/internal/store"
)

func main() {
	cfg, err := parseConfig(os.Args[1:], os.Getenv, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		os.Exit(0)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	err = run(context.Background(), cfg, os.Args[1:], app.LogOpenWindow(slog.Default()))
	if errors.Is(err, app.ErrHandedOff) {
		os.Exit(0)
	}
	if err != nil {
		if errors.Is(err, app.ErrNotResponding) {
			fmt.Fprintf(os.Stderr, "desktop: Mochy is not responding (state directory %s)\n", cfg.StateDir)
		} else if errors.Is(err, store.ErrLocked) {
			fmt.Fprintf(os.Stderr, "desktop: another instance is already running on %s\n", cfg.StateDir)
		} else {
			fmt.Fprintf(os.Stderr, "desktop: %v\n", err)
		}
		os.Exit(1)
	}
}

// run first claims the desktop instance: when another process holds it,
// args go to that process (open is its handler) and run returns
// app.ErrHandedOff or app.ErrNotResponding without loading anything.
// Otherwise it serves the control channel, boots once and serves until the
// first SIGTERM or SIGINT, or until ctx ends, then drains. A signal during
// boot drains it too.
func run(ctx context.Context, cfg config, args []string, open func(app.OpenWindow) error) error {
	stateDir, err := filepath.Abs(cfg.StateDir)
	if err != nil {
		return err
	}
	sd, err := hostdata.Open(stateDir)
	if err != nil {
		return err
	}
	inst, err := app.ClaimInstance(ctx, sd, sd, args)
	if err != nil {
		return err
	}
	defer inst.Release()
	ctx, cancel := context.WithCancel(ctx)
	served := make(chan struct{})
	go func() {
		defer close(served)
		// Without the channel a second launch only reports not responding;
		// the lock alone still keeps it out, so this one keeps running.
		if err := inst.ServeControl(ctx, open); err != nil {
			fmt.Fprintf(os.Stderr, "desktop: control channel: %v\n", err)
		}
	}()
	defer func() { cancel(); <-served }()
	d, err := newDesktop(cfg)
	if err != nil {
		return err
	}
	r, err := signal.Serve(ctx, d.boot, d.drain, d.in, func(r *app.Running) {
		fmt.Fprintf(os.Stderr, "desktop: listening on %s\n", r.RT.Addr())
	})
	if r != nil {
		fmt.Fprintf(os.Stderr, "desktop: stopped (%s)\n", r.Proc.Reason())
	}
	return err
}

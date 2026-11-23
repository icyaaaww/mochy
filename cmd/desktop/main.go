//go:build darwin || linux

// Command desktop is the desktop form: one process over a locked state
// directory, with this host registered as the owner's local machine. It
// shows the page in its own windows; --headless serves without them.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/mochyai/mochy/internal/host/app"
	hostdata "github.com/mochyai/mochy/internal/host/data"
	"github.com/mochyai/mochy/internal/host/signal"
	"github.com/mochyai/mochy/internal/host/wire"
	"github.com/mochyai/mochy/internal/hostui"
	"github.com/mochyai/mochy/internal/store"
)

// version is the build version, set by scripts/desktop/build.sh.
var version = "dev"

// stderr is where the process reports; main adds the log file to it, so a
// launch from the desktop, whose standard error goes nowhere, still leaves
// its report.
var stderr io.Writer = os.Stderr

func main() {
	cfg, err := parseConfig(os.Args[1:], os.Getenv, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		os.Exit(0)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	closeLog, err := openLog(cfg.StateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "desktop: log: %v\n", err)
		os.Exit(1)
	}
	if cfg.Headless {
		err = run(context.Background(), cfg, os.Args[1:], app.LogOpenWindow(slog.Default()))
	} else {
		err = runWindowed(cfg, os.Args[1:])
	}
	if cerr := closeLog(); cerr != nil {
		fmt.Fprintf(os.Stderr, "desktop: close log: %v\n", cerr)
	}
	os.Exit(exitCode(cfg, err))
}

// exitCode reports err and maps it to the process's exit status.
func exitCode(cfg config, err error) int {
	if err == nil || errors.Is(err, app.ErrHandedOff) {
		return 0
	}
	fmt.Fprintf(stderr, "desktop: %s\n", reason(cfg, err))
	return 1
}

// reason says why a launch ended with err, for the log and the dialog.
func reason(cfg config, err error) string {
	switch {
	case errors.Is(err, app.ErrNotResponding):
		return fmt.Sprintf("Mochy is not responding (state directory %s)", cfg.StateDir)
	case errors.Is(err, store.ErrLocked):
		return fmt.Sprintf("another instance is already running on %s", cfg.StateDir)
	default:
		return err.Error()
	}
}

// runWindowed claims the instance before any window exists, so a second
// launch hands off without a window flashing up, then runs the windows on
// the main thread while the server boots and serves beside them. Quitting
// from the windows drains the server first; the server stopping on its own
// (a signal, a failed boot) ends the windows too. A launch that fails says
// why in a dialog, since its standard error goes nowhere. On macOS ending
// the windows ends the process, so a failure exits from here with its
// status.
func runWindowed(cfg config, args []string) error {
	logs := logFile(cfg.StateDir)
	if abs, err := filepath.Abs(logs); err == nil {
		logs = abs
	}
	inst, err := claim(context.Background(), cfg, args)
	if err != nil {
		if !errors.Is(err, app.ErrHandedOff) {
			failAlone(reason(cfg, err), logs, exitCode(cfg, err))
		}
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := newWindows(ctx, cancel, logs)
	served := make(chan struct{})
	go func() {
		err := serve(ctx, cfg, inst, w.shell(), loginEnv(ctx))
		inst.Release()
		// Once the windows stopped on their own, the server's stop that
		// follows is theirs, not a failure to report.
		if err != nil && !w.over() {
			code := exitCode(cfg, err)
			w.fail(reason(cfg, err))
			os.Exit(code)
		}
		// Closed before quit: when the windows never ran, quit may wait on
		// a main loop that does not exist.
		close(served)
		if !w.over() {
			w.quit()
		}
	}()
	err = w.run()
	cancel()
	<-served
	if err != nil {
		return fmt.Errorf("window: %w (--headless serves without one)", err)
	}
	return nil
}

// run is a headless launch: it claims the desktop instance, handing args to
// the process holding it (open is that process's handler) and returning
// app.ErrHandedOff or app.ErrNotResponding without loading anything, then
// serves until ctx ends or a signal arrives.
func run(ctx context.Context, cfg config, args []string, open func(app.OpenWindow) error) error {
	inst, err := claim(ctx, cfg, args)
	if err != nil {
		return err
	}
	defer inst.Release()
	return serve(ctx, cfg, inst, shell{open: open}, os.Environ)
}

// claim takes the desktop instance of cfg's state directory.
func claim(ctx context.Context, cfg config, args []string) (*app.Instance, error) {
	stateDir, err := filepath.Abs(cfg.StateDir)
	if err != nil {
		return nil, err
	}
	sd, err := hostdata.Open(stateDir)
	if err != nil {
		return nil, err
	}
	return app.ClaimInstance(ctx, sd, sd, args)
}

// shell is what serve tells the window layer: open serves a second launch's
// request; serving, when set, is called once the server listens, with the
// page's address, a source of single-use page tickets and a count of the
// runs going on.
type shell struct {
	open    func(app.OpenWindow) error
	serving func(base string, ticket func() string, runs func(context.Context) (int, error))
	// ui is the windows' host screen; nil when headless.
	ui hostui.UI
}

// activeRuns counts the runs going on in r, which wire assembled.
func activeRuns(r *app.Running) func(context.Context) (int, error) {
	return r.RT.(*wire.Runtime).ActiveRuns
}

// serve serves the control channel, boots once and serves until the first
// SIGTERM or SIGINT, or until ctx ends, then drains. A signal during boot
// drains it too. env is the local machine's environment.
func serve(ctx context.Context, cfg config, inst *app.Instance, sh shell, env func() []string) error {
	ctx, cancel := context.WithCancel(ctx)
	served := make(chan struct{})
	go func() {
		defer close(served)
		// Without the channel a second launch only reports not responding;
		// the lock alone still keeps it out, so this one keeps running.
		if err := inst.ServeControl(ctx, sh.open); err != nil {
			fmt.Fprintf(stderr, "desktop: control channel: %v\n", err)
		}
	}()
	defer func() { cancel(); <-served }()
	d, err := newDesktop(cfg, env, sh.ui)
	if err != nil {
		return err
	}
	r, err := signal.Serve(ctx, d.boot, d.drain, d.in, func(r *app.Running) {
		fmt.Fprintf(stderr, "desktop: listening on %s\n", r.RT.Addr())
		if sh.serving != nil {
			sh.serving("http://"+r.RT.Addr(), d.ticket, activeRuns(r))
		}
	})
	if r != nil {
		fmt.Fprintf(stderr, "desktop: stopped (%s)\n", r.Proc.Reason())
	}
	return err
}

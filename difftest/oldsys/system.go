package oldsys

import (
	"context"
	"fmt"
	"net/http"
	"syscall"
	"time"

	"github.com/mochyai/difftest/drive"
	"github.com/mochyai/difftest/scenario"
)

// Runner is the old system.
type Runner struct {
	Src   string // the read-only old worktree (main 9fe5a2d)
	Cache string // where binaries go (difftest/.cache)
	Keep  bool   // keep the database (DIFFTEST_KEEP=1)
}

func (r Runner) Name() string { return "old" }

// Run builds the old programs if needed, then runs s on a fresh database.
func (r Runner) Run(ctx context.Context, s scenario.Scenario, env scenario.Env) (scenario.Transcript, error) {
	if err := CheckAdminDSN(env.PGAdminDSN); err != nil {
		return scenario.Transcript{}, err
	}
	bins, err := Build(r.Src, r.Cache)
	if err != nil {
		return scenario.Transcript{}, err
	}
	dsn, drop, err := CreateDB(ctx, env.PGAdminDSN, s.Name)
	if err != nil {
		return scenario.Transcript{}, err
	}
	if !r.Keep {
		defer func() { _ = drop(context.Background()) }()
	} else {
		env.Log("kept database %s", dsn)
	}
	tr, err := drive.Run(ctx, &system{bins: bins, dsn: dsn, servers: map[string]*server{}}, s, env)
	if err != nil {
		return tr, fmt.Errorf("oldsys: %w", err)
	}
	return tr, nil
}

// system is one run's old processes on one database.
type system struct {
	bins     Binaries
	dsn      string
	servers  map[string]*server
	computer *computer
}

// Supports: the old system takes every step.
func (*system) Supports(scenario.Step) error { return nil }

func (x *system) StartServer(ctx context.Context, o drive.ServerOpts) error {
	s, err := startServer(ctx, x.bins.Server, x.dsn, o)
	if err != nil {
		return err
	}
	x.servers[o.Step.Proc] = s
	return nil
}

func (x *system) Signal(proc string, sig syscall.Signal) error {
	s, err := x.server(proc)
	if err != nil {
		return err
	}
	s.signal(sig)
	return nil
}

func (x *system) WaitExit(proc string, timeout time.Duration) (map[string]any, error) {
	s, err := x.server(proc)
	if err != nil {
		return nil, err
	}
	return s.exitResult(timeout), nil
}

func (x *system) BaseURL(proc string) (string, error) {
	s, err := x.server(proc)
	if err != nil {
		return "", err
	}
	return s.base(), nil
}

// Auth: the old servers run with auth off.
func (*system) Auth(string, *http.Request) {}

func (x *system) StartComputer(ctx context.Context, proc, dir string) (string, string, error) {
	s, err := x.server(proc)
	if err != nil {
		return "", "", err
	}
	c, err := pairComputer(ctx, s, x.bins.Mochy, dir)
	if err != nil {
		return "", "", err
	}
	x.computer = c
	return c.id, c.workDir, nil
}

func (x *system) ComputerOffline() error { x.computer.proxy.offline(); return nil }
func (x *system) ComputerOnline() error  { x.computer.proxy.online(); return nil }

func (x *system) Fact(what, arg string) any { return x.computer.fact(what, arg) }

func (x *system) Probe(ctx context.Context, sql string) []map[string]any {
	return probe(ctx, x.dsn, sql)
}

// Close stops the computer as Ctrl-C would (it stops what it hosts), then
// kills the servers; the database is dropped after.
func (x *system) Close() {
	if x.computer != nil {
		x.computer.stop()
	}
	for _, s := range x.servers {
		s.kill()
	}
}

func (x *system) server(name string) (*server, error) {
	s, ok := x.servers[name]
	if !ok {
		return nil, fmt.Errorf("no server %q", name)
	}
	return s, nil
}

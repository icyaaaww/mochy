package newsys

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"syscall"
	"time"

	"github.com/mochyai/difftest/drive"
	"github.com/mochyai/difftest/oldsys"
	"github.com/mochyai/difftest/scenario"
)

// Steps the new server cannot take yet. Each ends the run as a known difference.
var (
	ErrNoAskTimeout = fmt.Errorf("%w: the new server has no --ask-away-timeout flag: MP-15", drive.ErrUnsupported)
)

// Runner is the new system.
type Runner struct {
	Src   string // the mochy module directory
	Cache string // where binaries go (difftest/.cache)
	Keep  bool   // keep the database (DIFFTEST_KEEP=1)
}

func (r Runner) Name() string { return "new" }

// Run builds the new server if needed, then runs s on a fresh database.
func (r Runner) Run(ctx context.Context, s scenario.Scenario, env scenario.Env) (scenario.Transcript, error) {
	if err := oldsys.CheckAdminDSN(env.PGAdminDSN); err != nil {
		return scenario.Transcript{}, err
	}
	bin, err := Build(r.Src, r.Cache)
	if err != nil {
		return scenario.Transcript{}, err
	}
	dsn, drop, err := oldsys.CreateDB(ctx, env.PGAdminDSN, s.Name)
	if err != nil {
		return scenario.Transcript{}, err
	}
	if !r.Keep {
		defer func() { _ = drop(context.Background()) }()
	} else {
		env.Log("kept database %s", dsn)
	}
	x := &system{bin: bin, dsn: dsn, servers: map[string]*server{}}
	tr, err := drive.Run(ctx, x, s, env)
	if race := x.raceReport(); race != nil {
		if err != nil {
			return tr, fmt.Errorf("newsys: %w; %v", err, race)
		}
		return tr, fmt.Errorf("newsys: %w", race)
	}
	if err != nil {
		return tr, fmt.Errorf("newsys: %w", err)
	}
	return tr, nil
}

// raceReport is the first server whose log holds a race detector report,
// in server order, or nil. A race fails the run however the scenario ended.
func (x *system) raceReport() error {
	names := make([]string, 0, len(x.servers))
	for name := range x.servers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := x.servers[name].raceReport(); err != nil {
			return fmt.Errorf("server %s: %w", name, err)
		}
	}
	return nil
}

// system is one run's new-server processes on one database.
type system struct {
	bin      Binary
	dsn      string
	servers  map[string]*server
	computer *computer
}

func (x *system) Supports(st scenario.Step) error {
	switch st := st.(type) {
	case scenario.StartServer:
		if st.AskTimeout > 0 && !x.bin.has("ask-away-timeout") {
			return ErrNoAskTimeout
		}
	}
	return nil
}

func (x *system) StartServer(ctx context.Context, o drive.ServerOpts) error {
	deploy, err := writeDeploy(o)
	if err != nil {
		return err
	}
	extra := []string{"--deploy-config", deploy}
	if o.Step.ShutdownBudget > 0 {
		extra = append(extra, "--drain-grace", o.Step.ShutdownBudget.String())
	}
	if o.Step.AskTimeout > 0 {
		extra = append(extra, "--ask-away-timeout", o.Step.AskTimeout.String())
	}
	s, err := startServer(ctx, x.bin.Server, o.Dir, x.dsn, extra)
	if err != nil {
		return err
	}
	s.name = o.Step.Proc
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

// Auth sends proc's launch token, which every new-server request must carry.
func (x *system) Auth(proc string, req *http.Request) {
	if s, ok := x.servers[proc]; ok {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
}

func (x *system) StartComputer(ctx context.Context, proc, dir string) (string, string, error) {
	s, err := x.server(proc)
	if err != nil {
		return "", "", err
	}
	c, err := pairComputer(ctx, s, x.bin.Mochy, dir)
	if err != nil {
		return "", "", err
	}
	x.computer = c
	return c.id, c.workDir, nil
}

func (x *system) ComputerOffline() error { x.computer.proxy.Offline(); return nil }
func (x *system) ComputerOnline() error  { x.computer.proxy.Online(); return nil }

func (x *system) Fact(what, arg string) any { return x.computer.fact(what, arg) }

// Close stops the computer as Ctrl-C would (it stops what it hosts), then
// kills the servers.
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

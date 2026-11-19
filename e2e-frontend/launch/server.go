// Package launch builds and runs the new server that serves the old
// frontend, and the fakeup upstream with a control endpoint the browser
// driver scripts.
package launch

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Model is the deploy channel's one model: the difftest default.
const Model = "difftest-model"

// machineSiteURL is the origin both servers build pairing links from. The
// harness serves the frontend on a port it only knows after the server
// starts, so the link's origin is a placeholder: the devices flow takes the
// token out of it and opens the real page. The value must be loopback:
// machines.allow_unauthenticated_loopback accepts no other.
const machineSiteURL = "http://127.0.0.1:1"

// ErrNotReady: the server exited or never answered /api/health.
var ErrNotReady = errors.New("launch: server not ready")

// BuildServer compiles src/cmd/server (the mochy module) to out with the
// race detector: a data race in the server prints a report into its log,
// where RaceReports finds it.
func BuildServer(ctx context.Context, src, out string) error {
	return goBuildRace(ctx, src, "./cmd/server", out)
}

func goBuildRace(ctx context.Context, dir, pkg, out string) error {
	cmd := exec.CommandContext(ctx, "go", "build", "-race", "-o", out, pkg)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=readonly")
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("launch: build server: %w\n%s", err, b)
	}
	return nil
}

// raceMark opens a race report; raceRule closes it.
const (
	raceMark = "WARNING: DATA RACE"
	raceRule = "=================="
)

// maxRaceLines caps one report's excerpt: the access, the earlier access
// and the goroutines' creation stacks.
const maxRaceLines = 60

// RaceReports lists, per log (instance name to file), the race reports a
// server wrote into it. Call it once the servers have exited, so the logs
// are complete. The race runtime reports on the first race it sees of each
// pair of accesses and the process goes on, so a log can hold several.
func RaceReports(logs map[string]string) (map[string][]string, error) {
	out := map[string][]string{}
	for name, file := range logs {
		raw, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		if found := racesIn(string(raw)); len(found) > 0 {
			out[name] = found
		}
	}
	return out, nil
}

// racesIn is every report of text, from its mark to the closing rule.
func racesIn(text string) []string {
	var out []string
	var cur []string
	open := false
	for _, line := range strings.Split(text, "\n") {
		switch {
		case !open && strings.HasPrefix(line, raceMark):
			open, cur = true, []string{line}
		case open && strings.HasPrefix(line, raceRule):
			out, open = append(out, strings.Join(cur, "\n")), false
		case open && len(cur) < maxRaceLines:
			cur = append(cur, line)
		}
	}
	if open { // the process died inside its report
		out = append(out, strings.Join(cur, "\n"))
	}
	return out
}

// Server is one running new-server process.
type Server struct {
	Addr string // host:port
	Log  string
	opt  Options
	args []string
	cmd  *exec.Cmd
	done chan struct{}
}

// URL is the origin the browser opens.
func (s *Server) URL() string { return "http://" + s.Addr }

// Options configure one server.
type Options struct {
	Bin         string
	Dir         string // the run's directory: state, store, deploy config and log
	FrontendDir string // empty serves no frontend
	Upstream    string // fakeup base URL with /v1
	DSN         string // empty is sqlite under Dir
	Addr        string // empty picks a free loopback port
	Env         []string
	Args        []string // extra flags, e.g. the lease timings
}

// Start writes the deploy config, starts the server on a free loopback
// port and waits until GET /api/health answers 200.
func Start(ctx context.Context, o Options) (*Server, error) {
	if err := os.MkdirAll(o.Dir, 0o755); err != nil {
		return nil, err
	}
	deploy, err := writeDeploy(o.Dir, o.Upstream)
	if err != nil {
		return nil, err
	}
	if o.Addr == "" {
		if o.Addr, err = freeAddr(); err != nil {
			return nil, err
		}
	}
	if o.DSN == "" {
		o.DSN = "sqlite:" + filepath.Join(o.Dir, "store")
	}
	args := []string{"--form=single", "--dsn", o.DSN,
		"--state-dir", filepath.Join(o.Dir, "state"), "--listen", o.Addr, "--deploy-config", deploy}
	if o.FrontendDir != "" {
		args = append(args, "--frontend-dir", o.FrontendDir)
	}
	args = append(args, o.Args...)
	return spawn(ctx, o, args)
}

// spawn starts the process, appending to the run's server.log so a
// restart keeps the earlier lines, and waits for health.
func spawn(ctx context.Context, o Options, args []string) (*Server, error) {
	logPath := filepath.Join(o.Dir, "server.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(o.Bin, args...)
	cmd.Dir = o.Dir
	cmd.Env = append(cleanEnv(), o.Env...)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return nil, err
	}
	s := &Server{Addr: o.Addr, Log: logPath, opt: o, cmd: cmd, done: make(chan struct{})}
	s.args = args
	go func() { _ = cmd.Wait(); logFile.Close(); close(s.done) }()
	if err := s.ready(ctx, 90*time.Second); err != nil {
		s.Stop()
		return nil, err
	}
	return s, nil
}

func (s *Server) ready(ctx context.Context, timeout time.Duration) error {
	deadline := time.After(timeout)
	for {
		if resp, err := http.Get(s.URL() + "/api/health"); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-s.done:
			return fmt.Errorf("%w: exited during start, log %s:\n%s", ErrNotReady, s.Log, tail(s.Log))
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline:
			return fmt.Errorf("%w: no health after %s, log %s", ErrNotReady, timeout, s.Log)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// Stop ends the process group and waits for the exit.
func (s *Server) Stop() {
	select {
	case <-s.done:
		return
	default:
	}
	_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGTERM)
	select {
	case <-s.done:
	case <-time.After(10 * time.Second):
		_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
		<-s.done
	}
}

// Signal sends sig to the process group without waiting: SIGKILL is a
// crash, SIGTERM a drain.
func (s *Server) Signal(sig syscall.Signal) error {
	return syscall.Kill(-s.cmd.Process.Pid, sig)
}

// Exited is closed once the process has exited.
func (s *Server) Exited() <-chan struct{} { return s.done }

// Restart starts the same server again, on the same address with the same
// flags, after the earlier process exited.
func (s *Server) Restart(ctx context.Context) (*Server, error) {
	<-s.done
	return spawn(ctx, s.opt, s.args)
}

// ModelName is the deploy model's catalog name, which the UI shows.
const ModelName = "Difftest Model"

// writeDeploy writes the eino block naming one channel on the fakeup
// upstream, the block difftest's new-server runner writes plus a one-model
// catalog: a model only a channel serves is hidden from the catalog
// (host/wire deploy.go), and the composer then picks the first catalog
// model, which no channel serves.
func writeDeploy(dir, upstream string) (string, error) {
	raw, err := json.MarshalIndent(map[string]any{
		"eino": einoBlock(upstream),
		// machines.allow_unauthenticated_loopback requires a loopback
		// server.base_url; the value is only the check, not the listen address.
		"server": map[string]any{"base_url": machineSiteURL},
		"auth":   map[string]any{"frontend_url": machineSiteURL},
		"machines": map[string]any{
			"enabled": true, "allow_unauthenticated_loopback": true,
		},
	}, "", "  ")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "deploy.json")
	return path, os.WriteFile(path, raw, 0o600)
}

// einoBlock is the deployment both servers get: the one channel on the
// upstream and the one-model catalog.
func einoBlock(upstream string) map[string]any {
	return map[string]any{"default_model": Model,
		"default_models": []any{map[string]any{"id": Model, "name": ModelName, "context_window": 128000}},
		"channels": []any{map[string]any{
			"id": "e2e", "name": "e2e", "format": "openai", "base_url": upstream, "api_key": "x",
			"models": []any{map[string]any{"id": Model}}}}}
}

func freeAddr() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer ln.Close()
	return ln.Addr().String(), nil
}

// envPrefixes are the variables either server reads: the new server's MOCHY_* and
// the old config's overrides.
var envPrefixes = []string{"MOCHY_", "MACHINES_", "RUNNER_", "CLIENT_EXECUTOR_", "OIDC_", "WEB_", "LOG_",
	"SERVER_", "STORAGE_", "MEMORY_", "DATABASE_", "PROVIDER_", "SKILLS_", "DEEPSEEK_", "E2E_"}

// cleanEnv drops those variables and proxies, so the harness's own
// environment cannot change what a server does.
func cleanEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasSuffix(strings.ToLower(k), "_proxy") || slices.ContainsFunc(envPrefixes, func(p string) bool {
			return strings.HasPrefix(k, p)
		}) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// tail is the last lines of a log, for an error message.
func tail(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(io.LimitReader(f, 1<<20))
	for sc.Scan() {
		lines = append(lines, sc.Text())
		if len(lines) > 20 {
			lines = lines[1:]
		}
	}
	return strings.Join(lines, "\n")
}

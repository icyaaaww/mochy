package oldsys

import (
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
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mochyai/difftest/drive"
	"github.com/mochyai/difftest/scenario"
)

// encryptionKey is a fixed PROVIDER_ENCRYPTION_KEY (64 hex).
const encryptionKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// server is one old backend process.
type server struct {
	name string
	port int
	cmd  *exec.Cmd
	done chan struct{}
	err  error // the Wait result, once done is closed
	log  string
}

func (s *server) base() string { return "http://127.0.0.1:" + strconv.Itoa(s.port) + "/api" }

// writeConfig writes the per-instance config.yaml (JSON is YAML).
func writeConfig(path, dsn string, o drive.ServerOpts) error {
	st, upstream := o.Step, o.Upstream
	srv := map[string]any{"base_url": "http://127.0.0.1", "log_level": "debug"}
	if st.ShutdownBudget > 0 {
		srv["shutdown_budget"] = st.ShutdownBudget.String()
	}
	cfg := map[string]any{
		"database": map[string]any{"dsn": dsn},
		"server":   srv,
		"auth":     map[string]any{"enabled": false},
		"eino":     scenario.EinoConfig(upstream, "x", nil),
		"runner":   map[string]any{"enabled": false},
		"memories": map[string]any{"enabled": false, "generate_memories": false, "use_memories": false},
		"machines": map[string]any{"enabled": st.Machines, "allow_unauthenticated_loopback": st.Machines},
	}
	// Every old server has a file blob store, as a new server always has
	// one: the cloud space and the tools on it (runner's cloud transfers,
	// the s3 group) are there on both sides. One store per scenario,
	// beside the process dirs, so every server of the run reads what
	// another wrote.
	root := filepath.Join(filepath.Dir(filepath.Dir(path)), "blob")
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	cfg["storage"] = map[string]any{"blob_url": "file://" + root}
	if st.Web {
		cfg["web"] = scenario.WebBackend(upstream)
	}
	if o.SkillsDir != "" {
		cfg["skills"] = map[string]any{"dirs": []any{o.SkillsDir}}
	}
	if st.AskTimeout > 0 {
		cfg["ask_user"] = map[string]any{"timeout_seconds": int(st.AskTimeout / time.Second)}
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

// startServer runs bin with its own config and port and waits for
// GET /api/health.
func startServer(ctx context.Context, bin, dsn string, o drive.ServerOpts) (*server, error) {
	dir, st := o.Dir, o.Step
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := writeConfig(cfgPath, dsn, o); err != nil {
		return nil, err
	}
	logPath := filepath.Join(dir, "server.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(bin, "-conf", cfgPath)
	cmd.Dir = dir
	cmd.Env = append(cleanEnv(), "PROVIDER_ENCRYPTION_KEY="+encryptionKey, "DIFFTEST_LISTEN=127.0.0.1:"+strconv.Itoa(port))
	if st.Machines {
		cmd.Env = append(cmd.Env, "MACHINES_ENABLED=true", "MACHINES_ALLOW_UNAUTHENTICATED_LOOPBACK=true")
	}
	cmd.Stdout, cmd.Stderr = logFile, logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return nil, err
	}
	s := &server{name: st.Proc, port: port, cmd: cmd, done: make(chan struct{}), log: logPath}
	go func() { s.err = cmd.Wait(); logFile.Close(); close(s.done) }()
	if err := s.ready(ctx, 90*time.Second); err != nil {
		s.kill()
		return nil, err
	}
	return s, nil
}

// ready waits for health and for the signal handlers, which main installs
// right after the listener ("http server started").
func (s *server) ready(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-s.done:
			return fmt.Errorf("oldsys: %s exited during start (%v), log %s", s.name, s.err, s.log)
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
		resp, err := http.Get(s.base() + "/health")
		if err != nil {
			continue
		}
		resp.Body.Close()
		raw, _ := os.ReadFile(s.log)
		if resp.StatusCode == http.StatusOK && strings.Contains(string(raw), "http server started") {
			return nil
		}
	}
	return fmt.Errorf("oldsys: %s not ready after %s, log %s", s.name, timeout, s.log)
}

func (s *server) signal(sig syscall.Signal) {
	select {
	case <-s.done:
	default:
		_ = syscall.Kill(-s.cmd.Process.Pid, sig)
	}
}

func (s *server) kill() {
	s.signal(syscall.SIGKILL)
	<-s.done
}

// exitResult waits for the exit and describes it.
func (s *server) exitResult(timeout time.Duration) map[string]any {
	select {
	case <-s.done:
	case <-time.After(timeout):
		return map[string]any{"exited": false}
	}
	code := 0
	var ee *exec.ExitError
	if errors.As(s.err, &ee) {
		code = ee.ExitCode()
	}
	return map[string]any{"exited": true, "code": code}
}

// cleanEnv drops variables the old config reads, so the harness's own
// environment cannot change what a server does.
func cleanEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case strings.HasPrefix(k, "MACHINES_"), strings.HasPrefix(k, "RUNNER_"), strings.HasPrefix(k, "CLIENT_EXECUTOR_"),
			strings.HasPrefix(k, "OIDC_"), strings.HasPrefix(k, "WEB_"), strings.HasPrefix(k, "LOG_"), strings.HasPrefix(k, "SERVER_"),
			strings.HasPrefix(k, "STORAGE_"), strings.HasPrefix(k, "MEMORY_"), strings.HasSuffix(strings.ToLower(k), "_proxy"),
			k == "DATABASE_DSN", k == "SKILLS_DIRS", k == "DEEPSEEK_API_KEY", k == "PROVIDER_ENCRYPTION_KEY":
			continue
		}
		out = append(out, kv)
	}
	return out
}

func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

// Goroutines is a server's goroutine count from its pprof listener, read
// from the "goroutine profile: total N" line.
func Goroutines(addr string) (int, error) {
	if addr == "" {
		return 0, fmt.Errorf("no pprof listener")
	}
	resp, err := http.Get("http://" + addr + "/debug/pprof/goroutine?debug=1")
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(strings.SplitN(string(raw), "\n", 2)[0])
	n, err := strconv.Atoi(fields[len(fields)-1])
	if err != nil {
		return 0, fmt.Errorf("goroutine profile line %q: %w", fields, err)
	}
	return n, nil
}

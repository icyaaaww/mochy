package migrate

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
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mochyai/difftest/scenario"
)

// deployment is what both systems are configured with: one deployment
// channel on the fake upstream that sends each user's hash in "user", and
// either OIDC on the fake issuer (alice is the admin) or no auth.
type deployment struct {
	upstream string
	issuer   string // "" is auth off
	admin    string
	blobDir  string // the old file store; "" is none
}

// config is the old config.yaml and, without database, the new server's deploy file.
func (d deployment) config(dsn string) map[string]any {
	auth := map[string]any{"enabled": false}
	if d.issuer != "" {
		auth = map[string]any{"enabled": true, "provider": d.issuer, "client_id": clientID,
			"redirect_url": "http://127.0.0.1/api/auth/callback", "frontend_url": "http://127.0.0.1",
			"admin_subs": []string{d.admin}}
	}
	cfg := map[string]any{
		"server":   map[string]any{"base_url": "http://127.0.0.1", "log_level": "debug"},
		"auth":     auth,
		"eino":     scenario.EinoConfig(d.upstream, "managed-key", map[string]any{"user_id_field": "user"}),
		"runner":   map[string]any{"enabled": false},
		"storage":  map[string]any{"blob_url": ""},
		"memories": map[string]any{"enabled": false, "generate_memories": false, "use_memories": false},
		"machines": map[string]any{"enabled": false},
	}
	if d.blobDir != "" {
		cfg["storage"] = map[string]any{"blob_url": "file://" + d.blobDir}
	}
	if dsn != "" {
		cfg["database"] = map[string]any{"dsn": dsn}
	}
	return cfg
}

func writeJSONFile(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

// proc is one server process.
type proc struct {
	base string // the /api root
	cmd  *exec.Cmd
	done chan struct{}
	err  error
	log  string
}

func (p *proc) stop() {
	select {
	case <-p.done:
		return
	default:
	}
	_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(30 * time.Second):
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
		<-p.done
	}
}

func spawn(dir, bin string, args, env []string) (*proc, io.ReadCloser, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, nil, err
	}
	logPath := filepath.Join(dir, "server.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		return nil, nil, err
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = append(cleanEnv(), env...)
	cmd.Stderr = logFile
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		logFile.Close()
		return nil, nil, err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return nil, nil, err
	}
	p := &proc{cmd: cmd, done: make(chan struct{}), log: logPath}
	go func() { <-p.done; logFile.Close() }()
	return p, stdout, nil
}

// startOld runs the old server on dsn; key is its PROVIDER_ENCRYPTION_KEY,
// "" to derive it from the DSN.
func startOld(ctx context.Context, bin, dir, dsn, key string, d deployment) (*proc, error) {
	conf := filepath.Join(dir, "config.yaml")
	if err := writeJSONFile(conf, d.config(dsn)); err != nil {
		return nil, err
	}
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	env := []string{"DIFFTEST_LISTEN=127.0.0.1:" + strconv.Itoa(port)}
	if key != "" {
		env = append(env, "PROVIDER_ENCRYPTION_KEY="+key)
	}
	p, stdout, err := spawn(dir, bin, []string{"-conf", conf}, env)
	if err != nil {
		return nil, err
	}
	go func() { copyLog(stdout, p.log); p.err = p.cmd.Wait(); close(p.done) }()
	p.base = "http://127.0.0.1:" + strconv.Itoa(port) + "/api"
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-p.done:
			return nil, fmt.Errorf("migrate: old server exited during start (%v):\n%s", p.err, tail(p.log))
		case <-ctx.Done():
			p.stop()
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
		resp, err := http.Get(p.base + "/health")
		if err != nil {
			continue
		}
		resp.Body.Close()
		raw, _ := os.ReadFile(p.log)
		if resp.StatusCode == http.StatusOK && strings.Contains(string(raw), "http server started") {
			return p, nil
		}
	}
	p.stop()
	return nil, fmt.Errorf("migrate: old server not ready:\n%s", tail(p.log))
}

// newArgs are the server flags both the import and the server take.
func newArgs(dir, dsn, deploy string) []string {
	return []string{"--form=single", "--dsn", dsn, "--state-dir", filepath.Join(dir, "state"), "--deploy-config", deploy}
}

// startNew runs the new server on dsn with the state dir in dir; root is MOCHY_ROOT_KEY,
// "" to read the stored one. token is the launch token without OIDC.
func startNew(ctx context.Context, bin, dir, dsn, root string, d deployment) (*proc, string, error) {
	deploy := filepath.Join(dir, "deploy.json")
	if err := writeJSONFile(deploy, d.config("")); err != nil {
		return nil, "", err
	}
	var env []string
	if root != "" {
		env = append(env, "MOCHY_ROOT_KEY="+root)
	}
	p, stdout, err := spawn(filepath.Join(dir, "run"), bin, append(newArgs(dir, dsn, deploy), "--listen", "127.0.0.1:0"), env)
	if err != nil {
		return nil, "", err
	}
	ann := make(chan struct{ Addr, LaunchToken string }, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		sent := false
		for sc.Scan() {
			var a struct {
				Addr        string `json:"addr"`
				LaunchToken string `json:"launch_token"`
			}
			if !sent && json.Unmarshal(sc.Bytes(), &a) == nil && a.Addr != "" {
				ann <- struct{ Addr, LaunchToken string }{a.Addr, a.LaunchToken}
				sent = true
			}
		}
		p.err = p.cmd.Wait()
		close(p.done)
	}()
	select {
	case a := <-ann:
		p.base = "http://" + a.Addr + "/api"
		return p, a.LaunchToken, nil
	case <-p.done:
		return nil, "", fmt.Errorf("migrate: the new server exited during start (%v):\n%s", p.err, tail(p.log))
	case <-ctx.Done():
		p.stop()
		return nil, "", ctx.Err()
	case <-time.After(90 * time.Second):
		p.stop()
		return nil, "", fmt.Errorf("migrate: the new server is not ready, log %s", p.log)
	}
}

// importV0 runs the new server's import of the old database v0DSN into dsn and returns
// its report; keyDSN is the DSN the old server derived its key from.
func importV0(ctx context.Context, bin, dir, v0DSN, keyDSN, key, dsn, root, blobURL string, d deployment) (map[string]any, error) {
	deploy := filepath.Join(dir, "deploy.json")
	if err := writeJSONFile(deploy, d.config("")); err != nil {
		return nil, err
	}
	report := filepath.Join(dir, "import-report.json")
	args := []string{"import-v0", "-report", report}
	if blobURL != "" {
		args = append(args, "-v0-blob-url", blobURL)
	}
	args = append(append(args, "--"), newArgs(dir, dsn, deploy)...)
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = append(cleanEnv(), "MOCHY_V0_DSN="+v0DSN, "MOCHY_V0_DSN_OF_KEY="+keyDSN)
	if key != "" {
		cmd.Env = append(cmd.Env, "PROVIDER_ENCRYPTION_KEY="+key)
	}
	if root != "" {
		cmd.Env = append(cmd.Env, "MOCHY_ROOT_KEY="+root)
	}
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	if err != nil && !(errors.As(err, &ee) && ee.ExitCode() == 3) {
		return nil, fmt.Errorf("migrate: import-v0: %w\n%s", err, out)
	}
	raw, rerr := os.ReadFile(report)
	if rerr != nil {
		return nil, fmt.Errorf("migrate: import-v0 wrote no report: %w\n%s", rerr, out)
	}
	var rep map[string]any
	if err := json.Unmarshal(raw, &rep); err != nil {
		return nil, err
	}
	rep["exit_code"] = cmd.ProcessState.ExitCode()
	return rep, nil
}

// copyLog appends r to the log at path.
func copyLog(r io.Reader, path string) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		_, _ = io.Copy(io.Discard, r)
		return
	}
	defer f.Close()
	_, _ = io.Copy(f, r)
}

// tail is the end of a log, for an error.
func tail(path string) string {
	raw, _ := os.ReadFile(path)
	if len(raw) > 4000 {
		raw = raw[len(raw)-4000:]
	}
	return string(raw)
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// cleanEnv drops what either server reads from the environment.
func cleanEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case strings.HasPrefix(k, "MOCHY_"), strings.HasPrefix(k, "MACHINES_"), strings.HasPrefix(k, "RUNNER_"),
			strings.HasPrefix(k, "CLIENT_EXECUTOR_"), strings.HasPrefix(k, "OIDC_"), strings.HasPrefix(k, "WEB_"),
			strings.HasPrefix(k, "LOG_"), strings.HasPrefix(k, "SERVER_"), strings.HasPrefix(k, "STORAGE_"),
			strings.HasPrefix(k, "MEMORY_"), strings.HasSuffix(strings.ToLower(k), "_proxy"), k == "DATABASE_DSN",
			k == "SKILLS_DIRS", k == "DEEPSEEK_API_KEY", k == "PROVIDER_ENCRYPTION_KEY":
			continue
		}
		out = append(out, kv)
	}
	return out
}

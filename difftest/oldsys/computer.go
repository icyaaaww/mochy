package oldsys

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// computer is the old cmd/mochy client on a temp HOME, reaching its server
// through the harness proxy.
type computer struct {
	id      string
	proxy   *proxy
	home    string
	workDir string
	log     string
	cmd     *exec.Cmd
	done    chan struct{}
}

// pairComputer pairs through the old public pairing routes (start, confirm,
// finalize). With auth off, confirm takes the local dev machine user from a
// direct loopback request, so the flow works black-box.
func pairComputer(ctx context.Context, srv *server, bin, dir string) (*computer, error) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	var start struct {
		PairID string `json:"pair_id"`
		Code   string `json:"code"`
	}
	if err := postJSON(ctx, srv.base()+"/machine/v1/pair/start", map[string]any{"public_key": []byte(pub),
		"hostname": "difftest", "os": runtime.GOOS, "arch": runtime.GOARCH, "client_version": "difftest"}, &start); err != nil {
		return nil, err
	}
	if err := postJSON(ctx, srv.base()+"/v1/machines/pair/confirm", map[string]any{"code": start.Code, "name": "difftest"}, nil); err != nil {
		return nil, err
	}
	var fin struct {
		MachineID string `json:"machine_id"`
	}
	sig := ed25519.Sign(key, pairMessage(start.PairID, "finalize"))
	if err := postJSON(ctx, srv.base()+"/machine/v1/pair/finalize", map[string]any{"pair_id": start.PairID, "sig": sig}, &fin); err != nil {
		return nil, err
	}
	p, err := newProxy("127.0.0.1:" + strconv.Itoa(srv.port))
	if err != nil {
		return nil, err
	}
	c := &computer{id: fin.MachineID, proxy: p, home: filepath.Join(dir, "home"), workDir: filepath.Join(dir, "work"), done: make(chan struct{})}
	if err := c.start(bin, key); err != nil {
		p.close()
		return nil, err
	}
	return c, nil
}

// pairMessage is the old proto.PairMessage: a domain and length-prefixed parts.
func pairMessage(pairID, action string) []byte {
	var b bytes.Buffer
	b.WriteString("mochy-pair-v1")
	for _, part := range []string{pairID, action} {
		fmt.Fprintf(&b, "\x00%d:", len(part))
		b.WriteString(part)
	}
	return b.Bytes()
}

func (c *computer) start(bin string, key ed25519.PrivateKey) error {
	tmp := filepath.Join(c.home, "tmp")
	for _, d := range []string{c.home, c.workDir, tmp} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	cfg, _ := json.Marshal(map[string]string{"server": "http://" + c.proxy.addr(), "machine_id": c.id, "key_file": "key-difftest"})
	if err := os.WriteFile(filepath.Join(c.home, "config.json"), cfg, 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(c.home, "key-difftest"), key.Seed(), 0o600); err != nil {
		return err
	}
	c.log = filepath.Join(c.home, "client.log")
	logFile, err := os.Create(c.log)
	if err != nil {
		return err
	}
	c.cmd = exec.Command(bin, "run", "--workdir", c.workDir)
	// The shell the client reports (use_environment's info) is the host's
	// login shell; /bin/sh is the same on every host the harness runs on.
	c.cmd.Env = append(cleanEnv(), "MOCHY_HOME="+c.home, "TMPDIR="+tmp, "SHELL=/bin/sh")
	c.cmd.Stdout, c.cmd.Stderr = logFile, logFile
	if err := c.cmd.Start(); err != nil {
		logFile.Close()
		return err
	}
	go func() { _ = c.cmd.Wait(); logFile.Close(); close(c.done) }()
	return nil
}

// stop interrupts the client as Ctrl-C would, then kills it after 10s.
func (c *computer) stop() {
	c.proxy.close()
	select {
	case <-c.done:
		return
	default:
	}
	_ = c.cmd.Process.Signal(os.Interrupt)
	select {
	case <-c.done:
	case <-time.After(10 * time.Second):
		_ = c.cmd.Process.Kill()
		<-c.done
	}
}

// fact reads one computer fact for a Check.
func (c *computer) fact(what, arg string) any {
	switch what {
	case "alive":
		raw, err := os.ReadFile(filepath.Join(c.workDir, arg))
		if err != nil {
			return "no pid file"
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
		if err != nil {
			return "bad pid file"
		}
		return syscall.Kill(pid, 0) == nil
	case "spools":
		files, _ := filepath.Glob(filepath.Join(c.home, "tmp", "mochy-output-*"))
		return len(files)
	case "log":
		raw, _ := os.ReadFile(c.log)
		return strings.Contains(string(raw), arg)
	}
	return "unknown fact " + what
}

func postJSON(ctx context.Context, url string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("oldsys: POST %s: %d %s", url, resp.StatusCode, raw)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

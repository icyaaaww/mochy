//go:build darwin || linux

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/machine/hostexec"
)

// newClient discovers the shell once and captures its login environment at
// startup; when the login shell probe fails (while non-login -c works), it
// logs a warning and still starts with the process's environment.
func TestNewClientLoginEnvFallbackWarns(t *testing.T) {
	t.Setenv("MOCHY_HOME", t.TempDir())
	sh := filepath.Join(t.TempDir(), "broken-login-shell")
	script := "#!/bin/sh\nif [ \"$1\" = \"-i\" ] && [ \"$2\" = \"-l\" ]; then exit 3; fi\nexec /bin/sh \"$@\"\n"
	if err := os.WriteFile(sh, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", sh)
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var log syncBuffer
	c, err := newClient(t.Context(), &config{Server: "http://127.0.0.1:1", MachineID: "m1"}, priv, t.TempDir(),
		slog.New(slog.NewTextHandler(&log, nil)))
	if err != nil {
		t.Fatalf("newClient: %v", err)
	}
	defer c.exec.Close()
	if got := log.String(); !strings.Contains(got, "login shell environment unavailable") {
		t.Fatalf("log = %q, want login shell warning", got)
	}
}

// newClient captures the login shell's PATH once at startup so Script
// invocations find profile-only executables without re-running the login
// profile on each command.
func TestNewClientCapturesLoginEnv(t *testing.T) {
	t.Setenv("MOCHY_HOME", t.TempDir())
	tmp := t.TempDir()
	binDir := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "only-on-login-path"), []byte("#!/bin/sh\necho found\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(tmp, "profile-ran")
	sh := filepath.Join(tmp, "fake-shell")
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = \"-i\" ] && [ \"$2\" = \"-l\" ] && [ \"$3\" = \"-c\" ]; then\n" +
		"  printf 'ran\\n' >> '" + marker + "'\n" +
		"  PATH='" + binDir + "':\"$PATH\"; export PATH\n" +
		"  exec /bin/sh -c \"$4\"\n" +
		"fi\n" +
		"exec /bin/sh \"$@\"\n"
	if err := os.WriteFile(sh, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", sh)
	s := newRealServer(t)
	cfg, key := s.paired(t)
	stop, log := runClient(t, cfg, key)
	t.Cleanup(func() {
		if err := stop(); err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("stop: %v", err)
		}
	})
	until(t, "online", 10*time.Second, func() bool { return s.online(t, cfg.MachineID) })

	// Remove the startup probe marker so we can prove Script does not re-run
	// the login profile.
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("startup login probe did not create marker: %v", err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}

	body, end, err := invoke(s.svc, cfg.MachineID, hostexec.OpWorldEnsure, `{"key":"w1"}`)
	if err != nil || end.Kind != domain.OutcomeCompleted {
		t.Fatalf("world.ensure = %q %+v %v", body, end, err)
	}
	var rep hostexec.Reply
	if err := json.Unmarshal([]byte(body), &rep); err != nil || rep.Err != nil {
		t.Fatalf("world.ensure reply %q: %v %+v", body, err, rep.Err)
	}
	var ensured hostexec.EnsureRes
	if err := json.Unmarshal(rep.Result, &ensured); err != nil {
		t.Fatalf("unmarshal EnsureRes %q: %v", rep.Result, err)
	}
	req, err := json.Marshal(hostexec.ExecReq{World: hostexec.World{Key: "w1", Inc: ensured.Inc},
		Script: "only-on-login-path"})
	if err != nil {
		t.Fatal(err)
	}
	body, end, err = invoke(s.svc, cfg.MachineID, hostexec.OpExecRun, string(req))
	if err != nil || end.Kind != domain.OutcomeCompleted {
		t.Fatalf("exec.run = %q %+v %v (log: %s)", body, end, err, log.String())
	}
	var execRep hostexec.Reply
	if err := json.Unmarshal([]byte(body), &execRep); err != nil || execRep.Err != nil {
		t.Fatalf("exec.run reply %q: %v %+v", body, err, execRep.Err)
	}
	var execRes hostexec.ExecRes
	if err := json.Unmarshal(execRep.Result, &execRes); err != nil {
		t.Fatalf("unmarshal ExecRes %q: %v", execRep.Result, err)
	}
	if execRes.Exit.Code != 0 || string(execRes.Output) != "found\n" {
		t.Fatalf("exec.run = %+v output=%q, want code 0 and found\\n", execRes, execRes.Output)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("login profile marker recreated during Script: %v", err)
	}
}

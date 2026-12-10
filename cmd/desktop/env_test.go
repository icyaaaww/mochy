//go:build darwin || linux

package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/host/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	machineapp "github.com/mochyai/mochy/internal/machine/app"
	machinesql "github.com/mochyai/mochy/internal/machine/data/sql"
	machinedomain "github.com/mochyai/mochy/internal/machine/domain"
	machineenv "github.com/mochyai/mochy/internal/machine/execenv"
	"github.com/mochyai/mochy/internal/machine/proto"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/sqlite"
)

func procEnv() localExecEnv { return localExecEnv{env: os.Environ()} }

// useStubShell isolates tests that call run() from the host's real shell profile.
func useStubShell(t *testing.T) {
	t.Helper()
	sh := filepath.Join(t.TempDir(), "stub-shell")
	script := "#!/bin/sh\nif [ \"$1\" = \"-i\" ] && [ \"$2\" = \"-l\" ] && [ \"$3\" = \"-c\" ]; then exec /bin/sh -c \"$4\"; fi\nexec /bin/sh \"$@\"\n"
	if err := os.WriteFile(sh, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", sh)
}

type plainMachineSealer struct{}

func (plainMachineSealer) Seal(machinedomain.CallID, http.Header) (machinedomain.SealedHeaders, error) {
	return nil, nil
}
func (plainMachineSealer) Open(machinedomain.CallID, machinedomain.SealedHeaders) (http.Header, error) {
	return nil, nil
}

// The local machine runs in the desktop server's process, so its commands
// must not see the server's own MOCHY_* variables (root key, launch token,
// channel keys); everything else of the user's environment stays.
func TestUserEnvDropsHostVariables(t *testing.T) {
	in := []string{"PATH=/bin", "MOCHY_ROOT_KEY=k", "MOCHY_CHANNEL_KEY_A=s", "MOCHY_LAUNCH_TOKEN=t", "HOME=/h", "XMOCHY_=x"}
	if got, want := userEnv(in), []string{"PATH=/bin", "HOME=/h", "XMOCHY_=x"}; !slices.Equal(got, want) {
		t.Fatalf("userEnv = %v, want %v", got, want)
	}
}

// Headless desktop launches (run) capture the login shell environment once
// after claiming the instance (so handoffs exit without probing), and pass the
// captured env + resolved shell into the local machine so a profile-only
// executable works via Script without re-running the profile.
func TestRunHeadlessCapturesLoginEnv(t *testing.T) {
	tmp := t.TempDir()
	binDir := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(binDir, "only-on-login-path")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\necho found\n"), 0o755); err != nil {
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

	// 1. run (--headless) probes loginEnv after claim succeeds; a second
	// launch hands off immediately without probing again.
	dir := shortDir(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	cfg := servingConfig(t, dir)
	go func() { done <- run(ctx, cfg, nil, ignoreOpen) }()
	waitServing(t, cfg.Listen, done)

	b, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("headless run did not probe login shell: %v", err)
	}
	if got := strings.Count(string(b), "ran\n"); got != 1 {
		t.Fatalf("login probe count after headless start = %d, want 1", got)
	}
	if err := run(t.Context(), testConfig(dir), []string{"second"}, ignoreOpen); !errors.Is(err, app.ErrHandedOff) {
		t.Fatalf("handoff run = %v, want ErrHandedOff", err)
	}
	b, err = os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(b), "ran\n"); got != 1 {
		t.Fatalf("login probe count after handoff = %d, want 1", got)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("headless run: %v", err)
		}
	case <-time.After(time.Minute):
		t.Fatal("headless run did not return after cancel")
	}

	// 2. The exact loginEnv + localMachine path finds the profile-only
	// executable via Script without re-running the profile.
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(t.Context(), "sqlite:"+t.TempDir(), []store.Migrations{machinesql.Migrations()})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := machinesql.New(db)
	v := machinedomain.ProtocolVersion(proto.Current)
	svc, err := machineapp.New(machineapp.Config{
		Tx: db, Bind: st.Bind, Reader: st, Wakeups: st, Sealer: plainMachineSealer{},
		Holds: db.Process(), Clock: wallclock.Clock{},
		Supported: machinedomain.Supported{Min: v, Max: v},
	})
	if err != nil {
		t.Fatal(err)
	}
	owner := kernel.OwnerID("local")
	closer, err := localMachine(filepath.Join(t.TempDir(), "exec"), loginEnv(t.Context()))(t.Context(), svc, owner, "install-1")
	if err != nil {
		t.Fatalf("localMachine: %v", err)
	}
	defer closer.Close()

	// loginEnv probed once during localMachine setup; remove the marker before Script.
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("marker missing after loginEnv: %v", err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}

	ms := machines(t, db)
	if len(ms) != 1 {
		t.Fatalf("machines = %v, want 1", ms)
	}
	prov := machineenv.New(svc, wallclock.Clock{}, 0, 32<<20)
	root := t.TempDir()
	ref, err := prov.Ensure(t.Context(), machineenv.WorldKey(kernel.MachineID(ms[0]), "w1"), execenv.Spec{Owner: owner, Root: root})
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	w, err := prov.Open(t.Context(), ref)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	key := execenv.StartKey("k-login-path")
	if err := w.Process().Start(t.Context(), key, execenv.Cmd{Script: "only-on-login-path"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	var out []byte
	var exit *execenv.Exit
	for exit == nil {
		ch, err := w.Process().Read(t.Context(), key, int64(len(out)), 1<<16)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		out = append(out, ch.Data...)
		exit = ch.Exit
	}
	if exit.Code != 0 || string(out) != "found\n" {
		t.Fatalf("Script = exit %+v out %q, want code 0 and found\\n", exit, out)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("profile marker recreated during Script: %v", err)
	}
}

//go:build darwin || linux

package execenv_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
	machinesql "github.com/mochyai/mochy/internal/machine/data/sql"
	"github.com/mochyai/mochy/internal/machine/domain"
	machineenv "github.com/mochyai/mochy/internal/machine/execenv"
	"github.com/mochyai/mochy/internal/machine/hostexec"
	"github.com/mochyai/mochy/internal/machine/transport/inproc"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// Provider-level coverage replacing the skipped LoginShell contract case:
// wiring hostexec.LoginEnv into hostexec.New -> inproc.Start -> machineenv.New
// lets execenv.Cmd{Script: "only-on-login-path"} find a profile-only
// executable while running in a non-login shell (the profile marker is not
// recreated during Script).
func TestScriptUsesStartupLoginEnvWithoutRelogin(t *testing.T) {
	matrix.Run(t, []store.Migrations{machinesql.Migrations()}, func(t *testing.T, db store.DB) {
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

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		captured, err := hostexec.LoginEnv(ctx, sh, os.Environ())
		if err != nil {
			t.Fatalf("LoginEnv: %v", err)
		}
		if _, err := os.Stat(marker); err != nil {
			t.Fatalf("startup LoginEnv did not run login profile: %v", err)
		}
		if err := os.Remove(marker); err != nil {
			t.Fatal(err)
		}

		svc := newService(t, ctx, db)
		owner := kernel.OwnerID("o-" + randHex(6))
		x, err := hostexec.New(hostexec.Config{Dir: t.TempDir(), BootID: "boot-1", Shell: sh, Env: captured})
		if err != nil {
			t.Fatalf("hostexec.New: %v", err)
		}
		link, err := inproc.Start(ctx, svc, x, owner, domain.InstallID("i-"+randHex(6)), domain.Metadata{Hostname: "desk"})
		if err != nil {
			x.Close()
			t.Fatalf("inproc.Start: %v", err)
		}
		t.Cleanup(func() {
			if err := link.Close(context.Background()); err != nil {
				t.Error(err)
			}
			x.Close()
			cancel()
		})

		root := filepath.Join(t.TempDir(), "mount")
		mustMkdir(t, root)
		prov := machineenv.New(svc, clock{}, 0, 32<<20)
		ref, err := prov.Ensure(ctx, machineenv.WorldKey(link.Machine(), "m-"+randHex(6)), execenv.Spec{Owner: owner, Root: root})
		if err != nil {
			t.Fatalf("Ensure: %v", err)
		}
		w, err := prov.Open(ctx, ref)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		key := execenv.StartKey("k-login-env")
		if err := w.Process().Start(ctx, key, execenv.Cmd{Script: "only-on-login-path"}); err != nil {
			t.Fatalf("Start: %v", err)
		}
		var out []byte
		var exit *execenv.Exit
		for exit == nil {
			ch, err := w.Process().Read(ctx, key, int64(len(out)), 1<<16)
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
	})
}

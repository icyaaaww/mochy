//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// bins holds the binaries TestMain built for this run.
var bins struct {
	dir                    string
	server, desktop, mochy string
}

func TestMain(m *testing.M) {
	if probe := os.Getenv("MOCHY_E2E_PROBE"); probe != "" {
		os.Exit(runProbe(probe, m))
	}
	dir, err := os.MkdirTemp("", "mochy-e2e-bin-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		os.Exit(1)
	}
	code := func() int {
		defer os.RemoveAll(dir)
		bins.dir = dir
		bins.server = filepath.Join(dir, "server")
		bins.desktop = filepath.Join(dir, "desktop")
		bins.mochy = filepath.Join(dir, "mochy")
		// The desktop links Wails on its cgo-free backend, as every build of it does.
		for bin, b := range map[string]struct {
			pkg   string
			flags []string
		}{bins.server: {"./cmd/server", nil}, bins.desktop: {"./cmd/desktop", []string{"-tags", "purego"}}, bins.mochy: {"./cmd/mochy", nil}} {
			pkg := b.pkg
			if err := build(bin, pkg, b.flags...); err != nil {
				fmt.Fprintln(os.Stderr, "e2e: build", pkg+":", err)
				return 1
			}
		}
		return m.Run()
	}()
	os.Exit(code)
}

// build compiles pkg from the module root, with -race when the test binary
// itself was built with it, so the processes are checked too.
func build(out, pkg string, flags ...string) error {
	args := append([]string{"build", "-o", out}, flags...)
	if raceEnabled {
		args = append(args, "-race")
	}
	cmd := exec.Command("go", append(args, pkg)...)
	cmd.Dir = "../.." // the module root
	cmd.Env = append(os.Environ(), "GOWORK=off")
	b, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w\n%s", err, b)
	}
	return nil
}

// supported reports whether the desktop binary exists for this OS.
func supported() bool { return runtime.GOOS == "darwin" || runtime.GOOS == "linux" }

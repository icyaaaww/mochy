// Package oldsys runs scenarios against the old backend (main 9fe5a2d) as
// processes: cmd/server built from the read-only worktree, cmd/mochy as the
// computer, a fresh PostgreSQL database per run, and the fakeup upstream.
package oldsys

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// serverOverlay replaces internal/server/server.go: Start listens on
// $DIFFTEST_LISTEN when set. It is the only build-time change.
//
//go:embed overlay/server.go.txt
var serverOverlay []byte

// ErrDirtySource means the old worktree has changes, so a binary would not
// match its commit.
var ErrDirtySource = errors.New("oldsys: old source tree has uncommitted changes")

// Binaries are the built old programs.
type Binaries struct {
	SHA    string
	Server string
	Mochy  string
}

var buildMu sync.Mutex

// Build compiles cmd/server and cmd/mochy from src into cacheDir/bin/<sha>
// unless they are already there. The source tree is never written.
func Build(src, cacheDir string) (Binaries, error) {
	buildMu.Lock()
	defer buildMu.Unlock()
	sha, err := git(src, "rev-parse", "HEAD")
	if err != nil {
		return Binaries{}, err
	}
	dirty, err := git(src, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return Binaries{}, err
	}
	if dirty != "" {
		return Binaries{}, fmt.Errorf("%w: %s", ErrDirtySource, src)
	}
	dir := filepath.Join(cacheDir, "bin", sha)
	b := Binaries{SHA: sha, Server: filepath.Join(dir, "server"), Mochy: filepath.Join(dir, "mochy")}
	if exists(b.Server) && exists(b.Mochy) {
		return b, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Binaries{}, err
	}
	overlay, err := writeOverlay(src, dir)
	if err != nil {
		return Binaries{}, err
	}
	for _, t := range []struct{ pkg, out string }{{"./cmd/server", b.Server}, {"./cmd/mochy", b.Mochy}} {
		args := []string{"build", "-o", t.out + ".tmp"}
		if t.pkg == "./cmd/server" {
			args = append(args, "-overlay", overlay)
		}
		cmd := exec.Command("go", append(args, t.pkg)...)
		cmd.Dir = src
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=readonly")
		if out, err := cmd.CombinedOutput(); err != nil {
			return Binaries{}, fmt.Errorf("oldsys: build %s: %w\n%s", t.pkg, err, out)
		}
		if err := os.Rename(t.out+".tmp", t.out); err != nil {
			return Binaries{}, err
		}
	}
	return b, nil
}

func writeOverlay(src, dir string) (string, error) {
	replacement := filepath.Join(dir, "server.go")
	if err := os.WriteFile(replacement, serverOverlay, 0o644); err != nil {
		return "", err
	}
	abs, err := filepath.Abs(filepath.Join(src, "internal", "server", "server.go"))
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(map[string]map[string]string{"Replace": {abs: replacement}})
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "overlay.json")
	return path, os.WriteFile(path, raw, 0o644)
}

func git(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return "", fmt.Errorf("oldsys: git %v in %s: %w", args, dir, err)
	}
	return strings.TrimSpace(string(out)), nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Package uibuild builds the old frontend from a copy-on-write clone, so nothing
// the build writes lands in the original checkout, and proves the original
// did not change.
package uibuild

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// cloneArgs are cp's arguments to copy src into dir as copy-on-write
// clones: APFS clones on macOS (cp -c, BSD cp has no --reflink), reflinks
// on Linux, where GNU cp falls back to a plain copy on filesystems without
// them.
func cloneArgs(src, dir string) []string {
	if runtime.GOOS == "darwin" {
		return []string{"-Rc", src, dir}
	}
	return []string{"-R", "--reflink=auto", src, dir}
}

// ErrOriginalChanged: the original checkout's status or HEAD differs after
// the run.
var ErrOriginalChanged = errors.New("uibuild: original frontend checkout changed")

// skip are the top-level entries the build neither reads nor needs: git
// metadata, nested worktrees, and the original's own outputs.
var skip = map[string]bool{".git": true, ".worktrees": true, ".claude": true, "dist": true,
	"coverage": true, "playwright-report": true, "test-results": true}

// Snapshot is the original checkout's git state.
type Snapshot struct {
	Head   string `json:"head"`
	Status string `json:"status"` // git status --porcelain
}

// Take reads src's HEAD and porcelain status.
func Take(src string) (Snapshot, error) {
	head, err := git(src, "rev-parse", "HEAD")
	if err != nil {
		return Snapshot{}, err
	}
	status, err := git(src, "status", "--porcelain")
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Head: head, Status: status}, nil
}

// Same fails with ErrOriginalChanged when after differs from before.
func Same(before, after Snapshot) error {
	if before != after {
		return fmt.Errorf("%w: HEAD %s -> %s, status %q -> %q", ErrOriginalChanged,
			before.Head, after.Head, before.Status, after.Status)
	}
	return nil
}

// Clone replaces dst with a clone of src's entries, made writable: a
// read-only checkout's modes carry into the clone, and the build writes
// there and the next Clone removes it.
func Clone(ctx context.Context, src, dst string) error {
	if err := writable(dst); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if skip[e.Name()] {
			continue
		}
		cmd := exec.CommandContext(ctx, "cp", cloneArgs(filepath.Join(src, e.Name()), dst+"/")...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("uibuild: clone %s: %w\n%s", e.Name(), err, out)
		}
	}
	return writable(dst)
}

// writable adds the owner's write bit to everything under dir.
func writable(dir string) error {
	return filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return os.Chmod(p, info.Mode().Perm()|0o200)
	})
}

// Build installs the locked dependencies when the clone has none (a
// checkout without node_modules), runs the package's build script in dir
// with auth off and a same origin API base, and returns dir/dist. bun is
// the frontend's package manager.
func Build(ctx context.Context, dir, commit, logPath string) (string, error) {
	log, err := os.Create(logPath)
	if err != nil {
		return "", err
	}
	defer log.Close()
	steps := [][]string{{"bun", "run", "build"}}
	if _, err := os.Stat(filepath.Join(dir, "node_modules")); errors.Is(err, os.ErrNotExist) {
		steps = append([][]string{{"bun", "install", "--frozen-lockfile"}}, steps...)
	}
	for _, step := range steps {
		cmd := exec.CommandContext(ctx, step[0], step[1:]...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "VITE_ENABLE_AUTH=false", "VITE_API_BASE_URL=", "VITE_COMMIT_HASH="+commit)
		cmd.Stdout, cmd.Stderr = log, log
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("uibuild: %v: %w (log %s)", step[1:], err, logPath)
		}
	}
	dist := filepath.Join(dir, "dist")
	if _, err := os.Stat(filepath.Join(dist, "index.html")); err != nil {
		return "", fmt.Errorf("uibuild: build wrote no index.html: %w", err)
	}
	return dist, nil
}

func git(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return "", fmt.Errorf("uibuild: git %v in %s: %w", args, dir, err)
	}
	return strings.TrimRight(string(out), "\n"), nil
}

package load

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// errNoAnnouncement means the new server never printed its address.
var errNoAnnouncement = errors.New("load: new server printed no announcement")

// buildNew builds the mochy module's cmd/server from rev (a commit, HEAD for the one
// checked out) of the repository that holds mochyDir, not from its working
// tree: other work in progress must not change what is measured. The tree
// is exported with git archive into cache/src/<tree> and built there
// without -race; nothing in the repository is written. It returns the
// binary and the tree's object id; a tree already built is not built again.
func buildNew(mochyDir, cache, rev string) (string, string, error) {
	return buildNewAt(mochyDir, cache, rev, "server", "./cmd/server")
}

// buildNewClient builds the user-machine client from the same tree, for a
// workload that drives a paired computer.
func buildNewClient(mochyDir, cache, rev string) (string, string, error) {
	return buildNewAt(mochyDir, cache, rev, "mochy", "./cmd/mochy")
}

func buildNewAt(mochyDir, cache, rev, name, pkg string) (string, string, error) {
	sha, err := gitOut(mochyDir, "rev-parse", "--verify", "--quiet", rev+":./")
	if err != nil {
		return "", "", fmt.Errorf("load: no tree %s here (a shallow clone? fetch the history): %w", rev, err)
	}
	bin := filepath.Join(cache, "bin", "mochy-"+sha, name)
	if _, err := os.Stat(bin); err == nil {
		return bin, sha, nil
	}
	src := filepath.Join(cache, "src", sha)
	if _, err := os.Stat(filepath.Join(src, "go.mod")); err != nil {
		if err := exportTree(mochyDir, src, sha); err != nil {
			return "", "", err
		}
	}
	build := exec.Command("go", "build", "-o", bin+".tmp", pkg)
	build.Dir = src
	build.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=readonly")
	if out, err := build.CombinedOutput(); err != nil {
		return "", "", fmt.Errorf("load: build %s %s: %w\n%s", rev, pkg, err, out)
	}
	return bin, sha, os.Rename(bin+".tmp", bin)
}

// exportTree writes the commit tree sha of the repository holding mochyDir
// into src.
func exportTree(mochyDir, src, sha string) error {
	if err := os.RemoveAll(src); err != nil {
		return err
	}
	if err := os.MkdirAll(src, 0o755); err != nil {
		return err
	}
	// From a subdirectory, git archive would also filter by it.
	top, err := gitOut(mochyDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	archive := exec.Command("sh", "-c", `git -C "$1" archive "$2" | tar -x -C "$3"`, "sh", top, sha, src)
	if out, err := archive.CombinedOutput(); err != nil {
		return fmt.Errorf("load: export %s: %w\n%s", sha, err, out)
	}
	return nil
}

func gitOut(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return "", fmt.Errorf("load: git %v in %s: %w", args, dir, err)
	}
	return strings.TrimSpace(string(out)), nil
}

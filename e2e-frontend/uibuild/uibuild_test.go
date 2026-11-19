package uibuild

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestSame(t *testing.T) {
	a := Snapshot{Head: "h1", Status: ""}
	cases := []struct {
		after Snapshot
		err   error
	}{
		{a, nil},
		{Snapshot{Head: "h2"}, ErrOriginalChanged},
		{Snapshot{Head: "h1", Status: " M src/x.ts"}, ErrOriginalChanged},
	}
	for _, c := range cases {
		if err := Same(a, c.after); !errors.Is(err, c.err) {
			t.Errorf("Same(%+v, %+v) = %v, want %v", a, c.after, err, c.err)
		}
	}
}

// Clone copies the build's inputs, skips git metadata and the original's
// outputs, and leaves the source's git state as it was.
func TestCloneLeavesTheOriginal(t *testing.T) {
	src := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(src, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("package.json", "{}")
	write("src/main.ts", "x")
	write("node_modules/dep/index.js", "y")
	write("dist/old.js", "stale")
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.email=e@x", "-c", "user.name=e", "commit", "-qm", "c"}} {
		if out, err := exec.Command("git", append([]string{"-C", src}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	before, err := Take(src)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "ui")
	if err := Clone(context.Background(), src, dst); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"package.json", "src/main.ts", "node_modules/dep/index.js"} {
		if _, err := os.Stat(filepath.Join(dst, rel)); err != nil {
			t.Errorf("clone lacks %s", rel)
		}
	}
	for _, rel := range []string{".git", "dist"} {
		if _, err := os.Stat(filepath.Join(dst, rel)); err == nil {
			t.Errorf("clone has %s", rel)
		}
	}
	if err := os.WriteFile(filepath.Join(dst, "src/main.ts"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	after, err := Take(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := Same(before, after); err != nil {
		t.Error(err)
	}
}

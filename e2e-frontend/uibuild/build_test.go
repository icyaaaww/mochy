package uibuild

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A read-only checkout's modes carry into the clone; the clone must still
// be writable and replaceable by the next Clone.
func TestCloneOfAReadOnlyCheckout(t *testing.T) {
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "src", "App.vue"), []byte("x"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(src, "src"), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(src, "src"), 0o755) })
	dst := filepath.Join(t.TempDir(), "ui")
	for i := range 2 {
		if err := Clone(context.Background(), src, dst); err != nil {
			t.Fatalf("clone %d: %v", i+1, err)
		}
	}
	if err := os.WriteFile(filepath.Join(dst, "src", "App.vue"), []byte("built"), 0o644); err != nil {
		t.Errorf("clone not writable: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dst, "src", "new.ts"), []byte("y"), 0o644); err != nil {
		t.Errorf("clone's directory not writable: %v", err)
	}
	if st, err := os.Stat(filepath.Join(src, "src")); err != nil || st.Mode().Perm() != 0o555 {
		t.Errorf("original's mode changed: %v %v", st.Mode(), err)
	}
}

// fakeBun puts a bun on PATH that appends its arguments and the commit to
// log and writes dist/index.html on "run build".
func fakeBun(t *testing.T) (log string) {
	bin := t.TempDir()
	log = filepath.Join(bin, "calls")
	script := "#!/bin/sh\necho \"$* $VITE_COMMIT_HASH\" >> " + log + "\n" +
		"if [ \"$1\" = run ]; then mkdir -p dist && echo ok > dist/index.html; fi\n"
	if err := os.WriteFile(filepath.Join(bin, "bun"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

func TestBuildInstallsOnlyWithoutNodeModules(t *testing.T) {
	tests := []struct {
		name        string
		nodeModules bool
		calls       []string
	}{
		{"checkout without node_modules", false, []string{"install --frozen-lockfile 6b99cef8", "run build 6b99cef8"}},
		{"clone with node_modules", true, []string{"run build 6b99cef8"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			log := fakeBun(t)
			dir := t.TempDir()
			if tc.nodeModules {
				if err := os.Mkdir(filepath.Join(dir, "node_modules"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			dist, err := Build(context.Background(), dir, "6b99cef8", filepath.Join(t.TempDir(), "build.log"))
			if err != nil {
				t.Fatal(err)
			}
			if dist != filepath.Join(dir, "dist") {
				t.Errorf("dist %s", dist)
			}
			raw, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Split(strings.TrimSpace(string(raw)), "\n")
			if strings.Join(got, "|") != strings.Join(tc.calls, "|") {
				t.Errorf("bun calls %q, want %q", got, tc.calls)
			}
		})
	}
}

// A build that writes no index.html is an error, not an empty frontend.
func TestBuildWithoutIndex(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "bun"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(context.Background(), dir, "c", filepath.Join(t.TempDir(), "build.log")); err == nil {
		t.Fatal("Build succeeded without dist/index.html")
	}
}

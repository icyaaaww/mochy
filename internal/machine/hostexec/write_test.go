//go:build darwin || linux

package hostexec_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/machine/hostexec"
)

// After 910e189 cmd/mochy/ops_test.go TestWriteFiles_AppliesPartsInOrder:
// a new file in a new directory is created 0644; an overwrite truncates a
// longer file, keeps its mode and writes through links in place.
func TestWriteFileInPlace(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()
	write := func(p, data string) {
		t.Helper()
		h.ok(hostexec.OpFSWrite, hostexec.FSWriteReq{World: w, Path: p, Data: []byte(data)}, nil)
	}
	at := func(p string) string { return filepath.Join(root, p) }

	write("d/e/small", "s")
	if b, _ := os.ReadFile(at("d/e/small")); string(b) != "s" {
		t.Fatalf("new file = %q", b)
	}
	if fi, _ := os.Stat(at("d/e/small")); fi.Mode().Perm() != 0o644 {
		t.Fatalf("new file mode %o", fi.Mode().Perm())
	}
	write("big", "0123456789")
	_ = os.Chmod(at("big"), 0o755)
	write("big", "x")
	fi, _ := os.Stat(at("big"))
	if b, _ := os.ReadFile(at("big")); string(b) != "x" || fi.Mode().Perm() != 0o755 {
		t.Fatalf("overwrite = %q %o", b, fi.Mode().Perm())
	}

	_ = os.Symlink("big", at("sym"))
	_ = os.Link(at("big"), at("hard"))
	write("sym", "through")
	if li, _ := os.Lstat(at("sym")); li.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the write replaced the symlink")
	}
	for _, p := range []string{"big", "hard"} {
		if b, _ := os.ReadFile(at(p)); string(b) != "through" {
			t.Fatalf("%s = %q, want the write through the link", p, b)
		}
	}
	ents, _ := os.ReadDir(root)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".mochy-write") {
			t.Fatalf("a temp file %s was left in the directory", e.Name())
		}
	}
}

// A file the user can write in a directory they cannot write is written,
// as the old client did; a rename-based write cannot create its temp file.
func TestWriteFileInReadOnlyDir(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()
	dir := filepath.Join(root, "ro")
	_ = os.Mkdir(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "f"), []byte("old"), 0o644)
	_ = os.Chmod(dir, 0o555)
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	h.ok(hostexec.OpFSWrite, hostexec.FSWriteReq{World: w, Path: "ro/f", Data: []byte("new")}, nil)
	if b, _ := os.ReadFile(filepath.Join(dir, "f")); string(b) != "new" {
		t.Fatalf("f = %q", b)
	}
}

// An absolute path is used as given (910e189 ops.go:454-465): resolve
// answers it absolute, and file ops reach it.
func TestAbsolutePathOutsideRoot(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, _ := h.world()
	out := filepath.Join(t.TempDir(), "x", "f.txt")
	var res hostexec.ResolveRes
	h.ok(hostexec.OpFSResolve, hostexec.PathReq{World: w, Path: out}, &res)
	if res.Path != filepath.ToSlash(out) {
		t.Fatalf("resolve = %q, want %q", res.Path, out)
	}
	h.ok(hostexec.OpFSResolve, hostexec.PathReq{World: w, Path: "a/../b"}, &res)
	if res.Path != "b" {
		t.Fatalf("resolve a/../b = %q", res.Path)
	}
	h.ok(hostexec.OpFSWrite, hostexec.FSWriteReq{World: w, Path: out, Data: []byte("o")}, nil)
	if b, _ := os.ReadFile(out); string(b) != "o" {
		t.Fatalf("outside = %q", b)
	}
}

// An absolute path inside the root is still answered absolute, as the old
// client's abs did; only a relative path is taken against the root.
func TestResolveAbsolutePathInsideRoot(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()
	abs := filepath.Join(root, "note.txt")
	var res hostexec.ResolveRes
	h.ok(hostexec.OpFSResolve, hostexec.PathReq{World: w, Path: abs}, &res)
	if res.Path != filepath.ToSlash(abs) {
		t.Fatalf("resolve(%q) = %q, want %q", abs, res.Path, filepath.ToSlash(abs))
	}
	h.ok(hostexec.OpFSResolve, hostexec.PathReq{World: w, Path: "a/../b"}, &res)
	if res.Path != "b" {
		t.Fatalf("resolve a/../b = %q, want b", res.Path)
	}
}

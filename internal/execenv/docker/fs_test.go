package docker

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/mochyai/mochy/internal/execenv"
)

func TestParseDirEntrySymlinkMode(t *testing.T) {
	link, err := parseDirEntry("a1ff 1 1700000000 loop")
	if err != nil {
		t.Fatalf("parseDirEntry: %v", err)
	}
	if link.Name != "loop" || link.IsDir || link.Mode.IsDir() || link.Mode&fs.ModeSymlink == 0 {
		t.Fatalf("symlink entry = %+v (mode %v), want ModeSymlink with IsDir=false", link, link.Mode)
	}
	dir, err := parseDirEntry("41ed 4096 1700000000 sub")
	if err != nil {
		t.Fatalf("parseDirEntry: %v", err)
	}
	if !dir.IsDir || !dir.Mode.IsDir() || dir.Mode&fs.ModeSymlink != 0 {
		t.Fatalf("dir entry = %+v (mode %v), want directory", dir, dir.Mode)
	}
}

func TestReadDirScriptKeepsSymlinks(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("readDirScript targets Linux container coreutils/busybox stat -c")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{
		"symfile":  "a.txt",
		"symdir":   "sub",
		"loop":     ".",
		"dangling": "no-such-target",
	} {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	out, err := exec.Command("sh", "-c", readDirScript, "sh", root).Output()
	if err != nil {
		t.Fatalf("readDirScript: %v", err)
	}
	got := map[string]execenv.Info{}
	for rec := range bytes.SplitSeq(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		info, err := parseDirEntry(string(rec))
		if err != nil {
			t.Fatalf("parseDirEntry(%q): %v", rec, err)
		}
		got[info.Name] = info
	}
	if len(got) != 6 {
		t.Fatalf("entries = %+v, want 6", got)
	}
	if a := got["a.txt"]; a.IsDir || !a.Mode.IsRegular() || a.Size != 5 {
		t.Fatalf("a.txt = %+v", a)
	}
	if sub := got["sub"]; !sub.IsDir || !sub.Mode.IsDir() {
		t.Fatalf("sub = %+v", sub)
	}
	for _, name := range []string{"symfile", "symdir", "loop", "dangling"} {
		e, ok := got[name]
		if !ok {
			t.Fatalf("missing %s in %+v", name, got)
		}
		if e.IsDir || e.Mode.IsDir() || e.Mode&fs.ModeSymlink == 0 {
			t.Fatalf("%s = %+v (mode %v), want ModeSymlink with IsDir=false", name, e, e.Mode)
		}
	}
}

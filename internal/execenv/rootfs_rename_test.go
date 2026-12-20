package execenv_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/mochyai/mochy/internal/execenv"
)

func TestRootFSRename(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	rfs, err := execenv.NewRootFS(dir)
	if err != nil {
		t.Fatal(err)
	}

	src, err := rfs.Resolve(ctx, "a/src.txt")
	if err != nil {
		t.Fatal(err)
	}
	v1, err := rfs.Write(ctx, src, []byte("hello"), execenv.CreateIfAbsent())
	if err != nil {
		t.Fatal(err)
	}

	dst, err := rfs.Resolve(ctx, "b/c/dst.txt")
	if err != nil {
		t.Fatal(err)
	}

	// Stale srcGuard fails without creating dst parents.
	if err := rfs.Rename(ctx, src, dst, execenv.IfVersion("bad"), execenv.CreateIfAbsent()); !errors.Is(err, execenv.ErrVersionConflict) {
		t.Fatalf("stale srcGuard err = %v, want ErrVersionConflict", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "b")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("dst parent should not exist after failed guard: %v", err)
	}

	// CommitAround hook runs around publish.
	var hooked bool
	hctx := execenv.WithCommitCheck(ctx, func(_ context.Context, publish func() error) error {
		hooked = true
		return publish()
	})
	if err := rfs.Rename(hctx, src, dst, execenv.IfVersion(v1), execenv.CreateIfAbsent()); err != nil {
		t.Fatalf("Rename guarded: %v", err)
	}
	if !hooked {
		t.Fatal("CommitAround hook did not run")
	}
	if _, err := rfs.Stat(ctx, src); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("src still exists: %v", err)
	}
	got, vDst, err := execenv.ReadFile(ctx, rfs, dst, 1024)
	if err != nil || string(got) != "hello" {
		t.Fatalf("ReadFile dst = %q, %v", got, err)
	}

	// CreateIfAbsent refuses existing dst; matching dstGuard overwrites.
	other, _ := rfs.Resolve(ctx, "other.txt")
	vOther, err := rfs.Write(ctx, other, []byte("world"), execenv.CreateIfAbsent())
	if err != nil {
		t.Fatal(err)
	}
	if err := rfs.Rename(ctx, other, dst, execenv.IfVersion(vOther), execenv.CreateIfAbsent()); !errors.Is(err, execenv.ErrVersionConflict) {
		t.Fatalf("CreateIfAbsent over existing dst = %v, want ErrVersionConflict", err)
	}
	if err := rfs.Rename(ctx, other, dst, execenv.IfVersion(vOther), execenv.IfVersion("stale")); !errors.Is(err, execenv.ErrVersionConflict) {
		t.Fatalf("stale dstGuard = %v, want ErrVersionConflict", err)
	}
	if err := rfs.Rename(ctx, other, dst, execenv.IfVersion(vOther), execenv.IfVersion(vDst)); err != nil {
		t.Fatalf("matching dstGuard overwrite: %v", err)
	}
	got, _, err = execenv.ReadFile(ctx, rfs, dst, 1024)
	if err != nil || string(got) != "world" {
		t.Fatalf("dst after overwrite = %q, %v", got, err)
	}

	// Directory rename & refusal of dir with non-Any srcGuard.
	d1, _ := rfs.Resolve(ctx, "b")
	d2, _ := rfs.Resolve(ctx, "moved_b")
	if err := rfs.Rename(ctx, d1, d2, execenv.IfVersion("v"), execenv.CreateIfAbsent()); !errors.Is(err, execenv.ErrVersionConflict) {
		t.Fatalf("dir with version guard = %v, want ErrVersionConflict", err)
	}
	if err := rfs.Rename(ctx, d1, d2, execenv.Any(), execenv.CreateIfAbsent()); err != nil {
		t.Fatalf("dir rename: %v", err)
	}
	movedFile, _ := rfs.Resolve(ctx, "moved_b/c/dst.txt")
	got, _, err = execenv.ReadFile(ctx, rfs, movedFile, 1024)
	if err != nil || string(got) != "world" {
		t.Fatalf("moved dir child = %q, %v", got, err)
	}

	// Symlink source is refused with ErrOutsideRoot.
	linkPath := filepath.Join(dir, "sym.txt")
	if err := os.Symlink(filepath.Join(dir, "moved_b/c/dst.txt"), linkPath); err != nil {
		t.Fatal(err)
	}
	symTarget, _ := rfs.Resolve(ctx, "sym.txt")
	outTarget, _ := rfs.Resolve(ctx, "sym_out.txt")
	if err := rfs.Rename(ctx, symTarget, outTarget, execenv.Any(), execenv.CreateIfAbsent()); !errors.Is(err, execenv.ErrOutsideRoot) {
		t.Fatalf("symlink rename = %v, want ErrOutsideRoot", err)
	}

	// Root cannot be renamed.
	rootTarget, _ := rfs.Resolve(ctx, ".")
	if err := rfs.Rename(ctx, rootTarget, outTarget, execenv.Any(), execenv.Any()); !errors.Is(err, execenv.ErrOutsideRoot) {
		t.Fatalf("root rename = %v, want ErrOutsideRoot", err)
	}
}

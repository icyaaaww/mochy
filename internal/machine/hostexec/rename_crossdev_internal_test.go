//go:build darwin || linux || windows

package hostexec

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestRenameCrossDeviceAtomicityAndNonClobberRestore(t *testing.T) {
	t.Run("happy path moves file and removes source", func(t *testing.T) {
		dir := t.TempDir()
		src := filepath.Join(dir, "src.txt")
		dst := filepath.Join(dir, "dst.txt")
		if err := os.WriteFile(src, []byte("hello"), 0o640); err != nil {
			t.Fatal(err)
		}
		ver := versionOf([]byte("hello"))
		if err := renameCrossDevice(context.Background(), src, "src.txt", dst, Guard{Kind: GuardVersion, Version: ver}, true); err != nil {
			t.Fatalf("renameCrossDevice: %v", err)
		}
		if _, err := os.Stat(src); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("src still exists: %v", err)
		}
		got, err := os.ReadFile(dst)
		if err != nil || string(got) != "hello" {
			t.Fatalf("dst = %q, err=%v", got, err)
		}
	})

	t.Run("srcGuard mismatch restores source without clobbering", func(t *testing.T) {
		dir := t.TempDir()
		src := filepath.Join(dir, "src.txt")
		dst := filepath.Join(dir, "dst.txt")
		if err := os.WriteFile(src, []byte("updated-by-user"), 0o644); err != nil {
			t.Fatal(err)
		}
		staleVer := versionOf([]byte("old-content"))
		err := renameCrossDevice(context.Background(), src, "src.txt", dst, Guard{Kind: GuardVersion, Version: staleVer}, true)
		if err == nil {
			t.Fatal("expected guard conflict error, got nil")
		}
		got, rerr := os.ReadFile(src)
		if rerr != nil || string(got) != "updated-by-user" {
			t.Fatalf("src after guard conflict = %q, err=%v", got, rerr)
		}
		if _, serr := os.Stat(dst); !errors.Is(serr, fs.ErrNotExist) {
			t.Fatalf("dst should not exist after guard conflict: %v", serr)
		}
	})

	t.Run("noClobber destination conflict restores source intact", func(t *testing.T) {
		dir := t.TempDir()
		src := filepath.Join(dir, "src.txt")
		dst := filepath.Join(dir, "dst.txt")
		if err := os.WriteFile(src, []byte("from-src"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, []byte("existing-dst"), 0o644); err != nil {
			t.Fatal(err)
		}
		err := renameCrossDevice(context.Background(), src, "src.txt", dst, Guard{Kind: GuardAny}, true)
		if err == nil {
			t.Fatal("expected conflict error when dst exists with noClobber")
		}
		gotSrc, rerr := os.ReadFile(src)
		if rerr != nil || string(gotSrc) != "from-src" {
			t.Fatalf("src not restored = %q, err=%v", gotSrc, rerr)
		}
		gotDst, derr := os.ReadFile(dst)
		if derr != nil || string(gotDst) != "existing-dst" {
			t.Fatalf("dst clobbered = %q, err=%v", gotDst, derr)
		}
	})

	t.Run("canceled copy restores source when absent", func(t *testing.T) {
		dir := t.TempDir()
		src := filepath.Join(dir, "src.txt")
		dst := filepath.Join(dir, "dst.txt")
		if err := os.WriteFile(src, []byte("keep-me"), 0o644); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		err := renameCrossDevice(ctx, src, "src.txt", dst, Guard{Kind: GuardAny}, false)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		gotSrc, rerr := os.ReadFile(src)
		if rerr != nil || string(gotSrc) != "keep-me" {
			t.Fatalf("src not restored on cancel = %q, err=%v", gotSrc, rerr)
		}
	})
}

//go:build darwin || linux

package fake

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/execenv"
)

func openTestWorld(t *testing.T) (execenv.World, string) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "world")
	b := NewBackend(filepath.Join(dir, "owned"))
	p := b.New()
	ref, err := p.Ensure(t.Context(), "w-fs-test", execenv.Spec{
		Owner: "owner-1",
		Root:  root,
	})
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	w, err := p.Open(t.Context(), ref)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	return w, realRoot
}

func TestTieredVersionBoundaryAndGuards(t *testing.T) {
	ctx := t.Context()
	w, root := openTestWorld(t)
	fsys := w.FS()

	tg, err := fsys.Resolve(ctx, "edge.bin")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	// Exact ceiling (256 KiB): SHA-256 content version, consistent across
	// Write -> Stat -> Read, and detects same-size overwrite with preserved mtime.
	smallA := bytes.Repeat([]byte("A"), contentHashMax)
	smallB := bytes.Repeat([]byte("B"), contentHashMax)
	wantSmallA := versionOf(smallA)
	wantSmallB := versionOf(smallB)

	vA, err := fsys.Write(ctx, tg, smallA, execenv.CreateIfAbsent())
	if err != nil {
		t.Fatalf("Write(256KiB): %v", err)
	}
	if vA != wantSmallA {
		t.Fatalf("Write(256KiB) version = %q, want SHA-256 %q", vA, wantSmallA)
	}
	st, err := fsys.Stat(ctx, tg)
	if err != nil {
		t.Fatalf("Stat(256KiB): %v", err)
	}
	if st.Version != wantSmallA {
		t.Fatalf("Stat(256KiB) version = %q, want %q", st.Version, wantSmallA)
	}
	head, rv, err := fsys.Read(ctx, tg, 0, 16)
	if err != nil {
		t.Fatalf("Read(256KiB): %v", err)
	}
	if rv != wantSmallA || string(head) != "AAAAAAAAAAAAAAAA" {
		t.Fatalf("Read(256KiB) = (%q, %q), want version %q", head, rv, wantSmallA)
	}

	edgePath := filepath.Join(root, "edge.bin")
	fi, err := os.Stat(edgePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(edgePath, smallB, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(edgePath, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	st, err = fsys.Stat(ctx, tg)
	if err != nil {
		t.Fatalf("Stat(256KiB overwritten): %v", err)
	}
	if st.Version != wantSmallB || st.Version == wantSmallA {
		t.Fatalf("Stat(256KiB preserved mtime) version = %q, want %q", st.Version, wantSmallB)
	}

	// Crossing upward above ceiling (> 256 KiB, 300 KiB): Write -> Stat ->
	// current -> chunked Read all agree on the same "m:..." metadata version.
	large := make([]byte, 300<<10)
	rand.NewChaCha8([32]byte{11, 12, 13}).Read(large)
	vLarge, err := fsys.Write(ctx, tg, large, execenv.IfVersion(wantSmallB))
	if err != nil {
		t.Fatalf("Write(300KiB): %v", err)
	}
	if !strings.HasPrefix(string(vLarge), "m:") {
		t.Fatalf("Write(300KiB) version = %q, want m:...", vLarge)
	}
	st, err = fsys.Stat(ctx, tg)
	if err != nil {
		t.Fatalf("Stat(300KiB): %v", err)
	}
	if st.Version != vLarge {
		t.Fatalf("Stat(300KiB) version = %q, want Write version %q", st.Version, vLarge)
	}
	cur, exists, err := current(edgePath)
	if err != nil || !exists || cur != vLarge {
		t.Fatalf("current(300KiB) = (%q, %v, %v), want (%q, true, nil)", cur, exists, err, vLarge)
	}

	var got []byte
	for off := int64(0); ; {
		chunk, cv, err := fsys.Read(ctx, tg, off, 64<<10)
		if err != nil {
			t.Fatalf("Read(300KiB, off=%d): %v", off, err)
		}
		if cv != vLarge {
			t.Fatalf("Read(300KiB, off=%d) version = %q, want %q", off, cv, vLarge)
		}
		if len(chunk) == 0 {
			break
		}
		got = append(got, chunk...)
		off += int64(len(chunk))
	}
	if !bytes.Equal(got, large) {
		t.Fatalf("reassembled 300KiB = %d bytes, differs from written data", len(got))
	}

	// Stale SHA-256 guard is rejected on both Write and Remove.
	if _, err := fsys.Write(ctx, tg, []byte("tiny"), execenv.IfVersion(wantSmallB)); !errors.Is(err, execenv.ErrVersionConflict) {
		t.Fatalf("Write(stale SHA-256) err = %v, want ErrVersionConflict", err)
	}
	if err := fsys.Remove(ctx, tg, execenv.IfVersion(wantSmallB)); !errors.Is(err, execenv.ErrVersionConflict) {
		t.Fatalf("Remove(stale SHA-256) err = %v, want ErrVersionConflict", err)
	}

	// External modification of the large file invalidates vLarge.
	fiLarge, err := os.Stat(edgePath)
	if err != nil {
		t.Fatal(err)
	}
	large2 := append(bytes.Clone(large), '!')
	if err := os.WriteFile(edgePath, large2, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(edgePath, fiLarge.ModTime(), fiLarge.ModTime()); err != nil {
		t.Fatal(err)
	}
	if _, err := fsys.Write(ctx, tg, []byte("tiny"), execenv.IfVersion(vLarge)); !errors.Is(err, execenv.ErrVersionConflict) {
		t.Fatalf("Write(stale m:) after external change err = %v, want ErrVersionConflict", err)
	}

	// Current metadata version allows guarded Write (shrinking back to SHA-256)
	// and guarded Remove on a large file.
	st2, err := fsys.Stat(ctx, tg)
	if err != nil {
		t.Fatalf("Stat(300KiB+1): %v", err)
	}
	if st2.Version == vLarge || !strings.HasPrefix(string(st2.Version), "m:") {
		t.Fatalf("Stat after external change = %q, want new m:...", st2.Version)
	}
	vTiny, err := fsys.Write(ctx, tg, []byte("tiny"), execenv.IfVersion(st2.Version))
	if err != nil {
		t.Fatalf("Write(shrink) with current m: version: %v", err)
	}
	if vTiny != versionOf([]byte("tiny")) {
		t.Fatalf("shrunk file version = %q, want SHA-256 %q", vTiny, versionOf([]byte("tiny")))
	}

	vLargeAgain, err := fsys.Write(ctx, tg, large, execenv.IfVersion(vTiny))
	if err != nil {
		t.Fatalf("Write(large again): %v", err)
	}
	if err := fsys.Remove(ctx, tg, execenv.IfVersion(vLargeAgain)); err != nil {
		t.Fatalf("Remove(large) with current m: version: %v", err)
	}
}

func TestLargeFileStatNoOpenAndSeekRead(t *testing.T) {
	ctx := t.Context()
	w, root := openTestWorld(t)
	fsys := w.FS()

	// 100 MiB sparse file with a marker near 99 MiB so Stat is O(1) and Read
	// seeks directly to the marker without scanning the whole file.
	const sparseSize = 100 << 20
	const markerOff = 99 << 20
	const marker = "MARKER-AT-99M"
	sparsePath := filepath.Join(root, "sparse.bin")
	f, err := os.Create(sparsePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(sparseSize); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte(marker), markerOff); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	tg, err := fsys.Resolve(ctx, "sparse.bin")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	st, err := fsys.Stat(ctx, tg)
	if err != nil {
		t.Fatalf("Stat(sparse): %v", err)
	}
	if st.Size != sparseSize || !strings.HasPrefix(string(st.Version), "m:") {
		t.Fatalf("Stat(sparse) = %+v, want size %d and m:... version", st, sparseSize)
	}

	// Requesting more than readChunk is clamped to readChunk.
	chunk, cv, err := fsys.Read(ctx, tg, markerOff, readChunk*2)
	if err != nil {
		t.Fatalf("Read(sparse): %v", err)
	}
	if int64(len(chunk)) != readChunk || cv != st.Version {
		t.Fatalf("Read(sparse) = (%d bytes, %q), want (%d, %q)", len(chunk), cv, readChunk, st.Version)
	}
	if string(chunk[:len(marker)]) != marker {
		t.Fatalf("Read(sparse) prefix = %q, want %q", chunk[:len(marker)], marker)
	}

	for _, off := range []int64{sparseSize, sparseSize + 4096} {
		eof, ev, err := fsys.Read(ctx, tg, off, 1024)
		if err != nil {
			t.Fatalf("Read(off=%d): %v", off, err)
		}
		if len(eof) != 0 || ev != st.Version {
			t.Fatalf("Read(off=%d) = (%d bytes, %q), want (0, %q)", off, len(eof), ev, st.Version)
		}
	}

	// Prove Stat(large) does not open the file: an unreadable (0000) file over
	// contentHashMax still stats cleanly with its metadata version.
	if os.Geteuid() != 0 {
		noRead := filepath.Join(root, "noread.bin")
		if err := os.WriteFile(noRead, bytes.Repeat([]byte("x"), contentHashMax+1), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(noRead, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(noRead, 0o644) })

		nrtg, err := fsys.Resolve(ctx, "noread.bin")
		if err != nil {
			t.Fatalf("Resolve(noread): %v", err)
		}
		nr, err := fsys.Stat(ctx, nrtg)
		if err != nil {
			t.Fatalf("Stat(0000 large): %v", err)
		}
		if nr.Size != contentHashMax+1 || !strings.HasPrefix(string(nr.Version), "m:") {
			t.Fatalf("Stat(0000 large) = %+v, want m:... version without opening file", nr)
		}
	}
}

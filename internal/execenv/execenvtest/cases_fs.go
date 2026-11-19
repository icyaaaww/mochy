package execenvtest

import (
	"bytes"
	"errors"
	"io/fs"
	"math/rand/v2"
	"testing"

	"github.com/mochyai/mochy/internal/execenv"
)

var fsCases = []testCase{
	{"FSRoundTripInPlace", testFSRoundTripInPlace},
	{"FSGuards", testFSGuards},
	{"FSBoundedRead", testFSBoundedRead},
	{"FSMissingFile", testFSMissingFile},
	{"FSReadDirKeepsSymlinks", testFSReadDirKeepsSymlinks},
}

func testFSRoundTripInPlace(t *testing.T, s Subject) {
	ctx := testCtx(t)
	w := ensure(t, s).w
	writeFile(t, w, "dir/f.txt", "first")
	if out, e := run(t, w, "chmod 640 dir/f.txt"); e.Code != 0 {
		t.Fatalf("chmod: %q %+v", out, e)
	}
	tg, err := w.FS().Resolve(ctx, "dir/f.txt")
	must(t, "Resolve", err)
	if tg.DisplayPath != "dir/f.txt" {
		t.Fatalf("DisplayPath = %q, want dir/f.txt", tg.DisplayPath)
	}
	v, err := w.FS().Write(ctx, tg, []byte("second"), execenv.Any())
	must(t, "Write", err)
	b, rv, err := w.FS().Read(ctx, tg, 0, 100)
	must(t, "Read", err)
	if string(b) != "second" || rv != v {
		t.Fatalf("Read = %q %q, want second %q", b, rv, v)
	}
	info, err := w.FS().Stat(ctx, tg)
	must(t, "Stat", err)
	t.Logf("Stat: %+v", info)
	s.NotApplicable.Has(t, "FileModes", info.Mode.Perm() == 0o640)
	if info.Size != 6 || info.Version != v {
		t.Fatalf("Stat = %+v, want size 6, version %q", info, v)
	}
	dtg, err := w.FS().Resolve(ctx, "dir")
	must(t, "Resolve dir", err)
	din, err := w.FS().Stat(ctx, dtg)
	must(t, "Stat dir", err)
	if !din.IsDir || info.IsDir {
		t.Fatalf("IsDir: dir %v, file %v, want true, false", din.IsDir, info.IsDir)
	}
}

func testFSGuards(t *testing.T, s Subject) {
	ctx := testCtx(t)
	w := ensure(t, s).w
	tg, err := w.FS().Resolve(ctx, "g.txt")
	must(t, "Resolve", err)
	v1, err := w.FS().Write(ctx, tg, []byte("one"), execenv.CreateIfAbsent())
	must(t, "CreateIfAbsent on a missing file", err)
	_, err = w.FS().Write(ctx, tg, []byte("x"), execenv.CreateIfAbsent())
	wantErr(t, "CreateIfAbsent on an existing file", err, execenv.ErrVersionConflict)
	v2, err := w.FS().Write(ctx, tg, []byte("two"), execenv.IfVersion(v1))
	must(t, "IfVersion current", err)
	_, err = w.FS().Write(ctx, tg, []byte("x"), execenv.IfVersion(v1))
	wantErr(t, "IfVersion stale", err, execenv.ErrVersionConflict)
	if out, e := run(t, w, "printf external > g.txt"); e.Code != 0 {
		t.Fatalf("external write: %q %+v", out, e)
	}
	_, err = w.FS().Write(ctx, tg, []byte("x"), execenv.IfVersion(v2))
	wantErr(t, "IfVersion after an external change", err, execenv.ErrVersionConflict)
	v3, err := w.FS().Write(ctx, tg, []byte("three"), execenv.Any())
	must(t, "Any", err)
	err = w.FS().Remove(ctx, tg, execenv.IfVersion(v2))
	wantErr(t, "Remove with a stale version", err, execenv.ErrVersionConflict)
	must(t, "Remove current", w.FS().Remove(ctx, tg, execenv.IfVersion(v3)))
	if _, ok := readFile(t, w, "g.txt"); ok {
		t.Fatal("file present after Remove")
	}
	_, err = w.FS().Write(ctx, tg, []byte("x"), execenv.IfVersion(v3))
	wantErr(t, "IfVersion on a removed file", err, execenv.ErrVersionConflict)
}

func testFSBoundedRead(t *testing.T, s Subject) {
	w := ensure(t, s).w
	data := make([]byte, 300<<10)
	r := rand.NewChaCha8([32]byte{1})
	r.Read(data)
	tg, err := w.FS().Resolve(testCtx(t), "big.bin")
	must(t, "Resolve", err)
	v, err := w.FS().Write(testCtx(t), tg, data, execenv.Any())
	must(t, "Write", err)
	var got []byte
	for off := int64(0); off < int64(len(data)); {
		b, bv, err := w.FS().Read(testCtx(t), tg, off, 7777)
		must(t, "Read", err)
		if len(b) == 0 || len(b) > 7777 || bv != v {
			t.Fatalf("Read at %d: %d bytes, version %q (want %q)", off, len(b), bv, v)
		}
		got = append(got, b...)
		off += int64(len(b))
	}
	if !bytes.Equal(got, data) {
		t.Fatal("concatenated reads differ from the file")
	}
	b, _, err := w.FS().Read(testCtx(t), tg, int64(len(data)), 10)
	must(t, "Read at the end", err)
	if len(b) != 0 {
		t.Fatalf("Read at the end returned %d bytes", len(b))
	}
}

// A missing file is fs.ErrNotExist, never ErrNotFound (that is the world).
func testFSMissingFile(t *testing.T, s Subject) {
	ctx := testCtx(t)
	w := ensure(t, s).w
	tg, err := w.FS().Resolve(ctx, "absent/x.txt")
	must(t, "Resolve a missing path", err)
	_, err = w.FS().Stat(ctx, tg)
	wantErr(t, "Stat", err, fs.ErrNotExist)
	_, _, err = w.FS().Read(ctx, tg, 0, 10)
	wantErr(t, "Read", err, fs.ErrNotExist)
	if errors.Is(err, execenv.ErrNotFound) {
		t.Fatalf("Read of a missing file matches ErrNotFound: %v", err)
	}
	writeFile(t, w, "d/a.txt", "a")
	writeFile(t, w, "d/b.txt", "bb")
	dir, err := w.FS().Resolve(ctx, "d")
	must(t, "Resolve dir", err)
	ents, err := w.FS().ReadDir(ctx, dir)
	must(t, "ReadDir", err)
	if len(ents) != 2 || ents[0].Name != "a.txt" || ents[1].Name != "b.txt" || ents[1].Size != 2 {
		t.Fatalf("ReadDir = %+v, want a.txt and b.txt (2 bytes)", ents)
	}
}

// ReadDir reports symbolic links as links (ModeSymlink, IsDir false),
// dangling links included, rather than resolving their targets.
func testFSReadDirKeepsSymlinks(t *testing.T, s Subject) {
	ctx := testCtx(t)
	w := ensure(t, s).w
	writeFile(t, w, "d/a.txt", "hello")
	writeFile(t, w, "d/sub/b.txt", "sub")
	if out, e := run(t, w, "ln -s a.txt d/symfile"); e.Code != 0 {
		t.Fatalf("make file link: %q %+v", out, e)
	}
	out, _ := run(t, w, "test -L d/symfile && echo link")
	s.NotApplicable.Need(t, "Symlinks", out == "link\n")
	if out, e := run(t, w, "ln -s sub d/symdir && ln -s . d/loop && ln -s missing d/dangling"); e.Code != 0 {
		t.Fatalf("make links: %q %+v", out, e)
	}
	dir, err := w.FS().Resolve(ctx, "d")
	must(t, "Resolve d", err)
	ents, err := w.FS().ReadDir(ctx, dir)
	must(t, "ReadDir d", err)
	byName := make(map[string]execenv.Info, len(ents))
	for _, e := range ents {
		byName[e.Name] = e
	}
	if len(byName) != 6 {
		t.Fatalf("ReadDir = %+v, want 6 entries", ents)
	}
	if a := byName["a.txt"]; a.IsDir || !a.Mode.IsRegular() || a.Mode&fs.ModeSymlink != 0 || a.Size != 5 {
		t.Fatalf("a.txt = %+v, want regular file of 5 bytes", a)
	}
	if sub := byName["sub"]; !sub.IsDir || !sub.Mode.IsDir() || sub.Mode&fs.ModeSymlink != 0 {
		t.Fatalf("sub = %+v, want directory", sub)
	}
	for _, name := range []string{"symfile", "symdir", "loop", "dangling"} {
		e, ok := byName[name]
		if !ok {
			t.Fatalf("ReadDir missing %q: %+v", name, ents)
		}
		if e.IsDir || e.Mode.IsDir() || e.Mode&fs.ModeSymlink == 0 {
			t.Fatalf("%s = %+v (mode %v), want symlink with IsDir=false", name, e, e.Mode)
		}
	}
}

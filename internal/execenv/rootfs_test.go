package execenv_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/execenv"
)

func TestRootWorldCapabilitiesAndUnsupportedProcess(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "memories")
	w, err := execenv.NewRootWorld(dir)
	if err != nil {
		t.Fatal(err)
	}
	if caps := w.Capabilities(); !caps.FS || caps.Process {
		t.Fatalf("Capabilities = %+v, want FS=true Process=false", caps)
	}
	if w.Ref() != (execenv.Ref{}) {
		t.Fatalf("Ref = %+v, want zero", w.Ref())
	}
	if err := w.Process().Start(t.Context(), "k1", execenv.Cmd{Argv: []string{"echo"}}); !errors.Is(err, execenv.ErrUnsupported) {
		t.Fatalf("Process.Start err = %v, want ErrUnsupported", err)
	}
}

func TestRootFSRoundTripGuardsAndReadDir(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	rootDir := filepath.Join(t.TempDir(), "memroot")
	fsys, err := execenv.NewRootFS(rootDir)
	if err != nil {
		t.Fatal(err)
	}

	tg, err := fsys.Resolve(ctx, "global/summary.md")
	if err != nil {
		t.Fatal(err)
	}
	if tg.DisplayPath != "global/summary.md" {
		t.Fatalf("DisplayPath = %q", tg.DisplayPath)
	}

	// Missing root returns fs.ErrNotExist for Stat/Read and ErrVersionConflict for IfVersion Write.
	if _, err := fsys.Stat(ctx, tg); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Stat missing err = %v, want ErrNotExist", err)
	}
	if _, err := fsys.Write(ctx, tg, []byte("x"), execenv.IfVersion("v0")); !errors.Is(err, execenv.ErrVersionConflict) {
		t.Fatalf("Write IfVersion missing err = %v, want ErrVersionConflict", err)
	}

	// CreateIfAbsent creates root and parent directories atomically.
	v1, err := fsys.Write(ctx, tg, []byte("hello"), execenv.CreateIfAbsent())
	if err != nil {
		t.Fatalf("CreateIfAbsent: %v", err)
	}
	if _, err := fsys.Write(ctx, tg, []byte("dup"), execenv.CreateIfAbsent()); !errors.Is(err, execenv.ErrVersionConflict) {
		t.Fatalf("second CreateIfAbsent err = %v, want ErrVersionConflict", err)
	}

	// Read and Stat match written version.
	got, rv, err := execenv.ReadFile(ctx, fsys, tg, 1024)
	if err != nil || string(got) != "hello" || rv != v1 {
		t.Fatalf("ReadFile = (%q, %q, %v), want (hello, %q, nil)", got, rv, err, v1)
	}
	st, err := fsys.Stat(ctx, tg)
	if err != nil || st.Size != 5 || st.Version != v1 || st.IsDir {
		t.Fatalf("Stat = %+v, err=%v", st, err)
	}

	// IfVersion updates on match and fails on stale token.
	v2, err := fsys.Write(ctx, tg, []byte("updated"), execenv.IfVersion(v1))
	if err != nil {
		t.Fatalf("IfVersion current: %v", err)
	}
	if _, err := fsys.Write(ctx, tg, []byte("stale"), execenv.IfVersion(v1)); !errors.Is(err, execenv.ErrVersionConflict) {
		t.Fatalf("IfVersion stale err = %v, want ErrVersionConflict", err)
	}

	// Absolute path inside root resolves cleanly.
	absTg, err := fsys.Resolve(ctx, filepath.Join(rootDir, "global", "summary.md"))
	if err != nil {
		t.Fatalf("Resolve abs inside root: %v", err)
	}
	if absTg.DisplayPath != "global/summary.md" {
		t.Fatalf("abs DisplayPath = %q", absTg.DisplayPath)
	}

	// ReadDir lists sorted entries and preserves symlinks as ModeSymlink.
	if err := os.Symlink("summary.md", filepath.Join(rootDir, "global", "alias.md")); err != nil {
		t.Fatal(err)
	}
	dirTg, err := fsys.Resolve(ctx, "global")
	if err != nil {
		t.Fatal(err)
	}
	ents, err := fsys.ReadDir(ctx, dirTg)
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 2 || ents[0].Name != "alias.md" || ents[0].Mode&fs.ModeSymlink == 0 || ents[0].IsDir || ents[1].Name != "summary.md" {
		t.Fatalf("ReadDir = %+v", ents)
	}

	// Remove with stale version fails; Remove with current version deletes.
	if err := fsys.Remove(ctx, tg, execenv.IfVersion(v1)); !errors.Is(err, execenv.ErrVersionConflict) {
		t.Fatalf("Remove stale err = %v, want ErrVersionConflict", err)
	}
	if err := fsys.Remove(ctx, tg, execenv.IfVersion(v2)); err != nil {
		t.Fatalf("Remove current: %v", err)
	}
	if _, err := fsys.Stat(ctx, tg); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Stat after Remove err = %v, want ErrNotExist", err)
	}
}

func TestRootFSContainmentRejectsTraversalAndSymlinkEscapes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	base := t.TempDir()
	rootDir := filepath.Join(base, "memories")
	outsideDir := filepath.Join(base, "outside")
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(secret, []byte("top-secret"), 0o644); err != nil {
		t.Fatal(err)
	}

	fsys, err := execenv.NewRootFS(rootDir)
	if err != nil {
		t.Fatal(err)
	}

	// Lexical traversal and absolute paths outside root are rejected.
	for _, bad := range []string{
		"../outside/secret.txt",
		"sub/../../outside/secret.txt",
		secret,
		filepath.Join(base, "memories-other", "file.md"),
		"bad\x00name.md",
	} {
		if _, err := fsys.Resolve(ctx, bad); !errors.Is(err, execenv.ErrOutsideRoot) {
			t.Errorf("Resolve(%q) err = %v, want ErrOutsideRoot", bad, err)
		}
	}

	// Crafted Target bypassing Resolve is also rejected by every operation.
	crafted := execenv.Target{Path: secret, DisplayPath: "secret.txt"}
	if _, err := fsys.Stat(ctx, crafted); !errors.Is(err, execenv.ErrOutsideRoot) {
		t.Errorf("Stat crafted err = %v, want ErrOutsideRoot", err)
	}
	if _, _, err := fsys.Read(ctx, crafted, 0, 64); !errors.Is(err, execenv.ErrOutsideRoot) {
		t.Errorf("Read crafted err = %v, want ErrOutsideRoot", err)
	}
	if _, err := fsys.Write(ctx, crafted, []byte("pwn"), execenv.Any()); !errors.Is(err, execenv.ErrOutsideRoot) {
		t.Errorf("Write crafted err = %v, want ErrOutsideRoot", err)
	}
	if err := fsys.Remove(ctx, crafted, execenv.Any()); !errors.Is(err, execenv.ErrOutsideRoot) {
		t.Errorf("Remove crafted err = %v, want ErrOutsideRoot", err)
	}

	// Symlink inside root pointing to a file outside root is blocked by os.Root.
	if err := os.Symlink(secret, filepath.Join(rootDir, "escape.md")); err != nil {
		t.Fatal(err)
	}
	escTg, err := fsys.Resolve(ctx, "escape.md")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fsys.Stat(ctx, escTg); !errors.Is(err, execenv.ErrOutsideRoot) {
		t.Errorf("Stat escaping symlink err = %v, want ErrOutsideRoot", err)
	}
	if _, _, err := fsys.Read(ctx, escTg, 0, 64); !errors.Is(err, execenv.ErrOutsideRoot) {
		t.Errorf("Read escaping symlink err = %v, want ErrOutsideRoot", err)
	}
	if _, err := fsys.Write(ctx, escTg, []byte("overwrite"), execenv.Any()); !errors.Is(err, execenv.ErrOutsideRoot) {
		t.Errorf("Write escaping symlink err = %v, want ErrOutsideRoot", err)
	}

	// Symlink directory inside root pointing outside root is blocked for Write.
	if err := os.Symlink(outsideDir, filepath.Join(rootDir, "escdir")); err != nil {
		t.Fatal(err)
	}
	escSubTg, err := fsys.Resolve(ctx, "escdir/new.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fsys.Write(ctx, escSubTg, []byte("pwn"), execenv.Any()); !errors.Is(err, execenv.ErrOutsideRoot) {
		t.Errorf("Write through symlink dir err = %v, want ErrOutsideRoot", err)
	}

	// Verify outside secret was never altered.
	b, err := os.ReadFile(secret)
	if err != nil || string(b) != "top-secret" {
		t.Fatalf("outside secret modified: %q (%v)", b, err)
	}
}

func TestRootFSCommitCheckBlocksCommit(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	rootDir := filepath.Join(t.TempDir(), "memroot")
	fenceErr := errors.New("reset epoch changed")
	fenced := false

	fsys, err := execenv.NewRootFS(rootDir)
	if err != nil {
		t.Fatal(err)
	}
	tg, err := fsys.Resolve(ctx, "global/card.md")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fsys.Write(ctx, tg, []byte("v1"), execenv.CreateIfAbsent()); err != nil {
		t.Fatal(err)
	}
	fenced = true
	checked := execenv.WithCommitCheck(ctx, func(_ context.Context, publish func() error) error {
		if fenced {
			return fenceErr
		}
		return publish()
	})
	if _, err := fsys.Write(checked, tg, []byte("v2"), execenv.Any()); !errors.Is(err, fenceErr) {
		t.Fatalf("fenced Write err = %v, want %v", err, fenceErr)
	}
	if err := fsys.Remove(checked, tg, execenv.Any()); !errors.Is(err, fenceErr) {
		t.Fatalf("fenced Remove err = %v, want %v", err, fenceErr)
	}
	got, _, err := execenv.ReadFile(ctx, fsys, tg, 1024)
	if err != nil || string(got) != "v1" {
		t.Fatalf("content after fenced write = %q (%v), want v1", got, err)
	}
	dirTg, err := fsys.Resolve(ctx, "global")
	if err != nil {
		t.Fatal(err)
	}
	ents, err := fsys.ReadDir(ctx, dirTg)
	if err != nil || len(ents) != 1 || ents[0].Name != "card.md" {
		t.Fatalf("dir entries after fenced write = %+v (%v), want only card.md", ents, err)
	}
}

func sha256Hex(b []byte) execenv.Version {
	sum := sha256.Sum256(b)
	return execenv.Version(hex.EncodeToString(sum[:]))
}

func TestRootFSTieredVersionAndBoundedRead(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	cases := []struct {
		name     string
		size     int
		chunk    int64
		wantMeta bool
	}{
		{"small_256KiB", execenv.ContentHashMax, 64 << 10, false},
		{"large_300KiB", 300 << 10, 7777, true},
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data := make([]byte, tc.size)
			r := rand.NewChaCha8([32]byte{byte(40 + i)})
			r.Read(data)

			rootDir := filepath.Join(t.TempDir(), "root")
			fsys, err := execenv.NewRootFS(rootDir)
			if err != nil {
				t.Fatal(err)
			}
			tg, err := fsys.Resolve(ctx, "sub/blob.bin")
			if err != nil {
				t.Fatal(err)
			}

			v1, err := fsys.Write(ctx, tg, data, execenv.CreateIfAbsent())
			if err != nil {
				t.Fatalf("Write: %v", err)
			}
			if tc.wantMeta {
				if !strings.HasPrefix(string(v1), "m:") {
					t.Fatalf("Write version = %q, want m:... metadata version", v1)
				}
			} else if v1 != sha256Hex(data) {
				t.Fatalf("Write version = %q, want SHA-256 %q", v1, sha256Hex(data))
			}

			st, err := fsys.Stat(ctx, tg)
			if err != nil {
				t.Fatalf("Stat: %v", err)
			}
			if st.Size != int64(tc.size) || st.Version != v1 {
				t.Fatalf("Stat = size %d ver %q, want %d %q", st.Size, st.Version, tc.size, v1)
			}

			// Bounded single-slice Reads (head, middle, tail, EOF, past EOF).
			for _, rc := range []struct {
				off, max int64
				want     []byte
			}{
				{0, 128, data[:128]},
				{1000, 4096, data[1000 : 1000+4096]},
				{int64(tc.size) - 64, 1024, data[tc.size-64:]},
				{int64(tc.size), 1024, nil},
				{int64(tc.size) + 500, 1024, nil},
			} {
				b, rv, err := fsys.Read(ctx, tg, rc.off, rc.max)
				if err != nil {
					t.Fatalf("Read(%d,%d): %v", rc.off, rc.max, err)
				}
				if !bytes.Equal(b, rc.want) || rv != v1 {
					t.Fatalf("Read(%d,%d) = len %d ver %q, want len %d ver %q", rc.off, rc.max, len(b), rv, len(rc.want), v1)
				}
			}

			// Chunked Read reassembles exact bytes with consistent Version.
			var got []byte
			for off := int64(0); off < int64(len(data)); {
				b, bv, err := fsys.Read(ctx, tg, off, tc.chunk)
				if err != nil {
					t.Fatalf("chunk Read(%d): %v", off, err)
				}
				if len(b) == 0 || int64(len(b)) > tc.chunk || bv != v1 {
					t.Fatalf("chunk Read(%d) = len %d ver %q, want (0,%d] %q", off, len(b), bv, tc.chunk, v1)
				}
				got = append(got, b...)
				off += int64(len(b))
			}
			if !bytes.Equal(got, data) {
				t.Fatal("chunked read bytes differ from written payload")
			}

			// Stat on > 256 KiB never opens or reads the file.
			if tc.wantMeta && runtime.GOOS != "windows" && os.Geteuid() != 0 {
				if err := os.Chmod(tg.Path, 0o000); err != nil {
					t.Fatal(err)
				}
				defer func() { _ = os.Chmod(tg.Path, 0o600) }()
				stNoRead, err := fsys.Stat(ctx, tg)
				if err != nil {
					t.Fatalf("Stat on unreadable >256KiB file failed (attempted read?): %v", err)
				}
				if stNoRead.Size != int64(tc.size) || !strings.HasPrefix(string(stNoRead.Version), "m:") {
					t.Fatalf("Stat unreadable = %+v", stNoRead)
				}
				if err := os.Chmod(tg.Path, 0o600); err != nil {
					t.Fatal(err)
				}
				// Re-stat because chmod updates ctime on Unix.
				st, err = fsys.Stat(ctx, tg)
				if err != nil {
					t.Fatalf("Stat after chmod restore: %v", err)
				}
				v1 = st.Version
			}

			// Optimistic Write and Remove guards honor tiered versions.
			updated := append([]byte(nil), data...)
			updated[0] ^= 0xff
			v2, err := fsys.Write(ctx, tg, updated, execenv.IfVersion(v1))
			if err != nil {
				t.Fatalf("guarded Write: %v", err)
			}
			if v2 == v1 {
				t.Fatalf("guarded Write version unchanged: %q", v2)
			}
			if _, err := fsys.Write(ctx, tg, data, execenv.IfVersion(v1)); !errors.Is(err, execenv.ErrVersionConflict) {
				t.Fatalf("stale guarded Write err = %v, want ErrVersionConflict", err)
			}
			if err := fsys.Remove(ctx, tg, execenv.IfVersion(v1)); !errors.Is(err, execenv.ErrVersionConflict) {
				t.Fatalf("stale Remove err = %v, want ErrVersionConflict", err)
			}
			if err := fsys.Remove(ctx, tg, execenv.IfVersion(v2)); err != nil {
				t.Fatalf("current Remove: %v", err)
			}
		})
	}
}

func TestRootFSReadMidReadModificationConflict(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	t.Run("mid_single_read", func(t *testing.T) {
		t.Parallel()
		rootDir := filepath.Join(t.TempDir(), "root")
		fsys, err := execenv.NewRootFS(rootDir)
		if err != nil {
			t.Fatal(err)
		}
		tg, err := fsys.Resolve(ctx, "big.bin")
		if err != nil {
			t.Fatal(err)
		}
		data := bytes.Repeat([]byte("A"), 300<<10)
		if _, err := fsys.Write(ctx, tg, data, execenv.CreateIfAbsent()); err != nil {
			t.Fatal(err)
		}

		// Modify the open inode in place between bounded read and post-read fstat.
		fsys.SetBeforeSecondStatForTest(func() {
			f, err := os.OpenFile(tg.Path, os.O_WRONLY, 0)
			if err != nil {
				t.Errorf("open for mid-read mutate: %v", err)
				return
			}
			defer f.Close()
			if _, err := f.WriteAt([]byte("MUTATED!"), 0); err != nil {
				t.Errorf("mutate in place: %v", err)
			}
			if err := f.Truncate(int64(len(data)) - 10); err != nil {
				t.Errorf("truncate in place: %v", err)
			}
		})

		if _, _, err := fsys.Read(ctx, tg, 0, 64<<10); !errors.Is(err, execenv.ErrVersionConflict) {
			t.Fatalf("mid-read mutated Read err = %v, want ErrVersionConflict", err)
		}
	})

	t.Run("mid_stream_across_chunks", func(t *testing.T) {
		t.Parallel()
		rootDir := filepath.Join(t.TempDir(), "root")
		fsys, err := execenv.NewRootFS(rootDir)
		if err != nil {
			t.Fatal(err)
		}
		tg, err := fsys.Resolve(ctx, "stream.bin")
		if err != nil {
			t.Fatal(err)
		}
		data := bytes.Repeat([]byte("B"), 400<<10)
		if _, err := fsys.Write(ctx, tg, data, execenv.CreateIfAbsent()); err != nil {
			t.Fatal(err)
		}

		r, _, err := execenv.NewReader(ctx, fsys, tg)
		if err != nil {
			t.Fatalf("NewReader: %v", err)
		}
		// Drain the initial 128 KiB chunk.
		head := make([]byte, 128<<10)
		if _, err := io.ReadFull(r, head); err != nil {
			t.Fatalf("read first chunk: %v", err)
		}
		// Replace the file before the next refill.
		replaced := bytes.Repeat([]byte("C"), 400<<10)
		if _, err := fsys.Write(ctx, tg, replaced, execenv.Any()); err != nil {
			t.Fatalf("replace file: %v", err)
		}
		buf := make([]byte, 64<<10)
		if _, err := r.Read(buf); !errors.Is(err, execenv.ErrVersionConflict) {
			t.Fatalf("refill after replace err = %v, want ErrVersionConflict", err)
		}
	})
}

func TestRootFSWalkContainmentAndOptions(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	base := t.TempDir()
	rootDir := filepath.Join(base, "root")
	outsideDir := filepath.Join(base, "outside")
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outsideDir, "secret.txt"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	fsys, err := execenv.NewRootFS(rootDir)
	if err != nil {
		t.Fatal(err)
	}
	// Crafted target outside root is rejected.
	if _, err := fsys.Walk(ctx, execenv.Target{Path: outsideDir, DisplayPath: "outside"}, execenv.WalkSpec{}); !errors.Is(err, execenv.ErrOutsideRoot) {
		t.Fatalf("Walk outside err = %v, want ErrOutsideRoot", err)
	}
	// Missing root directory returns fs.ErrNotExist.
	dot, err := fsys.Resolve(ctx, ".")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fsys.Walk(ctx, dot, execenv.WalkSpec{}); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Walk missing root err = %v, want fs.ErrNotExist", err)
	}
	// Seed files plus escaping symlink.
	for rel, body := range map[string]string{"a/one.go": "one", "a/big.txt": "0123456789abcdef", "z.go": "z"} {
		tg, err := fsys.Resolve(ctx, rel)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fsys.Write(ctx, tg, []byte(body), execenv.Any()); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outsideDir, filepath.Join(rootDir, "esc")); err != nil {
		t.Fatal(err)
	}
	res, err := fsys.Walk(ctx, dot, execenv.WalkSpec{MatchRegex: []string{`\.go$`}, HashUpTo: 8})
	if err != nil {
		t.Fatal(err)
	}
	if res.Truncated || len(res.Entries) != 2 || res.Entries[0].Rel != "a/one.go" || res.Entries[1].Rel != "z.go" {
		t.Fatalf("Walk = %+v", res)
	}
	wantOne := sha256.Sum256([]byte("one"))
	if !bytes.Equal(res.Entries[0].SHA256, wantOne[:]) {
		t.Fatalf("hash = %x, want %x", res.Entries[0].SHA256, wantOne)
	}
	// Unreadable subdirectory: skipped by default, returned as error when
	// FailOnUnreadable is set (when not running as root).
	if os.Geteuid() != 0 {
		locked := filepath.Join(rootDir, "locked")
		if err := os.MkdirAll(locked, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(locked, "hidden.txt"), []byte("h"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(locked, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Chmod(locked, 0o755); err != nil {
				t.Errorf("restore perms: %v", err)
			}
		})
		if _, err := fsys.Walk(ctx, dot, execenv.WalkSpec{}); err != nil {
			t.Fatalf("default Walk should skip unreadable subdir, got %v", err)
		}
		if _, err := fsys.Walk(ctx, dot, execenv.WalkSpec{FailOnUnreadable: true}); err == nil {
			t.Fatal("FailOnUnreadable RootFS.Walk succeeded on unreadable subdir")
		}
		if _, err := execenv.WalkHost(ctx, nil, rootDir, execenv.WalkSpec{FailOnUnreadable: true}); err == nil {
			t.Fatal("FailOnUnreadable WalkHost succeeded on unreadable subdir")
		}
	}
}

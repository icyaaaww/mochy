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

	tg, err := fsys.Resolve(ctx, "_global/summary.md")
	if err != nil {
		t.Fatal(err)
	}
	if tg.DisplayPath != "_global/summary.md" {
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
	absTg, err := fsys.Resolve(ctx, filepath.Join(rootDir, "_global", "summary.md"))
	if err != nil {
		t.Fatalf("Resolve abs inside root: %v", err)
	}
	if absTg.DisplayPath != "_global/summary.md" {
		t.Fatalf("abs DisplayPath = %q", absTg.DisplayPath)
	}

	// ReadDir lists sorted entries and preserves symlinks as ModeSymlink.
	if err := os.Symlink("summary.md", filepath.Join(rootDir, "_global", "alias.md")); err != nil {
		t.Fatal(err)
	}
	dirTg, err := fsys.Resolve(ctx, "_global")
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
	tg, err := fsys.Resolve(ctx, "_global/card.md")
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
	got, _, err := execenv.ReadFile(ctx, fsys, tg, 1024)
	if err != nil || string(got) != "v1" {
		t.Fatalf("content after fenced write = %q (%v), want v1", got, err)
	}
	dirTg, err := fsys.Resolve(ctx, "_global")
	if err != nil {
		t.Fatal(err)
	}
	ents, err := fsys.ReadDir(ctx, dirTg)
	if err != nil || len(ents) != 1 || ents[0].Name != "card.md" {
		t.Fatalf("dir entries after fenced write = %+v (%v), want only card.md", ents, err)
	}
}

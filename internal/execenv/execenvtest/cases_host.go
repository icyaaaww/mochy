package execenvtest

import (
	"bytes"
	"math/rand/v2"
	"path"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/execenv"
)

// hostCases pin the old client's file semantics (910e189 cmd/mochy/ops.go):
// writes land on the file itself, an absolute path is used as given, and
// the OS follows symlinks.
var hostCases = []testCase{
	{"FSWriteKeepsLinks", testFSWriteKeepsLinks},
	{"FSAbsolutePathOutsideRoot", testFSAbsoluteOutside},
	{"FSWholeFileAcrossChunks", testFSWholeFile},
	{"ScriptSeesLoginPath", testScriptLoginPath},
}

func testFSWriteKeepsLinks(t *testing.T, s Subject) {
	ctx := testCtx(t)
	w := ensure(t, s).w
	writeFile(t, w, "real.txt", "one")
	if out, e := run(t, w, "ln -s real.txt sym && ln real.txt hard"); e.Code != 0 {
		t.Fatalf("make links: %q %+v", out, e)
	}
	if out, _ := run(t, w, "test -L sym && echo link"); !s.NotApplicable.Has(t, "Symlinks", out == "link\n") {
		return
	}
	tg, err := w.FS().Resolve(ctx, "sym")
	must(t, "Resolve sym", err)
	_, err = w.FS().Write(ctx, tg, []byte("two"), execenv.Any())
	must(t, "Write through the symlink", err)
	out, e := run(t, w, `test -L sym && echo link; cat real.txt; echo; cat hard`)
	if e.Code != 0 || out != "link\ntwo\ntwo" {
		t.Fatalf("after a write through sym: %q %+v, want the link kept and both names changed", out, e)
	}
}

// tempOutside makes a directory outside the world root from inside the
// world, so the case holds for providers whose files the test cannot reach.
func tempOutside(t *testing.T, w execenv.World) string {
	t.Helper()
	out, e := run(t, w, "mktemp -d")
	dir := strings.TrimSpace(out)
	if e.Code != 0 || !path.IsAbs(dir) {
		t.Fatalf("mktemp -d: %q %+v", out, e)
	}
	t.Cleanup(func() { run(t, w, "rm -rf '"+dir+"'") })
	return dir
}

func testFSAbsoluteOutside(t *testing.T, s Subject) {
	ctx := testCtx(t)
	w := ensure(t, s).w
	dir := tempOutside(t, w)
	abs := dir + "/sub/out.txt"
	tg, err := w.FS().Resolve(ctx, abs)
	must(t, "Resolve an absolute path outside the root", err)
	if !s.NotApplicable.Has(t, "PosixPaths", tg.DisplayPath == abs) {
		return
	}
	_, err = w.FS().Write(ctx, tg, []byte("outside"), execenv.Any())
	must(t, "Write outside the root", err)
	if got, ok := readFile(t, w, abs); !ok || got != "outside" {
		t.Fatalf("Read outside the root = %q %v", got, ok)
	}
	if out, e := run(t, w, "ln -s '"+dir+"/sub' ext && ln -s .. up"); e.Code != 0 {
		t.Fatalf("make links: %q %+v", out, e)
	}
	if got, ok := readFile(t, w, "ext/out.txt"); !ok || got != "outside" {
		t.Fatalf("Read through a symlink leaving the root = %q %v", got, ok)
	}
	for _, tc := range []struct{ in, display string }{
		{"a/../b", "b"},
		{"./in/./x", "in/x"},
		{"up", "up"},
	} {
		tg, err := w.FS().Resolve(ctx, tc.in)
		must(t, "Resolve("+tc.in+")", err)
		if tg.DisplayPath != tc.display {
			t.Fatalf("Resolve(%q).DisplayPath = %q, want %q", tc.in, tg.DisplayPath, tc.display)
		}
	}
}

// A file larger than any provider's transfer chunk reads whole through
// ReadFile, at the version of the whole file.
func testFSWholeFile(t *testing.T, s Subject) {
	ctx := testCtx(t)
	w := ensure(t, s).w
	data := make([]byte, 700<<10)
	rand.NewChaCha8([32]byte{7}).Read(data)
	tg, err := w.FS().Resolve(ctx, "whole.bin")
	must(t, "Resolve", err)
	v, err := w.FS().Write(ctx, tg, data, execenv.Any())
	must(t, "Write", err)
	b, rv, err := execenv.ReadFile(ctx, w.FS(), tg, 1<<20)
	must(t, "ReadFile", err)
	if !bytes.Equal(b, data) || rv != v {
		t.Fatalf("ReadFile = %d bytes at %q, want %d at %q", len(b), rv, len(data), v)
	}
	b, _, err = execenv.ReadFile(ctx, w.FS(), tg, 100<<10)
	must(t, "ReadFile over max", err)
	if len(b) != 100<<10+1 {
		t.Fatalf("ReadFile with max 100KiB = %d bytes, want max+1 so the caller sees it is over", len(b))
	}
}

// A Script runs in the world's login shell when the provider declares login
// shells applicable: the PATH a login profile sets is seen. Providers whose
// scripts run in a non-login shell (capturing the login environment once at
// host startup, or running in a plain container shell) declare LoginShell not
// applicable. HOME is given in Env, so the profile is the case's own, whatever
// the provider's default shell.
func testScriptLoginPath(t *testing.T, s Subject) {
	w := ensure(t, s).w
	home := tempOutside(t, w)
	setup := `mkdir -p '` + home + `/bin' && printf '#!/bin/sh\necho found\n' > '` + home + `/bin/only-on-login-path' && ` +
		`chmod +x '` + home + `/bin/only-on-login-path' && ` +
		`printf 'PATH="%s/bin:$PATH"; export PATH\n' '` + home + `' | tee '` + home + `/.profile' > '` + home + `/.zprofile'`
	if out, e := run(t, w, setup); e.Code != 0 {
		t.Fatalf("setup: %q %+v", out, e)
	}
	key := execenv.StartKey(uniq("k-"))
	c := execenv.Cmd{Script: "only-on-login-path", Env: []string{"HOME=" + home, "ZDOTDIR=" + home}}
	must(t, "Start", w.Process().Start(testCtx(t), key, c))
	out, e := readAll(t, w, key, 0)
	if !s.NotApplicable.Has(t, "LoginShell", string(out) == "found\n" && e.Code == 0) {
		return
	}
	if string(out) != "found\n" || e.Code != 0 {
		t.Fatalf("Script in the login shell: %q %+v", out, e)
	}
}

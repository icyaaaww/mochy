//go:build darwin || linux || windows

package hostexec_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/machine/hostexec"
	"github.com/mochyai/mochy/internal/machine/proto"
)

// hostWithPath is a host whose commands see PATH=dir alone.
func hostWithPath(t *testing.T, dir string) *host {
	t.Helper()
	x, err := hostexec.New(hostexec.Config{Dir: t.TempDir(), BootID: "boot", Shell: testShell(), Env: []string{"PATH=" + dir}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Close)
	h := &host{t: t, x: x, sink: newSink(), dir: t.TempDir()}
	x.Attach(1, proto.Current, h.sink.send)
	return h
}

func put(t *testing.T, root, name, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// worldAt ensures a world over root.
func (h *host) worldAt(root string) hostexec.World {
	h.t.Helper()
	key := "w-" + callID()
	var res hostexec.EnsureRes
	h.ok(hostexec.OpWorldEnsure, hostexec.EnsureReq{Key: key, Root: root}, &res)
	return hostexec.World{Key: key, Inc: res.Inc}
}

// The same search prints the same lines whether the computer has rg or
// not, for every way the path can be written. Only line
// order may differ: rg searches files in parallel.
func TestGrepRgMatchesNative(t *testing.T) {
	rg, err := exec.LookPath("rg")
	if err != nil {
		t.Skip("rg is not on PATH: install ripgrep to compare it with the native search")
	}
	withRg, without := hostWithPath(t, filepath.Dir(rg)), hostWithPath(t, t.TempDir())
	root, _ := filepath.EvalSymlinks(t.TempDir())
	for name, body := range map[string]string{
		".git/HEAD": "Hello vcs\n", ".gitignore": "*.log\n", "x.log": "Hello\n", ".hidden.go": "Hello\n",
		"a.go": "package a\nfunc Hello() {}\n// hello world\n", "b/b.txt": "one\nHello again\nthree\nfour\nHello last\n",
		"deep/a/c.ts": "const Hello = 1\n", "deep/a/d.tsx": "<Hello/>\n", "m.go": "type T struct {\n\tHello int\n}\n",
	} {
		put(t, root, name, body)
	}
	wRg, wNative := withRg.worldAt(root), without.worldAt(root)
	grep := func(h *host, w hostexec.World, r hostexec.GrepReq) []string {
		t.Helper()
		r.World = w
		var res hostexec.GrepRes
		h.ok(hostexec.OpFSGrep, r, &res)
		lines := strings.Split(string(res.Output), "\n")
		slices.Sort(lines)
		return lines
	}
	abs := filepath.ToSlash(root)
	paths := []string{"", ".", "./", "b", "./b", "b/", "b/b.txt", "./b/b.txt", "deep/a/", abs, abs + "/b/"}
	for _, p := range paths {
		q := hostexec.GrepReq{Path: p, Pattern: "Hello", Mode: "files_with_matches", Globs: []string{"!.git"}}
		if got, want := grep(withRg, wRg, q), grep(without, wNative, q); !slices.Equal(got, want) {
			t.Errorf("path %q: rg %q native %q", p, got, want)
		}
	}
}

// Without rg on PATH the search is native and needs no shell, so it is the
// same on every OS: paths print as rg prints them from the world root, and
// a search that cannot run is refused, never an empty result.
func TestGrepNative(t *testing.T) {
	h := hostWithPath(t, t.TempDir())
	w, root := h.world()
	put(t, root, "a.go", "package a\nfunc Hello() {}\n")
	put(t, root, "b/b.txt", "one\r\nHello again\r\n")
	put(t, root, ".git/HEAD", "Hello vcs\n")
	grep := func(r hostexec.GrepReq) string {
		t.Helper()
		r.World = w
		var res hostexec.GrepRes
		h.ok(hostexec.OpFSGrep, r, &res)
		return string(res.Output)
	}
	vcs := []string{"!.git"}
	for _, tc := range []struct {
		name string
		req  hostexec.GrepReq
		want string
	}{
		{"files from the root", hostexec.GrepReq{Path: ".", Pattern: "Hello", Mode: "files_with_matches", Globs: append(vcs, "*.go")}, "a.go\n"},
		{"content of a subdirectory", hostexec.GrepReq{Path: "b", Pattern: "again", Mode: "content", LineNumbers: true, Globs: vcs},
			"b/b.txt:2:Hello again\n"},
		{"count, case insensitive", hostexec.GrepReq{Path: ".", Pattern: "hello", Mode: "count", IgnoreCase: true, Globs: append(vcs, "*.go")},
			"a.go:1\n"},
		{"absolute path", hostexec.GrepReq{Path: filepath.ToSlash(root) + "/b", Pattern: "again", Mode: "files_with_matches"},
			filepath.ToSlash(root) + "/b/b.txt\n"},
		{"no match", hostexec.GrepReq{Path: ".", Pattern: "zzz", Mode: "files_with_matches", Globs: vcs}, ""},
		{"root written ./", hostexec.GrepReq{Path: "./", Pattern: "Hello", Mode: "files_with_matches", Globs: append(vcs, "*.go")}, "a.go\n"},
		{"subdirectory written ./b/", hostexec.GrepReq{Path: "./b/", Pattern: "again", Mode: "count", Globs: vcs}, "b/b.txt:1\n"},
		{"anchored glob from a subdirectory", hostexec.GrepReq{Path: "b", Pattern: "again", Mode: "files_with_matches", Globs: append(vcs, "b/*.txt")},
			"b/b.txt\n"},
	} {
		if got := grep(tc.req); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
	for _, tc := range []struct {
		name string
		req  hostexec.GrepReq
		code string
	}{
		{"bad regex", hostexec.GrepReq{Path: ".", Pattern: "(", Mode: "content"}, hostexec.CodeSearch},
		{"missing path", hostexec.GrepReq{Path: "nope", Pattern: "x", Mode: "content"}, hostexec.CodeSearch},
		{"unknown type", hostexec.GrepReq{Path: ".", Pattern: "x", Mode: "content", Type: "nosuch"}, hostexec.CodeSearch},
		{"unknown mode", hostexec.GrepReq{Path: ".", Pattern: "x", Mode: "lines"}, hostexec.CodeInvalid},
	} {
		tc.req.World = w
		if got := h.refused(hostexec.OpFSGrep, tc.req); got != tc.code {
			t.Errorf("%s: code %q, want %q", tc.name, got, tc.code)
		}
	}
}

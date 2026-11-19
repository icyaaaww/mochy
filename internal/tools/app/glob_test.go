//go:build darwin || linux

package app_test

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/tools/app"
)

// touch sets name's mtime to base plus i seconds.
func (s *session) touch(t *testing.T, name string, i int) {
	t.Helper()
	at := time.Unix(1_700_000_000+int64(i), 0)
	if err := os.Chtimes(s.path(t, name), at, at); err != nil {
		t.Fatal(err)
	}
}

func globLines(t *testing.T, s *session, a map[string]any) []string {
	t.Helper()
	o := s.call(t, app.ToolGlob, a)
	if o.IsError {
		t.Fatalf("Glob %v: %s", a, text(o))
	}
	return strings.Split(text(o), "\n")
}

// Port of TestGlob_BraceExpansion* and the rg flags: braces expanded, no
// ignore files, hidden files included, oldest first, names at any depth.
func TestGlobMatchesOldestFirst(t *testing.T) {
	s := newSession(t)
	for i, f := range []string{"z/new.ts", ".hidden.js", "ignored.js", "a.go", ".gitignore"} {
		s.put(t, f, "x")
		s.touch(t, f, 10-i)
	}
	s.put(t, ".gitignore", "ignored.js\n")
	s.touch(t, ".gitignore", 0)
	got := strings.Join(globLines(t, s, args("pattern", "**/*.{js,ts}")), ",")
	if got != "ignored.js,.hidden.js,z/new.ts" {
		t.Fatalf("got %s", got)
	}
	if got := strings.Join(globLines(t, s, args("pattern", "*.ts")), ","); got != "z/new.ts" {
		t.Fatalf("a name pattern matches at any depth: %s", got)
	}
	if got := strings.Join(globLines(t, s, args("pattern", "*.ts", "path", "z")), ","); got != "z/new.ts" {
		t.Fatalf("results are relative to the workdir: %s", got)
	}
	abs := s.path(t, "z") + "/*.ts"
	if got := strings.Join(globLines(t, s, args("pattern", abs)), ","); got != "z/new.ts" {
		t.Fatalf("absolute pattern: %s", got)
	}
}

// Port of TestGlob_Truncation: 150 files give the 100 oldest and the note.
func TestGlobTruncation(t *testing.T) {
	s := newSession(t)
	for i := range 150 {
		f := fmt.Sprintf("f%03d.txt", i)
		s.put(t, f, "x")
		s.touch(t, f, i)
	}
	lines := globLines(t, s, args("pattern", "*.txt"))
	if len(lines) != 101 || lines[0] != "f000.txt" || lines[99] != "f099.txt" ||
		lines[100] != "(Results are truncated. Consider using a more specific path or pattern.)" {
		t.Fatalf("got %d lines: first %q, last %q", len(lines), lines[0], lines[len(lines)-1])
	}
}

// Port of fsearch TestGlob_SymlinksNotFollowed.
func TestGlobSymlinksNotFollowed(t *testing.T) {
	s := newSession(t)
	s.put(t, "real/a.go", "")
	if err := os.Symlink(s.path(t, "real"), s.path(t, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(s.path(t, "real/a.go"), s.path(t, "b.go")); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(globLines(t, s, args("pattern", "*.go")), ","); got != "real/a.go" {
		t.Fatalf("got %s", got)
	}
}

// No match is empty, a missing directory and an empty pattern are errors.
func TestGlobEdges(t *testing.T) {
	s := newSession(t)
	s.put(t, "a.go", "")
	wantExact(t, s.call(t, app.ToolGlob, args("pattern", "*.rs")), false, "No files found")
	for _, path := range []string{"nope", s.path(t, "nope")} {
		wantExact(t, s.call(t, app.ToolGlob, args("pattern", "*", "path", path)), true,
			errText("Directory does not exist: "+path+". Note: your current working directory is "+s.path(t, ".")+"."))
	}
	wantExact(t, s.call(t, app.ToolGlob, args("pattern", "*", "path", "a.go")), true, errText("Path is not a directory: a.go"))
	wantExact(t, s.call(t, app.ToolGlob, args("path", ".")), true, errText("pattern is required"))
}

// An absolute pattern names its own search root, and an explicit path
// beside it is still checked.
func TestGlobAbsolutePatternChecksPath(t *testing.T) {
	s := newSession(t)
	s.put(t, "z/a.ts", "")
	s.put(t, "a.go", "")
	abs := s.path(t, "z") + "/*.ts"
	wantExact(t, s.call(t, app.ToolGlob, args("pattern", abs, "path", "nope")), true,
		errText("Directory does not exist: nope. Note: your current working directory is "+s.path(t, ".")+"."))
	wantExact(t, s.call(t, app.ToolGlob, args("pattern", abs, "path", "a.go")), true, errText("Path is not a directory: a.go"))
	if got := strings.Join(globLines(t, s, args("pattern", abs, "path", ".")), ","); got != "z/a.ts" {
		t.Fatalf("absolute pattern with a valid path: %s", got)
	}
}

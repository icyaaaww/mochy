package domain

import (
	"slices"
	"strings"
	"testing"
)

func ptr[T any](v T) *T { return &v }

// Ports of grep_test.go TestBuildRgCommand_*: the old argv, path last.
func TestRgArgv(t *testing.T) {
	vcs := []string{"--glob", "!.git", "--glob", "!.svn", "--glob", "!.hg", "--glob", "!.bzr", "--glob", "!.jj", "--glob", "!.sl"}
	base := append([]string{"--no-config", "--hidden", "--engine", "auto", "--path-separator", "/"}, vcs...)
	with := func(tail ...string) []string { return append(slices.Clone(base), tail...) }
	for _, tc := range []struct {
		name string
		args GrepArgs
		want []string
	}{
		{"basic files mode", GrepArgs{Pattern: "hello"}, with("-l", "hello", "dir")},
		{"multiline", GrepArgs{Pattern: "a", Multiline: ptr(true)}, with("-U", "--multiline-dotall", "-l", "a", "dir")},
		{"case insensitive", GrepArgs{Pattern: "a", CaseInsensitive: ptr(true)}, with("-i", "-l", "a", "dir")},
		{"count", GrepArgs{Pattern: "a", OutputMode: "count"}, with("-c", "--with-filename", "a", "dir")},
		{"content numbers by default", GrepArgs{Pattern: "a", OutputMode: "content"}, with("-n", "a", "dir")},
		{"content without numbers", GrepArgs{Pattern: "a", OutputMode: "content", LineNumbers: ptr(false)}, with("a", "dir")},
		{"context wins", GrepArgs{Pattern: "a", OutputMode: "content", Context: ptr(5), ContextC: ptr(3), Before: ptr(2), After: ptr(1)},
			with("-n", "-C", "5", "a", "dir")},
		{"-C over -B/-A", GrepArgs{Pattern: "a", OutputMode: "content", ContextC: ptr(3), Before: ptr(2)}, with("-n", "-C", "3", "a", "dir")},
		{"-B and -A", GrepArgs{Pattern: "a", OutputMode: "content", Before: ptr(2), After: ptr(4)}, with("-n", "-B", "2", "-A", "4", "a", "dir")},
		{"context ignored outside content", GrepArgs{Pattern: "a", Context: ptr(5)}, with("-l", "a", "dir")},
		{"dash pattern", GrepArgs{Pattern: "-x", OutputMode: "content"}, with("-n", "-e", "-x", "dir")},
		{"type", GrepArgs{Pattern: "a", Type: "go"}, with("-l", "a", "--type", "go", "dir")},
		{"brace glob kept", GrepArgs{Pattern: "a", Glob: "*.{ts,tsx}"}, append(append(slices.Clone(base[:6]), vcs...), "--glob", "*.{ts,tsx}", "-l", "a", "dir")},
		{"comma globs split", GrepArgs{Pattern: "a", Glob: "*.go,*.py"}, append(append(slices.Clone(base[:6]), vcs...), "--glob", "*.go", "--glob", "*.py", "-l", "a", "dir")},
	} {
		if got := RgArgv(tc.args, "dir"); !slices.Equal(got, tc.want) {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
}

// Ports of fsearch_test.go TestGrep_* and grep_test.go TestGrep_Fallback*:
// the grep a world without rg runs, path last.
func TestGrepFallbackArgv(t *testing.T) {
	base := []string{"grep", "-rsHIE", "--exclude-dir=.git", "--exclude-dir=.svn", "--exclude-dir=.hg",
		"--exclude-dir=.bzr", "--exclude-dir=.jj", "--exclude-dir=.sl"}
	with := func(tail ...string) []string { return append(slices.Clone(base), tail...) }
	for _, tc := range []struct {
		name string
		args GrepArgs
		want []string
	}{
		{"files mode", GrepArgs{Pattern: "hello"}, with("-l", "hello", "dir")},
		{"count mode", GrepArgs{Pattern: "a", OutputMode: "count"}, with("-c", "a", "dir")},
		{"content numbers by default", GrepArgs{Pattern: "a", OutputMode: "content"}, with("-n", "a", "dir")},
		{"content without numbers", GrepArgs{Pattern: "a", OutputMode: "content", LineNumbers: ptr(false)}, with("a", "dir")},
		{"case insensitive", GrepArgs{Pattern: "a", CaseInsensitive: ptr(true)}, with("-i", "-l", "a", "dir")},
		{"context", GrepArgs{Pattern: "a", OutputMode: "content", ContextC: ptr(1)}, with("-n", "-C", "1", "a", "dir")},
		{"-B and -A", GrepArgs{Pattern: "a", OutputMode: "content", Before: ptr(2), After: ptr(4)}, with("-n", "-B", "2", "-A", "4", "a", "dir")},
		{"brace glob expands", GrepArgs{Pattern: "a", Glob: "src/*.{ts,tsx}"}, with("--include=*.ts", "--include=*.tsx", "-l", "a", "dir")},
		{"comma globs", GrepArgs{Pattern: "a", Glob: "*.go,*.py"}, with("--include=*.go", "--include=*.py", "-l", "a", "dir")},
		{"dash pattern", GrepArgs{Pattern: "-x", OutputMode: "content"}, with("-n", "-e", "-x", "dir")},
		{"type and multiline ignored", GrepArgs{Pattern: "a", Type: "go", Multiline: ptr(true)}, with("-l", "a", "dir")},
	} {
		if got := GrepFallbackArgv(tc.args, "dir"); !slices.Equal(got, tc.want) {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
}

// Ports of TestGrepApplyHeadLimit_* through the rendered text: offset past
// the end is empty, limit 0 does not cut, the pagination note names both.
func TestGrepTextPagination(t *testing.T) {
	files := "a\nb\nc\nd\n"
	for _, tc := range []struct {
		name string
		args GrepArgs
		want string
	}{
		{"default", GrepArgs{}, "Found 4 files\na\nb\nc\nd"},
		{"limit", GrepArgs{HeadLimit: ptr(2)}, "Found 2 files limit: 2\na\nb"},
		{"limit and offset", GrepArgs{HeadLimit: ptr(2), Offset: ptr(1)}, "Found 2 files limit: 2, offset: 1\nb\nc"},
		{"no cut needed", GrepArgs{HeadLimit: ptr(10)}, "Found 4 files\na\nb\nc\nd"},
		{"unlimited", GrepArgs{HeadLimit: ptr(0), Offset: ptr(3)}, "Found 1 file offset: 3\nd"},
		{"offset past end", GrepArgs{Offset: ptr(4)}, "No files found"},
	} {
		if got := GrepText(tc.args, files, false); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Ports of TestGrepFormatMessage_*: each mode's wording, empty included.
func TestGrepTextModes(t *testing.T) {
	content := GrepArgs{OutputMode: "content"}
	count := GrepArgs{OutputMode: "count"}
	for _, tc := range []struct {
		name string
		args GrepArgs
		out  string
		cut  bool
		want string
	}{
		{"content", content, "src/main.go:10:func main() {\n", false, "src/main.go:10:func main() {"},
		{"content paged", GrepArgs{OutputMode: "content", HeadLimit: ptr(1)}, "a:1:x\na:2:y\n", false,
			"a:1:x\n\n[Showing results with pagination = limit: 1]"},
		{"content empty", content, "", false, "No matches found."},
		{"count", count, "src/main.go:5\nsrc/util.go:3\n", false, "src/main.go:5\nsrc/util.go:3\n\nFound 8 total occurrences across 2 files."},
		{"count singular", count, "src/main.go:1\n", false, "src/main.go:1\n\nFound 1 total occurrence across 1 file."},
		{"count empty", count, "", false, "No matches found.\n\nFound 0 total occurrences across 0 files."},
		{"files singular", GrepArgs{}, "src/main.go\n", false, "Found 1 file\nsrc/main.go"},
		{"files empty", GrepArgs{}, "", false, "No files found"},
		{"cut", GrepArgs{}, "a\n", true, "Found 1 file\na\n\n(Search output was truncated at the size limit; results are " +
			"incomplete. Use a more specific pattern, path or glob.)"},
	} {
		if got := GrepText(tc.args, tc.out, tc.cut); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// A path printed as ./x by a search of "." is shown as x.
func TestGrepTextStripsDotSlash(t *testing.T) {
	got := GrepText(GrepArgs{OutputMode: "content"}, "./a.go:1:x\n./b/c.go-2-y\n", false)
	if got != "a.go:1:x\nb/c.go-2-y" || strings.Contains(got, "./") {
		t.Fatalf("got %q", got)
	}
}

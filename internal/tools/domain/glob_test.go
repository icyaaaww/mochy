package domain

import (
	"slices"
	"testing"
)

// Port of glob_test.go TestExpandBraces.
func TestExpandBraces(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []string
	}{
		{"**/*.{js,ts}", []string{"**/*.js", "**/*.ts"}},
		{"*.{js,ts,tsx}", []string{"*.js", "*.ts", "*.tsx"}},
		{"src/{a,b}/file.go", []string{"src/a/file.go", "src/b/file.go"}},
		{"*.go", []string{"*.go"}},
		{"foo{bar", []string{"foo{bar"}},
		{"foo}", []string{"foo}"}},
		{"{single}", []string{"{single}"}},
		{"", []string{""}},
		{"**/*.{go}", []string{"**/*.{go}"}},
	} {
		if got := ExpandBraces(tc.in); !slices.Equal(got, tc.want) {
			t.Errorf("ExpandBraces(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// Port of glob_test.go TestExtractGlobBaseDir.
func TestGlobBaseDir(t *testing.T) {
	for _, tc := range []struct{ pattern, dir, rel string }{
		{"/home/user/src/**/*.go", "/home/user/src", "**/*.go"},
		{"/foo/bar.txt", "/foo", "bar.txt"},
		{"**/*.go", "", "**/*.go"},
		{"/*", "/", "*"},
		{"/a/b/c/*.log", "/a/b/c", "*.log"},
		{"/single", "/", "single"},
		{"relative/path/*.txt", "relative/path", "*.txt"},
		{"/deep/nested/dir/**/file.go", "/deep/nested/dir", "**/file.go"},
	} {
		if dir, rel := GlobBaseDir(tc.pattern); dir != tc.dir || rel != tc.rel {
			t.Errorf("GlobBaseDir(%q) = %q, %q; want %q, %q", tc.pattern, dir, rel, tc.dir, tc.rel)
		}
	}
}

// Port of 910e189 TestGlobOnWindowsMachine's drive cases: a drive pattern,
// with either separator, searches its static directory on that drive.
func TestAbsGlob(t *testing.T) {
	for _, tc := range []struct {
		pattern, dir, rel string
		ok                bool
	}{
		{`C:\Users\me\proj\src\*.go`, "C:/Users/me/proj/src", "*.go", true},
		{"C:/*.go", "C:/", "*.go", true},
		{`D:\data\**\x.txt`, "D:/data", "**/x.txt", true},
		{"/home/u/*.go", "/home/u", "*.go", true},
		{"/*", "/", "*", true},
		{"**/*.go", "", "", false},
		{`src\lib\*.go`, "", "", false},
	} {
		dir, rel, ok := AbsGlob(tc.pattern)
		if dir != tc.dir || rel != tc.rel || ok != tc.ok {
			t.Errorf("AbsGlob(%q) = %q, %q, %v; want %q, %q, %v", tc.pattern, dir, rel, ok, tc.dir, tc.rel, tc.ok)
		}
	}
}

// A pattern without "/" matches a name at any depth; one with "/" is
// anchored; "*" stays within a segment and "**" spans them.
func TestGlobMatcher(t *testing.T) {
	for _, tc := range []struct {
		patterns []string
		path     string
		want     bool
	}{
		{[]string{"*.go"}, "a.go", true},
		{[]string{"*.go"}, "deep/er/a.go", true},
		{[]string{"src/*.go"}, "src/a.go", true},
		{[]string{"src/*.go"}, "src/x/a.go", false},
		{[]string{"src/*.go"}, "other/src/a.go", false},
		{[]string{"**/*.ts"}, "a.ts", true},
		{[]string{"**/*.ts"}, "x/y/a.ts", true},
		{[]string{"src/**"}, "src/x/a.go", true},
		{[]string{"*.js", "*.ts"}, "x/a.ts", true},
		{[]string{"[ab].txt"}, "b.txt", true},
		{[]string{"[!ab].txt"}, "b.txt", false},
		{[]string{"?.txt"}, "ab.txt", false},
		{[]string{".env"}, "conf/.env", true},
	} {
		m, err := NewGlobMatcher(tc.patterns)
		if err != nil {
			t.Fatal(err)
		}
		if got := m.Match(tc.path); got != tc.want {
			t.Errorf("%q matching %q = %v, want %v", tc.patterns, tc.path, got, tc.want)
		}
	}
	if _, err := NewGlobMatcher([]string{"a{b"}); err == nil {
		t.Error("an unclosed brace compiled")
	}
}

// Port of TestGlob_FormatMessage*: no files, a list, a truncated list.
func TestGlobText(t *testing.T) {
	for _, tc := range []struct {
		files     []string
		truncated bool
		want      string
	}{
		{nil, false, "No files found"},
		{[]string{"a.go", "b/c.go"}, false, "a.go\nb/c.go"},
		{[]string{"a.go"}, true, "a.go\n(Results are truncated. Consider using a more specific path or pattern.)"},
	} {
		if got := GlobText(tc.files, tc.truncated); got != tc.want {
			t.Errorf("GlobText(%q, %v) = %q, want %q", tc.files, tc.truncated, got, tc.want)
		}
	}
}

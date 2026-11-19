//go:build darwin || linux

package app_test

import (
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/tools/app"
)

// Ports of TestReadFile_BOMStripping and TestReadFile_CRLFNormalization:
// BOM, CRLF and CR are gone before numbering, rows are "{n}\t{line}".
func TestReadNormalizesText(t *testing.T) {
	for _, tc := range []struct{ name, content, want string }{
		{"bom", "\xEF\xBB\xBFhello\nworld\n", "1\thello\n2\tworld"},
		{"crlf", "one\r\ntwo\r\n", "1\tone\n2\ttwo"},
		{"cr", "one\rtwo", "1\tone\n2\ttwo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSession(t)
			s.put(t, "f.txt", tc.content)
			if got := text(s.call(t, app.ToolReadFile, args("file_path", "f.txt"))); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// A CRLF file read as LF can be edited across lines and stays CRLF.
func TestReadCRLFThenEditAcrossLines(t *testing.T) {
	s := newSession(t)
	s.put(t, "f.txt", "aaa\r\nbbb\r\nccc\r\n")
	s.call(t, app.ToolReadFile, args("file_path", "f.txt"))
	wantText(t, s.call(t, app.ToolEditFile, args("file_path", "f.txt", "old_string", "aaa\nbbb", "new_string", "x\ny")), false, "updated")
	if got := s.content(t, "f.txt"); got != "x\r\ny\r\nccc\r\n" {
		t.Fatalf("got %q", got)
	}
}

// Ports of TestReadFile_BinaryDetection and TestReadFile_ClaudeCodeWording:
// binary and UTF-16 files point to a shell, with the extension when there
// is one.
func TestReadBinaryWording(t *testing.T) {
	const tail = " file. Use a skill for this file type if one is available, or a shell command or script that can read the format."
	for _, tc := range []struct{ name, file, content, want string }{
		{"nul", "a.dat", "x\x00y", errText("This tool cannot read binary files. The file appears to be a binary .dat" + tail)},
		{"no extension", "noext", "x\x00y", errText("This tool cannot read binary files. The file appears to be a binary" + tail)},
		{"utf-16", "u.txt", "\xFF\xFEa\x00", errText("This tool cannot read binary files. The file appears to be a binary .txt" + tail)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSession(t)
			s.put(t, tc.file, tc.content)
			o := s.call(t, app.ToolReadFile, args("file_path", tc.file))
			if !o.IsError || text(o) != tc.want || o.File != nil {
				t.Fatalf("got %q (IsError %v, File %v)", text(o), o.IsError, o.File)
			}
		})
	}
}

// Port of TestReadFile_SizeLimit.
func TestReadSizeLimits(t *testing.T) {
	tooLarge := errText("File content (390.6KB) exceeds maximum allowed size (256.0KB). Use offset and limit parameters " +
		"to read specific portions of the file, or search for specific content instead of reading the whole file.")
	rangeTooLarge := errText("The requested line range contains over 120.0KB of text, more than a read can return. Use a smaller " +
		"limit — or, if a single line is this large, no limit will fit it: search for specific content instead.")
	s := newSession(t)
	row := strings.Repeat("y", 199)
	s.put(t, "f", strings.Repeat(row+"\n", 2000)) // 400KB
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"whole", args("file_path", "f"), tooLarge},
		{"offset only", args("file_path", "f", "offset", 2), tooLarge},
		{"range", args("file_path", "f", "limit", 1000), rangeTooLarge},
		{"offset range", args("file_path", "f", "offset", 500, "limit", 700), rangeTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := s.call(t, app.ToolReadFile, tc.args)
			if !o.IsError || text(o) != tc.want || o.File != nil {
				t.Fatalf("got %q (File %v)", text(o), o.File)
			}
		})
	}
	wantText(t, s.call(t, app.ToolEditFile, args("file_path", "f", "old_string", row, "new_string", "z", "replace_all", true)), true, notRead)

	o := s.call(t, app.ToolReadFile, args("file_path", "f", "limit", 500))
	if o.IsError || strings.Count(text(o), "\n") != 499 || strings.Contains(text(o), "Truncated") {
		t.Fatalf("a range is returned as asked, without a next-page hint: %d rows", strings.Count(text(o), "\n")+1)
	}
}

// From line 1 without limit a file is cut at 120KB with the PARTIAL banner,
// does not back Edit, and the hints page through it to the end.
func TestReadPagesFollowHints(t *testing.T) {
	s := newSession(t)
	row := strings.Repeat("y", 199)
	s.put(t, "g", strings.Repeat("s\n", 200)+strings.Repeat(row+"\n", 1000)) // about 200KB
	o := s.call(t, app.ToolReadFile, args("file_path", "g"))
	const banner = "\n[Truncated: PARTIAL view — g: showing lines 1-812 of 1200 total. Call Read with offset=813 limit=388 " +
		"for the next page, or Grep to find a specific section. Do NOT answer from this page alone if the answer may be further in the file.]"
	if o.IsError || !strings.HasSuffix(text(o), banner) || o.File == nil || !o.File.Truncated || o.Spill != nil {
		t.Fatalf("got %q... (File %+v)", text(o)[max(0, len(text(o))-300):], o.File)
	}
	wantText(t, s.call(t, app.ToolEditFile, args("file_path", "g", "old_string", "s\ns", "new_string", "t")), true, "was cut short")
	next := s.call(t, app.ToolReadFile, args("file_path", "g", "offset", 813, "limit", 388))
	if next.IsError || !strings.HasPrefix(text(next), "813\t"+row) || !strings.HasSuffix(text(next), "1200\t"+row) {
		t.Fatalf("next page: %.80q", text(next))
	}
}

// A single line over 120KB cannot be read by any range.
func TestReadLineOverCap(t *testing.T) {
	s := newSession(t)
	s.put(t, "h", strings.Repeat("w", 130_000)+"\n")
	for _, a := range []map[string]any{args("file_path", "h"), args("file_path", "h", "limit", 1)} {
		wantText(t, s.call(t, app.ToolReadFile, a), true, "no limit will fit it: search for specific content instead")
	}
}

// The old wording for an empty file, an offset past the end, a missing file
// (with a similar name), a directory and a file over the absolute cap.
func TestReadOldWording(t *testing.T) {
	s := newSession(t)
	s.put(t, "empty.txt", "")
	s.put(t, "four.txt", "a\nb\nc\nd\n")
	s.put(t, "src/main.go", "package main\n")
	s.put(t, "huge.log", strings.Repeat("z", 16<<20+1))
	cwd := s.path(t, ".")
	for _, tc := range []struct {
		name    string
		args    map[string]any
		isError bool
		want    string
	}{
		{"empty", args("file_path", "empty.txt"), false, "Warning: the file exists but the contents are empty."},
		{"past end", args("file_path", "four.txt", "offset", 9), false,
			"Warning: the file exists but is shorter than the provided offset (9). The file has 4 lines."},
		{"offset 0 is 1", args("file_path", "four.txt", "offset", 0, "limit", 2), false, "1\ta\n2\tb"},
		{"missing", args("file_path", "nope.txt"), true, errText("File does not exist. Note: your current working directory is " + cwd + ".")},
		{"similar", args("file_path", "src/main.ts"), true,
			errText("File does not exist. Note: your current working directory is " + cwd + ". Did you mean src/main.go?")},
		{"directory", args("file_path", "src"), true, errText("src is a directory, not a file. Use exec_command with ls to list directory contents")},
		{"absolute cap", args("file_path", "huge.log", "limit", 1), true,
			errText("File content (16.0MB) exceeds maximum allowed size (16.0MB). Use exec_command with sed or head to read portions.")},
		{"negative offset", args("file_path", "four.txt", "offset", -1), true, errText("offset must not be negative")},
		{"zero limit", args("file_path", "four.txt", "limit", 0), true, errText("limit must be at least 1")},
		{"no path", args(), true, errText("file_path is required")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := s.call(t, app.ToolReadFile, tc.args)
			if o.IsError != tc.isError || text(o) != tc.want {
				t.Fatalf("got %q (IsError %v), want %q", text(o), o.IsError, tc.want)
			}
		})
	}
}

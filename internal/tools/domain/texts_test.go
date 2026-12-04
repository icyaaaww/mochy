package domain

import (
	"strings"
	"testing"
)

// Every model-facing text of the file tools against the old source,
// 5c7889d internal/tools, with the old format verbs filled in.
func TestTextsMatchOldSource(t *testing.T) {
	const cur = " (file state is current in your context \u2014 no need to Read it back)"
	for _, tc := range []struct {
		old  string // file:line in 5c7889d internal/tools
		got  string
		want string
	}{
		{"read_file.go:49", RepeatReadText, "Wasted call \u2014 file unchanged since your last Read. Refer to that earlier tool_result instead."},
		{"read truncation banner", mustPage(t, strings.Repeat(strings.Repeat("x", 1023)+"\n", 130), "f.txt", 1, 0),
			"[Truncated: PARTIAL view \u2014 f.txt (showing lines 1-119). Do NOT answer from this page alone if the answer may be further in the file. Call Read with offset=120 to continue.]"},
		{"read_file.go:87", ErrNoFilePath.Error(), "file_path is required"},
		{"read_file.go:93", ErrNegativeOffset.Error(), "offset must not be negative"},
		{"read_file.go:96", ErrLimitTooSmall.Error(), "limit must be at least 1"},
		{"read_file.go:114 (exec_command)", ReadDirError("d").Error(), "d is a directory, not a file. Use exec_command with ls to list directory contents"},
		{"space directory", SpaceDirError("space:/docs/", "docs").Error(), `space:/docs/ is a directory, not a file. Use cloud_tree with path "docs" to list its files`},
		{"read image over cap", FileTooLargeError(17 << 20).Error(),
			"Image file (17.0MB) exceeds maximum allowed size (16.0MB). Resize or compress the image before reading it."},
		{"read image over cap unknown size", FileTooLargeError(0).Error(),
			"Image file exceeds maximum allowed size (16.0MB). Resize or compress the image before reading it."},
		{"read_file.go:137", ReadBinaryError("a.dat").Error(), "This tool cannot read binary files. The file appears to be a binary .dat file. " +
			"Use a skill for this file type if one is available, or a shell command or script that can read the format."},
		{"read scan cap", ScanLimitError(MaxFileBytes, 500).Error(),
			"Scanned the first 16.0MB of the file without reaching or completing the requested lines (starting at line 500). " +
				"Use shell tools (e.g. head, sed, awk, or grep) to inspect content further into large files."},
		{"read_file.go:167", ReadEmptyText, "Warning: the file exists but the contents are empty."},
		{"read_file.go:173", ReadPastEndText(9, 4), "Warning: the file exists but is shorter than the provided offset (9). The file has 4 lines."},
		{"read line over cap", ErrLineTooLarge.Error(),
			"The line exceeds 120.0KB, more than a read can return \u2014 no limit will fit it: search for specific content instead."},
		{"edit_file.go:34", NoChangesText("f"), "No changes: f already has the requested content."},
		{"edit_file.go:72", ErrEditNoop.Error(), "No changes to make: old_string and new_string are exactly the same."},
		{"edit_file.go:79", DirError("d").Error(), "d is a directory, not a file"},
		{"edit_file.go:98", EditTooLargeError(17 << 20).Error(), "File is too large to edit (17.0MB). Maximum editable file size is 16.0MB."},
		{"edit_file.go:108", EditUTF16Error("u").Error(), "file appears to be UTF-16LE encoded: u. Editing UTF-16 files is not supported"},
		{"edit_file.go:112 (exec_command)", EditBinaryError("b").Error(), "binary file detected: b. Use exec_command with sed to edit"},
		{"edit_file.go:122", ErrFileExists.Error(), "Cannot create new file - file already exists."},
		{"edit_file.go:144-146", (&EditError{Kind: ErrEditNoMatch, Old: "\u00e9"}).Error(), "Not executed: String to replace not found in file.\n" +
			"String: \u00e9 (note: Edit also tried swapping \\uXXXX escapes and their characters; neither form matched, so the mismatch is " +
			"likely elsewhere in old_string. Re-read the file and copy the exact surrounding text.)"},
		{"edit_file.go:152", (&EditError{Kind: ErrEditAmbiguous, Matches: 2, Old: "a"}).Error(), "Not executed: Found 2 matches of the string " +
			"to replace, but replace_all is false. To replace all occurrences, set replace_all to true. To replace only one occurrence, " +
			"please provide more context to uniquely identify the instance.\nString: a"},
		{"edit_file.go:174", FileStateCurrent, cur},
		{"edit_file.go:187", FileNotExistError("/w", "/w/a.go").Error(), "File does not exist. Note: your current working directory is /w. Did you mean /w/a.go?"},
		{"glob.go:38", GlobText(nil, false), "No files found"},
		{"glob.go:42", GlobText([]string{"a"}, true), "a\n(Results are truncated. Consider using a more specific path or pattern.)"},
		{"grep.go:123", GrepText(GrepArgs{OutputMode: GrepContent, HeadLimit: ptr(1), Offset: ptr(1)}, "a\nb\nc\n", false),
			"b\n\n[Showing results with pagination = limit: 1, offset: 1]"},
		{"grep.go:142", GrepText(GrepArgs{OutputMode: GrepCount}, "a:2\n", false), "a:2\n\nFound 2 total occurrences across 1 file."},
		{"grep.go:162", GrepTruncatedNote, "\n\n(Search output was truncated at the size limit; results are incomplete. Use a more specific pattern, path or glob.)"},
		{"grep.go:342", GrepText(GrepArgs{OutputMode: GrepContent}, "", false), "No matches found."},
		{"output_storage.go:43", SpillNote, "\n\nOutputs over 30,000 bytes return a partial preview and, when a sandbox is available, a saved file " +
			"path. Use Read with offset/limit or Grep on that path to inspect omitted content. A saved result can still be incomplete when marked partial."},
		{"output_storage.go:153", UnsavedText("Shell", "x", UnsavedNoWorld)[strings.Index(UnsavedText("Shell", "x", UnsavedNoWorld), "\n\n[Output"):],
			"\n\n[Output exceeds the inline limit. Not saved: sandbox unavailable; enable a sandbox and Read/Grep tools to retrieve large results. " +
				"Remaining content is unavailable; retry with a narrower request.]"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", tc.old, tc.got, tc.want)
		}
	}
}

func mustPage(t *testing.T, text, display string, offset, limit int) string {
	t.Helper()
	p, err := ReadPage(strings.NewReader(text), display, offset, limit)
	if err != nil {
		t.Fatal(err)
	}
	return p.Text[strings.LastIndexByte(p.Text, '\n')+1:]
}

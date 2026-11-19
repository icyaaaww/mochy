package domain

import (
	"fmt"
	"strings"
)

// Texts of a Read without a numbered page (5c7889d read_file.go:165-172).
const ReadEmptyText = "Warning: the file exists but the contents are empty."

// ReadPastEndText answers an offset past the last line.
func ReadPastEndText(offset, lines int) string {
	return fmt.Sprintf("Warning: the file exists but is shorter than the provided offset (%d). The file has %d lines.", offset, lines)
}

// ErrRangeTooLarge is a chosen range, or a first line, over MaxReadContent.
//
//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
var ErrRangeTooLarge = fmt.Errorf("The requested line range contains over %s of text, more than a read can return. "+
	"Use a smaller limit — or, if a single line is this large, no limit will fit it: search for specific content instead.",
	FormatBytes(MaxReadContent))

// Page is a rendered Read of normalized text. Empty and PastEnd mark the
// two texts that record no page; Cut marks a Read from line 1 without
// limit that stopped at MaxReadContent.
type Page struct {
	Text    string
	Empty   bool
	PastEnd bool
	Cut     bool
}

// RenderPage numbers lines [offset, offset+limit) as cat -n does,
// "{n}\t{line}". A Read from line 1 without limit is cut to fit
// MaxReadContent and ends with the PARTIAL banner naming the next page; a
// chosen range must fit (5c7889d read_file.go:164-207).
func RenderPage(display, text string, offset, limit int) (Page, error) {
	lines := splitLines(text)
	switch {
	case len(lines) == 0:
		return Page{Text: ReadEmptyText, Empty: true}, nil
	case offset > len(lines):
		return Page{Text: ReadPastEndText(offset, len(lines)), PastEnd: true}, nil
	}
	want := len(lines) - (offset - 1)
	if limit > 0 {
		want = min(limit, want)
	}
	selected := lines[offset-1 : offset-1+want]
	ranged := offset != 1 || limit > 0
	n := linesWithinCap(selected)
	if n < len(selected) && (ranged || n == 0) {
		return Page{}, ErrRangeTooLarge
	}
	var b strings.Builder
	for i, line := range selected[:n] {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%d\t%s", offset+i, line)
	}
	end := offset - 1 + n
	if ranged || end == len(lines) {
		return Page{Text: b.String()}, nil
	}
	// A limit the next page can take; a line over the cap gets limit 1,
	// whose error says to search instead.
	next := max(linesWithinCap(lines[end:]), 1)
	fmt.Fprintf(&b, "\n[Truncated: PARTIAL view — %s: showing lines %d-%d of %d total. Call Read with offset=%d limit=%d "+
		"for the next page, or Grep to find a specific section. Do NOT answer from this page alone if the answer may be further in the file.]",
		display, offset, end, len(lines), end+1, next)
	return Page{Text: b.String(), Cut: true}, nil
}

// splitLines splits text into lines; a final newline adds no empty line.
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// linesWithinCap counts how many of lines fit in MaxReadContent.
func linesWithinCap(lines []string) int {
	size := 0
	for n, line := range lines {
		if size += len(line) + 1; size > MaxReadContent {
			return n
		}
	}
	return len(lines)
}

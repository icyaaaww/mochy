package domain

import (
	"fmt"
	"io/fs"
	"path"
	"strings"
	"unicode/utf8"
)

func invalidInput(format string, args ...any) error {
	return InputError{fmt.Errorf(format, args...)}
}

// ScopedPath is p cleaned within the root: an absolute path or one with a
// ".." segment is an InputError; one with a segment starting with "." is
// hidden, fs.ErrNotExist.
func ScopedPath(p string) (string, error) {
	if strings.HasPrefix(p, "/") || strings.ContainsRune(p, 0) {
		return "", invalidInput("path %q must stay within the memories root", p)
	}
	for part := range strings.SplitSeq(p, "/") {
		if part == ".." {
			return "", invalidInput("path %q must stay within the memories root", p)
		}
		if part != "." && strings.HasPrefix(part, ".") {
			return "", fmt.Errorf("path %q: %w", p, fs.ErrNotExist)
		}
	}
	p = path.Clean(p)
	if p == "." {
		p = ""
	}
	return p, nil
}

// TruncateTokens keeps s within about tokens tokens, cutting its middle and
// saying how much was cut.
func TruncateTokens(s string, tokens int) string {
	budget := max(tokens, 0) * 4
	if len(s) <= budget {
		return s
	}
	return s[:floorBoundary(s, budget/2)] + fmt.Sprintf("…%d tokens truncated…", (len(s)-budget+3)/4) + s[ceilBoundary(s, len(s)-(budget-budget/2)):]
}

// TruncateBytes keeps s within about budget bytes, cutting its middle and
// saying how many characters were cut.
func TruncateBytes(s string, budget int) string {
	if len(s) <= budget {
		return s
	}
	left, right := floorBoundary(s, budget/2), ceilBoundary(s, len(s)-(budget-budget/2))
	return s[:left] + fmt.Sprintf("…%d chars truncated…", utf8.RuneCountInString(s[left:right])) + s[right:]
}

func floorBoundary(s string, n int) int {
	n = min(n, len(s))
	for n > 0 && n < len(s) && !utf8.RuneStart(s[n]) {
		n--
	}
	return n
}

func ceilBoundary(s string, n int) int {
	for n < len(s) && !utf8.RuneStart(s[n]) {
		n++
	}
	return n
}

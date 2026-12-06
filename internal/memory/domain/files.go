package domain

import (
	"fmt"
	"io/fs"
	"path"
	"strings"
	"unicode"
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

// TruncateTokens keeps s within maxTokens as measured by EstimateTokens
// (accurate for both ASCII and CJK/non-ASCII runes), cutting the middle on
// rune boundaries and reporting omitted estimated tokens while preserving both
// head and tail.
func TruncateTokens(s string, maxTokens int) string {
	if maxTokens <= 0 || s == "" {
		return ""
	}
	total := EstimateTokens(s)
	if total <= maxTokens {
		return s
	}
	runes := []rune(s)
	markerUpper := EstimateTokens(fmt.Sprintf("…%d tokens truncated…", total))
	avail := maxTokens - markerUpper
	if avail <= 0 {
		return tokenPrefix(s, maxTokens)
	}
	headTarget := avail / 2
	tailTarget := avail - headTarget

	headEnd := 0
	var ha, hn int
	for i, r := range runes {
		if r < unicode.MaxASCII {
			ha++
		} else {
			hn++
		}
		if estimatedTokens(ha, hn) > headTarget {
			break
		}
		headEnd = i + 1
	}

	tailStart := len(runes)
	var ta, tn int
	for i := len(runes) - 1; i >= headEnd; i-- {
		if runes[i] < unicode.MaxASCII {
			ta++
		} else {
			tn++
		}
		if estimatedTokens(ta, tn) > tailTarget {
			break
		}
		tailStart = i
	}

	build := func(h, t int) string {
		omitted := max(EstimateTokens(string(runes[h:t])), 1)
		return string(runes[:h]) + fmt.Sprintf("…%d tokens truncated…", omitted) + string(runes[t:])
	}
	out := build(headEnd, tailStart)
	for EstimateTokens(out) > maxTokens && (headEnd > 0 || tailStart < len(runes)) {
		if headEnd > 0 && (len(runes)-tailStart <= headEnd || tailStart >= len(runes)) {
			headEnd--
		} else if tailStart < len(runes) {
			tailStart++
		}
		out = build(headEnd, tailStart)
	}
	if EstimateTokens(out) > maxTokens {
		return tokenPrefix(s, maxTokens)
	}
	return out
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

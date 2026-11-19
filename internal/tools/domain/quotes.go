package domain

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	leftSingle  = '\u2018'
	rightSingle = '\u2019'
	leftDouble  = '\u201c'
	rightDouble = '\u201d'
)

var straightQuotes = strings.NewReplacer(string(leftSingle), "'", string(rightSingle), "'",
	string(leftDouble), `"`, string(rightDouble), `"`)

// findQuoted finds search in content with curly quotes read as straight
// ones and returns the text as the file writes it, or "".
func findQuoted(content, search string) string {
	i := strings.Index(straightQuotes.Replace(content), straightQuotes.Replace(search))
	if i < 0 {
		return ""
	}
	start := origOffset(content, i)
	end := origOffset(content, i+len(straightQuotes.Replace(search)))
	return content[start:end]
}

// origOffset maps a byte offset in the straight-quoted form of s back to s.
func origOffset(s string, at int) int {
	norm, orig := 0, 0
	for norm < at && orig < len(s) {
		r, size := utf8.DecodeRuneInString(s[orig:])
		orig += size
		switch r {
		case leftSingle, rightSingle, leftDouble, rightDouble:
			norm++
		default:
			norm += size
		}
	}
	return orig
}

// keepQuoteStyle writes the straight quotes of new curly when the matched
// text actual uses curly quotes of that kind.
func keepQuoteStyle(old, actual, new string) string {
	if old == actual {
		return new
	}
	if strings.ContainsAny(actual, string([]rune{leftDouble, rightDouble})) {
		new = curly(new, '"', leftDouble, rightDouble)
	}
	if strings.ContainsAny(actual, string([]rune{leftSingle, rightSingle})) {
		new = curly(new, '\'', leftSingle, rightSingle)
	}
	return new
}

// curly replaces q by open or close from its context; a single quote
// between letters is an apostrophe.
func curly(s string, q, open, close rune) string {
	rs := []rune(s)
	for i, r := range rs {
		if r != q {
			continue
		}
		switch {
		case q == '\'' && i > 0 && i < len(rs)-1 && unicode.IsLetter(rs[i-1]) && unicode.IsLetter(rs[i+1]):
			rs[i] = close
		case opening(rs, i):
			rs[i] = open
		default:
			rs[i] = close
		}
	}
	return string(rs)
}

func opening(rs []rune, i int) bool {
	if i == 0 {
		return true
	}
	switch rs[i-1] {
	case ' ', '\t', '\n', '\r', '(', '[', '{', '\u2014', '\u2013':
		return true
	}
	return false
}

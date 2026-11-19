package domain

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

var unicodeEscape = regexp.MustCompile(`\\u[0-9a-fA-F]{4}`)

func hasNonASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return true
		}
	}
	return false
}

// unescape turns each \uXXXX into its character (pairing surrogates) and
// leaves an escaped backslash as it is.
func unescape(s string) string {
	var b strings.Builder
	var units []uint16
	flush := func() {
		b.WriteString(string(utf16.Decode(units)))
		units = units[:0]
	}
	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], `\\`) {
			flush()
			b.WriteString(`\\`)
			i += 2
			continue
		}
		if strings.HasPrefix(s[i:], `\u`) && i+6 <= len(s) {
			if v, err := strconv.ParseUint(s[i+2:i+6], 16, 16); err == nil {
				units = append(units, uint16(v))
				i += 6
				continue
			}
		}
		flush()
		b.WriteByte(s[i])
		i++
	}
	flush()
	return b.String()
}

func units(r rune) []uint16 { return utf16.Encode([]rune{r}) }

// escapedLen is the length of s with every non-ASCII UTF-16 unit as \uXXXX.
func escapedLen(s string) int {
	n := 0
	for _, r := range s {
		if r < utf8.RuneSelf {
			n++
		} else {
			n += 6 * len(units(r))
		}
	}
	return n
}

func backslashesBefore(s string, end int) int {
	n := 0
	for end-1-n >= 0 && s[end-1-n] == '\\' {
		n++
	}
	return n
}

// findEscaped finds search in content written with each non-ASCII
// character as an unescaped \uXXXX of either hex case. It returns the
// matched text only when that is also its first occurrence, which the
// replacement then uses.
func findEscaped(content, search string) string {
	if backslashesBefore(search, len(search))%2 == 1 {
		return ""
	}
	var pattern strings.Builder
	var escapes []int // offsets that must not follow an odd run of backslashes
	if strings.HasPrefix(search, `\`) {
		escapes = append(escapes, 0)
	}
	offset := 0
	for _, r := range search {
		if r < utf8.RuneSelf {
			pattern.WriteString(regexp.QuoteMeta(string(r)))
			offset++
			continue
		}
		for _, u := range units(r) {
			escapes = append(escapes, offset)
			pattern.WriteString(`\\u`)
			for _, h := range fmt.Sprintf("%04x", u) {
				if h >= 'a' {
					fmt.Fprintf(&pattern, "[%c%c]", h, h-'a'+'A')
				} else {
					pattern.WriteRune(h)
				}
			}
			offset += 6
		}
	}
	re, err := regexp.Compile(pattern.String())
	if err != nil {
		return ""
	}
	for start := 0; start <= len(content); {
		loc := re.FindStringIndex(content[start:])
		if loc == nil {
			return ""
		}
		at := start + loc[0]
		free := true
		for _, e := range escapes {
			free = free && backslashesBefore(content, at+e)%2 == 0
		}
		if free {
			m := content[at : start+loc[1]]
			if strings.Index(content, m) == at {
				return m
			}
			return ""
		}
		start = at + 1
	}
	return ""
}

// keepEscapeStyle writes new the way the file writes the characters that
// matching had to translate between \uXXXX and literal form: a known
// character keeps its hex, a new one takes the file's prevailing hex case.
func keepEscapeStyle(old, actual, new string) string {
	if old == actual {
		return new
	}
	if hasNonASCII(old) && escapedLen(old) == len(actual) && findEscaped(actual, old) != "" {
		hexOf := make(map[uint16]string)
		upper, lower, at := 0, 0, 0
		for _, r := range old {
			if r < utf8.RuneSelf {
				at++
				continue
			}
			for _, u := range units(r) {
				hex := actual[at+2 : at+6]
				hexOf[u] = hex
				for _, d := range hex {
					switch {
					case d >= 'a' && d <= 'f':
						lower++
					case d >= 'A' && d <= 'F':
						upper++
					}
				}
				at += 6
			}
		}
		var b strings.Builder
		for _, r := range new {
			if r < utf8.RuneSelf {
				b.WriteRune(r)
				continue
			}
			for _, u := range units(r) {
				hex, ok := hexOf[u]
				if !ok {
					hex = fmt.Sprintf("%04x", u)
					if upper > lower {
						hex = strings.ToUpper(hex)
					}
				}
				b.WriteString(`\u` + hex)
			}
		}
		return b.String()
	}
	if unicodeEscape.MatchString(old) && unescape(old) == actual {
		return unescape(new)
	}
	return new
}

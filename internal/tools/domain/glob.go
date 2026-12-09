package domain

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// GlobMaxResults is the most paths Glob returns (5c7889d glob.go:15).
const GlobMaxResults = 100

// GlobWalkLimit caps how many matching entries one world Glob asks FS.Walk to
// collect before stopping, keeping wire traffic bounded on huge trees while
// leaving headroom to sort by modification time before returning GlobMaxResults.
const GlobWalkLimit = 10_000

// GlobArgs are the arguments of Glob.
type GlobArgs struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
}

// ExpandBraces expands one level of {a,b} into one pattern per
// alternative; anything else is returned as it is (5c7889d glob.go:240-266).
func ExpandBraces(pattern string) []string {
	open := strings.IndexByte(pattern, '{')
	if open < 0 {
		return []string{pattern}
	}
	close := strings.IndexByte(pattern[open:], '}')
	if close < 0 {
		return []string{pattern}
	}
	close += open
	alts := strings.Split(pattern[open+1:close], ",")
	if len(alts) <= 1 {
		return []string{pattern}
	}
	out := make([]string, 0, len(alts))
	for _, a := range alts {
		out = append(out, pattern[:open]+a+pattern[close+1:])
	}
	return out
}

// GlobBaseDir splits a pattern into its static directory and the pattern
// relative to it; the directory is empty when there is none
// (5c7889d glob.go:270-302).
func GlobBaseDir(pattern string) (dir, rel string) {
	at := strings.IndexAny(pattern, "*?[{")
	if at < 0 {
		return path.Dir(pattern), path.Base(pattern)
	}
	sep := strings.LastIndexByte(pattern[:at], '/')
	switch sep {
	case -1:
		return "", pattern
	case 0:
		return "/", pattern[1:]
	}
	return pattern[:sep], pattern[sep+1:]
}

// AbsGlob splits an absolute pattern into the directory it searches and
// the pattern relative to it; ok is false for a relative pattern. A drive
// pattern (C:\src\*.go, a Windows machine's) is written with slashes
// first, as the machine reports its paths, and a drive's root keeps its
// slash (C:/).
func AbsGlob(pattern string) (dir, rel string, ok bool) {
	if isDrivePath(pattern) {
		pattern = strings.ReplaceAll(pattern, `\`, "/")
	} else if !path.IsAbs(pattern) {
		return "", "", false
	}
	dir, rel = GlobBaseDir(pattern)
	if isDrivePath(dir) && len(dir) == 2 {
		dir += "/"
	}
	return dir, rel, dir != ""
}

// GlobMatcher matches slash-separated paths relative to the search root
// against patterns, as rg --glob does: a pattern without "/" matches a
// name at any depth, "*" and "?" stay within a segment, "**" spans them.
type GlobMatcher struct{ res []*regexp.Regexp }

// NewGlobMatcher compiles patterns; an unclosed "{" is an error.
func NewGlobMatcher(patterns []string) (GlobMatcher, error) {
	var m GlobMatcher
	for _, p := range patterns {
		if p = strings.TrimSuffix(p, "/"); p == "" {
			continue
		}
		if strings.HasPrefix(p, "/") {
			p = p[1:]
		} else if !strings.Contains(p, "/") {
			p = "**/" + p
		}
		re, err := regexp.Compile(globRegexp(p))
		if err != nil {
			return GlobMatcher{}, fmt.Errorf("invalid glob %q: %w", p, err)
		}
		m.res = append(m.res, re)
	}
	return m, nil
}

// Match reports whether any pattern matches rel.
func (m GlobMatcher) Match(rel string) bool {
	for _, re := range m.res {
		if re.MatchString(rel) {
			return true
		}
	}
	return false
}

// Exprs returns the compiled RE2 pattern strings for pushdown to FS.Walk.
func (m GlobMatcher) Exprs() []string {
	out := make([]string, len(m.res))
	for i, re := range m.res {
		out[i] = re.String()
	}
	return out
}

// GlobText renders Glob's result (5c7889d glob.go:34-50).
func GlobText(files []string, truncated bool) string {
	s := "No files found"
	if len(files) > 0 {
		s = strings.Join(files, "\n")
	}
	if truncated {
		s += globTruncatedMark + " Consider using a more specific path or pattern.)"
	}
	return s
}

// globRegexp translates a slash-separated glob: "*" and "?" stay within a
// segment, "**" spans segments, "[...]" is a class, "{a,b}" an
// alternation, "\" escapes. An unclosed "{" fails to compile, as in rg
// (5c7889d fsearch/ignore.go:130-208).
func globRegexp(glob string) string {
	var b strings.Builder
	b.WriteString("^")
	alt := 0
	for i := 0; i < len(glob); i++ {
		c := glob[i]
		switch {
		case strings.HasPrefix(glob[i:], "**/"):
			b.WriteString("(?:.*/)?")
			i += 2
		case strings.HasPrefix(glob[i:], "/**") && i+3 == len(glob):
			b.WriteString("/.*")
			i += 2
		case strings.HasPrefix(glob[i:], "**"):
			b.WriteString(".*")
			i++
		case c == '*':
			b.WriteString("[^/]*")
		case c == '?':
			b.WriteString("[^/]")
		case c == '[':
			end := classEnd(glob, i)
			if end < 0 {
				b.WriteString(`\[`)
				continue
			}
			b.WriteString(globClass(glob[i+1 : end]))
			i = end
		case c == '{':
			alt++
			b.WriteString("(?:")
		case c == ',' && alt > 0:
			b.WriteByte('|')
		case c == '}' && alt > 0:
			alt--
			b.WriteByte(')')
		case c == '\\' && i+1 < len(glob):
			i++
			b.WriteString(regexp.QuoteMeta(glob[i : i+1]))
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	return b.String()
}

// globClass renders the body of a [...] class; "!" or "^" negates.
func globClass(class string) string {
	neg := ""
	if strings.HasPrefix(class, "!") || strings.HasPrefix(class, "^") {
		neg, class = "^", class[1:]
	}
	return "[" + neg + strings.ReplaceAll(class, `\`, `\\`) + "]"
}

// classEnd finds the "]" closing the class opened at i, or -1.
func classEnd(glob string, i int) int {
	j := i + 1
	if j < len(glob) && (glob[j] == '!' || glob[j] == '^') {
		j++
	}
	if j < len(glob) && glob[j] == ']' { // a leading ] is literal
		j++
	}
	for ; j < len(glob); j++ {
		if glob[j] == ']' {
			return j
		}
	}
	return -1
}

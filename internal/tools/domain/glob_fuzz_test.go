package domain

import "testing"

func FuzzGlob(f *testing.F) {
	for _, s := range []string{"", "**/*.go", "*.{go,mod}", "[", "a/**/b"} {
		f.Add(s, "src/a.go")
	}
	f.Fuzz(func(t *testing.T, pattern, name string) {
		matcher, err := NewGlobMatcher(ExpandBraces(pattern))
		if err != nil {
			return
		}
		matcher.Match(name)
	})
}

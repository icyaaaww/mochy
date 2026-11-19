package fsearch

import "testing"

func FuzzCompileRule(f *testing.F) {
	for _, s := range []string{"", "# comment", "!keep.go", "**/vendor/**", "[abc", "{a,b}.go", "/root/"} {
		f.Add(s, "src/example.go")
	}
	f.Fuzz(func(t *testing.T, line, path string) {
		rule, ok, err := compileRule(line)
		if err != nil || !ok {
			return
		}
		if rule.re == nil {
			t.Fatal("compiled rule has no matcher")
		}
		rule.re.MatchString(path)
	})
}

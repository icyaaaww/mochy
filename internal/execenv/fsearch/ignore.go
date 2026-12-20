package fsearch

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// rule is one gitignore-syntax line. For ignore files a plain line ignores
// and "!" re-includes; for overrides (rg --glob) a plain glob whitelists and
// "!" ignores. ignore holds the resolved meaning.
type rule struct {
	re      *regexp.Regexp
	ignore  bool
	dirOnly bool
}

// ruleSet holds the rules of one ignore file (or the overrides), matched
// against paths relative to base.
type ruleSet struct {
	base  string
	rules []rule
	// whitelist: overrides with a positive glob ignore every file none matches.
	whitelist bool
}

// verdict of a rule set for a path.
type verdict int

const (
	none verdict = iota
	ignored
	included
)

// match returns the verdict of the last rule matching path, as gitignore does.
func (s *ruleSet) match(path string, isDir bool) verdict {
	rel, err := filepath.Rel(s.base, path)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return none
	}
	rel = filepath.ToSlash(rel)
	for i := len(s.rules) - 1; i >= 0; i-- {
		r := s.rules[i]
		if r.dirOnly && !isDir {
			continue
		}
		if r.re.MatchString(rel) {
			if r.ignore {
				return ignored
			}
			return included
		}
	}
	if s.whitelist && !isDir {
		return ignored
	}
	return none
}

// parseRules compiles lines; override selects rg --glob semantics.
func parseRules(base string, lines []string, override bool) (*ruleSet, error) {
	s := &ruleSet{base: base}
	for _, line := range lines {
		r, ok, err := compileRule(line)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if override {
			r.ignore = !r.ignore
			if !r.ignore {
				s.whitelist = true
			}
		}
		s.rules = append(s.rules, r)
	}
	return s, nil
}

// compileRule parses one gitignore line; ok is false for blanks and comments.
// The returned rule ignores unless the line starts with "!".
func compileRule(line string) (rule, bool, error) {
	line = strings.TrimRight(line, "\r")
	// Trailing spaces are dropped unless escaped.
	for strings.HasSuffix(line, " ") && !strings.HasSuffix(line, `\ `) {
		line = line[:len(line)-1]
	}
	if line == "" || strings.HasPrefix(line, "#") {
		return rule{}, false, nil
	}
	r := rule{ignore: true}
	if strings.HasPrefix(line, "!") {
		r.ignore, line = false, line[1:]
	} else if strings.HasPrefix(line, `\!`) || strings.HasPrefix(line, `\#`) {
		line = line[1:]
	}
	if strings.HasSuffix(line, "/") {
		r.dirOnly, line = true, strings.TrimRight(line, "/")
	}
	if line == "" {
		return rule{}, false, nil
	}
	// A slash anywhere but the end anchors the pattern to base; otherwise
	// it matches a name at any depth.
	if strings.HasPrefix(line, "/") {
		line = line[1:]
	} else if !strings.Contains(line, "/") {
		line = "**/" + line
	}
	re, err := regexp.Compile(globRegexp(line))
	if err != nil {
		return rule{}, false, fmt.Errorf("invalid glob %q: %w", line, err)
	}
	r.re = re
	return r, true, nil
}

// globRegexp translates a slash-separated glob: "*" and "?" stay within a
// path segment, "**" spans segments, "[...]" is a class, "{a,b}" an
// alternation, "\" escapes. An unclosed "{" fails to compile, as in rg.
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
			class := glob[i+1 : end]
			b.WriteByte('[')
			if strings.HasPrefix(class, "!") || strings.HasPrefix(class, "^") {
				b.WriteByte('^')
				class = class[1:]
			}
			b.WriteString(strings.ReplaceAll(class, `\`, `\\`))
			b.WriteByte(']')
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

// walker visits regular files under root depth first in name order, without
// following symlinks. With useIgnore it honors .gitignore (inside a git
// repository), .git/info/exclude, .ignore and .rgignore like rg does;
// overrides take precedence over all of them, types come last.
type walker struct {
	ctx       context.Context
	root      string
	overrides *ruleSet
	types     *ruleSet
	useIgnore bool
}

func (w *walker) walk(visit func(path string, d fs.DirEntry) error) error {
	var stack []*ruleSet
	inRepo := false
	if w.useIgnore {
		stack, inRepo = ancestorRules(w.root)
	}
	return w.dir(w.root, stack, inRepo, visit)
}

func (w *walker) dir(dir string, stack []*ruleSet, inRepo bool, visit func(string, fs.DirEntry) error) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if dir == w.root {
			return err
		}
		return nil // unreadable subdirectory: skip, as rg does
	}
	if w.useIgnore {
		if !inRepo {
			inRepo = isRepoRoot(dir)
		}
		stack = append(stack[:len(stack):len(stack)], dirRules(dir, inRepo)...)
	}
	for _, d := range entries {
		path := filepath.Join(dir, d.Name())
		isDir := d.IsDir()
		if w.skip(path, isDir, stack) {
			continue
		}
		if isDir {
			if err := w.dir(path, stack, inRepo, visit); err != nil {
				return err
			}
			continue
		}
		if !d.Type().IsRegular() {
			continue
		}
		if err := visit(path, d); err != nil {
			return err
		}
	}
	return nil
}

func (w *walker) skip(path string, isDir bool, stack []*ruleSet) bool {
	if w.overrides != nil {
		switch w.overrides.match(path, isDir) {
		case ignored:
			return true
		case included:
			return false
		}
	}
	// The nearest ignore file with a verdict decides.
	for i := len(stack) - 1; i >= 0; i-- {
		if v := stack[i].match(path, isDir); v != none {
			if v == ignored {
				return true
			}
			break
		}
	}
	return !isDir && w.types != nil && w.types.match(path, false) == ignored
}

// ancestorRules loads the ignore files above root that apply to it: those of
// the enclosing git repository and any .ignore/.rgignore on the way.
func ancestorRules(root string) ([]*ruleSet, bool) {
	var dirs []string
	top := ""
	for d := filepath.Dir(root); ; d = filepath.Dir(d) {
		dirs = append(dirs, d)
		if top == "" && isRepoRoot(d) {
			top = d
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	inRepo := top != "" || isRepoRoot(root)
	var stack []*ruleSet
	for i := len(dirs) - 1; i >= 0; i-- { // outermost first
		d := dirs[i]
		within := top != "" && strings.HasPrefix(d+string(filepath.Separator), top+string(filepath.Separator))
		stack = append(stack, dirRules(d, within)...)
	}
	return stack, inRepo
}

func isRepoRoot(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

// dirRules loads one directory's ignore files, lowest precedence first.
func dirRules(dir string, inRepo bool) []*ruleSet {
	var names []string
	if inRepo {
		if isRepoRoot(dir) {
			names = append(names, filepath.Join(".git", "info", "exclude"))
		}
		names = append(names, ".gitignore")
	}
	names = append(names, ".ignore", ".rgignore")
	var out []*ruleSet
	for _, name := range names {
		if s := loadRules(dir, filepath.Join(dir, name)); s != nil {
			out = append(out, s)
		}
	}
	return out
}

func loadRules(base, file string) *ruleSet {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	s, err := parseRules(base, lines, false)
	if err != nil || len(s.rules) == 0 {
		return nil
	}
	return s
}

// typeGlobs maps rg --type names to glob lists.
var typeGlobs = map[string][]string{
	"astro":      {"*.astro"},
	"bash":       {"*.bash", "*.sh"},
	"c":          {"*.c", "*.h"},
	"clojure":    {"*.clj", "*.cljs", "*.cljc", "*.edn"},
	"cmake":      {"CMakeLists.txt", "*.cmake"},
	"config":     {"*.conf", "*.cfg", "*.ini", "*.toml", "*.yaml", "*.yml", "*.json"},
	"cpp":        {"*.cpp", "*.cc", "*.cxx", "*.hpp", "*.hh", "*.hxx", "*.h"},
	"cs":         {"*.cs"},
	"csharp":     {"*.cs"},
	"css":        {"*.css", "*.scss", "*.sass", "*.less"},
	"csv":        {"*.csv"},
	"dart":       {"*.dart"},
	"diff":       {"*.diff", "*.patch"},
	"docker":     {"Dockerfile", "Dockerfile.*", "*.dockerfile", "Containerfile", "Containerfile.*"},
	"dockerfile": {"Dockerfile", "Dockerfile.*", "*.dockerfile", "Containerfile", "Containerfile.*"},
	"elixir":     {"*.ex", "*.exs"},
	"env":        {".env", ".env.*"},
	"erlang":     {"*.erl", "*.hrl"},
	"fish":       {"*.fish"},
	"go":         {"*.go"},
	"gradle":     {"*.gradle", "*.gradle.kts"},
	"graphql":    {"*.graphql", "*.gql"},
	"groovy":     {"*.groovy", "*.gradle"},
	"haskell":    {"*.hs", "*.lhs"},
	"hcl":        {"*.hcl", "*.tf", "*.tfvars"},
	"html":       {"*.html", "*.htm"},
	"ini":        {"*.ini", "*.cfg"},
	"java":       {"*.java"},
	"js":         {"*.js", "*.jsx", "*.mjs", "*.cjs", "*.vue"},
	"json":       {"*.json"},
	"jsx":        {"*.jsx"},
	"kotlin":     {"*.kt", "*.kts"},
	"less":       {"*.less"},
	"lock":       {"*.lock", "package-lock.json", "pnpm-lock.yaml", "go.sum"},
	"log":        {"*.log"},
	"lua":        {"*.lua"},
	"make":       {"Makefile", "GNUmakefile", "makefile", "*.mk", "*.mak"},
	"markdown":   {"*.md", "*.markdown"},
	"md":         {"*.md", "*.markdown"},
	"nim":        {"*.nim"},
	"nix":        {"*.nix"},
	"ocaml":      {"*.ml", "*.mli"},
	"org":        {"*.org"},
	"patch":      {"*.diff", "*.patch"},
	"perl":       {"*.pl", "*.pm", "*.t"},
	"php":        {"*.php"},
	"proto":      {"*.proto"},
	"protobuf":   {"*.proto"},
	"py":         {"*.py", "*.pyi"},
	"python":     {"*.py", "*.pyi"},
	"r":          {"*.r", "*.R", "*.Rmd"},
	"rb":         {"*.rb"},
	"rs":         {"*.rs"},
	"rst":        {"*.rst"},
	"ruby":       {"*.rb"},
	"rust":       {"*.rs"},
	"sass":       {"*.sass"},
	"scala":      {"*.scala", "*.sc"},
	"scss":       {"*.scss"},
	"sh":         {"*.sh", "*.bash", "*.zsh"},
	"sql":        {"*.sql"},
	"svelte":     {"*.svelte"},
	"svg":        {"*.svg"},
	"swift":      {"*.swift"},
	"terraform":  {"*.tf", "*.tfvars", "*.hcl"},
	"tex":        {"*.tex", "*.sty", "*.cls", "*.bib"},
	"text":       {"*.txt"},
	"tf":         {"*.tf", "*.tfvars", "*.hcl"},
	"toml":       {"*.toml"},
	"ts":         {"*.ts", "*.tsx", "*.mts", "*.cts"},
	"tsx":        {"*.tsx"},
	"txt":        {"*.txt"},
	"typescript": {"*.ts", "*.tsx", "*.mts", "*.cts"},
	"vue":        {"*.vue"},
	"xml":        {"*.xml"},
	"yaml":       {"*.yaml", "*.yml"},
	"yml":        {"*.yaml", "*.yml"},
	"zig":        {"*.zig"},
	"zsh":        {"*.zsh"},
}

var errUnknownType = errors.New("unknown file type")

func typeRules(base, name string) (*ruleSet, error) {
	globs, ok := typeGlobs[name]
	if !ok {
		return nil, fmt.Errorf("%w %q: rg is not installed in this environment and the built-in search only knows common types; use glob instead", errUnknownType, name)
	}
	return parseRules(base, globs, true) // whitelist: other files are skipped
}

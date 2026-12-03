package archtest

import (
	"bufio"
	"errors"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// imp is one import. Module imports carry the module-relative path ("" is
// the root package); others keep the path as written.
type imp struct {
	path     string
	internal bool
}

// pkg holds the imports of one directory, split by whether they come from
// production files or _test.go files. testFiles keeps per-file imports of
// _test.go files for rules that ratchet individual test files.
type pkg struct {
	prod      map[imp]bool
	test      map[imp]bool
	testFiles map[string]map[imp]bool
}

// module is every package of the module, keyed by module-relative path.
type module struct {
	path string
	pkgs map[string]*pkg
}

// load parses the imports of every .go file under root with go/parser,
// test files and files behind build tags included, so nothing escapes the
// rules through a tag or a test.
func load(root string) (*module, error) {
	modPath, err := modulePath(filepath.Join(root, "go.mod"))
	if err != nil {
		return nil, err
	}
	m := &module{path: modPath, pkgs: map[string]*pkg{}}
	fset := token.NewFileSet()
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != root && (skipDir(d.Name()) || nestedModule(p)) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, filepath.Dir(p))
		if err != nil {
			return err
		}
		pk := m.pkg(logical(strings.TrimPrefix(rel, ".")))
		set := pk.prod
		var fileSet map[imp]bool
		if strings.HasSuffix(p, "_test.go") {
			set = pk.test
			base := filepath.Base(p)
			fileSet = pk.testFiles[base]
			if fileSet == nil {
				fileSet = map[imp]bool{}
				pk.testFiles[base] = fileSet
			}
		}
		for _, spec := range f.Imports {
			ip, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			im := m.rel(ip)
			set[im] = true
			if fileSet != nil {
				fileSet[im] = true
			}
		}
		return nil
	})
	return m, err
}

// skipDir mirrors the go tool: these directories hold no packages.
func skipDir(name string) bool {
	return name == "testdata" || name == "vendor" ||
		strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
}

// nestedModule reports whether dir has its own go.mod; like the go tool, its
// packages belong to that module (difftest, scripts/guard/singleimpl), not
// this one.
func nestedModule(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "go.mod"))
	return err == nil
}

func (m *module) pkg(rel string) *pkg {
	if p, ok := m.pkgs[rel]; ok {
		return p
	}
	p := &pkg{prod: map[imp]bool{}, test: map[imp]bool{}, testFiles: map[string]map[imp]bool{}}
	m.pkgs[rel] = p
	return p
}

func (m *module) rel(importPath string) imp {
	if importPath == m.path {
		return imp{path: "", internal: true}
	}
	if r, ok := strings.CutPrefix(importPath, m.path+"/"); ok {
		return imp{path: logical(r), internal: true}
	}
	return imp{path: importPath}
}

var errNoModule = errors.New("archtest: go.mod has no module line")

func modulePath(gomod string) (string, error) {
	f, err := os.Open(gomod)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if r, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "module "); ok {
			return strings.Trim(strings.TrimSpace(r), `"`), nil
		}
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	return "", errNoModule
}

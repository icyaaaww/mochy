// Package skilldir reads the deployment's local skill directories as
// agent/app.GlobalSkills. Open keeps every configured path (even one absent at
// startup) and serves live updates with a (mtime, size) cache.
package skilldir

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/mochyai/mochy/internal/agent/app"
	"github.com/mochyai/mochy/internal/agent/domain"
)

type fileSig struct {
	mtimeNano int64
	size      int64
}

type cachedEntry struct {
	sig      fileSig
	ok       bool
	skill    domain.Skill
	content  []byte
	warnings []app.SkillProblem
	problem  app.SkillProblem
}

type fsOps struct {
	readDir  func(string) ([]os.DirEntry, error)
	stat     func(string) (os.FileInfo, error)
	readFile func(string) ([]byte, error)
}

func defaultOps() fsOps {
	return fsOps{readDir: os.ReadDir, stat: os.Stat, readFile: os.ReadFile}
}

// Dir is the global skill catalog watching configured local directories live
// with a (mtime, size) cache.
type Dir struct {
	mu       sync.Mutex
	dirs     []string
	ops      fsOps
	cache    map[string]cachedEntry
	problems []app.SkillProblem
}

var _ app.GlobalSkills = (*Dir)(nil)

// skipDirs are never skills.
var skipDirs = []string{".git", "node_modules", "vendor", "__pycache__", ".cache"}

// resourceDirs are the skill subdirectories whose files activation lists.
var resourceDirs = []string{"scripts", "references", "assets"}

// Open configures the comma-separated SKILLS_DIRS paths for live scanning.
// Every non-empty path is retained even if it does not yet exist on disk, so
// directories created later are discovered without a restart; a later
// directory's skill replaces an earlier one of the same name.
func Open(dirs string) *Dir {
	var paths []string
	for _, d := range strings.Split(dirs, ",") {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		abs, err := filepath.Abs(d)
		if err != nil {
			continue
		}
		paths = append(paths, abs)
	}
	dir := &Dir{
		dirs:  paths,
		ops:   defaultOps(),
		cache: make(map[string]cachedEntry),
	}
	dir.mu.Lock()
	dir.refreshLocked()
	dir.mu.Unlock()
	return dir
}

// refreshLocked scans configured local directories using only ReadDir and
// Stat("<dir>/SKILL.md"), skipping ReadFile and YAML parsing when (mtime, size)
// matches the cache. Resource subdirectories are left for on-demand loading.
func (d *Dir) refreshLocked() []app.SkillFile {
	var files []app.SkillFile
	var problems []app.SkillProblem
	seen := make(map[string]bool)

	for _, rootDir := range d.dirs {
		st, err := d.ops.stat(rootDir)
		if err != nil || !st.IsDir() {
			continue
		}
		entries, err := d.ops.readDir(rootDir)
		if err != nil {
			problems = append(problems, app.SkillProblem{Source: domain.SourceGlobal, Err: err})
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || slices.Contains(skipDirs, e.Name()) {
				continue
			}
			dirName := e.Name()
			mdPath := filepath.Join(rootDir, dirName, "SKILL.md")
			info, err := d.ops.stat(mdPath)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				problems = append(problems, app.SkillProblem{Name: domain.SkillName(dirName), Source: domain.SourceGlobal, Err: err})
				continue
			}
			seen[mdPath] = true
			sig := fileSig{mtimeNano: info.ModTime().UnixNano(), size: info.Size()}
			entry, hit := d.cache[mdPath]
			if !hit || entry.sig != sig {
				loaded, ok, readErr := d.readEntryLocked(mdPath, dirName, sig)
				if readErr != nil {
					problems = append(problems, app.SkillProblem{Name: domain.SkillName(dirName), Source: domain.SourceGlobal, Err: readErr})
					continue
				}
				if !ok {
					delete(seen, mdPath)
					continue
				}
				d.cache[mdPath] = loaded
				entry = loaded
			}
			if !entry.ok {
				problems = append(problems, entry.problem)
				continue
			}
			problems = append(problems, entry.warnings...)
			basePath := filepath.Join(rootDir, dirName)
			parsed := entry.skill
			f := app.SkillFile{
				Name:          entry.skill.Name,
				Content:       entry.content,
				BasePath:      basePath,
				Parsed:        &parsed,
				LoadResources: func() []string { return d.loadLocalResources(basePath) },
			}
			if i := slices.IndexFunc(files, func(x app.SkillFile) bool { return x.Name == entry.skill.Name }); i >= 0 {
				problems = append(problems, app.SkillProblem{Name: entry.skill.Name, Source: domain.SourceGlobal,
					Err: fmt.Errorf("%w: %q at %s overrides %s", domain.ErrSkillWarning, entry.skill.Name, basePath, files[i].BasePath)})
				files = slices.Delete(files, i, i+1)
			}
			files = append(files, f)
		}
	}

	for k := range d.cache {
		if !seen[k] {
			delete(d.cache, k)
		}
	}
	slices.SortFunc(files, func(a, b app.SkillFile) int { return strings.Compare(string(a.Name), string(b.Name)) })
	d.problems = problems
	return files
}

// readEntryLocked reads and parses a single SKILL.md on cache miss. Parse
// failures are returned as cachedEntry{ok: false} so unchanged broken files
// are not re-read on every catalog check; transient OS read errors are
// returned via readErr and not cached.
func (d *Dir) readEntryLocked(mdPath, dirName string, sig fileSig) (cachedEntry, bool, error) {
	b, err := d.ops.readFile(mdPath)
	if errors.Is(err, os.ErrNotExist) {
		return cachedEntry{}, false, nil
	}
	if err != nil {
		return cachedEntry{}, false, err
	}
	s, err := app.ParseSkill(domain.SourceGlobal, b)
	if err != nil {
		return cachedEntry{
			sig:     sig,
			ok:      false,
			problem: app.SkillProblem{Name: domain.SkillName(dirName), Source: domain.SourceGlobal, Err: err},
		}, true, nil
	}
	var warns []app.SkillProblem
	for _, w := range app.SkillWarnings(dirName, s, b) {
		warns = append(warns, app.SkillProblem{Name: s.Name, Source: domain.SourceGlobal, Err: w})
	}
	return cachedEntry{
		sig:      sig,
		ok:       true,
		skill:    s,
		content:  b,
		warnings: warns,
	}, true, nil
}

// loadLocalResources lists resource files under scripts/, references/, and
// assets/ for a local skill directory on demand.
func (d *Dir) loadLocalResources(basePath string) []string {
	d.mu.Lock()
	readDir := d.ops.readDir
	d.mu.Unlock()
	var out []string
	for _, rd := range resourceDirs {
		entries, err := readDir(filepath.Join(basePath, rd))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				out = append(out, path.Join(rd, e.Name()))
			}
		}
	}
	return out
}

// List returns every loaded skill in name order; each SkillFile holds fresh
// copies for the caller. It refreshes via Stat + (mtime, size) cache with zero
// file reads on unchanged skills.
func (d *Dir) List() []app.SkillFile {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	out := d.refreshLocked()
	d.mu.Unlock()
	return out
}

// Problems are the skills left out or warned on during the latest scan.
func (d *Dir) Problems() []app.SkillProblem {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	out := slices.Clone(d.problems)
	d.mu.Unlock()
	return out
}

// Package skilldir scans the global skill directories once at startup and
// serves them from memory as agent/app.GlobalSkills.
package skilldir

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mochyai/mochy/internal/agent/app"
	"github.com/mochyai/mochy/internal/agent/domain"
)

// Root is one skill directory: FS holds <name>/SKILL.md entries and Base
// is where FS lives, the prefix of every skill's BasePath. Base may be
// empty for an embedded tree, which then gives the model no directory.
type Root struct {
	FS   fs.FS
	Base string
}

// Dir is the scanned global catalog; it never changes after Scan.
type Dir struct {
	files    []app.SkillFile
	problems []app.SkillProblem
}

var _ app.GlobalSkills = (*Dir)(nil)

// skipDirs are never skills.
var skipDirs = []string{".git", "node_modules", "vendor", "__pycache__", ".cache"}

// resourceDirs are the skill subdirectories whose files activation lists.
var resourceDirs = []string{"scripts", "references", "assets"}

// Open scans the comma-separated SKILLS_DIRS value. A directory that does
// not exist is skipped; a later directory's skill replaces an earlier one
// of the same name.
func Open(dirs string) *Dir {
	var roots []Root
	for _, d := range strings.Split(dirs, ",") {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		abs, err := filepath.Abs(d)
		if err != nil {
			continue
		}
		if st, err := os.Stat(abs); err != nil || !st.IsDir() {
			continue
		}
		roots = append(roots, Root{FS: os.DirFS(abs), Base: abs})
	}
	return Scan(roots...)
}

// Scan reads every root. It never fails: a skill that cannot be read or
// whose SKILL.md does not parse is left out and reported by Problems, and
// one that loads but breaks a soft rule is reported with an error wrapping
// domain.ErrSkillWarning.
func Scan(roots ...Root) *Dir {
	d := &Dir{}
	for _, r := range roots {
		entries, err := fs.ReadDir(r.FS, ".")
		if err != nil {
			d.problems = append(d.problems, app.SkillProblem{Source: domain.SourceGlobal, Err: err})
			continue
		}
		for _, e := range entries {
			if e.IsDir() && !slices.Contains(skipDirs, e.Name()) {
				d.add(r, e.Name())
			}
		}
	}
	slices.SortFunc(d.files, func(a, b app.SkillFile) int { return strings.Compare(string(a.Name), string(b.Name)) })
	return d
}

// add loads one skill directory, under the name its manifest declares;
// one replacing an earlier skill of that name is reported, as the old
// loader logged the collision.
func (d *Dir) add(r Root, dir string) {
	b, err := fs.ReadFile(r.FS, path.Join(dir, "SKILL.md"))
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	var s domain.Skill
	if err == nil {
		s, err = app.ParseSkill(domain.SourceGlobal, b)
	}
	if err != nil {
		d.problems = append(d.problems, app.SkillProblem{Name: domain.SkillName(dir), Source: domain.SourceGlobal, Err: err})
		return
	}
	for _, w := range app.SkillWarnings(dir, s, b) {
		d.problems = append(d.problems, app.SkillProblem{Name: s.Name, Source: domain.SourceGlobal, Err: w})
	}
	f := app.SkillFile{Name: s.Name, Content: b, Resources: resources(r.FS, dir)}
	if r.Base != "" {
		f.BasePath = filepath.Join(r.Base, dir)
	}
	if i := slices.IndexFunc(d.files, func(x app.SkillFile) bool { return x.Name == s.Name }); i >= 0 {
		d.problems = append(d.problems, app.SkillProblem{Name: s.Name, Source: domain.SourceGlobal,
			Err: fmt.Errorf("%w: %q at %s overrides %s", domain.ErrSkillWarning, s.Name, path.Join(r.Base, dir), d.files[i].BasePath)})
		d.files = slices.Delete(d.files, i, i+1)
	}
	d.files = append(d.files, f)
}

// resources lists the files directly under a skill's resource directories,
// relative to the skill directory.
func resources(fsys fs.FS, dir string) []string {
	var out []string
	for _, rd := range resourceDirs {
		entries, err := fs.ReadDir(fsys, path.Join(dir, rd))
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

// List returns every loaded skill in name order; the slice is a copy.
func (d *Dir) List() []app.SkillFile {
	out := make([]app.SkillFile, len(d.files))
	for i, f := range d.files {
		f.Resources = slices.Clone(f.Resources)
		out[i] = f
	}
	return out
}

// Problems are the skills Scan left out, as warnings for the operator.
func (d *Dir) Problems() []app.SkillProblem { return slices.Clone(d.problems) }

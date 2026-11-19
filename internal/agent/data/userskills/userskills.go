// Package userskills is agent's UserSkills on the owner's cloud space in
// files: one directory per skill holding SKILL.md (old
// biz.UserSkillsPrefix).
package userskills

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// userSkillsDir is where an owner's skills live in the cloud space.
const userSkillsDir = ".agents/skills"

// skillResourceDirs are the resource directories listed with a skill.
var skillResourceDirs = []string{"scripts", "references", "assets"}

// Skills lists the owner's skills. A skill's name is the one its SKILL.md
// declares, else its directory's (old DiscoverSkillsFromBlob); BasePath is
// its directory's files:// path, so the model reads a resource with Read.
type Skills struct {
	list *filesapp.ListSpace
	read *filesapp.ReadEntry
}

func New(list *filesapp.ListSpace, read *filesapp.ReadEntry) *Skills {
	return &Skills{list: list, read: read}
}

// List reads every skill directory's SKILL.md; of two declaring one name
// the later directory is kept.
func (u *Skills) List(ctx context.Context, owner kernel.OwnerID) ([]agentapp.SkillFile, error) {
	root, err := filesdomain.ParseDir(userSkillsDir)
	if err != nil {
		return nil, err
	}
	byDir := map[string]*agentapp.SkillFile{}
	var dirs []string
	for cursor := ""; ; {
		l, err := u.list.Do(ctx, filesdomain.Actor{Owner: owner}, root, cursor, filesapp.MaxListLimit)
		if err != nil {
			return nil, err
		}
		for _, e := range l.Entries {
			dir, rest, ok := strings.Cut(strings.TrimPrefix(e.Path.String(), userSkillsDir+"/"), "/")
			if !ok {
				continue
			}
			f := byDir[dir]
			if f == nil {
				f = &agentapp.SkillFile{BasePath: toolsdomain.FilesScheme + userSkillsDir + "/" + dir}
				byDir[dir] = f
				dirs = append(dirs, dir)
			}
			if res, _, deeper := strings.Cut(rest, "/"); deeper && slices.Contains(skillResourceDirs, res) {
				f.Resources = append(f.Resources, rest)
			}
		}
		if cursor = l.Next; cursor == "" {
			break
		}
	}
	var out []agentapp.SkillFile
	for _, dir := range dirs {
		b, ok, err := u.manifest(ctx, owner, dir)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		f := byDir[dir]
		f.Content = b
		if f.Name = agentapp.SkillManifestName(b); f.Name == "" {
			f.Name = agentdomain.SkillName(dir)
		}
		out = slices.DeleteFunc(out, func(x agentapp.SkillFile) bool { return x.Name == f.Name })
		out = append(out, *f)
	}
	return out, nil
}

// manifest is the SKILL.md of the owner's skill directory dir.
func (u *Skills) manifest(ctx context.Context, owner kernel.OwnerID, dir string) ([]byte, bool, error) {
	p, err := filesdomain.ParsePath(userSkillsDir + "/" + dir + "/SKILL.md")
	if err != nil {
		return nil, false, nil
	}
	_, rc, err := u.read.Do(ctx, filesdomain.Actor{Owner: owner}, p, 0, filesapp.WholeFile)
	if errors.Is(err, filesdomain.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	return b, err == nil, err
}

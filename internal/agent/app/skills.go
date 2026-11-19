package app

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tool"
)

// SkillProblem is a skill file that did not parse, shown next to the list.
type SkillProblem struct {
	Name   domain.SkillName
	Source domain.SkillSource
	Err    error
}

// ListSkills lists the skills an owner can see, user shadowing global.
type ListSkills struct {
	global GlobalSkills
	user   UserSkills
}

func NewListSkills(g GlobalSkills, u UserSkills) *ListSkills {
	return &ListSkills{global: g, user: u}
}

// Do never fails on the user listing: when it does, the global catalog is
// returned with the failure as a problem of the user source.
func (u *ListSkills) Do(ctx context.Context, p kernel.Principal) ([]domain.Skill, []SkillProblem, error) {
	global, problems := parseAll(u.global.List(), domain.SourceGlobal)
	files, err := u.user.List(ctx, p.Owner)
	if err != nil {
		slog.WarnContext(ctx, "agent: list user skills", "owner", p.Owner, "err", err)
		return domain.MergeCatalog(global, nil), append(problems, SkillProblem{Source: domain.SourceUser, Err: err}), nil
	}
	user, up := parseAll(files, domain.SourceUser)
	return domain.MergeCatalog(global, user), append(problems, up...), nil
}

func parseAll(files []SkillFile, src domain.SkillSource) ([]domain.Skill, []SkillProblem) {
	var ok []domain.Skill
	var bad []SkillProblem
	for _, f := range files {
		s, err := ParseSkill(src, f.Content)
		if err != nil {
			bad = append(bad, SkillProblem{Name: f.Name, Source: src, Err: err})
			continue
		}
		ok = append(ok, s)
	}
	return ok, bad
}

// skillReader reads skills from either source.
type skillReader struct {
	global GlobalSkills
	user   UserSkills
}

// files is src's listing for owner.
func (r skillReader) files(ctx context.Context, owner kernel.OwnerID, src domain.SkillSource) ([]SkillFile, error) {
	if src == domain.SourceGlobal {
		return r.global.List(), nil
	}
	return r.user.List(ctx, owner)
}

// find is the file of the skill named name in files, its declared name.
func find(files []SkillFile, name domain.SkillName) (SkillFile, bool) {
	i := slices.IndexFunc(files, func(f SkillFile) bool { return f.Name == name })
	if i < 0 {
		return SkillFile{}, false
	}
	return files[i], true
}

// file is the current file of src's skill name; ok is false when src has
// none.
func (r skillReader) file(ctx context.Context, owner kernel.OwnerID, src domain.SkillSource, name domain.SkillName) (SkillFile, bool, error) {
	files, err := r.files(ctx, owner, src)
	if err != nil {
		return SkillFile{}, false, err
	}
	f, ok := find(files, name)
	return f, ok, nil
}

// catalogOf parses only the named skills, a user one shadowing a global
// one, from one listing of each source. A failing user listing falls back to
// global skills and surfaces only when a requested skill is absent from both.
func (r skillReader) catalogOf(ctx context.Context, owner kernel.OwnerID, names []domain.SkillName) ([]domain.Skill, error) {
	if len(names) == 0 {
		return nil, nil
	}
	user, userErr := r.user.List(ctx, owner)
	if userErr != nil {
		slog.WarnContext(ctx, "agent: list user skills", "owner", owner, "err", userErr)
	}
	global := r.global.List()
	var out []domain.Skill
	for _, n := range names {
		f, ok := find(user, n)
		src := domain.SourceUser
		if !ok {
			f, ok = find(global, n)
			src = domain.SourceGlobal
		}
		if !ok {
			if userErr != nil {
				return nil, userErr
			}
			continue
		}
		s, err := ParseSkill(src, f.Content)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return domain.MergeCatalog(nil, out), nil
}

// Activation is what activating a skill gives the model: its body, and
// where its directory and resource files are.
type Activation struct {
	Name      domain.SkillName
	Body      string
	BasePath  string
	Resources []string
}

// ActivateSkill returns the body of a skill pinned in sel as it was at
// admission: the run keeps the skill it started with (old injectSkills and
// skill_tool.go). A pin written before bodies were frozen has none; its
// current content is served while it still has the pinned hash.
type ActivateSkill struct{ skills skillReader }

func NewActivateSkill(g GlobalSkills, u UserSkills) *ActivateSkill {
	return &ActivateSkill{skills: skillReader{g, u}}
}

func (u *ActivateSkill) Do(ctx context.Context, owner kernel.OwnerID, sel tool.Selection, name domain.SkillName) (string, error) {
	a, err := u.Load(ctx, owner, sel, name)
	return a.Body, err
}

// Load is Do with the skill's location: its directory and resource files
// as its source lists them now.
func (u *ActivateSkill) Load(ctx context.Context, owner kernel.OwnerID, sel tool.Selection, name domain.SkillName) (Activation, error) {
	raw, ok := sel.SkillPins[string(name)]
	if !ok {
		return Activation{}, fmt.Errorf("%w: %q is not pinned", domain.ErrUnknownSkill, name)
	}
	pin, err := decodePin(name, raw)
	if err != nil {
		return Activation{}, err
	}
	body := pin.Body
	if body == "" {
		if body, err = u.current(ctx, owner, pin); err != nil {
			return Activation{}, err
		}
	}
	f, _, err := u.skills.file(ctx, owner, pin.Source, name)
	return Activation{Name: name, Body: body, BasePath: f.BasePath, Resources: slices.Clone(f.Resources)}, err
}

// current is the body of pin's skill as it is now, provided it still has
// the pinned hash.
func (u *ActivateSkill) current(ctx context.Context, owner kernel.OwnerID, pin domain.SkillPin) (string, error) {
	f, ok, err := u.skills.file(ctx, owner, pin.Source, pin.Name)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("%w: %q", domain.ErrSkillChanged, pin.Name)
	}
	cur, err := ParseSkill(pin.Source, f.Content)
	if err != nil {
		return "", err
	}
	if _, err := domain.CheckActivation(domain.RunConfig{Skills: []domain.SkillPin{pin}}, pin.Name, cur); err != nil {
		return "", err
	}
	return cur.Body, nil
}

// SkillDetail is the old Tier 2 skill detail.
type SkillDetail struct {
	Name          domain.SkillName
	Description   string
	Instruction   string
	BasePath      string
	License       string
	Compatibility string
	Metadata      map[string]string
	AllowedTools  []string
	Resources     []string
}

// Get is the detail of the skill name the owner sees, user shadowing
// global (old skill_handler.go getSkill); ErrUnknownSkill when none is.
func (u *ListSkills) Get(ctx context.Context, p kernel.Principal, name domain.SkillName) (SkillDetail, error) {
	r := skillReader{u.global, u.user}
	var userErr error
	for _, src := range []domain.SkillSource{domain.SourceUser, domain.SourceGlobal} {
		f, ok, err := r.file(ctx, p.Owner, src, name)
		if err != nil {
			if src == domain.SourceUser {
				slog.WarnContext(ctx, "agent: list user skills", "owner", p.Owner, "err", err)
				userErr = err
				continue
			}
			return SkillDetail{}, err
		}
		if !ok {
			continue
		}
		s, err := ParseSkill(src, f.Content)
		if err != nil {
			return SkillDetail{}, err
		}
		m, err := ParseSkillManifest(f.Content)
		if err != nil {
			return SkillDetail{}, err
		}
		return SkillDetail{Name: name, Description: s.Description, Instruction: s.Body, BasePath: f.BasePath,
			License: m.License, Compatibility: m.Compatibility, Metadata: m.Metadata,
			AllowedTools: domain.ParseAllowedTools(s.AllowedTools), Resources: slices.Clone(f.Resources)}, nil
	}
	if userErr != nil {
		return SkillDetail{}, userErr
	}
	return SkillDetail{}, fmt.Errorf("%w: %q", domain.ErrUnknownSkill, name)
}

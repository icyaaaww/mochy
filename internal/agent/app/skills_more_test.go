package app

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

var errListing = errors.New("fake: listing failed")

// countingUser counts the listings of the user skills and can fail them.
type countingUser struct {
	fakeUser
	lists    int
	failList bool
}

func (u *countingUser) List(c context.Context, o kernel.OwnerID) ([]SkillFile, error) {
	u.lists++
	if u.failList {
		return nil, errListing
	}
	return u.fakeUser.List(c, o)
}

// Agent row 33: nil and [] skills pin nothing, offer no activation and read
// no user store.
func TestEmptySkillsReadNoStore(t *testing.T) {
	for _, skills := range [][]domain.SkillName{nil, {}} {
		e := newEnv()
		u := &countingUser{fakeUser: e.user}
		in := domain.Spec{Mode: domain.ModeAgent, Model: "m1", Instructions: "keep", Skills: skills}
		r, err := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, e.global, u).Do(ctx, "alice", domain.AgentChoice{Inline: &in}, domain.RunOverrides{})
		if err != nil {
			t.Fatal(err)
		}
		cfg, _ := DecodeRunConfig(r.Snapshot)
		if len(r.Selection.SkillPins) != 0 || cfg.Instructions != "keep" || u.lists != 0 {
			t.Fatalf("skills %v: selection %+v, store calls %d", skills, r.Selection, u.lists)
		}
	}
}

// Resolving several selected skills lists the user source once, as the old
// MergeSkills discovered once per run; a user skill shadows the global one
// of its name.
func TestResolveListsUserSkillsOnce(t *testing.T) {
	e := newEnv()
	u := &countingUser{fakeUser: e.user}
	in := domain.Spec{Mode: domain.ModeAgent, Model: "m1", Skills: []domain.SkillName{"pdf", "sql"}}
	r, err := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, e.global, u).Do(ctx, "alice", domain.AgentChoice{Inline: &in}, domain.RunOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	pins, err := PinnedSkills(r.Selection)
	if err != nil || len(pins) != 2 || pins[0].Source != domain.SourceUser || pins[1].Source != domain.SourceGlobal || u.lists != 1 {
		t.Fatalf("pins %+v %v, listings %d", pins, err, u.lists)
	}
}

// Agent row 34: another user's private skill is refused at save and at run.
func TestOtherUsersSkillRefused(t *testing.T) {
	e := newEnv()
	e.user["bob"] = map[domain.SkillName]string{"private": skillMD("private", "bob only")}
	s := spec("A")
	s.Skills = []domain.SkillName{"private"}
	if _, err := NewCreatePreset(fakePresets{e.w}, e.models, e.groups, e.global, e.user).Do(ctx, alice, "p1", s); !errors.Is(err, domain.ErrUnknownSkill) {
		t.Fatalf("create = %v, want ErrUnknownSkill", err)
	}
	s.Skills = []domain.SkillName{"sql", "pdf"}
	if _, err := NewCreatePreset(fakePresets{e.w}, e.models, e.groups, e.global, e.user).Do(ctx, alice, "p1", s); err != nil {
		t.Fatalf("create with own and global skills = %v", err)
	}
	in := domain.Spec{Mode: domain.ModeAgent, Model: "m1", Skills: []domain.SkillName{"private"}}
	_, err := e.resolver().Do(ctx, "alice", domain.AgentChoice{Inline: &in}, domain.RunOverrides{})
	if !errors.Is(err, domain.ErrUnknownSkill) {
		t.Fatalf("resolve = %v, want ErrUnknownSkill", err)
	}
	ok := domain.Spec{Mode: domain.ModeAgent, Model: "m1", Skills: []domain.SkillName{"sql", "pdf"}}
	if _, err := e.resolver().Do(ctx, "alice", domain.AgentChoice{Inline: &ok}, domain.RunOverrides{}); err != nil {
		t.Fatalf("own and global skills = %v", err)
	}
}

// Agent row 38: a user skill shadows the global one, and a failing user
// listing still returns the global catalog.
func TestListSkillsUserFailureKeepsGlobal(t *testing.T) {
	e := newEnv()
	u := &countingUser{fakeUser: e.user, failList: true}
	skills, problems, err := NewListSkills(e.global, u).Do(ctx, alice)
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 2 || skills[0].Source != domain.SourceGlobal || skills[1].Source != domain.SourceGlobal {
		t.Fatalf("skills = %+v", skills)
	}
	if len(problems) != 1 || problems[0].Source != domain.SourceUser || !errors.Is(problems[0].Err, errListing) {
		t.Fatalf("problems = %+v", problems)
	}
}

// A user skill store outage degrades gracefully to global skills for run
// resolution, preset validation and skill detail reads, while surfacing the
// storage error instead of ErrUnknownSkill when a requested skill is absent
// from the global catalog.
func TestGlobalSkillsWorkWhenUserStoreFails(t *testing.T) {
	e := newEnv()
	e.user["alice"]["private"] = skillMD("private", "alice only")
	u := &countingUser{fakeUser: e.user, failList: true}

	resolver := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, e.global, u)
	globalOnly := domain.Spec{Mode: domain.ModeAgent, Model: "m1", Skills: []domain.SkillName{"sql"}}
	r, err := resolver.Do(ctx, "alice", domain.AgentChoice{Inline: &globalOnly}, domain.RunOverrides{})
	if err != nil {
		t.Fatalf("global skill run when user store fails = %v", err)
	}
	if pins, err := PinnedSkills(r.Selection); err != nil || len(pins) != 1 || pins[0].Name != "sql" || pins[0].Source != domain.SourceGlobal {
		t.Fatalf("pins = %+v, %v", pins, err)
	}

	userOnly := domain.Spec{Mode: domain.ModeAgent, Model: "m1", Skills: []domain.SkillName{"private"}}
	if _, err := resolver.Do(ctx, "alice", domain.AgentChoice{Inline: &userOnly}, domain.RunOverrides{}); !errors.Is(err, errListing) {
		t.Fatalf("missing from global when user store fails = %v, want errListing", err)
	}

	creator := NewCreatePreset(fakePresets{e.w}, e.models, e.groups, e.global, u)
	s := spec("GlobalPreset")
	s.Skills = []domain.SkillName{"sql"}
	if _, err := creator.Do(ctx, alice, "p_global", s); err != nil {
		t.Fatalf("create preset with global skill when user store fails = %v", err)
	}
	s.Name, s.Skills = "PrivatePreset", []domain.SkillName{"private"}
	if _, err := creator.Do(ctx, alice, "p_private", s); !errors.Is(err, errListing) {
		t.Fatalf("create preset with unresolvable skill when user store fails = %v, want errListing", err)
	}

	list := NewListSkills(e.global, u)
	detail, err := list.Get(ctx, alice, "sql")
	if err != nil || detail.Description != "global sql" {
		t.Fatalf("Get(sql) when user store fails = %+v, %v", detail, err)
	}
	if _, err := list.Get(ctx, alice, "private"); !errors.Is(err, errListing) {
		t.Fatalf("Get(private) when user store fails = %v, want errListing", err)
	}
}

// Agent rows 47 and 48: a run's skills are what admission froze. After the
// store changes, the frozen descriptions stay and are read without the
// store, and activation serves the frozen body without reading the skill
// again (it lists the source only for the skill's location); two recorded
// runs each keep their own; a skill never pinned is refused.
func TestFrozenSkillsReplay(t *testing.T) {
	e := newEnv()
	u := &countingUser{fakeUser: e.user}
	resolve := func(names ...domain.SkillName) Resolved {
		in := domain.Spec{Mode: domain.ModeAgent, Model: "m1", Skills: names}
		r, err := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, e.global, u).Do(ctx, "alice", domain.AgentChoice{Inline: &in}, domain.RunOverrides{})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	first := resolve("pdf", "sql")
	e.user["alice"]["pdf"] = skillMD("pdf", "edited later")
	e.user["alice"]["added"] = skillMD("added", "new one")
	second := resolve("added")
	before := u.lists
	for _, c := range []struct {
		r    Resolved
		want []string
	}{{first, []string{"my pdf", "global sql"}}, {second, []string{"new one"}}} {
		cfg, err := DecodeRunConfig(c.r.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		pins, err := PinnedSkills(SelectionOf(cfg))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, p := range pins {
			got = append(got, p.Description)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Fatalf("descriptions = %v, want %v", got, c.want)
		}
	}
	if u.lists != before {
		t.Fatal("reading the frozen skills touched the store")
	}
	if _, err := NewActivateSkill(e.global, u).Do(ctx, "alice", second.Selection, "never-recorded"); !errors.Is(err, domain.ErrUnknownSkill) {
		t.Fatalf("never-recorded = %v", err)
	}
	lists := u.lists
	if body, err := NewActivateSkill(e.global, u).Do(ctx, "alice", first.Selection, "pdf"); err != nil || body != "body of my pdf" {
		t.Fatalf("activation of a skill edited since admission = %q, %v; want the admitted body", body, err)
	}
	if u.lists != lists+1 {
		t.Fatalf("activating a frozen skill listed the store %d times, want once for its location", u.lists-lists)
	}
}

// Old skill_loader.go and skill_tool.go: activation gives the directory and
// resource files of a global and a user skill alike. A skill's
// allowed-tools is metadata only (old biz/skill.go): the run's tools are its
// groups, as with no skill declaring any.
func TestActivateSkillLocationAndAllowedTools(t *testing.T) {
	e := newEnv()
	e.global["ops"] = "---\nname: ops\ndescription: ops skill\nallowed-tools: Read Bash(git:*)\n---\nrun it"
	dirs := locatedGlobal{fakeGlobal: e.global, base: "/skills", res: map[domain.SkillName][]string{"ops": {"scripts/run.sh"}}}
	user := locatedUser{fakeUser: e.user, base: "files://u", res: map[domain.SkillName][]string{"pdf": {"references/r.md"}}}
	in := domain.Spec{Mode: domain.ModeAgent, Model: "m1", ToolGroups: []string{"fs"}, Skills: []domain.SkillName{"ops", "pdf"}}
	r, err := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, dirs, user).Do(ctx, "alice", domain.AgentChoice{Inline: &in}, domain.RunOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	if r.Selection.Mode != "agent" || !reflect.DeepEqual(r.Selection.Groups, []string{"fs"}) || len(r.Selection.SkillPins) != 2 {
		t.Fatalf("selection = %+v", r.Selection)
	}
	for _, c := range []struct {
		name domain.SkillName
		want Activation
	}{
		{"ops", Activation{Name: "ops", Body: "run it", BasePath: "/skills/ops", Resources: []string{"scripts/run.sh"}}},
		{"pdf", Activation{Name: "pdf", Body: "body of my pdf", BasePath: "files://u/pdf", Resources: []string{"references/r.md"}}},
	} {
		a, err := NewActivateSkill(dirs, user).Load(ctx, "alice", r.Selection, c.name)
		if err != nil || !reflect.DeepEqual(a, c.want) {
			t.Fatalf("%s: activation = %+v %v, want %+v", c.name, a, err, c.want)
		}
	}
	failing := &countingUser{fakeUser: e.user, failList: true}
	if _, err := NewActivateSkill(dirs, failing).Load(ctx, "alice", r.Selection, "pdf"); !errors.Is(err, errListing) {
		t.Fatalf("failed user listing = %v, want errListing", err)
	}
}

// locatedUser is a user source whose skills have a directory.
type locatedUser struct {
	fakeUser
	base string
	res  map[domain.SkillName][]string
}

func (u locatedUser) List(c context.Context, o kernel.OwnerID) ([]SkillFile, error) {
	files, err := u.fakeUser.List(c, o)
	for i := range files {
		files[i].BasePath = u.base + "/" + string(files[i].Name)
		files[i].Resources = u.res[files[i].Name]
	}
	return files, err
}

// locatedGlobal is a global source whose skills have a directory.
type locatedGlobal struct {
	fakeGlobal
	base string
	res  map[domain.SkillName][]string
}

func (g locatedGlobal) List() []SkillFile {
	files := g.fakeGlobal.List()
	for i := range files {
		files[i].BasePath = g.base + "/" + string(files[i].Name)
		files[i].Resources = g.res[files[i].Name]
	}
	return files
}

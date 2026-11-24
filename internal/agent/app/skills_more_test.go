package app

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tool"
)

var errListing = errors.New("fake: listing failed")

// countingUser counts the listings of the user skills and can fail them:
// the whole listing, or the reads of the skills in unreadable, which are
// left out of the listing returned beside errListing.
type countingUser struct {
	fakeUser
	lists      int
	failList   bool
	unreadable []domain.SkillName
}

func (u *countingUser) List(c context.Context, o kernel.OwnerID) ([]SkillFile, error) {
	u.lists++
	if u.failList {
		return nil, errListing
	}
	files, err := u.fakeUser.List(c, o)
	if err != nil || len(u.unreadable) == 0 {
		return files, err
	}
	return slices.DeleteFunc(files, func(f SkillFile) bool { return slices.Contains(u.unreadable, f.Name) }), errListing
}

// countingGlobal counts listings of global skills.
type countingGlobal struct {
	fakeGlobal
	lists int
}

func (g *countingGlobal) List() []SkillFile {
	g.lists++
	return g.fakeGlobal.List()
}

// Empty or nil skills perform zero global or user store reads.
func TestEmptySkillsReadNoStore(t *testing.T) {
	for _, skills := range [][]domain.SkillName{nil, {}} {
		e := newEnv()
		g := &countingGlobal{fakeGlobal: e.global}
		u := &countingUser{fakeUser: e.user}
		in := domain.Spec{Mode: domain.ModeAgent, Model: "m1", Instructions: "keep", Skills: skills}
		r, err := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, g, u).Do(ctx, "alice", domain.AgentChoice{Inline: &in}, domain.RunOverrides{})
		if err != nil {
			t.Fatal(err)
		}
		cfg, _ := DecodeRunConfig(r.Snapshot)
		if len(r.Selection.Skills) != 0 || cfg.Instructions != "keep" || u.lists != 0 || g.lists != 0 {
			t.Fatalf("skills %v: selection %+v, global %d, user %d", skills, r.Selection, g.lists, u.lists)
		}
	}
}

// Resolving several selected skills lists the user source once and produces a
// sorted allowlist of skill names in Selection.Skills.
func TestResolveListsUserSkillsOnce(t *testing.T) {
	e := newEnv()
	u := &countingUser{fakeUser: e.user}
	in := domain.Spec{Mode: domain.ModeAgent, Model: "m1", Skills: []domain.SkillName{"sql", "pdf"}}
	r, err := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, e.global, u).Do(ctx, "alice", domain.AgentChoice{Inline: &in}, domain.RunOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.Selection.Skills, []string{"pdf", "sql"}) || u.lists != 1 {
		t.Fatalf("selection %+v, listings %d", r.Selection, u.lists)
	}
}

// Another user's private skill is refused at preset save and at run admission.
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

// A user skill shadows the global one, and a failing user listing still
// returns the global catalog alongside a user-source problem.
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
// resolution, preset validation, activation, and skill detail reads, while
// surfacing the storage error instead of ErrUnknownSkill when a requested
// skill is absent from the global catalog.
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
	if !slices.Equal(r.Selection.Skills, []string{"sql"}) {
		t.Fatalf("selection = %+v", r.Selection)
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

// A user skill that cannot be read does not hide the owner's other skills,
// and is itself reported as the store's error, never as an unknown skill:
// at admission, preset validation, live listing and loading, activation,
// detail, and in the skills list.
func TestUnreadableUserSkillIsAStoreError(t *testing.T) {
	e := newEnv()
	e.user["alice"]["private"] = skillMD("private", "alice only")
	e.user["alice"]["other"] = skillMD("other", "unrelated")
	u := &countingUser{fakeUser: e.user}
	resolver := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, e.global, u)
	creator := NewCreatePreset(fakePresets{e.w}, e.models, e.groups, e.global, u)
	live := NewLiveCatalog(nil, e.global, u)
	list := NewListSkills(e.global, u)
	activate := NewActivateSkill(e.global, u)
	sel := tool.Selection{Skills: []string{"private"}}
	selecting := func(name string) domain.Spec {
		return domain.Spec{Name: name, Mode: domain.ModeAgent, Model: "m1", Skills: []domain.SkillName{"private"}}
	}

	// Another skill unreadable: the selected one is read as usual.
	u.unreadable = []domain.SkillName{"other"}
	in := selecting("")
	if _, err := resolver.Do(ctx, "alice", domain.AgentChoice{Inline: &in}, domain.RunOverrides{}); err != nil {
		t.Errorf("admission = %v, want the readable skill admitted", err)
	}
	if _, err := creator.Do(ctx, alice, "p_ok", selecting("Readable")); err != nil {
		t.Errorf("preset = %v, want the readable skill accepted", err)
	}
	if got, miss, err := live.ListSkills(ctx, "alice", sel.Skills); err != nil || len(miss) != 0 || len(got) != 1 || got[0].Name != "private" {
		t.Errorf("live listing = %+v, %v, %v; want [private]", got, miss, err)
	}
	if got, err := live.LoadSkills(ctx, "alice", sel.Skills, sel.Skills); err != nil || len(got) != 1 {
		t.Errorf("live load = %+v, %v; want [private]", got, err)
	}
	if body, err := activate.Do(ctx, "alice", sel, "private"); err != nil || body == "" {
		t.Errorf("activation = %q, %v; want the body", body, err)
	}
	if d, err := list.Get(ctx, alice, "private"); err != nil || d.Description != "alice only" {
		t.Errorf("detail = %+v, %v", d, err)
	}
	skills, problems, err := list.Do(ctx, alice)
	if err != nil || !slices.ContainsFunc(skills, func(s domain.Skill) bool { return s.Name == "private" }) {
		t.Errorf("skills list = %+v, %v; want private listed", skills, err)
	}
	if !slices.ContainsFunc(problems, func(p SkillProblem) bool { return p.Source == domain.SourceUser && errors.Is(p.Err, errListing) }) {
		t.Errorf("problems = %+v, want the read failure of the user source", problems)
	}

	// The selected skill itself unreadable: the store's error.
	u.unreadable = []domain.SkillName{"private"}
	isStoreErr := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, errListing) || errors.Is(err, domain.ErrUnknownSkill) {
			t.Errorf("%s = %v, want the store error, not an unknown skill", what, err)
		}
	}
	_, err = resolver.Do(ctx, "alice", domain.AgentChoice{Inline: &in}, domain.RunOverrides{})
	isStoreErr("admission", err)
	_, err = creator.Do(ctx, alice, "p_bad", selecting("Unreadable"))
	isStoreErr("preset", err)
	_, miss, err := live.ListSkills(ctx, "alice", sel.Skills)
	isStoreErr("live listing", err)
	if !slices.Equal(miss, []string{"private"}) {
		t.Errorf("live listing unresolved = %v, want [private]", miss)
	}
	_, err = live.LoadSkills(ctx, "alice", sel.Skills, sel.Skills)
	isStoreErr("live load", err)
	_, err = activate.Do(ctx, "alice", sel, "private")
	isStoreErr("activation", err)
	_, err = list.Get(ctx, alice, "private")
	isStoreErr("detail", err)
}

type cancelAwareUser struct {
	fakeUser
	partial bool
}

func (u cancelAwareUser) List(c context.Context, o kernel.OwnerID) ([]SkillFile, error) {
	if err := c.Err(); err != nil {
		if u.partial {
			files, _ := u.fakeUser.List(c, o)
			return files, err
		}
		return nil, err
	}
	return u.fakeUser.List(c, o)
}

// A canceled context never falls back to global skills or returns a partial
// user listing: ActivateSkill.Load, ListSkills.Get, LiveCatalog.ListSkills,
// LiveCatalog.LoadSkills, and ResolveRunConfig all propagate context.Canceled
// even when the skill exists globally or has a user override.
func TestSkillReadsAbortOnCanceledContext(t *testing.T) {
	for _, partial := range []bool{false, true} {
		label := "nil_on_cancel"
		if partial {
			label = "partial_on_cancel"
		}
		t.Run(label, func(t *testing.T) {
			e := newEnv()
			u := cancelAwareUser{fakeUser: e.user, partial: partial}
			activate := NewActivateSkill(e.global, u)
			list := NewListSkills(e.global, u)
			live := NewLiveCatalog(nil, e.global, u)
			resolver := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, e.global, u)

			cctx, cancel := context.WithCancel(t.Context())
			cancel()

			for _, name := range []domain.SkillName{"sql", "pdf"} {
				sel := tool.Selection{Skills: []string{string(name)}}
				if _, err := activate.Load(cctx, "alice", sel, name); !errors.Is(err, context.Canceled) {
					t.Errorf("ActivateSkill.Load(%s) = %v, want context.Canceled", name, err)
				}
				if _, err := list.Get(cctx, alice, name); !errors.Is(err, context.Canceled) {
					t.Errorf("ListSkills.Get(%s) = %v, want context.Canceled", name, err)
				}
				if got, miss, err := live.ListSkills(cctx, "alice", sel.Skills); !errors.Is(err, context.Canceled) || got != nil || miss != nil {
					t.Errorf("LiveCatalog.ListSkills(%s) = (%+v, %v, %v), want (nil, nil, context.Canceled)", name, got, miss, err)
				}
				if got, err := live.LoadSkills(cctx, "alice", sel.Skills, sel.Skills); !errors.Is(err, context.Canceled) || got != nil {
					t.Errorf("LiveCatalog.LoadSkills(%s) = (%+v, %v), want (nil, context.Canceled)", name, got, err)
				}
				in := domain.Spec{Mode: domain.ModeAgent, Model: "m1", Skills: []domain.SkillName{name}}
				if _, err := resolver.Do(cctx, "alice", domain.AgentChoice{Inline: &in}, domain.RunOverrides{}); !errors.Is(err, context.Canceled) {
					t.Errorf("ResolveRunConfig.Do(%s) = %v, want context.Canceled", name, err)
				}
			}
		})
	}
}

// Activation reads live skill content and resources from the allowlist,
// supports nil UserSkills (cloud space disabled), and invokes lazy
// LoadResources only on activation or detail reads.
func TestLiveSkillActivationAndNilUserSkills(t *testing.T) {
	e := newEnv()
	in := domain.Spec{Mode: domain.ModeAgent, Model: "m1", Skills: []domain.SkillName{"pdf", "sql"}}
	r, err := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, e.global, nil).
		Do(ctx, "alice", domain.AgentChoice{Inline: &in}, domain.RunOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.Selection.Skills, []string{"pdf", "sql"}) {
		t.Fatalf("selection = %+v", r.Selection)
	}
	body, err := NewActivateSkill(e.global, nil).Do(ctx, "alice", r.Selection, "pdf")
	if err != nil || body != "body of global pdf" {
		t.Fatalf("activate with nil user store = %q, %v", body, err)
	}
	if _, err := NewActivateSkill(e.global, nil).Do(ctx, "alice", r.Selection, "never-selected"); !errors.Is(err, domain.ErrUnknownSkill) {
		t.Fatalf("unselected skill = %v, want ErrUnknownSkill", err)
	}
}

// Activation returns the directory and resource files of global and user
// skills alike (invoking LoadResources lazily when provided); allowed-tools
// stays metadata only and does not alter Selection.Groups.
func TestActivateSkillLocationAndAllowedTools(t *testing.T) {
	e := newEnv()
	e.global["ops"] = "---\nname: ops\ndescription: ops skill\nallowed-tools: Read Bash(git:*)\n---\nrun it"
	var lazyCalls int
	dirs := lazyGlobal{
		fakeGlobal: e.global,
		base:       "/skills",
		res:        map[domain.SkillName][]string{"ops": {"scripts/run.sh"}},
		onLoad:     func() { lazyCalls++ },
	}
	user := locatedUser{fakeUser: e.user, base: "files://u", res: map[domain.SkillName][]string{"pdf": {"references/r.md"}}}
	in := domain.Spec{Mode: domain.ModeAgent, Model: "m1", ToolGroups: []string{"fs"}, Skills: []domain.SkillName{"ops", "pdf"}}
	r, err := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, dirs, user).Do(ctx, "alice", domain.AgentChoice{Inline: &in}, domain.RunOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	if lazyCalls != 0 {
		t.Fatalf("ResolveRunConfig invoked LoadResources %d times, want 0", lazyCalls)
	}
	if r.Selection.Mode != "agent" || !reflect.DeepEqual(r.Selection.Groups, []string{"fs"}) || !slices.Equal(r.Selection.Skills, []string{"ops", "pdf"}) {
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
	if lazyCalls != 1 {
		t.Fatalf("LoadResources calls = %d, want 1", lazyCalls)
	}
	// When user listing fails, a user-only skill surfaces the listing error,
	// whereas a skill also present globally falls back to global.
	e.user["alice"]["user-only"] = skillMD("user-only", "only user")
	rUserOnly, err := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, dirs, user).
		Do(ctx, "alice", domain.AgentChoice{Inline: &domain.Spec{Mode: domain.ModeAgent, Model: "m1", Skills: []domain.SkillName{"user-only"}}}, domain.RunOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	failing := &countingUser{fakeUser: e.user, failList: true}
	if _, err := NewActivateSkill(dirs, failing).Load(ctx, "alice", rUserOnly.Selection, "user-only"); !errors.Is(err, errListing) {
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

// lazyGlobal provides resources lazily through SkillFile.LoadResources.
type lazyGlobal struct {
	fakeGlobal
	base   string
	res    map[domain.SkillName][]string
	onLoad func()
}

func (g lazyGlobal) List() []SkillFile {
	files := g.fakeGlobal.List()
	for i := range files {
		name := files[i].Name
		files[i].BasePath = g.base + "/" + string(name)
		files[i].LoadResources = func() []string {
			if g.onLoad != nil {
				g.onLoad()
			}
			return slices.Clone(g.res[name])
		}
	}
	return files
}

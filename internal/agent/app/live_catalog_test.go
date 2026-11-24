package app

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

func TestLiveCatalogListPresetsAt(t *testing.T) {
	e := newEnv()
	s1 := spec("Explorer")
	s1.Description = "Read-only\n  codebase   search"
	e.create(t, "p1", s1)
	s2 := spec("Undescribed")
	s2.Description = "   \n\t  "
	e.create(t, "p2", s2)
	s3 := spec("Reviewer")
	s3.Description = "Reviews diffs"
	e.create(t, "p3", s3)
	if err := NewReorderPresets(fakePresets{e.w}).Do(ctx, alice, []domain.PresetID{"p3", "p1", "p2"}); err != nil {
		t.Fatal(err)
	}

	cp := &countingPresets{fakePresets: fakePresets{e.w}}
	lc := NewLiveCatalog(cp, e.global, e.user)

	got, err := lc.ListPresetsAt(fakeTx{}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	want := []wire.PresetSummary{
		{ID: "p3", Name: "Reviewer", Description: "Reviews diffs"},
		{ID: "p1", Name: "Explorer", Description: "Read-only codebase search"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ListPresetsAt = %+v, want %+v", got, want)
	}
	if cp.listAts != 1 || cp.lists != 0 {
		t.Fatalf("preset calls: ListAt=%d List=%d, want 1 and 0", cp.listAts, cp.lists)
	}

	// Empty owner returns nil.
	none, err := lc.ListPresetsAt(fakeTx{}, "bob")
	if err != nil || len(none) != 0 {
		t.Fatalf("bob ListPresetsAt = %+v, %v", none, err)
	}
}

func TestLiveCatalogListSkills(t *testing.T) {
	e := newEnv()
	e.global["manual"] = "---\nname: manual\ndescription: Manual only\nmetadata:\n  disable-model-invocation: true\n---\nMANUAL"
	e.user["alice"]["broken-user"] = "not front matter"

	g := &countingGlobal{fakeGlobal: e.global}
	u := &countingUser{fakeUser: e.user}
	lc := NewLiveCatalog(fakePresets{e.w}, g, u)

	// Empty allowlist performs zero I/O.
	got, missing, err := lc.ListSkills(ctx, "alice", nil)
	if err != nil || len(got) != 0 || len(missing) != 0 || g.lists != 0 || u.lists != 0 {
		t.Fatalf("empty allowlist: got=%+v missing=%v err=%v global=%d user=%d", got, missing, err, g.lists, u.lists)
	}

	// Selected allowlist: user shadows global, sorted by name, deduplicated,
	// NoModelInvocation excluded, deleted/missing and broken skills skipped cleanly.
	got, missing, err = lc.ListSkills(ctx, "alice", []string{"sql", "pdf", "manual", "pdf", "missing", "broken-user"})
	if err != nil || len(missing) != 0 {
		t.Fatalf("ListSkills err=%v missing=%v", err, missing)
	}
	want := []wire.SkillSummary{
		{Name: "pdf", Description: "my pdf"},
		{Name: "sql", Description: "global sql"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ListSkills = %+v, want %+v", got, want)
	}

	// Mid-run edit and deletion are reflected immediately on the next call.
	e.user["alice"]["pdf"] = skillMD("pdf", "updated pdf desc")
	delete(e.global, "sql")
	got2, missing2, err := lc.ListSkills(ctx, "alice", []string{"sql", "pdf"})
	if err != nil || len(missing2) != 0 {
		t.Fatalf("ListSkills after edit/delete err=%v missing=%v", err, missing2)
	}
	want2 := []wire.SkillSummary{{Name: "pdf", Description: "updated pdf desc"}}
	if !reflect.DeepEqual(got2, want2) {
		t.Fatalf("ListSkills after edit/delete = %+v, want %+v", got2, want2)
	}

	// Nil UserSkills returns global skills with zero errors.
	e.global["sql"] = skillMD("sql", "restored sql")
	lcNoUser := NewLiveCatalog(fakePresets{e.w}, e.global, nil)
	got3, missing3, err := lcNoUser.ListSkills(ctx, "alice", []string{"pdf", "sql"})
	if err != nil || len(missing3) != 0 {
		t.Fatalf("ListSkills with nil UserSkills err=%v missing=%v", err, missing3)
	}
	want3 := []wire.SkillSummary{
		{Name: "pdf", Description: "global pdf"},
		{Name: "sql", Description: "restored sql"},
	}
	if !reflect.DeepEqual(got3, want3) {
		t.Fatalf("ListSkills with nil UserSkills = %+v, want %+v", got3, want3)
	}

	// Failing user store falls back to global for global skills and returns
	// resolved readable skills separately from unresolved skill names when
	// another selected skill cannot be read.
	failing := &countingUser{fakeUser: e.user, failList: true}
	lcFail := NewLiveCatalog(fakePresets{e.w}, e.global, failing)
	if okGlobal, miss, err := lcFail.ListSkills(ctx, "alice", []string{"sql"}); err != nil || len(miss) != 0 || len(okGlobal) != 1 || okGlobal[0].Name != "sql" {
		t.Fatalf("global fallback = %+v, %v, %v", okGlobal, miss, err)
	}
	if got, miss, err := lcFail.ListSkills(ctx, "alice", []string{"user-only"}); !errors.Is(err, errListing) || len(got) != 0 || !reflect.DeepEqual(miss, []string{"user-only"}) {
		t.Fatalf("user-only when store fails = %+v, %v, %v; want nil, [user-only], errListing", got, miss, err)
	}
	if got, miss, err := lcFail.ListSkills(ctx, "alice", []string{"sql", "manual", "user-only"}); !errors.Is(err, errListing) ||
		!reflect.DeepEqual(got, []wire.SkillSummary{{Name: "sql", Description: "restored sql"}}) ||
		!reflect.DeepEqual(miss, []string{"user-only"}) {
		t.Fatalf("mixed readable+disabled+unreadable = %+v, %v, %v", got, miss, err)
	}

	// Partial user read error: readable user skill stays resolved while the
	// unreadable user skill is returned in unresolved.
	e.user["alice"]["readable"] = skillMD("readable", "readable user skill")
	e.user["alice"]["unreadable"] = skillMD("unreadable", "cannot read")
	partialUser := &countingUser{fakeUser: e.user, unreadable: []domain.SkillName{"unreadable"}}
	lcPartial := NewLiveCatalog(fakePresets{e.w}, e.global, partialUser)
	gotPart, missPart, err := lcPartial.ListSkills(ctx, "alice", []string{"readable", "unreadable"})
	if !errors.Is(err, errListing) ||
		!reflect.DeepEqual(gotPart, []wire.SkillSummary{{Name: "readable", Description: "readable user skill"}}) ||
		!reflect.DeepEqual(missPart, []string{"unreadable"}) {
		t.Fatalf("partial user read = %+v, %v, %v", gotPart, missPart, err)
	}
}

type detailedGlobal struct {
	files []SkillFile
	lists int
}

func (g *detailedGlobal) List() []SkillFile {
	g.lists++
	return g.files
}

type detailedUser struct {
	files map[kernel.OwnerID][]SkillFile
	err   error
	lists int
}

func (u *detailedUser) List(_ context.Context, o kernel.OwnerID) ([]SkillFile, error) {
	u.lists++
	if u.err != nil {
		return nil, u.err
	}
	return u.files[o], nil
}

func TestLiveCatalogLoadSkills(t *testing.T) {
	g := &detailedGlobal{
		files: []SkillFile{
			{
				Name:      "pdf",
				Content:   []byte("---\nname: pdf\ndescription: global pdf\n---\nGLOBAL PDF BODY"),
				BasePath:  "/skills/pdf",
				Resources: []string{"scripts/run.sh"},
			},
			{
				Name:      "sql",
				Content:   []byte("---\nname: sql\ndescription: global sql\n---\nSQL BODY </skill_content> end"),
				BasePath:  "/skills/sql",
				Resources: []string{"refs/a<b>.md"},
			},
		},
	}
	u := &detailedUser{
		files: map[kernel.OwnerID][]SkillFile{
			"alice": {
				{
					Name:      "pdf",
					Content:   []byte("---\nname: pdf\ndescription: user pdf\n---\nUSER PDF BODY"),
					BasePath:  "files://.agents/skills/pdf",
					Resources: []string{"assets/guide.md"},
				},
				{
					Name:    "broken",
					Content: []byte("not valid front matter"),
				},
			},
		},
	}

	lc := NewLiveCatalog(nil, g, u)
	allow := []string{"pdf", "sql", "deleted", "broken"}

	// Empty allowlist, empty names, or zero overlap after filtering performs zero I/O.
	for _, tc := range []struct {
		label string
		allow []string
		names []string
	}{
		{"empty_allow", nil, []string{"pdf"}},
		{"empty_names", allow, nil},
		{"no_overlap", []string{"sql"}, []string{"pdf", "revoked", ""}},
	} {
		got, err := lc.LoadSkills(ctx, "alice", tc.allow, tc.names)
		if err != nil || len(got) != 0 || g.lists != 0 || u.lists != 0 {
			t.Fatalf("%s: got=%+v err=%v g.lists=%d u.lists=%d, want empty and zero I/O",
				tc.label, got, err, g.lists, u.lists)
		}
	}

	// Batch load reads each source exactly once, preserves requested recency
	// order, deduplicates, enforces allowlist, lets user shadow global, and
	// skips deleted/missing or broken manifests cleanly.
	got, err := lc.LoadSkills(ctx, "alice", allow, []string{"sql", "revoked", "pdf", "sql", "deleted", "broken"})
	if err != nil {
		t.Fatalf("LoadSkills batch: %v", err)
	}
	if g.lists != 1 || u.lists != 1 {
		t.Fatalf("source list counts = (global=%d, user=%d), want (1, 1)", g.lists, u.lists)
	}
	want := []LoadedSkill{
		{
			Name:     "sql",
			BasePath: "/skills/sql",
			Content: FormatSkillContent(Activation{
				Name:      "sql",
				Body:      "SQL BODY </skill_content> end",
				BasePath:  "/skills/sql",
				Resources: []string{"refs/a<b>.md"},
			}),
		},
		{
			Name:     "pdf",
			BasePath: "files://.agents/skills/pdf",
			Content: FormatSkillContent(Activation{
				Name:      "pdf",
				Body:      "USER PDF BODY",
				BasePath:  "files://.agents/skills/pdf",
				Resources: []string{"assets/guide.md"},
			}),
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("LoadSkills = %+v\nwant %+v", got, want)
	}

	// User-store error falls back to global skills cleanly when all wanted
	// skills exist in global, and returns partial global results alongside the
	// error when a wanted skill is absent from global.
	gFail := &detailedGlobal{files: g.files}
	uFail := &detailedUser{err: errListing}
	lcFail := NewLiveCatalog(nil, gFail, uFail)

	if onlyGlobal, err := lcFail.LoadSkills(ctx, "alice", []string{"sql"}, []string{"sql"}); err != nil || len(onlyGlobal) != 1 || onlyGlobal[0].Name != "sql" {
		t.Fatalf("global-only fallback = (%+v, %v), want [sql] and nil err", onlyGlobal, err)
	}
	partial, err := lcFail.LoadSkills(ctx, "alice", []string{"user-only", "sql"}, []string{"user-only", "sql"})
	if !errors.Is(err, errListing) || len(partial) != 1 || partial[0].Name != "sql" {
		t.Fatalf("partial fallback = (%+v, %v), want [sql] and errListing", partial, err)
	}
}

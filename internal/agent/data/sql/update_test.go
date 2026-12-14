package sql_test

import (
	"context"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/agent/app"
	agentsql "github.com/mochyai/mochy/internal/agent/data/sql"
	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// recreateBeforeWrite is the store, except that another client deletes id
// and creates it again at the same version with sections once, after
// whatever the server read of it and before it writes: right after the
// first Get answers, or else right before Save.
type recreateBeforeWrite struct {
	*agentsql.Store
	t         *testing.T
	id        domain.PresetID
	sections  []string
	recreated bool
}

func (s *recreateBeforeWrite) Get(ctx context.Context, owner kernel.OwnerID, id domain.PresetID) (domain.Preset, error) {
	got, err := s.Store.Get(ctx, owner, id)
	if err == nil && id == s.id {
		s.recreate(ctx, owner)
	}
	return got, err
}

func (s *recreateBeforeWrite) Save(ctx context.Context, owner kernel.OwnerID, id domain.PresetID, expectedVersion int64, spec domain.Spec) (domain.Preset, error) {
	if id == s.id {
		s.recreate(ctx, owner)
	}
	return s.Store.Save(ctx, owner, id, expectedVersion, spec)
}

func (s *recreateBeforeWrite) recreate(ctx context.Context, owner kernel.OwnerID) {
	if s.recreated {
		return
	}
	s.recreated = true
	got, err := s.Store.Get(ctx, owner, s.id)
	if err != nil {
		s.t.Fatal(err)
	}
	if err := s.Delete(ctx, owner, s.id, got.Version()); err != nil {
		s.t.Fatal(err)
	}
	reborn := got.Spec()
	reborn.MemorySections = s.sections
	p, _, err := domain.NewPreset(owner, s.id, reborn)
	if err != nil {
		s.t.Fatal(err)
	}
	if _, err := s.Create(ctx, p); err != nil {
		s.t.Fatal(err)
	}
}

// A PUT leaving memory sections unset keeps those of the row its version
// CAS replaces, read inside the same write transaction as PATCH reads its
// row: a row deleted and recreated at the same version after any read the
// server made keeps its own sections, never the earlier row's.
func TestUpdatePresetDeleteRecreateNoStaleSections(t *testing.T) {
	matrix.Run(t, []store.Migrations{agentsql.Migrations()}, func(t *testing.T, db store.DB) {
		ctx := t.Context()
		owner := kernel.OwnerID("owner-put")
		inner := agentsql.New(db, wallclock.Clock{})
		s := &recreateBeforeWrite{Store: inner, t: t, id: "p1", sections: []string{"reborn"}}
		orig := domain.Spec{Name: "Alpha", Instructions: "old", Model: "m1", Mode: domain.ModeAgent,
			ToolGroups: []string{"fs"}, MemorySections: []string{"stale"}}
		p, _, err := domain.NewPreset(owner, "p1", orig)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := inner.Create(ctx, p); err != nil {
			t.Fatal(err)
		}
		// A client that read the row at version 1 saves a Spec without
		// memory sections.
		edit := orig
		edit.Instructions, edit.MemorySections = "new", nil
		uc := app.NewUpdatePreset(s, nil, staticGroups{"fs", "web"}, nil, nil)
		if _, err := uc.Do(ctx, kernel.Principal{Owner: owner}, "p1", edit, 1); err != nil {
			t.Fatalf("PUT = %v", err)
		}
		got, err := inner.Get(ctx, owner, "p1")
		if err != nil {
			t.Fatal(err)
		}
		if !s.recreated {
			t.Fatal("the row was never recreated before the write")
		}
		if got.Version() != 2 || got.Spec().Instructions != "new" || !slices.Equal(got.Spec().MemorySections, s.sections) {
			t.Fatalf("PUT stored v%d %+v, want the sections %v of the row it replaced", got.Version(), got.Spec(), s.sections)
		}
	})
}

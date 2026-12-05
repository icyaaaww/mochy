package sql_test

import (
	"context"
	"slices"
	"testing"

	agentsql "github.com/mochyai/mochy/internal/agent/data/sql"
	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// A preset's and a draft's memory sections are stored with their Spec, and
// a patch of the override fields leaves them as they are.
func TestMemorySectionsPersist(t *testing.T) {
	matrix.Run(t, []store.Migrations{agentsql.Migrations()}, func(t *testing.T, db store.DB) {
		ctx := t.Context()
		s := agentsql.New(db, wallclock.Clock{})
		want := []string{"home", "work"}
		spec := domain.Spec{Name: "Pinned", Mode: domain.ModeAgent, Model: "m1", MemorySections: want}
		p, _, err := domain.NewPreset("o1", "p-mem", spec)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Create(ctx, p); err != nil {
			t.Fatal(err)
		}
		got, err := s.Get(ctx, "o1", "p-mem")
		if err != nil || !slices.Equal(got.Spec().MemorySections, want) {
			t.Fatalf("stored sections = %v, %v", got.Spec().MemorySections, err)
		}
		model := domain.CatalogModelID("m2")
		patched, err := s.Patch(ctx, "o1", "p-mem", 1, nil, domain.PresetOverrides{Model: &model})
		if err != nil || !slices.Equal(patched.Spec().MemorySections, want) {
			t.Fatalf("patched sections = %v, %v", patched.Spec().MemorySections, err)
		}

		d, _, err := domain.StartDraft("o1", kernel.TreeID("t-mem"), patched.View().Ref, patched.Spec())
		if err != nil {
			t.Fatal(err)
		}
		var read *domain.Draft
		if err := db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			if err := s.Bind(tx).Drafts.Save(d, 0); err != nil {
				return err
			}
			read, err = s.Bind(tx).Drafts.Get("o1", "t-mem")
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if read == nil || !slices.Equal(read.Spec().MemorySections, want) {
			t.Fatalf("draft sections = %+v", read)
		}
	})
}

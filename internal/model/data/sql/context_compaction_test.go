package sql

import (
	"context"
	"testing"

	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/store"
)

func TestCatalogContextLimitsAndCompactionMatrix(t *testing.T) {
	runMatrix(t, []repoCase{{
		name: "auto_and_custom_compaction_with_unified_limits",
		fn: func(t *testing.T, db store.DB) {
			ctx := context.Background()
			o := owner()
			scope := domain.OwnerScope(o)
			repo := NewCatalog(db)
			routes := NewRoutes(db)

			// Start with unknown window (0), unknown max_output (0), Auto compaction (0).
			m, err := domain.NewCatalogModel(domain.ModelID(uid("mdl")), scope, "Test", domain.Capabilities{})
			if err != nil {
				t.Fatal(err)
			}
			if err := m.SetClientKey("ctx-model"); err != nil {
				t.Fatal(err)
			}
			if err := repo.Save(ctx, m); err != nil {
				t.Fatal(err)
			}

			got, err := repo.Get(ctx, scope, m.ID())
			if err != nil {
				t.Fatal(err)
			}
			if got.ContextWindow() != 0 || got.MaxOutput() != 0 || got.CompactionThreshold() != 0 {
				t.Fatalf("loaded unknown = (%d,%d,%d)", got.ContextWindow(), got.MaxOutput(), got.CompactionThreshold())
			}

			// Set window + maxOutput + Custom threshold.
			w, mo, custom := 1_000_000, 128_000, 300_000
			if err := got.SetContextLimits(&w, &mo, &custom); err != nil {
				t.Fatal(err)
			}
			if err := repo.Save(ctx, got); err != nil {
				t.Fatal(err)
			}
			got, err = repo.Get(ctx, scope, m.ID())
			if err != nil {
				t.Fatal(err)
			}
			if got.ContextWindow() != 1_000_000 || got.MaxOutput() != 128_000 || got.CompactionThreshold() != custom {
				t.Fatalf("loaded custom = (%d,%d,%d)", got.ContextWindow(), got.MaxOutput(), got.CompactionThreshold())
			}
			entries, err := routes.Models(ctx, o)
			if err != nil || len(entries) != 1 || entries[0].MaxOutput != 128_000 || entries[0].CompactionThreshold != custom {
				t.Fatalf("listed custom = %+v (%v)", entries, err)
			}

			// Switch back to Auto (0 in DB).
			if err := got.SetCompactionThreshold(0); err != nil {
				t.Fatal(err)
			}
			if err := repo.Save(ctx, got); err != nil {
				t.Fatal(err)
			}
			got, err = repo.Get(ctx, scope, m.ID())
			if err != nil {
				t.Fatal(err)
			}
			if got.CompactionThreshold() != 0 || got.EffectiveCompactionThreshold() != 450_000 {
				t.Fatalf("loaded auto = %d eff=%d", got.CompactionThreshold(), got.EffectiveCompactionThreshold())
			}
		},
	}})
}

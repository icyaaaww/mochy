package sql_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	agentsql "github.com/mochyai/mochy/internal/agent/data/sql"
	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// Concurrent creates for one owner each take their own place at the end:
// no two presets share a position, before or after the owner's first.
func TestConcurrentCreateTakesDistinctPositions(t *testing.T) {
	matrix.Run(t, []store.Migrations{agentsql.Migrations()}, func(t *testing.T, db store.DB) {
		ctx := context.Background()
		s := agentsql.New(db, wallclock.Clock{})
		const o kernel.OwnerID = "alice"
		const n = 32
		var wg sync.WaitGroup
		errs := make([]error, n)
		for i := range n {
			p, _, err := domain.NewPreset(o, domain.PresetID(fmt.Sprintf("p%02d", i)), domain.Spec{Name: fmt.Sprintf("n%02d", i), Mode: domain.ModeChat})
			if err != nil {
				t.Fatal(err)
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = s.Create(ctx, p)
			}()
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("create %d: %v", i, err)
			}
		}
		ps, err := s.List(ctx, o)
		if err != nil {
			t.Fatal(err)
		}
		seen := map[int64]domain.PresetID{}
		for _, p := range ps {
			if other, dup := seen[p.Position()]; dup {
				t.Fatalf("%s and %s share position %d", other, p.ID(), p.Position())
			}
			seen[p.Position()] = p.ID()
		}
		if len(ps) != n {
			t.Fatalf("listed %d presets, want %d", len(ps), n)
		}
	})
}

// Reorders racing creates never leave two presets on one place: a reorder
// either applies or reports its order stale, and every create succeeds.
func TestReorderRacingCreateKeepsDistinctPositions(t *testing.T) {
	matrix.Run(t, []store.Migrations{agentsql.Migrations()}, func(t *testing.T, db store.DB) {
		ctx := context.Background()
		s := agentsql.New(db, wallclock.Clock{})
		const o kernel.OwnerID = "alice"
		base := []domain.PresetID{"a", "b", "c", "d"}
		for _, id := range base {
			p, _, err := domain.NewPreset(o, id, domain.Spec{Name: string(id), Mode: domain.ModeChat})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.Create(ctx, p); err != nil {
				t.Fatal(err)
			}
		}
		const n = 16
		var wg sync.WaitGroup
		errs := make([]error, 2*n)
		for i := range n {
			p, _, err := domain.NewPreset(o, domain.PresetID(fmt.Sprintf("p%02d", i)), domain.Spec{Name: fmt.Sprintf("n%02d", i), Mode: domain.ModeChat})
			if err != nil {
				t.Fatal(err)
			}
			order := []domain.PresetID{base[(i+1)%4], base[(i+2)%4], base[(i+3)%4], base[i%4]}
			wg.Add(2)
			go func() { defer wg.Done(); _, errs[2*i] = s.Create(ctx, p) }()
			go func() { defer wg.Done(); errs[2*i+1] = s.Reorder(ctx, o, order) }()
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil && (i%2 == 0 || !errors.Is(err, domain.ErrInvalidOrder)) {
				t.Fatalf("op %d: %v", i, err)
			}
		}
		ps, err := s.List(ctx, o)
		if err != nil {
			t.Fatal(err)
		}
		seen := map[int64]domain.PresetID{}
		for _, p := range ps {
			if other, dup := seen[p.Position()]; dup || p.Position() < 0 {
				t.Fatalf("%s and %s share position %d", other, p.ID(), p.Position())
			}
			seen[p.Position()] = p.ID()
		}
		if len(ps) != len(base)+n {
			t.Fatalf("listed %d presets, want %d", len(ps), len(base)+n)
		}
	})
}

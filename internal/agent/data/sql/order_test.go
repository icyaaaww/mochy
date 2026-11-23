package sql_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	agentsql "github.com/mochyai/mochy/internal/agent/data/sql"
	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

func listIDs(t *testing.T, s *agentsql.Store, o kernel.OwnerID) []domain.PresetID {
	t.Helper()
	ps, err := s.List(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	var ids []domain.PresetID
	for _, p := range ps {
		ids = append(ids, p.ID())
	}
	return ids
}

// Agent row 39 on both engines: new presets go last, a reorder sets the
// list order without moving versions, an update keeps its place, and a
// reorder that does not name the owner's presets exactly changes nothing.
func TestPresetOrder(t *testing.T) {
	matrix.Run(t, []store.Migrations{agentsql.Migrations()}, func(t *testing.T, db store.DB) {
		ctx := context.Background()
		s := agentsql.New(db, wallclock.Clock{})
		const o, other kernel.OwnerID = "alice", "bob"
		for _, c := range []struct {
			owner kernel.OwnerID
			id    domain.PresetID
			name  string
		}{{o, "p1", "Zed"}, {o, "p2", "Amy"}, {o, "p3", "Max"}, {other, "q1", "Bob"}} {
			p, _, err := domain.NewPreset(c.owner, c.id, domain.Spec{Name: c.name, Mode: domain.ModeChat})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.Create(ctx, p); err != nil {
				t.Fatal(err)
			}
		}
		if got, want := listIDs(t, s, o), []domain.PresetID{"p1", "p2", "p3"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("creation order = %v, want %v", got, want)
		}
		for _, bad := range [][]domain.PresetID{{}, {"p1", "p2"}, {"p1", "p2", "q1"}, {"p1", "p1", "p2"}} {
			if err := s.Reorder(ctx, o, bad); !errors.Is(err, domain.ErrInvalidOrder) {
				t.Fatalf("Reorder(%v) = %v, want ErrInvalidOrder", bad, err)
			}
		}
		if err := s.Reorder(ctx, o, []domain.PresetID{"p3", "p1", "p2"}); err != nil {
			t.Fatal(err)
		}
		cur, err := s.Get(ctx, o, "p1")
		if err != nil || cur.Version() != 1 {
			t.Fatalf("p1 = %+v %v", cur.Snapshot(), err)
		}
		next, _, err := cur.Update(domain.Spec{Name: "Zed2", Mode: domain.ModeChat})
		if err != nil {
			t.Fatal(err)
		}
		saved, err := s.Save(ctx, next.AtPosition(99), 1)
		if err != nil {
			t.Fatal(err)
		}
		if saved.Position() != 1 {
			t.Fatalf("saved position = %d, want 1", saved.Position())
		}
		p4, _, _ := domain.NewPreset(o, "p4", domain.Spec{Name: "Aaa", Mode: domain.ModeChat})
		if _, err := s.Create(ctx, p4); err != nil {
			t.Fatal(err)
		}
		if got, want := listIDs(t, s, o), []domain.PresetID{"p3", "p1", "p2", "p4"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("after reorder, update and create = %v, want %v", got, want)
		}
		if got := listIDs(t, s, other); !reflect.DeepEqual(got, []domain.PresetID{"q1"}) {
			t.Fatalf("other owner = %v", got)
		}
	})
}

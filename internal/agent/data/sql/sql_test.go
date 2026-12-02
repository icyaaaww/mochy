package sql_test

import (
	"context"
	"reflect"
	"testing"

	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/agent/contracttest"
	agentsql "github.com/mochyai/mochy/internal/agent/data/sql"
	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

func TestMigrationParity(t *testing.T) {
	storetest.CheckMigrationParity(t, []store.Migrations{agentsql.Migrations()})
}

func TestContract(t *testing.T) {
	matrix.Run(t, []store.Migrations{agentsql.Migrations()}, func(t *testing.T, db store.DB) {
		s := agentsql.New(db, wallclock.Clock{})
		contracttest.Run(t, contracttest.Ports{
			Tx: db, Presets: s, Promotions: s, Bind: s.Bind, Hints: db.Hints(), HintTopic: actdomain.PrefTopic,
		})
	})
}

func TestListAtSharedSnapshotAndTx(t *testing.T) {
	matrix.Run(t, []store.Migrations{agentsql.Migrations()}, func(t *testing.T, db store.DB) {
		ctx := t.Context()
		s := agentsql.New(db, wallclock.Clock{})
		owner := kernel.OwnerID("owner-listat")
		other := kernel.OwnerID("owner-other")
		mk := func(o kernel.OwnerID, id domain.PresetID, name, desc string) domain.Preset {
			p, _, err := domain.NewPreset(o, id, domain.Spec{Name: name, Description: desc, Mode: domain.ModeAgent})
			if err != nil {
				t.Fatal(err)
			}
			stored, err := s.Create(ctx, p)
			if err != nil {
				t.Fatal(err)
			}
			return stored
		}
		mk(owner, "p1", "First", "desc 1")
		mk(owner, "p2", "Second", "desc 2")
		mk(other, "p3", "Other", "desc 3")
		if err := s.Reorder(ctx, owner, []domain.PresetID{"p2", "p1"}); err != nil {
			t.Fatal(err)
		}

		want, err := s.List(ctx, owner)
		if err != nil {
			t.Fatal(err)
		}
		if len(want) != 2 || want[0].ID() != "p2" || want[1].ID() != "p1" {
			t.Fatalf("List = %+v, want [p2 p1]", want)
		}

		// ListAt inside db.Read matches List exactly without opening another Tx.
		var fromRead []domain.Preset
		if err := db.Read(ctx, func(_ context.Context, sn store.Snapshot) error {
			var err error
			fromRead, err = s.ListAt(sn, owner)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(fromRead, want) {
			t.Fatalf("ListAt(Read) = %+v, want %+v", fromRead, want)
		}

		// ListAt inside db.InTx works because store.Tx embeds store.Snapshot.
		var fromTx []domain.Preset
		if err := db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			var err error
			fromTx, err = s.ListAt(tx, owner)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(fromTx, want) {
			t.Fatalf("ListAt(InTx) = %+v, want %+v", fromTx, want)
		}
	})
}

func TestPresetImageModelPersists(t *testing.T) {
	matrix.Run(t, []store.Migrations{agentsql.Migrations()}, func(t *testing.T, db store.DB) {
		ctx := t.Context()
		s := agentsql.New(db, wallclock.Clock{})
		p, _, err := domain.NewPreset("o1", "p-img", domain.Spec{
			Name: "Artist", Mode: domain.ModeAgent, Model: "m1", ImageModel: "img-1", ToolGroups: []string{"image"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Create(ctx, p); err != nil {
			t.Fatal(err)
		}
		got, err := s.Get(ctx, "o1", "p-img")
		if err != nil {
			t.Fatal(err)
		}
		if got.Spec().ImageModel != "img-1" {
			t.Fatalf("stored ImageModel = %q, want img-1", got.Spec().ImageModel)
		}
	})
}

package data_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

func TestMigrationParity(t *testing.T) {
	storetest.CheckMigrationParity(t, []store.Migrations{memorydata.Migrations()})
}

func TestSettings(t *testing.T) {
	matrix.Run(t, []store.Migrations{memorydata.Migrations()}, func(t *testing.T, db store.DB) {
		for _, c := range []struct {
			name string
			fn   func(*testing.T, store.DB)
		}{
			{"MissingRowIsOff", testMissingRowIsOff},
			{"SaveRoundTripAndCAS", testSaveRoundTripAndCAS},
			{"ConcurrentSetsConverge", testConcurrentSetsConverge},
			{"HintOnChangeOnly", testHintOnChangeOnly},
			{"StoredWithoutReadiness", testStoredWithoutReadiness},
		} {
			t.Run(c.name, func(t *testing.T) { c.fn(t, db) })
		}
	})
}

func uniq() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func newOwner() kernel.OwnerID { return kernel.OwnerID("o-" + uniq()) }

func must(t *testing.T, what string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

// get reads one owner's settings in a Tx of db.
func get(t *testing.T, db store.DB, o kernel.OwnerID) (domain.MemorySettings, uint64) {
	t.Helper()
	var (
		s domain.MemorySettings
		v uint64
	)
	must(t, "get", db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		var err error
		s, v, err = memorydata.Binder(db)(tx).Settings.Get(ctx, o)
		return err
	}))
	return s, v
}

func save(db store.DB, s domain.MemorySettings, base uint64) error {
	return db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		return memorydata.Binder(db)(tx).Settings.Save(ctx, s, base)
	})
}

func testMissingRowIsOff(t *testing.T, db store.DB) {
	o := newOwner()
	s, v := get(t, db, o)
	if v != 0 || s.Enabled() || s.Owner() != o {
		t.Fatalf("missing row: %+v v%d; want Off, v0", s, v)
	}
}

func testSaveRoundTripAndCAS(t *testing.T, db store.DB) {
	o := newOwner()
	on, _ := domain.NewSettings(o).SetEnabled(true)
	must(t, "create", save(db, on, 0))
	if err := save(db, on, 0); !errors.Is(err, app.ErrVersionConflict) {
		t.Fatalf("second create: err = %v; want ErrVersionConflict", err)
	}
	off, _ := on.SetEnabled(false)
	must(t, "save off", save(db, off, 1))
	if err := save(db, off, 1); !errors.Is(err, app.ErrVersionConflict) {
		t.Fatalf("stale save: err = %v; want ErrVersionConflict", err)
	}
	if got, v := get(t, db, o); v != 2 || got.Enabled() {
		t.Fatalf("round trip: %+v v%d; want off v2", got, v)
	}
}

// Old preferences_patch_test PreservesOtherFields, store half: concurrent
// sets never fail or get lost; each owner's switch keeps its own value.
func testConcurrentSetsConverge(t *testing.T, db store.DB) {
	svc := app.NewSettingsService(db, memorydata.Binder(db))
	alice, bob := newOwner(), newOwner()
	var wg sync.WaitGroup
	for i := range 6 {
		o := alice
		if i%2 == 1 {
			o = bob
		}
		wg.Go(func() {
			if _, err := svc.SetEnabled(context.Background(), kernel.Principal{Owner: o}, o == alice); err != nil {
				t.Errorf("concurrent set %s: %v", o, err)
			}
		})
	}
	wg.Wait()
	for o, want := range map[kernel.OwnerID]bool{alice: true, bob: false} {
		got, err := svc.Get(context.Background(), kernel.Principal{Owner: o})
		must(t, "get", err)
		if got.Enabled() != want {
			t.Fatalf("%s enabled = %v; want %v", o, got.Enabled(), want)
		}
	}
	if _, v := get(t, db, alice); v != 1 {
		t.Fatalf("alice version = %d; want 1 (one real change)", v)
	}
}

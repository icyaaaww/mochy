package sql

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	egressdomain "github.com/mochyai/mochy/internal/egress/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// Owner-wide settings writes racing each other on PG (SQLite's one writer
// orders them anyway): each succeeds and the result is one of them whole.
func TestSettingsRaces(t *testing.T) {
	runMatrix(t, []repoCase{
		{"ConcurrentChannelOrder", concurrentChannelOrder},
		{"ConcurrentResetChannels", concurrentResetChannels},
		{"ConcurrentModelCreate", concurrentModelCreate},
	})
}

const racers = 32

// race runs fn(i) for i < racers at once and fails on any error.
func race(t *testing.T, fn func(i int) error) {
	t.Helper()
	errs := make([]error, racers)
	var wg sync.WaitGroup
	for i := range racers {
		wg.Add(1)
		go func() { defer wg.Done(); errs[i] = fn(i) }()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
}

func keyedChannel(t *testing.T, o kernel.OwnerID, key string) *domain.Channel {
	t.Helper()
	c := newChannel(t, domain.OwnerScope(o), key)
	if err := c.SetClientKey(key); err != nil {
		t.Fatal(err)
	}
	return c
}

func concurrentChannelOrder(t *testing.T, db store.DB) {
	o, s := owner(), NewSettings(db)
	keys := []string{"a", "b", "c", "d"}
	for _, k := range keys {
		if err := NewChannels(db).Save(t.Context(), keyedChannel(t, o, k)); err != nil {
			t.Fatal(err)
		}
	}
	orders := make([][]string, racers)
	for i := range orders {
		orders[i] = append(slices.Clone(keys[i%4:]), keys[:i%4]...)
	}
	race(t, func(i int) error { return s.SetChannelOrder(t.Context(), o, orders[i], nil) })
	got, err := s.ChannelOrder(t.Context(), o, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(orders, func(w []string) bool { return slices.Equal(w, got) }) {
		t.Fatalf("order %v is none of the written ones", got)
	}
}

// Each reset stores channels p1 and p2 under fresh ids, places both and
// binds model m1 to its p1: after the race the owner holds one reset's
// set, m1 bound once to its p1.
func concurrentResetChannels(t *testing.T, db store.DB) {
	o, s := owner(), NewSettings(db)
	m := newModel(t, domain.OwnerScope(o), "m1")
	if err := m.SetClientKey("m1"); err != nil {
		t.Fatal(err)
	}
	if err := NewCatalog(db).Save(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	race(t, func(i int) error {
		var chans []*domain.Channel
		var placed []domain.ChannelID
		for _, k := range []string{"p1", "p2"} {
			c, err := domain.NewChannel(domain.ChannelID(fmt.Sprintf("ch_%s_%02d_%s", o, i, k)), domain.OwnerScope(o), k,
				"https://api.example.com/v1", domain.FormatOpenAI, domain.Location{Kind: egressdomain.LocationServer}, domain.NoCredential(), nil)
			if err == nil {
				err = c.SetClientKey(k)
			}
			if err != nil {
				return err
			}
			chans, placed = append(chans, c), append(placed, c.ID())
		}
		return s.ResetChannels(t.Context(), o, chans, placed,
			[]app.ChannelModelBinding{{Channel: chans[0].ID(), Model: "m1", Upstream: "up"}})
	})
	got, err := s.ChannelOrder(t.Context(), o, nil)
	if err != nil || !slices.Equal(got, []string{"p1", "p2"}) {
		t.Fatalf("order %v, %v; want [p1 p2]", got, err)
	}
	p1, err := s.ChannelByKey(t.Context(), domain.OwnerScope(o), "p1")
	if err != nil {
		t.Fatal(err)
	}
	bound, err := NewCatalog(db).Get(t.Context(), domain.OwnerScope(o), m.ID())
	if err != nil {
		t.Fatal(err)
	}
	if bs := bound.Bindings(); len(bs) != 1 || bs[0].Channel != p1.ID() {
		t.Fatalf("m1 bindings %v, want one to %s", bs, p1.ID())
	}
}

// Models created at once each take their own catalog position.
func concurrentModelCreate(t *testing.T, db store.DB) {
	o := owner()
	race(t, func(i int) error {
		return NewCatalog(db).Save(t.Context(), newModel(t, domain.OwnerScope(o), fmt.Sprintf("m%02d", i)))
	})
	var pos []int64
	err := db.Read(t.Context(), func(_ context.Context, s store.Snapshot) error {
		rows, err := query.Of(s).Query(`SELECT position FROM model_catalog WHERE owner = ? ORDER BY position`, string(o))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p int64
			if err := rows.Scan(&p); err != nil {
				return err
			}
			pos = append(pos, p)
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(pos) != racers || len(slices.Compact(slices.Clone(pos))) != racers {
		t.Fatalf("positions %v, want %d distinct", pos, racers)
	}
}

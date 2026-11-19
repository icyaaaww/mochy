package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/usage/domain"
)

// TestSiteStats: only an admin reads the site-wide summary; it sums every
// owner's hours per (owner, model) in the range, under OwnerStats' bounds.
func TestSiteStats(t *testing.T) {
	db := newFakeDB()
	h := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	row := func(o kernel.OwnerID, at time.Time, model string, in int64) domain.RollupDelta {
		return domain.RollupDelta{Key: domain.RollupKey{View: domain.ViewOwnerHourly, Owner: o, Hour: at, CatalogModelID: model,
			ChannelID: "c"}, Counts: domain.Counts{Completed: 1}, Tokens: domain.Tokens{Input: in}}
	}
	db.add([]domain.RollupDelta{row("o1", h, "m", 1), row("o1", h.Add(time.Hour), "m", 2), row("o2", h, "m", 10),
		row("o2", h.Add(-time.Hour), "m", 100)})
	q := NewSiteStats(db)
	admin := identity.WithPrincipal(context.Background(), kernel.Principal{Owner: "o1", Admin: true})
	user := identity.WithPrincipal(context.Background(), kernel.Principal{Owner: "o1"})
	if _, err := q.Do(user, h, h.Add(2*time.Hour)); !errors.Is(err, identity.ErrNotAdmin) {
		t.Fatalf("non-admin: %v; want ErrNotAdmin", err)
	}
	if _, err := q.Do(context.Background(), h, h.Add(2*time.Hour)); !errors.Is(err, identity.ErrNotAdmin) {
		t.Fatalf("no caller: %v; want ErrNotAdmin", err)
	}
	got, err := q.Do(admin, h, h.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	want := map[kernel.OwnerID]int64{"o1": 3, "o2": 10}
	if len(got) != 2 {
		t.Fatalf("rows %+v; want one per owner", got)
	}
	for _, r := range got {
		if r.CatalogModelID != "m" || r.Tokens.Input != want[r.Owner] {
			t.Fatalf("rows %+v; want %v", got, want)
		}
	}
	for name, rng := range map[string][2]time.Time{"off the hour": {h.Add(time.Minute), h.Add(time.Hour)}, "empty": {h, h},
		"too long": {h, h.Add(MaxStatsSpan + time.Hour)}} {
		if _, err := q.Do(admin, rng[0], rng[1]); !errors.Is(err, ErrInvalidQuery) {
			t.Errorf("%s: %v; want ErrInvalidQuery", name, err)
		}
	}
}

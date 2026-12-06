package app

import (
	"context"
	"time"

	identitydomain "github.com/mochyai/mochy/internal/identity/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/monitor/domain"
)

// zone is the one place a cron request's zone is chosen: its timezone
// argument, else the user's, else UTC, defaulted. A request without a
// cron rule has none; an argument that names no zone a monitor takes
// (identitydomain.LoadTimeZone) is nil, which domain.Admit refuses.
func (s *Service) zone(ctx context.Context, owner kernel.OwnerID, r domain.Request) (*time.Location, bool, error) {
	switch {
	case r.Cron == nil:
		return nil, false, nil
	case r.Timezone != nil:
		return loadZone(*r.Timezone), false, nil
	}
	name, err := s.d.Zones.TimeZone(ctx, owner)
	if err != nil {
		return nil, false, err
	}
	if loc := loadZone(name); loc != nil {
		return loc, false, nil
	}
	if name != "" {
		s.d.Log.WarnContext(ctx, "monitor: the user's time zone is not one a monitor takes; using UTC", "owner", owner, "zone", name)
	}
	return time.UTC, true, nil
}

// loadZone is the zone name names, nil for one a monitor does not take:
// the caller refuses it, or falls back to UTC and says so.
func loadZone(name string) *time.Location {
	loc, err := identitydomain.LoadTimeZone(name)
	if err != nil {
		return nil
	}
	return loc
}

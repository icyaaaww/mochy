package app_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
	_ "time/tzdata" // the zones resolve the same on every host

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/monitor/app"
	"github.com/mochyai/mochy/internal/monitor/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// zones is the users' time zones as identity keeps them.
type zones struct {
	mu    sync.Mutex
	names map[kernel.OwnerID]string
	err   error
	reads int
}

func (z *zones) TimeZone(_ context.Context, o kernel.OwnerID) (string, error) {
	z.mu.Lock()
	defer z.mu.Unlock()
	z.reads++
	return z.names[o], z.err
}

func (z *zones) set(o kernel.OwnerID, name string) {
	z.mu.Lock()
	defer z.mu.Unlock()
	if z.names == nil {
		z.names = map[kernel.OwnerID]string{}
	}
	z.names[o] = name
}

// daily is a cron monitor at rule; command is optional.
func daily(rule, command string) domain.Request {
	r := domain.Request{Description: "report", Prompt: "write the daily report", Cron: &rule}
	if command != "" {
		r.Command = &command
	}
	return r
}

// A cron monitor runs in the user's time zone by default, which it keeps
// on its row: its first tick is the rule's first match there.
func TestCreateCronInTheUsersZone(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.zones.set(owner, "Asia/Shanghai")
		m := f.create(f.in("c1", daily("0 9 * * *", "")))
		want := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
		r := m.Receipt()
		if !m.NextAt.Equal(want) || r.TimeZone != "Asia/Shanghai" || r.TimeZoneDefaulted || r.NextFireAt != "2026-12-05T09:00:00+08:00" {
			t.Fatalf("created %+v receipt %+v", m, r)
		}
		got := f.row(m.ID)
		if got.Cron != "0 9 * * *" || got.ZoneName() != "Asia/Shanghai" || !got.NextAt.Equal(want) || got.Interval != 0 || !got.At.IsZero() {
			t.Fatalf("stored %+v", got)
		}
		if it := f.item(m.ID); !it.Due().Equal(want) {
			t.Fatalf("item due %v", it.Due())
		}
		// A replay names the zone and its clock again.
		if again := f.create(f.in("c1", daily("0 9 * * *", ""))).Receipt(); again != r {
			t.Fatalf("replay receipt %+v", again)
		}
	})
}

// The call's timezone wins over the user's, which is then not read; a name
// the embedded tzdata does not carry is refused and writes nothing;
// without either the zone is UTC, defaulted, as it is for a user's zone a
// monitor does not take.
func TestCreateCronZoneChoice(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.zones.set(owner, "Asia/Shanghai")
		r := daily("0 9 * * *", "")
		r.Timezone = ptr("America/New_York")
		m := f.create(f.in("c1", r))
		if m.ZoneName() != "America/New_York" || m.ZoneDefaulted || f.zones.reads != 0 {
			t.Fatalf("zone %q defaulted %v, user zone read %d times", m.ZoneName(), m.ZoneDefaulted, f.zones.reads)
		}
		for _, bad := range []string{"Mars/Olympus", "", "Local", "posixrules", "./Asia/Shanghai", "posix/Asia/Shanghai", "asia/shanghai"} {
			r.Timezone = ptr(bad)
			if _, err := f.svc.Create(f.ctx(), f.in("c2", r)); !errors.Is(err, domain.ErrRejected) || !strings.Contains(err.Error(), "IANA") {
				t.Fatalf("timezone %q: %v", bad, err)
			}
		}
		if ms, err := f.svc.List(f.ctx(), domain.Reach{Owner: owner, Tree: tree}); err != nil || len(ms) != 1 {
			t.Fatalf("%d monitors after a refusal: %v", len(ms), err)
		}
		f.zones.set(owner, "")
		if m := f.create(f.in("c3", daily("0 9 * * *", ""))); m.ZoneName() != "UTC" || !m.Receipt().TimeZoneDefaulted {
			t.Fatalf("no zone: %q defaulted %v", m.ZoneName(), m.ZoneDefaulted)
		}
		f.zones.set(owner, "Gone/Zone")
		if m := f.create(f.in("c4", daily("0 9 * * *", ""))); m.ZoneName() != "UTC" || !m.ZoneDefaulted {
			t.Fatalf("a zone a monitor does not take: %q", m.ZoneName())
		}
		f.zones.err = errTestFailed
		if _, err := f.svc.Create(f.ctx(), f.in("c5", daily("0 9 * * *", ""))); !errors.Is(err, errTestFailed) {
			t.Fatalf("a failed read of the user's zone: %v", err)
		}
		// Only a cron rule reads the user's zone.
		f.create(f.in("c6", every(everyTenMin, "")))
	})
}

// Each tick moves to the rule's next match in its stored zone; ticks
// missed while nothing ran collapse into one.
func TestFireCronFollowsTheRule(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.zones.set(owner, "Asia/Shanghai")
		m := f.create(f.in("c1", daily("0 9 * * *", "check")))
		day := func(d int) time.Time { return time.Date(2026, 12, d, 1, 0, 0, 0, time.UTC) }
		wantOutcome(t, f.fireAt(m.ID), workdomain.OutcomeSucceeded, ptr(day(6)))
		if r := f.row(m.ID); !r.NextAt.Equal(day(6)) || !r.LastCheckedAt.Equal(day(5)) || !r.Active() {
			t.Fatalf("after the first tick %+v", r)
		}
		f.to(day(8).Add(time.Hour))
		wantOutcome(t, f.fire(), workdomain.OutcomeSucceeded, ptr(day(9)))
		if r := f.row(m.ID); !r.NextAt.Equal(day(9)) {
			t.Fatalf("missed ticks did not collapse: next %v", r.NextAt)
		}
	})
}

// recurring false with a check: a quiet match keeps the monitor, a later
// one that prints delivers and ends it.
func TestFireCronOnceKeepsCheckingUntilANotice(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		r := daily("0 9 * * *", "check")
		r.Recurring = ptr(false)
		m := f.create(f.in("c1", r))
		f.world.script("check", run{out: "\n"})
		f.fireAt(m.ID)
		if got := f.row(m.ID); !got.Active() || len(f.notices(branch)) != 0 {
			t.Fatalf("a quiet match: %+v", got)
		}
		f.world.script("check", run{out: "the deploy failed\n"})
		f.fireAt(m.ID)
		if got := f.row(m.ID); got.EndReason != domain.EndDone || len(f.notices(branch)) != 1 {
			t.Fatalf("a match that printed: %+v, %d notices", got, len(f.notices(branch)))
		}
	})
}

// The last match before the expiry ends the monitor quietly.
func TestFireCronExpires(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		r := daily("0 9 * * *", "")
		r.ExpiresInMS = ptr(int64(30 * time.Hour / time.Millisecond))
		m := f.create(f.in("c1", r))
		f.fireAt(m.ID)
		if got := f.row(m.ID); got.EndReason != domain.EndExpired || len(f.notices(branch)) != 1 {
			t.Fatalf("after the last match: %+v", got)
		}
	})
}

// A user who changes their time zone later leaves a monitor on the zone
// it was created in.
func TestFireCronKeepsItsStoredZone(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.zones.set(owner, "Asia/Shanghai")
		m := f.create(f.in("c1", daily("0 9 * * *", "check")))
		f.zones.set(owner, "America/New_York")
		next := time.Date(2026, 12, 6, 1, 0, 0, 0, time.UTC)
		wantOutcome(t, f.fireAt(m.ID), workdomain.OutcomeSucceeded, &next)
		if r := f.row(m.ID); r.ZoneName() != "Asia/Shanghai" || !r.NextAt.Equal(next) {
			t.Fatalf("after the user's zone changed: %q next %v", r.ZoneName(), r.NextAt)
		}
	})
}

// zoneOnInsert stores every monitor with zone, as a row written where its
// zone loaded and read where it does not.
type zoneOnInsert struct {
	app.Repo
	zone *time.Location
}

func (r zoneOnInsert) Insert(m domain.Monitor) error {
	m.Zone = r.zone
	return r.Repo.Insert(m)
}

// A stored zone this server does not load ("" and "Local" included) ends
// the monitor failed at its first tick, saying which zone, without a
// check, a notice or a retry.
func TestFireCronUnreadableZoneEndsFailed(t *testing.T) {
	for _, name := range []string{"Gone/Zone", "", "Local"} {
		t.Run(name, func(t *testing.T) {
			matrix.Run(t, migrations, func(t *testing.T, db store.DB) {
				f := newFxWith(t, db, func(d app.Deps) app.Deps {
					bind := d.Bind
					d.Bind = func(tx store.Tx) app.Repo { return zoneOnInsert{bind(tx), time.FixedZone(name, 0)} }
					return d
				})
				m := f.create(f.in("c1", daily("0 9 * * *", "check")))
				now := f.row(m.ID).NextAt
				wantOutcome(t, f.fireAt(m.ID), workdomain.OutcomeSucceeded, &now)
				got := f.row(m.ID)
				if got.EndReason != domain.EndFailed || !strings.Contains(got.LastError, `time zone "`+name+`" does not load`) {
					t.Fatalf("after its tick: %+v", got)
				}
				if n := f.world.started(tick(m, m.NextAt)); n != 0 || len(f.notices(branch)) != 0 {
					t.Fatalf("%d checks, %d notices", n, len(f.notices(branch)))
				}
				f.fire()
				f.noLiveItem(m.ID)
			})
		})
	}
}

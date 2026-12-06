package domain_test

import (
	"errors"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // the zones resolve the same on every host

	"github.com/mochyai/mochy/internal/monitor/domain"
)

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func utc(s string) time.Time {
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return v.UTC()
}

func cron(rule string) domain.Request {
	return domain.Request{Description: "daily report", Prompt: "write the report", Cron: str(rule)}
}

// admitIn admits r at now with its rule's zone chosen as loc.
func admitIn(r domain.Request, loc *time.Location, now time.Time) (domain.Monitor, error) {
	o := origin
	o.Zone = loc
	return domain.Admit(r, o, now)
}

// firings are the first n instants a checked rule fires at in loc after
// now, each tick quiet and run on time.
func firings(t *testing.T, rule string, loc *time.Location, now time.Time, n int) []time.Time {
	t.Helper()
	r := withCommand(cron(rule))
	r.ExpiresInMS = msOf(domain.MaxExpiry)
	m, err := admitIn(r, loc, now)
	if err != nil {
		t.Fatal(err)
	}
	var out []time.Time
	for {
		out = append(out, m.NextAt)
		if len(out) == n {
			return out
		}
		s := m.Advance(domain.Classify(quiet, ""), m.NextAt)
		if !s.Row.Active() {
			t.Fatalf("%q ended %s after %v", rule, s.Row.EndReason, out)
		}
		m = s.Row
	}
}

func wantFirings(t *testing.T, rule string, loc *time.Location, now time.Time, want ...string) {
	t.Helper()
	got := firings(t, rule, loc, now, len(want))
	for i, w := range want {
		if !got[i].Equal(utc(w)) {
			t.Fatalf("%q in %s from %s: firing %d is %s, want %s (all %v)", rule, loc, now, i, got[i].Format(time.RFC3339), w, got)
		}
	}
}

func TestCronFieldsAndNames(t *testing.T) {
	from := utc("2026-12-04T09:00:00Z") // a Friday
	for _, c := range []struct {
		rule string
		want []string
	}{
		{"0 9 * * *", []string{"2026-12-05T09:00:00Z", "2026-12-06T09:00:00Z"}},
		{"15,45 */6 * * *", []string{"2026-12-04T12:15:00Z", "2026-12-04T12:45:00Z", "2026-12-04T18:15:00Z"}},
		{"0 8-10/2 * * *", []string{"2026-12-04T10:00:00Z", "2026-12-05T08:00:00Z", "2026-12-05T10:00:00Z"}},
		{"50/5 9 * * *", []string{"2026-12-04T09:50:00Z", "2026-12-04T09:55:00Z", "2026-12-05T09:50:00Z"}},
		{"0 9 * * mon-fri", []string{"2026-12-07T09:00:00Z", "2026-12-08T09:00:00Z"}},
		{"0 9 * * 1-5", []string{"2026-12-07T09:00:00Z", "2026-12-08T09:00:00Z"}},
		// Sunday is 0 and 7.
		{"0 9 * * 7", []string{"2026-12-06T09:00:00Z", "2026-12-13T09:00:00Z"}},
		{"0 9 * * SUN", []string{"2026-12-06T09:00:00Z", "2026-12-13T09:00:00Z"}},
		{"0 9 * * 0", []string{"2026-12-06T09:00:00Z", "2026-12-13T09:00:00Z"}},
		{"0 0 1 JAN,Feb *", []string{"2027-01-01T00:00:00Z"}},
		// Vixie: a day field that begins with * intersects the other one,
		// */2 included; two restricted day fields are a union.
		{"0 9 */2 * MON", []string{"2026-12-07T09:00:00Z", "2026-12-21T09:00:00Z"}},
		{"0 9 1 * MON", []string{"2026-12-07T09:00:00Z", "2026-12-14T09:00:00Z", "2026-12-21T09:00:00Z",
			"2026-12-28T09:00:00Z", "2027-01-01T09:00:00Z"}},
		{"0 9 1 * *", []string{"2027-01-01T09:00:00Z"}},
		{"0 9 * * FRI", []string{"2026-12-11T09:00:00Z"}},
		// 7 is Sunday in a range too, and SUN ending one.
		{"0 9 * * 5-7", []string{"2026-12-05T09:00:00Z", "2026-12-06T09:00:00Z", "2026-12-11T09:00:00Z"}},
		{"0 9 * * FRI-7", []string{"2026-12-05T09:00:00Z", "2026-12-06T09:00:00Z", "2026-12-11T09:00:00Z"}},
		{"0 9 * * MON-SUN", []string{"2026-12-05T09:00:00Z", "2026-12-06T09:00:00Z", "2026-12-07T09:00:00Z"}},
		// A step past the field's range takes its first value only.
		{"*/60 * * * *", []string{"2026-12-04T10:00:00Z", "2026-12-04T11:00:00Z"}},
		{"*/90 9 * * *", []string{"2026-12-05T09:00:00Z", "2026-12-06T09:00:00Z"}},
		{"0 */24 * * *", []string{"2026-12-05T00:00:00Z", "2026-12-06T00:00:00Z"}},
		{"0 0 1 */12 *", []string{"2027-01-01T00:00:00Z"}},
		// A day of week with a step and no range end runs to Saturday:
		// 1/2 is Monday, Wednesday and Friday, never Sunday as 7.
		{"0 9 * * 1/2", []string{"2026-12-07T09:00:00Z", "2026-12-09T09:00:00Z", "2026-12-11T09:00:00Z", "2026-12-14T09:00:00Z"}},
		{"0 9 * * 0/3", []string{"2026-12-05T09:00:00Z", "2026-12-06T09:00:00Z", "2026-12-09T09:00:00Z", "2026-12-12T09:00:00Z"}},
	} {
		wantFirings(t, c.rule, time.UTC, from, c.want...)
	}
}

func TestCronRefusesWhatItDoesNotRead(t *testing.T) {
	for rule, why := range map[string]string{
		"":                               "has 0 fields",
		"* * * *":                        "has 4 fields",
		"0 * * * * *":                    "has 6 fields",
		"@daily":                         "has 1 fields",
		"@daily * * * *":                 `minute "@daily" is not a value`,
		"60 * * * *":                     "minute 60 is out of range 0-59",
		"* 24 * * *":                     "hour 24 is out of range 0-23",
		"* * 0 * *":                      "day of month 0 is out of range 1-31",
		"* * * 13 *":                     "month 13 is out of range 1-12",
		"* * * * 8":                      "day of week 8 is out of range 0-7",
		"5-1 * * * *":                    `minute range "5-1" runs backwards`,
		"*/0 * * * *":                    `minute step "0" is not a positive number`,
		"*/-1 * * * *":                   `minute step "-1" is not a positive number`,
		"*/ * * * *":                     `minute step "" is not a positive number`,
		"*/99999999999999999999 * * * *": `minute step "99999999999999999999" is not a positive number`,
		"*/2/3 * * * *":                  `minute step "2/3"`,
		"1,,2 * * * *":                   `minute "" is not a value`,
		"+1 * * * *":                     `minute "+1" is not a value`,
		"1-2-3 * * * *":                  `minute "2-3" is not a value`,
		"MON * * * *":                    `minute "MON" is not a value`,
		"* * * * MON-FUN":                `day of week "FUN" is not a value`,
		"*-5 * * * *":                    `minute "*" is not a value`,
		"0 9 * * 1-5 extra":              "has 6 fields",
	} {
		_, err := domain.Admit(cron(rule), origin, t0)
		if !errors.Is(err, domain.ErrRejected) || !strings.Contains(err.Error(), why) {
			t.Errorf("%q: %v, want %q", rule, err, why)
		}
	}
}

// Summer time in four zones: a skipped minute fires at the jump, once for
// every match of that jump; a repeated one fires at its first showing.
func TestCronAcrossSummerTime(t *testing.T) {
	ny, london := zone(t, "America/New_York"), zone(t, "Europe/London")
	howe, shanghai := zone(t, "Australia/Lord_Howe"), zone(t, "Asia/Shanghai")
	for _, c := range []struct {
		name, rule string
		loc        *time.Location
		from       string
		want       []string
	}{
		// 2026-03-08 02:00 EST jumps to 03:00 EDT (07:00Z): 02:00, 02:30
		// and 03:00 are one instant.
		{"New York skipped", "0,30 2,3 * * *", ny, "2026-03-07T12:00:00Z",
			[]string{"2026-03-08T07:00:00Z", "2026-03-08T07:30:00Z", "2026-03-09T06:00:00Z", "2026-03-09T06:30:00Z"}},
		// 2026-11-01 01:00-01:59 shows twice; 01:30 EDT is 05:30Z.
		{"New York repeated", "30 1 * * *", ny, "2026-10-31T12:00:00Z",
			[]string{"2026-11-01T05:30:00Z", "2026-11-02T06:30:00Z"}},
		{"New York created between the showings", "30 1 * * *", ny, "2026-11-01T06:10:00Z",
			[]string{"2026-11-02T06:30:00Z"}},
		// Created at 01:40 EDT, in the first showing: 01:30 has passed and
		// its second showing does not fire; 01:50 fires once, in EDT.
		{"New York created in the first showing", "30 1 * * *", ny, "2026-11-01T05:40:00Z",
			[]string{"2026-11-02T06:30:00Z"}},
		{"New York created in the first showing, later minute", "50 1 * * *", ny, "2026-11-01T05:40:00Z",
			[]string{"2026-11-01T05:50:00Z", "2026-11-02T06:50:00Z"}},
		// 2026-03-29 01:00 GMT jumps to 02:00 BST (01:00Z).
		{"London skipped", "30 1 * * *", london, "2026-03-28T12:00:00Z",
			[]string{"2026-03-29T01:00:00Z", "2026-03-30T00:30:00Z"}},
		{"London repeated", "30 1 * * *", london, "2026-10-24T12:00:00Z",
			[]string{"2026-10-25T00:30:00Z", "2026-10-26T01:30:00Z"}},
		// Lord Howe moves by half an hour: 2026-10-04 02:00 (+10:30) jumps
		// to 02:30 (+11), 15:30Z the day before.
		{"Lord Howe skipped", "15 2 * * *", howe, "2026-10-03T00:00:00Z",
			[]string{"2026-10-03T15:30:00Z", "2026-10-04T15:15:00Z"}},
		// 2026-04-05 01:30-01:59 shows twice; the first 01:45 is +11.
		{"Lord Howe repeated", "45 1 * * *", howe, "2026-04-04T00:00:00Z",
			[]string{"2026-04-04T14:45:00Z", "2026-04-05T15:15:00Z"}},
		{"Lord Howe created between the showings", "45 1 * * *", howe, "2026-04-04T15:00:00Z",
			[]string{"2026-04-05T15:15:00Z"}},
		{"Shanghai has no summer time", "0 9 * * *", shanghai, "2026-03-07T12:00:00Z",
			[]string{"2026-03-08T01:00:00Z", "2026-03-09T01:00:00Z", "2026-03-10T01:00:00Z"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			wantFirings(t, c.rule, c.loc, utc(c.from), c.want...)
		})
	}
}

// The floor is the closest two matches on the local clock, not the time
// between firings: on the day the clock jumps, 01:55 and the 02:55 that
// fires at 03:00 are an hour apart.
func TestCronFloorReadsTheLocalClock(t *testing.T) {
	ny := zone(t, "America/New_York")
	springDay := utc("2026-03-08T05:00:00Z")
	if _, err := admitIn(cron("55 * * * *"), ny, springDay); err != nil {
		t.Fatalf("an hourly reminder over the jump: %v", err)
	}
	for rule, gap := range map[string]string{"*/5 * * * *": "only 5 minutes apart", "0,5 * * * *": "only 5 minutes apart",
		"0,9 * * * *": "only 9 minutes apart", "*/10 * * * *": "", "0 9,10 * * *": "", "0 9 * * *": ""} {
		_, err := admitIn(cron(rule), ny, springDay)
		switch {
		case gap == "" && err != nil:
			t.Errorf("%q: %v", rule, err)
		case gap != "" && (!errors.Is(err, domain.ErrRejected) || !strings.Contains(err.Error(), gap) ||
			!strings.Contains(err.Error(), "10m0s: without a command every tick wakes the model")):
			t.Errorf("%q: %v, want %q", rule, err, gap)
		}
	}
	// A check runs every minute at most; a one-time reminder has no floor.
	if _, err := admitIn(withCommand(cron("* * * * *")), ny, springDay); err != nil {
		t.Errorf("a check every minute: %v", err)
	}
	r := cron("*/5 * * * *")
	r.Recurring = boolean(false)
	if _, err := admitIn(r, ny, springDay); err != nil {
		t.Errorf("a one-time reminder: %v", err)
	}
	// One match before the expiry has no gap to check.
	if _, err := admitIn(cron("0,5 9 9 3 *"), time.UTC, springDay); err == nil {
		t.Error("two matches five minutes apart were admitted")
	}
	r = cron("0,5 9 9 3 *")
	r.ExpiresInMS = msOf(28*time.Hour + 2*time.Minute)
	if _, err := admitIn(r, time.UTC, springDay); err != nil {
		t.Errorf("one match before the expiry: %v", err)
	}
}

func TestCronMatchesBeforeTheExpiryOnly(t *testing.T) {
	r := cron("0 9 * * *")
	r.ExpiresInMS = msOf(24 * time.Hour)
	_, err := admitIn(r, time.UTC, t0)
	if !errors.Is(err, domain.ErrRejected) ||
		!strings.Contains(err.Error(), "first fires at 2026-12-05T09:00:00Z, 1d 0h away") ||
		!strings.Contains(err.Error(), "it needs expires_in_ms of at least 86400001 (the limit is 2592000000)") {
		t.Fatalf("a match at the expiry: %v", err)
	}
	r.ExpiresInMS = msOf(24*time.Hour + time.Millisecond)
	if m, err := admitIn(r, time.UTC, t0); err != nil || !m.NextAt.Equal(t0.Add(24*time.Hour)) {
		t.Fatalf("a match a millisecond before the expiry: %+v %v", m, err)
	}
	for rule, why := range map[string]string{
		"0 0 31 2 *":   "never fires",
		"0 0 30 2 *":   "never fires",
		"0 0 31 4,6 *": "never fires",
		// A day field that begins with * intersects, */2 included: the
		// first day of a month that falls on an even weekday.
		"0 9 1 * */2": "first fires at 2027-04-01T09:00:00Z",
		// The next 29th of February is past any expiry.
		"0 0 29 2 *": "first fires at 2028-02-29T00:00:00Z, 451d 15h away, after the monitor expires (expires_in_ms 604800000): " +
			"it needs expires_in_ms of at least 39020400001, past the limit of 2592000000 (30 days)",
	} {
		_, err := admitIn(cron(rule), time.UTC, t0)
		if !errors.Is(err, domain.ErrRejected) || !strings.Contains(err.Error(), why) {
			t.Errorf("%q: %v, want %q", rule, err, why)
		}
	}
	// Two restricted day fields are a union: the Mondays of February fire.
	if _, err := admitIn(withCommand(cron("0 0 31 2 MON")), time.UTC, utc("2027-02-01T12:00:00Z")); err != nil {
		t.Errorf("a union with an impossible day: %v", err)
	}
}

// The last match strictly before the expiry is the last tick; a match at
// the expiry itself does not fire.
func TestCronExpiresQuietly(t *testing.T) {
	for _, d := range []time.Duration{30 * time.Hour, 48 * time.Hour} {
		r := withCommand(cron("0 9 * * *"))
		r.ExpiresInMS = msOf(d)
		m := admit(t, r)
		s := m.Advance(domain.Classify(quiet, ""), m.NextAt)
		if s.Row.EndReason != domain.EndExpired || s.Notice != nil {
			t.Fatalf("expiring in %s, after the match before the expiry: %+v", d, s)
		}
	}
}

// Ticks missed while nothing ran collapse into one: the next is the first
// match after the late tick ran.
func TestCronMissedBeatsCatchUpOnce(t *testing.T) {
	m := admit(t, withCommand(cron("*/10 * * * *")))
	s := m.Advance(domain.Classify(quiet, ""), t0.Add(3*time.Hour+time.Second))
	if !s.Row.NextAt.Equal(t0.Add(3*time.Hour + 10*time.Minute)) {
		t.Fatalf("next %v", s.Row.NextAt)
	}
}

// recurring false: with a check, the monitor keeps checking at later
// matches until one delivers; without one, the first match delivers and
// ends it.
func TestCronOnce(t *testing.T) {
	r := withCommand(cron("0 9 * * *"))
	r.Recurring = boolean(false)
	m := admit(t, r)
	first := tick(m, quiet)
	if !first.Row.Active() || first.Notice != nil || !first.Row.NextAt.Equal(m.NextAt.Add(24*time.Hour)) {
		t.Fatalf("a quiet first match: %+v", first)
	}
	second := tick(first.Row, printed("deploy failed"))
	if second.Row.EndReason != domain.EndDone || second.Notice == nil {
		t.Fatalf("the second match with an event: %+v", second)
	}

	r = cron("0 9 * * *")
	r.Recurring = boolean(false)
	m = admit(t, r)
	if s := m.Advance(noCommand, m.NextAt); s.Row.EndReason != domain.EndDone || s.Notice == nil {
		t.Fatalf("a reminder: %+v", s)
	}
}

// The caller chooses the zone; the receipt names it, gives the next
// firing on its clock with the offset, and says when it is UTC for want of
// another.
func TestCronTimeZone(t *testing.T) {
	for _, c := range []struct {
		zone      *time.Location
		defaulted bool
		next      string
	}{
		{zone(t, "America/New_York"), false, "2026-12-04T09:00:00-05:00"},
		{zone(t, "Asia/Shanghai"), false, "2026-12-05T09:00:00+08:00"},
		{time.UTC, true, "2026-12-05T09:00:00Z"},
	} {
		o := origin
		o.Zone, o.ZoneDefaulted = c.zone, c.defaulted
		m, err := domain.Admit(cron("0 9 * * *"), o, t0)
		if err != nil {
			t.Fatal(err)
		}
		got := m.Receipt()
		want := domain.Receipt{TaskID: string(m.ID), NextFireAt: c.next, ExpiresAt: "2026-12-11T09:00:00Z",
			TimeZone: c.zone.String(), TimeZoneDefaulted: c.defaulted}
		if m.Zone != c.zone || got != want || !m.NextAt.Equal(utc(c.next)) {
			t.Fatalf("%s: receipt %+v, want %+v", c.zone, got, want)
		}
	}
	o, r := origin, cron("0 9 * * *")
	o.Zone, r.Timezone = nil, str("Mars/Olympus")
	if _, err := domain.Admit(r, o, t0); !errors.Is(err, domain.ErrRejected) || !strings.Contains(err.Error(), `timezone "Mars/Olympus" is not an IANA`) {
		t.Errorf("a timezone that names no zone: %v", err)
	}
	at := once(time.Hour)
	at.Timezone = str("Asia/Shanghai")
	if _, err := domain.Admit(at, origin, t0); !errors.Is(err, domain.ErrRejected) || !strings.Contains(err.Error(), "only for cron") {
		t.Errorf("timezone with at: %v", err)
	}
	both := cron("0 9 * * *")
	both.IntervalMS = msOf(time.Hour)
	if _, err := domain.Admit(both, origin, t0); !errors.Is(err, domain.ErrRejected) || !strings.Contains(err.Error(), "exactly one") {
		t.Errorf("cron with interval_ms: %v", err)
	}
}

// The panel shows the rule and its zone; MonitorList its schedule.
func TestCronViews(t *testing.T) {
	o := origin
	o.Zone = zone(t, "Asia/Shanghai")
	m, err := domain.Admit(cron("  0  9 * *   1-5 "), o, t0)
	if err != nil {
		t.Fatal(err)
	}
	v, e := m.View(), m.Entry()
	if m.Cron != "0 9 * * 1-5" || v.Cron != m.Cron || v.TimeZone != "Asia/Shanghai" || v.IntervalMS != 0 || v.At != "" ||
		e.Schedule != "cron 0 9 * * 1-5 in Asia/Shanghai" || e.NextFireAt != "2026-12-07T01:00:00Z" {
		t.Fatalf("view %+v entry %+v", v, e)
	}
}

// A stored rule this server cannot read ends the monitor as failed.
func TestCronUnreadableEndsFailed(t *testing.T) {
	m := admit(t, withCommand(cron("0 9 * * *")))
	m.Cron = "0 9 * *"
	if s := tick(m, quiet); s.Row.EndReason != domain.EndFailed || !strings.Contains(s.Row.LastError, "has 4 fields") {
		t.Errorf("%+v", s.Row)
	}
}

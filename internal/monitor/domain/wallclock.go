package domain

import (
	"fmt"
	"strings"
	"time"
)

// firstMatchWithin is how far ahead a refused rule's first match is
// looked for: any rule that is not Never matches within it, the 29th of
// February coming once in at most eight years.
const firstMatchWithin = 9 * 366 * 24 * time.Hour

// admitCron admits a wall-clock rule in o.Zone. Its first firing is the
// first match after now and strictly before the expiry. Without a command,
// matches of a recurring rule are at least MinIntervalNoCommandRecurring
// apart on the local clock; a check is at least MinIntervalWithCommand
// apart, which whole minutes always are; a one-time reminder has no floor.
func admitCron(m *Monitor, r Request, o Origin, now time.Time, expiresIn int64) error {
	expr := strings.Join(strings.Fields(*r.Cron), " ")
	rule, err := ParseCron(expr)
	if err != nil {
		return reject("cron %q: %s", expr, err)
	}
	if o.Zone == nil {
		return reject("timezone %q is not an IANA time zone name, such as Asia/Shanghai or America/New_York", *r.Timezone)
	}
	m.Recurring = r.Recurring == nil || *r.Recurring
	least := MinIntervalWithCommand
	switch {
	case m.Command == "" && m.Recurring:
		least = MinIntervalNoCommandRecurring
	case m.Command == "":
		least = 0
	}
	s := scanCron(rule, o.Zone, now, m.ExpiresAt, least)
	switch {
	case s.matches == 0:
		return neverBefore(rule, expr, o.Zone, now, expiresIn)
	case s.close:
		return reject("cron %q matches %s and %s, only %d minutes apart (%s); the least for this monitor is %s%s",
			expr, wallText(s.from), wallText(s.to), s.to-s.from, o.Zone, least, leastWhy(m))
	}
	m.Cron, m.Zone, m.ZoneDefaulted = expr, o.Zone, o.ZoneDefaulted
	m.NextAt = s.first
	return nil
}

// neverBefore refuses a rule with no match before the expiry: one that
// never matches, and one whose first match needs a later expiry, naming
// that match and the expires_in_ms it needs against the 30-day limit.
func neverBefore(rule Cron, expr string, loc *time.Location, now time.Time, expiresIn int64) error {
	if rule.Never() {
		return reject("cron %q never fires: no month it names has that day", expr)
	}
	first, ok := rule.next(loc, now, now.Add(firstMatchWithin))
	if !ok {
		return reject("cron %q never fires", expr)
	}
	need := first.Sub(now).Milliseconds() + 1
	msg := fmt.Sprintf("cron %q first fires at %s, %s away, after the monitor expires (expires_in_ms %d): it needs expires_in_ms of at least %d",
		expr, first.In(loc).Format(time.RFC3339), days(need), expiresIn, need)
	if need > MaxExpiry.Milliseconds() {
		return reject("%s, past the limit of %d (30 days), so no monitor lives to its first match", msg, MaxExpiry.Milliseconds())
	}
	return reject("%s (the limit is %d)", msg, MaxExpiry.Milliseconds())
}

// cronScan is what admission reads of a rule's matches before the expiry:
// the first firing, whether there are several, and the first two on the
// local clock closer than the least spacing.
type cronScan struct {
	first    time.Time
	matches  int
	close    bool
	from, to int64
}

// scanCron walks rule's matches strictly after now and before until; it
// stops at the first two closer than least, or after the first match when
// whole minutes cannot be closer than least.
func scanCron(rule Cron, loc *time.Location, now, until time.Time, least time.Duration) cronScan {
	var s cronScan
	rule.walk(loc, now, until, func(wall int64, at time.Time) bool {
		s.matches++
		if s.matches == 1 {
			s.first, s.to = at, wall
			return least > time.Minute
		}
		s.from, s.to = s.to, wall
		s.close = s.to-s.from < int64(least/time.Minute)
		return !s.close
	})
	return s
}

// Unreadable says why a cron monitor's stored rule or zone does not read
// on this server, "" when it does or the monitor has no rule.
func (m Monitor) Unreadable() string {
	switch {
	case m.Cron == "":
		return ""
	case m.Zone == nil:
		return fmt.Sprintf("the monitor's time zone %q does not load on this server", m.ZoneUnloaded)
	}
	if _, err := ParseCron(m.Cron); err != nil {
		return "the monitor's cron rule could not be read: " + err.Error()
	}
	return ""
}

// nextMatch moves a cron monitor's NextAt to its first firing after from,
// so beats missed while nothing ran collapse into one; with none before
// the expiry it ends quietly. A rule that cannot be read ends it as
// failed.
func (r Monitor) nextMatch(from, now time.Time) Monitor {
	rule, err := ParseCron(r.Cron)
	if err != nil {
		r.LastError = "the monitor's cron rule could not be read: " + err.Error()
		return r.end(EndFailed, now)
	}
	next, ok := rule.next(r.Zone, from, r.ExpiresAt)
	if !ok {
		return r.end(EndExpired, now)
	}
	r.NextAt = next
	return r
}

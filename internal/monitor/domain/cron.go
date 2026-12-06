package domain

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Cron is a five-field cron rule: the minutes, hours, days of the month,
// months and days of the week it matches, each a bit set. Day of week 7 is
// kept as 0, Sunday.
type Cron struct {
	minute, hour, dom, month, dow uint64
	// domStar and dowStar: the field begins with "*" ("*/2" too). When
	// either does, a day matches both day fields; when neither does, either
	// one is enough. This is vixie cron's rule.
	domStar, dowStar bool
}

type cronField struct {
	name   string
	lo, hi int
	// end is where a value with a step and no range, 5/15, runs to: hi,
	// but Saturday for the day of week, so 1/2 does not reach 7.
	end int
	// names[i] is the value base+i.
	names []string
	base  int
}

var cronFields = [5]cronField{
	{name: "minute", lo: 0, hi: 59, end: 59},
	{name: "hour", lo: 0, hi: 23, end: 23},
	{name: "day of month", lo: 1, hi: 31, end: 31},
	{name: "month", lo: 1, hi: 12, end: 12, base: 1,
		names: []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}},
	{name: "day of week", lo: 0, hi: 7, end: 6, names: []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}},
}

// ParseCron reads a rule of five space-separated fields: minute (0-59),
// hour (0-23), day of month (1-31), month (1-12 or JAN-DEC) and day of
// week (0-7, where 0 and 7 are Sunday, or SUN-SAT). A field is a
// comma-separated list of items; an item is *, a value or a range a-b,
// optionally followed by /step, any positive number an int holds. A value
// followed by /step runs to the field's end (Saturday for the day of
// week), and SUN ending a range is 7. There are no aliases (@daily) and no
// seconds. The error is a sentence for the model.
func ParseCron(expr string) (Cron, error) {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return Cron{}, fmt.Errorf("has %d fields; a rule has 5: minute hour day-of-month month day-of-week", len(fields))
	}
	var c Cron
	sets := [5]*uint64{&c.minute, &c.hour, &c.dom, &c.month, &c.dow}
	for i, f := range fields {
		set, err := cronFields[i].parse(f)
		if err != nil {
			return Cron{}, err
		}
		*sets[i] = set
	}
	if c.dow&(1<<7) != 0 {
		c.dow = c.dow&^(1<<7) | 1
	}
	c.domStar, c.dowStar = fields[2][0] == '*', fields[4][0] == '*'
	return c, nil
}

func (f cronField) parse(text string) (uint64, error) {
	var set uint64
	for item := range strings.SplitSeq(text, ",") {
		span, stepText, stepped := strings.Cut(item, "/")
		lo, hi := f.lo, f.hi
		if span != "*" {
			from, to, ranged := strings.Cut(span, "-")
			var err error
			if lo, err = f.value(from); err != nil {
				return 0, err
			}
			hi = lo
			switch {
			case ranged:
				if hi, err = f.value(to); err != nil {
					return 0, err
				}
				// SUN ends a range of days as 7: MON-SUN is the whole week.
				if f.hi == 7 && strings.EqualFold(to, "sun") {
					hi = 7
				}
				if lo > hi {
					return 0, fmt.Errorf("%s range %q runs backwards", f.name, span)
				}
			case stepped:
				hi = f.end
			}
		}
		step := 1
		if stepped {
			n, err := strconv.Atoi(stepText)
			if err != nil || strings.Trim(stepText, "0123456789") != "" || n < 1 {
				return 0, fmt.Errorf("%s step %q is not a positive number", f.name, stepText)
			}
			// A step past the range takes its first value only; capped, v+step cannot overflow.
			step = min(n, f.hi+1)
		}
		for v := lo; v <= hi; v += step {
			set |= 1 << v
		}
	}
	return set, nil
}

func (f cronField) value(s string) (int, error) {
	for i, name := range f.names {
		if strings.EqualFold(s, name) {
			return f.base + i, nil
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || !digits(s) {
		return 0, fmt.Errorf("%s %q is not a value", f.name, s)
	}
	if n < f.lo || n > f.hi {
		return 0, fmt.Errorf("%s %d is out of range %d-%d", f.name, n, f.lo, f.hi)
	}
	return n, nil
}

// digits: s is one or two decimal digits, no sign; every value fits.
func digits(s string) bool {
	return len(s) > 0 && len(s) <= 2 && strings.Trim(s, "0123456789") == ""
}

// daysIn is the longest each month runs; February's 29 is a leap year's.
var daysIn = [13]int{0, 31, 29, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}

// Never reports whether no day ever matches: only when the day of month
// decides alone and none of its days exists in a month the rule names, as
// 31 in February. Any other rule matches some day, since every weekday
// falls on every date in some year.
func (c Cron) Never() bool {
	if !c.dowStar || c.domStar {
		return false
	}
	for m := 1; m <= 12; m++ {
		if c.month&(1<<m) != 0 && c.dom&(1<<(daysIn[m]+1)-1) != 0 {
			return false
		}
	}
	return true
}

// matchesDay reports whether the wall-clock day day (days since
// 1970-01-01) matches the month and the two day fields.
func (c Cron) matchesDay(day int64) bool {
	t := time.Unix(day*86400, 0).UTC()
	_, m, d := t.Date()
	if c.month&(1<<m) == 0 {
		return false
	}
	dom, dow := c.dom&(1<<d) != 0, c.dow&(1<<t.Weekday()) != 0
	if c.domStar || c.dowStar {
		return dom && dow
	}
	return dom || dow
}

// first is the first wall-clock minute from v to last (minutes since
// 1970-01-01 00:00 read on a local clock) that c matches. It skips a day
// or an hour that cannot match whole.
func (c Cron) first(v, last int64) (int64, bool) {
	for v <= last {
		switch {
		case !c.matchesDay(div(v, 1440)):
			v = (div(v, 1440) + 1) * 1440
		case c.hour&(1<<(mod(v, 1440)/60)) == 0:
			v = (div(v, 60) + 1) * 60
		case c.minute&(1<<mod(v, 60)) == 0:
			v++
		default:
			return v, true
		}
	}
	return 0, false
}

// walk calls yield with each wall-clock minute c matches in loc and the
// instant it fires, in order, for the instants strictly after after and
// strictly before until, until yield returns false. A minute the clock
// skips (summer time starts) fires at the instant of the jump, together
// with every other match of that jump; a minute the clock shows twice
// (summer time ends) fires at its first showing only, so a walk that starts
// between the two showings does not fire it.
func (c Cron) walk(loc *time.Location, after, until time.Time, yield func(wall int64, at time.Time) bool) {
	seen := wallOf(after, loc)
	if start, _ := after.In(loc).ZoneBounds(); !start.IsZero() {
		seen = max(seen, wallOf(start.Add(-time.Nanosecond), loc))
	}
	for at := after.Truncate(time.Minute).Add(time.Minute); at.Before(until); {
		local := at.In(loc)
		_, off := local.Zone()
		w := div(at.Unix()+int64(off), 60)
		switch {
		case w <= seen:
			// The clock went back over minutes already passed.
			at = at.Add(time.Duration(seen-w+1) * time.Minute)
			continue
		case w > seen+1:
			// The clock jumped: the minutes it skipped fire now, with w.
			for v, ok := c.first(seen+1, w); ok; v, ok = c.first(v+1, w) {
				if !yield(v, at) {
					return
				}
			}
			seen, at = w, at.Add(time.Minute)
			continue
		}
		// Up to the zone's end, or until, the clock runs evenly. On the
		// last day of a leap year ZoneBounds can report an end that is not
		// after the instant it was asked about (the stdlib's extension of a
		// zone by its TZ rule past the table); a span of one minute keeps
		// the offset it read and moves on.
		limit := until
		if _, end := local.ZoneBounds(); !end.IsZero() && end.Before(limit) {
			limit = end
			if !end.After(at) {
				limit = at.Add(time.Minute)
			}
		}
		last := w + int64((limit.Sub(at)+time.Minute-1)/time.Minute) - 1
		for v, ok := c.first(w, last); ok; v, ok = c.first(v+1, last) {
			if !yield(v, time.Unix(v*60-int64(off), 0).UTC()) {
				return
			}
		}
		seen, at = last, at.Add(time.Duration(last-w+1)*time.Minute)
	}
}

// next is c's first firing in loc strictly after after and strictly
// before until.
func (c Cron) next(loc *time.Location, after, until time.Time) (time.Time, bool) {
	var first time.Time
	c.walk(loc, after, until, func(_ int64, at time.Time) bool {
		first = at
		return false
	})
	return first, !first.IsZero()
}

// wallOf is t's minute on loc's clock, counted from 1970-01-01 00:00.
func wallOf(t time.Time, loc *time.Location) int64 {
	_, off := t.In(loc).Zone()
	return div(t.Unix()+int64(off), 60)
}

// wallText writes a wall-clock minute for the model: 2026-03-08 02:30.
func wallText(v int64) string {
	return time.Unix(v*60, 0).UTC().Format("2006-01-02 15:04")
}

func div(a, b int64) int64 {
	q := a / b
	if a%b < 0 {
		q--
	}
	return q
}

func mod(a, b int64) int64 { return a - div(a, b)*b }

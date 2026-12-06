package domain

import (
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // the zones resolve the same on every host
)

// firing is one firing of a walk: the wall minute and its instant.
type firing struct {
	wall int64
	at   time.Time
}

// scanned is the walk's oracle, read straight off the documented rules
// one instant a minute: a wall minute fires at the first instant whose
// clock reaches it, so a minute the clock jumps over fires with the jump
// and one it shows again does not fire again. The clock's high-water mark
// starts from the day before after, so a walk that starts between two
// showings of a minute does not fire it.
func scanned(c Cron, loc *time.Location, after, until time.Time) []firing {
	hw := wallOf(after, loc)
	for t := after.Add(-25 * time.Hour).Truncate(time.Minute); t.Before(after); t = t.Add(time.Minute) {
		hw = max(hw, wallOf(t, loc))
	}
	var out []firing
	for t := after.Truncate(time.Minute).Add(time.Minute); t.Before(until); t = t.Add(time.Minute) {
		w := wallOf(t, loc)
		for v := hw + 1; v <= w; v++ {
			if matchesByDate(c, v) {
				out = append(out, firing{v, t})
			}
		}
		hw = max(hw, w)
	}
	return out
}

// matchesByDate reads wall minute v as a date and checks each field, the
// vixie day rule included.
func matchesByDate(c Cron, v int64) bool {
	d := time.Unix(v*60, 0).UTC()
	in := func(set uint64, x int) bool { return set&(1<<x) != 0 }
	dom, dow := in(c.dom, d.Day()), in(c.dow, int(d.Weekday()))
	day := dom && dow
	if !c.domStar && !c.dowStar {
		day = dom || dow
	}
	return in(c.minute, d.Minute()) && in(c.hour, d.Hour()) && in(c.month, int(d.Month())) && day
}

func walked(c Cron, loc *time.Location, after, until time.Time) []firing {
	var out []firing
	c.walk(loc, after, until, func(wall int64, at time.Time) bool {
		out = append(out, firing{wall, at})
		return true
	})
	return out
}

// tzif is a zone with no transition table, only its TZ rule, as a slim
// tzdata build ships it: the stdlib extends every year by the rule.
func tzif(t testing.TB, name, rule string, std int32) *time.Location {
	var b []byte
	for range 2 { // the version 1 block, then the version 2 one
		b = append(b, "TZif2"...)
		b = append(b, make([]byte, 15)...)
		for _, n := range []uint32{0, 0, 0, 0, 1, 4} { // one type, four abbreviation bytes
			b = binary.BigEndian.AppendUint32(b, n)
		}
		b = binary.BigEndian.AppendUint32(b, uint32(std))
		b = append(b, 0, 0)
		b = append(b, "STD\x00"...)
	}
	loc, err := time.LoadLocationFromTZData(name, append(b, "\n"+rule+"\n"...))
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// walkZones are zones with summer time by the hour, by half an hour, none,
// and one extended by its rule alone.
func walkZones(t testing.TB) []*time.Location {
	var out []*time.Location
	for _, name := range []string{"America/New_York", "Europe/London", "Australia/Lord_Howe", "Asia/Shanghai"} {
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, loc)
	}
	return append(out, tzif(t, "Slim/New_York", "EST5EDT,M3.2.0,M11.1.0", -5*3600))
}

// walkFroms are days the clocks change on, and the last days of leap
// years, where the stdlib's zone bounds end before the instant asked about.
var walkFroms = []time.Time{
	time.Date(2026, 3, 7, 12, 0, 0, 0, time.UTC), time.Date(2026, 3, 28, 12, 0, 0, 0, time.UTC),
	time.Date(2026, 4, 4, 0, 0, 0, 0, time.UTC), time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC),
	time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC), time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC),
	time.Date(2028, 12, 30, 12, 0, 0, 0, time.UTC), time.Date(2040, 12, 30, 12, 0, 0, 0, time.UTC),
}

func sameWalk(t *testing.T, expr string, c Cron, loc *time.Location, from time.Time) {
	t.Helper()
	until := from.Add(48 * time.Hour)
	got, want := walked(c, loc, from, until), scanned(c, loc, from, until)
	if !slices.Equal(got, want) {
		t.Fatalf("%q in %s from %s:\nwalk %v\nscan %v", expr, loc, from.Format(time.RFC3339), got, want)
	}
}

// randomRule writes a valid rule: each field a list of *, values, ranges
// and steps, names now and then.
func randomRule(r *rand.Rand) string {
	field := func(lo, hi int, names []string, base int) string {
		value := func() string {
			v := lo + r.IntN(hi-lo+1)
			if names != nil && v-base < len(names) && v >= base && r.IntN(3) == 0 {
				return names[v-base]
			}
			return strconv.Itoa(v)
		}
		var items []string
		for range 1 + r.IntN(2) {
			item := "*"
			switch r.IntN(4) {
			case 1:
				item = value()
			case 2:
				a, b := lo+r.IntN(hi-lo+1), lo+r.IntN(hi-lo+1)
				item = strconv.Itoa(min(a, b)) + "-" + strconv.Itoa(max(a, b))
			case 3:
				item = value()
				if r.IntN(2) == 0 {
					item = "*"
				}
				item += "/" + strconv.Itoa(1+r.IntN(hi+3))
			}
			items = append(items, item)
		}
		return strings.Join(items, ",")
	}
	f := cronFields
	return strings.Join([]string{field(0, 59, nil, 0), field(0, 23, nil, 0), field(1, 31, nil, 0),
		field(1, 12, f[3].names, f[3].base), field(0, 7, f[4].names, 0)}, " ")
}

// The walk fires exactly what a minute-by-minute scan does, for random
// valid rules across the days clocks change in four zones and a slim one.
func TestCronWalkIsAMinuteScan(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	zones := walkZones(t)
	// Rules that fire around the changes, then random ones.
	rules := []string{"* * * * *", "*/7 * * * *", "0,30 1-3 * * *", "15,45 1,2 * * *", "59 23 * * *", "0 0 * * *", "0 0 1 1 *"}
	for range 60 {
		rules = append(rules, randomRule(r))
	}
	for _, expr := range rules {
		c, err := ParseCron(expr)
		if err != nil {
			t.Fatalf("%q: %v", expr, err)
		}
		loc, from := zones[r.IntN(len(zones))], walkFroms[r.IntN(len(walkFroms))]
		sameWalk(t, expr, c, loc, from.Add(time.Duration(r.IntN(24*60))*time.Minute))
	}
	// Walks that start between two showings of a repeated hour.
	between := map[string]time.Time{"America/New_York": time.Date(2026, 11, 1, 6, 10, 0, 0, time.UTC),
		"Europe/London": time.Date(2026, 10, 25, 1, 10, 0, 0, time.UTC), "Australia/Lord_Howe": time.Date(2026, 4, 4, 15, 0, 0, 0, time.UTC)}
	for _, loc := range zones {
		from, ok := between[loc.String()]
		if !ok {
			continue
		}
		for _, expr := range []string{"* * * * *", "30 1 * * *", "45 1 * * *", "*/20 0-2 * * *"} {
			c, err := ParseCron(expr)
			if err != nil {
				t.Fatal(err)
			}
			sameWalk(t, expr, c, loc, from)
		}
	}
}

// On the last day of a leap year past the zone's table the stdlib reports
// a zone end at or before the instant asked about; the walk still moves
// on and fires each day once.
func TestCronWalkPastTheLeapYearZoneBound(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	daily, err := ParseCron("0 9 * * *")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		loc  *time.Location
		from time.Time
	}{
		{ny, time.Date(2040, 12, 30, 12, 0, 0, 0, time.UTC)},
		{tzif(t, "Slim/New_York", "EST5EDT,M3.2.0,M11.1.0", -5*3600), time.Date(2028, 12, 30, 12, 0, 0, 0, time.UTC)},
	} {
		done := make(chan []firing, 1)
		go func() { done <- walked(daily, c.loc, c.from, c.from.Add(72*time.Hour)) }()
		select {
		case got := <-done:
			var at []string
			for _, f := range got {
				at = append(at, f.at.Format(time.RFC3339))
			}
			y := c.from.Year()
			want := []string{fmt.Sprintf("%d-12-30T14:00:00Z", y), fmt.Sprintf("%d-12-31T14:00:00Z", y), fmt.Sprintf("%d-01-01T14:00:00Z", y+1)}
			if !slices.Equal(at, want) {
				t.Errorf("%s from %s: %v, want %v", c.loc, c.from, at, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s from %s: the walk did not finish", c.loc, c.from)
		}
	}
}

// Any text either parses or is refused, never panics; a rule that parses
// fires exactly what the minute scan does.
func FuzzParseCron(f *testing.F) {
	for _, seed := range []string{"0 9 * * *", "*/5 * * * *", "0,30 2,3 * * *", "0 9 */2 * MON", "0 0 31 2 *",
		"15 2 1-7 JAN-DEC sun-sat", "50/5 9 * * 7", "*/60 */24 * * 1/2", "@daily", "60 * * * *", "* * * *", "1,,2 * * * *"} {
		f.Add(seed, uint8(0), uint16(0))
	}
	zones := walkZones(f)
	f.Fuzz(func(t *testing.T, expr string, pick uint8, shift uint16) {
		c, err := ParseCron(expr)
		if err != nil {
			return
		}
		loc, from := zones[int(pick)%len(zones)], walkFroms[int(pick/8)%len(walkFroms)]
		sameWalk(t, expr, c, loc, from.Add(time.Duration(shift%(24*60))*time.Minute))
	})
}

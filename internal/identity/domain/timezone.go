package domain

import (
	_ "embed"
	"fmt"
	"strings"
	"sync"
	"time"
)

// TimeZone is the IANA name of the user's time zone; "" is none.
type TimeZone string

// zoneList is every zone name Go's embedded tzdata (time/tzdata, which
// the binaries import) carries, aliases included, one per line.
// TestZoneListIsTheEmbeddedTZData keeps it equal to the toolchain's.
//
//go:embed zones.txt
var zoneList string

var zoneNames = sync.OnceValue(func() map[string]bool {
	set := map[string]bool{}
	for name := range strings.FieldsSeq(zoneList) {
		set[name] = true
	}
	return set
})

// ParseTimeZone takes name as a time zone when the embedded tzdata
// carries it, so time.LoadLocation loads it the same on every host the
// binaries run on. Anything else is ErrInvalidTimeZone: "", "Local" (the
// server's own zone), "posixrules", a path, and a name only one host's
// zoneinfo has.
func ParseTimeZone(name string) (TimeZone, error) {
	if !zoneNames()[name] {
		return "", fmt.Errorf("%w: %q", ErrInvalidTimeZone, name)
	}
	return TimeZone(name), nil
}

// LoadTimeZone is the location of a name ParseTimeZone takes; the
// binaries carry the tzdata the names come from, so such a name loads.
func LoadTimeZone(name string) (*time.Location, error) {
	if _, err := ParseTimeZone(name); err != nil {
		return nil, err
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("%w: %q: %w", ErrInvalidTimeZone, name, err)
	}
	return loc, nil
}

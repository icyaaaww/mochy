package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mochyai/mochy/internal/kernel"
)

// ErrRejected is matched by every request admission refuses. The error's
// text is a sentence for the model that names the field, the value's size
// and the limit.
var ErrRejected = errors.New("monitor: request rejected")

func reject(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrRejected, fmt.Sprintf(format, args...))
}

// Request is the Monitor tool's arguments. A nil pointer is an argument
// not given.
type Request struct {
	Description string  `json:"description"`
	Prompt      string  `json:"prompt"`
	IntervalMS  *int64  `json:"interval_ms"`
	At          *string `json:"at"`
	Cron        *string `json:"cron"`
	Timezone    *string `json:"timezone"`
	Command     *string `json:"command"`
	Recurring   *bool   `json:"recurring"`
	ExpiresInMS *int64  `json:"expires_in_ms"`
}

// Origin is the tool call that creates a monitor and the branch it wakes.
// RootBranch and RootTree are the user's conversation: the branch itself,
// or the top of a sub-agent's chain.
type Origin struct {
	Owner      kernel.OwnerID
	Branch     kernel.BranchID
	Tree       kernel.TreeID
	RootBranch kernel.BranchID
	RootTree   kernel.TreeID
	Exec       kernel.ExecID
	// Zone is the time zone a cron rule runs in, which the caller chooses:
	// the request's timezone, else the user's, else UTC with ZoneDefaulted.
	// It is nil when the request's timezone names no zone a monitor takes.
	Zone          *time.Location
	ZoneDefaulted bool
}

// Admit checks r against the limits and returns the new monitor created at
// now: a clock monitor with its first tick due, or, for a command given
// without interval_ms, at or cron, a stream. The target of its command is the
// caller's to resolve; nothing is truncated.
func Admit(r Request, o Origin, now time.Time) (Monitor, error) {
	now = ms(now)
	m := Monitor{ID: NewID(o.Exec), Owner: o.Owner, Branch: o.Branch, Tree: o.Tree,
		RootBranch: o.RootBranch, RootTree: o.RootTree, CreateExec: o.Exec, CreatedAt: now}
	var err error
	if m.Description, m.Prompt, m.Command, err = admitTexts(r); err != nil {
		return Monitor{}, err
	}
	expiresIn, err := admitExpiry(r.ExpiresInMS)
	if err != nil {
		return Monitor{}, err
	}
	if r.Timezone != nil && r.Cron == nil {
		return Monitor{}, reject("timezone is only for cron; at carries its own UTC offset")
	}
	if r.IntervalMS == nil && r.At == nil && r.Cron == nil && r.Command != nil {
		if r.Recurring != nil && !*r.Recurring {
			return Monitor{}, reject("recurring is false, but a stream (command alone) already runs once until its command exits; omit recurring (recurring is only for interval_ms and cron)")
		}
		// A stream lives as long as its command unless it was given an
		// expiry.
		m.Recurring = true
		if r.ExpiresInMS != nil {
			m.ExpiresAt = now.Add(time.Duration(expiresIn) * time.Millisecond)
		}
		return m, nil
	}
	m.ExpiresAt = now.Add(time.Duration(expiresIn) * time.Millisecond)
	switch {
	case count(r.IntervalMS != nil, r.At != nil, r.Cron != nil) != 1:
		return Monitor{}, reject("give exactly one of interval_ms (a repeating check), at (one time) and cron (a wall-clock rule)")
	case r.At != nil:
		err = admitAt(&m, r, now, expiresIn)
	case r.Cron != nil:
		err = admitCron(&m, r, o, now, expiresIn)
	default:
		err = admitInterval(&m, r, now, expiresIn)
	}
	if err != nil {
		return Monitor{}, err
	}
	return m, nil
}

func admitTexts(r Request) (desc, prompt, command string, err error) {
	desc, prompt = strings.TrimSpace(r.Description), strings.TrimSpace(r.Prompt)
	switch n := utf8.RuneCountInString(desc); {
	case n == 0:
		return "", "", "", reject("description must not be empty")
	case n > MaxDescriptionRunes:
		return "", "", "", reject("description is %d characters; the limit is %d", n, MaxDescriptionRunes)
	}
	switch n := len(prompt); {
	case n == 0:
		return "", "", "", reject("prompt must not be empty: it is the task done when the monitor fires")
	case n > MaxPromptBytes:
		return "", "", "", reject("prompt is %d bytes; the limit is %d", n, MaxPromptBytes)
	}
	if r.Command == nil {
		return desc, prompt, "", nil
	}
	command = *r.Command
	switch n := len(command); {
	case strings.TrimSpace(command) == "":
		return "", "", "", reject("command must not be blank; leave it out for a monitor without a check")
	case n > MaxCommandBytes:
		return "", "", "", reject("command is %d bytes; the limit is %d", n, MaxCommandBytes)
	}
	return desc, prompt, command, nil
}

func admitExpiry(given *int64) (int64, error) {
	if given == nil {
		return DefaultExpiry.Milliseconds(), nil
	}
	switch v := *given; {
	case v <= 0:
		return 0, reject("expires_in_ms is %d; it must be positive", v)
	case v > MaxExpiry.Milliseconds():
		return 0, reject("expires_in_ms is %d (%s); the limit is %d (30 days)", v, days(v), MaxExpiry.Milliseconds())
	default:
		return v, nil
	}
}

func admitAt(m *Monitor, r Request, now time.Time, expiresIn int64) error {
	if r.Recurring != nil && *r.Recurring {
		return reject("recurring is true, but at fires once; use interval_ms or cron to repeat")
	}
	parsed, err := time.Parse(time.RFC3339, *r.At)
	if err != nil {
		return reject("at %q is not an RFC 3339 time with a UTC offset, such as 2026-12-04T15:30:00+08:00", *r.At)
	}
	at := ms(parsed)
	switch {
	case !at.After(now):
		return reject("at %s is not in the future; the time now is %s", at.Format(time.RFC3339), now.Format(time.RFC3339))
	case at.Sub(now) > MaxAhead:
		return reject("at %s is %s away; the limit is 30 days", at.Format(time.RFC3339), days(at.Sub(now).Milliseconds()))
	case at.After(m.ExpiresAt):
		need := at.Sub(now).Milliseconds()
		return reject("at %s is %s away, after the monitor expires (expires_in_ms %d); pass expires_in_ms of at least %d (at most %d)",
			at.Format(time.RFC3339), days(need), expiresIn, need, MaxExpiry.Milliseconds())
	}
	m.At, m.NextAt = at, at
	return nil
}

func admitInterval(m *Monitor, r Request, now time.Time, expiresIn int64) error {
	m.Recurring = r.Recurring == nil || *r.Recurring
	least := MinIntervalWithCommand
	switch {
	case m.Command == "" && m.Recurring:
		least = MinIntervalNoCommandRecurring
	case m.Command == "":
		least = MinIntervalNoCommandOnce
	}
	// Compare in whole milliseconds before converting, so no value overflows.
	switch v := *r.IntervalMS; {
	case v < least.Milliseconds():
		return reject("interval_ms is %d; the least for this monitor is %d (%s)%s", v, least.Milliseconds(), least, leastWhy(m))
	case v > expiresIn:
		return reject("interval_ms %d is longer than expires_in_ms %d: the monitor would expire before its first check; pass a larger expires_in_ms (at most %d)",
			v, expiresIn, MaxExpiry.Milliseconds())
	}
	m.Interval = time.Duration(*r.IntervalMS) * time.Millisecond
	m.Anchor = now
	m.NextAt = NextBeat(now, m.Interval, now, m.ExpiresAt)
	return nil
}

func count(given ...bool) int {
	n := 0
	for _, g := range given {
		if g {
			n++
		}
	}
	return n
}

func leastWhy(m *Monitor) string {
	if m.Command == "" && m.Recurring {
		return ": without a command every tick wakes the model"
	}
	return ""
}

// days writes a millisecond span for a reader: "8d 2h", "3h", "45m". It
// counts in milliseconds, so no int64 a caller passes overflows.
func days(v int64) string {
	const minute, hour, day = int64(time.Minute / time.Millisecond), int64(time.Hour / time.Millisecond), int64(24 * time.Hour / time.Millisecond)
	switch {
	case v >= day:
		return fmt.Sprintf("%dd %dh", v/day, v%day/hour)
	case v >= hour:
		return fmt.Sprintf("%dh", v/hour)
	default:
		return fmt.Sprintf("%dm", v/minute)
	}
}

// AdmitActive refuses a new monitor when the user's conversation already
// has active ones up to the limit.
func AdmitActive(active int) error {
	if active < MaxActivePerConversation {
		return nil
	}
	return reject("this conversation already has %d active monitors, the limit; stop one with TaskStop first (MonitorList lists them)", active)
}

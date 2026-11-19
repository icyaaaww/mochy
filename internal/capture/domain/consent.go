package domain

import (
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// ConsentPeriod is the half-open consent period [From, To); To is nil
// while it is open.
type ConsentPeriod struct {
	From time.Time
	To   *time.Time
}

// ConsentLedger is an owner's consent history. Its zero value is opted out.
// Boundaries never move backwards: a new one is max(at, last boundary), so
// clock skew between instances is absorbed instead of rejected.
type ConsentLedger struct {
	owner   kernel.OwnerID
	periods []ConsentPeriod
}

// LedgerSnapshot is the stored form of a ConsentLedger.
type LedgerSnapshot struct {
	Owner   kernel.OwnerID
	Periods []ConsentPeriod
}

func NewConsentLedger(owner kernel.OwnerID) ConsentLedger {
	return ConsentLedger{owner: owner}
}

// RestoreLedger rebuilds a ledger read back from storage.
func RestoreLedger(s LedgerSnapshot) ConsentLedger {
	return ConsentLedger{owner: s.Owner, periods: append([]ConsentPeriod(nil), s.Periods...)}
}

func (l ConsentLedger) Snapshot() LedgerSnapshot {
	return LedgerSnapshot{Owner: l.owner, Periods: append([]ConsentPeriod(nil), l.periods...)}
}

func (l ConsentLedger) Owner() kernel.OwnerID { return l.owner }

// On reports whether a period is open, and since when.
func (l ConsentLedger) On() (bool, time.Time) {
	if n := len(l.periods); n > 0 && l.periods[n-1].To == nil {
		return true, l.periods[n-1].From
	}
	return false, time.Time{}
}

func (l ConsentLedger) lastBoundary() time.Time {
	n := len(l.periods)
	if n == 0 {
		return time.Time{}
	}
	if p := l.periods[n-1]; p.To != nil {
		return *p.To
	}
	return l.periods[n-1].From
}

// OptIn opens a period at max(at, last boundary); it is a no-op while one
// is open.
func (l *ConsentLedger) OptIn(at time.Time) []ConsentEvent {
	if on, _ := l.On(); on {
		return nil
	}
	from := laterOf(at, l.lastBoundary())
	l.periods = append(l.periods, ConsentPeriod{From: from})
	return []ConsentEvent{ConsentOptedIn{Owner: l.owner, At: from}}
}

// OptOut closes the open period at max(at, its From); it is a no-op when
// none is open.
func (l *ConsentLedger) OptOut(at time.Time) []ConsentEvent {
	on, from := l.On()
	if !on {
		return nil
	}
	to := laterOf(at, from)
	l.periods[len(l.periods)-1].To = &to
	return []ConsentEvent{ConsentOptedOut{Owner: l.owner, At: to}}
}

// ConsentedAt reports whether t falls in some period.
func (l ConsentLedger) ConsentedAt(t time.Time) bool {
	for _, p := range l.periods {
		if !t.Before(p.From) && (p.To == nil || t.Before(*p.To)) {
			return true
		}
	}
	return false
}

func laterOf(a, b time.Time) time.Time {
	if a.Before(b) {
		return b
	}
	return a
}

// ConsentEvent is a change of the ledger, written in the transaction of
// the change.
type ConsentEvent interface{ consentEvent() }

type (
	ConsentOptedIn struct {
		Owner kernel.OwnerID
		At    time.Time
	}
	ConsentOptedOut struct {
		Owner kernel.OwnerID
		At    time.Time
	}
)

func (ConsentOptedIn) consentEvent()  {}
func (ConsentOptedOut) consentEvent() {}

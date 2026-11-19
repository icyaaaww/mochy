package domain

import (
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

const (
	// PresenceLease is how long one watching report keeps a client watching.
	PresenceLease = 30 * time.Second
	// EngagedWindow is the default away window once the user has started
	// answering (old ask_user.engaged_timeout_seconds default 1800).
	EngagedWindow = 30 * time.Minute
	// DefaultAwayTimeout is the away window before the user starts answering.
	DefaultAwayTimeout = 30 * time.Second
	// clientLimit is the longest client id, in bytes.
	clientLimit = 64
)

// PresenceKey scopes presence to one Owner's root run, so a forged RootRunID
// only writes the forger's own rows (D-inbox-22).
type PresenceKey struct {
	Owner   kernel.OwnerID
	RootRun kernel.RunID
}

// ClientReport is one client's report: Watching while its page is visible,
// focused and recently used; Engaged once the user started answering. Seq
// orders one client's reports; 0 is unordered and always applied.
type ClientReport struct {
	Client   string
	Watching bool
	Engaged  bool
	Seq      int64
}

func (r ClientReport) Validate() error {
	switch {
	case r.Client == "" || len(r.Client) > clientLimit:
		return fmt.Errorf("%w: client id must be 1-%d bytes", ErrInvalidPresence, clientLimit)
	case r.Seq < 0:
		return fmt.Errorf("%w: seq must not be negative", ErrInvalidPresence)
	}
	return nil
}

// Lease is one client's lease: it watches while now < Until. Seq is the
// newest report applied.
type Lease struct {
	Client string
	Seq    int64
	Until  time.Time
}

// Presence is the leases of one key. There is no explicit leave: expiry,
// or a report that stops watching, is leaving.
type Presence struct {
	key    PresenceKey
	leases map[string]Lease
}

// NewPresence is the presence of a key nobody has reported on: away.
func NewPresence(k PresenceKey) Presence { return Presence{key: k} }

// RestorePresence rebuilds stored leases.
func RestorePresence(k PresenceKey, ls []Lease) Presence {
	p := Presence{key: k, leases: make(map[string]Lease, len(ls))}
	for _, l := range ls {
		l.Until = l.Until.UTC()
		p.leases[l.Client] = l
	}
	return p
}

func (p Presence) Key() PresenceKey { return p.key }

// Lease is client's lease, zero when it never reported.
func (p Presence) Lease(client string) Lease { return p.leases[client] }

// Report applies r at now and returns the client's new lease; applied is
// false for a report older than the newest one seen from that client.
// Watching renews the lease; not watching ends it at now, so the away clock
// starts then.
func (p *Presence) Report(r ClientReport, now time.Time) (Lease, bool, error) {
	if err := r.Validate(); err != nil {
		return Lease{}, false, err
	}
	old := p.leases[r.Client]
	if r.Seq > 0 && r.Seq < old.Seq {
		return old, false, nil
	}
	l := Lease{Client: r.Client, Seq: max(r.Seq, old.Seq), Until: now.UTC().Add(PresenceLease)}
	if !r.Watching {
		l.Until = old.Until
		if now.Before(l.Until) {
			l.Until = now.UTC()
		}
	}
	if p.leases == nil {
		p.leases = map[string]Lease{}
	}
	p.leases[r.Client] = l
	return l, true, nil
}

// WatchedUntil is the end of the last lease, zero when there is none.
func (p Presence) WatchedUntil() time.Time {
	var t time.Time
	for _, l := range p.leases {
		if l.Until.After(t) {
			t = l.Until
		}
	}
	return t
}

// WatchedAt reports whether some client watches at now.
func (p Presence) WatchedAt(now time.Time) bool { return now.Before(p.WatchedUntil()) }

// AwayPolicy is frozen into a Question at Ask. EngagedTimeout is the window
// once the user has started answering; zero is EngagedWindow.
type AwayPolicy struct {
	AwayTimeout    time.Duration `json:"away_timeout"`
	EngagedTimeout time.Duration `json:"engaged_timeout"`
}

// Engaged is EngagedTimeout, or EngagedWindow when it is unset.
func (p AwayPolicy) Engaged() time.Duration {
	if p.EngagedTimeout == 0 {
		return EngagedWindow
	}
	return p.EngagedTimeout
}

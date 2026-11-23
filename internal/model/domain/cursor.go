package domain

import "time"

// RouteCursor tracks one chain. A public route and its source route each own
// their position and budget. Health is shared by binding key.
type RouteCursor struct {
	Candidates     []Candidate
	Manual, Chosen bool
	Failures       map[string]time.Time
	At, Calls      int
	Spent          map[string]bool
	Started        time.Time
	Policy         RetryPolicy
	observed       time.Time
	Budget         int
	// Probing reports that the current candidate is under fixed silent
	// suspect probing (marked within SuspectWindow, a healthy unspent
	// alternative remains, and not explicitly chosen by the user).
	Probing bool
}

// Enter freezes the retry budget, silent-probe mode and the failure this
// candidate can clear.
func (c *RouteCursor) Enter(now time.Time) {
	suspect := func(cd Candidate) bool {
		at, ok := c.Failures[cd.HealthKey()]
		return ok && now.Sub(at) < c.Policy.SuspectWindow
	}
	healthy := false
	for i, cd := range c.Candidates {
		healthy = healthy || i != c.At && !c.Spent[cd.HealthKey()] && !suspect(cd)
	}
	cd := c.Candidates[c.At]
	c.observed = time.Time{}
	if suspect(cd) {
		c.observed = c.Failures[cd.HealthKey()]
	}
	c.Probing = !c.observed.IsZero() && healthy && !c.Chosen
	c.Budget = c.Policy.Budget(c.Probing)
	c.Calls = 0
}

// Judge advances the retry count and records a failure only when the
// candidate is spent and the failure belongs to it.
func (c *RouteCursor) Judge(f Failure, next int, now time.Time) Decision {
	c.Calls++
	d := Decide(f, Chain{Calls: c.Calls, Budget: c.Budget, Manual: c.Manual, Next: next >= 0})
	if d.Verdict == Switch || d.Verdict == Stop {
		key := c.Candidates[c.At].HealthKey()
		c.Spent[key] = true
		if d.Blame {
			c.Failures[key] = now
		}
	}
	return d
}

// Served returns the observed failure cutoff and whether the saved spent list changed.
func (c *RouteCursor) Served() (time.Time, bool) {
	mark, changed := c.observed, len(c.Spent) > 0
	if !mark.IsZero() {
		delete(c.Failures, c.Candidates[c.At].HealthKey())
	}
	clear(c.Spent)
	c.observed, c.Calls, c.Budget, c.Probing = time.Time{}, 0, c.Policy.MaxRetries, false
	return mark, changed
}

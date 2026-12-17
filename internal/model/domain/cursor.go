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
	Policy         RetryPolicy
	observed       time.Time
	Budget         int
	// HadFailure is local to this candidate, independent of retry count
	// (which includes path and storage errors) and earlier health marks.
	HadFailure bool
	// Probing reports that the current candidate is under fixed silent
	// suspect probing (marked within SuspectWindow, a healthy unspent
	// alternative remains, and not explicitly chosen by the user).
	Probing bool
	// Cold reports that the current candidate has no active prompt-cache
	// warmth, is not suspect-probing, has a healthy unspent alternative,
	// and is neither explicitly chosen nor in manual mode; it gets
	// FastRetries silent retries before failing over.
	Cold bool
}

// Enter freezes the retry budget, silent-probe / cold-start mode and the
// failure this candidate can clear.
func (c *RouteCursor) Enter(now time.Time, cold bool) {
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
	c.Cold = cold && !c.Probing && healthy && !c.Chosen && !c.Manual
	c.Budget = c.Policy.Budget(c.Probing, c.Cold)
	c.Calls = 0
	c.HadFailure = false
}

// Judge advances the retry count and records a failure only when the
// candidate is spent and the failure belongs to it. Non-switchable failures
// (deployment storage errors, or path failures with no candidate off that
// path) bypass channel fast-fail caps and silence.
func (c *RouteCursor) Judge(f Failure, next int, now time.Time) Decision {
	c.Calls++
	budget, quiet := c.Budget, c.Probing || c.Cold
	if f.Infra || (f.Path != "" && next < 0) || ((f.HardTimeout || f.SendTimeout) && (f.ExecutorLost || f.InGrace)) {
		budget, quiet = c.Policy.MaxRetries, false
	}
	d := Decide(f, Chain{Calls: c.Calls, Budget: budget, Manual: c.Manual, Next: next >= 0, Quiet: quiet, HadFailure: c.HadFailure})
	c.HadFailure = c.HadFailure || f.ChannelFault()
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
	c.HadFailure = false
	c.observed, c.Calls, c.Budget, c.Probing, c.Cold = time.Time{}, 0, c.Policy.MaxRetries, false, false
	return mark, changed
}

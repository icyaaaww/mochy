package domain

import (
	"time"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
)

// Step is what one tick commits: the row after it, the notice it delivers
// and whether the panel sees a change.
type Step struct {
	Row Monitor
	// Notice is the one notice of the tick: a fired notice, or the status
	// notice of a monitor that ended because its check or its environment
	// failed. nil delivers nothing.
	Notice *inboxdomain.MonitorNotice
	// Visible: a delivery, an error, a cleared error or the end; a quiet
	// tick moves nothing the panel shows.
	Visible bool
}

// Due is when the monitor's work item runs next: the next tick, or now
// once the row has ended, so the next claim closes it.
func (s Step) Due(now time.Time) time.Time {
	if !s.Row.Active() {
		return now
	}
	return s.Row.NextAt
}

// Advance is the tick due at m.NextAt concluding o at now. The row it
// returns ends, or moves NextAt past the tick, so a tick commits once.
func (m Monitor) Advance(o Outcome, now time.Time) Step {
	now = ms(now)
	tick := m.NextAt
	r := m
	if o.Started {
		r.LastTickAt = tick
	}
	var notice *inboxdomain.MonitorNotice
	switch o.Verdict {
	case BranchDeleted:
		return Step{Row: r.end(EndBranchDeleted, now), Visible: true}
	case Unreadable:
		r.LastError = o.Error
		return Step{Row: r.end(EndFailed, now), Visible: true}
	case Gone:
		r = r.end(EndEnvironmentGone, now)
		return Step{Row: r, Notice: r.endNotice(inboxdomain.MonitorEnvironmentGone, o.Error), Visible: true}
	case Failed:
		r.CheckErrors++
		r.LastError, r.LastCheckedAt = o.Error, now
		if r.CheckErrors >= MaxConsecutiveErrors {
			r = r.end(EndCheckFailing, now)
			return Step{Row: r, Notice: r.endNotice(inboxdomain.MonitorCheckFailing, o.Error), Visible: true}
		}
	case Quiet, Repeat, Event:
		r.CheckErrors, r.LastError, r.LastCheckedAt = 0, "", now
	}
	switch o.Verdict {
	case Quiet:
		r.LastEventHash = ""
	case Event:
		r.LastEventHash = o.Hash
	}
	if o.Verdict == Event || o.Verdict == NoCommand {
		r.Fires++
		r.LastFiredAt = now
		notice = r.fired(o)
	}
	r = r.schedule(o.Verdict, notice != nil, tick, now)
	visible := notice != nil || !r.Active() || r.CheckErrors != m.CheckErrors || r.LastError != m.LastError
	return Step{Row: r, Notice: notice, Visible: visible}
}

// schedule ends the row or moves NextAt past tick.
func (r Monitor) schedule(v Verdict, delivered bool, tick, now time.Time) Monitor {
	// A clock behind the tick still moves past it: the next tick needs a
	// key of its own.
	from := now
	if tick.After(from) {
		from = tick
	}
	if r.Once() {
		if v != Failed && v != Offline {
			return r.end(EndDone, now)
		}
		retry := from.Add(OnceRetry)
		if retry.After(r.ExpiresAt) {
			return r.end(EndExpired, now)
		}
		r.NextAt = retry
		return r
	}
	switch {
	case delivered && !r.Recurring:
		return r.end(EndDone, now)
	case !tick.Before(r.ExpiresAt) || !r.ExpiresAt.After(now):
		// The tick at the expiry, or a late one that ran past it, was the
		// last.
		return r.end(EndExpired, now)
	}
	if r.Cron != "" {
		return r.nextMatch(from, now)
	}
	r.NextAt = NextBeat(r.Anchor, r.Interval, from, r.ExpiresAt)
	return r
}

func (r Monitor) fired(o Outcome) *inboxdomain.MonitorNotice {
	return &inboxdomain.MonitorNotice{ID: string(r.ID), Description: r.Description, Prompt: r.Prompt,
		Status: inboxdomain.MonitorFired, Fire: r.Fires, Exit: o.Exit, Output: o.Output}
}

func (r Monitor) end(reason EndReason, now time.Time) Monitor {
	r.EndReason, r.EndedAt = reason, now
	return r
}

func (r Monitor) endNotice(status, why string) *inboxdomain.MonitorNotice {
	return &inboxdomain.MonitorNotice{ID: string(r.ID), Description: r.Description, Status: status, Error: why}
}

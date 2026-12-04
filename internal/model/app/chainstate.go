package app

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/mochyai/mochy/internal/model/domain"
)

// The chain's writes and its notices: what the branch records, channel
// health, and what the caller hears.

// higherHopSkipped reports whether any hop ahead of the first available
// candidate was skipped because its bound computer is unavailable: that hop
// may come back, so the channel serving meanwhile is non-primary. Hops that
// cannot become ready here (client channels, unbound machine channels) and
// disabled/keyless channels do not make the next channel non-primary.
func higherHopSkipped(hops []domain.Hop) bool {
	for _, h := range hops {
		if h.Available {
			return false
		}
		if h.Reason == domain.SkipMachineUnavailable && !h.Location.Unbound() {
			return true
		}
	}
	return false
}

// warmLocked reports whether cand has warm prompt cache for this branch:
// either served earlier in the same call (surviving reload) or within
// cand's StickyTTL from the branch's last serve on cand. Caller holds mu.
// Invariant: !c.servedAt.After(c.warmAt), so c.warmAt always reflects the
// latest served timestamp.
func (c *call) warmLocked(cand domain.Candidate, now time.Time) bool {
	if c.warmKeys[cand.HealthKey()] {
		return true
	}
	if cand.Policy.StickyTTL <= 0 || c.warmAt.IsZero() {
		return false
	}
	return !now.Before(c.warmAt) && now.Sub(c.warmAt) < cand.Policy.StickyTTL
}

// stateLocked is the chain as the branch records it; recording it claims
// the row for this run. Caller holds mu.
func (c *call) stateLocked() domain.RouteState {
	c.claimed = true
	return c.routeState()
}

func (c *call) routeState() domain.RouteState {
	var inner *domain.InnerRoute
	if c.inner != nil {
		inner = &domain.InnerRoute{Model: c.Candidates[c.At].Group.Model, Channel: c.inner.Candidates[c.inner.At].Ref(), Failed: domain.SortedKeys(c.inner.Spent)}
		if !c.spec.AllowSalvage && c.preservedInnerCalls > 0 && c.inner.Candidates[c.inner.At].Matches(c.preservedInnerChan) {
			inner.Calls = c.preservedInnerCalls
		}
	}
	s := domain.RouteState{Inner: inner, Model: c.model, Run: c.spec.Run, Admit: c.spec.Admit, Channel: c.Candidates[c.At].Ref(),
		Failed: domain.SortedKeys(c.Spent), Chosen: c.Chosen, ServedAt: c.servedAt, WarmAt: c.warmAt}
	if !c.spec.AllowSalvage && c.preservedCalls > 0 && sameChannel(c.preservedCallsChan, c.Candidates[c.At]) {
		s.Calls = c.preservedCalls
	}
	return s
}

// salvageRouteStateLocked snapshots the chain for a salvage Retry, preserving
// the consecutive salvage failure counts on both outer and aggregate inner
// cursors so the next round honors the retry budget. Caller holds mu.
func (c *call) salvageRouteStateLocked() domain.RouteState {
	s := c.stateLocked()
	s.Calls = c.Calls
	if c.inner != nil && s.Inner != nil {
		s.Inner.Calls = c.inner.Calls
	}
	return s
}

// stopRouteStateLocked snapshots the chain for a Stop verdict, clearing
// stickiness and warmth and keeping a manually-stopped channel out of Failed
// so continue stays on it. Caller holds mu.
func (c *call) stopRouteStateLocked(d domain.Decision, cand domain.Candidate, stop *domain.RouteStop) domain.RouteState {
	c.servedAt = time.Time{}
	c.savedServedAt = time.Time{}
	c.warmAt = time.Time{}
	c.savedWarmAt = time.Time{}
	s := c.stateLocked()
	if d.Stop == domain.StopChannelFailed {
		s.Failed = slices.DeleteFunc(s.Failed, func(k string) bool { return k == cand.HealthKey() })
	}
	s.Stopped = stop
	return s
}

// saveRoute records the chain for the branch under the call's lease; a
// call outside a run's branch keeps it in memory only. A failed write is
// logged: the chain goes on, and a takeover starts from the row as it was.
// So is one the fence refused: the row is a newer attempt's. It reports
// whether the write succeeded.
func (c *call) saveRoute(ctx context.Context, s domain.RouteState) bool {
	if c.spec.Branch == "" || c.spec.Run == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stateWrite)
	defer cancel()
	lease, err := c.currentLease(ctx)
	if err != nil {
		slog.WarnContext(ctx, "model: save route", "branch", c.spec.Branch, "err", err)
		return false
	}
	if err := c.r.states.SaveRoute(ctx, c.spec.Owner, c.spec.Branch, s, &lease); err != nil {
		slog.WarnContext(ctx, "model: save route", "branch", c.spec.Branch, "err", err)
		return false
	}
	return true
}

func (c *call) markFailed(ctx context.Context, cand domain.Candidate, at time.Time) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stateWrite)
	defer cancel()
	if err := c.r.states.MarkFailed(ctx, c.spec.Owner, cand.HealthKey(), at); err != nil {
		slog.WarnContext(ctx, "model: record channel health", "channel", cand.Channel, "err", err)
	}
}

func (c *call) markServed(ctx context.Context, cand domain.Candidate, at time.Time) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stateWrite)
	defer cancel()
	if err := c.r.states.MarkServed(ctx, c.spec.Owner, cand.HealthKey(), at); err != nil {
		slog.WarnContext(ctx, "model: record channel health", "channel", cand.Channel, "err", err)
	}
}

func (c *call) notifyRetry(r Retry) {
	if c.spec.Notices != nil {
		c.spec.Notices.Retried(r)
	}
}

func (c *call) notifySwitch(f Fallback) {
	if c.spec.Notices != nil {
		c.spec.Notices.Switched(f)
	}
}

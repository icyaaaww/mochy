package app

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/cloudwego/eino/adk"
	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/model/domain"
)

// failoverAttempts bounds eino's failover far above any call's retries and
// switches: a user may switch back to a spent channel, so no count of the
// channels bounds a chain; Decide ends it when no channel is left. Retries
// and switches both go through GetFailoverModel: the same candidate again
// is a retry, another one a switch.
const failoverAttempts = math.MaxInt

// stateWrite bounds a health or route write, which outlives the call.
const stateWrite = 5 * time.Second

var (
	errNoNextCandidate = errors.New("model: no next candidate")
	// errSkipped is a retry wait or a call the user cut short to switch.
	errSkipped = errors.New("channel skipped by the user")
)

// call is the channel chain of one Bound: every wrapper and the failover
// config share it. ADK calls the wrapper to start a round and again after
// GetFailoverModel for each retry and switch; pending tells them apart.
type call struct {
	r     *Router
	spec  CallSpec
	model domain.ModelID
	skip  *skip

	mu sync.Mutex
	domain.RouteCursor
	lastErr           error
	lastPath          domain.FallbackReason // the current candidate's last non-skipped path failure reason
	lastInfra         bool                  // the retry backoff currently under way follows a deployment storage failure
	logicalID         string
	sequence          int
	inner             *domain.RouteCursor
	innerPending      bool
	innerDecision     domain.Decision
	fresh             bool
	pending           bool
	verdict           domain.Decision
	dest              int
	destUser          bool // dest is the provider a switch named
	claimed           bool // the branch's row holds this run's chain
	higherHopSkipped  bool // a bound machine or client hop ahead of Candidates[0] was skipped
	servedAt          time.Time
	savedServedAt     time.Time
	slowNotified      bool // slow-TTFT notice already emitted for the current aggregate pass
	machineRetry      bool // a computer path failed and the next retry announces its reconnect phases
	machineRecovering bool
	tools             []*schema.ToolInfo

	media mediaState // has its own lock: media I/O runs outside mu
}

// Bind resolves the route and starts the chain once (domain.StartChain),
// and returns the current candidate's wrapper with a failover config
// sharing the chain; Release forgets the call for SwitchNow. Besides store
// errors it returns a CallError: of kind no_model_channel when nothing can
// be called, unknown_channel or no_other_channel when a continue's switch
// cannot start, unavailable when the branch's channel is gone with nothing
// else to call.
func (r *Router) Bind(ctx context.Context, spec CallSpec) (Bound, error) {
	route, in, model, err := r.resolve(ctx, spec.Owner, spec.Model, spec.Branch, spec.Thinking, spec.Search != nil)
	err = searchRouteErr(spec, in, err)
	if err != nil && !errors.Is(err, domain.ErrNoCandidate) && !errors.Is(err, domain.ErrNoReadyCandidate) {
		return Bound{}, err
	}
	c := &call{r: r, spec: spec, model: model, skip: newSkip(), fresh: true, higherHopSkipped: higherHopSkipped(route.Hops),
		RouteCursor: domain.RouteCursor{Candidates: route.Candidates, Manual: in.Manual, Failures: in.Failures, Policy: r.opts.policy}}
	st, serr := c.place(in.Route)
	var goneErr *domain.ChannelGoneError
	switch {
	case errors.As(serr, &goneErr) || serr != nil && err == nil:
		return Bound{}, startError(serr)
	case err != nil:
		return Bound{}, noChannel(err)
	}
	if prev := in.Route; prev != nil && sameChannel(prev.Channel, c.Candidates[c.At]) {
		c.claimed = prev.Run == spec.Run && prev.Admit == spec.Admit && !prev.Switch
		if !prev.Switch && prev.Model == c.model && !prev.ServedAt.IsZero() && (st.Sticky || c.claimed || c.Manual) {
			c.servedAt = prev.ServedAt
			c.savedServedAt = prev.ServedAt
		}
	}
	c.enter(c.r.opts.clock.Now())
	if err := c.restoreInner(in.Route); err != nil {
		return Bound{}, err
	}
	if st.Gone != nil {
		c.notifySwitch(Fallback{From: *st.Gone, To: c.Candidates[c.At].Ref(), Reason: domain.ReasonChannelUnavailable,
			Attempt: c.At, Err: &domain.ChannelGoneError{Channel: *st.Gone}})
	}
	return Bound{Model: &candidateModel{c: c}, Release: r.live.add(spec, c),
		Failover: &adk.ModelFailoverConfig[*schema.Message]{MaxRetries: failoverAttempts,
			ShouldFailover: c.shouldFailover, GetFailoverModel: c.failoverModel}}, nil
}

func sameChannel(r domain.ChannelRef, c domain.Candidate) bool {
	return c.Matches(r)
}

func (c *call) isNonPrimaryLocked() bool {
	return c.At > 0 || c.higherHopSkipped
}

// place starts the chain on the candidates from state s: Bind's recorded
// one, or a later round's own chain. Caller holds mu, or owns the call alone.
func (c *call) place(s *domain.RouteState) (domain.Start, error) {
	st, err := domain.StartChain(c.Candidates, s, domain.Caller{Run: c.spec.Run, Admit: c.spec.Admit, Model: c.model,
		Manual: c.Manual, Now: c.r.opts.clock.Now()})
	if err != nil {
		return domain.Start{}, err
	}
	c.At, c.Spent, c.Chosen = st.At, st.Failed, st.Chosen
	if c.Failures == nil {
		c.Failures = map[string]time.Time{}
	}
	return st, nil
}

// Entering a new public candidate also clears its last user-facing error and
// path/infra failure memory.
func (c *call) enter(now time.Time) {
	c.RouteCursor.Enter(now)
	c.lastErr = nil
	c.lastPath = ""
	c.lastInfra = false
	c.slowNotified = false
}

// next is the candidate of this attempt: the same one after a retry, which
// waits out its backoff first; the one a switch moved to; or, for a round
// after the first, the current one again unless it can no longer serve.
func (c *call) nextOuter(ctx context.Context) (domain.Candidate, error) {
	c.mu.Lock()
	if c.pending {
		c.pending = false
		cand, wait := c.Candidates[c.At], c.Calls > 0
		c.mu.Unlock()
		if wait {
			err := c.before(ctx, cand)
			if err == nil {
				c.mu.Lock()
				c.lastInfra = false
				c.mu.Unlock()
			}
			return cand, err
		}
		return cand, nil
	}
	fresh := c.fresh
	c.fresh = false
	c.mu.Unlock()
	if !fresh {
		if err := c.reload(ctx); err != nil {
			return domain.Candidate{}, err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.Candidates[c.At], nil
}

// reload resolves the route again for a round after the first, so a
// channel disabled meanwhile applies at once (D-model-app-28), and places
// the round on the chain.
func (c *call) reload(ctx context.Context) error {
	route, in, _, err := c.r.resolve(ctx, c.spec.Owner, c.model, "", c.spec.Thinking, c.spec.Search != nil)
	err = searchRouteErr(c.spec, in, err)
	if errors.Is(err, domain.ErrNoCandidate) || errors.Is(err, domain.ErrNoReadyCandidate) {
		return noChannel(err)
	}
	if err != nil {
		return err
	}
	c.mu.Lock()
	prev := c.Candidates[c.At]
	st := c.routeState()
	c.Candidates, c.Manual, c.Failures = route.Candidates, in.Manual, in.Failures
	c.higherHopSkipped = higherHopSkipped(route.Hops)
	placed, err := c.place(&st)
	if err != nil {
		c.mu.Unlock()
		return startError(err)
	}
	var fb *Fallback
	if !sameChannel(prev.Ref(), c.Candidates[c.At]) {
		c.claimed = false
		c.servedAt = time.Time{}
		c.savedServedAt = time.Time{}
		if placed.Gone != nil {
			fb = &Fallback{From: *placed.Gone, To: c.Candidates[c.At].Ref(), Reason: domain.ReasonChannelUnavailable,
				Attempt: c.At, Err: &domain.ChannelGoneError{Channel: *placed.Gone}}
		}
	}
	c.enter(c.r.opts.clock.Now())
	err = c.restoreInner(&st)
	c.mu.Unlock()
	if fb != nil {
		c.notifySwitch(*fb)
	}
	return err
}

// before announces a retry on cand and waits out its backoff; a switch the
// user asks for from this channel during the wait ends it with errSkipped.
// Ordinary retries during silent suspect probing skip the retry notice so
// the client does not flash transient errors before moving on.
func (c *call) before(ctx context.Context, cand domain.Candidate) error {
	c.mu.Lock()
	phase := ""
	reason := RetryRequestFailed
	delay := c.delay(c.Policy, c.Calls)
	silent := c.Probing && !c.machineRetry
	if c.machineRetry {
		reason = RetryMachineDisconnected
		phase = "waiting"
		delay = 0
		c.machineRetry = false
		c.machineRecovering = true
	}
	r := Retry{Reason: reason, Phase: phase, Attempt: c.Calls, MaxRetries: c.Budget, Channel: cand.Ref(),
		Switchable: c.switchableLocked(), Err: c.lastErr, Delay: delay}
	c.mu.Unlock()
	if !silent {
		c.notifyRetry(r)
	}
	if phase != "" {
		c.notifyRetry(Retry{Reason: RetryMachineDisconnected, Phase: "retrying", Attempt: r.Attempt,
			MaxRetries: r.MaxRetries, Channel: r.Channel, Switchable: r.Switchable, Err: r.Err})
		return nil
	}
	return c.wait(ctx, cand.Key, r.Delay)
}

func (c *call) wait(ctx context.Context, key string, delay time.Duration) error {
	left, cause := c.remaining()
	if cause != nil && left <= delay {
		delay = left
	} else {
		cause = nil
	}
	t := c.r.opts.clock.NewTimer(delay)
	defer t.Stop()
	for {
		select {
		case <-t.C():
			return cause
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-c.skip.ch:
			if c.skip.applies(key) {
				return errSkipped
			}
		}
	}
}

// switchableLocked: the user may switch now, a call on a branch with
// another channel left.
func (c *call) switchableLocked() bool {
	return c.spec.Branch != "" && domain.NextFrom(c.Candidates, c.At, c.Spent) >= 0
}

// destLocked is where giving the current channel up moves the call: the
// provider a switch named, else the next channel from the top not spent
// nor in gone; -1 when none is left. Caller holds mu.
func (c *call) destLocked(skipped bool, gone map[string]bool) (int, bool) {
	if skipped {
		if to := c.skip.target(); to != "" {
			i := slices.IndexFunc(c.Candidates, func(cd domain.Candidate) bool { return cd.Key == to })
			if i >= 0 && i != c.At {
				return i, true
			}
		}
	}
	spent := c.Spent
	if len(gone) > 0 {
		spent = maps.Clone(c.Spent)
		maps.Copy(spent, gone)
	}
	return domain.NextFrom(c.Candidates, c.At, spent), false
}

// failed judges a failed attempt on cand once (domain.Decide) and keeps
// the decision for ShouldFailover and GetFailoverModel, which never judge
// it apart. err is the attempt's error; it returns the one the call ends
// with when it ends: a skip ends with the channel's own last failure, and
// a stop carries how the run stopped.
func (c *call) failed(ctx context.Context, cand domain.Candidate, f domain.Failure, err error) error {
	now := c.r.opts.clock.Now()
	c.mu.Lock()
	var transportErr *egress.Error
	if errors.As(err, &transportErr) && transportErr.Reason == egress.ReasonExecutorLost {
		c.machineRetry = true
	}
	public := c.Candidates[c.At]
	f.Skipped = f.Skipped || c.skip.take(public.Key)
	if left, cause := c.remaining(); cause != nil && left <= 0 && ctx.Err() == nil {
		if cause == errRouteTimeout {
			c.verdict = domain.Decision{}
			c.mu.Unlock()
			return &CallError{Class: domain.FailUnavailable, Err: cause}
		}
		if !f.Skipped && !f.SlowTTFT && !f.HardTimeout {
			err = publicFailure(&CallError{Class: domain.FailUnavailable, Err: cause}, domain.FailUnavailable)
			cand = public
			c.inner = nil
			c.claimed = false
			f = domain.Failure{Class: domain.FailUnavailable}
		}
	}
	var skippedLeaf *domain.Candidate
	if c.inner != nil {
		if !f.Skipped && !f.SlowTTFT && !f.HardTimeout && f.Setup != domain.ReasonCreditsExhausted {
			slog.WarnContext(ctx, "model source failed", "source", cand.Channel, "upstream", cand.Upstream, "err", err)
			d, state := c.judgeSource(cand, f, now)
			if d.Blame {
				defer c.markFailed(ctx, cand, now)
			}
			if d.Verdict != domain.Stop {
				c.mu.Unlock()
				if state != nil {
					c.saveRoute(ctx, *state)
				}
				return publicFailure(err, f.Class)
			}
			if !f.Infra && !f.Local && f.Class != domain.FailContextOverflow {
				f = domain.Failure{Class: domain.FailUnavailable}
			}
		} else if f.Skipped && cand.Channel != "" && cand.Channel != public.Channel {
			leaf := cand
			skippedLeaf = &leaf
		}
		if f.SlowTTFT || f.HardTimeout {
			if ce, ok := errors.AsType[*CallError](err); ok {
				cp := *ce
				cp.Status = 0
				err = &cp
			}
		} else {
			err = publicFailure(err, f.Class)
		}
		cand = public
		c.inner = nil
		c.claimed = false
	}

	switch {
	case f.Skipped:
		if c.lastErr != nil {
			err = c.lastErr
		}
		if f.Path == "" {
			f.Path = c.lastPath
		}
		if !f.Infra {
			f.Infra = c.lastInfra
		}
	default:
		c.lastErr = err
		c.lastPath = f.Path
		c.lastInfra = f.Infra
		slog.WarnContext(ctx, "model call failed", "channel", cand.Channel, "upstream", cand.Upstream, "err", err)
	}
	// A failed path takes every channel sent from it along: the next one
	// is sent from elsewhere (destLocked/advanceLocked still honor an explicit target).
	var path map[string]bool
	if f.Path != "" {
		path = domain.SentFrom(c.Candidates, cand.Location)
	}
	dest, user := c.destLocked(f.Skipped, path)
	d := c.Judge(f, dest, now)
	if d.Verdict != domain.Retry {
		c.machineRetry = false
		c.machineRecovering = false
	}
	c.verdict, c.dest, c.destUser = d, dest, user
	if d.Inline {
		c.media.refuse(cand.Channel)
	}
	giveUp := d.Verdict == domain.Switch || d.Verdict == domain.Stop
	if giveUp && d.Blame && skippedLeaf != nil {
		c.Failures[skippedLeaf.HealthKey()] = now
	}
	if d.Path && !user {
		maps.Copy(c.Spent, path)
	}
	var save *domain.RouteState
	if d.Verdict == domain.Stop {
		// A run that stops on failure must not stay sticky to the failed
		// channel on the next automatic run. With no channel left the channel
		// joins the spent, and continuing starts over from the top; stopped
		// by hand with channels left it does not, and continuing stays on it.
		c.servedAt = time.Time{}
		c.savedServedAt = time.Time{}
		s := c.stateLocked()
		if d.Stop == domain.StopChannelFailed {
			s.Failed = slices.DeleteFunc(s.Failed, func(k string) bool { return k == cand.HealthKey() })
		}
		save = &s
	}
	c.mu.Unlock()
	if giveUp && d.Blame {
		c.markFailed(ctx, cand, now)
		if skippedLeaf != nil {
			c.markFailed(ctx, *skippedLeaf, now)
		}
	}
	if save != nil {
		c.saveRoute(ctx, *save)
	}
	var ce *CallError
	if d.Verdict == domain.Stop && errors.As(err, &ce) {
		cp := *ce
		cp.Stop = &CallStop{Kind: d.Stop, Channel: cand.Ref(), At: now}
		err = &cp
	}
	return err
}

// shouldFailover follows the failed attempt's decision.
func (c *call) shouldFailover(ctx context.Context, _ *schema.Message, _ error) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	v := c.verdict.Verdict
	if c.innerPending {
		v = c.innerDecision.Verdict
	}
	return ctx.Err() == nil && (v == domain.Retry || v == domain.Switch)
}

// failoverModel is the same candidate again for a retry, the next one for a
// switch (announced and recorded). It takes the decision: it is for the
// failure that produced it, not for a later error.
func (c *call) failoverModel(ctx context.Context, _ *adk.FailoverContext[*schema.Message]) (
	einomodel.BaseChatModel, []*schema.Message, error) {
	c.mu.Lock()
	if c.innerPending {
		tools := c.tools
		c.mu.Unlock()
		return &candidateModel{c: c, tools: tools}, nil, nil
	}
	d := c.verdict
	if d.Verdict != domain.Retry && d.Verdict != domain.Switch {
		c.mu.Unlock()
		return nil, nil, errNoNextCandidate
	}
	c.verdict = domain.Decision{}
	var fb *Fallback
	var save domain.RouteState
	if d.Verdict == domain.Switch {
		f := c.advanceLocked(d)
		fb, save = &f, c.stateLocked()
	}
	c.pending = true
	tools := c.tools
	c.mu.Unlock()
	if fb != nil {
		c.notifySwitch(*fb)
		c.saveRoute(ctx, save)
	}
	return &candidateModel{c: c, tools: tools}, nil, nil
}

// advanceLocked moves the call to its destination after giving a channel
// up with d and returns the move's announcement. A provider the user named
// is their choice, spent or not. Caller holds mu.
func (c *call) advanceLocked(d domain.Decision) Fallback {
	fb := Fallback{From: c.Candidates[c.At].Ref(), To: c.Candidates[c.dest].Ref(), Reason: d.Reason, Attempt: c.dest}
	if d.Reason != domain.ReasonSkipped {
		fb.Err = c.lastErr
	}
	if c.destUser {
		delete(c.Spent, c.Candidates[c.dest].HealthKey())
	}
	c.At, c.Chosen = c.dest, c.destUser
	c.servedAt = time.Time{}
	c.savedServedAt = time.Time{}
	c.enter(c.r.opts.clock.Now())
	return fb
}

// served ends the chain's failures with a call cand served: the spent set
// clears and a suspect channel is forgotten. The branch records the chain
// when it changed, to claim it for this run, or to keep a non-primary
// channel's cache-stickiness timestamp fresh (and clear a stale one upon
// returning to a healthy primary channel).
func (c *call) served(ctx context.Context, cand domain.Candidate, attemptStart time.Time) {
	c.mu.Lock()
	var innerMark time.Time
	leaf := cand
	if in := c.inner; in != nil {
		var changed bool
		innerMark, changed = in.Served()
		if changed {
			c.claimed = false
		}
		cand = c.Candidates[c.At]
	}
	mark, cleared := c.RouteCursor.Served()
	c.lastErr = nil
	c.lastPath = ""
	c.lastInfra = false
	c.skip.take("")
	recovered := c.machineRecovering
	c.machineRecovering = false
	nonPrimary := c.isNonPrimaryLocked()
	if nonPrimary {
		c.servedAt = attemptStart
	} else {
		c.servedAt = time.Time{}
	}
	write := cleared || !c.claimed ||
		(nonPrimary && (c.savedServedAt.IsZero() || !attemptStart.Equal(c.savedServedAt))) ||
		(!nonPrimary && !c.savedServedAt.IsZero())
	var s domain.RouteState
	if write {
		s = c.stateLocked()
	}
	c.mu.Unlock()
	if !innerMark.IsZero() {
		c.markServed(ctx, leaf, innerMark)
	}
	if recovered {
		c.notifyRetry(Retry{Reason: RetryMachineDisconnected, Phase: "recovered", Attempt: 1, Channel: cand.Ref()})
	}
	if write && c.saveRoute(ctx, s) {
		c.mu.Lock()
		if sameChannel(s.Channel, c.Candidates[c.At]) {
			c.savedServedAt = s.ServedAt
		}
		c.mu.Unlock()
	}
	if !mark.IsZero() {
		c.markServed(ctx, cand, mark)
	}
}

func hasOutput(m *schema.Message) bool {
	return m != nil && (m.Content != "" || m.ReasoningContent != "" || len(m.ToolCalls) > 0 ||
		len(m.AssistantGenMultiContent) > 0)
}

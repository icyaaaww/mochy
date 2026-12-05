package app

import (
	"context"
	"errors"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	envapp "github.com/mochyai/mochy/internal/environment/app"
	"github.com/mochyai/mochy/internal/execenv"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/monitor/domain"
	runapp "github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// Fire runs one tick of the monitor in.Payload names: the tick due at its
// next_at, whose key (domain.TickKey) is the check's StartKey and the
// notice's idempotency key, the same for every retry and takeover of it.
//
// An ended monitor is closed: its process records are let go, then the
// row is marked closed in the Tx that ends its item. A claim before
// next_at (a wake, an early takeover) waits for it. A
// deleted branch, or user conversation, ends the monitor without running
// the check. Otherwise the check runs outside any Tx, and its verdict, the
// row's progress, the tick's one notice and the item's next due commit in
// one Tx fenced by the attempt's lease. Only a commit this attempt saw
// succeed releases the tick's process record. A check left running by a
// Yield or the attempt's end is read again by the attempt that takes over.
func (s *Service) Fire(ctx context.Context, in workapp.AttemptInput) workdomain.Outcome {
	id := domain.ID(in.Payload)
	var m domain.Monitor
	err := s.read(ctx, func(r Reads) (err error) {
		m, err = r.Get(id)
		return err
	})
	if err != nil {
		return workapp.Fail(err, nil)
	}
	switch now := s.now(); {
	case !m.Active():
		s.close(ctx, m)
		return s.markClosed(ctx, in.Lease, m.ID)
	case now.Before(m.NextAt):
		next := m.NextAt
		return workdomain.Outcome{Kind: workdomain.OutcomeSucceeded, Next: &next}
	case yielded(in.Yield):
		return workdomain.Outcome{Kind: workdomain.OutcomeYielded}
	}
	tick := execenv.StartKey(domain.TickKey(m.ID, m.NextAt))
	o, w, err := s.conclude(ctx, m, tick, in.Yield)
	switch {
	case errors.Is(err, errYielded):
		return workdomain.Outcome{Kind: workdomain.OutcomeYielded}
	case err != nil:
		return workapp.Fail(err, nil)
	}
	out, err := s.commit(ctx, in.Lease, m, o)
	if err != nil {
		// No release: after ErrLeaseLost the attempt that took the item
		// over may be reading this same key. A commit that landed before
		// the error is cleaned up through last_tick_at by the next tick or
		// the close.
		return workapp.Fail(err, nil)
	}
	if o.Started {
		s.release(ctx, w, tick)
	}
	return out
}

// conclude is the tick's verdict, and the world its check ran in when it
// started one. Its error is the attempt ending before a verdict.
func (s *Service) conclude(ctx context.Context, m domain.Monitor, tick execenv.StartKey, yield <-chan struct{}) (domain.Outcome, execenv.World, error) {
	gone, err := s.branchGone(ctx, m)
	switch {
	case err != nil:
		return domain.Outcome{}, nil, err
	case gone:
		return domain.Outcome{Verdict: domain.BranchDeleted}, nil, nil
	case !m.HasCommand():
		return domain.Outcome{Verdict: domain.NoCommand}, nil, nil
	}
	w, err := s.d.Targets.OpenTarget(ctx, m.Branch, target(m))
	var c domain.Check
	switch {
	case err == nil:
		if !m.LastTickAt.IsZero() {
			// The last committed tick left this record when its release
			// failed or never ran: a crash, or a commit whose answer was
			// lost.
			s.release(ctx, w, execenv.StartKey(domain.TickKey(m.ID, m.LastTickAt)))
		}
		if c, err = s.runCheck(ctx, w, tick, m.Command, yield); err != nil {
			return domain.Outcome{}, nil, err
		}
	case ctx.Err() != nil:
		return domain.Outcome{}, nil, context.Cause(ctx)
	case errors.Is(err, envapp.ErrTargetGone):
		c.Gone = true
	case errors.Is(err, execenv.ErrOffline):
		c.Offline = true
	default:
		// Out of reach for now, a sandbox daemon say; the next tick opens
		// it again.
		s.d.Log.InfoContext(ctx, "monitor: open a check's world", "monitor", m.ID, "err", err)
		c.Fault = domain.Unreachable
	}
	return domain.Classify(c, m.LastEventHash), w, nil
}

// branchGone reports whether the monitor's branch, or the user's
// conversation above it, was deleted; one read for a plain branch.
func (s *Service) branchGone(ctx context.Context, m domain.Monitor) (bool, error) {
	for _, b := range branches(m) {
		st, err := s.d.Conv.Status(ctx, b)
		switch {
		case errors.Is(err, convdomain.ErrBranchDeleted):
			return true, nil
		case err != nil:
			return false, err
		case st.Deleted:
			return true, nil
		}
	}
	return false, nil
}

// branches are the branch the monitor wakes and, for a sub-agent's, the
// user's conversation above it: child first, the order a sub-agent's run
// end locks them in.
func branches(m domain.Monitor) []kernel.BranchID {
	if m.RootBranch == m.Branch {
		return []kernel.BranchID{m.Branch}
	}
	return []kernel.BranchID{m.Branch, m.RootBranch}
}

// commit writes the tick concluding o in one Tx fenced by lease: the row,
// its one notice, a TaskChanged when the panel sees a change, and the end
// of the attempt with the item's next due. Its first write is the update
// conditional on the row still being active at this tick, which takes the
// row lock a stop takes: when a stop, or an earlier commit of this same
// tick, came first, it writes nothing else and only ends the attempt.
func (s *Service) commit(ctx context.Context, lease kernel.LeaseRef, m domain.Monitor, o domain.Outcome) (workdomain.Outcome, error) {
	now := s.now()
	var out workdomain.Outcome
	err := s.inTx(ctx, func(ctx context.Context, tx store.Tx, l *actapp.Listing) error {
		out = workdomain.Outcome{}
		step, err := s.deliverable(ctx, l, m, o, now)
		if err != nil {
			return err
		}
		ok, err := s.d.Bind(tx).Advance(step.Row, m.NextAt)
		if err != nil {
			return err
		}
		if !ok {
			next := now
			out = workdomain.Outcome{Kind: workdomain.OutcomeSucceeded, Next: &next}
			return s.d.Work.EndTx(ctx, tx, lease, out)
		}
		if n := step.Notice; n != nil {
			if err := s.d.Notify.NotifyIn(ctx, l, runapp.BranchNotice{Owner: m.Owner, Branch: m.Branch,
				Key: inboxdomain.IdempotencyKey(domain.TickKey(m.ID, m.NextAt)), Content: inboxdomain.MonitorContent(*n)}); err != nil {
				return err
			}
		}
		if step.Visible {
			l.Add(actdomain.TaskChanged{Branch: m.RootBranch})
		}
		due := step.Due(now)
		out = workdomain.Outcome{Kind: workdomain.OutcomeSucceeded, Next: &due}
		return s.d.Work.EndTx(ctx, tx, lease, out)
	}, store.Fenced(lease))
	if err != nil {
		return workdomain.Outcome{}, err
	}
	return out, nil
}

// deliverable is the step o commits at now. A tick with a notice, one that
// fires or one that ends the monitor with a status, reads its branch, and
// a sub-agent's user conversation, again in the commit Tx, where they stay
// locked until it commits: a delete either came first and the monitor ends
// branch_deleted without a notice, or waits for this commit and finds the
// notice like any other.
func (s *Service) deliverable(ctx context.Context, l *actapp.Listing, m domain.Monitor, o domain.Outcome, now time.Time) (domain.Step, error) {
	step := m.Advance(o, now)
	if step.Notice == nil {
		return step, nil
	}
	conv := s.d.Conv.Bind(l.Tx(), convapp.Listed{List: l, Clock: s.d.Clock})
	for _, b := range branches(m) {
		gone, err := convapp.BranchGoneIn(ctx, conv, b)
		if err != nil {
			return domain.Step{}, err
		}
		if gone {
			return m.Advance(domain.Outcome{Verdict: domain.BranchDeleted, Started: o.Started}, now), nil
		}
	}
	return step, nil
}

// markClosed marks the monitor id closed and ends its item, in one Tx
// fenced by lease: a row is purged only once closed, so it never goes
// while its item may still claim it, and the item never ends with the row
// left open for good. A lost lease writes nothing; the attempt that took
// the item over closes again, and the releases are idempotent.
func (s *Service) markClosed(ctx context.Context, lease kernel.LeaseRef, id domain.ID) workdomain.Outcome {
	out := workdomain.Outcome{Kind: workdomain.OutcomeSucceeded}
	err := s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := s.d.Bind(tx).MarkClosed(id); err != nil {
			return err
		}
		return s.d.Work.EndTx(ctx, tx, lease, out)
	}, store.Fenced(lease))
	if err != nil {
		return workapp.Fail(err, nil)
	}
	return out
}

// close lets go of an ended monitor's process records: the tick it last
// committed and its next_at tick, which a stop may have cut off while its
// check ran. Both releases are idempotent. A sandbox that is gone holds
// nothing. A machine that is offline, or that the user unmounted from the
// branch, may still run a tick's process (one a drain or a crash left
// running), so its releases are kept by the stored Ref for the machine's
// connection; a revoked machine has nothing left to release.
func (s *Service) close(ctx context.Context, m domain.Monitor) {
	if !m.HasCommand() {
		return
	}
	keys := []execenv.StartKey{execenv.StartKey(domain.TickKey(m.ID, m.NextAt))}
	if !m.LastTickAt.IsZero() && !m.LastTickAt.Equal(m.NextAt) {
		keys = append(keys, execenv.StartKey(domain.TickKey(m.ID, m.LastTickAt)))
	}
	w, err := s.d.Targets.OpenTarget(ctx, m.Branch, target(m))
	switch {
	case err == nil:
		for _, k := range keys {
			s.release(ctx, w, k)
		}
	case errors.Is(err, envapp.ErrTargetGone) && m.Machine == "":
	case errors.Is(err, envapp.ErrTargetGone), errors.Is(err, execenv.ErrOffline):
		for _, k := range keys {
			switch err := s.d.Deferrer.DeferRelease(ctx, m.World, k); {
			case err == nil, errors.Is(err, execenv.ErrNotFound):
			default:
				s.d.Log.WarnContext(ctx, "monitor: keep a release for the machine's connection", "key", k, "err", err)
			}
		}
	default:
		s.d.Log.WarnContext(ctx, "monitor: open an ended monitor's world to release it", "monitor", m.ID, "err", err)
	}
}

// Terminated is the Terminal hook of the monitor id's monitor.fire item,
// in the Tx that ends the item without a close: Dead, after its retry
// budget, or Cancelled, by a stop's void of an item that never started.
// A Dead item ends its monitor as failed if it is still active. Either
// way the row is closed: nothing claims the item again.
func (s *Service) Terminated(ctx context.Context, tx store.Tx, id domain.ID, dead bool) error {
	repo := s.d.Bind(tx)
	if dead {
		m, ended, err := repo.End(id, domain.EndFailed, s.now())
		if err != nil {
			return err
		}
		if ended {
			l := s.d.Activity.Begin(tx)
			l.Add(actdomain.TaskChanged{Branch: m.RootBranch})
			if err := l.Flush(ctx); err != nil {
				return err
			}
		}
	}
	return repo.MarkClosed(id)
}

// target is where m's command was pinned at its creation.
func target(m domain.Monitor) envapp.CallTarget {
	return envapp.CallTarget{Ref: m.World, Machine: m.Machine, WorldKey: m.WorldKey}
}

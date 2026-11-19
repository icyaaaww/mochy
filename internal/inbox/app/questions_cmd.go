package app

import (
	"context"
	"errors"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// Answer records the caller's answer to question id: under its
// root's lock it ends the question execution answered and wakes the run
// that asked, in one Tx. It neither writes the branch nor starts a run,
// and returns the outcome. Errors: ErrNotFound (missing or someone
// else's), ErrAlreadySettled, domain.ErrInvalidAnswer.
func (q *Questions) Answer(ctx context.Context, p kernel.Principal, id domain.QuestionID, ans domain.Answer) (domain.Outcome, error) {
	var out domain.Outcome
	err := q.cmd(ctx, func(ctx context.Context, tx store.Tx, l *actapp.Listing) error {
		a, err := q.liveQuestion(ctx, l, p, id)
		if err != nil {
			return err
		}
		o, err := domain.AnswerOf(a.Question, ans)
		if err != nil {
			return err
		}
		out = o
		return q.concludeFirst(ctx, l, a, o)
	})
	if err != nil {
		return domain.Outcome{}, err
	}
	return out, nil
}

// ReportPresence applies one client's report on pending question id: the
// lease is per client of the question's root run, so it moves the timeout
// of every pending question under that run, and Engaged marks this one as
// started answering. Errors: ErrNotFound, ErrAlreadySettled,
// domain.ErrInvalidPresence.
func (q *Questions) ReportPresence(ctx context.Context, p kernel.Principal, id domain.QuestionID, rep domain.ClientReport) error {
	if err := rep.Validate(); err != nil {
		return err
	}
	now := q.d.Clock.Now()
	return q.cmd(ctx, func(ctx context.Context, tx store.Tx, l *actapp.Listing) error {
		a, err := q.liveQuestion(ctx, l, p, id)
		if err != nil {
			return err
		}
		pres, changed, err := ReportIn(ctx, q.repos(l), VersionedQuestion{Question: a.Question,
			Version: a.Version}, rep, now)
		if err != nil || !changed {
			return err
		}
		return q.rescheduleRoot(ctx, l, pres)
	})
}

// TimeOut runs the KindQuestionTimeout item of question id. A missing or
// concluded question is done. Before its deadline the item is rescheduled
// to it in the same Tx; otherwise nobody would and the question would stay
// pending. A due question ends timed out, an approval as a denial, and
// wakes the run that asked.
func (q *Questions) TimeOut(ctx context.Context, id domain.QuestionID) error {
	now := q.d.Clock.Now()
	return q.cmd(ctx, func(ctx context.Context, tx store.Tx, l *actapp.Listing) error {
		repos := q.repos(l)
		v, ver, err := repos.Questions.Get(ctx, id)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		a, err := standing(ctx, q.d.Exec, tx, VersionedQuestion{Question: v, Version: ver})
		if errors.Is(err, ErrAlreadySettled) {
			return nil
		}
		if err != nil {
			return err
		}
		k := v.PresenceKey()
		pres, err := repos.Presence.Get(ctx, k.Owner, k.RootRun)
		if err != nil {
			return err
		}
		if !v.Due(now, pres) {
			return q.reschedule(ctx, tx, id, v.Deadline(pres))
		}
		err = q.concludeFirst(ctx, l, a, domain.TimedOut())
		if errors.Is(err, ErrAlreadySettled) {
			return nil
		}
		return err
	})
}

// RestartAwayClocks restarts the away clock of every pending question at
// the process's start and moves its timeout, so the time no process
// observed the user (a release gap) is not counted. Host calls it once
// before it serves. Presence reports reach the DB through any live
// process, so a gap exists only when this process started alone; beside a
// live peer the clocks are left as they are, as the old per-process clocks
// kept the earliest deadline. A question whose version moved meanwhile was
// written by a process that serves it, and keeps that write.
func (q *Questions) RestartAwayClocks(ctx context.Context) error {
	if !q.d.Process.StartedAlone() {
		return nil
	}
	now := q.d.Clock.Now()
	return q.cmd(ctx, func(ctx context.Context, tx store.Tx, l *actapp.Listing) error {
		live, err := q.d.Exec.LiveQuestions(ctx, q.d.Exec.Unit(tx))
		if err != nil || len(live) == 0 {
			return err
		}
		ids := make([]domain.QuestionID, len(live))
		for i, e := range live {
			ids[i] = domain.QuestionID(e)
		}
		repos := q.repos(l)
		vs, err := repos.Questions.ByIDs(ctx, ids)
		if err != nil {
			return err
		}
		for _, v := range vs {
			qq := v.Question
			if !qq.RestartAwayClock(now) {
				continue
			}
			err := repos.Questions.Save(ctx, qq, v.Version)
			if errors.Is(err, store.ErrVersionConflict) {
				continue
			}
			if err != nil {
				return err
			}
			k := qq.PresenceKey()
			pres, err := repos.Presence.Get(ctx, k.Owner, k.RootRun)
			if err != nil {
				return err
			}
			if err := q.reschedule(ctx, tx, qq.ID(), qq.Deadline(pres)); err != nil {
				return err
			}
		}
		return nil
	})
}

package app

import (
	"context"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// Abandoned reasons: the run ended, or the user stopped it. Only the latter
// tells the model the user did it.
const (
	ReasonRunEnded = "run_ended"
	ReasonUserStop = "user_stop"
)

// askedRow is a question askRow wrote: inserted is false on a rerun after
// takeover, which gets the stored row back; presence is the one read in
// the same Tx, which its deadline and pending event read.
type askedRow struct {
	question domain.Question
	inserted bool
	presence domain.Presence
}

// askRow writes the question row of (spec.Run, spec.ToolCallID): what was
// asked. AskIn starts its question execution and timeout when inserted.
func askRow(ctx context.Context, r Repos, now time.Time, spec domain.AskSpec) (askedRow, error) {
	p, err := r.Presence.Get(ctx, spec.Owner, spec.RootRun)
	if err != nil {
		return askedRow{}, err
	}
	q, e, err := domain.Ask(domain.QuestionIDFor(spec.Run, spec.ToolCallID), spec, p, now)
	if err != nil {
		return askedRow{}, err
	}
	stored, inserted, err := r.Questions.InsertIfAbsent(ctx, q)
	if err != nil {
		return askedRow{}, err
	}
	a := askedRow{question: stored, inserted: inserted, presence: p}
	if !inserted || stored.Shares() != "" {
		return a, nil
	}
	return a, r.Facts.Publish(ctx, askedFact(e))
}

// QuestionOf is the caller's question q, ErrNotFound when it is someone
// else's.
func QuestionOf(ctx context.Context, r Repos, p kernel.Principal, id domain.QuestionID) (VersionedQuestion, error) {
	q, ver, err := r.Questions.Get(ctx, id)
	if err != nil {
		return VersionedQuestion{}, err
	}
	if !domain.OwnedBy(q.Owner(), p.Owner) {
		return VersionedQuestion{}, fmt.Errorf("%w: question %s", ErrNotFound, id)
	}
	return VersionedQuestion{Question: q, Version: ver}, nil
}

// ReportIn applies one client's presence report on q in the caller's Tx:
// the lease is per client of q's root run, and Engaged marks q as started
// answering. It returns the presence after the report and whether it
// changed; the caller moves the timeouts of the root run's pending
// questions when it did. The caller checks that q is pending.
func ReportIn(ctx context.Context, r Repos, v VersionedQuestion, rep domain.ClientReport, now time.Time) (domain.Presence, bool, error) {
	q, k := v.Question, v.Question.PresenceKey()
	pres, err := r.Presence.Get(ctx, k.Owner, k.RootRun)
	if err != nil {
		return domain.Presence{}, false, err
	}
	l, applied, err := pres.Report(rep, now)
	if err != nil || !applied {
		return pres, false, err
	}
	if err := r.Presence.Put(ctx, k, l); err != nil {
		return pres, false, err
	}
	if rep.Engaged && q.Engage() {
		if err := r.Questions.Save(ctx, q, v.Version); err != nil {
			return pres, false, err
		}
	}
	return pres, true, nil
}

package app

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

type fakeQuestions struct{ db *fakeDB }

func (f fakeQuestions) InsertIfAbsent(_ context.Context, q domain.Question) (domain.Question, bool, error) {
	for _, row := range f.db.qs {
		if row.snap.Spec.Run == q.Run() && row.snap.Spec.ToolCallID == q.ToolCallID() {
			stored, err := domain.RestoreQuestion(row.snap)
			return stored, false, err
		}
	}
	f.db.qs[q.ID()] = questionRow{q.Snapshot(), 1}
	f.db.writes++
	return q, true, nil
}

func (f fakeQuestions) Get(_ context.Context, id domain.QuestionID) (domain.Question, int64, error) {
	row, ok := f.db.qs[id]
	if !ok {
		return domain.Question{}, 0, ErrNotFound
	}
	q, err := domain.RestoreQuestion(row.snap)
	return q, row.ver, err
}

func (f fakeQuestions) GetByCall(ctx context.Context, run kernel.RunID, call string) (domain.Question, int64, error) {
	for id, row := range f.db.qs {
		if row.snap.Spec.Run == run && row.snap.Spec.ToolCallID == call {
			return f.Get(ctx, id)
		}
	}
	return domain.Question{}, 0, ErrNotFound
}

func (f fakeQuestions) Save(_ context.Context, q domain.Question, ver int64) error {
	row, ok := f.db.qs[q.ID()]
	if !ok || row.ver != ver {
		return errConflict
	}
	f.db.qs[q.ID()] = questionRow{q.Snapshot(), ver + 1}
	f.db.writes++
	return nil
}

func (f fakeQuestions) list(match func(domain.AskSpec) bool) ([]VersionedQuestion, error) {
	return f.sorted(match, false)
}

// newest lists as ByWireCall and Approvals do: asked_at and id descending.
func (f fakeQuestions) newest(match func(domain.AskSpec) bool) ([]VersionedQuestion, error) {
	return f.sorted(match, true)
}

// sorted orders the rows as the SQL store's listings do: by ask time, the
// larger id breaking a tie, ascending or newest first.
func (f fakeQuestions) sorted(match func(domain.AskSpec) bool, desc bool) ([]VersionedQuestion, error) {
	var out []VersionedQuestion
	for _, row := range f.db.qs {
		if match(row.snap.Spec) {
			q, err := domain.RestoreQuestion(row.snap)
			if err != nil {
				return nil, err
			}
			out = append(out, VersionedQuestion{q, row.ver})
		}
	}
	slices.SortFunc(out, func(a, b VersionedQuestion) int {
		if c := a.Question.AskedAt().Compare(b.Question.AskedAt()); c != 0 {
			if desc {
				return -c
			}
			return c
		}
		c := strings.Compare(string(a.Question.ID()), string(b.Question.ID()))
		if desc {
			return -c
		}
		return c
	})
	return out, nil
}

func (f fakeQuestions) ByBranch(_ context.Context, b kernel.BranchID) ([]VersionedQuestion, error) {
	return f.list(func(s domain.AskSpec) bool { return s.Branch == b || s.RootBranch == b })
}

func (f fakeQuestions) ByRun(_ context.Context, run kernel.RunID) ([]VersionedQuestion, error) {
	return f.list(func(s domain.AskSpec) bool { return s.Run == run })
}

func (f fakeQuestions) ByRootRun(_ context.Context, o kernel.OwnerID, root kernel.RunID) ([]VersionedQuestion, error) {
	return f.list(func(s domain.AskSpec) bool { return s.Owner == o && s.RootRun == root })
}

func (f fakeQuestions) ByIDs(_ context.Context, ids []domain.QuestionID) ([]VersionedQuestion, error) {
	return f.list(func(s domain.AskSpec) bool { return slices.Contains(ids, domain.QuestionIDFor(s.Run, s.ToolCallID)) })
}

func (f fakeQuestions) ByWireCall(_ context.Context, b kernel.BranchID, wire string) ([]VersionedQuestion, error) {
	return f.newest(func(s domain.AskSpec) bool { return s.WireCall == wire && (s.Branch == b || s.RootBranch == b) })
}

func (f fakeQuestions) Approvals(_ context.Context, o kernel.OwnerID, b kernel.BranchID, subject string) ([]VersionedQuestion, error) {
	return f.newest(func(s domain.AskSpec) bool {
		return s.Owner == o && s.Branch == b && s.Intent.Kind == domain.KindApproval && s.Intent.Subject.Target == subject
	})
}

func (f fakeQuestions) ForgetBranches(_ context.Context, bs []kernel.BranchID) error {
	maps.DeleteFunc(f.db.qs, func(_ domain.QuestionID, r questionRow) bool {
		return slices.Contains(bs, r.snap.Spec.Branch) || slices.Contains(bs, r.snap.Spec.RootBranch)
	})
	return nil
}

type fakePresence struct{ db *fakeDB }

func (f fakePresence) Get(_ context.Context, o kernel.OwnerID, root kernel.RunID) (domain.Presence, error) {
	k := domain.PresenceKey{Owner: o, RootRun: root}
	return domain.RestorePresence(k, slices.Collect(maps.Values(f.db.presence[k]))), nil
}

func (f fakePresence) Put(_ context.Context, k domain.PresenceKey, l domain.Lease) error {
	ls := maps.Clone(f.db.presence[k])
	if ls == nil {
		ls = map[string]domain.Lease{}
	}
	if old, ok := ls[l.Client]; ok && l.Seq != 0 && old.Seq > l.Seq {
		return nil
	}
	ls[l.Client] = l
	f.db.presence[k] = ls
	return nil
}

func (f fakePresence) PurgeExpired(_ context.Context, before time.Time) (int, error) {
	n := 0
	for k, ls := range f.db.presence {
		left := maps.Clone(ls)
		maps.DeleteFunc(left, func(_ string, l domain.Lease) bool { return l.Until.Before(before) })
		n += len(ls) - len(left)
		f.db.presence[k] = left
		if len(left) == 0 {
			delete(f.db.presence, k)
		}
	}
	return n, nil
}

type fakeFacts struct{ db *fakeDB }

func (f fakeFacts) Publish(_ context.Context, fact Fact) error {
	f.db.facts = append(f.db.facts, fact)
	return nil
}

type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time { return c.now }

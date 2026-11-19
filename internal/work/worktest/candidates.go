package worktest

import (
	"slices"
	"time"

	"github.com/mochyai/mochy/internal/work/app"
	"github.com/mochyai/mochy/internal/work/domain"
)

// MakeUpWithin bounds how long a case waits for an inexact Candidates
// answer to be made up by a wake.
const MakeUpWithin = 10 * time.Second

// cands is one Candidates call at now, checked against what every answer
// holds, exact or not: at most limit views; takeovers Running and due
// views Scheduled and due, of the kinds asked; NextDue after now.
func (f *fixture) cands(kinds []domain.KindName, limit int) app.Round {
	f.Helper()
	now := f.clock.Now()
	r, err := f.items.Candidates(f.Context(), kinds, now, limit)
	if err != nil {
		f.Fatalf("Candidates: %v", err)
	}
	if n := len(r.Takeovers) + len(r.Due); n > limit {
		f.Fatalf("Candidates(limit %d) gave %d views", limit, n)
	}
	for _, v := range r.Takeovers {
		if v.State != domain.Running || !slices.Contains(kinds, v.Kind) {
			f.Fatalf("takeover %+v: want a Running item of %v", v, kinds)
		}
	}
	for _, v := range r.Due {
		if v.State != domain.Scheduled || v.Due.After(now) || !slices.Contains(kinds, v.Kind) {
			f.Fatalf("due %+v at %v: want a Scheduled item of %v due by now", v, now, kinds)
		}
	}
	if r.HasNext && !r.NextDue.After(now) {
		f.Fatalf("NextDue %v is not after now %v", r.NextDue, now)
	}
	return r
}

// until calls Candidates until ok holds of its answer. An exact Subject
// answers at once; any other may answer short or late, and a wake (a
// ready Hint or a Resync) must follow before a later call answers right.
func (f *fixture) until(what string, kinds []domain.KindName, limit int, ok func(app.Round) bool) app.Round {
	f.Helper()
	deadline := time.After(MakeUpWithin)
	for {
		r := f.cands(kinds, limit)
		if ok(r) {
			return r
		}
		if f.wakes == nil {
			f.Fatalf("Candidates %+v: want %s", r, what)
		}
		select {
		case <-f.wakes:
		case <-deadline:
			f.Fatalf("Candidates %+v: no wake made up for %s within %v", r, what, MakeUpWithin)
		}
	}
}

func ids(vs []domain.ClaimableView) []domain.ItemID {
	var out []domain.ItemID
	for _, v := range vs {
		out = append(out, v.ID)
	}
	slices.Sort(out)
	return out
}

func sorted(xs ...domain.ItemID) []domain.ItemID {
	out := slices.Clone(xs)
	slices.Sort(out)
	return out
}

var candidateCases = []testCase{
	{"CandidatesHalves", testCandidatesHalves},
	{"CandidatesLimitTakeoversFirst", testCandidatesLimit},
	{"CandidatesExactOneSnapshot", testCandidatesExact},
}

// testCandidatesHalves: Takeovers are exactly the Running items whose
// holder died; a due item comes as Due and a later one as NextDue; a live
// holder's item and another kind's items never come.
func testCandidatesHalves(f *fixture) {
	k, other := f.kind("job"), f.kind("job")
	dead := f.enqueue(k, "p")
	f.acquire(dead, "A")
	f.kill("A")
	live := f.enqueue(k, "p")
	f.acquire(live, "B")
	due := f.enqueue(k, "p")
	later := f.clock.Now().Add(time.Minute)
	f.enqueueAt(k, "", "p", later)
	f.enqueue(other, "p")
	r := f.until("the due item and NextDue by the later one", []domain.KindName{k}, 100, func(r app.Round) bool {
		return has(r.Due, due) && r.HasNext && !r.NextDue.After(later)
	})
	if got := ids(r.Takeovers); !slices.Equal(got, sorted(dead)) {
		f.Fatalf("Takeovers %v, want exactly the dead holder's %s", got, dead)
	}
	if has(r.Due, live) || has(r.Due, dead) {
		f.Fatalf("Due %v holds a Running item", ids(r.Due))
	}
}

// testCandidatesLimit: takeovers come first within limit; due items fill
// what is left.
func testCandidatesLimit(f *fixture) {
	k := f.kind("job")
	var dead, due []domain.ItemID
	for range 3 {
		id := f.enqueue(k, "p")
		f.acquire(id, "A")
		dead = append(dead, id)
	}
	f.kill("A")
	for range 3 {
		due = append(due, f.enqueue(k, "p"))
	}
	kinds := []domain.KindName{k}
	if r := f.cands(kinds, 2); len(r.Takeovers) != 2 || len(r.Due) != 0 {
		f.Fatalf("limit 2: %d takeovers, %d due; want 2 takeovers first", len(r.Takeovers), len(r.Due))
	}
	if r := f.cands(kinds, 4); len(r.Takeovers) != 3 {
		f.Fatalf("limit 4: %d takeovers, want all 3", len(r.Takeovers))
	}
	r := f.until("every due item once the takeovers fit", kinds, 100, func(r app.Round) bool {
		return !slices.ContainsFunc(due, func(id domain.ItemID) bool { return !has(r.Due, id) })
	})
	if !slices.Equal(ids(r.Takeovers), sorted(dead...)) {
		f.Fatalf("Takeovers %v, want exactly %v", ids(r.Takeovers), sorted(dead...))
	}
}

// testCandidatesExact: an answer from one snapshot of the source of truth
// is exact in both halves: Due is every due item once, NextDue the
// earliest later Due, and no item is in both halves.
func testCandidatesExact(f *fixture) {
	if f.wakes != nil {
		f.Skip("a degraded index answers inexactly by contract and makes up for it with wakes")
	}
	k := f.kind("job")
	now := f.clock.Now()
	a, b := f.enqueue(k, "p"), f.enqueue(k, "p")
	first := now.Add(time.Minute)
	f.enqueueAt(k, "", "p", first)
	f.enqueueAt(k, "", "p", now.Add(time.Hour))
	dead := f.enqueue(k, "p")
	f.acquire(dead, "A")
	f.kill("A")
	r := f.cands([]domain.KindName{k}, 100)
	if got := ids(r.Due); !slices.Equal(got, sorted(a, b)) {
		f.Fatalf("Due %v, want exactly %v", got, sorted(a, b))
	}
	if !slices.Equal(ids(r.Takeovers), sorted(dead)) {
		f.Fatalf("Takeovers %v, want exactly %s", ids(r.Takeovers), dead)
	}
	if !r.HasNext || !r.NextDue.Equal(first) {
		f.Fatalf("NextDue %v, %v; want exactly %v", r.NextDue, r.HasNext, first)
	}
}

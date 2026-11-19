package app

import (
	"context"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/work/domain"
)

// FakeSubject is the in-memory fakeItems as a worktest.Subject, for the
// external contract test: worktest imports app, so app's own tests cannot
// import worktest.
type FakeSubject struct{ f *fakeItems }

// fakeSelf is the identity a FakeSubject claims as when who is "".
const fakeSelf domain.HolderID = "self"

func NewFakeSubject(spec func(domain.KindName) (domain.KindSpec, error), clock kernel.Clock) FakeSubject {
	f := newFakeItems(spec, clock)
	f.orphanOf = fakeSelf
	return FakeSubject{f}
}

func (s FakeSubject) Items() Items { return s.f }

// InTx runs fn once: the fake has no database to roll back.
func (FakeSubject) InTx(ctx context.Context, fn func(ctx context.Context, tx store.Tx) error) error {
	return fn(ctx, nil)
}

func (s FakeSubject) Acquire(t *testing.T, id domain.ItemID, spec domain.KindSpec, who string) (AttemptInput, error) {
	h := fakeSelf
	if who != "" {
		h = domain.HolderID(who)
	}
	return s.f.Acquire(context.WithValue(t.Context(), holderKey{}, h), id, s.f.clock.Now(), spec)
}

func (s FakeSubject) Kill(_ *testing.T, who string) { s.f.kill(domain.HolderID(who)) }

func (FakeSubject) Self() domain.HolderID { return fakeSelf }

func (FakeSubject) Wakes(context.Context) <-chan store.Hint { return nil }

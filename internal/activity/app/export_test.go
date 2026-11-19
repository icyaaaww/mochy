package app

import (
	"context"

	"github.com/mochyai/mochy/internal/store"
)

// FakeRepos is the in-memory store the app tests run on, with the ListView
// over its committed state: do runs fn with its Repos in one Tx and rolls
// every write back when fn fails. It is for the oracle test that holds the
// fake to the SQL store's answers.
func FakeRepos() (do func(ctx context.Context, fn func(Repos) error) error, view ListView) {
	s := newFakeStore()
	return func(ctx context.Context, fn func(Repos) error) error {
		return s.InTx(ctx, func(_ context.Context, tx store.Tx) error { return fn(s.Bind(tx)) })
	}, s
}

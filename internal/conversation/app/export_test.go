package app

import (
	"context"

	"github.com/mochyai/mochy/internal/msg/wire"
)

// FakeRepos is the in-memory store the app tests run on, with the facts it
// published: do runs fn with its Repos in one Tx and rolls every write back
// when fn fails. It is for the oracle test that holds the fake to the SQL
// store's answers.
func FakeRepos() (do func(ctx context.Context, fn func(Repos) error) error, facts func() []wire.Fact) {
	f := newFake()
	return f.Do, f.facts
}

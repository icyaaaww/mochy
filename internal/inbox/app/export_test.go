package app

import "context"

// FakeRepos is the in-memory store the app tests run on: do runs fn on its
// Repos and rolls every write back when fn fails, as a Tx does. It is for
// the oracle test that holds the fake to the SQL store's answers.
func FakeRepos() (do func(ctx context.Context, fn func(Repos) error) error) {
	return newFakeDB().Do
}

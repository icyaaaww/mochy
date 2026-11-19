package app_test

import (
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// twoProcs runs fn with two processes over one store on each engine, each
// with its own execution service, batcher and stores. They share the DB
// handle's process identity, so neither takes a key the other holds.
func twoProcs(t *testing.T, _ time.Duration, fn func(t *testing.T, a, b fx)) {
	matrix.Run(t, migrations, func(t *testing.T, db store.DB) {
		fn(t, newDepsAs(t, db, nil), newDepsAs(t, db, nil))
	})
}

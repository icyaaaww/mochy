package wire

import (
	"context"
	"testing"

	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdata "github.com/mochyai/mochy/internal/inbox/data"
	"github.com/mochyai/mochy/internal/store"
)

// discard is the fact sink of a test Tx that folds no list.
type discard struct{}

func (discard) Publish(context.Context, inboxapp.Fact) error { return nil }

func inboxTx(t *testing.T, db store.DB, in *inboxdata.Store, fn func(context.Context, inboxapp.Repos) error) {
	t.Helper()
	if err := db.InTx(t.Context(), func(ctx context.Context, tx store.Tx) error { return fn(ctx, in.Bind(tx, discard{})) }); err != nil {
		t.Fatal(err)
	}
}

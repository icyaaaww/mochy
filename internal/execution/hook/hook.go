// Package hook is execution's AttemptEnd handler. execution/worker puts
// it in the attempt-end hook it exports, which covers every kind whose
// work item drives an execution (run.attempt, delegation, tools.await).
package hook

import (
	"context"

	"github.com/mochyai/mochy/internal/execution/app"
	executiondata "github.com/mochyai/mochy/internal/execution/data"
	"github.com/mochyai/mochy/internal/store"
)

// AttemptEnd returns the handler run in work's AttemptEnd Tx, before the
// lease is released: it closes the execution of a finally ended item that
// nobody ended.
func AttemptEnd(svc *app.Service, st *executiondata.Store) func(ctx context.Context, tx store.Tx, end app.AttemptEnd) error {
	return func(ctx context.Context, tx store.Tx, end app.AttemptEnd) error {
		return svc.Abandon(ctx, st.Bind(tx), end)
	}
}

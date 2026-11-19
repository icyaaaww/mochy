package worker

import (
	"context"

	"github.com/mochyai/mochy/internal/run/app"
)

// WakeHandler runs a run.wake item. item is the item's ID, stable across
// retries; a branch wake admits under it, so a retry replays.
func WakeHandler(w Wakes) func(ctx context.Context, item string, payload []byte) error {
	return func(ctx context.Context, item string, payload []byte) error {
		j, err := app.DecodeWake(payload)
		if err != nil {
			return err
		}
		return w.WakeOnFacts(ctx, j, item)
	}
}

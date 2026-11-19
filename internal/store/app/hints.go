package app

import (
	"context"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/domain"
)

// hints implements store.Hints: Publish buffers in the Tx, delivery is the
// bus's after commit.
type hints struct{ bus HintBus }

func (h hints) Publish(st store.Tx, topic string, payload []byte) error {
	t := txOf(st)
	hint := store.Hint{Topic: topic, Payload: payload}
	if err := domain.CheckHint(hint); err != nil {
		return err
	}
	if err := t.ready(); err != nil {
		return err
	}
	t.hints = append(t.hints, hint)
	return nil
}

func (h hints) Subscribe(ctx context.Context, topics ...string) <-chan store.Hint {
	return h.bus.Subscribe(ctx, topics...)
}

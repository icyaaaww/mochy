package store

import (
	"context"

	"github.com/mochyai/mochy/internal/store/domain"
)

// Hint {Topic, Payload} is a wake-up delivered after commit. It may be
// lost, merged or repeated and carries IDs only.
type Hint = domain.Hint

// MaxHintBytes bounds a Hint payload.
const MaxHintBytes = domain.MaxHintBytes

// ResyncTopic is the Hint sent to every subscriber, whatever its topics,
// after its subscription reconnects: poll everything once. The store
// publishes no other Hint itself (D-r1-2).
const ResyncTopic = domain.ResyncTopic

// Hints are post-commit wake-ups.
type Hints interface {
	// Publish registers a Hint in tx, delivered after COMMIT is confirmed
	// and dropped on rollback or ErrCommitUnknown. The payload is at most
	// MaxHintBytes and holds IDs only; a larger one returns ErrHintTooLarge.
	Publish(tx Tx, topic string, payload []byte) error
	// Subscribe receives the Hints every process publishes in this DB (or
	// this isolated instance), its own included, plus a Resync after the
	// subscription reconnects. The channel closes when ctx ends.
	Subscribe(ctx context.Context, topics ...string) <-chan Hint
}

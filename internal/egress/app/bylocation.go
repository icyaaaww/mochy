// Package app holds the egress use cases and the ports they consume: the
// per-location dispatch and the direct (server) send with its readiness
// and failure classification.
package app

import (
	"context"
	"maps"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/egress/domain"
)

// ByLocation dispatches each call to the Sender registered for
// t.Location. An unregistered location is NotReady and never sent; there
// is no fallback to another location.
func ByLocation(m map[egress.Location]egress.Sender) egress.Sender {
	return byLocation(maps.Clone(m))
}

type byLocation map[egress.Location]egress.Sender

func (b byLocation) Ready(ctx context.Context, t egress.Target) egress.Readiness {
	s, ok := b[t.Location]
	if !ok {
		return unregistered(t)
	}
	return s.Ready(ctx, t)
}

func (b byLocation) Send(ctx context.Context, t egress.Target, r egress.Request) (*egress.Response, error) {
	s, ok := b[t.Location]
	if !ok {
		return nil, unregistered(t).Err()
	}
	return s.Send(ctx, t, r)
}

func unregistered(t egress.Target) egress.Readiness {
	return domain.NotReady(domain.ReasonLocationInvalid, string(t.Location))
}

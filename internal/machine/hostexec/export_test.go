//go:build darwin || linux || windows

package hostexec

import (
	"context"
	"net/http"

	"github.com/mochyai/mochy/internal/machine/proto"
)

// EndOf exposes endOf for white-box edge tests in hostexec_test.
func EndOf(ctx context.Context, err error) proto.End { return endOf(ctx, err) }

// RelayForTest runs relay directly with the given ctx.
func (e *Executor) RelayForTest(ctx context.Context, c proto.Call) { e.relay(ctx, c) }

// CallEndedForTest observes completion while the transport is detached.
func (e *Executor) CallEndedForTest(id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	c := e.calls[id]
	return c != nil && !c.doneAt.IsZero()
}

// RelayTransport is the transport an Executor relays through when Config.HTTP
// is nil, so a test can give it another dialer and keep its limits.
func RelayTransport() *http.Transport { return relayTransport().(*http.Transport) }

// The relay's bounds, for tests that probe them.
const (
	ChunkBytes  = chunkBytes
	RelayBuffer = maxRelayBuffer
	RelayRead   = relayRead
)

//go:build darwin || linux || windows

package hostexec

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"

	"github.com/mochyai/mochy/internal/machine/proto"
)

// EndOf exposes endOf for white-box edge tests in hostexec_test.
func EndOf(ctx context.Context, err error) proto.End { return endOf(ctx, err) }

// HashReadForTest exposes hashRead for deterministic cancellation tests.
func HashReadForTest(ctx context.Context, r io.Reader, off, n int64) (string, []byte, error) {
	return hashRead(ctx, r, off, n)
}

// ReadBoundedForTest exposes readBounded for deterministic cancellation tests.
func ReadBoundedForTest(ctx context.Context, r io.Reader, n int64) ([]byte, error) {
	return readBounded(ctx, r, n)
}

// CurrentForTest exposes current for non-blocking FIFO and missing-file tests.
func CurrentForTest(ctx context.Context, path, name string) (string, bool, error) {
	return current(ctx, path, name)
}

// WriteRegularForTest exposes writeRegular to verify fd-bound versioning even
// if the path is replaced or unlinked before the write finishes.
func WriteRegularForTest(f *os.File, data []byte) (string, error) {
	return writeRegular(f, data)
}

// MetaVersionForTest exposes metaVersion for exact version assertions.
func MetaVersionForTest(fi fs.FileInfo) string {
	return metaVersion(fi)
}

// DispatchForTest runs one op directly under the given ctx.
func (e *Executor) DispatchForTest(ctx context.Context, kind string, payload []byte) (json.RawMessage, error) {
	body, _, err := e.dispatch(ctx, kind, payload)
	return json.RawMessage(body), err
}

// RelayForTest runs relay directly with the given ctx.
func (e *Executor) RelayForTest(ctx context.Context, c proto.Call) {
	e.mu.Lock()
	emitWrote := e.version.AtLeast(protoRelayWrote)
	e.mu.Unlock()
	e.relay(ctx, c, emitWrote)
}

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

// The relay and read bounds, for tests that probe them.
const (
	ChunkBytes     = chunkBytes
	ContentHashMax = contentHashMax
	MaxRead        = maxRead
	MaxLargeRead   = maxLargeRead
	RelayBuffer    = maxRelayBuffer
	RelayRead      = relayRead
)

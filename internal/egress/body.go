package egress

import (
	"errors"
	"io"
	"iter"
	"sync"
)

var errBodyClosed = errors.New("egress: read on closed response body")

// bodyReader adapts Response.Body to io.ReadCloser. The mutex serializes
// next and stop, which iter.Pull2 forbids calling concurrently; net/http
// may Close from another goroutine while a Read is in flight.
type bodyReader struct {
	mu   sync.Mutex
	next func() ([]byte, error, bool)
	stop func()
	obs  *Observation
	buf  []byte
	err  error
}

func newBodyReader(seq iter.Seq2[[]byte, error], obs *Observation) *bodyReader {
	if seq == nil {
		return &bodyReader{obs: obs, err: io.EOF, stop: func() {}}
	}
	next, stop := iter.Pull2(seq)
	return &bodyReader{next: next, stop: stop, obs: obs}
}

// pull fetches the next chunk into buf, or sets err. Called with mu held.
func (b *bodyReader) pull() {
	chunk, err, ok := b.next()
	switch {
	case !ok:
		b.err = io.EOF
	case err != nil:
		b.err = err
		b.obs.setErr(err)
	default:
		b.buf = append(b.buf, chunk...)
	}
}

// mirror buffers the first MaxErrBody bytes (or the whole body if shorter)
// and copies them into obs.ErrBody, so the mirror does not depend on how
// much of the body the SDK chooses to read. The SDK still reads them all.
func (b *bodyReader) mirror() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for b.err == nil && len(b.buf) < MaxErrBody {
		b.pull()
	}
	b.obs.ErrBody = append([]byte(nil), b.buf[:min(len(b.buf), MaxErrBody)]...)
}

func (b *bodyReader) Read(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for len(b.buf) == 0 && b.err == nil {
		b.pull()
	}
	if len(b.buf) == 0 {
		return 0, b.err
	}
	n := copy(p, b.buf)
	b.buf = b.buf[n:]
	return n, nil
}

func (b *bodyReader) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stop()
	b.buf = nil
	if b.err == nil || b.err == io.EOF {
		b.err = errBodyClosed
	}
	return nil
}

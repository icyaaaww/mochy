package protocol

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

// maxImageRequestBytes bounds the encoded request, including its references.
const maxImageRequestBytes = 24 << 20

// maxImageResponseBytes bounds a reply that may carry inline images
// (24 MiB), so an oversized base64 payload cannot amplify memory.
const maxImageResponseBytes = 24 << 20

// errBodyTooLarge is a reply past its bound: a ProtocolError, so a call
// that is not idempotent ends without a retry.
func errBodyTooLarge(limit int64) error {
	return &app.ProtocolError{
		Class:   domain.FailUnavailable,
		Message: fmt.Sprintf("protocol: response body exceeds %d MiB limit", limit>>20),
	}
}

// readBounded reads r whole, failing once it passes limit bytes.
func readBounded(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errBodyTooLarge(limit)
	}
	return b, nil
}

// readWholeReply replaces raw's body, bounded by its transport, by its bytes read
// in full, so decoding a large reply never refills its buffer from the
// network: encoding/json reads a value again from its start on each refill,
// which a large inline image arriving in small pieces makes quadratic. A
// read error other than the bound comes back after the bytes read, where
// the decoder met it before.
func readWholeReply(raw *http.Response) error {
	b, err := io.ReadAll(raw.Body)
	if cerr := raw.Body.Close(); cerr != nil && err == nil {
		err = cerr
	}
	var pe *app.ProtocolError
	if errors.As(err, &pe) {
		return err
	}
	var rest io.Reader = bytes.NewReader(b)
	if err != nil {
		rest = io.MultiReader(rest, failingReader{err})
	}
	raw.Body = io.NopCloser(rest)
	return nil
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

// boundedClient is hc with every response body bounded to limit bytes; hc
// itself when it has no transport of its own to wrap.
func boundedClient(hc *http.Client, limit int64) *http.Client {
	if hc == nil || hc.Transport == nil {
		return hc
	}
	c := *hc
	c.Transport = &boundedBodyTransport{base: hc.Transport, limit: limit}
	return &c
}

type boundedBodyTransport struct {
	base  http.RoundTripper
	limit int64
}

func (t *boundedBodyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil || resp == nil || resp.Body == nil {
		return resp, err
	}
	resp.Body = &boundedReadCloser{rc: resp.Body, limit: t.limit, remain: t.limit}
	return resp, nil
}

// boundedReadCloser fails a read that takes the body past its limit.
type boundedReadCloser struct {
	rc            io.ReadCloser
	limit, remain int64
}

func (b *boundedReadCloser) Read(p []byte) (int, error) {
	if b.remain < 0 {
		return 0, errBodyTooLarge(b.limit)
	}
	if int64(len(p)) > b.remain+1 {
		p = p[:b.remain+1]
	}
	n, err := b.rc.Read(p)
	b.remain -= int64(n)
	if b.remain < 0 {
		return 0, errBodyTooLarge(b.limit)
	}
	return n, err
}

func (b *boundedReadCloser) Close() error { return b.rc.Close() }

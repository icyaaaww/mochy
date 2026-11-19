package blobtest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"iter"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/blob"
)

// Mem is an in-memory blob.Store that passes this contract suite (the
// suite's own test runs it), so a test needing a blob store uses it instead
// of a hand-written double that may drift from the contract. Its signed URLs
// are served by an httptest server; follow them with Client or PutSigned.
type Mem struct {
	// Now is the clock signed URLs expire by; nil means time.Now. Set it
	// before first use.
	Now func() time.Time

	mu      sync.Mutex
	objs    map[string]memObj
	secret  []byte
	baseURL string
	client  *http.Client
}

type memObj struct {
	info blob.Info
	data []byte
}

var _ blob.Store = (*Mem)(nil)

// NewMem returns an empty store whose signing server stops when tb ends.
func NewMem(tb testing.TB) *Mem {
	tb.Helper()
	m := &Mem{objs: map[string]memObj{}, secret: []byte("test-secret")}
	srv := httptest.NewServer(m)
	tb.Cleanup(srv.Close)
	m.baseURL, m.client = srv.URL, srv.Client()
	return m
}

// Client fetches the store's signed URLs.
func (m *Mem) Client() *http.Client { return m.client }

func (m *Mem) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Mem) Put(ctx context.Context, key string, r io.Reader, o blob.PutOpts) (blob.Info, error) {
	if err := blob.ValidKey(key); err != nil {
		return blob.Info{}, err
	}
	if err := ctx.Err(); err != nil {
		return blob.Info{}, err
	}
	var buf bytes.Buffer
	h := sha256.New()
	// Read one byte past the declared size so an oversized body is caught.
	n, err := io.Copy(io.MultiWriter(&buf, h), io.LimitReader(r, o.Size+1))
	if err != nil {
		return blob.Info{}, fmt.Errorf("mem put %q: %w", key, err)
	}
	if err := ctx.Err(); err != nil {
		return blob.Info{}, err
	}
	if n != o.Size || blob.SHA256(h.Sum(nil)) != o.SHA256 {
		return blob.Info{}, blob.ErrMismatch
	}
	info := blob.Info{Key: key, Size: n, ContentType: o.ContentType, SHA256: o.SHA256}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.objs[key]; ok {
		return blob.Info{}, blob.ErrExists
	}
	m.objs[key] = memObj{info: info, data: buf.Bytes()}
	return info, nil
}

func (m *Mem) lookup(key string) (memObj, error) {
	if err := blob.ValidKey(key); err != nil {
		return memObj{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.objs[key]
	if !ok {
		return memObj{}, blob.ErrNotFound
	}
	return o, nil
}

func (m *Mem) Get(_ context.Context, key string, opts blob.GetOpts) (io.ReadCloser, blob.Info, error) {
	o, err := m.lookup(key)
	if err != nil {
		return nil, blob.Info{}, err
	}
	off, n, err := blob.Span(o.info.Size, opts)
	if err != nil {
		return nil, blob.Info{}, err
	}
	return io.NopCloser(bytes.NewReader(o.data[off : off+n])), o.info, nil
}

func (m *Mem) Stat(_ context.Context, key string) (blob.Info, error) {
	o, err := m.lookup(key)
	return o.info, err
}

func (m *Mem) Delete(_ context.Context, key string) error {
	if err := blob.ValidKey(key); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.objs, key)
	return nil
}

func (m *Mem) List(_ context.Context, prefix string) iter.Seq2[blob.ListEntry, error] {
	m.mu.Lock()
	var entries []blob.ListEntry
	for k, o := range m.objs {
		if strings.HasPrefix(k, prefix) {
			entries = append(entries, blob.ListEntry{Key: k, Size: o.info.Size})
		}
	}
	m.mu.Unlock()
	return func(yield func(blob.ListEntry, error) bool) {
		for _, e := range entries {
			if !yield(e, nil) {
				return
			}
		}
	}
}

func (m *Mem) Capabilities() blob.Caps { return blob.Caps{} }

// PutSigned follows a signed PUT URL from SignedURL as a client would,
// sending body with the signed headers. A refused upload is an error: the
// key already exists (blob.ErrExists), or the body or headers differ from
// what the URL bound, or the URL expired or was altered.
func (m *Mem) PutSigned(sg blob.Signed, body []byte) error {
	req, err := http.NewRequest(http.MethodPut, sg.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	for k, vs := range sg.Headers {
		req.Header[k] = append([]string(nil), vs...)
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	msg, err := io.ReadAll(resp.Body)
	switch {
	case err != nil:
		return fmt.Errorf("signed put: read reply: %w", err)
	case resp.StatusCode == http.StatusCreated:
		return nil
	case resp.StatusCode == http.StatusPreconditionFailed:
		return blob.ErrExists
	}
	return fmt.Errorf("signed put refused: %s: %s", resp.Status, strings.TrimSpace(string(msg)))
}

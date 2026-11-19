package webtest

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
)

// blockedError is what a refusing guard returns.
type blockedError struct{ addr string }

func (e blockedError) Error() string { return "dial " + e.addr + ": blocked by policy" }
func (blockedError) Blocked() bool   { return true }

var errUnknownHost = errors.New("no such host")

// dialer is the recording DialFunc. Fake host names map to httptest
// listeners, so a provider that resolves or proxies on its own instead of
// dialing the name it was given fails to connect or shows up in the record.
type dialer struct {
	mu      sync.Mutex
	hosts   map[string]string // "name:port" -> listener address
	blocked map[string]bool
	dials   []string
	conns   atomic.Int64 // connections accepted by every registered server
}

func newDialer() *dialer {
	return &dialer{hosts: map[string]string{}, blocked: map[string]bool{}}
}

func (d *dialer) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	d.mu.Lock()
	d.dials = append(d.dials, addr)
	real, known := d.hosts[addr]
	blocked := d.blocked[addr]
	d.mu.Unlock()
	if blocked {
		return nil, blockedError{addr}
	}
	if !known {
		return nil, &net.OpError{Op: "dial", Net: network, Err: errUnknownHost}
	}
	var nd net.Dialer
	return nd.DialContext(ctx, network, real)
}

// serve starts h as the fake host name (port 80) and returns its base URL.
func (d *dialer) serve(t *testing.T, name string, h http.Handler) string {
	t.Helper()
	srv := httptest.NewUnstartedServer(h)
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			d.conns.Add(1)
		}
	}
	srv.Start()
	t.Cleanup(srv.Close)
	d.mu.Lock()
	d.hosts[name+":80"] = srv.Listener.Addr().String()
	d.mu.Unlock()
	return "http://" + name
}

func (d *dialer) block(addr string) {
	d.mu.Lock()
	d.blocked[addr] = true
	d.mu.Unlock()
}

func (d *dialer) recorded() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.dials)
}

func (d *dialer) wantDials(t *testing.T, want ...string) {
	t.Helper()
	if got := d.recorded(); !slices.Equal(got, want) {
		t.Errorf("dials = %q, want %q", got, want)
	}
}

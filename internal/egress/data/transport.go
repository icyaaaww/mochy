// Package data is the net/http DirectTransport: one attempt from this
// process, no redirect following, every dialed IP checked against the
// NetPolicy, and the furthest SendPhase reported on failure.
package data

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"syscall"
	"time"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/egress/domain"
)

// readBuf bounds one Body chunk.
const readBuf = 32 << 10

// Transport implements app.DirectTransport. It keeps one connection pool
// per policy, so a connection dialed without the private-network check is
// never reused for a request that requires it. Safe for concurrent use.
type Transport struct {
	open, blocking *http.Transport
}

// New builds the transport. Without private-network blocking it uses the
// environment proxy; with it, it dials directly, because through a proxy
// the dialer would only see the proxy's address (D-egress-app-11).
func New() *Transport { return newTransport(nil) }

// newTransport takes the resolver to dial with; nil is the system one.
func newTransport(res *net.Resolver) *Transport {
	return &Transport{
		open:     newHTTPTransport(domain.NetPolicy{}, http.ProxyFromEnvironment, res),
		blocking: newHTTPTransport(domain.NetPolicy{BlockPrivateNetworks: true}, nil, res),
	}
}

func newHTTPTransport(p domain.NetPolicy, proxy func(*http.Request) (*url.URL, error), res *net.Resolver) *http.Transport {
	d := &net.Dialer{
		Resolver:  res,
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil {
				return err
			}
			return domain.CheckDialAddr(p, ap.Addr())
		},
	}
	return &http.Transport{
		Proxy:                 proxy,
		DialContext:           d.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
}

// CloseIdleConnections closes idle pooled connections of both pools.
func (t *Transport) CloseIdleConnections() {
	t.open.CloseIdleConnections()
	t.blocking.CloseIdleConnections()
}

// Do makes the one attempt. Auth is written into the outgoing header as the
// last step. A 3xx is returned as a Response. On failure the error is the
// raw cause and the phase the furthest one reached.
func (t *Transport) Do(ctx context.Context, r domain.Request, p domain.NetPolicy) (*egress.Response, domain.SendPhase, error) {
	var phase phaseTracker
	ctx = httptrace.WithClientTrace(ctx, phase.trace())
	hr, err := http.NewRequestWithContext(ctx, r.Method, r.URL, bytes.NewReader(r.Body))
	if err != nil {
		return nil, domain.PhaseNotStarted, domain.Refuse(domain.ReasonInvalidRequest, err.Error())
	}
	// Without GetBody net/http cannot replay the request on a reused
	// connection, which would be a second attempt.
	hr.GetBody = nil
	hr.Header = r.Header.Clone()
	if hr.Header == nil {
		hr.Header = http.Header{}
	}
	r.Auth.Apply(hr.Header)

	rt := t.open
	if p.BlockPrivateNetworks {
		rt = t.blocking
	}
	resp, err := rt.RoundTrip(hr)
	if err != nil {
		return nil, phase.load(), err
	}
	return &egress.Response{Status: resp.StatusCode, Header: resp.Header, Body: body(ctx, resp.Body)}, domain.PhaseHeadReceived, nil
}

// body yields resp chunks as they arrive. A read error after a cancel is
// reported as ctx.Err(), so the cause stays visible to errors.Is.
func body(ctx context.Context, rc io.ReadCloser) func(func([]byte, error) bool) {
	return func(yield func([]byte, error) bool) {
		defer rc.Close()
		buf := make([]byte, readBuf)
		for {
			n, err := rc.Read(buf)
			if n > 0 && !yield(bytes.Clone(buf[:n]), nil) {
				return
			}
			if err == io.EOF {
				return
			}
			if err != nil {
				if ctx.Err() != nil {
					err = ctx.Err()
				}
				yield(nil, err)
				return
			}
		}
	}
}

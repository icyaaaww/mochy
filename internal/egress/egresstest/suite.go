// Package egresstest is the contract suite every egress.Sender provider
// must pass. A provider declares its Caps; Caps only choose which cases run.
package egresstest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"sync/atomic"
	"testing"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/testkit/contract"
)

// Caps are what a provider can promise beyond the base contract. A false
// one, and a nil NotReady, must be named in Provider.NotApplicable with the
// reason, by its field name.
type Caps struct {
	// PreciseFailure: failures before a connection exists are reported as
	// Unreachable with MaybeSent=false.
	PreciseFailure bool
	// RawRedirect: a 3xx comes back as a Response instead of Redirected.
	RawRedirect bool
	// ForbiddenHeaders: the location cannot send some headers (Cookie,
	// Host) and refuses them as Blocked.
	ForbiddenHeaders bool
	// PrivateBlock: Provider.Blocking refuses private network addresses.
	PrivateBlock bool
}

// Provider is the system under test.
type Provider struct {
	Caps Caps
	// NotApplicable says why each capability the provider lacks is not
	// one it has (see capabilities).
	NotApplicable contract.NotApplicable
	// New returns a fresh Sender and a Target it is ready for. The Sender
	// must be able to reach loopback test servers.
	New func(t *testing.T) (egress.Sender, egress.Target)
	// NotReady lists the states in which the provider must refuse to send.
	NotReady func(t *testing.T) []NotReadyCase
	// Blocking returns a Sender with private networks blocked; required
	// with Caps.PrivateBlock.
	Blocking func(t *testing.T) (egress.Sender, egress.Target)
}

// NotReadyCase is one not-ready state of a provider.
type NotReadyCase struct {
	Name   string
	Sender egress.Sender
	Target egress.Target
	Reason egress.Reason
}

// capabilities are the names Provider.NotApplicable may use.
var capabilities = []string{"PreciseFailure", "RawRedirect", "ForbiddenHeaders", "PrivateBlock", "NotReady"}

// Run runs the contract; a case for a capability p lacks skips with the
// reason p declares.
func Run(t *testing.T, p Provider) {
	p.NotApplicable.Known(t, capabilities...)
	t.Run("StreamsInOrder", func(t *testing.T) { streamsInOrder(t, p) })
	t.Run("NonSuccessIsResponse", func(t *testing.T) { nonSuccessIsResponse(t, p) })
	t.Run("MaybeSentSound", func(t *testing.T) { maybeSentSound(t, p) })
	t.Run("NotReadyNotSent", func(t *testing.T) { notReadyNotSent(t, p) })
	t.Run("AuthApplied", func(t *testing.T) { authApplied(t, p) })
	t.Run("AuthConflictBlocked", func(t *testing.T) { authConflictBlocked(t, p) })
	t.Run("CancelMidBody", func(t *testing.T) { cancelMidBody(t, p) })
	t.Run("BreakReleases", func(t *testing.T) { breakReleases(t, p) })
	t.Run("ConcurrentIndependent", func(t *testing.T) { concurrentIndependent(t, p) })
	t.Run("NoRedirectFollow", func(t *testing.T) { noRedirectFollow(t, p) })
	t.Run("AttemptNotSentUpstream", func(t *testing.T) { attemptNotSentUpstream(t, p) })
	t.Run("ForbiddenHeaderRejected", func(t *testing.T) {
		p.NotApplicable.Need(t, "ForbiddenHeaders", p.Caps.ForbiddenHeaders)
		forbiddenHeaderRejected(t, p)
	})
	t.Run("BlockPrivateNetworks", func(t *testing.T) {
		p.NotApplicable.Need(t, "PrivateBlock", p.Caps.PrivateBlock)
		blockPrivateNetworks(t, p)
	})
	t.Run("RoundTripper", func(t *testing.T) { roundTripper(t, p) })
}

// upstream is a fake model server that counts accepted connections and
// requests that reached the handler.
type upstream struct {
	*httptest.Server
	accepts atomic.Int64
	hits    atomic.Int64
}

func newUpstream(t *testing.T, h http.HandlerFunc) *upstream {
	t.Helper()
	u := &upstream{}
	u.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.hits.Add(1)
		h(w, r)
	}))
	u.Listener = &countingListener{Listener: u.Listener, n: &u.accepts}
	u.Start()
	t.Cleanup(u.Close)
	return u
}

type countingListener struct {
	net.Listener
	n *atomic.Int64
}

func (l *countingListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		l.n.Add(1)
	}
	return c, err
}

var reqSeq atomic.Int64

// request posts to url, bounded by its origin.
func request(url string) egress.Request {
	return egress.Request{
		ID:     kernel.RequestID(fmt.Sprintf("egresstest-%d", reqSeq.Add(1))),
		Method: http.MethodPost,
		URL:    url,
		Bound:  origin(url),
		Header: http.Header{"Content-Type": {"application/json"}},
		Body:   []byte(`{"model":"egresstest"}`),
	}
}

// origin is url's scheme and host; url itself when it does not parse.
func origin(url string) string {
	u, err := neturl.Parse(url)
	if err != nil || u.Host == "" {
		return url
	}
	return u.Scheme + "://" + u.Host
}

func readAll(resp *egress.Response) ([]byte, error) {
	var b bytes.Buffer
	for chunk, err := range resp.Body {
		if err != nil {
			return b.Bytes(), err
		}
		b.Write(chunk)
	}
	return b.Bytes(), nil
}

func send(t *testing.T, ctx context.Context, s egress.Sender, tg egress.Target, r egress.Request) (*egress.Response, error) {
	t.Helper()
	resp, err := s.Send(ctx, tg, r)
	if (resp == nil) == (err == nil) {
		t.Fatalf("Send returned resp=%v err=%v; want exactly one", resp, err)
	}
	return resp, err
}

// wantError checks err is an *egress.Error of kind and MaybeSent; reason ""
// accepts any reason.
func wantError(t *testing.T, err error, kind egress.Kind, maybeSent bool, reason egress.Reason) {
	t.Helper()
	var e *egress.Error
	if !errors.As(err, &e) {
		t.Fatalf("err = %v (%T), want *egress.Error", err, err)
	}
	if e.Kind != kind || e.MaybeSent != maybeSent || (reason != "" && e.Reason != reason) {
		t.Fatalf("err = %+v, want kind=%s maybeSent=%v reason=%q", e, kind, maybeSent, reason)
	}
}

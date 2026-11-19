package data

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/mochyai/mochy/internal/egress/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

func post(url string) domain.Request {
	return domain.Request{ID: "r1", Method: http.MethodPost, URL: url,
		Header: http.Header{"Content-Type": {"application/json"}}, Body: []byte(`{}`)}
}

func closedAddr(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	return addr
}

func dropping(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	return l.Addr().String()
}

func TestDoReportsFurthestPhase(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "ok")
	}))
	t.Cleanup(ok.Close)
	cases := []struct {
		name    string
		url     string
		wantErr bool
		min     domain.SendPhase
		max     domain.SendPhase
	}{
		{"unresolvable host", "http://httpdirect.invalid/v1", true, domain.PhaseResolving, domain.PhaseResolving},
		{"refused", "http://" + closedAddr(t) + "/v1", true, domain.PhaseConnecting, domain.PhaseConnecting},
		{"dropped after connect", "http://" + dropping(t) + "/v1", true, domain.PhaseConnAcquired, domain.PhaseRequestWritten},
		{"head received", ok.URL, false, domain.PhaseHeadReceived, domain.PhaseHeadReceived},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tr := New()
			t.Cleanup(tr.CloseIdleConnections)
			resp, phase, err := tr.Do(t.Context(), post(c.url), domain.NetPolicy{})
			if (err != nil) != c.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, c.wantErr)
			}
			if phase < c.min || phase > c.max {
				t.Fatalf("phase = %d, want in [%d, %d]", phase, c.min, c.max)
			}
			if resp != nil {
				for range resp.Body {
				}
			}
		})
	}
}

func TestDoBadRequestNotStarted(t *testing.T) {
	r := post("http://example.com/v1")
	r.Method = "BAD METHOD"
	resp, phase, err := New().Do(t.Context(), r, domain.NetPolicy{})
	if resp != nil || phase != domain.PhaseNotStarted {
		t.Fatalf("resp=%v phase=%d, want nil and NotStarted", resp, phase)
	}
	if e, ok := err.(*domain.Error); !ok || e.Kind != domain.KindBlocked || e.MaybeSent {
		t.Fatalf("err = %v, want Blocked, MaybeSent=false", err)
	}
}

// A server that drops a reused keep-alive connection after reading the
// request must see that request once: net/http would otherwise replay a
// request carrying Idempotency-Key, which is a second attempt.
func TestDoNeverReplaysOnReusedConn(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if hits.Add(1) == 1 {
			io.WriteString(w, "first")
			return
		}
		if c, _, err := w.(http.Hijacker).Hijack(); err == nil {
			c.Close()
		}
	}))
	t.Cleanup(srv.Close)
	tr := New()
	t.Cleanup(tr.CloseIdleConnections)
	r := post(srv.URL)
	r.Header.Set("Idempotency-Key", "k1")

	resp, _, err := tr.Do(t.Context(), r, domain.NetPolicy{})
	if err != nil {
		t.Fatalf("first Do: %v", err)
	}
	for range resp.Body {
	}
	_, phase, err := tr.Do(t.Context(), r, domain.NetPolicy{})
	if err == nil {
		t.Fatal("second Do succeeded, want the dropped connection's error")
	}
	if phase < domain.PhaseConnAcquired {
		t.Fatalf("phase = %d, want at least ConnAcquired", phase)
	}
	if n := hits.Load(); n != 2 {
		t.Fatalf("upstream hits = %d, want 2 (no replay)", n)
	}
}

func TestDoAppliesAuthWithoutMutatingRequest(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-Api-Key")
	}))
	t.Cleanup(srv.Close)
	r := post(srv.URL)
	r.Auth = domain.Auth{Header: "x-api-key", Value: kernel.NewSecret("sk-real")}
	resp, _, err := New().Do(t.Context(), r, domain.NetPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	for range resp.Body {
	}
	if got != "sk-real" {
		t.Fatalf("upstream x-api-key = %q, want sk-real", got)
	}
	if v := r.Header.Get("X-Api-Key"); v != "" {
		t.Fatalf("caller's Header gained the credential %q", v)
	}
}

// Through a proxy the dialer sees only the proxy's address, so the
// blocking pool must dial directly (D-egress-app-11).
func TestBlockingPoolHasNoProxy(t *testing.T) {
	tr := New()
	if tr.blocking.Proxy != nil {
		t.Fatal("blocking transport uses a proxy")
	}
	if tr.open.Proxy == nil {
		t.Fatal("open transport ignores the environment proxy")
	}
}

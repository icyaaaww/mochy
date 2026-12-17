package data

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/egress/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/testkit"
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

type stepClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *stepClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.now
	c.now = c.now.Add(10 * time.Millisecond)
	return t
}

func (c *stepClock) NewTimer(time.Duration) kernel.Timer {
	panic("unexpected NewTimer")
}

func TestPhaseTrackerWroteErrorDoesNotAdvanceWrotePhase(t *testing.T) {
	clk := &stepClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	obs := new(egress.Observation)
	pt := newPhaseTracker(clk, obs)
	tr := pt.trace()

	tr.GotConn(httptrace.GotConnInfo{Reused: false})
	tr.WroteRequest(httptrace.WroteRequestInfo{Err: errors.New("broken pipe")})

	if got := pt.load(); got != domain.PhaseConnAcquired {
		t.Fatalf("phase = %d, want PhaseConnAcquired (%d)", got, domain.PhaseConnAcquired)
	}
	timing := obs.Timing()
	if timing.StartAt.IsZero() || timing.ConnAt.IsZero() {
		t.Fatalf("missing start/conn timestamps: %+v", timing)
	}
	if !timing.WroteAt.IsZero() {
		t.Fatalf("timing = %+v, want zero WroteAt on WroteRequest error", timing)
	}
	select {
	case <-obs.Wrote():
		t.Fatal("obs.Wrote() closed despite WroteRequest error")
	default:
	}

	// A subsequent clean WroteRequest advances phase, stamps WroteAt, and closes Wrote().
	tr.WroteRequest(httptrace.WroteRequestInfo{Err: nil})
	if got := pt.load(); got != domain.PhaseRequestWritten {
		t.Fatalf("phase = %d, want PhaseRequestWritten (%d)", got, domain.PhaseRequestWritten)
	}
	timing = obs.Timing()
	if timing.WroteAt.IsZero() || timing.WroteAt.Before(timing.ConnAt) {
		t.Fatalf("timing = %+v, want non-zero WroteAt >= ConnAt", timing)
	}
	select {
	case <-obs.Wrote():
	default:
		t.Fatal("obs.Wrote() not closed after clean WroteRequest")
	}
}

func TestDoRecordsTimingSignalsWroteBeforeHeadAndTracksReuse(t *testing.T) {
	bodyRead := make(chan struct{})
	releaseHead := make(chan struct{})
	var reqCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		if reqCount.Add(1) == 1 {
			close(bodyRead)
			<-releaseHead
		}
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(srv.Close)

	clk := &stepClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	tr := New(WithClock(clk))
	t.Cleanup(tr.CloseIdleConnections)

	obs := new(egress.Observation)
	done := make(chan struct{})
	var (
		gotPhase domain.SendPhase
		gotErr   error
	)
	go func() {
		defer close(done)
		resp, phase, err := tr.Do(egress.WithObservation(t.Context(), obs), post(srv.URL), domain.NetPolicy{})
		gotPhase, gotErr = phase, err
		if resp != nil {
			for range resp.Body {
			}
		}
	}()

	select {
	case <-bodyRead:
	case <-time.After(testkit.Patience):
		t.Fatal("server never received request body")
	}
	// WroteRequest must close obs.Wrote() while the server is still holding the response head.
	select {
	case <-obs.Wrote():
	case <-time.After(testkit.Patience):
		t.Fatal("obs.Wrote() was not closed before response head")
	}
	select {
	case <-done:
		t.Fatal("Do returned before server released response head")
	default:
	}

	close(releaseHead)
	select {
	case <-done:
	case <-time.After(testkit.Patience):
		t.Fatal("Do did not return after response head release")
	}
	if gotErr != nil || gotPhase != domain.PhaseHeadReceived {
		t.Fatalf("first Do: phase=%d err=%v", gotPhase, gotErr)
	}
	gotTiming := obs.Timing()
	if gotTiming.ConnReused || gotTiming.WroteAt.IsZero() || gotTiming.WroteUnobserved {
		t.Fatalf("first request unexpected timing flags: %+v", gotTiming)
	}
	if gotTiming.StartAt.IsZero() || !gotTiming.ConnAt.After(gotTiming.StartAt) ||
		!gotTiming.WroteAt.After(gotTiming.ConnAt) || !gotTiming.HeadAt.After(gotTiming.WroteAt) {
		t.Fatalf("unexpected monotonic timestamps: %+v", gotTiming)
	}

	// Second request on the keep-alive pool records ConnReused=true.
	obs2 := new(egress.Observation)
	resp2, phase2, err2 := tr.Do(egress.WithObservation(t.Context(), obs2), post(srv.URL), domain.NetPolicy{})
	if err2 != nil || phase2 != domain.PhaseHeadReceived {
		t.Fatalf("second Do: phase=%d err=%v", phase2, err2)
	}
	for range resp2.Body {
	}
	if timing2 := obs2.Timing(); !timing2.ConnReused || timing2.WroteAt.IsZero() {
		t.Fatalf("second request expected ConnReused=true non-zero WroteAt, got %+v", timing2)
	}
	select {
	case <-obs2.Wrote():
	default:
		t.Fatal("second request did not close obs.Wrote()")
	}
}

func TestDoEarly413ResponseHeadEndsSendStage(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	serverDone := make(chan struct{})
	t.Cleanup(func() { close(serverDone) })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		br := bufio.NewReader(conn)
		// Read request line and headers only, then send 413 immediately without
		// reading the large request body. Keep the read side open until the client
		// finishes reading the 413 so a premature TCP RST does not race RoundTrip.
		for {
			line, err := br.ReadString('\n')
			if err != nil || line == "\r\n" {
				break
			}
		}
		_, _ = io.WriteString(conn, "HTTP/1.1 413 Request Entity Too Large\r\nContent-Length: 9\r\nConnection: close\r\n\r\ntoo large")
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		<-serverDone
	}()

	clk := &stepClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	tr := New(WithClock(clk))
	t.Cleanup(tr.CloseIdleConnections)

	req := post("http://" + ln.Addr().String() + "/v1/upload")
	req.Body = bytes.Repeat([]byte("a"), 8<<20)

	obs := new(egress.Observation)
	resp, phase, err := tr.Do(egress.WithObservation(t.Context(), obs), req, domain.NetPolicy{})
	timing := obs.Timing()
	if err != nil {
		t.Fatalf("early 413 returned error: %v (phase=%d timing=%+v)", err, phase, timing)
	}
	if resp.Status != http.StatusRequestEntityTooLarge || phase != domain.PhaseHeadReceived {
		t.Fatalf("status=%d phase=%d, want 413 and PhaseHeadReceived", resp.Status, phase)
	}
	var gotBody bytes.Buffer
	for chunk, berr := range resp.Body {
		if berr != nil {
			t.Fatalf("read 413 body: %v", berr)
		}
		gotBody.Write(chunk)
	}
	if gotBody.String() != "too large" {
		t.Fatalf("413 body = %q, want %q", gotBody.String(), "too large")
	}
	if timing.HeadAt.IsZero() || !timing.HeadSeen || timing.WroteUnobserved {
		t.Fatalf("unexpected early 413 head timing: %+v", timing)
	}
	if !timing.WroteAt.IsZero() {
		t.Fatalf("WroteAt = %v, want zero when 413 arrives before body finishes writing", timing.WroteAt)
	}
	select {
	case <-obs.Wrote():
	default:
		t.Fatal("obs.Wrote() was not closed on early 413 response head")
	}
}

func TestDoResetMidBodyDoesNotAdvanceWrotePhase(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		br := bufio.NewReader(conn)
		for {
			line, err := br.ReadString('\n')
			if err != nil || line == "\r\n" {
				break
			}
		}
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.SetLinger(0) // RST immediately while client is writing body
		}
		_ = conn.Close()
	}()

	clk := &stepClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	tr := New(WithClock(clk))
	t.Cleanup(tr.CloseIdleConnections)

	req := post("http://" + ln.Addr().String() + "/v1/upload")
	req.Body = bytes.Repeat([]byte("b"), 8<<20)

	obs := new(egress.Observation)
	resp, phase, err := tr.Do(egress.WithObservation(t.Context(), obs), req, domain.NetPolicy{})
	timing := obs.Timing()
	if err == nil || resp != nil {
		t.Fatalf("expected error on mid-body RST, got resp=%v err=%v", resp, err)
	}
	if phase != domain.PhaseConnAcquired {
		t.Fatalf("phase = %d, want PhaseConnAcquired (%d)", phase, domain.PhaseConnAcquired)
	}
	if !timing.WroteAt.IsZero() || timing.WroteUnobserved {
		t.Fatalf("timing = %+v, want zero WroteAt and false wrote flags on mid-body RST", timing)
	}
	select {
	case <-obs.Wrote():
		t.Fatal("obs.Wrote() closed on mid-body RST")
	default:
	}
}

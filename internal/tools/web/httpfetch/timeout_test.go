package httpfetch

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/tools/web"
)

// A site that accepts and never answers, or answers and then trickles its
// body, ends the Fetch at Config.Timeout as an upstream error (910e189
// firecrawl.go:27 bounded the whole request to 70 s); a caller's own end
// stays a context error.
func TestFetchTimeout(t *testing.T) {
	silent := func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	trickle := func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		for {
			if _, err := w.Write([]byte("x")); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	for _, tc := range []struct {
		name string
		h    http.HandlerFunc
	}{{"no response", silent}, {"trickled body", trickle}} {
		t.Run(tc.name, func(t *testing.T) {
			f := timedFetcher(t, 300*time.Millisecond, tc.h)
			start := time.Now()
			_, err := f.Fetch(t.Context(), web.FetchRequest{URL: "http://site.test/", MaxBytes: 1 << 20})
			wantKind(t, err, web.KindUpstream)
			if d := time.Since(start); d > 5*time.Second {
				t.Fatalf("Fetch took %v", d)
			}
		})
	}
	f := timedFetcher(t, time.Minute, silent)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := f.Fetch(ctx, web.FetchRequest{URL: "http://site.test/", MaxBytes: 1}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the caller's deadline", err)
	}
}

func timedFetcher(t *testing.T, timeout time.Duration, h http.HandlerFunc) *Fetcher {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	addr := srv.Listener.Addr().String()
	f, err := New(Config{Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}, Timeout: timeout})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.client.CloseIdleConnections)
	return f
}

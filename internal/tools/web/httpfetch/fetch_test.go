package httpfetch

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/tools/web"
	"github.com/mochyai/mochy/internal/tools/web/webtest"
)

func TestContract(t *testing.T) {
	webtest.RunFetcher(t, func(t *testing.T, dial web.DialFunc) web.Fetcher {
		f, err := New(Config{Dial: dial, MaxRedirects: 5, UserAgent: "mochy-test"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(f.client.CloseIdleConnections)
		return f
	})
}

func TestNewRejectsBadConfig(t *testing.T) {
	dial := (&net.Dialer{}).DialContext
	for _, tc := range []struct {
		cfg  Config
		want error
	}{
		{Config{}, ErrNoDial},
		{Config{Dial: dial, MaxRedirects: -1}, ErrNegativeRedirects},
	} {
		if _, err := New(tc.cfg); !errors.Is(err, tc.want) {
			t.Errorf("New(%+v) err = %v, want %v", tc.cfg, err, tc.want)
		}
	}
}

// serveAt starts h and returns a fetcher whose dial sends every address to
// it, and the requests h received.
func serveAt(t *testing.T, maxRedirects int, h http.HandlerFunc) (*Fetcher, *[]*http.Request) {
	t.Helper()
	var reqs []*http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs = append(reqs, r)
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	addr := srv.Listener.Addr().String()
	f, err := New(Config{Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}, MaxRedirects: maxRedirects, UserAgent: "mochy-test/1"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.client.CloseIdleConnections)
	return f, &reqs
}

func wantKind(t *testing.T, err error, want web.ErrorKind) {
	t.Helper()
	var we *web.Error
	if !errors.As(err, &we) || we.Kind != want {
		t.Fatalf("err = %v, want *web.Error kind %v", err, want)
	}
}

func TestFetchRejectsInvalidRequests(t *testing.T) {
	f, reqs := serveAt(t, 3, func(w http.ResponseWriter, r *http.Request) {})
	for _, r := range []web.FetchRequest{
		{URL: "http://user:pw@site.test/", MaxBytes: 10},
		{URL: "http:///no-host", MaxBytes: 10},
		{URL: "http://site.test/%zz", MaxBytes: 10},
		{URL: "http://site.test/", MaxBytes: 0},
		{URL: "http://site.test/", MaxBytes: -1},
	} {
		_, err := f.Fetch(t.Context(), r)
		wantKind(t, err, web.KindInvalid)
	}
	if len(*reqs) != 0 {
		t.Errorf("upstream got %d requests, want 0", len(*reqs))
	}
}

func TestFetchUpstreamFailures(t *testing.T) {
	cases := []struct {
		name         string
		maxRedirects int
		h            http.HandlerFunc
	}{
		{"redirect to file scheme", 3, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "file:///etc/passwd", http.StatusFound)
		}},
		{"MaxRedirects 0 refuses the first redirect", 0, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/next", http.StatusFound)
		}},
		{"connection closed without a response", 3, func(w http.ResponseWriter, r *http.Request) {
			c, _, _ := w.(http.Hijacker).Hijack()
			c.Close()
		}},
		{"body cut short", 3, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "100")
			w.Write([]byte("short"))
			c, _, _ := w.(http.Hijacker).Hijack()
			c.Close()
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, _ := serveAt(t, tc.maxRedirects, tc.h)
			_, err := f.Fetch(t.Context(), web.FetchRequest{URL: "http://site.test/", MaxBytes: 1 << 20})
			wantKind(t, err, web.KindUpstream)
		})
	}
}

func TestFetchSendsOnlyUserAgentAndDropsRedirectCredentials(t *testing.T) {
	f, reqs := serveAt(t, 3, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "http://user:pw@site.test/end", http.StatusFound)
		}
	})
	resp, err := f.Fetch(t.Context(), web.FetchRequest{URL: "http://site.test/start", MaxBytes: 10})
	if err != nil {
		t.Fatal(err)
	}
	if resp.FinalURL != "http://site.test/end" {
		t.Errorf("FinalURL = %q, want http://site.test/end", resp.FinalURL)
	}
	if len(*reqs) != 2 {
		t.Fatalf("upstream got %d requests, want 2", len(*reqs))
	}
	for _, r := range *reqs {
		if got := r.Header.Get("User-Agent"); got != "mochy-test/1" {
			t.Errorf("%s User-Agent = %q, want mochy-test/1", r.URL.Path, got)
		}
		for name := range r.Header {
			if !strings.EqualFold(name, "User-Agent") && !strings.EqualFold(name, "Accept-Encoding") &&
				!strings.EqualFold(name, "Referer") {
				t.Errorf("%s carries header %s", r.URL.Path, name)
			}
		}
	}
}

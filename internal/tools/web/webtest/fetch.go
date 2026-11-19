package webtest

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/mochyai/mochy/internal/tools/web"
)

// NewFetcher builds the provider under test with dial as its only way out.
// The provider must follow at least 3 redirects.
type NewFetcher func(t *testing.T, dial web.DialFunc) web.Fetcher

// RunFetcher runs the fetch contract cases against a provider. It must not
// run in parallel with other tests: Fetch_IgnoresEnvProxy sets the proxy
// environment variables.
func RunFetcher(t *testing.T, newFetcher NewFetcher) {
	cases := []struct {
		name string
		run  func(*testing.T, *dialer, web.Fetcher)
	}{
		// First, so no earlier call in the process has cached the proxy
		// environment before the sentinel is set (net/http reads it once).
		{"Fetch_IgnoresEnvProxy", fetchIgnoresEnvProxy},
		{"Fetch_OK", fetchOK},
		{"Fetch_Non2xxIsResponse", fetchNon2xx},
		{"Fetch_Truncate", fetchTruncate},
		{"Fetch_BadScheme", fetchBadScheme},
		{"Fetch_AllDialsInjected", fetchAllDialsInjected},
		{"Fetch_BlockedFirstHopAndRedirect", fetchBlocked},
		{"Fetch_Unreachable", fetchUnreachable},
		{"Fetch_RedirectCap", fetchRedirectCap},
		{"Cancel_Prompt", fetchCancelPrompt},
		{"Concurrent_Race", fetchConcurrent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := newDialer()
			tc.run(t, d, newFetcher(t, d.Dial))
		})
	}
}

func fetch(t *testing.T, f web.Fetcher, url string, maxBytes int64) web.FetchResponse {
	t.Helper()
	resp, err := f.Fetch(t.Context(), web.FetchRequest{URL: url, MaxBytes: maxBytes})
	if err != nil {
		t.Fatalf("Fetch(%s): %v", url, err)
	}
	return resp
}

func text(s string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(s))
	}
}

func fetchIgnoresEnvProxy(t *testing.T, d *dialer, f web.Fetcher) {
	proxy := d.serve(t, "proxy.web.test", text("via proxy"))
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		t.Setenv(k, proxy)
	}
	for _, k := range []string{"NO_PROXY", "no_proxy"} {
		t.Setenv(k, "")
	}
	base := d.serve(t, "origin.web.test", text("direct"))
	resp := fetch(t, f, base+"/page", 1<<20)
	if string(resp.Body) != "direct" {
		t.Errorf("body = %q, want %q", resp.Body, "direct")
	}
	d.wantDials(t, "origin.web.test:80")
}

func fetchOK(t *testing.T, d *dialer, f web.Fetcher) {
	const body = "<html><body>héllo</body></html>"
	base := d.serve(t, "origin.web.test", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		for _, h := range []string{"Cookie", "Authorization", "Proxy-Authorization"} {
			if v := r.Header.Get(h); v != "" {
				t.Errorf("request carries %s: %q", h, v)
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(body))
	}))
	url := base + "/a/b?x=1"
	resp := fetch(t, f, url, 1<<20)
	want := web.FetchResponse{FinalURL: url, Status: 200,
		ContentType: "text/html; charset=utf-8", Body: []byte(body)}
	if !equalResponse(resp, want) {
		t.Errorf("resp = %+v, want %+v", resp, want)
	}
}

func equalResponse(a, b web.FetchResponse) bool {
	return a.FinalURL == b.FinalURL && a.Status == b.Status &&
		a.ContentType == b.ContentType && bytes.Equal(a.Body, b.Body) &&
		a.Truncated == b.Truncated
}

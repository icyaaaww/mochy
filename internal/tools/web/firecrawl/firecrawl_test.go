package firecrawl

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tools/web"
	"github.com/mochyai/mochy/internal/tools/web/webtest"
)

func newBackend(t *testing.T, base string) *Backend {
	t.Helper()
	s, err := New(Config{APIKey: kernel.NewSecret("fc-key"), BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.client.CloseIdleConnections)
	return s
}

// fixture writes Firecrawl v2 search responses.
type fixture struct{}

func (fixture) EncodeHits(hits []web.SearchHit) (int, string, []byte) {
	var r searchResponse
	r.Success = true
	for _, h := range hits {
		r.Data.Web = append(r.Data.Web, struct {
			URL         string `json:"url"`
			Title       string `json:"title"`
			Description string `json:"description"`
		}{h.URL, h.Title, h.Snippet})
	}
	b, _ := json.Marshal(r)
	return http.StatusOK, "application/json", b
}

func (fixture) Malformed() (int, string, []byte) {
	return http.StatusOK, "application/json", []byte(`{"success":true,"data":{"web":[{"url":`)
}

func (fixture) ServerError() (int, string, []byte) {
	return http.StatusBadGateway, "application/json", []byte(`{"success":false,"error":"upstream"}`)
}

func TestContract(t *testing.T) {
	webtest.RunSearcher(t, func(t *testing.T, base string) web.Searcher { return newBackend(t, base) }, fixture{})
}

// The request carries the query, the limit and the domain filters as
// Firecrawl names them, with the key as a bearer token (old firecrawl.go
// Search and do).
func TestSearchRequest(t *testing.T) {
	for _, tc := range []struct {
		name string
		q    web.SearchQuery
		want string
	}{
		{"allowed", web.SearchQuery{Text: "go", Limit: 10, AllowedDomains: []string{"go.dev"}},
			`{"query":"go","limit":10,"includeDomains":["go.dev"]}`},
		{"blocked", web.SearchQuery{Text: "go", Limit: 10, BlockedDomains: []string{"a.com", "b.com"}},
			`{"query":"go","limit":10,"excludeDomains":["a.com","b.com"]}`},
		{"no filter", web.SearchQuery{Text: "go", Limit: 3}, `{"query":"go","limit":3}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/v2/search" ||
					r.Header.Get("Authorization") != "Bearer fc-key" || r.Header.Get("Content-Type") != "application/json" {
					t.Errorf("%s %s auth %q type %q", r.Method, r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Content-Type"))
				}
				b, _ := io.ReadAll(r.Body)
				got = string(b)
				_, _ = w.Write([]byte(`{"success":true,"data":{"web":[]}}`))
			}))
			defer srv.Close()
			hits, err := newBackend(t, srv.URL+"/v2/").Search(t.Context(), tc.q)
			if err != nil || hits == nil || len(hits) != 0 {
				t.Fatalf("hits %v err %v, want an empty, non-nil list", hits, err)
			}
			if got != tc.want {
				t.Errorf("body %s, want %s", got, tc.want)
			}
		})
	}
}

// A response Firecrawl marks unsuccessful is an upstream failure naming its
// error; an HTTP failure keeps its status and body; a body past 10MB is
// not decoded.
func TestSearchFailures(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
		status           int
	}{
		{"unsuccessful", `{"success":false,"error":"quota"}`, "firecrawl search failed: quota", 200},
		{"unsuccessful without error", `{"success":false}`, "firecrawl search failed: unknown error", 200},
		{"http status", `{"error":"bad key"}`, `firecrawl returned HTTP 401: {"error":"bad key"}`, 401},
		{"too large", `{"success":true,"data":{"web":[{"title":"` + strings.Repeat("x", maxResponseBytes) + `"}]}}`,
			"decode response", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			_, err := newBackend(t, srv.URL).Search(t.Context(), web.SearchQuery{Text: "q", Limit: 10})
			var we *web.Error
			if !errors.As(err, &we) || we.Kind != web.KindUpstream || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err %v, want an upstream error with %q", err, tc.want)
			}
		})
	}
}

func TestNew(t *testing.T) {
	if _, err := New(Config{}); !errors.Is(err, ErrNoAPIKey) {
		t.Fatalf("err %v, want ErrNoAPIKey", err)
	}
	s := newBackend(t, "")
	if s.base != DefaultBaseURL || s.client.Timeout != httpTimeout || httpTimeout.Seconds() != 70 {
		t.Fatalf("base %q timeout %v", s.base, s.client.Timeout)
	}
	tr := s.client.Transport.(*http.Transport)
	if reflect.ValueOf(tr.Proxy).Pointer() != reflect.ValueOf(http.ProxyFromEnvironment).Pointer() {
		t.Error("the configured endpoint is not reached through the proxy environment")
	}
}

// scrapeServer answers /scrape with body and keeps the request body.
func scrapeServer(t *testing.T, status int, body string, got *string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/scrape" || r.Header.Get("Authorization") != "Bearer fc-key" {
			t.Errorf("%s %s auth %q", r.Method, r.URL.Path, r.Header.Get("Authorization"))
		}
		b, _ := io.ReadAll(r.Body)
		if got != nil {
			*got = string(b)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Port of firecrawl_e2e_test.go TestFirecrawlFetchE2E against a fake: a
// fetch scrapes the main content as markdown and reports the page's
// title, status, source URL and favicon (old firecrawl.go Fetch).
func TestFetch(t *testing.T) {
	var req string
	srv := scrapeServer(t, 200, `{"success":true,"data":{"markdown":"# Example Domain\n\nThis domain is for use in examples.",`+
		`"metadata":{"title":"Example Domain","sourceURL":"https://example.com/","statusCode":200,"favicon":"https://example.com/f.ico"}}}`, &req)
	got, err := newBackend(t, srv.URL).Fetch(t.Context(), web.FetchRequest{URL: "https://example.com", MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if req != `{"url":"https://example.com","formats":[{"type":"markdown"}],"onlyMainContent":true}` {
		t.Errorf("request %s", req)
	}
	want := web.FetchResponse{FinalURL: "https://example.com/", Status: 200, ContentType: "text/markdown",
		Body: []byte("# Example Domain\n\nThis domain is for use in examples."), Title: "Example Domain", Favicon: "https://example.com/f.ico"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

// A page Firecrawl answered with an error status is a response; without a
// source URL or status the request's URL and 200 stand in; markdown past
// MaxBytes is cut and marked.
func TestFetchResponseEdges(t *testing.T) {
	srv := scrapeServer(t, 200, `{"success":true,"data":{"markdown":"gone","metadata":{"statusCode":404}}}`, nil)
	got, err := newBackend(t, srv.URL).Fetch(t.Context(), web.FetchRequest{URL: "https://e.x/a", MaxBytes: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != 404 || got.FinalURL != "https://e.x/a" || string(got.Body) != "go" || !got.Truncated {
		t.Fatalf("%+v", got)
	}
	srv = scrapeServer(t, 200, `{"success":true,"data":{"markdown":"ok","metadata":{}}}`, nil)
	if got, err := newBackend(t, srv.URL).Fetch(t.Context(), web.FetchRequest{URL: "https://e.x/b", MaxBytes: 2}); err != nil ||
		got.Status != 200 || got.Truncated {
		t.Fatalf("%+v %v", got, err)
	}
}

// An unsuccessful scrape, a page error in its metadata, an HTTP failure or
// a body that does not decode is an upstream error naming it; a bad
// request sends nothing.
func TestFetchFailures(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
		status           int
	}{
		{"unsuccessful", `{"success":false,"error":"blocked site"}`, "firecrawl scrape failed: blocked site", 200},
		{"page error", `{"success":true,"data":{"metadata":{"error":"timeout"}}}`, "firecrawl scrape error for https://e.x/: timeout", 200},
		{"http status", `{"error":"payment required"}`, `firecrawl returned HTTP 402: {"error":"payment required"}`, 402},
		{"malformed", `{"success":true,"data":`, "decode response", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := scrapeServer(t, tc.status, tc.body, nil)
			_, err := newBackend(t, srv.URL).Fetch(t.Context(), web.FetchRequest{URL: "https://e.x/", MaxBytes: 1 << 20})
			var we *web.Error
			if !errors.As(err, &we) || we.Kind != web.KindUpstream || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err %v, want an upstream error with %q", err, tc.want)
			}
		})
	}
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	defer srv.Close()
	b := newBackend(t, srv.URL)
	for _, r := range []web.FetchRequest{{URL: "ftp://e.x/", MaxBytes: 1}, {URL: "https://e.x/", MaxBytes: 0}} {
		var we *web.Error
		if _, err := b.Fetch(t.Context(), r); !errors.As(err, &we) || we.Kind != web.KindInvalid {
			t.Fatalf("%+v: err %v", r, err)
		}
	}
	if calls != 0 {
		t.Fatalf("%d requests for invalid fetches", calls)
	}
}

// A cancelled fetch returns the bare context error promptly.
func TestFetchCancel(t *testing.T) {
	received := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		received <- struct{}{}
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := newBackend(t, srv.URL).Fetch(ctx, web.FetchRequest{URL: "https://e.x/", MaxBytes: 1})
		done <- err
	}()
	<-received
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no return after cancel")
	}
}

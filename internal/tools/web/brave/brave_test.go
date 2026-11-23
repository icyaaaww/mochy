package brave

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tools/web"
	"github.com/mochyai/mochy/internal/tools/web/hosted"
	"github.com/mochyai/mochy/internal/tools/web/webtest"
)

func newBackend(t *testing.T, base string) *Backend {
	t.Helper()
	s, err := New(Config{APIKey: kernel.NewSecret("br-key"), BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.client.CloseIdleConnections)
	return s
}

type result = struct {
	Title       string `json:"title"`
	URL         string `json:"url"`
	Description string `json:"description"`
}

func encode(results ...result) []byte {
	var r searchResponse
	r.Web.Results = results
	b, _ := json.Marshal(r)
	return b
}

// fixture writes web search responses.
type fixture struct{}

func (fixture) EncodeHits(hits []web.SearchHit) (int, string, []byte) {
	results := make([]result, 0, len(hits))
	for _, h := range hits {
		results = append(results, result{h.Title, h.URL, h.Snippet})
	}
	return http.StatusOK, "application/json", encode(results...)
}

func (fixture) Malformed() (int, string, []byte) {
	return http.StatusOK, "application/json", []byte(`{"web":{"results":[{"url":`)
}

func (fixture) ServerError() (int, string, []byte) {
	return http.StatusBadGateway, "application/json", []byte(`{"type":"ErrorResponse"}`)
}

func TestContract(t *testing.T) {
	webtest.RunSearcher(t, func(t *testing.T, base string) web.Searcher { return newBackend(t, base) }, fixture{})
}

// The request is a GET with the key in its header, the limit capped at
// 20, and the domain filters written into the query as site: operators.
func TestSearchRequest(t *testing.T) {
	for _, tc := range []struct {
		name, q, count string
		query          web.SearchQuery
	}{
		{"allowed single", "go site:go.dev", "10",
			web.SearchQuery{Text: "go", Limit: 10, AllowedDomains: []string{"go.dev"}}},
		{"allowed multiple", "go (site:go.dev OR site:pkg.go.dev)", "10",
			web.SearchQuery{Text: "go", Limit: 10, AllowedDomains: []string{"go.dev", "pkg.go.dev"}}},
		{"blocked", "go -site:a.com -site:b.com", "10",
			web.SearchQuery{Text: "go", Limit: 10, BlockedDomains: []string{"a.com", "b.com"}}},
		{"capped", "go", "20", web.SearchQuery{Text: "go", Limit: 50}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/res/v1/web/search" ||
					r.Header.Get("X-Subscription-Token") != "br-key" || r.Header.Get("Accept") != "application/json" {
					t.Errorf("%s %s token %q accept %q", r.Method, r.URL.Path, r.Header.Get("X-Subscription-Token"), r.Header.Get("Accept"))
				}
				if got := r.URL.Query(); len(got) != 2 || got.Get("q") != tc.q || got.Get("count") != tc.count {
					t.Errorf("params %v, want q=%q count=%s", got, tc.q, tc.count)
				}
				_, _ = w.Write([]byte(`{"web":{"results":[]}}`))
			}))
			defer srv.Close()
			hits, err := newBackend(t, srv.URL+"/res/v1/").Search(t.Context(), tc.query)
			if err != nil || hits == nil || len(hits) != 0 {
				t.Fatalf("hits %v err %v, want an empty, non-nil list", hits, err)
			}
		})
	}
}

// Hits outside the domain filters are dropped on the way out, a host
// matching a domain or any subdomain of it, and the limit counts the hits
// kept. Markup and entities in a description are removed.
func TestSearchFiltersHits(t *testing.T) {
	body := encode(
		result{"A", "https://other.com/a", "x"},
		result{"B", "https://go.dev/b", "the <strong>Go</strong> &amp; more"},
		result{"C", "https://Blog.GO.dev/c", ""},
		result{"D", "https://notgo.dev/d", ""},
		result{"E", "https://go.dev/e", ""},
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	defer srv.Close()
	s := newBackend(t, srv.URL)
	for _, tc := range []struct {
		name string
		q    web.SearchQuery
		want []string
	}{
		{"allowed", web.SearchQuery{Text: "go", Limit: 2, AllowedDomains: []string{"go.dev"}}, []string{"B", "C"}},
		{"blocked", web.SearchQuery{Text: "go", Limit: 10, BlockedDomains: []string{"go.dev"}}, []string{"A", "D"}},
		{"none", web.SearchQuery{Text: "go", Limit: 10}, []string{"A", "B", "C", "D", "E"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hits, err := s.Search(t.Context(), tc.q)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, h := range hits {
				got = append(got, h.Title)
				if h.Title == "B" && h.Snippet != "the Go & more" {
					t.Errorf("snippet %q", h.Snippet)
				}
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("hits %v, want %v", got, tc.want)
			}
		})
	}
}

// An HTTP failure keeps its status and body; a body past 10MB is not
// decoded.
func TestSearchFailures(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
		status           int
	}{
		{"http status", `{"error":"bad key"}`, `brave returned HTTP 401: {"error":"bad key"}`, 401},
		{"rate limited", `{"error":"limit"}`, `brave returned HTTP 429`, 429},
		{"too large", `{"web":{"results":[{"title":"` + strings.Repeat("x", hosted.MaxResponseBytes) + `"}]}}`, "decode response", 200},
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
	if s.base != DefaultBaseURL || s.client.Timeout != httpTimeout {
		t.Fatalf("base %q timeout %v", s.base, s.client.Timeout)
	}
	tr := s.client.Transport.(*http.Transport)
	if reflect.ValueOf(tr.Proxy).Pointer() != reflect.ValueOf(http.ProxyFromEnvironment).Pointer() {
		t.Error("the configured endpoint is not reached through the proxy environment")
	}
	if newBackend(t, "").client.Transport != s.client.Transport {
		t.Error("backends built per call do not share one connection pool")
	}
}

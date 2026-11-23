package exa

import (
	"encoding/json"
	"errors"
	"io"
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
	s, err := New(Config{APIKey: kernel.NewSecret("exa-key"), BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.client.CloseIdleConnections)
	return s
}

type result = struct {
	Title      string   `json:"title"`
	URL        string   `json:"url"`
	Highlights []string `json:"highlights"`
}

func encode(results ...result) []byte {
	b, _ := json.Marshal(searchResponse{Results: results})
	return b
}

// fixture writes search responses, each snippet as one highlight.
type fixture struct{}

func (fixture) EncodeHits(hits []web.SearchHit) (int, string, []byte) {
	results := make([]result, 0, len(hits))
	for _, h := range hits {
		results = append(results, result{h.Title, h.URL, []string{h.Snippet}})
	}
	return http.StatusOK, "application/json", encode(results...)
}

func (fixture) Malformed() (int, string, []byte) {
	return http.StatusOK, "application/json", []byte(`{"results":[{"url":`)
}

func (fixture) ServerError() (int, string, []byte) {
	return http.StatusInternalServerError, "application/json", []byte(`{"error":"internal"}`)
}

func TestContract(t *testing.T) {
	webtest.RunSearcher(t, func(t *testing.T, base string) web.Searcher { return newBackend(t, base) }, fixture{})
}

// The request carries the query, the limit and the domain filters, asks
// for highlights, and has the key in its header.
func TestSearchRequest(t *testing.T) {
	for _, tc := range []struct {
		name string
		q    web.SearchQuery
		want string
	}{
		{"allowed", web.SearchQuery{Text: "go", Limit: 10, AllowedDomains: []string{"go.dev"}},
			`{"query":"go","numResults":10,"includeDomains":["go.dev"],"contents":{"highlights":true}}`},
		{"blocked", web.SearchQuery{Text: "go", Limit: 10, BlockedDomains: []string{"a.com", "b.com"}},
			`{"query":"go","numResults":10,"excludeDomains":["a.com","b.com"],"contents":{"highlights":true}}`},
		{"no filter", web.SearchQuery{Text: "go", Limit: 3}, `{"query":"go","numResults":3,"contents":{"highlights":true}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/search" ||
					r.Header.Get("x-api-key") != "exa-key" || r.Header.Get("Content-Type") != "application/json" {
					t.Errorf("%s %s key %q type %q", r.Method, r.URL.Path, r.Header.Get("x-api-key"), r.Header.Get("Content-Type"))
				}
				b, _ := io.ReadAll(r.Body)
				got = string(b)
				_, _ = w.Write([]byte(`{"results":[]}`))
			}))
			defer srv.Close()
			hits, err := newBackend(t, srv.URL+"/").Search(t.Context(), tc.q)
			if err != nil || hits == nil || len(hits) != 0 {
				t.Fatalf("hits %v err %v, want an empty, non-nil list", hits, err)
			}
			if got != tc.want {
				t.Errorf("body %s, want %s", got, tc.want)
			}
		})
	}
}

// A result's highlights are joined into its snippet; without any the
// snippet is empty.
func TestSearchSnippet(t *testing.T) {
	body := encode(result{"A", "https://a.com/", []string{"one", "two"}}, result{"B", "https://b.com/", nil})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	defer srv.Close()
	hits, err := newBackend(t, srv.URL).Search(t.Context(), web.SearchQuery{Text: "q", Limit: 10})
	want := []web.SearchHit{{Title: "A", URL: "https://a.com/", Snippet: "one … two"}, {Title: "B", URL: "https://b.com/"}}
	if err != nil || !reflect.DeepEqual(hits, want) {
		t.Fatalf("hits %+v err %v, want %+v", hits, err, want)
	}
}

// An HTTP failure keeps its status and body; a body past 10MB is not
// decoded.
func TestSearchFailures(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
		status           int
	}{
		{"http status", `{"error":"bad key"}`, `exa returned HTTP 401: {"error":"bad key"}`, 401},
		{"too large", `{"results":[{"title":"` + strings.Repeat("x", hosted.MaxResponseBytes) + `"}]}`, "decode response", 200},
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

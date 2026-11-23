package deepseek

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tools/web"
	"github.com/mochyai/mochy/internal/tools/web/hosted"
	"github.com/mochyai/mochy/internal/tools/web/webtest"
)

func newBackend(t *testing.T, base string) *Backend {
	t.Helper()
	s, err := New(Config{APIKey: kernel.NewSecret("ds-key"), BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.client.CloseIdleConnections)
	return s
}

type result = struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
	Summary string `json:"summary"`
}

func encode(results ...result) []byte {
	var r searchResponse
	r.Results = results
	b, _ := json.Marshal(r)
	return b
}

type fixture struct{}

func (fixture) EncodeHits(hits []web.SearchHit) (int, string, []byte) {
	results := make([]result, 0, len(hits))
	for _, h := range hits {
		results = append(results, result{Title: h.Title, URL: h.URL, Summary: h.Snippet})
	}
	return http.StatusOK, "application/json", encode(results...)
}

func (fixture) Malformed() (int, string, []byte) {
	return http.StatusOK, "application/json", []byte(`{"results":[{"url":`)
}

func (fixture) ServerError() (int, string, []byte) {
	return http.StatusInternalServerError, "application/json", []byte(`{"error":{"message":"internal","type":"server_error"}}`)
}

func TestContract(t *testing.T) {
	webtest.RunSearcher(t, func(t *testing.T, base string) web.Searcher { return newBackend(t, base) }, fixture{})
}

// The request is a POST with the key as a bearer token, count capped at 50,
// and domain filters written as site:/-site: operators while within 128 runes.
func TestSearchRequest(t *testing.T) {
	exactLimit := strings.Repeat("搜", maxQueryRunes)
	nearLimit := strings.Repeat("q", 118)
	for _, tc := range []struct {
		name string
		q    web.SearchQuery
		want string
	}{
		{"allowed single", web.SearchQuery{Text: "go", Limit: 10, AllowedDomains: []string{"go.dev"}},
			`{"query":"go site:go.dev","count":10}`},
		{"allowed multiple", web.SearchQuery{Text: "go", Limit: 10, AllowedDomains: []string{"go.dev", "pkg.go.dev"}},
			`{"query":"go site:go.dev OR site:pkg.go.dev","count":10}`},
		{"blocked", web.SearchQuery{Text: "go", Limit: 10, BlockedDomains: []string{"a.com", "b.com"}},
			`{"query":"go -site:a.com -site:b.com","count":10}`},
		{"capped count", web.SearchQuery{Text: "go", Limit: 100},
			`{"query":"go","count":50}`},
		{"exact 128 runes omits site hint", web.SearchQuery{Text: "  " + exactLimit + "  ", Limit: 5, AllowedDomains: []string{"go.dev"}},
			`{"query":"` + exactLimit + `","count":5}`},
		{"oversize allowed group omitted whole", web.SearchQuery{Text: nearLimit, Limit: 5, AllowedDomains: []string{"github.com", "example.com"}},
			`{"query":"` + nearLimit + `","count":5}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/v1/tools/search" ||
					r.Header.Get("Authorization") != "Bearer ds-key" || r.Header.Get("Content-Type") != "application/json" {
					t.Errorf("%s %s auth %q type %q", r.Method, r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Content-Type"))
				}
				b, _ := io.ReadAll(r.Body)
				got = string(b)
				var sent searchRequest
				if err := json.Unmarshal(b, &sent); err != nil {
					t.Errorf("unmarshal body: %v", err)
				} else if n := utf8.RuneCountInString(sent.Query); n == 0 || n > maxQueryRunes {
					t.Errorf("query rune count = %d, want 1..%d", n, maxQueryRunes)
				}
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

// Whitespace-only queries and queries over 128 Unicode characters fail locally
// as KindInvalid without hitting the wire.
func TestSearchRejectsInvalidQuery(t *testing.T) {
	b := newBackend(t, "http://127.0.0.1:1")
	for _, tc := range []struct {
		name, text, want string
	}{
		{"whitespace", " \t\n ", "empty query"},
		{"over 128 runes", strings.Repeat("搜", maxQueryRunes+1), "exceeds 128 characters"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hits, err := b.Search(t.Context(), web.SearchQuery{Text: tc.text, Limit: 5})
			var we *web.Error
			if hits != nil || !errors.As(err, &we) || we.Kind != web.KindInvalid || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("hits=%v err=%v, want nil and KindInvalid containing %q", hits, err, tc.want)
			}
		})
	}
}

// Hits outside the domain filters are dropped on the way out (subdomains
// matched), Limit counts kept hits, and Summary wins over Snippet with fallback.
func TestSearchFiltersHitsAndMapsSummary(t *testing.T) {
	body := encode(
		result{Title: "A", URL: "https://other.com/a", Snippet: "short a"},
		result{Title: "B", URL: "https://go.dev/b", Snippet: "short b", Summary: "long model summary b"},
		result{Title: "C", URL: "https://Blog.GO.dev/c", Snippet: "only snippet c"},
		result{Title: "D", URL: "https://notgo.dev/d", Summary: "d"},
		result{Title: "E", URL: "https://go.dev/e", Summary: "e"},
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
			var titles []string
			for _, h := range hits {
				titles = append(titles, h.Title)
			}
			if !reflect.DeepEqual(titles, tc.want) {
				t.Fatalf("titles %v, want %v", titles, tc.want)
			}
			if tc.name == "allowed" {
				if hits[0].Snippet != "long model summary b" || hits[1].Snippet != "only snippet c" {
					t.Fatalf("snippets = %q, %q", hits[0].Snippet, hits[1].Snippet)
				}
			}
		})
	}
}

// An HTTP failure, missing/null results array, or body past 10MB is KindUpstream.
func TestSearchFailures(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
		status           int
	}{
		{"http status", `{"error":{"message":"Invalid API key","type":"authentication_error"}}`,
			`deepseek returned HTTP 401: {"error":{"message":"Invalid API key","type":"authentication_error"}}`, 401},
		{"missing results", `{}`, "missing results array", 200},
		{"null results", `{"results":null}`, "missing results array", 200},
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
		t.Fatalf("no key: err %v", err)
	}
	s, err := New(Config{APIKey: kernel.NewSecret("k")})
	if err != nil || s.base != DefaultBaseURL {
		t.Fatalf("default base: %+v %v", s, err)
	}
}

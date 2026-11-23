package tavily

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
	s, err := New(Config{APIKey: kernel.NewSecret("tv-key"), BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.client.CloseIdleConnections)
	return s
}

// fixture writes search responses.
type fixture struct{}

func (fixture) EncodeHits(hits []web.SearchHit) (int, string, []byte) {
	var r searchResponse
	for _, h := range hits {
		r.Results = append(r.Results, struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		}{h.Title, h.URL, h.Snippet})
	}
	b, _ := json.Marshal(r)
	return http.StatusOK, "application/json", b
}

func (fixture) Malformed() (int, string, []byte) {
	return http.StatusOK, "application/json", []byte(`{"results":[{"url":`)
}

func (fixture) ServerError() (int, string, []byte) {
	return http.StatusInternalServerError, "application/json", []byte(`{"detail":{"error":"internal"}}`)
}

func TestContract(t *testing.T) {
	webtest.RunSearcher(t, func(t *testing.T, base string) web.Searcher { return newBackend(t, base) }, fixture{})
}

// The request carries the query, the limit capped at 20 and the domain
// filters, with the key as a bearer token.
func TestSearchRequest(t *testing.T) {
	for _, tc := range []struct {
		name string
		q    web.SearchQuery
		want string
	}{
		{"allowed", web.SearchQuery{Text: "go", Limit: 10, AllowedDomains: []string{"go.dev"}},
			`{"query":"go","max_results":10,"include_domains":["go.dev"]}`},
		{"blocked", web.SearchQuery{Text: "go", Limit: 10, BlockedDomains: []string{"a.com", "b.com"}},
			`{"query":"go","max_results":10,"exclude_domains":["a.com","b.com"]}`},
		{"capped", web.SearchQuery{Text: "go", Limit: 50}, `{"query":"go","max_results":20}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/search" ||
					r.Header.Get("Authorization") != "Bearer tv-key" || r.Header.Get("Content-Type") != "application/json" {
					t.Errorf("%s %s auth %q type %q", r.Method, r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Content-Type"))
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

// An HTTP failure keeps its status and body; a body past 10MB is not
// decoded.
func TestSearchFailures(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
		status           int
	}{
		{"http status", `{"detail":{"error":"Unauthorized"}}`, `tavily returned HTTP 401: {"detail":{"error":"Unauthorized"}}`, 401},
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

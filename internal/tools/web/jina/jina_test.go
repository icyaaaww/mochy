package jina

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mochyai/mochy/internal/tools/web/webtest"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tools/web"
)

func newBackend(t *testing.T, base string) *Backend {
	t.Helper()
	b, err := New(Config{APIKey: kernel.NewSecret("jina-key"), BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.client.CloseIdleConnections)
	return b
}

// readServer answers every request with status and body, recording the
// last request it got.
func readServer(t *testing.T, status int, body string, got *http.Request, form *url.Values) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got != nil {
			*got = *r.Clone(context.Background())
		}
		if form != nil {
			if err := r.ParseForm(); err != nil {
				t.Errorf("parse form: %v", err)
			}
			*form = r.PostForm
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body) // a failed write fails the client's read
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestNew(t *testing.T) {
	if _, err := New(Config{}); !errors.Is(err, ErrNoAPIKey) {
		t.Fatalf("no key: err %v", err)
	}
	b, err := New(Config{APIKey: kernel.NewSecret("k")})
	if err != nil || b.base != DefaultBaseURL {
		t.Fatalf("default base: %+v %v", b, err)
	}
}

// The page's URL goes as a form, fragment kept, with the key as a bearer
// token and JSON asked for; data maps to the response.
func TestFetch(t *testing.T) {
	var req http.Request
	var form url.Values
	srv := readServer(t, 200, `{"code":200,"status":20000,"data":{"title":"Example Domain","url":"https://example.com/#x",`+
		`"finalUrl":"https://example.com/","content":"# Example\n\nText.","httpStatus":200}}`, &req, &form)
	got, err := newBackend(t, srv.URL).Fetch(t.Context(), web.FetchRequest{URL: "https://example.com/#x", MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != http.MethodPost || req.URL.Path != "/" || form.Get("url") != "https://example.com/#x" ||
		req.Header.Get("Authorization") != "Bearer jina-key" || req.Header.Get("Accept") != "application/json" {
		t.Errorf("request %s %s form %v headers %v", req.Method, req.URL.Path, form, req.Header)
	}
	want := web.FetchResponse{FinalURL: "https://example.com/", Status: 200, ContentType: "text/markdown",
		Body: []byte("# Example\n\nText."), Title: "Example Domain"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

// A page Jina cannot read or an answer without data is an upstream error
// naming it.
func TestFetchFailures(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
		status           int
	}{
		{"unreadable", `{"data":null,"code":422,"readableMessage":"SubmittedDataMalformedError: Domain 'n.invalid' could not be resolved"}`,
			"HTTP 422: SubmittedDataMalformedError: Domain 'n.invalid' could not be resolved", 422},
		{"plain error", `rate limited`, "HTTP 429: rate limited", 429},
		{"no data", `{"code":200,"data":null}`, "no content", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := readServer(t, tc.status, tc.body, nil, nil)
			_, err := newBackend(t, srv.URL).Fetch(t.Context(), web.FetchRequest{URL: "https://e.x/", MaxBytes: 1 << 20})
			var we *web.Error
			if !errors.As(err, &we) || we.Kind != web.KindUpstream || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err %v, want an upstream error with %q", err, tc.want)
			}
		})
	}
}

func TestFetchContract(t *testing.T) {
	webtest.RunHostedFetcher(t, func(t *testing.T, base string) web.Fetcher { return newBackend(t, base) }, fetchFixture{})
}

// fetchFixture writes Reader answers in JSON.
type fetchFixture struct{}

func (fetchFixture) Page(finalURL, title, body string) (int, string, []byte) {
	b, _ := json.Marshal(map[string]any{"code": 200, "data": map[string]string{"finalUrl": finalURL, "title": title, "content": body}})
	return http.StatusOK, "application/json", b
}

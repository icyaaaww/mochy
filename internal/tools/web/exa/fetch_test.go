package exa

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

	"github.com/mochyai/mochy/internal/tools/web"
	"github.com/mochyai/mochy/internal/tools/web/webtest"
)

// fetchServer answers every request with status and body, recording the
// last request and its body.
func fetchServer(t *testing.T, status int, body string, got *http.Request, sent *string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request: %v", err)
		}
		if got != nil {
			*got = *r.Clone(context.Background())
		}
		if sent != nil {
			*sent = string(b)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body) // a failed write fails the client's read
	}))
	t.Cleanup(srv.Close)
	return srv
}

// One page is asked for with the key; the result maps to the response.
func TestFetch(t *testing.T) {
	var req http.Request
	var sent string
	srv := fetchServer(t, 200, `{"results":[{"title":"Example Domain","url":"https://example.com/","favicon":"https://example.com/f.ico","text":"# Example\n\nText."}],"statuses":[{"id":"https://example.com","status":"success","source":"crawled"}]}`, &req, &sent)
	got, err := newBackend(t, srv.URL).Fetch(t.Context(), web.FetchRequest{URL: "https://example.com", MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != http.MethodPost || req.URL.Path != "/contents" || req.Header.Get("x-api-key") != "exa-key" || sent != `{"urls":["https://example.com"],"text":{"maxCharacters":1048577}}` {
		t.Errorf("request %s %s %s headers %v", req.Method, req.URL.Path, sent, req.Header)
	}
	want := web.FetchResponse{FinalURL: "https://example.com/", Status: 200, ContentType: "text/markdown",
		Body: []byte("# Example\n\nText."), Title: "Example Domain", Favicon: "https://example.com/f.ico"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

// A page the provider reports it could not read, an answer without a
// result or an HTTP failure is an upstream error naming it.
func TestFetchFailures(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
		status           int
	}{
		{"page status", `{"results":[],"statuses":[{"id":"https://e.x/","status":"error","error":{"tag":"CRAWL_NOT_FOUND","httpStatusCode":404}}]}`, "exa could not read https://e.x/: CRAWL_NOT_FOUND (HTTP 404)", 200},
		{"no result", `{"results":[],"statuses":[]}`, "exa returned no content", 200},
		{"http status", `{"error":"bad key"}`, `exa returned HTTP 401: {"error":"bad key"}`, 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := fetchServer(t, tc.status, tc.body, nil, nil)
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

// fetchFixture writes /contents answers.
type fetchFixture struct{}

func (fetchFixture) Page(finalURL, title, body string) (int, string, []byte) {
	b, _ := json.Marshal(map[string]any{"results": []map[string]string{{"url": finalURL, "title": title, "text": body}},
		"statuses": []map[string]string{{"status": "success"}}})
	return http.StatusOK, "application/json", b
}

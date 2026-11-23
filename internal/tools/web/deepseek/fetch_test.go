package deepseek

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
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// One page is requested with the key as a bearer token; title and markdown
// content map to the response, with FinalURL defaulting to the request URL.
func TestFetch(t *testing.T) {
	var req http.Request
	var sent string
	srv := fetchServer(t, 200, `{"title":"Example Domain","content":"# Example\n\nText."}`, &req, &sent)
	got, err := newBackend(t, srv.URL).Fetch(t.Context(), web.FetchRequest{URL: "https://example.com/article", MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != http.MethodPost || req.URL.Path != "/v1/tools/fetch" ||
		req.Header.Get("Authorization") != "Bearer ds-key" || req.Header.Get("Content-Type") != "application/json" ||
		sent != `{"url":"https://example.com/article"}` {
		t.Errorf("request %s %s %s headers %v", req.Method, req.URL.Path, sent, req.Header)
	}
	want := web.FetchResponse{
		FinalURL:    "https://example.com/article",
		Status:      200,
		ContentType: "text/markdown",
		Body:        []byte("# Example\n\nText."),
		Title:       "Example Domain",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

// An answer with empty content or an HTTP failure is an upstream error naming it.
func TestFetchFailures(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
		status           int
	}{
		{"empty content", `{"title":"","content":""}`, "deepseek returned no content", 200},
		{"not found", `{"error":{"message":"unavailable URL","type":"not_found_error"}}`,
			`deepseek returned HTTP 404: {"error":{"message":"unavailable URL","type":"not_found_error"}}`, 404},
		{"policy rejected", `{"error":{"message":"blocked","type":"permission_error"}}`,
			`deepseek returned HTTP 403: {"error":{"message":"blocked","type":"permission_error"}}`, 403},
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

type fetchFixture struct{}

func (fetchFixture) Page(_, title, body string) (int, string, []byte) {
	b, _ := json.Marshal(fetchResponse{Title: title, Content: body})
	return http.StatusOK, "application/json", b
}
